package core_test

// unreal_switch_test.go covers a game switched to the unreal adapter with
// mods already installed (#697 review): verify --fix never takes a file out of
// the game that belongs somewhere else now, and a deploy moves it.

import (
	"context"
	"fmt"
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

func TestUnreal_VerifyFixKeepsAFileThatBelongsElsewhereAfterTheSwitch(t *testing.T) {
	ctx := context.Background()
	const member = "SurrounDead/Content/Paks/~mods/x_P.pak"
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			game := newUnrealGame(t, svc, method)
			game.Adapter = adapter.GenericID
			require.NoError(t, svc.SaveGame(ctx, game))
			seedNamedInstalledMod(t, svc, game, "src", "x", "X", "1.0", true, map[string][]byte{member: []byte("pak")})
			seedProfileWithMod(t, svc, game.ID, "default", "src", "x", "1.0")
			_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			before := filepath.Join(game.ModPath, filepath.FromSlash(member))
			after := filepath.Join(game.InstallPath, filepath.FromSlash(member))
			require.Equal(t, "pak", readFileString(t, before))

			game.Adapter = unreal.ID
			require.NoError(t, svc.SaveGame(ctx, game))
			for _, fix := range []bool{false, true, true} {
				report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Fix: fix, Force: true}, nil)
				require.NoError(t, err)
				assert.Equal(t, "pak", readFileString(t, before), "fix=%v: the only deployed copy stays", fix)
				stale := findingsWithStatus(report.Result, "stale_deployment")
				require.Len(t, stale, 1, "fix=%v: %+v", fix, report.Result.Findings)
				assert.False(t, stale[0].Fixable)
				assert.Contains(t, stale[0].Note, "<game root>/"+member)
				assert.Contains(t, stale[0].FixableReason, "lmm deploy")
				assert.Positive(t, report.Result.Warnings, "it is not reported as fine")
			}

			_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, "pak", readFileString(t, after), "deploy moves it")
			_, err = os.Lstat(before)
			assert.ErrorIs(t, err, os.ErrNotExist)
			report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Fix: true, Force: true}, nil)
			require.NoError(t, err)
			assert.Empty(t, findingsWithStatus(report.Result, "stale_deployment"))
		})
	}
}

// The other way a mod's files move: the cache lost the pak, and --fix
// downloads it again, laid out by the new adapter. The deployed copy is not
// removed before a deploy has put the new one in place.
func TestUnreal_VerifyFixKeepsAFileItsRedownloadLaysOutElsewhere(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			game := newUnrealGame(t, svc, method)
			game.Adapter = adapter.GenericID
			require.NoError(t, svc.SaveGame(ctx, game))
			src := &sameVersionSwapSource{mockSourceWithDownloads: newMockSourceWithDownloads("src")}
			t.Cleanup(src.Close)
			src.AddDownload("20", createTestZipBytes(t, map[string]string{"SD/enabled.txt": "", "SD/Scripts/main.lua": "lua", "SD_P.pak": "pak"}))
			src.AddMod(game.ID, &domain.Mod{ID: "mod1", SourceID: "src", Name: "SD", Version: "1.0", GameID: game.ID})
			svc.RegisterSource(src)
			require.NoError(t, svc.NewProfileManager().AddMod(ctx, game.ID, "default",
				domain.ModReference{SourceID: "src", ModID: "mod1", Version: "1.0", FileIDs: []string{"20"}}))
			applyProfile(t, svc, game, "default")
			before := filepath.Join(game.ModPath, "SD_P.pak")
			after := filepath.Join(game.InstallPath, filepath.FromSlash(unrealPaks), "SD_P.pak")
			require.Equal(t, "pak", readFileString(t, before))

			loseMember(t, svc.GetGameCache(game), cache.Key{GameID: game.ID, SourceID: "src", ModID: "mod1", Version: "1.0"}, "SD_P.pak", "20")
			game.Adapter = unreal.ID
			require.NoError(t, svc.SaveGame(ctx, game))
			verifyFix := func() *core.VerifyResult {
				t.Helper()
				report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Fix: true, Force: true}, nil)
				require.NoError(t, err)
				return report.Result
			}

			result := verifyFix()
			_, err := os.Lstat(before)
			require.NoError(t, err, "still deployed: %+v", result.Findings)
			require.Len(t, findingsWithStatus(result, "stale_deployment"), 1, "%+v", result.Findings)

			_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, "pak", readFileString(t, after))
			assertAbsent(t, before, "deploy moves it")
			assert.Equal(t, "lua", readFileString(t, filepath.Join(game.ModPath, "SD", "Scripts", "main.lua")))

			result = verifyFix()
			assert.Equal(t, "pak", readFileString(t, after))
			assert.Zero(t, result.Warnings+result.Issues, "%+v", result.Findings)
		})
	}
}

