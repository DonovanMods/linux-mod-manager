// Package core: this file holds verify's check for a mod DEPLOYED OUTSIDE
// the loader directory (#424) - the loader tier's answer to the installs
// that happened before lmm recognised their archive layout.
//
// It is the other half of the plugin-folder fix. Teaching the normaliser
// shape F stops the bug happening again; it does nothing at all for a
// plugin already sitting in the game root, and nothing else in the engine
// can see one: the per-file walk asks whether the CACHE still holds the
// mod's files (it does), convergeDeployedFiles asks whether any installed
// mod still provides each deployed path (one does - this one), and
// loaderPluginLinkCheck asks whether the mod's BepInEx files are linked
// (it has none). Every check passes, and the plugin loads nothing.
//
// Only the loader tier can ask the question, because only it knows where a
// plugin BELONGS. And the repair has to start at the cache entry, because
// for a BepInEx game the cache entry's layout IS the game directory's
// layout: a plain re-deploy reads the same cache and puts the file straight
// back. So --fix re-lays the entry out through the normaliser and then
// re-deploys through the ordinary installer - and when the entry is a shape
// the normaliser will not rewrite, it says so instead of claiming a repair
// it cannot make.
package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
)

// loaderRelayoutRemedy is the reason a row carries when --fix cannot help:
// the cache entry is not a layout the normaliser rewrites, so re-deploying
// it would reproduce exactly the deployment being complained about.
//
// It names what the USER has to change, not what lmm could run again
// (#424 review, finding 2). An archive whose root mixes BepInEx/ with a
// plugin folder is placed this way BY the layout rules, so "re-import the
// archive so the rules run over a fresh copy" re-runs the identical ingest,
// reproduces the identical deployment and leaves the row exactly where it
// was - a remedy that is a dead end reads as worse than none at all.
// loaderContentRoot is the game-root directory a loader owns, and the one
// piece of BepInEx vocabulary this tier keeps after U3 moved the layout
// rules into internal/adapter/bepinex (#413).
//
// It is here rather than in the adapter because the question it answers is
// core's own: which of a mod's RECORDED DEPLOY ROWS sit outside the
// loader's tree, asked of deployed_files, and answered so core can REPAIR
// them - which is the half of "adapters report, core repairs" that stays
// here by design (§1, decision 6). It is a carry-out for the day a second
// loader adapter lands, at which point it becomes a question for the
// adapter rather than a constant; #353's own precedent for naming an
// adapter's vocabulary in core without importing it is
// Service.AdapterName's icarusAdapterID/bepinexAdapterID.
const loaderContentRoot = "BepInEx"

const loaderRelayoutRemedy = "lmm cannot place this mod's files under BepInEx/ on its own, and re-importing the same archive lays it out the same way - move its files under BepInEx/plugins/ inside the archive (or put them there by hand) and re-import it"

// loaderMisplacedDeployCheck reports an installed mod whose recorded deploy
// paths do not sit under BepInEx/ on a game that has BepInEx.
//
// The recorded rows are the question, not the disk: deployed_files is what
// `lmm mod files` prints and what the owner read when they found Jotunn in
// the game root, and a row is the only durable evidence that lmm put a file
// somewhere rather than the user doing it by hand.
//
// An ASSEMBLY outside BepInEx/ is the test, not merely a file. For a
// BepInEx game mod_path IS the game root, so a mod that legitimately writes
// into the game's own directories - a texture pack under
// <Game>_Data/ - has every one of its files "outside BepInEx/" and is not
// misplaced at all. A `.dll` is the difference: BepInEx loads assemblies
// and only from its own directories, so one sitting anywhere else is a
// plugin nothing will load, whatever else the mod ships.
func (r *verifyRun) loaderMisplacedDeployCheck(installedMods []domain.InstalledMod) {
	for i := range installedMods {
		mod := &installedMods[i]
		if err := r.ctx.Err(); err != nil {
			return
		}
		if mod.External {
			continue
		}
		if r.opts.ModFilter != "" && mod.ID != r.opts.ModFilter {
			continue
		}
		misplaced := r.misplacedLoaderRows(mod)
		if len(misplaced) == 0 {
			continue
		}

		// Asked BEFORE the row is written, so its one sentence is true when
		// the user reads it - the same reason loaderPluginLinkCheck resolves
		// its reason before reporting rather than after.
		repairable := r.cacheRelayoutApplies(mod)
		fixing := r.opts.Fix
		r.result.Issues++
		fixable, reason := r.deployRowFixability(repairable && !fixing, loaderRelayoutRefusal(repairable, fixing), repairable && fixing, true)
		r.finding(VerifyFinding{
			ModID: mod.ID, ModName: mod.Name, Status: "loader_deployed_outside_loader",
			Note: fmt.Sprintf("%d file(s) this mod deploys sit outside BepInEx/, including an assembly - starting with %s - so this game's loader reads none of them",
				len(misplaced), misplaced[0]),
			Fixable:       fixable,
			FixableReason: reason,
		}, VerifyEvent{})
		if !fixing || !repairable {
			continue
		}
		r.repairMisplacedLoaderDeploy(mod, len(misplaced))
	}
}

