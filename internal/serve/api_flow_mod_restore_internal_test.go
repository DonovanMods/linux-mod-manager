package serve

// #683 through the entry points the SPA drives: the Health read groups a
// mod's files replaced outside lmm into one restorable row, and the
// mod_restore plan/job puts the mod's own file back - only after a plan
// that lists it, and never over a file that changed after that plan.

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFlowModRestore_HealthGroupsAndRestoreOverwrites(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	deployFixtureProfile(t, s, game)

	// Something other than lmm replaces the mod's link with its own file.
	target := deployedPath(game, deployFixtureFile)
	require.NoError(t, os.Remove(target))
	require.NoError(t, os.WriteFile(target, []byte("theirs"), 0o644))

	rec := doAPI(s, http.MethodGet, scoped("/api/v1/health", game)+"&force=1", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := rec.Body.String()
	assert.Contains(t, body, `"status": "deployed_modified"`)
	assert.Contains(t, body, `"path": "`+deployFixtureFile+`"`)
	assert.Contains(t, body, `"restorable": true`)
	assert.Contains(t, body, "replaced outside lmm")

	// The deploy job keeps it, and says so.
	j := runFlow(t, s, game, "deploy", `{}`, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	assert.Equal(t, "theirs", readFile(t, target), "a deploy never overwrites it")

	id, raw := planFlow(t, s, game, "mod_restore", `{"source_id":"`+fixtureSourceID+`","mod_id":"m1"}`)
	var plan struct {
		Plan struct {
			Restore []struct {
				Path string `json:"path"`
			} `json:"restore"`
			Note string `json:"note"`
		} `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(raw, &plan), string(raw))
	require.Len(t, plan.Plan.Restore, 1, string(raw))
	assert.Equal(t, deployFixtureFile, plan.Plan.Restore[0].Path)
	assert.Contains(t, plan.Plan.Note, "What is there now is lost")
	assert.Equal(t, "theirs", readFile(t, target), "planning writes nothing")

	j = startFlowJob(t, s, id, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	assert.Equal(t, "pak bytes", deployedContent(t, game, deployFixtureFile), "the mod's own file is back")
	fi, err := os.Lstat(target)
	require.NoError(t, err)
	assert.NotZero(t, fi.Mode()&os.ModeSymlink, "deployed the way the mod was: a link")

	rec = doAPI(s, http.MethodGet, scoped("/api/v1/health", game)+"&force=1", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), `"restorable": true`, "nothing left to restore")
}

func TestFlowModRestore_StalePlanWritesNothing(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	deployFixtureProfile(t, s, game)

	target := deployedPath(game, deployFixtureFile)
	require.NoError(t, os.Remove(target))
	require.NoError(t, os.WriteFile(target, []byte("theirs"), 0o644))

	id, _ := planFlow(t, s, game, "mod_restore", `{"source_id":"`+fixtureSourceID+`","mod_id":"m1"}`)
	// The other program writes again after the plan listed the file.
	require.NoError(t, os.WriteFile(target, []byte("theirs, newer and longer"), 0o644))

	j := startFlowJob(t, s, id, "")
	assert.Equal(t, jobFailed, j.status().State)
	assert.Equal(t, "theirs, newer and longer", readFile(t, target), "a stale plan overwrites nothing")
}

func TestFlowModRestore_PlanRequiresTheMod(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	rec := doAPI(s, http.MethodPost, scoped("/api/v1/plans/mod_restore", game), `{"mod_id":"m1"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = doAPIWithoutCSRF(s, http.MethodPost, scoped("/api/v1/plans/mod_restore", game), `{"source_id":"`+fixtureSourceID+`","mod_id":"m1"}`)
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}
