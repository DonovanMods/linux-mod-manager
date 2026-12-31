package core_test

// edits_test.go covers #702: a mod's config file edited in the game folder
// under the symlink method is an edit of lmm's cached copy, so every flow
// that replaced or deleted that copy lost it without a word.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const editedConfig = "MyMod/config.ini"

// serveConfig serves mod2 at version: a plugin, and a config file and a
// readme with that version's own text.
func (f *fomodFixture) serveConfig(t *testing.T, version string) {
	t.Helper()
	f.mock.AddDownload("mod2", createTestZipBytes(t, map[string]string{
		"MyMod/mod2.esp": "ESP-" + version, editedConfig: "default " + version, "MyMod/readme.txt": "readme " + version,
	}))
	f.mock.AddMod("g1", &domain.Mod{ID: "mod2", SourceID: "src", Name: "Mod mod2", Version: version, GameID: "g1"})
}

// editedFixture is mod2 1.0 installed with method, its config edited in the
// game folder as a text editor does: in place, through whatever is there.
func editedFixture(t *testing.T, method domain.LinkMethod) *fomodFixture {
	t.Helper()
	f := newReinstallFixture(t)
	f.game.LinkMethod, f.game.LinkMethodExplicit = method, true
	require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
	f.serveConfig(t, "1.0")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, editedConfig, "my edit")
	return f
}

func (f *fomodFixture) entry(version string) string {
	return f.svc.GetGameCache(f.game).ModPath(cache.Key{GameID: "g1", SourceID: "src", ModID: "mod2", Version: version})
}

func (f *fomodFixture) update(t *testing.T, version string) (*core.UpdatePlan, *core.UpdateApplyResult) {
	t.Helper()
	ctx := context.Background()
	f.serveConfig(t, version)
	plan, err := f.svc.PlanUpdate(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	res, err := f.svc.ApplyUpdate(ctx, f.game, plan, core.UpdateOptions{}, nil)
	require.NoError(t, err)
	return plan, res
}

// assertKeptWarning is assertKept for a result that says so in a warning.
func (f *fomodFixture) assertKeptWarning(t *testing.T, warnings []string) {
	t.Helper()
	assert.Equal(t, "my edit", f.deployed(t, editedConfig), "the edit is still what the game reads")
	assert.False(t, isLink(t, filepath.Join(f.gameDir, filepath.FromSlash(editedConfig))), "a file of its own, tied to no cache entry")
	require.Len(t, warnings, 1, "the flow says it kept a file")
	assert.Contains(t, warnings[0], editedConfig)
}

// assertKept checks that the edit is a file of its own in the game folder,
// and that groups say so.
func (f *fomodFixture) assertKept(t *testing.T, groups []core.ReplacedFiles) {
	t.Helper()
	assert.Equal(t, "my edit", f.deployed(t, editedConfig), "the edit is still what the game reads")
	assert.False(t, isLink(t, filepath.Join(f.gameDir, filepath.FromSlash(editedConfig))), "a file of its own, tied to no cache entry")
	require.Len(t, groups, 1, "the flow says it kept a file")
	assert.Equal(t, []string{editedConfig}, pathsOf(groups[0].Paths), "and only the edited one")
}

func TestEdits_AnUpdateKeepsAnEditedConfig(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		for _, legacy := range []bool{false, true} {
			name := method.String()
			if legacy {
				name += ", cached before checksums were recorded"
			}
			t.Run(name, func(t *testing.T) {
				f := editedFixture(t, method)
				if legacy {
					f.makeLegacy(t, "1.0")
				}
				_, res := f.update(t, "2.0")
				f.assertKept(t, res.ReplacedFiles)
				assert.Equal(t, "ESP-2.0", f.deployed(t, "MyMod/mod2.esp"))
				assert.Equal(t, "readme 2.0", f.deployed(t, "MyMod/readme.txt"))
				cached, err := os.ReadFile(filepath.Join(f.entry("2.0"), filepath.FromSlash(editedConfig)))
				require.NoError(t, err)
				assert.Equal(t, "default 2.0", string(cached), "the new version's cached copy is untouched")

				// It stays kept through what comes next, and can be given up.
				_, err = f.svc.DeployProfile(ctx, f.game, "default", core.DeployOptions{}, nil)
				require.NoError(t, err)
				_, res = f.update(t, "3.0")
				f.assertKept(t, res.ReplacedFiles)
				restore, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "src", "mod2")
				require.NoError(t, err)
				_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, restore, nil)
				require.NoError(t, err)
				assert.Equal(t, "default 3.0", f.deployed(t, editedConfig))
			})
		}
	}
}

