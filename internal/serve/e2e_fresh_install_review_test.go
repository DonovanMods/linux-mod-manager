package serve_test

// #689 review C1, C2 and C4 in the browser: a mod that is no longer
// installed still offers its set-aside files back from its search result;
// a mod another program manages offers no reinstall; and the update
// confirmation's "Fresh install" option keeps what the user chose, both
// ways.

import (
	"context"
	"os"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestE2E_FreshInstall_AnUninstalledModsSearchResultRestores(t *testing.T) {
	f, made := newE2EFreshInstallFixture(t)
	ctx := context.Background()
	svc, game := f.Svc, f.Game
	plan, err := svc.PlanReinstall(ctx, game, "default", "fake", "ui", core.ReinstallPlanOptions{Fresh: true})
	require.NoError(t, err)
	_, err = svc.ApplyReinstall(ctx, game, plan, core.ReinstallOptions{}, nil)
	require.NoError(t, err)
	_, err = svc.UninstallMod(ctx, game, "default", "fake", "ui", core.UninstallOptions{})
	require.NoError(t, err)
	require.NoFileExists(t, made)

	const restore = `.slide-over [data-action="restore-set-aside"]`
	const restoreModal = `.modal[data-kind="mod_restore_set_aside"]`
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.omnibar`, chromedp.ByQuery),
		chromedp.SendKeys(`.omnibar`, "fancy", chromedp.ByQuery),
		chromedp.KeyEvent(kb.Enter),
		chromedp.WaitVisible(searchResultRow("fake", "ui"), chromedp.ByQuery),
		chromedp.Click(searchResultRow("fake", "ui")+" .search-result__name", chromedp.ByQuery),
		chromedp.WaitVisible(restore, chromedp.ByQuery),
		clickWhenSettled(restore),
		planOpen("mod_restore_set_aside"),
		clickWhenSettled(restoreModal+` [data-action="confirm"]`),
	)
	waitFor(t, func() bool { b, err := os.ReadFile(made); return err == nil && string(b) == "the mod's own" }, "the file to be put back")
	assert.Empty(t, f.BrowserErrors())
}

func TestE2E_FreshInstall_AManagedElsewhereModOffersNoReinstall(t *testing.T) {
	f, _ := newE2EFreshInstallFixture(t)
	_, err := f.Svc.SetModManagedElsewhere(context.Background(), "fake", "ui", f.Game.ID, "default", "Vortex")
	require.NoError(t, err)

	var inMenu, inPanel int
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`tr[data-mod="fake:ui"] [data-action="row-menu"]`, chromedp.ByQuery),
		chromedp.Click(`tr[data-mod="fake:ui"] [data-action="row-menu"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.row-menu`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll('.row-menu [data-action="reinstall"], .row-menu [data-action="fresh-install"]').length`, &inMenu),
		chromedp.Navigate(f.SlideOverPath("fake", "ui")),
		chromedp.WaitVisible(`.slide-over__actions`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll('.slide-over [data-action="reinstall"], .slide-over [data-action="fresh-install"]').length`, &inPanel),
	)
	assert.Zero(t, inMenu, "core refuses it, so the row menu does not offer it")
	assert.Zero(t, inPanel, "nor the mod panel")
	assert.Empty(t, f.BrowserErrors())
}

func TestE2E_FreshInstall_TheUpdateOptionKeepsTheOtherChoices(t *testing.T) {
	f := newE2EFixtureWithALockedAndAnUnlockedUpdate(t)
	const updates = `.modal[data-kind="updates"]`
	const reinstall = `.modal[data-kind="mod_reinstall"]`
	var titleBefore, titleAfter string
	var skipOnFresh, skipBack bool
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.card--updates`, chromedp.ByQuery),
		chromedp.Click(`.card--updates input[aria-label="Select Great Gloves for update"]`, chromedp.ByQuery),
		chromedp.Click(`.card--updates [data-action="update-selected"]`, chromedp.ByQuery),
		planOpen("updates"),
		textContent(`.modal__title`, &titleBefore),
		clickWhenSettled(updates+` input[name="skip_hooks"]`),
		pollUntil(`document.querySelector('`+updates+` input[name="skip_hooks"]').checked`),
		clickWhenSettled(updates+` [data-testid="updates-fresh"]`),
		planOpen("mod_reinstall"),
		chromedp.Evaluate(`document.querySelector('`+reinstall+` input[name="skip_hooks"]').checked`, &skipOnFresh),
		clickWhenSettled(reinstall+` input[name="fresh"]`),
		planOpen("updates"),
		chromedp.Evaluate(`document.querySelector('`+updates+` input[name="skip_hooks"]').checked`, &skipBack),
		textContent(`.modal__title`, &titleAfter),
	)
	assert.True(t, skipOnFresh, "ticking Fresh install keeps Skip hooks")
	assert.True(t, skipBack, "unticking it keeps it too")
	assert.Equal(t, titleBefore, titleAfter, "back to the confirmation as it was")
	assert.Empty(t, f.BrowserErrors())
}
