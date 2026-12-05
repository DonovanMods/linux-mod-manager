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
