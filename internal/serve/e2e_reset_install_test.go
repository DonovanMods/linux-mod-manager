package serve_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestE2E_ResetInstall_SetsAsideAndTheModPageRestores is #689 in the
// browser: the mod panel's "Reset installation…" opens a plan listing the file
// the mod made, Confirm moves it to the set-aside store, and the full mod
// page's "Restore set-aside files…" puts it back.
func TestE2E_ResetInstall_SetsAsideAndTheModPageRestores(t *testing.T) {
	f, made := newE2EResetInstallFixture(t)
	svc, game := f.Svc, f.Game

	const reset = `.slide-over__actions [data-action="reset-install"]`
	const modal = `.modal[data-kind="mod_reinstall"]`
	var listed int
	var itemLabel, titleText, listText, confirmLabel, sourceText, noteText string
	f.runInBrowser(t,
		chromedp.Navigate(f.SlideOverPath("fake", "ui")),
		chromedp.WaitVisible(reset, chromedp.ByQuery),
		textContent(reset, &itemLabel),
		clickWhenSettled(reset),
		planOpen("mod_reinstall"),
		textContent(modal+` .modal__title`, &titleText),
		chromedp.Evaluate(`document.querySelectorAll('`+modal+` [data-testid="reinstall-set-aside"] li').length`, &listed),
		textContent(modal+` [data-testid="reinstall-set-aside"]`, &listText),
		textContent(modal+` [data-action="confirm"]`, &confirmLabel),
		textContent(modal+` [data-testid="reinstall-source"]`, &sourceText),
		textContent(modal+` [data-testid="reinstall-note"]`, &noteText),
	)
	// #689 ruling: where the files come from, before Confirm - here the
	// cache, as the fake source cannot serve the mod again, which the plan
	// says plainly.
	assert.Contains(t, sourceText, "Files from: lmm's cache")
	assert.Contains(t, noteText, "lmm couldn't confirm its copy of Fancy UI's files is unmodified")
	assert.Equal(t, 1, listed, "the plan lists the file it sets aside")
	assert.Contains(t, listText, "FancyUI/settings.ini")
	// #694: the action says "reset", never "fresh install".
	assert.Equal(t, "Reset installation…", strings.TrimSpace(itemLabel))
	assert.Equal(t, "Reset installation of Fancy UI", strings.TrimSpace(titleText))
	assert.Equal(t, "Reset", strings.TrimSpace(confirmLabel))
	assert.FileExists(t, made, "nothing moves before Confirm")

	f.runInBrowser(t, clickWhenSettled(modal+` [data-action="confirm"]`))
	waitFor(t, func() bool { _, err := os.Stat(made); return os.IsNotExist(err) }, "the file to be set aside")
	assert.True(t, svc.HasSetAside(game.ID, "fake", "ui"))

	const restore = `[data-action="restore-set-aside"]`
	const restoreModal = `.modal[data-kind="mod_restore_set_aside"]`
	var restoreListed int
	f.runInBrowser(t,
		chromedp.Navigate(f.ModPagePath("fake", "ui")),
		chromedp.WaitVisible(restore, chromedp.ByQuery),
		clickWhenSettled(restore),
		planOpen("mod_restore_set_aside"),
		chromedp.Evaluate(`document.querySelectorAll('`+restoreModal+` [data-testid="restore-set-aside-paths"] li').length`, &restoreListed),
		clickWhenSettled(restoreModal+` [data-action="confirm"]`),
	)
	assert.Equal(t, 1, restoreListed)
	waitFor(t, func() bool { b, err := os.ReadFile(made); return err == nil && string(b) == "the mod's own" }, "the file to be put back")
	assert.Empty(t, f.BrowserErrors())
}

