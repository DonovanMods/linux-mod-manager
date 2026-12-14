package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #689: across filesystems a set-aside copies, checks the copy, and only
// then removes the original.
func TestCopyVerified_KeepsContentModeAndTime(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.ini")
	require.NoError(t, os.WriteFile(src, []byte("content"), 0o640))
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	require.NoError(t, os.Chtimes(src, when, when))
	dst := filepath.Join(dir, "dst.ini")

	require.NoError(t, copyVerified(src, dst))
	got, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "content", string(got))
	info, err := os.Stat(dst)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), info.Mode().Perm())
	assert.True(t, info.ModTime().Equal(when))
	assert.FileExists(t, src, "the copy alone never removes the original")

	assert.Error(t, copyVerified(src, dst), "never over an existing file")
}

func TestMoveFile_NeverReplacesAnything(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a")
	dst := filepath.Join(dir, "deep", "b")
	require.NoError(t, os.WriteFile(src, []byte("a"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Dir(dst), 0o755))
	require.NoError(t, os.WriteFile(dst, []byte("b"), 0o644))

	_, err := moveFile(src, dst)
	require.Error(t, err)
	got, _ := os.ReadFile(dst)
	assert.Equal(t, "b", string(got))
	assert.FileExists(t, src)

	renamed, err := moveFile(src, filepath.Join(dir, "new", "a"))
	require.NoError(t, err)
	assert.True(t, renamed)
	assert.NoFileExists(t, src)
}

// A flow that fails after setting files aside puts them back and removes
// the set-aside; a file it cannot put back stays, named by the manifest.
func TestSetAsideUndo(t *testing.T) {
	game := t.TempDir()
	store := t.TempDir()
	put := func(rel, content string) string {
		p := filepath.Join(game, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	a, b := put("M/a.ini", "A"), put("M/b.ini", "B")
	sa := &setAside{dir: store, manifest: SetAsideManifest{Format: setAsideFormat, Files: []SetAsideFile{
		{Path: "M/a.ini", Original: a, Stored: "mod_path/M/a.ini"},
		{Path: "M/b.ini", Original: b, Stored: "mod_path/M/b.ini"},
	}}}
	for _, f := range sa.manifest.Files {
		_, err := moveFile(f.Original, filepath.Join(store, filepath.FromSlash(f.Stored)))
		require.NoError(t, err)
	}
	put("M/b.ini", "something new") // in the way of b

	err := sa.undo()
	require.Error(t, err)
	got, _ := os.ReadFile(a)
	assert.Equal(t, "A", string(got))
	got, _ = os.ReadFile(b)
	assert.Equal(t, "something new", string(got), "never overwritten")
	m, err := readSetAsideManifest(store)
	require.NoError(t, err)
	require.Len(t, m.Files, 1)
	assert.Equal(t, "M/b.ini", m.Files[0].Path)

	require.NoError(t, os.Remove(b))
	require.NoError(t, sa.undo())
	assert.NoDirExists(t, store)
	got, _ = os.ReadFile(b)
	assert.Equal(t, "B", string(got))
}

func TestSafeSegment(t *testing.T) {
	assert.Equal(t, "a_b", safeSegment("a/b"))
	assert.Equal(t, "_", safeSegment(".."))
	assert.Equal(t, "_", safeSegment(""))
	assert.Equal(t, "nexusmods", safeSegment("nexusmods"))
}
