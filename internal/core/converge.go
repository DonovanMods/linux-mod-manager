// Package core provides business logic orchestration for lmm.
// converge.go holds convergeDeployedFiles (#168/#212): a remove-only
// reconciliation of a profile's deployed state against current reality. It
// never deploys and never modifies file content - the counterpart deploy
// path (deployableFiles, #210) decides what SHOULD be linked; convergence
// only ever removes things that should no longer be there.
package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// ConvergedFile describes one game-directory path convergence found to be
// stale, either because a DB row says a mod owns it but that mod no longer
// provides it (SourceID/ModID set), or because it is a dangling symlink into
// an lmm cache root with no DB row at all (SourceID/ModID empty - a "sweep
// find").
type ConvergedFile struct {
	Path string `json:"path"` // relative to Root
	// Root is absent for the mod_path, "install_path" for a file deployed
	// under the game root (#629).
	Root     domain.DeployRoot `json:"root,omitzero"`
	Reason   string            `json:"reason"`              // "no longer provided by <source>/<mod>" | "dangling link into lmm cache"
	SourceID string            `json:"source_id,omitempty"` // owning mod when known ("" for sweep finds with no row)
	ModID    string            `json:"mod_id,omitempty"`
}

// ConvergeResult is convergeDeployedFiles' outcome. Removed's meaning
// depends on dryRun: with dryRun=true it lists every candidate detection
// would act on (no mutation happened, so nothing can have failed); with
// dryRun=false it lists ONLY paths that were SUCCESSFULLY removed - a path
// whose Undeploy or os.Remove failed is never added here, even though it
// was a genuine candidate. Callers that report counts ("removed N") must
// read Removed's length, not the number of candidates detection found;
// per-item failures are surfaced via the returned joined error instead.
type ConvergeResult struct {
	Removed []ConvergedFile `json:"removed"`

	// lastCopies is every removal candidate the row pass kept because the
	// deployed copy is the only one left (#645, lastCopyKept): verify
	// reports each as a cache_incomplete finding. Not part of the wire
	// document.
	lastCopies []lastCopy

	// moved is every removal candidate the row pass kept because its mod now
	// belongs somewhere it is not deployed yet (#697, movedTo): verify
	// reports each, and a deploy moves it. Not part of the wire document.
	moved []ConvergedFile
}

// lastCopy is a deployed path convergence kept because it is the last copy
// of a lost cache member lmm cannot download again (#645): ModName is for
// verify's finding, Reason the note.
type lastCopy struct {
	ConvergedFile
	modName string
}