// makeLegacy turns version's entry into one an lmm from before #702 cached
// an hour ago, and edited since: no checksums, only file times.
func (f *fomodFixture) makeLegacy(t *testing.T, version string) {
	t.Helper()
	dir, then := f.entry(version), time.Now().Add(-time.Hour)
	for _, marker := range []string{cache.SumsName, cache.KeyMarkerName, cache.CommittedName} { // the last two are v2.4.0's
		require.NoError(t, os.RemoveAll(filepath.Join(dir, marker)))
	}
	require.NoError(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(p) == "config.ini" {
			return err
		}
		return os.Chtimes(p, then, then)
	}))
}

func TestEdits_AnUpdatePlanSaysItWillKeepTheEdit(t *testing.T) {
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := editedFixture(t, method)
			f.serveConfig(t, "2.0")
			plan, err := f.svc.PlanUpdate(context.Background(), f.game, "default", "src", "mod2")
			require.NoError(t, err)
			if method == domain.LinkHardlink {
				// Still the cached copy itself: verify and the result name it.
				assert.Empty(t, plan.ReplacedFiles)
				return
			}
			require.Len(t, plan.ReplacedFiles, 1)
			assert.Equal(t, []string{editedConfig}, pathsOf(plan.ReplacedFiles[0].Paths))
		})
	}
}

func TestEdits_AnUneditedModIsReplacedWhole(t *testing.T) {
	f := newReinstallFixture(t)
	f.serveConfig(t, "1.0")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	// Rewritten with the same content, or touched: not an edit.
	f.write(t, editedConfig, "default 1.0")
	plan, res := f.update(t, "2.0")
	assert.Empty(t, plan.ReplacedFiles)
	assert.Empty(t, res.ReplacedFiles)
	assert.Equal(t, "default 2.0", f.deployed(t, editedConfig))
	assert.True(t, isLink(t, filepath.Join(f.gameDir, filepath.FromSlash(editedConfig))))
}

