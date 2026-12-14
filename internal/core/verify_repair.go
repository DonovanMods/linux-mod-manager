package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
)

// redownloadModFile re-downloads a single mod file and extracts it to the
// cache, then updates the checksum in the DB. persisted reports whether a
// checksum row was actually written: a download can succeed while yielding no
// checksum to store (e.g. a directory-source mod whose directory holds no
// regular files), and callers must not report "checksum populated" on the
// strength of a nil error alone (#164) - only when persisted is true.
//
// #224 Task 4: ported verbatim from cmd/lmm/verify.go's redownloadModFile
// (pre-refactor, doVerify's --fix repair helper), minus the cmd parameter -
// callers now pass ctx directly, and game/profile come from the run itself
// rather than being threaded in.
func (r *verifyRun) redownloadModFile(ctx context.Context, mod *domain.InstalledMod, fileID string, ref *domain.ModReference) (persisted bool, err error) {
	files, err := r.svc.modFilesWanting(ctx, r.game, mod.SourceID, SourceMappedMod(r.game, &mod.Mod), []string{fileID}) // #676
	if err != nil {
		return false, fmt.Errorf("getting mod files: %w", err)
	}
	var downloadFile *domain.DownloadableFile
	for i := range files {
		if files[i].ID == fileID {
			downloadFile = &files[i]
			break
		}
	}
	if downloadFile == nil {
		return false, fmt.Errorf("file %s not found in mod", fileID)
	}
	// #325: every download here lands in the RECORDED version's cache slot
	// (the cache key is mod.Version), so for a LOCKED ref the bytes must be
	// that version's own. The version pass already refuses to move a locked
	// record; without this gate the file repairs quietly wrote the source's
	// CURRENT content into the locked slot instead - the same slot-mismatch
	// fixed for unlocked mods, surviving for exactly the mods whose whole
	// point is version pinning. Refused BEFORE the download, so the slot is
	// left untouched, and with the unlock-only wording: this gate ignores
	// the version the lock names, so moving the lock is not a remedy.
	if ref != nil && ref.Locked && !servesRecordedVersion(downloadFile, mod.Version) {
		return false, LockedRefUnlockOnlyRefusalError(mod.Mod, r.profile, ref)
	}
	// SourceMappedMod on the download too (#228): Service.DownloadMod
	// forwards its mod straight to src.GetDownloadURL with no translation of
	// its own, so passing the raw installed row here - whose GameID is the
	// LMM game ID - resolved the URL against the wrong upstream game on any
	// source with a non-identity SourceIDs mapping, while the GetModFiles
	// lookup directly above was already mapped. The cache side is unaffected
	// either way: every cache path is keyed off game.ID, not mod.GameID.
	//
	// #614: a FOMOD mod's file lands in the row's own variant entry, rebuilt
	// from the profile's recorded choices - which must still name that
	// variant, or the repair would fill a tree the row does not use.
	mapped := SourceMappedMod(r.game, &mod.Mod)
	fx := asRebuild(r.svc.fomodInputFor(ctx, r.game, r.profile, ref, mod.SourceID, mod.ID, nil), mod)
	var result *DownloadModResult
	if !fx.fileChoices.IsZero() {
		// #634: the files of a mod with an installer in each layer in one
		// order, so one file is never copied back on top of the entry: the
		// whole entry is rebuilt, every file in that order, and only when
		// it is the row's own tree again.
		result, err = r.rebuildPerFileEntry(ctx, mod, mapped, files, fileID, fx)
	} else {
		result, err = r.svc.rebuildModFile(ctx, mod.SourceID, r.game, mapped, downloadFile, fx, mod.Variant, mod.FileIDs, r.downloadWarningSink())
	}
	if err != nil {
		return false, err
	}
	if result.Checksum == "" {
		return false, nil
	}
	if err := r.svc.saveFileChecksum(ctx, mod.SourceID, mod.ID, r.game.ID, r.profile, fileID, result.Checksum); err != nil {
		return false, fmt.Errorf("saving checksum: %w", err)
	}
	return true, nil
}

// populateChecksum is the NO CHECKSUM repair: it fills fileID's empty
// checksum, reporting whether one was persisted and whether it came from the
// cache rather than a download.
//
// A re-download is the usual way, but a file its source will not serve
// (source.ErrManualDownload - a CurseForge author's third-party opt-out - or
// source.ErrAccountRestricted, a free NexusMods account, #601) can never be
// re-downloaded, so the warning could never clear (#514). For such
// a file - a row already flagged (see cacheFirst), or one whose re-download
// was just refused that way - the checksum is computed from the mod's own
// cache entry instead (fillChecksumFromCache). verify only ever checks a
// checksum's presence, so a cache-derived value is as good as a download's.
// A flagged row tries the cache FIRST and never asks the source when that
// works; the flag is not trusted further than that, so an incomplete entry
// still falls back to the download.
//
// Filling from the recorded version's own cache entry moves nothing, so it
// is allowed for a LOCKED ref too; only the download carries #325's gate.
func (r *verifyRun) populateChecksum(mod *domain.InstalledMod, fileID string, ref *domain.ModReference) (persisted, fromCache bool, err error) {
	// #516: the flag #514 read was installed_mods.manual_download, which
	// only ever meant "adopted in place"; that row keeps the cache-first
	// fill it had. The fact #514 meant - the source will not serve the
	// file - is Mod.ManualOnly (#543), recorded by an earlier refusal.
	cacheFirst := mod.AdoptedInPlace || mod.ManualOnly
	if cacheFirst {
		if filled, ferr := r.fillChecksumFromCache(mod, fileID); filled || ferr != nil {
			return filled, filled, ferr
		}
	}
	persisted, err = r.redownloadModFile(r.ctx, mod, fileID, ref)
	// #601: a file the ACCOUNT is refused (a free NexusMods key) can no more
	// be re-downloaded than one the mod's author opted out of, so it falls
	// back to the cache the same way - though nothing records it per mod.
	refused := errors.Is(err, source.ErrManualDownload) || errors.Is(err, source.ErrAccountRestricted)
	if cacheFirst || !refused {
		return persisted, false, err
	}
	filled, ferr := r.fillChecksumFromCache(mod, fileID)
	if ferr != nil {
		return false, false, ferr
	}
	if !filled {
		return false, false, err // nothing to fill from: the refusal stands
	}
	return true, true, nil
}

