// Package core: mod_restore.go is the restore flow (#683, `lmm mod restore`):
// put a mod's own deployed files back where they were replaced or changed
// outside lmm.
//
// It is the one flow that writes over files lmm judges the user's, so it
// is never part of --fix and never a side effect of another flow. The plan
// lists every path it will overwrite; a frontend shows that list and asks
// before it applies; and the apply refuses with ErrStalePlan, before it
// writes anything, when any listed file changed after the plan read it - a
// file the user did not see listed is never overwritten. It writes over
// the listed paths and nothing else.
//
// PlanRestoreReplaced/ApplyRestoreReplaced are a reusable entry point: any
// flow that hands a mod's files back to lmm (#684's "managed by another
// program" being turned off) plans and applies a restore through them.
package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
)

// RestoreReplacedPlan is PlanRestoreReplaced's description of a restore:
// the mod, every path the apply overwrites with the mod's own file, and the
// mod's replaced files it leaves, each with why.
type RestoreReplacedPlan struct {
	// Profile is the game's active profile, whose deployment this is.
	Profile string `json:"profile"`
	// Mod is the installed mod whose files are restored.
	Mod domain.InstalledMod `json:"mod"`
	// Restore is every path the apply overwrites, in path order: what is
	// there now is lost, and the mod's own file takes its place.
	Restore []ReplacedPath `json:"restore"`
	// Skipped is the mod's replaced files the restore leaves as they are,
	// each with why. omitempty.
	Skipped []RestoreSkippedPath `json:"skipped,omitempty"`
	// Note is the confirmation's sentence: how many files are overwritten,
	// with what, and that what is there now is lost. Empty when Restore
	// is.
	Note string `json:"note,omitempty"`

	// snapshot is Ruling 5's precondition.
	snapshot installedSnapshot
	// seen is what each Restore path held when the plan read it; the
	// apply overwrites a path only while it still holds exactly that.
	seen map[domain.DeployPath]pathState
	// members maps each Restore path to its cache member.
	members map[domain.DeployPath]string
}

// RestoreSkippedPath is a replaced file a restore leaves, and why.
type RestoreSkippedPath struct {
	ReplacedPath
	Reason string `json:"reason"`
}

// HasWork reports whether applying p would overwrite anything.
func (p *RestoreReplacedPlan) HasWork() bool { return p != nil && len(p.Restore) > 0 }

// RestoreReplacedResult is what ApplyRestoreReplaced did.
type RestoreReplacedResult struct {
	Mod  domain.ModReference `json:"mod"`
	Name string              `json:"name"`
	// Restored is every path the apply put the mod's own file back at.
	Restored []ReplacedPath `json:"restored"`
	// Warnings are the flow's own reports: a file that could not be put
	// back, and anything the deploy machinery noted.
	Warnings []string `json:"warnings,omitempty"`
}

// restoreSkipReason* say why a replaced file is not restored.
const (
	restoreSkipNotShipped = "the mod's installed version no longer ships it"
	restoreSkipDirectory  = "a directory is there now; lmm never removes a directory - move it aside, then restore again"
	restoreSkipGone       = "nothing is there any more; `lmm deploy` puts the mod's file back"
)

