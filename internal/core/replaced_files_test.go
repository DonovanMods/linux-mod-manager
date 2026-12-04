package core_test

// #683: TradeSkillMaster's own updater replaced 756 of lmm's links with
// files of its own. lmm kept them - rightly - but verify reported 756
// warnings that blamed the user, the update plan and result said nothing
// about the files it kept, and the uninstall preview counted files its
// apply keeps. These pin the grouped finding, its wording, the restore
// action that puts lmm's files back, and the plans that say what they
// keep.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// k2Path is where mod k's second file is deployed.
func (f *legacyFixture) k2Path() string {
	return filepath.Join(f.game.ModPath, "Data", "k2.esp")
}

// replaceWithFile replaces the deployed link at path with a regular file,
// as an addon's own updater does.
func replaceWithFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

// isCacheLink reports whether path is a link (lmm's deployment).
func isLink(t *testing.T, path string) bool {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	return info.Mode()&os.ModeSymlink != 0
}

func replacedFindings(r *core.VerifyResult) []core.VerifyFinding {
	var out []core.VerifyFinding
	for _, f := range r.Findings {
		if f.Status == core.VerifyStatusDeployedModified {
			out = append(out, f)
		}
	}
	return out
}

func pathsOf(paths []core.ReplacedPath) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = p.Path
	}
	return out
}

func TestReplacedFiles_VerifyGroupsOneFindingPerMod(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")
	replaceWithFile(t, f.k2Path(), "UPDATER K2")

	report, err := f.svc.VerifyReport(ctx, f.game, "default", core.VerifyOptions{}, nil)
	require.NoError(t, err)

	rows := replacedFindings(report.Result)
	require.Len(t, rows, 1, "one finding for the mod, not one per file: %+v", report.Result.Findings)
	row := rows[0]
	assert.Equal(t, 1, report.Result.Warnings, "one warning for the mod")
	assert.Equal(t, "k", row.ModID)
	assert.Equal(t, "local", row.SourceID)
	assert.Equal(t, []string{"Data/k.esp", "Data/k2.esp"}, pathsOf(row.Paths), "--json keeps every path")
	assert.Contains(t, row.Note, "2 of its files were replaced outside lmm")
	assert.Contains(t, row.Note, "by you or another program")
	assert.NotContains(t, row.Note, "you replaced")
	assert.False(t, row.Fixable, "--fix never overwrites")
	assert.True(t, row.Restorable)
	assert.Contains(t, row.FixableReason, "lmm mod restore k -s local")
}

func TestReplacedFiles_VerifyFixLeavesThem(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")

	_, err := f.svc.VerifyReport(ctx, f.game, "default", core.VerifyOptions{Fix: true, Force: true}, nil)
	require.NoError(t, err)
	assert.Equal(t, "UPDATER K", readLive(t, f.kPath()), "--fix alone never overwrites")
}

func TestRestoreReplaced_OverwritesOnlyTheListedPaths(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")

	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	require.True(t, plan.HasWork())
	assert.Equal(t, []string{"Data/k.esp"}, pathsOf(plan.Restore))
	assert.Contains(t, plan.Note, "Restore overwrites 1 file of")
	assert.Contains(t, plan.Note, "What is there now is lost")

	// Replaced after the plan, so not listed: the restore leaves it.
	replaceWithFile(t, f.k2Path(), "UPDATER K2 LATER")

	result, err := f.svc.ApplyRestoreReplaced(ctx, f.game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"Data/k.esp"}, pathsOf(result.Restored))
	assert.True(t, isLink(t, f.kPath()), "lmm's link is back")
	assert.Equal(t, "mod k", readLive(t, f.kPath()))
	assert.Equal(t, "UPDATER K2 LATER", readLive(t, f.k2Path()), "a path the plan did not list is never overwritten")

	// The restored file is lmm's again: verify names only the other one.
	report, err := f.svc.VerifyReport(ctx, f.game, "default", core.VerifyOptions{}, nil)
	require.NoError(t, err)
	rows := replacedFindings(report.Result)
	require.Len(t, rows, 1)
	assert.Equal(t, []string{"Data/k2.esp"}, pathsOf(rows[0].Paths))
}