// fillChecksumFromCache records fileID's checksum from mod's cache entry,
// without downloading anything (#514), when that entry is complete for the
// file: its completion marker is present and checksumFromCache can fold its
// recorded members (or hash its retained original). It reports false, with
// no error, when there is nothing complete to fill from; the error is only a
// failure to store what was computed.
func (r *verifyRun) fillChecksumFromCache(mod *domain.InstalledMod, fileID string) (bool, error) {
	gameCache := r.svc.GetGameCache(r.game)
	if !gameCache.HasFileIDs(cache.Key{GameID: r.game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant}, []string{fileID}) {
		return false, nil
	}
	checksum, err := checksumFromCache(gameCache, modCacheKey(r.game.ID, mod.Mod), fileID)
	if err != nil {
		// A recorded member that is gone or unreadable: the entry is not
		// complete after all, so there is nothing honest to record.
		r.svc.logger().Debug("cannot fill checksum from cache", "mod", mod.ID, "file", fileID, "err", err)
		return false, nil
	}
	if checksum == "" {
		return false, nil
	}
	if err := r.svc.saveFileChecksum(r.ctx, mod.SourceID, mod.ID, r.game.ID, r.profile, fileID, checksum); err != nil {
		return false, fmt.Errorf("saving checksum from the cached files: %w", err)
	}
	return true, nil
}

// downloadPage is the page of the mod whose repair download failed - the
// place to fetch the file by hand - when err carries one (#513's
// *DownloadError, already limited to http(s)); "" otherwise.
func downloadPage(err error) string {
	var dl *DownloadError
	if errors.As(err, &dl) {
		return dl.ModURL
	}
	return ""
}

// setDownloadPage records a failed repair download's page on the finding
// just reported, with the source it is a page of (#517); nothing when err
// carried none.
func (r *verifyRun) setDownloadPage(mod *domain.InstalledMod, page string) {
	if page == "" {
		return
	}
	last := &r.result.Findings[len(r.result.Findings)-1]
	last.ModURL, last.SourceID = page, mod.SourceID
}

// emitDownloadPage writes the sub-line naming a failed repair download's
// page under the failure's own, when there is one (#514). The finding's
// ModURL carries the same page for --json and the web UI.
func (r *verifyRun) emitDownloadPage(page string) {
	if page != "" {
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Download it manually from: " + page})
	}
}

// downloadWarningSink carries a re-download's download-time warnings
// (#425) into verify's own stream twice over: as a sub-line under the
// repair that fetched it, which is what verify's own renderers read - they
// read VerifyEvents only - and as the WarningEvent every other flow
// forwards, under verify's scope, which is what `lmm serve`'s job activity
// renders (#427 review F8). A consumer that reads both sees the warning
// once in each vocabulary it reads.
//
// The sub-line is held while holdDetails is, for a repair whose row comes
// after it (#427 review F7).
func (r *verifyRun) downloadWarningSink() EventSink {
	return func(e Event) {
		w, ok := e.(WarningEvent)
		if !ok || w.Phase != DownloadWarning {
			return
		}
		if r.sink != nil {
			r.sink(WarningEvent{
				Scope:   Scope{Op: OpVerify, ModName: w.ModName, Mod: w.Mod},
				Phase:   DownloadWarning,
				Message: w.Message,
			})
		}
		detail := VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Warning: " + w.Message}
		if r.held != nil {
			*r.held = append(*r.held, detail)
			return
		}
		r.emitEv(detail)
	}
}

// servesRecordedVersion reports whether file is the source's copy of the
// version a row RECORDS - the precondition #325 puts on any repair that
// writes into the recorded version's cache slot for a locked ref.
//
// It is deliberately conservative. A file the source stamps with a version
// answers the question outright. A file with NO version (a source that does
// not version its files at all) cannot answer it: its current bytes are all
// the source has, and those are exactly what must not be written into a
// pinned slot on the strength of a guess. So an unstamped file is treated
// as "cannot serve it" - a locked mod on such a source is repaired by
// unlocking first, which is the remedy the refusal names.
func servesRecordedVersion(file *domain.DownloadableFile, recorded string) bool {
	return file.Version != "" && file.Version == recorded
}

