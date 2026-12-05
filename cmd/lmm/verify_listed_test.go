package main

import (
	"context"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDoVerify_ListedNotInstalled (#687): an entry the profile lists with
// no install under it, and nothing it waits for, is a row naming both
// directions - and --fix leaves the entry where it is.
func TestDoVerify_ListedNotInstalled(t *testing.T) {
	cmd, svc, game := setupVerifySummaryGame(t, "")
	pm := svc.NewProfileManager()
	require.NoError(t, pm.AddMod(context.Background(), game.ID, "default", domain.ModReference{SourceID: "curseforge", ModID: "26886"}))
	require.NoError(t, pm.AddMod(context.Background(), game.ID, "default", domain.ModReference{SourceID: "curseforge", ModID: "500", PendingInstall: true}))

	text, result := verifyTally(t, cmd, svc, game)
	assert.Contains(t, text, "? curseforge:26886 - listed in the profile but not installed")
	assert.Contains(t, text, "  run `lmm install --id 26886 --source curseforge --profile default --game valheim` to install it, or `lmm profile remove-entry curseforge:26886 --profile default --game valheim` to remove only this entry from the profile")
	assert.NotContains(t, text, "curseforge:500", "an entry a profile import saved without installing waits for an apply")

	var rows []core.VerifyFinding
	for _, f := range result.Findings {
		if f.Status == core.VerifyStatusListedNotInstalled {
			rows = append(rows, f)
		}
	}
	require.Len(t, rows, 1)
	assert.Equal(t, "curseforge", rows[0].SourceID)
	assert.Equal(t, "26886", rows[0].ModID)
	assert.False(t, rows[0].Fixable)

	verifyFix = true
	t.Cleanup(func() { verifyFix = false })
	_ = captureStdout(t, func() error { return doVerify(cmd.Context(), svc, game, nil) })
	p, err := pm.Get(context.Background(), game.ID, "default")
	require.NoError(t, err)
	assert.Len(t, p.Mods, 2, "--fix never removes an entry")
}
