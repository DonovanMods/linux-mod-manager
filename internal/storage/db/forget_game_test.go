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

	records, err := database.GameDeployRecords(ctx, "1")
	require.NoError(t, err)
	assert.Equal(t, []db.GameDeployRecord{{Root: "mod_path", ModPath: "/gone/AddOns", Rows: 1}}, records)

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
