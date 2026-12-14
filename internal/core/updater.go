package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
)

// Updater checks for and applies mod updates
type Updater struct {
	registry *source.Registry
	// checks keeps the per-mod check record (#672, mod_checks.go); nil
	// keeps none, and every mod is checked in full.
	checks modCheckStore
}

// NewUpdater creates a new updater
func NewUpdater(registry *source.Registry) *Updater {
	return &Updater{
		registry: registry,
	}
}

// CheckUpdates checks for available updates for installed mods. game supplies
// the source-ID mapping: installed rows persist the lmm game ID, but sources
// like NexusMods address games by their own domain, so each source's batch is
// translated via game.SourceIDs before the call (empty mapping = keep the lmm
// id, matching the search-side semantics in Service.SearchMods/GetMod). sink
// receives an UpdateCheckEvent per mod from sources that implement
// source.UpdateProgressReporter (nexusmods, curseforge); a nil sink, or a
// source without the optional interface, emits nothing.
//
// A mod its source's catalog no longer has (#539: the source answered a
// per-mod source.ModNotFoundError) is neither an update nor a failed check:
// it is left out of both, and the rest of that source's check stands.
// checkUpdates is the variant that also names those mods.
func (u *Updater) CheckUpdates(ctx context.Context, game *domain.Game, installed []domain.InstalledMod, sink EventSink, opts UpdateCheckOptions) ([]domain.Update, error) {
	updates, _, _, err := u.checkUpdates(ctx, game, installed, sink, opts)
	return updates, err
}

