// Package core: this file holds the update flow - PlanUpdate/ApplyUpdate,
// their options/plan/result types and every private helper they own - moved
// verbatim out of flows.go by v2 Phase 2 Unit I (#289), per the phase plan's
// "flows.go shrinks every unit" constraint. The move commit changed nothing
// but the file the code lives in; PlanUpdate and the lock-state additions to
// CheckGameUpdates that follow it are their own commit.
package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// selectUpdateDeployFiles picks the file(s) ApplyUpdate should download to
// reach targetVersion (#143). The update path's target is a version the mod
// is NOT currently on, so - unlike every other flow - its stored file IDs
// describe the version being moved AWAY from and cannot be the primary
// anchor.
//
// The bug this exists to fix: ApplyUpdate resolved files with the
// version-blind selectDeployFiles, whose stored-IDs-win rule matched the
// OLD version's file whenever the source still lists its historical file
// entries (NexusMods routinely does) and the update carried no
// FileIDReplacements chain to remap them (the norm when an author rebuilds
// and re-uploads a mod's files rather than superseding them in place). The
// "update" then re-downloaded and re-deployed the already-installed
// version, EffectiveInstalledVersion honestly stamped that same version
// back onto the row, and the next check re-found the identical update -
// forever, with no error anywhere. See
// TestApplyUpdate_OldFileStillListedUpstream_AdvancesToNewVersion.
//
// So targetVersion wins whenever the listing actually offers it. When it
// does not - a version-less file list, an empty targetVersion, or the
// routine NexusMods case where the mod-level version ("2.0") and its file's
// own version ("2.0b") simply differ (upd.NewVersion is advisory, not a
// guarantee - see the Versions capability comment in internal/source) -
// this falls through to selectDeployFiles with allowFallback=true,
// preserving #95's deliberate update-path fallback verbatim.
//
// The discriminator is per-FILE, not per-update (PR #142 review round 2).
// An earlier version switched the narrowing off whenever the update carried
// ANY FileIDReplacements mapping, which was wrong: nexusmods adds a map
// entry only for stored files that actually have a FileUpdates chain, so a
// PARTIAL map is the norm for any multi-file mod with one superseded-in-
// place file and one rebuilt file - exactly the mods most likely to hit the
// loop. Each stored ID is now classified on its own:
//
//   - a replacement HIT names a NEW file by construction (it cannot be the
//     stale anchor), so it is authoritative and always kept, whatever its
//     own label says. This matters because a superseding file routinely
//     carries its own label rather than the mod-level NewVersion - a patch
//     moving 1.3 -> 1.4 while the mod moves to 2.0.
//   - an uncovered ID still listed upstream under a DIFFERENT label than
//     installedVersion is an unchanged extra: carried over, honouring
//     ApplyUpdate's documented "a miss retains the ORIGINAL id verbatim".
//   - an uncovered ID still listed upstream under EXACTLY installedVersion
//     is label-ambiguous: it is either the stale anchor or a genuine
//     unchanged extra, and nothing upstream distinguishes them. It is
//     replaced by an unselected targetVersion file when one is available
//     (1:1) - that replacement IS the update - and otherwise RETAINED with
//     a warning naming it (see updateAmbiguousFileWarning).
//
// Round 2 ruled this ambiguity must never be silent, and considered
// dropping the unresolvable file instead of retaining it. Retaining is used
// because it is strictly safer: the ruling's rationale was avoiding a
// re-deployed stale primary (duplicate paks, and the loop), and both are
// already prevented independently - the 1:1 replacement above removes the
// stale primary, and guardNoOpUpdateSelection below proves the selection
// advances the record - whereas dropping would silently un-deploy a file
// the mod is still using, which is the round-1 regression this same review
// caught. The user is told either way; only the safer default differs.
//
// installedVersion == "" also switches narrowing off: with no recorded
// version nothing can be classified.
//
// A file that is gone upstream is replaced by label only when nothing better
// identifies it, and never by guess (#505). A label is not unique across a
// mod's file classifications - CurseForge publishes one for its Forge, Fabric,
// NeoForge and Quilt builds - so a label match could install another flavor's
// file than the one the check advertised. A gone replacement HIT (the check
// named that exact file) is refused with UpdateTargetUnavailableError before
// any of the rules above run, whatever is listed under its label: one
// same-label file can be the wrong flavor as easily as several. A gone
// uncovered ID (#95's fallback) still takes the target-version file
// pickVersionMatch prefers, but only when no other candidate shares that
// file's Category (soleStandIn); otherwise it is refused the same way. The
// NexusMods rebuild shapes above never reach either refusal: their stored
// files are listed, and a gone main beside a new MAIN and OPTIONAL has a sole
// MAIN stand-in.
func selectUpdateDeployFiles(files []domain.DownloadableFile, targetVersion, installedVersion string, currentFileIDs, storedFileIDs []string, replacedIDs map[string]bool) ([]*domain.DownloadableFile, []string, error) {
	selected, warnings, err := resolveUpdateSelection(files, targetVersion, installedVersion, storedFileIDs, replacedIDs, supersededFileIDs(currentFileIDs, storedFileIDs))
	if err != nil {
		return nil, nil, err
	}
	selected, err = guardNoOpUpdateSelection(files, targetVersion, installedVersion, currentFileIDs, replacedIDs, selected)
	if err != nil {
		return nil, nil, err
	}
	return selected, warnings, nil
}

// updateAmbiguousFileWarning describes a stored file selectUpdateDeployFiles
// could not classify - still listed upstream under the very version being
// updated away from, with no replacement available to take its place.
func updateAmbiguousFileWarning(f *domain.DownloadableFile, installedVersion, targetVersion string) string {
	name := f.Name
	if name == "" {
		name = f.FileName
	}
	return fmt.Sprintf("%q (file ID %s) still reports version %s - the version being updated from - so it could not be matched to anything in %s; it was kept as-is. If it is a stale entry, reinstall the mod or use --file to re-select.",
		name, f.ID, installedVersion, targetVersion)
}

// pairAmbiguousWithReplacement reports which entry of ambiguous the target-
// version file replacement stands in for: replacement itself when it is
// one of them (#643), else the first one sharing its Category
// (compared case-insensitively, like installFileCategoryPriority), else the
// first one sharing its IsPrimary flag, else the first entry, else -1 when
// there is nothing to pair. The candidates are label-identical by
// definition, so Category is the strongest signal when both sides carry a
// matching one (a new MAIN replaces the stale MAIN and leaves an unchanged
// OPTIONAL alone) - but it routinely decides nothing (#144): custom sources
// (directory/manifest/api) never populate Category at all, and CurseForge's
// vocabulary is release types (release/beta/alpha, from releaseTypeName)
// that need not repeat across versions, so a populated category can still
// match no ambiguous entry. IsPrimary is the secondary signal for both
// shapes: a primary replacement stands in for the stale primary (the old
// main) rather than consuming an unchanged extra by list order - and,
// symmetrically, a non-primary replacement leaves a still-primary ambiguous
// file to be retained-and-warned instead of silently displacing it. Only
// when neither signal decides does list order remain.
func pairAmbiguousWithReplacement(ambiguous []*domain.DownloadableFile, replacement *domain.DownloadableFile) int {
	if len(ambiguous) == 0 {
		return -1
	}
	// #643: in a same-version update an ambiguous file is itself a
	// candidate, and when it is the pick it stands in for itself - an
	// unchanged optional keeps itself rather than displacing another.
	for i, a := range ambiguous {
		if a.ID == replacement.ID {
			return i
		}
	}
	if want := strings.ToUpper(replacement.Category); want != "" {
		for i, a := range ambiguous {
			if strings.ToUpper(a.Category) == want {
				return i
			}
		}
	}
	for i, a := range ambiguous {
		if a.IsPrimary == replacement.IsPrimary {
			return i
		}
	}
	return 0
}

// supersededFileIDs is the set of installed file IDs a FileIDReplacements hit
// replaced: the currentFileIDs that the remapped storedFileIDs no longer
// carry (#643). Without a replacement map the two lists are the same and the
// set is empty.
func supersededFileIDs(currentFileIDs, storedFileIDs []string) map[string]bool {
	stored := make(map[string]bool, len(storedFileIDs))
	for _, id := range storedFileIDs {
		stored[id] = true
	}
	var superseded map[string]bool
	for _, id := range currentFileIDs {
		if !stored[id] {
			if superseded == nil {
				superseded = make(map[string]bool)
			}
			superseded[id] = true
		}
	}
	return superseded
}

