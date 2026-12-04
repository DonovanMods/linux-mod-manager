// Package core: this file holds "managed by another program" (#684).
//
// Some mods are kept up to date by a program other than lmm - an addon's
// own updater (the TradeSkillMaster app), a game launcher, a tool that
// updates itself. If lmm manages such a mod too, the two fight: the other
// program replaces lmm's files, lmm's updates cannot land, and verify
// reports every replaced file. The user can hand such a mod to the other
// program instead: lmm keeps tracking and showing it, and leaves its files
// alone.
//
// How it relates to the Steam Workshop items lmm tracks as external
// (#269, external.go): it is the same concept - "lmm does not own these
// files" - so a managed-elsewhere row IS external (domain.InstalledMod.
// External), and every gate external.go already gives a Workshop item
// applies unchanged: deploy, purge, switch, apply and snapshot restore
// partition it out (partitionExternal), uninstall only untracks it,
// enable/disable/update/rollback/relink/copy/reinstall refuse it with one
// ExternalModError (refuseExternal, worded for this kind by
// externalReasonFor), and verify gives it a presence-only tier
// (externalPresencePass). What differs is the agent: a Workshop item's is
// its source's own client, which lmm can read (revisions, game-global
// scope), while this kind's is a program lmm knows only by the user's note
// (domain.InstalledMod.ManagedBy). So the Steam-only behaviour keys on
// domain.InstalledMod.SourceExternal, and this kind:
//
//   - is set and cleared by the user on a mod from any source
//     (SetModManagedElsewhere / ClearModManagedElsewhere), for the whole
//     game: the mod's files are the game directory's, which every profile
//     shares, so every profile's row of it carries the state, a row copied
//     into another profile (a switch, an apply, an import, a duplicate)
//     keeps it, and no profile's switch or apply installs, deploys or
//     removes the mod while it lasts (#684 review);
//   - keeps its entries in the game's list files (Plugins.txt,
//     modlist.txt, modsettings.lsx) as entries lmm did not add, so a sync
//     or a purge leaves them where they are (handListEntriesOver);
//   - is never sent to its source's update check (UpdateCheckable): lmm's
//     recorded version stops being what is on disk the moment the other
//     program updates it, so any offer would be a permanent false
//     "update available" - the check is skipped and counted instead
//     (UpdateSkips.ManagedElsewhere);
//   - keeps its deployed-file records, set aside (db's
//     managed_elsewhere_files), so conflict detection still knows its
//     paths and verify can check that they are there, while no flow that
//     walks the deployed-file ledger can claim or remove them;
//   - can be adopted directly by `lmm import` scan mode (AdoptOptions.
//     ManagedBy).
//
// Turning it off makes the mod an ordinary managed mod again with its
// records back in the ledger: a file the other program replaced is then
// the user's under #466/#483's rules - kept, never overwritten - until the
// user restores lmm's copy (#683's restore).
//
// Vortex (GPL; facts only) has no per-mod state like this. It compares
// the game folder with its deployment manifest before every deploy and
// asks about each file something else changed: "Use newer file" (the
// default for a replaced file), "Save change (use deployed file)" (copy it
// into staging) or "Revert change (use staging file)"; a collection
// install reverts without asking (Nexus-Mods/Vortex
// docs/mod-management/EXTERNAL-CHANGES.md at e097cd25). Its only
// "external" mod flag is a load-order entry's: "added externally by the
// user or a 3rd party application" (src/renderer/src/extensions/
// mod_load_order/types/types.ts). lmm diverges on purpose: an updater
// replaces the files on every run, so a per-deploy question would come
// back each time, and a standing per-mod choice says once that the other
// program wins. It agrees with Vortex's default that the newer outside
// file is kept, never reverted unasked.
package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// MaxManagedByLength caps the managed-by note, in characters: it names a
// program, and a surface shows it on one line.
const MaxManagedByLength = 120

// ErrManagedByTooLong refuses a managed-by note longer than
// MaxManagedByLength characters.
var ErrManagedByTooLong = fmt.Errorf("the program's name is longer than %d characters", MaxManagedByLength)

