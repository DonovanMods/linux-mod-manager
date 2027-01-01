package core_test

// switch_moved_test.go: a switch between two profiles that share a mod whose
// files belong somewhere else than the outgoing profile put them (#705) -
// the game's adapter changed since, or a folder is spelled another way.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/bepinex"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/unreal"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"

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
	require.FileExists(t, f.old)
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

// storeTwo makes A 2.0, the pak alone, in profile "two".
func (f *movedFixture) storeTwo(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	key := cache.Key{GameID: f.game.ID, SourceID: "local", ModID: "a", Version: "2.0"}
	require.NoError(t, f.svc.GetGameCache(f.game).Store(key, movedPak, []byte("pak 2")))
	row, err := f.svc.GetInstalledMod(ctx, "local", "a", f.game.ID, "two")
	require.NoError(t, err)
	row.Version = "2.0"
	require.NoError(t, f.svc.SaveInstalledMod(ctx, row))
	require.NoError(t, f.svc.NewProfileManager().UpsertMod(ctx, f.game.ID, "two", domain.ModReference{SourceID: "local", ModID: "a", Version: "2.0"}))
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
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, nil)
			f.storeTwo(t)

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

// failSwitch is a switch to profile that cannot deploy A, whose new folder is
// not one; the folder can be made again afterwards.
func (f *movedFixture) failSwitch(t *testing.T, profile string) {
	t.Helper()
	dir := filepath.Dir(f.now)
	require.NoError(t, os.RemoveAll(dir))
	require.NoError(t, os.WriteFile(dir, []byte("in the way"), 0o644))
	plan, err := f.svc.PlanProfileSwitch(context.Background(), f.game, profile)
	require.NoError(t, err)
	res, err := f.svc.ApplyProfileSwitch(context.Background(), f.game, plan, nil)
	require.Error(t, err)
	require.NotEmpty(t, res.Failed)
	require.NoError(t, os.Remove(dir))
}

// assertMoved checks that A's pak is at its new place only, and that
// uninstalling A under profile leaves neither.
func (f *movedFixture) assertMoved(t *testing.T, profile string) {
	t.Helper()
	assert.Equal(t, "pak 1", readFileString(t, f.now))
	assertAbsent(t, f.old, "moved")
	_, err := f.svc.UninstallMod(context.Background(), f.game, profile, "local", "a", core.UninstallOptions{})
	require.NoError(t, err)
	assertAbsent(t, f.now, "uninstalled")
	assertAbsent(t, f.old, "uninstalled")
}

// A mod the switch could not deploy keeps the files it has, until whatever
// deploys it under the new profile takes them away.
func TestSwitch_AFailedDeployLeavesTheOldPlace(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run("deploy/"+method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, nil)
			f.failSwitch(t, "two")
			assert.Equal(t, "pak 1", readFileString(t, f.old))
			f.deploy(t, "two")
			f.assertMoved(t, "two")
		})
		t.Run("profile apply/"+method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, nil)
			pm := f.svc.NewProfileManager()
			_, err := pm.Create(ctx, f.game.ID, "three")
			require.NoError(t, err)
			require.NoError(t, pm.UpsertMod(ctx, f.game.ID, "three", domain.ModReference{SourceID: "local", ModID: "a", Version: "1.0"}))
			f.failSwitch(t, "three")
			assert.Equal(t, "pak 1", readFileString(t, f.old))
			plan, err := f.svc.PlanProfileApply(ctx, f.game, "three")
			require.NoError(t, err)
			_, err = f.svc.ApplyProfileApply(ctx, f.game, plan, core.ProfileApplyOptions{}, nil)
			require.NoError(t, err)
			f.assertMoved(t, "three")
		})
	}
}

// A file at the mod's place that the switch does not record is not one that
// moved: here the user's own link, where lmm's was.
func TestSwitch_TheUsersLinkAtAnUnmovedPlaceStays(t *testing.T) {
	for _, moves := range []bool{false, true} {
		for _, method := range rootMethods {
			t.Run(fmt.Sprintf("others move %v/%s", moves, method), func(t *testing.T) {
				f := newMovedFixture(t, method, nil)
				if !moves {
					f.setAdapter(t, adapter.GenericID)
				}
				mine := filepath.Join(t.TempDir(), "mine.txt")
				require.NoError(t, os.WriteFile(mine, []byte("mine"), 0o644))
				notes := filepath.Join(f.game.ModPath, "Foo", "notes.txt")
				require.NoError(t, os.Remove(notes))
				require.NoError(t, os.Symlink(mine, notes))
				res := f.switchTo(t, "two")
				assert.Equal(t, "mine", readFileString(t, notes))
				assert.Equal(t, 1, strings.Count(strings.Join(res.Warnings, "\n"), "notes.txt"), "%q", res.Warnings)
			})
		}
	}
}

