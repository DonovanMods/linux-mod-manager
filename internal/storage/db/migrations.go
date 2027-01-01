package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// migrationExec is what a migration needs: a statement executor. The one a
// pending run passes is the single connection holding its write
// transaction (see migrate).
type migrationExec interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (d *DB) migrate(ctx context.Context) error {
	// Create migrations table if it doesn't exist
	if _, err := d.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)
	`); err != nil {
		return fmt.Errorf("creating migrations table: %w", err)
	}

	migrations := d.migrations()

	// The ordinary open: the schema is current, and finding that out takes
	// one read and no lock.
	version, err := schemaVersion(ctx, d)
	if err != nil {
		return err
	}
	if version > len(migrations) {
		return d.schemaTooNew(version, len(migrations))
	}
	if version == len(migrations) {
		return nil
	}

	// Something is pending. Several lmm processes can get here at once - a
	// `lmm serve` started beside a CLI command right after an upgrade - and
	// each used to run the pending migrations and then fail to record them
	// (UNIQUE constraint on schema_migrations), or, for a migration that
	// records an obligation (migrateV17), record it again after another
	// process had discharged it. So the pending run is one IMMEDIATE
	// transaction on one connection: it takes the write lock up front (a
	// second opener waits out busy_timeout), re-reads the version under it,
	// and applies and records exactly what is still missing - atomically,
	// since SQLite's DDL is transactional.
	conn, err := d.Conn(ctx)
	if err != nil {
		return fmt.Errorf("reserving a connection for migrations: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("locking the database for migrations: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		}
	}()

	if version, err = schemaVersion(ctx, conn); err != nil {
		return err
	}
	if version > len(migrations) {
		// A newer lmm migrated it while this one waited for the lock.
		return d.schemaTooNew(version, len(migrations))
	}
	if version < len(migrations) {
		d.log.Debug("running migrations", "from", version, "to", len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		if err := migrations[i](ctx, conn); err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := conn.ExecContext(ctx, "INSERT INTO schema_migrations (version) VALUES (?)", i+1); err != nil {
			return fmt.Errorf("recording migration %d: %w", i+1, err)
		}
		d.log.Debug("migration applied", "version", i+1)
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("committing migrations: %w", err)
	}
	committed = true
	return nil
}

// migrations is every schema migration this lmm knows, in order: entry i
// takes the schema from version i to i+1, so its length is the newest
// version this binary can read (SupportedSchemaVersion).
func (d *DB) migrations() []func(context.Context, migrationExec) error {
	return []func(context.Context, migrationExec) error{
		migrateV1,
		migrateV2,
		migrateV3,
		migrateV4,
		migrateV5,
		migrateV6,
		migrateV7,
		migrateV8,
		migrateV9,
		migrateV10,
		migrateV11,
		migrateV12,
		migrateV13,
		migrateV14,
		migrateV15,
		migrateV16,
		migrateV17,
		migrateV18,
		d.migrateV19,
		migrateV20,
		migrateV21,
		migrateV22,
		migrateV23,
		migrateV24,
		migrateV25,
		migrateV26,
		migrateV27,
		migrateV28,
		migrateV29,
		migrateV30,
		migrateV31,
		migrateV32,
		migrateV33,
		migrateV34,
	}
}

// SupportedSchemaVersion is the newest schema version this lmm knows: a
// database recording a higher one was migrated by a newer lmm.
func (d *DB) SupportedSchemaVersion() int { return len(d.migrations()) }

// CheckSchema re-reads the database's highest applied migration and refuses
// with a *SchemaTooNewError (errors.Is ErrSchemaTooNew - the same refusal an
// open gives) when it is past what this lmm knows (#648). Open checks once;
// a process that outlives its open - `lmm serve`, or a CLI command waiting
// on the mutation lock - calls this again, because another, newer lmm can
// migrate the same file after this one opened it, and every statement this
// binary runs after that is written against a schema that is no longer
// there. One read of schema_migrations' primary key, no lock.
func (d *DB) CheckSchema(ctx context.Context) error {
	version, err := schemaVersion(ctx, d)
	if err != nil {
		return err
	}
	if supported := d.SupportedSchemaVersion(); version > supported {
		return d.schemaTooNew(version, supported)
	}
	return nil
}

// ErrSchemaTooNew is what a *SchemaTooNewError matches with errors.Is.
var ErrSchemaTooNew = errors.New("database schema is newer than this lmm")

// SchemaTooNewError refuses a database whose recorded schema version is
// past every migration this lmm knows: a newer lmm migrated it, and this
// one (a downgrade, or an older copy still installed) cannot know what
// those migrations changed. Carrying on would surface later as a query
// against a column or table that no longer looks the way this binary
// expects, so Open refuses it up front.
type SchemaTooNewError struct {
	Path      string // the database file
	Version   int    // the schema version the database records
	Supported int    // the newest schema version this lmm knows
}

func (e *SchemaTooNewError) Error() string {
	return fmt.Sprintf("the database at %s was written by a newer lmm (schema version %d; this lmm reads up to %d): upgrade lmm to open it",
		e.Path, e.Version, e.Supported)
}

// Is makes errors.Is(err, ErrSchemaTooNew) true for a *SchemaTooNewError.
func (e *SchemaTooNewError) Is(target error) bool { return target == ErrSchemaTooNew }

func (d *DB) schemaTooNew(version, supported int) error {
	return &SchemaTooNewError{Path: d.path, Version: version, Supported: supported}
}

// schemaVersion is the highest migration recorded, read through q.
func schemaVersion(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (int, error) {
	var version int
	if err := q.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version); err != nil {
		return 0, fmt.Errorf("getting schema version: %w", err)
	}
	return version, nil
}

func migrateV1(ctx context.Context, d migrationExec) error {
	statements := []string{
		`CREATE TABLE installed_mods (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			game_id TEXT NOT NULL,
			profile_name TEXT NOT NULL,
			name TEXT NOT NULL,
			version TEXT NOT NULL,
			author TEXT,
			update_policy INTEGER DEFAULT 0,
			enabled INTEGER DEFAULT 1,
			installed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(source_id, mod_id, game_id, profile_name)
		)`,
		`CREATE INDEX idx_installed_mods_game_profile ON installed_mods(game_id, profile_name)`,
		`CREATE TABLE mod_cache (
			source_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			game_id TEXT NOT NULL,
			metadata TEXT,
			cached_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY(source_id, mod_id, game_id)
		)`,
		`CREATE TABLE auth_tokens (
			source_id TEXT PRIMARY KEY,
			token_data BLOB,
			expires_at DATETIME,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
	}

	for _, stmt := range statements {
		if _, err := d.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("executing %q: %w", stmt[:50], err)
		}
	}

	return nil
}

