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
// Health row named by its source and id, offering Install… (the install
// plan for that mod) and Remove from profile… (the one-entry removal) -
// never Repair, and never the whole-profile apply or sync. Install's plan
// is only looked at; Remove's Confirm takes out that entry and no other,
// a pending one included.
func TestE2E_HealthCard_ListedNotInstalledOffersBothDirections(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("fake")
	src.addMod(fakeSourceMod{
		Mod:   domain.Mod{ID: "m1", SourceID: "fake", Name: "Listed Mod", Version: "1.0"},
		Files: []domain.DownloadableFile{{ID: "f1", FileName: "listed.zip", Version: "1.0", IsPrimary: true}},
	})
	svc, game := newFixtureServiceWithSource(t, src)
	pm := svc.NewProfileManager()
	for _, ref := range []domain.ModReference{
		{SourceID: "fake", ModID: "m1"},
		{SourceID: "curseforge", ModID: "77", PendingInstall: true},
		{SourceID: "curseforge", ModID: "26886"},
	} {
		require.NoError(t, pm.AddMod(ctx, game.ID, "default", ref))
	}
	baseURL := startE2EServer(t, svc)
	bctx, browserErrors := newE2EBrowser(t)
	f := e2eFixture{Ctx: bctx, BaseURL: baseURL, Svc: svc, Game: game, Profile: "default", BrowserErrors: browserErrors}

	const rows = `.card--health .card__row[data-status="listed_not_installed"]`
	const listed = rows + `[data-mod="fake:m1"]`
	const stray = rows + `[data-mod="curseforge:26886"]`
	var rowText string
	var rowCount, repairs int
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(stray+` [data-action="remove-listed"]`, chromedp.ByQuery),
		textContent(stray, &rowText),
		chromedp.Evaluate(`document.querySelectorAll('`+rows+`').length`, &rowCount),
		chromedp.Evaluate(`document.querySelectorAll('`+rows+` [data-action="repair"]').length`, &repairs),
		clickWhenSettled(listed+` [data-action="install-listed"]`),
		planOpen("install"),
		clickWhenSettled(`.modal[data-kind="install"] [data-action="cancel"]`),
		pollUntil(`!document.querySelector('.modal[data-kind="install"]')`),
		clickWhenSettled(stray+` [data-action="remove-listed"]`),
		planOpen("profile_remove_entry"),
		clickWhenSettled(`.modal[data-kind="profile_remove_entry"] [data-action="confirm"]`),
	)
	assert.Equal(t, 2, rowCount, "the pending entry waits for an apply")
	assert.Contains(t, rowText, "curseforge:26886")
	assert.Contains(t, rowText, "listed in the profile but not installed")
	assert.Contains(t, rowText, "Install…")
	assert.Contains(t, rowText, "Remove from profile…")
	assert.Zero(t, repairs, "which way to go is the user's call, not Repair's")

	deadline := time.Now().Add(10 * time.Second)
	var p *domain.Profile
	for {
		var err error
		p, err = pm.Get(ctx, game.ID, "default")
		require.NoError(t, err)
		if !slices.ContainsFunc(p.Mods, func(r domain.ModReference) bool { return r.ModID == "26886" }) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Remove from profile did not take the entry out")
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.Len(t, p.Mods, 2, "every other entry stays")
	assert.Equal(t, "m1", p.Mods[0].ModID)
	assert.Equal(t, "77", p.Mods[1].ModID)
	assert.True(t, p.Mods[1].PendingInstall, "the pending entry keeps its mark")
	_, err := svc.GetInstalledMod(ctx, "fake", "m1", game.ID, "default")
	assert.Error(t, err, "Install's plan was only looked at")
	assert.Empty(t, f.BrowserErrors())
}