// Nor is the user's own link at the old place lmm's to take.
func TestSwitch_TheUsersLinkAtAMovedPlaceStays(t *testing.T) {
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, nil)
			mine := filepath.Join(t.TempDir(), "mine.pak")
			require.NoError(t, os.WriteFile(mine, []byte("mine"), 0o644))
			require.NoError(t, os.Remove(f.old))
			require.NoError(t, os.Symlink(mine, f.old))
			f.switchTo(t, "two")
			assert.Equal(t, "mine", readFileString(t, f.old))
			assert.Equal(t, "pak 1", readFileString(t, f.now))
		})
	}
}

// The adapter now only seeds the mod's config, where it is: it has not
// moved, and with it gone the mod would have none.
func TestSwitch_AFileThatIsOnlySeededNowStays(t *testing.T) {
	ctx := context.Background()
	for _, edited := range []bool{false, true} {
		for _, method := range rootMethods {
			t.Run(fmt.Sprintf("edited %v/%s", edited, method), func(t *testing.T) {
				svc, _ := newOriginalsService(t)
				svc.RegisterAdapter(bepinex.New())
				root := t.TempDir()
				game := &domain.Game{ID: "v", Name: "V", InstallPath: root, ModPath: root, LinkMethod: method, LinkMethodExplicit: true, Adapter: adapter.GenericID}
				require.NoError(t, svc.SaveGame(ctx, game))
				_, err := svc.NewProfileManager().CreateOrResetDefaultAfterGameSave(ctx, game.ID)
				require.NoError(t, err)
				seedNamedInstalledMod(t, svc, game, "local", "a", "A", "1.0", true, map[string][]byte{
					"BepInEx/plugins/a.dll": []byte("dll"), "BepInEx/config/a.cfg": []byte("cfg"),
				})
				seedProfileWithMod(t, svc, game.ID, "default", "local", "a", "1.0")
				_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
				require.NoError(t, err)
				_, err = svc.DuplicateProfile(ctx, game.ID, "default", "two")
				require.NoError(t, err)
				cfg, want := filepath.Join(root, "BepInEx", "config", "a.cfg"), "cfg"
				if edited {
					want = "edited"
					require.NoError(t, os.WriteFile(cfg, []byte(want), 0o644))
				}
				game.Adapter = bepinex.ID
				require.NoError(t, svc.SaveGame(ctx, game))

				plan, err := svc.PlanProfileSwitch(ctx, game, "two")
				require.NoError(t, err)
				_, err = svc.ApplyProfileSwitch(ctx, game, plan, nil)
				require.NoError(t, err)
				assert.Equal(t, want, readFileString(t, cfg))
				assert.Equal(t, "dll", readFileString(t, filepath.Join(root, "BepInEx", "plugins", "a.dll")))
			})
		}
	}
}

// The old place and the new one are two names for one file: a linked folder
// here, and the same on a file system that ignores case.
func TestSwitch_TheOldPlaceIsTheNewOneByAnotherName(t *testing.T) {
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, func(f *movedFixture) {
				require.NoError(t, os.Symlink(filepath.Join(f.game.InstallPath, "SurrounDead"), filepath.Join(f.game.ModPath, "SurrounDead")))
			})
			require.Equal(t, "pak 1", readFileString(t, f.now), "one file")
			f.switchTo(t, "two")
			assert.Equal(t, "pak 1", readFileString(t, f.now))
		})
	}
}