// checkUpdates is CheckUpdates, also returning the installed mods their
// source's catalog no longer has, in installed order, and how many mods
// were answered from their check record because their source said they
// had not changed (#672).
func (u *Updater) checkUpdates(ctx context.Context, game *domain.Game, installed []domain.InstalledMod, sink EventSink, opts UpdateCheckOptions) ([]domain.Update, []CatalogModRef, int, error) {
	var checkable []domain.InstalledMod
	for _, mod := range installed {
		if UpdateCheckable(mod) {
			checkable = append(checkable, mod)
		}
	}

	if len(checkable) == 0 {
		return nil, nil, 0, nil
	}
	// #672: a mod its source says has not changed since lmm last checked
	// it is answered from that check's record, unless the caller asked to
	// refresh.
	var checks *modChecks
	if u.checks != nil && game != nil && !opts.Refresh {
		checks = &modChecks{store: u.checks, gameID: game.ID}
	}
	unchangedTotal := 0

	// Group mods by source
	bySource := make(map[string][]domain.InstalledMod)
	for _, mod := range checkable {
		bySource[mod.SourceID] = append(bySource[mod.SourceID], mod)
	}

	var allUpdates []domain.Update
	var checkErrs []error
	// catalogMissing is keyed by domain.ModKey: the mods a source answered
	// "not in my catalog" for (#539), reported in installed order below.
	catalogMissing := make(map[string]bool)

	// GlobalIndex/GlobalTotal (Ruling 6, #283) span every source's batch, so
	// a two-source run reports 1/5..5/5 instead of the per-source Index/Total
	// restarting at 1 for the second source. globalOffset is reserved for
	// each source's batch up front, before that source's own success/failure
	// is known, so the running total stays the sum of every batch size
	// regardless of which sources actually report progress or error out.
	//
	// The reservation is unconditional, so a source that emits NO event
	// leaves its slice of 1..N unpopulated - the printed sequence has a
	// hole. Two causes, and the second is the common one offline: a source
	// whose registry lookup or check fails, and a source that simply does
	// not implement source.UpdateProgressReporter (only nexusmods and
	// curseforge do, so an all-directory-source run prints no counter line
	// at all). What IS guaranteed: each source's ticks occupy a fixed,
	// non-overlapping, ascending slice of 1..N; N is the total checkable
	// count regardless of failures; and each source's GlobalIndex-Index
	// offset is constant across its batch. Anything stronger would have to
	// defer the reservation until a source's first event, which would make
	// the numbers depend on map-iteration order (unit Q review, parked
	// item 2).
	globalTotal := len(checkable)
	globalOffset := 0

	// Check each source
	for sourceID, mods := range bySource {
		select {
		case <-ctx.Done():
			return allUpdates, nil, unchangedTotal, ctx.Err()
		default:
		}

		batchOffset := globalOffset
		globalOffset += len(mods)

		src, err := u.registry.Get(sourceID)
		if err != nil {
			checkErrs = append(checkErrs, fmt.Errorf("source %s: %w", sourceID, err))
			continue
		}

		// #544: the source may offer this game only the files it accepts.
		ctx := source.WithGame(ctx, game)
		if game != nil {
			if mappedID, ok := game.SourceIDs[sourceID]; ok && mappedID != "" {
				translated := make([]domain.InstalledMod, len(mods))
				copy(translated, mods)
				for i := range translated {
					translated[i].GameID = mappedID
				}
				mods = translated
			}
		}

		var progress source.UpdateProgressFunc
		batchTotal := len(mods)
		if sink != nil {
			progress = func(n, _ int, name string) {
				sink(UpdateCheckEvent{
					Scope: Scope{Op: OpUpdateCheck, ModName: name, Index: n, Total: batchTotal}, SourceID: sourceID,
					GlobalIndex: batchOffset + n, GlobalTotal: globalTotal,
				})
			}
		}

		// #672: the mods the record answers come first, each still ticked,
		// and the source sees only the rest - its ticks after them.
		started := time.Now()
		answered, unchanged, rest := checks.answerUpdates(ctx, src, sourceID, mods)
		unchangedTotal += len(unchanged)
		allUpdates = append(allUpdates, answered...)
		if progress != nil && len(unchanged) > 0 {
			for i, mod := range unchanged {
				progress(i+1, batchTotal, mod.Name)
			}
			base, skip := progress, len(unchanged)
			progress = func(n, total int, name string) { base(skip+n, total, name) }
		}
		if len(rest) == 0 {
			continue
		}
		mods = rest
		var checked checkedMods
		checkCtx := checked.watch(ctx)

		var updates []domain.Update
		// #269: a source that caches remote metadata gets told whether the
		// caller asked to bypass that cache. It reports progress the same
		// way, so this branch replaces (rather than sits beside) the
		// progress-reporter one for such a source.
		if refresher, ok := src.(source.RefreshingUpdateChecker); ok {
			updates, err = refresher.CheckUpdatesRefreshing(checkCtx, mods, opts.Refresh, progress)
		} else if rep, ok := src.(source.UpdateProgressReporter); ok && progress != nil {
			updates, err = rep.CheckUpdatesWithProgress(checkCtx, mods, progress)
		} else {
			updates, err = src.CheckUpdates(checkCtx, mods)
		}
		updates = sanitizeSourceUpdates(updates) // #594
		allUpdates = append(allUpdates, updates...)
		checks.recordUpdates(ctx, sourceID, mods, &checked, updates, started)
		missing, err := splitCatalogMissing(mods, err)
		for id := range missing {
			catalogMissing[domain.ModKey(sourceID, id)] = true
		}
		if err != nil {
			checkErrs = append(checkErrs, wrapSourceCheckError(sourceID, err))
		}
	}

	var missingRefs []CatalogModRef
	for _, mod := range checkable {
		if catalogMissing[domain.ModKey(mod.SourceID, mod.ID)] {
			missingRefs = append(missingRefs, CatalogModRef{SourceID: mod.SourceID, ModID: mod.ID, Name: mod.Name})
		}
	}

	if len(checkErrs) > 0 {
		return allUpdates, missingRefs, unchangedTotal, fmt.Errorf("update check had %d source error(s): %w", len(checkErrs), errors.Join(checkErrs...))
	}
	return allUpdates, missingRefs, unchangedTotal, nil
}

// wrapSourceCheckError attributes a source's check failure to that source.
// An auth failure keeps the source id as DATA (*SourceAuthError), so a
// caller can name it in the remedy it prints; everything else is the plain
// wrap it always was. Both read the same, so nothing that merely prints the
// error changes - see SourceAuthError's doc comment.
func wrapSourceCheckError(sourceID string, err error) error {
	if errors.Is(err, domain.ErrAuthRequired) {
		return &SourceAuthError{SourceID: sourceID, Err: err}
	}
	return fmt.Errorf("source %s: %w", sourceID, err)
}

