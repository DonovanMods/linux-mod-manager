package main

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
	uninstallSource  string
	uninstallProfile string
	uninstallKeep    bool
	uninstallForce   bool
	uninstallDryRun  bool
)

var uninstallCmd = &cobra.Command{
	Use:   "uninstall <mod-id>",
	Short: "Uninstall a mod",
	Long: `Uninstall a mod from the specified profile.

By default, the mod files are removed from the game directory and the cache.
Use --keep-cache to preserve the cached files for potential reinstallation.

Without -s/--source, every installed mod in the profile is searched for a
matching ID and the first hit is used; if the same ID is installed from
more than one source, pass -s/--source to name the one you mean. Use
--force to continue uninstalling even if an uninstall hook fails.

Use --dry-run to print what the uninstall would do - which mod it resolves
to, which files would leave the game directory, what happens to the cache -
without changing anything.

Examples:
  lmm uninstall 12345 --game skyrim-se
  lmm uninstall 12345 --game skyrim-se --profile survival
  lmm uninstall 12345 --game skyrim-se --keep-cache
  lmm uninstall 12345 --game skyrim-se --dry-run
  lmm uninstall 12345 --game skyrim-se --source curseforge`,
	Args: cobra.ExactArgs(1),
	RunE: runUninstall,
}

func init() {
	uninstallCmd.Flags().StringVarP(&uninstallSource, "source", "s", "", "mod source (if omitted, searches all sources for mod ID)")
	uninstallCmd.Flags().StringVarP(&uninstallProfile, "profile", "p", "", "profile to uninstall from (default: active profile)")
	uninstallCmd.Flags().BoolVar(&uninstallKeep, "keep-cache", false, "keep cached mod files")
	uninstallCmd.Flags().BoolVarP(&uninstallForce, "force", "f", false, "continue even if hooks fail")
	uninstallCmd.Flags().BoolVar(&uninstallDryRun, "dry-run", false, "print what the uninstall would do without changing anything")

	rootCmd.AddCommand(uninstallCmd)
}

func runUninstall(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doUninstall(ctx, service, game, args[0])
	})
}

func doUninstall(ctx context.Context, service *core.Service, game *domain.Game, modID string) error {
	// Determine profile
	profileName, err := resolveProfile(ctx, service, game.ID, uninstallProfile)
	if err != nil {
		return err
	}

	if verbose && !jsonOutput {
		fmt.Printf("Uninstalling mod %s from %s (profile: %s)...\n", modID, game.Name, profileName)
	}

	// -s names a source the game must actually have configured. This check
	// stays here, ahead of the plan: it validates a CLI flag against the
	// game's config, not the installed set, and its refusal must still be
	// the first thing a bad -s produces.
	if uninstallSource != "" && uninstallSource != domain.SourceLocal {
		if _, ok := game.SourceIDs[uninstallSource]; !ok {
			return fmt.Errorf("source %q is not configured for %s", uninstallSource, game.Name)
		}
	}

	opts := core.UninstallOptions{
		KeepCache: uninstallKeep,
		Force:     uninstallForce,
		SkipHooks: noHooks,
	}

	// PlanUninstall resolves the mod - the named source's copy, or (bare
	// ID) the first installed mod carrying that ID - and carries both
	// not-found wordings this command has always printed.
	plan, err := service.PlanUninstall(ctx, game, profileName, uninstallSource, modID, opts)
	if err != nil {
		return err
	}

	if uninstallDryRun {
		// Ruling 15: the plan document itself, never its rendering.
		if jsonOutput {
			return emitJSON(plan)
		}
		renderUninstallPlan(plan, profileName)
		return nil
	}

	result, err := service.ApplyUninstall(ctx, game, plan, opts)
	if err != nil {
		// ApplyUninstall's error-path convention returns any diagnostics
		// accumulated before the fatal error alongside it (see
		// UninstallResult's doc comment); print them now, or they'd
		// otherwise be lost even though they already happened.
		printUninstallDiagnostics(result)
		return err
	}

	printUninstallDiagnostics(result)

	// Ruling 15: the Result document, in place of the console readout
	// below - which only restates data the document already carries.
	if jsonOutput {
		return emitJSON(result)
	}

	// #269: "Uninstalled" would claim more than happened - lmm removed its
	// own tracking and Steam still has the item. The note is printed
	// unconditionally here rather than left to result.Notes, which only
	// reach stdout under --verbose.
	if plan.External {
		fmt.Printf("✓ Stopped tracking: %s\n", plan.Mod.Name)
		fmt.Printf("  Removed from profile: %s\n", profileName)
		fmt.Printf("  %s\n", core.UninstallExternalNoteFor(&plan.Mod))
		return nil
	}

	fmt.Printf("✓ Uninstalled: %s\n", plan.Mod.Name)
	fmt.Printf("  Removed from profile: %s\n", profileName)
	if result.RecordedOnly {
		printRecordedOnlyRemoval(profileName, result.ActiveProfile, result.Removed, result.Kept)
	}
	printStrandedUninstallHint(game.ID, profileName, result.Stranded, false)

	if uninstallKeep {
		fmt.Println("  Cache files preserved")
	} else if len(result.CacheUsedBy) > 0 {
		fmt.Printf("  Cache files kept: %s\n", usedByText(result.CacheUsedBy, "them"))
	}

	return nil
}