// loaderRelayoutRefusal is the row's reason half: an entry the normaliser
// will not rewrite names the remedy that does work, and an entry it will
// says the repair has already run (staleCompileRefusal's convention - by
// the time a --fix row is read, it is past being actionable).
func loaderRelayoutRefusal(repairable, fixing bool) string {
	if !repairable {
		return loaderRelayoutRemedy
	}
	if fixing {
		return "this --fix run already re-laid out and re-deployed this mod"
	}
	return ""
}

// misplacedLoaderRows lists the mod's recorded deploy paths that are not
// under BepInEx/, slash-separated and in row order - or nothing at all when
// none of them is an assembly, which is loaderMisplacedDeployCheck's test.
//
// All of them once one is, not just the assemblies: a plugin's .pdb, .xml
// and asset bundle are as misplaced as the .dll beside them and move with
// it, so the count the finding reports is the count the repair moves.
//
// A row under a directory the GAME itself owns is not misplaced at all and
// never counts - not even towards the assembly test (#424 review, finding
// 1). <Game>_Data/Managed/Assembly-CSharp.dll is an assembly outside
// BepInEx/ and is exactly where it belongs: the game's own engine reads
// that directory and BepInEx never will. It is adapter.GameOwnsDir
// that decides - the one copy of the disk test shape F is gated on too. The
// INPUTS differ, though: this check asks it with the profile's
// deployed_files rows, the re-layout with the cache entry's members, so
// for one run after an update drops a member the two can disagree; the
// next verify is clean (the repair self-heals).
//
// A row-lookup failure yields nothing: verify does not turn a DB read error
// into a layout accusation.
func (r *verifyRun) misplacedLoaderRows(mod *domain.InstalledMod) []string {
	rows, err := r.svc.GetDeployedFilesForMod(r.ctx, r.game.ID, r.profile, mod.SourceID, mod.ID)
	if err != nil {
		return nil
	}
	slashed := make([]string, 0, len(rows))
	for _, p := range rows {
		slashed = append(slashed, filepath.ToSlash(p))
	}
	// Memoised per root: the rule walks the game's directory, and a mod
	// with many rows under one root would otherwise walk it once per row.
	gameOwned := make(map[string]bool)
	var misplaced []string
	assembly := false
	for _, slash := range slashed {
		if strings.HasPrefix(slash, loaderContentRoot+"/") {
			continue
		}
		root, _, nested := strings.Cut(slash, "/")
		if nested {
			owned, asked := gameOwned[root]
			if !asked {
				owned = adapter.GameOwnsDir(r.game.InstallPath, root, slashed)
				gameOwned[root] = owned
			}
			if owned {
				continue
			}
		}
		if strings.EqualFold(path.Ext(slash), ".dll") {
			assembly = true
		}
		misplaced = append(misplaced, slash)
	}
	if !assembly {
		return nil
	}
	return misplaced
}

