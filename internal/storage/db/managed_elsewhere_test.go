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

	moved, profiles, err := database.SetModManagedElsewhere(ctx, src, id, game, "TSM app")
	require.NoError(t, err)
	assert.Equal(t, 2, moved)
	assert.Equal(t, []string{profile}, profiles)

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

	restored, err := database.ClearModManagedElsewhere(ctx, src, id, game)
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
	restored, err = database.ClearModManagedElsewhere(ctx, src, id, game)
	require.NoError(t, err)
	assert.Zero(t, restored)
}

func TestModManagedElsewhere_ClearWithNoRecordsIsNotDeployed(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	installTestMod(t, database)
	ctx := context.Background()

	_, _, err = database.SetModManagedElsewhere(ctx, "nexusmods", "12345", "skyrim-se", "")
	require.NoError(t, err)
	_, err = database.ClearModManagedElsewhere(ctx, "nexusmods", "12345", "skyrim-se")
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
	_, _, err = database.SetModManagedElsewhere(ctx, "nexusmods", "12345", "skyrim-se", "x")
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
	_, _, err = database.SetModManagedElsewhere(ctx, "s", "m", "g", "")
	assert.ErrorIs(t, err, domain.ErrModNotFound)
	_, err = database.ClearModManagedElsewhere(ctx, "s", "m", "g")
	assert.ErrorIs(t, err, domain.ErrModNotFound)
}

// The state is per game (#684 review): the deployed files are shared by
// every profile, so setting and clearing it acts on each profile's row.
func TestModManagedElsewhere_ActsOnEveryProfileOfTheGame(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	installTestMod(t, database)
	ctx := context.Background()
	const game, src, id = "skyrim-se", "nexusmods", "12345"
	other := &domain.InstalledMod{
		Mod:         domain.Mod{ID: id, SourceID: src, Name: "Test Mod", Version: "1.0.0", GameID: game},
		ProfileName: "survival", UpdatePolicy: domain.UpdateNotify,
	}
	require.NoError(t, database.SaveInstalledMod(ctx, other))
	elsewhere := &domain.InstalledMod{
		Mod:         domain.Mod{ID: id, SourceID: src, Name: "Test Mod", Version: "1.0.0", GameID: "fallout4"},
		ProfileName: "default", UpdatePolicy: domain.UpdateNotify,
	}
	require.NoError(t, database.SaveInstalledMod(ctx, elsewhere))
	require.NoError(t, database.SaveDeployedFile(ctx, game, "default", "a.esp", src, id))

	_, profiles, err := database.SetModManagedElsewhere(ctx, src, id, game, "Wabbajack")
	require.NoError(t, err)
	assert.Equal(t, []string{"default", "survival"}, profiles)
	for _, p := range profiles {
		row, err := database.GetInstalledMod(ctx, src, id, game, p)
		require.NoError(t, err)
		assert.True(t, row.ManagedElsewhere, p)
		assert.Equal(t, "Wabbajack", row.ManagedBy, p)
	}
	row, err := database.GetInstalledMod(ctx, src, id, "fallout4", "default")
	require.NoError(t, err)
	assert.False(t, row.ManagedElsewhere, "another game's row is its own")

	managed, err := database.ManagedElsewhereRow(ctx, src, id, game)
	require.NoError(t, err)
	require.NotNil(t, managed)
	assert.Equal(t, "default", managed.ProfileName)
	paths, err := database.ManagedElsewherePathsInGame(ctx, game, src, id)
	require.NoError(t, err)
	assert.Equal(t, []domain.DeployPath{domain.ModPathFile("a.esp")}, paths)

	// A third profile's copy of the managed row gets the held records.
	third := *other
	third.ProfileName, third.ManagedElsewhere, third.ManagedBy = "third", true, "Wabbajack"
	require.NoError(t, database.SaveManagedElsewhereCopy(ctx, &third))
	held, err := database.ManagedElsewherePaths(ctx, game, "third", src, id)
	require.NoError(t, err)
	assert.Equal(t, []domain.DeployPath{domain.ModPathFile("a.esp")}, held)
	row, err = database.GetInstalledMod(ctx, src, id, game, "third")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
	assert.True(t, row.External)

	_, err = database.ClearModManagedElsewhere(ctx, src, id, game)
	require.NoError(t, err)
	for _, p := range append(profiles, "third") {
		row, err := database.GetInstalledMod(ctx, src, id, game, p)
		require.NoError(t, err)
		assert.False(t, row.ManagedElsewhere, p)
		// A row is deployed again only where a record of it came back:
		// survival never had one.
		assert.Equal(t, p != "survival", row.Deployed, p)
	}
	managed, err = database.ManagedElsewhereRow(ctx, src, id, game)
	require.NoError(t, err)
	assert.Nil(t, managed)
}

