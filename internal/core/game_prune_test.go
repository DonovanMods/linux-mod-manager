package core_test

// #687: lmm's records of a game id games.yaml does not list - the rows an
// adopt before #687 saved under CurseForge's own game id - found and
// removed by an explicit, previewed prune that never touches a file.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedStrayRow saves an installed row under gameID, as the old adopt did.
func seedStrayRow(t *testing.T, svc *core.Service, gameID, modID, name string) {
	t.Helper()
	require.NoError(t, svc.SaveInstalledMod(context.Background(), &domain.InstalledMod{
		Mod:         domain.Mod{ID: modID, SourceID: "curseforge", Name: name, GameID: gameID},
		ProfileName: "EllesmereUI+", Enabled: true,
	}))
}

// TestGamePrune_RemovesTheOwnersStrayRows rebuilds the owner's DB: two
// rows under CurseForge's WoW id "1", beside a configured game's own row,
// and the AddOns folder the adopt read, which nothing removes.
func TestGamePrune_RemovesTheOwnersStrayRows(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	seedNamedInstalledMod(t, svc, game, "src", "kept", "Kept Mod", "1.0", true, map[string][]byte{"kept.esp": []byte("x")})
	seedStrayRow(t, svc, "1", "1815567", "ExploreForever")
	seedStrayRow(t, svc, "1", "26886", "TradeSkillMaster")
	addon := filepath.Join(game.ModPath, "TradeSkillMaster", "TradeSkillMaster.toc")
	require.NoError(t, os.MkdirAll(filepath.Dir(addon), 0o755))
	require.NoError(t, os.WriteFile(addon, []byte("## Title: TSM"), 0o644))

	unknown, err := svc.UnknownGames(ctx)
	require.NoError(t, err)
	require.Len(t, unknown, 1)
	assert.Equal(t, "1", unknown[0].GameID)
	assert.True(t, unknown[0].Removable, unknown[0].KeptReason)
	require.Len(t, unknown[0].Mods, 2)
	assert.Equal(t, core.UnknownGameMod{SourceID: "curseforge", ModID: "1815567", Name: "ExploreForever", Profile: "EllesmereUI+"}, unknown[0].Mods[0])

	plan, err := svc.PlanGamePrune(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, plan.Mods)
	result, err := svc.ApplyGamePrune(ctx, plan)
	require.NoError(t, err)
	assert.Equal(t, []string{"1"}, result.Games)
	assert.Equal(t, 2, result.Mods)

	unknown, err = svc.UnknownGames(ctx)
	require.NoError(t, err)
	assert.Empty(t, unknown)
	_, err = svc.GetInstalledMod(ctx, "curseforge", "26886", "1", "EllesmereUI+")
	assert.Error(t, err)
	_, err = svc.GetInstalledMod(ctx, "src", "kept", game.ID, "default")
	assert.NoError(t, err, "a configured game's rows stay")
	assert.FileExists(t, addon, "a prune never touches a file")
}

