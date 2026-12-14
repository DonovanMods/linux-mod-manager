package core_test

// #689: attribution - which files lmm did not deploy are an installed mod's
// own. A directory's deploy-time baseline decides in a directory only that
// mod deploys into; an adapter's naming convention may claim one in a
// shared directory; everything else is never attributed.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/bethesda"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/cyberpunk2077"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/modtypes"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/clrmeta/clrmetatest"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source/steam"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// leftoverGame deploys mod a (and b, when bFiles is non-nil) into a fresh
// game with the given link method.
func leftoverGame(t *testing.T, method domain.LinkMethod, aFiles, bFiles map[string][]byte) (*core.Service, *domain.Game) {
	t.Helper()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: method, LinkMethodExplicit: true}
	require.NoError(t, svc.SaveGame(context.Background(), game))
	deployMods(t, svc, game, aFiles, bFiles)
	return svc, game
}

func deployMods(t *testing.T, svc *core.Service, game *domain.Game, aFiles, bFiles map[string][]byte) {
	t.Helper()
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, aFiles)
	seedProfileWithMod(t, svc, game.ID, "default", "src", "a", "1.0")
	if bFiles != nil {
		seedNamedInstalledMod(t, svc, game, "src", "b", "B", "1.0", true, bFiles)
		seedProfileWithMod(t, svc, game.ID, "default", "src", "b", "1.0")
	}
	_, err := svc.DeployProfile(context.Background(), game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
}

func leftoverPaths(t *testing.T, svc *core.Service, game *domain.Game, modID string) (map[string]string, *core.LeftoverReport) {
	t.Helper()
	report, err := svc.AttributeLeftovers(context.Background(), game, "default", "src", modID)
	require.NoError(t, err)
	out := map[string]string{}
	for _, f := range report.Files {
		out[f.String()] = f.Reason
	}
	return out, report
}

// A directory lmm created for the mod is the mod's: whatever appears in it
// that no record names is a leftover of the mod - with every link method.
func TestAttributeLeftovers_ADirectoryLmmCreatedForTheModIsItsOwn(t *testing.T) {
	for _, method := range linkMethods() {
		t.Run(method.String(), func(t *testing.T) {
			svc, game := leftoverGame(t, method, map[string][]byte{"MyMod/sub/a.esp": []byte("A")}, nil)
			writeStock(t, filepath.Join(game.ModPath, "MyMod", "settings.ini"), "made at runtime")
			writeStock(t, filepath.Join(game.ModPath, "MyMod", "sub", "log.txt"), "made at runtime")

			got, report := leftoverPaths(t, svc, game, "a")
			assert.Equal(t, map[string]string{
				"MyMod/settings.ini": core.LeftoverByBaseline,
				"MyMod/sub/log.txt":  core.LeftoverByBaseline,
			}, got, "a folder above the mod's files that lmm made for it is the mod's too")
			assert.Empty(t, report.Note, "every directory is tracked")
			require.Len(t, report.Files, 2)
			assert.Equal(t, int64(len("made at runtime")), report.Files[0].Size)
		})
	}
}

// #689 review A1, the reviewer's case: a stock bin/x64 the mod deploys a
// DLL into. A game patch's new library and the user's own plugin appear
// there after lmm's baseline - new since it, and still not the mod's.
// Nothing in a directory lmm did not create is attributed by baseline.
func TestAttributeLeftovers_AStockDirectoryAttributesNothing(t *testing.T) {
	for _, method := range linkMethods() {
		t.Run(method.String(), func(t *testing.T) {
			svc := newFlowsTestService(t)
			game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: method, LinkMethodExplicit: true}
			require.NoError(t, svc.SaveGame(context.Background(), game))
			writeStock(t, filepath.Join(game.ModPath, "bin", "x64", "Cyberpunk2077.exe"), "the game")
			deployMods(t, svc, game, map[string][]byte{"bin/x64/version.dll": []byte("cet")}, nil)
			writeStock(t, filepath.Join(game.ModPath, "bin", "x64", "NewGameLib.dll"), "a game patch added this")
			writeStock(t, filepath.Join(game.ModPath, "bin", "x64", "manual-mod.asi"), "the user added this")
			writeStock(t, filepath.Join(game.ModPath, "bin", "x64", "plugins", "made.log"), "?")

			got, report := leftoverPaths(t, svc, game, "a")
			assert.Empty(t, got, "new since the baseline is no proof the mod made a file")
			assert.Empty(t, report.Note, "the directory is tracked; it is just not the mod's")
		})
	}
}

