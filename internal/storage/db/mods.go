package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// updatedAtValue is the value bound for the updated_at column: NULL rather
// than a zero time for a mod whose source never told lmm when it was last
// published, so an unknown date reads back as unknown rather than as the
// year 1.
func updatedAtValue(mod *domain.InstalledMod) any {
	if mod.UpdatedAt.IsZero() {
		return nil
	}
	return formatTime(mod.UpdatedAt)
}

// decodeModTimes reads the installed_at and updated_at text of one row (both
// selected CAST AS TEXT, so the driver does not guess a type), accepting every
// form the columns have held. A NULL installed_at or text that is none of
// those forms is an error, as it was when the driver did the scan: a damaged
// row must not read as a mod that merely has no date (#236). A NULL updated_at
// is the zero time, which is what "the source never said" means.
func decodeModTimes(installedAt, updatedAt *string) (installed, updated time.Time, err error) {
	if installedAt == nil {
		return time.Time{}, time.Time{}, errors.New("installed_at is NULL")
	}
	var ok bool
	if installed, ok = parseStoredTime(*installedAt); !ok {
		return time.Time{}, time.Time{}, fmt.Errorf("installed_at %q is not a recognised time", *installedAt)
	}
	if updatedAt != nil {
		if updated, ok = parseStoredTime(*updatedAt); !ok {
			return time.Time{}, time.Time{}, fmt.Errorf("updated_at %q is not a recognised time", *updatedAt)
		}
	}
	return installed, updated, nil
}

// decodeLastUpdated reads last_updated_at (#596). migrateV23 backfills
// every row, but an older lmm still writing to the database inserts rows
// without it, and a NULL there means the same thing the backfill does:
// nothing has changed the version since the row was installed.
func decodeLastUpdated(lastUpdated *string, installed time.Time) (time.Time, error) {
	if lastUpdated == nil {
		return installed, nil
	}
	t, ok := parseStoredTime(*lastUpdated)
	if !ok {
		return time.Time{}, fmt.Errorf("last_updated_at %q is not a recognised time", *lastUpdated)
	}
	return t, nil
}

// categoryNameValue is the value bound for category_name (#592): NULL for a
// mod with no category name, which the upsert reads as "keep the stored
// one" (see SaveInstalledMod).
func categoryNameValue(mod *domain.InstalledMod) any {
	if mod.CategoryName == "" {
		return nil
	}
	return mod.CategoryName
}

func encodeFileIDs(fileIDs []string) (string, error) {
	if len(fileIDs) == 0 {
		return "[]", nil
	}
	data, err := json.Marshal(fileIDs)
	if err != nil {
		return "", fmt.Errorf("encoding file IDs: %w", err)
	}
	return string(data), nil
}

func decodeFileIDs(raw *string) ([]string, error) {
	if raw == nil || *raw == "" {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(*raw), &out); err != nil {
		return nil, fmt.Errorf("decoding file IDs: %w", err)
	}
	return out, nil
}

// SaveInstalledMod inserts or updates an installed mod record.
// The mod upsert and file ID replacement are performed atomically within a transaction.
// On update of an existing record, the existing update_policy is preserved:
// callers always pass the default policy, so honoring it here would silently
// reset a user-set --pin/--auto policy on reinstall. Policy changes go through
// UpdateModPolicy. A first-time insert still uses the policy passed in.
// Similarly, convert_paks is never written here - the schema default covers first
// insert, and SetModConvertPaks is the only writer, so reinstall can't reset it.
// skipped_version (#542) is likewise never written here: SetModSkippedVersion
// sets it and ApplyModUpdate clears it.
// category_name (#592) is written from mod.CategoryName, but an empty one
// keeps the stored name: a save from metadata that carries no category (an
// archive import, a from-file update, a source that has none) must not
// erase what an earlier fetch recorded.
func (d *DB) SaveInstalledMod(ctx context.Context, mod *domain.InstalledMod) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op
	if err := d.saveInstalledModTx(ctx, tx, mod); err != nil {
		return err
	}
	return tx.Commit()
}

// saveInstalledModTx is SaveInstalledMod inside the caller's transaction.
func (d *DB) saveInstalledModTx(ctx context.Context, tx *sql.Tx, mod *domain.InstalledMod) error {
	var prevVersion *string
	if mod.PreviousVersion != "" {
		prevVersion = &mod.PreviousVersion
	}
	prevFileIDs, err := encodeFileIDs(mod.PreviousFileIDs)
	if err != nil {
		return err
	}
	prevFomod, err := encodeFomod(mod.PreviousFomodRecord())
	if err != nil {
		return err
	}

	// The manual_download column holds mod.AdoptedInPlace: it keeps its
	// historical name so an older lmm can still read the database (#516).
	// One stamp serves installed_at and last_updated_at, so a new row's
	// Updated is exactly its Installed; on conflict installed_at is kept
	// and last_updated_at moves only with the version (#596). SQLite
	// evaluates every SET expression against the row as it was, so the
	// CASE sees the old version even though version is assigned above it.
	now := formatTime(d.clock())
	_, err = tx.ExecContext(ctx, `
		INSERT INTO installed_mods (source_id, mod_id, game_id, profile_name, name, version, author, update_policy, enabled, deployed, installed_at, previous_version, previous_file_ids, link_method, manual_download, summary, source_url, external, external_path, updated_at, category_name, last_updated_at, variant, previous_variant, previous_fomod, mod_type, managed_elsewhere, managed_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_id, mod_id, game_id, profile_name) DO UPDATE SET
			name = excluded.name,
			version = excluded.version,
			author = excluded.author,
			enabled = excluded.enabled,
			deployed = excluded.deployed,
			previous_version = excluded.previous_version,
			previous_file_ids = excluded.previous_file_ids,
			link_method = excluded.link_method,
			manual_download = excluded.manual_download,
			summary = excluded.summary,
			source_url = excluded.source_url,
			-- #684: only SetModManagedElsewhere/ClearModManagedElsewhere
			-- change a row's managed-elsewhere state. A flow re-saving the
			-- row keeps it, and keeps it external while it lasts.
			external = CASE WHEN installed_mods.managed_elsewhere = 1 THEN 1 ELSE excluded.external END,
			external_path = excluded.external_path,
			updated_at = excluded.updated_at,
			category_name = COALESCE(excluded.category_name, installed_mods.category_name),
			last_updated_at = CASE WHEN installed_mods.version IS NOT excluded.version
				THEN excluded.last_updated_at ELSE installed_mods.last_updated_at END,
			variant = excluded.variant,
			previous_variant = excluded.previous_variant,
			previous_fomod = excluded.previous_fomod,
			mod_type = excluded.mod_type
	`, mod.SourceID, mod.ID, mod.GameID, mod.ProfileName, mod.Name, mod.Version, mod.Author, mod.UpdatePolicy, mod.Enabled, mod.Deployed, now, prevVersion, prevFileIDs, mod.LinkMethod, mod.AdoptedInPlace, mod.Summary, mod.SourceURL, mod.External || mod.ManagedElsewhere, mod.ExternalPath, updatedAtValue(mod), categoryNameValue(mod), now, mod.Variant, mod.PreviousVariant, prevFomod, mod.ModType, mod.ManagedElsewhere, mod.ManagedBy)
	if err != nil {
		return fmt.Errorf("saving installed mod: %w", err)
	}

	// Replace file IDs within the same transaction
	return replaceModFileIDsTx(ctx, tx, mod.SourceID, mod.ID, mod.GameID, mod.ProfileName, mod.FileIDs)
}

