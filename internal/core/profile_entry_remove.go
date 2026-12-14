package core

// profile_entry_remove.go removes ONE profile entry for a mod that is not
// installed under the profile (#687 review): `lmm profile remove-entry`
// and the Health card's "Remove from profile…" on a listed-not-installed
// row. `lmm profile sync` would remove that entry too, but it rewrites the
// whole profile - every other entry with no installed row goes, pending
// ones included, and every unlisted installed mod is added - so a row's
// own action never opens it.
//
// It is a profile write only: the mod has no installed row, so there is no
// database row to keep beside it (Ruling 16) and no file to touch. An
// installed mod's entry is refused (that is `lmm uninstall`), and so is a
// collection to-do's (that is `lmm profile finish`, #660).

import (
	"context"
	"errors"
	"fmt"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// ProfileEntryRemovePlan is the one entry a removal takes out of the
// profile.
type ProfileEntryRemovePlan struct {
	GameID   string `json:"game_id"`
	Profile  string `json:"profile"`
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
	// ModName is the mod's name, as another profile's row or a snapshot
	// records it; empty when nothing does.
	ModName string `json:"mod_name,omitempty"`
	// Version is the version the entry lists; empty when it lists none.
	Version string `json:"version,omitempty"`
	// PendingInstall reports that the entry is waiting for `lmm profile
	// apply` (a profile import saved it without installing it).
	PendingInstall bool `json:"pending_install,omitzero"`
	// ref is the entry as planned; Apply refuses when it has changed.
	ref domain.ModReference
}

// PlanRemoveProfileEntry plans removing sourceID/modID's entry from
// profile. An empty sourceID names the one entry whose mod id is modID,
// refusing one shared by mods of several sources. It refuses an entry the
// profile does not list (domain.ErrModNotFound), one for a mod installed
// under the profile, and a collection to-do.
func (s *Service) PlanRemoveProfileEntry(ctx context.Context, game *domain.Game, profile, sourceID, modID string) (*ProfileEntryRemovePlan, error) {
	pm := s.NewProfileManager()
	prof, err := pm.Get(ctx, game.ID, profile)
	if err != nil {
		return nil, err
	}
	var ref *domain.ModReference
	for i := range prof.Mods {
		m := &prof.Mods[i]
		if m.ModID != modID || (sourceID != "" && m.SourceID != sourceID) {
			continue
		}
		if ref != nil && ref.SourceID != m.SourceID {
			return nil, fmt.Errorf("%s lists mod id %s from more than one source: name it as source:%s", profile, modID, modID)
		}
		if ref == nil {
			ref = m
		}
	}
	if ref == nil {
		name := modID
		if sourceID != "" {
			name = domain.ModKey(sourceID, modID)
		}
		return nil, fmt.Errorf("%s does not list %s: %w", profile, name, domain.ErrModNotFound)
	}
	sourceID = ref.SourceID
	if _, err := s.GetInstalledMod(ctx, sourceID, modID, game.ID, profile); err == nil {
		return nil, fmt.Errorf("%s is installed in %s: uninstall it instead (lmm uninstall %s --source %s --profile %s)",
			domain.ModKey(sourceID, modID), profile, modID, sourceID, profile)
	} else if !errors.Is(err, domain.ErrModNotFound) {
		return nil, err
	}
	if ref.Todo != nil {
		return nil, fmt.Errorf("%s is a collection item left to finish: resolve it with lmm profile finish %s", domain.ModKey(sourceID, modID), profile)
	}
	plan := &ProfileEntryRemovePlan{
		GameID: game.ID, Profile: profile, SourceID: sourceID, ModID: modID,
		Version: ref.Version, PendingInstall: ref.PendingInstall, ref: *ref,
	}
	key := domain.ModKey(sourceID, modID)
	if rows := s.rowsElsewhere(ctx, pm, game.ID, profile)[key]; len(rows) > 0 {
		plan.ModName = rows[0].Name
	} else {
		plan.ModName = s.snapshotModNames(game.ID)[key]
	}
	return plan, nil
}

// ApplyRemoveProfileEntry removes plan's entry, under the mutation slot.
// The entry is planned again first: when it has changed - the mod
// installed since, the entry edited or gone - the apply refuses with
// ErrStalePlan and changes nothing.
func (s *Service) ApplyRemoveProfileEntry(ctx context.Context, plan *ProfileEntryRemovePlan) error {
	release, err := s.beginOp(ctx)
	if err != nil {
		return err
	}
	defer release()
	if plan == nil {
		return errors.New("profile entry remove: no plan")
	}
	game, err := s.GetGame(plan.GameID)
	if err != nil {
		return err
	}
	current, err := s.PlanRemoveProfileEntry(ctx, game, plan.Profile, plan.SourceID, plan.ModID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStalePlan, err)
	}
	if !sameRefEntry(current.ref, plan.ref) {
		return fmt.Errorf("%w: %s's entry for %s has changed since the removal was planned", ErrStalePlan, plan.Profile, domain.ModKey(plan.SourceID, plan.ModID))
	}
	return s.NewProfileManager().RemoveMod(ctx, plan.GameID, plan.Profile, plan.SourceID, plan.ModID)
}

// sameRefEntry reports whether two entries say the same thing.
func sameRefEntry(a, b domain.ModReference) bool {
	return a.SourceID == b.SourceID && a.ModID == b.ModID && a.Version == b.Version &&
		a.Disabled == b.Disabled && a.PendingInstall == b.PendingInstall && (a.Todo == nil) == (b.Todo == nil)
}
