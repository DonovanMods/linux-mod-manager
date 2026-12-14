package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupReinstallTest is the lock fixture with mod "a" deployed under MyMod/
// from its cache, and a settings file the mod made since (#689).
func setupReinstallTest(t *testing.T) (*core.Service, *domain.Game) {
	t.Helper()
	svc, game, _ := setupDoModLockTest(t)
	reinstallFresh, reinstallDryRun, restoreAsideDryRun = false, false, false
	t.Cleanup(func() { reinstallFresh, reinstallDryRun, restoreAsideDryRun = false, false, false })
	seedLockableMod(t, svc, game, "a", "Mod A", "1.0")
	require.NoError(t, svc.GetGameCache(game).Store(cache.Key{GameID: game.ID, SourceID: "src", ModID: "a", Version: "1.0"}, "MyMod/a.esp", []byte("mod a")))
	_, err := svc.DeployProfile(context.Background(), game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "MyMod", "settings.ini"), []byte("made"), 0o644))
	return svc, game
}

func reinstallA(t *testing.T, svc *core.Service, game *domain.Game, fresh, dryRun bool) error {
	t.Helper()
	return doReinstall(context.Background(), svc, game, "default", "src", "a",
		core.ReinstallPlanOptions{Fresh: fresh}, reinstallRun{dryRun: dryRun})
}

// setAsideStamp is a set-aside folder's timestamp, which a golden cannot
// hold.
var setAsideStamp = regexp.MustCompile(`\d{8}T\d{6}Z|\d{4}-\d{2}-\d{2} \d{2}:\d{2}`)

func TestDoReinstall_FreshDryRunListsTheFilesAndMovesNothing(t *testing.T) {
	svc, game := setupReinstallTest(t)
	out := captureStdout(t, func() error { return reinstallA(t, svc, game, true, true) })
	assert.Contains(t, out, "(dry run)")
	assert.Contains(t, out, "Installing Mod A 1.0 fresh")
	assert.Contains(t, out, "Files to set aside (1):")
	assert.Contains(t, out, "  MyMod/settings.ini (made in a folder only this mod deploys into)")
	assert.FileExists(t, filepath.Join(game.ModPath, "MyMod", "settings.ini"))
}

func TestDoReinstall_FreshSetsAsideAndNamesTheRestoreCommand(t *testing.T) {
	svc, game := setupReinstallTest(t)
	out := captureStdout(t, func() error { return reinstallA(t, svc, game, true, false) })
	assert.Contains(t, out, "Installed fresh: Mod A 1.0")
	assert.Contains(t, out, "`lmm mod restore-set-aside a` puts it back")
	assert.NoFileExists(t, filepath.Join(game.ModPath, "MyMod", "settings.ini"))

	out = captureStdout(t, func() error { return doModRestoreSetAside(context.Background(), svc, game, "a") })
	assert.Contains(t, out, "Put back 1 set-aside file(s) of Mod A")
	data, err := os.ReadFile(filepath.Join(game.ModPath, "MyMod", "settings.ini"))
	require.NoError(t, err)
	assert.Equal(t, "made", string(data))
}

func TestDoReinstall_PlainLeavesTheFilesItMade(t *testing.T) {
	svc, game := setupReinstallTest(t)
	out := captureStdout(t, func() error { return reinstallA(t, svc, game, false, false) })
	assert.Contains(t, out, "Reinstalled: Mod A 1.0")
	assert.NotContains(t, out, "set aside")
	assert.FileExists(t, filepath.Join(game.ModPath, "MyMod", "settings.ini"))
}

func TestCheckUpdateFreshFlags(t *testing.T) {
	t.Cleanup(func() { updateFresh, updateAll, updateFromFile = false, false, "" })
	updateFresh = true
	assert.ErrorContains(t, checkUpdateFreshFlags(nil), "give its mod ID")
	updateAll = true
	assert.ErrorContains(t, checkUpdateFreshFlags([]string{"a"}), "--all")
	updateAll, updateFromFile = false, "x.zip"
	assert.ErrorContains(t, checkUpdateFreshFlags([]string{"a"}), "--from-file")
	updateFromFile = ""
	assert.NoError(t, checkUpdateFreshFlags([]string{"a"}))
}