// UpdateCheckOptions tunes an update check.
type UpdateCheckOptions struct {
	// Refresh asks every source that caches remote metadata on disk to
	// bypass that cache for this check - `lmm update --refresh`, and the
	// web UI's refresh action. Sources with nothing to bypass (every source
	// but Steam Workshop today) never see it; see
	// source.RefreshingUpdateChecker.
	Refresh bool
	// NoCollectionRevision leaves CheckGameUpdateReport's collection
	// revision check out (#673): a caller re-running a check it already
	// reported - `lmm update` after re-linking moved mods (#590) - carries
	// the first answer over rather than asking the collection's origin
	// again.
	NoCollectionRevision bool
}

// CountExternalUpdates reports how many of updates belong to EXTERNAL mods
// (#269), for UpdateCheckReport.External and for a frontend assembling its
// own summary line.
func CountExternalUpdates(updates []domain.Update) int {
	n := 0
	for _, u := range updates {
		if u.InstalledMod.External {
			n++
		}
	}
	return n
}

// UpdateCheckable reports whether CheckUpdates will query a source for mod.
// Two reasons it will not: the mod is pinned (a user choice, reversible with
// `lmm mod set-update`), or it has no remote to ask: a local import, or a
// collection's bundled item (#623), which changes only when its collection
// is imported again.
//
// Exported because both interfaces need to explain the gap between "mods
// installed" and "mods checked" - without it, a filtered mod silently vanishes
// from update output and the user is told everything is up to date. Callers
// must use this rather than re-testing the fields, so the reported counts can
// never drift from what CheckUpdates actually skipped.
//
// A third: the mod is managed by another program (#684). That program
// moves the files, so the version lmm recorded is not what is on disk and
// an offer would read "update available" forever; lmm would not apply it
// anyway. Its check is skipped, and counted (UpdateSkips.ManagedElsewhere).
func UpdateCheckable(mod domain.InstalledMod) bool {
	return mod.UpdatePolicy != domain.UpdatePinned && !noRemote(mod.SourceID) && !mod.ManagedElsewhere
}

// noRemote reports whether sourceID has no remote to check for updates:
// a local import, or a collection's bundled item (#623).
func noRemote(sourceID string) bool {
	return sourceID == domain.SourceLocal || sourceID == domain.SourceCollection
}

// collectionLocked reports whether prof locks mod on its collection's behalf
// (#667): the ref is locked and from_collection. Such a mod is the
// collection's to move, so a bulk update check never asks its source about
// it. A nil profile (missing or unreadable) locks nothing.
func collectionLocked(prof *domain.Profile, mod domain.InstalledMod) bool {
	if prof == nil {
		return false
	}
	ref := prof.FindRef(mod.SourceID, mod.ID)
	return ref != nil && ref.Locked && ref.FromCollection
}

// collectionLockSkips splits installed into the mods a bulk update check
// asks about and the count of those prof's collection locks (#667), naming
// the collection when it locks any. A pinned or local mod is left for
// CountUpdateSkips to count, so no mod is counted twice.
func collectionLockSkips(prof *domain.Profile, installed []domain.InstalledMod) ([]domain.InstalledMod, UpdateSkips) {
	var skips UpdateSkips
	kept := make([]domain.InstalledMod, 0, len(installed))
	for _, mod := range installed {
		if UpdateCheckable(mod) && collectionLocked(prof, mod) {
			skips.Locked++
			continue
		}
		kept = append(kept, mod)
	}
	if skips.Locked > 0 {
		skips.Collection = prof.Name
		if prof.Collection != nil {
			skips.Collection = firstNonEmpty(prof.Collection.Title, prof.Name)
			_, err := updateOrigin(prof)
			skips.CollectionSync = err == nil
		}
	}
	return kept, skips
}