func TestEdits_ARollbackKeepsAnEditedConfig(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.serveConfig(t, "1.0")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.update(t, "2.0")
	f.write(t, editedConfig, "my edit")

	plan, err := f.svc.PlanRollback(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	res, err := f.svc.ApplyRollback(ctx, f.game, plan, core.RollbackOptions{}, nil)
	require.NoError(t, err)
	f.assertKeptWarning(t, res.Warnings)
	assert.Equal(t, "ESP-1.0", f.deployed(t, "MyMod/mod2.esp"))
}

// Installing the same version again downloads it over the cached copy the
// edit is in.
func TestEdits_InstallingAgainKeepsAnEditedConfig(t *testing.T) {
	f := editedFixture(t, domain.LinkSymlink)
	res, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.assertKeptWarning(t, res.Warnings)
	cached, err := os.ReadFile(filepath.Join(f.entry("1.0"), filepath.FromSlash(editedConfig)))
	require.NoError(t, err)
	assert.Equal(t, "default 1.0", string(cached), "the download put the mod's own copy back in the cache")
}

// Another profile's version is another cached copy, and the edit belongs to
// the one it was made in: it is back with the profile that has it.
func TestEdits_ASwitchLeavesTheEditWithItsProfile(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.serveConfig(t, "1.0")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	_, err = f.svc.DuplicateProfile(ctx, f.game.ID, "default", "other")
	require.NoError(t, err)
	f.update(t, "2.0")
	f.write(t, editedConfig, "my edit")

	for _, step := range []struct{ to, want string }{{"other", "default 1.0"}, {"default", "my edit"}} {
		plan, err := f.svc.PlanProfileSwitch(ctx, f.game, step.to)
		require.NoError(t, err)
		_, err = f.svc.ApplyProfileSwitch(ctx, f.game, plan, nil)
		require.NoError(t, err)
		assert.Equal(t, step.want, f.deployed(t, editedConfig), step.to)
	}
}

// A deploy, or turning the mod off and on, uses the same cached copy: the
// edit was never lost there, and the file stays lmm's link.
func TestEdits_FlowsThatKeepTheCachedCopyLeaveTheLink(t *testing.T) {
	ctx := context.Background()
	f := editedFixture(t, domain.LinkSymlink)
	_, err := f.svc.DeployProfile(ctx, f.game, "default", core.DeployOptions{Purge: true}, nil)
	require.NoError(t, err)
	assert.Equal(t, "my edit", f.deployed(t, editedConfig))
	assert.True(t, isLink(t, filepath.Join(f.gameDir, filepath.FromSlash(editedConfig))))
}

func TestEdits_VerifyReportsAnEditedConfig(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := editedFixture(t, method)
			report, err := f.svc.VerifyReport(ctx, f.game, "default", core.VerifyOptions{}, nil)
			require.NoError(t, err)
			rows := replacedFindings(report.Result)
			require.Len(t, rows, 1, "%+v", report.Result.Findings)
			assert.Contains(t, rows[0].Note, editedConfig)
			assert.False(t, rows[0].Fixable)

			_, err = f.svc.VerifyReport(ctx, f.game, "default", core.VerifyOptions{Fix: true, Force: true}, nil)
			require.NoError(t, err)
			assert.Equal(t, "my edit", f.deployed(t, editedConfig), "--fix leaves it")
		})
	}
}

// setAsideCopy is the one file set aside for mod2, read back.
func (f *fomodFixture) setAsideCopy(t *testing.T) string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(f.svc.DataDirForTest(), "set-aside", "g1", "*", "mod_path", filepath.FromSlash(editedConfig)))
	require.NoError(t, err)
	require.Len(t, found, 1)
	return readFileString(t, found[0])
}

// Uninstalling removes the mod whole, cached copy included, so the edit is
// set aside rather than left behind in the game.
func TestEdits_AnUninstallSetsAnEditedConfigAside(t *testing.T) {
	ctx := context.Background()
	f := editedFixture(t, domain.LinkSymlink)
	res, err := f.svc.UninstallMod(ctx, f.game, "default", "src", "mod2", core.UninstallOptions{})
	require.NoError(t, err)
	assertAbsent(t, filepath.Join(f.gameDir, "MyMod"), "nothing is left in the game")
	assert.NoDirExists(t, f.entry("1.0"))
	assert.Equal(t, "my edit", f.setAsideCopy(t))
	require.Len(t, res.Warnings, 1)
	assert.Contains(t, res.Warnings[0], "config.ini")

	plan, err := f.svc.PlanRestoreSetAside(ctx, f.game, "src", "mod2")
	require.NoError(t, err)
	_, err = f.svc.ApplyRestoreSetAside(ctx, f.game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, "my edit", f.deployed(t, editedConfig))
}

