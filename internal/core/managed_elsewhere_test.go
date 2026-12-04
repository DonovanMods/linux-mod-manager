package core_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #684: a mod managed by another program. lmm tracks and shows it, and no
// flow writes, removes or takes over its files. Every test starts from the
// owner's TradeSkillMaster case: lmm deployed the mod by symlink, the
// other program then replaced lmm's links with its own files, and the user
// handed the mod to that program.

const appContent = "written by the TSM app"

// seedManagedMod deploys mod "tsm" (TSM/TSM.toc, TSM/Core.lua) with lmm,
// replaces both links with the other program's own files, and marks the
// mod managed by "TSM app". It returns the two deployed paths.
func seedManagedMod(t *testing.T, svc *core.Service, game *domain.Game) []string {
	t.Helper()
	ctx := context.Background()
	seedNamedInstalledMod(t, svc, game, "src", "tsm", "TradeSkillMaster", "4.15.9", true, map[string][]byte{
		"TSM/TSM.toc":  []byte("## Version: 4.15.9"),
		"TSM/Core.lua": []byte("lmm's copy"),
	})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "tsm", "4.15.9")
	// A recorded source file, as a download leaves: the checksum and
	// version tiers would have something to say about it.
	row, err := svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "default")
	require.NoError(t, err)
	row.FileIDs = []string{"f1"}
	require.NoError(t, svc.SaveInstalledMod(ctx, row))
	plan, err := svc.PlanDeploy(ctx, game, "default", core.DeployOptions{})
	require.NoError(t, err)
	_, err = svc.ApplyDeploy(ctx, game, plan, core.DeployOptions{}, nil)
	require.NoError(t, err)

	paths := []string{filepath.Join(game.ModPath, "TSM", "TSM.toc"), filepath.Join(game.ModPath, "TSM", "Core.lua")}
	for _, p := range paths {
		info, err := os.Lstat(p)
		require.NoError(t, err)
		require.True(t, info.Mode()&os.ModeSymlink != 0, "lmm deployed a link")
		require.NoError(t, os.Remove(p))
		require.NoError(t, os.WriteFile(p, []byte(appContent), 0o644))
	}

	res, err := svc.SetModManagedElsewhere(ctx, "src", "tsm", game.ID, "default", "TSM app")
	require.NoError(t, err)
	require.Equal(t, 2, res.FilesSetAside)
	return paths
}

func managedTestGame(t *testing.T) *domain.Game {
	t.Helper()
	return &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
}

// assertAppFiles asserts every path still holds the other program's file.
func assertAppFiles(t *testing.T, paths []string) {
	t.Helper()
	for _, p := range paths {
		info, err := os.Lstat(p)
		require.NoError(t, err, "%s must still be there", p)
		assert.True(t, info.Mode().IsRegular(), "%s must still be the other program's file", p)
		got, err := os.ReadFile(p)
		require.NoError(t, err)
		assert.Equal(t, appContent, string(got), "%s must be untouched", p)
	}
}

func TestManagedElsewhere_SetMarksTheRowAndReportsIt(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	seedManagedMod(t, svc, game)

	row, err := svc.GetInstalledMod(context.Background(), "src", "tsm", game.ID, "default")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
	assert.True(t, row.External, "managed elsewhere is the second kind of external")
	assert.False(t, row.SourceExternal())
	assert.Equal(t, "TSM app", row.ManagedBy)

	list, err := svc.ListMods(context.Background(), game, "default")
	require.NoError(t, err)
	require.Len(t, list.Mods, 1)
	assert.True(t, list.Mods[0].ManagedElsewhere)
	assert.Empty(t, list.Mods[0].DisplayVersion, "its version is a version, not a Steam revision date")

	t.Run("a note longer than the cap is refused", func(t *testing.T) {
		long := make([]byte, core.MaxManagedByLength+1)
		for i := range long {
			long[i] = 'x'
		}
		_, err := svc.SetModManagedElsewhere(context.Background(), "src", "tsm", game.ID, "default", string(long))
		require.ErrorIs(t, err, core.ErrManagedByTooLong)
	})
}

func TestManagedElsewhere_DeployLeavesItsFilesAlone(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	plan, err := svc.PlanDeploy(ctx, game, "default", core.DeployOptions{})
	require.NoError(t, err)
	require.Len(t, plan.Mods, 1)
	assert.Equal(t, core.DeployModManagedElsewhere, plan.Mods[0].Class)
	assert.Equal(t, "managed_elsewhere", plan.Mods[0].Class.String())
	assert.Empty(t, plan.Mods[0].Link)
	assert.Empty(t, plan.Mods[0].Remove)

	var details []string
	_, err = svc.ApplyDeploy(ctx, game, plan, core.DeployOptions{}, func(e core.Event) {
		if me, ok := e.(core.ModEvent); ok && me.Phase == core.DeployExternalSkipped {
			details = append(details, me.Detail)
		}
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"TSM app"}, details)
	assertAppFiles(t, paths)

	// --purge, which takes every mod down first, leaves it too.
	opts := core.DeployOptions{Purge: true}
	plan, err = svc.PlanDeploy(ctx, game, "default", opts)
	require.NoError(t, err)
	_, err = svc.ApplyDeploy(ctx, game, plan, opts, nil)
	require.NoError(t, err)
	assertAppFiles(t, paths)
}