// resolveUpdateSelection is selectUpdateDeployFiles' classification pass -
// see that function's doc comment for the per-file rules it implements.
// superseded holds the installed IDs a replacement hit already replaced
// (#643): none of them is ever a replacement candidate, so a file is
// replaced at most once and a superseded old main still listed under the
// target version cannot come back as another stored file's stand-in.
func resolveUpdateSelection(files []domain.DownloadableFile, targetVersion, installedVersion string, storedFileIDs []string, replacedIDs, superseded map[string]bool) ([]*domain.DownloadableFile, []string, error) {
	byID := make(map[string]*domain.DownloadableFile, len(files))
	var matches []*domain.DownloadableFile
	for i := range files {
		byID[files[i].ID] = &files[i]
		if files[i].Version == targetVersion {
			matches = append(matches, &files[i])
		}
	}

	// #505: a file the update check advertised is the update. When the
	// source no longer lists it, every path below would install something
	// else - a same-label file of another flavor, or whatever stored files
	// survive - so refuse before any of them runs.
	var advertisedGone []string
	for _, id := range storedFileIDs {
		if replacedIDs[id] && byID[id] == nil {
			advertisedGone = append(advertisedGone, id)
		}
	}
	if len(advertisedGone) > 0 {
		return nil, nil, newUpdateTargetUnavailable(targetVersion, advertisedGone, true, matches)
	}

	if targetVersion == "" || installedVersion == "" || len(storedFileIDs) == 0 {
		sel, _, err := selectDeployFiles(files, storedFileIDs, true)
		return sel, nil, err
	}
	if len(matches) == 0 {
		sel, _, err := selectDeployFiles(files, storedFileIDs, true)
		return sel, nil, err
	}

	var selected, ambiguous []*domain.DownloadableFile
	var gone []string
	chosen := make(map[string]bool, len(storedFileIDs))
	needsReplacement := false
	for _, id := range storedFileIDs {
		f := byID[id]
		switch {
		case f == nil:
			// Gone upstream (#95's fallback case). Never an advertised id:
			// those were refused above.
			gone = append(gone, id)
			needsReplacement = true
		case replacedIDs[id]:
			if !chosen[id] {
				selected = append(selected, f)
				chosen[id] = true
			}
		case f.Version == installedVersion:
			ambiguous = append(ambiguous, f)
			needsReplacement = true
		default:
			if !chosen[id] {
				selected = append(selected, f)
				chosen[id] = true
			}
		}
	}

	if needsReplacement {
		var candidates []*domain.DownloadableFile
		for _, m := range matches {
			if !chosen[m.ID] && !superseded[m.ID] {
				candidates = append(candidates, m)
			}
		}
		if len(candidates) > 0 && len(gone) > 0 && !soleStandIn(candidates) {
			return nil, nil, newUpdateTargetUnavailable(targetVersion, gone, false, matches)
		}
		if len(candidates) > 0 {
			for _, p := range pickVersionMatch(candidates, nil) {
				if chosen[p.ID] {
					continue
				}
				selected = append(selected, p)
				chosen[p.ID] = true
				// This replacement stands in for ONE ambiguous file - pair
				// them by Category rather than list order (PR #142 review
				// round 3). Order alone is a DB-order coin flip: with a
				// stale MAIN and an unchanged OPTIONAL both label-ambiguous,
				// it could replace the OPTIONAL and retain the stale MAIN,
				// leaving the old main pak deployed beside the new one.
				if i := pairAmbiguousWithReplacement(ambiguous, p); i >= 0 {
					ambiguous = append(ambiguous[:i], ambiguous[i+1:]...)
				}
			}
		}
	}

	// Anything still unresolved is retained rather than lost.
	var warnings []string
	for _, a := range ambiguous {
		if !chosen[a.ID] {
			selected = append(selected, a)
			chosen[a.ID] = true
		}
		warnings = append(warnings, updateAmbiguousFileWarning(a, installedVersion, targetVersion))
	}

	if len(selected) == 0 {
		sel, _, err := selectDeployFiles(files, storedFileIDs, true)
		return sel, nil, err
	}
	return selected, warnings, nil
}

// soleStandIn reports whether the file pickVersionMatch would take from
// candidates is the only one that could stand in for a file gone upstream
// (#505): no other candidate shares its Category, compared case-insensitively
// like pairAmbiguousWithReplacement. The gone file itself is not listed, so
// its own category is unknown; the pick's category is the closest evidence.
// Category-less candidates all count as rivals - nothing tells them apart -
// and IsPrimary is no tie-break, because CurseForge derives it from list
// order. A MAIN beside an OPTIONAL (the NexusMods rebuild shape) still has a
// sole stand-in; Forge and Fabric builds under one "release" label do not.
func soleStandIn(candidates []*domain.DownloadableFile) bool {
	picked := pickVersionMatch(candidates, nil)
	if len(picked) != 1 {
		return false
	}
	rivals := 0
	for _, c := range candidates {
		if strings.EqualFold(c.Category, picked[0].Category) {
			rivals++
		}
	}
	return rivals == 1
}

// newUpdateTargetUnavailable builds #505's refusal from what the selection
// knows; ApplyUpdate fills in the mod's identity.
func newUpdateTargetUnavailable(targetVersion string, missing []string, advertised bool, matches []*domain.DownloadableFile) *UpdateTargetUnavailableError {
	candidates := make([]UpdateTargetCandidate, len(matches))
	for i, m := range matches {
		name := m.Name
		if name == "" {
			name = m.FileName
		}
		candidates[i] = UpdateTargetCandidate{ID: m.ID, Name: name, Version: m.Version, Category: m.Category}
	}
	return &UpdateTargetUnavailableError{
		TargetVersion:  targetVersion,
		MissingFileIDs: missing,
		Advertised:     advertised,
		Candidates:     candidates,
	}
}

// guardNoOpUpdateSelection is the defense-in-depth backstop (PR #142 review
// round 2, corrected in round 3): whatever path produced selected, catch a
// selection that provably cannot change anything, so a mis-resolution
// surfaces instead of looping forever.
//
// The no-op test is an ID-SET comparison against what is already installed,
// NOT a version-string comparison. Round 2 used the latter and hard-failed a
// whole legitimate class: internal/source/nexusmods reports an update when
// the mod version moved OR a file was superseded, and in the second case
// (hasFileUpdate && !modVersionNewer) it sets NewVersion to the new FILE's
// own version - routinely the SAME string as the installed one, because the
// author re-uploaded a fixed archive under an unchanged label. Real new
// bytes, identical version string; "effective version == installed version"
// says nothing about it. See
// TestApplyUpdate_FileOnlyUpdate_SameVersionStringApplies.
//
// A selection containing any FileIDReplacements hit is likewise never a
// no-op: the source itself stated those files move, so this never
// second-guesses it.
//
// The repair is ADDITIVE, never wholesale (round 3): only the members
// positively identified as the version being left behind are dropped, and
// the target version's file is added alongside whatever else survives -
// round 2 replaced the entire selection, discarding replacement hits and
// carried-over extras with it.
func guardNoOpUpdateSelection(files []domain.DownloadableFile, targetVersion, installedVersion string, currentFileIDs []string, replacedIDs map[string]bool, selected []*domain.DownloadableFile) ([]*domain.DownloadableFile, error) {
	if targetVersion == "" || installedVersion == "" || len(selected) == 0 {
		return selected, nil
	}
	for _, f := range selected {
		if replacedIDs[f.ID] {
			return selected, nil
		}
	}
	if !sameFileIDSet(selected, currentFileIDs) {
		return selected, nil
	}
	var matches []*domain.DownloadableFile
	for i := range files {
		if files[i].Version == targetVersion {
			matches = append(matches, &files[i])
		}
	}
	if len(matches) == 0 || domain.EffectiveInstalledVersion(targetVersion, selected) != installedVersion {
		return selected, nil
	}

	repaired := make([]*domain.DownloadableFile, 0, len(selected)+1)
	kept := make(map[string]bool, len(selected))
	for _, f := range selected {
		if f.Version == installedVersion {
			continue
		}
		repaired = append(repaired, f)
		kept[f.ID] = true
	}
	added := false
	for _, m := range pickVersionMatch(matches, nil) {
		if kept[m.ID] {
			continue
		}
		repaired = append(repaired, m)
		kept[m.ID] = true
		added = true
	}
	// Two distinct failure shapes deserve distinct remedies (#144): when the
	// repair found nothing to add, the user ALREADY holds every file the
	// source offers under the target version, so the update-side "pick a
	// different file" remedy would be misleading - there is no other file to
	// download. That shape is a source-side labelling problem; the one
	// user action that still resolves it is a reinstall that keeps only the
	// wanted file ('lmm install --file'), which undeploys the stale one and
	// re-stamps the record from what remains. Only when something WAS added
	// (and the effective version still refuses to move) does the update-side
	// reinstall/--file remedy make sense.
	if !added {
		// Make the strong "every file already installed" claim only when it
		// is LOCALLY true (every target-version match among currentFileIDs) -
		// not because resolveUpdateSelection's candidate-consumption
		// invariant implies it. The guard exists to backstop that invariant,
		// so its diagnosis must not assume it (PR #148 Copilot round; the
		// unreachable-today shape is pinned by an in-package test).
		curSet := make(map[string]bool, len(currentFileIDs))
		for _, id := range currentFileIDs {
			curSet[id] = true
		}
		allInstalled := true
		for _, m := range matches {
			if !curSet[m.ID] {
				allInstalled = false
				break
			}
		}
		if allInstalled {
			return nil, fmt.Errorf("update to %q would re-install exactly what is already installed (file ID(s): %s): every file the source offers under %q is already installed - likely a source-side file labelling quirk; if an old file is stale, reinstall keeping only the wanted file with 'lmm install --file'", targetVersion, strings.Join(currentFileIDs, ", "), targetVersion)
		}
		return nil, fmt.Errorf("update to %q would re-install exactly what is already installed (file ID(s): %s): no file upstream advances it - reinstall the mod or use --file to pick one explicitly", targetVersion, strings.Join(currentFileIDs, ", "))
	}
	if domain.EffectiveInstalledVersion(targetVersion, repaired) == installedVersion {
		return nil, fmt.Errorf("update to %q would re-install exactly what is already installed (file ID(s): %s): no file upstream advances it - reinstall the mod or use --file to pick one explicitly", targetVersion, strings.Join(currentFileIDs, ", "))
	}
	return repaired, nil
}

