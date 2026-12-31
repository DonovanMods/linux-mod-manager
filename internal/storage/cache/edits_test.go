package cache

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeMembers writes files under dir, making it.
func writeMembers(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o644))
	}
}

// editNames is the members Edits names in dir.
func editNames(t *testing.T, dir string) []string {
	t.Helper()
	edits, err := Edits(dir)
	require.NoError(t, err)
	var out []string
	for _, e := range edits {
		out = append(out, filepath.ToSlash(e.Member))
	}
	return out
}

func recorded(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeMembers(t, dir, files)
	require.NoError(t, RecordSums(dir, dir, nil))
	return dir
}

func TestEdits_ComparesContentNotTimes(t *testing.T) {
	dir := recorded(t, map[string]string{"a.ini": "a", "d/b c.ini": "b"})
	assert.Empty(t, editNames(t, dir))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "a.ini"), time.Time{}, time.Now().Add(time.Hour)))
	assert.Empty(t, editNames(t, dir), "touched, not edited")
	writeMembers(t, dir, map[string]string{"d/b c.ini": "mine"})
	assert.Equal(t, []string{"d/b c.ini"}, editNames(t, dir))
	writeMembers(t, dir, map[string]string{"d/b c.ini": "b"})
	assert.Empty(t, editNames(t, dir), "put back by hand")
}

func TestEdits_AMissingEntryOrAFileInItsPlaceHasNone(t *testing.T) {
	dir := t.TempDir()
	assert.Empty(t, editNames(t, filepath.Join(dir, "none")))
	writeMembers(t, dir, map[string]string{"file": "x"})
	assert.Empty(t, editNames(t, filepath.Join(dir, "file")))
}

func TestEdits_SaysWhatWasCommitted(t *testing.T) {
	dir := recorded(t, map[string]string{"a.ini": "a"})
	writeMembers(t, dir, map[string]string{"a.ini": "mine"})
	edits, err := Edits(dir)
	require.NoError(t, err)
	require.Len(t, edits, 1)
	assert.Equal(t, "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb", edits[0].Was, "sha256 of a")
}

func TestEntryOf_IsTheNearestEntryAbove(t *testing.T) {
	dir := recorded(t, map[string]string{"in/a.ini": "a"})
	got, member, ok := EntryOf(filepath.Join(dir, "in", "a.ini"))
	require.True(t, ok)
	assert.Equal(t, dir, got)
	assert.Equal(t, filepath.Join("in", "a.ini"), member)
	// An entry from before the key and commit markers has only its files'.
	old := t.TempDir()
	writeMembers(t, old, map[string]string{"in/a.ini": "a", ReservedPrefix + "file-1": "x"})
	got, _, ok = EntryOf(filepath.Join(old, "in", "a.ini"))
	require.True(t, ok)
	assert.Equal(t, old, got)
	_, _, ok = EntryOf(filepath.Join(t.TempDir(), "a.ini"))
	assert.False(t, ok)
}

// An archive can carry a modification time from the future, and extracting
// it keeps that: not an edit.
func TestEdits_AFutureModificationTimeIsNotAnEdit(t *testing.T) {
	dir := t.TempDir()
	writeMembers(t, dir, map[string]string{"a.ini": "a", "b.ini": "b", ReservedPrefix + "committed": "x"})
	future := time.Now().Add(6 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "a.ini"), future, future))
	assert.Empty(t, editNames(t, dir))
	// Nor once a hard link made or removed later has touched the inode.
	then := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(dir, ReservedPrefix+"committed"), then, then))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "b.ini"), then, then))
	assert.Empty(t, editNames(t, dir))
}

// A later file of the same mod is committed over a copy of the entry: an
// edited member it does not ship is still an edit, one it ships is not.
func TestRecordSums_ACarriedEditStaysAnEdit(t *testing.T) {
	entry := recorded(t, map[string]string{"a.ini": "a", "b.ini": "b"})
	writeMembers(t, entry, map[string]string{"a.ini": "my a", "b.ini": "my b"})
	stage := t.TempDir()
	writeMembers(t, stage, map[string]string{"a.ini": "my a", "b.ini": "b2", "c.ini": "c"})
	require.NoError(t, RecordSums(stage, entry, func(m string) bool { return m != "a.ini" }))
	assert.Equal(t, []string{"a.ini"}, editNames(t, stage))
}

func TestEdits_AnEntryWithNoRecordGoesByTimes(t *testing.T) {
	then := time.Now().Add(-time.Hour)
	legacy := func(t *testing.T, late ...string) string {
		dir := t.TempDir()
		writeMembers(t, dir, map[string]string{"a.ini": "a", "b.ini": "b", "c.ini": "c", ReservedPrefix + "committed": "x"})
		for _, n := range []string{"a.ini", "b.ini", "c.ini", ReservedPrefix + "committed"} {
			require.NoError(t, os.Chtimes(filepath.Join(dir, n), then, then))
		}
		for _, n := range late {
			require.NoError(t, os.Chtimes(filepath.Join(dir, n), then, then.Add(time.Minute)))
		}
		return dir
	}
	assert.Empty(t, editNames(t, legacy(t)))
	assert.Equal(t, []string{"a.ini"}, editNames(t, legacy(t, "a.ini")))
	assert.Empty(t, editNames(t, legacy(t, "a.ini", "b.ini")), "most of the entry: a copy that lost its times, not an edit")

	// Rebuilt with its members moved, the edit is still known.
	src, dst := legacy(t, "a.ini"), t.TempDir()
	writeMembers(t, dst, map[string]string{"in/a.ini": "a", "in/b.ini": "b", ReservedPrefix + "committed": "x"})
	require.NoError(t, MoveSums(src, dst, func(m string) (string, bool) { return filepath.Join("in", m), m != "c.ini" }))
	assert.Equal(t, []string{"in/a.ini"}, editNames(t, dst))
}
