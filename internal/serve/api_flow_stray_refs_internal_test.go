package serve

// #687 over /api/v1: the web adopt of the owner's WoW AddOns never leaves a
// profile entry without its installed row, and the Health card's verify
// reports an entry that is listed but not installed, with both directions
// reachable through the plan kinds its buttons open.

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// curseForgeWoWSource is a searchable CurseForge double for World of
// Warcraft: every search answers TradeSkillMaster (manual-only, as
// CurseForge classifies it) and ExploreForever, each carrying CurseForge's
// own game id, "1", as the real client does.
type curseForgeWoWSource struct{ fixtureSource }

func (*curseForgeWoWSource) ID() string                  { return "curseforge" }
func (*curseForgeWoWSource) Name() string                { return "CurseForge" }
func (*curseForgeWoWSource) IgnoresGameIdentifier() bool { return false }
func (*curseForgeWoWSource) Capabilities() source.Capabilities {
	return source.Capabilities{Search: true}
}

func (*curseForgeWoWSource) Search(context.Context, source.SearchQuery) (source.SearchResult, error) {
	no := false
	return source.SearchResult{Mods: []domain.Mod{
		{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "1", ManualOnly: true, Distributable: &no},
		{ID: "1815567", SourceID: "curseforge", Name: "ExploreForever", GameID: "1"},
	}}, nil
}

func (*curseForgeWoWSource) GetMod(context.Context, string, string) (*domain.Mod, error) {
	return nil, domain.ErrModNotFound
}

// wowAddOnFolders are the owner's AddOns shapes.
var wowAddOnFolders = []string{"TradeSkillMaster", "TradeSkillMaster_AppHelper", "LoreForever", "LoreForever_Voice_Default", "NaowhForever_Discovery"}

func newWoWAdoptServer(t *testing.T) (*Server, *core.Service, *domain.Game) {
	t.Helper()
	s, svc, game := newFlowFixtureServer(t)
	svc.RegisterSource(&curseForgeWoWSource{})
	game.SourceIDs = map[string]string{"curseforge": "1"}
	require.NoError(t, svc.SaveGame(t.Context(), game))
	for _, name := range wowAddOnFolders {
		dir := filepath.Join(game.ModPath, name)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".toc"), []byte("## Title: "+name), 0o644))
	}
	return s, svc, game
}