// PlanRestoreReplaced plans putting the mod sourceID/modID's own files back
// where they were replaced or changed outside lmm (#683), in profileName -
// which must be the game's active profile, whose files the game directory
// holds. A bare modID (sourceID empty) resolves as `lmm uninstall` does.
//
// It reads; it writes nothing. A plan with nothing to restore is not an
// error: HasWork says so.
func (s *Service) PlanRestoreReplaced(ctx context.Context, game *domain.Game, profileName, sourceID, modID string) (*RestoreReplacedPlan, error) {
	if err := s.refuseInactive(ctx, game.ID, profileName, "restore files of"); err != nil {
		return nil, err
	}
	// The adapter's say (currentInstalledSnapshot) comes first: a restore
	// deploys files, as a deploy does.
	snapshot, err := s.currentInstalledSnapshot(ctx, game.ID, profileName)
	if err != nil {
		return nil, err
	}
	installed, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("listing installed mods: %w", err)
	}
	mod, err := resolveRestoreMod(installed, sourceID, modID, profileName)
	if err != nil {
		return nil, err
	}
	switch {
	case mod.External:
		return nil, fmt.Errorf("%s is a Steam Workshop item lmm does not deploy, so it has no files to restore", mod.Name)
	case !mod.Enabled || !mod.Deployed:
		return nil, fmt.Errorf("%s is not deployed, so it has no files to restore; `lmm deploy %s` deploys it", mod.Name, mod.ID)
	}
	groups, err := s.replacedFilesOf(ctx, game, profileName, []domain.InstalledMod{*mod}, nil)
	if err != nil {
		return nil, err
	}
	plan := &RestoreReplacedPlan{
		Profile: profileName, Mod: *mod, Restore: []ReplacedPath{},
		snapshot: snapshot, seen: map[domain.DeployPath]pathState{}, members: map[domain.DeployPath]string{},
	}
	if len(groups) == 0 {
		return plan, nil
	}
	a, err := s.AdapterFor(game)
	if err != nil {
		return nil, err
	}
	items, err := deployableFiles(s.GetGameCache(game), a, game, modCacheKey(game.ID, mod.Mod), mod.ModType)
	if err != nil {
		return nil, fmt.Errorf("%s's cached files cannot be read, so there is nothing to restore from (`lmm verify --fix` downloads them again): %w", mod.Name, err)
	}
	members := make(map[domain.DeployPath]string, len(items))
	for _, it := range items {
		members[it.path] = it.member
	}
	for _, p := range groups[0].Paths {
		rel := p.DeployPath()
		member, ships := members[rel]
		st, err := readPathState(deployTarget(game, rel))
		switch {
		case !ships:
			plan.Skipped = append(plan.Skipped, RestoreSkippedPath{ReplacedPath: p, Reason: restoreSkipNotShipped})
		case errors.Is(err, fs.ErrNotExist):
			plan.Skipped = append(plan.Skipped, RestoreSkippedPath{ReplacedPath: p, Reason: restoreSkipGone})
		case err != nil:
			plan.Skipped = append(plan.Skipped, RestoreSkippedPath{ReplacedPath: p, Reason: fmt.Sprintf("it could not be read (%v)", err)})
		case st.mode.IsDir():
			plan.Skipped = append(plan.Skipped, RestoreSkippedPath{ReplacedPath: p, Reason: restoreSkipDirectory})
		default:
			plan.Restore = append(plan.Restore, p)
			plan.seen[rel] = st
			plan.members[rel] = member
		}
	}
	if n := len(plan.Restore); n > 0 {
		files, were := "files", "were"
		if n == 1 {
			files, were = "file", "was"
		}
		version := ""
		if mod.Version != "" {
			version = " v" + strings.TrimPrefix(cmp.Or(mod.DisplayVersion, mod.Version), "v")
		}
		plan.Note = fmt.Sprintf("Restore overwrites %d %s of %s that %s replaced %s with the mod's own%s. What is there now is lost.",
			n, files, mod.Name, were, replacedOutside, version)
	}
	return plan, nil
}

// resolveRestoreMod is the installed mod a restore names.
func resolveRestoreMod(installed []domain.InstalledMod, sourceID, modID, profileName string) (*domain.InstalledMod, error) {
	if sourceID == "" {
		return ResolveInstalledByID(installed, modID, profileName, "-s/--source")
	}
	for i := range installed {
		if installed[i].SourceID == sourceID && installed[i].ID == modID {
			return &installed[i], nil
		}
	}
	return nil, &uninstallModNotFoundError{message: fmt.Sprintf("mod %s not found in profile %s (source: %s)", modID, profileName, sourceID)}
}

