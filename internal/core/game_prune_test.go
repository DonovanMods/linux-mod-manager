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
		"deployed under a folder that still exists": {
			seed: func(t *testing.T, svc *core.Service, existing string) {
				require.NoError(t, svc.RecordDeployedFileForTest(context.Background(), db.DeployedFileRecord{
					GameID: "old", Profile: "default", Path: domain.ModPathFile("a.esp"), SourceID: "curseforge", ModID: "26886", ModPath: existing,
				}))
			},
			reason: "still exists",
		},
		"deployed relative to the game's install folder": {
			seed: func(t *testing.T, svc *core.Service, _ string) {
				require.NoError(t, svc.RecordDeployedFileForTest(context.Background(), db.DeployedFileRecord{
					GameID: "old", Profile: "default", Path: domain.GameRootFile("bin/a.dll"), SourceID: "curseforge", ModID: "26886", ModPath: "/gone",
				}))
			},
			reason: "cannot place",
		},
		"deployed with no folder recorded": {
			seed: func(t *testing.T, svc *core.Service, _ string) {
				require.NoError(t, svc.RecordDeployedFileForTest(context.Background(), db.DeployedFileRecord{
					GameID: "old", Profile: "default", Path: domain.ModPathFile("a.esp"), SourceID: "curseforge", ModID: "26886",
				}))
			},
			reason: "no folder",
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