// printRecordedOnlyRemoval says what an uninstall or a disable did for a
// profile that is not the game's active one (#462): the game directory holds
// the active profile's mods, so only the files profile alone recorded went,
// and the rest were left - each with why.
func printRecordedOnlyRemoval(profile, active string, removed []string, kept []core.PurgeKeptPath) {
	fmt.Printf("  %s is not the active profile (%s is), so only files it alone recorded deploying were removed: %d\n",
		profile, active, len(removed))
	if verbose {
		for _, path := range removed {
			fmt.Printf("    - %s\n", path)
		}
	}
	for _, k := range kept {
		fmt.Print("  ")
		printKeptPaths([]core.PurgeKeptPath{k})
	}
}

// printStrandedUninstallHint says why a one-mod uninstall's count can be
// zero after a mod_path move: those records point outside the current game
// directory, and only a profile purge can remove them where they were
// deployed (#451, #488).
func printStrandedUninstallHint(gameID, profile string, stranded []core.PurgeStrandedPath, dryRun bool) {
	if len(stranded) == 0 {
		return
	}
	state := "are left"
	if len(stranded) == 1 {
		state = "is left"
	}
	if dryRun {
		state = "would be left"
	}
	fmt.Printf("  %d file(s) deployed under an earlier mod_path %s for `lmm purge -p %s --game %s`\n",
		len(stranded), state, core.ShellQuoteArg(profile), core.ShellQuoteArg(gameID))
}

// usedByText says which installed rows still use a cache entry an
// uninstall keeps for them (core.UninstallResult.CacheUsedBy).
func usedByText(usedBy []string, object string) string {
	verb := "uses"
	if len(usedBy) > 1 {
		verb = "use"
	}
	return fmt.Sprintf("%s still %s %s", strings.Join(usedBy, ", "), verb, object)
}

