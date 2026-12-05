package serve_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestE2E_HealthCard_ListedNotInstalledOffersBothDirections is #687 in the
// browser: a profile entry with no install and nothing it waits for is a
// Health row named by its source and id, offering Install… (the apply
// plan) and Remove from profile… (the sync plan) - never Repair. Install's
// plan is only looked at; Remove's Confirm takes the entry out.
func TestE2E_HealthCard_ListedNotInstalledOffersBothDirections(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("fake")
	svc, game := newFixtureServiceWithSource(t, src)
	pm := svc.NewProfileManager()
	require.NoError(t, pm.AddMod(ctx, game.ID, "default", domain.ModReference{SourceID: "curseforge", ModID: "26886"}))
	baseURL := startE2EServer(t, svc)
	bctx, browserErrors := newE2EBrowser(t)
	f := e2eFixture{Ctx: bctx, BaseURL: baseURL, Svc: svc, Game: game, Profile: "default", BrowserErrors: browserErrors}

	const row = `.card--health .card__row[data-status="listed_not_installed"]`
	var rowText string
	var repairs int
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(row+` [data-action="remove-listed"]`, chromedp.ByQuery),
		textContent(row, &rowText),
		chromedp.Evaluate(`document.querySelectorAll('`+row+` [data-action="repair"]').length`, &repairs),
		clickWhenSettled(row+` [data-action="install-listed"]`),
		planOpen("profile_apply"),
		clickWhenSettled(`.modal[data-kind="profile_apply"] [data-action="cancel"]`),
		pollUntil(`!document.querySelector('.modal[data-kind="profile_apply"]')`),
		clickWhenSettled(row+` [data-action="remove-listed"]`),
		planOpen("profile_sync"),
		clickWhenSettled(`.modal[data-kind="profile_sync"] [data-action="confirm"]`),
	)
	assert.Contains(t, rowText, "curseforge:26886")
	assert.Contains(t, rowText, "listed in the profile but not installed")
	assert.Contains(t, rowText, "Install…")
	assert.Contains(t, rowText, "Remove from profile…")
	assert.Zero(t, repairs, "which way to go is the user's call, not Repair's")

	deadline := time.Now().Add(10 * time.Second)
	for {
		p, err := pm.Get(ctx, game.ID, "default")
		require.NoError(t, err)
		if !slices.ContainsFunc(p.Mods, func(r domain.ModReference) bool { return r.ModID == "26886" }) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Remove from profile did not take the entry out")
		}
		time.Sleep(50 * time.Millisecond)
	}
	assert.Empty(t, f.BrowserErrors())
}
