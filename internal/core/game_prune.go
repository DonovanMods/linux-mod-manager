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
// list (db.RecordedGameIDs) - but not a deploy-time baseline (#689), lmm's
// own bookkeeping, which keeps no game and gives no reason to: ForgetGame
// drops a pruned game's baselines, and a prune of every unknown game drops
// those of each game id games.yaml does not list, a game with no other
// record included.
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
//   - a file lmm deployed is recorded relative to the game's install
//     folder or prefix, which lmm cannot place without the game;
//   - a file lmm deployed is recorded with no folder;
//   - a file lmm deployed is still on disk, under a folder that still
//     exists, and no game games.yaml lists records it too - or lmm cannot
//     tell whether it is: only the game's own purge removes it, so
//     forgetting its record would leave it there unaccounted for.
//
// Only deployed_files rows - the files lmm itself deployed - can keep a
// game (#688). A managed_elsewhere_files row records another program's
// file, which lmm never deployed and never removes; it is forgotten with
// its installed row, and the file stays where it is. A deployed file that
// is gone, or that a configured game records deploying at the same place,
// leaves nothing of lmm's on disk that only the unknown game accounts for.
//
// There is no --force past these rules (#688): only a game games.yaml
// listed can have deployed a file - an adopt saving rows under a source's
// game id never recorded one - so each kept game has a remedy that leaves
// nothing behind: add the game back and run `lmm purge`, or delete the
// files the reason names.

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
	// recorded deploying, one record per profile (#688: held records are
	// not among them).
	DeployRecords int `json:"deploy_records"`
	// HeldRecords counts the game's held records: the files of mods
	// another program manages (#684), which lmm never deployed. A prune
	// forgets them with their row and leaves the files where they are; they
	// never keep a game (#688).
	HeldRecords int `json:"held_records"`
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

// configuredGames is every game games.yaml lists, by id, read from disk
// and from the running snapshot: a game either knows is configured. A
// games.yaml that cannot be read refuses, rather than reading as no games.
func (s *Service) configuredGames() (map[string]*domain.Game, error) {
	onDisk, err := s.LoadGamesFromDisk()
	if err != nil {
		return nil, fmt.Errorf("reading games.yaml: %w", err)
	}
	games := make(map[string]*domain.Game, len(onDisk))
	for id, g := range onDisk {
		games[id] = g
	}
	for _, g := range s.gamesSnapshot() {
		if _, ok := games[g.ID]; !ok {
			games[g.ID] = g
		}
	}
	return games, nil
}

// UnknownGames returns lmm's records of every game id games.yaml does not
// list, sorted by id: the installed rows and deploy records an unknown
// game holds (an id with only manual-only marks or cached file lists is
// listed too, with no mods), and whether a prune would remove them. It
// reads only.
func (s *Service) UnknownGames(ctx context.Context) ([]UnknownGame, error) {
	configured, err := s.configuredGames()
	if err != nil {
		return nil, err
	}
	ids, err := s.db.RecordedGameIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := []UnknownGame{}
	for _, id := range ids {
		if configured[id] != nil {
			continue
		}
		g, err := s.unknownGame(ctx, id, configured)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// unknownGame reads gameID's records and decides whether a prune removes
// them; configured is every game games.yaml lists.
func (s *Service) unknownGame(ctx context.Context, gameID string, configured map[string]*domain.Game) (UnknownGame, error) {
	g := UnknownGame{GameID: gameID, Mods: []UnknownGameMod{}}
	rows, err := s.db.GameVersionRows(ctx, gameID)
	if err != nil {
		return g, err
	}
	for _, r := range rows {
		g.Mods = append(g.Mods, UnknownGameMod{SourceID: r.SourceID, ModID: r.ModID, Name: domain.SanitizeLine(r.Name), Profile: r.Profile, Version: r.Version})
	}
	files, err := s.db.GameDeployedFiles(ctx, gameID)
	if err != nil {
		return g, err
	}
	for _, f := range files {
		g.DeployRecords += f.Rows
	}
	if g.HeldRecords, err = s.db.GameHeldRecords(ctx, gameID); err != nil {
		return g, err
	}
	g.KeptReason = s.keepGameRecords(gameID, files, configured)
	g.Removable = g.KeptReason == ""
	return g, nil
}

// keptFileExamples is how many of a kept game's files its reason names.
const keptFileExamples = 3

// keepGameRecords is why a prune keeps gameID's records, or "" when it
// removes them (see this file's comment). files is the game's deployed
// files, configured every game games.yaml lists.
func (s *Service) keepGameRecords(gameID string, files []db.GameDeployedFile, configured map[string]*domain.Game) string {
	profiles := filepath.Join(s.configDir, "games", gameID)
	if _, err := os.Lstat(profiles); err == nil {
		return fmt.Sprintf("its profiles are still in %s: add the game back to games.yaml, or remove that folder first", profiles)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("lmm cannot tell whether %s holds its profiles: %v", profiles, err)
	}
	const purge = "add the game back to games.yaml and run `lmm purge`"
	// Files by the reason they keep the game, in the order they are
	// reported: those lmm cannot place, those with no folder, and those
	// still on disk, by folder.
	unplaced := map[string]int{}
	var unplacedRoots []string
	noFolder := 0
	present := map[string][]string{}
	var presentDirs []string
	for _, f := range files {
		switch {
		case f.Root != domain.RootModPath.String():
			if unplaced[f.Root] == 0 {
				unplacedRoots = append(unplacedRoots, f.Root)
			}
			unplaced[f.Root]++
			continue
		case f.ModPath == "":
			noFolder++
			continue
		}
		if _, err := os.Lstat(f.ModPath); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Sprintf("lmm cannot tell whether %s still exists: %v", f.ModPath, err)
		}
		if _, err := os.Lstat(filepath.Join(f.ModPath, filepath.FromSlash(f.Path))); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Sprintf("lmm cannot tell whether %s is still in %s: %v", f.Path, f.ModPath, err)
		}
		if slices.ContainsFunc(f.OtherGames, func(id string) bool { return configured[id] != nil }) {
			continue // a configured game accounts for it, and purges it
		}
		if present[f.ModPath] == nil {
			presentDirs = append(presentDirs, f.ModPath)
		}
		present[f.ModPath] = append(present[f.ModPath], f.Path)
	}
	var reason string
	switch {
	case len(unplacedRoots) > 0:
		root := unplacedRoots[0]
		n := unplaced[root]
		reason = fmt.Sprintf("%s lmm deployed %s recorded relative to the game's %s, which lmm cannot place without the game in games.yaml: %s, then prune again",
			pluralCount(n, "file"), isAre(n), strings.ReplaceAll(root, "_", " "), purge)
	case noFolder > 0:
		reason = fmt.Sprintf("%s lmm deployed %s recorded with no folder, so lmm cannot tell whether %s still on disk: %s, then prune again",
			pluralCount(noFolder, "file"), isAre(noFolder), itThey(noFolder, "it is", "they are"), purge)
	case len(presentDirs) > 0:
		dir := presentDirs[0]
		paths := present[dir]
		n := len(paths)
		named := strings.Join(paths[:min(n, keptFileExamples)], ", ")
		if n > keptFileExamples {
			named += fmt.Sprintf(" and %d more", n-keptFileExamples)
		}
		reason = fmt.Sprintf("%s lmm deployed %s still in %s (%s), and no game in games.yaml records %s: %s, or delete %s, then prune again",
			pluralCount(n, "file"), isAre(n), dir, named, itThey(n, "it", "them"), purge, itThey(n, "that file", "those files"))
	default:
		return ""
	}
	if hint := sourceGameIDHint(gameID, configured); hint != "" {
		reason += " (" + hint + ")"
	}
	return reason
}