// TestGamePrune_KeepsWhatItCannotBeSureOf: deploy records under a folder
// that still exists, under a root lmm cannot place without the game, or
// with no folder at all, and a game whose profiles are still on disk, are
// listed and kept.
func TestGamePrune_KeepsWhatItCannotBeSureOf(t *testing.T) {
	cases := map[string]struct {
		seed   func(t *testing.T, svc *core.Service, existing string)
		reason string
	}{
		"deployed under a folder that still exists, the file still there": {
			seed: func(t *testing.T, svc *core.Service, existing string) {
				require.NoError(t, os.WriteFile(filepath.Join(existing, "a.esp"), []byte("x"), 0o644))
				require.NoError(t, svc.RecordDeployedFileForTest(context.Background(), db.DeployedFileRecord{
					GameID: "old", Profile: "default", Path: domain.ModPathFile("a.esp"), SourceID: "curseforge", ModID: "26886", ModPath: existing,
				}))
			},
			reason: "1 file lmm deployed is still in",
		},
		"deployed relative to the game's install folder": {
			seed: func(t *testing.T, svc *core.Service, _ string) {
				require.NoError(t, svc.RecordDeployedFileForTest(context.Background(), db.DeployedFileRecord{
					GameID: "old", Profile: "default", Path: domain.GameRootFile("bin/a.dll"), SourceID: "curseforge", ModID: "26886", ModPath: "/gone",
				}))
			},
			reason: "1 file lmm deployed is recorded relative to the game's install path, which lmm cannot place",
		},
		"deployed with no folder recorded": {
			seed: func(t *testing.T, svc *core.Service, _ string) {
				require.NoError(t, svc.RecordDeployedFileForTest(context.Background(), db.DeployedFileRecord{
					GameID: "old", Profile: "default", Path: domain.ModPathFile("a.esp"), SourceID: "curseforge", ModID: "26886",
				}))
			},
			reason: "1 file lmm deployed is recorded with no folder",
		},
		"profiles still on disk": {
			seed: func(t *testing.T, svc *core.Service, _ string) {
				require.NoError(t, os.MkdirAll(filepath.Join(svc.ConfigDir(), "games", "old", "profiles"), 0o755))
			},
			reason: "profiles",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc, _ := newAdoptTestService(t)
			ctx := context.Background()
			seedStrayRow(t, svc, "old", "26886", "TradeSkillMaster")
			tc.seed(t, svc, t.TempDir())

			plan, err := svc.PlanGamePrune(ctx, []string{"old"})
			require.NoError(t, err)
			require.Len(t, plan.Games, 1)
			assert.False(t, plan.Games[0].Removable)
			assert.Contains(t, plan.Games[0].KeptReason, tc.reason)
			assert.Zero(t, plan.Mods)

			result, err := svc.ApplyGamePrune(ctx, plan)
			require.NoError(t, err)
			assert.Empty(t, result.Games)
			_, err = svc.GetInstalledMod(ctx, "curseforge", "26886", "old", "EllesmereUI+")
			assert.NoError(t, err, "kept")
		})
	}
}

// TestGamePrune_DeployedUnderAFolderNowGoneIsRemoved: a game removed from
// games.yaml whose folder is gone has nothing left on disk to account for.
func TestGamePrune_DeployedUnderAFolderNowGoneIsRemoved(t *testing.T) {
	svc, _ := newAdoptTestService(t)
	ctx := context.Background()
	seedStrayRow(t, svc, "old", "26886", "TradeSkillMaster")
	require.NoError(t, svc.RecordDeployedFileForTest(ctx, db.DeployedFileRecord{
		GameID: "old", Profile: "EllesmereUI+", Path: domain.ModPathFile("a.esp"), SourceID: "curseforge", ModID: "26886",
		ModPath: filepath.Join(t.TempDir(), "gone"),
	}))
	plan, err := svc.PlanGamePrune(ctx, []string{"old"})
	require.NoError(t, err)
	require.Len(t, plan.Games, 1)
	assert.True(t, plan.Games[0].Removable, plan.Games[0].KeptReason)
	assert.Equal(t, 1, plan.Games[0].DeployRecords)
	result, err := svc.ApplyGamePrune(ctx, plan)
	require.NoError(t, err)
	assert.Equal(t, []string{"old"}, result.Games)
	unknown, err := svc.UnknownGames(ctx)
	require.NoError(t, err)
	assert.Empty(t, unknown, "the deploy records went with the rows")
}