// A directory lmm created for one mod is never another's, and a directory
// another mod deploys anywhere under is nobody's.
func TestAttributeLeftovers_ADirectoryCreatedForAnotherModIsNotThisOnes(t *testing.T) {
	ctx := context.Background()
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	seedNamedInstalledMod(t, svc, game, "src", "b", "B", "1.0", true, map[string][]byte{
		"MyMod/b.esp": []byte("B"), "MyMod/Patch/b.esp": []byte("B"),
	})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "b", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "who.ini"), "?")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "Patch", "b.log"), "b's")

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got, "b deploys under MyMod, so nothing there is a's alone")
	got, _ = leftoverPaths(t, svc, game, "b")
	assert.Equal(t, map[string]string{"MyMod/Patch/b.log": core.LeftoverByBaseline}, got,
		"MyMod was made for a; MyMod/Patch was made for b, and only b deploys under it")
}

// A directory whose creator was removed while it survived attributes
// nothing to anyone - not to the next mod deploying into it, and not to
// the creator installed again.
func TestAttributeLeftovers_ADirectoryWhoseCreatorWasRemovedIsNobodys(t *testing.T) {
	for _, next := range []string{"b", "a"} {
		t.Run("then "+next+" deploys there", func(t *testing.T) {
			ctx := context.Background()
			svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
			writeStock(t, filepath.Join(game.ModPath, "MyMod", "keeps-the-folder.ini"), "a's")
			_, err := svc.UninstallMod(ctx, game, "default", "src", "a", core.UninstallOptions{})
			require.NoError(t, err)
			require.DirExists(t, filepath.Join(game.ModPath, "MyMod"))

			seedNamedInstalledMod(t, svc, game, "src", next, "Next", "1.0", true, map[string][]byte{"MyMod/" + next + ".esp": []byte("N")})
			seedProfileWithMod(t, svc, game.ID, "default", "src", next, "1.0")
			_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			writeStock(t, filepath.Join(game.ModPath, "MyMod", "new.ini"), "?")

			got, _ := leftoverPaths(t, svc, game, next)
			assert.Empty(t, got)
		})
	}
}

// #689 review A4: a directory lmm created for another profile's mod never
// attributes to the active profile's mod that deploys into it.
func TestAttributeLeftovers_AnotherProfilesModsDirectoryIsNotTheActiveOnes(t *testing.T) {
	ctx := context.Background()
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	// a's runtime file keeps its folder through the switch.
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "a-settings.ini"), "a's")

	files := map[string][]byte{"MyMod/b.esp": []byte("B")}
	gameCache := svc.GetGameCache(game)
	for p, content := range files {
		require.NoError(t, gameCache.Store(cache.Key{GameID: game.ID, SourceID: "src", ModID: "b", Version: "1.0"}, p, content))
	}
	require.NoError(t, svc.SaveInstalledMod(ctx, &domain.InstalledMod{
		Mod:         domain.Mod{ID: "b", SourceID: "src", Name: "B", Version: "1.0", GameID: game.ID},
		ProfileName: "other", UpdatePolicy: domain.UpdateNotify, Enabled: true,
	}))
	seedProfileWithMod(t, svc, game.ID, "other", "src", "b", "1.0")
	plan, err := svc.PlanProfileSwitch(ctx, game, "other")
	require.NoError(t, err)
	_, err = svc.ApplyProfileSwitch(ctx, game, plan, nil)
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(game.ModPath, "MyMod", "b.esp"))
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "made-since.ini"), "?")

	report, err := svc.AttributeLeftovers(ctx, game, "other", "src", "b")
	require.NoError(t, err)
	assert.Empty(t, report.Files, "MyMod was made for the other profile's a")
}