func TestManagedElsewhere_PurgeLeavesItsFilesAndTracking(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	opts := core.PurgeOptions{Uninstall: true}
	plan, err := svc.PlanPurge(ctx, game, "default", opts)
	require.NoError(t, err)
	assert.Empty(t, plan.Mods)
	assert.Empty(t, plan.External, "it is not a Steam item")
	assert.Equal(t, []string{"TradeSkillMaster"}, plan.ManagedElsewhere)
	_, err = svc.ApplyPurge(ctx, game, plan, opts, nil)
	require.NoError(t, err)

	assertAppFiles(t, paths)
	_, err = svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "default")
	require.NoError(t, err, "a purge --uninstall keeps its tracking")
}

func TestManagedElsewhere_UninstallOnlyUntracks(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	plan, err := svc.PlanUninstall(ctx, game, "default", "src", "tsm", core.UninstallOptions{})
	require.NoError(t, err)
	assert.True(t, plan.External)
	assert.Empty(t, plan.Files, "it would remove nothing")
	result, err := svc.ApplyUninstall(ctx, game, plan, core.UninstallOptions{})
	require.NoError(t, err)
	assert.Contains(t, result.Notes, "Note: this only stops lmm tracking it; its files stay as TSM app has them")

	assertAppFiles(t, paths)
	_, err = svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "default")
	require.ErrorIs(t, err, domain.ErrModNotFound)
	assert.True(t, svc.GetGameCache(game).Exists(cache.Key{GameID: game.ID, SourceID: "src", ModID: "tsm", Version: "4.15.9"}),
		"lmm's cached copy is kept: nothing about it was the other program's to remove")
}

