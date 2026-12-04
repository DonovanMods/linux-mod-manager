package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sort"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// ConflictModRef identifies one mod participating in a file conflict. Key is
// domain.ModKey ("sourceID:modID"); Name is the mod's display name, falling
// back to Key when no installed record supplies one.
type ConflictModRef struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// ProfileConflict describes one game-directory path that more than one
// enabled mod in the profile provides. Owner is the mod whose copy of the
// file is currently deployed per the deployed_files DB table; AlsoIn lists
// every other provider, in profile load order (unlisted providers first,
// mirroring orderByProfile). LoadOrderWinner is the provider that comes LAST
// in that ordering - the one whose copy a fresh deploy would leave on disk,
// since later-ordered mods deploy later and overwrite earlier ones. Stale
// flags a conflict whose DB owner disagrees with the load-order winner (the
// profile was reordered - or historically, deploy order was nondeterministic
// - since the last deploy), meaning a redeploy would change which file wins.
//
// Known (#668) says the conflict is intended: the profile's known_conflicts
// list marks LoadOrderWinner over every other provider of the path - each
// pair (LoadOrderWinner, provider), in that direction. One provider the
// list does not cover in that direction leaves the path unknown, and so
// does a reorder that makes another provider the winner: the marks record
// who was meant to win. Stale is independent of it - a known conflict can
// still need a redeploy.
type ProfileConflict struct {
	// Path is relative to Root, in slash form.
	Path string `json:"path"`
	// Root is absent for the mod_path, "install_path" for a file deployed
	// under the game root (#629); a frontend shows the latter as
	// "<game root>/<path>".
	Root            domain.DeployRoot `json:"root,omitzero"`
	Owner           ConflictModRef    `json:"owner"`
	AlsoIn          []ConflictModRef  `json:"also_in"`
	LoadOrderWinner ConflictModRef    `json:"load_order_winner"`
	Stale           bool              `json:"stale"`
	Known           bool              `json:"known"`
}

// ConflictReport is the document `lmm conflicts` (and serve) renders:
// GetProfileConflicts' result paired with the game/profile it describes, so
// the identity travels with the data instead of each frontend re-stamping
// its own. Conflicts is sorted by Path (the query's own order) and is empty
// - never null on the wire - both when the profile has no conflicts and when
// it has no installed mods at all; telling those two apart is a
// presentation concern the frontend already owns.
type ConflictReport struct {
	GameID    string            `json:"game_id"`
	Profile   string            `json:"profile"`
	Conflicts []ProfileConflict `json:"conflicts"`
}

// GetProfileConflicts is a pure read-only query returning every file path in
// the named profile that more than one mod provides, sorted by Path. Only
// ENABLED installed mods are considered: they are the set that participates
// in deployment, so a disabled mod's files can never contend for a game
// path. Each mod's provided files come from its cache manifest (the same
// source install-time conflict checking uses) - NOT from the deployed_files
// table, whose single-owner-per-path schema can only ever name one provider
// per file; a mod whose cache entry is missing (e.g. manually deleted)
// simply contributes no files rather than failing the query, while any
// other cache read failure (permissions, corruption) aborts with an error
// rather than silently under-reporting conflicts. Ownership per
// path still comes from deployed_files (GetFileOwner); a path with no
// recorded owner is skipped, matching the pre-extraction CLI's behavior of
// only reporting conflicts on tracked deployments.
//
// The profile's load order is read via the ProfileManager; a profile that
// fails to load is treated as empty (nil), so every provider counts as
// unlisted and ordering stays deterministic (sorted by key) rather than the
// query aborting - mirroring orderByProfile's nil handling. The query reads
// the DB (GetInstalledMods, GetFileOwner) and walks each enabled mod's cache
// directory (ListFiles); ctx is checked between per-mod cache walks so a
// caller cancelling mid-query gets ctx.Err() promptly instead of paying for
// the remaining walks.
func (s *Service) GetProfileConflicts(ctx context.Context, game *domain.Game, profileName string) ([]ProfileConflict, error) {
	return s.profileConflicts(ctx, game, profileName, nil)
}

