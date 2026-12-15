package core_test

// #689: reinstall and reset installation. A reinstall installs the installed
// version again; a reset installation also sets aside the files the mod made
// and answers its installer as a first install does; `update --reset` is
// the same for the update's version.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// updatingSource reports an update for every mod whose served version is
// not the installed one.
type updatingSource struct {
	*perModFileSource
}

func (s *updatingSource) CheckUpdates(ctx context.Context, installed []domain.InstalledMod) ([]domain.Update, error) {
	var out []domain.Update
	for _, m := range installed {
		served, err := s.GetMod(ctx, m.GameID, m.ID)
		if err == nil && served.Version != m.Version {
			out = append(out, domain.Update{InstalledMod: m, NewVersion: served.Version})
		}
	}
	return out, nil
}

func newReinstallFixture(t *testing.T) *fomodFixture {
	t.Helper()
	svc := newFlowsTestService(t)
	gameDir := t.TempDir()
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: gameDir, LinkMethod: domain.LinkSymlink}
	require.NoError(t, svc.SaveGame(context.Background(), game))
	mock := &perModFileSource{mockSourceWithDownloads: newMockSourceWithDownloads("src")}
	t.Cleanup(mock.Close)
	svc.RegisterSource(&updatingSource{perModFileSource: mock})
	return &fomodFixture{svc: svc, game: game, gameDir: gameDir, mock: mock}
}

// servePlain serves modID at version as a plain archive under MyMod/.
func (f *fomodFixture) servePlain(t *testing.T, modID, version, tag string) {
	t.Helper()
	f.mock.AddDownload(modID, createTestZipBytes(t, map[string]string{"MyMod/" + modID + ".esp": "ESP-" + tag}))
	f.mock.AddMod("g1", &domain.Mod{ID: modID, SourceID: "src", Name: "Mod " + modID, Version: version, GameID: "g1"})
}

func (f *fomodFixture) write(t *testing.T, rel, content string) {
	t.Helper()
	writeStock(t, filepath.Join(f.gameDir, filepath.FromSlash(rel)), content)
}

func (f *fomodFixture) reinstall(t *testing.T, modID string, popts core.ReinstallPlanOptions, opts core.ReinstallOptions) (*core.ReinstallPlan, *core.ReinstallResult, error) {
	t.Helper()
	plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", modID, popts)
	require.NoError(t, err)
	res, err := f.svc.ApplyReinstall(context.Background(), f.game, plan, opts, nil)
	return plan, res, err
}

func TestReinstall_ResetSetsTheModsFilesAsideAndRestoreBringsThemBack(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, "MyMod/settings.ini", "made at runtime")
	f.write(t, "MyMod/cache/blob.bin", "cache")
	f.write(t, "quick.ess", "a save in the deploy root")
	downloads := f.mock.DownloadCount()

	plan, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	assert.False(t, plan.FromCache, "a symlink deployment records no checksum, so its cache is never proven pristine")
	assert.True(t, plan.Reacquires, "it downloads, as a first install does (#689 ruling)")
	assert.False(t, plan.AsksInstaller)
	require.NotNil(t, plan.SetAside)
	assert.Len(t, plan.SetAside.Files, 2)
	assert.Contains(t, plan.Note, "sets aside 2 files")
	assert.Contains(t, plan.Note, "Save games are never touched")
	assert.Greater(t, f.mock.DownloadCount(), downloads)
	require.NotNil(t, res.SetAside)
	assert.Len(t, res.SetAside.Files, 2, "nothing edited: the download matches the cache")

	assert.Equal(t, "ESP-v1", f.deployed(t, "MyMod/mod2.esp"))
	assert.Empty(t, f.deployed(t, "MyMod/settings.ini"), "set aside")
	assert.Empty(t, f.deployed(t, "MyMod/cache/blob.bin"))
	assert.NoDirExists(t, filepath.Join(f.gameDir, "MyMod", "cache"), "the folder moving its files emptied goes too")
	assert.Equal(t, "a save in the deploy root", f.deployed(t, "quick.ess"))

	require.NotNil(t, res.SetAside)
	assert.Equal(t, "lmm mod restore-set-aside mod2", res.SetAside.Restore)
	assert.Contains(t, res.SetAside.Note, "`lmm mod restore-set-aside mod2` puts them back")
	assert.Contains(t, res.SetAside.Dir, filepath.Join(f.svc.DataDirForTest(), "set-aside", "g1")+string(filepath.Separator))
	kept, err := os.ReadFile(filepath.Join(res.SetAside.Dir, "mod_path", "MyMod", "settings.ini"))
	require.NoError(t, err)
	assert.Equal(t, "made at runtime", string(kept))
	assert.FileExists(t, filepath.Join(res.SetAside.Dir, "manifest.json"))
	assert.True(t, f.svc.HasSetAside("g1", "src", "mod2"))

	// The manifest alone puts them back.
	rp, err := f.svc.PlanRestoreSetAside(ctx, f.game, "", "mod2")
	require.NoError(t, err)
	assert.Equal(t, core.SetAsidePurposeReset, rp.SetAside.Purpose)
	assert.Equal(t, "default", rp.SetAside.Profile)
	assert.Equal(t, "1.0", rp.SetAside.ModVersion)
	assert.Len(t, rp.Restore, 2)
	assert.True(t, rp.HasWork())
	rr, err := f.svc.ApplyRestoreSetAside(ctx, f.game, rp, nil)
	require.NoError(t, err)
	assert.Len(t, rr.Restored, 2)
	assert.True(t, rr.Removed)
	assert.Equal(t, "made at runtime", f.deployed(t, "MyMod/settings.ini"))
	assert.Equal(t, "cache", f.deployed(t, "MyMod/cache/blob.bin"))
	assert.NoDirExists(t, res.SetAside.Dir)
	assert.False(t, f.svc.HasSetAside("g1", "src", "mod2"))

	_, err = f.svc.PlanRestoreSetAside(ctx, f.game, "", "mod2")
	assert.ErrorIs(t, err, core.ErrNoSetAside)
}

func TestRestoreSetAside_RefusesAFileInTheWay(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, "MyMod/settings.ini", "old")
	_, _, err = f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	f.write(t, "MyMod/settings.ini", "the new version's")

	rp, err := f.svc.PlanRestoreSetAside(ctx, f.game, "src", "mod2")
	require.NoError(t, err)
	assert.False(t, rp.HasWork())
	require.Len(t, rp.Occupied, 1)
	assert.Contains(t, rp.Note, "move or delete them")
	_, err = f.svc.ApplyRestoreSetAside(ctx, f.game, rp, nil)
	require.Error(t, err)
	assert.Equal(t, "the new version's", f.deployed(t, "MyMod/settings.ini"), "never overwritten")
	assert.True(t, f.svc.HasSetAside("g1", "src", "mod2"), "the set-aside is kept")
}