func migrateV2(ctx context.Context, d migrationExec) error {
	// Add previous_version column for rollback support
	_, err := d.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN previous_version TEXT`)
	return err
}

func migrateV3(ctx context.Context, d migrationExec) error {
	// Add link_method column to track deployment method per mod
	// Default 0 = symlink (LinkSymlink)
	_, err := d.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN link_method INTEGER DEFAULT 0`)
	return err
}

func migrateV4(ctx context.Context, d migrationExec) error {
	// Create table to track which source files were downloaded for each installed mod
	// Supports multiple files per mod (e.g., MAIN + OPTIONAL files)
	_, err := d.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS installed_mod_files (
			source_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			game_id TEXT NOT NULL,
			profile_name TEXT NOT NULL,
			file_id TEXT NOT NULL,
			PRIMARY KEY(source_id, mod_id, game_id, profile_name, file_id),
			FOREIGN KEY(source_id, mod_id, game_id, profile_name)
				REFERENCES installed_mods(source_id, mod_id, game_id, profile_name)
				ON DELETE CASCADE
		)
	`)
	return err
}

func migrateV5(ctx context.Context, d migrationExec) error {
	// Add deployed column to track whether mod files are currently in game directory
	// enabled = user intent (wants mod active)
	// deployed = current state (files are in game directory)
	// Default 1 for existing mods (assume they're deployed)
	_, err := d.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN deployed INTEGER DEFAULT 1`)
	return err
}

func migrateV6(ctx context.Context, d migrationExec) error {
	// Add checksum column for cache integrity verification
	_, err := d.ExecContext(ctx, `ALTER TABLE installed_mod_files ADD COLUMN checksum TEXT`)
	return err
}

func migrateV7(ctx context.Context, d migrationExec) error {
	// Create table to track which mod owns each deployed file
	// Used for conflict detection when installing mods
	_, err := d.ExecContext(ctx, `
		CREATE TABLE deployed_files (
			game_id TEXT NOT NULL,
			profile_name TEXT NOT NULL,
			relative_path TEXT NOT NULL,
			source_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			deployed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (game_id, profile_name, relative_path)
		)
	`)
	return err
}

func migrateV8(ctx context.Context, d migrationExec) error {
	// Add manual_download column to track mods that require manual download
	// (e.g., CurseForge mods with API restrictions)
	// Default 0 = false (can be auto-downloaded)
	_, err := d.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN manual_download INTEGER DEFAULT 0`)
	return err
}

func migrateV9(ctx context.Context, d migrationExec) error {
	// Add metadata columns for expanded mod information
	statements := []string{
		`ALTER TABLE installed_mods ADD COLUMN summary TEXT DEFAULT ''`,
		`ALTER TABLE installed_mods ADD COLUMN source_url TEXT DEFAULT ''`,
	}
	for _, stmt := range statements {
		if _, err := d.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("executing %q: %w", stmt, err)
		}
	}
	return nil
}

func migrateV10(ctx context.Context, d migrationExec) error {
	_, err := d.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN previous_file_ids TEXT DEFAULT '[]'`)
	return err
}

// migrateV11 drops mod_cache, created in v1 and never read or written. The cache
// is keyed entirely by directory layout (internal/storage/cache), so a DB mirror
// would only add a way for the two to disagree; the metadata that turned out to
// matter was added to installed_mods in v9 instead.
func migrateV11(ctx context.Context, d migrationExec) error {
	_, err := d.ExecContext(ctx, `DROP TABLE IF EXISTS mod_cache`)
	return err
}