// --- PlanUpdate (v2 Phase 2 Unit I, #289) ---

// UpdatePlan is the pure, displayable result of PlanUpdate: everything the
// pre-extraction CLI's applySingleUpdate (cmd/lmm/update.go) computed inline
// before deciding which of its four branches to render and, for the
// version-bump branch, whether to apply. See PlanUpdate's doc comment for
// the exact mapping.
type UpdatePlan struct {
	// Mod is the installed mod PlanUpdate was asked about, freshly re-read
	// via GetInstalledMod - its GameID/ProfileName double as the plan's
	// implicit "which profile" identity (mirroring InstallPlan's own
	// GameID/Profile fields, just carried on the embedded domain.Mod/
	// InstalledMod instead of duplicated).
	Mod domain.InstalledMod `json:"mod"`
	// ManualOnlyCleared is what the check PlanUpdate ran cleared (#627):
	// the mod, when its source now says it serves it through its API, so
	// `lmm update <id>` can say automatic downloads are available again.
	// The record is gone after that check, so nothing else will say it.
	// Never set by PlanUpdateFrom, which runs no check. omitempty.
	ManualOnlyCleared []ManualOnlyCleared `json:"manual_only_cleared,omitempty"`
	// Locked/LockedVersion mirror the profile ref's lock state, read once -
	// same semantics as domain.Update.Locked/LockedVersion (CheckGameUpdates
	// already stamps these on Update when one exists, but PlanUpdate also
	// needs them when there is no update at all, e.g. the pinned branch's
	// "(also locked)" caveat).
	Locked        bool   `json:"locked"`
	LockedVersion string `json:"locked_version,omitempty"`
	// Pinned reports Mod.UpdatePolicy == domain.UpdatePinned.
	Pinned bool `json:"pinned"`
	// External reports that Mod is an EXTERNAL mod (#269): lmm can REPORT
	// this update but not apply it - Steam applies a Workshop update itself
	// at the next game launch. Refusal carries that sentence, reusing the
	// existing field rather than adding refusal-rendering machinery, and
	// ApplyUpdate returns ExternalModError if called anyway.
	External bool `json:"external,omitzero"`
	// Update is the result of checking (Mod.SourceID, Mod.ID) for an update -
	// nil means CheckGameUpdates found nothing for this mod (up to date, or
	// pinned/filtered before the source was ever queried; a DeployCompile
	// game's merged-pak staleness check can still populate this even for a
	// pinned mod - see CheckGameUpdates - matching applySingleUpdate's own
	// pre-lift precedence exactly: the zero-updates check always ran first).
	Update *domain.Update `json:"update,omitempty"`
	// RecompileNeeded mirrors Update.RecompileNeeded when Update != nil,
	// false otherwise - a convenience so a renderer never needs to nil-check
	// Update just to read this one bit.
	RecompileNeeded bool `json:"recompile_needed"`
	// Changelog is CleanChangelog(Update.Changelog) - empty when Update is
	// nil or carries no changelog.
	Changelog string `json:"changelog,omitempty"`
	// Refusal is LockedRefUnlockOnlyRefusalError's SENTENCE half - the
	// refusal without the ErrModLocked sentinel prefix, exactly as
	// RelinkPlan.Refusal carries it - precomputed whenever Locked &&
	// Update != nil. Since #294 (Ruling 5) cmd/lmm's renderer PRINTS this
	// verbatim for both locked branches (an available update and a needed
	// recompile), in place of the two hand-worded lines it used to
	// compose - one wording for every lock refusal of this KIND in the
	// product. The sentence half, because a verbatim print of the wrapped
	// error stuttered: "mod is locked: Mod One is locked at v1.0 ..."
	// (unit Q review, M1). ApplyUpdate's own error keeps the sentinel, so
	// errors.Is(err, ErrModLocked) is unaffected. The unlock-only variant,
	// because ApplyUpdate refuses on the lock alone regardless of version:
	// moving the lock to the target version leaves it refusing, so naming
	// that remedy would be false guidance (unit Q review, I1).
	Refusal string `json:"refusal,omitempty"`
	// CachePrune is what the prune that follows the update frees (#678):
	// the mod's old cached versions beyond cache.keep_previous_versions.
	// A prediction; the result's CachePruned says what it freed. Absent
	// when it frees nothing.
	CachePrune *CachePruneSummary `json:"cache_prune,omitempty"`
	// ReplacedFiles is the mod's deployed files that were replaced or
	// changed outside lmm (#683): the update keeps them, so the game will
	// not get the new version of those files until they are restored
	// (PlanRestoreReplaced). Additive; absent when there are none, and on a
	// plan whose update its apply refuses (locked, external).
	ReplacedFiles []ReplacedFiles `json:"replaced_files,omitempty"`
	// snapshot is the installed-mod set this plan was computed against
	// (Ruling 5): ApplyUpdate re-derives it under beginOp and returns
	// ErrStalePlan when it no longer matches. Unexported and outside the
	// wire contract, mirroring InstallPlan.snapshot exactly.
	snapshot installedSnapshot `json:"-"`
}

// PlanUpdate computes what "lmm update <mod-id>" would do for (sourceID,
// modID) in profileName - the pure, read-only half of the pre-extraction
// CLI's applySingleUpdate. See UpdatePlan's doc comment for what each field
// means, and the task report for the exact mapping back to
// applySingleUpdate's four branches.
//
// Network reads (CheckGameUpdates, which delegates to the registered
// source's CheckUpdates) are expected; no DB write, filesystem write, hook
// execution, or download ever happens here.
//
// This is CheckGameUpdates-for-one-mod followed by PlanUpdateFrom, so there
// is exactly one place ("no update" aside) that turns a domain.Update into a
// plan - see PlanUpdateFrom's doc comment for why a caller that already has
// an Update (applyBulkUpdate) should call that instead of this.
func (s *Service) PlanUpdate(ctx context.Context, game *domain.Game, profileName, sourceID, modID string) (*UpdatePlan, error) {
	// #462: an update writes into the game directory, which holds the active
	// profile's mods, so it acts for that profile alone.
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbUpdate); err != nil {
		return nil, err
	}
	mod, err := s.GetInstalledMod(ctx, sourceID, modID, game.ID, profileName)
	if err != nil {
		return nil, err
	}

	res, err := s.checkGameUpdates(ctx, game, profileName, []domain.InstalledMod{*mod}, nil, UpdateCheckOptions{}, true)
	if err != nil {
		return nil, fmt.Errorf("failed to check update: %w", err)
	}
	// #539: a mod its source's catalog no longer has is not "up to date" -
	// there is nothing to compare it against.
	if len(res.catalogMissing) > 0 {
		return nil, s.notInCatalog(mod.SourceID, mod.ID, nil)
	}
	if len(res.cleared) > 0 {
		mod.ManualOnly = false // #627: read before the check cleared it
	}
	// #542: an explicit single-mod update ignores a skip - the skip only
	// hides the prompt - and applying it clears the skip.
	updates := slices.Concat(res.updates, res.skipped)
	var plan *UpdatePlan
	if len(updates) == 0 {
		plan, err = s.planUpdateBase(ctx, game, profileName, mod)
	} else {
		plan, err = s.planUpdateFrom(ctx, game, profileName, mod, updates[0])
	}
	if plan != nil {
		plan.ManualOnlyCleared = res.cleared
	}
	return plan, err
}

// PlanUpdateFrom builds the plan for upd - the same UpdatePlan PlanUpdate
// would return for upd.InstalledMod, computed WITHOUT re-invoking
// CheckGameUpdates (#289 review, Important 1). Every field PlanUpdate would
// have derived from a fresh CheckGameUpdates call (Update itself,
// RecompileNeeded, Changelog) is instead read straight off upd - the exact
// value the caller already found and, in applyBulkUpdate's case, already
// printed to the user. Only local reads happen here: the installed-mod row
// (to notice a version/enabled change since upd was found), the profile's
// lock state, and a fresh installedSnapshot for Ruling 5 - no source is ever
// queried, so a bulk apply of N mods never costs more than the batch check
// that already found them, and the plan being applied can never disagree
// with the update the caller printed.
func (s *Service) PlanUpdateFrom(ctx context.Context, game *domain.Game, profileName string, upd domain.Update) (*UpdatePlan, error) {
	// #462: an update writes into the game directory, which holds the active
	// profile's mods, so it acts for that profile alone.
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbUpdate); err != nil {
		return nil, err
	}
	mod, err := s.GetInstalledMod(ctx, upd.InstalledMod.SourceID, upd.InstalledMod.ID, game.ID, profileName)
	if err != nil {
		return nil, err
	}
	return s.planUpdateFrom(ctx, game, profileName, mod, upd)
}