// An update made before #702 left the edit in the old version's cached copy
// and nowhere else: pruning that copy keeps the edit.
func TestEdits_APruneSetsAnEditAside(t *testing.T) {
	ctx := context.Background()
	f := editedFixture(t, domain.LinkSymlink)
	setKeepPrevious(t, f.svc, "0")
	_, err := f.svc.DisableMod(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	_, err = f.svc.UninstallMod(ctx, f.game, "default", "src", "mod2", core.UninstallOptions{KeepCache: true})
	require.NoError(t, err)

	plan, err := f.svc.PlanCachePrune(ctx, []*domain.Game{f.game}, core.CachePruneOptions{IncludeUninstalled: true})
	require.NoError(t, err)
	require.Len(t, plan.Entries, 1)
	res, err := f.svc.ApplyCachePrune(ctx, plan, nil)
	require.NoError(t, err)
	assert.NoDirExists(t, f.entry("1.0"))
	assert.Equal(t, "my edit", f.setAsideCopy(t))
	require.Len(t, res.Warnings, 1)
	assert.Contains(t, res.Warnings[0], "config.ini")
}

// Once an update kept the edit in the game, the old cached copy holds
// nothing that is not kept already.
func TestEdits_AnEditAlreadyKeptIsNotSetAsideAgain(t *testing.T) {
	f := editedFixture(t, domain.LinkSymlink)
	setKeepPrevious(t, f.svc, "0")
	f.update(t, "2.0")
	_, res := f.update(t, "3.0")
	assert.NoDirExists(t, f.entry("1.0"), "pruned")
	assert.NoDirExists(t, filepath.Join(f.svc.DataDirForTest(), "set-aside"))
	f.assertKept(t, res.ReplacedFiles)
}

// Resetting the installation while updating sets the edit aside and takes
// the new version's own file.
func TestEdits_UpdateAndResetSetsTheEditAside(t *testing.T) {
	f := editedFixture(t, domain.LinkSymlink)
	f.serveConfig(t, "2.0")
	plan, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true, Update: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	require.NotNil(t, plan.SetAside)
	assert.Len(t, plan.SetAside.Files, 1, "the plan lists it")
	assert.Equal(t, "default 2.0", f.deployed(t, editedConfig))
	assert.True(t, isLink(t, filepath.Join(f.gameDir, filepath.FromSlash(editedConfig))))
	assert.Equal(t, "my edit", f.setAsideCopy(t))
	assert.Empty(t, res.ReplacedFiles)
}

// A failed update leaves the edit in the game, whatever it had done.
func TestEdits_AFailedUpdateLeavesTheEdit(t *testing.T) {
	ctx := context.Background()
	f := editedFixture(t, domain.LinkSymlink)
	f.mock.AddDownload("mod2", createTestZipBytes(t, map[string]string{editedConfig: "default 2.0", "Blocked/x.esp": "x"}))
	f.mock.AddMod("g1", &domain.Mod{ID: "mod2", SourceID: "src", Name: "Mod mod2", Version: "2.0", GameID: "g1"})
	f.write(t, "Blocked", "a file where the update needs a folder")
	plan, err := f.svc.PlanUpdate(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	_, err = f.svc.ApplyUpdate(ctx, f.game, plan, core.UpdateOptions{}, nil)
	require.Error(t, err)
	assert.Equal(t, "my edit", f.deployed(t, editedConfig))
	assert.Equal(t, "ESP-1.0", f.deployed(t, "MyMod/mod2.esp"))
}

// Importing the same archive's version again replaces the cached copy the
// edit is in.
func TestEdits_ImportingAgainKeepsAnEditedConfig(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	archive := filepath.Join(t.TempDir(), "Local Mod-1.0.zip")
	require.NoError(t, os.WriteFile(archive, createTestZipBytes(t, map[string]string{"MyMod/a.esp": "ESP", editedConfig: "default"}), 0o644))
	imp := func() *core.ImportArchiveResult {
		plan, err := f.svc.PlanImportArchive(ctx, f.game, "default", archive, core.ImportArchiveOptions{SourceID: "local", ModID: "local-mod"})
		require.NoError(t, err)
		res, err := f.svc.ApplyImportArchive(ctx, f.game, "default", plan, core.ImportArchiveOptions{SourceID: "local", ModID: "local-mod", Force: true}, nil)
		require.NoError(t, err)
		return res
	}
	imp()
	f.write(t, editedConfig, "my edit")
	imp()
	assert.Equal(t, "my edit", f.deployed(t, editedConfig))
	assert.NoDirExists(t, filepath.Join(f.svc.DataDirForTest(), "set-aside"), "kept in the game, so not set aside as well")
}

// An edited hard link or copy stays in the game when the mod is
// uninstalled, so nothing is set aside as well.
func TestEdits_AnUninstallKeepsAnEditOnce(t *testing.T) {
	for _, method := range []domain.LinkMethod{domain.LinkHardlink, domain.LinkCopy} {
		t.Run(method.String(), func(t *testing.T) {
			f := editedFixture(t, method)
			_, err := f.svc.UninstallMod(context.Background(), f.game, "default", "src", "mod2", core.UninstallOptions{})
			require.NoError(t, err)
			assert.Equal(t, "my edit", f.deployed(t, editedConfig))
			assert.NoDirExists(t, filepath.Join(f.svc.DataDirForTest(), "set-aside"))
		})
	}
}

// An edit that cannot be set aside keeps the cached copy it is in.
func TestEdits_ACacheCopyWhoseEditCannotBeKeptStays(t *testing.T) {
	f := editedFixture(t, domain.LinkSymlink)
	f.writeAt(t, filepath.Join(f.svc.DataDirForTest(), "set-aside"), "in the way")
	res, err := f.svc.UninstallMod(context.Background(), f.game, "default", "src", "mod2", core.UninstallOptions{})
	require.NoError(t, err)
	assert.Equal(t, "my edit", readFileString(t, filepath.Join(f.entry("1.0"), filepath.FromSlash(editedConfig))))
	require.NotEmpty(t, res.Notes)
}

func (f *fomodFixture) writeAt(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
}

// A set-aside copy of an edit, which the mod's own file is in the way of,
// does not hide an older reset's files.
func TestEdits_RestoreReachesPastACopyInTheWay(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.serveConfig(t, "1.0")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, "MyMod/made.log", "made by the game")
	_, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	require.NotNil(t, res.SetAside)
	f.write(t, editedConfig, "my edit")
	_, err = f.svc.UninstallMod(ctx, f.game, "default", "src", "mod2", core.UninstallOptions{})
	require.NoError(t, err)

	newest := func() core.SetAsideManifest {
		plan, err := f.svc.PlanRestoreSetAside(ctx, f.game, "src", "mod2")
		require.NoError(t, err)
		return plan.SetAside
	}
	assert.Equal(t, core.SetAsidePurposeEdited, newest().Purpose, "nothing in the way: the newest")
	_, err = f.install(t, "mod2", nil)
	require.NoError(t, err)
	assert.Equal(t, core.SetAsidePurposeReset, newest().Purpose)
}

func (f *fomodFixture) rollback(t *testing.T) *core.RollbackResult {
	t.Helper()
	plan, err := f.svc.PlanRollback(context.Background(), f.game, "default", "src", "mod2")
	require.NoError(t, err)
	res, err := f.svc.ApplyRollback(context.Background(), f.game, plan, core.RollbackOptions{}, nil)
	require.NoError(t, err)
	return res
}

// That an edit was once kept in the game does not excuse deleting the last
// copy of it: here the user gave the kept file up, then rolled back.
func TestEdits_AnUninstallSetsAsideAnEditKeptOnceAndGivenUp(t *testing.T) {
	ctx := context.Background()
	f := editedFixture(t, domain.LinkSymlink)
	f.update(t, "2.0")
	restore, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, restore, nil)
	require.NoError(t, err)
	f.rollback(t)
	require.Equal(t, "my edit", f.deployed(t, editedConfig), "version 1.0's cached copy has the edit")
	res, err := f.svc.UninstallMod(ctx, f.game, "default", "src", "mod2", core.UninstallOptions{})
	require.NoError(t, err)
	assert.Equal(t, "my edit", f.setAsideCopy(t))
	assert.Len(t, res.Warnings, 1)
}