// TestRestoreSetAside_RestoresAManifestWrittenBefore694: builds of develop
// between #689 and #694 wrote the purpose "fresh-install". Such a
// set-aside is still found, reads as SetAsidePurposeReset, and is put back.
func TestRestoreSetAside_RestoresAManifestWrittenBefore694(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, "MyMod/settings.ini", "made at runtime")
	_, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	require.NotNil(t, res.SetAside)

	manifest := filepath.Join(res.SetAside.Dir, "manifest.json")
	data, err := os.ReadFile(manifest)
	require.NoError(t, err)
	require.Contains(t, string(data), `"purpose": "reset"`)
	old := strings.Replace(string(data), `"purpose": "reset"`, `"purpose": "fresh-install"`, 1)
	require.NoError(t, os.WriteFile(manifest, []byte(old), 0o644))

	assert.True(t, f.svc.HasSetAside("g1", "src", "mod2"))
	rp, err := f.svc.PlanRestoreSetAside(ctx, f.game, "", "mod2")
	require.NoError(t, err)
	assert.Equal(t, core.SetAsidePurposeReset, rp.SetAside.Purpose, "the old purpose reads as the new one")
	require.True(t, rp.HasWork())
	rr, err := f.svc.ApplyRestoreSetAside(ctx, f.game, rp, nil)
	require.NoError(t, err)
	assert.Len(t, rr.Restored, 1)
	assert.Equal(t, "made at runtime", f.deployed(t, "MyMod/settings.ini"))
	assert.False(t, f.svc.HasSetAside("g1", "src", "mod2"))
}

func TestReinstall_PlainReinstallSetsNothingAside(t *testing.T) {
	f := newReinstallFixture(t)
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, "MyMod/settings.ini", "kept")
	require.NoError(t, os.Remove(filepath.Join(f.gameDir, "MyMod", "mod2.esp")))
	downloads := f.mock.DownloadCount()

	plan, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{}, core.ReinstallOptions{})
	require.NoError(t, err)
	assert.Nil(t, plan.SetAside)
	assert.Contains(t, plan.Note, "from lmm's cache")
	assert.Nil(t, res.SetAside)
	assert.Equal(t, "kept", f.deployed(t, "MyMod/settings.ini"))
	assert.Equal(t, "ESP-v1", f.deployed(t, "MyMod/mod2.esp"), "its file is put back")
	assert.Equal(t, downloads, f.mock.DownloadCount())
}

func TestReinstall_WithoutACompleteCacheItDownloads(t *testing.T) {
	f := newReinstallFixture(t)
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	row, err := f.svc.GetInstalledMod(context.Background(), "src", "mod2", "g1", "default")
	require.NoError(t, err)
	require.NoError(t, f.svc.GetGameCache(f.game).Delete(cacheKeyOf(row)))
	downloads := f.mock.DownloadCount()

	plan, _, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{}, core.ReinstallOptions{})
	require.NoError(t, err)
	assert.False(t, plan.FromCache)
	assert.Contains(t, plan.Note, "downloads it again")
	assert.Equal(t, downloads+1, f.mock.DownloadCount())
	assert.Equal(t, "ESP-v1", f.deployed(t, "MyMod/mod2.esp"))
}

// A FOMOD mod the user installed is asked again, as on a first install:
// nothing is set aside until it is answered, and the question does not
// carry the old answer.
func TestReinstall_ResetAsksAFomodInstallerAgain(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.serve(t, "mod1", "1.0", "4K", "v1")
	_, err := f.install(t, "mod1", map[string]domain.FomodChoices{"src:mod1": answer("4K")})
	require.NoError(t, err)
	_, err = f.svc.SetModLock(ctx, "src", "mod1", "g1", "default", "")
	require.NoError(t, err)
	_, err = f.svc.SetModUpdatePolicy(ctx, "src", "mod1", "g1", "default", domain.UpdatePinned)
	require.NoError(t, err)
	f.write(t, "textures/generated.cache", "made")

	plan, err := f.svc.PlanReinstall(ctx, f.game, "default", "src", "mod1", core.ReinstallPlanOptions{Reset: true})
	require.NoError(t, err)
	assert.True(t, plan.AsksInstaller)
	assert.False(t, plan.FromCache, "the installer is read from the archive")
	assert.Contains(t, plan.Note, "asks its questions again")

	_, err = f.svc.ApplyReinstall(ctx, f.game, plan, core.ReinstallOptions{}, nil)
	var q *core.FomodChoicesRequiredError
	require.True(t, errors.As(err, &q), "got %v", err)
	require.Len(t, q.Mods, 1)
	assert.Equal(t, core.FomodReasonUnanswered, q.Mods[0].Reason, "asked as a first install is")
	assert.False(t, (domain.FomodChoices{Steps: q.Mods[0].Choices}).Equal(answer("4K")), "the old answer is not preselected")
	assert.Equal(t, "made", f.deployed(t, "textures/generated.cache"), "nothing set aside before the answer")
	assert.Equal(t, "4K-v1", f.deployed(t, "textures/t.dds"))

	res, err := f.svc.ApplyReinstall(ctx, f.game, plan, core.ReinstallOptions{Fomod: map[string]domain.FomodChoices{"src:mod1": answer("2K")}}, nil)
	require.NoError(t, err)
	assert.Equal(t, "2K-v1", f.deployed(t, "textures/t.dds"))
	assert.Empty(t, f.deployed(t, "textures/generated.cache"))
	require.NotNil(t, res.SetAside)
	assert.Len(t, res.SetAside.Files, 1)

	ref := f.ref(t, "default", "mod1")
	require.NotNil(t, ref)
	assert.Equal(t, "2K", ref.Fomod.Steps[0].Groups[0].Choices[0].Name)
	assert.True(t, ref.Locked, "the lock is kept")
	row, err := f.svc.GetInstalledMod(ctx, "src", "mod1", "g1", "default")
	require.NoError(t, err)
	assert.Equal(t, domain.UpdatePinned, row.UpdatePolicy, "the update policy is kept")
	assert.True(t, row.Enabled)
}