func TestManagedElsewhere_SwitchAndApplyLeaveItsFiles(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	applyPlan, err := svc.PlanProfileApply(ctx, game, "default")
	require.NoError(t, err)
	assert.Equal(t, 1, applyPlan.ManagedElsewhereUnchanged)
	assert.Zero(t, applyPlan.ExternalUnchanged)
	_, err = svc.ApplyProfileApply(ctx, game, applyPlan, core.ProfileApplyOptions{}, nil)
	require.NoError(t, err)
	assertAppFiles(t, paths)

	_, err = svc.NewProfileManager().Create(ctx, game.ID, "other")
	require.NoError(t, err)
	plan, err := svc.PlanProfileSwitch(ctx, game, "other")
	require.NoError(t, err)
	assert.Equal(t, 1, plan.ManagedElsewhereUnchanged)
	assert.Zero(t, plan.ExternalUnchanged)
	assert.Empty(t, plan.ToDisable)
	result, err := svc.ApplyProfileSwitch(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Contains(t, result.Notes, "1 mod(s) managed by another program stay in the game regardless of profile - lmm leaves their files to that program.")
	assertAppFiles(t, paths)
}

func TestManagedElsewhere_UpdateCheckSkipsIt(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	src := newAdoptTestSource("src")
	src.mods["tsm"] = &domain.Mod{ID: "tsm", SourceID: "src", Name: "TradeSkillMaster", Version: "4.15.11"}
	svc.RegisterSource(src)
	seedManagedMod(t, svc, game)
	ctx := context.Background()

	installed, err := svc.GetInstalledMods(ctx, game.ID, "default")
	require.NoError(t, err)
	report, err := svc.CheckGameUpdateReport(ctx, game, "default", installed, nil, core.UpdateCheckOptions{})
	require.NoError(t, err)
	assert.Empty(t, report.Updates, "the other program keeps it up to date")
	assert.Equal(t, 1, report.Skipped.ManagedElsewhere)
	assert.Equal(t, 1, report.Skipped.Total())

	plan, err := svc.PlanUpdate(ctx, game, "default", "src", "tsm")
	require.NoError(t, err)
	assert.Contains(t, plan.Refusal, "TSM app keeps this mod up to date, so lmm does not update it")
	_, err = svc.ApplyUpdate(ctx, game, plan, core.UpdateOptions{}, nil)
	assertExternalRefusal(t, err, "update")
}

func TestManagedElsewhere_RefusalsNameTheProgram(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	seedManagedMod(t, svc, game)
	ctx := context.Background()

	_, err := svc.DisableMod(ctx, game, "default", "src", "tsm")
	assertExternalRefusal(t, err, "disable")
	assert.Contains(t, err.Error(), "TSM app manages this mod's files")
	assert.Contains(t, err.Error(), "lmm mod set-managed tsm --unset")
	assert.NotContains(t, err.Error(), "Steam")

	_, err = svc.PlanRollback(ctx, game, "default", "src", "tsm")
	assertExternalRefusal(t, err, "rollback")
	assert.NotContains(t, err.Error(), "Steam")

	err = svc.CheckExternalInstallExclusivity(ctx, game.ID, "default", "src", "tsm")
	assertExternalRefusal(t, err, "install")
	assert.Contains(t, err.Error(), "already tracked as managed by TSM app")
	assert.NotContains(t, err.Error(), "Steam")

	_, err = svc.SetModUpdatePolicy(ctx, "src", "tsm", game.ID, "default", domain.UpdateAuto)
	assertExternalRefusal(t, err, "set update policy")
}

func TestManagedElsewhere_VerifyChecksPresenceOnly(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	findingFor := func(r *core.VerifyResult) *core.VerifyFinding {
		t.Helper()
		var found *core.VerifyFinding
		for i := range r.Findings {
			f := &r.Findings[i]
			assert.NotEqual(t, core.VerifyStatusDeployedModified, f.Status, "no replaced-file rows: %+v", f)
			if f.ModID == "tsm" {
				require.Nil(t, found, "one row for the mod: %+v", r.Findings)
				found = f
			}
		}
		require.NotNil(t, found)
		return found
	}

	report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Tier: core.VerifyFull, Force: true}, nil)
	require.NoError(t, err)
	assert.Zero(t, report.Result.Issues)
	assert.Zero(t, report.Result.Warnings)
	assert.Equal(t, 1, report.Result.ManagedElsewhere)
	f := findingFor(report.Result)
	assert.Equal(t, "ok", f.Status)
	assert.True(t, f.ManagedElsewhere)
	assert.Equal(t, "TSM app", f.ManagedBy)

	// --fix repairs nothing: the files stay the other program's.
	_, err = svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Tier: core.VerifyFull, Fix: true, Force: true}, nil)
	require.NoError(t, err)
	assertAppFiles(t, paths)

	// One of its files gone is still present: an updater removes files a
	// new version no longer ships.
	require.NoError(t, os.Remove(paths[0]))
	report, err = svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Tier: core.VerifyFull, Force: true}, nil)
	require.NoError(t, err)
	assert.Equal(t, "ok", findingFor(report.Result).Status)

	// #684 review: the files themselves are checked, not the folder they
	// start with - a folder can stay after the mod is gone (or be one every
	// mod shares, like a Bethesda game's Data).
	require.NoError(t, os.Remove(paths[1]))
	require.DirExists(t, filepath.Join(game.ModPath, "TSM"))
	report, err = svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Tier: core.VerifyFull, Force: true}, nil)
	require.NoError(t, err)
	f = findingFor(report.Result)
	assert.Equal(t, "external_missing", f.Status)
	assert.Contains(t, f.Note, "none of its files are in the game directory")
	assert.False(t, f.Fixable)
	assert.Equal(t, 1, report.Result.Issues)
}