func TestAPIFlow_Adopt_TheWoWAddOnsNeverSplitARowFromItsEntry(t *testing.T) {
	all := `"` + strings.Join(wowAddOnFolders, `","`) + `"`
	cases := map[string]struct{ plan, job string }{
		"adopt all":                       {plan: "", job: ""},
		"old semantics: all, one managed": {plan: `{"only":[` + all + `],"managed_elsewhere":["TradeSkillMaster_AppHelper"],"managed_by":"TSM app"}`},
		"picked in the modal":             {plan: "", job: `{"only":[` + all + `],"managed_elsewhere":["TradeSkillMaster"],"managed_by":"TSM app"}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s, svc, game := newWoWAdoptServer(t)
			planID, planBody := planFlow(t, s, game, "adopt", tc.plan)
			var planned struct {
				Plan core.AdoptPlan `json:"plan"`
			}
			require.NoError(t, json.Unmarshal(planBody, &planned))
			for _, m := range planned.Plan.Matches {
				if m.Mod != nil {
					assert.Equal(t, "TradeSkillMaster", m.Untracked.FileName, "only TradeSkillMaster is a match; %s shares at most a word", m.Untracked.FileName)
				}
			}

			j := startFlowJob(t, s, planID, tc.job)
			require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)

			profile, err := svc.NewProfileManager().Get(t.Context(), game.ID, "default")
			require.NoError(t, err)
			for _, ref := range profile.Mods {
				_, err := svc.GetInstalledMod(t.Context(), ref.SourceID, ref.ModID, game.ID, "default")
				assert.NoError(t, err, "%s:%s is listed with no installed row (Ruling 16)", ref.SourceID, ref.ModID)
			}
			_, err = svc.GetInstalledMod(t.Context(), "curseforge", "26886", game.ID, "default")
			require.NoError(t, err)

			// And so the Health card has nothing listed-not-installed to say.
			rec := doAPI(s, http.MethodGet, scoped("/api/v1/health", game), "")
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), core.VerifyStatusListedNotInstalled)
		})
	}
}

// TestAPIFlow_Health_ListsAnEntryListedButNotInstalled is the owner's
// profile after the old adopt: the Health card reads the row, and its
// Remove from profile opens the one-entry plan, which removes that entry
// and leaves every other - the pending one included - as it was.
func TestAPIFlow_Health_ListsAnEntryListedButNotInstalled(t *testing.T) {
	s, svc, game := newFlowFixtureServer(t)
	pm := svc.NewProfileManager()
	require.NoError(t, pm.AddMod(t.Context(), game.ID, "default", domain.ModReference{SourceID: "curseforge", ModID: "26886"}))
	require.NoError(t, pm.AddMod(t.Context(), game.ID, "default", domain.ModReference{SourceID: "curseforge", ModID: "77", PendingInstall: true}))
	require.NoError(t, pm.AddMod(t.Context(), game.ID, "default", domain.ModReference{SourceID: "curseforge", ModID: "1815567"}))
	before, err := pm.Get(t.Context(), game.ID, "default")
	require.NoError(t, err)

	rec := doAPI(s, http.MethodGet, scoped("/api/v1/health", game), "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var report core.VerifyReport
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))
	var rows []core.VerifyFinding
	for _, f := range report.Result.Findings {
		if f.Status == core.VerifyStatusListedNotInstalled {
			rows = append(rows, f)
		}
	}
	require.Len(t, rows, 2, "the pending entry waits for an apply")
	assert.Equal(t, "curseforge", rows[0].SourceID)
	assert.Equal(t, "26886", rows[0].ModID)
	assert.False(t, rows[0].Fixable)
	assert.Contains(t, rows[0].FixableReason, "lmm profile remove-entry curseforge:26886")

	// Remove from profile: the one-entry plan names the entry, and the job
	// removes it - only it.
	planID, planBody := planFlow(t, s, game, "profile_remove_entry", `{"source_id":"curseforge","mod_id":"26886"}`)
	assert.Contains(t, string(planBody), `"26886"`)
	j := startFlowJob(t, s, planID, "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)
	after, err := pm.Get(t.Context(), game.ID, "default")
	require.NoError(t, err)
	var want []domain.ModReference
	for _, ref := range before.Mods {
		if ref.ModID != "26886" {
			want = append(want, ref)
		}
	}
	assert.Equal(t, want, after.Mods, "every other entry is as it was, the pending mark included")
}

// TestAPIFlow_Health_InstallTouchesOnlyThatMod: the row's Install opens the
// install plan for that one mod, which installs it and clears nothing
// else - a pending entry keeps its mark and stays uninstalled.
func TestAPIFlow_Health_InstallTouchesOnlyThatMod(t *testing.T) {
	s, svc, game, _ := newInstallFixtureServer(t)
	pm := svc.NewProfileManager()
	require.NoError(t, pm.AddMod(t.Context(), game.ID, "default", domain.ModReference{SourceID: fixtureSourceID, ModID: installModID}))
	require.NoError(t, pm.AddMod(t.Context(), game.ID, "default", domain.ModReference{SourceID: "curseforge", ModID: "77", PendingInstall: true}))
	before, err := pm.Get(t.Context(), game.ID, "default")
	require.NoError(t, err)
	rowsBefore, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)

	j := runFlow(t, s, game, "install", installPlanBody(installModID), "")
	require.Equal(t, jobSucceeded, j.status().State, "%v", j.status().Error)

	rowsAfter, err := svc.GetInstalledMods(t.Context(), game.ID, "default")
	require.NoError(t, err)
	assert.Len(t, rowsAfter, len(rowsBefore)+1, "one row: the mod installed")
	_, err = svc.GetInstalledMod(t.Context(), fixtureSourceID, installModID, game.ID, "default")
	require.NoError(t, err)
	after, err := pm.Get(t.Context(), game.ID, "default")
	require.NoError(t, err)
	require.Len(t, after.Mods, len(before.Mods))
	for i, ref := range after.Mods {
		assert.Equal(t, before.Mods[i].SourceID+":"+before.Mods[i].ModID, ref.SourceID+":"+ref.ModID)
		if ref.ModID == "77" {
			assert.True(t, ref.PendingInstall, "the pending entry keeps its mark")
		}
	}
}