// The refusal wordings for a managed-elsewhere mod, the counterparts of
// external.go's Steam wordings, for the same reasons. %s is the program's
// label (domain.InstalledMod.ManagedByLabel); %[2]s, where used, is the
// mod's id for the command that turns the state off.
const (
	reasonManagedNoDeploy      = "%s manages this mod's files, so lmm does not deploy them"
	reasonManagedNoToggle      = "%s manages this mod's files, so lmm cannot enable or disable it - turn that off first (`lmm mod set-managed %[2]s --unset`)"
	reasonManagedNoUpdate      = "%s keeps this mod up to date, so lmm does not update it - turn that off first (`lmm mod set-managed %[2]s --unset`) to update it with lmm"
	reasonManagedNoRollback    = "%s manages this mod's files, so lmm has nothing to roll back - turn that off first (`lmm mod set-managed %[2]s --unset`)"
	reasonManagedNoRelink      = "%s manages this mod's files, so lmm has nothing to relink - turn that off first (`lmm mod set-managed %[2]s --unset`)"
	reasonManagedNoAutoUpdate  = "%s keeps this mod up to date, so lmm never updates it and \"auto\" would never do anything"
	reasonManagedAlreadyHanded = "already tracked as managed by %s - turn that off first (`lmm mod set-managed %[2]s --unset`) if you want lmm to install its own copy"
	reasonManagedNoCopy        = "%s manages this mod's files in this profile - turn that off first (`lmm mod set-managed %[2]s --unset`) to copy it"
	reasonManagedNoRestore     = "%s manages this mod's files, so lmm has none of its own to restore - turn that off first (`lmm mod set-managed %[2]s --unset`)"
	// ReasonSourceExternalNotHandable refuses SetModManagedElsewhere on a
	// Steam Workshop item: its source's own client already manages it, and
	// lmm tracks it that way.
	ReasonSourceExternalNotHandable = "this Steam Workshop item is already managed by Steam - lmm tracks it that way"
)

// managedReasons maps each Steam wording to its managed-elsewhere
// counterpart, so refuseExternal's call sites name the refusal once and
// the mod's kind picks the words.
var managedReasons = map[string]string{
	ReasonExternalNoDeploy:       reasonManagedNoDeploy,
	ReasonExternalNoToggle:       reasonManagedNoToggle,
	ReasonExternalNoUpdate:       reasonManagedNoUpdate,
	ReasonExternalNoRollback:     reasonManagedNoRollback,
	ReasonExternalNoRelink:       reasonManagedNoRelink,
	ReasonExternalNoAutoUpdate:   reasonManagedNoAutoUpdate,
	ReasonExternalAlreadyTracked: reasonManagedAlreadyHanded,
	ReasonExternalNoCopy:         reasonManagedNoCopy,
}

// externalReasonFor is reason worded for mod's kind: unchanged for a Steam
// Workshop item, its managed-elsewhere counterpart (naming the program)
// otherwise. A reason with extra text after the Steam wording (the
// install refusal's command) keeps it.
func externalReasonFor(mod *domain.InstalledMod, reason string) string {
	if mod == nil || !mod.ManagedElsewhere {
		return reason
	}
	for steam, managed := range managedReasons {
		if rest, ok := strings.CutPrefix(reason, steam); ok {
			text := fmt.Sprintf(managed, mod.ManagedByLabel(), mod.ID)
			if steam == ReasonExternalAlreadyTracked {
				return text // the Steam command suffix names the wrong remedy
			}
			return text + rest
		}
	}
	return reason
}

// UninstallManagedElsewhereNote is UninstallExternalNote for a
// managed-elsewhere mod; %s is the program's label.
const UninstallManagedElsewhereNote = "this only stops lmm tracking it; its files stay as %s has them"

// UninstallExternalNoteFor is the note an uninstall of an external mod
// carries, worded for its kind: UninstallExternalNote for a Steam Workshop
// item, UninstallManagedElsewhereNote naming the program otherwise.
func UninstallExternalNoteFor(mod *domain.InstalledMod) string {
	if mod.ManagedElsewhere {
		return fmt.Sprintf(UninstallManagedElsewhereNote, mod.ManagedByLabel())
	}
	return UninstallExternalNote
}

// NoteManagedElsewhereProfileScope is NoteExternalProfileScope for
// managed-elsewhere mods: a profile switch or apply leaves their files
// where the other program keeps them.
const NoteManagedElsewhereProfileScope = "%d mod(s) managed by another program stay in the game regardless of profile - lmm leaves their files to that program."

// externalDeployClass is the deploy class an external mod is listed with.
func externalDeployClass(mod *domain.InstalledMod) DeployModClass {
	if mod.ManagedElsewhere {
		return DeployModManagedElsewhere
	}
	return DeployModExternal
}

