package db_test

// #689: the deploy-time baseline - the names a directory held before lmm
// first deployed into it, one row per name, game-wide.

import (
	"context"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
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

	// #689 review B7: a baseline is bookkeeping about a directory, not a
	// record of the game's mods - alone it never lists a game for a prune.
	ids, err := database.RecordedGameIDs(ctx)
	require.NoError(t, err)
	assert.NotContains(t, ids, "gone", "a game with only baselines is no ghost in `lmm game prune`")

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

// #689 review A1: a created baseline names the mod whose deploy made the
// directory, and the mod's last installed row in the game going takes that
// away - whatever flow deletes it.
func TestDirBaseline_CreatorIsRecordedAndGoesWithTheModsLastRow(t *testing.T) {
	ctx := context.Background()
	database := newBaselineDB(t)
	save := func(profile string) {
		require.NoError(t, database.SaveInstalledMod(ctx, &domain.InstalledMod{
			Mod:         domain.Mod{ID: "a", SourceID: "src", Name: "A", Version: "1", GameID: "g1"},
			ProfileName: profile, UpdatePolicy: domain.UpdateNotify, Enabled: true,
		}))
	}
	save("p1")
	save("p2")
	require.NoError(t, database.RecordDirBaseline(ctx, db.DirBaseline{
		GameID: "g1", Path: "/d/A", TakenAt: time.Now(), Created: true, CreatorSourceID: "src", CreatorModID: "a",
	}))
	require.NoError(t, database.RecordDirBaseline(ctx, db.DirBaseline{
		GameID: "g2", Path: "/d/A", TakenAt: time.Now(), Created: true, CreatorSourceID: "src", CreatorModID: "a",
	}))
	creator := func(game string) string {
		b, err := database.DirBaseline(ctx, game, "/d/A")
		require.NoError(t, err)
		require.NotNil(t, b)
		return b.CreatorSourceID + "/" + b.CreatorModID
	}
	assert.Equal(t, "src/a", creator("g1"))

	require.NoError(t, database.DeleteInstalledMod(ctx, "src", "a", "g1", "p1"))
	assert.Equal(t, "src/a", creator("g1"), "still installed in p2")
	require.NoError(t, database.DeleteInstalledMod(ctx, "src", "a", "g1", "p2"))
	assert.Equal(t, "/", creator("g1"), "the creator is gone: nobody's")
	assert.Equal(t, "src/a", creator("g2"), "another game's baseline is its own")
}

// #689 re-review 1: a created directory another mod deploys under is
// marked shared - in every game naming it, by path or identity - and a
// baseline its own creator deploys under, or one lmm did not create, is
// left alone.
func TestDirBaseline_MarkShared(t *testing.T) {
	ctx := context.Background()
	database := newBaselineDB(t)
	now := time.Now().UTC()
	rec := func(game, path string, created bool, creator string, ino uint64) {
		t.Helper()
		b := db.DirBaseline{GameID: game, Path: path, TakenAt: now, Created: created, Dev: 9, Ino: ino}
		if creator != "" {
			b.CreatorSourceID, b.CreatorModID = "src", creator
		}
		require.NoError(t, database.RecordDirBaseline(ctx, b))
	}
	rec("g1", "/g/ModA", true, "a", 1)
	rec("g2", "/link/ModA", true, "a", 1) // the same directory, through a link
	rec("g1", "/g/ModB", true, "b", 2)
	rec("g1", "/g/Stock", false, "", 3)
	shared := func(game, path string) bool {
		t.Helper()
		b, err := database.DirBaseline(ctx, game, path)
		require.NoError(t, err)
		return b.Shared
	}

	require.NoError(t, database.MarkDirBaselinesShared(ctx, "g1", "/g/ModA", 9, 1, "src", "a"))
	assert.False(t, shared("g1", "/g/ModA"), "its creator deploying there shares nothing")

	require.NoError(t, database.MarkDirBaselinesShared(ctx, "g1", "/g/ModA", 9, 1, "src", "b"))
	assert.True(t, shared("g1", "/g/ModA"))
	assert.True(t, shared("g2", "/link/ModA"), "the same directory by identity")
	assert.False(t, shared("g1", "/g/ModB"))

	require.NoError(t, database.MarkDirBaselinesShared(ctx, "g1", "/g/Stock", 9, 3, "src", "b"))
	assert.False(t, shared("g1", "/g/Stock"), "only a created directory is marked")

	require.NoError(t, database.MarkDirBaselinesShared(ctx, "g1", "/g/ModB", 0, 0, "src", "a"))
	assert.True(t, shared("g1", "/g/ModB"), "by path when the platform gives no identity")
}
