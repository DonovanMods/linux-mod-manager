package db

import (
	"context"
	"fmt"
)

// GameDeployRecord is one distinct place a game's deploy records point
// (#687): the root a deployed_files or managed_elsewhere_files row is
// relative to, the mod_path it recorded (empty when the row has none), and
// how many rows share the pair.
type GameDeployRecord struct {
	Root    string
	ModPath string
	Rows    int
}

// GameDeployRecords returns where gameID's deployed_files and
// managed_elsewhere_files rows point, in every profile, grouped by root
// and recorded mod_path: what decides whether lmm can forget the game
// without leaving files it deployed unaccounted for (#687).
func (d *DB) GameDeployRecords(ctx context.Context, gameID string) (out []GameDeployRecord, err error) {
	rows, err := d.QueryContext(ctx, `
		SELECT root, mod_path, COUNT(*) FROM (
			SELECT root, COALESCE(mod_path, '') AS mod_path FROM deployed_files WHERE game_id = ?
			UNION ALL
			SELECT root, COALESCE(mod_path, '') AS mod_path FROM managed_elsewhere_files WHERE game_id = ?
		)
		GROUP BY root, mod_path
		ORDER BY root, mod_path
	`, gameID, gameID)
	if err != nil {
		return nil, fmt.Errorf("querying the deploy records of %s: %w", gameID, err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	for rows.Next() {
		var r GameDeployRecord
		if err := rows.Scan(&r.Root, &r.ModPath, &r.Rows); err != nil {
			return nil, fmt.Errorf("scanning a deploy record of %s: %w", gameID, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ForgetGame deletes every row lmm keeps for gameID, in one transaction
// (#687): its installed_mods rows (whose file ids, checks and
// managed-elsewhere files go with them, by foreign key), its deploy
// records, and its per-game source records - manual-only marks and file
// lists. It touches no file. It reports how many
// installed rows it deleted. A caller decides first that the game is
// one games.yaml does not list and that nothing it deployed can still be
// on disk; this only deletes.
func (d *DB) ForgetGame(ctx context.Context, gameID string) (int, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("starting to forget %s: %w", gameID, err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op
	var mods int
	for _, table := range []string{"deployed_files", "managed_elsewhere_files", "installed_mods", "manual_only_mods", "mod_file_lists"} {
		res, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE game_id = ?`, gameID)
		if err != nil {
			return 0, fmt.Errorf("forgetting %s's %s: %w", gameID, table, err)
		}
		if table == "installed_mods" {
			n, err := res.RowsAffected()
			if err != nil {
				return 0, fmt.Errorf("forgetting %s's installed mods: %w", gameID, err)
			}
			mods = int(n)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing forgetting %s: %w", gameID, err)
	}
	return mods, nil
}

// RecordedGameIDs returns every game id lmm holds a row for, sorted
// (#687): an installed row, a deploy record, a manual-only mark or a
// cached file list - every table ForgetGame clears.
func (d *DB) RecordedGameIDs(ctx context.Context) (out []string, err error) {
	rows, err := d.QueryContext(ctx, `
		SELECT game_id FROM installed_mods
		UNION SELECT game_id FROM deployed_files
		UNION SELECT game_id FROM managed_elsewhere_files
		UNION SELECT game_id FROM manual_only_mods
		UNION SELECT game_id FROM mod_file_lists
		ORDER BY game_id
	`)
	if err != nil {
		return nil, fmt.Errorf("querying the recorded games: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning a recorded game: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
