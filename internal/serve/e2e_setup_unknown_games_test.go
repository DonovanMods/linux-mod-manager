package serve_test

import (
	"context"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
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