// cacheRelayoutApplies is the repair's precondition, asked as a pure DRY RUN
// over the cache entry's own member list: would the normaliser rewrite this
// entry, and would everything it produced land under BepInEx/?
//
// Both halves matter. "Would rewrite" rules out the entry a re-deploy could
// only reproduce; "lands under BepInEx/" rules out a rewrite that moves
// files without answering the complaint. Together they are what lets --fix
// promise something it can deliver.
//
// It reads the same member list the rebuild will (relativeFileMembers), and
// asks the same adapter, so the classification and the mutation cannot
// disagree about what is in the entry.
func (r *verifyRun) cacheRelayoutApplies(mod *domain.InstalledMod) bool {
	members, err := relativeFileMembers(r.cacheEntryPath(mod))
	if err != nil || len(members) == 0 {
		return false
	}
	slash := make([]string, len(members))
	for i, m := range members {
		slash[i] = filepath.ToSlash(m)
	}
	layout, err := r.svc.archiveLayout(r.game, mod.Name, slash)
	if err != nil || !layout.Applies() {
		return false
	}
	moved := false
	for _, m := range slash {
		dest, kept := layout.Rewrite(m)
		if !kept {
			continue
		}
		if !strings.HasPrefix(dest, loaderContentRoot+"/") {
			return false
		}
		if dest != m {
			moved = true
		}
	}
	return moved
}

// cacheEntryPath is the directory holding mod's cached files for this game.
func (r *verifyRun) cacheEntryPath(mod *domain.InstalledMod) string {
	return r.svc.GetGameCache(r.game).ModPath(cache.Key{GameID: r.game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant})
}

// repairMisplacedLoaderDeploy re-lays out the cache entry and re-deploys the
// mod in every profile that has it.
//
// The order is undeploy, re-lay out, re-deploy - not the relinkDeployedRow
// shape of undeploy-then-install around one unchanged entry - because the
// thing being repaired is the entry itself. Undeploying FIRST is what lets
// the ordinary installer see the paths it is removing (it reads them from
// the cache), so the misplaced files and their rows go away through the
// normal deploy path, and the directories they emptied are pruned by the
// prune that already belongs to an uninstall (#415).
//
// Every profile, not just this one: the cache entry is shared by every
// profile of the game holding this version, so moving its files out from
// under a sibling's deployment would leave that profile's rows pointing at
// paths nothing provides any more. The profile list is read FIRST and a
// failure to read it refuses the repair outright, because the alternative
// is mutating the entry without knowing who else is standing on it.
func (r *verifyRun) repairMisplacedLoaderDeploy(mod *domain.InstalledMod, count int) {
	// Undeploy, re-lay out, re-deploy: on a refused game none of it runs,
	// and the row - which already names the refusal - stays an issue
	// (#413).
	if err := r.refuseLiveDeploy(); err != nil {
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("--fix did not re-lay out %s: %s", mod.Name, deployRefusedReason(err))})
		return
	}
	holders, err := r.profilesDeploying(mod)
	if err != nil {
		r.failRelayout(mod, fmt.Sprintf("could not enumerate this game's profiles: %v", err))
		return
	}

	// Undeploy every holder while the entry still names the paths they
	// actually deployed. An Uninstall failure is not fatal, on
	// DeployProfile's own precedent: a path it could not remove surfaces
	// again as the re-deploy's own failure, or as a stale_deployment row.
	for _, holder := range holders {
		if err := holder.installer.Uninstall(r.ctx, r.game, &holder.mod.Mod, holder.profile); err != nil {
			r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail,
				Detail: fmt.Sprintf("undeploying %s from profile %s: %v", mod.Name, holder.profile, err)})
		}
	}

	if err := r.relayoutCacheEntry(mod); err != nil {
		// The entry is back as it was (relayoutCacheEntry's own undo), so
		// putting every holder back is putting back exactly what was there.
		r.redeployHolders(holders)
		r.failRelayout(mod, err.Error())
		return
	}

	var failures []string
	for _, holder := range holders {
		if holder.notLive != "" {
			r.takeDownHolder(holder)
			continue
		}
		if err := holder.installer.Install(r.ctx, r.game, &holder.mod.Mod, holder.profile); err != nil {
			failures = append(failures, fmt.Sprintf("%s (%v)", holder.profile, err))
			continue
		}
		r.recordHolderLinkMethod(holder)
	}
	if len(failures) > 0 {
		r.failRelayout(mod, "re-deploy failed for profile(s) "+strings.Join(failures, ", "))
		return
	}

	r.result.Issues--
	r.resolveLast("fixed_loader_deployed_outside_loader",
		fmt.Sprintf("re-laid out %d file(s) under BepInEx/ and re-deployed them", count))
	r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Fixed: true,
		Detail: fmt.Sprintf("re-laid out and re-deployed %s", mod.Name)})
}

