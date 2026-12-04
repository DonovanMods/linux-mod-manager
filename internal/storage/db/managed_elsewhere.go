package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// "Managed by another program" (#684): see migrateV32 for the schema. The
// two writes below are the only ones that change a mod's state; each moves
// the mod's deployed-file records between deployed_files and
// managed_elsewhere_files in the same transaction as the flag, so the
// ledger never names a file lmm has handed to another program, and never
// loses one it takes back. Both act on every profile's row of the mod in
// the game: the state is a fact about the game directory (#684 review).

// deployedFileColumns is the column list both tables share.
const deployedFileColumns = "game_id, profile_name, root, relative_path, source_id, mod_id, deployed_at, checksum, size, mtime, ctime, mod_path"

// modInGame is the WHERE clause naming every profile's row of one mod in
// one game; its arguments are source, mod and game ids.
const modInGame = "source_id = ? AND mod_id = ? AND game_id = ?"

// SetModManagedElsewhere marks every installed row of sourceID/modID in
// gameID as managed by another program, with the user's note naming it,
// and moves their deployed_files rows into managed_elsewhere_files. The
// rows become external, enabled and deployed: the other program's files
// are where the game reads them, so "not deployed" or "disabled" would be
// bookkeeping lmm can never act on. Re-marking only changes the note. It
// reports how many file records were set aside and which profiles' rows
// it marked; domain.ErrModNotFound when the game has no row of the mod.
func (d *DB) SetModManagedElsewhere(ctx context.Context, sourceID, modID, gameID, by string) (moved int, profiles []string, err error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("starting managed-elsewhere transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op

	moved, profiles, err = setManagedTx(ctx, tx, sourceID, modID, gameID, by)
	if err != nil {
		return 0, nil, err
	}
	if len(profiles) == 0 {
		return 0, nil, domain.ErrModNotFound
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, fmt.Errorf("committing managed-elsewhere: %w", err)
	}
	return moved, profiles, nil
}

// setManagedTx is SetModManagedElsewhere's writes inside tx: every row of
// the mod in the game marked, its deployed_files records set aside. It
// reports how many records moved and the profiles whose rows it marked
// (none when the game has no row of the mod).
func setManagedTx(ctx context.Context, tx *sql.Tx, sourceID, modID, gameID, by string) (moved int, profiles []string, err error) {
	profiles, err = profilesOf(ctx, tx, sourceID, modID, gameID)
	if err != nil || len(profiles) == 0 {
		return 0, nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE installed_mods SET
		managed_elsewhere = 1, managed_by = ?, external = 1, enabled = 1, deployed = 1
		WHERE `+modInGame, by, sourceID, modID, gameID); err != nil {
		return 0, nil, fmt.Errorf("marking the mod managed elsewhere: %w", err)
	}
	res, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO managed_elsewhere_files (`+deployedFileColumns+`)
		SELECT `+deployedFileColumns+` FROM deployed_files WHERE `+modInGame,
		sourceID, modID, gameID)
	if err != nil {
		return 0, nil, fmt.Errorf("setting the mod's file records aside: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, nil, fmt.Errorf("setting the mod's file records aside: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM deployed_files WHERE `+modInGame,
		sourceID, modID, gameID); err != nil {
		return 0, nil, fmt.Errorf("setting the mod's file records aside: %w", err)
	}
	return int(n), profiles, nil
}

// profilesOf lists the profiles holding a row of the mod in the game.
func profilesOf(ctx context.Context, tx *sql.Tx, sourceID, modID, gameID string) (out []string, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT profile_name FROM installed_mods WHERE `+modInGame+` ORDER BY profile_name`,
		sourceID, modID, gameID)
	if err != nil {
		return nil, fmt.Errorf("listing the mod's profiles: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("closing rows: %w", cerr)
		}
	}()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scanning profile: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ClearModManagedElsewhere turns the managed-elsewhere state of every
// installed row of sourceID/modID in gameID off: each is an ordinary
// managed mod again, and its set-aside file records go back to
// deployed_files - except a path another mod of the profile has recorded
// since, which stays that mod's. A row stays deployed only when some
// record of its profile came back: with none, nothing says lmm put
// anything in place. It reports how many records came back;
// domain.ErrModNotFound when the game has no row of the mod. A mod whose
// rows are not managed elsewhere is left as it is (0, nil).
func (d *DB) ClearModManagedElsewhere(ctx context.Context, sourceID, modID, gameID string) (restored int, err error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("starting managed-elsewhere transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op

	var rows, managed int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(managed_elsewhere), 0) FROM installed_mods WHERE `+modInGame,
		sourceID, modID, gameID).Scan(&rows, &managed); err != nil {
		return 0, fmt.Errorf("reading the mod's managed-elsewhere state: %w", err)
	}
	if rows == 0 {
		return 0, domain.ErrModNotFound
	}
	if managed == 0 {
		return 0, nil
	}
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO deployed_files (`+deployedFileColumns+`)
		SELECT `+deployedFileColumns+` FROM managed_elsewhere_files WHERE `+modInGame,
		sourceID, modID, gameID)
	if err != nil {
		return 0, fmt.Errorf("restoring the mod's file records: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("restoring the mod's file records: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM managed_elsewhere_files WHERE `+modInGame,
		sourceID, modID, gameID); err != nil {
		return 0, fmt.Errorf("restoring the mod's file records: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE installed_mods SET
		managed_elsewhere = 0, managed_by = '', external = 0, external_path = '',
		deployed = EXISTS (SELECT 1 FROM deployed_files f
			WHERE f.game_id = installed_mods.game_id AND f.profile_name = installed_mods.profile_name
			AND f.source_id = installed_mods.source_id AND f.mod_id = installed_mods.mod_id)
		WHERE `+modInGame+` AND managed_elsewhere = 1`, sourceID, modID, gameID); err != nil {
		return 0, fmt.Errorf("clearing managed-elsewhere: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing managed-elsewhere: %w", err)
	}
	return int(n), nil
}

// ManagedElsewhereRow returns a managed-elsewhere row of sourceID/modID in
// any profile of gameID, or nil when the game has none - the per-game
// state's answer for a flow about to put the mod in a profile (#684
// review).
func (d *DB) ManagedElsewhereRow(ctx context.Context, sourceID, modID, gameID string) (*domain.InstalledMod, error) {
	var profile string
	err := d.QueryRowContext(ctx, `SELECT profile_name FROM installed_mods
		WHERE `+modInGame+` AND managed_elsewhere = 1 ORDER BY profile_name LIMIT 1`,
		sourceID, modID, gameID).Scan(&profile)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("querying managed-elsewhere row: %w", err)
	}
	return d.GetInstalledMod(ctx, sourceID, modID, gameID, profile)
}

// ManagedElsewherePaths returns the set-aside file records' paths of one
// managed-elsewhere row, sorted: where lmm last knew the mod's files to be,
// for verify's presence check and conflict detection.
func (d *DB) ManagedElsewherePaths(ctx context.Context, gameID, profileName, sourceID, modID string) (paths []domain.DeployPath, err error) {
	return d.managedElsewherePaths(ctx, `SELECT root, relative_path FROM managed_elsewhere_files
		WHERE game_id = ? AND profile_name = ? AND source_id = ? AND mod_id = ?
		ORDER BY `+orderByPath, gameID, profileName, sourceID, modID)
}

// ManagedElsewherePathsInGame returns the distinct set-aside paths of a
// managed-elsewhere mod across every profile of gameID, sorted.
func (d *DB) ManagedElsewherePathsInGame(ctx context.Context, gameID, sourceID, modID string) (paths []domain.DeployPath, err error) {
	return d.managedElsewherePaths(ctx, `SELECT DISTINCT root, relative_path FROM managed_elsewhere_files
		WHERE game_id = ? AND source_id = ? AND mod_id = ?
		ORDER BY `+orderByPath, gameID, sourceID, modID)
}

func (d *DB) managedElsewherePaths(ctx context.Context, query string, args ...any) (paths []domain.DeployPath, err error) {
	rows, err := d.QueryContext(ctx, query, args...)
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

// ManagedElsewhereFileOwner returns a managed-elsewhere mod of the profile
// that last had path deployed, or nil when none - conflict detection's
// owner when deployed_files names nobody (#684). Two such mods can share a
// path; the first by source and mod id answers.
func (d *DB) ManagedElsewhereFileOwner(ctx context.Context, gameID, profileName string, path domain.DeployPath) (*FileOwner, error) {
	var owner FileOwner
	err := d.QueryRowContext(ctx, `SELECT source_id, mod_id FROM managed_elsewhere_files
		WHERE game_id = ? AND profile_name = ? AND root = ? AND relative_path = ?
		ORDER BY source_id, mod_id LIMIT 1`,
		gameID, profileName, path.Root.String(), path.Rel).Scan(&owner.SourceID, &owner.ModID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("querying managed-elsewhere file owner: %w", err)
	}
	return &owner, nil
}

// ManagedElsewhereHolder returns a managed-elsewhere row of gameID, in any
// profile, whose set-aside file records name path - the path is the other
// program's - or nil when none does (#684 re-review: adopt's per-game
// check for an entry whose identity is new, as a local entry's is).
func (d *DB) ManagedElsewhereHolder(ctx context.Context, gameID string, path domain.DeployPath) (*domain.InstalledMod, error) {
	var profile, sourceID, modID string
	err := d.QueryRowContext(ctx, `SELECT profile_name, source_id, mod_id FROM managed_elsewhere_files
		WHERE game_id = ? AND root = ? AND relative_path = ?
		ORDER BY profile_name, source_id, mod_id LIMIT 1`,
		gameID, path.Root.String(), path.Rel).Scan(&profile, &sourceID, &modID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("querying managed-elsewhere file holder: %w", err)
	}
	return d.GetInstalledMod(ctx, sourceID, modID, gameID, profile)
}

// SaveManagedElsewhereCopy saves mod - a copy, into another profile, of a
// row managed by another program (#684 review: a switch's mint, a profile
// duplicate, an apply or import that copies the row) - with that state,
// and gives it the set-aside file records every other profile's row of
// the mod in the game holds, keeping any it has already, in one
// transaction: the state is per game, so the copy knows where the files
// are too.
func (d *DB) SaveManagedElsewhereCopy(ctx context.Context, mod *domain.InstalledMod) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting managed-elsewhere transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op
	if err := d.saveManagedElsewhereRowTx(ctx, tx, mod); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO managed_elsewhere_files (`+deployedFileColumns+`)
		SELECT game_id, ?, root, relative_path, source_id, mod_id, deployed_at, checksum, size, mtime, ctime, mod_path
		FROM managed_elsewhere_files WHERE `+modInGame+` AND profile_name != ?`,
		mod.ProfileName, mod.SourceID, mod.ID, mod.GameID, mod.ProfileName); err != nil {
		return fmt.Errorf("copying managed-elsewhere files: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing managed-elsewhere: %w", err)
	}
	return nil
}

// saveManagedElsewhereRowTx saves mod and sets its managed-elsewhere state
// from mod's ManagedBy: the upsert alone keeps an existing row's state.
func (d *DB) saveManagedElsewhereRowTx(ctx context.Context, tx *sql.Tx, mod *domain.InstalledMod) error {
	if err := d.saveInstalledModTx(ctx, tx, mod); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE installed_mods SET managed_elsewhere = 1, managed_by = ?, external = 1
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		mod.ManagedBy, mod.SourceID, mod.ID, mod.GameID, mod.ProfileName); err != nil {
		return fmt.Errorf("marking the mod managed elsewhere: %w", err)
	}
	return nil
}