// cacheDirExists reports whether a cache mod-version directory exists,
// distinguishing "genuinely absent" (fs.ErrNotExist - a normal state: the
// version was cleared, or never cached) from any OTHER stat failure
// (permission denied, I/O error, a corrupted mount, etc.), which must NOT
// be silently treated as "absent" (epic98 audit Finding 4): proceeding to
// a DB write on the strength of a check that itself failed would violate
// the invariant that no DB write happens unless the cache state was
// actually verified first - the same invariant os.Rename's own failure
// path already protects.
//
// #224 Task 5: ported verbatim from cmd/lmm/verify.go (pre-refactor).
func cacheDirExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// repairModVersion repairs a VERSION MISMATCH row for --fix (issue #94):
// the recorded Version doesn't match what the stored file ID(s) actually
// are upstream (effective), so the cache entry, DB row, and profile record
// are all keyed by the wrong version. Fix sequence:
//
//  1. Cache re-key: if the cache dir for the recorded version exists and
//     the one for effective does not, rename it. If the effective-version
//     dir already exists, leave the cache alone and return a note instead
//     of clobbering it via os.Rename - the existing deployment (if any)
//     still points at the intact recorded-version dir, so step 4 below is
//     skipped in this case rather than re-linking into the unvetted
//     pre-existing one. If the rename itself fails, OR either stat check
//     itself fails for a reason other than "doesn't exist" (audit Finding
//     4), return immediately with no DB write - the row stays
//     version_mismatch and the DB/cache never disagree in a new way.
//  2. Profile: upsert the corrected version into the active profile's YAML
//     record. Runs BEFORE step 3's DB write (audit Finding 3, swapped from
//     the original order): the DB row is the signal versionPass's own
//     mismatch detection reads (GetInstalledMods, not the profile YAML),
//     so it must be the LAST of these two writes to succeed - if the
//     upsert fails here, the DB is untouched, so a retry still detects
//     version_mismatch and can converge. The original order (DB first)
//     let a profile-upsert failure leave the DB already at effective, so
//     retries never re-detected the mismatch and the stale YAML ref could
//     never self-heal.
//  3. DB: SetModVersion - a plain version-column update (audit Finding 1),
//     deliberately NOT SaveInstalledMod's full-row upsert, which always
//     re-keys installed_mod_files (DELETE + a checksum-less re-INSERT)
//     even though FileIDs is completely unchanged here, silently wiping
//     every stored checksum for the mod on every repair. Also deliberately
//     not UpdateModVersion, which would shift the wrong value into
//     PreviousVersion and poison rollback - this is a correction, not an
//     update.
//  4. Re-link: skipped when step 1 left the cache alone (note != "" - the
//     current symlinks already point at valid content, so there's nothing
//     to fix). Otherwise, if the mod is Deployed via a symlink, the
//     game-dir symlinks point INTO the cache dir renamed in step 1 and are
//     now dangling - re-run the installer to refresh them, built from the
//     PROFILE-effective link method and recording it on the row
//     (relinkDeployedRow, #152) - not the game-level method, which would
//     "repair" a profile-level copy/hardlink override back to the game's.
//     Hardlink/copy deployments are untouched by the cache rename, so
//     they're left alone regardless. On failure, SetModDeployed (not
//     SaveInstalledMod - audit Finding 1 again) clears the flag without
//     touching file IDs.
//  5. Sibling profiles: runs when step 1 renamed the cache THIS run, OR
//     (audit Finding 2) when the cache already lives under the effective
//     version from an EARLIER, partially-failed run - old path absent,
//     new path present, and no blocked-rename note (which would mean the
//     new dir was pre-existing/unvetted content, not this repair's own
//     prior success). Without this, a retry after a run that renamed the
//     cache but then failed before completing would see oldPath already
//     gone, renamed=false, and skip siblings entirely - even though the
//     shared cache dir has, in fact, already moved out from under them.
//     Every OTHER profile's installed_mods row for the same (SourceID,
//     ModID, GameID) whose Version still equals the OLD recorded version
//     is corrected the same way (DB + profile YAML), and re-linked if
//     Deployed via symlink - see repairSiblingProfiles. Runs
//     unconditionally once triggered, even if step 4 above (the PRIMARY
//     row's own re-link) failed - the primary's re-link outcome has no
//     bearing on whether siblings were orphaned by the same rename.
//
// siblingFailures is the count of per-sibling failures/declines from step
// 5 (a pm.List failure counts as one), structurally propagated - not
// string-matched out of note - so the caller can add it straight into its
// own warnings counter. It's independent of err: siblingFailures can be
// non-zero whether or not the PRIMARY row's own repair (this function's
// err) succeeded, since a sibling's fate has no bearing on the primary's.
//
// mod.Version is mutated in place only once step 3's DB write has actually
// succeeded, so a failure partway through never leaves the in-memory row
// claiming a fix that didn't happen. If step 4 itself fails (e.g. a
// read-only game dir), the DB/profile version correction from steps 2-3 is
// NOT rolled back - retrying it would just repeat the same
// rename-already-done state - but Deployed is cleared and saved before
// returning the error: effective == mod.Version by then, so a later
// `verify --fix` no longer sees a version_mismatch to retry, and leaving
// Deployed true would falsely claim a working deployment that isn't
// there. Clearing it at least keeps that one field honest so other
// surfaces (status displays, a future `lmm deploy`, which redeploys every
// enabled mod regardless of its recorded Deployed value) aren't misled.
//
// #224 Task 5: ported verbatim from cmd/lmm/verify.go's repairModVersion
// (pre-refactor) - the cmd/svc/game/profile parameters are replaced by the
// verifyRun receiver (svc/game/profile come from r), and every inline
// fmt.Printf (previously gated on !jsonOutput) is now an unconditional
// VerifyEvRepairDetail emission: the CLI's own renderer decides whether to
// print it, same as every other repair site ported in Task 4.
func (r *verifyRun) repairModVersion(ctx context.Context, mod *domain.InstalledMod, effective string) (note string, siblingFailures int, err error) {
	recorded := mod.Version
	gameCache := r.svc.GetGameCache(r.game)
	// The rename keeps the row's tree (#614): only the version is wrong.
	oldKey := modCacheKey(r.game.ID, mod.Mod)
	newKey := oldKey
	newKey.Version = effective
	oldPath := gameCache.ModPath(oldKey)
	newPath := gameCache.ModPath(newKey)

	oldExists, statErr := cacheDirExists(oldPath)
	if statErr != nil {
		return "", 0, fmt.Errorf("checking cache entry for %s: %w", recorded, statErr)
	}
	// A directory a colliding key wrote is not this row's entry to move.
	oldExists = oldExists && cache.CheckKey(oldPath, oldKey) == nil
	newExists, statErr := cacheDirExists(newPath)
	if statErr != nil {
		return "", 0, fmt.Errorf("checking cache entry for %s: %w", effective, statErr)
	}

	var renamed bool
	if oldExists {
		if newExists {
			note = fmt.Sprintf("cache entry for %s already exists; left %s in place", effective, recorded)
		} else if renameErr := os.Rename(oldPath, newPath); renameErr != nil {
			return "", 0, fmt.Errorf("renaming cache entry: %w", renameErr)
		} else if stampErr := cache.StampKey(newPath, newKey); stampErr != nil {
			// The moved entry would carry its old key's marker and read as
			// another key's: put it back, so the row, the profile and the
			// cache still agree, and the next run retries the repair.
			if undoErr := os.Rename(newPath, oldPath); undoErr != nil {
				return "", 0, fmt.Errorf("renaming cache entry: %w (and moving it back failed: %v)", stampErr, undoErr)
			}
			return "", 0, fmt.Errorf("renaming cache entry: %w", stampErr)
		} else {
			renamed = true
		}
	}

	pm := r.svc.NewProfileManager()
	if err := pm.UpsertMod(ctx, r.game.ID, r.profile, domain.ModReference{
		SourceID: mod.SourceID,
		ModID:    mod.ID,
		Version:  effective,
		FileIDs:  mod.FileIDs,
	}); err != nil {
		return note, 0, fmt.Errorf("updating profile record: %w", err)
	}

	if err := r.svc.setModVersion(ctx, mod.SourceID, mod.ID, mod.GameID, r.profile, effective); err != nil {
		return note, 0, fmt.Errorf("saving installed mod: %w", err)
	}
	mod.Version = effective

	// A blocked rename (note != "") leaves the existing deployment pointed
	// at the still-intact recorded-version cache dir - nothing dangles, so
	// re-linking would only repoint a working deployment into the
	// unvetted pre-existing effective-version dir for no reason.
	var relinkErr error
	var relinkNotes []string
	live := r.liveRelinker(ctx)
	if note == "" && mod.Deployed && mod.LinkMethod == domain.LinkSymlink && !live.allows(r.profile, mod, r.svc.profileDisabledKeys(ctx, r.game.ID, r.profile)) {
		relinkNotes = append(relinkNotes, live.declined(r.profile, mod))
	} else if note == "" && mod.Deployed && mod.LinkMethod == domain.LinkSymlink {
		installErr, recordErr, undeployErr := r.relinkDeployedRow(ctx, r.profile, mod)
		if undeployErr != nil {
			// Non-fatal (see relinkDeployedRow's doc) - but surfaced in
			// BOTH output modes (PR #154 Copilot) - text here, and folded
			// into the row's note below (after the sibling pass, which
			// overwrites note wholesale), so a --json caller sees the
			// partial cleanup a human would be shown.
			relinkNotes = append(relinkNotes, fmt.Sprintf("undeploy before re-link: %v", undeployErr))
			r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Warning: undeploy %s: %v", mod.Name, undeployErr)})
		}
		if installErr != nil {
			mod.Deployed = false
			if saveErr := r.svc.setModDeployed(ctx, mod.SourceID, mod.ID, mod.GameID, r.profile, false); saveErr != nil {
				relinkErr = fmt.Errorf("relinking deployed files: %w (also failed to clear deployed flag: %v)", installErr, saveErr)
			} else {
				relinkErr = fmt.Errorf("relinking deployed files: %w", installErr)
			}
		} else if recordErr != nil {
			// Non-fatal, like DeployProfile's own SetModLinkMethod failure
			// handling: the deployment itself is fixed; only the recorded
			// method is stale. Same two-mode surfacing as the undeploy
			// warning above.
			msg := fmt.Sprintf("could not record link method: %v", recordErr)
			relinkNotes = append(relinkNotes, msg)
			r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Warning: " + msg})
		}
	}

	// Sibling repair runs regardless of the primary re-link's own outcome
	// (above) - a sibling row's orphaning is caused by the cache rename,
	// not by anything that happens to the primary row's deployment.
	var siblingCancelErr error
	if renamed || (!oldExists && newExists && note == "") {
		note, siblingFailures, siblingCancelErr = r.repairSiblingProfiles(ctx, mod, recorded, effective, live)
	}

	if len(relinkNotes) > 0 {
		joined := strings.Join(relinkNotes, "; ")
		if note != "" {
			note += "; " + joined
		} else {
			note = joined
		}
	}

	// A cancellation outranks the re-link failure: the run is over either
	// way, and only the cancellation tells the caller why.
	if siblingCancelErr != nil {
		return note, siblingFailures, siblingCancelErr
	}

	if relinkErr != nil {
		return note, siblingFailures, relinkErr
	}

	return note, siblingFailures, nil
}

