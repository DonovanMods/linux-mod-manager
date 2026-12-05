package serve_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedUnknownGame saves the owner's two stray rows under CurseForge's WoW
// id "1", a game id games.yaml does not list (#687).
func seedUnknownGame(t *testing.T, f e2eFixture) {
	t.Helper()
	for _, m := range []domain.Mod{
		{ID: "1815567", SourceID: "curseforge", Name: "ExploreForever", GameID: "1"},
		{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "1"},
	} {
		require.NoError(t, f.Svc.SaveInstalledMod(context.Background(), &domain.InstalledMod{Mod: m, ProfileName: "EllesmereUI+", Enabled: true}))
	}
}

// TestE2E_SetupGames_UnknownGamesAreListedAndRemoved is #687's Setup >
// Games: the unknown game's rows are listed with what a prune does, the
// preview names each one, and Confirm removes the records - after which
// the section is gone.
func TestE2E_SetupGames_UnknownGamesAreListedAndRemoved(t *testing.T) {
	f := newE2EFixtureWithCopyableMods(t)
	seedUnknownGame(t, f)

	const section = `[data-testid="setup-unknown-games"]`
	var sectionText, planText string
	f.runInBrowser(t,
		chromedp.Navigate(f.SetupPath("games")),
		chromedp.WaitVisible(section+` [data-action="plan-game-prune"]`, chromedp.ByQuery),
		textContent(section, &sectionText),
		clickWhenSettled(section+` [data-action="plan-game-prune"]`),
		planOpen("game_prune"),
		textContent(`.modal[data-kind="game_prune"] .plan`, &planText),
		clickWhenSettled(`.modal[data-kind="game_prune"] [data-action="confirm"]`),
		pollUntil(`!document.querySelector('`+section+`')`),
	)
	assert.Contains(t, sectionText, "Unknown games")
	assert.Contains(t, sectionText, "TradeSkillMaster")
	assert.Contains(t, sectionText, "Removes them")
	assert.Contains(t, planText, "TradeSkillMaster (curseforge:26886)")
	assert.Contains(t, planText, "No file is touched")

	deadline := time.Now().Add(10 * time.Second)
	for {
		unknown, err := f.Svc.UnknownGames(context.Background())
		require.NoError(t, err)
		if len(unknown) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the prune did not remove the records")
		}
		time.Sleep(50 * time.Millisecond)
	}
	assert.Empty(t, f.BrowserErrors())
}

// TestE2E_SetupGames_HeldRecordsAreRemovedAndKeptGamesSayWhy is #688's
// Setup > Games: game "1" holds only another program's files (held
// records) under a folder that exists - removable, with its held records
// said in the table and the preview - and game "old" a file lmm deployed
// that is still there, kept with core's reason. Confirm removes "1"; "old"
// stays listed with its reason.
func TestE2E_SetupGames_HeldRecordsAreRemovedAndKeptGamesSayWhy(t *testing.T) {
	sandboxE2EEnv(t)
	dataDir := t.TempDir()
	svc, err := core.NewService(core.ServiceConfig{
		ConfigDir: t.TempDir(), DataDir: dataDir, CacheDir: t.TempDir(), Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	game := &domain.Game{ID: "wow", Name: "World of Warcraft", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	require.NoError(t, svc.SaveGame(t.Context(), game))
	_, err = svc.CreateProfile(t.Context(), game.ID, "default")
	require.NoError(t, err)
	require.NoError(t, svc.SetDefaultGame(t.Context(), game.ID))

	toc := filepath.Join(game.ModPath, "TradeSkillMaster", "TradeSkillMaster.toc")
	require.NoError(t, os.MkdirAll(filepath.Dir(toc), 0o755))
	require.NoError(t, os.WriteFile(toc, []byte("## Title: TSM"), 0o644))
	kept := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(kept, "a.esp"), []byte("x"), 0o644))
	raw, err := db.New(filepath.Join(dataDir, "lmm.db"))
	require.NoError(t, err)
	_, err = raw.SaveManagedElsewhereMod(t.Context(), &domain.InstalledMod{
		Mod:         domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "1"},
		ProfileName: "EllesmereUI+", Enabled: true, ManagedElsewhere: true, ManagedBy: "WowUp",
	}, game.ModPath, []domain.DeployPath{domain.ModPathFile("TradeSkillMaster/TradeSkillMaster.toc"), domain.ModPathFile("TradeSkillMaster/Core.lua")})
	require.NoError(t, err)
	require.NoError(t, raw.SaveInstalledMod(t.Context(), &domain.InstalledMod{
		Mod: domain.Mod{ID: "12", SourceID: "nexusmods", Name: "Kept Mod", GameID: "old"}, ProfileName: "default", Enabled: true,
	}))
	require.NoError(t, raw.RecordDeployedFile(t.Context(), db.DeployedFileRecord{
		GameID: "old", Profile: "default", Path: domain.ModPathFile("a.esp"), SourceID: "nexusmods", ModID: "12", ModPath: kept,
	}))
	require.NoError(t, raw.Close())

	baseURL := startE2EServer(t, svc)
	ctx, browserErrors := newE2EBrowser(t)
	f := e2eFixture{Ctx: ctx, BaseURL: baseURL, Svc: svc, Game: game, Profile: "default", BrowserErrors: browserErrors}

	const section = `[data-testid="setup-unknown-games"]`
	var heldRow, keptRow, planText, keptAfter string
	f.runInBrowser(t,
		chromedp.Navigate(f.SetupPath("games")),
		chromedp.WaitVisible(section+` [data-action="plan-game-prune"]`, chromedp.ByQuery),
		textContent(section+` [data-game="1"]`, &heldRow),
		textContent(section+` [data-game="old"]`, &keptRow),
		clickWhenSettled(section+` [data-action="plan-game-prune"]`),
		planOpen("game_prune"),
		textContent(`.modal[data-kind="game_prune"] .plan`, &planText),
		clickWhenSettled(`.modal[data-kind="game_prune"] [data-action="confirm"]`),
		pollUntil(`!document.querySelector('`+section+` [data-game="1"]')`),
		textContent(section+` [data-game="old"]`, &keptAfter),
	)
	reason := "1 file lmm deployed is still in " + kept + " (a.esp), and no game in games.yaml records it: add the game back to games.yaml and run `lmm purge`, or delete that file, then prune again"
	assert.Contains(t, heldRow, "Removes them, with 2 held records of another program's files (the files stay)")
	assert.Contains(t, keptRow, "Keeps them: "+reason)
	assert.Contains(t, planText, "2 held records of another program's files (they stay on disk)")
	assert.Contains(t, planText, "lmm's records of old are kept: "+reason)
	assert.Contains(t, keptAfter, reason)
	assert.FileExists(t, toc, "a prune never touches a held file")
	assert.Empty(t, f.BrowserErrors())
}
