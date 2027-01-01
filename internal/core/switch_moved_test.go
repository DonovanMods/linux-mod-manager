package core_test

// switch_moved_test.go: a switch between two profiles that share a mod whose
// files belong somewhere else than the outgoing profile put them (#705) -
// the game's adapter changed since, or a folder is spelled another way.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/unreal"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const movedPak = unrealPaks + "/A_P.pak"

// movedFixture is a game whose mod A is deployed by "default" under the
// mod_path, and also in profile "two", which has yet to be switched to. The
// adapter has changed since, so A's pak belongs in the game folder now.
type movedFixture struct {
	svc      *core.Service
	game     *domain.Game
	old, now string // the pak's two places
}

func newMovedFixture(t *testing.T, method domain.LinkMethod, before func(f *movedFixture)) *movedFixture {
	t.Helper()
	ctx := context.Background()
	svc, _ := newOriginalsService(t)
	game := newUnrealGame(t, svc, method)
	game.Adapter = adapter.GenericID
	require.NoError(t, svc.SaveGame(ctx, game))
	f := &movedFixture{svc: svc, game: game,
		old: filepath.Join(game.ModPath, filepath.FromSlash(movedPak)),
		now: filepath.Join(game.InstallPath, filepath.FromSlash(movedPak)),
	}
	seedNamedInstalledMod(t, svc, game, "local", "a", "A", "1.0", true, map[string][]byte{
		movedPak: []byte("pak 1"), "Foo/notes.txt": []byte("notes"), // the second does not move
	})
	seedProfileWithMod(t, svc, game.ID, "default", "local", "a", "1.0")
	if before != nil {
		before(f)
	}
	f.deploy(t, "default")
	require.Equal(t, "pak 1", readFileString(t, f.old))
	_, err := svc.DuplicateProfile(ctx, game.ID, "default", "two")
	require.NoError(t, err)
	f.setAdapter(t, unreal.ID)
	return f
}

func (f *movedFixture) setAdapter(t *testing.T, id string) {
	t.Helper()
	f.game.Adapter = id
	require.NoError(t, f.svc.SaveGame(context.Background(), f.game))
}

func (f *movedFixture) deploy(t *testing.T, profile string) {
	t.Helper()
	_, err := f.svc.DeployProfile(context.Background(), f.game, profile, core.DeployOptions{}, nil)
	require.NoError(t, err)
}

func (f *movedFixture) switchTo(t *testing.T, profile string) *core.SwitchResult {
	t.Helper()
	plan, err := f.svc.PlanProfileSwitch(context.Background(), f.game, profile)
	require.NoError(t, err)
	res, err := f.svc.ApplyProfileSwitch(context.Background(), f.game, plan, nil)
	require.NoError(t, err)
	return res
}

func (f *movedFixture) assertVerified(t *testing.T, profile string) {
	t.Helper()
	report, err := f.svc.VerifyReport(context.Background(), f.game, profile, core.VerifyOptions{}, nil)
	require.NoError(t, err)
	assert.Empty(t, report.Result.Findings)
}

func TestSwitch_TakesAMovedFileFromItsOldPlace(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, nil)
			notes := filepath.Join(f.game.ModPath, "Foo", "notes.txt")
			res := f.switchTo(t, "two")
			assert.Empty(t, res.Warnings)
			assert.Equal(t, "pak 1", readFileString(t, f.now))
			assertAbsent(t, f.old, "switch")
			assertAbsent(t, filepath.Join(f.game.ModPath, "SurrounDead"), "the folders it emptied")
			assert.Equal(t, "notes", readFileString(t, notes), "a file that did not move stays")
			f.assertVerified(t, "two")

			// And back: the outgoing profile knows it has nothing deployed.
			row, err := f.svc.GetInstalledMod(ctx, "local", "a", f.game.ID, "default")
			require.NoError(t, err)
			assert.False(t, row.Deployed)
			assert.True(t, row.Enabled)
			assert.Equal(t, 1, f.switchTo(t, "default").Enabled)
			assert.Equal(t, "pak 1", readFileString(t, f.now))
			assert.Equal(t, "notes", readFileString(t, notes))
			f.assertVerified(t, "default")

			_, err = f.svc.UninstallMod(ctx, f.game, "default", "local", "a", core.UninstallOptions{})
			require.NoError(t, err)
			for _, p := range []string{f.old, f.now, notes} {
				assertAbsent(t, p, "uninstalled")
			}
		})
	}
}

