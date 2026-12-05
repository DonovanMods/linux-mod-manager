package core

// game_prune.go finds and removes lmm's records of a game id games.yaml
// does not list (#687): `lmm game prune`, and Setup's "Unknown games".
//
// An adopt before #687 saved a source-matched mod's row under the
// source's own game id (CurseForge's "1" for World of Warcraft) instead of
// the game's, so a database can hold installed rows for a game no
// games.yaml names. No game-scoped command can reach them - there is no
// game to name - and they are not harmless: they keep cache versions from
// being pruned and name a game nothing configures.
//
// A game id counts when any table ForgetGame clears names it: an
// installed row, a deploy record, a manual-only mark or a cached file
// list (db.RecordedGameIDs).
//
// The prune is a Plan/Apply pair, and it only ever deletes rows: a game
// lmm has no configuration for has no folders it can place, so it removes
// no file. Its snapshots (<data>/snapshots/<id>) and any cache folder for
// the id are left in place too: a snapshot is the user's to delete, and a
// cache folder is `lmm cache prune`'s. When unsure, it keeps the game's
// records, with the reason:
//
//   - its profiles are still in the config directory (the game was taken
//     out of games.yaml by hand and may come back);
//   - a deploy record is relative to the game's install folder or prefix,
//     which lmm cannot place without the game;
//   - a deploy record names no folder;
//   - a deploy record's folder still exists, or lmm cannot tell whether
//     it does: what lmm deployed there may still be on disk, and only the
//     game's own purge removes it.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// UnknownGameMod is one installed row of an unknown game.
type UnknownGameMod struct {
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
	// Name is the row's display name; empty when it recorded none.
	Name    string `json:"name,omitempty"`
	Profile string `json:"profile"`
	// Version is the row's installed version; empty when it recorded none.
	Version string `json:"version,omitempty"`
}

// UnknownGame is lmm's records of a game id games.yaml does not list
// (#687).
type UnknownGame struct {
	GameID string `json:"game_id"`
	// Mods is every installed row of the game, in every profile, ordered
	// by profile, source and mod.
	Mods []UnknownGameMod `json:"mods"`
	// DeployRecords counts the game's deploy records: the files lmm
	// recorded deploying, or found managed by another tool.
	DeployRecords int `json:"deploy_records"`
	// Removable reports whether a prune removes the game's records.
	Removable bool `json:"removable"`
	// KeptReason says why a prune keeps them; empty when Removable.
	KeptReason string `json:"kept_reason,omitempty"`
}

// GamePrunePlan is what `lmm game prune` removes: the unknown games it
// covers, the removable ones and those it keeps.
type GamePrunePlan struct {
	Games []UnknownGame `json:"games"`
	// Mods counts the installed rows the removable games hold.
	Mods int `json:"mods"`
	// ids is the scope the plan was made for; nil is every unknown game.
	ids []string
}

// GamePruneResult is what a prune removed.
type GamePruneResult struct {
	// Games is every game id whose records were removed.
	Games []string `json:"games"`
	// Mods counts the installed rows removed with them.
	Mods int `json:"mods"`
	// Kept is every unknown game whose records were kept, with the reason.
	Kept []UnknownGame `json:"kept,omitempty"`
}

// configuredGameIDs is every game id games.yaml lists, read from disk and
// from the running snapshot: a game either knows is configured. A
// games.yaml that cannot be read refuses, rather than reading as no games.
func (s *Service) configuredGameIDs() (map[string]bool, error) {
	onDisk, err := s.LoadGamesFromDisk()
	if err != nil {
		return nil, fmt.Errorf("reading games.yaml: %w", err)
	}
	ids := make(map[string]bool, len(onDisk))
	for id := range onDisk {
		ids[id] = true
	}
	for _, g := range s.gamesSnapshot() {
		ids[g.ID] = true
	}
	return ids, nil
}