// #689 final review: a reset installation that plans a download says, before
// Confirm, that edits made through lmm's links are kept as copies; and
// when the source then refuses the download and the install goes on from
// the cache, the succeeded job's activity log reads the fallback, never a
// "Download failed" line.
func TestE2E_ResetInstall_ADownloadFallbackReadsAsTheFallback(t *testing.T) {
	f, _ := newE2EResetInstallFixtureServing(t, []domain.DownloadableFile{
		{ID: "1", Name: "Main", FileName: "fancy-ui-1.0.zip", Version: "1.0", IsPrimary: true, Category: "MAIN"},
	})
	svc, game := f.Svc, f.Game

	const reset = `.slide-over__actions [data-action="reset-install"]`
	const modal = `.modal[data-kind="mod_reinstall"]`
	var sourceText, noteText, events string
	f.runInBrowser(t,
		chromedp.Navigate(f.SlideOverPath("fake", "ui")),
		chromedp.WaitVisible(reset, chromedp.ByQuery),
		clickWhenSettled(reset),
		planOpen("mod_reinstall"),
		textContent(modal+` [data-testid="reinstall-source"]`, &sourceText),
		textContent(modal+` [data-testid="reinstall-note"]`, &noteText),
	)
	assert.Contains(t, sourceText, "Files from: a new download")
	assert.Contains(t, noteText, "Files you edited through lmm's links are kept as copies in the set-aside.")

	f.runInBrowser(t, clickWhenSettled(modal+` [data-action="confirm"]`))
	waitFor(t, func() bool { return svc.HasSetAside(game.ID, "fake", "ui") }, "the reset installation to set the files aside")
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.mission-control[data-hydrated="true"]`, chromedp.ByQuery),
		clickWhenSettled(`.activity-bell__trigger`),
		chromedp.WaitVisible(`.tray__row[data-state="succeeded"]`, chromedp.ByQuery),
		clickWhenSettled(`.tray__row[data-state="succeeded"] .tray__summary`),
		pollUntil(`document.querySelectorAll(".tray__events .tray__event:not(.tray__event--empty)").length > 1`),
		textContent(`.tray__events`, &events),
	)
	assert.Contains(t, events, "Installing from lmm's cache")
	assert.Contains(t, events, "lmm couldn't confirm its copy of Fancy UI's files is unmodified")
	assert.NotContains(t, strings.ToLower(events), "download failed", "the job succeeded through the fallback")
	assert.Empty(t, f.BrowserErrors())
}

// newE2EResetInstallFixture is a profile whose one mod, "Fancy UI",
// deploys FancyUI/ui.esp and has since made FancyUI/settings.ini - the
// path it returns.
func newE2EResetInstallFixture(t *testing.T) (e2eFixture, string) {
	t.Helper()
	return newE2EResetInstallFixtureServing(t, nil)
}

// newE2EResetInstallFixtureServing is newE2EResetInstallFixture with the
// source listing files for the mod - so a reset installation plans a download -
// whose download it then refuses (fakeSource.GetDownloadURL).
func newE2EResetInstallFixtureServing(t *testing.T, files []domain.DownloadableFile) (e2eFixture, string) {
	t.Helper()
	ctx := context.Background()
	src := newFakeSource("fake")
	svc, game := newFixtureServiceWithSource(t, src)
	mod := domain.Mod{ID: "ui", SourceID: "fake", Name: "Fancy UI", Version: "1.0", GameID: game.ID}
	src.addMod(fakeSourceMod{Mod: mod, Files: files})
	seedInstalledMod(t, svc, game, mod, true, map[string][]byte{"FancyUI/ui.esp": []byte("esp")})
	require.NoError(t, svc.NewProfileManager().AddMod(ctx, game.ID, "default", domain.ModReference{SourceID: "fake", ModID: "ui", Version: "1.0"}))
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	made := filepath.Join(game.ModPath, "FancyUI", "settings.ini")
	require.NoError(t, os.WriteFile(made, []byte("the mod's own"), 0o644))

	baseURL := startE2EServer(t, svc)
	bctx, browserErrors := newE2EBrowser(t)
	return e2eFixture{Ctx: bctx, BaseURL: baseURL, Svc: svc, Game: game, Profile: "default", BrowserErrors: browserErrors}, made
}

// waitFor polls cond for up to ten seconds.
func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
