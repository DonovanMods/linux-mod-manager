package core_test

// unreal_flow_test.go drives #697's unreal adapter through the real flows: one
// archive's scripts and paks land in the two folders the game reads, and
// every removal takes both away.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/bethesda"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/unreal"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	unrealScripts = "SurrounDead/Binaries/Win64/ue4ss/Mods"
	unrealPaks    = "SurrounDead/Content/Paks/Mods"
)

// newUnrealGame is SurrounDead as it is really set up: mod_path at UE4SS's
// Mods folder, which holds a mods.txt of its own.
func newUnrealGame(t *testing.T, svc *core.Service, method domain.LinkMethod) *domain.Game {
	t.Helper()
	svc.RegisterAdapter(unreal.New())
	root := t.TempDir()
	for _, dir := range []string{"Engine/Binaries/Win64", unrealScripts, unrealPaks} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "SurrounDead", "Binaries", "Win64", "ue4ss", "UE4SS.dll"), []byte("pe"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(unrealScripts), "mods.txt"), []byte("Keybinds : 1"), 0o644))
	game := &domain.Game{
		ID: "surroundead", Name: "SurrounDead", InstallPath: root,
		ModPath:    filepath.Join(root, filepath.FromSlash(unrealScripts)),
		LinkMethod: method, LinkMethodExplicit: true, Adapter: unreal.ID,
	}
	require.NoError(t, svc.SaveGame(context.Background(), game))
	_, err := svc.NewProfileManager().CreateOrResetDefaultAfterGameSave(context.Background(), game.ID)
	require.NoError(t, err)
	return game
}

func TestUnreal_OneArchiveDeploysToBothFoldersAndEveryRemovalClearsThem(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			game := newUnrealGame(t, svc, method)
			at := func(rel string) string { return filepath.Join(game.InstallPath, filepath.FromSlash(rel)) }

			archive := filepath.Join(t.TempDir(), "SD_Crafting-1.0.0.zip")
			createImportTestZip(t, archive, map[string]string{
				"SD_Crafting/enabled.txt":      "",
				"SD_Crafting/Scripts/main.lua": "lua",
				"SD_Crafting_P.pak":            "pak",
				"README.txt":                   "read me",
			})

			plan, err := svc.PlanImportArchive(ctx, game, "default", archive, core.ImportArchiveOptions{})
			require.NoError(t, err)
			assert.ElementsMatch(t, []string{
				unrealScripts + "/SD_Crafting/enabled.txt", unrealScripts + "/SD_Crafting/Scripts/main.lua",
				unrealPaks + "/SD_Crafting_P.pak",
			}, plan.Files, "the readme stays in the cache, so it is not listed")

			res, err := svc.ImportArchive(ctx, game, "default", archive, core.ImportArchiveOptions{Force: true}, nil)
			require.NoError(t, err)

			script, pak := at(unrealScripts+"/SD_Crafting/Scripts/main.lua"), at(unrealPaks+"/SD_Crafting_P.pak")
			deployed := func(msg string) {
				t.Helper()
				assert.Equal(t, "lua", readFileString(t, script), msg)
				assert.Equal(t, "pak", readFileString(t, pak), msg)
			}
			gone := func(msg string) {
				t.Helper()
				assertAbsent(t, at(unrealScripts+"/SD_Crafting"), msg)
				assertAbsent(t, pak, msg)
				assert.Equal(t, "Keybinds : 1", readFileString(t, at(unrealScripts+"/mods.txt")), msg)

				// The game had its Paks/Mods folder before lmm, so it stays
				// (#699), and the next pak installed goes there.
				assert.DirExists(t, at(unrealPaks), msg)
				again, err := svc.PlanImportArchive(ctx, game, "default", archive, core.ImportArchiveOptions{})
				require.NoError(t, err, msg)
				assert.Contains(t, again.Files, unrealPaks+"/SD_Crafting_P.pak", msg)
			}

			deployed("import")
			assertAbsent(t, at(unrealScripts+"/SD_Crafting_P.pak"), "the pak is not beside the scripts")
			for _, dir := range []string{"", unrealScripts, unrealPaks} {
				assertAbsent(t, at(dir+"/README.txt"), "the top-level readme stays in the cache")
				assertAbsent(t, at(dir+"/not-deployed"), "the cache folder is not deployed")
			}

			report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{}, nil)
			require.NoError(t, err)
			assert.Empty(t, report.Result.Findings, "verify finds both halves where they belong")

			purge, err := svc.PlanPurge(ctx, game, "default", core.PurgeOptions{})
			require.NoError(t, err)
			_, err = svc.ApplyPurge(ctx, game, purge, core.PurgeOptions{}, nil)
			require.NoError(t, err)
			gone("purge")

			_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			deployed("deploy")

			_, err = svc.UninstallMod(ctx, game, "default", res.Mod.SourceID, res.Mod.ID, core.UninstallOptions{})
			require.NoError(t, err)
			gone("uninstall")
		})
	}
}