// UnknownGames returns lmm's records of every game id games.yaml does not
// list, sorted by id: the installed rows and deploy records an unknown
// game holds (an id with only manual-only marks or cached file lists is
// listed too, with no mods), and whether a prune would remove them. It
// reads only.
func (s *Service) UnknownGames(ctx context.Context) ([]UnknownGame, error) {
	configured, err := s.configuredGameIDs()
	if err != nil {
		return nil, err
	}
	ids, err := s.db.RecordedGameIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := []UnknownGame{}
	for _, id := range ids {
		if configured[id] {
			continue
		}
		g, err := s.unknownGame(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// unknownGame reads gameID's records and decides whether a prune removes
// them.
func (s *Service) unknownGame(ctx context.Context, gameID string) (UnknownGame, error) {
	g := UnknownGame{GameID: gameID, Mods: []UnknownGameMod{}}
	rows, err := s.db.GameVersionRows(ctx, gameID)
	if err != nil {
		return g, err
	}
	for _, r := range rows {
		g.Mods = append(g.Mods, UnknownGameMod{SourceID: r.SourceID, ModID: r.ModID, Name: domain.SanitizeLine(r.Name), Profile: r.Profile, Version: r.Version})
	}
	records, err := s.db.GameDeployRecords(ctx, gameID)
	if err != nil {
		return g, err
	}
	for _, r := range records {
		g.DeployRecords += r.Rows
	}
	g.KeptReason = s.keepGameRecords(gameID, records)
	g.Removable = g.KeptReason == ""
	return g, nil
}

// keepGameRecords is why a prune keeps gameID's records, or "" when it
// removes them (see this file's comment).
func (s *Service) keepGameRecords(gameID string, records []db.GameDeployRecord) string {
	profiles := filepath.Join(s.configDir, "games", gameID)
	if _, err := os.Lstat(profiles); err == nil {
		return fmt.Sprintf("its profiles are still in %s: add the game back to games.yaml, or remove that folder first", profiles)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("lmm cannot tell whether %s holds its profiles: %v", profiles, err)
	}
	for _, r := range records {
		switch {
		case r.Root != domain.RootModPath.String():
			return fmt.Sprintf("%d deployed file(s) are recorded relative to the game's %s, which lmm cannot place without the game in games.yaml", r.Rows, strings.ReplaceAll(r.Root, "_", " "))
		case r.ModPath == "":
			return fmt.Sprintf("%d deployed file(s) are recorded with no folder, so lmm cannot tell whether they are still on disk", r.Rows)
		}
		if _, err := os.Lstat(r.ModPath); err == nil {
			return fmt.Sprintf("%d deployed file(s) are recorded under %s, which still exists: add the game back to games.yaml and run `lmm purge` first", r.Rows, r.ModPath)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Sprintf("lmm cannot tell whether %s still exists: %v", r.ModPath, err)
		}
	}
	return ""
}

// PlanGamePrune computes what a prune of gameIDs' records removes - every
// unknown game's when gameIDs is empty. It is the --dry-run: nothing is
// removed. An id games.yaml lists, or one lmm holds no records for, is
// refused.
func (s *Service) PlanGamePrune(ctx context.Context, gameIDs []string) (*GamePrunePlan, error) {
	unknown, err := s.UnknownGames(ctx)
	if err != nil {
		return nil, err
	}
	plan := &GamePrunePlan{Games: []UnknownGame{}}
	if len(gameIDs) == 0 {
		plan.Games = unknown
	} else {
		configured, err := s.configuredGameIDs()
		if err != nil {
			return nil, err
		}
		plan.ids = slices.Clone(gameIDs)
		for _, id := range gameIDs {
			if configured[id] {
				return nil, fmt.Errorf("game %q is in games.yaml: a game prune only removes the records of a game games.yaml does not list", id)
			}
			i := slices.IndexFunc(unknown, func(g UnknownGame) bool { return g.GameID == id })
			if i < 0 {
				return nil, fmt.Errorf("lmm holds no records for game id %q", id)
			}
			if !slices.ContainsFunc(plan.Games, func(g UnknownGame) bool { return g.GameID == id }) {
				plan.Games = append(plan.Games, unknown[i])
			}
		}
		slices.SortFunc(plan.Games, func(a, b UnknownGame) int { return strings.Compare(a.GameID, b.GameID) })
	}
	for _, g := range plan.Games {
		if g.Removable {
			plan.Mods += len(g.Mods)
		}
	}
	return plan, nil
}

// ApplyGamePrune removes the records of plan's removable games, under the
// mutation slot. The plan is computed again first: when it has changed
// since - a row saved, a folder back, the game configured again - the
// apply refuses with ErrStalePlan and removes nothing. It touches no file.
func (s *Service) ApplyGamePrune(ctx context.Context, plan *GamePrunePlan) (*GamePruneResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if plan == nil {
		return nil, errors.New("game prune: no plan")
	}
	current, err := s.PlanGamePrune(ctx, plan.ids)
	if err != nil {
		if errors.Is(err, ErrStalePlan) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", ErrStalePlan, err)
	}
	if !sameGamePrune(plan.Games, current.Games) {
		return nil, fmt.Errorf("%w: the records the game prune would remove have changed since it was planned", ErrStalePlan)
	}
	result := &GamePruneResult{Games: []string{}}
	for _, g := range current.Games {
		if !g.Removable {
			result.Kept = append(result.Kept, g)
			continue
		}
		n, err := s.db.ForgetGame(ctx, g.GameID)
		if err != nil {
			return result, err
		}
		result.Games = append(result.Games, g.GameID)
		result.Mods += n
	}
	return result, nil
}

// sameGamePrune reports whether two plans' games hold the same records
// and decisions.
func sameGamePrune(a, b []UnknownGame) bool {
	return slices.EqualFunc(a, b, func(x, y UnknownGame) bool {
		return x.GameID == y.GameID && x.Removable == y.Removable &&
			x.DeployRecords == y.DeployRecords && slices.Equal(x.Mods, y.Mods)
	})
}