// renderUninstallPlan prints a core.UninstallPlan under a "(dry run)"
// header. Every line here is new output behind the new --dry-run flag, so no
// existing invocation is affected; the wording deliberately mirrors the live
// path's own ("Cache files preserved" verbatim, "Removed from profile" in
// its would-be form) so a user can map a dry run onto the real thing.
//
// The mod is named with its source (`Mod A (src:a)`) because that is the
// answer a bare-ID uninstall's dry run exists to give: which of several
// same-ID mods the first-match rule picked. The file list is a count always,
// and the paths themselves under --verbose, matching `deploy --dry-run`'s
// treatment of its own per-mod paths.
//
// UninstallPlan.Files is the undeploy step's own removal set. On a
// DeployCompile game the uninstall ALSO resyncs the profile's merged
// artifact afterwards (rebuilding it, or removing it once the last merge
// source is gone) - an effect Files cannot express, so it gets a line of
// its own rather than letting the file count read as the whole story. That
// line comes from plan.MergedArtifact and is printed only when the sync
// would actually change something (Ruling 8): a compile game whose
// uninstall target is not a merge source gets no line at all.
//
// Exit code: like `deploy --dry-run`, a dry run that renders successfully
// returns nil. A mod that cannot be resolved at all is still a PlanUninstall
// error and fails normally, exactly as the live path does.
func renderUninstallPlan(plan *core.UninstallPlan, profileName string) {
	fmt.Printf("Uninstall plan for profile %q (dry run)\n\n", profileName)

	fmt.Printf("Would uninstall: %s (%s)\n", plan.Mod.Name, domain.ModKey(plan.Mod.SourceID, plan.Mod.ID))
	fmt.Printf("  Would remove from profile: %s\n", profileName)
	if plan.External {
		// #269: neither of the two lines below is TRUE of an external mod -
		// lmm deploys none of its files and holds no cache entry for it, so
		// printing "0 file(s)" and "Cache entry would be deleted" would
		// invite the reader to conclude the wrong thing about what
		// "uninstall" is about to do. Say what it really does instead, and
		// name where the item stays.
		fmt.Printf("  %s\n", core.UninstallExternalNoteFor(&plan.Mod))
		if plan.Mod.ExternalPath != "" {
			fmt.Printf("  Location: %s\n", plan.Mod.ExternalPath)
		}
	} else {
		if plan.RecordedOnly {
			fmt.Printf("  %s is not the active profile (%s is): only files %s alone recorded deploying are removed, and no hooks run\n",
				profileName, plan.ActiveProfile, profileName)
		}
		fmt.Printf("  Would remove %d file(s) from the game directory\n", len(plan.Files))
		if verbose {
			for _, f := range plan.Files {
				fmt.Printf("    - %s\n", f)
			}
		}
		// #683: what the apply leaves, counted by the apply's judgement.
		printRemovalKept("  ", plan.Kept)
		printStrandedUninstallHint(plan.Mod.GameID, profileName, plan.Stranded, true)
		printHandOffs("  ", plan.Handoffs) // #638
		switch {
		case plan.KeepCache:
			fmt.Println("  Cache files preserved")
		case len(plan.CacheUsedBy) > 0:
			// #445 gate 2, G2-2: another row still uses the entry.
			fmt.Printf("  Cache entry kept: %s\n", usedByText(plan.CacheUsedBy, "it"))
		default:
			fmt.Println("  Cache entry would be deleted")
		}
	}
	if e := plan.MergedArtifact; e != nil {
		if e.Action == core.MergedArtifactRemove {
			fmt.Println("  The profile's merged artifact would be removed afterwards")
		} else {
			fmt.Println("  The profile's merged artifact would be resynced afterwards")
		}
	}

	if len(plan.Hooks) > 0 {
		fmt.Printf("\nHooks that would run: %s\n", strings.Join(plan.Hooks, ", "))
	}
}

// printUninstallDiagnostics prints result's accumulated diagnostics using
// the display contract documented on core.UninstallResult: Notes go to
// stdout, only under --verbose (each entry already carries its historical
// prefix word); Warnings go to stderr, unconditionally. Safe to call with a
// nil result (nothing to print) - result is nil only when ApplyUninstall
// failed before it could allocate the result struct.
func printUninstallDiagnostics(result *core.UninstallResult) {
	// Ruling 15: under --json the run emits one document and nothing else,
	// so neither the --verbose notes nor the unconditional stderr warnings
	// are printed - the Result document carries both slices verbatim. The
	// guard lives here, not at the call sites, because the error path calls
	// this too (and reportError, not this function, owns that document).
	if result == nil || jsonOutput {
		return
	}

	if verbose {
		for _, n := range result.Notes {
			fmt.Printf("  %s\n", n)
		}
	}

	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %v\n", w)
	}
}