// UpdateSkips counts the mods CheckUpdates will filter out, by reason. They
// are reported separately because the remedies differ: a pin can be lifted, a
// local mod can never be checked, and a collection's lock moves with the
// collection. Local counts a collection's bundled items (#623) too: like a
// local import, they have no remote.
type UpdateSkips struct {
	Pinned int `json:"pinned"`
	Local  int `json:"local"`
	// Locked counts the mods the profile's collection locks (#667): a ref
	// both locked and from_collection is never sent to its source's update
	// check, because the collection is the update unit - `lmm profile sync
	// --collection` moves it. A lock the user set by hand (no
	// from_collection) is checked as before, and reported with the update's
	// Locked flag instead. A mod already counted as pinned or local is not
	// counted again. Set by CheckGameUpdateReport, which reads the profile;
	// CountUpdateSkips sees only the installed rows. omitzero.
	Locked int `json:"locked,omitzero"`
	// Collection is the collection's name when Locked counts any mod (the
	// collection's title, else the profile's name), so a frontend can say
	// whose lock it is. omitempty.
	Collection string `json:"collection,omitempty"`
	// CollectionSync reports that the collection records an origin to
	// update from, so `lmm profile sync --collection` (the web UI's "Update
	// collection") is the remedy to name. False for a collection imported
	// from a file, whose newer version is imported again. omitzero.
	CollectionSync bool `json:"collection_sync,omitzero"`
	// Updates counts the updates the check found but left out because the
	// user skipped that version (#542) - UpdateCheckReport.SkippedUpdates'
	// length. Those mods WERE checked, so Total does not include them; it is
	// set by CheckGameUpdateReport, never by CountUpdateSkips, which sees
	// only the installed rows. omitzero.
	Updates int `json:"updates,omitzero"`
	// ManagedElsewhere counts the mods managed by another program (#684),
	// never checked: that program keeps them up to date. A mod also pinned
	// or local counts here only. omitzero.
	ManagedElsewhere int `json:"managed_elsewhere,omitzero"`
}

// Total is the number of mods that will not be checked at all.
func (s UpdateSkips) Total() int { return s.Pinned + s.Local + s.Locked + s.ManagedElsewhere }

// updateSkippedByUser reports whether upd offers a version the user chose to
// skip (#542): the installed row's SkippedVersion is set and upd's
// NewVersion is not newer than it. A recompile row is never skipped - it
// offers no version, only a rebuild of what is installed.
func updateSkippedByUser(upd domain.Update) bool {
	skipped := upd.InstalledMod.SkippedVersion
	return skipped != "" && !upd.RecompileNeeded && !domain.IsNewerVersion(skipped, upd.NewVersion)
}

