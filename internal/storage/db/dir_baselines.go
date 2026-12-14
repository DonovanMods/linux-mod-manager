package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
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
		INSERT INTO dir_baselines (game_id, path, taken_at, late, created, dev, ino)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, b.GameID, b.Path, formatTime(b.TakenAt), b.Late, b.Created, int64(b.Dev), int64(b.Ino)); err != nil {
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
		SELECT taken_at, late, created, dev, ino FROM dir_baselines WHERE game_id = ? AND path = ?
	`, gameID, path).Scan(&taken, &b.Late, &b.Created, &dev, &ino)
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