func TestManagedElsewhere_ConflictsStillKnowItsPaths(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	seedManagedMod(t, svc, game)
	ctx := context.Background()

	// Another mod that ships TSM/Core.lua too, deployed by lmm: the
	// symlink linker keeps the other program's file (#466/#483), so the
	// managed mod still owns the path and the other mod is reported.
	seedNamedInstalledMod(t, svc, game, "src", "patch", "TSM Patch", "1.0", true, map[string][]byte{"TSM/Core.lua": []byte("patch")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "patch", "1.0")

	conflicts, err := svc.GetProfileConflicts(ctx, game, "default")
	require.NoError(t, err)
	require.Len(t, conflicts, 1)
	assert.Equal(t, "TSM/Core.lua", conflicts[0].Path)
	assert.Equal(t, "src:tsm", conflicts[0].Owner.Key)
	require.Len(t, conflicts[0].AlsoIn, 1)
	assert.Equal(t, "src:patch", conflicts[0].AlsoIn[0].Key)
}

func TestManagedElsewhere_UnsetMakesItManagedAndKeepsTheOtherProgramsFiles(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	require.NoError(t, svc.SaveGame(context.Background(), game))
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	res, err := svc.ClearModManagedElsewhere(ctx, "src", "tsm", game.ID, "default")
	require.NoError(t, err)
	assert.Equal(t, 2, res.FilesReturned)
	assert.False(t, res.Mod.ManagedElsewhere)
	assert.False(t, res.Mod.External)
	assert.Empty(t, res.Mod.ManagedBy)
	// #683: the files the other program replaced are named, with the
	// restore that puts lmm's back offered - never run by the clear.
	require.NotNil(t, res.ReplacedFiles)
	assert.Equal(t, 2, res.ReplacedFiles.Count())
	assert.Contains(t, res.ReplacedFiles.Note, "`lmm mod restore tsm -s src` puts lmm's files back")
	assertAppFiles(t, paths)
	restore, err := svc.PlanRestoreReplaced(ctx, game, "default", "src", "tsm")
	require.NoError(t, err)
	assert.Len(t, restore.Restore, 2, "the offered restore has them to put back")

	files, err := svc.GetDeployedFilesForMod(ctx, game.ID, "default", "src", "tsm")
	require.NoError(t, err)
	assert.Len(t, files, 2, "lmm claims its paths again")

	// The next deploy treats the other program's files as the user's:
	// kept, never overwritten (#466/#483), until the user restores lmm's.
	plan, err := svc.PlanDeploy(ctx, game, "default", core.DeployOptions{})
	require.NoError(t, err)
	require.Len(t, plan.Mods, 1)
	assert.Equal(t, core.DeployModIndividual, plan.Mods[0].Class)
	_, err = svc.ApplyDeploy(ctx, game, plan, core.DeployOptions{}, nil)
	require.NoError(t, err)
	assertAppFiles(t, paths)

	_, err = svc.ClearModManagedElsewhere(ctx, "src", "tsm", game.ID, "default")
	require.ErrorIs(t, err, core.ErrNotManagedElsewhere)
}

func TestManagedElsewhere_ASteamItemCannotBeHandedToAnotherProgram(t *testing.T) {
	svc := newFlowsTestService(t)
	game := externalTestGame(t)
	seedExternalMod(t, svc, game, "default", "3617086610", "Workshop Item")

	_, err := svc.SetModManagedElsewhere(context.Background(), "steamworkshop", "3617086610", game.ID, "default", "x")
	assertExternalRefusal(t, err, "hand to another program")
	assert.Contains(t, err.Error(), core.ReasonSourceExternalNotHandable)
}

func TestManagedElsewhere_SetClearsTheProfilesOffMarker(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	ctx := context.Background()
	seedNamedInstalledMod(t, svc, game, "src", "off", "Off Mod", "1.0", false, map[string][]byte{"Off/a.lua": []byte("a")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "off", "1.0")
	require.NoError(t, svc.NewProfileManager().SetModDisabled(ctx, game.ID, "default", "src", "off", true))

	res, err := svc.SetModManagedElsewhere(ctx, "src", "off", game.ID, "default", "")
	require.NoError(t, err)
	assert.True(t, res.Mod.Enabled, "the other program keeps it in the game")
	assert.True(t, res.Mod.Deployed)
	assert.Equal(t, "another program", res.Mod.ManagedByLabel())
	prof, err := svc.NewProfileManager().Get(ctx, game.ID, "default")
	require.NoError(t, err)
	assert.False(t, prof.FindRef("src", "off").Disabled)
}

func TestManagedElsewhere_AdoptCanAdoptAModAsManagedElsewhere(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	writeLooseMod(t, game, "TSMAddon-1.0.zip", "the app's")
	writeLooseMod(t, game, "Other-1.0.zip", "mine")

	_, err := svc.PlanAdopt(ctx, game, "default", core.AdoptOptions{SkipMatch: true, ManagedElsewhere: []string{"Nope.zip"}})
	require.ErrorIs(t, err, core.ErrUnknownAdoptEntry)

	// #685: naming entries adopts exactly those, so the plain one is named
	// with Only beside the managed one.
	plan, err := svc.PlanAdopt(ctx, game, "default", core.AdoptOptions{
		SkipMatch: true, Only: []string{"Other-1.0.zip"}, ManagedElsewhere: []string{"TSMAddon-1.0.zip"}, ManagedBy: "TSM app",
	})
	require.NoError(t, err)
	assert.Equal(t, "TSM app", plan.ManagedBy)
	managed := map[string]bool{}
	for _, m := range plan.Matches {
		managed[m.Untracked.FileName] = m.ManagedElsewhere
	}
	assert.Equal(t, map[string]bool{"TSMAddon-1.0.zip": true, "Other-1.0.zip": false}, managed)

	result, err := svc.ApplyAdopt(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, result.Adopted)

	mods, err := svc.GetInstalledMods(ctx, game.ID, "default")
	require.NoError(t, err)
	byName := map[string]domain.InstalledMod{}
	for _, m := range mods {
		byName[m.Name] = m
	}
	require.Len(t, byName, 2)
	var tsm, other domain.InstalledMod
	for _, m := range mods {
		if m.ManagedElsewhere {
			tsm = m
		} else {
			other = m
		}
	}
	require.True(t, tsm.ManagedElsewhere, "%+v", mods)
	assert.Equal(t, "TSM app", tsm.ManagedBy)
	assert.True(t, tsm.External)
	assert.False(t, svc.GetGameCache(game).Exists(cache.Key{GameID: game.ID, SourceID: tsm.SourceID, ModID: tsm.ID, Version: tsm.Version}),
		"lmm keeps no copy of a mod it does not manage")
	assert.False(t, other.ManagedElsewhere)

	// Its one path is known: verify finds it present, then missing.
	report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Force: true}, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, report.Result.ManagedElsewhere)
	require.NoError(t, os.Remove(filepath.Join(game.ModPath, "TSMAddon-1.0.zip")))
	report, err = svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Force: true}, nil)
	require.NoError(t, err)
	var missing bool
	for _, f := range report.Result.Findings {
		missing = missing || (f.ModID == tsm.ID && f.Status == "external_missing")
	}
	assert.True(t, missing, "%+v", report.Result.Findings)
}

