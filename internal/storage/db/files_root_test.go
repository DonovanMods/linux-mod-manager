package db_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #629: a file under the game's install_path is a row of its own, distinct
// from the mod_path row of the same relative path, and every reader hands
// it back with its root.
func TestDeployedFiles_InstallPathRowsAreTheirOwnFiles(t *testing.T) {
	d, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, d.Close()) })
	ctx := t.Context()

	root := domain.GameRootFile("d3d11.dll")
	data := domain.ModPathFile("d3d11.dll")
	require.NoError(t, d.SaveDeployedFile(ctx, "g", "default", "d3d11.dll", "src", "data-mod"))
	require.NoError(t, d.RecordDeployedFile(ctx, db.DeployedFileRecord{
		GameID: "g", Profile: "default", Path: root, SourceID: "src", ModID: "enb",
		ModPath: "/games/g/Data", Fingerprint: &db.FileFingerprint{Checksum: "c", Size: 1},
	}))

	owner, err := d.GetFileOwner(ctx, "g", "default", root)
	require.NoError(t, err)
	require.NotNil(t, owner)
	assert.Equal(t, "enb", owner.ModID)
	owner, err = d.GetFileOwner(ctx, "g", "default", data)
	require.NoError(t, err)
	require.NotNil(t, owner)
	assert.Equal(t, "data-mod", owner.ModID)

	owned, err := d.AnyProfileOwnsFile(ctx, "g", domain.GameRootFile("other.dll"))
	require.NoError(t, err)
	assert.False(t, owned)
	owned, err = d.AnyProfileOwnsFile(ctx, "g", root)
	require.NoError(t, err)
	assert.True(t, owned)

	states, err := d.DeployedFileStates(ctx, "g", root)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, "enb", states[0].ModID)
	assert.Equal(t, "c", states[0].Fingerprint.Checksum)

	paths, err := d.GetDeployedFilesForMod(ctx, "g", "default", "src", "enb")
	require.NoError(t, err)
	assert.Equal(t, []domain.DeployPath{root}, paths)

	listed, err := d.ListDeployedFiles(ctx, "g", "default")
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, data, listed[0].Path, "mod_path rows list first")
	assert.Equal(t, root, listed[1].Path)

	records, err := d.DeployedPathRecords(ctx, "g")
	require.NoError(t, err)
	assert.Len(t, records[root], 1)
	assert.Len(t, records[data], 1)

	conflicts, err := d.CheckFileConflicts(ctx, "g", "default", []domain.DeployPath{root})
	require.NoError(t, err)
	require.Len(t, conflicts, 1)
	assert.Equal(t, root, conflicts[0].Path)
	assert.Equal(t, "enb", conflicts[0].ModID)
	conflicts, err = d.CheckFileConflicts(ctx, "g", "default", []domain.DeployPath{data, root})
	require.NoError(t, err)
	assert.Len(t, conflicts, 2)

	forMod, err := d.DeployedFileRecordsForMod(ctx, "g", "default", "src", "enb")
	require.NoError(t, err)
	require.Len(t, forMod, 1)
	assert.Equal(t, root, forMod[0].Path)

	// keepPaths names a root file by its root and path.
	require.NoError(t, d.RecordDeployedFile(ctx, db.DeployedFileRecord{GameID: "g", Profile: "default", Path: domain.GameRootFile("enbseries/a.fx"), SourceID: "src", ModID: "enb"}))
	require.NoError(t, d.DeleteDeployedFilesExcept(ctx, "g", "default", "src", "enb", nil, []domain.DeployPath{root}))
	paths, err = d.GetDeployedFilesForMod(ctx, "g", "default", "src", "enb")
	require.NoError(t, err)
	assert.Equal(t, []domain.DeployPath{root}, paths)

	require.NoError(t, d.DeleteDeployedFile(ctx, "g", "default", root))
	owner, err = d.GetFileOwner(ctx, "g", "default", data)
	require.NoError(t, err)
	require.NotNil(t, owner, "deleting the root row leaves the mod_path one")
	owner, err = d.GetFileOwner(ctx, "g", "default", root)
	require.NoError(t, err)
	assert.Nil(t, owner)
}

