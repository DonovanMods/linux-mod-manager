package serve

// #687 over /api/v1: Setup > Games reads lmm's records of a game id
// games.yaml does not list, and the "game_prune" plan kind previews and
// removes them - only them, and no file.

import (
	"encoding/json/v2"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPIFlow_GamePrune_RemovesTheUnknownGamesRecords(t *testing.T) {
	s, svc, game := newFlowFixtureServer(t)
	ctx := t.Context()
	for _, m := range []domain.Mod{
		{ID: "1815567", SourceID: "curseforge", Name: "ExploreForever", GameID: "1"},
		{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "1"},
	} {
		require.NoError(t, svc.SaveInstalledMod(ctx, &domain.InstalledMod{Mod: m, ProfileName: "EllesmereUI+", Enabled: true}))
	}
	addon := filepath.Join(game.ModPath, "TradeSkillMaster")
	require.NoError(t, os.MkdirAll(addon, 0o755))

	rec := doAPI(s, http.MethodGet, "/api/v1/unknown-games", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var unknown []core.UnknownGame
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &unknown))
	require.Len(t, unknown, 1)
	assert.Equal(t, "1", unknown[0].GameID)
	assert.Len(t, unknown[0].Mods, 2)
	assert.True(t, unknown[0].Removable)

	planID, planBody := planFlow(t, s, game, "game_prune", `{"game_ids":["1"]}`)
	var planned struct {
		Plan core.GamePrunePlan `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(planBody, &planned))
	assert.Equal(t, 2, planned.Plan.Mods)

	j := startFlowJob(t, s, planID, "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)

	rec = doAPI(s, http.MethodGet, "/api/v1/unknown-games", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `[]`, rec.Body.String())
	_, err := svc.GetInstalledMod(ctx, "curseforge", "26886", "1", "EllesmereUI+")
	assert.Error(t, err)
	assert.DirExists(t, addon, "a game prune never touches a file")
}

func TestAPIFlow_GamePrune_RefusesAConfiguredGame(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	rec := doAPI(s, http.MethodPost, scoped("/api/v1/plans/game_prune", game), `{"game_ids":["`+game.ID+`"]}`)
	assert.NotEqual(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "games.yaml")
}

// TestAPIFlow_GamePrune_HeldRecordsDoNotKeepAGame is #688 over /api/v1:
// game "1" holds TradeSkillMaster's files for another program under the
// game's mod folder, which exists - removable, the held records counted
// apart; game "old" holds a file lmm deployed that is still there - kept,
// with the reason `lmm game prune` prints. The job removes "1" only, and
// no file.
func TestAPIFlow_GamePrune_HeldRecordsDoNotKeepAGame(t *testing.T) {
	s, svc, game, dbPath := newSchemaFixtureServer(t)
	ctx := t.Context()
	toc := filepath.Join(game.ModPath, "TradeSkillMaster", "TradeSkillMaster.toc")
	require.NoError(t, os.MkdirAll(filepath.Dir(toc), 0o755))
	require.NoError(t, os.WriteFile(toc, []byte("## Title: TSM"), 0o644))
	kept := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(kept, "a.esp"), []byte("x"), 0o644))
	raw, err := db.New(dbPath)
	require.NoError(t, err)
	_, err = raw.SaveManagedElsewhereMod(ctx, &domain.InstalledMod{
		Mod:         domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "1"},
		ProfileName: "EllesmereUI+", Enabled: true, ManagedElsewhere: true, ManagedBy: "WowUp",
	}, game.ModPath, []domain.DeployPath{domain.ModPathFile("TradeSkillMaster/TradeSkillMaster.toc"), domain.ModPathFile("TradeSkillMaster/Core.lua")})
	require.NoError(t, err)
	require.NoError(t, raw.SaveInstalledMod(ctx, &domain.InstalledMod{
		Mod: domain.Mod{ID: "12", SourceID: "nexusmods", Name: "Kept", GameID: "old"}, ProfileName: "default", Enabled: true,
	}))
	require.NoError(t, raw.RecordDeployedFile(ctx, db.DeployedFileRecord{
		GameID: "old", Profile: "default", Path: domain.ModPathFile("a.esp"), SourceID: "nexusmods", ModID: "12", ModPath: kept,
	}))
	require.NoError(t, raw.Close())

	rec := doAPI(s, http.MethodGet, "/api/v1/unknown-games", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var unknown []core.UnknownGame
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &unknown))
	require.Len(t, unknown, 2)
	assert.Equal(t, "1", unknown[0].GameID)
	assert.True(t, unknown[0].Removable, unknown[0].KeptReason)
	assert.Equal(t, 2, unknown[0].HeldRecords)
	assert.Zero(t, unknown[0].DeployRecords)
	assert.Equal(t, "old", unknown[1].GameID)
	assert.False(t, unknown[1].Removable)
	assert.Equal(t, "1 file lmm deployed is still in "+kept+" (a.esp), and no game in games.yaml records it: add the game back to games.yaml and run `lmm purge`, or delete that file, then prune again", unknown[1].KeptReason)

	planID, _ := planFlow(t, s, game, "game_prune", `{}`)
	j := startFlowJob(t, s, planID, "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)

	unknown, err = svc.UnknownGames(ctx)
	require.NoError(t, err)
	require.Len(t, unknown, 1)
	assert.Equal(t, "old", unknown[0].GameID)
	assert.FileExists(t, toc, "a game prune never touches a held file")
	assert.FileExists(t, filepath.Join(kept, "a.esp"))
}
