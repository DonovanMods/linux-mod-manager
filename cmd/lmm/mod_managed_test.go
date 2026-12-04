package main

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #684: `lmm mod set-managed`.

func withManagedFlags(t *testing.T, by string, unset bool) {
	t.Helper()
	oldBy, oldUnset := modManagedBy, modManagedUnset
	modManagedBy, modManagedUnset = by, unset
	t.Cleanup(func() { modManagedBy, modManagedUnset = oldBy, oldUnset })
}

func TestDoModSetManaged_SetsAndClearsTheState(t *testing.T) {
	svc, game, _ := setupDoModLockTest(t)
	seedLockableMod(t, svc, game, "a", "Mod A", "1.5")
	ctx := context.Background()

	withManagedFlags(t, "TSM app", false)
	out := captureStdout(t, func() error { return doModSetManaged(ctx, svc, game, "a") })
	assert.Contains(t, out, "✓ Mod A: managed by TSM app")
	assert.Contains(t, out, "'lmm mod set-managed a --unset' turns this off")
	row, err := svc.GetInstalledMod(ctx, "src", "a", game.ID, "default")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
	assert.Equal(t, "TSM app", row.ManagedBy)

	withManagedFlags(t, "", true)
	out = captureStdout(t, func() error { return doModSetManaged(ctx, svc, game, "a") })
	assert.Contains(t, out, "✓ Mod A: managed by lmm again")
	row, err = svc.GetInstalledMod(ctx, "src", "a", game.ID, "default")
	require.NoError(t, err)
	assert.False(t, row.ManagedElsewhere)

	err = doModSetManaged(ctx, svc, game, "a")
	require.Error(t, err)
	assert.Equal(t, "a is not managed by another program", err.Error())
}

func TestJSONGolden_ModSetManaged(t *testing.T) {
	t.Run("set", func(t *testing.T) {
		svc, game, _ := setupDoModLockTest(t)
		seedLockableMod(t, svc, game, "a", "Mod A", "1.5")
		withManagedFlags(t, "TSM app", false)

		out := runJSONCommand(t, func() error {
			return doModSetManaged(context.Background(), svc, game, "a")
		})
		assertJSONCLIGolden(t, "mod_set_managed_result", out)
	})
	t.Run("unset", func(t *testing.T) {
		svc, game, _ := setupDoModLockTest(t)
		seedLockableMod(t, svc, game, "a", "Mod A", "1.5")
		_, err := svc.SetModManagedElsewhere(context.Background(), "src", "a", game.ID, "default", "TSM app")
		require.NoError(t, err)
		withManagedFlags(t, "", true)

		out := runJSONCommand(t, func() error {
			return doModSetManaged(context.Background(), svc, game, "a")
		})
		assertJSONCLIGolden(t, "mod_set_managed_unset_result", out)
	})
}

// #683 x #684: after --unset, the files the other program replaced are
// named and lmm's restore is offered - never run.
func TestDoModSetManaged_UnsetOffersTheRestore(t *testing.T) {
	svc, game, path := setupModRestoreTest(t)
	ctx := context.Background()
	require.NoError(t, svc.SaveGame(ctx, game))
	_, err := svc.SetModManagedElsewhere(ctx, "src", "a", game.ID, "default", "Updater")
	require.NoError(t, err)

	withManagedFlags(t, "", true)
	out := captureStdout(t, func() error { return doModSetManaged(ctx, svc, game, "a") })
	assert.Contains(t, out, "✓ Mod A: managed by lmm again")
	assert.Contains(t, out, "1 of its files was replaced outside lmm")
	assert.Contains(t, out, "`lmm mod restore a -s src` puts lmm's files back")
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "UPDATER", string(got), "the restore is offered, not run")
}