// planUpdateBase builds the fields every UpdatePlan carries regardless of
// whether an Update was found: the Ruling-5 snapshot, Pinned, and
// Locked/LockedVersion (via lockState). PlanUpdate's "no update" branches
// (up to date, pinned) return this directly; planUpdateFrom layers the
// Update-derived fields on top of it.
func (s *Service) planUpdateBase(ctx context.Context, game *domain.Game, profileName string, mod *domain.InstalledMod) (*UpdatePlan, error) {
	// Ruling 5: record the installed set this plan is being computed
	// against, so ApplyUpdate can refuse it once that set has moved on.
	snapshot, err := s.currentInstalledSnapshot(ctx, game.ID, profileName)
	if err != nil {
		return nil, err
	}

	plan := &UpdatePlan{
		Mod:      *mod,
		Pinned:   mod.UpdatePolicy == domain.UpdatePinned,
		External: mod.External,
		snapshot: snapshot,
	}
	if mod.External {
		plan.Refusal = externalReasonFor(mod, ReasonExternalNoUpdate)
	}

	// #97: mirrors applySingleUpdate's own pre-lift profile load - a
	// missing/unreadable profile is treated as unlocked (a lock cannot exist
	// in an unloadable profile).
	locked, lockedVersion, err := s.lockState(ctx, game.ID, profileName, mod.SourceID, mod.ID)
	if err != nil {
		return nil, err
	}
	if locked {
		plan.Locked = true
		plan.LockedVersion = lockedVersion
	}

	return plan, nil
}

// planUpdateFrom layers upd's fields onto planUpdateBase's result - the
// shared tail of PlanUpdate (once it has a domain.Update in hand) and the
// exported PlanUpdateFrom.
func (s *Service) planUpdateFrom(ctx context.Context, game *domain.Game, profileName string, mod *domain.InstalledMod, upd domain.Update) (*UpdatePlan, error) {
	plan, err := s.planUpdateBase(ctx, game, profileName, mod)
	if err != nil {
		return nil, err
	}

	updCopy := upd
	plan.Update = &updCopy
	plan.RecompileNeeded = upd.RecompileNeeded
	plan.Changelog = CleanChangelog(upd.Changelog)
	if plan.Locked {
		// A lock is a user decision about a mod lmm COULD update, so its
		// wording wins over the external one when both apply.
		ref := &domain.ModReference{Version: plan.LockedVersion}
		plan.Refusal = lockedRefUnlockOnlyMessage(mod.Mod, profileName, ref)
	}
	if !plan.Locked && !plan.External {
		if plan.ReplacedFiles, err = s.updatesReplaced(ctx, game, profileName, []domain.Update{upd}); err != nil {
			return nil, err
		}
		plan.CachePrune = s.predictCachePrune(ctx, game, []pruneChange{{
			GameID: game.ID, Profile: profileName, SourceID: mod.SourceID, ModID: mod.ID,
			Version: upd.NewVersion, Previous: mod.Version,
		}})
	}

	return plan, nil
}

// --- ApplyUpdate (Phase 5b Task 3) ---

// UpdateOptions configures ApplyUpdate. Unlike InstallOptions/DeployOptions,
// there is no before_all/after_all hook plumbing at all - applyUpdate never
// ran that pair (see ApplyUpdate's doc comment) - so Force here gates ONLY
// the two before_each hooks (uninstall.before_each for the old version,
// install.before_each for the new one), matching applyUpdate's own
// near-identical Force checks exactly.
type UpdateOptions struct {
	// Hook plumbing, mirroring UninstallOptions/DeployOptions/InstallOptions:
	// ApplyUpdate resolves the game/profile hooks and a HookRunner itself.
	// Force: continue past a failing uninstall.before_each/install.before_each
	// hook (warn instead of fail), matching applyUpdate's own --force gate.
	Force bool
	// SkipHooks: run no hooks even when hooks are configured (the CLI's --no-hooks).
	SkipHooks bool
	// Fomod answers FOMOD installer questions (#614), keyed by
	// domain.ModKey, as InstallOptions.Fomod does. Without an answer, an
	// update installs with the mod's recorded choices; when those no longer
	// fit the new version's installer it refuses with
	// *FomodChoicesRequiredError, nothing written and the download kept. The
	// update BATCH never asks: it skips such a mod (ReasonFomodReanswer).
	Fomod map[string]domain.FomodChoices

	// deferPrune leaves the cache prune after the update to the caller
	// (#678): the update batch prunes every mod it updated once, at its
	// end, rather than once per mod.
	deferPrune bool
	// reset, set only by ApplyReinstall (#689): `lmm update --reset`.
	reset *resetInstall
}

// UpdateStatus classifies the outcome an UpdateApplyResult reports - the
// core-side counterpart of cmd/lmm/update.go's singleUpdateJSON.Status
// strings (v2 Phase 3 Task 2, #301), so a future --json switch (Unit O) can
// emit UpdateApplyResult directly instead of the CLI's own hand-built
// document. The zero value (UpdateUpdated) is never observed on a result
// whose Name is still empty - see UpdateApplyResult's doc comment.
type UpdateStatus int

// The UpdateStatus values classify what an update operation did or would
// do: UpdateUpdated is a completed normal version-bump update,
// UpdateUpToDate found nothing newer, UpdateSkipped covers a locked/refused
// mod (Reason names why), UpdateRecompiled/UpdateRecompileAvailable are the
// applied/dry-run outcomes of a base-pak recompile (#196 - no version
// change, only the compiled artifact is rebuilt), UpdateAvailable is a
// normal update's `--dry-run` outcome, and UpdateRolledBack marks a
// completed ApplyRollback.
const (
	UpdateUpdated UpdateStatus = iota
	UpdateUpToDate
	UpdateSkipped
	UpdateRecompiled
	UpdateRecompileAvailable
	UpdateAvailable
	UpdateRolledBack
)

// updateStatusNames maps each UpdateStatus to its wire name. Keep in
// declaration order.
var updateStatusNames = [...]string{
	UpdateUpdated:            "updated",
	UpdateUpToDate:           "up_to_date",
	UpdateSkipped:            "skipped",
	UpdateRecompiled:         "recompiled",
	UpdateRecompileAvailable: "recompile_available",
	UpdateAvailable:          "available",
	UpdateRolledBack:         "rolled_back",
}

// String returns the status's wire name.
func (s UpdateStatus) String() string {
	if s >= 0 && int(s) < len(updateStatusNames) && updateStatusNames[s] != "" {
		return updateStatusNames[s]
	}
	return fmt.Sprintf("update_status(%d)", int(s))
}

// MarshalText implements encoding.TextMarshaler.
func (s UpdateStatus) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (s *UpdateStatus) UnmarshalText(b []byte) error {
	for i, n := range updateStatusNames {
		if n == string(b) {
			*s = UpdateStatus(i)
			return nil
		}
	}
	return fmt.Errorf("unknown update status %q", b)
}

// UpdateApplyResult reports the outcome of ApplyUpdate. As with
// DeployResult/UninstallResult/SwitchResult/InstallResult, every entry below
// is always recorded - there is no verbosity concept in core.
//
//   - Mod/Name/FromVersion/ToVersion/Changelog/Status identify what was
//     applied - populated together, atomically, once the WHOLE sequence -
//     download, hooks, Replace, and all three DB/profile writes - has
//     succeeded (v2 Phase 3 Task 2, #301: structured replacement for the
//     pre-extraction CLI's single "<name> <old version> → <new version>"
//     joined string). Name stays empty on any failure; ApplyUpdate applies
//     exactly one domain.Update per call (the CLI's own update loop calls
//     it once per mod), so a caller checking "did anything apply" should
//     check Name, not Status (whose zero value, UpdateUpdated, is itself a
//     valid status).
//   - Warnings holds diagnostics applyUpdate printed unconditionally:
//     uninstall.before_each/install.before_each (when forced), and
//     uninstall.after_each/install.after_each hook failures (always
//     non-fatal). Callers should print each entry to stderr,
//     unconditionally, e.g. `fmt.Fprintf(os.Stderr, "Warning: %v\n", w)`.
//   - Notes holds the sole diagnostic applyUpdate only printed under
//     --verbose: a failed SetModLinkMethod, with the historical "Warning: "
//     prefix baked into the text already (matching applyUpdate's exact
//     wording); a caller wanting byte-identical output should print it to
//     stdout ONLY under --verbose, e.g. `fmt.Printf("  %s\n", n)`.
//
// Every entry in both slices is ALSO reported via the event stream at
// the exact point it is appended (UpdateBeforeEachForced/UpdateWarning/
// UpdateNote - see each DeployPhase constant's doc comment), with Detail
// equal to the slice entry verbatim.
//
// On error, the returned result carries any diagnostics accumulated before
// the failure; callers should surface them alongside the error.
type UpdateApplyResult struct {
	Mod         domain.ModReference `json:"mod"`
	Name        string              `json:"name"`
	FromVersion string              `json:"from_version"`
	ToVersion   string              `json:"to_version"`
	Changelog   string              `json:"changelog,omitempty"`
	Status      UpdateStatus        `json:"status"`
	Reason      string              `json:"reason,omitempty"`
	Warnings    []string            `json:"warnings,omitempty"`
	Notes       []string            `json:"notes,omitempty"`
	// ManualOnly marks a batch item skipped because its source will not
	// serve the file through its API (#543): Reason is
	// ReasonManualDownload, and ModURL is the page to fetch it from by hand
	// when the mod has a plain http(s) one. Both omitzero, so every other
	// result document is byte-identical to what it was before.
	ManualOnly bool   `json:"manual_only,omitzero"`
	ModURL     string `json:"mod_url,omitzero"`
	// FomodReanswer marks a batch item skipped because the mod's recorded
	// FOMOD installer choices no longer fit the new version's installer
	// (#614): Reason is ReasonFomodReanswer. The update batch and
	// automatic updates never ask a question; the user answers them and
	// updates the mod on its own. omitzero.
	FomodReanswer bool `json:"fomod_reanswer,omitzero"`
	// FomodChoicesRequired is the question behind a FomodReanswer skip
	// (#615), so a frontend can ask it and send the answers back in
	// UpdateBatchOptions.Fomod (or a single update's UpdateOptions.Fomod).
	// omitempty.
	FomodChoicesRequired *FomodChoicesRequiredError `json:"fomod_choices_required,omitempty"`
	// CachePruned is what the prune after the update removed (#678): the
	// mod's old cached versions beyond cache.keep_previous_versions.
	// Absent when it removed nothing.
	CachePruned *CachePruneSummary `json:"cache_pruned,omitempty"`
	// ReplacedFiles is each mod whose files the flow kept because they were
	// replaced or changed outside lmm (#683): the game still has them, not
	// the mod's own, until they are restored (PlanRestoreReplaced). Its
	// Warnings carry the same, one line per mod. Additive; absent when
	// there are none.
	ReplacedFiles []ReplacedFiles `json:"replaced_files,omitempty"`
}