// ApplyRestoreReplaced carries out plan under the mutation lock: every
// path in plan.Restore gets the mod's own file back, and nothing else is
// written. It refuses with ErrStalePlan, having written nothing, when the
// installed set moved, the active profile changed, or any listed path no
// longer holds exactly what the plan read.
//
// sink may be nil.
func (s *Service) ApplyRestoreReplaced(ctx context.Context, game *domain.Game, plan *RestoreReplacedPlan, sink EventSink) (*RestoreReplacedResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &RestoreReplacedResult{}, err
	}
	defer release()
	if plan == nil {
		return &RestoreReplacedResult{}, errors.New("restore plan is nil: call PlanRestoreReplaced first")
	}
	mod := plan.Mod
	result := &RestoreReplacedResult{
		Mod:      domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version},
		Name:     mod.Name,
		Restored: []ReplacedPath{},
	}
	if live, err := s.liveProfile(ctx, game.ID); err != nil {
		return result, err
	} else if live != plan.Profile {
		return result, fmt.Errorf("%w: the active profile of %s became %s after this restore was planned", ErrStalePlan, game.ID, live)
	}
	if err := s.checkPlanFresh(ctx, game.ID, plan.Profile, plan.snapshot); err != nil {
		return result, err
	}
	if !plan.HasWork() {
		return result, nil
	}
	// Every listed path is checked before any is written: a restore that
	// would overwrite something the plan did not show writes nothing.
	var changed []string
	for _, p := range plan.Restore {
		rel := p.DeployPath()
		if !plan.seen[rel].same(deployTarget(game, rel)) {
			changed = append(changed, p.String())
		}
	}
	if len(changed) > 0 {
		return result, fmt.Errorf("%w: %d file(s) changed after this restore was planned, so nothing was overwritten (%s); plan the restore again to see what is there now",
			ErrStalePlan, len(changed), strings.Join(changed, ", "))
	}

	// The mod's own recorded method: its files are put back as they were
	// deployed.
	installer := s.newInstallerWithLinker(game, s.getLinker(mod.LinkMethod))
	installer.placing = installer.overridesFor(game, plan.Profile)
	key := cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant}
	scope := Scope{Op: OpModRestore, Mod: &result.Mod, ModName: mod.Name}
	var restoreErr error
	for _, p := range plan.Restore {
		if err := ctx.Err(); err != nil {
			restoreErr = err
			break
		}
		rel := p.DeployPath()
		dst := deployTarget(game, rel)
		src := installer.cache.GetFilePath(key, plan.members[rel])
		if err := installer.restoreOne(ctx, game, plan.Profile, &mod.Mod, rel, src, dst, plan.seen[rel]); err != nil {
			restoreErr = fmt.Errorf("restoring %s: %w", p, err)
			break
		}
		result.Restored = append(result.Restored, p)
	}
	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}
	s.takeCaptureWarnings(game.ID, OpModRestore, DeployWarning, &result.Warnings, emit)
	if restoreErr != nil {
		return result, restoreErr
	}
	emit(ModEvent{Scope: scope, Phase: DeployDeployed, Version: mod.Version,
		Detail: fmt.Sprintf("restored %d file(s)", len(result.Restored))})
	return result, nil
}

// restoreOne puts mod's file src back at dst, the deployed path rel that
// held st when the restore was planned: what is there is removed - a
// regular file as the file it is, a link by the linker's placing - the
// mod's file is placed as a deploy places it, and its record written as a
// deploy writes it.
func (i *Installer) restoreOne(ctx context.Context, game *domain.Game, profileName string, mod *domain.Mod, rel domain.DeployPath, src, dst string, st pathState) error {
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("the mod's cached copy is missing (`lmm verify --fix` downloads it again): %w", err)
	}
	if st.mode.IsRegular() {
		if err := removeDeployed(linkerFor(i.linker, game, rel), dst, true); err != nil {
			return err
		}
	}
	if err := i.place(game, rel, src, dst); err != nil {
		return err
	}
	if err := i.recordDeployed(ctx, game, profileName, rel, mod, i.placedFingerprint(rel, dst)); err != nil {
		return fmt.Errorf("recording it: %w", err)
	}
	// The path is lmm's again: a mark that a removal left it as the
	// user's no longer holds (originalsStore.markKeptUser).
	if i.originals != nil {
		i.originals.takeKeptUser(rel)
	}
	return nil
}

// pathState is what a deployed path held when a plan read it: enough to
// tell, at apply time, that nothing has changed it since.
type pathState struct {
	mode   fs.FileMode
	size   int64
	mtime  int64
	ctime  int64
	target string
	sum    string
}

// readPathState reads what is at path.
func readPathState(path string) (pathState, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return pathState{}, err
	}
	st := pathState{mode: info.Mode(), size: info.Size(), mtime: info.ModTime().UnixNano(), ctime: inodeChangeTime(info)}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		if st.target, err = os.Readlink(path); err != nil {
			return pathState{}, err
		}
	case info.Mode().IsRegular():
		if st.sum, _, err = hashFile(path); err != nil {
			return pathState{}, err
		}
	}
	return st, nil
}

// same reports whether path still holds exactly what st describes. The
// inode change time settles it on a filesystem that keeps one; anywhere
// else a regular file's content is hashed again.
func (st pathState) same(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != st.mode || info.Size() != st.size || info.ModTime().UnixNano() != st.mtime {
		return false
	}
	if st.mode&fs.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		return err == nil && target == st.target
	}
	if !st.mode.IsRegular() {
		return false
	}
	if ct := inodeChangeTime(info); st.ctime != 0 && ct == st.ctime && fsKeepsChangeTime(path) {
		return true
	}
	sum, _, err := hashFile(path)
	return err == nil && sum == st.sum
}