func migrateV12(ctx context.Context, d migrationExec) error {
	// #221: per-mod pak-to-exmod conversion opt-out. Default 1 = convert
	// (paks join the merged pak); 0 = deploy raw. Deliberately excluded
	// from SaveInstalledMod's upsert so reinstall preserves the user's choice.
	_, err := d.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN convert_paks INTEGER DEFAULT 1`)
	return err
}

// migrateV13 gives auth_tokens a created_at, so a status surface can say how
// long a credential has been held rather than only when it was last written
// (#79 - the encrypted table shows presence and age instead of the key).
// SQLite cannot default an added column to CURRENT_TIMESTAMP, so it is added
// nullable and backfilled from updated_at, which for a row that was never
// re-logged-in is the same instant.
func migrateV13(ctx context.Context, d migrationExec) error {
	if _, err := d.ExecContext(ctx, `ALTER TABLE auth_tokens ADD COLUMN created_at DATETIME`); err != nil {
		return err
	}
	_, err := d.ExecContext(ctx, `UPDATE auth_tokens SET created_at = updated_at WHERE created_at IS NULL`)
	return err
}

// migrateV14 adds db_meta, a one-row-per-key store for facts about the
// database itself rather than about mods. Its first and so far only key is
// #79's "token_scrub_pending": a durable record that the pre-encryption
// plaintext has NOT yet been removed from the files on disk.
//
// It has to be durable, and it has to live outside auth_tokens. The scrub
// (VACUUM + WAL checkpoint) cannot run inside the transaction that writes
// the envelopes — VACUUM cannot run in a transaction at all — so the rows
// are already sealed by the time it starts. Deriving "there is scrubbing to
// do" from the rows therefore loses the obligation the moment the first
// attempt fails: every later open sees a fully encrypted table and skips
// work that never happened. The marker is written in the SAME transaction
// as the envelopes and deleted only once both scrub steps have proved they
// completed, so the obligation survives a crash, a contended run, and a
// process that is killed mid-scrub.
func migrateV14(ctx context.Context, d migrationExec) error {
	_, err := d.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS db_meta (
			key TEXT PRIMARY KEY,
			value TEXT
		)
	`)
	return err
}

// migrateV15 adds #269's two external-mod columns: external marks a mod lmm
// TRACKS but never deploys (a Steam Workshop item, whose files the Steam
// client owns where they sit), and external_path records the directory that
// agent owns.
//
// Both are written by SaveInstalledMod's upsert, unlike convert_paks: they
// are facts about WHAT the mod is rather than a user preference, so a
// re-adopt must be able to move a mod's recorded path when Steam moved the
// library. Existing rows default to 0/” - every mod installed before this
// migration is an ordinary managed one.
func migrateV15(ctx context.Context, d migrationExec) error {
	if _, err := d.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN external INTEGER DEFAULT 0`); err != nil {
		return err
	}
	_, err := d.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN external_path TEXT DEFAULT ''`)
	return err
}