func TestManagedElsewhere_SnapshotRestoreLeavesItAloneAndNamesTheProgram(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	require.NoError(t, svc.SaveGame(context.Background(), game))
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	_, err := svc.CreateSnapshot(ctx, game, "default", "known-good")
	require.NoError(t, err)
	plan, err := svc.PlanSnapshotRestore(ctx, game, "known-good")
	require.NoError(t, err)
	assert.Empty(t, plan.ToPurge)
	assert.Empty(t, plan.External, "it is not a Steam item")
	assert.Equal(t, []string{"TradeSkillMaster"}, plan.ManagedElsewhere)

	_, err = svc.ApplySnapshotRestore(ctx, game, plan, core.SnapshotRestoreOptions{}, nil)
	require.NoError(t, err)
	assertAppFiles(t, paths)
	row, err := svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "default")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
}

// #684 review: a snapshot taken while the mod was managed elsewhere,
// restored after the user cleared the state - the mod's state now is the
// user's later choice, so the restore treats it as the ordinary mod it is
// and puts it back, never leaving it purged as if another program had it.
func TestManagedElsewhere_SnapshotRestoreAfterClearPrefersTheCurrentState(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	require.NoError(t, svc.SaveGame(context.Background(), game))
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	_, err := svc.CreateSnapshot(ctx, game, "default", "while-managed")
	require.NoError(t, err)
	_, err = svc.ClearModManagedElsewhere(ctx, "src", "tsm", game.ID, "default")
	require.NoError(t, err)

	plan, err := svc.PlanSnapshotRestore(ctx, game, "while-managed")
	require.NoError(t, err)
	assert.Empty(t, plan.ManagedElsewhere)
	require.Len(t, plan.Mods, 1)
	assert.False(t, plan.Mods[0].External, "%+v", plan.Mods[0])
	assert.True(t, plan.Mods[0].Cached, "%+v", plan.Mods[0])

	_, err = svc.ApplySnapshotRestore(ctx, game, plan, core.SnapshotRestoreOptions{}, nil)
	require.NoError(t, err)
	row, err := svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "default")
	require.NoError(t, err)
	assert.False(t, row.ManagedElsewhere)
	assert.True(t, row.Enabled)
	assert.True(t, row.Deployed, "the restore put it back")
	assertAppFiles(t, paths) // the other program's files are the user's now, kept (#466)
}

// #684 review B3: importing an archive under a managed mod's identity
// would deploy over the other program's files; the plan refuses it, in
// the program's words, before anything is extracted.
func TestManagedElsewhere_ImportArchiveRefusesIt(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	archive := createTestZip(t, t.TempDir(), map[string]string{"TSM/Core.lua": "an archive's copy", "TSM/TSM.toc": "## Version: 4.16"})
	_, err := svc.PlanImportArchive(ctx, game, "default", archive, core.ImportArchiveOptions{SourceID: "src", ModID: "tsm"})
	assertExternalRefusal(t, err, "import")
	assert.Contains(t, err.Error(), "already tracked as managed by TSM app")
	assertAppFiles(t, paths)
}

