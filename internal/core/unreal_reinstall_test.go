package core_test

// unreal_reinstall_test.go covers the two bugs found moving a real game to the
// unreal adapter (#697): files lmm only keeps in its cache were counted as
// deployed, and a mod whose layout changed left its old folders behind, empty,
// when it was installed over its old copy.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/unreal"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unrealSource serves one mod, mod1 at 1.0, whose file 20 is an archive of
// members.
func unrealSource(t *testing.T, svc *core.Service, game *domain.Game, members map[string]string) *sameVersionSwapSource {
	t.Helper()
	src := &sameVersionSwapSource{mockSourceWithDownloads: newMockSourceWithDownloads("src")}
	t.Cleanup(src.Close)
	src.AddDownload("20", createTestZipBytes(t, members))
	src.AddMod(game.ID, &domain.Mod{ID: "mod1", SourceID: "src", Name: "Mod One", Version: "1.0", GameID: game.ID})
	svc.RegisterSource(src)
	return src
}

// installMod1 installs mod1 from src through the plan both frontends use.
func installMod1(t *testing.T, svc *core.Service, game *domain.Game, sink core.EventSink) *core.InstallResult {
	t.Helper()
	ctx := context.Background()
	plan, err := svc.PlanInstall(ctx, game, "default", "src", "mod1", false)
	require.NoError(t, err)
	result, err := svc.ApplyInstall(ctx, game, plan, core.InstallOptions{}, sink)
	require.NoError(t, err)
	return result
}

// BetterUI's archive carries its own ue4ss/Mods/, which the game's old
// adapter deployed one level too deep. Installing it again puts it where UE4SS
// reads it, and takes away the folders that move emptied - and only those.
func TestUnreal_ReinstallInPlaceRemovesTheFoldersItEmptied(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		for _, shape := range []string{"cached", "cache lost", "folder in use"} {
			t.Run(method.String()+" "+shape, func(t *testing.T) {
				svc, _ := newOriginalsService(t)
				game := newUnrealGame(t, svc, method)
				game.Adapter = adapter.GenericID
				require.NoError(t, svc.SaveGame(ctx, game))
				unrealSource(t, svc, game, map[string]string{
					"ue4ss/Mods/BetterUI/enabled.txt": "", "ue4ss/Mods/BetterUI/Scripts/main.lua": "lua",
				})
				installMod1(t, svc, game, nil)
				nested := filepath.Join(game.ModPath, "ue4ss")
				old := filepath.Join(nested, "Mods", "BetterUI")
				require.Equal(t, "lua", readFileString(t, filepath.Join(old, "Scripts", "main.lua")))
				// An empty folder lmm had nothing to do with.
				bystander := filepath.Join(game.ModPath, "Empty")
				require.NoError(t, os.Mkdir(bystander, 0o755))

				switch shape {
				case "cache lost":
					key := cache.Key{GameID: game.ID, SourceID: "src", ModID: "mod1", Version: "1.0"}
					require.NoError(t, os.RemoveAll(svc.GetGameCache(game).ModPath(key)))
				case "folder in use":
					require.NoError(t, os.WriteFile(filepath.Join(old, "settings.ini"), []byte("mine"), 0o644))
				}

				game.Adapter = unreal.ID
				require.NoError(t, svc.SaveGame(ctx, game))
				installMod1(t, svc, game, nil)

				assert.Equal(t, "lua", readFileString(t, filepath.Join(game.ModPath, "BetterUI", "Scripts", "main.lua")))
				assertAbsent(t, filepath.Join(old, "Scripts"), "the emptied folder goes")
				if shape == "folder in use" {
					assert.Equal(t, "mine", readFileString(t, filepath.Join(old, "settings.ini")), "a folder with a file in it stays")
				} else {
					assertAbsent(t, nested, "every folder the move emptied goes")
				}
				assert.DirExists(t, bystander)
				assert.Equal(t, "Keybinds : 1", readFileString(t, filepath.Join(game.ModPath, "mods.txt")))
			})
		}
	}
}