// A game that spells its pak folder its own way keeps that folder when a
// removal empties it (#699): it is all that says how the game spells it, and
// on Linux the default spelling would be a second folder.
func TestUnreal_AnEmptiedPakFolderKeepsTheGamesSpelling(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ folder, inArchive string }{
		{"mods", ""}, {"mods", "Mods/"}, {"~Mods", "~mods/"}, {"~Mods", ""}, {"logicmods", "LogicMods/"},
	} {
		t.Run(tc.folder+" for "+tc.inArchive+"x.pak", func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			game := newUnrealGame(t, svc, domain.LinkSymlink)
			paks := filepath.Join(game.InstallPath, "SurrounDead", "Content", "Paks")
			require.NoError(t, os.Remove(filepath.Join(paks, "Mods")))
			require.NoError(t, os.Mkdir(filepath.Join(paks, tc.folder), 0o755))
			imp := func(name string) {
				archive := filepath.Join(t.TempDir(), name+"-1.0.zip")
				createImportTestZip(t, archive, map[string]string{tc.inArchive + name + "_P.pak": name})
				_, err := svc.ImportArchive(ctx, game, "default", archive, core.ImportArchiveOptions{Force: true}, nil)
				require.NoError(t, err)
			}
			imp("ModA")
			require.FileExists(t, filepath.Join(paks, tc.folder, "ModA_P.pak"))
			plan, err := svc.PlanPurge(ctx, game, "default", core.PurgeOptions{})
			require.NoError(t, err)
			_, err = svc.ApplyPurge(ctx, game, plan, core.PurgeOptions{}, nil)
			require.NoError(t, err)
			imp("ModB")
			_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)

			entries, err := os.ReadDir(paks)
			require.NoError(t, err)
			require.Len(t, entries, 1, "%v", entries)
			assert.Equal(t, tc.folder, entries[0].Name())
			assert.FileExists(t, filepath.Join(paks, tc.folder, "ModA_P.pak"))
			assert.FileExists(t, filepath.Join(paks, tc.folder, "ModB_P.pak"))
		})
	}
}

// A folder of the user's own in place of one lmm created is not lmm's to
// remove: the baseline names the folder that was there before.
func TestUnreal_AFolderMadeInPlaceOfLmmsStays(t *testing.T) {
	ctx := context.Background()
	svc, _ := newOriginalsService(t)
	game := newUnrealGame(t, svc, domain.LinkSymlink)
	mods := filepath.Join(game.InstallPath, "SurrounDead", "Content", "Paks", "Mods")
	require.NoError(t, os.Remove(mods))
	archive := filepath.Join(t.TempDir(), "ModA-1.0.zip")
	createImportTestZip(t, archive, map[string]string{"ModA_P.pak": "a"})
	_, err := svc.ImportArchive(ctx, game, "default", archive, core.ImportArchiveOptions{Force: true}, nil)
	require.NoError(t, err)

	require.NoError(t, os.Rename(mods, mods+".old"))
	require.NoError(t, os.Mkdir(mods, 0o755))
	require.NoError(t, os.Rename(filepath.Join(mods+".old", "ModA_P.pak"), filepath.Join(mods, "ModA_P.pak")))
	plan, err := svc.PlanPurge(ctx, game, "default", core.PurgeOptions{})
	require.NoError(t, err)
	_, err = svc.ApplyPurge(ctx, game, plan, core.PurgeOptions{}, nil)
	require.NoError(t, err)
	assertAbsent(t, filepath.Join(mods, "ModA_P.pak"), "purged")
	assert.DirExists(t, mods)
}

