package serve_test

// #680: an archive whose name several of the source's files share - the
// owner's TradeSkillMaster.zip, which names every release - is identified by
// its content in "Install from file…" and "Update from file…". Driven in a
// real browser, because the claims are about what the plan says: the
// identified release by version and no version prompt, or, when the content
// cannot tell, a prompt and a plan that say so honestly - never "this is not
// the file lmm tried to download (TradeSkillMaster.zip)" for an archive of
// exactly that name.

import (
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
)

const (
	e2eTSMName = "TradeSkillMaster.zip"
	e2eTSMFile = "Mods/tradeskillmaster.pak"
)

// tsmUpload writes the archive the user downloaded - TradeSkillMaster.zip -
// and returns its path, exact size and MD5.
func tsmUpload(t *testing.T) (string, int64, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), e2eTSMName)
	data := e2eZipWith(e2eTSMFile, "tsm bytes")
	require.NoError(t, os.WriteFile(path, data, 0o644))
	sum := md5.Sum(data)
	return path, int64(len(data)), hex.EncodeToString(sum[:])
}

// tsmReleases is three releases all named TradeSkillMaster.zip, whose sizes
// are none of the archive's; a test makes one of them its content.
func tsmReleases(size int64) []domain.DownloadableFile {
	return []domain.DownloadableFile{
		{ID: "tsm9", Name: "v4.15.9", FileName: e2eTSMName, Version: "4.15.9", Category: "MAIN", IsPrimary: true, Size: size + 1},
		{ID: "tsm8", Name: "v4.15.8", FileName: e2eTSMName, Version: "4.15.8", Category: "MAIN", Size: size + 2},
		{ID: "tsm6", Name: "v4.15.6", FileName: e2eTSMName, Version: "4.15.6", Category: "MAIN", Size: size + 3},
	}
}

// newE2EFixtureWithSameNameReleases is the searchable fixture plus
// TradeSkillMaster, listing files, on a source that refuses every download.
func newE2EFixtureWithSameNameReleases(t *testing.T, files []domain.DownloadableFile) e2eSearchFixture {
	t.Helper()
	f := newE2EFixtureWithSearchableMods(t)
	f.Src.addMod(e2eSearchSourceMod{
		mod:   domain.Mod{ID: "tsm", SourceID: "fake", Name: "TradeSkillMaster", Version: "4.15.9", SourceURL: "https://example.test/mods/tsm"},
		files: files,
	})
	if f.Src.urlErrs == nil {
		f.Src.urlErrs = map[string]error{}
	}
	f.Src.urlErrs["tsm"] = &source.ManualDownloadError{Reason: "mod author has disabled third-party downloads"}
	return f
}

