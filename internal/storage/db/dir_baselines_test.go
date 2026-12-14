package db_test

// #689: the deploy-time baseline - the names a directory held before lmm
// first deployed into it, one row per name, game-wide.

import (
	"context"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newBaselineDB(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.New(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	return database
}

func TestDirBaseline_RecordReadAndForget(t *testing.T) {
	ctx := context.Background()
	database := newBaselineDB(t)

	got, err := database.DirBaseline(ctx, "g1", "/games/g1/Data/Mod")
	require.NoError(t, err)
	assert.Nil(t, got, "no baseline yet")

	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	require.NoError(t, database.RecordDirBaseline(ctx, db.DirBaseline{
		GameID: "g1", Path: "/games/g1/Data/Mod", TakenAt: at, Late: true, Dev: 7, Ino: 42,
		Names: []string{"b.ini", "a.esp"},
	}))
	require.NoError(t, database.RecordDirBaseline(ctx, db.DirBaseline{
		GameID: "g1", Path: "/games/g1/Data/New", TakenAt: at, Created: true,
	}))

	got, err = database.DirBaseline(ctx, "g1", "/games/g1/Data/Mod")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.True(t, got.Late)
	assert.False(t, got.Created)
	assert.Equal(t, uint64(7), got.Dev)
	assert.Equal(t, uint64(42), got.Ino)
	assert.True(t, got.TakenAt.Equal(at), "%v", got.TakenAt)
	assert.Equal(t, []string{"a.esp", "b.ini"}, got.Names, "sorted")

	created, err := database.DirBaseline(ctx, "g1", "/games/g1/Data/New")
	require.NoError(t, err)
	require.NotNil(t, created)
	assert.True(t, created.Created)
	assert.Empty(t, created.Names)

	other, err := database.DirBaseline(ctx, "g2", "/games/g1/Data/Mod")
	require.NoError(t, err)
	assert.Nil(t, other, "a baseline is the game's")

	// Recording again replaces the record whole: names do not accumulate.
	require.NoError(t, database.RecordDirBaseline(ctx, db.DirBaseline{
		GameID: "g1", Path: "/games/g1/Data/Mod", TakenAt: at, Names: []string{"c.txt"},
	}))
	got, err = database.DirBaseline(ctx, "g1", "/games/g1/Data/Mod")
	require.NoError(t, err)
	assert.Equal(t, []string{"c.txt"}, got.Names)
	assert.False(t, got.Late)

	require.NoError(t, database.ForgetDirBaselines(ctx, "g1", []string{"/games/g1/Data/Mod", "/not/recorded"}))
	got, err = database.DirBaseline(ctx, "g1", "/games/g1/Data/Mod")
	require.NoError(t, err)
	assert.Nil(t, got)
	created, err = database.DirBaseline(ctx, "g1", "/games/g1/Data/New")
	require.NoError(t, err)
	assert.NotNil(t, created, "only the named directory is forgotten")
}

func TestDirBaseline_ForgetGameDropsThem(t *testing.T) {
	ctx := context.Background()
	database := newBaselineDB(t)
	require.NoError(t, database.RecordDirBaseline(ctx, db.DirBaseline{GameID: "gone", Path: "/x", TakenAt: time.Now(), Names: []string{"a"}}))

	ids, err := database.RecordedGameIDs(ctx)
	require.NoError(t, err)
	assert.Contains(t, ids, "gone", "a baseline is a record lmm keeps for the game")

	_, err = database.ForgetGame(ctx, "gone")
	require.NoError(t, err)
	got, err := database.DirBaseline(ctx, "gone", "/x")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestDirBaseline_ManyNames(t *testing.T) {
	ctx := context.Background()
	database := newBaselineDB(t)
	names := make([]string, 10000)
	for i := range names {
		names[i] = "file" + time.Duration(i).String()
	}
	require.NoError(t, database.RecordDirBaseline(ctx, db.DirBaseline{GameID: "g", Path: "/Data", TakenAt: time.Now(), Names: names}))
	got, err := database.DirBaseline(ctx, "g", "/Data")
	require.NoError(t, err)
	assert.Len(t, got.Names, 10000)
}