// fileIDsEqual reports whether two FileID sets are equal, ignoring order.
// Used by repairSiblingProfiles (epic98 audit Finding 6) to gate
// auto-repair on a sibling actually recording the SAME file selection as
// the primary, not just the same (wrong) version string - two profiles can
// legitimately record the same wrong version for DIFFERENT files (e.g. a
// different optional file chosen at install time), and blindly stamping
// the sibling with the primary's effective version would be wrong for
// that sibling's own files.
//
// #224 Task 5: ported verbatim from cmd/lmm/verify.go (pre-refactor).
func fileIDsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(a))
	for _, id := range a {
		counts[id]++
	}
	for _, id := range b {
		counts[id]--
	}
	for _, c := range counts {
		if c != 0 {
			return false
		}
	}
	return true
}

// repairSiblingProfiles corrects every OTHER profile's installed_mods row
// for the same (SourceID, ModID, GameID) that still records the OLD
// (pre-repair) version, after repairModVersion has renamed the shared
// cache dir out from under them - cache.ModPath has no profile segment
// (internal/storage/cache/cache.go:29), so a rename done for one profile's
// row silently orphans any sibling profile still pointing at the old
// version, until that sibling is itself verified. Only called when the
// cache has actually moved to the effective version (this run's rename,
// or an earlier run's - see repairModVersion's step 5 doc); a blocked or
// never-attempted rename never orphans anything, so siblings are left
// alone in that case.
//
// A profile that never had the mod installed at all (GetInstalledMod
// returning domain.ErrModNotFound) is a normal, silent skip - it was never
// a repair candidate. Any OTHER lookup error (a genuine DB failure) is
// deliberately NOT treated the same way: it means we couldn't even tell
// whether that profile needed repair, which is surfaced as a per-sibling
// failure below rather than silently looking identical to "not a
// candidate".
//
// Sibling rows whose Version differs from recorded are a different state
// entirely (not something this repair caused) and are left untouched. A
// sibling whose Version MATCHES but whose FileIDs do NOT (audit Finding 6,
// via fileIDsEqual) is also left untouched - the recorded version is wrong
// for that sibling too, but auto-stamping it with the PRIMARY's effective
// version would be wrong when the underlying files differ - instead it's
// surfaced as its own warning pointing at the right manual fix
// (`verify --fix -p <profile>`).
//
// A sibling whose ref is LOCKED in its OWN profile (checked fresh per
// sibling, since the lock lives in that sibling's profile YAML, not the
// primary's) is likewise left untouched, for the same reason the primary
// row's own repair refuses a locked ref (repairModVersion's caller,
// verify.go:362-377): the record IS that sibling's lock target, and
// rewriting it here would silently move what the lock means just as surely
// as rewriting the primary would - circumventing verify's own primary-row
// refusal by going around it through a sibling. Surfaced as its own
// warning naming the sibling profile, distinct from the "differs" decline.
// The warning names the MOD as locked (matching the primary refusal's own
// wording), not the profile - a profile isn't "locked", a ref in it is -
// and gives its remedies with an explicit -p <sibling> flag, since
// `lmm mod lock`/`lmm mod unlock` without one resolve against the
// active/-p profile (the PRIMARY here), and copy-pasting an unflagged
// remedy would move/clear the lock in the wrong profile. When the sibling
// was Deployed, the primary repair has already renamed the shared cache
// dir out from under it (repairSiblingProfiles' own doc above) and this
// decline bypasses the re-link that would otherwise follow - so the
// warning also says the sibling's deployment may be broken until the lock
// is moved or cleared, since `verify --fix -p <sibling>` will decline the
// same way until then.
//
// Like the primary path (repairModVersion), the profile YAML is upserted
// BEFORE the DB version is set (audit Finding 3): the DB row is what a
// LATER verify run's mismatch detection reads for that sibling too, so if
// the upsert fails, the DB must stay at the old, still-detectable version
// rather than silently converging to "no mismatch, nothing to retry".
// SetModVersion/SetModDeployed (never SaveInstalledMod's full-row upsert,
// which would wipe stored checksums - audit Finding 1) do the writes.
//
// A sibling's links are re-created only when it is the game's ACTIVE
// profile, enabled and not marked off in its own document (#444, see
// liveRelinker): any other profile has nothing in the one game directory,
// whatever its row still claims - a profile switch made before the upgrade
// left `deployed` set on every row it switched away from - and re-linking it
// would put that profile's mod live under the active one. Its record is
// still corrected; the note says it was not re-linked. Not a failure.
//
// A sibling Deployed via symlink has its links re-created through the
// installer exactly like the primary row's would be - built from that
// sibling's OWN profile-effective link method (relinkDeployedRow, #152),
// since a link_method override lives per-profile and the sibling's may
// differ from both the game's and the primary profile's; on a per-sibling
// re-link failure, that row's Deployed flag alone is cleared (matching the
// primary row's own re-link-failure handling), but - unlike the DB/profile
// steps, which did succeed - this is reported as a FAILURE, not folded
// into "repaired": the version record is correct, but the deployment
// itself is still broken, so printing the same green "Repaired" line
// would misreport a partial fix as a clean success. Processing continues
// with the remaining siblings rather than aborting the whole pass.
//
// Per DEV.md's "never swallow errors without logging/context": a failure
// to correct one sibling (pm.List itself, or a given sibling's
// UpsertMod/SetModVersion/re-link) is NOT silently skipped - it's printed
// as a warning in text mode and folded into the returned summary, since a
// write or re-link failure here leaves that profile in exactly the
// orphaned/dangling state this whole repair exists to fix,
// indistinguishable from "was never a candidate" if left unreported. The
// loop still continues past a single sibling's failure - best-effort, not
// all-or-nothing.
//
// Returns a human-readable summary of which profiles were repaired,
// failed, and/or declined (for differing file selection or a lock - empty
// if none), for the caller to fold into repairModVersion's own note - the --json
// contract's vehicle for surfacing this, per the primary row's existing
// "note" field - and, structurally (not by string-matching the note
// text), the combined count of per-sibling failures and declines, so the
// caller can add it straight into its own warnings counter: both are
// real, surfaced work left undone and must count as a warning regardless
// of how the PRIMARY row's own repair turned out. A pm.List failure
// counts as one.
//
// #224 Task 5: ported verbatim from cmd/lmm/verify.go's
// repairSiblingProfiles (pre-refactor) - the cmd/svc/game parameters are
// replaced by the verifyRun receiver, currentProfile by r.profile, and
// every inline fmt.Printf/fmt.Println (previously gated on !jsonOutput) is
// now an unconditional VerifyEvRepairDetail emission, matching
// repairModVersion's own port.
//
// cancelErr is non-nil only when the run was cancelled part-way through the
// sibling sweep (v2 Phase 3 Ruling 16): a cancelled profile read or write
// would otherwise repeat identically for every remaining sibling, turning one
// Ctrl-C into N "could not repair profile X" warnings and a non-zero
// failedCount. The note and count accumulated up to that point are still
// returned, so the caller reports the work that really happened.
func (r *verifyRun) repairSiblingProfiles(ctx context.Context, mod *domain.InstalledMod, recorded, effective string, live liveRelinker) (note string, failedCount int, cancelErr error) {
	pm := r.svc.NewProfileManager()
	profiles, listErr := pm.List(ctx, r.game.ID)
	if listErr != nil {
		if cerr := ctx.Err(); cerr != nil {
			return "", 0, cerr
		}
		msg := fmt.Sprintf("could not enumerate profiles to check for shared-cache siblings: %v", listErr)
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Warning: " + msg})
		return "sibling repair check FAILED: " + msg, 1, nil
	}

	var repaired, failed, differs, locked, methodNotes, undeployWarns, notLinked []string
	for _, p := range profiles {
		if p.Name == r.profile {
			continue
		}

		sibling, err := r.svc.GetInstalledMod(ctx, mod.SourceID, mod.ID, r.game.ID, p.Name)
		if err != nil {
			if !errors.Is(err, domain.ErrModNotFound) {
				// A genuine lookup failure (DB error, corruption, etc.) is
				// NOT the same as "this profile never had the mod" - the
				// latter is a normal, silent skip; the former means we
				// couldn't even tell whether this profile needed repair,
				// which must be surfaced the same as any other per-sibling
				// failure rather than looking indistinguishable from "not a
				// candidate".
				failed = append(failed, fmt.Sprintf("%s (checking sibling: %v)", p.Name, err))
				r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Warning: could not repair profile %s: %v", p.Name, err)})
			}
			continue
		}
		// #684 review B4: a sibling whose files lmm does not own - a Steam
		// Workshop item, a mod another program manages - is not lmm's to
		// re-version, nor to relink over that agent's files.
		if sibling.External {
			continue
		}
		// #614: a sibling with another tree of the version lives in a
		// directory the rename did not move - it is not this entry's.
		if sibling.Version != recorded || sibling.Variant != mod.Variant {
			continue
		}
		if !fileIDsEqual(sibling.FileIDs, mod.FileIDs) {
			differs = append(differs, p.Name)
			r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Warning: profile %s records the same version but differs in file selection; run verify --fix -p %s", p.Name, p.Name)})
			continue
		}

		// #97: a sibling ref locked in ITS OWN profile refuses the same
		// rewrite the primary row's own repair refuses (verify.go:362-377) -
		// the record is that sibling's lock target, and rewriting it here
		// would silently move what the lock means, just as surely as
		// rewriting the primary would. Loaded fresh per-sibling since the
		// lock lives in that sibling's own profile YAML, not the primary's.
		var siblingOff map[string]bool
		if siblingProfile, perr := pm.Get(ctx, r.game.ID, p.Name); perr == nil {
			siblingOff = disabledKeysOf(siblingProfile)
			if ref := siblingProfile.FindRef(sibling.SourceID, sibling.ID); ref != nil && ref.Locked {
				locked = append(locked, p.Name)
				// #142 round 5: also name -s (in addition to the -p this
				// warning already carried) - resolveSource must otherwise
				// disambiguate on its own whenever more than one source
				// is configured, which a copy-pasted remedy shouldn't
				// depend on.
				msg := fmt.Sprintf("%s is locked at v%s in profile %s; run 'lmm mod lock -s %s -p %s %s <version>' or unlock with 'lmm mod unlock -s %s -p %s %s' instead of rewriting it", sibling.Name, ref.Version, p.Name, sibling.SourceID, p.Name, sibling.ID, sibling.SourceID, p.Name, sibling.ID)
				if sibling.Deployed {
					msg += "; its deployment may be broken until the lock is moved or cleared"
				}
				r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Warning: " + msg})
				continue
			}
		} else if cerr := ctx.Err(); cerr != nil {
			// Ruling 16 (C): a lock gate that cannot read the profile
			// reports "no lock" - correct for a missing or corrupt file,
			// wrong for a cancellation, which would degrade this gate open
			// for every remaining sibling.
			cancelErr = cerr
			break
		}
		// (A missing/unreadable sibling profile falls through - matches
		// ApplyUpdate/ApplyRollback's own precedent: a lock cannot exist in
		// an unloadable profile.)

		if err := pm.UpsertMod(ctx, r.game.ID, p.Name, domain.ModReference{
			SourceID: sibling.SourceID,
			ModID:    sibling.ID,
			Version:  effective,
			FileIDs:  sibling.FileIDs,
		}); err != nil {
			// Ruling 16 (B): this write PRECEDES its DB half
			// (setModVersion below), so UpsertMod itself failing or being
			// cancelled HERE leaves nothing half-committed - unlike the
			// completing writes, which finish under context.WithoutCancel.
			if cerr := ctx.Err(); cerr != nil {
				cancelErr = cerr
				break
			}
			failed = append(failed, fmt.Sprintf("%s (%v)", p.Name, err))
			r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Warning: could not repair profile %s: %v", p.Name, err)})
			continue
		}

		// If UpsertMod above SUCCEEDED and the cancellation instead lands
		// HERE, the sibling's profile ref is already on the new version
		// while its DB row still holds the old one - the same drift
		// completeDBWrite exists to prevent, on the (B) side of the pair.
		// Pre-existing (UpsertMod was ctx-less and always ran at 1d68cd0,
		// so this window is not new) and self-healing: `verify --fix` is
		// convergent, so the next run repairs it (task 18 re-review round
		// 2, NEW-3).
		if err := r.svc.setModVersion(ctx, sibling.SourceID, sibling.ID, sibling.GameID, p.Name, effective); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", p.Name, err))
			r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Warning: could not repair profile %s: %v", p.Name, err)})
			continue
		}
		sibling.Version = effective

		relink := sibling.Deployed && sibling.LinkMethod == domain.LinkSymlink
		if relink && !live.allows(p.Name, sibling, siblingOff) {
			relink = false
			notLinked = append(notLinked, live.declined(p.Name, sibling))
			r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Note: " + live.declined(p.Name, sibling)})
		}
		if relink {
			installErr, recordErr, undeployErr := r.relinkDeployedRow(ctx, p.Name, sibling)
			if undeployErr != nil {
				// Non-fatal (see relinkDeployedRow's doc), but surfaced in
				// both output modes (PR #154 Copilot) via its own parts
				// entry below - reported BEFORE the install-failure branch
				// so it reaches the note either way. Not counted in
				// failedCount: with a successful install nothing is left
				// broken, and a failed one already counts itself.
				undeployWarns = append(undeployWarns, fmt.Sprintf("%s (%v)", p.Name, undeployErr))
				r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Warning: undeploy %s in profile %s: %v", sibling.Name, p.Name, undeployErr)})
			}
			if installErr != nil {
				if saveErr := r.svc.setModDeployed(ctx, sibling.SourceID, sibling.ID, sibling.GameID, p.Name, false); saveErr != nil {
					failed = append(failed, fmt.Sprintf("%s (relinking deployed files: %v; also failed to clear deployed flag: %v)", p.Name, installErr, saveErr))
				} else {
					failed = append(failed, fmt.Sprintf("%s (relinking deployed files: %v)", p.Name, installErr))
				}
				r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Warning: could not repair profile %s: %v", p.Name, installErr)})
				// The version correction (DB + profile, above) stands, but
				// the deployment itself is still broken - report this as a
				// failure, not a clean "Repaired" success.
				continue
			}
			if recordErr != nil {
				// Non-fatal (DeployProfile's own precedent): the sibling's
				// deployment is fixed; only its recorded method is stale.
				// Not counted in failedCount - unlike the failures above,
				// nothing here is left broken on disk - but still surfaced
				// in both output modes via its own parts entry below.
				methodNotes = append(methodNotes, fmt.Sprintf("%s (%v)", p.Name, recordErr))
				r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Warning: could not record link method for profile %s: %v", p.Name, recordErr)})
			}
		}

		repaired = append(repaired, p.Name)
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Repaired (profile %s): %s → %s", p.Name, recorded, effective), Fixed: true})
	}

	var parts []string
	if len(repaired) > 0 {
		parts = append(parts, fmt.Sprintf("also repaired in profile(s): %s", strings.Join(repaired, ", ")))
	}
	if len(failed) > 0 {
		parts = append(parts, fmt.Sprintf("repair FAILED in profile(s): %s", strings.Join(failed, ", ")))
	}
	if len(differs) > 0 {
		parts = append(parts, fmt.Sprintf("differs in file selection in profile(s): %s (run verify --fix -p <profile>)", strings.Join(differs, ", ")))
	}
	if len(locked) > 0 {
		parts = append(parts, fmt.Sprintf("locked in profile(s): %s (move the lock or unlock instead)", strings.Join(locked, ", ")))
	}
	if len(methodNotes) > 0 {
		parts = append(parts, fmt.Sprintf("could not record link method in profile(s): %s", strings.Join(methodNotes, ", ")))
	}
	if len(undeployWarns) > 0 {
		parts = append(parts, fmt.Sprintf("undeploy warning in profile(s): %s", strings.Join(undeployWarns, ", ")))
	}
	parts = append(parts, notLinked...)
	return strings.Join(parts, "; "), len(failed) + len(differs) + len(locked), cancelErr
}

