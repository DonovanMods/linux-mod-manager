package db_test

// #687: forgetting every row of a game id games.yaml does not list.

import (
	"context"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countRows counts table's rows for gameID.
func countRows(t *testing.T, database *db.DB, table, gameID string) int {
	t.Helper()
	var n int
	require.NoError(t, database.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM `+table+` WHERE game_id = ?`, gameID).Scan(&n))
	return n
}

func seedGameRows(t *testing.T, database *db.DB, gameID, modPath string) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, database.SaveInstalledMod(ctx, &domain.InstalledMod{
		Mod:         domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", Version: "1.0", GameID: gameID},
		ProfileName: "EllesmereUI+", Enabled: true, FileIDs: []string{"f1"},
	}))
	require.NoError(t, database.SaveModCheck(ctx, db.ModCheckUpdate, gameID, "EllesmereUI+", db.ModCheck{SourceID: "curseforge", ModID: "26886", Version: "1.0", CheckedAt: time.Now()}))
	require.NoError(t, database.RecordManualOnly(ctx, gameID, "curseforge", "26886"))
	require.NoError(t, database.SaveModFileList(ctx, db.ModFileList{SourceID: "curseforge", GameID: gameID, ModID: "26886", Files: "[]", FetchedAt: time.Now(), CheckedAt: time.Now()}))
	require.NoError(t, database.RecordDeployedFile(ctx, db.DeployedFileRecord{
		GameID: gameID, Profile: "EllesmereUI+", Path: domain.ModPathFile("TSM/a.lua"), SourceID: "curseforge", ModID: "26886", ModPath: modPath,
	}))
}

func TestForgetGame_DeletesEveryRowOfTheGameAndNoOther(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	ctx := context.Background()
	seedGameRows(t, database, "1", "/gone/AddOns")
	seedGameRows(t, database, "wow", "/games/wow/AddOns")

	files, err := database.GameDeployedFiles(ctx, "1")
	require.NoError(t, err)
	assert.Equal(t, []db.GameDeployedFile{{Root: "mod_path", ModPath: "/gone/AddOns", Path: "TSM/a.lua", Rows: 1, OtherGames: []string{}}}, files)

	mods, err := database.ForgetGame(ctx, "1")
	require.NoError(t, err)
	assert.Equal(t, 1, mods)
	for _, table := range []string{"installed_mods", "installed_mod_files", "mod_checks", "deployed_files", "manual_only_mods", "mod_file_lists"} {
		assert.Zero(t, countRows(t, database, table, "1"), table)
		assert.Equal(t, 1, countRows(t, database, table, "wow"), "%s: another game's rows are left", table)
	}
	ids, err := database.InstalledGameIDs(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"wow"}, ids)
}

// TestGameDeployedFiles_HeldRecordsAreApart (#688): a game's deploy
// records are its deployed_files rows only, one entry per file however
// many profiles recorded it, naming every other game that records the same
// file; managed_elsewhere_files rows - another program's files - are
// counted apart.
func TestGameDeployedFiles_HeldRecordsAreApart(t *testing.T) {
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	ctx := context.Background()
	for _, rec := range []db.DeployedFileRecord{
		{GameID: "old", Profile: "a", Path: domain.ModPathFile("x.esp"), SourceID: "s", ModID: "1", ModPath: "/games/Data"},
		{GameID: "old", Profile: "b", Path: domain.ModPathFile("x.esp"), SourceID: "s", ModID: "1", ModPath: "/games/Data"},
		{GameID: "old", Profile: "a", Path: domain.ModPathFile("y.esp"), SourceID: "s", ModID: "1", ModPath: "/games/Data"},
		{GameID: "new", Profile: "default", Path: domain.ModPathFile("x.esp"), SourceID: "s", ModID: "1", ModPath: "/games/Data"},
		{GameID: "other", Profile: "default", Path: domain.ModPathFile("x.esp"), SourceID: "s", ModID: "1", ModPath: "/elsewhere"},
	} {
		require.NoError(t, database.RecordDeployedFile(ctx, rec))
	}
	_, err = database.SaveManagedElsewhereMod(ctx, &domain.InstalledMod{
		Mod:         domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "old"},
		ProfileName: "a", ManagedElsewhere: true, ManagedBy: "WowUp",
	}, "/games/Data", []domain.DeployPath{domain.ModPathFile("TSM/a.lua"), domain.ModPathFile("TSM/b.lua")})
	require.NoError(t, err)

	files, err := database.GameDeployedFiles(ctx, "old")
	require.NoError(t, err)
	assert.Equal(t, []db.GameDeployedFile{
		{Root: "mod_path", ModPath: "/games/Data", Path: "x.esp", Rows: 2, OtherGames: []string{"new"}},
		{Root: "mod_path", ModPath: "/games/Data", Path: "y.esp", Rows: 1, OtherGames: []string{}},
	}, files)
	held, err := database.GameHeldRecords(ctx, "old")
	require.NoError(t, err)
	assert.Equal(t, 2, held)
	held, err = database.GameHeldRecords(ctx, "new")
	require.NoError(t, err)
	assert.Zero(t, held)
}