// A switch between two profiles that both have the mod deployed still takes
// away a copy at its old place: one an earlier lmm left, one it could not
// remove before, or the only one there is.
func TestSwitch_TakesALeftoverFromItsOldPlace(t *testing.T) {
	ctx := context.Background()
	t.Run("an earlier lmm's", func(t *testing.T) {
		for _, method := range rootMethods {
			t.Run(method.String(), func(t *testing.T) {
				f := newMovedFixture(t, method, nil)
				require.NoError(t, f.svc.ExecForTest(ctx, `CREATE TABLE before705 AS SELECT * FROM deployed_files`))
				old, err := os.Readlink(f.old)
				link := err == nil
				f.switchTo(t, "two")
				// The state the switch left before #705.
				require.NoError(t, os.MkdirAll(filepath.Dir(f.old), 0o755))
				if link {
					require.NoError(t, os.Symlink(old, f.old))
				} else {
					require.NoError(t, os.WriteFile(f.old, []byte("pak 1"), 0o644))
				}
				require.NoError(t, f.svc.ExecForTest(ctx, `INSERT INTO deployed_files SELECT * FROM before705`))
				require.NoError(t, f.svc.ExecForTest(ctx, `DROP TABLE before705`))
				require.NoError(t, f.svc.ExecForTest(ctx, `UPDATE installed_mods SET deployed = 1`))

				f.switchTo(t, "default")
				res := f.switchTo(t, "two")
				assert.Empty(t, res.Warnings)
				f.assertMoved(t, "two")
			})
		}
	})
	t.Run("not removed before", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes to a read-only folder")
		}
		f := newMovedFixture(t, domain.LinkSymlink, nil)
		require.NoError(t, os.Chmod(filepath.Dir(f.old), 0o555))
		t.Cleanup(func() { _ = os.Chmod(filepath.Dir(f.old), 0o755) })
		res := f.switchTo(t, "two")
		assert.Contains(t, strings.Join(res.Warnings, "\n"), "could not remove old files of A")
		assert.Equal(t, "pak 1", readFileString(t, f.now))
		require.NoError(t, os.Chmod(filepath.Dir(f.old), 0o755))
		f.switchTo(t, "default")
		f.switchTo(t, "two")
		f.assertMoved(t, "two")
	})
	t.Run("the only one", func(t *testing.T) {
		for _, method := range rootMethods {
			t.Run(method.String(), func(t *testing.T) {
				f := newMovedFixture(t, method, nil)
				f.switchTo(t, "two")
				f.switchTo(t, "default") // both deployed, at the new place
				f.setAdapter(t, adapter.GenericID)
				f.deploy(t, "default")
				require.Equal(t, "pak 1", readFileString(t, f.old))
				f.setAdapter(t, unreal.ID)
				f.switchTo(t, "two")
				f.assertMoved(t, "two")
			})
		}
	})
}

// A file the user changed that two profiles deployed at the old place is
// named once: the deploy's own removal found it first.
func TestDeploy_NamesAChangedFileAtTheOldPlaceOnce(t *testing.T) {
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, nil)
			f.setAdapter(t, adapter.GenericID)
			f.switchTo(t, "two")
			require.NoError(t, os.Remove(f.old))
			require.NoError(t, os.WriteFile(f.old, []byte("the user's"), 0o644))
			f.setAdapter(t, unreal.ID)
			res, err := f.svc.DeployProfile(context.Background(), f.game, "two", core.DeployOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, "the user's", readFileString(t, f.old))
			assert.Equal(t, "pak 1", readFileString(t, f.now))
			said := strings.Join(append(res.Warnings, res.Notes...), "\n")
			assert.Equal(t, 1, strings.Count(said, "A_P.pak"), said)
		})
	}
}

// A switch that deploys a mod only for its old file does not take a file it
// shares from the mod that wins it.
func TestSwitch_ALeftoversModTakesNoSharedFile(t *testing.T) {
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, func(f *movedFixture) {
				seedNamedInstalledMod(t, f.svc, f.game, "local", "c", "C", "1.0", true, map[string][]byte{"Foo/notes.txt": []byte("C's")})
				seedProfileWithMod(t, f.svc, f.game.ID, "default", "local", "c", "1.0")
			})
			notes := filepath.Join(f.game.ModPath, "Foo", "notes.txt")
			f.switchTo(t, "two")
			f.switchTo(t, "default")
			f.setAdapter(t, adapter.GenericID)
			f.deploy(t, "default")
			f.setAdapter(t, unreal.ID)
			require.Equal(t, "C's", readFileString(t, notes))
			assert.Equal(t, 1, f.switchTo(t, "two").Enabled)
			assert.Equal(t, "C's", readFileString(t, notes))
			f.assertVerified(t, "two")
			f.assertMoved(t, "two")
			assert.Equal(t, "C's", readFileString(t, notes), "C is still installed")
		})
	}
}

