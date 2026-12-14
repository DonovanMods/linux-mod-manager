package main

// profile_remove_entry.go is `lmm profile remove-entry` (#687 review):
// removing one profile entry for a mod that is not installed, the narrow
// counterpart of `lmm profile sync`, which rewrites the whole profile.
// core.PlanRemoveProfileEntry is the preview, core.ApplyRemoveProfileEntry
// the write.

import (
	"context"
	"fmt"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/spf13/cobra"
)

var (
	profileRemoveEntryProfile string
	profileRemoveEntryDryRun  bool
	profileRemoveEntryYes     bool
)

var profileRemoveEntryCmd = &cobra.Command{
	Use:   "remove-entry <mod-id|source:mod-id>",
	Short: "Remove one entry for a mod that is not installed from a profile",
	Long: `Remove one entry from a profile: a mod the profile lists that is not
installed under it, such as one 'lmm verify' reports as listed in the
profile but not installed. Every other entry stays as it is. A mod id
that mods of several sources share must be named as source:mod-id.

An installed mod's entry is refused - 'lmm uninstall' removes both - and
so is a collection item left to finish ('lmm profile finish'). 'lmm
profile sync' would remove the entry too, but it rewrites the whole
profile to match what is installed: every other entry with no installed
mod goes, including ones a profile import left for 'lmm profile apply'.

--dry-run says what would be removed without changing anything. Under
--json without --dry-run, pass --yes: a prompt cannot be answered.

Examples:
  lmm profile remove-entry curseforge:26886 --game wow
  lmm profile remove-entry 26886 --profile raid --game wow --dry-run`,
	Args: cobra.ExactArgs(1),
	RunE: runProfileRemoveEntry,
}

func init() {
	profileRemoveEntryCmd.Flags().StringVarP(&profileRemoveEntryProfile, "profile", "p", "", "profile (default: active profile)")
	profileRemoveEntryCmd.Flags().BoolVar(&profileRemoveEntryDryRun, "dry-run", false, "say what would be removed without changing anything")
	profileRemoveEntryCmd.Flags().BoolVarP(&profileRemoveEntryYes, "yes", "y", false, "skip the confirmation prompt")
	profileCmd.AddCommand(profileRemoveEntryCmd)
}

func runProfileRemoveEntry(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, svc *core.Service, game *domain.Game) error {
		return doProfileRemoveEntry(ctx, svc, game, args[0])
	})
}

func doProfileRemoveEntry(ctx context.Context, svc *core.Service, game *domain.Game, arg string) error {
	profile, err := resolveProfile(ctx, svc, game.ID, profileRemoveEntryProfile)
	if err != nil {
		return err
	}
	sourceID, modID := "", arg
	if src, id, ok := strings.Cut(arg, ":"); ok {
		sourceID, modID = src, id
	}
	plan, err := svc.PlanRemoveProfileEntry(ctx, game, profile, sourceID, modID)
	if err != nil {
		return err
	}
	// Ruling 15: --dry-run --json is the plan document.
	if profileRemoveEntryDryRun && jsonOutput {
		return emitJSON(plan)
	}
	key := domain.ModKey(plan.SourceID, plan.ModID)
	if !jsonOutput {
		label := key
		if plan.ModName != "" {
			label = domain.SanitizeLine(plan.ModName) + " (" + key + ")"
		}
		fmt.Printf("Remove %s from %s. It is not installed; no file is touched.\n", label, domain.SanitizeLine(plan.Profile))
		if plan.PendingInstall {
			fmt.Println("The entry is waiting for 'lmm profile apply' to install it.")
		}
	}
	if profileRemoveEntryDryRun {
		fmt.Println("\n(dry-run: nothing changed)")
		return nil
	}
	if !profileRemoveEntryYes {
		if !jsonOutput {
			fmt.Print("Remove it? [y/N] ")
		}
		response, err := readPromptLine()
		if err != nil {
			return err
		}
		if response != "y" && response != "yes" {
			return ErrCancelled
		}
	}
	if err := svc.ApplyRemoveProfileEntry(ctx, plan); err != nil {
		return err
	}
	if jsonOutput {
		return emitJSON(plan)
	}
	fmt.Printf("✓ Removed %s from %s.\n", key, domain.SanitizeLine(plan.Profile))
	return nil
}
