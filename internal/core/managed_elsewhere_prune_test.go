package core_test

// #684 re-review (1): a mod handed to another program before that program
// replaced lmm's links still has symlinks into lmm's cache in the game. A
// cache prune must never remove the entry they point into - while the mod
// is tracked (its records are set aside, not in deployed_files), and after
// lmm stops tracking it (no record names the links at all).

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedManagedLinks deploys version 1.0 of mod "m" by symlink while its row
// says 3.0 (1.0, 2.0 and 3.0 cached), then hands it to another program
// that has not replaced the links yet. It returns the deployed link.
func seedManagedLinks(t *testing.T, svc *core.Service, game *domain.Game) string {
	t.Helper()
	ctx := context.Background()
	setKeepPrevious(t, svc, "0")
	seedVersions(t, svc, game, "src", "m", "1.0", "2.0", "3.0")
	require.NoError(t, svc.GetInstallerForTest(game).Install(ctx, game,
		&domain.Mod{ID: "m", SourceID: "src", Version: "1.0", GameID: game.ID}, "default"))
	seedRow(t, svc, game, "default", "src", "m", "3.0", "")
	_, err := svc.SetModManagedElsewhere(ctx, "src", "m", game.ID, "default", "Updater")
	require.NoError(t, err)
	link := filepath.Join(game.ModPath, "data", "m.esp")
	info, err := os.Lstat(link)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSymlink, "the other program has not replaced lmm's link")
	return link
}

func TestManagedElsewhere_PruneKeepsTheEntryItsLinksUse(t *testing.T) {
	svc := newFlowsTestService(t)
	game := pruneGame(t, svc)
	link := seedManagedLinks(t, svc, game)

	plan, err := svc.PlanCachePrune(context.Background(), []*domain.Game{game}, core.CachePruneOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"2.0"}, prunedVersions(plan.Entries), "1.0 is what the game's links still use")
	_, err = svc.ApplyCachePrune(context.Background(), plan, nil)
	require.NoError(t, err)
	_, err = os.Stat(link)
	assert.NoError(t, err, "the link still resolves")
}

func TestManagedElsewhere_PruneOfUntrackedModsKeepsLiveLinks(t *testing.T) {
	svc := newFlowsTestService(t)
	game := pruneGame(t, svc)
	link := seedManagedLinks(t, svc, game)
	_, err := svc.UninstallMod(context.Background(), game, "default", "src", "m", core.UninstallOptions{})
	require.NoError(t, err)

	// A game directory lmm cannot read could hide such a link: when in
	// doubt, keep.
	if os.Geteuid() != 0 {
		locked := filepath.Join(game.ModPath, "locked")
		require.NoError(t, os.Mkdir(locked, 0o000))
		plan, err := svc.PlanCachePrune(context.Background(), []*domain.Game{game}, core.CachePruneOptions{IncludeUninstalled: true})
		require.NoError(t, err)
		assert.Empty(t, plan.Entries)
		require.Len(t, plan.Skipped, 1)
		assert.Contains(t, plan.Skipped[0].Reason, "links into the cache")
		require.NoError(t, os.Remove(locked))
	}

	plan, err := svc.PlanCachePrune(context.Background(), []*domain.Game{game}, core.CachePruneOptions{IncludeUninstalled: true})
	require.NoError(t, err)
	assert.NotContains(t, prunedVersions(plan.Entries), "1.0", "a link in the game still points into it")
	_, err = svc.ApplyCachePrune(context.Background(), plan, nil)
	require.NoError(t, err)
	_, err = os.Stat(link)
	assert.NoError(t, err, "the link still resolves")
	assert.Equal(t, []string{"1.0"}, cachedVersions(t, svc, game, "src", "m", "1.0", "2.0", "3.0"))
}