// liveRelinker decides which rows a version repair may re-link (#444). A
// symlink re-link writes into the game directory, and a game directory
// holds one profile's deployment - the active one's - so only a row of that
// profile, enabled and not marked off in its document, has links there to
// repair. Every other row's `deployed` flag is history: a profile switch
// made before the upgrade left it set on each row it switched away from,
// and a disable before #183 left it set too. Re-linking such a row would put
// a mod live that no active profile asked for.
type liveRelinker struct {
	// profile is the active profile, "" when it could not be resolved -
	// in which case nothing is re-linked (err says why).
	profile string
	err     error
}

// liveRelinker resolves the active profile once for a repair.
func (r *verifyRun) liveRelinker(ctx context.Context) liveRelinker {
	profile, err := r.svc.liveProfile(ctx, r.game.ID)
	return liveRelinker{profile: profile, err: err}
}

// allows reports whether mod, a row of profileName whose document marks
// off exactly the keys in off, may be re-linked.
func (l liveRelinker) allows(profileName string, mod *domain.InstalledMod, off map[string]bool) bool {
	return l.err == nil && profileName == l.profile && mod.Enabled && !off[domain.ModKey(mod.SourceID, mod.ID)]
}

// declined says why mod, a row of profileName, was not re-linked.
func (l liveRelinker) declined(profileName string, mod *domain.InstalledMod) string {
	switch {
	case l.err != nil:
		return fmt.Sprintf("not re-linked in profile %s: %v", profileName, l.err)
	case profileName != l.profile:
		return fmt.Sprintf("not re-linked in profile %s: it is not active (%s is), so none of its files are live - `lmm profile switch %s` deploys it", profileName, l.profile, profileName)
	default:
		return fmt.Sprintf("not re-linked in profile %s: %s is switched off there - `lmm mod enable -p %s %s` deploys it", profileName, mod.Name, profileName, mod.ID)
	}
}