func TestRestoreReplaced_CopyMethodWritesTheModsContent(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkCopy)
	replaceWithFile(t, f.kPath(), "UPDATER K")

	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "", "k")
	require.NoError(t, err)
	require.Equal(t, []string{"Data/k.esp"}, pathsOf(plan.Restore))
	_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, "mod k", readLive(t, f.kPath()))

	report, err := f.svc.VerifyReport(ctx, f.game, "default", core.VerifyOptions{}, nil)
	require.NoError(t, err)
	assert.Empty(t, replacedFindings(report.Result), "the restored copy is lmm's again")
}

func TestRestoreReplaced_RefusesAStalePlan(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")
	replaceWithFile(t, f.k2Path(), "UPDATER K2")

	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	require.Len(t, plan.Restore, 2)

	// The updater runs again after the plan was shown.
	require.NoError(t, os.WriteFile(f.k2Path(), []byte("UPDATER K2 NEWER"), 0o644))

	_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, plan, nil)
	require.Error(t, err)
	assert.True(t, errors.Is(err, core.ErrStalePlan), "%v", err)
	assert.Contains(t, err.Error(), "Data/k2.esp")
	assert.Equal(t, "UPDATER K", readLive(t, f.kPath()), "a stale plan writes nothing at all")
	assert.Equal(t, "UPDATER K2 NEWER", readLive(t, f.k2Path()))
}

func TestRestoreReplaced_InactiveProfileIsRefused(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	f.profile(t, "other", false, "k")
	_, err := f.svc.PlanRestoreReplaced(ctx, f.game, "other", "local", "k")
	require.Error(t, err)
	assert.True(t, errors.Is(err, core.ErrProfileNotActive), "%v", err)
}

func TestRestoreReplaced_NothingReplacedIsAPlanWithNoWork(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	assert.False(t, plan.HasWork())
	assert.Empty(t, plan.Note)
}

func TestReplacedFiles_DeployPlanAndResultSayTheyKeepThem(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")
	replaceWithFile(t, f.k2Path(), "UPDATER K2")

	plan, err := f.svc.PlanDeploy(ctx, f.game, "default", core.DeployOptions{})
	require.NoError(t, err)
	require.Len(t, plan.ReplacedFiles, 1, "%+v", plan.ReplacedFiles)
	assert.Equal(t, []string{"Data/k.esp", "Data/k2.esp"}, pathsOf(plan.ReplacedFiles[0].Paths))
	assert.Contains(t, plan.ReplacedFiles[0].Note, "will be kept")

	result, err := f.svc.ApplyDeploy(ctx, f.game, plan, core.DeployOptions{}, nil)
	require.NoError(t, err)
	require.Len(t, result.ReplacedFiles, 1, "%+v", result)
	assert.Equal(t, []string{"Data/k.esp", "Data/k2.esp"}, pathsOf(result.ReplacedFiles[0].Paths))
	assert.Equal(t, 1, countContaining(result.Warnings, "replaced outside lmm"), "one line for the mod, not one per file: %q", result.Warnings)
	assert.Equal(t, "UPDATER K", readLive(t, f.kPath()))
}

func TestReplacedFiles_UpdatePlanAndResultSayTheyKeepThem(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	old := seedUpdatableMod(t, svc, game, "src", "mod1", "Mod One", "1.0", []string{"old-1"}, map[string][]byte{"Data/k.esp": []byte("old")})

	mock := &multiFileDownloadSource{
		mockSourceWithDownloads: newMockSourceWithDownloads("src"),
		files:                   []domain.DownloadableFile{{ID: "new-1", Name: "New File", FileName: "new.zip", IsPrimary: true}},
	}
	defer mock.Close()
	svc.RegisterSource(mock)
	mock.AddMod(game.ID, &domain.Mod{ID: "mod1", SourceID: "src", Name: "Mod One", Version: "2.0", GameID: game.ID})
	archive := createTestZip(t, t.TempDir(), map[string]string{"Data/k.esp": "new"})
	archiveBytes, err := os.ReadFile(archive)
	require.NoError(t, err)
	mock.AddDownload("new-1", archiveBytes)

	path := filepath.Join(game.ModPath, "Data", "k.esp")
	replaceWithFile(t, path, "UPDATER FILE")

	plan, err := svc.PlanUpdateFrom(ctx, game, "default", domain.Update{InstalledMod: *old, NewVersion: "2.0"})
	require.NoError(t, err)
	require.Len(t, plan.ReplacedFiles, 1, "%+v", plan)
	assert.Contains(t, plan.ReplacedFiles[0].Note, "will be kept")
	assert.Contains(t, plan.ReplacedFiles[0].Note, "the game will not get v2.0 until it is restored")

	result, err := svc.ApplyUpdate(ctx, game, plan, core.UpdateOptions{}, nil)
	require.NoError(t, err)
	assert.Equal(t, "UPDATER FILE", readLive(t, path))
	require.Len(t, result.ReplacedFiles, 1, "the result says what it kept, not a plain success: %+v", result)
	assert.Equal(t, []string{"Data/k.esp"}, pathsOf(result.ReplacedFiles[0].Paths))
}