func TestReinstall_ResetReplaysACollectionsAnswers(t *testing.T) {
	f := installedCollectionMod(t)
	f.write(t, "textures/generated.cache", "made")
	plan, res, err := f.reinstall(t, "mod1", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	assert.False(t, plan.AsksInstaller, "the curator's answers are the first install's")
	assert.Equal(t, "4K-v1", f.deployed(t, "textures/t.dds"))
	assert.Empty(t, f.deployed(t, "textures/generated.cache"))
	require.NotNil(t, res.SetAside)
	assert.True(t, f.ref(t, "default", "mod1").FromCollection, "still the collection's")
}

func TestReinstall_KeepsTheLoadOrderPosition(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	for _, id := range []string{"a", "b", "c"} {
		f.servePlain(t, id, "1.0", "v1")
		_, err := f.install(t, id, nil)
		require.NoError(t, err)
	}
	row, err := f.svc.GetInstalledMod(ctx, "src", "b", "g1", "default")
	require.NoError(t, err)
	require.NoError(t, f.svc.GetGameCache(f.game).Delete(cacheKeyOf(row))) // the download path rewrites the ref

	_, _, err = f.reinstall(t, "b", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	p, err := f.svc.NewProfileManager().Get(ctx, "g1", "default")
	require.NoError(t, err)
	var order []string
	for _, r := range p.Mods {
		order = append(order, r.ModID)
	}
	assert.Equal(t, []string{"a", "b", "c"}, order)
}

func TestReinstall_UpdateAndResetInstallsTheNewVersion(t *testing.T) {
	f := newReinstallFixture(t)
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, "MyMod/settings.ini", "1.0's settings")
	f.servePlain(t, "mod2", "2.0", "v2")

	plan, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true, Update: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	assert.Equal(t, "2.0", plan.Version)
	require.NotNil(t, plan.Update)
	assert.Equal(t, "2.0", res.Version)
	assert.Equal(t, "1.0", res.FromVersion)
	assert.Equal(t, "ESP-v2", f.deployed(t, "MyMod/mod2.esp"))
	assert.Empty(t, f.deployed(t, "MyMod/settings.ini"))
	require.NotNil(t, res.SetAside)
	row, err := f.svc.GetInstalledMod(context.Background(), "src", "mod2", "g1", "default")
	require.NoError(t, err)
	assert.Equal(t, "2.0", row.Version)
	assert.Equal(t, "1.0", row.PreviousVersion, "the rollback target is the version before")
}

func TestReinstall_Refusals(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)

	_, err = f.svc.PlanReinstall(ctx, f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Reset: true, Update: true})
	assert.ErrorContains(t, err, "is up to date")
	_, err = f.svc.PlanReinstall(ctx, f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Update: true})
	assert.Error(t, err, "an update is only ever one that resets the installation here")

	_, err = f.svc.DisableMod(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	_, err = f.svc.PlanReinstall(ctx, f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Reset: true})
	assert.ErrorContains(t, err, "is disabled")
}

// A plan is a contract: the installed set moving refuses it.
func TestReinstall_StalePlanIsRefused(t *testing.T) {
	ctx := context.Background()
	f := newReinstallFixture(t)
	f.servePlain(t, "mod2", "1.0", "v1")
	f.servePlain(t, "mod3", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, "MyMod/settings.ini", "x")
	plan, err := f.svc.PlanReinstall(ctx, f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Reset: true})
	require.NoError(t, err)
	_, err = f.install(t, "mod3", nil)
	require.NoError(t, err)
	_, err = f.svc.ApplyReinstall(ctx, f.game, plan, core.ReinstallOptions{}, nil)
	assert.ErrorIs(t, err, core.ErrStalePlan)
	assert.Equal(t, "x", f.deployed(t, "MyMod/settings.ini"), "nothing set aside")
}

// installedWithLeftovers is a fixture whose mod2 1.0 is installed (two
// files, so an uninstall can be interrupted between them) and has made two
// files at runtime; 2.0 is served for the update path.
func installedWithLeftovers(t *testing.T) *fomodFixture {
	t.Helper()
	f := newReinstallFixture(t)
	f.mock.AddDownload("mod2", createTestZipBytes(t, map[string]string{"MyMod/mod2.esp": "ESP-v1", "MyMod/mod2.bsa": "BSA-v1"}))
	f.mock.AddMod("g1", &domain.Mod{ID: "mod2", SourceID: "src", Name: "Mod mod2", Version: "1.0", GameID: "g1"})
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, "MyMod/settings.ini", "made at runtime")
	f.write(t, "MyMod/cache/blob.bin", "cache")
	return f
}

// assertNothingSetAside: every leftover is where it was, the installed
// version's files too, and no set-aside is kept.
func (f *fomodFixture) assertNothingSetAside(t *testing.T) {
	t.Helper()
	assert.Equal(t, "made at runtime", f.deployed(t, "MyMod/settings.ini"))
	assert.Equal(t, "cache", f.deployed(t, "MyMod/cache/blob.bin"))
	assert.False(t, f.svc.HasSetAside("g1", "src", "mod2"), "the set-aside is gone with its files back")
	entries, _ := os.ReadDir(filepath.Join(f.svc.DataDirForTest(), "set-aside", "g1"))
	assert.Empty(t, entries)
}