// RelinkInstalledMod moves one installed identity and its deployment ledger in
// one transaction. The ledger has no foreign key to installed_mods, so a
// delete followed by an insert would otherwise leave its rows orphaned.
func (d *DB) RelinkInstalledMod(ctx context.Context, oldSourceID, oldModID string, mod *domain.InstalledMod) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting relink transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is a no-op

	// #672 review: what lmm last learned about the OLD mod is no answer
	// about the one the row is relinked to. Forgotten before the key moves,
	// so mod_checks' ON UPDATE CASCADE has nothing left to carry over.
	if _, err := tx.ExecContext(ctx, `DELETE FROM mod_checks WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		oldSourceID, oldModID, mod.GameID, mod.ProfileName); err != nil {
		return fmt.Errorf("forgetting the relinked mod's check records: %w", err)
	}

	// installed_mod_files has a foreign key without ON UPDATE CASCADE.
	// Preserve checksums before replacing children during the relink.
	checksums := make(map[string]sql.NullString)
	fileRows, err := tx.QueryContext(ctx, `SELECT file_id, checksum FROM installed_mod_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		oldSourceID, oldModID, mod.GameID, mod.ProfileName)
	if err != nil {
		return fmt.Errorf("reading old file checksums: %w", err)
	}
	for fileRows.Next() {
		var fileID string
		var checksum sql.NullString
		if err := fileRows.Scan(&fileID, &checksum); err != nil {
			_ = fileRows.Close()
			return fmt.Errorf("scanning old file checksum: %w", err)
		}
		checksums[fileID] = checksum
	}
	if err := fileRows.Err(); err != nil {
		_ = fileRows.Close()
		return fmt.Errorf("reading old file checksums: %w", err)
	}
	if err := fileRows.Close(); err != nil {
		return fmt.Errorf("closing old file checksums: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM installed_mod_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		oldSourceID, oldModID, mod.GameID, mod.ProfileName); err != nil {
		return fmt.Errorf("removing old file IDs: %w", err)
	}
	var prevVersion *string
	if mod.PreviousVersion != "" {
		prevVersion = &mod.PreviousVersion
	}
	prevFileIDs, err := encodeFileIDs(mod.PreviousFileIDs)
	if err != nil {
		return err
	}
	relinkPrevFomod, err := encodeFomod(mod.PreviousFomodRecord())
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE installed_mods SET
		source_id = ?, mod_id = ?, name = ?, version = ?, author = ?,
		enabled = ?, deployed = ?, previous_version = ?, previous_file_ids = ?,
		link_method = ?, manual_download = ?, summary = ?, source_url = ?,
		external = ?, external_path = ?, updated_at = ?,
		category_name = COALESCE(?, category_name),
		last_updated_at = CASE WHEN version IS NOT ? THEN ? ELSE last_updated_at END,
		variant = ?, previous_variant = ?, previous_fomod = ?,
		mod_type = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
		mod.SourceID, mod.ID, mod.Name, mod.Version, mod.Author,
		mod.Enabled, mod.Deployed, prevVersion, prevFileIDs,
		mod.LinkMethod, mod.AdoptedInPlace, mod.Summary, mod.SourceURL,
		mod.External, mod.ExternalPath, updatedAtValue(mod), categoryNameValue(mod),
		mod.Version, formatTime(d.clock()), mod.Variant, mod.PreviousVariant, relinkPrevFomod, mod.ModType,
		oldSourceID, oldModID, mod.GameID, mod.ProfileName)
	if err != nil {
		return fmt.Errorf("moving installed mod: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking moved installed mod: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}
	if err := replaceModFileIDsTx(ctx, tx, mod.SourceID, mod.ID, mod.GameID, mod.ProfileName, mod.FileIDs); err != nil {
		return err
	}
	for _, fileID := range mod.FileIDs {
		if checksum, ok := checksums[fileID]; ok && checksum.Valid {
			if _, err := tx.ExecContext(ctx, `UPDATE installed_mod_files SET checksum = ?
				WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ? AND file_id = ?`,
				checksum.String, mod.SourceID, mod.ID, mod.GameID, mod.ProfileName, fileID); err != nil {
				return fmt.Errorf("preserving file checksum: %w", err)
			}
		}
	}
	if oldSourceID != mod.SourceID || oldModID != mod.ID {
		if _, err := tx.ExecContext(ctx, `UPDATE deployed_files SET source_id = ?, mod_id = ?
			WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?`,
			mod.SourceID, mod.ID, oldSourceID, oldModID, mod.GameID, mod.ProfileName); err != nil {
			return fmt.Errorf("moving deployed file records: %w", err)
		}
	}
	return tx.Commit()
}

// GetInstalledMods returns all installed mods for a game/profile combination
func (d *DB) GetInstalledMods(ctx context.Context, gameID, profileName string) (mods []domain.InstalledMod, err error) {
	rows, err := d.QueryContext(ctx, `
		SELECT source_id, mod_id, game_id, profile_name, name, version, author, update_policy, enabled, deployed, CAST(installed_at AS TEXT), previous_version, previous_file_ids, link_method, manual_download, summary, source_url, convert_paks, external, external_path, CAST(updated_at AS TEXT), skipped_version, category_name, CAST(last_updated_at AS TEXT), variant, previous_variant, previous_fomod, mod_type, managed_elsewhere, managed_by
		FROM installed_mods
		WHERE game_id = ? AND profile_name = ?
		ORDER BY installed_at ASC
	`, gameID, profileName)
	if err != nil {
		return nil, fmt.Errorf("querying installed mods: %w", err)
	}

	for rows.Next() {
		var mod domain.InstalledMod
		var prevVersion *string
		var prevFileIDs *string
		var installedAt, updatedAt, skipped, category, lastUpdated *string
		var prevFomodRaw string
		err := rows.Scan(
			&mod.SourceID, &mod.ID, &mod.GameID, &mod.ProfileName,
			&mod.Name, &mod.Version, &mod.Author, &mod.UpdatePolicy,
			&mod.Enabled, &mod.Deployed, &installedAt, &prevVersion, &prevFileIDs, &mod.LinkMethod, &mod.AdoptedInPlace,
			&mod.Summary, &mod.SourceURL, &mod.ConvertPaks, &mod.External, &mod.ExternalPath, &updatedAt, &skipped, &category, &lastUpdated, &mod.Variant, &mod.PreviousVariant, &prevFomodRaw, &mod.ModType, &mod.ManagedElsewhere, &mod.ManagedBy,
		)
		if err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scanning installed mod: %w", err)
		}
		if prevVersion != nil {
			mod.PreviousVersion = *prevVersion
		}
		if skipped != nil {
			mod.SkippedVersion = *skipped
		}
		if category != nil {
			mod.CategoryName = *category
		}
		mod.InstalledAt, mod.UpdatedAt, err = decodeModTimes(installedAt, updatedAt)
		if err == nil {
			mod.LastUpdatedAt, err = decodeLastUpdated(lastUpdated, mod.InstalledAt)
		}
		if err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scanning installed mod: %w", err)
		}
		mod.PreviousFileIDs, err = decodeFileIDs(prevFileIDs)
		if err == nil {
			err = setPreviousFomod(&mod, prevFomodRaw)
		}
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		mod.SanitizeSourceText() // #594: a row stored before ingestion cleaned it
		mods = append(mods, mod)
	}

	rowsErr := rows.Err()
	if cerr := rows.Close(); cerr != nil {
		return nil, fmt.Errorf("closing rows: %w", cerr)
	}
	if rowsErr != nil {
		return nil, rowsErr
	}

	// Batch fetch file IDs for all mods (avoids N+1). The first query's Rows
	// is already closed above: with MaxOpenConns(1) (":memory:"), issuing this
	// second query while the first is still open would deadlock (#271).
	fileIDsByMod, err := d.getModFileIDsBatch(ctx, gameID, profileName)
	if err != nil {
		return nil, fmt.Errorf("getting file IDs: %w", err)
	}
	for i := range mods {
		key := domain.ModKey(mods[i].SourceID, mods[i].ID)
		mods[i].FileIDs = fileIDsByMod[key]
	}

	return mods, nil
}