// externalDeployDetail is the Detail a deploy event carries for an
// external mod: the program's label, or the directory Steam owns.
func externalDeployDetail(mod *domain.InstalledMod) string {
	if mod.ManagedElsewhere {
		return mod.ManagedByLabel()
	}
	return mod.ExternalPath
}

// splitExternalNames splits mods' external members into the display names
// of the Steam Workshop items and of the managed-elsewhere mods, each in
// mods' order: a plan lists the two apart, because what the user does
// about them differs.
func splitExternalNames(mods []domain.InstalledMod) (steam, managed []string) {
	for _, m := range mods {
		switch {
		case m.ManagedElsewhere:
			managed = append(managed, externalDisplayName(m))
		case m.External:
			steam = append(steam, externalDisplayName(m))
		}
	}
	return steam, managed
}

// ManagedElsewhereResult is SetModManagedElsewhere's and
// ClearModManagedElsewhere's document: the mod's settings afterwards, and
// how many of its deployed-file records moved.
type ManagedElsewhereResult struct {
	ModSettingResult
	// FilesSetAside is how many deployed-file records setting the state
	// set aside: lmm stops claiming those paths, and verifies only that
	// they are there. omitzero.
	FilesSetAside int `json:"files_set_aside,omitzero"`
	// FilesReturned is how many records clearing the state put back: lmm
	// claims those paths again. A file there that is no longer lmm's is
	// the user's under #466's rules - kept, never overwritten - until the
	// user restores lmm's copy. omitzero.
	FilesReturned int `json:"files_returned,omitzero"`
	// ReplacedFiles, on a clear, is the mod's files the other program
	// replaced in the game's active profile (#683), which lmm now keeps as
	// the user's: its Note offers restoring lmm's copy (`lmm mod restore`,
	// PlanRestoreReplaced), which the clear never runs itself - it
	// overwrites files and needs its own confirmation. omitempty.
	ReplacedFiles *ReplacedFiles `json:"replaced_files,omitempty"`
	// Notes are advisories about the change (a profile write that did not
	// land). omitempty.
	Notes []string `json:"notes,omitempty"`
}

// cleanManagedBy is the note as stored: one sanitized, trimmed line of at
// most MaxManagedByLength characters.
func cleanManagedBy(by string) (string, error) {
	by = strings.TrimSpace(domain.SanitizeLine(by))
	if utf8.RuneCountInString(by) > MaxManagedByLength {
		return "", ErrManagedByTooLong
	}
	return by, nil
}