// A restore cannot give the mod's version from a cached copy that holds the
// edit, and says what does.
func TestEdits_ARestoreFromAnEditedCachedCopySaysSo(t *testing.T) {
	ctx := context.Background()
	f := editedFixture(t, domain.LinkSymlink)
	f.update(t, "2.0")
	f.rollback(t)
	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	assert.Empty(t, plan.Restore)
	require.Len(t, plan.Skipped, 1)
	assert.Contains(t, plan.Skipped[0].Reason, "--reset")
}

// importLocal imports version of an archive mod with a config file.
func (f *fomodFixture) importLocal(t *testing.T, version string) *core.ImportArchiveResult {
	t.Helper()
	ctx := context.Background()
	archive := filepath.Join(t.TempDir(), "Local Mod-55-"+version+".zip")
	require.NoError(t, os.WriteFile(archive, createTestZipBytes(t, map[string]string{"MyMod/a.esp": "ESP " + version, editedConfig: "default " + version}), 0o644))
	opts := core.ImportArchiveOptions{SourceID: "local", ModID: "local-mod", Force: true}
	plan, err := f.svc.PlanImportArchive(ctx, f.game, "default", archive, opts)
	require.NoError(t, err)
	require.Equal(t, version, plan.Mod.Version)
	res, err := f.svc.ApplyImportArchive(ctx, f.game, "default", plan, opts, nil)
	require.NoError(t, err)
	return res
}