// The profile switched to has another version: the replace goes by the files
// of the profile being left, too.
func TestSwitch_TakesAMovedFileOfAnotherVersion(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, nil)
			key := cache.Key{GameID: f.game.ID, SourceID: "local", ModID: "a", Version: "2.0"}
			require.NoError(t, f.svc.GetGameCache(f.game).Store(key, movedPak, []byte("pak 2")))
			row, err := f.svc.GetInstalledMod(ctx, "local", "a", f.game.ID, "two")
			require.NoError(t, err)
			row.Version = "2.0"
			require.NoError(t, f.svc.SaveInstalledMod(ctx, row))
			require.NoError(t, f.svc.NewProfileManager().UpsertMod(ctx, f.game.ID, "two", domain.ModReference{SourceID: "local", ModID: "a", Version: "2.0"}))

			f.switchTo(t, "two")
			assert.Equal(t, "pak 2", readFileString(t, f.now))
			assertAbsent(t, f.old, "1.0's old place")
			assertAbsent(t, filepath.Join(f.game.ModPath, "Foo", "notes.txt"), "1.0 only")
			f.assertVerified(t, "two")
		})
	}
}

// What the user has at the old place is theirs: a file they changed stays,
// and is named; one lmm had set aside goes back.
func TestSwitch_AMovedFilesOldPlaceIsTheUsers(t *testing.T) {
	for _, method := range rootMethods {
		t.Run("replaced/"+method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, nil)
			require.NoError(t, os.Remove(f.old))
			require.NoError(t, os.WriteFile(f.old, []byte("the user's"), 0o644))
			res := f.switchTo(t, "two")
			assert.Equal(t, "the user's", readFileString(t, f.old))
			assert.Equal(t, "pak 1", readFileString(t, f.now))
			assert.Empty(t, res.Failed)
			assert.Contains(t, strings.Join(res.Warnings, "\n"), movedPak+" was left in place")
		})
		t.Run("set aside/"+method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, func(f *movedFixture) {
				require.NoError(t, os.MkdirAll(filepath.Dir(f.old), 0o755))
				require.NoError(t, os.WriteFile(f.old, []byte("the user's"), 0o644))
			})
			f.switchTo(t, "two")
			assert.Equal(t, "the user's", readFileString(t, f.old), "put back")
			assert.Equal(t, "pak 1", readFileString(t, f.now))
		})
	}
}

// The old place is another spelling of the folder (#704), which another mod
// of the profile switched to may have now.
func TestSwitch_AMovedFilesOldPlaceMayBeAnotherMods(t *testing.T) {
	ctx := context.Background()
	for _, order := range [][]string{{"a"}, {"a", "b"}, {"b", "a"}} {
		for _, method := range rootMethods {
			t.Run(strings.Join(order, " then ")+"/"+method.String(), func(t *testing.T) {
				svc, _ := newOriginalsService(t)
				game := newUnrealGame(t, svc, method)
				paks := filepath.Join(game.InstallPath, "SurrounDead", "Content", "Paks")
				require.NoError(t, os.Rename(filepath.Join(paks, "Mods"), filepath.Join(paks, "mods")))
				seed := func(id, folder string) {
					seedNamedInstalledMod(t, svc, game, "local", id, id, "1.0", true, map[string][]byte{"SurrounDead/Content/Paks/" + folder + "/S_P.pak": []byte(id)})
				}
				// a's entry says Mods, and mods is what there is; b's says mods.
				seed("a", "Mods")
				seed("b", "mods")
				seedProfileWithMod(t, svc, game.ID, "default", "local", "a", "1.0")
				_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
				require.NoError(t, err)
				pm := svc.NewProfileManager()
				_, err = pm.Create(ctx, game.ID, "two")
				require.NoError(t, err)
				for _, id := range order {
					require.NoError(t, pm.UpsertMod(ctx, game.ID, "two", domain.ModReference{SourceID: "local", ModID: id, Version: "1.0"}))
				}
				require.NoError(t, os.Mkdir(filepath.Join(paks, "Mods"), 0o755))
				plan, err := svc.PlanProfileSwitch(ctx, game, "two")
				require.NoError(t, err)
				_, err = svc.ApplyProfileSwitch(ctx, game, plan, nil)
				require.NoError(t, err)
				assert.Equal(t, "a", readFileString(t, filepath.Join(paks, "Mods", "S_P.pak")))
				if len(order) == 1 {
					assertAbsent(t, filepath.Join(paks, "mods", "S_P.pak"), "moved")
					return
				}
				assert.Equal(t, "b", readFileString(t, filepath.Join(paks, "mods", "S_P.pak")))
			})
		}
	}
}