// ErrModLocked reports an update apply refused because the profile ref is
// locked (#97). Callers branch with errors.Is.
var ErrModLocked = errors.New("mod is locked")

// LockedRefRefusalError builds the ErrModLocked-wrapping refusal a lock
// gate returns when mod's profile ref is locked AND the gate would only have
// proceeded at a different version - install gating (lockedInstallRefusal /
// applyInstallBatchMod) and ApplyRelinkMod's metadata-only --version guard -
// factored into one function specifically so the call sites can never drift
// apart in wording. A gate that refuses on the lock alone takes
// LockedRefUnlockOnlyRefusalError instead (exported since #146 so cmd/lmm
// can reuse the exact same refusal instead of hand-copying it;
// PR #142 Copilot round-4: the prior hand-duplicated
// version named no source/profile in its remedies, so a user running the
// refused operation against a non-active profile, or a mod ID that exists
// under more than one source, would copy-paste a remedy that resolved
// against the wrong target - the active profile / an ambiguous source -
// the same "copy-paste acts on the wrong target" class already fixed for
// verify's sibling-repair warning). Both remedies now carry the mod's
// actual source (-s) and the profile actually holding the lock (-p) -
// modCmd's real, registered flags (cmd/lmm/mod.go: `modCmd.PersistentFlags
// ().StringVarP(&modSource, "source", "s", ...)` /
// `StringVarP(&modProfile, "profile", "p", ...)`), so a copy-pasted remedy
// always resolves against the SAME ref this error is actually about,
// regardless of which profile/source the caller had active.
func LockedRefRefusalError(mod domain.Mod, profileName string, ref *domain.ModReference) error {
	return fmt.Errorf("%w: %s", ErrModLocked, lockedRefRefusalMessage(mod, profileName, ref))
}

// LockedRefUnlockOnlyRefusalError is LockedRefRefusalError's sibling for the
// gates that refuse on ref.Locked ALONE, regardless of version: ApplyUpdate,
// ApplyRollback and ApplyRelinkMod's re-link branch (#146). Moving the lock
// to the target version leaves all three still refusing, so their refusal
// offers only the remedy that works - "unlock with '...' first" - and never
// names 'lmm mod lock' at all (unit Q review, I1: the unified wording named a
// remedy the gate does not honour, which is worse guidance than the
// hand-worded sentences Ruling 5 replaced).
//
// Both constructors go through lockedRefSentence, so Ruling 5's actual
// rationale still holds: one wording per refusal KIND, and the call sites of
// a kind can never drift apart. Use this one when the gate ignores the
// version; use LockedRefRefusalError when the gate compares versions
// (lockedInstallRefusal, applyInstallBatchMod, ApplyRelinkMod's
// metadata-only --version guard), where moving the lock genuinely unblocks
// the operation.
func LockedRefUnlockOnlyRefusalError(mod domain.Mod, profileName string, ref *domain.ModReference) error {
	return fmt.Errorf("%w: %s", ErrModLocked, lockedRefUnlockOnlyMessage(mod, profileName, ref))
}

// lockedRefRefusalMessage is LockedRefRefusalError's human-readable half:
// the refusal sentence WITHOUT the ErrModLocked sentinel prefix. Split out
// (#288) because the BATCH install engine's InstallLockRefusal event carries
// the sentence alone - `lmm install <query>`'s multi-select path has always
// printed it unwrapped, while the dependency path prints the wrapped error -
// and splitting it here is what keeps the two from drifting apart in wording
// the way the four hand-copied refusals LockedRefRefusalError replaced did.
func lockedRefRefusalMessage(mod domain.Mod, profileName string, ref *domain.ModReference) string {
	return lockedRefSentence(mod, profileName, ref, lockedRefRemedyMoveOrUnlock)
}

// lockedRefUnlockOnlyMessage is LockedRefUnlockOnlyRefusalError's sentence
// half, on the same terms as lockedRefRefusalMessage. UpdatePlan.Refusal,
// RollbackPlan.Refusal and RelinkPlan.Refusal all carry THIS - the sentence
// without the sentinel - so cmd/lmm prints plan data verbatim without a
// "mod is locked: mod is locked:" stutter (unit Q review, M1).
func lockedRefUnlockOnlyMessage(mod domain.Mod, profileName string, ref *domain.ModReference) string {
	return lockedRefSentence(mod, profileName, ref, lockedRefRemedyUnlockOnly)
}

// lockedRefRemedy selects which remedy clause lockedRefSentence appends.
type lockedRefRemedy int

const (
	// lockedRefRemedyMoveOrUnlock offers both 'lmm mod lock <version>' and
	// 'lmm mod unlock' - correct only where the gate compares the ref's
	// locked version against a target version.
	lockedRefRemedyMoveOrUnlock lockedRefRemedy = iota
	// lockedRefRemedyUnlockOnly offers only 'lmm mod unlock' - for gates
	// that refuse on the lock alone, where moving it changes nothing.
	lockedRefRemedyUnlockOnly
)

// lockedRefSentence is the ONE builder behind every canonical lock refusal:
// a shared "<name> is locked at v<version> in profile <profile>" head plus
// exactly one of two remedy clauses. Both clauses carry the mod's actual
// source (-s) and the profile actually holding the lock (-p), so a
// copy-pasted remedy always resolves against the SAME ref the refusal is
// about (PR #142 Copilot round-4).
func lockedRefSentence(mod domain.Mod, profileName string, ref *domain.ModReference, remedy lockedRefRemedy) string {
	unlock := fmt.Sprintf("unlock with 'lmm mod unlock -s %s -p %s %s'", mod.SourceID, profileName, mod.ID)
	clause := unlock + " first"
	if remedy == lockedRefRemedyMoveOrUnlock {
		clause = fmt.Sprintf("move the lock with 'lmm mod lock -s %s -p %s %s <version>' or %s",
			mod.SourceID, profileName, mod.ID, unlock)
	}
	// #458: a Workshop item's lock target is a content id, which no
	// sentence prints - the lock is named without it, as every lock line
	// names one.
	if mod.DisplayVersion != "" {
		return fmt.Sprintf("%s is locked in profile %s - %s", mod.Name, profileName, clause)
	}
	return fmt.Sprintf("%s is locked at v%s in profile %s - %s", mod.Name, ref.Version, profileName, clause)
}

// ApplyUpdate applies upd to the installed mod it references
// (upd.InstalledMod), following cmd/lmm/update.go's pre-extraction
// applyUpdate ordering exactly: GetMod (the new version) -> GetModFiles ->
// resolve FileIDReplacements -> download -> hooks ->
// installer.ReplaceForUpdate (Replace at extraction time; it has since
// gained the file-ID transition for #144 item 4's same-version shape) ->
// ApplyModUpdate -> SetModLinkMethod -> UpsertMod. This is a
// behavior-preserving extraction - see the task report for the full mapping.
//
// Progress (#664): UpdateDownloading ticks, ArchiveExtracting per archive,
// UpdateDownloadDone, then commitUpdate's UpdateRunningHook (per hook that
// runs), UpdateInstalling, UpdateRecording and UpdateModUpdated - all under
// the mod's scope, so a renderer can say which step the mod is on until it
// is done.
//
// FileIDReplacements resolution mirrors applyUpdate exactly: each of the
// installed mod's own FileIDs is looked up in upd.FileIDReplacements; a hit
// substitutes the new (superseding) file ID, a miss retains the ORIGINAL id
// verbatim (never silently dropped). Those IDs are then handed to
// selectUpdateDeployFiles, for which they are only a tie-break WITHIN
// upd.NewVersion's own files - see that function's doc comment (#143) for
// why the update path, alone among the flows, cannot let stored IDs
// outrank the target version, and for when its selectDeployFiles
// primary-file fallback (#95) still applies.
//
// A download failure returns immediately - before any hook runs, before
// Replace, before any DB/profile write - so the old version is left
// deployed and every row untouched, matching applyUpdate's own bare early
// return. Installer.Replace never touches the cache (only the game
// directory and deployed-file tracking - see installer.go), so the OLD
// version's cache entry always survives an update; ApplyModUpdate records
// PreviousVersion/PreviousFileIDs before overwriting version/FileIDs - both
// preconditions `lmm update rollback` (doUpdateRollback, NOT extracted by
// this task - see the task report) depends on.
//
// Hook failure semantics mirror applyUpdate's own two, independently
// Force-gated before_each hooks (uninstall.before_each for the OLD mod,
// install.before_each for the NEW mod: fatal unless Force is set, in which
// case a Warning is recorded and the update proceeds) and its two always-
// non-fatal after_each hooks (uninstall.after_each, install.after_each -
// both recorded as Warnings regardless of Force, printed immediately after
// Replace, well before the DB/profile writes below - see UpdateWarning's
// doc comment).
//
// A failure to write ApplyModUpdate or UpsertMod triggers the same
// best-effort compensating actions applyUpdate itself performed (a reverse
// Installer.ReplaceForUpdate - the file-ID transition reversed - to restore
// the old deployment, plus - for UpsertMod - a RollbackModVersion to undo
// the DB version swap first); a failure to write
// SetModLinkMethod is NOT rolled back, matching applyUpdate exactly (it only
// ever produced a --verbose-gated Note).
//
// sink may be nil. On error, the returned result carries any
// diagnostics accumulated before the failure - callers should surface them
// alongside the error (see UpdateApplyResult's doc comment).
func (s *Service) ApplyUpdate(ctx context.Context, game *domain.Game, plan *UpdatePlan, opts UpdateOptions, sink EventSink) (*UpdateApplyResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &UpdateApplyResult{}, err
	}
	defer release()
	return s.applyUpdate(ctx, game, plan, opts, sink)
}

