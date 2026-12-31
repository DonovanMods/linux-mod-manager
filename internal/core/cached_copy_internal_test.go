package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A record finds its cached copy whichever way the entry spells the folders,
// the record's own spelling first, also in an entry that holds two (#704).
func TestCachedCopy(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"P/Mods/A.pak", "P/mods/B.pak", "P/Mods/both.pak", "P/mods/both.pak"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(f)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, f), []byte(f), 0o644))
	}
	apart := &domain.Game{InstallPath: "/game", ModPath: "/game/Data"}
	same := &domain.Game{InstallPath: "/game", ModPath: "/game"}
	for _, tc := range []struct {
		game *domain.Game
		path domain.DeployPath
		want string
	}{
		{apart, domain.GameRootFile("P/Mods/A.pak"), "P/Mods/A.pak"},
		{apart, domain.GameRootFile("P/mods/A.pak"), "P/Mods/A.pak"},
		{apart, domain.GameRootFile("P/Mods/B.pak"), "P/mods/B.pak"},
		{apart, domain.GameRootFile("P/mods/both.pak"), "P/mods/both.pak"},
		{apart, domain.GameRootFile("P/Mods/both.pak"), "P/Mods/both.pak"},
		{apart, domain.GameRootFile("P/mods/a.pak"), ""}, // a folder's case may differ, a file's not
		{same, domain.ModPathFile("P/mods/A.pak"), "P/Mods/A.pak"},
		{apart, domain.ModPathFile("P/mods/A.pak"), ""}, // where nothing spells by the disk
	} {
		got := cachedCopy(dir, tc.game, tc.path)
		if got != "" {
			var err error
			got, err = filepath.Rel(dir, got)
			require.NoError(t, err)
		}
		assert.Equal(t, tc.want, got, "%s", tc.path)
	}
}
