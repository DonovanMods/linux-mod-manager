package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #683 re-review: the window between a restore's folder check and its
// write is closed for a mod path file. A folder swapped, after the check,
// for a link out of the mod path - the state an apply would meet in that
// window, staged here directly since nothing can pause the apply between
// its removal and its placement - does not carry the mod's file there:
// placeRestored places through a rootLinker held to the mod path, which a
// plain linker placement (place) is not.
func TestPlaceRestored_RefusesAModPathFolderLinkedOut(t *testing.T) {
	svc, err := NewService(ServiceConfig{ConfigDir: t.TempDir(), DataDir: t.TempDir(), CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.Close() })
	game := &domain.Game{ID: "g", Name: "G", InstallPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	game.ModPath = filepath.Join(game.InstallPath, "mods")
	elsewhere := t.TempDir()
	require.NoError(t, os.MkdirAll(game.ModPath, 0o755))
	require.NoError(t, os.Symlink(elsewhere, filepath.Join(game.ModPath, "Data")))
	src := filepath.Join(t.TempDir(), "k.esp")
	require.NoError(t, os.WriteFile(src, []byte("mod k"), 0o644))

	installer := svc.getInstaller(game)
	rel := domain.DeployPath{Rel: "Data/k.esp"}
	dst := deployTarget(game, rel)

	require.Error(t, installer.placeRestored(game, rel, src, dst))
	entries, err := os.ReadDir(elsewhere)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing is written through the link")

	// What a plain placement would have done: written straight through.
	require.NoError(t, installer.place(game, rel, src, dst))
	entries, err = os.ReadDir(elsewhere)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the window placeRestored closes")
}