func (s *Service) applyUpdate(ctx context.Context, game *domain.Game, plan *UpdatePlan, opts UpdateOptions, sink EventSink) (*UpdateApplyResult, error) {
	result := &UpdateApplyResult{}
	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}

	// Ruling 5: the plan is a contract about a world that may have moved.
	// First statement inside the op (ApplyUpdate took beginOp just above),
	// before any lock check, hook, or side effect - a stale plan is refused
	// having changed nothing at all, mirroring applyInstall's own placement.
	if err := s.requireActiveProfile(ctx, game.ID, plan.Mod.ProfileName, VerbUpdate); err != nil {
		return result, err
	}
	if err := s.checkPlanFresh(ctx, plan.Mod.GameID, plan.Mod.ProfileName, plan.snapshot); err != nil {
		return result, err
	}
	// #269: lmm can report a Workshop item's update but never apply one -
	// Steam does that itself. Refused before any hook or download, so the
	// caller is left exactly as it was.
	if err := refuseExternal("update", &plan.Mod, ReasonExternalNoUpdate); err != nil {
		return result, err
	}
	if plan.Update == nil {
		return result, fmt.Errorf("update plan has no update to apply")
	}
	profileName := plan.Mod.ProfileName
	upd := *plan.Update

	// #350's opt-in auto-snapshot: after the freshness and plan checks
	// (neither of which mutates anything), before the first download. Off
	// by default; a failure is a warning, never a refusal.
	// Both are recorded, not one or the other - see applyDeploy's own call
	// and prependWarning/prependSnapshotNote, which no-op on "".
	autoName, autoWarn := s.autoSnapshot(ctx, game, profileName, OpUpdate)
	result.Warnings = prependWarning(result.Warnings, autoWarn)
	result.Notes = prependSnapshotNote(result.Notes, autoName)

	// #286 review (Important 1): resolved before the download loop below,
	// applyUpdate's first mutation - mirroring every other flow
	// (uninstallMod/deployProfile/purgeProfile/applyInstall/applyRollback
	// all resolve hooks before their own first mutation).
	hooks, err := s.resolvedHooks(ctx, game, profileName)
	if err != nil {
		return result, err
	}
	runner, err := s.hookRunner(ctx)
	if err != nil {
		return result, err
	}
	hookCtx := hookContextFor(game)

	mod := upd.InstalledMod // local, addressable copy - distinct from upd.InstalledMod
	newVersion := upd.NewVersion
	scope := Scope{Op: OpUpdate, ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}}

	// #97: a locked ref refuses update-apply entirely - the lock's whole
	// contract. Checked before any network or hook side effect.
	if err := s.refuseLockedUpdate(ctx, game, profileName, &mod); err != nil {
		return result, err
	}

	newMod, err := s.GetMod(ctx, mod.SourceID, game.ID, mod.ID)
	if err != nil {
		return result, fmt.Errorf("fetching new version: %w", err)
	}
	// #607: the new version deploys where the old one did - the row's
	// stated type is the mod's, not the version's.
	newMod.ModType = mod.ModType

	// #676: an update is the moment the mod changed, and its new version's
	// files must be the source's own - never a stored list from before.
	files, err := s.GetModFiles(withFreshFileLists(ctx), game, mod.SourceID, newMod)
	if err != nil {
		return result, fmt.Errorf("getting mod files: %w", err)
	}
	if len(files) == 0 {
		return result, fmt.Errorf("no downloadable files available")
	}

	// replacedIDs records which of the resulting IDs came from an actual
	// FileIDReplacements HIT, so selectUpdateDeployFiles can treat those as
	// authoritative per-file rather than inferring anything from the map's
	// mere presence (a partial map is the norm - see its doc comment).
	effectiveFileIDs := mod.FileIDs
	var replacedIDs map[string]bool
	if len(upd.FileIDReplacements) > 0 {
		effectiveFileIDs = make([]string, len(mod.FileIDs))
		replacedIDs = make(map[string]bool, len(upd.FileIDReplacements))
		for i, fid := range mod.FileIDs {
			if newID, ok := upd.FileIDReplacements[fid]; ok {
				effectiveFileIDs[i] = newID
				replacedIDs[newID] = true
			} else {
				effectiveFileIDs[i] = fid
			}
		}
	}
	// #662: installed ids holding copies of one main file at different
	// versions heal before the update reads them, so a stale copy is not
	// carried over as an "unchanged extra" beside the new one. Only copies
	// are dropped (domain.SameFile): a main file that is a separate
	// component at another version is a file the mod uses, and an update -
	// an automatic one included - never drops it. A collection's mod keeps
	// the curator's files. The update's plan resolves no files, so the
	// heal is said here.
	currentFileIDs := mod.FileIDs
	if recorded := s.recordedRef(ctx, game.ID, profileName, mod.SourceID, mod.ID); recorded == nil || !recorded.FromCollection {
		if heal := healStoredMains(storedFilesFound(files, mod.FileIDs), mod.Version); heal != nil && len(heal.Dropped) > 0 {
			heal.SourceID, heal.ModID, heal.Name = mod.SourceID, mod.ID, mod.Name
			dropped := droppedIDs(heal)
			var cur, eff []string
			for i, id := range mod.FileIDs {
				if dropped[id] {
					continue
				}
				cur = append(cur, id)
				eff = append(eff, effectiveFileIDs[i])
			}
			currentFileIDs, effectiveFileIDs = cur, eff
			msg := heal.Sentence()
			result.Warnings = append(result.Warnings, msg)
			emit(WarningEvent{Scope: scope, Phase: UpdateWarning, Message: msg})
		}
	}
	filesToDownload, selectionWarnings, err := selectUpdateDeployFiles(files, newVersion, mod.Version, currentFileIDs, effectiveFileIDs, replacedIDs)
	var unavailable *UpdateTargetUnavailableError
	if errors.As(err, &unavailable) {
		unavailable.SourceID, unavailable.ModID, unavailable.ModName, unavailable.Profile = mod.SourceID, mod.ID, mod.Name, profileName
		return result, unavailable
	}
	if err != nil {
		return result, fmt.Errorf("selecting files to download: %w", err)
	}
	for _, w := range selectionWarnings {
		result.Warnings = append(result.Warnings, w)
		emit(WarningEvent{Scope: scope, Phase: UpdateWarning, Message: w})
	}

	// #96/#94: record what is actually being installed, not the mod-level
	// NewVersion - update-apply was the last recording flow stamping the
	// mod-level string verbatim, which made verify's version-record check
	// flag freshly-updated mods whose file version differs from the mod
	// version. effectiveVersion keys the cache (via newMod.Version), the DB
	// row, and the profile ref below, matching every install flow.
	//
	// #662: a main file at the target version names it, so a separate
	// component kept at its own version (Textures 1.0 beside Core 1.3)
	// never becomes the version the mod records.
	effectiveVersion := domain.EffectiveInstalledVersion(newVersion, filesToDownload)
	if slices.ContainsFunc(filesToDownload, func(f *domain.DownloadableFile) bool { return isVersionedMain(f) && f.Version == newVersion }) {
		effectiveVersion = newVersion
	}
	newMod.Version = effectiveVersion

	var downloadedFileIDs []string
	var checksums []fileChecksum // #372 - saved after applyModUpdate below
	// #614: a FOMOD mod's new version installs with this run's answers,
	// else its recorded choices; the tree they resolve to is the new
	// variant, and its choices (with the new installer's config hash) are
	// recorded.
	recorded := s.recordedRef(ctx, game.ID, profileName, mod.SourceID, mod.ID)
	fx := s.fomodInputFor(ctx, game, profileName, recorded, mod.SourceID, mod.ID, opts.Fomod)
	// #634: a mod recorded per file replays each old file's choices on the
	// new file that replaces it.
	pairs := pairUpdateFiles(mod.FileIDs, files, filesToDownload, upd.FileIDReplacements)
	fx.fileChoices = remapFomodFiles(fx.fileChoices, pairs)
	// The new files layer in the order the hint gave the files they replace.
	fx.orderHint = remapFileOrder(fx.orderHint, pairs)
	fx.fileIDs = make([]string, len(filesToDownload))
	for i, f := range filesToDownload {
		fx.fileIDs[i] = f.ID
	}
	// #689: an update that resets the installation answers the installer as a first install does.
	opts.reset.answerFirst(&fx)
	// progressFor is file i's sink. The files are acquired one after
	// another, each downloaded and then extracted, so each tick and each
	// extracting step says which file it is (#664) - a renderer measuring
	// the download from its percent alone would otherwise start over at
	// the second file.
	progressFor := func(i int) EventSink {
		at := FilePosition{FileIndex: i + 1, FileTotal: len(filesToDownload)}
		return func(e Event) {
			if forwardFetchStep(e, scope, func(fe Event) {
				if step, ok := fe.(StepEvent); ok && step.Phase == ArchiveExtracting {
					step.FilePosition = at
					fe = step
				}
				emit(fe)
			}) {
				return
			}
			d, ok := e.(DownloadEvent)
			if !ok || d.TotalBytes <= 0 {
				return
			}
			emit(DownloadEvent{Scope: scope, Phase: UpdateDownloading, Percent: d.Percent, FilePosition: at})
		}
	}
	newMod.Variant = ""
	results, resolved, err := s.downloadModFiles(ctx, s.GetGameCache(game), mod.SourceID, game, newMod, filesToDownload, fx,
		// #639: the new files commit to the entry that is exactly their
		// tree - never layered onto the old set's at the same version,
		// which the old row (and any other profile's) still names.
		modFileHooks{sink: func(i int, _ *domain.DownloadableFile) EventSink { return progressFor(i) }, checkCtx: true, fileSet: true})
	if err != nil {
		if cerr := ctx.Err(); cerr != nil && errors.Is(err, cerr) {
			return result, err
		}
		return result, fmt.Errorf("downloading update: %w", err)
	}
	for i, file := range filesToDownload {
		checksums = appendChecksum(checksums, file.ID, results[i])
		downloadedFileIDs = append(downloadedFileIDs, file.ID)
	}
	emit(StepEvent{Scope: scope, Phase: UpdateDownloadDone})

	err = s.commitUpdate(ctx, game, profileName, updateCommit{
		mod:       mod,
		newMod:    newMod,
		fileIDs:   downloadedFileIDs,
		checksums: checksums,
		changelog: upd.Changelog,
		scope:     scope,
		hooks:     hooks,
		runner:    runner,
		hookCtx:   hookCtx,
		fomod:     resolved,
		byUser:    mod.UpdatePolicy != domain.UpdateAuto,
	}, opts, result, emit)
	return result, err
}

