package serve_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestE2E_HealthCard_RestoresFilesReplacedOutsideLmm is #683 in the
// browser: another program replaced four of a mod's deployed files, and
// the Health card says so in ONE row for the mod - not one per file - with
// "Restore lmm's files…". That opens a plan listing every file it will
// overwrite, Confirm reads "Overwrite", and only then are the mod's own
// files put back.
func TestE2E_HealthCard_RestoresFilesReplacedOutsideLmm(t *testing.T) {
	f, files := newE2EReplacedFilesFixture(t)
	game := f.Game

	const rows = `.card--health .card__row[data-status="deployed_modified"]`
	const restore = rows + ` [data-action="restore-replaced"]`
	const modal = `.modal[data-kind="mod_restore"]`
	var rowCount, listed int
	var rowText, confirmLabel string
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(restore, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll('`+rows+`').length`, &rowCount),
		textContent(rows, &rowText),
		clickWhenSettled(restore),
		planOpen("mod_restore"),
		chromedp.Evaluate(`document.querySelectorAll('`+modal+` [data-testid="restore-paths"] li').length`, &listed),
		textContent(modal+` [data-action="confirm"]`, &confirmLabel),
	)
	assert.Equal(t, 1, rowCount, "one row for the mod, not one per file")
	assert.Contains(t, rowText, "Trade Addon: 4 of its files were replaced outside lmm")
	assert.Equal(t, 4, listed, "the plan lists every file it overwrites")
	assert.Contains(t, confirmLabel, "Overwrite")
	for rel := range files {
		got, err := os.ReadFile(filepath.Join(game.ModPath, filepath.FromSlash(rel)))
		require.NoError(t, err)
		assert.Equal(t, "the updater's", string(got), "nothing is overwritten before Confirm")
	}

	f.runInBrowser(t,
		clickWhenSettled(modal+` [data-action="confirm"]`),
		pollUntil(`!document.querySelector('`+restore+`')`),
	)
	deadline := time.Now().Add(10 * time.Second)
	for rel, want := range files {
		p := filepath.Join(game.ModPath, filepath.FromSlash(rel))
		for {
			got, err := os.ReadFile(p)
			if err == nil && string(got) == string(want) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s was not restored: %q, %v", rel, got, err)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	assert.Empty(t, f.BrowserErrors())
}

// newE2EReplacedFilesFixture is a profile whose one mod, "Trade Addon",
// had four deployed files replaced by another program (an addon's own
// updater): each link lmm deployed is now a regular file of other content.
// It returns the mod's files with their own content.
func newE2EReplacedFilesFixture(t *testing.T) (e2eFixture, map[string][]byte) {
	t.Helper()
	ctx := context.Background()
	src := newFakeSource("fake")
	svc, game := newFixtureServiceWithSource(t, src)

	files := map[string][]byte{
		"Addon/a.lua": []byte("a"),
		"Addon/b.lua": []byte("b"),
		"Addon/c.lua": []byte("c"),
		"Addon/d.lua": []byte("d"),
	}
	mod := domain.Mod{ID: "tsm", SourceID: "fake", Name: "Trade Addon", Version: "1.0", GameID: game.ID}
	src.addMod(fakeSourceMod{Mod: mod})
	seedInstalledMod(t, svc, game, mod, true, files)
	require.NoError(t, svc.NewProfileManager().AddMod(ctx, game.ID, "default", domain.ModReference{SourceID: "fake", ModID: "tsm", Version: "1.0"}))
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	for rel := range files {
		p := filepath.Join(game.ModPath, filepath.FromSlash(rel))
		require.NoError(t, os.Remove(p))
		require.NoError(t, os.WriteFile(p, []byte("the updater's"), 0o644))
	}

	baseURL := startE2EServer(t, svc)
	bctx, browserErrors := newE2EBrowser(t)
	return e2eFixture{Ctx: bctx, BaseURL: baseURL, Svc: svc, Game: game, Profile: "default", BrowserErrors: browserErrors}, files
}

// TestE2E_UninstallPlan_CountsTheReplacedFilesItKeeps: the uninstall
// preview of a mod whose four files another program replaced counts them
// in one line with core's reason, their paths behind a closed disclosure -
// not a list of every path - and counts only what it removes as removed.
func TestE2E_UninstallPlan_CountsTheReplacedFilesItKeeps(t *testing.T) {
	f, _ := newE2EReplacedFilesFixture(t)
	const modal = `.modal[data-kind="uninstall"]`
	var lines, open int
	var text string
	var visiblePaths bool
	f.runInBrowser(t,
		chromedp.Navigate(f.SlideOverPath("fake", "tsm")),
		chromedp.WaitVisible(`.slide-over__actions .button--danger`, chromedp.ByQuery),
		clickWhenSettled(`.slide-over__actions .button--danger`),
		chromedp.WaitVisible(modal+` [data-testid="uninstall-kept"]`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll('`+modal+` [data-testid="uninstall-kept"] li').length`, &lines),
		textContent(modal+` [data-testid="uninstall-kept"]`, &text),
		chromedp.Evaluate(`document.querySelectorAll('`+modal+` details[open]').length`, &open),
		chromedp.Evaluate(`(() => { const l = document.querySelector('`+modal+` [data-testid="uninstall-kept-paths"]'); return !!l && l.checkVisibility(); })()`, &visiblePaths),
	)
	assert.Equal(t, 1, lines, "one line for the four files")
	assert.Contains(t, text, "4 files")
	assert.Contains(t, text, "replaced outside lmm")
	assert.Zero(t, open, "the paths are behind a closed disclosure")
	assert.False(t, visiblePaths)
	assert.Empty(t, f.BrowserErrors())
}