// migrateV16 persists domain.Mod.UpdatedAt - when the SOURCE last published
// a revision of the mod, as distinct from installed_at (when lmm recorded
// it).
//
// It was previously fetched live and dropped on save, which was harmless
// while every version was a readable string. #269 made it load-bearing: a
// Steam Workshop item's version IS a 19-digit content id, and the approved
// design says no human-facing surface prints one - `lmm list`, the update
// summary and the web UI's rows show the revision DATE instead. That date
// has to survive a round trip through the database to be shown by a
// listing, which reads nothing else.
//
// NULL for every existing row, which decodes to the zero time - exactly
// what those rows carried in memory before this column existed.
func migrateV16(ctx context.Context, d migrationExec) error {
	_, err := d.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN updated_at DATETIME`)
	return err
}

// migrateV17 records #431's one-time profile-document backfill as OWED -
// under MetaProfileDisabledBackfill, which core discharges - when this
// database, written by an lmm that predates the profile document's
// `disabled:` marker, holds a row the backfill might act on: a managed row
// that says both enabled = 0 and deployed = 0. A fresh database (no rows)
// never owes it, and neither does one whose only disabled rows are ones a
// profile switch left at (0, 1) or external Workshop items (#269).
//
// Why a migration and not a check at open. The evidence the backfill reads
// is the rows themselves, and the new binary's own flows write the same
// flag values for other reasons - its profile switch clears deployed on
// every mod it switches away from. So the obligation has to be fixed before
// any of those flows can run, and the one step that runs before all of them,
// exactly once per database, is this. Deciding it later from whatever the
// rows look like by then would misread them.
//
// This predicate is deliberately a SUPERSET of the one core applies (which
// adds "under the game's single explicitly-default profile"): it only has
// to be true whenever there could be work.
//
// It also drops MetaProfileDisabledBackfillLegacy, which only a database a
// fix-round-1 development build touched can hold.
func migrateV17(ctx context.Context, d migrationExec) error {
	if _, err := d.ExecContext(ctx, `DELETE FROM db_meta WHERE key = ?`, MetaProfileDisabledBackfillLegacy); err != nil {
		return err
	}
	_, err := d.ExecContext(ctx, `
		INSERT OR IGNORE INTO db_meta (key, value)
		SELECT ?, ?
		WHERE EXISTS (
			SELECT 1 FROM installed_mods
			WHERE enabled = 0 AND deployed = 0 AND COALESCE(external, 0) = 0
		)
	`, MetaProfileDisabledBackfill, time.Now().UTC().Format(time.RFC3339))
	return err
}

// migrateV18 gives deployed_files what a removal needs to tell lmm's file
// from the user's, and where the file is.
//
// checksum (hex SHA-256), size, mtime and ctime (both Unix nanoseconds)
// fingerprint the content a copy or hardlink deployment wrote (#466): under
// those methods the deployed path is a regular file, so without them a file
// the user replaced looks exactly like lmm's own and a purge deleted it. A
// symlink deployment leaves them NULL - its link target is its identity.
// Size, mtime and ctime together are the cheap pre-check before hashing;
// ctime is there because a user can copy a size and an mtime across, but
// cannot set a ctime.
//
// mod_path is the absolute mod_path the row's relative_path was deployed
// under (#451), so a mod_path changed behind lmm's back (a games.yaml hand
// edit) is detected rather than silently stranding the files.
//
// Every existing row keeps NULL in all four: nothing is backfilled. A
// NULL fingerprint is reported as unverified and removed as before; a NULL
// mod_path is taken to be the game's current one, as it always was. The
// next deploy of the path fills them in.
//
// Each column is added only when it is missing, so a schema_migrations
// table that lost its record of v18 re-runs it harmlessly.
func migrateV18(ctx context.Context, d migrationExec) error {
	for _, col := range []struct{ name, decl string }{
		{"checksum", "TEXT"},
		{"size", "INTEGER"},
		{"mtime", "INTEGER"},
		{"ctime", "INTEGER"},
		{"mod_path", "TEXT"},
	} {
		var n int
		if err := d.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_table_info('deployed_files') WHERE name = ?`, col.name).Scan(&n); err != nil {
			return fmt.Errorf("inspecting deployed_files: %w", err)
		}
		if n > 0 {
			continue
		}
		if _, err := d.ExecContext(ctx, "ALTER TABLE deployed_files ADD COLUMN "+col.name+" "+col.decl); err != nil {
			return fmt.Errorf("adding deployed_files.%s: %w", col.name, err)
		}
	}
	return nil
}

// migrateV19 rewrites installed_mods.installed_at and updated_at into
// storedTimeLayout (#515). Until now SaveInstalledMod handed the driver a bare
// time.Time, which it stored as time.Time.String(): local-zone text with the
// monotonic reading attached ("2026-10-01 13:30:57.086694056 -0400 EDT
// m=+1.598230846"). That text sorts by wall clock in whatever zone wrote it,
// so ORDER BY installed_at misordered rows across zones and DST, and the
// "m=" half is process uptime that has no meaning once stored.
//
// Each value is parsed (parseStoredTime takes the String() form with or
// without its suffix, the driver's formats and CURRENT_TIMESTAMP's) and
// stored back as UTC. A value that is already in the new form is rewritten
// to itself, so a re-run is harmless. A value that cannot be parsed is left
// exactly as it was and logged - never dropped, never zeroed. Reading it
// then fails, naming the column and the text, as an unreadable row always
// has.
//
// The other DATETIME columns (deployed_files.deployed_at, auth_tokens.
// created_at/updated_at, schema_migrations.applied_at) are filled by SQLite's
// CURRENT_TIMESTAMP, which is already UTC and fixed-width, so they stay.
func (d *DB) migrateV19(ctx context.Context, q migrationExec) error {
	// CAST drops the declared DATETIME type, so the driver returns the stored
	// text instead of a time.Time it has already parsed (and, for the junk
	// this migration must survive, failed to).
	rows, err := q.QueryContext(ctx, `
		SELECT id, CAST(installed_at AS TEXT), CAST(updated_at AS TEXT)
		FROM installed_mods
	`)
	if err != nil {
		return fmt.Errorf("reading installed_mods timestamps: %w", err)
	}
	type rewrite struct {
		id                 int64
		installed, updated *string
	}
	var todo []rewrite
	for rows.Next() {
		var id int64
		var installed, updated *string
		if err := rows.Scan(&id, &installed, &updated); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scanning installed_mods timestamps: %w", err)
		}
		next := rewrite{id: id}
		var changed bool
		for _, c := range []struct {
			col  string
			from *string
			to   **string
		}{{"installed_at", installed, &next.installed}, {"updated_at", updated, &next.updated}} {
			if c.from == nil {
				continue
			}
			t, ok := parseStoredTime(*c.from)
			if !ok {
				d.log.Warn("leaving an unparseable timestamp as it was", "table", "installed_mods", "id", id, "column", c.col, "value", *c.from)
				continue
			}
			if text := formatTime(t); text != *c.from {
				*c.to = &text
				changed = true
			}
		}
		if changed {
			todo = append(todo, next)
		}
	}
	rowsErr := rows.Err()
	if err := rows.Close(); err != nil {
		return fmt.Errorf("closing installed_mods timestamps: %w", err)
	}
	if rowsErr != nil {
		return rowsErr
	}

	// The reader is closed first: the migration holds one connection, and a
	// second statement cannot run on it beside an open cursor.
	for _, r := range todo {
		if _, err := q.ExecContext(ctx, `
			UPDATE installed_mods
			SET installed_at = COALESCE(?, installed_at), updated_at = COALESCE(?, updated_at)
			WHERE id = ?
		`, r.installed, r.updated, r.id); err != nil {
			return fmt.Errorf("rewriting installed_mods timestamps: %w", err)
		}
	}
	return nil
}