// GameHasInstalledModsFromSource reports whether gameID has an installed_mods
// row - in ANY profile - whose source_id is sourceID (#468): source-index
// prune's evidence that a game still uses a source, independent of whatever
// games.yaml currently maps it to.
func (d *DB) GameHasInstalledModsFromSource(ctx context.Context, gameID, sourceID string) (bool, error) {
	var exists int
	err := d.QueryRowContext(ctx, `
		SELECT 1 FROM installed_mods WHERE game_id = ? AND source_id = ? LIMIT 1
	`, gameID, sourceID).Scan(&exists)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("checking installed mods for game %s from source %s: %w", gameID, sourceID, err)
	}
	return true, nil
}

// CountGameMods returns how many distinct mods gameID has installed in any
// profile, external (Steam Workshop) mods excepted (#606): the mods whose
// cache entries lmm laid out at ingest, which a later adapter switch leaves
// in the layout they were installed with.
func (d *DB) CountGameMods(ctx context.Context, gameID string) (int, error) {
	var n int
	err := d.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM (
			SELECT DISTINCT source_id, mod_id FROM installed_mods
			WHERE game_id = ? AND COALESCE(external, 0) = 0
		)
	`, gameID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting installed mods for game %s: %w", gameID, err)
	}
	return n, nil
}

// ModVersionRow is one installed row of a mod - in any game and profile -
// and the versions it names: the one it has, and the one it rolls back to.
type ModVersionRow struct {
	GameID          string
	Profile         string
	Version         string
	PreviousVersion string
	// Variant and PreviousVariant are the trees of Version and
	// PreviousVersion (#614): together with the version they name the
	// cache entry, which two rows share only when both match.
	Variant         string
	PreviousVariant string
}

// ModVersionRows returns every installed row of sourceID/modID, in every
// game and profile, ordered by game and profile.
func (d *DB) ModVersionRows(ctx context.Context, sourceID, modID string) (out []ModVersionRow, err error) {
	rows, err := d.QueryContext(ctx, `
		SELECT game_id, profile_name, version, COALESCE(previous_version, ''), variant, previous_variant
		FROM installed_mods
		WHERE source_id = ? AND mod_id = ?
		ORDER BY game_id, profile_name
	`, sourceID, modID)
	if err != nil {
		return nil, fmt.Errorf("querying rows of %s:%s: %w", sourceID, modID, err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	for rows.Next() {
		var row ModVersionRow
		if err := rows.Scan(&row.GameID, &row.Profile, &row.Version, &row.PreviousVersion, &row.Variant, &row.PreviousVariant); err != nil {
			return nil, fmt.Errorf("scanning a row of %s:%s: %w", sourceID, modID, err)
		}
		row.Version = domain.SanitizeLine(row.Version) // #594
		row.PreviousVersion = domain.SanitizeLine(row.PreviousVersion)
		out = append(out, row)
	}
	return out, rows.Err()
}

// InstalledGameIDs returns every game ID an installed row names, sorted -
// configured games and ones games.yaml no longer lists alike (#678: a
// removed game's rows still reference cache entries).
func (d *DB) InstalledGameIDs(ctx context.Context) (out []string, err error) {
	rows, err := d.QueryContext(ctx, `SELECT DISTINCT game_id FROM installed_mods ORDER BY game_id`)
	if err != nil {
		return nil, fmt.Errorf("querying installed games: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning an installed game: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// GameVersionRow is one installed row of a game (#678): the mod it is and
// the versions it names.
type GameVersionRow struct {
	SourceID string
	ModID    string
	// Name is the mod's display name.
	Name string
	ModVersionRow
}

// GameVersionRows returns every installed row of gameID, in every profile,
// ordered by profile, source and mod: the versions the cache prune never
// removes.
func (d *DB) GameVersionRows(ctx context.Context, gameID string) (out []GameVersionRow, err error) {
	rows, err := d.QueryContext(ctx, `
		SELECT source_id, mod_id, name, game_id, profile_name, version, COALESCE(previous_version, ''), variant, previous_variant
		FROM installed_mods
		WHERE game_id = ?
		ORDER BY profile_name, source_id, mod_id
	`, gameID)
	if err != nil {
		return nil, fmt.Errorf("querying the installed rows of %s: %w", gameID, err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	for rows.Next() {
		var row GameVersionRow
		if err := rows.Scan(&row.SourceID, &row.ModID, &row.Name, &row.GameID, &row.Profile, &row.Version, &row.PreviousVersion, &row.Variant, &row.PreviousVariant); err != nil {
			return nil, fmt.Errorf("scanning an installed row of %s: %w", gameID, err)
		}
		row.Version = domain.SanitizeLine(row.Version) // #594
		row.PreviousVersion = domain.SanitizeLine(row.PreviousVersion)
		out = append(out, row)
	}
	return out, rows.Err()
}

// getModFileIDsBatch returns file IDs for all mods in game/profile, keyed by "sourceID:modID"
func (d *DB) getModFileIDsBatch(ctx context.Context, gameID, profileName string) (out map[string][]string, err error) {
	rows, err := d.QueryContext(ctx, `
		SELECT source_id, mod_id, file_id FROM installed_mod_files
		WHERE game_id = ? AND profile_name = ?
		ORDER BY source_id, mod_id
	`, gameID, profileName)
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()

	out = make(map[string][]string)
	for rows.Next() {
		var sourceID, modID, fileID string
		if err := rows.Scan(&sourceID, &modID, &fileID); err != nil {
			return nil, err
		}
		key := domain.ModKey(sourceID, modID)
		out[key] = append(out[key], fileID)
	}
	return out, rows.Err()
}

// DeleteInstalledMod removes an installed mod record
func (d *DB) DeleteInstalledMod(ctx context.Context, sourceID, modID, gameID, profileName string) error {
	result, err := d.ExecContext(ctx, `
		DELETE FROM installed_mods
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("deleting installed mod: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		// A driver error here must not be read as "0 rows affected" -
		// that would misreport a real DB failure as domain.ErrModNotFound.
		return fmt.Errorf("deleting installed mod: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// UpdateModPolicy updates the update policy for an installed mod
func (d *DB) UpdateModPolicy(ctx context.Context, sourceID, modID, gameID, profileName string, policy domain.UpdatePolicy) error {
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods SET update_policy = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, policy, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("updating mod policy: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		// A driver error here must not be read as "0 rows affected" -
		// that would misreport a real DB failure as domain.ErrModNotFound.
		return fmt.Errorf("updating mod policy: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// SetModConvertPaks sets the per-mod pak-conversion flag (#221).
func (d *DB) SetModConvertPaks(ctx context.Context, sourceID, modID, gameID, profileName string, convert bool) error {
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods SET convert_paks = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, convert, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("updating mod convert_paks: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		// A driver error here must not be read as "0 rows affected" -
		// that would misreport a real DB failure as domain.ErrModNotFound.
		return fmt.Errorf("updating mod convert_paks: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// SetModCategoryName records name as sourceID/modID's source category name
// in gameID/profileName (#592) - the update check's backfill, a single
// column write that leaves every other column (version, policy, the skip)
// exactly as it was. An empty name clears it.
func (d *DB) SetModCategoryName(ctx context.Context, sourceID, modID, gameID, profileName, name string) error {
	var value *string
	if name != "" {
		value = &name
	}
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods SET category_name = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, value, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("updating mod category_name: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("updating mod category_name: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}
	return nil
}

// SetModSkippedVersion records version as the pending update the user chose
// to skip (#542); an empty version clears the skip.
func (d *DB) SetModSkippedVersion(ctx context.Context, sourceID, modID, gameID, profileName, version string) error {
	var value *string
	if version != "" {
		value = &version
	}
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods SET skipped_version = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, value, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("updating mod skipped_version: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("updating mod skipped_version: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// ModSkip is one row's skip for SetModSkippedVersions (#667): the mod, and
// the version to skip - empty clears the row's skip.
type ModSkip struct {
	SourceID string
	ModID    string
	Version  string
}

// SetModSkippedVersions writes each of skips onto its row in gameID/
// profileName in one transaction (#667: Skip all, Unskip all). A row that
// does not exist refuses the whole batch with domain.ErrModNotFound, and
// nothing is written.
func (d *DB) SetModSkippedVersions(ctx context.Context, gameID, profileName string, skips []ModSkip) error {
	if len(skips) == 0 {
		return nil
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	for _, skip := range skips {
		var value *string
		if skip.Version != "" {
			value = &skip.Version
		}
		result, err := tx.ExecContext(ctx, `
			UPDATE installed_mods SET skipped_version = ?
			WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
		`, value, skip.SourceID, skip.ModID, gameID, profileName)
		if err != nil {
			return fmt.Errorf("updating mod skipped_version: %w", err)
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("updating mod skipped_version: checking rows affected: %w", err)
		}
		if rows == 0 {
			return fmt.Errorf("%s: %w", domain.ModKey(skip.SourceID, skip.ModID), domain.ErrModNotFound)
		}
	}
	return tx.Commit()
}

// SetModEnabled enables or disables a mod
func (d *DB) SetModEnabled(ctx context.Context, sourceID, modID, gameID, profileName string, enabled bool) error {
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods SET enabled = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, enabled, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("setting mod enabled: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		// A driver error here must not be read as "0 rows affected" -
		// that would misreport a real DB failure as domain.ErrModNotFound.
		return fmt.Errorf("setting mod enabled: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// ProfilesWithFilesOf lists the profiles of gameID that record a deployed
// file of a mod they have a row of, sorted by name - whether or not the row
// says deployed: a record outlives the flag when its file could not be taken
// away. A row another program manages (external, managed elsewhere) does not
// count.
func (d *DB) ProfilesWithFilesOf(ctx context.Context, sourceID, modID, gameID string) (profiles []string, err error) {
	rows, err := d.QueryContext(ctx, `SELECT im.profile_name FROM installed_mods AS im
		WHERE `+modInGame+` AND external = 0 AND managed_elsewhere = 0
		  AND EXISTS (SELECT 1 FROM deployed_files AS df
			WHERE df.game_id = im.game_id AND df.source_id = im.source_id
			  AND df.mod_id = im.mod_id AND df.profile_name = im.profile_name)
		ORDER BY im.profile_name`, sourceID, modID, gameID)
	if err != nil {
		return nil, fmt.Errorf("querying profiles with files of a mod: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("closing rows: %w", cerr)
		}
	}()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scanning profile name: %w", err)
		}
		profiles = append(profiles, name)
	}
	return profiles, rows.Err()
}

// SetModDeployed sets whether a mod is currently deployed to the game directory
func (d *DB) SetModDeployed(ctx context.Context, sourceID, modID, gameID, profileName string, deployed bool) error {
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods SET deployed = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, deployed, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("setting mod deployed: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		// A driver error here must not be read as "0 rows affected" -
		// that would misreport a real DB failure as domain.ErrModNotFound.
		return fmt.Errorf("setting mod deployed: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// GetInstalledMod retrieves a single installed mod
func (d *DB) GetInstalledMod(ctx context.Context, sourceID, modID, gameID, profileName string) (*domain.InstalledMod, error) {
	var mod domain.InstalledMod
	var prevVersion *string
	var prevFileIDs *string
	var installedAt, updatedAt, skipped, category, lastUpdated *string
	var prevFomodRaw string
	err := d.QueryRowContext(ctx, `
		SELECT source_id, mod_id, game_id, profile_name, name, version, author,
		       update_policy, enabled, deployed, CAST(installed_at AS TEXT), previous_version, previous_file_ids, link_method, manual_download,
		       summary, source_url, convert_paks, external, external_path, CAST(updated_at AS TEXT), skipped_version, category_name, CAST(last_updated_at AS TEXT), variant, previous_variant, previous_fomod, mod_type, managed_elsewhere, managed_by
		FROM installed_mods
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, sourceID, modID, gameID, profileName).Scan(
		&mod.SourceID, &mod.ID, &mod.GameID, &mod.ProfileName,
		&mod.Name, &mod.Version, &mod.Author, &mod.UpdatePolicy,
		&mod.Enabled, &mod.Deployed, &installedAt, &prevVersion, &prevFileIDs, &mod.LinkMethod, &mod.AdoptedInPlace,
		&mod.Summary, &mod.SourceURL, &mod.ConvertPaks, &mod.External, &mod.ExternalPath, &updatedAt, &skipped, &category, &lastUpdated, &mod.Variant, &mod.PreviousVariant, &prevFomodRaw, &mod.ModType, &mod.ManagedElsewhere, &mod.ManagedBy,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrModNotFound
		}
		return nil, fmt.Errorf("querying installed mod: %w", err)
	}

	if prevVersion != nil {
		mod.PreviousVersion = *prevVersion
	}
	if skipped != nil {
		mod.SkippedVersion = *skipped
	}
	if category != nil {
		mod.CategoryName = *category
	}
	mod.InstalledAt, mod.UpdatedAt, err = decodeModTimes(installedAt, updatedAt)
	if err == nil {
		mod.LastUpdatedAt, err = decodeLastUpdated(lastUpdated, mod.InstalledAt)
	}
	if err != nil {
		return nil, fmt.Errorf("querying installed mod: %w", err)
	}
	mod.PreviousFileIDs, err = decodeFileIDs(prevFileIDs)
	if err != nil {
		return nil, err
	}
	if err = setPreviousFomod(&mod, prevFomodRaw); err != nil {
		return nil, err
	}
	mod.SanitizeSourceText() // #594: a row stored before ingestion cleaned it

	// Fetch file IDs
	fileIDs, err := d.GetModFileIDs(ctx, sourceID, modID, gameID, profileName)
	if err != nil {
		return nil, fmt.Errorf("getting file IDs: %w", err)
	}
	mod.FileIDs = fileIDs

	return &mod, nil
}

// GetModFileIDs retrieves the file IDs for an installed mod
func (d *DB) GetModFileIDs(ctx context.Context, sourceID, modID, gameID, profileName string) (fileIDs []string, err error) {
	rows, err := d.QueryContext(ctx, `
		SELECT file_id FROM installed_mod_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, sourceID, modID, gameID, profileName)
	if err != nil {
		return nil, fmt.Errorf("querying mod file IDs: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("closing rows: %w", cerr)
		}
	}()

	for rows.Next() {
		var fileID string
		if err := rows.Scan(&fileID); err != nil {
			return nil, fmt.Errorf("scanning file ID: %w", err)
		}
		fileIDs = append(fileIDs, fileID)
	}

	return fileIDs, rows.Err()
}

func getModFileIDsTx(ctx context.Context, tx *sql.Tx, sourceID, modID, gameID, profileName string) (fileIDs []string, err error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT file_id FROM installed_mod_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, sourceID, modID, gameID, profileName)
	if err != nil {
		return nil, fmt.Errorf("querying mod file IDs: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("closing rows: %w", cerr)
		}
	}()

	for rows.Next() {
		var fileID string
		if err := rows.Scan(&fileID); err != nil {
			return nil, fmt.Errorf("scanning file ID: %w", err)
		}
		fileIDs = append(fileIDs, fileID)
	}

	return fileIDs, rows.Err()
}

// SetModVersion corrects an installed mod's recorded version in place: a
// plain UPDATE of the version column only. Unlike UpdateModVersion, it does
// NOT shift the current version into previous_version/previous_file_ids -
// this is for repairing a WRONG recorded value (issue #94's verify --fix),
// not a real version change that should be rollback-able. And unlike
// SaveInstalledMod's full-row upsert, it does NOT touch installed_mod_files
// at all: SaveInstalledMod always runs replaceModFileIDsTx (DELETE + a
// checksum-less re-INSERT), so calling it just to fix the version string
// silently wipes every stored checksum for the mod's files even when the
// file IDs themselves never changed. SetModVersion exists specifically to
// avoid that: the version is wrong, the file IDs and their checksums are
// not, so only the version column should move.
func (d *DB) SetModVersion(ctx context.Context, sourceID, modID, gameID, profileName, version string) error {
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods SET version = ?,
			last_updated_at = CASE WHEN version IS NOT ? THEN ? ELSE last_updated_at END
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, version, version, formatTime(d.clock()), sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("setting mod version: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		// A driver error here must not be read as "0 rows affected" -
		// that would misreport a real DB failure as domain.ErrModNotFound.
		return fmt.Errorf("setting mod version: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// SetExternalRevision records an EXTERNAL mod's installed revision as its
// installer reports it (#538): Steam updates a Workshop item without lmm,
// so the version and updated_at stamped at adopt time go stale on every
// Steam-side update. A plain UPDATE of those two columns only, and only on
// an external row - like SetModVersion it never shifts previous_version
// (lmm holds no earlier copy to roll back to) and never touches
// installed_mod_files, so no stored checksum is lost (#514). A zero
// updatedAt leaves the column as it is: the installer did not say when.
func (d *DB) SetExternalRevision(ctx context.Context, sourceID, modID, gameID, profileName, version string, updatedAt time.Time) error {
	var updated any
	if !updatedAt.IsZero() {
		updated = formatTime(updatedAt)
	}
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods SET version = ?, updated_at = COALESCE(?, updated_at),
			last_updated_at = CASE WHEN version IS NOT ? THEN ? ELSE last_updated_at END
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ? AND external = 1
	`, version, updated, version, formatTime(d.clock()), sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("setting external revision: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("setting external revision: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// UpdateModVersion updates a mod's version and variant (#614), preserving
// the previous version, variant and file IDs for rollback.
func (d *DB) UpdateModVersion(ctx context.Context, sourceID, modID, gameID, profileName, newVersion, newVariant string) error {
	currentFileIDs, err := d.GetModFileIDs(ctx, sourceID, modID, gameID, profileName)
	if err != nil {
		return err
	}
	prevFileIDs, err := encodeFileIDs(currentFileIDs)
	if err != nil {
		return err
	}
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods
		SET previous_version = version, previous_file_ids = ?, version = ?,
			previous_variant = variant, variant = ?,
			last_updated_at = CASE WHEN version IS NOT ? THEN ? ELSE last_updated_at END
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, prevFileIDs, newVersion, newVariant, newVersion, formatTime(d.clock()), sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("updating mod version: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		// A driver error here must not be read as "0 rows affected" -
		// that would misreport a real DB failure as domain.ErrModNotFound.
		return fmt.Errorf("updating mod version: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// SetModLinkMethod updates the link method for an installed mod
func (d *DB) SetModLinkMethod(ctx context.Context, sourceID, modID, gameID, profileName string, linkMethod domain.LinkMethod) error {
	result, err := d.ExecContext(ctx, `
		UPDATE installed_mods SET link_method = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, linkMethod, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("setting mod link method: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		// A driver error here must not be read as "0 rows affected" -
		// that would misreport a real DB failure as domain.ErrModNotFound.
		return fmt.Errorf("setting mod link method: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}

	return nil
}

// SetModFileIDs updates the file IDs for an installed mod
func (d *DB) SetModFileIDs(ctx context.Context, sourceID, modID, gameID, profileName string, fileIDs []string) error {
	return d.replaceModFileIDs(ctx, sourceID, modID, gameID, profileName, fileIDs)
}

// SetModFileSet updates an installed mod's file IDs and the variant of its
// tree together, in one transaction (#639): a heal to another set of the
// version's files can move the row to another cache entry, and the row
// must never name the new files in the old entry or the other way round.
func (d *DB) SetModFileSet(ctx context.Context, sourceID, modID, gameID, profileName string, fileIDs []string, variant string) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	res, err := tx.ExecContext(ctx, `
		UPDATE installed_mods SET variant = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, variant, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("setting mod variant: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("setting mod variant: checking rows affected: %w", err)
	}
	if rows == 0 {
		return domain.ErrModNotFound
	}
	if err := replaceModFileIDsTx(ctx, tx, sourceID, modID, gameID, profileName, fileIDs); err != nil {
		return err
	}
	return tx.Commit()
}

// ApplyModUpdate updates version and file IDs atomically while preserving rollback state.
// An applied update also clears the row's skipped_version (#542): the user
// has acted on the update the skip was holding off. newVariant is the new
// version's tree (#614); the current variant moves to previous_variant with
// the version.
//
// previousFomod is the FOMOD choices the replaced version was installed
// with (#614), in either form (#634): recorded as previous_fomod in the same transaction as
// previous_version and previous_variant, so a rollback never restores
// choices that disagree with the version it restores.
func (d *DB) ApplyModUpdate(ctx context.Context, sourceID, modID, gameID, profileName, newVersion, newVariant string, previousFomod domain.FomodRecord, newFileIDs []string) error {
	prevFomod, err := encodeFomod(previousFomod)
	if err != nil {
		return err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	var currentVersion string
	err = tx.QueryRowContext(ctx, `
		SELECT version FROM installed_mods
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, sourceID, modID, gameID, profileName).Scan(&currentVersion)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrModNotFound
		}
		return fmt.Errorf("checking current version: %w", err)
	}

	currentFileIDs, err := getModFileIDsTx(ctx, tx, sourceID, modID, gameID, profileName)
	if err != nil {
		return err
	}
	prevFileIDs, err := encodeFileIDs(currentFileIDs)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE installed_mods
		SET previous_version = ?, previous_file_ids = ?, version = ?, skipped_version = NULL,
			previous_variant = variant, variant = ?, previous_fomod = ?,
			last_updated_at = CASE WHEN version IS NOT ? THEN ? ELSE last_updated_at END
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, currentVersion, prevFileIDs, newVersion, newVariant, prevFomod, newVersion, formatTime(d.clock()), sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("updating mod version: %w", err)
	}

	if err := replaceModFileIDsTx(ctx, tx, sourceID, modID, gameID, profileName, newFileIDs); err != nil {
		return err
	}

	return tx.Commit()
}

// SwapModVersions swaps version and previous_version (for rollback), and
// with them variant and previous_variant (#614), so the rolled-back row
// names the tree it had.
// The read/write and file ID restoration are performed atomically within a transaction.
//
// currentFomod is the FOMOD choices the version being rolled away from
// was installed with (#614), in either form (#634): it becomes previous_fomod in the same
// transaction, and the choices previous_fomod held - the ones the restored
// version was installed with - are returned for the caller to record.
func (d *DB) SwapModVersions(ctx context.Context, sourceID, modID, gameID, profileName string, currentFomod domain.FomodRecord) (restored domain.FomodRecord, err error) {
	curFomod, err := encodeFomod(currentFomod)
	if err != nil {
		return restored, err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return restored, fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	var version string
	var prevVersion *string
	var prevFileIDsRaw *string
	var prevFomodRaw string
	err = tx.QueryRowContext(ctx, `
		SELECT version, previous_version, previous_file_ids, previous_fomod FROM installed_mods
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, sourceID, modID, gameID, profileName).Scan(&version, &prevVersion, &prevFileIDsRaw, &prevFomodRaw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return restored, domain.ErrModNotFound
		}
		return restored, fmt.Errorf("checking versions: %w", err)
	}

	if prevVersion == nil || *prevVersion == "" {
		return restored, fmt.Errorf("no previous version available for rollback")
	}
	prevVal := *prevVersion
	prevFileIDs, err := decodeFileIDs(prevFileIDsRaw)
	if err != nil {
		return restored, err
	}
	currentFileIDs, err := getModFileIDsTx(ctx, tx, sourceID, modID, gameID, profileName)
	if err != nil {
		return restored, err
	}
	currentFileIDsRaw, err := encodeFileIDs(currentFileIDs)
	if err != nil {
		return restored, err
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE installed_mods
		SET version = ?, previous_version = ?, previous_file_ids = ?,
			variant = previous_variant, previous_variant = variant, previous_fomod = ?,
			last_updated_at = CASE WHEN version IS NOT ? THEN ? ELSE last_updated_at END
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, prevVal, version, currentFileIDsRaw, curFomod, prevVal, formatTime(d.clock()), sourceID, modID, gameID, profileName)
	if err != nil {
		return restored, fmt.Errorf("swapping mod versions: %w", err)
	}
	if err := replaceModFileIDsTx(ctx, tx, sourceID, modID, gameID, profileName, prevFileIDs); err != nil {
		return restored, err
	}

	if restored, err = decodeFomod(prevFomodRaw); err != nil {
		return domain.FomodRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.FomodRecord{}, err
	}
	return restored, nil
}

// FileWithChecksum represents a file record with its checksum
type FileWithChecksum struct {
	SourceID string
	ModID    string
	FileID   string
	Checksum string
}

// SaveFileChecksum stores the MD5 checksum for a downloaded file. The target
// installed_mod_files row must already exist: an UPDATE matching no row would
// otherwise succeed as a silent no-op while the caller believes the checksum
// was persisted (#164), so 0 affected rows is an error.
func (d *DB) SaveFileChecksum(ctx context.Context, sourceID, modID, gameID, profileName, fileID, checksum string) error {
	res, err := d.ExecContext(ctx, `
		UPDATE installed_mod_files SET checksum = ?
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ? AND file_id = ?
	`, checksum, sourceID, modID, gameID, profileName, fileID)
	if err != nil {
		return fmt.Errorf("saving file checksum: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("saving file checksum: rows affected: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("saving file checksum: no installed file row for %s/%s file %s (game %s, profile %s)",
			sourceID, modID, fileID, gameID, profileName)
	}
	return nil
}

// GetFileChecksum retrieves the checksum for a specific file
// Returns empty string if file not found or has no checksum
func (d *DB) GetFileChecksum(ctx context.Context, sourceID, modID, gameID, profileName, fileID string) (string, error) {
	var checksum *string
	err := d.QueryRowContext(ctx, `
		SELECT checksum FROM installed_mod_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ? AND file_id = ?
	`, sourceID, modID, gameID, profileName, fileID).Scan(&checksum)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("getting file checksum: %w", err)
	}
	if checksum == nil {
		return "", nil
	}
	return *checksum, nil
}

// GetFilesWithChecksums returns all files for a game/profile with their checksums
func (d *DB) GetFilesWithChecksums(ctx context.Context, gameID, profileName string) (files []FileWithChecksum, err error) {
	rows, err := d.QueryContext(ctx, `
		SELECT source_id, mod_id, file_id, checksum
		FROM installed_mod_files
		WHERE game_id = ? AND profile_name = ?
	`, gameID, profileName)
	if err != nil {
		return nil, fmt.Errorf("querying files with checksums: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("closing rows: %w", cerr)
		}
	}()

	for rows.Next() {
		var f FileWithChecksum
		var checksum *string
		if err := rows.Scan(&f.SourceID, &f.ModID, &f.FileID, &checksum); err != nil {
			return nil, fmt.Errorf("scanning file with checksum: %w", err)
		}
		if checksum != nil {
			f.Checksum = *checksum
		}
		files = append(files, f)
	}

	return files, rows.Err()
}

// execer abstracts *sql.DB and *sql.Tx for running SQL statements.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// replaceModFileIDs replaces all file IDs for a mod within a new transaction.
func (d *DB) replaceModFileIDs(ctx context.Context, sourceID, modID, gameID, profileName string, fileIDs []string) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	if err := replaceModFileIDsTx(ctx, tx, sourceID, modID, gameID, profileName, fileIDs); err != nil {
		return err
	}

	return tx.Commit()
}

// replaceModFileIDsTx performs the DELETE + INSERT within an existing transaction/execer.
func replaceModFileIDsTx(ctx context.Context, e execer, sourceID, modID, gameID, profileName string, fileIDs []string) error {
	_, err := e.ExecContext(ctx, `
		DELETE FROM installed_mod_files
		WHERE source_id = ? AND mod_id = ? AND game_id = ? AND profile_name = ?
	`, sourceID, modID, gameID, profileName)
	if err != nil {
		return fmt.Errorf("clearing mod file IDs: %w", err)
	}

	for _, fileID := range fileIDs {
		if fileID == "" {
			continue
		}
		_, err = e.ExecContext(ctx, `
			INSERT INTO installed_mod_files (source_id, mod_id, game_id, profile_name, file_id)
			VALUES (?, ?, ?, ?, ?)
		`, sourceID, modID, gameID, profileName, fileID)
		if err != nil {
			return fmt.Errorf("saving mod file ID: %w", err)
		}
	}

	return nil
}

// encodeFomod is previous_fomod's encoding: ” for no choices, else JSON.
// The single form is FomodChoices' own object, exactly as #614 wrote it.
// The per-file form (#634) is the same object with no config and no steps,
// plus a "files" member keyed by file id: an older lmm, which knows only
// the single form, reads it as no recorded choices rather than failing,
// so the column changes shape without a schema migration.
func encodeFomod(r domain.FomodRecord) (string, error) {
	if r.IsZero() {
		return "", nil
	}
	var b []byte
	var err error
	if r.PerFile() {
		b, err = json.Marshal(previousFomodFiles{Steps: []domain.FomodStepChoice{}, Files: r.Files.Clone(), Order: r.Order})
	} else {
		b, err = json.Marshal(r.Choices)
	}
	if err != nil {
		return "", fmt.Errorf("encoding previous FOMOD choices: %w", err)
	}
	return string(b), nil
}

// previousFomodFiles is encodeFomod's per-file form (#634).
type previousFomodFiles struct {
	ConfigSHA256 string                   `json:"config_sha256"`
	Steps        []domain.FomodStepChoice `json:"steps"`
	Files        domain.FomodFiles        `json:"files,omitempty"`
	Order        []string                 `json:"order,omitempty"`
}

// decodeFomod reads encodeFomod's encoding.
func decodeFomod(raw string) (domain.FomodRecord, error) {
	var r domain.FomodRecord
	if raw == "" {
		return r, nil
	}
	var files previousFomodFiles
	if err := json.Unmarshal([]byte(raw), &files); err != nil {
		return r, fmt.Errorf("decoding previous FOMOD choices: %w", err)
	}
	if !files.Files.IsZero() {
		r.Files, r.Order = files.Files, files.Order
		return r, nil
	}
	if err := json.Unmarshal([]byte(raw), &r.Choices); err != nil {
		return r, fmt.Errorf("decoding previous FOMOD choices: %w", err)
	}
	return r, nil
}

// setPreviousFomod decodes raw onto mod's previous choices, in whichever
// form they were recorded.
func setPreviousFomod(mod *domain.InstalledMod, raw string) error {
	r, err := decodeFomod(raw)
	if err != nil {
		return err
	}
	mod.PreviousFomod, mod.PreviousFomodFiles, mod.PreviousFomodOrder = r.Choices, r.Files, r.Order
	return nil
}
