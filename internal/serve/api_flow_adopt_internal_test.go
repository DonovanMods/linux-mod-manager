package serve

// The adopt flow end to end through the entry points the SPA drives: POST
// /api/v1/plans/adopt, then POST /api/v1/jobs - with assertions on the end
// state (the DB row the adoption created) and on the ONE result document
// carrying both applies' counts.

import (
	"encoding/json/v2"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedUntrackedMod drops an untracked mod directory into the fixture game's
// mod_path - what an adopt exists to take on. The fixture game is in
// extract mode, where a scan looks at directories.
func seedUntrackedMod(t *testing.T, modPath, name string) {
	t.Helper()
	dir := filepath.Join(modPath, name)
	require.NoError(t, os.MkdirAll(dir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "data.esp"), []byte("mod bytes"), 0644))
}

func TestAPIFlow_Adopt_PlansTheScanAndAdoptsIt(t *testing.T) {
	s, svc, game := newFlowFixtureServer(t)
	seedUntrackedMod(t, game.ModPath, "FoundMod")

	planID, planBody := planFlow(t, s, game, "adopt", `{"skip_match":true}`)

	// The plan document is core.AdoptPlan verbatim - the scan facts the SPA
	// renders before asking.
	var planned struct {
		Plan core.AdoptPlan `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(planBody, &planned))
	require.Len(t, planned.Plan.Scan.Untracked, 1)
	assert.Equal(t, "FoundMod", planned.Plan.Scan.Untracked[0].FileName)
	assert.Len(t, planned.Plan.Matches, 1, "one match entry per untracked entry, in the same order")
	assert.True(t, planned.Plan.SkipMatch, "the plan echoes the option it was computed with")

	before, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)

	j := startFlowJob(t, s, planID, "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)

	result, ok := j.status().Result.(*core.AdoptResult)
	require.True(t, ok)
	assert.Equal(t, 1, result.Adopted)
	assert.Equal(t, 0, result.Failed)

	after, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)
	assert.Len(t, after, len(before)+1, "the adopted mod has an installed_mods row")
}

// TestAPIFlow_Adopt_FoldsTheBackfillCountIntoTheOneResult pins #333's
// additive AdoptResult.Backfilled: a browser confirms between the plan and
// the job, so BOTH applies run inside the job, and one document reports
// them. The fixture's seeded mod is source-linked with no author, which is
// exactly what ScanLocal counts as a backfill candidate.
func TestAPIFlow_Adopt_FoldsTheBackfillCountIntoTheOneResult(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	seedUntrackedMod(t, game.ModPath, "FoundMod")

	planID, planBody := planFlow(t, s, game, "adopt", "")
	var planned struct {
		Plan core.AdoptPlan `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(planBody, &planned))
	require.Len(t, planned.Plan.Scan.Backfill, 1, "the plan names the rows the backfill will process")

	j := startFlowJob(t, s, planID, "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)

	result, ok := j.status().Result.(*core.AdoptResult)
	require.True(t, ok)
	assert.Equal(t, 1, result.Backfilled, "the backfill's own count reaches the job's single result")
	assert.Equal(t, 1, result.Adopted)
}

// TestAPIFlow_Adopt_SkipMatchSuppressesTheBackfill pins that --skip-match
// carries through: with it, the plan has nothing for the backfill Apply to
// do, so the folded count is zero and the document drops the member.
func TestAPIFlow_Adopt_SkipMatchSuppressesTheBackfill(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	seedUntrackedMod(t, game.ModPath, "FoundMod")

	planID, planBody := planFlow(t, s, game, "adopt", `{"skip_match":true}`)
	var planned struct {
		Plan core.AdoptPlan `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(planBody, &planned))
	assert.Empty(t, planned.Plan.Scan.Backfill)

	j := startFlowJob(t, s, planID, "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)

	body, err := json.Marshal(j.status())
	require.NoError(t, err)
	assert.NotContains(t, string(body), "backfilled",
		"omitzero: a document with no backfill is what it always was")
}

// TestAPIFlow_Adopt_DryRunIsPlanOnly pins the ruling in kind_adopt.go's
// file comment: previewing is the dry run, so the plan endpoint mutates
// nothing and the kind offers no dry-run option to misinterpret.
func TestAPIFlow_Adopt_DryRunIsPlanOnly(t *testing.T) {
	s, svc, game := newFlowFixtureServer(t)
	seedUntrackedMod(t, game.ModPath, "FoundMod")

	before, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)

	_, _ = planFlow(t, s, game, "adopt", "")

	after, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)
	assert.Len(t, after, len(before), "planning wrote nothing")

	rec := doAPI(s, http.MethodPost, scoped("/api/v1/plans/adopt", game), `{"dry_run":true}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "an unknown option is refused, never silently ignored")
}

// TestAPIFlow_Adopt_AdoptsAnEntryAsManagedElsewhere is #684's web half of
// `lmm import --managed`: the plan marks the named entry, and the job
// adopts it as managed by the program while the other is adopted as usual.
func TestAPIFlow_Adopt_AdoptsAnEntryAsManagedElsewhere(t *testing.T) {
	s, svc, game := newFlowFixtureServer(t)
	seedUntrackedMod(t, game.ModPath, "AppMod")
	seedUntrackedMod(t, game.ModPath, "MyMod")

	rec := doAPI(s, http.MethodPost, scoped("/api/v1/plans/adopt", game), `{"skip_match":true,"managed_elsewhere":["Nope"]}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// #685: naming entries adopts exactly those, so MyMod is named too.
	planID, planBody := planFlow(t, s, game, "adopt",
		`{"skip_match":true,"only":["MyMod"],"managed_elsewhere":["AppMod"],"managed_by":"Mod Updater"}`)
	var planned struct {
		Plan core.AdoptPlan `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(planBody, &planned))
	assert.Equal(t, "Mod Updater", planned.Plan.ManagedBy)
	marked := map[string]bool{}
	for _, m := range planned.Plan.Matches {
		marked[m.Untracked.FileName] = m.ManagedElsewhere
	}
	assert.Equal(t, map[string]bool{"AppMod": true, "MyMod": false}, marked)

	j := startFlowJob(t, s, planID, "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)

	mods, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)
	byName := map[string]bool{}
	for _, m := range mods {
		byName[m.Name] = m.ManagedElsewhere
		if m.ManagedElsewhere {
			assert.Equal(t, "Mod Updater", m.ManagedBy)
		}
	}
	assert.True(t, byName["AppMod"], "%+v", mods)
	assert.False(t, byName["MyMod"])
}

// TestAPIFlow_Adopt_ManagedTickAloneAdoptsOnlyThatEntry is #685's owner
// case through the web path: TradeSkillMaster and TradeSkillMaster_AppHelper
// side by side, no rows, the modal's "Select none" then the managed tick on
// TradeSkillMaster. The plan lists exactly that entry, and the job adopts
// exactly it, as managed - its neighbour is left alone.
func TestAPIFlow_Adopt_ManagedTickAloneAdoptsOnlyThatEntry(t *testing.T) {
	s, svc, game := newFlowFixtureServer(t)
	seedUntrackedMod(t, game.ModPath, "TradeSkillMaster")
	seedUntrackedMod(t, game.ModPath, "TradeSkillMaster_AppHelper")
	before, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)

	planID, planBody := planFlow(t, s, game, "adopt",
		`{"skip_match":true,"only":[],"managed_elsewhere":["TradeSkillMaster"],"managed_by":"TSM app"}`)
	var planned struct {
		Plan core.AdoptPlan `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(planBody, &planned))
	require.Len(t, planned.Plan.Matches, 1)
	assert.Equal(t, "TradeSkillMaster", planned.Plan.Matches[0].Untracked.FileName)
	assert.True(t, planned.Plan.Matches[0].ManagedElsewhere)
	require.Len(t, planned.Plan.Unselected, 1)
	assert.Equal(t, "TradeSkillMaster_AppHelper", planned.Plan.Unselected[0].FileName)

	j := startFlowJob(t, s, planID, "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)
	tally := j.status().Tally
	require.NotNil(t, tally, "an adopt says what it adopted")
	assert.Equal(t, "adopt", tally.Kind)
	assert.Equal(t, 1, tally.Applied)

	after, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)
	require.Len(t, after, len(before)+1)
	var tsm bool
	for _, m := range after {
		assert.NotEqual(t, "TradeSkillMaster_AppHelper", m.Name, "an entry not picked is left alone")
		if m.Name == "TradeSkillMaster" {
			tsm = m.ManagedElsewhere && m.ManagedBy == "TSM app"
		}
	}
	assert.True(t, tsm, "%+v", after)
}

// TestAPIFlow_Adopt_ASkippedEntryIsReportedOnTheTally pins #685's other
// half of "never silently": an entry the adopt skips as a duplicate is
// counted on the job's tally with its reason, which the web UI shows where
// the job finished.
func TestAPIFlow_Adopt_ASkippedEntryIsReportedOnTheTally(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	// The fixture's seeded mod is "Mod One"; "ModOne" normalizes onto it.
	seedUntrackedMod(t, game.ModPath, "Mod_One")

	planID, planBody := planFlow(t, s, game, "adopt", `{"skip_match":true,"only":["Mod_One"]}`)
	var planned struct {
		Plan core.AdoptPlan `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(planBody, &planned))
	require.Len(t, planned.Plan.Matches, 1)
	assert.Equal(t, "Mod One", planned.Plan.Matches[0].DuplicateOf)

	j := startFlowJob(t, s, planID, "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)
	tally := j.status().Tally
	require.NotNil(t, tally)
	assert.Equal(t, 1, tally.Skipped)
	assert.Equal(t, []string{`Mod_One — duplicate of "Mod One"`}, tally.SkippedNotes)
}

// TestAPIFlow_Adopt_NamingATrackedEntryIs400 pins #685's refusal over the
// API: an entry lmm already tracks is refused with the mod it belongs to.
func TestAPIFlow_Adopt_NamingATrackedEntryIs400(t *testing.T) {
	s, _, game := newFlowFixtureServer(t)
	seedUntrackedMod(t, game.ModPath, "Mod One")

	rec := doAPI(s, http.MethodPost, scoped("/api/v1/plans/adopt", game), `{"skip_match":true,"only":["Mod One"]}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `belongs to \"Mod One\"`)
}

// TestAPIFlow_Adopt_PicksApplyToThePlanWithoutReplanning pins the #685
// review's fix through the web path: the modal plans once, and its picks -
// "Select none", then the managed tick on TradeSkillMaster - travel with
// Confirm as the job's options, so a tick sends no new plan request and so
// no new source search. Exactly the picked entry is adopted, as managed.
func TestAPIFlow_Adopt_PicksApplyToThePlanWithoutReplanning(t *testing.T) {
	s, svc, game := newFlowFixtureServer(t)
	seedUntrackedMod(t, game.ModPath, "TradeSkillMaster")
	seedUntrackedMod(t, game.ModPath, "TradeSkillMaster_AppHelper")
	before, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)

	planID, planBody := planFlow(t, s, game, "adopt", `{"skip_match":true}`)
	var planned struct {
		Plan core.AdoptPlan `json:"plan"`
	}
	require.NoError(t, json.Unmarshal(planBody, &planned))
	require.Len(t, planned.Plan.Matches, 2, "the modal's plan covers every untracked entry")

	j := startFlowJob(t, s, planID, `{"only":[],"managed_elsewhere":["TradeSkillMaster"],"managed_by":"TSM app"}`)
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)
	result, ok := j.status().Result.(*core.AdoptResult)
	require.True(t, ok)
	assert.Equal(t, 1, result.Adopted)

	after, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)
	require.Len(t, after, len(before)+1)
	var tsm bool
	for _, m := range after {
		assert.NotEqual(t, "TradeSkillMaster_AppHelper", m.Name, "an entry not picked is left alone")
		if m.Name == "TradeSkillMaster" {
			tsm = m.ManagedElsewhere && m.ManagedBy == "TSM app"
		}
	}
	assert.True(t, tsm, "%+v", after)
}