// migrateV20 adds installed_mods.skipped_version (#542): the pending update
// the user chose to skip without pinning the mod. NULL skips nothing. Like
// update_policy and convert_paks it is a user setting, so SaveInstalledMod's
// upsert never writes it; SetModSkippedVersion does, and ApplyModUpdate
// clears it.
//
// The column is added only when it is missing, so a schema whose recorded
// version was rolled back (the timestamp migration's own tests re-run every
// migration from 19 on) re-applies this cleanly.
func migrateV20(ctx context.Context, q migrationExec) error {
	var have int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('installed_mods') WHERE name = 'skipped_version'`).Scan(&have); err != nil {
		return fmt.Errorf("inspecting installed_mods: %w", err)
	}
	if have > 0 {
		return nil
	}
	_, err := q.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN skipped_version TEXT`)
	return err
}

// migrateV21 adds manual_only_mods (#543): the mods a source will not serve
// through its API (source.ErrManualDownload, or the source's own
// classification - CurseForge's allowModDistribution), so they can only be
// updated from a hand-downloaded file.
//
// A table of its own, not an installed_mods column: the fact is about the
// source's mod, not one profile's row of it, and it has to exist before any
// row does - an install the source refused saves nothing, and the from-file
// install that follows must still know. Keyed by game as well, because a
// NexusMods mod id is only unique within its game.
func migrateV21(ctx context.Context, d migrationExec) error {
	_, err := d.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS manual_only_mods (
			game_id TEXT NOT NULL,
			source_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			recorded_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (game_id, source_id, mod_id)
		)
	`)
	return err
}

// migrateV22 adds installed_mods.category_name (#592): the source's
// human-readable category for the mod, recorded on install and update and
// backfilled by the update check, so a mod list can group by category with
// no network read. NULL until a fetch records one. Guarded like
// migrateV20, so a database that already has the column is left alone.
func migrateV22(ctx context.Context, q migrationExec) error {
	var have int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('installed_mods') WHERE name = 'category_name'`).Scan(&have); err != nil {
		return fmt.Errorf("inspecting installed_mods: %w", err)
	}
	if have > 0 {
		return nil
	}
	_, err := q.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN category_name TEXT`)
	return err
}

// migrateV23 adds installed_mods.last_updated_at (#596): when lmm last
// changed the row's installed version, as distinct from installed_at (when
// the row was first written, which the upsert never moves) and updated_at
// (when the source published the version). Every existing row is
// backfilled from installed_at - nothing is known about an earlier change,
// and "updated when installed" keeps Updated >= Installed for every row.
//
// Guarded like migrateV20, and the backfill touches only NULLs, so the
// timestamp migration's tests (which re-run every migration from 19 on)
// re-apply it cleanly.
func migrateV23(ctx context.Context, q migrationExec) error {
	var have int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('installed_mods') WHERE name = 'last_updated_at'`).Scan(&have); err != nil {
		return fmt.Errorf("inspecting installed_mods: %w", err)
	}
	if have == 0 {
		if _, err := q.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN last_updated_at DATETIME`); err != nil {
			return err
		}
	}
	_, err := q.ExecContext(ctx, `UPDATE installed_mods SET last_updated_at = installed_at WHERE last_updated_at IS NULL`)
	return err
}

// migrateV24 adds installed_mods.variant and previous_variant (#614): which
// tree of the row's version (and of its previous_version) the row installed,
// when the tree depends on more than the source file - FOMOD installer
// choices first. It is the cache key's Variant, a separate component that
// is never part of the version string. ” is the plain tree, which every
// existing row is, so the columns default to it. Guarded like migrateV20.
func migrateV24(ctx context.Context, q migrationExec) error {
	for _, col := range []string{"variant", "previous_variant"} {
		var have int
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('installed_mods') WHERE name = ?`, col).Scan(&have); err != nil {
			return fmt.Errorf("inspecting installed_mods: %w", err)
		}
		if have > 0 {
			continue
		}
		if _, err := q.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN `+col+` TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	return nil
}

