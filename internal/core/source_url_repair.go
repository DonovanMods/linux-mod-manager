package core

import (
	"context"
	"errors"
)

// RepairSourceURLs rewrites the stored links of mods installed from a
// NexusMods search hit before #696, which pointed at
// nexusmods.com//mods/<id>, to the mod's page under the game's NexusMods
// domain. It returns how many rows it changed.
//
// app.Open runs it on every open. Finding nothing it can repair is one read
// and no lock. Otherwise it only tries the mutation lock, never waits for it,
// as the #431 backfill does: another lmm mid-mutation leaves the repair to
// the next open, and that is not an error. A game with no NexusMods domain
// keeps its rows, since there is nothing to rebuild the link from.
func (s *Service) RepairSourceURLs(ctx context.Context) (int, error) {
	broken, err := s.db.GamesWithBrokenNexusSourceURLs(ctx)
	if err != nil {
		return 0, err
	}
	// Only the games it can repair: rows of a game with no NexusMods domain
	// (or one no longer in games.yaml) stay broken, and must not make every
	// open take the lock for nothing.
	domains := make(map[string]string, len(broken))
	for _, id := range broken {
		if game, ok := s.game(id); ok && game.SourceIDs["nexusmods"] != "" {
			domains[id] = game.SourceIDs["nexusmods"]
		}
	}
	if len(domains) == 0 {
		return 0, nil
	}
	release, err := s.tryAcquireOp(ctx)
	if errors.Is(err, ErrOperationInProgress) {
		s.logger().Debug("source URL repair: the mutation lock is held; leaving it to the next open", "error", err)
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer release()

	var repaired int64
	for id, domainName := range domains {
		n, err := s.db.RepairNexusSourceURLs(ctx, id, domainName)
		if err != nil {
			return int(repaired), err
		}
		repaired += n
	}
	if repaired > 0 {
		s.logger().Info("repaired stored NexusMods links missing the game domain", "count", repaired, "issue", 696)
	}
	return int(repaired), nil
}
