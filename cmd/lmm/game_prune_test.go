package main

// game_prune_test.go covers `lmm game prune` (#687): the dry run lists an
// unknown game's records and removes nothing, the prune removes them (and
// only them), a game it keeps is said with the reason, --json without
// --yes is refused, and `lmm game list` points at the prune.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupGamePruneTest builds a sandboxed service with one configured game
// and the owner's two stray rows under CurseForge's WoW id "1".
func setupGamePruneTest(t *testing.T) (*core.Service, *domain.Game) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	configDir = t.TempDir()
	dataDir = t.TempDir()
	svc, err := core.NewService(core.ServiceConfig{ConfigDir: configDir, DataDir: dataDir, CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	ctx := context.Background()
	game := &domain.Game{ID: "wow", Name: "World of Warcraft", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	require.NoError(t, svc.SaveGame(ctx, game))
	for _, m := range []domain.Mod{
		{ID: "1815567", SourceID: "curseforge", Name: "ExploreForever", GameID: "1"},
		{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "1"},
	} {
		require.NoError(t, svc.SaveInstalledMod(ctx, &domain.InstalledMod{Mod: m, ProfileName: "EllesmereUI+", Enabled: true}))
	}
	oldDry, oldYes, oldJSON := gamePruneDryRun, gamePruneYes, jsonOutput
	gamePruneDryRun, gamePruneYes, jsonOutput = false, true, false
	t.Cleanup(func() { gamePruneDryRun, gamePruneYes, jsonOutput = oldDry, oldYes, oldJSON })
	return svc, game
}

func strayRowsLeft(t *testing.T, svc *core.Service) int {
	t.Helper()
	unknown, err := svc.UnknownGames(context.Background())
	require.NoError(t, err)
	n := 0
	for _, g := range unknown {
		n += len(g.Mods)
	}
	return n
}

func TestGamePrune_DryRunListsAndRemovesNothing(t *testing.T) {
	svc, _ := setupGamePruneTest(t)
	gamePruneDryRun = true

	out := captureStdout(t, func() error { return doGamePrune(context.Background(), svc, nil) })
	assert.Contains(t, out, "1:")
	assert.Contains(t, out, "TradeSkillMaster (curseforge:26886) in EllesmereUI+")
	assert.Contains(t, out, "ExploreForever (curseforge:1815567) in EllesmereUI+")
	assert.Contains(t, out, "dry-run: nothing removed")
	assert.Equal(t, 2, strayRowsLeft(t, svc))
}

func TestGamePrune_RemovesTheRecords(t *testing.T) {
	svc, game := setupGamePruneTest(t)
	require.NoError(t, svc.SaveInstalledMod(context.Background(), &domain.InstalledMod{
		Mod: domain.Mod{ID: "9", SourceID: "curseforge", Name: "Kept", GameID: game.ID}, ProfileName: "default", Enabled: true,
	}))

	out := captureStdout(t, func() error { return doGamePrune(context.Background(), svc, []string{"1"}) })
	assert.Contains(t, out, "✓ Removed lmm's records of 1 (2 installed mods).")
	assert.Zero(t, strayRowsLeft(t, svc))
	_, err := svc.GetInstalledMod(context.Background(), "curseforge", "9", game.ID, "default")
	assert.NoError(t, err)

	out = captureStdout(t, func() error { return doGamePrune(context.Background(), svc, nil) })
	assert.Contains(t, out, "Nothing to prune")
}

func TestGamePrune_SaysWhyAGameIsKept(t *testing.T) {
	svc, _ := setupGamePruneTest(t)
	require.NoError(t, os.MkdirAll(filepath.Join(configDir, "games", "1", "profiles"), 0o755))

	out, stderr, err := captureStdoutAndStderr(t, func() error { return doGamePrune(context.Background(), svc, nil) })
	require.NoError(t, err)
	assert.Contains(t, stderr, "kept lmm's records of 1: its profiles are still in")
	assert.Contains(t, out, "Nothing to prune")
	assert.Equal(t, 2, strayRowsLeft(t, svc))
}

func TestGamePrune_RefusesAConfiguredGame(t *testing.T) {
	svc, game := setupGamePruneTest(t)
	err := doGamePrune(context.Background(), svc, []string{game.ID})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "games.yaml")
}

func TestGamePrune_UnderJSONWithoutYesIsRefused(t *testing.T) {
	svc, _ := setupGamePruneTest(t)
	gamePruneYes = false
	withJSONOutput(t)
	err := doGamePrune(context.Background(), svc, nil)
	require.ErrorIs(t, err, core.ErrConfirmationRequired)
	assert.Equal(t, 2, strayRowsLeft(t, svc))
}

func TestJSONGolden_GamePrune(t *testing.T) {
	t.Run("dry run", func(t *testing.T) {
		svc, _ := setupGamePruneTest(t)
		gamePruneDryRun = true
		withJSONOutput(t)
		out := captureStdout(t, func() error { return doGamePrune(context.Background(), svc, nil) })
		assertJSONCLIGolden(t, "game_prune_dry_run", out)
	})
	t.Run("prune", func(t *testing.T) {
		svc, _ := setupGamePruneTest(t)
		withJSONOutput(t)
		out := captureStdout(t, func() error { return doGamePrune(context.Background(), svc, nil) })
		assertJSONCLIGolden(t, "game_prune", out)
	})
}

// TestGameList_PointsAtTheUnknownGames: the game list names the game ids
// lmm holds records for that it does not list, and the prune.
func TestGameList_PointsAtTheUnknownGames(t *testing.T) {
	svc, _ := setupGamePruneTest(t)
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	_, stderr, err := captureStdoutAndStderr(t, func() error { return doGameList(cmd, svc) })
	require.NoError(t, err)
	assert.Contains(t, stderr, "lmm holds records for 1 game id games.yaml does not list (1)")
	assert.Contains(t, stderr, "lmm game prune --dry-run")
}

// seedGamePruneRecords writes deploy and held records under the owner's
// game id "1" straight into the database, as an older lmm left them (#688).
func seedGamePruneRecords(t *testing.T, held []domain.DeployPath, heldAt string, deployed ...db.DeployedFileRecord) {
	t.Helper()
	ctx := context.Background()
	raw, err := db.New(filepath.Join(dataDir, "lmm.db"))
	require.NoError(t, err)
	defer func() { require.NoError(t, raw.Close()) }()
	if len(held) > 0 {
		_, err = raw.SaveManagedElsewhereMod(ctx, &domain.InstalledMod{
			Mod:         domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "1"},
			ProfileName: "EllesmereUI+", Enabled: true, ManagedElsewhere: true, ManagedBy: "WowUp",
		}, heldAt, held)
		require.NoError(t, err)
	}
	for _, rec := range deployed {
		require.NoError(t, raw.RecordDeployedFile(ctx, rec))
	}
}