// migrateV25 adds installed_mods.previous_fomod (#614): the FOMOD
// installer choices previous_version was installed with, as JSON, so a
// rollback restores them to the profile with the version and its variant.
// ” is none, which every existing row has. Guarded like migrateV20.
func migrateV25(ctx context.Context, q migrationExec) error {
	var have int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('installed_mods') WHERE name = 'previous_fomod'`).Scan(&have); err != nil {
		return fmt.Errorf("inspecting installed_mods: %w", err)
	}
	if have > 0 {
		return nil
	}
	_, err := q.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN previous_fomod TEXT NOT NULL DEFAULT ''`)
	return err
}

// migrateV26 adds deployed_files.root (#629): which of the game's two
// directories relative_path is relative to - 'mod_path', which every row
// before it is, or 'install_path', a file a game adapter routes to the game
// root (a script extender's loader, an ENB's d3d11.dll). The root joins the
// primary key, because a game-root "textures/a.dds" (an ENB preset's) and a
// mod_path "textures/a.dds" are two different files.
//
// The column CHECKs its two values, so no writer can store a root a reader
// would have to guess at (readers refuse an unknown one too).
//
// SQLite cannot change a primary key in place, so the table is rebuilt:
// created beside the old one, filled from it with every row's root
// 'mod_path', and renamed over it. The mod_path column keeps its #451
// meaning for both roots - the game's mod_path when the row was deployed -
// so a row's generation is judged the same way whichever root it is under.
// Guarded like migrateV20: a table that already has the column is left
// alone.
func migrateV26(ctx context.Context, q migrationExec) error {
	var have int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('deployed_files') WHERE name = 'root'`).Scan(&have); err != nil {
		return fmt.Errorf("inspecting deployed_files: %w", err)
	}
	if have > 0 {
		return nil
	}
	for _, stmt := range []string{
		`CREATE TABLE deployed_files_v26 (
			game_id TEXT NOT NULL,
			profile_name TEXT NOT NULL,
			root TEXT NOT NULL DEFAULT 'mod_path' CHECK (root IN ('mod_path', 'install_path')),
			relative_path TEXT NOT NULL,
			source_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			deployed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			checksum TEXT,
			size INTEGER,
			mtime INTEGER,
			ctime INTEGER,
			mod_path TEXT,
			PRIMARY KEY (game_id, profile_name, root, relative_path)
		)`,
		`INSERT INTO deployed_files_v26
			(game_id, profile_name, root, relative_path, source_id, mod_id, deployed_at, checksum, size, mtime, ctime, mod_path)
		SELECT game_id, profile_name, 'mod_path', relative_path, source_id, mod_id, deployed_at, checksum, size, mtime, ctime, mod_path
		FROM deployed_files`,
		`DROP TABLE deployed_files`,
		`ALTER TABLE deployed_files_v26 RENAME TO deployed_files`,
	} {
		if _, err := q.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("adding deployed_files.root: %w", err)
		}
	}
	return nil
}

// migrateV27 adds installed_mods.mod_type (#607): the row's copy of its
// profile reference's STATED mod type (a NexusMods collection's Vortex
// details.type, "dinput" for a script extender), which every deploy of the
// row routes by (adapter.RootForModType). ” is the game's default, per-file
// routing, which every existing row is, so the column defaults to it.
// Guarded like migrateV24.
func migrateV27(ctx context.Context, q migrationExec) error {
	var have int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('installed_mods') WHERE name = 'mod_type'`).Scan(&have); err != nil {
		return fmt.Errorf("inspecting installed_mods: %w", err)
	}
	if have > 0 {
		return nil
	}
	_, err := q.ExecContext(ctx, `ALTER TABLE installed_mods ADD COLUMN mod_type TEXT NOT NULL DEFAULT ''`)
	return err
}

