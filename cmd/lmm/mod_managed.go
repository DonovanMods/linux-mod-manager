package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/spf13/cobra"
)

// modManagedBy and modManagedUnset are `lmm mod set-managed`'s --by and
// --unset (#684).
var (
	modManagedBy    string
	modManagedUnset bool
)

var modSetManagedCmd = &cobra.Command{
	Use:   "set-managed <mod-id>",
	Short: "Mark a mod as managed by another program, or turn that off",
	Long: `Hand an installed mod to another program that keeps it up to date - an
addon's own updater, a game launcher, a tool that updates itself.

lmm keeps tracking and showing the mod, and leaves its files alone: deploy,
profile switch and apply, purge and uninstall never write, remove or take
them over (uninstall only stops tracking it). 'lmm update' does not check
it, and 'lmm verify' checks only that its files are there. Conflict
detection still knows its paths, and its line in the game's plugin or
load-order list stays as it is. Enabling, disabling, updating, rolling back,
relinking, installing or importing it is refused until you turn the state
off.

The state is the game's, not one profile's: every profile's copy of the mod
takes it, since they all share the game folder.

--by names the program (free text, shown beside the mod).

--unset makes it an ordinary lmm-managed mod again. Nothing on disk
changes: files the other program replaced count as yours under lmm's
usual rule - kept, never overwritten - until you restore lmm's copy with
'lmm mod restore', which --unset names when there are any.

Examples:
  lmm mod set-managed 26886 --game wow --by "TradeSkillMaster app"
  lmm mod set-managed 26886 --game wow --unset`,
	Args: cobra.ExactArgs(1),
	RunE: runModSetManaged,
}

func init() {
	modSetManagedCmd.Flags().StringVar(&modManagedBy, "by", "", "the program that manages the mod (free text)")
	modSetManagedCmd.Flags().BoolVar(&modManagedUnset, "unset", false, "make the mod managed by lmm again")
	modSetManagedCmd.MarkFlagsMutuallyExclusive("by", "unset")
	modCmd.AddCommand(modSetManagedCmd)
}

func runModSetManaged(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doModSetManaged(ctx, service, game, args[0])
	})
}

// doModSetManaged sets or clears modID's managed-by-another-program state
// (#684).
func doModSetManaged(ctx context.Context, service *core.Service, game *domain.Game, modID string) error {
	profileName, err := resolveModTarget(ctx, service, game, modID)
	if err != nil {
		return err
	}
	if _, err := service.GetInstalledMod(ctx, modSource, modID, game.ID, profileName); err != nil {
		return fmt.Errorf("mod not found: %s", modID)
	}

	var result *core.ManagedElsewhereResult
	if modManagedUnset {
		result, err = service.ClearModManagedElsewhere(ctx, modSource, modID, game.ID, profileName)
	} else {
		result, err = service.SetModManagedElsewhere(ctx, modSource, modID, game.ID, profileName, modManagedBy)
	}
	if err != nil {
		if errors.Is(err, core.ErrNotManagedElsewhere) {
			return fmt.Errorf("%s is not managed by another program", modID)
		}
		return err
	}

	// Ruling 15: the ManagedElsewhereResult document.
	if jsonOutput {
		return emitJSON(result)
	}
	// The notes are warnings (a profile write that did not land), so they
	// are printed whatever --verbose says.
	for _, note := range result.Notes {
		fmt.Fprintln(os.Stderr, colorYellow(domain.SanitizeLine(note)))
	}
	name := domain.SanitizeLine(result.Mod.Name)
	if modManagedUnset {
		fmt.Printf("%s %s: managed by lmm again\n", colorGreen("✓"), name)
		switch {
		case result.ReplacedFiles != nil:
			// #683: the files the other program replaced, and the restore
			// that puts lmm's back - offered, never run from here.
			fmt.Printf("  lmm claims its %d deployed path(s) again.\n", result.FilesReturned)
			fmt.Printf("  %s\n", domain.SanitizeLine(result.ReplacedFiles.Note))
		case result.FilesReturned > 0:
			fmt.Printf("  lmm claims its %d deployed path(s) again. A file the other program replaced\n", result.FilesReturned)
			fmt.Println("  is kept as yours, never overwritten, until you restore lmm's copy.")
		default:
			fmt.Printf("  Not deployed by lmm yet: run 'lmm deploy' to deploy it (files already there are kept as yours).\n")
		}
		return nil
	}
	fmt.Printf("%s %s: managed by %s\n", colorGreen("✓"), name, domain.SanitizeLine(result.Mod.ManagedByLabel()))
	fmt.Println("  lmm keeps tracking it and leaves its files alone: no deploys, updates or")
	fmt.Printf("  content checks. 'lmm mod set-managed %s --unset' turns this off.\n", modID)
	return nil
}