// UpdateCheckReport is everything a bulk `lmm update` check renders: the
// updates found, the mods that were never checked, and - when the check
// itself failed partway through - why.
//
// Updates is CheckGameUpdates' own result verbatim (each entry carries the
// whole installed mod, the new version, the changelog and the #196
// recompile/#289 lock flags), never a projection of it. ErrorMessage is set
// when the check did not complete: an empty Updates list otherwise means
// "nothing to update", and with this set it means the answer is unknown -
// the one distinction a consumer reading stdout alone cannot make
// otherwise, since the human warning goes to stderr.
type UpdateCheckReport struct {
	GameID       string          `json:"game_id"`
	Profile      string          `json:"profile"`
	Updates      []domain.Update `json:"updates"`
	Skipped      UpdateSkips     `json:"skipped"`
	ErrorMessage string          `json:"error,omitempty"`

	// SkippedUpdates are the updates the check found but left out of
	// Updates because the user skipped that version (#542, `lmm mod
	// skip-update`): each entry's InstalledMod.SkippedVersion is the skip,
	// NewVersion what the source offers. They are reported so a frontend
	// can keep them findable ("N skipped updates", with an Unskip), and are
	// never applied by a bulk update. omitempty.
	SkippedUpdates []domain.Update `json:"skipped_updates,omitempty"`

	// External is how many of Updates belong to EXTERNAL mods (#269) -
	// Steam Workshop items lmm can report an update for but never apply.
	// A summary line reads them out separately ("N Steam Workshop items
	// have updates - Steam applies these itself the next time you launch
	// the game"), because "run lmm update" is the wrong advice for them.
	// omitzero.
	External int `json:"external,omitzero"`

	// ExternalMissing names the EXTERNAL mods lmm tracks that their
	// installer's bookkeeping, read in full, no longer lists (#538) - a
	// Steam Workshop item unsubscribed or removed outside lmm. They were not
	// checked, and are never reported as updates: resubscribing, or `lmm
	// uninstall` to stop tracking, is the remedy. omitempty.
	ExternalMissing []ExternalModRef `json:"external_missing,omitempty"`
	// Warnings carries why some external mods were compared against lmm's
	// recorded revision instead of their installer's (an unreadable or
	// absent Steam manifest, #538). The check itself completed; omitempty.
	Warnings []string `json:"warnings,omitempty"`

	// CatalogMissing names the installed mods their source's catalog no
	// longer has (#539) - removed, delisted, or republished under a new ID.
	// Any source answering domain.ErrModNotFound for a mod (per mod, as a
	// source.ModNotFoundError) lands here. They are not updates and did not
	// fail the check: `lmm mod edit <id> -s <source> --to-source-id
	// <new-id>` if the mod moved, or `lmm uninstall`, is the remedy.
	// omitempty.
	CatalogMissing []CatalogModRef `json:"catalog_missing,omitempty"`

	// AuthRequired names every source that refused the check for want of a
	// credential (#582), sorted - the sources ErrorMessage's text mentions
	// as "authentication required", as data, so a frontend can link each
	// to where its key is configured. A key set only in a login shell is
	// the usual cause under `lmm serve`'s systemd unit. omitempty.
	AuthRequired []string `json:"auth_required,omitempty"`

	// AutoUpdate is what `lmm serve` is doing about this check's
	// auto-policy updates (#587): applying them in a job, or waiting for
	// the game to close. Never set by `lmm update`, which applies them
	// itself. omitempty.
	AutoUpdate *ModAutoUpdate `json:"auto_update,omitempty"`
	// AutoRelink is the automatic re-link's state (#590,
	// catalog_relink.go): the gone mods of a source with unstable IDs
	// being, or already, re-linked to their one successor. Set by the
	// frontend that ran it; omitempty.
	AutoRelink *CatalogAutoRelink `json:"auto_relink,omitempty"`
	// CollectionRevision is the profile's collection, checked as the
	// update unit (#673): its latest published revision against the one
	// installed, from one request to its origin - or why it could not be
	// asked. The mods it locks are not checked one by one (Skipped.Locked).
	// nil for a profile that is not a collection's. omitempty.
	CollectionRevision *CollectionRevisionStatus `json:"collection_revision,omitempty"`

	// ManualOnlyCleared names the manual-only mods (#543) this check
	// cleared because their source now says it serves them through its API
	// (#627): automatic downloads are available for them again, so they
	// take part in update batches and automatic updates once more. Each is
	// reported by the one check that cleared it; `lmm serve` keeps showing
	// it until the user's explicit check. omitempty.
	ManualOnlyCleared []ManualOnlyCleared `json:"manual_only_cleared,omitempty"`

	// Unchanged counts the checked mods answered from what lmm recorded
	// the last time it checked them, because their source said they had
	// not changed since (#672): their file lists were not fetched again.
	// An update found then is in Updates as before. A frontend says
	// "N unchanged since the last check"; an explicit refresh (`lmm update
	// --refresh`, the web UI's Check for updates) asks about every mod and
	// leaves this 0. omitzero.
	Unchanged int `json:"unchanged,omitzero"`
}

// CountUpdateSkips tallies why CheckUpdates will skip mods in installed. A mod
// that is both pinned and local counts once, as pinned, so Total never exceeds
// len(installed).
func CountUpdateSkips(installed []domain.InstalledMod) UpdateSkips {
	var s UpdateSkips
	for _, mod := range installed {
		switch {
		case mod.ManagedElsewhere:
			s.ManagedElsewhere++
		case mod.UpdatePolicy == domain.UpdatePinned:
			s.Pinned++
		case noRemote(mod.SourceID):
			s.Local++
		}
	}
	return s
}