// convergeDeployedFiles reconciles gameDir/profileName's on-disk state
// against current reality in two passes, remove-only:
//
//  1. Row pass: every deployed_files row whose path is no longer in the
//     UNION of every installed mod's (enabled AND disabled) current
//     deployableFiles set is stale and gets undeployed + its row deleted.
//     The union guard is deliberate: a path stays untouched as long as ANY
//     installed mod still claims it, even if the row's own owning mod no
//     longer does - this protects in-flight ownership churn (a file that
//     changed hands between mods, or is about to on the next deploy) from
//     being yanked out from under a still-valid claim.
//
//     A mod whose cache entry is WHOLLY absent (deployableFiles returns
//     fs.ErrNotExist, not "zero files") is a special case (fix round 2
//     Finding 2): it is UNKNOWN provenance, never "provides nothing" - the
//     same principle as #144's bare-marker rule. Judging it "provides
//     nothing" would delete a still-working copy/hardlink deployment (a
//     regular file, not a symlink - the row pass is the only thing that
//     could ever remove it) exactly when verify couldn't repair the cache
//     that would let it prove otherwise. Such a mod's rows are therefore
//     skipped entirely in the row pass - never undeployed, never marked
//     handled, and never judged by bookkeeping (provenance being unknown
//     means there is nothing to judge THEM by). Deliberately NOT marked
//     handled (round 2 correction: an earlier draft of this fix did mark
//     them handled, which wrongly let a still-dangling symlink among these
//     rows survive forever): each such path instead falls through
//     unclaimed into the sweep pass below, which judges it purely by
//     PHYSICAL evidence instead - a dangling cache-pointing symlink is
//     itself its own provenance and gets swept (best-effort cleaning up
//     its now-orphaned row too), while a regular file (a copy/hardlink
//     deployment) is never a sweep candidate at all and simply survives,
//     row intact.
//
//     A mod whose entry is there but lost files its row records (#642,
//     lostCacheFiles) keeps every path it no longer provides: the cache is
//     what is wrong, not the deployment, and verify reports the loss and
//     re-downloads it. Those rows are claimed, so the sweep keeps a link
//     the loss left dangling too.
//
//     A row no download can rebuild (#645, cannotRedownload: a local
//     import, an archive variant, a row recording no source file) whose
//     entry carries the identity marker keeps a removal candidate that is
//     a regular file under copy or hardlink deploy (lastCopyKept): the
//     entry lost that member - by whatever route lostCacheFiles cannot see
//     - and the deployed copy is the only one left. It is kept, record and
//     all, and returned in ConvergeResult.lastCopies for verify to report
//     as cache_incomplete. A symlink into a lost member still goes:
//     removing a dangling link loses nothing.
//
//     A file whose mod now provides it somewhere no record of the profile
//     names (#697, movedTo) - the game's adapter changed, or the entry was
//     filled again with another layout - is kept too, and returned in
//     ConvergeResult.moved: this pass never deploys, so removing it would
//     take the file out of the game.
//
//  2. Sweep pass: walks gameDir for symlinks with no CLAIMED DB row - "no
//     surviving row" (a row the row pass judged and kept, or deleted) OR
//     "an unknown-provenance mod's row, deliberately left unclaimed" (the
//     round-2 Finding 2 case above) - whose target resolves under this
//     game's effective cache root(s) and whose target is now missing
//     (dangling). Regular files are NEVER touched by the sweep - only the
//     row pass ever removes non-symlink content, and only when a row says
//     so. A symlink pointing outside every cache root, or one whose target
//     still exists (the merged-pak shape: content deliberately left
//     content-addressed with no row), is left alone. "Cache root(s)" is
//     plural (fix round 2 Finding 1): a game with a per-game CachePath
//     override still keeps globally-cached content in the GLOBAL cache
//     root too - CachePath augments, it never migrates existing content -
//     so a target is cache-pointing if it falls under EITHER root.
//
// Every per-item failure (an Undeploy or a sweep os.Remove) is collected and
// returned as one joined error after all mods/paths are processed - it does
// not abort the pass, and the returned *ConvergeResult.Removed reflects
// exactly what succeeded (see ConvergeResult's doc comment: a failed item is
// never added to Removed, only to the joined error). ctx is checked between
// mods during the row pass and periodically during the directory walk.
// dryRun (Ruling 7) survives here until PlanDeploy subsumes it in Phase 3;
// verify --fix is the only caller, and it passes !opts.Fix. Callers that
// mutate (dryRun == false) must already hold the mutation slot - the exported
// wrapper that used to take it for them had no frontend callers left and was
// ratcheted away in #293.
func (s *Service) convergeDeployedFiles(ctx context.Context, game *domain.Game, profileName string, dryRun bool) (*ConvergeResult, error) {
	// #636: records in an unresolved prefix cannot be judged.
	if err := refusePrefixRecords(ctx, s.db, game); err != nil {
		return nil, err
	}
	mods, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("getting installed mods: %w", err)
	}

	gameCache := s.GetGameCache(game)
	// #353: one adapter resolution for the whole sweep (see conflicts.go).
	gameAdapter, err := s.AdapterFor(game)
	if err != nil {
		return nil, err
	}

	// provided is the union of every installed mod's current deployable set
	// (#210's resolver - the same provenance source deploy itself uses),
	// enabled AND disabled: a disabled mod's rows may still linger (disable
	// undeploys files but doesn't always clear every row), and its cache
	// entry may still legitimately claim a path some OTHER mod's row names.
	provided := make(map[domain.DeployPath]bool)
	// unknownProvenance holds every mod (by ModKey) whose cache entry is
	// wholly absent - see the row-pass doc above (Finding 2): such a mod's
	// rows must be skipped, not judged "no longer provided".
	unknownProvenance := make(map[string]bool)
	// own is each mod's own deployable set (#642): what its entry still
	// provides, for lostCacheFiles' judgement of an entry that cannot vouch
	// for its files by their markers.
	own := make(map[string]map[domain.DeployPath]bool, len(mods))
	items := make(map[string][]deployItem, len(mods)) // the same, for movedTo
	for _, m := range mods {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files, err := deployableFiles(gameCache, gameAdapter, game, modCacheKey(game.ID, m.Mod), m.ModType)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				unknownProvenance[domain.ModKey(m.SourceID, m.ID)] = true
				continue // absent cache entry: unknown provenance, not "provides nothing"
			}
			return nil, fmt.Errorf("listing deployable files for %s: %w", domain.ModKey(m.SourceID, m.ID), err)
		}
		mine := make(map[domain.DeployPath]bool, len(files))
		for _, f := range files {
			provided[f.path] = true
			mine[f.path] = true
		}
		own[domain.ModKey(m.SourceID, m.ID)] = mine
		items[domain.ModKey(m.SourceID, m.ID)] = files
	}

	method, err := s.GetEffectiveLinkMethod(ctx, game, profileName)
	if err != nil {
		return nil, fmt.Errorf("resolving effective link method: %w", err)
	}
	lnk := s.getLinker(method)

	// #445 gate 2, G2-1: a path another game records is never removed.
	others, err := s.otherGamesRecording(ctx, game)
	if err != nil {
		return nil, err
	}
	// #462: the game directory holds the active profile's mods. For another
	// profile a stale record's file goes only as a recorded-only purge's
	// would (keptPath), and the sweep - which judges links no row of this
	// profile claims - is the active profile's to run.
	live, recordedOnly, err := s.profileScope(ctx, game.ID, profileName)
	if err != nil {
		return nil, err
	}
	records, err := s.db.DeployedPathRecords(ctx, game.ID)
	if err != nil {
		return nil, fmt.Errorf("listing deployed files: %w", err)
	}
	var kept func(path domain.DeployPath, m domain.InstalledMod, jd deployedJudge) (PurgeKeptPath, bool)
	if recordedOnly {
		listed, err := s.liveListedMods(game.ID, live)
		if err != nil {
			return nil, err
		}
		installer := s.getInstaller(game)
		kept = func(path domain.DeployPath, m domain.InstalledMod, jd deployedJudge) (PurgeKeptPath, bool) {
			row := db.DeployedPath{Path: path, SourceID: m.SourceID, ModID: m.ID}
			// #469 (b), as the recorded-only purge judges it: a regular
			// file where this profile recorded a link is the user's - by the
			// method the mod's row was deployed with, as recordedPaths
			// reads it. The #466 judge cannot say so: a link's record
			// carries no fingerprint.
			if m.LinkMethod == domain.LinkSymlink && !installer.notLinkerOwned(game, path.Rel) && replacedLink(deployTarget(game, path)) && !ownCopy(ctx, jd, path, deployTarget(game, path)) {
				return keptPathOf(path, PurgeKeptPath{Reason: PurgeKeptUserFile, Note: replacedLinkNote}), true
			}
			return keptPath(ctx, row, profileName, live, recordsUnder(game, game, records[path]), listed, others, installer, jd)
		}
	}

	// #451: a row recorded under another mod_path says nothing about what
	// is at its path under this one. The row pass leaves it alone - a purge
	// clears it - and verify reports the move (modPathPass).
	strandedPaths, err := s.strandedRowPaths(ctx, game, profileName)
	if err != nil {
		return nil, err
	}

	// #697: what the profile has deployed, for movedTo.
	waiting := func(it deployItem) bool {
		return !slices.ContainsFunc(records[it.path], func(r db.PathRecord) bool { return r.Profile == profileName })
	}

	result := &ConvergeResult{}
	handled := make(map[domain.DeployPath]bool) // every row path the row pass actually judged (kept or removed)
	var errs []error

	cacheRoots := s.cacheRoots(game)

	// --- Row pass ---
	for _, m := range mods {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		rows, err := s.db.GetDeployedFilesForMod(ctx, game.ID, profileName, m.SourceID, m.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("getting deployed files for %s: %w", domain.ModKey(m.SourceID, m.ID), err))
			continue
		}
		unknown := unknownProvenance[domain.ModKey(m.SourceID, m.ID)]
		// #642: a mod whose entry lost files keeps every path it no longer
		// provides - its cache, not its deployment, is what is wrong, and
		// verify reports it and re-downloads it. Kept, never removed, and
		// claimed, so the sweep below does not take a now-dangling link
		// either.
		lostEntry := !unknown && s.entryLostFiles(gameCache, game, &m, rows, own, strandedPaths, provided, &errs)
		// #645: a row lmm cannot download again keeps a copy the removal
		// would otherwise take - see lastCopyKept. Asked lazily, once.
		var irreplaceableAsked, irreplaceableRow bool
		irreplaceable := func() bool {
			if !irreplaceableAsked {
				irreplaceableAsked = true
				irreplaceableRow = cannotRedownload(&m) && stampedEntry(gameCache.ModPath(modCacheKey(game.ID, m.Mod)))
			}
			return irreplaceableRow
		}
		for _, path := range rows {
			// A deployed_files row is bookkeeping, not truth: a corrupted or
			// hand-edited relative_path (absolute, or escaping the game dir
			// via "..") must never steer a removal outside game.ModPath.
			// IsLocal is the exact contract needed: relative, no escape, no
			// absolute. The row itself is deliberately left alone here -
			// deleting records based on corrupt data is its own hazard; the
			// error surfaces it to the user as a verify warning via the
			// joined-error path instead.
			if !filepath.IsLocal(filepath.FromSlash(path.Rel)) {
				errs = append(errs, fmt.Errorf("skipping unsafe deployed-file record %q for %s/%s", path, m.SourceID, m.ID))
				continue
			}
			if strandedPaths[path] {
				continue
			}
			if unknown {
				// Finding 2 (round 2): unknown provenance is never judged by
				// bookkeeping - deliberately NOT marked handled, so this path
				// falls through to the sweep pass, which judges it by
				// physical evidence instead (see the function doc above).
				continue
			}
			handled[path] = true
			if provided[path] || lostEntry {
				continue
			}

			cf := ConvergedFile{
				Path:     relOf(path),
				Root:     rootOf(path),
				Reason:   fmt.Sprintf("no longer provided by %s/%s", m.SourceID, m.ID),
				SourceID: m.SourceID,
				ModID:    m.ID,
			}
			dstPath := deployTarget(game, path)
			if m.Enabled && !recordedOnly {
				to, same, ok := movedTo(path, dstPath, items[domain.ModKey(m.SourceID, m.ID)], waiting, func(member string) string {
					return gameCache.GetFilePath(modCacheKey(game.ID, m.Mod), member)
				})
				// #645: a last copy is that before it is a moved file.
				if ok && (same || !irreplaceable() || !lastCopyKept(m.LinkMethod, method, dstPath)) {
					cf.Reason = fmt.Sprintf("%s/%s now belongs at %s", m.SourceID, m.ID, to)
					if _, err := os.Lstat(dstPath); errors.Is(err, fs.ErrNotExist) {
						cf.Reason += "; no file is at its old place, so a deploy only has to put it there"
					} else if !same {
						cf.Reason += "; its content there is different, so a deploy leaves this copy for you to delete"
					}
					result.moved = append(result.moved, cf)
					continue
				}
			}
			// #466: the user's file is kept, reported, and no longer
			// tracked, as a purge does it - asked first, so a changed file
			// another game also records is reported as the user's (review
			// D5). One that could not be judged keeps its record too.
			jd := deployedJudge{db: s.db, game: game, profile: profileName, cacheRoots: cacheRoots, others: others,
				cached: (&cachedMod{cache: gameCache, game: game, mod: &m.Mod, method: m.LinkMethod}).fileFor}
			j := jd.judge(ctx, path, dstPath)
			if j.verdict == deployedUsers {
				errs = append(errs, errors.New(userFileNote(path, j.reason)))
				if !dryRun && !j.unchecked {
					if err := s.db.DeleteDeployedFile(ctx, game.ID, profileName, path); err != nil {
						errs = append(errs, fmt.Errorf("deleting deployed-file record for %s: %w", path, err))
					} else if store := s.originalsStoreFor(game.ID); store != nil {
						store.markKeptUser(path)
					}
				}
				continue
			}
			// The file stays for the game that records it, reported as
			// every other item this pass does not remove is; this stale
			// record goes, as a purge's does.
			if held, ok := heldElsewhere(others, path, dstPath); ok {
				errs = append(errs, errors.New(held.removalNote()))
				if !dryRun {
					if err := s.db.DeleteDeployedFile(ctx, game.ID, profileName, path); err != nil {
						errs = append(errs, fmt.Errorf("deleting deployed-file record for %s: %w", path, err))
					}
				}
				continue
			}
			if kept != nil {
				if k, ok := kept(path, m, jd); ok {
					errs = append(errs, fmt.Errorf("%s was left in place: %s", path, k.describe()))
					if !dryRun && k.Reason.DropsRecord() {
						if err := s.db.DeleteDeployedFile(ctx, game.ID, profileName, path); err != nil {
							errs = append(errs, fmt.Errorf("deleting deployed-file record for %s: %w", path, err))
						}
					}
					continue
				}
			}
			// #645: the removal would take the last copy of a member the
			// entry lost and no download can put back. Kept, record and
			// all, and reported by verify as cache_incomplete.
			if irreplaceable() && lastCopyKept(m.LinkMethod, method, dstPath) {
				kept := cf
				kept.Reason = deployedGoneNote([]domain.DeployPath{path})
				result.lastCopies = append(result.lastCopies, lastCopy{ConvergedFile: kept, modName: m.Name})
				continue
			}
			if dryRun {
				result.Removed = append(result.Removed, cf)
				continue
			}

			if err := removeDeployed(linkerFor(lnk, game, path), dstPath, j.verdict == deployedOurs && j.regular); err != nil {
				errs = append(errs, fmt.Errorf("undeploying %s: %w", path, err))
				continue
			}
			if j.verdict == deployedUnverified {
				if store := s.originalsStoreFor(game.ID); store != nil {
					store.noteUnverified(path, j.legacy)
				}
			}
			// Coordinator ruling on review note 13: a convergence removes
			// a file lmm deployed, so whatever that file displaced goes
			// back at the same moment - the same contract uninstall and
			// purge follow.
			if store := s.originalsStoreFor(game.ID); store != nil {
				root, rel := originalRootOf(path)
				if _, err := store.release(root, rel, dstPath); err != nil {

					store.noteFailure(fmt.Sprintf(
						"could not put back the file lmm replaced at %s; `lmm snapshot restore` can still do it: %v", dstPath, err))
				}
			}
			result.Removed = append(result.Removed, cf)
			if err := s.db.DeleteDeployedFile(ctx, game.ID, profileName, path); err != nil {
				errs = append(errs, fmt.Errorf("deleting deployed-file record for %s: %w", path, err))
			}
		}
	}

	// --- Sweep pass ---
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if recordedOnly {
		if len(errs) > 0 {
			return result, errors.Join(errs...)
		}
		return result, nil
	}

	checked := 0
	walkErr := filepath.WalkDir(game.ModPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == game.ModPath && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll // never deployed: nothing to sweep
			}
			// Fix round 2 Finding 4: a directory read error (e.g. permission
			// denied) must not abort the ENTIRE sweep - record it and skip
			// just that subtree, so a dangling link elsewhere still gets
			// found. WalkDir invokes the callback with d describing the
			// directory itself when its ReadDir call is what failed; any
			// other error (e.g. a non-directory Lstat failure) keeps the
			// prior abort-the-walk behavior.
			if d != nil && d.IsDir() {
				errs = append(errs, fmt.Errorf("reading directory %s: %w", path, err))
				return fs.SkipDir
			}
			return err
		}

		checked++
		if checked%200 == 0 {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
		}

		if d.IsDir() || d.Type()&fs.ModeSymlink == 0 {
			return nil // sweep only ever considers symlinks
		}

		rel, relErr := filepath.Rel(game.ModPath, path)
		if relErr != nil {
			return nil
		}
		if handled[domain.ModPathFile(rel)] {
			return nil // row pass already decided this path's fate
		}

		target, readErr := os.Readlink(path)
		if readErr != nil {
			return nil
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		target = filepath.Clean(target)
		if !underAnyCacheRoot(target, cacheRoots) {
			return nil // not under any of this game's cache roots: foreign link
		}

		if _, statErr := os.Stat(path); !errors.Is(statErr, fs.ErrNotExist) {
			return nil // target still exists (or a non-ErrNotExist stat failure): leave it
		}

		cf := ConvergedFile{
			Path:   rel,
			Reason: "dangling link into lmm cache",
		}
		if dryRun {
			result.Removed = append(result.Removed, cf)
			return nil
		}

		if err := os.Remove(path); err != nil {
			errs = append(errs, fmt.Errorf("removing dangling link %s: %w", rel, err))
			return nil
		}
		result.Removed = append(result.Removed, cf)
		_ = s.db.DeleteDeployedFile(ctx, game.ID, profileName, domain.ModPathFile(rel)) // best-effort: no row typically exists here

		return nil
	})
	if walkErr != nil {
		if errors.Is(walkErr, context.Canceled) || errors.Is(walkErr, context.DeadlineExceeded) {
			return result, walkErr
		}
		errs = append(errs, fmt.Errorf("sweeping %s: %w", game.ModPath, walkErr))
	}

	if len(errs) > 0 {
		return result, errors.Join(errs...)
	}
	return result, nil
}