// The state is per game (#684 review): the mod's files are the game
// directory's, which every profile shares, so setting it marks every
// profile's row, and a switch between two profiles that both list the mod
// neither deploys, disables nor installs it.
func TestManagedElsewhere_PerGame_SwitchBetweenProfilesThatListIt(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	ctx := context.Background()
	seedNamedInstalledMod(t, svc, game, "src", "tsm", "TradeSkillMaster", "4.15.9", true, map[string][]byte{"TSM/Core.lua": []byte("lmm's copy")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "tsm", "4.15.9")
	plan, err := svc.PlanDeploy(ctx, game, "default", core.DeployOptions{})
	require.NoError(t, err)
	_, err = svc.ApplyDeploy(ctx, game, plan, core.DeployOptions{}, nil)
	require.NoError(t, err)
	// "other" lists the mod too, with a row of its own (not deployed).
	seedProfileWithMod(t, svc, game.ID, "other", "src", "tsm", "4.15.9")
	row, err := svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "default")
	require.NoError(t, err)
	row.ProfileName, row.Deployed = "other", false
	require.NoError(t, svc.SaveInstalledMod(ctx, row))

	core := filepath.Join(game.ModPath, "TSM", "Core.lua")
	require.NoError(t, os.Remove(core))
	require.NoError(t, os.WriteFile(core, []byte(appContent), 0o644))
	_, err = svc.SetModManagedElsewhere(ctx, "src", "tsm", game.ID, "default", "TSM app")
	require.NoError(t, err)

	other, err := svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "other")
	require.NoError(t, err)
	assert.True(t, other.ManagedElsewhere, "every profile's row is marked")
	assert.Equal(t, "TSM app", other.ManagedBy)

	for _, to := range []string{"other", "default"} {
		sp, err := svc.PlanProfileSwitch(ctx, game, to)
		require.NoError(t, err)
		assert.Empty(t, sp.ToDisable, to)
		assert.Empty(t, sp.ToEnable, to)
		assert.Empty(t, sp.ToInstall, to)
		_, err = svc.ApplyProfileSwitch(ctx, game, sp, nil)
		require.NoError(t, err)
		assertAppFiles(t, []string{core})
	}

	// Clearing it clears every profile's row.
	_, err = svc.ClearModManagedElsewhere(ctx, "src", "tsm", game.ID, "default")
	require.NoError(t, err)
	other, err = svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "other")
	require.NoError(t, err)
	assert.False(t, other.ManagedElsewhere)
	assertAppFiles(t, []string{core})
}

// A profile that lists a managed mod but has no row of it - one created
// or imported after the state was set - is not a reason to install it: a
// switch to it leaves the other program's files alone, and an apply
// tracks the mod there as the other program's, with where its files are.
func TestManagedElsewhere_PerGame_ProfileWithoutARow(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()
	pm := svc.NewProfileManager()
	_, err := pm.Create(ctx, game.ID, "plain")
	require.NoError(t, err)
	_, err = pm.Create(ctx, game.ID, "lister")
	require.NoError(t, err)
	require.NoError(t, pm.UpsertMod(ctx, game.ID, "lister", domain.ModReference{SourceID: "src", ModID: "tsm", Version: "4.15.9"}))

	for _, to := range []string{"plain", "lister"} {
		sp, err := svc.PlanProfileSwitch(ctx, game, to)
		require.NoError(t, err)
		assert.Empty(t, sp.ToInstall, to)
		assert.Empty(t, sp.ToEnable, to)
		_, err = svc.ApplyProfileSwitch(ctx, game, sp, nil)
		require.NoError(t, err)
		assertAppFiles(t, paths)
	}

	ap, err := svc.PlanProfileApply(ctx, game, "lister")
	require.NoError(t, err)
	_, err = svc.ApplyProfileApply(ctx, game, ap, core.ProfileApplyOptions{}, nil)
	require.NoError(t, err)
	assertAppFiles(t, paths)
	row, err := svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "lister")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere, "the copy is the other program's too")
	assert.Equal(t, "TSM app", row.ManagedBy)

	assertHeldPathsKnown(t, svc, game, "lister")
}

// assertHeldPathsKnown asserts profile's copy of the managed mod "tsm"
// knows where its files are: conflict detection there names it as the
// owner of TSM/Core.lua.
func assertHeldPathsKnown(t *testing.T, svc *core.Service, game *domain.Game, profile string) {
	t.Helper()
	ctx := context.Background()
	seedNamedInstalledMod(t, svc, game, "src", "patch-"+profile, "TSM Patch", "1.0", true, map[string][]byte{"TSM/Core.lua": []byte("patch")})
	row, err := svc.GetInstalledMod(ctx, "src", "patch-"+profile, game.ID, "default")
	require.NoError(t, err)
	row.ProfileName = profile
	require.NoError(t, svc.SaveInstalledMod(ctx, row))
	require.NoError(t, svc.NewProfileManager().UpsertMod(ctx, game.ID, profile, domain.ModReference{SourceID: "src", ModID: "patch-" + profile, Version: "1.0"}))
	conflicts, err := svc.GetProfileConflicts(ctx, game, profile)
	require.NoError(t, err)
	require.Len(t, conflicts, 1, "%+v", conflicts)
	assert.Equal(t, "TSM/Core.lua", conflicts[0].Path)
	assert.Equal(t, "src:tsm", conflicts[0].Owner.Key)
}

