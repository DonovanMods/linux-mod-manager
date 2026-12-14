package main

// profile_remove_entry_test.go covers `lmm profile remove-entry` (#687
// review): one entry for a mod that is not installed comes out, every other
// entry - pending ones included - stays, and the dry run changes nothing.

import (
	"context"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupRemoveEntryTest(t *testing.T) (*core.Service, *domain.Game) {
	t.Helper()
	configDir = t.TempDir()
	dataDir = t.TempDir()
	svc, err := core.NewService(core.ServiceConfig{ConfigDir: configDir, DataDir: dataDir, CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	ctx := context.Background()
	game := &domain.Game{ID: "wow", Name: "World of Warcraft", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	require.NoError(t, svc.SaveGame(ctx, game))
	pm := svc.NewProfileManager()
	_, err = pm.Create(ctx, game.ID, "default")
	require.NoError(t, err)
	for _, ref := range []domain.ModReference{
		{SourceID: "curseforge", ModID: "26886"},
		{SourceID: "curseforge", ModID: "77", PendingInstall: true},
		{SourceID: "curseforge", ModID: "1815567"},
	} {
		require.NoError(t, pm.AddMod(ctx, game.ID, "default", ref))
	}
	oldDry, oldYes, oldProfile, oldJSON := profileRemoveEntryDryRun, profileRemoveEntryYes, profileRemoveEntryProfile, jsonOutput
	profileRemoveEntryDryRun, profileRemoveEntryYes, profileRemoveEntryProfile, jsonOutput = false, true, "", false
	t.Cleanup(func() {
		profileRemoveEntryDryRun, profileRemoveEntryYes, profileRemoveEntryProfile, jsonOutput = oldDry, oldYes, oldProfile, oldJSON
	})
	return svc, game
}

func entriesOf(t *testing.T, svc *core.Service, game *domain.Game) []string {
	t.Helper()
	p, err := svc.NewProfileManager().Get(context.Background(), game.ID, "default")
	require.NoError(t, err)
	var out []string
	for _, ref := range p.Mods {
		out = append(out, domain.ModKey(ref.SourceID, ref.ModID))
	}
	return out
}

func TestProfileRemoveEntry_RemovesOnlyThatEntry(t *testing.T) {
	svc, game := setupRemoveEntryTest(t)
	out := captureStdout(t, func() error { return doProfileRemoveEntry(context.Background(), svc, game, "curseforge:26886") })
	assert.Contains(t, out, "✓ Removed curseforge:26886 from default.")
	assert.Equal(t, []string{"curseforge:77", "curseforge:1815567"}, entriesOf(t, svc, game))
}

func TestProfileRemoveEntry_DryRunChangesNothing(t *testing.T) {
	svc, game := setupRemoveEntryTest(t)
	profileRemoveEntryDryRun = true
	out := captureStdout(t, func() error { return doProfileRemoveEntry(context.Background(), svc, game, "26886") })
	assert.Contains(t, out, "Remove curseforge:26886 from default")
	assert.Contains(t, out, "dry-run: nothing changed")
	assert.Len(t, entriesOf(t, svc, game), 3)
}

func TestProfileRemoveEntry_UnderJSONWithoutYesIsRefused(t *testing.T) {
	svc, game := setupRemoveEntryTest(t)
	profileRemoveEntryYes = false
	withJSONOutput(t)
	err := doProfileRemoveEntry(context.Background(), svc, game, "curseforge:26886")
	require.ErrorIs(t, err, core.ErrConfirmationRequired)
	assert.Len(t, entriesOf(t, svc, game), 3)
}

func TestJSONGolden_ProfileRemoveEntry(t *testing.T) {
	svc, game := setupRemoveEntryTest(t)
	withJSONOutput(t)
	out := captureStdout(t, func() error { return doProfileRemoveEntry(context.Background(), svc, game, "curseforge:77") })
	assertJSONCLIGolden(t, "profile_remove_entry", out)
	assert.Equal(t, []string{"curseforge:26886", "curseforge:1815567"}, entriesOf(t, svc, game))
}