func TestJSONGolden_ModReinstall(t *testing.T) {
	t.Run("fresh_dry_run", func(t *testing.T) {
		svc, game := setupReinstallTest(t)
		withJSONOutput(t)
		out := captureStdout(t, func() error { return reinstallA(t, svc, game, true, true) })
		assertJSONCLIGolden(t, "mod_reinstall_fresh_dry_run", out)
	})
	t.Run("fresh", func(t *testing.T) {
		svc, game := setupReinstallTest(t)
		withJSONOutput(t)
		out := captureStdout(t, func() error { return reinstallA(t, svc, game, true, false) })
		out = setAsideStamp.ReplaceAllString(out, "<STAMP>")
		assertJSONCLIGolden(t, "mod_reinstall_fresh", out, dataDir, "<DATA>", game.ModPath, "<GAME>")
	})
	t.Run("restore_set_aside", func(t *testing.T) {
		svc, game := setupReinstallTest(t)
		require.NoError(t, reinstallA(t, svc, game, true, false))
		withJSONOutput(t)
		restoreAsideDryRun = true
		out := captureStdout(t, func() error { return doModRestoreSetAside(context.Background(), svc, game, "a") })
		out = setAsideStamp.ReplaceAllString(out, "<STAMP>")
		assertJSONCLIGolden(t, "mod_restore_set_aside_dry_run", out, dataDir, "<DATA>", game.ModPath, "<GAME>")
		restoreAsideDryRun = false
		out = captureStdout(t, func() error { return doModRestoreSetAside(context.Background(), svc, game, "a") })
		out = setAsideStamp.ReplaceAllString(out, "<STAMP>")
		assertJSONCLIGolden(t, "mod_restore_set_aside", out, dataDir, "<DATA>", game.ModPath, "<GAME>")
	})
}

// TestRenderReinstallResult_PrintsTheNote (#689 review C3): the sentence
// about files lmm could not attribute reaches the terminal after a fresh
// install, not only its plan.
func TestRenderReinstallResult_PrintsTheNote(t *testing.T) {
	out := captureStdout(t, func() error {
		renderReinstallResult(&core.ReinstallResult{Name: "Mod A", Version: "1.0", FromVersion: "1.0", Fresh: true,
			Note: "lmm cannot tell which files Mod A made in the game's own folders."})
		return nil
	})
	assert.Contains(t, out, "Installed fresh: Mod A 1.0")
	assert.Contains(t, out, "  lmm cannot tell which files Mod A made in the game's own folders.")
}

// TestReportError_JSON_SetAsideKeptError (#689 review B4): a fresh install
// that failed with files still set aside carries the set-aside to the
// envelope, and its sentence says where they are and how to put them back.
func TestReportError_JSON_SetAsideKeptError(t *testing.T) {
	withJSONOutput(t)
	sa := &core.SetAsideSummary{
		Dir:     "/data/lmm/set-aside/g1/20261214T120000Z-src-a",
		Files:   []core.SetAsideFile{{Path: "MyMod/settings.ini", Original: "/game/MyMod/settings.ini", Stored: "mod_path/MyMod/settings.ini", Size: 4, Reason: core.LeftoverByBaseline}},
		Restore: "lmm mod restore-set-aside a",
		Note:    "Set aside 1 file Mod A made in /data/lmm/set-aside/g1/20261214T120000Z-src-a; `lmm mod restore-set-aside a` puts it back.",
	}
	err := &core.SetAsideKeptError{Err: errors.New("updating profile: disk full"), SetAside: sa}
	out := captureStdout(t, func() error { reportError(err); return nil })
	assert.Equal(t, `{
  "error": "updating profile: disk full - Set aside 1 file Mod A made in /data/lmm/set-aside/g1/20261214T120000Z-src-a; `+"`lmm mod restore-set-aside a`"+` puts it back.",
  "details": {
    "dir": "/data/lmm/set-aside/g1/20261214T120000Z-src-a",
    "files": [
      {
        "path": "MyMod/settings.ini",
        "original": "/game/MyMod/settings.ini",
        "stored": "mod_path/MyMod/settings.ini",
        "size": 4,
        "reason": "baseline"
      }
    ],
    "restore": "lmm mod restore-set-aside a",
    "note": "Set aside 1 file Mod A made in /data/lmm/set-aside/g1/20261214T120000Z-src-a; `+"`lmm mod restore-set-aside a`"+` puts it back."
  }
}
`, out)
}

func TestLeftoverReason_AnEditedFile(t *testing.T) {
	assert.Equal(t, "one of its files, changed outside lmm: its own copy goes back", leftoverReason(core.Leftover{Reason: core.LeftoverEdited}))
}

// #689 ruling: a fresh install's plan says where its files come from - a
// new download, or lmm's cache - before the user confirms; and a fresh
// install from a cache lmm could not prove unmodified says so, plan and
// result.
func TestRenderReinstall_SaysWhereTheFilesComeFrom(t *testing.T) {
	out := captureStdout(t, func() error {
		renderReinstallPlan(&core.ReinstallPlan{Fresh: true, Reacquires: true, Note: "Installing Mod A 1.0 fresh."})
		return nil
	})
	assert.Contains(t, out, "Files from: a new download")
	out = captureStdout(t, func() error {
		renderReinstallPlan(&core.ReinstallPlan{Fresh: true, FromCache: true, Note: "Installing Mod A 1.0 fresh."})
		return nil
	})
	assert.Contains(t, out, "Files from: lmm's cache")
	stderr := captureStderr(t, func() {
		renderReinstallResult(&core.ReinstallResult{Name: "Mod A", Version: "1.0", FromVersion: "1.0", Fresh: true, FromCache: true,
			CacheUnverified: "lmm couldn't confirm its copy of Mod A's files is unmodified, so files you edited may come back as edited."})
	})
	assert.Contains(t, stderr, "Warning: lmm couldn't confirm its copy of Mod A's files is unmodified")
}
