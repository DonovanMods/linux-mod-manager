package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupModRestoreTest is the lock fixture with mod "a" deployed by symlink,
// whose a.esp an addon's own updater then replaced with a file (#683).
func setupModRestoreTest(t *testing.T) (*core.Service, *domain.Game, string) {
	t.Helper()
	svc, game, _ := setupDoModLockTest(t)
	restoreYes, restoreDryRun = false, false
	t.Cleanup(func() { restoreYes, restoreDryRun = false, false })
	seedLockableMod(t, svc, game, "a", "Mod A", "1.0")
	require.NoError(t, svc.GetGameCache(game).Store(cache.Key{GameID: game.ID, SourceID: "src", ModID: "a", Version: "1.0"}, "a.esp", []byte("mod a")))
	_, err := svc.DeployProfile(context.Background(), game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	path := filepath.Join(game.ModPath, "a.esp")
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.WriteFile(path, []byte("UPDATER"), 0o644))
	return svc, game, path
}

func stdinWith(t *testing.T, input string) {
	t.Helper()
	old := os.Stdin
	r, w, err := os.Pipe()
	require.NoError(t, err)
	_, err = w.WriteString(input)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; _ = r.Close() })
}

func TestDoModRestore_DryRunListsEveryPathAndWritesNothing(t *testing.T) {
	svc, game, path := setupModRestoreTest(t)
	restoreDryRun = true

	out := captureStdout(t, func() error { return doModRestore(context.Background(), svc, game, "a") })
	assert.Contains(t, out, "(dry run)")
	assert.Contains(t, out, "Would overwrite 1 file(s)")
	assert.Contains(t, out, "  a.esp")
	assert.Contains(t, out, "replaced outside lmm (by you or another program")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "UPDATER", string(data))
}

func TestDoModRestore_AsksAndADeclineWritesNothing(t *testing.T) {
	svc, game, path := setupModRestoreTest(t)
	stdinWith(t, "n\n")

	var runErr error
	out := captureStdout(t, func() error {
		runErr = doModRestore(context.Background(), svc, game, "a")
		return nil
	})
	assert.True(t, errors.Is(runErr, ErrCancelled), "%v", runErr)
	assert.Contains(t, out, "Overwrite these files? [y/N]")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "UPDATER", string(data))
}

func TestDoModRestore_YesRestoresTheModsFile(t *testing.T) {
	svc, game, path := setupModRestoreTest(t)
	restoreYes = true

	out := captureStdout(t, func() error { return doModRestore(context.Background(), svc, game, "a") })
	assert.Contains(t, out, "Restored 1 file(s) of Mod A")
	info, err := os.Lstat(path)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "lmm's link is back")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "mod a", string(data))
}

func TestDoModRestore_JSONWithoutYesRefusesUnread(t *testing.T) {
	svc, game, path := setupModRestoreTest(t)
	oldJSON := jsonOutput
	jsonOutput = true
	t.Cleanup(func() { jsonOutput = oldJSON })

	err := assertStdinNeverRead(t, func() error { return doModRestore(context.Background(), svc, game, "a") })
	assert.True(t, errors.Is(err, core.ErrConfirmationRequired), "%v", err)
	data, rerr := os.ReadFile(path)
	require.NoError(t, rerr)
	assert.Equal(t, "UPDATER", string(data))
}

func TestDoModRestore_JSONDryRunIsThePlan(t *testing.T) {
	svc, game, _ := setupModRestoreTest(t)
	oldJSON := jsonOutput
	jsonOutput, restoreDryRun = true, true
	t.Cleanup(func() { jsonOutput = oldJSON })

	out := captureStdout(t, func() error { return doModRestore(context.Background(), svc, game, "a") })
	var doc struct {
		Restore []core.ReplacedPath `json:"restore"`
		Note    string              `json:"note"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &doc), out)
	require.Len(t, doc.Restore, 1)
	assert.Equal(t, "a.esp", doc.Restore[0].Path)
	assert.Contains(t, doc.Note, "What is there now is lost")
}

func TestRenderVerifyFinding_GroupsReplacedFilesPerMod(t *testing.T) {
	paths := make([]core.ReplacedPath, 5)
	for i := range paths {
		paths[i] = core.ReplacedPath{Path: "TSM/f" + string(rune('a'+i)) + ".lua"}
	}
	out := captureStdout(t, func() error {
		renderVerifyFinding(core.VerifyEvent{Finding: core.VerifyFinding{
			ModID: "26886", ModName: "TradeSkillMaster", SourceID: "curseforge",
			Status:        core.VerifyStatusDeployedModified,
			Note:          "TradeSkillMaster: 5 of its files were replaced outside lmm",
			FixableReason: "--fix never writes over files lmm did not put there",
			Paths:         paths,
		}})
		return nil
	})
	assert.Equal(t, 1, strings.Count(out, "REPLACED OUTSIDE LMM"), out)
	assert.Contains(t, out, "all 5 files")
	assert.Contains(t, out, "lmm mod restore 26886 -s curseforge --dry-run")
}

func TestRenderUninstallPlan_CountsTheFilesItKeeps(t *testing.T) {
	out := captureStdout(t, func() error {
		renderUninstallPlan(&core.UninstallPlan{
			Mod:   domain.InstalledMod{Mod: domain.Mod{ID: "a", SourceID: "src", Name: "Mod A"}},
			Files: []string{"b.esp"},
			Kept:  []core.PurgeKeptPath{{Path: "a.esp", Reason: core.PurgeKeptUserFile, Note: "lmm's link was replaced outside lmm (by you or another program, such as an addon's own updater)"}},
		}, "default")
		return nil
	})
	assert.Contains(t, out, "Would remove 1 file(s) from the game directory")
	assert.Contains(t, out, "Would keep 1 file(s) in place (1 replaced or changed outside lmm)")
}

func TestJSONGolden_ModRestore(t *testing.T) {
	t.Run("dry_run", func(t *testing.T) {
		svc, game, _ := setupModRestoreTest(t)
		withJSONOutput(t)
		restoreDryRun = true
		out := captureStdout(t, func() error { return doModRestore(context.Background(), svc, game, "a") })
		assertJSONCLIGolden(t, "mod_restore_dry_run", out)
	})
	t.Run("apply", func(t *testing.T) {
		svc, game, _ := setupModRestoreTest(t)
		withJSONOutput(t)
		restoreYes = true
		out := captureStdout(t, func() error { return doModRestore(context.Background(), svc, game, "a") })
		assertJSONCLIGolden(t, "mod_restore", out)
	})
}