// A reset that sets the folder's only file aside leaves the game's folder,
// one lmm has no baseline for: deployed into before baselines existed.
func TestUnreal_AResetLeavesTheGamesPakFolder(t *testing.T) {
	ctx := context.Background()
	svc, _ := newOriginalsService(t)
	game := newUnrealGame(t, svc, domain.LinkCopy)
	paks := filepath.Join(game.InstallPath, "SurrounDead", "Content", "Paks")
	require.NoError(t, os.Rename(filepath.Join(paks, "Mods"), filepath.Join(paks, "mods")))
	archive := filepath.Join(t.TempDir(), "ModA-1.0.zip")
	createImportTestZip(t, archive, map[string]string{"ModA_P.pak": "a"})
	res, err := svc.ImportArchive(ctx, game, "default", archive, core.ImportArchiveOptions{Force: true}, nil)
	require.NoError(t, err)
	mods := filepath.Join(paks, "mods")
	require.NoError(t, svc.ExecForTest(ctx, "DELETE FROM dir_baselines"))
	before, err := os.Stat(mods)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(mods, "ModA_P.pak"), []byte("edited"), 0o644))

	plan, err := svc.PlanReinstall(ctx, game, "default", res.Mod.SourceID, res.Mod.ID, core.ReinstallPlanOptions{Reset: true})
	require.NoError(t, err)
	_, err = svc.ApplyReinstall(ctx, game, plan, core.ReinstallOptions{}, nil)
	require.NoError(t, err)
	after, err := os.Stat(mods)
	require.NoError(t, err)
	assert.True(t, os.SameFile(before, after), "the same folder, not one made again")
}

// unrealPakImport is an import of one archive whose pak names the folder it
// wants ("mods/", or "" for none).
func unrealPakImport(t *testing.T, svc *core.Service, game *domain.Game, folder, name string) *core.ImportArchiveResult {
	t.Helper()
	archive := filepath.Join(t.TempDir(), name+"-1.0.zip")
	createImportTestZip(t, archive, map[string]string{folder + name + "_P.pak": name})
	res, err := svc.ImportArchive(context.Background(), game, "default", archive, core.ImportArchiveOptions{Force: true}, nil)
	require.NoError(t, err)
	return res
}

func unrealPurge(t *testing.T, svc *core.Service, game *domain.Game) {
	t.Helper()
	plan, err := svc.PlanPurge(context.Background(), game, "default", core.PurgeOptions{})
	require.NoError(t, err)
	_, err = svc.ApplyPurge(context.Background(), game, plan, core.PurgeOptions{}, nil)
	require.NoError(t, err)
}

// assertUnrealPaks holds the profile to one pak folder, named folder, with
// each of names' paks in it and nothing for verify to say.
func assertUnrealPaks(t *testing.T, svc *core.Service, game *domain.Game, paks, folder string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(paks)
	require.NoError(t, err)
	require.Len(t, entries, 1, "one pak folder: %v", entries)
	require.Equal(t, folder, entries[0].Name())
	for _, n := range names {
		assert.Equal(t, n, readFileString(t, filepath.Join(paks, folder, n+"_P.pak")))
	}
	report, err := svc.VerifyReport(context.Background(), game, "default", core.VerifyOptions{}, nil)
	require.NoError(t, err)
	assert.Empty(t, report.Result.Findings)
}

