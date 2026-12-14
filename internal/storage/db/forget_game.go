package db

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

// GameDeployedFile is one file a game's deployed_files rows record
// (#687, #688): the root its path is relative to, the mod_path recorded
// with it (empty when the row has none), the path, how many rows (one per
// profile) record it, and every other game id whose deployed_files record
// the same file - the same root, mod_path and path - sorted, never nil.
type GameDeployedFile struct {
	Root       string
	ModPath    string
	Path       string
	Rows       int
	OtherGames []string
}

// GameDeployedFiles returns every file gameID's deployed_files rows
// record, in every profile, sorted by root, mod_path and path: what
// decides whether lmm can forget the game without leaving a file it
// deployed unaccounted for (#687). managed_elsewhere_files rows are not
// among them (#688): they record another program's files, which lmm never
// deployed and never removes, so forgetting them leaves nothing of lmm's
// on disk - GameHeldRecords counts them.
func (d *DB) GameDeployedFiles(ctx context.Context, gameID string) (out []GameDeployedFile, err error) {
	rows, err := d.QueryContext(ctx, `
		WITH g AS (
			SELECT root, COALESCE(mod_path, '') AS mod_path, relative_path, COUNT(*) AS n
			FROM deployed_files WHERE game_id = ?
			GROUP BY root, COALESCE(mod_path, ''), relative_path
		)
		SELECT g.root, g.mod_path, g.relative_path, g.n,
			COALESCE(json_group_array(DISTINCT o.game_id) FILTER (WHERE o.game_id IS NOT NULL), '[]')
		FROM g LEFT JOIN deployed_files o
			ON o.game_id <> ? AND o.root = g.root AND o.relative_path = g.relative_path
			AND COALESCE(o.mod_path, '') = g.mod_path
		GROUP BY g.root, g.mod_path, g.relative_path
		ORDER BY g.root, g.mod_path, g.relative_path
	`, gameID, gameID)
	if err != nil {
		return nil, fmt.Errorf("querying the deployed files of %s: %w", gameID, err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	for rows.Next() {
		var f GameDeployedFile
		var others string
		if err := rows.Scan(&f.Root, &f.ModPath, &f.Path, &f.Rows, &others); err != nil {
			return nil, fmt.Errorf("scanning a deployed file of %s: %w", gameID, err)
		}
		if err := json.Unmarshal([]byte(others), &f.OtherGames); err != nil {
			return nil, fmt.Errorf("reading the games that record %s: %w", f.Path, err)
		}
		if f.OtherGames == nil {
			f.OtherGames = []string{}
		}
		slices.Sort(f.OtherGames)
		out = append(out, f)
	}
	return out, rows.Err()
}

// GameHeldRecords counts gameID's managed_elsewhere_files rows, in every
// profile (#688): the files of mods another program manages, which lmm
// holds a record of but never deployed and never removes.
func (d *DB) GameHeldRecords(ctx context.Context, gameID string) (int, error) {
	var n int
	if err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM managed_elsewhere_files WHERE game_id = ?`, gameID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting the held records of %s: %w", gameID, err)
	}
	return n, nil
}

// ForgetGame deletes every row lmm keeps for gameID, in one transaction
// (#687): its installed_mods rows (whose file ids, checks and
// managed-elsewhere files go with them, by foreign key), its deploy
// records, its per-game source records - manual-only marks and file
// lists - and its directory baselines (#689). It touches no file. It reports how many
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
	for _, table := range []string{"deployed_files", "managed_elsewhere_files", "installed_mods", "manual_only_mods", "mod_file_lists", "dir_baselines"} {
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
// cached file list. A directory baseline (#689) is not among them: it is
// bookkeeping about a directory, which ForgetGame clears with the rest but
// which alone never lists a game (#689 review B7) - a purge drops the
// baselines of what it removed.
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
