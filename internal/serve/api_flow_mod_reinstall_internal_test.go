package serve

// #689 through the entry points the SPA drives: a reset installation sets aside
// the file the mod made and puts the mod's files back, the mod's detail
// then says a set-aside exists, and the restore job puts the file back.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFlowModReinstall_ResetSetsAsideAndRestoreSetAsidePutsItBack(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	deployFixtureProfile(t, s, game)
	made := deployedPath(game, "Mods/settings.ini")
	require.NoError(t, os.WriteFile(made, []byte("the mod's own"), 0o644))

	id, raw := planFlow(t, s, game, "mod_reinstall", `{"source_id":"`+fixtureSourceID+`","mod_id":"m1","reset":true}`)
	var plan struct {
		Plan struct {
			Reset     bool `json:"reset"`
			FromCache bool `json:"from_cache"`
			SetAside  struct {
				Files []struct {
					Path   string `json:"path"`
					Reason string `json:"reason"`
				} `json:"files"`
			} `json:"set_aside"`
			Note string `json:"note"`
		} `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(raw, &plan), string(raw))
	assert.True(t, plan.Plan.Reset)
	assert.True(t, plan.Plan.FromCache)
	require.Len(t, plan.Plan.SetAside.Files, 1, string(raw))
	assert.Equal(t, "Mods/settings.ini", plan.Plan.SetAside.Files[0].Path)
	assert.Equal(t, "baseline", plan.Plan.SetAside.Files[0].Reason)
	assert.Contains(t, plan.Plan.Note, "Save games are never touched")
	assert.FileExists(t, made, "planning moves nothing")

	j := startFlowJob(t, s, id, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	assert.NoFileExists(t, made, "set aside")
	assert.Equal(t, "pak bytes", deployedContent(t, game, deployFixtureFile), "the mod's file is deployed")
	res, ok := j.status().Result.(*core.ReinstallResult)
	require.True(t, ok, "%T", j.status().Result)
	require.NotNil(t, res.SetAside)
	assert.Contains(t, res.SetAside.Note, "lmm mod restore-set-aside m1")
	stored := []string{filepath.Join(res.SetAside.Dir, "mod_path", "Mods", "settings.ini")}
	assert.Equal(t, "the mod's own", readFile(t, stored[0]))

	rec := doAPI(s, http.MethodGet, scoped("/api/v1/mods/"+fixtureSourceID+"/m1", game), "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"has_set_aside": true`)

	j = runFlow(t, s, game, "mod_restore_set_aside", `{"source_id":"`+fixtureSourceID+`","mod_id":"m1"}`, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	assert.Equal(t, "the mod's own", readFile(t, made))
	assert.NoFileExists(t, stored[0])

	rec = doAPI(s, http.MethodGet, scoped("/api/v1/mods/"+fixtureSourceID+"/m1", game), "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), `"has_set_aside"`)
}

func TestFlowModReinstall_PlainKeepsTheFile(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	deployFixtureProfile(t, s, game)
	made := deployedPath(game, "Mods/settings.ini")
	require.NoError(t, os.WriteFile(made, []byte("kept"), 0o644))
	require.NoError(t, os.Remove(deployedPath(game, deployFixtureFile)))

	j := runFlow(t, s, game, "mod_reinstall", `{"source_id":"`+fixtureSourceID+`","mod_id":"m1"}`, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	assert.Equal(t, "kept", readFile(t, made))
	assert.Equal(t, "pak bytes", deployedContent(t, game, deployFixtureFile), "its file is put back")
}

func TestFlowModRestoreSetAside_RefusesWhatIsInTheWay(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	deployFixtureProfile(t, s, game)
	made := deployedPath(game, "Mods/settings.ini")
	require.NoError(t, os.WriteFile(made, []byte("old"), 0o644))
	j := runFlow(t, s, game, "mod_reinstall", `{"source_id":"`+fixtureSourceID+`","mod_id":"m1","reset":true}`, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	require.NoError(t, os.WriteFile(made, []byte("new"), 0o644))

	j = runFlow(t, s, game, "mod_restore_set_aside", `{"source_id":"`+fixtureSourceID+`","mod_id":"m1"}`, "")
	assert.Equal(t, jobFailed, j.status().State)
	assert.Equal(t, "new", readFile(t, made), "never overwritten")
}

func TestFlowModReinstall_PlanValidates(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	rec := doAPI(s, http.MethodPost, scoped("/api/v1/plans/mod_reinstall", game), `{"mod_id":"m1"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = doAPI(s, http.MethodPost, scoped("/api/v1/plans/mod_reinstall", game), `{"source_id":"`+fixtureSourceID+`","mod_id":"m1","update":true}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = doAPIWithoutCSRF(s, http.MethodPost, scoped("/api/v1/plans/mod_reinstall", game), `{"source_id":"`+fixtureSourceID+`","mod_id":"m1"}`)
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}