// entryLostFiles reports whether m's cache entry lost files the row pass
// would otherwise judge by (#642): asked only when some of its recorded
// rows is a removal candidate, so a mod whose entry provides everything it
// deployed costs nothing. A check that fails is collected into errs and
// reads as lost - never remove what cannot be judged.
func (s *Service) entryLostFiles(gameCache *cache.Cache, game *domain.Game, m *domain.InstalledMod, rows []domain.DeployPath, own map[string]map[domain.DeployPath]bool, stranded, provided map[domain.DeployPath]bool, errs *[]error) bool {
	candidate := false
	for _, p := range rows {
		if !provided[p] && !stranded[p] {
			candidate = true
			break
		}
	}
	if !candidate {
		return false
	}
	key := domain.ModKey(m.SourceID, m.ID)
	lost, err := lostCacheFiles(gameCache, modCacheKey(game.ID, m.Mod), m.FileIDs, func() ([]domain.DeployPath, error) {
		return unprovidedPaths(rows, own[key], stranded), nil
	})
	if err != nil {
		*errs = append(*errs, fmt.Errorf("checking the cache entry of %s: %w", key, err))
		return true
	}
	return len(lost) > 0
}

// movedTo is where the file recorded at stale, standing at dst, belongs now
// (#697): the item of its mod's current files with the same file name that is
// waiting to be deployed. same reports that removing dst loses nothing - it
// is a link, or has the content of the item's cached copy - and such an item
// is preferred: a name alone proves little.
func movedTo(stale domain.DeployPath, dst string, items []deployItem, waiting func(deployItem) bool, cached func(member string) string) (to domain.DeployPath, same, ok bool) {
	for _, it := range items {
		if !strings.EqualFold(filepath.Base(it.member), filepath.Base(stale.Rel)) || !waiting(it) {
			continue
		}
		if losesNothing(dst, cached(it.member)) {
			return it.path, true, true
		}
		if !ok {
			to, ok = it.path, true
		}
	}
	return to, false, ok
}