func TestPlanGamePrune_RefusesAConfiguredOrUnrecordedID(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	_, err := svc.PlanGamePrune(ctx, []string{game.ID})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "games.yaml")
	_, err = svc.PlanGamePrune(ctx, []string{"nothing"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no records")
}

// TestApplyGamePrune_RefusesAStalePlan: a row saved after the plan, or the
// game added back to games.yaml, makes the plan stale.
func TestApplyGamePrune_RefusesAStalePlan(t *testing.T) {
	t.Run("a new row", func(t *testing.T) {
		svc, _ := newAdoptTestService(t)
		ctx := context.Background()
		seedStrayRow(t, svc, "1", "26886", "TradeSkillMaster")
		plan, err := svc.PlanGamePrune(ctx, nil)
		require.NoError(t, err)
		seedStrayRow(t, svc, "1", "1815567", "ExploreForever")
		_, err = svc.ApplyGamePrune(ctx, plan)
		require.True(t, errors.Is(err, core.ErrStalePlan), "%v", err)
		_, err = svc.GetInstalledMod(ctx, "curseforge", "26886", "1", "EllesmereUI+")
		assert.NoError(t, err)
	})
	t.Run("the game configured again", func(t *testing.T) {
		svc, _ := newAdoptTestService(t)
		ctx := context.Background()
		seedStrayRow(t, svc, "1", "26886", "TradeSkillMaster")
		plan, err := svc.PlanGamePrune(ctx, nil)
		require.NoError(t, err)
		require.NoError(t, svc.SaveGame(ctx, &domain.Game{ID: "1", Name: "World of Warcraft", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}))
		_, err = svc.ApplyGamePrune(ctx, plan)
		require.Error(t, err)
		_, err = svc.GetInstalledMod(ctx, "curseforge", "26886", "1", "EllesmereUI+")
		assert.NoError(t, err)
	})
}

// TestGamePrune_RemovesRecordsWithNoInstalledRow: a game id lmm holds only
// manual-only marks or file lists for (#687 re-review) is listed and
// pruned too, by the same keep rules.
func TestGamePrune_RemovesRecordsWithNoInstalledRow(t *testing.T) {
	svc, _ := newAdoptTestService(t)
	ctx := context.Background()
	svc.RecordManualOnlyForTest(ctx, "gone", "curseforge", "26886")
	require.NoError(t, svc.RecordModFileListForTest(ctx, "gone2", "curseforge", "1815567"))

	unknown, err := svc.UnknownGames(ctx)
	require.NoError(t, err)
	require.Len(t, unknown, 2)
	assert.Equal(t, "gone", unknown[0].GameID)
	assert.Equal(t, "gone2", unknown[1].GameID)
	assert.Empty(t, unknown[0].Mods)
	assert.True(t, unknown[0].Removable)

	plan, err := svc.PlanGamePrune(ctx, nil)
	require.NoError(t, err)
	result, err := svc.ApplyGamePrune(ctx, plan)
	require.NoError(t, err)
	assert.Equal(t, []string{"gone", "gone2"}, result.Games)
	unknown, err = svc.UnknownGames(ctx)
	require.NoError(t, err)
	assert.Empty(t, unknown)
}

// seedHeldFiles adopts TradeSkillMaster under gameID as managed by another
// program, its files held at modPath - created there, as WowUp left them.
func seedHeldFiles(t *testing.T, svc *core.Service, gameID, modPath string, names ...string) {
	t.Helper()
	paths := make([]domain.DeployPath, 0, len(names))
	for _, n := range names {
		full := filepath.Join(modPath, filepath.FromSlash(n))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte("lua"), 0o644))
		paths = append(paths, domain.ModPathFile(n))
	}
	require.NoError(t, svc.SaveManagedElsewhereModForTest(context.Background(), &domain.InstalledMod{
		Mod:         domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: gameID},
		ProfileName: "EllesmereUI+", Enabled: true, ManagedElsewhere: true, ManagedBy: "WowUp",
	}, modPath, paths))
}