func TestAttributeLeftovers_ANewSubdirectoryGoesWhole(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "cache", "one.bin"), "1")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "cache", "deep", "two.bin"), "2")
	require.NoError(t, os.Symlink("/etc/hostname", filepath.Join(game.ModPath, "MyMod", "cache", "link")))

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{
		"MyMod/cache/one.bin":      core.LeftoverByBaseline,
		"MyMod/cache/deep/two.bin": core.LeftoverByBaseline,
	}, got, "a link lmm did not make is never moved")
}

func TestAttributeLeftovers_ASharedDirectoryIsNobodys(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink,
		map[string][]byte{"Shared/a.esp": []byte("A")},
		map[string][]byte{"Shared/b.esp": []byte("B")})
	writeStock(t, filepath.Join(game.ModPath, "Shared", "who-made-this.ini"), "?")

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got)
}

func TestAttributeLeftovers_ADeployRootIsNeverAttributedInto(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"a.esp": []byte("A")}, nil)
	writeStock(t, filepath.Join(game.ModPath, "new.ini"), "x")
	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got)
}

func TestAttributeLeftovers_SavesAreNeverAttributed(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "quick.ess"), "save")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "Saves", "slot1.dat"), "save")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "control.ini"), "not a save")
	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{"MyMod/control.ini": core.LeftoverByBaseline}, got,
		"in a folder whose other leftovers are the mod's, the saves alone stay")
}

func TestAttributeLeftovers_NoBaselineMeansTheStatementAndNothing(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	dir := filepath.Join(game.ModPath, "MyMod")
	require.NoError(t, svc.ForgetDirBaselinesForTest(context.Background(), "g1", dir))
	writeStock(t, filepath.Join(dir, "settings.ini"), "x")

	got, report := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got)
	require.NotNil(t, report.TrackingSince)
	assert.Contains(t, report.Note, "lmm started tracking files this mod creates on ")
	assert.Contains(t, report.Note, "cannot be identified and are left in place")
}

func TestAttributeLeftovers_ALateBaselineKeepsWhatWasAlreadyThere(t *testing.T) {
	ctx := context.Background()
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	dir := filepath.Join(game.ModPath, "MyMod")
	require.NoError(t, svc.ForgetDirBaselinesForTest(ctx, "g1", dir))
	writeStock(t, filepath.Join(dir, "before-tracking.ini"), "old")
	// The first deploy after the upgrade takes a late baseline: lmm cannot
	// tell it made the folder, so nothing in it is attributed by baseline.
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	writeStock(t, filepath.Join(dir, "after-tracking.ini"), "new")

	got, report := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got, "the leftovers already there, and those since, stay")
	require.NotNil(t, report.TrackingSince)
	assert.NotEmpty(t, report.Note)
}