// It does take one whose holder is not there, or will not be: the holder's
// record says only that it was, and nothing else would place the file.
func TestSwitch_ALeftoversModTakesAFileItsHolderGivesUp(t *testing.T) {
	ctx := context.Background()
	editTwo := func(t *testing.T, f *movedFixture, edit func(*domain.Profile)) {
		p, err := config.LoadProfile(f.svc.ConfigDir(), f.game.ID, "two")
		require.NoError(t, err)
		edit(p)
		require.NoError(t, config.SaveProfile(f.svc.ConfigDir(), p))
	}
	for _, tc := range []struct {
		name   string
		holder map[string][]byte
		change func(t *testing.T, f *movedFixture)
	}{
		{"its file is not on disk", map[string][]byte{movedPak: []byte("pak C")}, func(t *testing.T, f *movedFixture) {
			_, err := f.svc.DisableMod(ctx, f.game, "default", "src", "mod1")
			require.NoError(t, err)
		}},
		{"turned off", map[string][]byte{"Foo/notes.txt": []byte("C's")}, func(t *testing.T, f *movedFixture) {
			editTwo(t, f, func(p *domain.Profile) { p.FindRef("src", "mod1").Disabled = true })
		}},
		{"taken out", map[string][]byte{"Foo/notes.txt": []byte("C's")}, func(t *testing.T, f *movedFixture) {
			editTwo(t, f, func(p *domain.Profile) { p.Mods = p.Mods[:1] })
		}},
		{"replaced", map[string][]byte{"Foo/notes.txt": []byte("C's")}, func(t *testing.T, f *movedFixture) {
			editTwo(t, f, func(p *domain.Profile) { r := p.FindRef("src", "mod1"); r.Version, r.FileIDs = "1.0", nil })
		}},
	} {
		for _, method := range rootMethods {
			t.Run(tc.name+"/"+method.String(), func(t *testing.T) {
				f := newMovedFixture(t, method, func(f *movedFixture) {
					src := newTwoVersionSource(t)
					src.AddMod(f.game.ID, &domain.Mod{ID: "mod1", SourceID: "src", Name: "C", Version: "1.5", GameID: f.game.ID})
					f.svc.RegisterSource(src)
					f.game.SourceIDs = map[string]string{"src": f.game.ID}
					require.NoError(t, f.svc.SaveGame(ctx, f.game))
					seedNamedInstalledMod(t, f.svc, f.game, "src", "mod1", "C", "1.5", true, tc.holder)
					seedProfileWithMod(t, f.svc, f.game.ID, "default", "src", "mod1", "1.5")
				})
				f.switchTo(t, "two")
				f.switchTo(t, "default")
				if _, pak := tc.holder[movedPak]; pak {
					tc.change(t, f)
				}
				f.setAdapter(t, adapter.GenericID)
				f.deploy(t, "default")
				f.setAdapter(t, unreal.ID)
				if _, pak := tc.holder[movedPak]; !pak {
					tc.change(t, f)
				}
				f.switchTo(t, "two")
				assert.Equal(t, "notes", readFileString(t, filepath.Join(f.game.ModPath, "Foo", "notes.txt")))
				assert.Equal(t, "pak 1", readFileString(t, f.now))
				assertAbsent(t, f.old, "moved")
			})
		}
	}
}

// A record its mod's row no longer stands behind holds nothing: the file is
// A's then, and goes with A.
func TestSwitch_ALeftoversModTakesAFileOfAModThatIsOff(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, func(f *movedFixture) {
				seedNamedInstalledMod(t, f.svc, f.game, "local", "c", "C", "1.0", true, map[string][]byte{"Foo/notes.txt": []byte("C's")})
				seedProfileWithMod(t, f.svc, f.game.ID, "default", "local", "c", "1.0")
			})
			f.switchTo(t, "two")
			f.switchTo(t, "default")
			_, err := f.svc.DisableMod(ctx, f.game, "default", "local", "c")
			require.NoError(t, err)
			p, err := config.LoadProfile(f.svc.ConfigDir(), f.game.ID, "two")
			require.NoError(t, err)
			p.FindRef("local", "c").Disabled = true
			require.NoError(t, config.SaveProfile(f.svc.ConfigDir(), p))
			require.NoError(t, f.svc.ExecForTest(ctx, `UPDATE installed_mods SET enabled = 0, deployed = 0 WHERE mod_id = 'c' AND profile_name = 'two'`))
			f.setAdapter(t, adapter.GenericID)
			f.deploy(t, "default")
			f.setAdapter(t, unreal.ID)

			f.switchTo(t, "two")
			notes := filepath.Join(f.game.ModPath, "Foo", "notes.txt")
			assert.Equal(t, "notes", readFileString(t, notes))
			f.assertMoved(t, "two")
			assertAbsent(t, notes, "uninstalled")
		})
	}
}