// GetProfileConflictsForOrder is GetProfileConflicts computed against a
// PROPOSED load order rather than the one currently saved in the profile -
// the read-only preview the web UI's reorder modal renders while a row is
// being dragged (#332), and the reason the winner rule is never re-derived
// in a frontend: the answer to "which mod wins this contested path if I
// commit this order" is the same document, from the same code, as the
// answer after the reorder really lands.
//
// order is a full load order in the shape ResolveReorder returns (every
// mentioned ref first, then every unmentioned profile mod) - exactly what
// ReorderProfileMods would persist, so the preview and the commit agree by
// construction. A nil order means "use the profile's saved order", making
// this call identical to GetProfileConflicts; a non-nil but EMPTY order
// means "nothing is listed", which sorts every provider as unlisted (by
// key), mirroring orderByProfile's own handling.
//
// Nothing is written: the proposed order is used only to build the ordering
// index, never saved.
func (s *Service) GetProfileConflictsForOrder(ctx context.Context, game *domain.Game, profileName string, order []domain.ModReference) ([]ProfileConflict, error) {
	return s.profileConflicts(ctx, game, profileName, order)
}

// profileConflicts is the shared implementation of the two queries above.
// order, when non-nil, replaces the saved profile's own Mods for ordering
// purposes and for nothing else.
func (s *Service) profileConflicts(ctx context.Context, game *domain.Game, profileName string, order []domain.ModReference) ([]ProfileConflict, error) {
	mods, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("getting installed mods: %w", err)
	}

	// #269: Steam Workshop items never contend for a game path lmm can
	// see. Their files live under Steam's own workshop tree, not under
	// mod_path, and lmm cannot see inside a game's own Workshop loader - so
	// including them here could only ever produce an empty provider list,
	// or worse, a conflict report that cannot explain itself. Documented
	// limitation. A mod managed by another program (#684) does take part:
	// its files are where the game reads them, and another mod writing
	// over them is what this report is for.
	var enabled []domain.InstalledMod
	for _, m := range mods {
		if m.Enabled && !m.SourceExternal() {
			enabled = append(enabled, m)
		}
	}
	if len(enabled) == 0 {
		return nil, nil
	}

	// Display names by key, falling back to the key itself when empty. Built
	// from ALL installed mods (not just enabled ones) so an owner that has
	// since been disabled still renders by name, matching the pre-extraction
	// CLI's name map.
	modNames := make(map[string]string, len(mods))
	for _, m := range mods {
		modNames[domain.ModKey(m.SourceID, m.ID)] = m.Name
	}
	ref := func(key string) ConflictModRef {
		name := modNames[key]
		if name == "" {
			name = key
		}
		return ConflictModRef{Key: key, Name: name}
	}

	fileToKeys, err := s.conflictProviders(ctx, game, enabled)
	if err != nil {
		return nil, err
	}

	// Load order: position in orderByProfile's ordering (unlisted providers
	// first sorted by key, then profile.Mods order; last = winner). A
	// load-failed profile degrades to nil, per the doc comment above.
	saved, err := s.NewProfileManager().Get(ctx, game.ID, profileName)
	if err != nil {
		saved = nil
	}
	profile := saved
	if order != nil {
		// The proposed-order preview: an in-memory stand-in whose Mods are
		// the order being previewed. Only orderByProfile reads it, and it
		// reads nothing but Mods.
		profile = &domain.Profile{Name: profileName, GameID: game.ID, Mods: order}
	}
	// #668: the marks are the saved profile's whichever order is asked
	// about, so a preview that flips a winner shows its pair unknown.
	// Indexed once: a collection's thousands of pairs would otherwise be
	// scanned once per provider of every contested path.
	var known domain.KnownConflictSet
	if saved != nil && len(saved.KnownConflicts) > 0 {
		known = saved.KnownConflicts.Set()
	}
	orderIndex := make(map[string]int, len(enabled))
	for i, m := range orderByProfile(profile, enabled) {
		orderIndex[domain.ModKey(m.SourceID, m.ID)] = i
	}

	var conflicts []ProfileConflict
	for path, keys := range fileToKeys {
		if len(keys) <= 1 {
			continue
		}

		ownerSourceID, ownerModID, found, err := s.conflictOwner(ctx, game.ID, profileName, path)
		if err != nil {
			// GetFileOwner errs only on storage failure; conflating that with
			// "no owner recorded" would silently under-report conflicts.
			return nil, fmt.Errorf("looking up file owner for %s: %w", path, err)
		}
		if !found {
			continue
		}
		ownerKey := domain.ModKey(ownerSourceID, ownerModID)

		sort.Slice(keys, func(i, j int) bool { return orderIndex[keys[i]] < orderIndex[keys[j]] })
		winnerKey := keys[len(keys)-1]

		var alsoIn []ConflictModRef
		for _, k := range keys {
			if k != ownerKey {
				alsoIn = append(alsoIn, ref(k))
			}
		}
		if len(alsoIn) == 0 {
			continue
		}

		conflicts = append(conflicts, ProfileConflict{
			Path:            relOf(path),
			Root:            rootOf(path),
			Owner:           ref(ownerKey),
			AlsoIn:          alsoIn,
			LoadOrderWinner: ref(winnerKey),
			Stale:           ownerKey != winnerKey,
			Known:           pathKnown(known, winnerKey, keys),
		})
	}

	sort.Slice(conflicts, func(i, j int) bool {
		if conflicts[i].Root != conflicts[j].Root {
			return conflicts[i].Root < conflicts[j].Root // mod_path files first (#629)
		}
		return conflicts[i].Path < conflicts[j].Path
	})
	return conflicts, nil
}