func TestAttributeLeftovers_GameRootDeploys(t *testing.T) {
	for _, method := range linkMethods() {
		t.Run(method.String(), func(t *testing.T) {
			svc := newFlowsTestService(t)
			game := newRootGame(t, svc, method)
			seedNamedInstalledMod(t, svc, game, "src", "enb", "ENB", "1.0", true, enbFiles)
			seedProfileWithMod(t, svc, "g1", "default", "src", "enb", "1.0")
			writeStock(t, filepath.Join(game.InstallPath, "stockdir", "stock.fx"), "stock")
			_, err := svc.DeployProfile(context.Background(), game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			writeStock(t, filepath.Join(game.InstallPath, "enbseries", "enblocal.ini"), "made")
			writeStock(t, filepath.Join(game.InstallPath, "new-in-root.log"), "root")

			report, err := svc.AttributeLeftovers(context.Background(), game, "default", "src", "enb")
			require.NoError(t, err)
			require.Len(t, report.Files, 1)
			assert.Equal(t, domain.RootInstallPath, report.Files[0].Root)
			assert.Equal(t, "enbseries/enblocal.ini", report.Files[0].Path, "enbseries was made for the mod; the root never is")
		})
	}
}

// An adapter's naming convention claims a leftover in a shared, structural
// folder - but never one the folder held before lmm deployed there.
func TestAttributeLeftovers_AdapterConventionsInSharedFolders(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	svc.RegisterAdapter(bethesda.New())
	install := t.TempDir()
	game := &domain.Game{ID: "skyrim-se", Name: "Skyrim", InstallPath: install, ModPath: filepath.Join(install, "Data"),
		LinkMethod: domain.LinkSymlink, LinkMethodExplicit: true, Adapter: "bethesda"}
	require.NoError(t, svc.SaveGame(ctx, game))
	plugins := filepath.Join(game.ModPath, "SKSE", "Plugins")
	writeStock(t, filepath.Join(plugins, "Old.ini"), "there before lmm")
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, map[string][]byte{
		"SKSE/Plugins/Tweaks.dll": []byte("dll"), "SKSE/Plugins/Old.dll": []byte("dll"),
	})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "a", "1.0")
	seedNamedInstalledMod(t, svc, game, "src", "b", "B", "1.0", true, map[string][]byte{"SKSE/Plugins/Other.dll": []byte("dll")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "b", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	writeStock(t, filepath.Join(plugins, "Tweaks.ini"), "made")
	writeStock(t, filepath.Join(plugins, "Tweaks", "data.json"), "made")
	writeStock(t, filepath.Join(plugins, "Other.ini"), "b's")
	writeStock(t, filepath.Join(plugins, "Unclaimed.log"), "?")

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{
		"SKSE/Plugins/Tweaks.ini":       core.LeftoverByAdapter("bethesda"),
		"SKSE/Plugins/Tweaks/data.json": core.LeftoverByAdapter("bethesda"),
	}, got, "Old.ini is in the baseline; Other.ini is b's; Unclaimed.log is nobody's")
}

func TestAttributeLeftovers_ADisabledOrUnknownModHasNone(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	got, report := leftoverPaths(t, svc, game, "nope")
	assert.Empty(t, got)
	assert.NotNil(t, report.Files)
	assert.Empty(t, report.Note)
}

// #689 review A2 (#445): two game entries share one mod_path - the same
// directory, or one reached through a link. Another game's deployed file
// is never this game's leftover, and a folder it deploys under is not the
// mod's alone; a folder only the mod deploys under still is.
func TestAttributeLeftovers_AGameSharingThePathIsCounted(t *testing.T) {
	for _, shared := range []string{"same", "link"} {
		for _, method := range linkMethods() {
			t.Run(shared+"/"+method.String(), func(t *testing.T) {
				ctx := context.Background()
				svc := newFlowsTestService(t)
				dir := t.TempDir()
				g1 := &domain.Game{ID: "g1", Name: "One", ModPath: dir, LinkMethod: method, LinkMethodExplicit: true}
				g2path := dir
				if shared == "link" {
					g2path = filepath.Join(t.TempDir(), "mods")
					require.NoError(t, os.Symlink(dir, g2path))
				}
				g2 := &domain.Game{ID: "g2", Name: "Two", ModPath: g2path, LinkMethod: method, LinkMethodExplicit: true}
				require.NoError(t, svc.SaveGame(ctx, g1))
				require.NoError(t, svc.SaveGame(ctx, g2))
				seedNamedInstalledMod(t, svc, g1, "src", "a", "A", "1.0", true, map[string][]byte{
					"MyMod/a.esp": []byte("A"), "MyMod/Sub/a.dds": []byte("A"),
				})
				seedProfileWithMod(t, svc, "g1", "default", "src", "a", "1.0")
				_, err := svc.DeployProfile(ctx, g1, "default", core.DeployOptions{}, nil)
				require.NoError(t, err)
				seedNamedInstalledMod(t, svc, g2, "src", "c", "C", "1.0", true, map[string][]byte{"MyMod/c.esp": []byte("C")})
				seedProfileWithMod(t, svc, "g2", "default", "src", "c", "1.0")
				_, err = svc.DeployProfile(ctx, g2, "default", core.DeployOptions{}, nil)
				require.NoError(t, err)
				require.FileExists(t, filepath.Join(dir, "MyMod", "c.esp"))
				writeStock(t, filepath.Join(dir, "MyMod", "a-settings.ini"), "?")
				writeStock(t, filepath.Join(dir, "MyMod", "Sub", "a.log"), "a's")

				got, _ := leftoverPaths(t, svc, g1, "a")
				assert.Equal(t, map[string]string{"MyMod/Sub/a.log": core.LeftoverByBaseline}, got,
					"g2's c.esp is never g1's; MyMod holds g2's file, so only Sub is a's alone")
			})
		}
	}
}