// redeployHolders puts every holder back after an abandoned repair. Best
// effort and silent about per-holder failures: the caller is already
// reporting the failure that got here, and a mod left undeployed surfaces
// as loaderPluginLinkCheck's own finding on the next run.
func (r *verifyRun) redeployHolders(holders []relayoutHolder) {
	for _, holder := range holders {
		_ = holder.installer.Install(r.ctx, r.game, &holder.mod.Mod, holder.profile)
	}
}

// takeDownHolder records that holder - a sibling whose files the re-layout
// took down but which is not the game's live profile (#444) - no longer has
// anything deployed, and says why it was not put back. A failure to record
// it is reported, not fatal: the game directory is already right.
func (r *verifyRun) takeDownHolder(holder relayoutHolder) {
	detail := holder.notLive + "; its files were taken down with the old layout and not put back"
	if err := r.svc.setModDeployed(r.ctx, holder.mod.SourceID, holder.mod.ID, r.game.ID, holder.profile, false); err != nil {
		detail += fmt.Sprintf(" (recording that failed: %v)", err)
	}
	r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Note: " + detail})
}

// recordHolderLinkMethod keeps a re-deployed row's recorded link method
// honest, exactly as relinkDeployedRow does: the files were just written
// with the profile's EFFECTIVE method, and a row still claiming the old one
// is a new record-vs-reality drift. A failure here is not fatal - the
// deployment is fixed, only the bookkeeping is stale.
func (r *verifyRun) recordHolderLinkMethod(holder relayoutHolder) {
	if holder.method == holder.mod.LinkMethod {
		return
	}
	if err := r.svc.setModLinkMethod(r.ctx, holder.mod.SourceID, holder.mod.ID,
		r.game.ID, holder.profile, holder.method); err != nil {
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail,
			Detail: fmt.Sprintf("recording the link method for profile %s: %v", holder.profile, err)})
		return
	}
	holder.mod.LinkMethod = holder.method
}

// failRelayout corrects the row's reason in place - it was written before
// the attempt and has just stopped being true - and leaves the finding an
// issue. repairUnlinkedLoaderFiles' own convention.
func (r *verifyRun) failRelayout(mod *domain.InstalledMod, detail string) {
	last := &r.result.Findings[len(r.result.Findings)-1]
	last.FixableReason = fmt.Sprintf("this --fix run could not re-lay out %s: %s", mod.Name, detail)
	r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail,
		Detail: fmt.Sprintf("--fix could not re-lay out %s: %s", mod.Name, detail)})
}

// relayoutHolder is one profile that has mod installed at the version whose
// cache entry is about to be re-laid out: that profile's own row, the
// effective link method its deploys use (profile > game > global, #81), and
// an installer bound to it.
type relayoutHolder struct {
	profile   string
	mod       *domain.InstalledMod
	method    domain.LinkMethod
	installer *Installer
	// notLive, when set, says why this holder is undeployed but not put
	// back: it is a sibling that is not the game's live profile's
	// enabled, unmarked row (#444).
	notLive string
}