func TestReplacedFiles_UninstallPlanCountsWhatApplyRemoves(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")

	plan, err := f.svc.PlanUninstall(ctx, f.game, "default", "local", "k", core.UninstallOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"Data/k2.esp"}, plan.Files, "the plan removes what the apply removes")
	require.Len(t, plan.Kept, 1, "%+v", plan.Kept)
	assert.Equal(t, "Data/k.esp", plan.Kept[0].Path)
	assert.Equal(t, core.PurgeKeptUserFile, plan.Kept[0].Reason)

	result, err := f.svc.ApplyUninstall(ctx, f.game, plan, core.UninstallOptions{})
	require.NoError(t, err)
	_ = result
	assert.Equal(t, "UPDATER K", readLive(t, f.kPath()), "kept, as the plan said")
	_, err = os.Lstat(f.k2Path())
	assert.True(t, os.IsNotExist(err), "removed, as the plan said")
}

func TestReplacedFiles_DeployPurgePlanCountsWhatApplyRemoves(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")

	plan, err := f.svc.PlanDeploy(ctx, f.game, "default", core.DeployOptions{Purge: true})
	require.NoError(t, err)
	assert.Equal(t, []string{"Data/k2.esp"}, plan.Purge, "the purge pass leaves the replaced file")
	require.Len(t, plan.ReplacedFiles, 1)
}

func TestReplacedFiles_SwitchAndApplyPlansSayTheyKeepThem(t *testing.T) {
	ctx := context.Background()

	t.Run("apply", func(t *testing.T) {
		f := ledgerState(t, domain.LinkSymlink)
		replaceWithFile(t, f.kPath(), "UPDATER K")
		f.profile(t, "default", true)
		plan, err := f.svc.PlanProfileApply(ctx, f.game, "default")
		require.NoError(t, err)
		require.Len(t, plan.ReplacedFiles, 1, "%+v", plan.ReplacedFiles)
		assert.Equal(t, []string{"Data/k.esp"}, pathsOf(plan.ReplacedFiles[0].Paths))

		result, err := f.svc.ApplyProfileApply(ctx, f.game, plan, core.ProfileApplyOptions{}, nil)
		require.NoError(t, err)
		assert.Equal(t, 1, countContaining(result.Warnings, "replaced outside lmm"), "%q", result.Warnings)
	})

	t.Run("switch", func(t *testing.T) {
		f := ledgerState(t, domain.LinkSymlink)
		replaceWithFile(t, f.kPath(), "UPDATER K")
		f.profile(t, "other", false)
		plan, err := f.svc.PlanProfileSwitch(ctx, f.game, "other")
		require.NoError(t, err)
		require.Len(t, plan.ReplacedFiles, 1, "%+v", plan.ReplacedFiles)
		assert.Equal(t, []string{"Data/k.esp"}, pathsOf(plan.ReplacedFiles[0].Paths))

		result, err := f.svc.ApplyProfileSwitch(ctx, f.game, plan, nil)
		require.NoError(t, err)
		assert.Equal(t, 1, countContaining(result.Warnings, "replaced outside lmm"), "%q", result.Warnings)
		assert.Equal(t, "UPDATER K", readLive(t, f.kPath()))
	})
}

func countContaining(lines []string, part string) int {
	n := 0
	for _, l := range lines {
		if containsLine([]string{l}, part) {
			n++
		}
	}
	return n
}
