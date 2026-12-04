package serve_test

// Issue 685 in a real browser: the adopt modal's per-entry selection. The
// owner's case - TradeSkillMaster and TradeSkillMaster_AppHelper side by
// side, "Select none", then the managed tick on TradeSkillMaster - adopts
// exactly that entry, as managed, and the finished job says what it did.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tsmRow is the JS expression for the adopt modal's TradeSkillMaster row.
const tsmRow = `document.querySelector('.modal li[data-entry="TradeSkillMaster"]')`

func TestE2E_AdoptSelection_ManagedTickAloneAdoptsOnlyThatEntry(t *testing.T) {
	f := newE2EFixtureFromSource(t, newFakeSource("fake"))
	for _, name := range []string{"TradeSkillMaster", "TradeSkillMaster_AppHelper"} {
		dir := filepath.Join(f.Game.ModPath, name)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".toc"), []byte("x"), 0o644))
	}
	before, err := f.Svc.GetInstalledMods(t.Context(), f.Game.ID, "default")
	require.NoError(t, err)

	var summary, outcome string
	var helperSelected, managedLabel string
	var planRequests int
	f.runInBrowser(t,
		chromedp.Navigate(f.SetupPath("adopt")),
		chromedp.WaitVisible(`[data-testid="setup-adopt"]`, chromedp.ByQuery),
		clickWhenSettled(`[data-action="plan-adopt"]`),
		chromedp.WaitVisible(`.modal[data-kind="adopt"] .plan`, chromedp.ByQuery),
		// Every untracked entry starts picked, as the CLI adopts them all.
		pollUntil(`document.querySelectorAll('.modal li[data-selected="true"]').length === 2`),
		clickWhenSettled(`.modal [data-action="adopt-select-none"]`),
		pollUntil(`document.querySelectorAll('.modal li[data-selected="true"]').length === 0`),
		// Nothing picked: Confirm waits for an entry.
		pollUntil(`document.querySelector('.modal [data-action="confirm"]')?.disabled === true`),
		clickWhenSettled(`.modal li[data-entry="TradeSkillMaster"] [data-action="adopt-managed"]`),
		pollUntil(tsmRow+`?.dataset.selected === "true" && `+tsmRow+`.querySelector('[data-action="adopt-managed"]').checked`),
		chromedp.WaitVisible(`.modal input[name="adopt-managed-by"]`, chromedp.ByQuery),
		chromedp.SendKeys(`.modal input[name="adopt-managed-by"]`, "TSM app\t", chromedp.ByQuery),
		pollUntil(`(`+tsmRow+`?.textContent ?? "").includes("managed by TSM app")`),
		textContent(`[data-testid="adopt-summary"]`, &summary),
		chromedp.Evaluate(`document.querySelector('.modal li[data-entry="TradeSkillMaster_AppHelper"]').dataset.selected`, &helperSelected),
		chromedp.Evaluate(tsmRow+`.querySelector('[data-action="adopt-managed"]').getAttribute('aria-label')`, &managedLabel),
		// #685 review: a tick picks in the browser and never re-plans - a
		// re-plan searches the source again for every entry.
		chromedp.Evaluate(`performance.getEntriesByType('resource').filter((e) => e.name.includes('/api/v1/plans/adopt')).length`, &planRequests),
		clickWhenSettled(`.modal [data-action="confirm"]`),
		waitGone(`.modal`),
		chromedp.WaitVisible(`[data-testid="setup-adopt"] .job-progress[data-state="succeeded"]`, chromedp.ByQuery),
		textContent(`[data-testid="setup-adopt"] .job-progress__text`, &outcome),
	)
	assert.Contains(t, summary, "adopting 1")
	assert.Equal(t, "false", helperSelected)
	assert.Equal(t, 1, planRequests, "the ticks sent no new plan request")
	assert.Equal(t, "TradeSkillMaster: managed by another program", managedLabel)
	assert.Contains(t, outcome, "1 adopted", "the finished job says what it did, not a bare Done")

	after, err := f.Svc.GetInstalledMods(t.Context(), f.Game.ID, "default")
	require.NoError(t, err)
	require.Len(t, after, len(before)+1, "%+v", after)
	var managed bool
	for _, m := range after {
		assert.NotEqual(t, "TradeSkillMaster_AppHelper", m.Name, "an entry not picked is left alone")
		if m.Name == "TradeSkillMaster" {
			managed = m.ManagedElsewhere && m.ManagedBy == "TSM app"
		}
	}
	assert.True(t, managed, "%+v", after)
	assert.Empty(t, f.BrowserErrors())
}

// TestE2E_AdoptSelection_TrackedEntriesSayWhoseTheyAre pins the modal's
// "Already tracked" list (#685): an entry lmm tracks is not offered, and
// the list names the mod it belongs to, so an entry the user looks for in
// vain says why.
func TestE2E_AdoptSelection_TrackedEntriesSayWhoseTheyAre(t *testing.T) {
	f := newE2EFixtureFromSource(t, newFakeSource("fake"))
	seedDeployableMods(t, f.Svc, f.Game)
	handPlacedDir := filepath.Join(f.Game.ModPath, "Beta Mod")
	require.NoError(t, os.MkdirAll(handPlacedDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(handPlacedDir, "x.toc"), []byte("x"), 0o644))

	var tracked string
	f.runInBrowser(t,
		chromedp.Navigate(f.SetupPath("adopt")),
		chromedp.WaitVisible(`[data-testid="setup-adopt"]`, chromedp.ByQuery),
		clickWhenSettled(`[data-action="plan-adopt"]`),
		chromedp.WaitVisible(`.modal[data-kind="adopt"] .plan`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('[data-testid="adopt-tracked"]').open = true`, nil),
		textContent(`[data-testid="adopt-tracked"]`, &tracked),
	)
	assert.Contains(t, tracked, "Beta Mod - Beta Mod", "the folder named after Beta Mod is that mod's")
	assert.Empty(t, f.BrowserErrors())
}
