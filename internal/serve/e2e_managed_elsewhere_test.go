package serve_test

// Issue 684 in a real browser: the library row menu's "Managed by another
// program…", its modal, the row's mark and the toolbar count, the undo, and
// the adopt modal's per-entry choice.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// betaRow is the JS expression for Beta Mod's library row.
const betaRow = `Array.from(document.querySelectorAll(".mod-row")).find((r) => r.textContent.includes("Beta Mod"))`

func TestE2E_ManagedElsewhere_RowMenuMarksTheRowAndUndoes(t *testing.T) {
	f := newE2EFixtureWithDeployableMods(t)
	_, err := f.Svc.DeployProfile(t.Context(), f.Game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)

	openBetaMenu := chromedp.Tasks{
		chromedp.Evaluate(betaRow+`.querySelector('[data-action="row-menu"]').click();`, nil),
		chromedp.WaitVisible(`.row-menu`, chromedp.ByQuery),
	}

	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.library__table`, chromedp.ByQuery),
		openBetaMenu,
		clickWhenSettled(`.row-menu [data-action="managed-elsewhere"]`),
		chromedp.WaitVisible(`.modal[data-kind="managed-elsewhere"] input[name="managed-by"]`, chromedp.ByQuery),
		// The modal focuses its panel once mounted; typing before that
		// would lose the keys after the first to the panel.
		pollUntil(`document.activeElement?.matches('.modal[data-kind="managed-elsewhere"]') === true`),
		chromedp.SendKeys(`.modal[data-kind="managed-elsewhere"] input[name="managed-by"]`, "Mod Updater", chromedp.ByQuery),
		clickWhenSettled(`.modal [data-action="confirm-managed-elsewhere"]`),
		waitGone(`.modal`),
		pollUntil(betaRow+`.querySelector('[data-testid="row-managed"]') !== null`),
	)

	var label, count string
	var checkboxDisabled bool
	f.runInBrowser(t,
		chromedp.Evaluate(betaRow+`.querySelector('[data-testid="row-managed"]').getAttribute("aria-label")`, &label),
		textContent(`[data-testid="library-managed"]`, &count),
		chromedp.Evaluate(betaRow+`.querySelector('td.col--enabled input').disabled`, &checkboxDisabled),
	)
	assert.Equal(t, "Managed by Mod Updater", label)
	assert.Contains(t, count, "1 managed by another program")
	assert.True(t, checkboxDisabled, "lmm cannot enable or disable a mod another program manages")

	row, err := f.Svc.GetInstalledMod(t.Context(), "fake", "b", f.Game.ID, "default")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
	assert.Equal(t, "Mod Updater", row.ManagedBy)

	// The menu now offers the undo, not the hand-over.
	var offersHandOver bool
	f.runInBrowser(t,
		openBetaMenu,
		chromedp.Evaluate(`document.querySelector('.row-menu [data-action="managed-elsewhere"]') !== null`, &offersHandOver),
		clickWhenSettled(`.row-menu [data-action="manage-with-lmm"]`),
		pollUntil(betaRow+`.querySelector('[data-testid="row-managed"]') === null`),
	)
	assert.False(t, offersHandOver)
	row, err = f.Svc.GetInstalledMod(t.Context(), "fake", "b", f.Game.ID, "default")
	require.NoError(t, err)
	assert.False(t, row.ManagedElsewhere, "Manage with lmm again must clear the state")
	assert.FileExists(t, filepath.Join(f.Game.ModPath, "beta.pak"), "nothing on disk changes")

	assert.Empty(t, f.BrowserErrors())
}

func TestE2E_ManagedElsewhere_AdoptTicksAnEntryAsManaged(t *testing.T) {
	f := newE2EFixtureFromSource(t, newFakeSource("fake"))
	handPlaced := filepath.Join(f.Game.ModPath, "AppMod")
	require.NoError(t, os.MkdirAll(handPlaced, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(handPlaced, "data.txt"), []byte("x"), 0o644))

	var row string
	f.runInBrowser(t,
		chromedp.Navigate(f.SetupPath("adopt")),
		chromedp.WaitVisible(`[data-testid="setup-adopt"]`, chromedp.ByQuery),
		clickWhenSettled(`[data-action="plan-adopt"]`),
		chromedp.WaitVisible(`.modal[data-kind="adopt"] .plan`, chromedp.ByQuery),
		clickWhenSettled(`.modal [data-action="adopt-managed"]`),
		chromedp.WaitVisible(`.modal input[name="adopt-managed-by"]`, chromedp.ByQuery),
		pollUntil(`document.querySelector('.modal [data-action="adopt-managed"]')?.checked === true`),
		chromedp.SendKeys(`.modal input[name="adopt-managed-by"]`, "Mod Updater\t", chromedp.ByQuery),
		pollUntil(`(document.querySelector('.modal .plan__mods li')?.textContent ?? "").includes("managed by Mod Updater")`),
		chromedp.Text(`.modal .plan__mods li`, &row, chromedp.ByQuery),
		clickWhenSettled(`.modal [data-action="confirm"]`),
		waitGone(`.modal`),
		chromedp.WaitVisible(`[data-testid="setup-adopt"] .job-progress[data-state="succeeded"]`, chromedp.ByQuery),
	)
	assert.Contains(t, row, "AppMod")

	installed, err := f.Svc.GetInstalledMods(t.Context(), f.Game.ID, "default")
	require.NoError(t, err)
	var managed bool
	for _, im := range installed {
		if im.Name == "AppMod" {
			managed = im.ManagedElsewhere && im.ManagedBy == "Mod Updater"
		}
	}
	assert.True(t, managed, "%+v", installed)
	assert.Empty(t, f.BrowserErrors())
}

func TestE2E_ManagedElsewhere_SlideOverNamesTheProgramAndUndoes(t *testing.T) {
	// The source knows Beta Mod, so the slide-over's detail read answers.
	f := newE2EFixtureFromSource(t, newFakeSource("fake").addMod(fakeSourceMod{
		Mod: domain.Mod{ID: "b", SourceID: "fake", Name: "Beta Mod", Version: "1.0", GameID: "testgame"},
	}))
	seedDeployableMods(t, f.Svc, f.Game)
	_, err := f.Svc.SetModManagedElsewhere(t.Context(), "fake", "b", f.Game.ID, "default", "Mod Updater")
	require.NoError(t, err)

	var block, actions string
	f.runInBrowser(t,
		chromedp.Navigate(f.SlideOverPath("fake", "b")),
		chromedp.WaitVisible(`[data-testid="managed-by-program"]`, chromedp.ByQuery),
		textContent(`[data-testid="managed-by-program"]`, &block),
		textContent(`.slide-over__actions`, &actions),
	)
	assert.Contains(t, block, "Managed by Mod Updater")
	assert.NotContains(t, actions, "Disable", "lmm cannot disable a mod another program manages")
	assert.Contains(t, actions, "Stop tracking", "uninstall says what it really does")

	f.runInBrowser(t,
		clickWhenSettled(`[data-testid="managed-by-program"] [data-action="manage-with-lmm"]`),
		waitGone(`[data-testid="managed-by-program"]`),
	)
	row, err := f.Svc.GetInstalledMod(t.Context(), "fake", "b", f.Game.ID, "default")
	require.NoError(t, err)
	assert.False(t, row.ManagedElsewhere)
	assert.Empty(t, f.BrowserErrors())
}

// #683 x #684: "Manage with lmm again" on a mod whose files the other
// program replaced says so and OFFERS #683's restore - a toast action that
// opens the restore plan. Nothing is restored unless the user confirms
// that plan; here they cancel it, so the other program's files stay.
func TestE2E_ManagedElsewhere_ManageWithLmmAgainOffersTheRestore(t *testing.T) {
	f, files := newE2EReplacedFilesFixture(t)
	_, err := f.Svc.SetModManagedElsewhere(t.Context(), "fake", "tsm", f.Game.ID, "default", "TSM app")
	require.NoError(t, err)

	const addonRow = `Array.from(document.querySelectorAll(".mod-row")).find((r) => r.textContent.includes("Trade Addon"))`
	const offer = `.toast [data-action="toast-action"]`
	const modal = `.modal[data-kind="mod_restore"]`
	var offerLabel, toastText string
	var listed int
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.library__table`, chromedp.ByQuery),
		chromedp.Evaluate(addonRow+`.querySelector('[data-action="row-menu"]').click();`, nil),
		chromedp.WaitVisible(`.row-menu`, chromedp.ByQuery),
		clickWhenSettled(`.row-menu [data-action="manage-with-lmm"]`),
		chromedp.WaitVisible(offer, chromedp.ByQuery),
		textContent(offer, &offerLabel),
		textContent(`.toast`, &toastText),
		clickWhenSettled(offer),
		planOpen("mod_restore"),
		chromedp.Evaluate(`document.querySelectorAll('`+modal+` [data-testid="restore-paths"] li').length`, &listed),
		clickWhenSettled(modal+` [data-action="cancel"]`),
		waitGone(modal),
	)
	assert.Contains(t, offerLabel, "Restore lmm's files")
	assert.Contains(t, toastText, "4 of its files were replaced outside lmm")
	assert.Equal(t, 4, listed, "the offered restore lists every file it would overwrite")
	for rel := range files {
		got, err := os.ReadFile(filepath.Join(f.Game.ModPath, filepath.FromSlash(rel)))
		require.NoError(t, err)
		assert.Equal(t, "the updater's", string(got), "the restore is offered, never run by itself")
	}
	row, err := f.Svc.GetInstalledMod(t.Context(), "fake", "tsm", f.Game.ID, "default")
	require.NoError(t, err)
	assert.False(t, row.ManagedElsewhere)
	assert.Empty(t, f.BrowserErrors())
}

// The slide-over's "Manage with lmm again" makes the same offer.
func TestE2E_ManagedElsewhere_SlideOverUndoOffersTheRestore(t *testing.T) {
	f, _ := newE2EReplacedFilesFixture(t)
	_, err := f.Svc.SetModManagedElsewhere(t.Context(), "fake", "tsm", f.Game.ID, "default", "TSM app")
	require.NoError(t, err)

	const offer = `.toast [data-action="toast-action"]`
	f.runInBrowser(t,
		chromedp.Navigate(f.SlideOverPath("fake", "tsm")),
		chromedp.WaitVisible(`[data-testid="managed-by-program"]`, chromedp.ByQuery),
		clickWhenSettled(`[data-testid="managed-by-program"] [data-action="manage-with-lmm"]`),
		chromedp.WaitVisible(offer, chromedp.ByQuery),
		clickWhenSettled(offer),
		planOpen("mod_restore"),
	)
	assert.Empty(t, f.BrowserErrors())
}
