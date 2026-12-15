package main

import (
	"context"
	"fmt"
	"os"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/spf13/cobra"
)

var (
	restoreYes    bool
	restoreDryRun bool
)

var modRestoreCmd = &cobra.Command{
	Use:   "restore <mod-id>",
	Short: "Put a mod's own files back where they were replaced outside lmm",
	Long: `Put a mod's own deployed files back where something other than lmm replaced
or changed them - you, or another program such as an addon's own updater.

lmm never overwrites a file it did not put there: a deploy, an update and
'lmm verify --fix' all leave such files in place, so the game keeps them
instead of the mod's version. 'lmm verify' names them, one line per mod. This
command is how you take the mod's version back: it lists every file it will
overwrite, asks, and then replaces exactly those files with the mod's own.
What is there now is lost.

If any listed file changes between the list and your answer, nothing is
overwritten; run the command again to see what is there now. A directory
where a file should be is never removed - it is listed as skipped.

It acts on the active profile, whose files the game directory holds.

See also: lmm mod restore-set-aside, which puts back the files a reset
installation ('lmm mod reinstall --reset') set aside.

Examples:
  lmm mod restore 26886
  lmm mod restore 26886 -s curseforge --dry-run
  lmm mod restore 26886 --yes`,
	Args: cobra.ExactArgs(1),
	RunE: runModRestore,
}

func init() {
	modRestoreCmd.Flags().BoolVarP(&restoreYes, "yes", "y", false, "overwrite the listed files without asking")
	modRestoreCmd.Flags().BoolVar(&restoreDryRun, "dry-run", false, "list the files a restore would overwrite without changing anything")
	modCmd.AddCommand(modRestoreCmd)
}

func runModRestore(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doModRestore(ctx, service, game, args[0])
	})
}

func doModRestore(ctx context.Context, service *core.Service, game *domain.Game, modID string) error {
	profileName, err := resolveProfile(ctx, service, game.ID, modProfile)
	if err != nil {
		return err
	}
	plan, err := service.PlanRestoreReplaced(ctx, game, profileName, modSource, modID)
	if err != nil {
		return err
	}
	if restoreDryRun {
		if jsonOutput {
			return emitJSON(plan)
		}
		renderRestorePlan(plan, true)
		return nil
	}
	if !plan.HasWork() {
		if jsonOutput {
			return emitJSON(&core.RestoreReplacedResult{
				Mod:      domain.ModReference{SourceID: plan.Mod.SourceID, ModID: plan.Mod.ID, Version: plan.Mod.Version},
				Name:     plan.Mod.Name,
				Restored: []core.ReplacedPath{},
			})
		}
		renderRestorePlan(plan, false)
		return nil
	}
	// The one flow that overwrites files lmm judges the user's: it always
	// asks, unless --yes answered first.
	if !restoreYes {
		if !jsonOutput {
			renderRestorePlan(plan, false)
			fmt.Print("\nOverwrite these files? [y/N] ")
		}
		response, err := readPromptLine()
		if err != nil {
			return err
		}
		if response != "y" && response != "yes" {
			return ErrCancelled
		}
	}
	sink := func(e core.Event) {
		if w, ok := e.(core.WarningEvent); ok && !jsonOutput {
			fmt.Fprintf(os.Stderr, "Warning: %s\n", w.Message)
		}
	}
	result, err := service.ApplyRestoreReplaced(ctx, game, plan, sink)
	if err != nil {
		return err
	}
	if jsonOutput {
		return emitJSON(result)
	}
	fmt.Printf("%s Restored %d file(s) of %s\n", colorGreen("✓"), len(result.Restored), result.Name)
	return nil
}

// renderRestorePlan prints what a restore would overwrite and skip. dryRun
// heads it as a dry run.
func renderRestorePlan(plan *core.RestoreReplacedPlan, dryRun bool) {
	if dryRun {
		fmt.Println("(dry run)")
	}
	if !plan.HasWork() && len(plan.Skipped) == 0 {
		fmt.Printf("Nothing to restore: no file of %s was replaced outside lmm.\n", plan.Mod.Name)
		return
	}
	if plan.HasWork() {
		fmt.Println(plan.Note)
		fmt.Printf("Would overwrite %d file(s):\n", len(plan.Restore))
		for _, p := range plan.Restore {
			fmt.Printf("  %s\n", p)
		}
	}
	if len(plan.Skipped) > 0 {
		fmt.Printf("Would leave %d file(s):\n", len(plan.Skipped))
		for _, p := range plan.Skipped {
			fmt.Printf("  %s (%s)\n", p, p.Reason)
		}
	}
}