// #689 review A3, end to end: the BepInEx rule reads the plugin's
// [BepInPlugin] GUID from its assembly. Its dependency's config and the
// loader's own are never the mod's, though the DLL carries both names.
func TestAttributeLeftovers_ABepInExPluginsConfigByItsAttribute(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	dir := t.TempDir()
	game := &domain.Game{ID: "valheim", Name: "Valheim", InstallPath: dir, ModPath: dir, LinkMethod: domain.LinkSymlink, LinkMethodExplicit: true, Adapter: "bepinex"}
	require.NoError(t, svc.SaveGame(ctx, game))
	seedNamedInstalledMod(t, svc, game, "src", "pack", "BepInExPack", "1.0", true, map[string][]byte{
		"BepInEx/core/BepInEx.dll": []byte("loader"), "BepInEx/config/pack-default.cfg": []byte("x"),
	})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "pack", "1.0")
	dll := clrmetatest.PE(t, clrmetatest.Metadata([]clrmetatest.Attr{
		clrmetatest.Dependency("com.other.lib"), clrmetatest.Plugin("com.me.mine"),
	}, "BepInEx", "com.other.lib"))
	seedNamedInstalledMod(t, svc, game, "src", "a", "Mine", "1.0", true, map[string][]byte{"BepInEx/plugins/Mine/Mine.dll": dll})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "a", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	for _, cfg := range []string{"com.me.mine.cfg", "com.other.lib.cfg", "BepInEx.cfg"} {
		writeStock(t, filepath.Join(game.ModPath, "BepInEx", "config", cfg), "written at runtime")
	}

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{"BepInEx/config/com.me.mine.cfg": core.LeftoverByAdapter("bepinex")}, got)
	got, _ = leftoverPaths(t, svc, game, "pack")
	assert.Empty(t, got, "BepInEx/config is structural: no plugin's config is the pack's")
}