// A pak goes to the folder as it is spelled on disk now, not as it was when
// the mod was imported: on Linux another spelling is a second folder (#704).
func TestUnreal_APakFollowsTheFoldersSpelling(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			start := func(t *testing.T, folder string) (*core.Service, *domain.Game, string) {
				svc, _ := newOriginalsService(t)
				game := newUnrealGame(t, svc, method)
				paks := filepath.Join(game.InstallPath, "SurrounDead", "Content", "Paks")
				require.NoError(t, os.Remove(filepath.Join(paks, "Mods")))
				if folder != "" {
					require.NoError(t, os.Mkdir(filepath.Join(paks, folder), 0o755))
				}
				return svc, game, paks
			}
			deploy := func(t *testing.T, svc *core.Service, game *domain.Game) {
				t.Helper()
				_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
				require.NoError(t, err)
			}

			t.Run("the folder went, and lmm makes it again", func(t *testing.T) {
				svc, game, paks := start(t, "mods")
				a := unrealPakImport(t, svc, game, "", "ModA")
				unrealPurge(t, svc, game)
				require.NoError(t, os.Remove(filepath.Join(paks, "mods")))
				deploy(t, svc, game)
				unrealPurge(t, svc, game)
				unrealPakImport(t, svc, game, "", "ModB")
				deploy(t, svc, game)
				assertUnrealPaks(t, svc, game, paks, "Mods", "ModA", "ModB")

				_, err := svc.UninstallMod(ctx, game, "default", a.Mod.SourceID, a.Mod.ID, core.UninstallOptions{})
				require.NoError(t, err)
				assertAbsent(t, filepath.Join(paks, "Mods", "ModA_P.pak"), "uninstalled")
			})

			t.Run("the user made it again under another spelling", func(t *testing.T) {
				svc, game, paks := start(t, "")
				a := unrealPakImport(t, svc, game, "", "ModA")
				unrealPurge(t, svc, game)
				require.NoError(t, os.Mkdir(filepath.Join(paks, "mods"), 0o755))
				deploy(t, svc, game)
				assertUnrealPaks(t, svc, game, paks, "mods", "ModA")
				unrealPakImport(t, svc, game, "", "ModB")
				deploy(t, svc, game)
				assertUnrealPaks(t, svc, game, paks, "mods", "ModA", "ModB")

				_, err := svc.UninstallMod(ctx, game, "default", a.Mod.SourceID, a.Mod.ID, core.UninstallOptions{})
				require.NoError(t, err)
				assertUnrealPaks(t, svc, game, paks, "mods", "ModB")
				unrealPurge(t, svc, game)
				entries, err := os.ReadDir(filepath.Join(paks, "mods"))
				require.NoError(t, err)
				assert.Empty(t, entries, "purged; the user's folder stays")
			})

			t.Run("the user renamed it under the deployed files", func(t *testing.T) {
				svc, game, paks := start(t, "")
				unrealPakImport(t, svc, game, "", "ModA")
				require.NoError(t, os.Rename(filepath.Join(paks, "Mods"), filepath.Join(paks, "mods")))
				deploy(t, svc, game)
				assertUnrealPaks(t, svc, game, paks, "mods", "ModA")
			})

			// Two folders already there stay as they are: a file that moved
			// from one to the other would leave a copy behind in any flow
			// that does not remove the first (a profile switch).
			t.Run("each mod stays in its own of two folders", func(t *testing.T) {
				svc, game, paks := start(t, "mods")
				a := unrealPakImport(t, svc, game, "", "ModA")
				_, err := svc.DuplicateProfile(ctx, game.ID, "default", "two")
				require.NoError(t, err)
				require.NoError(t, os.Mkdir(filepath.Join(paks, "Mods"), 0o755))
				assertOne := func(msg string) {
					t.Helper()
					assert.Equal(t, "ModA", readFileString(t, filepath.Join(paks, "mods", "ModA_P.pak")), msg)
					assertAbsent(t, filepath.Join(paks, "Mods", "ModA_P.pak"), msg)
				}
				deploy(t, svc, game)
				assertOne("deploy")
				plan, err := svc.PlanProfileSwitch(ctx, game, "two")
				require.NoError(t, err)
				_, err = svc.ApplyProfileSwitch(ctx, game, plan, nil)
				require.NoError(t, err)
				assertOne("switch")
				_, err = svc.UninstallMod(ctx, game, "two", a.Mod.SourceID, a.Mod.ID, core.UninstallOptions{})
				require.NoError(t, err)
				assertAbsent(t, filepath.Join(paks, "mods", "ModA_P.pak"), "uninstalled")
			})

			t.Run("the mod_path is the install directory", func(t *testing.T) {
				svc, game, paks := start(t, "")
				game.ModPath = game.InstallPath
				require.NoError(t, svc.SaveGame(ctx, game))
				a := unrealPakImport(t, svc, game, "", "ModA")
				unrealPurge(t, svc, game)
				require.NoError(t, os.Mkdir(filepath.Join(paks, "mods"), 0o755))
				deploy(t, svc, game)
				assertUnrealPaks(t, svc, game, paks, "mods", "ModA")
				reset, err := svc.PlanReinstall(ctx, game, "default", domain.SourceLocal, a.Mod.ID, core.ReinstallPlanOptions{Reset: true})
				require.NoError(t, err)
				assert.Equal(t, method != domain.LinkSymlink, reset.CacheUnverified == "", "a link proves nothing about the cache: %s", reset.CacheUnverified)
				_, err = svc.UninstallMod(ctx, game, "default", a.Mod.SourceID, a.Mod.ID, core.UninstallOptions{})
				require.NoError(t, err)
				assertAbsent(t, filepath.Join(paks, "mods", "ModA_P.pak"), "uninstalled")
			})
		})
	}
}