// #684 review: a profile import that copies a managed mod's row keeps it
// the other program's - per game - with where its files are, and never
// claims an lmm deployment of it.
func TestManagedElsewhere_PerGame_ProfileImportKeepsItManaged(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()

	data, err := config.ExportProfile(&domain.Profile{Name: "imported", GameID: game.ID,
		Mods: []domain.ModReference{{SourceID: "src", ModID: "tsm", Version: "4.15.9", FileIDs: []string{"f1"}}}})
	require.NoError(t, err)
	plan, err := svc.PlanImport(ctx, game, data)
	require.NoError(t, err)
	_, err = svc.ApplyImport(ctx, game, plan, core.ProfileImportOptions{Install: true}, nil)
	require.NoError(t, err)
	assertAppFiles(t, paths)

	row, err := svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "imported")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
	assert.Equal(t, "TSM app", row.ManagedBy)
	assert.True(t, row.External)
	assertHeldPathsKnown(t, svc, game, "imported")
}

// #684 review: a duplicated profile's copy of a managed mod is the other
// program's too, and knows where its files are.
func TestManagedElsewhere_PerGame_DuplicateCarriesTheHeldPaths(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	paths := seedManagedMod(t, svc, game)
	ctx := context.Background()
	require.NoError(t, svc.SaveGame(ctx, game))

	_, err := svc.DuplicateProfile(ctx, game.ID, "default", "dup")
	require.NoError(t, err)
	row, err := svc.GetInstalledMod(ctx, "src", "tsm", game.ID, "dup")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
	assert.Equal(t, "TSM app", row.ManagedBy)
	assertHeldPathsKnown(t, svc, game, "dup")
	assertAppFiles(t, paths)
}

// #683 x #684: a mod another program manages is never in a plan's or
// verify's replaced files - those files are that program's by design -
// and a restore of it is refused in the program's words.
func TestManagedElsewhere_NeverInReplacedFiles(t *testing.T) {
	svc := newFlowsTestService(t)
	game := managedTestGame(t)
	require.NoError(t, svc.SaveGame(context.Background(), game))
	seedManagedMod(t, svc, game)
	ctx := context.Background()

	deploy, err := svc.PlanDeploy(ctx, game, "default", core.DeployOptions{})
	require.NoError(t, err)
	assert.Empty(t, deploy.ReplacedFiles)
	apply, err := svc.PlanProfileApply(ctx, game, "default")
	require.NoError(t, err)
	assert.Empty(t, apply.ReplacedFiles)
	_, err = svc.NewProfileManager().Create(ctx, game.ID, "other")
	require.NoError(t, err)
	sw, err := svc.PlanProfileSwitch(ctx, game, "other")
	require.NoError(t, err)
	assert.Empty(t, sw.ReplacedFiles)

	report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Tier: core.VerifyFull, Force: true}, nil)
	require.NoError(t, err)
	for _, f := range report.Result.Findings {
		assert.Empty(t, f.Paths, "%+v", f)
		assert.NotEqual(t, core.VerifyStatusDeployedModified, f.Status, "%+v", f)
	}

	_, err = svc.PlanRestoreReplaced(ctx, game, "default", "src", "tsm")
	assertExternalRefusal(t, err, "restore")
	assert.Contains(t, err.Error(), "TSM app manages this mod's files")
	assert.Contains(t, err.Error(), "lmm mod set-managed tsm --unset")
	assert.NotContains(t, err.Error(), "Steam")
}

// #684 re-review (4): the state is the game's, so adopt honours it in every
// profile. adoptInto makes profile the active one and adopts every
// untracked entry there, name as managed by "TSM app" when managed is set.
func adoptInto(t *testing.T, svc *core.Service, game *domain.Game, profile, name string, managed bool) *core.AdoptPlan {
	t.Helper()
	ctx := context.Background()
	pm := svc.NewProfileManager()
	if _, err := pm.Get(ctx, game.ID, profile); err != nil {
		_, err = pm.Create(ctx, game.ID, profile)
		require.NoError(t, err)
	}
	require.NoError(t, pm.SetDefault(ctx, game.ID, profile))
	opts := core.AdoptOptions{SkipMatch: len(game.SourceIDs) == 0}
	if managed {
		opts.ManagedElsewhere, opts.ManagedBy = []string{name}, "TSM app"
	}
	plan, err := svc.PlanAdopt(ctx, game, profile, opts)
	require.NoError(t, err)
	_, err = svc.ApplyAdopt(ctx, game, plan, nil)
	require.NoError(t, err)
	return plan
}