// TestReinstall_AFailureAfterTheSetAsidePutsEveryFileBack (#689 review B1,
// B8): a reset installation that fails once the leftovers are moved - from the
// cache, by download, or as an update - puts every one back, with the
// mutation slot held from the set-aside through the undo.
func TestReinstall_AFailureAfterTheSetAsidePutsEveryFileBack(t *testing.T) {
	for _, tc := range []struct {
		name  string
		popts core.ReinstallPlanOptions
		setup func(t *testing.T, f *fomodFixture)
	}{
		{"from the cache", core.ReinstallPlanOptions{Reset: true}, nil},
		{"by download", core.ReinstallPlanOptions{Reset: true}, func(t *testing.T, f *fomodFixture) {
			row, err := f.svc.GetInstalledMod(context.Background(), "src", "mod2", "g1", "default")
			require.NoError(t, err)
			require.NoError(t, f.svc.GetGameCache(f.game).Delete(cacheKeyOf(row)))
		}},
		{"as an update", core.ReinstallPlanOptions{Reset: true, Update: true}, func(t *testing.T, f *fomodFixture) {
			f.mock.AddDownload("mod2", createTestZipBytes(t, map[string]string{"MyMod/mod2.esp": "ESP-v2"}))
			f.mock.AddMod("g1", &domain.Mod{ID: "mod2", SourceID: "src", Name: "Mod mod2", Version: "2.0", GameID: "g1"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := installedWithLeftovers(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			held := map[string]bool{}
			f.svc.SetResetInstallHookForTest(func(stage string) error {
				held[stage] = !f.svc.OpSlotFreeForTest()
				if stage == "set-aside" {
					assert.NoFileExists(t, filepath.Join(f.gameDir, "MyMod", "settings.ini"), "moved by now")
					return errors.New("injected failure")
				}
				return nil
			})
			_, res, err := f.reinstall(t, "mod2", tc.popts, core.ReinstallOptions{})
			require.ErrorContains(t, err, "injected failure")
			assert.Nil(t, res.SetAside, "nothing stays set aside")
			assert.Equal(t, map[string]bool{"set-aside": true, "undo": true}, held, "one op covers the set-aside and the undo")
			f.assertNothingSetAside(t)
			// The installed version's link stays (the download case removed
			// the cache entry it points into, so only the link is checked).
			_, err = os.Lstat(filepath.Join(f.gameDir, "MyMod", "mod2.esp"))
			assert.NoError(t, err, "the installed version stays")
		})
	}
}

// TestReinstall_CancelledAfterTheSetAsidePutsEveryFileBack (Ruling 16): a
// reset installation cancelled the moment its leftovers are moved - before the
// old version's files are replaced - ends with the leftovers back, the
// installed version and its records as they were, and nothing set aside.
func TestReinstall_CancelledAfterTheSetAsidePutsEveryFileBack(t *testing.T) {
	for _, tc := range []struct {
		name  string
		popts core.ReinstallPlanOptions
		setup func(t *testing.T, f *fomodFixture)
	}{
		{"from the cache", core.ReinstallPlanOptions{Reset: true}, nil},
		{"as an update", core.ReinstallPlanOptions{Reset: true, Update: true}, func(t *testing.T, f *fomodFixture) {
			f.mock.AddDownload("mod2", createTestZipBytes(t, map[string]string{"MyMod/mod2.esp": "ESP-v2"}))
			f.mock.AddMod("g1", &domain.Mod{ID: "mod2", SourceID: "src", Name: "Mod mod2", Version: "2.0", GameID: "g1"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := installedWithLeftovers(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", "mod2", tc.popts)
			require.NoError(t, err)
			require.Len(t, plan.SetAside.Files, 2)

			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			f.svc.SetResetInstallHookForTest(func(stage string) error {
				if stage == "set-aside" {
					cancel()
				}
				return nil
			})
			res, err := f.svc.ApplyReinstall(ctx, f.game, plan, core.ReinstallOptions{}, nil)
			require.Error(t, err)
			assert.ErrorIs(t, err, context.Canceled)
			assert.Nil(t, res.SetAside)
			f.assertNothingSetAside(t)
			assert.Equal(t, "ESP-v1", f.deployed(t, "MyMod/mod2.esp"))
			rows, err := f.svc.GetDeployedFilesForMod(context.Background(), "g1", "default", "src", "mod2")
			require.NoError(t, err)
			assert.ElementsMatch(t, []string{"MyMod/mod2.esp", "MyMod/mod2.bsa"}, rows)
			row, err := f.svc.GetInstalledMod(context.Background(), "src", "mod2", "g1", "default")
			require.NoError(t, err)
			assert.Equal(t, "1.0", row.Version)
		})
	}
}

// TestReinstall_AFailureAfterTheNewInstallReportsTheSetAside (#689 review
// B4): once the new version is in place the leftovers stay set aside, so an
// error after that point still says where they are and how to put them
// back - in the error itself, its details, and the result.
func TestReinstall_AFailureAfterTheNewInstallReportsTheSetAside(t *testing.T) {
	f := installedWithLeftovers(t)
	f.svc.SetResetInstallHookForTest(func(stage string) error {
		if stage == "committed" {
			return errors.New("injected late failure")
		}
		return nil
	})
	_, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.ErrorContains(t, err, "injected late failure")
	var kept *core.SetAsideKeptError
	require.ErrorAs(t, err, &kept)
	require.NotNil(t, kept.SetAside)
	assert.Equal(t, kept.SetAside, res.SetAside)
	assert.Contains(t, err.Error(), kept.SetAside.Dir)
	assert.Contains(t, err.Error(), "`lmm mod restore-set-aside mod2`")
	assert.Equal(t, kept.SetAside, kept.Details())
	assert.True(t, f.svc.HasSetAside("g1", "src", "mod2"))
	assert.Empty(t, f.deployed(t, "MyMod/settings.ini"))
}

// TestReinstall_ResetSetsAsideAFileTheUserEdited (#689 review B5): a reset
// installation puts the mod's own copy of a file changed outside lmm back - a
// copy whose content changed, or a link replaced by a file - and sets the
// changed one aside, reason "edited". A plain reinstall keeps #466's
// behaviour: the user's file stays.
func TestReinstall_ResetSetsAsideAFileTheUserEdited(t *testing.T) {
	for _, method := range []domain.LinkMethod{domain.LinkCopy, domain.LinkSymlink, domain.LinkHardlink} {
		t.Run(method.String(), func(t *testing.T) {
			f := newReinstallFixture(t)
			f.game.LinkMethod = method
			require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
			f.servePlain(t, "mod2", "1.0", "v1")
			_, err := f.install(t, "mod2", nil)
			require.NoError(t, err)
			esp := filepath.Join(f.gameDir, "MyMod", "mod2.esp")
			require.NoError(t, os.Remove(esp)) // a new file, so a hard link's cache stays the mod's
			f.write(t, "MyMod/mod2.esp", "my edit")

			_, _, err = f.reinstall(t, "mod2", core.ReinstallPlanOptions{}, core.ReinstallOptions{})
			require.NoError(t, err)
			assert.Equal(t, "my edit", f.deployed(t, "MyMod/mod2.esp"), "a plain reinstall keeps the user's file (#466)")

			plan, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
			require.NoError(t, err)
			require.Len(t, plan.SetAside.Files, 1)
			assert.Equal(t, core.Leftover{Path: "MyMod/mod2.esp", Size: int64(len("my edit")), Reason: core.LeftoverEdited}, plan.SetAside.Files[0])
			assert.Contains(t, plan.Note, "1 file you changed")
			assert.Equal(t, "ESP-v1", f.deployed(t, "MyMod/mod2.esp"), "the mod's own copy")
			require.NotNil(t, res.SetAside)
			kept, err := os.ReadFile(filepath.Join(res.SetAside.Dir, "mod_path", "MyMod", "mod2.esp"))
			require.NoError(t, err)
			assert.Equal(t, "my edit", string(kept))
			rows, err := f.svc.GetDeployedFilesForMod(context.Background(), "g1", "default", "src", "mod2")
			require.NoError(t, err)
			assert.Equal(t, []string{"MyMod/mod2.esp"}, rows, "recorded as lmm's again")
		})
	}
}

// TestReinstall_ResetReplaysTheCollectionsOwnAnswers (#689 review B6): a
// reset installation of a mod a collection installed answers its installer as
// the collection's first install did - the curator's answers, read back
// from the collection's recipe - not the answers the user recorded since.
func TestReinstall_ResetReplaysTheCollectionsOwnAnswers(t *testing.T) {
	ctx := context.Background()
	f := newPhasedFixture(t, phasedRecipe)
	_, err := f.apply(t, nil)
	require.NoError(t, err)
	live, err := f.svc.NewProfileManager().GetDefault(ctx, f.game.ID)
	require.NoError(t, err)
	require.Equal(t, "Phased", live.Name, "the import made the collection's profile the game's")
	tex := filepath.Join(f.game.ModPath, "textures", "t.dds")
	got, err := os.ReadFile(tex)
	require.NoError(t, err)
	require.Equal(t, "4K", string(got), "the curator chose 4K")

	// The recorded answers drift from the curator's - here by hand; a
	// reconfigure would make the entry the user's (#666), which then asks.
	p, err := config.LoadProfile(f.svc.ConfigDir(), "skyrim", "Phased")
	require.NoError(t, err)
	ref := p.FindRef("nexusmods", "11")
	ref.Fomod.Steps[0].Groups[0].Choices[0].Name = "2K"
	require.NoError(t, config.SaveProfile(f.svc.ConfigDir(), p))
	require.True(t, f.installerRef(t).FromCollection)

	plan, err := f.svc.PlanReinstall(ctx, f.game, "Phased", "nexusmods", "11", core.ReinstallPlanOptions{Reset: true})
	require.NoError(t, err)
	assert.False(t, plan.AsksInstaller)
	assert.Contains(t, plan.Note, "the answers collection Phased installed it with")
	_, err = f.svc.ApplyReinstall(ctx, f.game, plan, core.ReinstallOptions{}, nil)
	require.NoError(t, err)
	got, err = os.ReadFile(tex)
	require.NoError(t, err)
	assert.Equal(t, "4K", string(got), "the collection's own answer, not the one recorded since")
	assert.Equal(t, "4K", f.installerRef(t).Fomod.Steps[0].Groups[0].Choices[0].Name)
}

// TestModDetail_SaysASetAsideIsKeptForAModNoLongerInstalled (#689 review
// C1): the set-aside outlives the mod, and so does the detail's word for
// it - the web UI's mod page offers the restore from it.
func TestModDetail_SaysASetAsideIsKeptForAModNoLongerInstalled(t *testing.T) {
	ctx := context.Background()
	f := installedWithLeftovers(t)
	_, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	require.NotNil(t, res.SetAside)
	detail, err := f.svc.ModDetail(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	assert.True(t, detail.HasSetAside)

	_, err = f.svc.UninstallMod(ctx, f.game, "default", "src", "mod2", core.UninstallOptions{})
	require.NoError(t, err)
	detail, err = f.svc.ModDetail(ctx, f.game, "default", "src", "mod2")
	require.NoError(t, err)
	assert.Nil(t, detail.Installed)
	assert.True(t, detail.HasSetAside, "the set-aside is still there to restore")
}

// #689 re-review 2: a reset installation that fails after its Replace placed
// the mod's own copy over the path of a file the user edited - from the
// cache, by download, or as an update - puts the edited copy back over
// lmm's, as it was before. Nothing stays set aside.
func TestReinstall_AFailureAfterTheReplacePutsTheEditedFileBack(t *testing.T) {
	for _, tc := range []struct {
		name  string
		popts core.ReinstallPlanOptions
		setup func(t *testing.T, f *fomodFixture)
	}{
		{"from the cache", core.ReinstallPlanOptions{Reset: true}, nil},
		{"by download", core.ReinstallPlanOptions{Reset: true}, func(t *testing.T, f *fomodFixture) {
			row, err := f.svc.GetInstalledMod(context.Background(), "src", "mod2", "g1", "default")
			require.NoError(t, err)
			require.NoError(t, f.svc.GetGameCache(f.game).Delete(cacheKeyOf(row)))
		}},
		{"as an update", core.ReinstallPlanOptions{Reset: true, Update: true}, func(t *testing.T, f *fomodFixture) {
			f.servePlain(t, "mod2", "2.0", "v2")
		}},
	} {
		for _, method := range []domain.LinkMethod{domain.LinkCopy, domain.LinkSymlink, domain.LinkHardlink} {
			t.Run(tc.name+"/"+method.String(), func(t *testing.T) {
				f := newReinstallFixture(t)
				f.game.LinkMethod, f.game.LinkMethodExplicit = method, true
				require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
				f.servePlain(t, "mod2", "1.0", "v1")
				_, err := f.install(t, "mod2", nil)
				require.NoError(t, err)
				esp := filepath.Join(f.gameDir, "MyMod", "mod2.esp")
				require.NoError(t, os.Remove(esp)) // a new file, so a hard link's cache stays the mod's
				f.write(t, "MyMod/mod2.esp", "my edit")
				if tc.setup != nil {
					tc.setup(t, f)
				}
				plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", "mod2", tc.popts)
				require.NoError(t, err)
				require.Len(t, plan.SetAside.Files, 1)

				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				placed := false
				f.svc.SetAfterDeployLinkForTest(func(file string) {
					if file == "MyMod/mod2.esp" {
						placed = true
						cancel()
					}
				})
				t.Cleanup(func() { f.svc.SetAfterDeployLinkForTest(nil) })
				res, err := f.svc.ApplyReinstall(ctx, f.game, plan, core.ReinstallOptions{}, nil)
				require.Error(t, err)
				require.True(t, placed, "the Replace placed the mod's copy before it failed")
				assert.NotErrorAs(t, err, new(*core.SetAsideKeptError), "nothing stays set aside: %v", err)
				assert.Nil(t, res.SetAside)
				info, lerr := os.Lstat(esp)
				require.NoError(t, lerr)
				assert.True(t, info.Mode().IsRegular(), "the user's own file, not lmm's link")
				assert.Equal(t, "my edit", f.deployed(t, "MyMod/mod2.esp"), "the user's edit is back")
				assert.False(t, f.svc.HasSetAside("g1", "src", "mod2"))
			})
		}
	}
}

// #689 re-review 2: the undo puts an edited file back over lmm's own copy
// only - never over anything else at its path.
func TestReinstall_TheUndoNeverPutsAnEditOverAFileLmmDidNotDeploy(t *testing.T) {
	f := newReinstallFixture(t)
	f.game.LinkMethod, f.game.LinkMethodExplicit = domain.LinkCopy, true
	require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	f.write(t, "MyMod/mod2.esp", "my edit")
	plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Reset: true})
	require.NoError(t, err)
	require.Len(t, plan.SetAside.Files, 1)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f.svc.SetAfterDeployLinkForTest(func(file string) {
		if file == "MyMod/mod2.esp" {
			cancel()
		}
	})
	t.Cleanup(func() { f.svc.SetAfterDeployLinkForTest(nil) })
	f.svc.SetResetInstallHookForTest(func(stage string) error {
		if stage == "undo" {
			// Something else is at the path by the time the undo runs.
			esp := filepath.Join(f.gameDir, "MyMod", "mod2.esp")
			_ = os.Remove(esp)
			writeStock(t, esp, "another program wrote this")
		}
		return nil
	})
	res, err := f.svc.ApplyReinstall(ctx, f.game, plan, core.ReinstallOptions{}, nil)
	var kept *core.SetAsideKeptError
	require.ErrorAs(t, err, &kept, "the edit stays set aside")
	require.NotNil(t, res.SetAside)
	assert.Equal(t, "another program wrote this", f.deployed(t, "MyMod/mod2.esp"))
	stored, err := os.ReadFile(filepath.Join(res.SetAside.Dir, "mod_path", "MyMod", "mod2.esp"))
	require.NoError(t, err)
	assert.Equal(t, "my edit", string(stored))
}

// #689 re-review 3: a hard-linked file edited in place changes the mod's
// cached copy too, so the cache cannot reset it. A reset installation checks
// the cache against what lmm recorded, downloads the mod again when it
// differs, and says so - and the edit is set aside, the mod's own copy in
// its place.
func TestReinstall_ResetDownloadsAgainWhenAnEditChangedTheCache(t *testing.T) {
	f := newReinstallFixture(t)
	f.game.LinkMethod, f.game.LinkMethodExplicit = domain.LinkHardlink, true
	require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	esp := filepath.Join(f.gameDir, "MyMod", "mod2.esp")
	require.NoError(t, os.WriteFile(esp, []byte("edited in place"), 0o644)) // through the hard link
	row, err := f.svc.GetInstalledMod(context.Background(), "src", "mod2", "g1", "default")
	require.NoError(t, err)
	cached, err := os.ReadFile(f.svc.GetGameCache(f.game).GetFilePath(cacheKeyOf(row), "MyMod/mod2.esp"))
	require.NoError(t, err)
	require.Equal(t, "edited in place", string(cached), "the edit changed the cache entry too")
	downloads := f.mock.DownloadCount()

	plan, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	assert.False(t, plan.FromCache, "the cache is not the mod's own copy any more")
	assert.True(t, plan.Reacquires)
	assert.Contains(t, plan.Note, "downloads it again")
	assert.Greater(t, f.mock.DownloadCount(), downloads)
	assert.Equal(t, "ESP-v1", f.deployed(t, "MyMod/mod2.esp"), "the mod's own copy, really")
	require.NotNil(t, res.SetAside)
	kept, err := os.ReadFile(filepath.Join(res.SetAside.Dir, "mod_path", "MyMod", "mod2.esp"))
	require.NoError(t, err)
	assert.Equal(t, "edited in place", string(kept))
}

// #689 re-review 3: with no checksum recorded, a hard-link deployment's
// cache cannot be proven the mod's own copy: a reset installation downloads.
func TestReinstall_ResetDownloadsAgainForAHardLinkWithNoRecordedChecksums(t *testing.T) {
	f := newReinstallFixture(t)
	f.game.LinkMethod, f.game.LinkMethodExplicit = domain.LinkHardlink, true
	require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	require.NoError(t, f.svc.ExecForTest(context.Background(), `UPDATE deployed_files SET checksum = NULL, size = NULL, mtime = NULL, ctime = NULL`))

	plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Reset: true})
	require.NoError(t, err)
	assert.False(t, plan.FromCache)
	assert.True(t, plan.Reacquires)

	plain, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", "mod2", core.ReinstallPlanOptions{})
	require.NoError(t, err)
	assert.True(t, plain.FromCache, "a plain reinstall claims no reset, and keeps the cache")
	assert.False(t, plain.Reacquires)
}

// freeAccountSource is updatingSource for an account the source refuses
// downloads to (#601), once refuse is set; tier, when set, is what it
// reports the account as.
type freeAccountSource struct {
	*updatingSource
	refuse bool
	tier   source.Tier
}

func (s *freeAccountSource) GetDownloadURL(ctx context.Context, mod *domain.Mod, fileID string) (string, error) {
	if s.refuse {
		return "", &source.AccountRestrictedError{Reason: "downloads through the API need a Premium account"}
	}
	return s.updatingSource.GetDownloadURL(ctx, mod, fileID)
}

func (s *freeAccountSource) AccountTier(context.Context) (source.Tier, error) {
	if s.tier == "" {
		return "", errors.New("not known")
	}
	return s.tier, nil
}

// newFreeAccountFixture is newReinstallFixture over a freeAccountSource.
func newFreeAccountFixture(t *testing.T) (*fomodFixture, *freeAccountSource) {
	t.Helper()
	svc := newFlowsTestService(t)
	gameDir := t.TempDir()
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: gameDir, LinkMethod: domain.LinkSymlink, LinkMethodExplicit: true}
	require.NoError(t, svc.SaveGame(context.Background(), game))
	mock := &perModFileSource{mockSourceWithDownloads: newMockSourceWithDownloads("src")}
	t.Cleanup(mock.Close)
	src := &freeAccountSource{updatingSource: &updatingSource{perModFileSource: mock}}
	svc.RegisterSource(src)
	return &fomodFixture{svc: svc, game: game, gameDir: gameDir, mock: mock}, src
}

// symlinkedAndEditedThroughTheLink installs mod2 by symlink, then edits
// its esp through the link - which edits lmm's cached copy.
func symlinkedAndEditedThroughTheLink(t *testing.T, f *fomodFixture) {
	t.Helper()
	f.game.LinkMethod, f.game.LinkMethodExplicit = domain.LinkSymlink, true
	require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
	f.servePlain(t, "mod2", "1.0", "v1")
	_, err := f.install(t, "mod2", nil)
	require.NoError(t, err)
	esp := filepath.Join(f.gameDir, "MyMod", "mod2.esp")
	info, err := os.Lstat(esp)
	require.NoError(t, err)
	require.Equal(t, os.ModeSymlink, info.Mode().Type())
	require.NoError(t, os.WriteFile(esp, []byte("my edit"), 0o644))
}

const unverifiedSentence = "lmm couldn't confirm its copy of Mod mod2's files is unmodified, so files you edited may come back as edited."

// #689 ruling: a reset installation's files come from a copy lmm can prove
// pristine. A symlink deployment records no checksum, so nothing proves
// the cache unedited - an edit through the link changed it - and the
// reset installation downloads. The edited copy is set aside, the download's
// in its place.
func TestReinstall_ResetDownloadsASymlinkedModEditedThroughItsLink(t *testing.T) {
	f := newReinstallFixture(t)
	symlinkedAndEditedThroughTheLink(t, f)
	downloads := f.mock.DownloadCount()

	plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Reset: true})
	require.NoError(t, err)
	assert.False(t, plan.FromCache)
	assert.True(t, plan.Reacquires, "the download decision is in the plan")
	assert.Empty(t, plan.CacheUnverified)
	assert.Contains(t, plan.Note, "downloads it again")
	// #689 final review: an edit through a link is found only at apply,
	// after the download, so the plan's set-aside count cannot show it -
	// the plan says it is kept.
	assert.Empty(t, plan.SetAside.Files)
	assert.Contains(t, plan.Note, "Files you edited through lmm's links are kept as copies in the set-aside.")
	res, err := f.svc.ApplyReinstall(context.Background(), f.game, plan, core.ReinstallOptions{}, nil)
	require.NoError(t, err)
	assert.Greater(t, f.mock.DownloadCount(), downloads)
	assert.Equal(t, "ESP-v1", f.deployed(t, "MyMod/mod2.esp"), "the source's own copy")
	require.NotNil(t, res.SetAside, "the edit is kept")
	require.Len(t, res.SetAside.Files, 1)
	assert.Equal(t, core.LeftoverEdited, res.SetAside.Files[0].Reason)
	kept, err := os.ReadFile(filepath.Join(res.SetAside.Dir, "mod_path", "MyMod", "mod2.esp"))
	require.NoError(t, err)
	assert.Equal(t, "my edit", string(kept))
	assert.Empty(t, res.CacheUnverified)
}

