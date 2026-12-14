package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// DirBaseline is one directory's deploy-time baseline (#689): the names it
// held before lmm first deployed into it. See migrateV33.
type DirBaseline struct {
	GameID string
	// Path is the directory, absolute.
	Path string
	// TakenAt is when the baseline was taken.
	TakenAt time.Time
	// Late marks a baseline taken in a directory lmm had deployed into
	// before baselines existed: what was there then counts as the game's.
	Late bool
	// Created marks a directory lmm made on the way to a file it deployed.
	Created bool
	// CreatorSourceID and CreatorModID name the mod whose deploy made a
	// created directory (#689 review A1); both empty for a directory lmm
	// did not make, and once that mod's last installed row in the game is
	// gone (migrateV33's trigger).
	CreatorSourceID, CreatorModID string
	// Shared marks a created directory a mod other than its creator has
	// deployed under (#689 re-review, MarkDirBaselinesShared). Never
	// cleared while the baseline lasts.
	Shared bool
	// Dev and Ino are the directory's identity when it was taken.
	Dev, Ino uint64
	// Names are the entries the directory held, sorted. Empty for a
	// directory lmm created.
	Names []string
}

// RecordDirBaseline records b, replacing whatever baseline gameID kept for
// the same directory, in one transaction.
func (d *DB) RecordDirBaseline(ctx context.Context, b DirBaseline) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("recording the baseline of %s: %w", b.Path, err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op
	if _, err := tx.ExecContext(ctx, `DELETE FROM dir_baselines WHERE game_id = ? AND path = ?`, b.GameID, b.Path); err != nil {
		return fmt.Errorf("replacing the baseline of %s: %w", b.Path, err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO dir_baselines (game_id, path, taken_at, late, created, dev, ino, creator_source, creator_mod, shared)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, b.GameID, b.Path, formatTime(b.TakenAt), b.Late, b.Created, int64(b.Dev), int64(b.Ino), b.CreatorSourceID, b.CreatorModID, b.Shared); err != nil {
		return fmt.Errorf("recording the baseline of %s: %w", b.Path, err)
	}
	if len(b.Names) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO dir_baseline_entries (game_id, path, name) VALUES (?, ?, ?)`)
		if err != nil {
			return fmt.Errorf("recording the baseline of %s: %w", b.Path, err)
		}
		defer stmt.Close() //nolint:errcheck // closed with the transaction
		for _, name := range b.Names {
			if _, err := stmt.ExecContext(ctx, b.GameID, b.Path, name); err != nil {
				return fmt.Errorf("recording the baseline of %s: %w", b.Path, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing the baseline of %s: %w", b.Path, err)
	}
	return nil
}

// DirBaseline returns gameID's baseline of the directory at path, or nil
// when it has none.
func (d *DB) DirBaseline(ctx context.Context, gameID, path string) (_ *DirBaseline, err error) {
	b := DirBaseline{GameID: gameID, Path: path}
	var taken string
	var dev, ino int64
	err = d.QueryRowContext(ctx, `
		SELECT taken_at, late, created, dev, ino, creator_source, creator_mod, shared FROM dir_baselines WHERE game_id = ? AND path = ?
	`, gameID, path).Scan(&taken, &b.Late, &b.Created, &dev, &ino, &b.CreatorSourceID, &b.CreatorModID, &b.Shared)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the baseline of %s: %w", path, err)
	}
	b.Dev, b.Ino = uint64(dev), uint64(ino)
	if t, ok := parseStoredTime(taken); ok {
		b.TakenAt = t
	}
	rows, err := d.QueryContext(ctx, `SELECT name FROM dir_baseline_entries WHERE game_id = ? AND path = ?`, gameID, path)
	if err != nil {
		return nil, fmt.Errorf("reading the baseline of %s: %w", path, err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("reading the baseline of %s: %w", path, err)
		}
		b.Names = append(b.Names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(b.Names)
	return &b, nil
}

// MarkDirBaselinesShared marks shared every created baseline of the
// directory - gameID's at path, and any game's of the same directory by
// identity (dev, ino; skipped when 0), which is how a game whose path
// overlaps through a link is reached (#445) - whose creator is not
// sourceID/modID: that mod is deploying under it (#689 re-review). The
// mark is never cleared.
func (d *DB) MarkDirBaselinesShared(ctx context.Context, gameID, path string, dev, ino uint64, sourceID, modID string) error {
	q := `UPDATE dir_baselines SET shared = 1
		WHERE created = 1 AND shared = 0 AND NOT (creator_source = ? AND creator_mod = ?)
		AND ((game_id = ? AND path = ?)`
	args := []any{sourceID, modID, gameID, path}
	if dev != 0 {
		q += ` OR (dev = ? AND ino = ?)`
		args = append(args, int64(dev), int64(ino))
	}
	if _, err := d.ExecContext(ctx, q+`)`, args...); err != nil {
		return fmt.Errorf("marking the baseline of %s shared: %w", path, err)
	}
	return nil
}

// ForgetDirBaselines drops gameID's baselines of the directories at paths -
// directories lmm removed. A path with none is ignored.
func (d *DB) ForgetDirBaselines(ctx context.Context, gameID string, paths []string) error {
	for _, p := range paths {
		if _, err := d.ExecContext(ctx, `DELETE FROM dir_baselines WHERE game_id = ? AND path = ?`, gameID, p); err != nil {
			return fmt.Errorf("forgetting the baseline of %s: %w", p, err)
		}
	}
	return nil
}

// DirBaselinePaths returns every directory gameID holds a baseline of,
// sorted.
func (d *DB) DirBaselinePaths(ctx context.Context, gameID string) (out []string, err error) {
	rows, err := d.QueryContext(ctx, `SELECT path FROM dir_baselines WHERE game_id = ? ORDER BY path`, gameID)
	if err != nil {
		return nil, fmt.Errorf("listing %s's baselines: %w", gameID, err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("listing %s's baselines: %w", gameID, err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ForgetDirBaselinesExcept drops the baselines of every game id not in
// keep (#689 review B7): a game games.yaml no longer lists has no folders
// lmm deploys into, and a baseline is no record that keeps it. It returns
// how many baselines went.
func (d *DB) ForgetDirBaselinesExcept(ctx context.Context, keep []string) (int64, error) {
	q := `DELETE FROM dir_baselines`
	args := make([]any, 0, len(keep))
	if len(keep) > 0 {
		q += ` WHERE game_id NOT IN (?` + strings.Repeat(`, ?`, len(keep)-1) + `)`
		for _, id := range keep {
			args = append(args, id)
		}
	}
	res, err := d.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, fmt.Errorf("forgetting removed games' baselines: %w", err)
	}
	return res.RowsAffected()
}
