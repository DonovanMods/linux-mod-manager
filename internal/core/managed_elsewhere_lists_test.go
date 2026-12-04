package core_test

// #684 review B1/B2: a mod handed to another program keeps its entry in
// the game's list files. Its plugin, archive or pak is the other
// program's from then on, so lmm's next sync, and a purge, must treat the
// entry as one lmm did not add - kept where it is - and never as an entry
// of lmm's whose file it no longer deploys. One test per list format:
// Plugins.txt (Bethesda), modlist.txt (Cyberpunk 2077) and modsettings.lsx
// (Baldur's Gate 3), each running set -> deploy of another mod -> purge.

import (
	"context"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/larian/lariantest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// handToUpdater marks src/modID in the default profile as managed by
// another program.
func handToUpdater(t *testing.T, svc *core.Service, gameID, modID string) {
	t.Helper()
	_, err := svc.SetModManagedElsewhere(context.Background(), "src", modID, gameID, "default", "Updater")
	require.NoError(t, err)
}

func TestManagedElsewhere_PluginsTxtKeepsItsEntry(t *testing.T) {
	f := newPluginFixture(t)
	f.mod(t, "a", map[string][]byte{"A.esp": pluginBytes(0)})
	f.deploy(t)
	require.Equal(t, "*A.esp\n", f.list(t))

	handToUpdater(t, f.svc, f.game.ID, "a")
	assert.Equal(t, "*A.esp\n", f.list(t), "setting the state leaves the entry")
	f.mod(t, "b", map[string][]byte{"B.esp": pluginBytes(0)})
	f.deploy(t)
	assert.Equal(t, "*A.esp\n*B.esp\n", f.list(t), "the other program's plugin keeps its place")

	plan, err := f.svc.PlanPurge(context.Background(), f.game, "default", core.PurgeOptions{})
	require.NoError(t, err)
	_, err = f.svc.ApplyPurge(context.Background(), f.game, plan, core.PurgeOptions{}, nil)
	require.NoError(t, err)
	assert.Equal(t, "*A.esp\n", f.list(t), "a purge takes out lmm's plugin only")
}

func TestManagedElsewhere_ModlistTxtKeepsItsEntry(t *testing.T) {
	f := newArchiveFixture(t)
	f.mod(t, "a", "a.archive")
	f.setOrder(t, "a.archive")
	f.deploy(t)
	require.Equal(t, "a.archive", f.modlist(t))

	handToUpdater(t, f.svc, f.game.ID, "a")
	assert.Equal(t, "a.archive", f.modlist(t), "setting the state leaves the entry")
	f.mod(t, "b", "b.archive")
	f.setOrder(t, "b.archive")
	f.deploy(t)
	assert.Contains(t, f.modlist(t), "a.archive", "the other program's archive stays listed")
	assert.Contains(t, f.modlist(t), "b.archive")

	f.purge(t)
	assert.Equal(t, "a.archive", f.modlist(t), "a purge takes out lmm's archive only")
}

func TestManagedElsewhere_ModSettingsKeepsItsEntry(t *testing.T) {
	f := newBG3Fixture(t, domain.LinkCopy)
	f.writeList(t, lariantest.GustavX)
	f.mod(t, "a", map[string][]byte{"ModA.pak": lariantest.ModPak("ModA", "Mod A", uuidA)})
	f.deploy(t)
	require.Equal(t, []string{"GustavX", "Mod A"}, f.entries(t))

	handToUpdater(t, f.svc, f.game.ID, "a")
	assert.Equal(t, []string{"GustavX", "Mod A"}, f.entries(t), "setting the state leaves the entry")
	f.mod(t, "b", map[string][]byte{"ModB.pak": lariantest.ModPak("ModB", "Mod B", uuidB)})
	f.deploy(t)
	assert.Equal(t, []string{"GustavX", "Mod A", "Mod B"}, f.entries(t), "the other program's module stays listed")

	f.purge(t)
	assert.Equal(t, []string{"GustavX", "Mod A"}, f.entries(t), "a purge takes out lmm's module only")
}

// A purge straight after setting the state reads the owned sets lmm's
// last write recorded, before any other deploy rewrote them (#684 review
// B2): the mod's entry must already be out of them.
func TestManagedElsewhere_PurgeRightAfterSetKeepsItsEntry(t *testing.T) {
	t.Run("Plugins.txt", func(t *testing.T) {
		f := newPluginFixture(t)
		f.mod(t, "a", map[string][]byte{"A.esp": pluginBytes(0)})
		f.mod(t, "b", map[string][]byte{"B.esp": pluginBytes(0)})
		f.deploy(t)
		require.Equal(t, "*A.esp\n*B.esp\n", f.list(t))
		handToUpdater(t, f.svc, f.game.ID, "a")
		plan, err := f.svc.PlanPurge(context.Background(), f.game, "default", core.PurgeOptions{})
		require.NoError(t, err)
		_, err = f.svc.ApplyPurge(context.Background(), f.game, plan, core.PurgeOptions{}, nil)
		require.NoError(t, err)
		assert.Equal(t, "*A.esp\n", f.list(t))
	})
	t.Run("modlist.txt", func(t *testing.T) {
		f := newArchiveFixture(t)
		f.mod(t, "a", "a.archive")
		f.mod(t, "b", "b.archive")
		f.setOrder(t, "b.archive", "a.archive")
		f.deploy(t)
		require.Equal(t, "b.archive\r\na.archive", f.modlist(t))
		handToUpdater(t, f.svc, f.game.ID, "a")
		f.purge(t)
		assert.Equal(t, "a.archive", f.modlist(t))
	})
	t.Run("modsettings.lsx", func(t *testing.T) {
		f := newBG3Fixture(t, domain.LinkCopy)
		f.writeList(t, lariantest.GustavX)
		f.mod(t, "a", map[string][]byte{"ModA.pak": lariantest.ModPak("ModA", "Mod A", uuidA)})
		f.mod(t, "b", map[string][]byte{"ModB.pak": lariantest.ModPak("ModB", "Mod B", uuidB)})
		f.deploy(t)
		require.Equal(t, []string{"GustavX", "Mod A", "Mod B"}, f.entries(t))
		handToUpdater(t, f.svc, f.game.ID, "a")
		f.purge(t)
		assert.Equal(t, []string{"GustavX", "Mod A"}, f.entries(t))
	})
}