// CountGameUpdateSkips is the skip counts a bulk update check of gameID/
// profileName will report for installed (#667), computed without checking:
// CountUpdateSkips' pinned and local, plus the mods the profile's
// collection locks. A frontend saying "Checking N mods" before the check
// runs subtracts its Total, so the number is the mods actually asked. A
// missing or unreadable profile locks nothing, as in the check itself;
// only a cancellation is an error.
func (s *Service) CountGameUpdateSkips(ctx context.Context, gameID, profileName string, installed []domain.InstalledMod) (UpdateSkips, error) {
	prof, err := s.NewProfileManager().Get(ctx, gameID, profileName)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return UpdateSkips{}, cerr
		}
		prof = nil
	}
	_, locks := collectionLockSkips(prof, installed)
	skips := CountUpdateSkips(installed)
	skips.Locked, skips.Collection, skips.CollectionSync = locks.Locked, locks.Collection, locks.CollectionSync
	return skips, nil
}

// GetAutoUpdateMods filters installed mods to those with auto-update enabled
func (u *Updater) GetAutoUpdateMods(installed []domain.InstalledMod) []domain.InstalledMod {
	var autoUpdate []domain.InstalledMod
	for _, mod := range installed {
		if mod.UpdatePolicy == domain.UpdateAuto {
			autoUpdate = append(autoUpdate, mod)
		}
	}
	return autoUpdate
}

// CompareVersions delegates to domain.CompareVersions.
// Kept for backward compatibility with existing callers.
func CompareVersions(v1, v2 string) int {
	return domain.CompareVersions(v1, v2)
}

// IsNewerVersion delegates to domain.IsNewerVersion.
// Kept for backward compatibility with existing callers.
func IsNewerVersion(currentVersion, newVersion string) bool {
	return domain.IsNewerVersion(currentVersion, newVersion)
}

// lockStateFromProfile is lockState's variant for a caller that has already
// loaded the profile - CheckGameUpdates' stamping loop below uses this to
// load the profile ONCE for the whole call rather than once per listed mod
// (#289 review, Minor 2: reloading the same profile from disk N times for a
// listing of N mods was needless I/O). prof may be nil (a missing/
// unreadable profile), in which case every ref reports unlocked - matching
// lockState's own convention.
func lockStateFromProfile(prof *domain.Profile, sourceID, modID string) (locked bool, lockedVersion string) {
	if prof == nil {
		return false, ""
	}
	ref := prof.FindRef(sourceID, modID)
	if ref != nil && ref.Locked {
		return true, ref.Version
	}
	return false, ""
}

// lockState reports whether (sourceID, modID) is locked in gameID/
// profileName's profile and, if so, at what version - the "load profile ->
// FindRef -> check .Locked" pattern PlanUpdate/PlanUpdateFrom/PlanRollback
// need for a SINGLE mod (each already reads the profile once per call, so
// there is nothing to batch). A missing/unreadable profile reports unlocked
// rather than an error - matching every other lock gate's convention (a
// lock cannot exist in a profile that doesn't load). The one read failure
// that is NOT reported as unlocked is a cancellation (v2 Phase 3 Ruling 16
// (C)): it says nothing about the lock, so it is returned as err.
func (s *Service) lockState(ctx context.Context, gameID, profileName, sourceID, modID string) (locked bool, lockedVersion string, err error) {
	prof, readErr := s.NewProfileManager().Get(ctx, gameID, profileName)
	if readErr != nil {
		if cerr := ctx.Err(); cerr != nil {
			return false, "", cerr
		}
	}
	locked, lockedVersion = lockStateFromProfile(prof, sourceID, modID)
	return locked, lockedVersion, nil
}

// CheckGameUpdates is the single seam CLI checks updates through
// (#196/#197): it combines Updater.CheckUpdates' remote version
// checks with CheckMergedPakStaleness' local merged-pak staleness scan
// (#197's generalization of #196's per-mod base-pak check to the merged
// model). profileName is required (#197): staleness is scoped to
// ONE profile's merged pak, not the whole game.
//
// Errors from either half are tolerated the same way CheckUpdates already
// tolerates a single source failing: whatever updates were found are still
// returned, with the first non-nil error surfaced (checkErr takes priority
// as the richer, multi-source diagnostic when both fail). sink is passed
// straight through to Updater.CheckUpdates.
//
// An EXTERNAL row is checked at the revision its installer reports, not the
// one lmm recorded (#538): Steam updates a Workshop item without lmm, so the
// record goes stale and comparing against it reported updates Steam had
// already applied. The check reads Steam's manifest and hands the source a
// COPY of each such row carrying the installed revision - nothing is
// written; ReconcileExternalMods is the write. A row the manifest no longer
// lists is not checked at all (CheckGameUpdateReport names it).
//
// A mod its source's catalog no longer has (#539) is not an update and does
// not fail the check (CheckGameUpdateReport names it).
//
// An update offering a version the user skipped (#542) is left out too
// (CheckGameUpdateReport names it in SkippedUpdates); a version newer than
// the skipped one is reported as normal.
func (s *Service) CheckGameUpdates(ctx context.Context, game *domain.Game, profileName string, installed []domain.InstalledMod, sink EventSink, opts UpdateCheckOptions) ([]domain.Update, error) {
	res, err := s.checkGameUpdates(ctx, game, profileName, installed, sink, opts, false)
	return res.updates, err
}