// migrateV28 widens deployed_files.root's CHECK to the third root, 'prefix'
// (#636): a file deployed into the game's Wine/Proton prefix user
// directory (Baldur's Gate 3's .pak mods, under AppData/Local), relative to
// it. SQLite cannot alter a CHECK in place, so the table is rebuilt as
// migrateV26 built it, every row and column copied as it is. Guarded: a
// table whose CHECK already names 'prefix' is left alone.
func migrateV28(ctx context.Context, q migrationExec) error {
	var ddl string
	if err := q.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'deployed_files'`).Scan(&ddl); err != nil {
		return fmt.Errorf("inspecting deployed_files: %w", err)
	}
	if strings.Contains(ddl, "'prefix'") {
		return nil
	}
	for _, stmt := range []string{
		`CREATE TABLE deployed_files_v28 (
			game_id TEXT NOT NULL,
			profile_name TEXT NOT NULL,
			root TEXT NOT NULL DEFAULT 'mod_path' CHECK (root IN ('mod_path', 'install_path', 'prefix')),
			relative_path TEXT NOT NULL,
			source_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			deployed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			checksum TEXT,
			size INTEGER,
			mtime INTEGER,
			ctime INTEGER,
			mod_path TEXT,
			PRIMARY KEY (game_id, profile_name, root, relative_path)
		)`,
		`INSERT INTO deployed_files_v28
			(game_id, profile_name, root, relative_path, source_id, mod_id, deployed_at, checksum, size, mtime, ctime, mod_path)
		SELECT game_id, profile_name, root, relative_path, source_id, mod_id, deployed_at, checksum, size, mtime, ctime, mod_path
		FROM deployed_files`,
		`DROP TABLE deployed_files`,
		`ALTER TABLE deployed_files_v28 RENAME TO deployed_files`,
	} {
		if _, err := q.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("widening deployed_files.root: %w", err)
		}
	}
	return nil
}

// migrateV29 adds mod_checks (#672): per installed mod, what lmm last
// learned from its source - kind 'update', the update check's answer (the
// update found as JSON, or ” for up to date), and kind 'version', that
// verify confirmed the recorded version against the source's file list -
// with the installed version and file IDs the answer is about and when it
// was confirmed. A source that can say which mods changed since a given
// time (source.ChangeTracker) then answers an unchanged mod from here
// rather than fetching its file list again.
//
// A cache: a missing or stale row only costs that fetch. Keyed like
// installed_mods, removed with its row and renamed with it (a profile
// rename moves its records; a relink forgets them, RelinkInstalledMod), so
// an uninstalled mod leaves nothing behind; an answer about another
// installed version or file set is never used (core compares Version and
// FileIDs), nor one recorded by another logic_version of core's
// comparison (#672 review).
func migrateV29(ctx context.Context, d migrationExec) error {
	_, err := d.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS mod_checks (
			kind TEXT NOT NULL CHECK (kind IN ('update', 'version')),
			source_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			game_id TEXT NOT NULL,
			profile_name TEXT NOT NULL,
			installed_version TEXT NOT NULL,
			installed_file_ids TEXT NOT NULL,
			checked_at DATETIME NOT NULL,
			result TEXT NOT NULL DEFAULT '',
			logic_version INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (kind, source_id, mod_id, game_id, profile_name),
			FOREIGN KEY (source_id, mod_id, game_id, profile_name)
				REFERENCES installed_mods(source_id, mod_id, game_id, profile_name)
				ON DELETE CASCADE ON UPDATE CASCADE
		)
	`)
	return err
}

// migrateV30 adds mod_file_lists (#676): the last file list each source
// gave for a mod - per source, game and mod, not per profile, since the
// list is the source's - as the JSON of []domain.DownloadableFile, with
// the time it was fetched and the time the source last vouched it
// unchanged (checked_at, moved forward by a source.ChangeTracker). Any
// flow that asks core for a mod's files is answered from it while the
// source vouches for it (core/mod_file_lists.go).
//
// A cache: a missing, unreadable or unvouched list only costs a fetch.
// format is the version of the JSON's shape; a core that writes another
// ignores every older row. Bounded by PruneModFileLists, not by a foreign
// key: an install plan lists a mod no profile has yet.
func migrateV30(ctx context.Context, d migrationExec) error {
	_, err := d.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS mod_file_lists (
			source_id TEXT NOT NULL,
			game_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			files TEXT NOT NULL,
			fetched_at DATETIME NOT NULL,
			checked_at DATETIME NOT NULL,
			format INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (source_id, game_id, mod_id)
		)
	`)
	return err
}

// migrateV31 indexes deployed_files by path (#677): game, root and
// relative path, then profile. Every deployed-file judgement - a deploy's,
// a purge's, verify's deployed-content pass - looks up one path's records
// in a game, every profile's (DeployedFileStates), and the primary key
// leads with profile_name, so such a lookup could use only its game_id
// prefix and scanned the game's every row: a pass over a game's 23k paths
// spent about 40 seconds in it. profile_name last also gives the lookup's
// ORDER BY, which is what makes the planner choose this index without
// ANALYZE; a three-column index lost to the primary key's free ordering.
func migrateV31(ctx context.Context, d migrationExec) error {
	_, err := d.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS idx_deployed_files_path
		ON deployed_files (game_id, root, relative_path, profile_name)
	`)
	return err
}

// migrateV32 adds "managed by another program" (#684): installed_mods'
// managed_elsewhere flag and managed_by note, and managed_elsewhere_files,
// where a mod's deployed_files rows wait while another program manages
// its files.
//
// A managed-elsewhere row is also external (installed_mods.external, #269):
// every flow that already leaves a Steam Workshop item's files alone leaves
// these alone the same way. Its deployed_files rows move out of
// deployed_files for as long as the state lasts, so no flow that walks the
// ledger - a purge, a convergence, verify's deployed-content pass - can
// claim, judge or remove those files; turning the state off moves them
// back. The table keeps deployed_files' columns, and a foreign key to the
// installed row, so an uninstall, a profile rename or a relink carries or
// drops them with it. Its key includes the mod: two mods another program
// manages can both have had the same path, and each keeps its record.
//
// The state is per game (#684 review): every profile's row of the mod
// carries it, because the files it names are the game directory's, shared
// by every profile.
func migrateV32(ctx context.Context, d migrationExec) error {
	for _, col := range []struct{ name, decl string }{
		{"managed_elsewhere", "INTEGER NOT NULL DEFAULT 0"},
		{"managed_by", "TEXT NOT NULL DEFAULT ''"},
	} {
		var n int
		if err := d.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_table_info('installed_mods') WHERE name = ?`, col.name).Scan(&n); err != nil {
			return fmt.Errorf("inspecting installed_mods: %w", err)
		}
		if n > 0 {
			continue
		}
		if _, err := d.ExecContext(ctx, "ALTER TABLE installed_mods ADD COLUMN "+col.name+" "+col.decl); err != nil {
			return fmt.Errorf("adding installed_mods.%s: %w", col.name, err)
		}
	}
	_, err := d.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS managed_elsewhere_files (
			game_id TEXT NOT NULL,
			profile_name TEXT NOT NULL,
			root TEXT NOT NULL DEFAULT 'mod_path' CHECK (root IN ('mod_path', 'install_path', 'prefix')),
			relative_path TEXT NOT NULL,
			source_id TEXT NOT NULL,
			mod_id TEXT NOT NULL,
			deployed_at DATETIME,
			checksum TEXT,
			size INTEGER,
			mtime INTEGER,
			ctime INTEGER,
			mod_path TEXT,
			PRIMARY KEY (game_id, profile_name, root, relative_path, source_id, mod_id),
			FOREIGN KEY (source_id, mod_id, game_id, profile_name)
				REFERENCES installed_mods(source_id, mod_id, game_id, profile_name)
				ON DELETE CASCADE ON UPDATE CASCADE
		)
	`)
	return err
}