// updateCommit is everything commitUpdate needs once the new version's files
// are in the cache: ApplyUpdate gets there by downloading them, and
// ApplyUpdateFromArchive (#530) by ingesting the archive the user fetched by
// hand. From that point on the two flows are one.
type updateCommit struct {
	// mod is the installed row being updated, as it stands before the update.
	mod domain.InstalledMod
	// newMod is the new version - cached under newMod.Version, which is the
	// version the DB row and the profile ref record.
	newMod *domain.Mod
	// fileIDs is the new file set, recorded on the row and the ref.
	fileIDs []string
	// checksums are the new files' checksums (#372, #514).
	checksums []fileChecksum
	// changelog rides into the result verbatim.
	changelog string
	scope     Scope
	hooks     *ResolvedHooks
	runner    *HookRunner
	hookCtx   HookContext
	// fomod is the new version's FOMOD resolve outcome (#614), recorded on
	// the profile ref; nil when it is not an installer.
	fomod *fomodResolved
	// byUser is a version the user chose for this mod (#613): an update
	// from a file, or an update of a mod not on the auto policy. It clears
	// the ref's from_collection marker. An update the auto policy drives -
	// the curator's "latest", or the user's own auto setting - keeps it:
	// following the newest file is what that policy already asked for.
	byUser bool
	// commitEntry, when set, puts the new files in the cache (#644: an
	// update from a file's staged tree). It runs after the before_each
	// hooks, the last refusal, and right before the Replace that reads
	// the entry - so a refused update changes no cache entry.
	commitEntry func() error
}

// commitUpdate is the update flow from "the new files are cached" to the
// end: the before_each hooks, the Replace over the old deployment, the
// after_each hooks, the DB version swap (which records previous_version and
// previous_file_ids for rollback), the checksums, the link method, the
// profile ref, and the merged-pak sync - with ApplyUpdate's compensations on
// a failed DB or profile write. On success it fills result's identity
// fields; on error result keeps whatever diagnostics it gathered. Each of
// those steps is reported as it starts (#664: UpdateRunningHook,
// UpdateInstalling, UpdateRecording), and UpdateModUpdated once all are
// done, for both ApplyUpdate and ApplyUpdateFromArchive.
func (s *Service) commitUpdate(ctx context.Context, game *domain.Game, profileName string, c updateCommit, opts UpdateOptions, result *UpdateApplyResult, emit func(Event)) error {
	mod, newMod, scope := c.mod, c.newMod, c.scope
	hooks, runner, hookCtx := c.hooks, c.runner, c.hookCtx
	downloadedFileIDs, checksums, effectiveVersion := c.fileIDs, c.checksums, newMod.Version

	// Task 6 item d (cancel-then-drain): checked between the step that
	// cached the new files (a download, or #530's archive ingest) and the
	// hook/deploy (Replace) steps below, at minimum - a cancelled ctx aborts
	// here, before running any before_each hook or touching the deployed
	// files, leaving the OLD version fully deployed and untouched (the
	// partial-result convention - see ApplyUpdate's doc comment).
	if err := ctx.Err(); err != nil {
		return err
	}

	// #664: each hook that will actually run is a step of its own - a
	// user's script can take as long as it likes.
	runUpdateHook := func(name, command string) error {
		if !opts.SkipHooks && runner != nil && command != "" {
			emit(StepEvent{Scope: scope, Phase: UpdateRunningHook, Detail: name})
		}
		return runHook(ctx, opts.SkipHooks, runner, &hookCtx, name, command)
	}

	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = mod.ID, mod.Name, mod.Version
	if err := runUpdateHook("uninstall.before_each", hooks.GetUninstallBeforeEach()); err != nil {
		if !opts.Force {
			return fmt.Errorf("uninstall.before_each hook failed: %w", err)
		}
		msg := fmt.Sprintf("uninstall.before_each hook failed (forced): %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(HookEvent{Scope: scope, Phase: UpdateBeforeEachForced, Stage: "uninstall.before_each", Detail: msg})
	}

	linkMethod, err := s.GetEffectiveLinkMethod(ctx, game, profileName)
	if err != nil {
		return err
	}
	installer := s.newInstallerWithLinker(game, s.getLinker(linkMethod))
	installer.editsSetAside = opts.reset != nil

	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = newMod.ID, newMod.Name, newMod.Version
	if err := runUpdateHook("install.before_each", hooks.GetInstallBeforeEach()); err != nil {
		if !opts.Force {
			return fmt.Errorf("install.before_each hook failed: %w", err)
		}
		msg := fmt.Sprintf("install.before_each hook failed (forced): %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(HookEvent{Scope: scope, Phase: UpdateBeforeEachForced, Stage: "install.before_each", Detail: msg})
	}

	// #144 item 4: the mod's file-ID transition (installed set -> downloaded
	// set) rides along so the degenerate same-version shape - old and new
	// files sharing ONE version-keyed cache dir, where the plain union
	// replace could never undeploy a superseded file's members - can narrow
	// the deploy set to what the new IDs actually own. The compensation
	// paths below pass the transition REVERSED: an update that failed to
	// commit must restore the old IDs' members and remove the uncommitted
	// new file's sole members, not leave both deployed. See
	// Installer.ReplaceForUpdate / resolveSharedDirUpdate.
	emit(StepEvent{Scope: scope, Phase: UpdateInstalling})
	if c.commitEntry != nil {
		if err := c.commitEntry(); err != nil {
			return err
		}
	}
	// #689: an update-and-reset's leftovers go right before the old files are
	// replaced.
	if err := opts.reset.setAsideNow(ctx); err != nil {
		return err
	}
	if err := installer.ReplaceForUpdate(ctx, game, &mod.Mod, newMod, profileName, mod.FileIDs, downloadedFileIDs); err != nil {
		return fmt.Errorf("deploying update: %w", err)
	}
	// #702: what no file in the game shows is set aside rather than left in
	// a version nothing uses.
	if kept, err := s.setAsideLeft(ctx, game, modCacheKey(game.ID, mod.Mod)); kept != "" || err != nil {
		if err != nil {
			kept = fmt.Sprintf("%v; they are still in lmm's cached copy of %s", err, mod.Version)
		}
		result.Warnings = append(result.Warnings, kept)
		emit(WarningEvent{Scope: scope, Phase: UpdateWarning, Message: kept})
	}

	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = mod.ID, mod.Name, mod.Version
	if err := runUpdateHook("uninstall.after_each", hooks.GetUninstallAfterEach()); err != nil {
		msg := fmt.Sprintf("uninstall.after_each hook failed: %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: scope, Phase: UpdateWarning, Message: msg})
	}
	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = newMod.ID, newMod.Name, newMod.Version
	if err := runUpdateHook("install.after_each", hooks.GetInstallAfterEach()); err != nil {
		msg := fmt.Sprintf("install.after_each hook failed: %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: scope, Phase: UpdateWarning, Message: msg})
	}

	emit(StepEvent{Scope: scope, Phase: UpdateRecording})

	// #614: the choices the replaced version was installed with become
	// previous_fomod, in the same transaction as previous_version, so a
	// rollback restores them with it.
	var replacedFomod domain.FomodRecord
	if prev := s.recordedRef(ctx, game.ID, profileName, mod.SourceID, mod.ID); prev != nil {
		replacedFomod = prev.FomodRecord()
	}
	if err := s.applyModUpdate(ctx, mod.SourceID, mod.ID, game.ID, profileName, effectiveVersion, newMod.Variant, replacedFomod, downloadedFileIDs); err != nil {
		// recovery must not inherit the caller's cancellation (v2 Phase 1 Task 3 C1 class)
		if rerr := installer.ReplaceForUpdate(context.WithoutCancel(ctx), game, newMod, &mod.Mod, profileName, downloadedFileIDs, mod.FileIDs); rerr != nil {
			s.logger().Warn("rollback after failed install also failed", "step", "replace_for_update", "err", rerr)
		}
		return fmt.Errorf("updating database: %w", err)
	}

	// #592: the new version's source category name, when it has one the row
	// does not - applyModUpdate writes only the version columns. Best-effort:
	// the update has already landed, and a display name must not undo it.
	if newMod.CategoryName != "" && newMod.CategoryName != mod.CategoryName {
		if err := s.db.SetModCategoryName(ctx, mod.SourceID, mod.ID, game.ID, profileName, newMod.CategoryName); err != nil {
			s.logger().Debug("recording category name", "mod", domain.ModKey(mod.SourceID, mod.ID), "err", err)
		}
	}

	// #372: applyModUpdate has just rewritten the installed_mod_files rows,
	// so this is the first moment the checksums have somewhere to live.
	for _, msg := range s.recordFileChecksums(ctx, mod.SourceID, mod.ID, game.ID, profileName, checksums) {
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: scope, Phase: UpdateWarning, Message: msg})
	}

	if err := s.setModLinkMethod(ctx, mod.SourceID, mod.ID, game.ID, profileName, linkMethod); err != nil {
		msg := fmt.Sprintf("Warning: could not update link method: %v", err)
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: scope, Phase: UpdateNote, Detail: msg})
	}

	pm := s.NewProfileManager()
	modRef := domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: effectiveVersion, FileIDs: downloadedFileIDs}
	fomodRec := fomodRecordOf(c.fomod)
	upsert := pm.upsertMod
	if c.byUser {
		upsert = pm.upsertModByUser
	}
	if err := upsert(ctx, game.ID, profileName, modRef, fomodRec); err != nil {
		// recovery must not inherit the caller's cancellation (v2 Phase 1 Task 3 C1 class)
		rctx := context.WithoutCancel(ctx)
		// The swap makes the version this update installed the rollback
		// target, so its previous_fomod must be THAT version's choices
		// (#614 review): the ones it resolved to, none for a plain tree, or
		// - nothing re-resolved - the recorded ones it was installed with.
		installedFomod := replacedFomod
		switch fomodRec.op {
		case fomodSet:
			installedFomod = fomodRec.rec
		case fomodClear:
			installedFomod = domain.FomodRecord{}
		}
		if _, rerr := s.rollbackModVersion(rctx, mod.SourceID, mod.ID, game.ID, profileName, installedFomod); rerr != nil {
			s.logger().Warn("rollback after failed install also failed", "step", "rollback_mod_version", "err", rerr)
		}
		if rerr := installer.ReplaceForUpdate(rctx, game, newMod, &mod.Mod, profileName, downloadedFileIDs, mod.FileIDs); rerr != nil {
			s.logger().Warn("rollback after failed install also failed", "step", "replace_for_update", "err", rerr)
		}
		return fmt.Errorf("updating profile: %w", err)
	}
	// #689: the new version is recorded and deployed; nothing after this
	// undoes it, so the leftovers stay set aside.
	opts.reset.commit()

	result.Mod = modRef
	result.Name = mod.Name
	result.FromVersion = mod.Version
	result.ToVersion = effectiveVersion
	result.Changelog = c.changelog
	result.Status = UpdateUpdated

	// Review finding 5: an update deploys over whatever is at the path, so
	// a capture it could not take is reported here, on the same channel.
	s.takeCaptureWarnings(game.ID, OpUpdate, UpdateWarning, &result.Warnings, emit)
	result.ReplacedFiles = s.takeReplacedFiles(game.ID)

	// #197 postsmoke fix: also emit UpdateWarning - appending to
	// result.Warnings alone is not loud enough, since applyUpdate
	// (cmd/lmm/update.go) discards ApplyUpdate's result entirely
	// (`_, err := ...`) and drives its console output purely from live
	// progress events, exactly the plumbing gap the ApplyInstall fix
	// closed for install.
	if syncWarnings, syncErr := s.syncMergedPak(ctx, game, profileName); syncErr != nil {
		msg := fmt.Sprintf("syncing merged pak: %v", syncErr)
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: Scope{Op: OpUpdate}, Phase: UpdateWarning, Message: msg})
	} else {
		for _, w := range syncWarnings {
			result.Warnings = append(result.Warnings, w)
			emit(WarningEvent{Scope: Scope{Op: OpUpdate}, Phase: UpdateWarning, Message: w})
		}
	}

	// #678: the update is done; its mod's old versions beyond the setting
	// go. Never fatal. A batch prunes once, at its end.
	if !opts.deferPrune {
		pruned, pruneWarnings := s.pruneAfterFlow(ctx, game, []domain.ModReference{{SourceID: newMod.SourceID, ModID: newMod.ID}}, Scope{Op: OpUpdate}, EventSink(emit))
		result.CachePruned = pruned
		result.Warnings = append(result.Warnings, pruneWarnings...)
	}

	emit(ModEvent{Scope: scope, Phase: UpdateModUpdated, Version: effectiveVersion})
	return nil
}

