package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A cached file's entry is the nearest one above it, also when versions "1"
// and "1/2" put one entry inside another, whichever is asked about first.
func TestEditFinder_FindsTheNearestEntry(t *testing.T) {
	root := t.TempDir()
	outer, inner := filepath.Join(root, "1"), filepath.Join(root, "1", "2")
	for _, dir := range []string{filepath.Join(outer, "a", "b"), filepath.Join(inner, "a")} {
		require.NoError(t, os.MkdirAll(dir, 0o755))
	}
	for _, entry := range []string{outer, inner} {
		require.NoError(t, os.WriteFile(filepath.Join(entry, cache.CommittedName), nil, 0o644))
	}
	want := map[string]entryAt{
		outer:                          {dir: outer, sub: ".", ok: true},
		filepath.Join(outer, "a", "b"): {dir: outer, sub: filepath.Join("a", "b"), ok: true},
		filepath.Join(inner, "a"):      {dir: inner, sub: "a", ok: true},
		root:                           {},
	}
	for first := range want {
		f := newEditFinder()
		f.entryAbove(first)
		for dir, at := range want {
			assert.Equal(t, at, f.entryAbove(dir), "%s after %s", dir, first)
		}
	}
}