// A mod installed before the switch that had replaced UE4SS's own mods.txt
// still gives it back: what lmm would not deploy today is still lmm's to
// remove.
func TestUnreal_RemovingAModInstalledBeforeTheSwitchRestoresModsTxt(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		for _, removal := range []string{"uninstall", "purge"} {
			t.Run(method.String()+" "+removal, func(t *testing.T) {
				svc, _ := newOriginalsService(t)
				game := newUnrealGame(t, svc, method)
				game.Adapter = adapter.GenericID
				require.NoError(t, svc.SaveGame(ctx, game))
				seedNamedInstalledMod(t, svc, game, "src", "x", "X", "1.0", true, map[string][]byte{"mods.txt": []byte("the mod's")})
				seedProfileWithMod(t, svc, game.ID, "default", "src", "x", "1.0")
				_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
				require.NoError(t, err)
				list := filepath.Join(game.ModPath, "mods.txt")
				require.Equal(t, "the mod's", readFileString(t, list))

				game.Adapter = unreal.ID
				require.NoError(t, svc.SaveGame(ctx, game))
				_, err = svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Fix: true, Force: true}, nil)
				require.NoError(t, err)
				require.Equal(t, "the mod's", readFileString(t, list), "verify leaves it")

				if removal == "purge" {
					plan, err := svc.PlanPurge(ctx, game, "default", core.PurgeOptions{})
					require.NoError(t, err)
					_, err = svc.ApplyPurge(ctx, game, plan, core.PurgeOptions{}, nil)
					require.NoError(t, err)
				} else {
					_, err = svc.UninstallMod(ctx, game, "default", "src", "x", core.UninstallOptions{})
					require.NoError(t, err)
				}
				assert.Equal(t, "Keybinds : 1", readFileString(t, list))
			})
		}
	}
}

// The same mod downloaded again after the switch: its mods.txt is now a file
// lmm keeps in the cache, and the deploy takes the old one away and gives
// UE4SS's back.
func TestUnreal_ADeployAfterARedownloadRestoresModsTxt(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			game := newUnrealGame(t, svc, method)
			game.Adapter = adapter.GenericID
			require.NoError(t, svc.SaveGame(ctx, game))
			files := map[string][]byte{"mods.txt": []byte("the mod's"), "M/enabled.txt": nil, "M/Scripts/main.lua": []byte("lua")}
			seedNamedInstalledMod(t, svc, game, "src", "x", "X", "1.0", true, files)
			seedProfileWithMod(t, svc, game.ID, "default", "src", "x", "1.0")
			_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)

			game.Adapter = unreal.ID
			require.NoError(t, svc.SaveGame(ctx, game))
			entry, key := svc.GetGameCache(game), cache.Key{GameID: game.ID, SourceID: "src", ModID: "x", Version: "1.0"}
			require.NoError(t, os.Remove(entry.GetFilePath(key, "mods.txt")))
			require.NoError(t, entry.Store(key, "not-deployed/mods.txt", files["mods.txt"]))

			_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, "Keybinds : 1", readFileString(t, filepath.Join(game.ModPath, "mods.txt")))
			assert.Equal(t, "lua", readFileString(t, filepath.Join(game.ModPath, "M", "Scripts", "main.lua")))
		})
	}
}

