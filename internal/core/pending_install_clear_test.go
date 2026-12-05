package core_test

// #687 review: every path that records a mod as installed under a profile
// clears the entry's pending_install mark - not only an upsert. The mark
// says "waiting for `lmm profile apply`"; left on an installed mod, a later
// uninstall would hide the entry from verify's listed-not-installed row.

import (
	"context"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	cachepkg "github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pendingMark reports profile's mark on sourceID/modID's entry.
func pendingMark(t *testing.T, svc *core.Service, gameID, profile, sourceID, modID string) bool {
	t.Helper()
	p, err := svc.NewProfileManager().Get(context.Background(), gameID, profile)
	require.NoError(t, err)
	for _, ref := range p.Mods {
		if ref.SourceID == sourceID && ref.ModID == modID {
			return ref.PendingInstall
		}
	}
	t.Fatalf("%s does not list %s:%s", profile, sourceID, modID)
	return false
}

// addPendingRef lists sourceID/modID in profile, marked pending.
func addPendingRef(t *testing.T, svc *core.Service, gameID, profile, sourceID, modID, version string) {
	t.Helper()
	pm := svc.NewProfileManager()
	if _, err := pm.Get(context.Background(), gameID, profile); err != nil {
		_, err := pm.Create(context.Background(), gameID, profile)
		require.NoError(t, err)
	}
	require.NoError(t, pm.AddMod(context.Background(), gameID, profile, domain.ModReference{SourceID: sourceID, ModID: modID, Version: version, PendingInstall: true}))
	require.True(t, pendingMark(t, svc, gameID, profile, sourceID, modID), "precondition")
}

func TestPendingMark_ApplyCopyingAnotherProfilesRowClearsIt(t *testing.T) {
	ctx := context.Background()
	// l1Fixture: alt lists a, which only default's row records, its bytes
	// complete in the cache - the apply deploys it from there and copies
	// the row (cachedRowElsewhere).
	f := l1Fixture(t)
	cache := f.svc.GetGameCache(f.game)
	require.NoError(t, cachepkg.MarkFileComplete(cache.ModPath(cachepkg.Key{GameID: "sky", SourceID: "local", ModID: "a", Version: "unknown"}), "a.zip"))
	row, err := f.svc.GetInstalledMod(ctx, "local", "a", "sky", "default")
	require.NoError(t, err)
	row.FileIDs = []string{"a.zip"}
	require.NoError(t, f.svc.SaveInstalledMod(ctx, row))
	alt, err := f.svc.NewProfileManager().Get(ctx, "sky", "alt")
	require.NoError(t, err)
	alt.Mods[0].PendingInstall = true
	require.NoError(t, config.SaveProfile(f.svc.ConfigDir(), alt))
	require.True(t, pendingMark(t, f.svc, "sky", "alt", "local", "a"), "precondition")

	plan, result := applyProfile(t, f.svc, f.game, "alt")
	require.Len(t, plan.ToEnable, 1)
	assert.Equal(t, 1, result.Enabled)
	assert.False(t, pendingMark(t, f.svc, "sky", "alt", "local", "a"))
}

func TestPendingMark_SwitchCopyingAnotherProfilesRowClearsIt(t *testing.T) {
	svc := newFlowsTestService(t)
	ctx := context.Background()
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	pm := svc.NewProfileManager()
	_, err := pm.Create(ctx, game.ID, "default")
	require.NoError(t, err)
	require.NoError(t, pm.SetDefault(ctx, game.ID, "default"))
	seedInstalledModUnderProfile(t, svc, game, "default", "src", "1", "Test Mod", "1.0", false, map[string][]byte{"plugin.esp": []byte("data")})
	addPendingRef(t, svc, game.ID, "target", "src", "1", "1.0")

	plan, err := svc.PlanProfileSwitch(ctx, game, "target")
	require.NoError(t, err)
	require.Len(t, plan.ToEnable, 1)
	result, err := svc.ApplyProfileSwitch(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Enabled)
	assert.False(t, pendingMark(t, svc, game.ID, "target", "src", "1"))
}

func TestPendingMark_ApplyRecordingAWorkshopItemClearsIt(t *testing.T) {
	svc := newFlowsTestService(t)
	ctx := context.Background()
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	pm := svc.NewProfileManager()
	_, err := pm.Create(ctx, game.ID, "default")
	require.NoError(t, err)
	require.NoError(t, svc.SaveInstalledMod(ctx, &domain.InstalledMod{
		Mod:         domain.Mod{ID: "111000111", SourceID: "steamworkshop", Name: "Workshop item", Version: "9876543210", GameID: game.ID},
		ProfileName: "default", UpdatePolicy: domain.UpdateNotify, Enabled: true, Deployed: true,
		External: true, ExternalPath: "/steam/workshop/content/1/111000111",
	}))
	addPendingRef(t, svc, game.ID, "shared", "steamworkshop", "111000111", "9876543210")
	require.NoError(t, pm.SetDefault(ctx, game.ID, "shared"))

	plan, result := applyProfile(t, svc, game, "shared")
	require.Len(t, plan.ToInstall, 1)
	require.True(t, plan.ToInstall[0].External)
	assert.Equal(t, 1, result.Installed)
	assert.False(t, pendingMark(t, svc, game.ID, "shared", "steamworkshop", "111000111"))
}

func TestPendingMark_ApplyRecordingAManagedModClearsIt(t *testing.T) {
	svc := newFlowsTestService(t)
	ctx := context.Background()
	game := managedTestGame(t)
	seedManagedMod(t, svc, game)
	addPendingRef(t, svc, game.ID, "other", "src", "tsm", "4.15.9")
	require.NoError(t, svc.NewProfileManager().SetDefault(ctx, game.ID, "other"))

	plan, result := applyProfile(t, svc, game, "other")
	require.Len(t, plan.ToInstall, 1)
	assert.Equal(t, 1, result.Installed)
	assert.False(t, pendingMark(t, svc, game.ID, "other", "src", "tsm"))
}