// #689 ruling: a cache that verifies against the checksums lmm recorded
// is the mod's own copy, and a reset installation uses it.
func TestReinstall_ResetUsesACacheThatVerifies(t *testing.T) {
	for _, method := range []domain.LinkMethod{domain.LinkCopy, domain.LinkHardlink} {
		t.Run(method.String(), func(t *testing.T) {
			f := newReinstallFixture(t)
			f.game.LinkMethod, f.game.LinkMethodExplicit = method, true
			require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
			f.servePlain(t, "mod2", "1.0", "v1")
			_, err := f.install(t, "mod2", nil)
			require.NoError(t, err)
			downloads := f.mock.DownloadCount()

			plan, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
			require.NoError(t, err)
			assert.True(t, plan.FromCache)
			assert.False(t, plan.Reacquires)
			assert.Empty(t, plan.CacheUnverified)
			assert.Equal(t, downloads, f.mock.DownloadCount(), "nothing downloaded")
			assert.Empty(t, res.CacheUnverified)
		})
	}
}

// #689 ruling: a source that refuses the download - a free account - does
// not stop a reset installation: it goes on from the cache and says plainly
// that an edit may come back. Known up front (the account's tier), the
// plan says it; found at the download, the result does.
func TestReinstall_ResetGoesOnFromTheCacheWhenTheSourceRefusesTheDownload(t *testing.T) {
	t.Run("found at the download", func(t *testing.T) {
		f, src := newFreeAccountFixture(t)
		symlinkedAndEditedThroughTheLink(t, f)
		plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Reset: true})
		require.NoError(t, err)
		require.True(t, plan.Reacquires)
		src.refuse = true

		res, err := f.svc.ApplyReinstall(context.Background(), f.game, plan, core.ReinstallOptions{}, nil)
		require.NoError(t, err)
		assert.True(t, res.FromCache)
		assert.Contains(t, res.CacheUnverified, unverifiedSentence)
		assert.Contains(t, res.CacheUnverified, "Premium")
		assert.Equal(t, "my edit", f.deployed(t, "MyMod/mod2.esp"), "no claim of a reset that did not happen")
	})
	t.Run("its events read as the fallback", func(t *testing.T) {
		// #689 final review: a job that succeeds through the fallback
		// never shows the download's failure - the fallback notice
		// stands in for it.
		f, src := newFreeAccountFixture(t)
		symlinkedAndEditedThroughTheLink(t, f)
		plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Reset: true})
		require.NoError(t, err)
		src.refuse = true
		var phases []string
		var fallback string
		res, err := f.svc.ApplyReinstall(context.Background(), f.game, plan, core.ReinstallOptions{}, func(e core.Event) {
			if fe, ok := e.(core.FlowEvent); ok {
				phases = append(phases, fe.FlowPhase().String())
				if me, ok := e.(core.ModEvent); ok && me.Phase == core.InstallCacheFallback {
					fallback = me.Detail
				}
			}
		})
		require.NoError(t, err)
		assert.NotContains(t, phases, core.InstallDownloadFailed.String())
		assert.NotContains(t, phases, core.InstallDownloadDone.String(), "nothing was downloaded")
		assert.Contains(t, phases, core.InstallCacheFallback.String())
		assert.Equal(t, res.CacheUnverified, fallback)
	})
	t.Run("a failure with no fallback still reports the download", func(t *testing.T) {
		f, src := newFreeAccountFixture(t)
		symlinkedAndEditedThroughTheLink(t, f)
		plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "src", "mod2", core.ReinstallPlanOptions{Reset: true})
		require.NoError(t, err)
		src.refuse = true
		row, err := f.svc.GetInstalledMod(context.Background(), "src", "mod2", f.game.ID, "default")
		require.NoError(t, err)
		require.NoError(t, f.svc.GetGameCache(f.game).Delete(cacheKeyOf(row)), "nothing to fall back on")
		var phases []string
		_, err = f.svc.ApplyReinstall(context.Background(), f.game, plan, core.ReinstallOptions{}, func(e core.Event) {
			if fe, ok := e.(core.FlowEvent); ok {
				phases = append(phases, fe.FlowPhase().String())
			}
		})
		require.Error(t, err)
		assert.Contains(t, phases, core.InstallDownloadFailed.String())
		assert.NotContains(t, phases, core.InstallCacheFallback.String())
	})
	t.Run("known up front", func(t *testing.T) {
		f, src := newFreeAccountFixture(t)
		symlinkedAndEditedThroughTheLink(t, f)
		src.refuse, src.tier = true, source.TierFree
		downloads := f.mock.DownloadCount()

		plan, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
		require.NoError(t, err)
		assert.True(t, plan.FromCache)
		assert.False(t, plan.Reacquires)
		assert.Contains(t, plan.CacheUnverified, unverifiedSentence)
		assert.Contains(t, plan.Note, unverifiedSentence)
		assert.Contains(t, res.CacheUnverified, unverifiedSentence)
		assert.Equal(t, downloads, f.mock.DownloadCount())
	})
}