// An override of a file that moved is a game file's now, at the old place,
// and is the profile's: another profile with the same one recorded it as the
// mod's.
func TestDeploy_TheProfilesOverrideAtTheOldPlaceStays(t *testing.T) {
	ctx := context.Background()
	for _, how := range []string{"enable", "reinstall"} {
		for _, theirs := range []string{"ours", "theirs"} {
			for _, method := range rootMethods {
				t.Run(fmt.Sprintf("%s/%s/%s", how, theirs, method), func(t *testing.T) {
					override := func(f *movedFixture, profile, content string) {
						key, err := filepath.Rel(f.game.InstallPath, f.old)
						require.NoError(t, err)
						p, err := config.LoadProfile(f.svc.ConfigDir(), f.game.ID, profile)
						require.NoError(t, err)
						p.Overrides = map[string][]byte{key: []byte(content)}
						require.NoError(t, config.SaveProfile(f.svc.ConfigDir(), p))
					}
					f := newMovedFixture(t, method, nil)
					f.setAdapter(t, adapter.GenericID)
					override(f, "default", theirs)
					override(f, "two", "ours")
					f.deploy(t, "default")
					f.switchTo(t, "two")
					f.setAdapter(t, unreal.ID)
					f.deploy(t, "two")
					require.Equal(t, "ours", readFileString(t, f.old))
					var warnings []string
					if how == "enable" {
						_, err := f.svc.DisableMod(ctx, f.game, "two", "local", "a")
						require.NoError(t, err)
						res, err := f.svc.EnableMod(ctx, f.game, "two", "local", "a")
						require.NoError(t, err)
						warnings = res.Warnings
					} else {
						plan, err := f.svc.PlanReinstall(ctx, f.game, "two", "local", "a", core.ReinstallPlanOptions{})
						require.NoError(t, err)
						res, err := f.svc.ApplyReinstall(ctx, f.game, plan, core.ReinstallOptions{}, nil)
						require.NoError(t, err)
						warnings = res.Warnings
					}
					assert.Equal(t, "ours", readFileString(t, f.old))
					assert.Equal(t, "pak 1", readFileString(t, f.now))
					assert.NotContains(t, strings.Join(warnings, "\n"), "A_P.pak")
				})
			}
		}
	}
}

// An old file of a version the switch replaced, which it could not remove,
// is still known to the next deploy and the next switch.
func TestSwitch_AReplacedVersionsOldFileIsTriedAgain(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	ctx := context.Background()
	for _, how := range []string{"deploy", "switch"} {
		t.Run(how, func(t *testing.T) {
			f := newMovedFixture(t, domain.LinkSymlink, nil)
			f.storeTwo(t)
			require.NoError(t, os.Chmod(filepath.Dir(f.old), 0o555))
			t.Cleanup(func() { _ = os.Chmod(filepath.Dir(f.old), 0o755) })
			res := f.switchTo(t, "two")
			assert.Contains(t, strings.Join(res.Warnings, "\n"), "could not remove old files of A")
			require.NoError(t, os.Chmod(filepath.Dir(f.old), 0o755))
			if how == "deploy" {
				f.deploy(t, "two")
			} else {
				f.switchTo(t, "default")
				f.switchTo(t, "two")
			}
			assert.Equal(t, "pak 2", readFileString(t, f.now))
			assertAbsent(t, f.old, "moved")
			row, err := f.svc.GetInstalledMod(ctx, "local", "a", f.game.ID, "default")
			require.NoError(t, err)
			assert.False(t, row.Deployed)
		})
	}
}

// A deploy that puts the game's file back only to place the mod's over it
// again leaves the other profiles' records of the place as they are.
func TestDeploy_KeepsTheRecordsOfAPlaceItUsesAgain(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			f := newMovedFixture(t, method, func(f *movedFixture) {
				require.NoError(t, os.MkdirAll(filepath.Dir(f.old), 0o755))
				require.NoError(t, os.WriteFile(f.old, []byte("stock"), 0o644))
			})
			f.setAdapter(t, adapter.GenericID)
			f.switchTo(t, "two")
			before, err := f.svc.GetDeployedFilesForMod(ctx, f.game.ID, "default", "local", "a")
			require.NoError(t, err)
			require.Len(t, before, 2)
			f.deploy(t, "two")
			after, err := f.svc.GetDeployedFilesForMod(ctx, f.game.ID, "default", "local", "a")
			require.NoError(t, err)
			assert.Equal(t, before, after)
		})
	}
}