// sourceGameIDHint says so when gameID looks like a source's own game id
// rather than one a user gave a game (#688): a configured game's id on a
// source (CurseForge's "1" for World of Warcraft), or purely numeric. An
// adopt in earlier versions saved rows under such an id, but never a
// deploy record, so an id that holds one was once a game games.yaml
// listed. "" for any other id.
func sourceGameIDHint(gameID string, configured map[string]*domain.Game) string {
	const deploys = "but lmm deploys only for a game games.yaml lists, so a game with that id was configured once"
	ids := make([]string, 0, len(configured))
	for id := range configured {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		g := configured[id]
		sources := make([]string, 0, len(g.SourceIDs))
		for src := range g.SourceIDs {
			sources = append(sources, src)
		}
		slices.Sort(sources)
		for _, src := range sources {
			if g.SourceIDs[src] == gameID {
				return fmt.Sprintf("game id %s looks like %s's game id for %s (%s), %s", gameID, src, domain.SanitizeLine(g.Name), g.ID, deploys)
			}
		}
	}
	if gameID != "" && strings.Trim(gameID, "0123456789") == "" {
		return fmt.Sprintf("game id %s looks like a source's game id, %s", gameID, deploys)
	}
	return ""
}

// pluralCount is "1 file" or "n files".
func pluralCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// isAre is the verb that agrees with n.
func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// itThey is one when n is 1, else many.
func itThey(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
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
		configured, err := s.configuredGames()
		if err != nil {
			return nil, err
		}
		plan.ids = slices.Clone(gameIDs)
		for _, id := range gameIDs {
			if configured[id] != nil {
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
	if len(plan.ids) == 0 {
		// A prune of every unknown game also drops the deploy-time
		// baselines (#689) of every game id games.yaml does not list: they
		// are lmm's bookkeeping, which alone names no unknown game, so a
		// game with nothing else recorded would otherwise keep them for
		// good. A kept game keeps its own.
		configured, err := s.configuredGames()
		if err != nil {
			return result, err
		}
		keep := make([]string, 0, len(configured)+len(result.Kept))
		for id := range configured {
			keep = append(keep, id)
		}
		for _, g := range result.Kept {
			keep = append(keep, g.GameID)
		}
		if _, err := s.db.ForgetDirBaselinesExcept(ctx, keep); err != nil {
			return result, err
		}
	}
	return result, nil
}

// sameGamePrune reports whether two plans' games hold the same records
// and decisions.
func sameGamePrune(a, b []UnknownGame) bool {
	return slices.EqualFunc(a, b, func(x, y UnknownGame) bool {
		return x.GameID == y.GameID && x.Removable == y.Removable &&
			x.DeployRecords == y.DeployRecords && x.HeldRecords == y.HeldRecords &&
			slices.Equal(x.Mods, y.Mods)
	})
}