// withAcmeSource gives game a source an adopt matches both AcmeMod
// archives to, as mod 42: the same identity in every profile.
func withAcmeSource(t *testing.T, svc *core.Service, game *domain.Game) {
	t.Helper()
	src := newAdoptTestSource("acme-source")
	src.searchMods = []domain.Mod{{ID: "42", SourceID: "acme-source", Name: "AcmeMod", GameID: "g1"}}
	src.files = []domain.DownloadableFile{
		{ID: "77", FileName: "AcmeMod-1.0.zip", Version: "1.0"},
		{ID: "78", FileName: "AcmeMod-2.0.zip", Version: "2.0"},
	}
	svc.RegisterSource(src)
	game.SourceIDs = map[string]string{"acme-source": "g1"}
	require.NoError(t, svc.SaveGame(context.Background(), game))
}

// onlyRowIn returns profile's one installed row.
func onlyRowIn(t *testing.T, svc *core.Service, game *domain.Game, profile string) domain.InstalledMod {
	t.Helper()
	mods, err := svc.GetInstalledMods(context.Background(), game.ID, profile)
	require.NoError(t, err)
	require.Len(t, mods, 1, profile)
	return mods[0]
}

func TestManagedElsewhere_AdoptManagedMarksEveryProfilesRow(t *testing.T) {
	svc, game := newAdoptTestService(t)
	withAcmeSource(t, svc, game)
	writeLooseMod(t, game, "AcmeMod-1.0.zip", "the app's")
	adoptInto(t, svc, game, "survival", "AcmeMod-1.0.zip", false)
	require.False(t, onlyRowIn(t, svc, game, "survival").ManagedElsewhere)

	adoptInto(t, svc, game, "default", "AcmeMod-1.0.zip", true)
	for _, p := range []string{"default", "survival"} {
		row := onlyRowIn(t, svc, game, p)
		assert.Equal(t, "42", row.ID, p)
		assert.True(t, row.ManagedElsewhere, p)
		assert.Equal(t, "TSM app", row.ManagedBy, p)
		assert.True(t, row.External, p)
	}
	// survival's ledger claim is set aside, so verify there reports the
	// mod as the other program's.
	report, err := svc.VerifyReport(context.Background(), game, "survival", core.VerifyOptions{Force: true}, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, report.Result.ManagedElsewhere)
}

func TestManagedElsewhere_PlainAdoptOfAModManagedElsewhereInTheGameAdoptsItManaged(t *testing.T) {
	check := func(t *testing.T, svc *core.Service, game *domain.Game, plan *core.AdoptPlan) {
		t.Helper()
		require.Len(t, plan.Matches, 1)
		assert.True(t, plan.Matches[0].ManagedElsewhere, "the preview says so")
		assert.Equal(t, "TSM app", plan.ManagedBy)
		row := onlyRowIn(t, svc, game, "survival")
		assert.True(t, row.ManagedElsewhere)
		assert.Equal(t, "TSM app", row.ManagedBy)
		assert.False(t, svc.GetGameCache(game).Exists(cache.Key{GameID: game.ID, SourceID: row.SourceID, ModID: row.ID, Version: row.Version}),
			"lmm keeps no copy of a mod it does not manage")
	}
	// The same mod, by identity: another archive of it, matched to it.
	t.Run("same mod", func(t *testing.T) {
		svc, game := newAdoptTestService(t)
		withAcmeSource(t, svc, game)
		writeLooseMod(t, game, "AcmeMod-1.0.zip", "the app's")
		adoptInto(t, svc, game, "default", "AcmeMod-1.0.zip", true)
		require.NoError(t, os.Remove(filepath.Join(game.ModPath, "AcmeMod-1.0.zip")))
		writeLooseMod(t, game, "AcmeMod-2.0.zip", "the app's, updated")

		check(t, svc, game, adoptInto(t, svc, game, "survival", "AcmeMod-2.0.zip", false))
	})
	// A local entry is a new identity on every adopt, so its file says
	// whose it is: a file a managed mod of the game holds is tracked
	// (#685), in every profile, and naming it is refused with that mod.
	t.Run("same file", func(t *testing.T) {
		svc, game := newAdoptTestService(t)
		writeLooseMod(t, game, "TSMAddon-1.0.zip", "the app's")
		adoptInto(t, svc, game, "default", "TSMAddon-1.0.zip", true)

		plan := adoptInto(t, svc, game, "survival", "TSMAddon-1.0.zip", false)
		assert.Empty(t, plan.Matches, "the held file is not offered again")
		require.Len(t, plan.Scan.Tracked, 1)
		assert.Equal(t, "TSMAddon", plan.Scan.Tracked[0].TrackedBy)
		_, err := svc.PlanAdopt(context.Background(), game, "survival", core.AdoptOptions{SkipMatch: true, Only: []string{"TSMAddon-1.0.zip"}})
		require.ErrorIs(t, err, core.ErrAdoptEntryTracked)
	})
}