// losesNothing reports whether dst can go without losing content: it is a
// link, or a regular file with the content of cached.
func losesNothing(dst, cached string) bool {
	info, err := os.Lstat(dst)
	if err != nil || !info.Mode().IsRegular() {
		return err == nil && info.Mode()&fs.ModeSymlink != 0
	}
	sum, size, err := hashFile(dst)
	if err != nil {
		return false
	}
	cachedSum, cachedSize, err := hashFile(cached)
	return err == nil && size == cachedSize && sum == cachedSum
}

// cannotRedownload reports whether no download can rebuild m's cache entry
// (#645): a local import has no source, an archive variant's tree is an
// archive its source does not list (#644), and a row that records no
// source file has nothing to name to a download.
func cannotRedownload(m *domain.InstalledMod) bool {
	return !redownloadRepairs(m) || len(m.FileIDs) == 0
}

// lastCopyKept reports whether the deployed file at dst, a removal
// candidate of a row lmm cannot download again whose entry carries the
// identity marker, is the last copy of the member its entry lost (#645):
// the mod was deployed by copy or hard link - by its row's recorded method
// or the profile's effective one - and dst is a regular file, not a link.
// A symlink into a lost member is dangling, and removing it loses nothing.
func lastCopyKept(rowMethod, method domain.LinkMethod, dst string) bool {
	if rowMethod == domain.LinkSymlink && method == domain.LinkSymlink {
		return false
	}
	info, err := os.Lstat(dst)
	return err == nil && info.Mode().IsRegular()
}