// profilesDeploying lists every profile of this game holding mod at the same
// version - the profiles whose deployments the cache re-layout invalidates,
// and therefore the ones the repair must undeploy and put back.
//
// The verifying profile is always first, so the row this run reported is
// repaired before any sibling.
//
// A sibling with nothing DEPLOYED is not one of them, which is
// repairSiblingProfiles' own gate (verify_repair.go: it re-links a sibling
// only `if sibling.Deployed`). A profile where the mod is disabled, or
// simply has never been deployed, has nothing the re-layout invalidates -
// so there is nothing to put back, and putting it back anyway would write
// that profile's copy of the mod into the shared game directory and leave
// deployed_files rows beside a Deployed=false record, which is exactly the
// drift DisableMod's #183 self-heal exists to clear (#424 review, finding
// 5).
//
// Nor is a sibling put back unless it is the game's live profile, the mod
// is enabled there and its document does not mark it off (#444,
// liveRelinker): the game directory holds one profile's deployment, and a
// row of any other profile claiming `deployed` is what a profile switch
// made before the upgrade left behind. Such a sibling is still taken down
// with the old layout when it has deployed_files rows there - they name
// paths the re-layout is about to move - and is then recorded as not
// deployed; one with no rows is left alone entirely.
//
// The verifying profile is not asked: its rows are what raised the finding,
// so it is deployed by construction, and skipping it would leave the
// reported misplacement in place with nothing else to repair it.
//
// The link method is resolved HERE rather than at deploy time, for
// relinkDeployedRow's reason: a method that cannot be resolved (#189 - an
// invalid profile link_method) must refuse the whole repair before the
// cache entry is touched, not strand it half-deployed afterwards.
func (r *verifyRun) profilesDeploying(mod *domain.InstalledMod) ([]relayoutHolder, error) {
	pm := r.svc.NewProfileManager()
	profiles, err := pm.List(r.ctx, r.game.ID)
	if err != nil {
		return nil, err
	}
	holder := func(name string, installed *domain.InstalledMod) (relayoutHolder, error) {
		method, merr := r.svc.GetEffectiveLinkMethod(r.ctx, r.game, name)
		if merr != nil {
			return relayoutHolder{}, fmt.Errorf("resolving the link method for profile %s: %w", name, merr)
		}
		return relayoutHolder{
			profile: name, mod: installed, method: method,
			installer: r.svc.newInstallerWithLinker(r.game, r.svc.getLinker(method)),
		}, nil
	}

	first, err := holder(r.profile, mod)
	if err != nil {
		return nil, err
	}
	holders := []relayoutHolder{first}
	live := r.liveRelinker(r.ctx)
	for _, p := range profiles {
		if p.Name == r.profile {
			continue
		}
		sibling, err := r.svc.GetInstalledMod(r.ctx, mod.SourceID, mod.ID, r.game.ID, p.Name)
		if err != nil {
			if errors.Is(err, domain.ErrModNotFound) {
				continue
			}
			return nil, fmt.Errorf("checking profile %s: %w", p.Name, err)
		}
		if sibling.Version != mod.Version || sibling.Variant != mod.Variant {
			continue // a different cache entry entirely (#614: another tree is another entry)
		}
		if !sibling.Deployed {
			continue // nothing deployed there for the re-layout to invalidate
		}
		h, err := holder(p.Name, sibling)
		if err != nil {
			return nil, err
		}
		if !live.allows(p.Name, sibling, disabledKeysOf(p)) {
			h.notLive = live.declined(p.Name, sibling)
			rows, err := r.svc.GetDeployedFilesForMod(r.ctx, r.game.ID, p.Name, sibling.SourceID, sibling.ID)
			if err != nil {
				return nil, fmt.Errorf("checking profile %s: %w", p.Name, err)
			}
			if len(rows) == 0 {
				r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Note: " + h.notLive})
				continue
			}
		}
		holders = append(holders, h)
	}
	return holders, nil
}

