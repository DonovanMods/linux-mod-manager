package core

import (
	"context"
	"errors"
	"fmt"
)

// RepairSourceURLs rewrites the stored links of mods installed from a
// NexusMods search hit before #696, which pointed at
// nexusmods.com//mods/<id>, to the mod's page under the game's NexusMods
// domain. It returns how many rows it changed.
//
// app.Open runs it on every open. Finding nothing to repair is one read and
// no lock. Otherwise it only tries the mutation lock, never waits for it,
// as the #431 backfill does: another lmm mid-mutation leaves the repair to
// the next open, and that is not an error. A game with no NexusMods domain
// keeps its rows, since there is nothing to rebuild the link from.
func (s *Service) RepairSourceURLs(ctx context.Context) (int, error) {
	games, err := s.db.GamesWithBrokenNexusSourceURLs(ctx)
	if err != nil || len(games) == 0 {
		return 0, err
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
	for _, id := range games {
		game, ok := s.game(id)
		if !ok {
			continue
		}
		domainName := game.SourceIDs["nexusmods"]
		if domainName == "" {
			continue
		}
		n, err := s.db.RepairNexusSourceURLs(ctx, id, domainName)
		if err != nil {
			return int(repaired), err
		}
		repaired += n
	}
	if repaired > 0 {
		s.logger().Info(fmt.Sprintf("repaired %d stored NexusMods link(s) missing the game domain (#696)", repaired))
	}
	return int(repaired), nil
}