// DeleteDeployedFilesExcept keeps thousands of paths across both roots
// (#629 review): a clause per path is what SQLite refuses past an expression
// depth of 1000.
func TestDeleteDeployedFilesExcept_ManyKeptPathsAcrossBothRoots(t *testing.T) {
	d, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, d.Close()) })
	ctx := t.Context()

	var keep []domain.DeployPath
	for i := range 6000 {
		p := domain.ModPathFile(fmt.Sprintf("textures/%04d.dds", i))
		if i%2 == 1 {
			p = domain.GameRootFile(fmt.Sprintf("enbseries/%04d.fx", i))
		}
		require.NoError(t, d.RecordDeployedFile(ctx, db.DeployedFileRecord{GameID: "g", Profile: "p", Path: p, SourceID: "s", ModID: "m"}))
		if i < 5000 {
			keep = append(keep, p)
		}
	}
	require.NoError(t, d.DeleteDeployedFilesExcept(ctx, "g", "p", "s", "m", nil, keep))
	left, err := d.GetDeployedFilesForMod(ctx, "g", "p", "s", "m")
	require.NoError(t, err)
	assert.Len(t, left, 5000, "the 5000 kept paths stay, the other 1000 go")
	assert.ElementsMatch(t, keep, left)
}

// sqliteVariables is the most variables SQLite takes in one statement: a mod
// with more files than that could be neither installed nor, with files whose
// records must stay, removed (#703).
const sqliteVariables = 32766

// manyFiles is n deployed paths across both roots, all recorded for mod m.
func manyFiles(t *testing.T, d *db.DB, n int) []domain.DeployPath {
	t.Helper()
	ctx := t.Context()
	paths := make([]domain.DeployPath, n)
	for i := range paths {
		rel := fmt.Sprintf("textures/%06d.dds", i)
		paths[i] = domain.ModPathFile(rel)
		if i%4 == 1 {
			paths[i] = domain.GameRootFile(rel)
		}
	}
	tx, err := d.BeginTx(ctx, nil)
	require.NoError(t, err)
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO deployed_files (game_id, profile_name, root, relative_path, source_id, mod_id) VALUES ('g', 'p', ?, ?, 's', 'm')`)
	require.NoError(t, err)
	for _, p := range paths {
		_, err := stmt.ExecContext(ctx, p.Root.String(), p.Rel)
		require.NoError(t, err)
	}
	require.NoError(t, stmt.Close())
	require.NoError(t, tx.Commit())
	return paths
}

func TestCheckFileConflicts_MorePathsThanSQLiteTakesVariables(t *testing.T) {
	d, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, d.Close()) })

	owned := manyFiles(t, d, sqliteVariables+1000)
	asked := append([]domain.DeployPath{domain.ModPathFile("not/owned")}, owned...)
	slices.Reverse(asked)
	asked = append(asked, asked[0]) // named twice, far apart: one conflict

	conflicts, err := d.CheckFileConflicts(t.Context(), "g", "p", asked)
	require.NoError(t, err)
	got := make([]domain.DeployPath, len(conflicts))
	for i, c := range conflicts {
		got[i] = c.Path
		require.Equal(t, "m", c.ModID)
	}
	slices.SortFunc(owned, domain.CompareDeployPaths)
	assert.True(t, slices.Equal(owned, got), "every owned path once, in path order: got %d of %d", len(got), len(owned))
}

func TestDeleteDeployedFilesExcept_MoreKeptPathsThanSQLiteTakesVariables(t *testing.T) {
	d, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, d.Close()) })
	ctx := t.Context()

	keep := manyFiles(t, d, sqliteVariables+1000)
	gone, other, elsewhere := domain.ModPathFile("gone"), domain.ModPathFile("other"), domain.ModPathFile("elsewhere")
	for _, r := range []db.DeployedFileRecord{
		{Path: gone, ModID: "m"},
		{Path: other, ModID: "another"},
		{Path: elsewhere, ModID: "m", ModPath: "/old"},
	} {
		r.GameID, r.Profile, r.SourceID = "g", "p", "s"
		require.NoError(t, d.RecordDeployedFile(ctx, r))
	}

	require.NoError(t, d.DeleteDeployedFilesExcept(ctx, "g", "p", "s", "m", []string{"/old"}, keep))
	left, err := d.GetDeployedFilesForMod(ctx, "g", "p", "s", "m")
	require.NoError(t, err)
	want := append([]domain.DeployPath{elsewhere}, keep...)
	slices.SortFunc(want, domain.CompareDeployPaths)
	assert.True(t, slices.Equal(want, left), "the kept paths and the one under a kept mod_path stay: %d of %d", len(left), len(want))
	owner, err := d.GetFileOwner(ctx, "g", "p", other)
	require.NoError(t, err)
	assert.NotNil(t, owner, "another mod's row stays")
}
