package core_test

// unreal_flow_test.go drives #697's unreal adapter through the real flows: one
// archive's scripts and paks land in the two folders the game reads, and
// every removal takes both away.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/unreal"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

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