// For any adapter: a deployed file whose cache member is gone is not taken
// for a moved one because another member has its name. It may be the last
// copy, and a deploy leaves it.
func TestDeploy_KeepsALastCopyThatSharesAnotherMembersName(t *testing.T) {
	ctx := context.Background()
	for _, overridden := range []bool{false, true} {
		t.Run(fmt.Sprintf("overridden=%v", overridden), func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			game := newUnrealGame(t, svc, domain.LinkCopy)
			game.Adapter = adapter.GenericID
			require.NoError(t, svc.SaveGame(ctx, game))
			seedNamedInstalledMod(t, svc, game, "local", "p", "P", "1.0", true, map[string][]byte{"a/config.ini": []byte("only copy")})
			seedProfileWithMod(t, svc, game.ID, "default", "local", "p", "1.0")
			if overridden {
				seedNamedInstalledMod(t, svc, game, "src", "q", "Q", "1.0", true, map[string][]byte{"b/config.ini": []byte("Q's")})
				seedProfileWithMod(t, svc, game.ID, "default", "src", "q", "1.0")
			}
			_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)

			entry, key := svc.GetGameCache(game), cache.Key{GameID: game.ID, SourceID: "local", ModID: "p", Version: "1.0"}
			require.NoError(t, os.Remove(entry.GetFilePath(key, "a/config.ini")))
			require.NoError(t, entry.Store(key, "b/config.ini", []byte("another file")))
			require.NoError(t, cache.StampKey(entry.ModPath(key), key)) // as an import does

			_, err = svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Fix: true, Force: true}, nil)
			require.NoError(t, err)
			_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, "only copy", readFileString(t, filepath.Join(game.ModPath, "a", "config.ini")))
		})
	}
}

// An update that fails partway puts back every old file it took out, at the
// path it was at - also one the adapter would deploy elsewhere now (#700).
func TestUnreal_AFailedUpdateAfterTheSwitchPutsTheOldFilesBack(t *testing.T) {
	ctx := context.Background()
	const pak = "SurrounDead/Content/Paks/Mods/A_P.pak"
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			game := newUnrealGame(t, svc, method)
			game.Adapter = adapter.GenericID
			require.NoError(t, svc.SaveGame(ctx, game))
			seedNamedInstalledMod(t, svc, game, domain.SourceLocal, "a", "A", "1.0", true, map[string][]byte{
				pak: []byte("pak 1"), "SurrounDead/Content/Paks/Mods/gone_P.pak": []byte("gone"),
			})
			seedProfileWithMod(t, svc, game.ID, "default", domain.SourceLocal, "a", "1.0")
			_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			before := filepath.Join(game.ModPath, filepath.FromSlash(pak))
			require.Equal(t, "pak 1", readFileString(t, before))
			// The user took one out: an update does not put it back.
			gone := filepath.Join(filepath.Dir(before), "gone_P.pak")
			require.NoError(t, os.Remove(gone))

			game.Adapter = unreal.ID
			require.NoError(t, svc.SaveGame(ctx, game))
			report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{}, nil)
			require.NoError(t, err)
			for _, f := range report.Result.Findings {
				if filepath.Base(f.FileID) == "gone_P.pak" {
					assert.NotContains(t, f.Note, "content", "nothing is there to differ")
				}
			}

			// A regular file where 2.0 needs its script mod's folder.
			require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "Blocked"), []byte("in the way"), 0o644))
			archive := filepath.Join(t.TempDir(), "A-2.0.zip")
			createImportTestZip(t, archive, map[string]string{
				"A_P.pak": "pak 2", "Blocked/enabled.txt": "", "Blocked/Scripts/main.lua": "lua",
			})
			plan, err := svc.PlanUpdateFromArchive(ctx, game, "default", domain.SourceLocal, "a", archive, core.UpdateFromArchiveOptions{Version: "2.0"})
			require.NoError(t, err)
			_, err = svc.ApplyUpdateFromArchive(ctx, game, plan, core.UpdateFromArchiveOptions{Version: "2.0"}, nil)
			require.Error(t, err)

			assert.Equal(t, "pak 1", readFileString(t, before), "back where it was")
			_, err = os.Lstat(filepath.Join(game.InstallPath, filepath.FromSlash(pak)))
			assert.ErrorIs(t, err, os.ErrNotExist, "and only there")
			_, err = os.Lstat(gone)
			assert.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