// #689 final review: a mod lmm already recorded as manual-download-only
// (#543) is never downloaded through the API, so the plan says the files
// come from the cache, with the unverified statement - not a download
// that apply would only fall back from.
func TestReinstall_ResetOfAManualOnlyModPlansTheCache(t *testing.T) {
	f := newReinstallFixture(t)
	symlinkedAndEditedThroughTheLink(t, f)
	f.svc.RecordManualOnlyForTest(context.Background(), f.game.ID, "src", "mod2")
	downloads := f.mock.DownloadCount()

	plan, res, err := f.reinstall(t, "mod2", core.ReinstallPlanOptions{Reset: true}, core.ReinstallOptions{})
	require.NoError(t, err)
	assert.True(t, plan.FromCache)
	assert.False(t, plan.Reacquires)
	assert.Contains(t, plan.CacheUnverified, unverifiedSentence)
	assert.Contains(t, plan.CacheUnverified, "by hand")
	assert.Contains(t, plan.Note, plan.CacheUnverified)
	assert.Equal(t, plan.CacheUnverified, res.CacheUnverified)
	assert.Equal(t, downloads, f.mock.DownloadCount(), "no download was tried")
}

// #689 ruling: a mod imported from an archive on disk cannot be
// downloaded again. Its reset goes on from the cache, saying so -
// and naming the files when lmm knows they changed.
func TestReinstall_ResetOfALocalModGoesOnFromTheCacheSayingSo(t *testing.T) {
	for _, method := range []domain.LinkMethod{domain.LinkSymlink, domain.LinkHardlink} {
		t.Run(method.String(), func(t *testing.T) {
			ctx := context.Background()
			svc := newFlowsTestService(t)
			game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: method, LinkMethodExplicit: true}
			require.NoError(t, svc.SaveGame(ctx, game))
			seedNamedInstalledMod(t, svc, game, domain.SourceLocal, "mine", "Mine", "1.0", true, map[string][]byte{"Mine/mine.esp": []byte("ESP")})
			seedProfileWithMod(t, svc, game.ID, "default", domain.SourceLocal, "mine", "1.0")
			_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "Mine", "mine.esp"), []byte("edited in place"), 0o644))

			plan, err := svc.PlanReinstall(ctx, game, "default", domain.SourceLocal, "mine", core.ReinstallPlanOptions{Reset: true})
			require.NoError(t, err)
			assert.True(t, plan.FromCache)
			assert.False(t, plan.Reacquires)
			assert.Contains(t, plan.Note, plan.CacheUnverified)
			if method == domain.LinkHardlink {
				assert.Contains(t, plan.CacheUnverified, "Mine/mine.esp", "a known change names the file")
			} else {
				assert.Contains(t, plan.CacheUnverified, "lmm couldn't confirm its copy of Mine's files is unmodified, so files you edited may come back as edited.")
			}
			res, err := svc.ApplyReinstall(ctx, game, plan, core.ReinstallOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, plan.CacheUnverified, res.CacheUnverified)
		})
	}
}