// conflictProviders maps every deploy path one of mods PROVIDES (its cache
// manifest) to the mods providing it (domain.ModKey), in mods' order.
func (s *Service) conflictProviders(ctx context.Context, game *domain.Game, mods []domain.InstalledMod) (map[domain.DeployPath][]string, error) {
	// Collect every path each enabled mod PROVIDES (its cache manifest) and
	// which mods provide it. A mod with no cache entry contributes nothing.
	gameCache := s.GetGameCache(game)
	// #353: one adapter resolution for the whole sweep - a games.yaml
	// naming an adapter this build does not ship is a config error worth
	// surfacing here rather than per mod. The refusal is returned as the
	// typed *AdapterRefusedError (#455): which mod wins a path is a
	// question about the layout, and a refused game has none, so there is
	// no partial answer worth giving instead.
	gameAdapter, err := s.AdapterFor(game)
	if err != nil {
		return nil, err
	}
	fileToKeys := make(map[domain.DeployPath][]string)
	for _, m := range mods {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files, err := deployableFiles(gameCache, gameAdapter, game, modCacheKey(game.ID, m.Mod), m.ModType)
		if err != nil {
			// A missing cache entry (e.g. manually deleted) just means the mod
			// provides nothing; any OTHER read failure (permissions, corruption)
			// would silently under-report conflicts if skipped, so it aborts.
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("listing cache files for %s: %w", domain.ModKey(m.SourceID, m.ID), err)
		}
		key := domain.ModKey(m.SourceID, m.ID)
		for _, f := range files {
			fileToKeys[f.path] = append(fileToKeys[f.path], key)
		}
	}
	// #684: a managed-elsewhere mod also provides the paths its set-aside
	// records name - all it provides when lmm has no cached copy (a mod
	// adopted where it sat).
	for _, m := range mods {
		if !m.ManagedElsewhere {
			continue
		}
		held, err := s.db.ManagedElsewherePaths(ctx, game.ID, m.ProfileName, m.SourceID, m.ID)
		if err != nil {
			return nil, fmt.Errorf("listing the files of %s: %w", domain.ModKey(m.SourceID, m.ID), err)
		}
		key := domain.ModKey(m.SourceID, m.ID)
		for _, p := range held {
			if !slices.Contains(fileToKeys[p], key) {
				fileToKeys[p] = append(fileToKeys[p], key)
			}
		}
	}
	return fileToKeys, nil
}

// conflictOwner is the mod whose copy of path is in place, for the
// conflict report: the deployed-file ledger's owner, else the
// managed-elsewhere mod whose set-aside records name the path (#684) -
// another program keeps that mod's files there, and no lmm deploy has
// taken the path since.
func (s *Service) conflictOwner(ctx context.Context, gameID, profileName string, path domain.DeployPath) (sourceID, modID string, found bool, err error) {
	sourceID, modID, found, err = s.fileOwner(ctx, gameID, profileName, path)
	if err != nil || found {
		return sourceID, modID, found, err
	}
	owner, err := s.db.ManagedElsewhereFileOwner(ctx, gameID, profileName, path)
	if err != nil || owner == nil {
		return "", "", false, err
	}
	return owner.SourceID, owner.ModID, true, nil
}

// pathKnown reports whether known marks winner over each other of keys (a
// path's providers, winner among them): the whole path intended (#668).
func pathKnown(known domain.KnownConflictSet, winner string, keys []string) bool {
	if len(known) == 0 {
		return false
	}
	for _, k := range keys {
		if k != winner && !known.Has(winner, k) {
			return false
		}
	}
	return true
}