// SaveManagedElsewhereMod saves mod as an installed row managed by another
// program and records paths as its files in managed_elsewhere_files, in
// one transaction: `lmm import` scan mode adopting a mod that way (#684)
// records where its files are without ever claiming them in
// deployed_files, and a cancelled adopt leaves either all of it or none
// (Ruling 16). mod's ManagedElsewhere and ManagedBy name the state, which
// is the game's (#684 re-review): every other profile's row of the mod is
// marked too, as SetModManagedElsewhere marks it. It returns the profiles
// whose rows are marked.
func (d *DB) SaveManagedElsewhereMod(ctx context.Context, mod *domain.InstalledMod, modPath string, paths []domain.DeployPath) (profiles []string, err error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("starting managed-elsewhere transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op
	if err := d.saveManagedElsewhereRowTx(ctx, tx, mod); err != nil {
		return nil, err
	}
	for _, path := range paths {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO managed_elsewhere_files
			(game_id, profile_name, root, relative_path, source_id, mod_id, deployed_at, mod_path)
			VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, ?)`,
			mod.GameID, mod.ProfileName, path.Root.String(), path.Rel, mod.SourceID, mod.ID, modPath); err != nil {
			return nil, fmt.Errorf("recording managed-elsewhere file: %w", err)
		}
	}
	if _, profiles, err = setManagedTx(ctx, tx, mod.SourceID, mod.ID, mod.GameID, mod.ManagedBy); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing managed-elsewhere: %w", err)
	}
	return profiles, nil
}