// #689 re-review 1, same profile: b deployed into the folder lmm made for
// a, wrote a runtime file there and was uninstalled. The folder stays
// marked shared: nothing in it is a's by baseline, ever. A folder below it
// that only a deployed under is judged by its own mark.
func TestAttributeLeftovers_AFolderAnotherModOnceDeployedIntoStaysShared(t *testing.T) {
	for _, method := range linkMethods() {
		t.Run(method.String(), func(t *testing.T) {
			ctx := context.Background()
			svc, game := leftoverGame(t, method, map[string][]byte{"ModA/a.esp": []byte("A"), "ModA/Sub/a.dds": []byte("A")}, nil)
			seedNamedInstalledMod(t, svc, game, "src", "b", "B", "1.0", true, map[string][]byte{"ModA/b-patch.esp": []byte("B")})
			seedProfileWithMod(t, svc, game.ID, "default", "src", "b", "1.0")
			_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			writeStock(t, filepath.Join(game.ModPath, "ModA", "b-runtime.ini"), "b's")
			writeStock(t, filepath.Join(game.ModPath, "ModA", "Sub", "a.log"), "a's")
			_, err = svc.UninstallMod(ctx, game, "default", "src", "b", core.UninstallOptions{})
			require.NoError(t, err)
			require.NoFileExists(t, filepath.Join(game.ModPath, "ModA", "b-patch.esp"))

			got, _ := leftoverPaths(t, svc, game, "a")
			assert.Equal(t, map[string]string{"ModA/Sub/a.log": core.LeftoverByBaseline}, got,
				"b once deployed into ModA, so nothing there is a's alone; only a ever deployed under Sub")
		})
	}
}

// #689 re-review 1, across profiles: default has a; p2 has a and b, and b
// deploys into the folder lmm made for a. While p2 is active nothing there
// is a's; after switching back - b no longer deployed - nothing still is.
func TestAttributeLeftovers_AnotherProfilesModInTheCreatorsFolderMarksItShared(t *testing.T) {
	ctx := context.Background()
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"ModA/a.esp": []byte("A")}, nil)
	gameCache := svc.GetGameCache(game)
	require.NoError(t, gameCache.Store(cache.Key{GameID: game.ID, SourceID: "src", ModID: "b", Version: "1.0"}, "ModA/b-patch.esp", []byte("B")))
	for _, id := range []string{"a", "b"} {
		require.NoError(t, svc.SaveInstalledMod(ctx, &domain.InstalledMod{
			Mod:         domain.Mod{ID: id, SourceID: "src", Name: id, Version: "1.0", GameID: game.ID},
			ProfileName: "p2", UpdatePolicy: domain.UpdateNotify, Enabled: true,
		}))
		seedProfileWithMod(t, svc, game.ID, "p2", "src", id, "1.0")
	}
	switchTo := func(name string) {
		t.Helper()
		plan, err := svc.PlanProfileSwitch(ctx, game, name)
		require.NoError(t, err)
		_, err = svc.ApplyProfileSwitch(ctx, game, plan, nil)
		require.NoError(t, err)
	}
	switchTo("p2")
	require.FileExists(t, filepath.Join(game.ModPath, "ModA", "b-patch.esp"))
	writeStock(t, filepath.Join(game.ModPath, "ModA", "b-runtime.ini"), "b's")

	report, err := svc.AttributeLeftovers(ctx, game, "p2", "src", "a")
	require.NoError(t, err)
	assert.Empty(t, report.Files, "b deploys into ModA in p2")

	switchTo("default")
	require.NoFileExists(t, filepath.Join(game.ModPath, "ModA", "b-patch.esp"))
	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got, "b deployed into ModA once; it stays shared")
}