// relayoutCacheEntry runs the archive-root normaliser over the mod's cache
// entry, atomically.
//
// Atomically because a half-moved cache entry is worse than the misplaced
// one it replaces: a mixture has BepInEx/ at its root, so the NEXT run
// classifies it shape A, the re-layout no longer applies, and the finding
// turns unfixable - on an entry --fix itself corrupted. The user loses the
// remedy to the repair that was meant to deliver it.
//
// So the live entry is never mutated. Three steps, each of which is either
// a single rename or throwaway work on a scratch directory:
//
//	rename(entry, entry.relayout) - one atomic move, and what is now under
//	.relayout is the ORIGINAL, untouched and complete;
//
//	build entry.relayout-new by placing each member at its new path, read
//	FROM .relayout and never moved out of it;
//
//	rename(entry.relayout-new, entry) - the one moment the entry changes -
//	then discard .relayout.
//
// Any failure removes the half-built scratch tree and renames the original
// back, byte for byte. Hard links make the build free on the same
// filesystem (which a sibling of the entry always is), with a streaming
// copy for the filesystem that will not link - the reviewer's "a copy of a
// multi-gigabyte entry is not free" objection answered without giving up
// the guarantee the sibling dance exists to buy.
//
// The entry's reserved bookkeeping files ride along explicitly rather than
// implicitly (relayoutReservedEntries): relativeFileMembers excludes them
// from the member list, so a build that only placed members would silently
// drop every completion marker and retained source archive.
func (r *verifyRun) relayoutCacheEntry(mod *domain.InstalledMod) error {
	entry := r.cacheEntryPath(mod)
	original := entry + relayoutOriginalSuffix
	built := entry + relayoutBuiltSuffix
	for _, scratch := range []string{original, built} {
		if err := os.RemoveAll(scratch); err != nil {
			return fmt.Errorf("preparing %s: %w", scratch, err)
		}
	}
	if err := os.Rename(entry, original); err != nil {
		return fmt.Errorf("moving the cache entry aside: %w", err)
	}
	undo := func(what string, cause error) error {
		_ = os.RemoveAll(built)
		if uerr := os.Rename(original, entry); uerr != nil {
			return fmt.Errorf("%s: %w (and putting the cache entry back failed: %v)", what, cause, uerr)
		}
		return fmt.Errorf("%s: %w", what, cause)
	}
	if err := r.buildRelaidOutEntry(original, built, mod); err != nil {
		return undo("re-laying out the cache entry", err)
	}
	if err := os.Rename(built, entry); err != nil {
		return undo("putting the re-laid-out cache entry back", err)
	}
	// The original is now redundant. A failure to remove it costs disk, not
	// correctness - the entry is already the new one - so it is reported
	// rather than treated as a failed repair.
	if err := os.RemoveAll(original); err != nil {
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail,
			Detail: fmt.Sprintf("removing %s after re-laying out %s: %v", original, mod.Name, err)})
	}
	return nil
}

// relayoutOriginalSuffix names the scratch directory holding the entry
// exactly as it was, and relayoutBuiltSuffix the one holding its
// replacement. Both are siblings of the entry so every move is a rename
// within one directory, and both are removed on every path out of
// relayoutCacheEntry.
const (
	relayoutOriginalSuffix = ".relayout"
	relayoutBuiltSuffix    = ".relayout-new"
)

// buildRelaidOutEntry materialises src's normalised form at dst, reading src
// and never writing to it.
//
// The layout is re-derived here rather than passed in from
// cacheRelayoutApplies' dry run: the two must agree, and the way to
// guarantee that is for both to ask the game's adapter over the same member
// list rather than for one to trust a decision the other made earlier.
//
// A member the layout drops (package metadata) is simply not placed, which
// is the same outcome the in-place rewrite reached by deleting it, without
// touching the original. Nothing is ever left empty, because nothing but a
// destination directory is ever created.
func (r *verifyRun) buildRelaidOutEntry(src, dst string, mod *domain.InstalledMod) error {
	members, err := relativeFileMembers(src)
	if err != nil {
		return fmt.Errorf("listing the cache entry: %w", err)
	}
	slash := make([]string, len(members))
	for i, m := range members {
		slash[i] = filepath.ToSlash(m)
	}
	layout, err := r.svc.archiveLayout(r.game, mod.Name, slash)
	if err != nil {
		return err
	}
	if !layout.Applies() {
		return errors.New("the cache entry is not a layout lmm can place")
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return fmt.Errorf("preparing %s: %w", dst, err)
	}
	for i, member := range slash {
		dest, kept := layout.Rewrite(member)
		if !kept {
			continue
		}
		if err := r.placeRelayoutFile(filepath.Join(src, members[i]),
			filepath.Join(dst, filepath.FromSlash(dest))); err != nil {
			return fmt.Errorf("placing %s at %s: %w", member, dest, err)
		}
	}
	return r.relayoutReservedEntries(src, dst, layout)
}

