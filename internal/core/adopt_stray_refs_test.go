package core_test

// #687: an adopt never leaves a profile ref without its installed row
// (Ruling 16). The owner's web adopt left version-less refs to CurseForge's
// TradeSkillMaster (26886) and ExploreForever (1815567) with no row under
// the game: the row of a source-matched entry was saved under the SOURCE's
// game id (CurseForge's numeric "1"), while its ref went to lmm's game.

import (
	"context"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wowAddOns are the owner's AddOns shapes: a mod with an app-helper
// sub-module, and the *Forever_* sub-module folders.
var wowAddOns = []string{
	"TradeSkillMaster",
	"TradeSkillMaster_AppHelper",
	"LoreForever",
	"LoreForever_Voice_Default",
	"NaowhForever",
	"NaowhForever_Discovery",
	"GearQuestForever",
}

// newWoWAdoptService is an extract-mode game named apart from its
// CurseForge game id ("1", World of Warcraft's), with a CurseForge double
// whose search answers TradeSkillMaster (manual-only, as CurseForge
// classifies it) and ExploreForever - each carrying the SOURCE's game id,
// as the real client does.
func newWoWAdoptService(t *testing.T) (*core.Service, *domain.Game, *adoptTestSource) {
	t.Helper()
	svc, game := newExtractAdoptService(t)
	src := newAdoptTestSource("curseforge")
	no := false
	src.searchMods = []domain.Mod{
		{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "1", ManualOnly: true, Distributable: &no},
		{ID: "1815567", SourceID: "curseforge", Name: "ExploreForever", GameID: "1"},
	}
	svc.RegisterSource(src)
	game.SourceIDs = map[string]string{"curseforge": "1"}
	require.NoError(t, svc.SaveGame(context.Background(), game))
	handPlaced(t, game, wowAddOns...)
	return svc, game, src
}

// assertNoSplitRefs is Ruling 16 over the whole profile: every ref it
// lists has its row under the game and the profile.
func assertNoSplitRefs(t *testing.T, svc *core.Service, game *domain.Game, profile string) {
	t.Helper()
	ctx := context.Background()
	p, err := svc.NewProfileManager().Get(ctx, game.ID, profile)
	require.NoError(t, err)
	for _, ref := range p.Mods {
		row, err := svc.GetInstalledMod(ctx, ref.SourceID, ref.ModID, game.ID, profile)
		if assert.NoError(t, err, "%s/%s is listed in the profile with no installed row under %s (Ruling 16)", ref.SourceID, ref.ModID, game.ID) {
			assert.Equal(t, game.ID, row.GameID)
		}
	}
}

func TestApplyAdopt_SourceMatchedRowIsSavedUnderTheGame(t *testing.T) {
	cases := map[string]func(names []string) core.AdoptOptions{
		"adopt all": func([]string) core.AdoptOptions { return core.AdoptOptions{} },
		// The web modal's old semantics at 789d9eca: adopt every entry,
		// one of them ticked as managed by another program.
		"adopt all with a managed tick": func(names []string) core.AdoptOptions {
			return core.AdoptOptions{Only: names, ManagedElsewhere: []string{"TradeSkillMaster_AppHelper"}, ManagedBy: "TSM app"}
		},
		"managed TradeSkillMaster": func(names []string) core.AdoptOptions {
			return core.AdoptOptions{Only: names, ManagedElsewhere: []string{"TradeSkillMaster"}, ManagedBy: "TSM app"}
		},
	}
	for name, opts := range cases {
		t.Run(name, func(t *testing.T) {
			svc, game, _ := newWoWAdoptService(t)
			ctx := context.Background()
			plan, err := svc.PlanAdopt(ctx, game, "default", opts(wowAddOns))
			require.NoError(t, err)

			result, err := svc.ApplyAdopt(ctx, game, plan, nil)
			require.NoError(t, err)
			require.Zero(t, result.Failed, "%+v", result.Failures)

			row, err := svc.GetInstalledMod(ctx, "curseforge", "26886", game.ID, "default")
			require.NoError(t, err, "TradeSkillMaster's row is under the game, beside its ref")
			assert.Equal(t, "TradeSkillMaster", row.Name)
			_, err = svc.GetInstalledMod(ctx, "curseforge", "26886", "1", "default")
			assert.Error(t, err, "no row under the source's own game id")
			assertNoSplitRefs(t, svc, game, "default")
		})
	}
}

// TestPlanAdopt_ASharedForeverWordIsNoMatch is the owner's wrong fuzzy
// match (#687): a *Forever folder shares only the word "Forever" with
// CurseForge's ExploreForever, so it stays local; TradeSkillMaster is
// still matched exactly, and its app helper is not taken for it.
func TestPlanAdopt_ASharedForeverWordIsNoMatch(t *testing.T) {
	svc, game, _ := newWoWAdoptService(t)
	plan, err := svc.PlanAdopt(context.Background(), game, "default", core.AdoptOptions{})
	require.NoError(t, err)
	matched := map[string]string{}
	for _, m := range plan.Matches {
		if m.Mod != nil {
			matched[m.Untracked.FileName] = m.Mod.ID
		}
	}
	assert.Equal(t, map[string]string{"TradeSkillMaster": "26886"}, matched)
}