// SetModManagedElsewhere hands sourceID/modID to another program (#684),
// in every profile of gameID - profileName names the row the user acted
// on, and the state is the game's. From now on lmm tracks and shows the
// mod but never writes, removes or takes over its files, does not check
// it for updates, and verifies only that its files are there. by is the user's note
// naming the program; it may be empty. Setting it again changes only the
// note.
//
// The mod's files are left exactly as they are; its deployed-file records
// are set aside (not deleted), so conflict detection keeps its paths and
// ClearModManagedElsewhere can put them back. The row becomes enabled and
// deployed - the other program keeps its files where the game reads them -
// and each profile's off marker, if any, is cleared to match. The mod's
// list-file entries become ones lmm did not add (handListEntriesOver), and
// the lists are synced for the live profile.
//
// A Steam Workshop item is refused with an ExternalModError
// (ReasonSourceExternalNotHandable): Steam already manages it.
func (s *Service) SetModManagedElsewhere(ctx context.Context, sourceID, modID, gameID, profileName, by string) (*ManagedElsewhereResult, error) {
	by, err := cleanManagedBy(by)
	if err != nil {
		return nil, err
	}
	release, err := s.beginOp(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	row, err := s.GetInstalledMod(ctx, sourceID, modID, gameID, profileName)
	if err != nil {
		return nil, err
	}
	if row.SourceExternal() {
		return nil, externalRefusal("hand to another program", row, ReasonSourceExternalNotHandable)
	}
	if row.SourceID == domain.SourceMerged {
		return nil, fmt.Errorf("%s: %w", modID, ErrMergedArtifactNotHandable)
	}
	moved, profiles, err := s.db.SetModManagedElsewhere(ctx, sourceID, modID, gameID, by)
	if err != nil {
		return nil, err
	}
	result := &ManagedElsewhereResult{FilesSetAside: moved}
	for _, p := range profiles {
		if msg := s.recordProfileDisabled(ctx, gameID, p, sourceID, modID, false); msg != "" {
			result.Notes = append(result.Notes, msg)
		}
	}
	result.Notes = append(result.Notes, s.handListEntriesOver(ctx, gameID, sourceID, modID)...)
	settings, err := s.modSettingResult(ctx, sourceID, modID, gameID, profileName)
	if err != nil {
		return nil, err
	}
	result.ModSettingResult = *settings
	return result, nil
}

// ErrMergedArtifactNotHandable is SetModManagedElsewhere's refusal for lmm's
// own merged artifact (domain.SourceMerged): lmm builds that file from the
// profile, so no other program can manage it.
var ErrMergedArtifactNotHandable = errors.New("lmm's own merged artifact is not a mod another program can manage")

// ErrNotManagedElsewhere is ClearModManagedElsewhere's refusal for a mod
// that is not managed by another program.
var ErrNotManagedElsewhere = errors.New("this mod is not managed by another program")

// ClearModManagedElsewhere turns #684's state off for sourceID/modID in
// every profile of gameID (profileName names the row the user acted on):
// the mod is an ordinary lmm-managed mod again. Nothing on
// disk changes. Its set-aside deployed-file records return to the ledger
// (FilesReturned), so lmm claims those paths again; whatever the other
// program put there is judged by #466/#483's rules on the next deploy or
// verify - a file that is no longer lmm's is the user's, kept and never
// overwritten, until the user restores lmm's copy (#683's restore). A mod
// lmm had never deployed comes back not deployed, for `lmm deploy`. The
// game's lists are synced for the live profile, which takes the mod's
// entries back as lmm's the ordinary way.
//
// A mod that is not managed elsewhere is ErrNotManagedElsewhere.
func (s *Service) ClearModManagedElsewhere(ctx context.Context, sourceID, modID, gameID, profileName string) (*ManagedElsewhereResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	row, err := s.GetInstalledMod(ctx, sourceID, modID, gameID, profileName)
	if err != nil {
		return nil, err
	}
	if !row.ManagedElsewhere {
		return nil, ErrNotManagedElsewhere
	}
	// The mod's pak modules, read while its records still say where its
	// files are (#684 re-review).
	var modules []string
	if game, err := s.GetGame(gameID); err == nil {
		if paths, err := s.db.ManagedElsewherePathsInGame(ctx, gameID, sourceID, modID); err == nil {
			modules = s.heldPakModules(game, paths)
		}
	}
	restored, err := s.db.ClearModManagedElsewhere(ctx, sourceID, modID, gameID)
	if err != nil {
		return nil, err
	}
	// The mod's plugin, archive or pak is lmm's again: its modsettings.lsx
	// entries go back into lmm's owned set - so the next sync does not take
	// them for entries the user wrote - and the sync takes its list entries
	// back the ordinary way.
	notes := s.reownModSettingsEntries(gameID, modules)
	notes = append(notes, s.resyncLists(ctx, gameID)...)
	// Restoring lmm's copy of the files the other program replaced is
	// #683's restore Plan/Apply, which the user runs (it overwrites files
	// lmm now judges theirs, so it needs its own confirmation): the result
	// names them and offers it. Clearing the state never overwrites
	// anything.
	replaced, msg := s.replacedAfterClear(ctx, gameID, sourceID, modID)
	if msg != "" {
		notes = append(notes, msg)
	}
	settings, err := s.modSettingResult(ctx, sourceID, modID, gameID, profileName)
	if err != nil {
		return nil, err
	}
	return &ManagedElsewhereResult{ModSettingResult: *settings, FilesReturned: restored, ReplacedFiles: replaced, Notes: notes}, nil
}

// replacedAfterClear is the files of sourceID/modID that were replaced
// outside lmm in gameID's active profile - the deployment a restore puts
// lmm's files back into - once ClearModManagedElsewhere has given the mod
// its records back, or nil when there are none (or the mod is not
// deployed there). A read that fails is a note, never the clear's error:
// the state is already off.
func (s *Service) replacedAfterClear(ctx context.Context, gameID, sourceID, modID string) (*ReplacedFiles, string) {
	game, err := s.GetGame(gameID)
	if err != nil {
		return nil, ""
	}
	live, err := s.liveProfile(ctx, gameID)
	if err != nil {
		return nil, ""
	}
	row, err := s.GetInstalledMod(ctx, sourceID, modID, gameID, live)
	if err != nil || !row.Enabled || !row.Deployed {
		return nil, ""
	}
	groups, err := s.replacedFilesOf(ctx, game, live, []domain.InstalledMod{*row}, ReplacedFiles.resultNote, true)
	if err != nil {
		return nil, fmt.Sprintf("lmm could not check which of its files the other program replaced: %v", err)
	}
	if len(groups) == 0 {
		return nil, ""
	}
	return &groups[0], ""
}

// managedElsewhereKnownPaths is where lmm last knew a managed-elsewhere
// mod's files to be: its set-aside deployed-file records (or, for a mod
// adopted that way, the files found under it), else its cached copy's
// deployable files, each under its own root, sorted. A prefix path is left
// out when the game's prefix is not resolved. Empty when lmm knows none.
func (s *Service) managedElsewhereKnownPaths(ctx context.Context, game *domain.Game, mod *domain.InstalledMod) ([]domain.DeployPath, error) {
	paths, err := s.db.ManagedElsewherePaths(ctx, game.ID, mod.ProfileName, mod.SourceID, mod.ID)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		a, err := s.AdapterFor(game)
		if err != nil {
			return nil, err
		}
		files, err := deployableFiles(s.GetGameCache(game), a, game, modCacheKey(game.ID, mod.Mod), mod.ModType)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, f := range files {
			paths = append(paths, f.path)
		}
	}
	paths = slices.DeleteFunc(paths, func(p domain.DeployPath) bool { return p.IsPrefix() && game.PrefixRoot == nil })
	slices.SortFunc(paths, domain.CompareDeployPaths)
	return slices.Compact(paths), nil
}