// TestGamePrune_HeldRecordsDoNotKeepAnOrphan is #688, the owner's DB:
// under CurseForge's WoW id "1", TradeSkillMaster managed by another
// program, with its files held under the AddOns folder - which exists -
// and ExploreForever; no deployed_files row. The same mod is adopted
// properly under the configured game too. Held records are another
// program's files, which lmm never deployed: the prune removes game 1's
// records, leaves the configured game's, and touches no file.
func TestGamePrune_HeldRecordsDoNotKeepAnOrphan(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	held := []string{"TradeSkillMaster/TradeSkillMaster.toc", "TradeSkillMaster/Core.lua", "TradeSkillMaster/Locale.lua"}
	seedHeldFiles(t, svc, "1", game.ModPath, held...)
	seedHeldFiles(t, svc, game.ID, game.ModPath, held...)
	seedStrayRow(t, svc, "1", "1815567", "ExploreForever")

	unknown, err := svc.UnknownGames(ctx)
	require.NoError(t, err)
	require.Len(t, unknown, 1)
	g := unknown[0]
	assert.Equal(t, "1", g.GameID)
	assert.True(t, g.Removable, g.KeptReason)
	assert.Empty(t, g.KeptReason)
	assert.Zero(t, g.DeployRecords, "held records are not deploy records")
	assert.Equal(t, 3, g.HeldRecords)

	plan, err := svc.PlanGamePrune(ctx, []string{"1"})
	require.NoError(t, err)
	assert.Equal(t, 2, plan.Mods)
	result, err := svc.ApplyGamePrune(ctx, plan)
	require.NoError(t, err)
	assert.Equal(t, []string{"1"}, result.Games)

	unknown, err = svc.UnknownGames(ctx)
	require.NoError(t, err)
	assert.Empty(t, unknown, "the held records went with the rows")
	for _, n := range held {
		assert.FileExists(t, filepath.Join(game.ModPath, filepath.FromSlash(n)), "a prune never touches a held file")
	}
	row, err := svc.GetInstalledMod(ctx, "curseforge", "26886", game.ID, "EllesmereUI+")
	require.NoError(t, err, "the configured game's row stays")
	assert.True(t, row.ManagedElsewhere)
}

// TestGamePrune_KeptForDeployedFilesCountsOnlyThem (#688): a game kept
// for files lmm deployed under a folder that still exists says how many of
// ITS files are there and names them, whatever held records it has too.
func TestGamePrune_KeptForDeployedFilesCountsOnlyThem(t *testing.T) {
	svc, _ := newAdoptTestService(t)
	ctx := context.Background()
	data := t.TempDir()
	seedStrayRow(t, svc, "old", "100", "Kept")
	seedHeldFiles(t, svc, "old", data, "TSM/a.lua", "TSM/b.lua", "TSM/c.lua", "TSM/d.lua", "TSM/e.lua")
	for _, profile := range []string{"default", "other"} {
		for _, n := range []string{"a.esp", "b.esp", "c.esp", "d.esp"} {
			require.NoError(t, os.WriteFile(filepath.Join(data, n), []byte("x"), 0o644))
			require.NoError(t, svc.RecordDeployedFileForTest(ctx, db.DeployedFileRecord{
				GameID: "old", Profile: profile, Path: domain.ModPathFile(n), SourceID: "nexusmods", ModID: "100", ModPath: data,
			}))
		}
	}

	plan, err := svc.PlanGamePrune(ctx, []string{"old"})
	require.NoError(t, err)
	require.Len(t, plan.Games, 1)
	g := plan.Games[0]
	assert.False(t, g.Removable)
	assert.Equal(t, 8, g.DeployRecords, "one record per profile")
	assert.Equal(t, 5, g.HeldRecords)
	assert.Equal(t,
		"4 files lmm deployed are still in "+data+" (a.esp, b.esp, c.esp and 1 more), and no game in games.yaml records them: add the game back to games.yaml and run `lmm purge`, or delete those files, then prune again",
		g.KeptReason)
	assert.NotContains(t, g.KeptReason, "source")
}

// TestGamePrune_DeployedFilesGoneOrRecordedElsewhereAreNotKept (#688):
// under a folder that still exists, a deployed file no longer there, or
// one a game in games.yaml records deploying too, leaves nothing of lmm's
// on disk that only the unknown game's records account for.
func TestGamePrune_DeployedFilesGoneOrRecordedElsewhereAreNotKept(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	seedStrayRow(t, svc, "old", "100", "Kept")
	require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "shared.esp"), []byte("x"), 0o644))
	for _, rec := range []db.DeployedFileRecord{
		{GameID: "old", Profile: "default", Path: domain.ModPathFile("gone.esp"), SourceID: "nexusmods", ModID: "100", ModPath: game.ModPath},
		{GameID: "old", Profile: "default", Path: domain.ModPathFile("shared.esp"), SourceID: "nexusmods", ModID: "100", ModPath: game.ModPath},
		{GameID: game.ID, Profile: "default", Path: domain.ModPathFile("shared.esp"), SourceID: "nexusmods", ModID: "100", ModPath: game.ModPath},
	} {
		require.NoError(t, svc.RecordDeployedFileForTest(ctx, rec))
	}
	plan, err := svc.PlanGamePrune(ctx, []string{"old"})
	require.NoError(t, err)
	require.Len(t, plan.Games, 1)
	assert.True(t, plan.Games[0].Removable, plan.Games[0].KeptReason)
	assert.Equal(t, 2, plan.Games[0].DeployRecords)
	_, err = svc.ApplyGamePrune(ctx, plan)
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(game.ModPath, "shared.esp"))
}