// SD Radio Fix is a pak and a readme: one file is deployed, the readme is
// kept in the cache, and every count says so.
func TestUnreal_FilesKeptInTheCacheAreNotCountedAsDeployed(t *testing.T) {
	ctx := context.Background()
	members := map[string]string{"SD_Radio_P.pak": "pak", "README.txt": "read me"}

	t.Run("import", func(t *testing.T) {
		svc, _ := newOriginalsService(t)
		game := newUnrealGame(t, svc, domain.LinkSymlink)
		archive := filepath.Join(t.TempDir(), "SD_Radio-1.0.zip")
		createImportTestZip(t, archive, members)

		plan, err := svc.PlanImportArchive(ctx, game, "default", archive, core.ImportArchiveOptions{})
		require.NoError(t, err)
		assert.Equal(t, []string{unrealPaks + "/SD_Radio_P.pak"}, plan.Files, "the dry run lists what a deploy writes")
		result, err := svc.ApplyImportArchive(ctx, game, "default", plan, core.ImportArchiveOptions{}, nil)
		require.NoError(t, err)
		assert.Equal(t, 1, result.Deployed)
		assert.FileExists(t, svc.GetGameCache(game).GetFilePath(
			cache.Key{GameID: game.ID, SourceID: result.Mod.SourceID, ModID: result.Mod.ID, Version: result.Mod.Version, Variant: result.Mod.Variant},
			"not-deployed/README.txt"), "the readme is still kept")
	})

	t.Run("install", func(t *testing.T) {
		svc, _ := newOriginalsService(t)
		game := newUnrealGame(t, svc, domain.LinkSymlink)
		unrealSource(t, svc, game, members)
		assert.Equal(t, 1, installMod1(t, svc, game, nil).FilesDeployed, "cold")
		_, err := svc.UninstallMod(ctx, game, "default", "src", "mod1", core.UninstallOptions{KeepCache: true})
		require.NoError(t, err)
		assert.Equal(t, 1, installMod1(t, svc, game, nil).FilesDeployed, "warm")
	})

	t.Run("install with a dependency", func(t *testing.T) {
		svc, _ := newOriginalsService(t)
		game := newUnrealGame(t, svc, domain.LinkSymlink)
		src := unrealSource(t, svc, game, members)
		src.AddMod(game.ID, &domain.Mod{ID: "top", SourceID: "src", Name: "Top", Version: "1.0", GameID: game.ID,
			Dependencies: []domain.ModReference{{SourceID: "src", ModID: "mod1"}}})
		plan, err := svc.PlanInstall(ctx, game, "default", "src", "top", true)
		require.NoError(t, err)
		counts := map[string]int{}
		_, err = svc.ApplyInstall(ctx, game, plan, core.InstallOptions{}, func(e core.Event) {
			if ev, ok := e.(core.ModEvent); ok && ev.Phase == core.InstallDepInstalled {
				counts[ev.Mod.ModID] = ev.FilesExtracted
			}
		})
		require.NoError(t, err)
		assert.Equal(t, 1, counts["mod1"], "%v", counts)
	})

	t.Run("update from a file", func(t *testing.T) {
		svc, _ := newOriginalsService(t)
		game := newUnrealGame(t, svc, domain.LinkSymlink)
		unrealSource(t, svc, game, members)
		installMod1(t, svc, game, nil)
		archive := filepath.Join(t.TempDir(), "mod1-2.0.zip")
		createImportTestZip(t, archive, members)
		plan, err := svc.PlanUpdateFromArchive(ctx, game, "default", "src", "mod1", archive, core.UpdateFromArchiveOptions{Version: "2.0"})
		require.NoError(t, err)
		assert.Equal(t, []string{unrealPaks + "/SD_Radio_P.pak"}, plan.Files)
	})
}

// A mod installed before the game had its adapter may have deployed a file the
// adapter now keeps in the cache. Another mod that has that file too does not
// overwrite it, so it is no conflict: the plan used to name one the import
// itself did not find, and the import was refused as out of date every time.
func TestUnreal_AFileKeptInTheCacheIsNoConflict(t *testing.T) {
	ctx := context.Background()
	svc, _ := newOriginalsService(t)
	game := newUnrealGame(t, svc, domain.LinkSymlink)
	game.Adapter = adapter.GenericID
	require.NoError(t, svc.SaveGame(ctx, game))
	seedNamedInstalledMod(t, svc, game, "src", "x", "X", "1.0", true, map[string][]byte{"not-deployed/README.txt": []byte("x's")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "x", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	game.Adapter = unreal.ID
	require.NoError(t, svc.SaveGame(ctx, game))

	archive := filepath.Join(t.TempDir(), "SD_Radio-1.0.zip")
	createImportTestZip(t, archive, map[string]string{"SD_Radio_P.pak": "pak", "README.txt": "read me"})
	plan, err := svc.PlanImportArchive(ctx, game, "default", archive, core.ImportArchiveOptions{})
	require.NoError(t, err)
	assert.Empty(t, plan.Conflicts)
	_, err = svc.ApplyImportArchive(ctx, game, "default", plan, core.ImportArchiveOptions{}, nil)
	require.NoError(t, err)
	assert.Equal(t, "x's", readFileString(t, filepath.Join(game.ModPath, "not-deployed", "README.txt")))
}