// handListEntriesOver hands the mod's entries in the game's list files
// (#684 review B1/B2) to the other program: its plugin names (Plugins.txt),
// archive names (Cyberpunk 2077's modlist.txt) and pak modules (Baldur's
// Gate 3's modsettings.lsx) leave every owned set lmm keeps, so its next
// sync, and a purge, see them as entries lmm did not add - kept where they
// are, never taken out as lmm's own whose file it stopped deploying. The
// game's lists are then synced for its live profile. It returns the
// advisories to carry as notes.
func (s *Service) handListEntriesOver(ctx context.Context, gameID, sourceID, modID string) []string {
	game, err := s.GetGame(gameID)
	if err != nil {
		return nil // no game, no lists
	}
	paths, err := s.db.ManagedElsewherePathsInGame(ctx, gameID, sourceID, modID)
	if err != nil {
		return []string{fmt.Sprintf("the game's list files were not updated: %v", err)}
	}
	held := make(map[string]bool)
	for _, p := range paths {
		held[strings.ToLower(path.Base(filepath.ToSlash(p.Rel)))] = true
	}
	for _, u := range s.heldPakModules(game, paths) {
		held[strings.ToLower(u)] = true
	}
	var notes []string
	disown := func(store *prefixOriginals, plugins bool) {
		if store == nil || len(held) == 0 {
			return
		}
		rows, err := store.list()
		if err != nil {
			notes = append(notes, fmt.Sprintf("the game's list files were not updated: %v", err))
			return
		}
		for _, r := range rows {
			kept := slices.DeleteFunc(slices.Clone(r.Owned), func(o string) bool { return held[strings.ToLower(o)] })
			if len(kept) == len(r.Owned) {
				continue
			}
			if plugins {
				err = store.setOwned(r.Prefix, r.User, r.Path, kept)
			} else {
				err = store.setOwnedAdded(r.Prefix, r.User, r.Path, kept, r.Added)
			}
			if err != nil {
				notes = append(notes, fmt.Sprintf("%s: lmm still counts the mod's entry as its own: %v", r.Path, err))
			}
		}
	}
	disown(s.prefixOriginalsFor(gameID), true)
	disown(s.loadOrderOriginalsFor(gameID), false)
	return append(notes, s.resyncLists(ctx, gameID)...)
}

