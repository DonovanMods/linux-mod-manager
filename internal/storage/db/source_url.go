package db

import (
	"context"
	"fmt"
)

// brokenNexusURLPrefix is the link a NexusMods search hit carried before
// #696: the mod page with an empty game domain. A mod installed from such a
// hit stored it in installed_mods.source_url.
const brokenNexusURLPrefix = "https://www.nexusmods.com//mods/"

// GamesWithBrokenNexusSourceURLs returns the IDs of the games with at least
// one NexusMods row whose source_url is the domain-less link (#696). It only
// reads, so an open can ask it without taking the mutation lock.
func (d *DB) GamesWithBrokenNexusSourceURLs(ctx context.Context) ([]string, error) {
	rows, err := d.QueryContext(ctx, `SELECT DISTINCT game_id FROM installed_mods
		WHERE source_id = 'nexusmods' AND source_url = ? || mod_id ORDER BY game_id`, brokenNexusURLPrefix)
	if err != nil {
		return nil, fmt.Errorf("finding broken NexusMods links: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only cursor
	var games []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("reading a game with broken NexusMods links: %w", err)
		}
		games = append(games, id)
	}
	return games, rows.Err()
}

// RepairNexusSourceURLs rewrites a game's domain-less NexusMods links
// (#696) to the mod's page under domainName, in every profile, and returns
// how many rows it changed. A row with any other link, or none, is left as
// it is.
func (d *DB) RepairNexusSourceURLs(ctx context.Context, gameID, domainName string) (int64, error) {
	res, err := d.ExecContext(ctx, `UPDATE installed_mods SET source_url = ? || mod_id
		WHERE game_id = ? AND source_id = 'nexusmods' AND source_url = ? || mod_id`,
		"https://www.nexusmods.com/"+domainName+"/mods/", gameID, brokenNexusURLPrefix)
	if err != nil {
		return 0, fmt.Errorf("repairing %s's NexusMods links: %w", gameID, err)
	}
	return res.RowsAffected()
}