// #689 review: a file the profile overrides (#630) records the override's
// fingerprint, never the cache's, so it is no proof the cache changed -
// the override goes back on after the install anyway.
func TestReinstall_ResetDoesNotTakeAnOverrideForAnEdit(t *testing.T) {
	for _, method := range []domain.LinkMethod{domain.LinkCopy, domain.LinkHardlink, domain.LinkSymlink} {
		t.Run(method.String(), func(t *testing.T) {
			f := overriddenFixture(t, method)
			f.deploy(t, "default", core.DeployOptions{})
			require.Equal(t, "tweaked\n", readLive(t, f.iniPath()))

			plan, err := f.svc.PlanReinstall(context.Background(), f.game, "default", "local", "k", core.ReinstallPlanOptions{Reset: true})
			require.NoError(t, err)
			assert.True(t, plan.FromCache)
			assert.NotContains(t, plan.CacheUnverified, "k.ini", "the override is not an edit")
			if method != domain.LinkSymlink {
				assert.Empty(t, plan.CacheUnverified, "every other file verifies")
			}
			_, err = f.svc.ApplyReinstall(context.Background(), f.game, plan, core.ReinstallOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, "tweaked\n", readLive(t, f.iniPath()), "the override is back")
		})
	}
}

// #689 review: a path another game sharing the directory holds records
// that game's fingerprint (#445), which says nothing about this mod's
// cache.
func TestReinstall_ResetDoesNotTakeAnotherGamesFileForAnEdit(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	dir := t.TempDir()
	g1 := &domain.Game{ID: "g1", Name: "One", ModPath: dir, LinkMethod: domain.LinkCopy, LinkMethodExplicit: true}
	g2 := &domain.Game{ID: "g2", Name: "Two", ModPath: dir, LinkMethod: domain.LinkCopy, LinkMethodExplicit: true}
	require.NoError(t, svc.SaveGame(ctx, g1))
	require.NoError(t, svc.SaveGame(ctx, g2))
	seedNamedInstalledMod(t, svc, g2, "src", "c", "C", "1.0", true, map[string][]byte{"MyMod/x.esp": []byte("C")})
	seedProfileWithMod(t, svc, "g2", "default", "src", "c", "1.0")
	_, err := svc.DeployProfile(ctx, g2, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	seedNamedInstalledMod(t, svc, g1, domain.SourceLocal, "a", "A", "1.0", true, map[string][]byte{"MyMod/x.esp": []byte("A"), "MyMod/a.esp": []byte("A")})
	seedProfileWithMod(t, svc, "g1", "default", domain.SourceLocal, "a", "1.0")
	_, err = svc.DeployProfile(ctx, g1, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)

	plan, err := svc.PlanReinstall(ctx, g1, "default", domain.SourceLocal, "a", core.ReinstallPlanOptions{Reset: true})
	require.NoError(t, err)
	assert.True(t, plan.FromCache)
	assert.Empty(t, plan.CacheUnverified, "x.esp is g2's file; a.esp verifies")
}
