package core_test

// #696: a NexusMods search hit linked to nexusmods.com//mods/<id>, and a mod
// installed from one stored that link. RepairSourceURLs rewrites those rows
// to the game's NexusMods domain, once per open.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const brokenNexusURL = "https://www.nexusmods.com//mods/"

type urlRepairFixture struct {
	svc      *core.Service
	lockPath string
}

func newURLRepairFixture(t *testing.T) *urlRepairFixture {
	t.Helper()
	f := &urlRepairFixture{lockPath: filepath.Join(t.TempDir(), ".oplock")}
	svc, err := core.NewService(core.ServiceConfig{
		ConfigDir: t.TempDir(), DataDir: t.TempDir(), CacheDir: t.TempDir(), OpLockPath: f.lockPath,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	f.svc = svc
	ctx := context.Background()
	// The lmm game ID and the NexusMods domain differ, as they do for
	// skyrim-se, so the repair must read the mapping rather than the ID.
	require.NoError(t, svc.SaveGame(ctx, &domain.Game{ID: "skyrim-se", Name: "Skyrim", ModPath: t.TempDir(),
		SourceIDs: map[string]string{"nexusmods": "skyrimspecialedition"}}))
	require.NoError(t, svc.SaveGame(ctx, &domain.Game{ID: "nonexus", Name: "No Nexus", ModPath: t.TempDir(),
		SourceIDs: map[string]string{"curseforge": "1"}}))
	return f
}

func (f *urlRepairFixture) row(t *testing.T, gameID, sourceID, modID, url string) {
	t.Helper()
	require.NoError(t, f.svc.SaveInstalledMod(context.Background(), &domain.InstalledMod{
		Mod:         domain.Mod{ID: modID, SourceID: sourceID, Name: "Mod " + modID, Version: "1.0", GameID: gameID, SourceURL: url},
		ProfileName: "default", UpdatePolicy: domain.UpdateNotify, Enabled: true, Deployed: true,
	}))
}

func (f *urlRepairFixture) url(t *testing.T, gameID, sourceID, modID string) string {
	t.Helper()
	im, err := f.svc.GetInstalledMod(context.Background(), sourceID, modID, gameID, "default")
	require.NoError(t, err)
	return im.SourceURL
}

func TestRepairSourceURLs_RewritesBrokenNexusLinksToTheGamesDomain(t *testing.T) {
	f := newURLRepairFixture(t)
	f.row(t, "skyrim-se", "nexusmods", "91", brokenNexusURL+"91")
	f.row(t, "skyrim-se", "nexusmods", "92", "https://www.nexusmods.com/skyrim/mods/92")
	f.row(t, "skyrim-se", "nexusmods", "93", "")
	f.row(t, "skyrim-se", "local", "94", brokenNexusURL+"94")
	f.row(t, "nonexus", "nexusmods", "95", brokenNexusURL+"95")

	n, err := f.svc.RepairSourceURLs(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	assert.Equal(t, "https://www.nexusmods.com/skyrimspecialedition/mods/91", f.url(t, "skyrim-se", "nexusmods", "91"))
	assert.Equal(t, "https://www.nexusmods.com/skyrim/mods/92", f.url(t, "skyrim-se", "nexusmods", "92"), "a good link is kept")
	assert.Empty(t, f.url(t, "skyrim-se", "nexusmods", "93"), "no link is not a broken link")
	assert.Equal(t, brokenNexusURL+"94", f.url(t, "skyrim-se", "local", "94"), "another source's row is not touched")
	assert.Equal(t, brokenNexusURL+"95", f.url(t, "nonexus", "nexusmods", "95"), "a game with no NexusMods domain has nothing to repair it with")

	n, err = f.svc.RepairSourceURLs(context.Background())
	require.NoError(t, err)
	assert.Zero(t, n, "a second run finds nothing")
}

// An open never waits for another lmm's mutation: the repair is left to the
// next open, and nothing fails.
func TestRepairSourceURLs_LeavesTheRepairWhenTheLockIsHeld(t *testing.T) {
	f := newURLRepairFixture(t)
	f.row(t, "skyrim-se", "nexusmods", "91", brokenNexusURL+"91")

	release := holdOpLock(t, f.lockPath)
	n, err := f.svc.RepairSourceURLs(context.Background())
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Equal(t, brokenNexusURL+"91", f.url(t, "skyrim-se", "nexusmods", "91"))

	release()
	n, err = f.svc.RepairSourceURLs(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}