// Wherever the update fails and whatever 2.0 ships, the old files end up
// where they were, by their records, and nowhere else (#700 review).
func TestUnreal_AFailedUpdateAfterTheSwitchLeavesOneCopy(t *testing.T) {
	ctx := context.Background()
	const pak = "SurrounDead/Content/Paks/Mods/A_P.pak"
	for name, tc := range map[string]struct {
		files map[string]string // 2.0's, beside the one that cannot be placed
		mine  bool              // the user has a file at the pak's new place
		anew  bool              // the cached copy was laid out again since
	}{
		"2.0 drops the pak":                                   {files: map[string]string{"B_P.pak": "b"}},
		"2.0 placed its pak":                                  {files: map[string]string{"A_P.pak": "pak 2"}},
		"2.0 placed its pak over the users":                   {files: map[string]string{"A_P.pak": "pak 2"}, mine: true},
		"2.0 ships a file at an old place":                    {files: map[string]string{"Foo/enabled.txt": "", "Foo/Scripts/main.lua": "lua", "Foo/notes.txt": "notes 2"}},
		"the cached copy was laid out anew":                   {files: map[string]string{"A_P.pak": "pak 2"}, anew: true},
		"laid out anew, and 2.0 ships a file at an old place": {anew: true, files: map[string]string{"Foo/enabled.txt": "", "Foo/Scripts/main.lua": "lua", "Foo/notes.txt": "notes 2"}},
	} {
		for _, method := range rootMethods {
			t.Run(name+"/"+method.String(), func(t *testing.T) {
				svc, _ := newOriginalsService(t)
				game := newUnrealGame(t, svc, method)
				game.Adapter = adapter.GenericID
				require.NoError(t, svc.SaveGame(ctx, game))
				seedNamedInstalledMod(t, svc, game, domain.SourceLocal, "a", "A", "1.0", true, map[string][]byte{
					pak: []byte("pak 1"), "Foo/notes.txt": []byte("notes 1"),
				})
				seedProfileWithMod(t, svc, game.ID, "default", domain.SourceLocal, "a", "1.0")
				_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
				require.NoError(t, err)
				before := filepath.Join(game.ModPath, filepath.FromSlash(pak))
				notes := filepath.Join(game.ModPath, "Foo", "notes.txt")
				now := filepath.Join(game.InstallPath, filepath.FromSlash(pak))

				game.Adapter = unreal.ID
				require.NoError(t, svc.SaveGame(ctx, game))
				if tc.mine {
					require.NoError(t, os.WriteFile(now, []byte("mine"), 0o644))
				}
				if tc.anew {
					entry, key := svc.GetGameCache(game), cache.Key{GameID: game.ID, SourceID: domain.SourceLocal, ModID: "a", Version: "1.0"}
					require.NoError(t, os.Remove(entry.GetFilePath(key, pak)))
					require.NoError(t, entry.Store(key, "A_P.pak", []byte("pak 1")))
					require.NoError(t, os.Remove(entry.GetFilePath(key, "Foo/notes.txt")))
					require.NoError(t, entry.Store(key, "not-deployed/notes.txt", []byte("notes 1")))
				}

				// A regular file where 2.0 needs a folder, last in its order.
				require.NoError(t, os.WriteFile(filepath.Join(game.InstallPath, "SurrounDead", "Content", "Paks", "~mods"), []byte("in the way"), 0o644))
				files := map[string]string{"~mods/z_P.pak": "z"}
				for n, body := range tc.files {
					files[n] = body
				}
				archive := filepath.Join(t.TempDir(), "A-2.0.zip")
				createImportTestZip(t, archive, files)
				opts := core.UpdateFromArchiveOptions{Version: "2.0"}
				plan, err := svc.PlanUpdateFromArchive(ctx, game, "default", domain.SourceLocal, "a", archive, opts)
				require.NoError(t, err)
				_, err = svc.ApplyUpdateFromArchive(ctx, game, plan, opts, nil)
				require.Error(t, err)

				assert.Equal(t, "pak 1", readFileString(t, before), "back where it was")
				assert.Equal(t, "notes 1", readFileString(t, notes))
				if tc.mine {
					assert.Equal(t, "mine", readFileString(t, now), "the user's file is back")
				} else {
					assertAbsent(t, now, "only where it was")
				}
			})
		}
	}
}