func TestEdits_ImportingANewerVersionKeepsAnEditedConfig(t *testing.T) {
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newReinstallFixture(t)
			f.game.LinkMethod, f.game.LinkMethodExplicit = method, true
			require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
			f.importLocal(t, "1.0")
			f.write(t, editedConfig, "my edit")
			res := f.importLocal(t, "2.0")
			assert.Equal(t, "ESP 2.0", f.deployed(t, "MyMod/a.esp"))
			f.assertKeptWarning(t, res.Warnings)
		})
	}
}

// The files deployed from an edited cached copy under another link method
// are the user's too.
func TestEdits_AChangedLinkMethodKeepsTheEditAnEdit(t *testing.T) {
	ctx := context.Background()
	for _, method := range []domain.LinkMethod{domain.LinkHardlink, domain.LinkCopy} {
		t.Run(method.String(), func(t *testing.T) {
			f := editedFixture(t, domain.LinkSymlink)
			f.game.LinkMethod = method
			require.NoError(t, f.svc.SaveGame(ctx, f.game))
			_, err := f.svc.DeployProfile(ctx, f.game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			require.False(t, isLink(t, filepath.Join(f.gameDir, "MyMod", "readme.txt")))
			_, res := f.update(t, "2.0")
			assert.Equal(t, "my edit", f.deployed(t, editedConfig))
			assert.Equal(t, "readme 2.0", f.deployed(t, "MyMod/readme.txt"))
			assert.NotEmpty(t, append(res.Warnings, res.Notes...), "and says so")
		})
	}
}

func TestEdits_UpdatingADisabledModSetsTheEditAside(t *testing.T) {
	ctx := context.Background()
	f := editedFixture(t, domain.LinkSymlink)
	_, err := f.svc.DisableMod(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	_, res := f.update(t, "2.0")
	assert.Equal(t, "my edit", f.setAsideCopy(t))
	require.NotEmpty(t, res.Warnings)
	assert.Contains(t, res.Warnings[0], "config.ini")
}

// A re-linked mod's files move to the new id's cache entry, and its links
// with them, so an edit made before or after is still found.
func TestEdits_ARelinkedModKeepsItsEdits(t *testing.T) {
	ctx := context.Background()
	for _, when := range []string{"before", "after"} {
		t.Run(when, func(t *testing.T) {
			f := newReinstallFixture(t)
			f.game.SourceIDs = map[string]string{"src": "g1"}
			require.NoError(t, f.svc.SaveGame(ctx, f.game))
			f.serveConfig(t, "1.0")
			_, err := f.install(t, "mod2", nil)
			require.NoError(t, err)
			if when == "before" {
				f.write(t, editedConfig, "my edit")
			}
			newConfig := func(version string) {
				f.mock.AddDownload("mod9", createTestZipBytes(t, map[string]string{"MyMod/mod2.esp": "ESP-" + version, editedConfig: "default " + version, "MyMod/readme.txt": "r"}))
				f.mock.AddMod("g1", &domain.Mod{ID: "mod9", SourceID: "src", Name: "Mod mod2", Version: version, GameID: "g1"})
			}
			newConfig("1.0")
			plan, err := f.svc.PlanRelinkMod(ctx, f.game, "default", "src", "mod2", "src", "mod9")
			require.NoError(t, err)
			_, err = f.svc.ApplyRelinkMod(ctx, f.game, plan, core.RelinkOptions{}, nil)
			require.NoError(t, err)
			if when == "after" {
				f.write(t, editedConfig, "my edit")
			}
			report, err := f.svc.VerifyReport(ctx, f.game, "default", core.VerifyOptions{}, nil)
			require.NoError(t, err)
			assert.Len(t, replacedFindings(report.Result), 1)
			newConfig("2.0")
			up, err := f.svc.PlanUpdate(ctx, f.game, "default", "src", "mod9")
			require.NoError(t, err)
			res, err := f.svc.ApplyUpdate(ctx, f.game, up, core.UpdateOptions{}, nil)
			require.NoError(t, err)
			f.assertKept(t, res.ReplacedFiles)
		})
	}
}

// A re-link onto an id lmm has cached already copies nothing, so the game
// keeps the files it has: that entry's may be another mod's or version's.
func TestEdits_ARelinkOntoACachedIDLeavesTheGameAlone(t *testing.T) {
	ctx := context.Background()
	for _, version := range []string{"1.0", "2.0"} {
		t.Run(version, func(t *testing.T) {
			f := newReinstallFixture(t)
			f.game.SourceIDs = map[string]string{"src": "g1"}
			require.NoError(t, f.svc.SaveGame(ctx, f.game))
			f.mock.AddDownload("mod9", createTestZipBytes(t, map[string]string{"MyMod/mod2.esp": "mod9", editedConfig: "mod9", "MyMod/readme.txt": "mod9"}))
			f.mock.AddMod("g1", &domain.Mod{ID: "mod9", SourceID: "src", Name: "Mod mod9", Version: version, GameID: "g1"})
			_, err := f.install(t, "mod9", nil)
			require.NoError(t, err)
			_, err = f.svc.UninstallMod(ctx, f.game, "default", "src", "mod9", core.UninstallOptions{KeepCache: true})
			require.NoError(t, err)
			f.serveConfig(t, "1.0")
			_, err = f.install(t, "mod2", nil)
			require.NoError(t, err)
			f.write(t, editedConfig, "my edit")

			plan, err := f.svc.PlanRelinkMod(ctx, f.game, "default", "src", "mod2", "src", "mod9")
			require.NoError(t, err)
			res, err := f.svc.ApplyRelinkMod(ctx, f.game, plan, core.RelinkOptions{}, nil)
			require.NoError(t, err)
			f.assertKeptWarning(t, res.Warnings)
			assert.Equal(t, "readme 1.0", f.deployed(t, "MyMod/readme.txt"))

			// The next deploy brings the new id's files, and leaves the edit.
			_, err = f.svc.DeployProfile(ctx, f.game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, "my edit", f.deployed(t, editedConfig))
			assert.Equal(t, "mod9", f.deployed(t, "MyMod/readme.txt"))
		})
	}
}

// A re-link that cannot keep one edit still keeps the others, and names the
// one it could not.
func TestEdits_ARelinkKeepsEveryEditItCan(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.game.SourceIDs = map[string]string{"src": "g1"}
	require.NoError(t, f.svc.SaveGame(ctx, f.game))
	files := map[string]string{}
	for i := range 8 {
		files[fmt.Sprintf("d%d/config.ini", i)] = "default"
	}
	for _, id := range []string{"mod9", "mod2"} {
		f.mock.AddDownload(id, createTestZipBytes(t, files))
		f.mock.AddMod("g1", &domain.Mod{ID: id, SourceID: "src", Name: "Mod " + id, Version: "1.0", GameID: "g1"})
	}
	_, err := f.install(t, "mod9", nil)
	require.NoError(t, err)
	_, err = f.svc.UninstallMod(ctx, f.game, "default", "src", "mod9", core.UninstallOptions{KeepCache: true})
	require.NoError(t, err)
	_, err = f.install(t, "mod2", nil)
	require.NoError(t, err)
	for name := range files {
		f.write(t, name, "my edit")
	}
	for _, shut := range []string{"d2", "d5"} {
		dir := filepath.Join(f.gameDir, shut)
		require.NoError(t, os.Chmod(dir, 0o555))
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}

	plan, err := f.svc.PlanRelinkMod(ctx, f.game, "default", "src", "mod2", "src", "mod9")
	require.NoError(t, err)
	res, err := f.svc.ApplyRelinkMod(ctx, f.game, plan, core.RelinkOptions{}, nil)
	require.NoError(t, err)
	for name := range files {
		shut := strings.HasPrefix(name, "d2") || strings.HasPrefix(name, "d5")
		assert.Equal(t, shut, isLink(t, filepath.Join(f.gameDir, filepath.FromSlash(name))), name)
	}
	said := strings.Join(res.Warnings, "\n")
	assert.Contains(t, said, "d2/config.ini")
	assert.Contains(t, said, "d5/config.ini")
}

// An uninstall that cannot take the link out of the game still deletes the
// cached copy the link shows, and the link is no copy of the edit.
func TestEdits_AnUninstallThatCannotRemoveTheLinkKeepsTheEdit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	f := editedFixture(t, domain.LinkSymlink)
	dir := filepath.Join(f.gameDir, "MyMod")
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	_, err := f.svc.UninstallMod(context.Background(), f.game, "default", "src", "mod2", core.UninstallOptions{})
	require.NoError(t, err)
	if _, err := os.Stat(filepath.Join(f.entry("1.0"), filepath.FromSlash(editedConfig))); err == nil {
		return // the cached copy stayed, and the edit with it
	}
	assert.Equal(t, "my edit", f.setAsideCopy(t))
}

// Installing with another installer answer can write over the tree another
// profile has, and edited.
func TestEdits_AFomodReinstallKeepsAnotherProfilesEdit(t *testing.T) {
	ctx := context.Background()
	f := newFomodFixture(t)
	require.NoError(t, f.svc.SaveGame(ctx, f.game))
	f.serve(t, "mod1", "1.0", "4K", "v1")
	to := func(profile string) {
		plan, err := f.svc.PlanProfileSwitch(ctx, f.game, profile)
		require.NoError(t, err)
		_, err = f.svc.ApplyProfileSwitch(ctx, f.game, plan, nil)
		require.NoError(t, err)
	}
	install := func(option string) *core.InstallResult {
		res, err := f.install(t, "mod1", map[string]domain.FomodChoices{"src:mod1": answer(option)})
		require.NoError(t, err)
		return res
	}
	_, err := f.svc.NewProfileManager().CreateOrResetDefaultAfterGameSave(ctx, "g1")
	require.NoError(t, err)
	install("2K")
	_, err = f.svc.DuplicateProfile(ctx, "g1", "default", "alt")
	require.NoError(t, err)
	to("alt")
	alt, err := f.svc.PlanInstall(ctx, f.game, "alt", "src", "mod1", false)
	require.NoError(t, err)
	_, err = f.svc.ApplyInstall(ctx, f.game, alt, core.InstallOptions{Fomod: map[string]domain.FomodChoices{"src:mod1": answer("4K")}}, nil)
	require.NoError(t, err)
	f.write(t, "plugin.esp", "my edit")
	to("default")
	require.Equal(t, "PLUGIN-v1", f.deployed(t, "plugin.esp"))

	res := install("4K")
	require.Equal(t, "4K-v1", f.deployed(t, "textures/t.dds"))
	found, err := filepath.Glob(filepath.Join(f.svc.DataDirForTest(), "set-aside", "g1", "*", "mod_path", "plugin.esp"))
	require.NoError(t, err)
	if len(found) == 1 {
		assert.Equal(t, "my edit", readFileString(t, found[0]))
		assert.Len(t, res.Warnings, 1)
		return
	}
	assert.Equal(t, "my edit", f.deployed(t, "plugin.esp"), "the edit is nowhere")
}