// TestGamePrune_KeptSourceGameIDSaysSo (#688): an id kept for its deployed
// files that is purely numeric, or a configured game's id on a source,
// says it looks like a source's game id.
func TestGamePrune_KeptSourceGameIDSaysSo(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	game.SourceIDs = map[string]string{"curseforge": "1"}
	require.NoError(t, svc.SaveGame(ctx, game))
	data := t.TempDir()
	for _, id := range []string{"1", "432"} {
		seedStrayRow(t, svc, id, "100", "Kept")
		require.NoError(t, os.WriteFile(filepath.Join(data, "a.esp"), []byte("x"), 0o644))
		require.NoError(t, svc.RecordDeployedFileForTest(ctx, db.DeployedFileRecord{
			GameID: id, Profile: "default", Path: domain.ModPathFile("a.esp"), SourceID: "nexusmods", ModID: "100", ModPath: data,
		}))
	}
	plan, err := svc.PlanGamePrune(ctx, nil)
	require.NoError(t, err)
	require.Len(t, plan.Games, 2)
	assert.Contains(t, plan.Games[0].KeptReason, "1 file lmm deployed is still in "+data+" (a.esp)")
	assert.Contains(t, plan.Games[0].KeptReason, "game id 1 looks like curseforge's game id for Game (g1)")
	assert.Contains(t, plan.Games[1].KeptReason, "game id 432 looks like a source's game id")
	for _, g := range plan.Games {
		assert.Contains(t, g.KeptReason, "lmm deploys only for a game games.yaml lists")
	}
}

// TestGamePrune_ForgetsAnUnknownGamesBaselines (#689 review B7): a
// deploy-time baseline is lmm's bookkeeping, not a record that keeps a
// game - so it neither lists a game as unknown on its own nor outlives a
// prune: a prune of every unknown game drops the baselines of each game id
// games.yaml does not list, the ones with nothing else recorded included.
func TestGamePrune_ForgetsAnUnknownGamesBaselines(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	seedStrayRow(t, svc, "1", "26886", "TradeSkillMaster")
	require.NoError(t, svc.RecordDirBaselineForTest(ctx, "1", filepath.Join(game.ModPath, "TradeSkillMaster")))
	require.NoError(t, svc.RecordDirBaselineForTest(ctx, "gone", "/somewhere/Mods"))
	require.NoError(t, svc.RecordDirBaselineForTest(ctx, game.ID, filepath.Join(game.ModPath, "Mine")))

	unknown, err := svc.UnknownGames(ctx)
	require.NoError(t, err)
	require.Len(t, unknown, 1, "baselines alone name no unknown game")
	assert.Equal(t, "1", unknown[0].GameID)

	plan, err := svc.PlanGamePrune(ctx, nil)
	require.NoError(t, err)
	_, err = svc.ApplyGamePrune(ctx, plan)
	require.NoError(t, err)
	for _, id := range []string{"1", "gone"} {
		paths, err := svc.DirBaselinePathsForTest(ctx, id)
		require.NoError(t, err)
		assert.Empty(t, paths, "game %s is not configured", id)
	}
	paths, err := svc.DirBaselinePathsForTest(ctx, game.ID)
	require.NoError(t, err)
	assert.Len(t, paths, 1, "a configured game's baselines stay")
}