// relinkDeployedRow re-runs the installer for a row recorded as a symlink
// deployment whose links dangle after a cache re-key, building the installer
// from profileName's EFFECTIVE link method (profile > game > global, #81) -
// not the game-level one (#152): a profile-level copy/hardlink override
// would otherwise be "repaired" back to the game's method, re-introducing
// exactly the drift verify exists to fix. The method is resolved once (the
// same single-resolve shape as DeployProfile, internal/core/deploy.go) and,
// on a successful install, recorded on the row via SetModLinkMethod exactly
// like DeployProfile records its own deploys - the row was just re-linked
// with the effective method, and leaving it claiming the old one would be a
// new record-vs-reality drift. The write is skipped when the method didn't
// change; on success mod.LinkMethod is updated in place.
//
// The helper does no reporting of its own - the caller owns it all, since
// the primary and sibling sites surface things differently. installErr is
// the Install failure (the caller also owns clearing Deployed);
// undeployErr is an Uninstall failure, which is deliberately NOT fatal
// (DeployProfile's own precedent): one that still lets Install succeed
// left nothing broken - every file was rewritten - and one that does break
// Install surfaces through installErr too, so undeployErr can accompany
// installErr as context. recordErr is a SetModLinkMethod failure after a
// SUCCESSFUL install, likewise non-fatal: the deployment itself is fixed,
// only the recorded method is stale, and failing the whole repair over it
// would misreport a fixed deployment as broken. installErr and recordErr
// are mutually exclusive. A GetEffectiveLinkMethod failure (#189: an invalid
// profile link_method) is reported as installErr too - it happens before
// anything is touched, same as any other reason no method could be
// resolved to install with.
//
// #224 Task 5: ported verbatim from cmd/lmm/verify.go's relinkDeployedRow
// (pre-refactor) - the cmd parameter is replaced by an explicit ctx
// (redownloadModFile's own precedent), and svc/game come from the
// verifyRun receiver.
func (r *verifyRun) relinkDeployedRow(ctx context.Context, profileName string, mod *domain.InstalledMod) (installErr, recordErr, undeployErr error) {
	method, err := r.svc.GetEffectiveLinkMethod(ctx, r.game, profileName)
	if err != nil {
		return err, nil, nil
	}
	installer := r.svc.newInstallerWithLinker(r.game, r.svc.getLinker(method))
	// Undeploy-then-install, the same shape DeployProfile uses
	// (internal/core/deploy.go) and for the same reason: dst still holds
	// whatever the previous deployment left behind (here, the dangling
	// symlinks the cache re-key orphaned), and only the symlink and
	// hardlink linkers' Deploy clear an existing dst themselves - the copy
	// linker's OpenFile would follow (or trip over) a stale symlink instead
	// of replacing it.
	undeployErr = installer.Uninstall(ctx, r.game, &mod.Mod, profileName)
	if err := installer.Install(ctx, r.game, &mod.Mod, profileName); err != nil {
		return err, nil, undeployErr
	}
	if method != mod.LinkMethod {
		if err := r.svc.setModLinkMethod(ctx, mod.SourceID, mod.ID, mod.GameID, profileName, method); err != nil {
			return nil, err, undeployErr
		}
		mod.LinkMethod = method
	}
	return nil, nil, undeployErr
}