// Two managed mods that once deployed the same path both keep their
// record of it (#684 review): neither silently takes the other's.
func TestModManagedElsewhere_TwoModsShareAPath(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		mod := &domain.InstalledMod{
			Mod:         domain.Mod{ID: id, SourceID: "s", Name: id, Version: "1", GameID: "g"},
			ProfileName: "p", UpdatePolicy: domain.UpdateNotify, ManagedElsewhere: true, ManagedBy: "x",
		}
		_, err := database.SaveManagedElsewhereMod(ctx, mod, "/mods", []domain.DeployPath{domain.ModPathFile("shared.txt")})
		require.NoError(t, err)
	}
	for _, id := range []string{"a", "b"} {
		held, err := database.ManagedElsewherePaths(ctx, "g", "p", "s", id)
		require.NoError(t, err)
		assert.Equal(t, []domain.DeployPath{domain.ModPathFile("shared.txt")}, held, id)
		row, err := database.GetInstalledMod(ctx, "s", id, "g", "p")
		require.NoError(t, err)
		assert.True(t, row.ManagedElsewhere)
		assert.True(t, row.External)
		assert.Equal(t, "x", row.ManagedBy)
	}
	owner, err := database.ManagedElsewhereFileOwner(ctx, "g", "p", domain.ModPathFile("shared.txt"))
	require.NoError(t, err)
	require.NotNil(t, owner)
	assert.Equal(t, "a", owner.ModID)
}

// Adopting a mod as managed marks the game's other rows of it too (#684
// re-review), and the path it holds names it as the holder.
func TestSaveManagedElsewhereMod_MarksEveryProfileOfTheGame(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	installTestMod(t, database)
	ctx := context.Background()
	const game, src, id = "skyrim-se", "nexusmods", "12345"
	require.NoError(t, database.SaveDeployedFile(ctx, game, "default", "a.esp", src, id))

	mod := &domain.InstalledMod{
		Mod:         domain.Mod{ID: id, SourceID: src, Name: "Test Mod", Version: "1.0.0", GameID: game},
		ProfileName: "survival", UpdatePolicy: domain.UpdateNotify, ManagedElsewhere: true, ManagedBy: "Wabbajack",
	}
	profiles, err := database.SaveManagedElsewhereMod(ctx, mod, "/mods", []domain.DeployPath{domain.ModPathFile("a.esp")})
	require.NoError(t, err)
	assert.Equal(t, []string{"default", "survival"}, profiles)
	row, err := database.GetInstalledMod(ctx, src, id, game, "default")
	require.NoError(t, err)
	assert.True(t, row.ManagedElsewhere)
	assert.Equal(t, "Wabbajack", row.ManagedBy)
	ledger, err := database.GetDeployedFilesForMod(ctx, game, "default", src, id)
	require.NoError(t, err)
	assert.Empty(t, ledger, "default's claim is set aside")

	holder, err := database.ManagedElsewhereHolder(ctx, game, domain.ModPathFile("a.esp"))
	require.NoError(t, err)
	require.NotNil(t, holder)
	assert.Equal(t, id, holder.ID)
	holder, err = database.ManagedElsewhereHolder(ctx, game, domain.ModPathFile("b.esp"))
	require.NoError(t, err)
	assert.Nil(t, holder)
}