// #689 re-review 1, across games (#445): a game sharing the path deploys
// into the folder lmm made for g1's a, then uninstalls that mod. The
// folder was marked shared in g1 too, by its identity.
func TestAttributeLeftovers_AnotherGamesModMarksTheFolderShared(t *testing.T) {
	for _, shared := range []string{"same", "link"} {
		t.Run(shared, func(t *testing.T) {
			ctx := context.Background()
			svc := newFlowsTestService(t)
			dir := t.TempDir()
			g1 := &domain.Game{ID: "g1", Name: "One", ModPath: dir, LinkMethod: domain.LinkSymlink, LinkMethodExplicit: true}
			g2path := dir
			if shared == "link" {
				g2path = filepath.Join(t.TempDir(), "mods")
				require.NoError(t, os.Symlink(dir, g2path))
			}
			g2 := &domain.Game{ID: "g2", Name: "Two", ModPath: g2path, LinkMethod: domain.LinkSymlink, LinkMethodExplicit: true}
			require.NoError(t, svc.SaveGame(ctx, g1))
			require.NoError(t, svc.SaveGame(ctx, g2))
			seedNamedInstalledMod(t, svc, g1, "src", "a", "A", "1.0", true, map[string][]byte{"ModA/a.esp": []byte("A")})
			seedProfileWithMod(t, svc, "g1", "default", "src", "a", "1.0")
			_, err := svc.DeployProfile(ctx, g1, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			seedNamedInstalledMod(t, svc, g2, "src", "c", "C", "1.0", true, map[string][]byte{"ModA/c.esp": []byte("C")})
			seedProfileWithMod(t, svc, "g2", "default", "src", "c", "1.0")
			_, err = svc.DeployProfile(ctx, g2, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			writeStock(t, filepath.Join(dir, "ModA", "c-runtime.ini"), "c's")
			_, err = svc.UninstallMod(ctx, g2, "default", "src", "c", core.UninstallOptions{})
			require.NoError(t, err)
			require.NoFileExists(t, filepath.Join(dir, "ModA", "c.esp"))

			got, _ := leftoverPaths(t, svc, g1, "a")
			assert.Empty(t, got, "g2's c deployed into ModA once")
		})
	}
}

// #689 review: a mod recorded in the creator's folder without placing a
// file there - the path holds the creator's file the user edited (#466),
// so it is kept - still deploys there: the folder is marked shared.
func TestAttributeLeftovers_AModKeptOffTheCreatorsFolderStillSharesIt(t *testing.T) {
	ctx := context.Background()
	svc, game := leftoverGame(t, domain.LinkCopy, map[string][]byte{"ModA/a.esp": []byte("A"), "ModA/a2.esp": []byte("A")}, nil)
	writeStock(t, filepath.Join(game.ModPath, "ModA", "a.esp"), "the user's edit")
	seedNamedInstalledMod(t, svc, game, "src", "b", "B", "1.0", true, map[string][]byte{"ModA/a.esp": []byte("B")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "b", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	b, err := os.ReadFile(filepath.Join(game.ModPath, "ModA", "a.esp"))
	require.NoError(t, err)
	require.Equal(t, "the user's edit", string(b), "kept as the user's")
	rows, err := svc.GetDeployedFilesForMod(ctx, game.ID, "default", "src", "b")
	require.NoError(t, err)
	require.Equal(t, []string{"ModA/a.esp"}, rows, "b is recorded there")
	writeStock(t, filepath.Join(game.ModPath, "ModA", "b-runtime.ini"), "b's")
	_, err = svc.UninstallMod(ctx, game, "default", "src", "b", core.UninstallOptions{})
	require.NoError(t, err)

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got, "b deployed under ModA, if only on paper")
}

// #689 review, common mod folders (rule a): a folder an adapter names as
// where mods install - Cyberpunk 2077's archive/pc/mod - is structural,
// whoever created it. Archives the user dropped in by hand, and any other
// file there, are never one mod's by baseline.
func TestAttributeLeftovers_AnInstallLocationIsNeverOneModsFolder(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	svc.RegisterAdapter(cyberpunk2077.New())
	game := &domain.Game{ID: "cp", Name: "Cyberpunk 2077", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink, LinkMethodExplicit: true, Adapter: "cyberpunk2077"}
	require.NoError(t, svc.SaveGame(ctx, game))
	deployMods(t, svc, game, map[string][]byte{"archive/pc/mod/a.archive": []byte("A"), "r6/scripts/ModA/a.reds": []byte("A")}, nil)
	b, err := svc.DirBaselineForTest(ctx, game.ID, filepath.Join(game.ModPath, "archive", "pc", "mod"))
	require.NoError(t, err)
	require.True(t, b.Created, "lmm created archive/pc/mod for a")
	writeStock(t, filepath.Join(game.ModPath, "archive", "pc", "mod", "manual.archive"), "the user's")
	writeStock(t, filepath.Join(game.ModPath, "archive", "pc", "mod", "notes.ini"), "?")
	writeStock(t, filepath.Join(game.ModPath, "r6", "scripts", "other.reds"), "the user's")
	writeStock(t, filepath.Join(game.ModPath, "r6", "scripts", "ModA", "settings.json"), "a's")

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{"r6/scripts/ModA/settings.json": core.LeftoverByBaseline}, got,
		"archive/pc/mod and r6/scripts are where every mod installs; r6/scripts/ModA is a's own")
}

// #689 review, common mod folders (rule b): a file with the extension of
// a file lmm deployed into the same folder - from any mod - is mod content,
// not output a mod made, and so is a new folder holding one. Configs, logs
// and caches are still found in the mod's own folder.
func TestAttributeLeftovers_ContentIsNotALeftover(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.archive": []byte("A"), "MyMod/a.dll": []byte("A")}, nil)
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "manual.archive"), "the user's")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "Other.DLL"), "the user's")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "extra", "deep", "x.archive"), "the user's")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "extra", "deep", "readme.ini"), "beside it")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "settings.ini"), "a's")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "a.log"), "a's")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "cache", "blob.bin"), "a's")

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{
		"MyMod/settings.ini":   core.LeftoverByBaseline,
		"MyMod/a.log":          core.LeftoverByBaseline,
		"MyMod/cache/blob.bin": core.LeftoverByBaseline,
	}, got)
}