// failTSMInstall drives the omnibar's search to TradeSkillMaster's failed
// install, which tried the primary release (tsm9), and opens "Install from
// file…" with archive.
func failTSMInstall(f e2eSearchFixture, archive string) chromedp.Action {
	row := searchResultRow("fake", "tsm")
	return chromedp.Tasks{
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.library__table`, chromedp.ByQuery),
		chromedp.SendKeys(`.omnibar`, "TradeSkillMaster", chromedp.ByQuery),
		chromedp.KeyEvent(kb.Enter),
		chromedp.WaitVisible(row, chromedp.ByQuery),
		clickWhenSettled(row + " .search-result__install"),
		chromedp.WaitVisible(`.modal[data-kind="install"] .plan`, chromedp.ByQuery),
		clickWhenSettled(`.modal [data-action="confirm"]`),
		waitGone(`.modal`),
		chromedp.WaitVisible(row+` .job-progress[data-kind="install"][data-state="failed"] [data-action="install-from-file"]`, chromedp.ByQuery),
		clickWhenSettled(row + ` .job-progress [data-action="install-from-file"]`),
		chromedp.SetUploadFiles(e2eFromFileInput, []string{archive}, chromedp.ByQuery),
	}
}

func tsmInstalled(t *testing.T, f e2eSearchFixture) *domain.InstalledMod {
	t.Helper()
	row, err := f.Svc.GetInstalledMod(t.Context(), "fake", "tsm", f.Game.ID, "default")
	if err != nil {
		return nil
	}
	return row
}

// TestE2E_InstallFromFile_SameName_ChecksumIdentifiesTheRelease is the
// owner's report: TradeSkillMaster.zip, three releases of that name, and the
// archive's checksum is the one the install tried. The plan says so by
// version, asks for no version, and the install records that file.
func TestE2E_InstallFromFile_SameName_ChecksumIdentifiesTheRelease(t *testing.T) {
	archive, size, md5sum := tsmUpload(t)
	files := tsmReleases(size)
	files[0].Size, files[0].MD5 = size, md5sum
	f := newE2EFixtureWithSameNameReleases(t, files)

	var note, confirm string
	var prompts int
	f.runInBrowser(t,
		failTSMInstall(f, archive),
		chromedp.WaitVisible(`.modal[data-kind="import_archive"] .plan[data-match="advertised"]`, chromedp.ByQuery),
		textContent(`.modal .plan .plan__note`, &note),
		chromedp.Evaluate(`document.querySelectorAll('.modal [data-testid="version-prompt"]').length`, &prompts),
		textContent(`.modal [data-action="confirm"]`, &confirm),
		clickWhenSettled(`.modal [data-action="confirm"]`),
		waitGone(`.modal`),
	)
	assert.Equal(t, "3 of the source's files are named TradeSkillMaster.zip, and this archive's checksum identifies it as v4.15.9 (file tsm9), the file lmm would install.", note)
	assert.Zero(t, prompts, "the identified release names the version")
	assert.NotEqual(t, "Install anyway", confirm)
	require.Eventually(t, func() bool { return tsmInstalled(t, f) != nil }, e2eTimeout, 50*time.Millisecond)
	row := tsmInstalled(t, f)
	assert.Equal(t, "4.15.9", row.Version)
	assert.Equal(t, []string{"tsm9"}, row.FileIDs)
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// TestE2E_InstallFromFile_SameName_AmbiguousAsksAndSaysWhy: the source
// declares no checksum and two releases share the archive's size, so lmm
// cannot tell which it is. The version prompt says that, the plan says it
// may be the file the install tried - not that it is another file - and
// Confirm is no "Install anyway": nothing is gated.
func TestE2E_InstallFromFile_SameName_AmbiguousAsksAndSaysWhy(t *testing.T) {
	archive, size, _ := tsmUpload(t)
	files := tsmReleases(size)
	files[0].Size, files[1].Size = size, size
	f := newE2EFixtureWithSameNameReleases(t, files)

	var promptNote, note, confirm, planText string
	var mismatches int
	f.runInBrowser(t,
		failTSMInstall(f, archive),
		chromedp.WaitVisible(`.modal [data-testid="version-prompt"]`, chromedp.ByQuery),
		textContent(`.modal [data-testid="version-prompt-note"]`, &promptNote),
		chromedp.SendKeys(`.modal [data-testid="version-prompt"] input`, "4.15.9", chromedp.ByQuery),
		clickWhenSettled(`.modal [data-action="replan-version"]`),
		chromedp.WaitVisible(`.modal[data-kind="import_archive"] .plan[data-match="ambiguous"]`, chromedp.ByQuery),
		textContent(`.modal [data-testid="archive-same-name"]`, &note),
		textContent(`.modal .plan`, &planText),
		chromedp.Evaluate(`document.querySelectorAll('.modal [data-testid="archive-mismatch"]').length`, &mismatches),
		textContent(`.modal [data-action="confirm"]`, &confirm),
		clickWhenSettled(`.modal [data-action="confirm"]`),
		waitGone(`.modal`),
	)
	assert.Equal(t, "3 of the source's files are named TradeSkillMaster.zip; this archive's content rules out 1 of them, and lmm could not tell which of the other 2 this is - it may be v4.15.9 (file tsm9), the file lmm would install. Enter its version to continue.", promptNote)
	assert.Equal(t, "3 of the source's files are named TradeSkillMaster.zip; this archive's content rules out 1 of them, and lmm could not tell which of the other 2 this is - it may be v4.15.9 (file tsm9), the file lmm would install; no file ID is recorded, so future update checks compare versions only.", note)
	assert.Equal(t, 1, strings.Count(planText, "no file ID is recorded"), "said once, not again among the warnings: %s", planText)
	assert.Zero(t, mismatches, "ambiguous is not a mismatch")
	assert.NotEqual(t, "Install anyway", confirm)
	require.Eventually(t, func() bool { return tsmInstalled(t, f) != nil }, e2eTimeout, 50*time.Millisecond)
	row := tsmInstalled(t, f)
	assert.Equal(t, "4.15.9", row.Version)
	assert.Empty(t, row.FileIDs, "a file lmm could not tell records no file ID")
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// newE2EFixtureWithSameNameUpdate is TradeSkillMaster installed and
// deployed at 4.15.6 (file tsm6), whose update check - by file ID -
// advertises tsm9.
func newE2EFixtureWithSameNameUpdate(t *testing.T, files []domain.DownloadableFile) e2eSearchFixture {
	t.Helper()
	f := newE2EFixtureWithSameNameReleases(t, files)
	f.Src.fileIDUpdates = map[string]string{"tsm6": "tsm9"}
	mod := domain.Mod{ID: "tsm", SourceID: "fake", Name: "TradeSkillMaster", Version: "4.15.6", GameID: f.Game.ID, SourceURL: "https://example.test/mods/tsm"}
	seedInstalledMod(t, f.Svc, f.Game, mod, true, map[string][]byte{e2eTSMFile: []byte("old bytes")})
	row, err := f.Svc.GetInstalledMod(t.Context(), "fake", "tsm", f.Game.ID, "default")
	require.NoError(t, err)
	row.FileIDs = []string{"tsm6"}
	require.NoError(t, f.Svc.SaveInstalledMod(t.Context(), row))
	require.NoError(t, f.Svc.NewProfileManager().AddMod(t.Context(), f.Game.ID, "default",
		domain.ModReference{SourceID: "fake", ModID: "tsm", Version: "4.15.6", FileIDs: []string{"tsm6"}}))
	_, err = f.Svc.DeployProfile(t.Context(), f.Game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	return f
}

// openTSMUpdateFromFile opens the slide-over's "Update from file…" with
// archive.
func openTSMUpdateFromFile(f e2eSearchFixture, archive string) chromedp.Action {
	return chromedp.Tasks{
		chromedp.Navigate(f.SlideOverPath("fake", "tsm")),
		chromedp.WaitVisible(`.mission-control[data-hydrated="true"]`, chromedp.ByQuery),
		clickWhenSettled(`.slide-over__actions [data-action="update-from-file"]`),
		chromedp.SetUploadFiles(e2eFromFileInput, []string{archive}, chromedp.ByQuery),
	}
}

// TestE2E_UpdateFromFile_SameName_ChecksumIdentifiesTheRelease: the update
// twin - the archive's checksum is the advertised release's.
func TestE2E_UpdateFromFile_SameName_ChecksumIdentifiesTheRelease(t *testing.T) {
	archive, size, md5sum := tsmUpload(t)
	files := tsmReleases(size)
	files[0].Size, files[0].MD5 = size, md5sum
	f := newE2EFixtureWithSameNameUpdate(t, files)

	var note string
	f.runInBrowser(t,
		openTSMUpdateFromFile(f, archive),
		chromedp.WaitVisible(`.modal[data-kind="update_from_archive"] .plan[data-match="advertised"]`, chromedp.ByQuery),
		textContent(`.modal .plan .plan__summary + .plan__note`, &note),
		clickWhenSettled(`.modal [data-action="confirm"]`),
		waitGone(`.modal`),
	)
	assert.Equal(t, "3 of the source's files are named TradeSkillMaster.zip, and this archive's checksum identifies it as v4.15.9 (file tsm9), the update the source advertised.", note)
	require.Eventually(t, func() bool { return tsmInstalled(t, f).Version == "4.15.9" }, e2eTimeout, 50*time.Millisecond)
	assert.Equal(t, []string{"tsm9"}, tsmInstalled(t, f).FileIDs)
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// TestE2E_UpdateFromFile_SameName_AmbiguousAsksAndSaysWhy: the source
// declares neither sizes nor checksums, so there is nothing to compare.
func TestE2E_UpdateFromFile_SameName_AmbiguousAsksAndSaysWhy(t *testing.T) {
	archive, size, _ := tsmUpload(t)
	files := tsmReleases(size)
	for i := range files {
		files[i].Size = 0
	}
	f := newE2EFixtureWithSameNameUpdate(t, files)

	var promptNote, note, confirm, planText string
	f.runInBrowser(t,
		openTSMUpdateFromFile(f, archive),
		chromedp.WaitVisible(`.modal [data-testid="version-prompt"]`, chromedp.ByQuery),
		textContent(`.modal [data-testid="version-prompt-note"]`, &promptNote),
		chromedp.SendKeys(`.modal [data-testid="version-prompt"] input`, "4.15.9", chromedp.ByQuery),
		clickWhenSettled(`.modal [data-action="replan-version"]`),
		chromedp.WaitVisible(`.modal[data-kind="update_from_archive"] .plan[data-match="ambiguous"]`, chromedp.ByQuery),
		textContent(`.modal [data-testid="archive-same-name"]`, &note),
		textContent(`.modal .plan`, &planText),
		textContent(`.modal [data-action="confirm"]`, &confirm),
		clickWhenSettled(`.modal [data-action="confirm"]`),
		waitGone(`.modal`),
	)
	assert.Contains(t, promptNote, "lmm could not tell which one this is")
	assert.Equal(t, "3 of the source's files are named TradeSkillMaster.zip, and lmm could not tell which one this is from what the source declares about them - it may be v4.15.9 (file tsm9), the update the source advertised; no file ID is recorded, so future update checks compare versions only.", note)
	assert.Equal(t, 1, strings.Count(planText, "no file ID is recorded"), "said once, not again among the warnings: %s", planText)
	assert.NotEqual(t, "Update anyway", confirm)
	require.Eventually(t, func() bool { return tsmInstalled(t, f).Version == "4.15.9" }, e2eTimeout, 50*time.Millisecond)
	assert.Empty(t, tsmInstalled(t, f).FileIDs)
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// TestE2E_InstallFromFile_SameName_AnotherReleaseIsInstallAnywayByVersion:
// the archive's checksum is an older release than the one the install
// tried. That is still the mismatch gate - a Classic build can share the
// name - but the warning names both by version, and its version is the
// identified release's, so nothing is asked.
func TestE2E_InstallFromFile_SameName_AnotherReleaseIsInstallAnywayByVersion(t *testing.T) {
	archive, size, md5sum := tsmUpload(t)
	files := tsmReleases(size)
	files[1].Size, files[1].MD5 = size, md5sum
	f := newE2EFixtureWithSameNameReleases(t, files)

	var warning, confirm string
	f.runInBrowser(t,
		failTSMInstall(f, archive),
		chromedp.WaitVisible(`.modal[data-kind="import_archive"] .plan[data-match="mismatch"]`, chromedp.ByQuery),
		textContent(`.modal [data-testid="archive-mismatch"]`, &warning),
		textContent(`.modal [data-action="confirm"]`, &confirm),
		clickWhenSettled(`.modal [data-action="confirm"]`),
		waitGone(`.modal`),
	)
	assert.Equal(t, "TradeSkillMaster.zip is the source's v4.15.8 (file tsm8), identified by its checksum among 3 files named TradeSkillMaster.zip - not v4.15.9 (file tsm9), the file lmm would install; it may be another flavor or loader's build. Install anyway only if it is the build you want.", warning)
	assert.Equal(t, "Install anyway", confirm)
	require.Eventually(t, func() bool { return tsmInstalled(t, f) != nil }, e2eTimeout, 50*time.Millisecond)
	row := tsmInstalled(t, f)
	assert.Equal(t, "4.15.8", row.Version)
	assert.Equal(t, []string{"tsm8"}, row.FileIDs)
	assertNoUncaughtErrors(t, f.BrowserErrors())
}