// strandedRowPaths is the paths of profileName's deployed-file rows in game
// that were recorded under a mod_path other than its current one (#451).
func (s *Service) strandedRowPaths(ctx context.Context, game *domain.Game, profileName string) (map[domain.DeployPath]bool, error) {
	rows, err := s.db.ListDeployedFiles(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("listing deployed files: %w", err)
	}
	paths := make(map[domain.DeployPath]bool)
	for _, row := range rows {
		if !underCurrentRoot(game, row.ModPath) {
			paths[row.Path] = true
		}
	}
	return paths, nil
}

// cacheRoots is every directory lmm-owned content for game can live under
// (fix round 2 Finding 1): the global cache dir ALWAYS applies, and
// game.CachePath is added on top when set - a per-game override augments
// the global root rather than replacing it as a valid home for lmm-owned
// content, so a target under EITHER root is cache-pointing.
func (s *Service) cacheRoots(game *domain.Game) []string {
	roots := []string{filepath.Clean(s.GlobalCacheDir())}
	if game.CachePath != "" {
		roots = append(roots, filepath.Clean(game.CachePath))
	}
	return roots
}

// underAnyCacheRoot reports whether target (already filepath.Clean'd) falls
// under one of roots - either equal to a root, or nested inside it (a
// separator-suffixed prefix match, so "/cache2" is never mistaken for a
// match against root "/cache"). Supports fix round 2 Finding 1: a game with
// a per-game CachePath override must still recognize the GLOBAL cache root
// as its own.
func underAnyCacheRoot(target string, roots []string) bool {
	for _, root := range roots {
		if target == root || strings.HasPrefix(target, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