// heldPakModules are the module UUIDs of the paks among paths that a
// modsettings.lsx load order covers (#646), read from the paks themselves:
// the list names a module, not its file. A pak lmm cannot read is left
// out.
func (s *Service) heldPakModules(game *domain.Game, paths []domain.DeployPath) []string {
	var out []string
	for _, spec := range s.loadOrderSpecs(game) {
		if spec.Format != adapter.FileListModSettings || spec.Dir.Root != adapter.SpecRootUserDir {
			continue
		}
		var names []string
		for _, p := range paths {
			if !p.IsPrefix() {
				continue
			}
			dir, name := path.Split(filepath.ToSlash(p.Rel))
			if strings.EqualFold(strings.TrimSuffix(dir, "/"), spec.Dir.Path) && spec.Covers(name) {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			continue
		}
		root := game.PrefixRoot
		if root == nil {
			root = s.resolvedPrefixRoot(game)
		}
		if root == nil {
			continue
		}
		dir, err := prefixPath{prefix: root.Path, user: root.User, comps: splitRel(spec.Dir.Path)}.open(false)
		if err != nil {
			continue
		}
		for _, name := range names {
			mods, err := s.pakModules(dir, name)
			if err != nil {
				continue
			}
			for _, m := range mods {
				out = append(out, m.UUID)
			}
		}
		_ = dir.Close()
	}
	return out
}

// resyncLists syncs gameID's list files (plugins, file load orders) for
// its live profile, as a deploy's choke point does, returning their
// warnings: after a mod's #684 state changes, its entries' ownership has.
func (s *Service) resyncLists(ctx context.Context, gameID string) []string {
	game, err := s.GetGame(gameID)
	if err != nil {
		return nil
	}
	profile, err := s.liveProfile(ctx, gameID)
	if err != nil || profile == "" {
		return nil
	}
	warnings := s.syncPluginList(ctx, game, profile).warnings()
	return append(warnings, loadOrderWarnings(s.syncLoadOrders(ctx, game, profile))...)
}

// refuseRestoreManaged is PlanRestoreReplaced's refusal for a mod another
// program manages (#683 x #684): its files are that program's by design,
// so there is nothing of lmm's to put back while the state lasts.
func refuseRestoreManaged(mod *domain.InstalledMod) error {
	return &ExternalModError{
		Op:      "restore",
		Mod:     domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version},
		ModName: mod.Name,
		Reason:  fmt.Sprintf(reasonManagedNoRestore, mod.ManagedByLabel(), mod.ID),
	}
}

// reownModSettingsEntries puts modules - a mod's pak module UUIDs - back
// into the owned set of every modsettings.lsx lmm keeps for gameID, and out
// of the entries it took over from the user, when ClearModManagedElsewhere
// gives the mod back to lmm (#684 re-review): handListEntriesOver took
// them out so the other program's entry was kept, and without them back
// the next sync would record lmm's own entry as one the user wrote - and
// a disable or purge would hand it back for a pak lmm removed. It returns
// the advisories to carry as notes.
func (s *Service) reownModSettingsEntries(gameID string, modules []string) []string {
	if len(modules) == 0 {
		return nil
	}
	game, err := s.GetGame(gameID)
	if err != nil {
		return nil
	}
	store := s.loadOrderOriginalsFor(gameID)
	if store == nil {
		return nil
	}
	var lists []string
	for _, spec := range s.loadOrderSpecs(game) {
		if spec.Format == adapter.FileListModSettings {
			lists = append(lists, spec.ListFile)
		}
	}
	rows, err := store.list()
	if err != nil {
		return []string{fmt.Sprintf("the game's mod list was not updated: %v", err)}
	}
	ours := make(map[string]bool, len(modules))
	for _, u := range modules {
		ours[strings.ToLower(u)] = true
	}
	var notes []string
	for _, r := range rows {
		if !slices.ContainsFunc(lists, func(l string) bool { return strings.EqualFold(path.Base(r.Path), l) }) {
			continue
		}
		owned := slices.Clone(r.Owned)
		for _, u := range modules {
			if !slices.ContainsFunc(owned, func(o string) bool { return strings.EqualFold(o, u) }) {
				owned = append(owned, strings.ToLower(u))
			}
		}
		adopted := slices.DeleteFunc(slices.Clone(r.Adopted), func(a adoptedEntry) bool { return ours[strings.ToLower(a.UUID)] })
		if err := store.setOwnedAdded(r.Prefix, r.User, r.Path, owned, r.Added); err != nil {
			notes = append(notes, fmt.Sprintf("%s: lmm does not yet count the mod's entry as its own: %v", r.Path, err))
			continue
		}
		if err := store.setAdopted(r.Prefix, r.User, r.Path, adopted); err != nil {
			notes = append(notes, fmt.Sprintf("%s: lmm does not yet count the mod's entry as its own: %v", r.Path, err))
		}
	}
	return notes
}