// A profile whose old file could not be removed has nothing live all the
// same: a switch back deploys the mod, whatever became of it meanwhile.
func TestSwitch_BackToAProfileWithAnOldFileLeft(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	ctx := context.Background()
	for _, replaced := range []bool{false, true} {
		for how, leave := range map[string]func(t *testing.T, f *movedFixture){
			"disabled": func(t *testing.T, f *movedFixture) {
				_, err := f.svc.DisableMod(ctx, f.game, "two", "local", "a")
				require.NoError(t, err)
			},
			"uninstalled": func(t *testing.T, f *movedFixture) {
				_, err := f.svc.UninstallMod(ctx, f.game, "two", "local", "a", core.UninstallOptions{KeepCache: true})
				require.NoError(t, err)
			},
			"by way of a third": func(t *testing.T, f *movedFixture) {
				_, err := f.svc.NewProfileManager().Create(ctx, f.game.ID, "empty")
				require.NoError(t, err)
				f.switchTo(t, "empty")
			},
		} {
			t.Run(fmt.Sprintf("%s/replaced %v", how, replaced), func(t *testing.T) {
				f := newMovedFixture(t, domain.LinkSymlink, nil)
				if replaced {
					f.storeTwo(t)
				}
				require.NoError(t, os.Chmod(filepath.Dir(f.old), 0o555))
				t.Cleanup(func() { _ = os.Chmod(filepath.Dir(f.old), 0o755) })
				f.switchTo(t, "two")
				require.NoError(t, os.Chmod(filepath.Dir(f.old), 0o755))
				leave(t, f)
				f.switchTo(t, "default")
				assert.Equal(t, "pak 1", readFileString(t, f.now))
				assert.Equal(t, "notes", readFileString(t, filepath.Join(f.game.ModPath, "Foo", "notes.txt")))
			})
		}
	}
}

// A file of the game's that the deploy just put back is not one the user
// changed, whatever another profile recorded there.
func TestSwitch_AGamesFilePutBackIsNotReported(t *testing.T) {
	for _, moved := range []bool{false, true} {
		for _, method := range rootMethods {
			t.Run(fmt.Sprintf("moved %v/%s", moved, method), func(t *testing.T) {
				stock := filepath.Join("Foo", "notes.txt")
				if moved {
					stock = filepath.FromSlash(movedPak)
				}
				f := newMovedFixture(t, method, func(f *movedFixture) {
					p := filepath.Join(f.game.ModPath, stock)
					require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
					require.NoError(t, os.WriteFile(p, []byte("stock"), 0o644))
				})
				var warnings []string
				if moved {
					// Both profiles recorded the old place; a deploy moves it.
					f.setAdapter(t, adapter.GenericID)
					f.switchTo(t, "two")
					f.setAdapter(t, unreal.ID)
					res, err := f.svc.DeployProfile(context.Background(), f.game, "two", core.DeployOptions{}, nil)
					require.NoError(t, err)
					warnings = res.Warnings
					// Nor by the next deploy, which put nothing back.
					res, err = f.svc.DeployProfile(context.Background(), f.game, "two", core.DeployOptions{}, nil)
					require.NoError(t, err)
					warnings = append(warnings, res.Warnings...)
				} else {
					f.storeTwo(t)
					warnings = f.switchTo(t, "two").Warnings
				}
				assert.Empty(t, warnings)
				assert.Equal(t, "stock", readFileString(t, filepath.Join(f.game.ModPath, stock)))
				if !moved {
					assert.Empty(t, f.switchTo(t, "default").Warnings)
					assert.Equal(t, "notes", readFileString(t, filepath.Join(f.game.ModPath, stock)))
				}
			})
		}
	}
}

// Nothing moved, nothing to do: a switch between two profiles that have the
// same files deployed plans nothing.
func TestSwitch_NothingMovedPlansNothing(t *testing.T) {
	f := newMovedFixture(t, domain.LinkSymlink, nil)
	f.switchTo(t, "two")
	f.switchTo(t, "default")
	plan, err := f.svc.PlanProfileSwitch(context.Background(), f.game, "two")
	require.NoError(t, err)
	assert.True(t, plan.NoChanges)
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