// A mod deployed into a folder spelled unlike its cache entry is still judged
// by that entry: every flow that goes from a record to the cached file finds
// it (#704).
func TestUnreal_AFileUnderAnotherSpellingFindsItsCachedCopy(t *testing.T) {
	ctx := context.Background()
	start := func(t *testing.T, method domain.LinkMethod) (svc *core.Service, game *domain.Game, id, pak string) {
		svc, _ = newOriginalsService(t)
		game = newUnrealGame(t, svc, method)
		paks := filepath.Join(game.InstallPath, "SurrounDead", "Content", "Paks")
		id = unrealPakImport(t, svc, game, "", "ModA").Mod.ID
		unrealPurge(t, svc, game)
		require.NoError(t, os.Rename(filepath.Join(paks, "Mods"), filepath.Join(paks, "mods")))
		_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
		require.NoError(t, err)
		pak = filepath.Join(paks, "mods", "ModA_P.pak")
		require.Equal(t, "ModA", readFileString(t, pak))
		return svc, game, id, pak
	}

	t.Run("a reset trusts the cache", func(t *testing.T) {
		svc, game, id, pak := start(t, domain.LinkCopy)
		plan, err := svc.PlanReinstall(ctx, game, "default", domain.SourceLocal, id, core.ReinstallPlanOptions{Reset: true})
		require.NoError(t, err)
		assert.True(t, plan.FromCache)
		assert.Empty(t, plan.CacheUnverified)
		_, err = svc.ApplyReinstall(ctx, game, plan, core.ReinstallOptions{}, nil)
		require.NoError(t, err)
		assert.Equal(t, "ModA", readFileString(t, pak))
	})

	t.Run("an uninstall compares a file with no checksum", func(t *testing.T) {
		svc, game, id, pak := start(t, domain.LinkCopy)
		require.NoError(t, svc.ExecForTest(ctx, "UPDATE deployed_files SET checksum = NULL"))
		require.NoError(t, os.WriteFile(pak, []byte("the user's"), 0o644))
		_, err := svc.UninstallMod(ctx, game, "default", domain.SourceLocal, id, core.UninstallOptions{})
		require.NoError(t, err)
		assert.Equal(t, "the user's", readFileString(t, pak))
	})

	t.Run("an uninstall takes a file whose folder has a second spelling now", func(t *testing.T) {
		svc, game, id, pak := start(t, domain.LinkCopy)
		require.NoError(t, os.Mkdir(filepath.Join(filepath.Dir(filepath.Dir(pak)), "Mods"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(pak), "..", "Mods", "ModA_P.pak"), []byte("mine"), 0o644))
		_, err := svc.UninstallMod(ctx, game, "default", domain.SourceLocal, id, core.UninstallOptions{})
		require.NoError(t, err)
		assertAbsent(t, pak, "uninstalled")
		assert.Equal(t, "mine", readFileString(t, filepath.Join(filepath.Dir(pak), "..", "Mods", "ModA_P.pak")))
	})

	t.Run("a failed update puts it back", func(t *testing.T) {
		for _, method := range rootMethods {
			svc, game, id, pak := start(t, method)
			require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "Blocked"), []byte("in the way"), 0o644))
			archive := filepath.Join(t.TempDir(), "ModA-2.0.zip")
			createImportTestZip(t, archive, map[string]string{"ModA_P.pak": "2", "Blocked/enabled.txt": "", "Blocked/Scripts/main.lua": "lua"})
			plan, err := svc.PlanUpdateFromArchive(ctx, game, "default", domain.SourceLocal, id, archive, core.UpdateFromArchiveOptions{Version: "2.0"})
			require.NoError(t, err)
			_, err = svc.ApplyUpdateFromArchive(ctx, game, plan, core.UpdateFromArchiveOptions{Version: "2.0"}, nil)
			require.Error(t, err)
			assert.Equal(t, "ModA", readFileString(t, pak), method.String())
		}
	})

	t.Run("an edit through the link outlives an update", func(t *testing.T) {
		svc, game, id, pak := start(t, domain.LinkSymlink)
		require.NoError(t, os.WriteFile(pak, []byte("edited"), 0o644))
		archive := filepath.Join(t.TempDir(), "ModA-2.0.zip")
		createImportTestZip(t, archive, map[string]string{"ModA_P.pak": "2"})
		plan, err := svc.PlanUpdateFromArchive(ctx, game, "default", domain.SourceLocal, id, archive, core.UpdateFromArchiveOptions{Version: "2.0"})
		require.NoError(t, err)
		_, err = svc.ApplyUpdateFromArchive(ctx, game, plan, core.UpdateFromArchiveOptions{Version: "2.0"}, nil)
		require.NoError(t, err)
		assert.Equal(t, "edited", readFileString(t, pak))
	})

	t.Run("an edit that is what a rollback puts back stays lmm's", func(t *testing.T) {
		svc, game, id, pak := start(t, domain.LinkSymlink) // 1.0's entry says Mods, 2.0's mods
		archive := filepath.Join(t.TempDir(), "ModA-2.0.zip")
		createImportTestZip(t, archive, map[string]string{"ModA_P.pak": "2"})
		update, err := svc.PlanUpdateFromArchive(ctx, game, "default", domain.SourceLocal, id, archive, core.UpdateFromArchiveOptions{Version: "2.0"})
		require.NoError(t, err)
		_, err = svc.ApplyUpdateFromArchive(ctx, game, update, core.UpdateFromArchiveOptions{Version: "2.0"}, nil)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(pak, []byte("ModA"), 0o644))
		back, err := svc.PlanRollback(ctx, game, "default", domain.SourceLocal, id)
		require.NoError(t, err)
		_, err = svc.ApplyRollback(ctx, game, back, core.RollbackOptions{}, nil)
		require.NoError(t, err)
		assert.Equal(t, "ModA", readFileString(t, pak))
		info, err := os.Lstat(pak)
		require.NoError(t, err)
		assert.NotZero(t, info.Mode()&os.ModeSymlink, "nothing of the user's to keep")
	})

	t.Run("an entry that holds the pak under both spellings deploys it once", func(t *testing.T) {
		for _, method := range rootMethods {
			t.Run(method.String(), func(t *testing.T) {
				svc, game, id, pak := start(t, method)
				unrealPurge(t, svc, game)
				entry := svc.GetGameCache(game)
				key := cache.Key{GameID: game.ID, SourceID: domain.SourceLocal, ModID: id, Version: "1.0"}
				require.FileExists(t, entry.GetFilePath(key, unrealPaks+"/ModA_P.pak"))
				require.NoError(t, entry.Store(key, "SurrounDead/Content/Paks/mods/ModA_P.pak", []byte("ModA again")))
				require.NoError(t, os.WriteFile(pak, []byte("the user's"), 0o644))
				for range 2 {
					res, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
					require.NoError(t, err)
					assert.Equal(t, "ModA again", readFileString(t, pak), "the member spelled as the folder is")
					assert.NotContains(t, fmt.Sprintf("%+v", res), "outside lmm")
				}
				_, err := svc.UninstallMod(ctx, game, "default", domain.SourceLocal, id, core.UninstallOptions{})
				require.NoError(t, err)
				assert.Equal(t, "the user's", readFileString(t, pak), "put back")
			})
		}
	})

	// Only a link proves itself lmm's in a folder the records do not name: a
	// copy the user moved there is taken for theirs, and stays.
	t.Run("a purge after the user renamed the folder takes lmm's link", func(t *testing.T) {
		svc, game, _, pak := start(t, domain.LinkSymlink)
		mods := filepath.Join(filepath.Dir(filepath.Dir(pak)), "MODS")
		require.NoError(t, os.Rename(filepath.Dir(pak), mods))
		_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
		require.NoError(t, err)
		unrealPurge(t, svc, game)
		assertAbsent(t, filepath.Join(mods, "ModA_P.pak"), "purged")
	})

	t.Run("an uninstall says it keeps a changed file under the old spelling", func(t *testing.T) {
		svc, game, id, pak := start(t, domain.LinkCopy)
		require.NoError(t, os.Mkdir(filepath.Join(filepath.Dir(filepath.Dir(pak)), "Mods"), 0o755))
		require.NoError(t, os.WriteFile(pak, []byte("the user's"), 0o644))
		res, err := svc.UninstallMod(ctx, game, "default", domain.SourceLocal, id, core.UninstallOptions{})
		require.NoError(t, err)
		assert.Equal(t, "the user's", readFileString(t, pak))
		assert.Contains(t, fmt.Sprintf("%+v", res), "mods/ModA_P.pak")
	})

	t.Run("verify keeps it and says where it belongs", func(t *testing.T) {
		svc, game, _, pak := start(t, domain.LinkSymlink)
		require.NoError(t, os.Mkdir(filepath.Join(filepath.Dir(filepath.Dir(pak)), "Mods"), 0o755))
		report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Fix: true, Force: true}, nil)
		require.NoError(t, err)
		assert.Equal(t, "ModA", readFileString(t, pak))
		require.Len(t, report.Result.Findings, 1)
		assert.Contains(t, report.Result.Findings[0].Note, "now belongs at <game root>/"+unrealPaks+"/ModA_P.pak")
	})
}