// relayoutReservedEntries carries the entry's own bookkeeping across the
// rebuild: the .lmm-file-<id> completion markers, a retained source archive,
// a merge fingerprint - everything relativeFileMembers deliberately hides
// from the normaliser, and everything the in-place rewrite kept for free by
// never moving it.
//
// Whole subtrees, at whatever depth they appear, and at the same relative
// path: a reserved entry's meaning is its name, and nothing about this
// re-layout changes what it vouches for.
//
// With one exception, which is the point of taking the layout: a top-level
// completion marker's BODY is a list of the members that file contributed,
// and those members have just moved (#424 review, finding 4). Copying it
// verbatim would leave a manifest naming paths that no longer exist, so
// each is re-stamped through the same layout the members went through.
func (r *verifyRun) relayoutReservedEntries(src, dst string, layout adapter.Layout) error {
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == src || !strings.HasPrefix(d.Name(), cache.ReservedPrefix) {
			return nil
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return rerr
		}
		if d.IsDir() {
			// A reserved DIRECTORY comes across WHOLE, children and all,
			// because what it holds is its own business and its children's
			// names say nothing about it. SkipDir so this walk does not then
			// re-examine them one by one under a rule that is about names.
			if cerr := r.copyRelayoutTree(p, filepath.Join(dst, rel)); cerr != nil {
				return cerr
			}
			return fs.SkipDir
		}
		// A top-level completion marker is re-stamped below, not copied,
		// and so is the members' checksum record (#702).
		if rel == d.Name() && (cache.FileMarkerName(d.Name()) || d.Name() == cache.SumsName) {
			return nil
		}
		return r.placeRelayoutFile(p, filepath.Join(dst, rel))
	})
	if err != nil {
		return err
	}
	if err := cache.MoveSums(src, dst, func(member string) (string, bool) {
		to, kept := layout.Rewrite(filepath.ToSlash(member))
		return filepath.FromSlash(to), kept
	}); err != nil {
		return err
	}
	return restampFileManifests(src, dst, layout)
}

// copyRelayoutTree materialises the whole of src at dst, directories
// included, through the same placement the members go through.
func (r *verifyRun) copyRelayoutTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return rerr
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return r.placeRelayoutFile(p, target)
	})
}

// restampFileManifests writes src's completion markers into dst with each
// recorded member mapped through layout.
//
// A member the layout drops is dropped from the manifest too - it is not in
// the rebuilt entry, so recording it would recreate the very drift this
// fixes. A legacy BARE marker stays bare when the entry has others: it
// never recorded a member list, and inventing one here would turn "unknown
// provenance", which every consumer handles by falling back to the union,
// into a claim.
//
// Except when it is the entry's ONLY marker (#645): then its file is the
// entry's sole contributor, so its members are exactly what the rebuilt
// entry holds - a fact, not an invention - and they are recorded. Left
// bare, a profile whose records still name the old layout read the entry
// as having lost them (lostCacheFiles' judgement of a stamped entry that
// cannot vouch for its files), a cache_incomplete finding nothing could
// clear.
func restampFileManifests(src, dst string, layout adapter.Layout) error {
	manifests, err := cache.FileManifestsAt(src)
	if err != nil {
		return fmt.Errorf("reading the cache entry's completion markers: %w", err)
	}
	for fileID, manifest := range manifests {
		if !manifest.Recorded && len(manifests) == 1 {
			members, merr := relativeFileMembers(dst)
			if merr != nil {
				return fmt.Errorf("listing the re-laid-out entry: %w", merr)
			}
			if merr := cache.MarkFileCompleteWithMembers(dst, fileID, members); merr != nil {
				return merr
			}
			continue
		}
		if !manifest.Recorded {
			if merr := cache.MarkFileComplete(dst, fileID); merr != nil {
				return merr
			}
			continue
		}
		moved := make([]string, 0, len(manifest.Members))
		for _, member := range manifest.Members {
			dest, kept := layout.Rewrite(filepath.ToSlash(member))
			if !kept {
				continue
			}
			moved = append(moved, filepath.FromSlash(dest))
		}
		if merr := cache.MarkFileCompleteWithMembers(dst, fileID, moved); merr != nil {
			return merr
		}
	}
	return nil
}

// placeRelayoutFile puts one member at its new path, through the test-only
// seam when one is armed.
func (r *verifyRun) placeRelayoutFile(src, dst string) error {
	if r.svc.relayoutPlaceFile != nil {
		return r.svc.relayoutPlaceFile(src, dst)
	}
	return linkOrCopyFile(src, dst)
}

// linkOrCopyFile materialises src at dst without disturbing src: a hard link
// when the filesystem allows one (free, and the cache entry and its sibling
// scratch directory are always on the same filesystem), a streaming copy
// when it does not.
func linkOrCopyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("preparing %s: %w", filepath.Dir(dst), err)
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	return copyFileStreaming(src, dst)
}
