package serve

// Issue 684 through the endpoints the SPA drives: "Managed by another
// program…" hands the mod over (a deploy, deploy --purge and a purge then
// leave the program's file alone), and "Manage with lmm again" takes it
// back without overwriting anything.

import (
	"encoding/json/v2"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPIFlow_ManagedElsewhere_SetLeavesTheFilesAloneAndClearTakesItBack(t *testing.T) {
	s, svc, game := newFlowFixtureServer(t)
	j := runFlow(t, s, game, "deploy", `{}`, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)

	route := scoped("/api/v1/mods/"+fixtureSourceID+"/m1/managed-elsewhere", game)
	rec := doAPI(s, http.MethodPost, route, `{"by":"Mod Updater"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var result core.ManagedElsewhereResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	assert.True(t, result.Mod.ManagedElsewhere)
	assert.Equal(t, "Mod Updater", result.Mod.ManagedBy)
	assert.Equal(t, 1, result.FilesSetAside)

	// The other program replaces the file; nothing lmm runs puts its copy back.
	path := deployedFixturePath(game)
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.WriteFile(path, []byte("the updater's"), 0o644))
	for _, body := range []string{`{}`, `{"purge":true}`} {
		j = runFlow(t, s, game, "deploy", body, "")
		require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	}
	j = runFlow(t, s, game, "purge", `{}`, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "the updater's", string(got))

	row, err := svc.GetInstalledMod(t.Context(), fixtureSourceID, "m1", game.ID, "default")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere, "purge does not uninstall it either")

	clear := strings.Replace(route, "/managed-elsewhere?", "/managed-elsewhere/clear?", 1)
	rec = doAPI(s, http.MethodPost, clear, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var cleared core.ManagedElsewhereResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cleared))
	assert.False(t, cleared.Mod.ManagedElsewhere)
	assert.Equal(t, 1, cleared.FilesReturned)

	j = runFlow(t, s, game, "deploy", `{}`, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	got, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "the updater's", string(got), "a file lmm did not write is the user's, never overwritten")

	// Clearing a mod that is not managed elsewhere is a 409.
	rec = doAPI(s, http.MethodPost, clear, "")
	assert.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
}

func TestAPIFlow_ManagedElsewhere_Refusals(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	route := scoped("/api/v1/mods/"+fixtureSourceID+"/m1/managed-elsewhere", game)

	rec := doAPI(s, http.MethodPost, route, `{"by":"`+strings.Repeat("x", core.MaxManagedByLength+1)+`"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = doAPI(s, http.MethodPost, route, `{"bye":"typo"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = doAPI(s, http.MethodPost, scoped("/api/v1/mods/"+fixtureSourceID+"/nope/managed-elsewhere", game), `{}`)
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	rec = doAPIWithoutCSRF(s, http.MethodPost, route, `{}`)
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}
