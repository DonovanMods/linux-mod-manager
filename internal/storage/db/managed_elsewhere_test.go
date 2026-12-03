package db_test

// #684: "managed by another program". Setting the state makes the row
// external and moves its deployed-file records out of deployed_files;
// clearing it puts them back, except where another mod has recorded the
// path since.

import (
	"context"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModManagedElsewhere_SetMovesRecordsAndClearRestoresThem(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	installTestMod(t, database)
	ctx := context.Background()
	const game, profile, src, id = "skyrim-se", "default", "nexusmods", "12345"

	require.NoError(t, database.RecordDeployedFile(ctx, db.DeployedFileRecord{
		GameID: game, Profile: profile, Path: domain.ModPathFile("TSM/a.lua"), SourceID: src, ModID: id,
		ModPath: "/games/wow/AddOns", Fingerprint: &db.FileFingerprint{Checksum: "abc", Size: 1, MTime: 2, CTime: 3},
	}))
	require.NoError(t, database.SaveDeployedFile(ctx, game, profile, "TSM/b.lua", src, id))

	moved, err := database.SetModManagedElsewhere(ctx, src, id, game, profile, "TSM app")
	require.NoError(t, err)
	assert.Equal(t, 2, moved)

	row, err := database.GetInstalledMod(ctx, src, id, game, profile)
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
	assert.True(t, row.External, "a managed-elsewhere row is external")
	assert.Equal(t, "TSM app", row.ManagedBy)
	assert.True(t, row.Enabled)
	assert.True(t, row.Deployed)

	ledger, err := database.GetDeployedFilesForMod(ctx, game, profile, src, id)
	require.NoError(t, err)
	assert.Empty(t, ledger, "the ledger no longer names the mod's files")
	held, err := database.ManagedElsewherePaths(ctx, game, profile, src, id)
	require.NoError(t, err)
	assert.Equal(t, []domain.DeployPath{domain.ModPathFile("TSM/a.lua"), domain.ModPathFile("TSM/b.lua")}, held)
	owner, err := database.ManagedElsewhereFileOwner(ctx, game, profile, domain.ModPathFile("TSM/a.lua"))
	require.NoError(t, err)
	require.NotNil(t, owner)
	assert.Equal(t, db.FileOwner{SourceID: src, ModID: id}, *owner)

	// A re-save of the row by any flow keeps the state.
	row.External = false
	require.NoError(t, database.SaveInstalledMod(ctx, row))
	row, err = database.GetInstalledMod(ctx, src, id, game, profile)
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
	assert.True(t, row.External)

	// Another mod records b.lua while the state lasts: it keeps it.
	require.NoError(t, database.SaveDeployedFile(ctx, game, profile, "TSM/b.lua", src, "other"))

	restored, err := database.ClearModManagedElsewhere(ctx, src, id, game, profile)
	require.NoError(t, err)
	assert.Equal(t, 1, restored)
	row, err = database.GetInstalledMod(ctx, src, id, game, profile)
	require.NoError(t, err)
	assert.False(t, row.ManagedElsewhere)
	assert.False(t, row.External)
	assert.Empty(t, row.ManagedBy)
	assert.True(t, row.Deployed, "a record came back")

	recs, err := database.DeployedFileRecordsForMod(ctx, game, profile, src, id)
	require.NoError(t, err)
	require.Len(t, recs, 1)
	assert.Equal(t, domain.ModPathFile("TSM/a.lua"), recs[0].Path)
	assert.Equal(t, "/games/wow/AddOns", recs[0].ModPath, "the record comes back as it was")
	assert.Equal(t, &db.FileFingerprint{Checksum: "abc", Size: 1, MTime: 2, CTime: 3}, recs[0].Fingerprint)
	owner, err = database.GetFileOwner(ctx, game, profile, domain.ModPathFile("TSM/b.lua"))
	require.NoError(t, err)
	assert.Equal(t, "other", owner.ModID)
	held, err = database.ManagedElsewherePaths(ctx, game, profile, src, id)
	require.NoError(t, err)
	assert.Empty(t, held)

	// Clearing a row that is not managed elsewhere changes nothing.
	restored, err = database.ClearModManagedElsewhere(ctx, src, id, game, profile)
	require.NoError(t, err)
	assert.Zero(t, restored)
}

func TestModManagedElsewhere_ClearWithNoRecordsIsNotDeployed(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	installTestMod(t, database)
	ctx := context.Background()

	_, err = database.SetModManagedElsewhere(ctx, "nexusmods", "12345", "skyrim-se", "default", "")
	require.NoError(t, err)
	_, err = database.ClearModManagedElsewhere(ctx, "nexusmods", "12345", "skyrim-se", "default")
	require.NoError(t, err)
	row, err := database.GetInstalledMod(ctx, "nexusmods", "12345", "skyrim-se", "default")
	require.NoError(t, err)
	assert.False(t, row.Deployed, "nothing says lmm put anything in place")
}

func TestModManagedElsewhere_UninstallDropsTheSetAsideRecords(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	installTestMod(t, database)
	ctx := context.Background()

	require.NoError(t, database.SaveDeployedFile(ctx, "skyrim-se", "default", "a.esp", "nexusmods", "12345"))
	_, err = database.SetModManagedElsewhere(ctx, "nexusmods", "12345", "skyrim-se", "default", "x")
	require.NoError(t, err)
	require.NoError(t, database.DeleteInstalledMod(ctx, "nexusmods", "12345", "skyrim-se", "default"))
	held, err := database.ManagedElsewherePaths(ctx, "skyrim-se", "default", "nexusmods", "12345")
	require.NoError(t, err)
	assert.Empty(t, held)
}

func TestModManagedElsewhere_MissingRow(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	ctx := context.Background()
	_, err = database.SetModManagedElsewhere(ctx, "s", "m", "g", "p", "")
	assert.ErrorIs(t, err, domain.ErrModNotFound)
	_, err = database.ClearModManagedElsewhere(ctx, "s", "m", "g", "p")
	assert.ErrorIs(t, err, domain.ErrModNotFound)
}