// TestGamePrune_HeldRecordsArePruned is #688 on the owner's machine:
// TradeSkillMaster's files, held for another program under the AddOns
// folder (which exists), no longer keep game 1. The dry run counts them as
// held, the prune forgets them, and the files stay.
func TestGamePrune_HeldRecordsArePruned(t *testing.T) {
	svc, game := setupGamePruneTest(t)
	toc := filepath.Join(game.ModPath, "TradeSkillMaster", "TradeSkillMaster.toc")
	require.NoError(t, os.MkdirAll(filepath.Dir(toc), 0o755))
	require.NoError(t, os.WriteFile(toc, []byte("## Title: TSM"), 0o644))
	seedGamePruneRecords(t, []domain.DeployPath{
		domain.ModPathFile("TradeSkillMaster/TradeSkillMaster.toc"), domain.ModPathFile("TradeSkillMaster/Core.lua"),
	}, game.ModPath)

	gamePruneDryRun = true
	out, stderr, err := captureStdoutAndStderr(t, func() error { return doGamePrune(context.Background(), svc, nil) })
	require.NoError(t, err)
	assert.NotContains(t, stderr, "kept")
	assert.Contains(t, out, "2 held records of another program's files (they stay on disk)")
	assert.NotContains(t, out, "deploy record")

	gamePruneDryRun = false
	out = captureStdout(t, func() error { return doGamePrune(context.Background(), svc, nil) })
	assert.Contains(t, out, "✓ Removed lmm's records of 1 (2 installed mods).")
	assert.Zero(t, strayRowsLeft(t, svc))
	assert.FileExists(t, toc, "a prune never touches a held file")
}

// TestGamePrune_KeptForDeployedFilesSaysWhichAndWhatToDo (#688): files lmm
// deployed, still under a folder that exists, keep the game; the warning
// counts them, names them, gives a remedy, and says the id looks like a
// source's.
func TestGamePrune_KeptForDeployedFilesSaysWhichAndWhatToDo(t *testing.T) {
	svc, _ := setupGamePruneTest(t)
	addons := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(addons, "a.lua"), []byte("x"), 0o644))
	seedGamePruneRecords(t, []domain.DeployPath{domain.ModPathFile("TSM/b.lua")}, addons, db.DeployedFileRecord{
		GameID: "1", Profile: "EllesmereUI+", Path: domain.ModPathFile("a.lua"), SourceID: "curseforge", ModID: "1815567", ModPath: addons,
	})

	gamePruneDryRun = true
	_, stderr, err := captureStdoutAndStderr(t, func() error { return doGamePrune(context.Background(), svc, nil) })
	require.NoError(t, err)
	assert.Contains(t, stderr, "Warning: kept lmm's records of 1: 1 file lmm deployed is still in "+addons+" (a.lua), and no game in games.yaml records it: add the game back to games.yaml and run `lmm purge`, or delete that file, then prune again (game id 1 looks like a source's game id")
	assert.Equal(t, 2, strayRowsLeft(t, svc))
}
