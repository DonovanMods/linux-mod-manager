package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// "Managed by another program" (#684): see migrateV32 for the schema. The
// two writes below are the only ones that change a row's state; each moves
// the row's deployed-file records between deployed_files and
// managed_elsewhere_files in the same transaction as the flag, so the
// ledger never names a file lmm has handed to another program, and never
// loses one it takes back.

// deployedFileColumns is the column list both tables share.
const deployedFileColumns = "game_id, profile_name, root, relative_path, source_id, mod_id, deployed_at, checksum, size, mtime, ctime, mod_path"

// SetModManagedElsewhere marks one installed row as managed by another
// program, with the user's note naming it, and moves its deployed_files
// rows into managed_elsewhere_files. The row becomes external, enabled and
// deployed: the other program's files are where the game reads them, so
// "not deployed" or "disabled" would be bookkeeping lmm can never act on.
// Re-marking a managed row only changes its note. It reports how many
// file records were set aside; domain.ErrModNotFound when there is no row.
func (d *DB) SetModManagedElsewhere(ctx context.Context, sourceID, modID, gameID, profileName, by string) (moved int, err error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("starting managed-elsewhere transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op

	res, err := tx.ExecContext(ctx, `UPDATE installed_mods SET
		managed_elsewhere = 1, managed_by = ?, external = 1, enabled = 1, deployed = 1
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		by, sourceID, modID, gameID, profileName)
	if err != nil {
		return 0, fmt.Errorf("marking the mod managed elsewhere: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, fmt.Errorf("marking the mod managed elsewhere: %w", err)
	} else if n == 0 {
		return 0, domain.ErrModNotFound
	}
	res, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO managed_elsewhere_files (`+deployedFileColumns+`)
		SELECT `+deployedFileColumns+` FROM deployed_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		sourceID, modID, gameID, profileName)
	if err != nil {
		return 0, fmt.Errorf("setting the mod's file records aside: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("setting the mod's file records aside: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM deployed_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		sourceID, modID, gameID, profileName); err != nil {
		return 0, fmt.Errorf("setting the mod's file records aside: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing managed-elsewhere: %w", err)
	}
	return int(n), nil
}

// ClearModManagedElsewhere turns a row's managed-elsewhere state off: the
// row is an ordinary managed mod again, and its set-aside file records go
// back to deployed_files - except a path another mod of the profile has
// recorded since, which stays that mod's. The row stays deployed only when
// some record came back: with none, nothing says lmm put anything in place.
// It reports how many records came back; domain.ErrModNotFound when there
// is no row. A row that is not managed elsewhere is left as it is (0, nil).
func (d *DB) ClearModManagedElsewhere(ctx context.Context, sourceID, modID, gameID, profileName string) (restored int, err error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("starting managed-elsewhere transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op

	var managed bool
	if err := tx.QueryRowContext(ctx, `SELECT managed_elsewhere FROM installed_mods
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		sourceID, modID, gameID, profileName).Scan(&managed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, domain.ErrModNotFound
		}
		return 0, fmt.Errorf("reading the mod's managed-elsewhere state: %w", err)
	}
	if !managed {
		return 0, nil
	}
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO deployed_files (`+deployedFileColumns+`)
		SELECT `+deployedFileColumns+` FROM managed_elsewhere_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		sourceID, modID, gameID, profileName)
	if err != nil {
		return 0, fmt.Errorf("restoring the mod's file records: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("restoring the mod's file records: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM managed_elsewhere_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		sourceID, modID, gameID, profileName); err != nil {
		return 0, fmt.Errorf("restoring the mod's file records: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE installed_mods SET
		managed_elsewhere = 0, managed_by = '', external = 0, external_path = '', deployed = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		n > 0, sourceID, modID, gameID, profileName); err != nil {
		return 0, fmt.Errorf("clearing managed-elsewhere: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing managed-elsewhere: %w", err)
	}
	return int(n), nil
}

// ManagedElsewherePaths returns the set-aside file records' paths of one
// managed-elsewhere row, sorted: where lmm last knew the mod's files to be,
// for verify's presence check and conflict detection.
func (d *DB) ManagedElsewherePaths(ctx context.Context, gameID, profileName, sourceID, modID string) (paths []domain.DeployPath, err error) {
	rows, err := d.QueryContext(ctx, `SELECT root, relative_path FROM managed_elsewhere_files
		WHERE game_id = ? AND profile_name = ? AND source_id = ? AND mod_id = ?
		ORDER BY `+orderByPath, gameID, profileName, sourceID, modID)
	if err != nil {
		return nil, fmt.Errorf("querying managed-elsewhere files: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("closing rows: %w", cerr)
		}
	}()
	for rows.Next() {
		var root string
		var p domain.DeployPath
		if err := rows.Scan(&root, &p.Rel); err != nil {
			return nil, fmt.Errorf("scanning managed-elsewhere file: %w", err)
		}
		if p.Root, err = scanRoot(root); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

// ManagedElsewhereFileOwner returns which managed-elsewhere mod of the
// profile last had path deployed, or nil when none - conflict detection's
// owner when deployed_files names nobody (#684).
func (d *DB) ManagedElsewhereFileOwner(ctx context.Context, gameID, profileName string, path domain.DeployPath) (*FileOwner, error) {
	var owner FileOwner
	err := d.QueryRowContext(ctx, `SELECT source_id, mod_id FROM managed_elsewhere_files
		WHERE game_id = ? AND profile_name = ? AND root = ? AND relative_path = ?`,
		gameID, profileName, path.Root.String(), path.Rel).Scan(&owner.SourceID, &owner.ModID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("querying managed-elsewhere file owner: %w", err)
	}
	return &owner, nil
}

// RecordManagedElsewhereFile records path as one of a managed-elsewhere
// row's files directly in managed_elsewhere_files: `lmm import` scan mode
// adopting a mod as managed by another program (#684) records where its
// files are without ever claiming them in deployed_files.
func (d *DB) RecordManagedElsewhereFile(ctx context.Context, gameID, profileName, sourceID, modID, modPath string, path domain.DeployPath) error {
	_, err := d.ExecContext(ctx, `INSERT OR REPLACE INTO managed_elsewhere_files
		(game_id, profile_name, root, relative_path, source_id, mod_id, deployed_at, mod_path)
		VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, ?)`,
		gameID, profileName, path.Root.String(), path.Rel, sourceID, modID, modPath)
	if err != nil {
		return fmt.Errorf("recording managed-elsewhere file: %w", err)
	}
	return nil
}