// migrateV33 adds the deploy-time baseline (#689): dir_baselines, one row
// per directory of a game's deployed tree that lmm has deployed into, and
// dir_baseline_entries, one row per name that directory held before lmm
// first wrote into it. A name not among them appeared after lmm started
// deploying there, so it is not the game's own - what lets a fresh install
// tell a mod's leftovers from the game's files.
//
// Game-wide, not per profile: the deployed tree is the game's, shared by
// every profile. The path is absolute, as the directory was when the
// baseline was taken: a game whose mod_path moves gets new baselines at
// its next deploy rather than another directory's. dev and ino are the
// directory's identity when it was taken, so a directory removed and made
// again outside lmm is never judged by its predecessor's baseline. late
// marks a baseline taken where lmm had deployed before the record existed
// (whatever was there then, old leftovers included, counts as the game's);
// created marks a directory lmm itself made on the way to a file, and
// creator_source/creator_mod name the mod whose deploy made it (#689 review
// A1: only such a directory's leftovers can be that mod's by baseline).
// The trigger takes the creator away when the mod's last installed row in
// the game goes, by whichever flow: a directory whose creator is gone is
// nobody's. shared marks a created directory another mod has deployed
// under, in any profile of any game reaching it (#689 re-review): never
// cleared, so a folder once shared is never one mod's by baseline again.
//
// One row per name rather than a blob, so a Data/ of ten thousand entries
// is written once and read with one query. The entries go with their
// directory by foreign key.
func migrateV33(ctx context.Context, d migrationExec) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS dir_baselines (
			game_id TEXT NOT NULL,
			path TEXT NOT NULL,
			taken_at DATETIME NOT NULL,
			late INTEGER NOT NULL DEFAULT 0,
			created INTEGER NOT NULL DEFAULT 0,
			dev INTEGER NOT NULL DEFAULT 0,
			ino INTEGER NOT NULL DEFAULT 0,
			creator_source TEXT NOT NULL DEFAULT '',
			creator_mod TEXT NOT NULL DEFAULT '',
			shared INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (game_id, path)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_dir_baselines_creator ON dir_baselines(game_id, creator_source, creator_mod)`,
		`CREATE INDEX IF NOT EXISTS idx_dir_baselines_identity ON dir_baselines(dev, ino)`,
		`CREATE TRIGGER IF NOT EXISTS dir_baselines_creator_gone
			AFTER DELETE ON installed_mods
			WHEN NOT EXISTS (SELECT 1 FROM installed_mods
				WHERE game_id = OLD.game_id AND source_id = OLD.source_id AND mod_id = OLD.mod_id)
			BEGIN
				UPDATE dir_baselines SET creator_source = '', creator_mod = ''
				WHERE game_id = OLD.game_id AND creator_source = OLD.source_id AND creator_mod = OLD.mod_id;
			END`,
		`CREATE TABLE IF NOT EXISTS dir_baseline_entries (
			game_id TEXT NOT NULL,
			path TEXT NOT NULL,
			name TEXT NOT NULL,
			PRIMARY KEY (game_id, path, name),
			FOREIGN KEY (game_id, path) REFERENCES dir_baselines(game_id, path)
				ON DELETE CASCADE ON UPDATE CASCADE
		)`,
	} {
		if _, err := d.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("adding the directory baselines: %w", err)
		}
	}
	return nil
}

// migrateV34 indexes deployed_files by mod (#705): every deploy of a mod
// reads the mod's records, its own profile's and each other one's, and a
// switch reads two profiles' for every mod they share. The primary key
// leads with the profile, so each of those reads scanned all of that
// profile's rows.
func migrateV34(ctx context.Context, d migrationExec) error {
	_, err := d.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS idx_deployed_files_mod
		ON deployed_files (game_id, source_id, mod_id, profile_name)
	`)
	return err
}