// A mod the switch could not deploy keeps the files it has.
func TestSwitch_AFailedDeployLeavesTheOldPlace(t *testing.T) {
	f := newMovedFixture(t, domain.LinkSymlink, nil)
	require.NoError(t, os.RemoveAll(filepath.Dir(f.now)))
	require.NoError(t, os.WriteFile(filepath.Dir(f.now), []byte("in the way"), 0o644))
	plan, err := f.svc.PlanProfileSwitch(context.Background(), f.game, "two")
	require.NoError(t, err)
	res, err := f.svc.ApplyProfileSwitch(context.Background(), f.game, plan, nil)
	require.Error(t, err)
	require.NotEmpty(t, res.Failed)
	assert.Equal(t, "pak 1", readFileString(t, f.old))
}

// movedSource serves one file of mod a, 2.0's.
type movedSource struct{ *mockSourceWithDownloads }

func (movedSource) GetModFiles(context.Context, *domain.Mod) ([]domain.DownloadableFile, error) {
	return []domain.DownloadableFile{{ID: "20", Name: "A", FileName: "a.zip", Version: "2.0", IsPrimary: true, Category: "MAIN"}}, nil
}

// The same when the switch downloads the version it puts there.
func TestSwitch_TakesAMovedFileOfAnInstalledVersion(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			src := movedSource{newMockSourceWithDownloads("src")}
			t.Cleanup(src.Close)
			src.AddDownload("20", createTestZipBytes(t, map[string]string{"A_P.pak": "pak 2"}))
			src.AddMod("surroundead", &domain.Mod{ID: "a", SourceID: "src", Name: "A", Version: "2.0", GameID: "surroundead"})
			svc.RegisterSource(src)
			game := newUnrealGame(t, svc, method)
			game.Adapter = adapter.GenericID
			require.NoError(t, svc.SaveGame(ctx, game))
			seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, map[string][]byte{movedPak: []byte("pak 1")})
			seedProfileWithMod(t, svc, game.ID, "default", "src", "a", "1.0")
			_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			pm := svc.NewProfileManager()
			_, err = pm.Create(ctx, game.ID, "two")
			require.NoError(t, err)
			require.NoError(t, pm.UpsertMod(ctx, game.ID, "two", domain.ModReference{SourceID: "src", ModID: "a", Version: "2.0", FileIDs: []string{"20"}}))
			game.Adapter = unreal.ID
			require.NoError(t, svc.SaveGame(ctx, game))

			plan, err := svc.PlanProfileSwitch(ctx, game, "two")
			require.NoError(t, err)
			require.Len(t, plan.ToInstall, 1)
			_, err = svc.ApplyProfileSwitch(ctx, game, plan, nil)
			require.NoError(t, err)
			assert.Equal(t, "pak 2", readFileString(t, filepath.Join(game.InstallPath, filepath.FromSlash(movedPak))))
			assertAbsent(t, filepath.Join(game.ModPath, filepath.FromSlash(movedPak)), "1.0's old place")
		})
	}
}