// #689 final review: an adapter names a structural folder relative to the
// root it lives under. The Witcher 3's catalog mod_path is mods/, and its
// dlc/ and bin/config/... folders are game-root deploys (witcher3tl): they
// are where every such mod installs, whoever created them, while the
// mod's own dlc/dlcMenu is still its own.
func TestAttributeLeftovers_GameRootInstallLocationsUnderTheCatalogsModPath(t *testing.T) {
	known, err := steam.LoadKnownGames(t.TempDir())
	require.NoError(t, err)
	w3, ok := known["292030"]
	require.True(t, ok, "The Witcher 3 is in the Steam catalog")
	require.Equal(t, modtypes.Witcher3ID, w3.Adapter)

	svc := newFlowsTestService(t)
	game := typedGameUnder(t, svc, modtypes.Witcher3(), w3.ModPath, "witcher3")
	seedTypedMod(t, svc, game, "a", "witcher3tl", map[string][]byte{
		"mods/modMenu/content/blob0.bundle":                   []byte("bundle"),
		"dlc/dlcMenu/content/blob1.bundle":                    []byte("bundle"),
		"bin/config/r4game/user_config_matrix/pc/modMenu.xml": []byte("menu"),
	})
	_, err = svc.DeployProfile(context.Background(), game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	pc := filepath.Join(game.InstallPath, "bin", "config", "r4game", "user_config_matrix", "pc")
	b, err := svc.DirBaselineForTest(context.Background(), game.ID, pc)
	require.NoError(t, err)
	require.True(t, b.Created, "lmm created bin/config/r4game/user_config_matrix/pc for a")
	writeStock(t, filepath.Join(pc, "notes.txt"), "the user's")
	writeStock(t, filepath.Join(game.InstallPath, "bin", "config", "user.txt"), "the user's")
	writeStock(t, filepath.Join(game.InstallPath, "dlc", "notes.txt"), "the user's")
	writeStock(t, filepath.Join(game.InstallPath, "dlc", "dlcMenu", "settings.ini"), "a's")
	writeStock(t, filepath.Join(game.ModPath, "modMenu", "settings.ini"), "a's")

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{
		"<game root>/dlc/dlcMenu/settings.ini": core.LeftoverByBaseline,
		"modMenu/settings.ini":                 core.LeftoverByBaseline,
	}, got, "dlc/ and bin/config/... are where every Witcher 3 mod installs; dlc/dlcMenu and mods/modMenu are a's own")
}