// Two files of one version share a cache entry. Rolling back from one to the
// other deploys the other's, also when each spells the folder its own way and
// so both name one file in the game (#704 review).
func TestRollback_BetweenTwoFilesThatSpellOneFolderTwoWays(t *testing.T) {
	ctx := context.Background()
	unrealGame := func(t *testing.T, svc *core.Service, method domain.LinkMethod) *domain.Game {
		return newUnrealGame(t, svc, method)
	}
	bethesdaGame := func(t *testing.T, svc *core.Service, method domain.LinkMethod) *domain.Game {
		svc.RegisterAdapter(bethesda.New())
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, "Data"), 0o755))
		game := &domain.Game{
			ID: "skyrimse", Name: "Skyrim", InstallPath: root, ModPath: filepath.Join(root, "Data"),
			LinkMethod: method, LinkMethodExplicit: true, Adapter: bethesda.ID,
		}
		require.NoError(t, svc.SaveGame(ctx, game))
		return game
	}
	for name, tc := range map[string]struct {
		game       func(*testing.T, *core.Service, domain.LinkMethod) *domain.Game
		both       []string // files that make the adapter route the mod to the game folder
		old, newer string   // what file 20 and file 21 ship
	}{
		"unreal":            {game: unrealGame, old: unrealPaks + "/W_P.pak", newer: "SurrounDead/Content/Paks/mods/W_P.pak"},
		"unreal, reversed":  {game: unrealGame, old: "SurrounDead/Content/Paks/mods/W_P.pak", newer: unrealPaks + "/W_P.pak"},
		"bethesda":          {game: bethesdaGame, both: []string{"enbseries.ini"}, old: "Data/W.esp", newer: "data/W.esp"},
		"bethesda reversed": {game: bethesdaGame, both: []string{"enbseries.ini"}, old: "data/W.esp", newer: "Data/W.esp"},
	} {
		for _, method := range rootMethods {
			t.Run(name+"/"+method.String(), func(t *testing.T) {
				svc, _ := newOriginalsService(t)
				game := tc.game(t, svc, method)
				files := map[string][]byte{tc.old: []byte("20"), tc.newer: []byte("21")}
				for _, f := range tc.both {
					files[f] = []byte("both")
				}
				seedNamedInstalledMod(t, svc, game, "src", "w", "W", "1.0", true, files)
				seedProfileWithMod(t, svc, game.ID, "default", "src", "w", "1.0")
				entry := svc.GetGameCache(game).ModPath(cache.Key{GameID: game.ID, SourceID: "src", ModID: "w", Version: "1.0"})
				require.NoError(t, cache.MarkFileCompleteWithMembers(entry, "20", append([]string{tc.old}, tc.both...)))
				require.NoError(t, cache.MarkFileCompleteWithMembers(entry, "21", append([]string{tc.newer}, tc.both...)))
				row, err := svc.GetInstalledMod(ctx, "src", "w", game.ID, "default")
				require.NoError(t, err)
				row.FileIDs, row.PreviousFileIDs, row.PreviousVersion = []string{"21"}, []string{"20"}, "1.0"
				require.NoError(t, svc.SaveInstalledMod(ctx, row))
				_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
				require.NoError(t, err)

				plan, err := svc.PlanRollback(ctx, game, "default", "src", "w")
				require.NoError(t, err)
				_, err = svc.ApplyRollback(ctx, game, plan, core.RollbackOptions{}, nil)
				require.NoError(t, err)
				at := filepath.Join(game.InstallPath, "SurrounDead", "Content", "Paks", "Mods", "W_P.pak")
				if game.Adapter == bethesda.ID {
					at = filepath.Join(game.ModPath, "W.esp")
				}
				assert.Equal(t, "20", readFileString(t, at))
			})
		}
	}
}
