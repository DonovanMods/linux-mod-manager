package core_test

// #687 review: removing ONE profile entry for a mod that is not installed -
// the Health card's "Remove from profile…" and `lmm profile remove-entry` -
// leaves every other entry, pending ones included, as it was.

import (
	"context"
	"errors"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listedKeys(t *testing.T, svc *core.Service, gameID, profile string) []string {
	t.Helper()
	p, err := svc.NewProfileManager().Get(context.Background(), gameID, profile)
	require.NoError(t, err)
	var out []string
	for _, ref := range p.Mods {
		out = append(out, domain.ModKey(ref.SourceID, ref.ModID))
	}
	return out
}

func TestRemoveProfileEntry_RemovesOnlyThatEntry(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	pm := svc.NewProfileManager()
	seedNamedInstalledMod(t, svc, game, "src", "kept", "Kept Mod", "1.0", true, map[string][]byte{"kept.esp": []byte("x")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "kept", "1.0")
	seedProfileWithMod(t, svc, game.ID, "default", "curseforge", "26886", "")
	require.NoError(t, pm.AddMod(ctx, game.ID, "default", domain.ModReference{SourceID: "curseforge", ModID: "77", PendingInstall: true}))
	seedProfileWithMod(t, svc, game.ID, "default", "curseforge", "1815567", "")

	plan, err := svc.PlanRemoveProfileEntry(ctx, game, "default", "curseforge", "26886")
	require.NoError(t, err)
	assert.Equal(t, "curseforge", plan.SourceID)
	assert.Equal(t, "26886", plan.ModID)
	assert.Equal(t, "default", plan.Profile)
	require.NoError(t, svc.ApplyRemoveProfileEntry(ctx, plan))

	assert.Equal(t, []string{"src:kept", "curseforge:77", "curseforge:1815567"}, listedKeys(t, svc, game.ID, "default"))
	p, err := pm.Get(ctx, game.ID, "default")
	require.NoError(t, err)
	assert.True(t, p.Mods[1].PendingInstall, "a pending entry keeps its mark")
	_, err = svc.GetInstalledMod(ctx, "src", "kept", game.ID, "default")
	assert.NoError(t, err)
}

func TestPlanRemoveProfileEntry_Refuses(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	pm := svc.NewProfileManager()
	seedNamedInstalledMod(t, svc, game, "src", "kept", "Kept Mod", "1.0", true, map[string][]byte{"kept.esp": []byte("x")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "kept", "1.0")
	require.NoError(t, pm.AddMod(ctx, game.ID, "default", domain.ModReference{SourceID: "src", ModID: "todo", Todo: &domain.CollectionTodo{Reason: domain.TodoNotInstalled}}))

	_, err := svc.PlanRemoveProfileEntry(ctx, game, "default", "src", "kept")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "lmm uninstall", "an installed mod is an uninstall")

	_, err = svc.PlanRemoveProfileEntry(ctx, game, "default", "src", "missing")
	require.ErrorIs(t, err, domain.ErrModNotFound)

	seedProfileWithMod(t, svc, game.ID, "default", "other", "kept", "")
	_, err = svc.PlanRemoveProfileEntry(ctx, game, "default", "", "kept")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "source:kept", "a bare id two sources share is ambiguous")
	_, err = svc.PlanRemoveProfileEntry(ctx, game, "default", "", "todo")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "lmm profile finish", "a bare id resolves to its one entry")

	_, err = svc.PlanRemoveProfileEntry(ctx, game, "default", "src", "todo")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "lmm profile finish")
}

func TestApplyRemoveProfileEntry_RefusesAStalePlan(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	seedProfileWithMod(t, svc, game.ID, "default", "src", "m", "1.0")
	plan, err := svc.PlanRemoveProfileEntry(ctx, game, "default", "src", "m")
	require.NoError(t, err)
	seedNamedInstalledMod(t, svc, game, "src", "m", "Mod", "1.0", true, map[string][]byte{"m.esp": []byte("x")})

	err = svc.ApplyRemoveProfileEntry(ctx, plan)
	require.True(t, errors.Is(err, core.ErrStalePlan), "%v", err)
	assert.Equal(t, []string{"src:m"}, listedKeys(t, svc, game.ID, "default"))
}