// rebuildPerFileEntry rebuilds the whole cache entry of a mod recorded per
// file (#634) - every file the row installed, layered in its canonical
// order, refused before anything is committed unless it resolves to the
// row's own variant - and returns fileID's result.
func (r *verifyRun) rebuildPerFileEntry(ctx context.Context, mod *domain.InstalledMod, mapped *domain.Mod, pool []domain.DownloadableFile, fileID string, fx fomodInput) (*DownloadModResult, error) {
	var all []*domain.DownloadableFile
	for _, id := range mod.FileIDs {
		for i := range pool {
			if pool[i].ID == id {
				all = append(all, &pool[i])
				break
			}
		}
	}
	if len(all) != len(mod.FileIDs) {
		return nil, fmt.Errorf("%s: not every installed file is still offered, so its entry cannot be rebuilt", mod.Name)
	}
	fx.fileIDs = mod.FileIDs
	variant := mod.Variant
	sink := r.downloadWarningSink()
	results, _, err := r.svc.downloadModFiles(ctx, r.svc.GetGameCache(r.game), mod.SourceID, r.game, mapped, all, fx,
		modFileHooks{requireVariant: &variant, sink: func(int, *domain.DownloadableFile) EventSink { return sink }})
	if err != nil {
		return nil, err
	}
	for i, f := range all {
		if f.ID == fileID {
			return results[i], nil
		}
	}
	return nil, fmt.Errorf("file %s not found in mod", fileID)
}