// CheckGameUpdateReport is CheckGameUpdates assembled into the one document
// both frontends emit for a bulk check (`lmm update --json`, GET
// /api/v1/updates): the updates, the skip counts derived from installed,
// the external count, the external mods Steam no longer lists, the mods
// their source's catalog no longer has (#539), and - when
// the check did not complete - why, in ErrorMessage. The report is never
// nil; the error is the check's own, returned as well so a caller can
// branch on it (an auth failure, the exit code).
func (s *Service) CheckGameUpdateReport(ctx context.Context, game *domain.Game, profileName string, installed []domain.InstalledMod, sink EventSink, opts UpdateCheckOptions) (*UpdateCheckReport, error) {
	res, checkErr := s.checkGameUpdates(ctx, game, profileName, installed, sink, opts, false)
	skipped := CountUpdateSkips(installed)
	skipped.Locked, skipped.Collection, skipped.CollectionSync = res.locks.Locked, res.locks.Collection, res.locks.CollectionSync
	report := &UpdateCheckReport{
		GameID:            game.ID,
		Profile:           profileName,
		Updates:           res.updates,
		Skipped:           skipped,
		External:          CountExternalUpdates(res.updates),
		ExternalMissing:   res.drift.missingRefs(),
		Warnings:          res.drift.warnings,
		CatalogMissing:    res.catalogMissing,
		SkippedUpdates:    res.skipped,
		ManualOnlyCleared: res.cleared,
		Unchanged:         res.unchanged,
	}
	report.Skipped.Updates = len(res.skipped)
	// #673: the collection is checked here, in the report a frontend shows,
	// and not in checkGameUpdates: a plan or a single-mod check has no use
	// for it, so it costs them no request.
	if !opts.NoCollectionRevision {
		report.CollectionRevision = s.collectionRevision(ctx, game, profileName, opts.Refresh)
	}
	if checkErr != nil {
		report.ErrorMessage = checkErr.Error()
		report.AuthRequired = AuthRequiredSources(checkErr)
	}
	return report, checkErr
}

// gameUpdateCheck is checkGameUpdates' result: the updates, and what the
// check found besides them for CheckGameUpdateReport to report.
type gameUpdateCheck struct {
	updates []domain.Update
	// drift is the external drift the check was run over (#538).
	drift externalDrift
	// catalogMissing is the mods their source's catalog no longer has (#539).
	catalogMissing []CatalogModRef
	// skipped is the updates left out of updates because the user skipped
	// the version they offer (#542).
	skipped []domain.Update
	// cleared is the manual-only mods the check cleared (#627).
	cleared []ManualOnlyCleared
	// locks counts the mods the profile's collection locks, which were not
	// checked (#667): Locked, Collection and CollectionSync only.
	locks UpdateSkips
	// unchanged counts the mods answered from their check record (#672).
	unchanged int
}