// pairUpdateFiles pairs each file an update replaces (oldIDs, the row's
// file ids) with the new file replacing it (#634), for a mod recorded per
// file: a file kept as it was is its own pair; else the source's own
// replacement; else, when one file is replaced by one file, that file;
// else the one new file with the old file's name (pool is the source's
// whole listing, old files included where it still lists them), or else
// with its category. Each new file pairs at most once, and an old file
// with no confident pair has none - its installer then asks, rather than
// replay one file's choices on another file's installer.
func pairUpdateFiles(oldIDs []string, pool []domain.DownloadableFile, newFiles []*domain.DownloadableFile, replacements map[string]string) map[string]string {
	pairs := map[string]string{}
	taken := map[string]bool{}
	isNew := make(map[string]*domain.DownloadableFile, len(newFiles))
	for _, f := range newFiles {
		isNew[f.ID] = f
	}
	pair := func(old, to string) {
		pairs[old], taken[to] = to, true
	}
	for _, old := range oldIDs {
		if isNew[old] != nil {
			pair(old, old)
		}
	}
	for _, old := range oldIDs {
		if to, ok := replacements[old]; ok && pairs[old] == "" && isNew[to] != nil && !taken[to] {
			pair(old, to)
		}
	}
	if len(oldIDs) == 1 && len(newFiles) == 1 && pairs[oldIDs[0]] == "" && !taken[newFiles[0].ID] {
		pair(oldIDs[0], newFiles[0].ID)
	}
	known := make(map[string]*domain.DownloadableFile, len(pool))
	for i := range pool {
		known[pool[i].ID] = &pool[i]
	}
	// unique is the one untaken new file whose key matches want, if exactly
	// one does, and exactly one unpaired old file has that key.
	unique := func(key func(*domain.DownloadableFile) string, want string) string {
		if want == "" {
			return ""
		}
		olds := 0
		for _, old := range oldIDs {
			if f := known[old]; f != nil && pairs[old] == "" && key(f) == want {
				olds++
			}
		}
		var found string
		for _, f := range newFiles {
			if taken[f.ID] || key(f) != want {
				continue
			}
			if found != "" {
				return ""
			}
			found = f.ID
		}
		if olds != 1 {
			return ""
		}
		return found
	}
	name := func(f *domain.DownloadableFile) string { return strings.ToLower(strings.TrimSpace(f.Name)) }
	category := func(f *domain.DownloadableFile) string { return strings.ToUpper(strings.TrimSpace(f.Category)) }
	for _, key := range []func(*domain.DownloadableFile) string{name, category} {
		for _, old := range oldIDs {
			f := known[old]
			if pairs[old] != "" || f == nil {
				continue
			}
			if to := unique(key, key(f)); to != "" {
				pair(old, to)
			}
		}
	}
	return pairs
}

// remapFomodFiles carries a per-file FOMOD record (#634) across an update:
// each old file's choices go to the new file pairs names for it. A
// recording with no pair is dropped, so that file's installer asks. The
// choices are replayed, so a new installer they no longer fit asks too
// (FomodReasonStale).
func remapFomodFiles(rec domain.FomodFiles, pairs map[string]string) domain.FomodFiles {
	if rec.IsZero() {
		return rec
	}
	out := domain.FomodFiles{}
	for old, c := range rec {
		if to, ok := pairs[old]; ok && !c.IsZero() {
			out[to] = c
		}
	}
	return out
}

// remapFileOrder carries a per-file record's layer-order hint (#634)
// across an update, each old file's place going to its pair. A hint left
// naming fewer than two paired files orders nothing among them, and what
// is left of it would only move its one file ahead of the rest - turning
// "patch before main" into "main before everything" - so it is dropped,
// and the files layer by id.
func remapFileOrder(order []string, pairs map[string]string) []string {
	var out []string
	for _, old := range order {
		if to, ok := pairs[old]; ok && !slices.Contains(out, to) {
			out = append(out, to)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}
