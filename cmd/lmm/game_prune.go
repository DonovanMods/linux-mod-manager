package main

// game_prune.go is `lmm game prune` (#687): removing lmm's records of a
// game id games.yaml does not list - the installed rows an adopt before
// #687 saved under a source's own game id. core.PlanGamePrune is the
// preview and core.ApplyGamePrune the removal; neither touches a file.

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/spf13/cobra"
)

var (
	gamePruneDryRun bool
	gamePruneYes    bool
)

var gamePruneCmd = &cobra.Command{
	Use:   "prune [game-id...]",
	Short: "Remove lmm's records of games games.yaml does not list",
	Long: `Remove lmm's records of game ids that games.yaml does not list: the
installed mods recorded under such an id, in every profile, their deploy
records, manual-only marks and cached file lists. An adopt in earlier
versions could save a mod under its source's own game id (CurseForge's
"1" for World of Warcraft) instead of the game's; 'lmm game list' says
when lmm holds such records.

Without arguments it covers every such game id. It removes records only,
never a file: lmm has no folders for a game it has no configuration for,
and the game's snapshots and any cache folder for its id are left where
they are. Records of files another program manages (held records) are
removed with their mod and the files stay. When unsure it keeps a game's
records and says why: its profiles are still in the config directory, or
files lmm deployed are still on disk under a folder that exists and no
configured game records them, or lmm cannot place them without the game.
Add the game back and run 'lmm purge', or delete the files it names, then
prune again.

--dry-run lists exactly what would be removed without removing anything
or prompting. Under --json without --dry-run, pass --yes: a prompt cannot
be answered.

Examples:
  lmm game prune --dry-run
  lmm game prune 1
  lmm game prune --yes --json`,
	RunE: runGamePrune,
}

func init() {
	gamePruneCmd.Flags().BoolVar(&gamePruneDryRun, "dry-run", false, "list what would be removed without removing anything")
	gamePruneCmd.Flags().BoolVarP(&gamePruneYes, "yes", "y", false, "skip the confirmation prompt")
	gameCmd.AddCommand(gamePruneCmd)
}

func runGamePrune(cmd *cobra.Command, args []string) error {
	return withService(cmd, func(ctx context.Context, svc *core.Service) error {
		return doGamePrune(ctx, svc, args)
	})
}

func doGamePrune(ctx context.Context, svc *core.Service, ids []string) error {
	plan, err := svc.PlanGamePrune(ctx, ids)
	if err != nil {
		return err
	}
	// Ruling 15: --dry-run --json is the plan document.
	if gamePruneDryRun && jsonOutput {
		return emitJSON(plan)
	}
	removable := 0
	for _, g := range plan.Games {
		if g.Removable {
			removable++
		} else if !jsonOutput {
			fmt.Fprintf(os.Stderr, "Warning: kept lmm's records of %s: %s\n", domain.SanitizeLine(g.GameID), domain.SanitizeLine(g.KeptReason))
		}
	}
	if removable == 0 {
		if jsonOutput {
			return emitJSON(&core.GamePruneResult{Games: []string{}, Kept: plan.Games})
		}
		fmt.Println("Nothing to prune: lmm holds no removable records of a game games.yaml does not list.")
		return nil
	}
	if !jsonOutput {
		renderGamePrunePlan(plan)
	}
	if gamePruneDryRun {
		fmt.Println("\n(dry-run: nothing removed)")
		return nil
	}
	if !gamePruneYes {
		if !jsonOutput {
			fmt.Print("\nRemove these records? No file is touched. [y/N] ")
		}
		response, err := readPromptLine()
		if err != nil {
			return err
		}
		if response != "y" && response != "yes" {
			return ErrCancelled
		}
	}
	result, err := svc.ApplyGamePrune(ctx, plan)
	if err != nil {
		return err
	}
	if jsonOutput {
		return emitJSON(result)
	}
	removed := make([]string, 0, len(result.Games))
	for _, id := range result.Games {
		removed = append(removed, domain.SanitizeLine(id))
	}
	fmt.Printf("\n✓ Removed lmm's records of %s (%s).\n", strings.Join(removed, ", "), countOf(result.Mods, "installed mod", "installed mods"))
	return nil
}

// renderGamePrunePlan lists a game prune's removable records by game.
func renderGamePrunePlan(plan *core.GamePrunePlan) {
	fmt.Println("Records of game ids games.yaml does not list (no file is touched):")
	for _, g := range plan.Games {
		if !g.Removable {
			continue
		}
		fmt.Printf("\n%s:\n", domain.SanitizeLine(g.GameID))
		for _, m := range g.Mods {
			label := domain.ModKey(m.SourceID, m.ModID)
			if m.Name != "" {
				label = m.Name + " (" + label + ")"
			}
			fmt.Printf("  - %s in %s\n", domain.SanitizeLine(label), domain.SanitizeLine(m.Profile))
		}
		if g.DeployRecords > 0 {
			fmt.Printf("  - %s of files lmm deployed that are no longer on disk, or that a configured game records too\n", countOf(g.DeployRecords, "deploy record", "deploy records"))
		}
		if g.HeldRecords > 0 {
			fmt.Printf("  - %s of another program's files (they stay on disk)\n", countOf(g.HeldRecords, "held record", "held records"))
		}
	}
}

// warnUnknownGames follows `lmm game list` with the game ids lmm holds
// records for that games.yaml does not list, and the prune (#687). On
// stderr, so the table on stdout stays one table; a read that fails says
// nothing, as the list itself does not depend on it.
func warnUnknownGames(ctx context.Context, svc *core.Service) {
	unknown, err := svc.UnknownGames(ctx)
	if err != nil || len(unknown) == 0 {
		return
	}
	ids := make([]string, 0, len(unknown))
	for _, g := range unknown {
		ids = append(ids, domain.SanitizeLine(g.GameID))
	}
	fmt.Fprintf(os.Stderr, "\nlmm holds records for %s games.yaml does not list (%s): see 'lmm game prune --dry-run'.\n",
		countOf(len(unknown), "game id", "game ids"), strings.Join(ids, ", "))
}