// checkGameUpdates is CheckGameUpdates' body, also returning what
// CheckGameUpdateReport reports beside the updates.
//
// explicit is a check of mods the user named (`lmm update <id>`, `lmm mod
// skip-update <id>`): it asks about a collection-locked mod too, since the
// answer - the lock's refusal naming the update - is what was asked for.
// Every bulk check leaves such mods out before any source is asked (#667).
func (s *Service) checkGameUpdates(ctx context.Context, game *domain.Game, profileName string, installed []domain.InstalledMod, sink EventSink, opts UpdateCheckOptions, explicit bool) (gameUpdateCheck, error) {
	// The profile is read ONCE, before the network (#667): it says which
	// mods the collection locks, and stamps every update's lock state below
	// (#289 review, Minor 2). A missing/unreadable profile locks nothing,
	// matching every other "profile load failure means unlocked" precedent
	// (ApplyUpdate's own lock gate).
	prof, profErr := s.NewProfileManager().Get(ctx, game.ID, profileName)
	if profErr != nil {
		// Ruling 16 (C): a cancelled read would leave every entry reported
		// unlocked, which is a lie the caller acts on.
		if cerr := ctx.Err(); cerr != nil {
			return gameUpdateCheck{}, cerr
		}
		prof = nil
	}
	var locks UpdateSkips
	if !explicit {
		installed, locks = collectionLockSkips(prof, installed)
	}

	drift, err := s.readExternalDrift(ctx, game, installed)
	if err != nil {
		return gameUpdateCheck{drift: drift, locks: locks}, err
	}
	// #592: the sources report every mod they fetch, and the names they
	// report are recorded on the rows - the backfill costs no request.
	checkCtx, fetched := withFetchedMods(ctx)
	updates, catalogMissing, unchanged, checkErr := s.NewUpdater().checkUpdates(checkCtx, game, drift.overlay(installed), sink, opts)
	s.backfillCategoryNames(ctx, game.ID, installed, fetched)
	// #590: each gone mod's likely new identity, one search apiece.
	s.fillCatalogSuccessors(ctx, game.ID, installed, catalogMissing)
	carryManualOnly(updates, installed) // #543
	// #627: and a manual-only mod its source now says it serves is cleared
	// - from the same fetched metadata, so with no request of its own.
	cleared := s.clearDistributableManualOnly(ctx, game.ID, installed, updates, fetched)
	unflagCleared(updates, cleared)

	staleUpd, staleErr := s.CheckMergedPakStaleness(ctx, game, profileName)
	if staleErr != nil && checkErr == nil {
		checkErr = staleErr
	}

	if staleUpd != nil {
		reported := false
		for _, u := range updates {
			if u.InstalledMod.SourceID == staleUpd.InstalledMod.SourceID && u.InstalledMod.ID == staleUpd.InstalledMod.ID {
				reported = true
				break
			}
		}
		if !reported {
			updates = append(updates, *staleUpd)
		}
	}

	// #289: stamp each entry's lock state via lockStateFromProfile - the
	// single seam that lets every caller (cmd/lmm's bulk table/JSON,
	// PlanUpdate/PlanUpdateFrom) drop its own profile scan, from the
	// profile read once above.
	for i := range updates {
		locked, lockedVersion := lockStateFromProfile(prof, updates[i].InstalledMod.SourceID, updates[i].InstalledMod.ID)
		if locked {
			updates[i].Locked = true
			updates[i].LockedVersion = lockedVersion
		}
	}

	offered, skipped := splitSkippedUpdates(installed, updates)
	return gameUpdateCheck{updates: offered, drift: drift, catalogMissing: catalogMissing, skipped: skipped, cleared: cleared, locks: locks, unchanged: unchanged}, checkErr
}

// splitSkippedUpdates separates the updates offering a version the user
// skipped (#542) from the rest, keeping the check's order in both. The skip
// is read from installed, the rows the check was asked about, and stamped on
// each update's InstalledMod - a source builds its own Update and need not
// carry the field through.
func splitSkippedUpdates(installed []domain.InstalledMod, updates []domain.Update) (offered, skipped []domain.Update) {
	skips := make(map[string]string)
	for _, mod := range installed {
		if mod.SkippedVersion != "" {
			skips[domain.ModKey(mod.SourceID, mod.ID)] = mod.SkippedVersion
		}
	}
	if len(skips) == 0 {
		return updates, nil
	}
	for _, upd := range updates {
		if v, ok := skips[domain.ModKey(upd.InstalledMod.SourceID, upd.InstalledMod.ID)]; ok {
			upd.InstalledMod.SkippedVersion = v
		}
		if updateSkippedByUser(upd) {
			skipped = append(skipped, upd)
		} else {
			offered = append(offered, upd)
		}
	}
	return offered, skipped
}
