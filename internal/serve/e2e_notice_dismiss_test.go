package serve_test

// #679: the Updates card's informational notices carry a Dismiss. A card up
// for a notice alone offers nothing to select, skip or update; dismissing
// the notice takes the card away, and a reload does not bring it back -
// the server forgot it, not just the page.

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noticeCardView is what the Updates card shows beside a lone notice.
type noticeCardView struct {
	Title          string `json:"title"`
	DismissLabel   string `json:"dismissLabel"`
	DismissClass   string `json:"dismissClass"`
	SelectAll      bool   `json:"selectAll"`
	SkipAll        bool   `json:"skipAll"`
	UpdateAll      bool   `json:"updateAll"`
	UpdateSelected bool   `json:"updateSelected"`
	CheckAgain     bool   `json:"checkAgain"`
}

const noticeCardJS = `(() => {
	const card = document.querySelector(".card--updates");
	const dismiss = card.querySelector('[data-action="dismiss-notice"]');
	return {
		title: card.querySelector(".card__title").textContent,
		dismissLabel: dismiss.getAttribute("aria-label"),
		dismissClass: dismiss.className,
		selectAll: Boolean(card.querySelector('[data-testid="select-all"]')),
		skipAll: Boolean(card.querySelector('[data-action="skip-all"]')),
		updateAll: Boolean(card.querySelector('[data-action="update-all"]')),
		updateSelected: Boolean(card.querySelector('[data-action="update-selected"]')),
		checkAgain: Boolean(card.querySelector('[data-action="check-updates"]')),
	};
})()`

func TestE2E_UpdatesCard_DismissesAnInformationalNotice(t *testing.T) {
	f := newE2EFixtureWithManualOnlyMod(t)
	// Manual Up's update is skipped, so the notice is all the card is for -
	// the owner's report: "Updates (0)" holding only the note. The skipped
	// line under the cards also says when a reload's report has landed.
	_, err := f.Svc.SkipModUpdate(t.Context(), f.Game, "fake", "manualup", f.Profile, "2.0")
	require.NoError(t, err)
	yes := true
	f.Src.mods["manualup"].mod.Distributable = &yes
	delete(f.Src.urlErrs, "manualup")

	const notice = `.card--updates [data-testid="updates-downloads-available"][data-mod="fake:manualup"]`
	const dismiss = notice + ` [data-action="dismiss-notice"]`
	var view noticeCardView
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(dismiss, chromedp.ByQuery),
		chromedp.Evaluate(noticeCardJS, &view),
	)
	assert.Equal(t, "⬆ Updates", strings.TrimSpace(view.Title), "no update, so no count: never \"Updates (0)\"")
	assert.Equal(t, "Dismiss the notice about Manual Up", view.DismissLabel)
	assert.Equal(t, "button button--small", view.DismissClass, "built from the control system")
	assert.False(t, view.SelectAll, "nothing to select")
	assert.False(t, view.SkipAll, "nothing to skip")
	assert.False(t, view.UpdateAll, "no \"Update all (0)\"")
	assert.False(t, view.UpdateSelected, "nothing to update")
	assert.True(t, view.CheckAgain, "the explicit check stays")

	// The button and the whole card go, so focus moves to the library
	// toolbar's first control rather than dropping to <body>, and the live
	// region outside the card says what happened.
	var focusedInToolbar bool
	var announced string
	var cardAfterReload bool
	f.runInBrowser(t,
		clickWhenSettled(dismiss),
		waitGone(`.card--updates`),
		chromedp.Evaluate(`Boolean(document.activeElement?.closest(".library__toolbar"))`, &focusedInToolbar),
		textContent(`[data-testid="notice-announcer"]`, &announced),
		chromedp.Reload(),
		chromedp.WaitVisible(`[data-testid="skipped-updates"]`, chromedp.ByQuery),
		chromedp.Evaluate(`Boolean(document.querySelector(".card--updates"))`, &cardAfterReload),
	)
	assert.True(t, focusedInToolbar, "focus lands on the library toolbar, never on <body>")
	assert.Equal(t, "Dismissed the notice about Manual Up.", strings.TrimSpace(announced))
	assert.False(t, cardAfterReload, "the server forgot the notice, so a reload does not bring it back")
	assert.False(t, manualUpRow(t, f).ManualOnly, "dismissing changes nothing recorded")
	assertNoUncaughtErrors(t, f.BrowserErrors())
}
