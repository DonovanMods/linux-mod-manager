package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #684 review: a folder adopted as managed by another program records the
// files under it, so conflict detection matches a file another mod ships
// there - not only the folder's name, which no mod's file list holds.
func TestAdoptedFilePaths(t *testing.T) {
	modPath := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(modPath, "TSM", "Libs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(modPath, "TSM", "TSM.toc"), []byte("x"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(modPath, "TSM", "Libs", "a.lua"), []byte("x"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(modPath, "Loose.pak"), []byte("x"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(modPath, "Empty"), 0o755))

	got, err := adoptedFilePaths(modPath, "TSM")
	require.NoError(t, err)
	assert.Equal(t, []domain.DeployPath{domain.ModPathFile("TSM/Libs/a.lua"), domain.ModPathFile("TSM/TSM.toc")}, got)

	got, err = adoptedFilePaths(modPath, "Loose.pak")
	require.NoError(t, err)
	assert.Equal(t, []domain.DeployPath{domain.ModPathFile("Loose.pak")}, got)

	got, err = adoptedFilePaths(modPath, "Empty")
	require.NoError(t, err)
	assert.Equal(t, []domain.DeployPath{domain.ModPathFile("Empty")}, got, "a folder with no files is recorded by name")

	_, err = adoptedFilePaths(modPath, "Gone")
	assert.ErrorIs(t, err, os.ErrNotExist)
}
