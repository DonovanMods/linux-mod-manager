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
//   - is set and cleared by the user, per profile, on a mod from any
//     source (SetModManagedElsewhere / ClearModManagedElsewhere);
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
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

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

// SetModManagedElsewhere hands sourceID/modID in profileName to another
// program (#684): from now on lmm tracks and shows the mod but never
// writes, removes or takes over its files, does not check it for updates,
// and verifies only that its files are there. by is the user's note
// naming the program; it may be empty. Setting it again changes only the
// note.
//
// The mod's files are left exactly as they are; its deployed-file records
// are set aside (not deleted), so conflict detection keeps its paths and
// ClearModManagedElsewhere can put them back. The row becomes enabled and
// deployed - the other program keeps its files where the game reads them -
// and the profile's off marker, if any, is cleared to match.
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
	moved, err := s.db.SetModManagedElsewhere(ctx, sourceID, modID, gameID, profileName, by)
	if err != nil {
		return nil, err
	}
	result := &ManagedElsewhereResult{FilesSetAside: moved}
	if msg := s.recordProfileDisabled(ctx, gameID, profileName, sourceID, modID, false); msg != "" {
		result.Notes = append(result.Notes, msg)
	}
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
// profileName: the mod is an ordinary lmm-managed mod again. Nothing on
// disk changes. Its set-aside deployed-file records return to the ledger
// (FilesReturned), so lmm claims those paths again; whatever the other
// program put there is judged by #466/#483's rules on the next deploy or
// verify - a file that is no longer lmm's is the user's, kept and never
// overwritten, until the user restores lmm's copy (#683's restore). A mod
// lmm had never deployed comes back not deployed, for `lmm deploy`.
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
	restored, err := s.db.ClearModManagedElsewhere(ctx, sourceID, modID, gameID, profileName)
	if err != nil {
		return nil, err
	}
	// #683 seam: restoring lmm's copy of the files the other program
	// replaced is #683's restore Plan/Apply, which the user runs (it
	// overwrites files lmm now judges theirs, so it needs its own
	// confirmation). Clearing the state never overwrites anything.
	settings, err := s.modSettingResult(ctx, sourceID, modID, gameID, profileName)
	if err != nil {
		return nil, err
	}
	return &ManagedElsewhereResult{ModSettingResult: *settings, FilesReturned: restored}, nil
}

// managedElsewhereTops is where a managed-elsewhere mod's files start in
// the game: the distinct first path components of the paths lmm knows for
// it - its set-aside deployed-file records, else its cached copy's
// deployable files - each under its own root, sorted. A prefix path is
// left out when the game's prefix is not resolved. Empty when lmm knows
// none.
func (s *Service) managedElsewhereTops(ctx context.Context, game *domain.Game, mod *domain.InstalledMod) ([]domain.DeployPath, error) {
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
	seen := make(map[domain.DeployPath]bool)
	var tops []domain.DeployPath
	for _, p := range paths {
		if p.IsPrefix() && game.PrefixRoot == nil {
			continue
		}
		first, _, _ := strings.Cut(filepath.ToSlash(p.Rel), "/")
		top := domain.DeployPath{Root: p.Root, Rel: first}
		if first == "" || seen[top] {
			continue
		}
		seen[top] = true
		tops = append(tops, top)
	}
	slices.SortFunc(tops, domain.CompareDeployPaths)
	return tops, nil
}
