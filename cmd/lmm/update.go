package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/spf13/cobra"
)

var (
	updateSource string
	// updateRefresh is --refresh: bypass a source's own metadata cache for
	// this check (#269). Only the Steam Workshop source caches anything to
	// bypass today, and it caches for hours - so without this there is no
	// way to ask "has Steam published a newer revision in the last minute?".
	updateRefresh bool
	updateProfile string
	updateAll     bool
	updateDryRun  bool
	updateForce   bool
	// updateSkipAll and updateUnskipAll are --skip-all / --unskip-all
	// (#667): #542's per-mod skip, for every offered update at once.
	updateSkipAll   bool
	updateUnskipAll bool
	// updateReset is --reset (#689): install the update and reset the
	// mod's installation - 'lmm mod reinstall --reset' for the update's
	// version.
	updateReset bool
)

// planUpdateResult builds the one-document result `lmm update <mod-id>`
// emits for an outcome core never applied - pinned, up to date, locked, or a
// --dry-run preview. Mod is the profile ref as it stands RIGHT NOW, since
// nothing was written: its Version is the installed version, or the lock's
// target when the ref is locked, and Locked says which. toVersion carries
// what the run would have moved to. The applied branches emit core's own
// UpdateApplyResult instead, whose Mod is the ref actually written.
func planUpdateResult(plan *core.UpdatePlan, toVersion string, status core.UpdateStatus, reason string) *core.UpdateApplyResult {
	ref := domain.ModReference{SourceID: plan.Mod.SourceID, ModID: plan.Mod.ID, Version: plan.Mod.Version, Locked: plan.Locked}
	if plan.Locked {
		ref.Version = plan.LockedVersion
	}
	return &core.UpdateApplyResult{
		Mod:         ref,
		Name:        plan.Mod.Name,
		FromVersion: plan.Mod.Version,
		ToVersion:   toVersion,
		Status:      status,
		Reason:      reason,
	}
}

var updateCmd = &cobra.Command{
	Use:   "update [mod-id]",
	Short: "Check for or apply mod updates",
	Long: `Check for available updates or update specific mods.

Without arguments, checks all installed mods for updates and prints a
table (auto-update-policy mods are then applied automatically; pass --all
to apply every available update). With a mod ID, checks and updates just
that mod. If the same mod ID is installed from more than one source in
the profile, use -s/--source to disambiguate (the error names the sources
in conflict). -s/--source is resolved once up front either way, so on a
game with more than one configured source it also avoids an interactive
source prompt for the bulk check.

--from-file <archive> updates the mod from an archive you downloaded by
hand - for a source that refuses API downloads (e.g. a CurseForge mod
whose author disabled third-party downloads). The source, mod ID, game
and profile come from the installed mod. When the update check advertises
a file, the archive's name is compared with it (case-insensitively,
ignoring a browser's " (1)" duplicate suffix): on a match its version and
file ID are recorded, so later update checks stay correct; another file -
a different flavor or loader's build - is refused unless you pass
--accept-mismatch. Without an advertised file, a file the source lists
under the archive's name supplies them, else the version comes from the
archive's name or --version. The lock and update policy are kept, the
previous version is preserved for 'lmm update rollback', and hooks run as
for any update.

--reset installs one mod's update and resets its installation, as if no
version of it had been installed. This is what mod authors call a fresh
install: the old version's files are removed, the files the mod made
while the game ran (settings, logs, caches lmm can tell are its own) are
set aside - moved, never deleted - and a FOMOD installer asks again, as on
a first install. It is 'lmm mod reinstall --reset' for the new version;
see 'lmm mod reinstall --help', and 'lmm mod restore-set-aside' to put
the files back. Save games are never touched. With --json, --reset prints
the reinstall plan (with --dry-run) or result.

A mod the profile's collection locks (a collection import locks each mod
it pins) is not checked at all: the collection decides its version, so the
check prints one line counting those mods instead of a row apiece, and
'lmm profile sync <profile> --collection' updates them. The collection
itself is checked instead: for a NexusMods collection, one request asks
for its latest revision; for one imported from an https address, a
conditional request sends back the ETag and Last-Modified the address
answered the import with, so an unchanged document costs no download. A
line says whether a newer revision than the installed one is out. A
collection imported from a file can't be checked; the line says so. The
answer is kept for five minutes; --refresh asks again. Unlocking a mod
('lmm mod unlock') makes it yours and returns it to the check. A lock you
set yourself is still checked, and its update shown as locked.

--skip-all skips every update the check offers now - 'lmm mod
skip-update' for each, so nothing is pinned and a newer version is offered
again - and --unskip-all clears every skipped update. Neither takes a mod
ID, --all, --dry-run or --from-file.

If the update check itself fails partway through (e.g. a source outage),
whatever was learned before the failure is still printed and the command
exits non-zero rather than silently claiming success.

For a compile-deploy game (e.g. Icarus), a compiled mod whose game base pak
has changed since it was last compiled ("recompile needed") is checked and
applied through this same command: no new version, just a same-version
recompile against the current base pak.

--json prints exactly one JSON document to stdout, in one of two shapes:
  - Bulk check (no mod ID): {game_id, profile, updates: [...], skipped:
    {pinned, local, locked?, collection?, collection_sync?, updates?},
    error?}. skipped.locked counts the mods the collection locks (never
    checked), skipped.collection names it, and collection_sync says it
    has an origin 'lmm profile sync --collection' updates from.
    collection_revision? is the collection checked as a whole: {name,
    origin, source_id?, installed, latest?, available?, checked, reason?,
    error?, sync?} - origin "source", "url" or "file"; reason "url",
    "file" or "unsupported" when it was not asked. error is
    present when the check itself failed partway through; updates/skipped
    still reflect whatever was learned first. Each updates[] entry carries the whole installed mod
    under "installed_mod" plus "new_version"; "locked": true means the
    update is reported but will not be applied until the lock moves or
    clears, and "recompile_needed": true with a "recompile_reason" marks
    a base-pak staleness row (new_version equals the installed version -
    the mod itself hasn't changed).
  - Single mod (a mod ID given): {mod, name, from_version, to_version,
    changelog, status, reason, warnings, notes}, where "mod" is the
    profile reference {source_id, mod_id, version, locked}. status is one
    of "updated", "up_to_date", "skipped", "available" (--dry-run),
    "recompiled", or "recompile_available" (--dry-run, same-version
    base-pak recompile); reason is set only when status is "skipped"
    ("pinned", "local", or "locked").
  - With --from-file and --dry-run, the update-from-file plan: {archive,
    archive_name, mod, from_version, to_version, file_ids, match,
    matched_file?, match_normalized?, advertised?, locked, refusal?,
    files, hooks, warnings}. match is "advertised", "mismatch", "listed"
    or "none". Without --dry-run, the single-mod document above.
  - With --skip-all or --unskip-all: {game_id, profile, mods: [{source_id,
    mod_id, name, version}], applied, not_applied}, the mods whose skip was
    set (version: the one skipped) or cleared (version: the one the skip
    held); applied counts them.
  - 'update rollback' emits the rollback document: {mod, mod_name,
    from_version, to_version, status, reason, warnings, notes}, with
    status "rolled_back" or "skipped".

Examples:
  lmm update --game skyrim-se                    # Check all mods for updates
  lmm update 12345 --game skyrim-se              # Update specific mod
  lmm update 12345 --game skyrim-se --source nexusmods  # Disambiguate by source
  lmm update --game skyrim-se --all              # Apply all available updates
  lmm update --game skyrim-se --dry-run          # Show what would update
  lmm update --game skyrim-se --skip-all         # Skip every offered update
  lmm update --game skyrim-se --unskip-all       # Offer every skipped update again
  lmm update 12345 --game wow --from-file ~/Downloads/Mod-2.0.zip  # Update from a downloaded archive
  lmm update 12345 --game skyrim-se --reset      # Install the update and reset the installation`,
	Args: cobra.MaximumNArgs(1),
	RunE: runUpdate,
}

var updateRollbackCmd = &cobra.Command{
	Use:   "rollback <mod-id>",
	Short: "Rollback a mod to its previous version",
	Long: `Rollback a mod to the version before the last update.

The previous version must still be available in the cache. If the same
mod ID is installed from more than one source in the profile, use
-s/--source to disambiguate.

--json prints the rollback document (see 'lmm update --help') with status
"rolled_back", or status "skipped" with reason "locked" when the mod is
locked (unlock to roll back; moving the lock does not help, since this
gate refuses whatever version is locked). A locked refusal exits non-zero
in both output modes: nothing was rolled back.

Examples:
  lmm update rollback 12345 --game skyrim-se
  lmm update rollback 12345 --game skyrim-se --source nexusmods`,
	Args: cobra.ExactArgs(1),
	RunE: runUpdateRollback,
}

func init() {
	updateCmd.Flags().StringVarP(&updateSource, "source", "s", "", "mod source for a single-mod update (default: the sole configured source; prompts when several are configured). A bulk check never needs it")
	updateCmd.Flags().StringVarP(&updateProfile, "profile", "p", "", "profile to check (default: active profile)")
	updateCmd.Flags().BoolVar(&updateAll, "all", false, "apply all available updates")
	updateCmd.Flags().BoolVar(&updateDryRun, "dry-run", false, "show what would update without applying")
	updateCmd.Flags().BoolVar(&updateRefresh, "refresh", false, "ask every mod's source again: bypass cached source metadata, locally cached source indexes (Steam Workshop caches for hours; the Thunderstore index for six) and the record of mods unchanged since the last check")
	updateCmd.Flags().BoolVarP(&updateForce, "force", "f", false, "continue even if hooks fail")
	updateCmd.Flags().BoolVar(&updateReset, "reset", false, "install one mod's update and reset its installation: install it as if it had never been installed - set aside the files it made, and ask its installer again")
	updateCmd.Flags().BoolVar(&updateSkipAll, "skip-all", false, "skip every update the check offers now, without pinning (each mod's offer is hidden until a newer version appears)")
	updateCmd.Flags().BoolVar(&updateUnskipAll, "unskip-all", false, "clear every skipped update, so the check offers each again")
	addFomodFlags(updateCmd)

	updateRollbackCmd.Flags().StringVarP(&updateSource, "source", "s", "", "mod source (default: the sole configured source; prompts when several are configured)")
	updateRollbackCmd.Flags().StringVarP(&updateProfile, "profile", "p", "", "profile (default: active profile)")
	updateRollbackCmd.Flags().BoolVarP(&updateForce, "force", "f", false, "continue even if hooks fail")

	updateCmd.AddCommand(updateRollbackCmd)
	rootCmd.AddCommand(updateCmd)
}

func runUpdate(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doUpdate(ctx, service, game, args)
	})
}

func doUpdate(ctx context.Context, service *core.Service, game *domain.Game, args []string) error {
	if err := checkUpdateFromFileFlags(args); err != nil {
		return err
	}
	if err := checkUpdateResetFlags(args); err != nil {
		return err
	}
	if updateSkipAll || updateUnskipAll {
		return doUpdateSkipAll(ctx, service, game, args)
	}
	// #375: the source is resolved inside the single-mod branch below, not
	// here. The bulk check walks every installed mod against ITS OWN
	// recorded source and never reads updateSource, so resolving it up front
	// prompted - and under --json refused outright - for an answer that made
	// no difference, blocking every multi-source game non-interactively.
	// Determine profile
	profileName, err := resolveProfile(ctx, service, game.ID, updateProfile)
	if err != nil {
		return err
	}
	// #462: an update is refused for a profile that is not the game's
	// active one. Ask before the source check, so the refusal is not
	// printed under an update table the run was never going to apply. A
	// plain check - and --all --dry-run, which is one - still runs.
	if len(args) > 0 {
		err = service.CheckDeployTarget(ctx, game.ID, profileName, core.VerbUpdate)
	} else if updateAll && !updateDryRun {
		err = service.CheckDeployTarget(ctx, game.ID, profileName, core.VerbUpdateMany)
	}
	if err != nil {
		return err
	}

	// Get installed mods
	installed, err := service.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return fmt.Errorf("failed to get installed mods: %w", err)
	}
	if installed, err = reconcileExternalRevisions(ctx, service, game, profileName, installed); err != nil {
		return err
	}

	if len(installed) == 0 {
		switch {
		case jsonOutput && len(args) > 0:
			// Fall through to the single-mod lookup below: with nothing
			// installed, candidates stays empty and it reports the same
			// "not found in profile" error as any other absent mod.
		case jsonOutput:
			// Nothing installed: no updates, nothing skipped. emitJSON
			// encodes the nil Updates slice as [].
			return emitJSON(&core.UpdateCheckReport{GameID: game.ID, Profile: profileName})
		default:
			fmt.Println("No mods installed.")
			return nil
		}
	}

	// If specific mod ID provided, update just that mod
	if len(args) > 0 {
		// The single-mod path IS the one that reads the source: it picks
		// between two installed mods sharing an ID (#373's ambiguity).
		if updateSource, err = resolveSource(service, game, updateSource, false); err != nil {
			return err
		}
		modID := args[0]
		var targetMod *domain.InstalledMod
		// Mod IDs are only unique within a source, so the same ID can appear
		// more than once in a profile. Collect every candidate rather than
		// keeping one: naming an arbitrary source would be wrong roughly half
		// the time. Matching on source as well as ID is also what used to make
		// a local mod look absent from its own profile.
		var candidates []*domain.InstalledMod
		for i := range installed {
			if installed[i].ID != modID {
				continue
			}
			if installed[i].SourceID == updateSource {
				targetMod = &installed[i]
				break
			}
			candidates = append(candidates, &installed[i])
		}
		if targetMod == nil {
			switch len(candidates) {
			case 0:
				return fmt.Errorf("mod %s not found in profile %s", modID, profileName)
			case 1:
				if candidates[0].SourceID == domain.SourceLocal && updateFromFile != "" {
					// #530: a local mod has no source to check, but an
					// archive in hand updates it all the same.
					return applyUpdateFromFile(ctx, service, game, candidates[0], profileName)
				}
				if candidates[0].SourceID == domain.SourceLocal {
					// Present, just not checkable — informational, not an error.
					if jsonOutput {
						// The one branch with no plan behind it: a local mod
						// is never planned, so the ref is built from the
						// installed row directly.
						local := candidates[0]
						return emitJSON(&core.UpdateApplyResult{
							Mod:         domain.ModReference{SourceID: local.SourceID, ModID: local.ID, Version: local.Version},
							Name:        local.Name,
							FromVersion: local.Version,
							Status:      core.UpdateSkipped,
							Reason:      "local",
						})
					}
					fmt.Printf("%s is a local mod — no remote source to check for updates.\n", candidates[0].Name)
					return nil
				}
				return fmt.Errorf("mod %s in profile %s belongs to source %q, not %q; retry with --source %s",
					modID, profileName, candidates[0].SourceID, updateSource, candidates[0].SourceID)
			default:
				// #373: the same refusal `uninstall` and `mod edit` now
				// give, through the one shared core error - with the local
				// caveat this command alone has to add.
				sources := make([]string, 0, len(candidates))
				hasLocal := false
				for _, c := range candidates {
					sources = append(sources, c.SourceID)
					if c.SourceID == domain.SourceLocal {
						hasLocal = true
					}
				}
				sort.Strings(sources) // deterministic regardless of install order
				// The local caveat only earns its place when one of the
				// candidates actually is local; on a purely remote ambiguity
				// (nexusmods vs curseforge) it is noise.
				caveat := ""
				if hasLocal {
					caveat = "(local mods cannot be update-checked)"
				}
				return &core.AmbiguousModError{
					ModID: modID, Profile: profileName, Sources: sources,
					Flag: "--source", Caveat: caveat,
				}
			}
		}

		if updateFromFile != "" {
			return applyUpdateFromFile(ctx, service, game, targetMod, profileName)
		}
		if updateReset {
			return doReinstall(ctx, service, game, profileName, targetMod.SourceID, targetMod.ID,
				core.ReinstallPlanOptions{Reset: true, Update: true}, reinstallRun{dryRun: updateDryRun, force: updateForce})
		}
		return applySingleUpdate(ctx, service, game, targetMod, profileName)
	}

	var sink core.EventSink
	if verbose && !jsonOutput {
		// #667 review: the mods actually asked - not the pinned, local or
		// collection-locked ones the check leaves out.
		asked := len(installed)
		if skips, err := service.CountGameUpdateSkips(ctx, game.ID, profileName, installed); err == nil {
			asked -= skips.Total()
		}
		fmt.Printf("Checking %d mod(s) for updates in %s (profile: %s)...\n", asked, game.Name, profileName)
		sink = func(e core.Event) {
			if uc, ok := e.(core.UpdateCheckEvent); ok {
				// Global, not per-source: a two-source check prints 1/5..5/5
				// rather than restarting at 1/3..3/3 for the second source
				// (Ruling 6, #283).
				fmt.Fprintf(os.Stderr, "  %d/%d: %s\n", uc.GlobalIndex, uc.GlobalTotal, truncate(uc.ModName, 60))
			}
		}
	}

	// Check for updates (partial results returned even when some mods fail to
	// fetch) plus, for DeployCompile games, merged-pak staleness (#196/#197) -
	// CheckGameUpdates is the single seam the CLI checks through.
	report, checkErr := service.CheckGameUpdateReport(ctx, game, profileName, installed, sink, core.UpdateCheckOptions{Refresh: updateRefresh})
	// #590: before anything is applied, a gone mod of a source whose IDs can
	// change is re-linked to its one successor, and the check re-run over
	// it. A dry run and a --json check apply nothing, so they re-link
	// nothing either.
	if !updateDryRun && (!jsonOutput || updateAll) {
		report, installed, checkErr = autoRelinkGone(ctx, service, game, profileName, installed, report, checkErr, sink)
	}
	updates := report.Updates
	if checkErr != nil {
		if errors.Is(checkErr, domain.ErrAuthRequired) {
			// The bulk path has no -s/--source of its own since #375, so
			// the remedy names the source whose check actually refused
			// (P1a review F3); the flag is the fallback for the single-mod
			// path, which does read it.
			return authPromptError(cmp.Or(core.AuthRequiredSource(checkErr), updateSource))
		}
		// Surface warning but continue to show partial updates - under
		// --json the same message already reaches the document via
		// the report's ErrorMessage field, so printing it here too
		// would both leak onto stderr and duplicate it (Ruling 15).
		if !jsonOutput {
			fmt.Fprintf(os.Stderr, "Warning: %v\n", checkErr)
		}
	}
	if !jsonOutput {
		printManualOnlyCleared(report)
		printCollectionRevision(report.CollectionRevision, profileName)
	}

	// finish is returned at every exit below rather than bailing out early: a
	// partial check still has results worth printing and auto-updates worth
	// applying, so the non-zero exit has to come after that work, not instead
	// of it. ErrReported because the failure is already on stderr (or in the
	// JSON document) and Execute must not print it twice.
	finish := func() error {
		if checkErr != nil {
			return fmt.Errorf("update check incomplete: %w", ErrReported)
		}
		return nil
	}

	if len(updates) == 0 {
		if jsonOutput {
			// The SECOND document `--all --json` can emit (M5, unit 8 gate
			// review - now named in README's --json table rather than left
			// for a consumer to discover). With nothing to apply this never
			// enters the batch, and the check report is the more useful
			// answer: its skipped{} counts the mods that were never
			// checked (pinned, local), which an empty
			// UpdateBatchResult would lose. The two are discriminable -
			// only the batch result carries "applied".
			if err := emitJSON(report); err != nil {
				return err
			}
			return finish()
		}
		// "All mods are up to date" would be false if the only reason there is
		// nothing to report is that every mod was skipped. An empty profile
		// returned earlier, so len(installed) is non-zero here.
		printExternalCheckWarnings(report)
		skips := report.Skipped
		if skips.Total() == len(installed) {
			printSkipped(skips, profileName)
			printExternalMissing(report)
			printCatalogMissing(service, report)
			return finish()
		}
		// A failed check produces no updates too. Claiming currency here would
		// repeat the defect this whole command's reporting was fixed for: the
		// warning goes to stderr, so a caller reading stdout would see only a
		// false success.
		if checkErr != nil {
			fmt.Println("Update check did not complete — see the warning above. No results to report.")
		} else if report.Skipped.Updates > 0 {
			// #542: every update found was skipped - not "up to date".
			fmt.Println("No updates to apply.")
		} else {
			fmt.Println("All mods are up to date.")
		}
		printUnchanged(report.Unchanged, "lmm update --refresh") // #672
		if skips.Total() > 0 {
			fmt.Println()
			printSkipped(skips, profileName)
		}
		printSkippedUpdates(service, report)
		printExternalMissing(report)
		printCatalogMissing(service, report)
		return finish()
	}

	// A bulk `--json` run without --all is a CHECK: it emits the check
	// document and applies nothing, exactly as it always has. --all is the
	// one instruction that says otherwise, and since #324 it is honoured
	// under --json too (it was silently ignored before) - that run emits
	// UpdateBatchResult below instead. A --dry-run never applies, so it
	// stays on the check document whatever else was passed.
	if jsonOutput && (!updateAll || updateDryRun) {
		if err := emitJSON(report); err != nil {
			return err
		}
		return finish()
	}

	// The selection this run would apply, in the check's own order: every
	// auto-policy row (that is what the policy means), plus every remaining
	// row when --all was passed. Locked rows are DELIBERATELY included -
	// core's batch skips them with its own refusal sentence (#97), which is
	// what feeds the combined "N locked mod(s) not applied" line below; the
	// same is true of external rows, which get their own line (#269).
	// Before #324 this loop filtered them out itself and serve's did not,
	// which is exactly the divergence core now owns.
	var selection []string
	var autoUpdates []domain.Update
	// skippedCandidates counts the rows that were CANDIDATES for this run -
	// auto-policy rows always, notify-policy rows only under --all - but
	// which core's batch will decline to attempt (locked, #97; external,
	// #269; manual-only, #543), so the header below counts what will really
	// be attempted.
	skippedCandidates := 0
	for _, update := range updates {
		auto := update.InstalledMod.UpdatePolicy == domain.UpdateAuto
		if !auto && !updateAll {
			continue
		}
		if auto && !update.Locked && !update.InstalledMod.ManualOnly {
			autoUpdates = append(autoUpdates, update)
		}
		if update.Locked || update.InstalledMod.External || update.InstalledMod.ManualOnly {
			skippedCandidates++
		}
		selection = append(selection, domain.ModKey(update.InstalledMod.SourceID, update.InstalledMod.ID))
	}

	if !jsonOutput {
		printExternalCheckWarnings(report)
		if err := printUpdateTable(service, updates, autoUpdates); err != nil {
			return err
		}

		fmt.Printf("\n%s\n", colorYellow(fmt.Sprintf("%d update(s) available.", len(updates))))
		printUnchanged(report.Unchanged, "lmm update --refresh") // #672
		if skips := report.Skipped; skips.Total() > 0 {
			fmt.Println()
			printSkipped(skips, profileName)
		}
		printSkippedUpdates(service, report)
		printExternalMissing(report)
		printCatalogMissing(service, report)
		printUpdateChangelogs(service, updates)

		// Dry run mode - just show what would happen
		if updateDryRun {
			if len(autoUpdates) > 0 {
				fmt.Printf("\nWould auto-update %d mod(s):\n", len(autoUpdates))
				for _, u := range autoUpdates {
					// #428: the same Workshop-revision-date rule
					// printUpdateTable applies to the CURRENT/AVAILABLE
					// columns.
					wv := workshopVersioned(service, &u.InstalledMod.Mod, u.InstalledMod.SourceExternal())
					fmt.Printf("  - %s %s → %s\n", u.InstalledMod.Name,
						displayModVersion(wv, u.InstalledMod.Version, u.InstalledMod.UpdatedAt),
						displayUpdateTarget(wv, u.NewVersion))
				}
			}
			fmt.Println("\nUse without --dry-run to apply updates.")
			return finish()
		}
	}

	if len(selection) == 0 {
		return finish()
	}

	result, err := applyUpdateBatch(ctx, service, game, profileName, updates, selection, len(selection)-skippedCandidates)
	if err != nil {
		return err
	}
	// A partial check failure would otherwise vanish once the run moves past
	// the check-only report: the stderr warning above is suppressed under
	// --json (Ruling 15), and UpdateBatchResult carries no error unless told
	// to - so the caller could not tell "everything was checked and applied"
	// from "half the sources never answered" (#324 review, Important 3).
	if checkErr != nil {
		result.ErrorMessage = checkErr.Error()
	}
	// #627: the same for what the check cleared - printed above under
	// text, and the check document is not emitted under --json.
	result.ManualOnlyCleared = report.ManualOnlyCleared

	if jsonOutput {
		if err := emitJSON(result); err != nil {
			return err
		}
		return finish()
	}

	printBatchSkips(result.Skipped)
	printBatchDownloadPages(result.Failed)

	return finish()
}

// printBatchDownloadPages lists the page of each mod whose download failed in
// a bulk update (#513), so the user can fetch those by hand: the per-item
// "✗" lines already said what failed, this says where to go. A failure that
// was not a download, or whose mod gave no usable page, is left out.
func printBatchDownloadPages(failed []core.UpdateBatchFailure) {
	var lines []string
	for _, f := range failed {
		if f.ModURL != "" {
			lines = append(lines, fmt.Sprintf("  %s: %s", f.Name, f.ModURL))
		}
	}
	if len(lines) == 0 {
		return
	}
	fmt.Printf("\nDownload it manually from:\n%s\n", strings.Join(lines, "\n"))
}

// printBatchSkips renders the batch's declined rows, split by WHY they were
// declined - the two have different remedies, and one combined line could
// only advise on one of them.
//
// #97: one combined report for every locked mod the batch declined to
// attempt - auto-policy rows always land here; --all's notify-policy rows
// only do when --all was actually passed. Read straight off the batch's own
// Skipped list rather than re-derived, so the CLI and the web UI can never
// disagree about which mods a lock actually stopped.
//
// Unit Q re-review N2: ApplyUpdate refuses on ref.Locked alone (see
// applySingleUpdate's identical remedy), so "move the lock" is a no-op here
// too - unlock is the only remedy, matching the per-mod path.
//
// #269: an EXTERNAL row is skipped for a reason the user cannot act on at
// all - Steam applies a Workshop update itself - so it gets the design's
// own sentence rather than "unlock to update", which would be nonsense.
func printBatchSkips(skipped []core.UpdateApplyResult) {
	var locked, external []string
	var manual, reanswer []core.UpdateApplyResult
	for _, sk := range skipped {
		if sk.FomodReanswer {
			reanswer = append(reanswer, sk)
			continue
		}
		if sk.ManualOnly {
			manual = append(manual, sk)
			continue
		}
		if sk.Mod.Locked {
			locked = append(locked, sk.Name)
			continue
		}
		external = append(external, sk.Name)
	}
	if len(locked) > 0 {
		fmt.Printf("\n%d locked mod(s) not applied: %s — unlock to update.\n", len(locked), strings.Join(locked, ", "))
	}
	if len(external) > 0 {
		fmt.Printf("\n%d Steam Workshop item(s) not applied: %s — Steam applies these itself\n", len(external), strings.Join(external, ", "))
		fmt.Println("the next time you launch the game.")
	}
	printManualOnlySkips(manual)
	printFomodReanswerSkips(reanswer)
}

// printFomodReanswerSkips is #615's block: each mod the batch declined
// because its new version's FOMOD installer no longer fits the recorded
// choices, with the single-mod update that asks them again. Silent when
// there are none.
func printFomodReanswerSkips(reanswer []core.UpdateApplyResult) {
	if len(reanswer) == 0 {
		return
	}
	fmt.Printf("\n%d mod(s) not applied — their installer (FOMOD) needs answering:\n", len(reanswer))
	for _, sk := range reanswer {
		fmt.Printf("  %s\n", sk.Name)
		fmt.Printf("    lmm update %s --source %s\n", sk.Mod.ModID, sk.Mod.SourceID)
	}
}

// printManualOnlySkips is #543's block: each mod the batch declined because
// its source will not serve the file, with where to download it and the
// command that finishes the update from the downloaded file - the two
// remedies #530/#535 print beside a refused download, here for a download
// that was never tried. Silent when there are none.
func printManualOnlySkips(manual []core.UpdateApplyResult) {
	if len(manual) == 0 {
		return
	}
	fmt.Printf("\n%d mod(s) not applied — their source will not serve the file to lmm:\n", len(manual))
	for _, sk := range manual {
		fmt.Printf("  %s\n", sk.Name)
		if sk.ModURL != "" {
			fmt.Printf("    %s\n", downloadHint(sk.ModURL))
		}
		fmt.Printf("    %s\n", updateFromFileRemedy(&core.DownloadError{SourceID: sk.Mod.SourceID, ModID: sk.Mod.ModID}))
	}
}

// printUpdateTable renders the MOD/CURRENT/AVAILABLE/POLICY table the bulk
// check prints - lifted out of doUpdate verbatim when #324 split "what the
// run will apply" (computed for both output modes) from "what the human
// sees" (printed only when there is a human). autoUpdates is the set the
// ✓ marker names.
func printUpdateTable(service *core.Service, updates, autoUpdates []domain.Update) error {
	auto := make(map[string]bool, len(autoUpdates))
	for _, u := range autoUpdates {
		auto[domain.ModKey(u.InstalledMod.SourceID, u.InstalledMod.ID)] = true
	}

	var buf bytes.Buffer
	w := newDisplayWidthTableWriter(&buf)
	if _, err := fmt.Fprintf(w, "MOD\tCURRENT\tAVAILABLE\tPOLICY\n"); err != nil {
		return fmt.Errorf("writing header: %w", err)
	}
	if _, err := fmt.Fprintf(w, "---\t-------\t---------\t------\n"); err != nil {
		return fmt.Errorf("writing separator: %w", err)
	}

	for _, update := range updates {
		policyStr := policyToString(update.InstalledMod.UpdatePolicy)
		isLocked := update.Locked
		if update.InstalledMod.External {
			// #269: lmm reports this update; Steam applies it. The marker
			// keeps the row from reading like something `lmm update --all`
			// will act on.
			policyStr += " [steam]"
		}
		if update.InstalledMod.ManualOnly {
			// #543: the source will not serve the file, so neither --all
			// nor an auto policy downloads it - it is updated from a file.
			policyStr += " [manual]"
		}
		if isLocked {
			policyStr += " [locked@" + update.LockedVersion + "]"
		}
		if update.RecompileNeeded {
			// #196: a base-pak staleness row - Available above equals
			// Current, so this marker is the only thing telling it apart
			// from a genuine no-op row in the table.
			policyStr += " [recompile]"
		}
		if auto[domain.ModKey(update.InstalledMod.SourceID, update.InstalledMod.ID)] && !isLocked {
			policyStr += " ✓"
		}
		// Safe to color inline here specifically because POLICY is the
		// LAST column - the table writer never pads after the final cell, so
		// this cell's invisible escape bytes can't misalign any column after
		// it (see printTable's doc comment; do not do this for an interior
		// column).
		switch {
		case isLocked:
			policyStr = colorYellow(policyStr)
		case strings.HasSuffix(policyStr, " ✓"):
			policyStr = colorGreen(policyStr)
		}
		// A 19-digit Steam content id is the item's version IDENTITY, never
		// something to print as a version (the design's approval note): the
		// table shows the revision date, and "newer" for a target lmm has no
		// date for at all (version_display.go).
		// #428: an item lmm downloaded from the Workshop itself is not
		// external, and both of its versions are content ids too.
		contentID := workshopVersioned(service, &update.InstalledMod.Mod, update.InstalledMod.SourceExternal())
		current := displayModVersion(contentID, update.InstalledMod.Version, update.InstalledMod.UpdatedAt)
		available := displayUpdateTarget(contentID, update.NewVersion)
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\n",
			truncate(update.InstalledMod.Name, 40),
			current,
			available,
			policyStr,
		); err != nil {
			return fmt.Errorf("writing row: %w", err)
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("flushing output: %w", err)
	}
	if err := printTable(&buf, 2, nil); err != nil {
		return err
	}
	printExternalUpdateSummary(updates)
	return nil
}

// printExternalUpdateSummary is #269's summary line: the external rows in a
// bulk check are reported but never applied, and "run lmm update" is the
// wrong advice for them. Silent when there are none.
func printExternalUpdateSummary(updates []domain.Update) {
	n := core.CountExternalUpdates(updates)
	if n == 0 {
		return
	}
	fmt.Printf("\n%d Steam Workshop item(s) have updates — Steam applies these itself the next time\n", n)
	fmt.Println("you launch the game (or use Steam's \"Verify integrity of game files\").")
}

// reconcileExternalRevisions records the revision Steam has installed for
// every tracked Workshop item before the run reads its rows (#538): Steam
// updates those items itself, so the revision lmm stamped at adopt goes
// stale. It returns installed re-read when anything was recorded, and
// installed unchanged otherwise.
//
// A failure is a warning, never fatal - the update check reads Steam's
// manifest itself, so its answer is right either way, and a mutation held
// by another lmm process is the common cause. Under --json the warning is
// not printed (Ruling 15); the next run reconciles.
func reconcileExternalRevisions(ctx context.Context, service *core.Service, game *domain.Game, profileName string, installed []domain.InstalledMod) ([]domain.InstalledMod, error) {
	if !slices.ContainsFunc(installed, func(m domain.InstalledMod) bool { return m.SourceExternal() }) {
		return installed, nil
	}
	result, err := service.ReconcileExternalMods(ctx, game, profileName)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		if !jsonOutput {
			fmt.Fprintf(os.Stderr, "Warning: could not record the revisions Steam has installed: %v\n", err)
		}
		return installed, nil
	}
	if verbose && !jsonOutput {
		for _, w := range result.Warnings {
			fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
		}
	}
	if len(result.Reconciled) == 0 {
		return installed, nil
	}
	if verbose && !jsonOutput {
		fmt.Printf("Recorded %d Steam Workshop item revision(s) Steam installed since lmm last looked.\n", len(result.Reconciled))
	}
	fresh, err := service.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("failed to get installed mods: %w", err)
	}
	return fresh, nil
}

// printExternalCheckWarnings prints why some Steam Workshop items were
// compared against lmm's recorded revision rather than Steam's own (#538) -
// on stderr, beside the check's other warnings.
func printExternalCheckWarnings(report *core.UpdateCheckReport) {
	for _, w := range report.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
}

// printManualOnlyCleared says, once, that each manual-only mod the check
// cleared (#627) can be downloaded automatically again - in core's own
// words, the sentence the web UI shows. Silent when there are none.
func printManualOnlyCleared(report *core.UpdateCheckReport) {
	for _, c := range report.ManualOnlyCleared {
		fmt.Println(c.Message)
	}
	if len(report.ManualOnlyCleared) > 0 {
		fmt.Println()
	}
}

// printExternalMissing names the Steam Workshop items lmm tracks that Steam
// no longer lists (#538): they were not checked, and are not updates.
// Silent when there are none.
func printExternalMissing(report *core.UpdateCheckReport) {
	n := len(report.ExternalMissing)
	if n == 0 {
		return
	}
	names := make([]string, 0, n)
	for _, m := range report.ExternalMissing {
		names = append(names, cmp.Or(m.Name, m.ModID))
	}
	fmt.Printf("\n%d Steam Workshop item(s) tracked by lmm are no longer installed by Steam: %s\n", n, strings.Join(names, ", "))
	fmt.Println("Resubscribe in the Steam client, or run 'lmm uninstall <id>' to stop tracking them.")
}

// autoRelinkGone runs the automatic re-link over report's gone mods (#590)
// and prints each re-link it made. When it made any, the installed set is
// read again and the check re-run, so the moved mods are checked under
// their new IDs; the new report carries the re-links as auto_relink. A
// failure to re-link is a warning: the check's own report stands.
func autoRelinkGone(ctx context.Context, service *core.Service, game *domain.Game, profileName string, installed []domain.InstalledMod, report *core.UpdateCheckReport, checkErr error, sink core.EventSink) (*core.UpdateCheckReport, []domain.InstalledMod, error) {
	result, err := service.AutoRelink(ctx, game, profileName, installed, report.CatalogMissing, nil)
	if err != nil {
		if !jsonOutput {
			fmt.Fprintf(os.Stderr, "Warning: re-linking moved mods: %v\n", err)
		}
		return report, installed, checkErr
	}
	if result == nil {
		return report, installed, checkErr
	}
	if !jsonOutput {
		for _, r := range result.Relinked {
			fmt.Println(r.Message)
			for _, w := range r.Warnings {
				fmt.Fprintf(os.Stderr, "  Warning: %s\n", w)
			}
		}
		for _, f := range result.Failed {
			fmt.Fprintf(os.Stderr, "Warning: could not re-link %s to %s: %s\n", cmp.Or(f.Name, f.Mod), f.ToModID, f.Error)
		}
	}
	if len(result.Relinked) == 0 {
		return report, installed, checkErr
	}
	reread, err := service.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		if !jsonOutput {
			fmt.Fprintf(os.Stderr, "Warning: re-reading installed mods: %v\n", err)
		}
		return report, installed, checkErr
	}
	// The first check already asked the sources afresh when --refresh said
	// to; this one only re-reads the moved mods.
	again, againErr := service.CheckGameUpdateReport(ctx, game, profileName, reread, sink, core.UpdateCheckOptions{NoCollectionRevision: true})
	again.AutoRelink = &core.CatalogAutoRelink{Relinked: result.Relinked}
	// #673: the first check asked the collection; a re-link changes no
	// collection revision.
	again.CollectionRevision = report.CollectionRevision
	// #627: the first check cleared these, so the re-run cannot report them.
	again.ManualOnlyCleared = append(slices.Clone(report.ManualOnlyCleared), again.ManualOnlyCleared...)
	return again, reread, againErr
}

// printCatalogMissing names the installed mods their source's catalog no
// longer has (#539), each with the two ways out: relink it if the mod was
// republished under a new ID, or uninstall it. They were not updates and
// did not fail the check. Silent when there are none.
func printCatalogMissing(service *core.Service, report *core.UpdateCheckReport) {
	n := len(report.CatalogMissing)
	if n == 0 {
		return
	}
	fmt.Printf("\n%d installed mod(s) are no longer in their source's catalog (removed, or republished under a new ID):\n", n)
	for _, m := range report.CatalogMissing {
		sourceName := m.SourceID
		if src, err := service.GetSource(m.SourceID); err == nil {
			sourceName = src.Name()
		}
		fmt.Printf("  %s (%s, %s)\n", cmp.Or(m.Name, m.ModID), m.ModID, sourceName)
		printCatalogMissingRemedy("    ", m.SourceID, m.ModID, m.Successors)
	}
}

// printCatalogMissingRemedy prints a gone mod's two ways out, each line
// indented by indent: re-link it - to its likely new ID when core found
// exactly one (#590), or naming every candidate when it found several - or
// uninstall it. `lmm update` and `lmm verify` share it, so both say the
// same thing about the same mod.
func printCatalogMissingRemedy(indent, sourceID, modID string, successors []core.CatalogSuccessor) {
	relink := func(target string) string {
		return fmt.Sprintf("lmm mod edit %s -s %s --to-source-id %s", modID, sourceID, target)
	}
	switch len(successors) {
	case 0:
		fmt.Printf("%smoved:   %s\n", indent, relink("<new-id>"))
	case 1:
		fmt.Printf("%smoved?   looks like %s (same name and author): %s\n", indent, successors[0].ModID, relink(successors[0].ModID))
	default:
		candidates := make([]string, 0, len(successors))
		for _, c := range successors {
			if c.Version != "" {
				candidates = append(candidates, fmt.Sprintf("%s (%s)", c.ModID, c.Version))
			} else {
				candidates = append(candidates, c.ModID)
			}
		}
		fmt.Printf("%smoved?   several mods have the same name and author: %s\n", indent, strings.Join(candidates, ", "))
		fmt.Printf("%s         %s\n", indent, relink("<one of them>"))
	}
	fmt.Printf("%sremoved: lmm uninstall %s -s %s\n", indent, modID, sourceID)
}

// printUpdateChangelogs prints the changelog block the bulk check shows -
// lifted out of doUpdate unchanged by #324, for the same reason
// printUpdateTable was.
func printUpdateChangelogs(service *core.Service, updates []domain.Update) {
	var withChangelog []domain.Update
	for _, u := range updates {
		if u.Changelog != "" {
			withChangelog = append(withChangelog, u)
		}
	}
	if len(withChangelog) == 0 {
		return
	}
	fmt.Println("\nChangelogs:")
	for _, u := range withChangelog {
		cl := core.CleanChangelog(u.Changelog)
		const maxChangelog = 800
		if len(cl) > maxChangelog {
			cl = cl[:maxChangelog] + "\n..."
		}
		// #428: same Workshop-revision-date rule as printUpdateTable's
		// CURRENT/AVAILABLE columns.
		wv := workshopVersioned(service, &u.InstalledMod.Mod, u.InstalledMod.SourceExternal())
		fmt.Printf("\n  %s (%s → %s):\n", u.InstalledMod.Name,
			displayModVersion(wv, u.InstalledMod.Version, u.InstalledMod.UpdatedAt),
			displayUpdateTarget(wv, u.NewVersion))
		for _, line := range strings.Split(strings.TrimSpace(cl), "\n") {
			fmt.Printf("    %s\n", line)
		}
	}
}

// applyUpdateBatch plans and applies the bulk run's selection through core's
// one batch pair (#324), replacing the two hand-written per-mod loops
// doUpdate used to run (an auto-policy pass, then --all's remaining pass).
// The pair owns the ordering, the freshness window, the per-item outcomes
// and the lock refusals now; this only renders them.
//
// PlanUpdateBatchFrom, not PlanUpdateBatch: the check whose table was just
// printed already found these updates, and re-running it would both cost a
// second live query per source and let the plan disagree with the table the
// user is reading - the same reason applyBulkUpdate used PlanUpdateFrom
// (#289 review, Important 1).
//
// attempting is the count the header announces: the selection minus the
// locked rows core will decline, so "Applying 3 update(s)" never means two.
func applyUpdateBatch(ctx context.Context, service *core.Service, game *domain.Game, profileName string, updates []domain.Update, selection []string, attempting int) (*core.UpdateBatchResult, error) {
	plan, err := service.PlanUpdateBatchFrom(ctx, game, profileName, updates, selection)
	if err != nil {
		return nil, err
	}

	if !jsonOutput && attempting > 0 {
		fmt.Printf("\nApplying %d update(s)...\n", attempting)
		printReplacedFiles("  ", plan.ReplacedFiles) // #683
	}

	opts := core.UpdateBatchOptions{Force: updateForce, SkipHooks: noHooks}
	// #615: the batch never asks a FOMOD installer's questions - it skips
	// the mod with the question on its result. The FOMOD flags (or a walk
	// at a terminal) answer those, and the batch runs again over just the
	// mods that asked, with the answers.
	fa, err := newFomodAnswerer(service)
	if err != nil {
		return nil, err
	}
	result, err := service.ApplyUpdateBatch(ctx, game, plan, opts, quietSink(batchProgress(service, updates)))
	for err == nil && result != nil {
		q := batchFomodQuestion(result)
		if q == nil {
			break
		}
		answers, aerr := fa.answer(q)
		if aerr != nil {
			if aerr == error(q) {
				break // nothing answers it: the skips stand, and say why
			}
			return result, aerr
		}
		keys := make([]string, 0, len(q.Mods))
		for _, m := range q.Mods {
			keys = append(keys, domain.ModKey(m.SourceID, m.ModID))
		}
		again, perr := service.PlanUpdateBatchFrom(ctx, game, profileName, updates, keys)
		if perr != nil {
			return result, perr
		}
		opts.Fomod = answers
		var round *core.UpdateBatchResult
		round, err = service.ApplyUpdateBatch(ctx, game, again, opts, quietSink(batchProgress(service, updates)))
		result = mergeBatchRound(result, round, keys)
	}
	return result, err
}

// batchFomodQuestion merges the FOMOD questions an update batch's skips
// carry (#615) into one, or nil when none asks.
func batchFomodQuestion(r *core.UpdateBatchResult) *core.FomodChoicesRequiredError {
	var q *core.FomodChoicesRequiredError
	for _, sk := range r.Skipped {
		if sk.FomodChoicesRequired == nil {
			continue
		}
		if q == nil {
			q = &core.FomodChoicesRequiredError{}
		}
		q.Mods = append(q.Mods, sk.FomodChoicesRequired.Mods...)
	}
	return q
}

// mergeBatchRound folds a re-run over keys (the mods whose installers
// asked) into the batch's result: their skips give way to the re-run's
// outcome.
func mergeBatchRound(result, round *core.UpdateBatchResult, keys []string) *core.UpdateBatchResult {
	if round == nil {
		return result
	}
	merged := *result
	merged.Skipped = slices.DeleteFunc(slices.Clone(result.Skipped), func(sk core.UpdateApplyResult) bool {
		return slices.Contains(keys, domain.ModKey(sk.Mod.SourceID, sk.Mod.ModID))
	})
	merged.Applied = append(slices.Clone(result.Applied), round.Applied...)
	merged.Failed = append(slices.Clone(result.Failed), round.Failed...)
	merged.Skipped = append(merged.Skipped, round.Skipped...)
	if round.ErrorMessage != "" {
		merged.ErrorMessage = round.ErrorMessage
	}
	return &merged
}

// batchProgress renders a batch run's events: the per-item bracket #324
// added, plus every event an individual ApplyUpdate still emits through the
// same sink (they are the reason a long batch shows a download percentage
// at all). The per-item lines reproduce the two retired loops' own
// "  ✓ <name> <from> → <to>" / "  ✗ <name>: <err>" wording; a locked row
// prints nothing here, exactly as before - the combined line at the end of
// doUpdate covers every one of them at once.
//
// The applied line's versions come from `updates` - the bulk check's own
// values, the same ones the table above printed - rather than from the
// event, preserving applyBulkUpdate's deliberate choice: the two are the
// same mod moments apart, and printing from the original avoids depending
// on a race-free re-check.
func batchProgress(service *core.Service, updates []domain.Update) func(core.Event) {
	byKey := make(map[string]domain.Update, len(updates))
	for _, u := range updates {
		byKey[domain.ModKey(u.InstalledMod.SourceID, u.InstalledMod.ID)] = u
	}
	return func(e core.Event) {
		p, ok := lineOf(e)
		if !ok {
			return
		}
		switch p.Phase {
		case core.UpdateBatchItemApplied:
			u := byKey[domain.ModKey(p.SourceID, p.ModID)]
			// #428: same Workshop-revision-date rule as printUpdateTable's
			// CURRENT/AVAILABLE columns.
			wv := workshopVersioned(service, &u.InstalledMod.Mod, u.InstalledMod.SourceExternal())
			fmt.Printf("  %s %s %s → %s\n", colorGreen("✓"), p.ModName,
				displayModVersion(wv, u.InstalledMod.Version, u.InstalledMod.UpdatedAt),
				displayUpdateTarget(wv, u.NewVersion))
		case core.UpdateBatchItemFailed:
			fmt.Printf("  %s %s: %s\n", colorRed("✗"), p.ModName, p.Detail)
		case core.UpdateDownloading:
			if verbose && !jsonOutput {
				printProgressLine("\r  Downloading: %.1f%%", p.Percent)
			}
		case core.UpdateDownloadDone:
			if verbose && !jsonOutput {
				endProgressLine()
			}
		case core.WorkshopFetchStarted, core.WorkshopFetchProgress, core.WorkshopFetchDone:
			// Not verbose-gated, unlike the download percentage above: a
			// Fetcher's shell-out can run for twenty minutes, and the
			// silence is the problem it exists to solve.
			if !jsonOutput {
				fmt.Printf("  %s\n", p.Detail)
			}
		case core.UpdateBeforeEachForced, core.UpdateWarning:
			fmt.Fprintf(os.Stderr, "Warning: %s\n", p.Detail)
		case core.CachePruneWarning, core.CachePruneDone, core.CachePruneRemoved:
			cachePruneLine(p) // #678
		case core.UpdateNote:
			if verbose && !jsonOutput {
				fmt.Printf("  %s\n", p.Detail)
			}
		default:
			// #664: a batch stays one line per mod; its steps are
			// --verbose detail, as its download percentage is.
			printUpdateStep(p, false)
		}
	}
}

// applySingleUpdate renders `lmm update <mod-id>`'s outcome for mod: plans
// via Service.PlanUpdate, then switches on the plan exactly the way the
// pre-extraction CLI computed locked/pinned/recompile state inline (see the
// task report for the branch-by-branch mapping). All locked/pinned/
// recompile/changelog facts come from the plan; this function decides
// nothing about them itself - it only renders and, for the version-bump and
// recompile branches, applies.
//
// A source that refuses the download leaves the --from-file command that
// finishes the update behind it (#535).
func applySingleUpdate(ctx context.Context, service *core.Service, game *domain.Game, mod *domain.InstalledMod, profileName string) error {
	return withFromFileRemedy(applySingleUpdateFromSource(ctx, service, game, mod, profileName), updateFromFileRemedy)
}

func applySingleUpdateFromSource(ctx context.Context, service *core.Service, game *domain.Game, mod *domain.InstalledMod, profileName string) error {
	plan, err := service.PlanUpdate(ctx, game, profileName, mod.SourceID, mod.ID)
	if err != nil {
		if errors.Is(err, domain.ErrAuthRequired) {
			return authPromptError(updateSource)
		}
		return err
	}
	if !jsonOutput {
		// #627: this check is the one that cleared it, so it says so.
		printManualOnlyCleared(&core.UpdateCheckReport{ManualOnlyCleared: plan.ManualOnlyCleared})
	}

	switch {
	case plan.Update == nil && plan.Pinned:
		// A pinned mod is filtered out before the source is queried, so no
		// version comparison ever happened — reporting it as up to date would
		// claim currency that was never checked.
		if jsonOutput {
			return emitJSON(planUpdateResult(plan, "", core.UpdateSkipped, "pinned"))
		}
		lockedSuffix := ""
		if plan.Locked {
			lockedSuffix = " (also locked)"
		}
		// #428: plan.Mod.Version is a Steam Workshop content id for a
		// Tier-1 (External) or Tier-3 (lmm-downloaded) Workshop item -
		// displayVersionAt substitutes its revision date instead.
		wv := workshopVersioned(service, &plan.Mod.Mod, plan.Mod.SourceExternal())
		pinnedAt := ""
		if at := displayVersionAt(wv, plan.Mod.Version, plan.Mod.UpdatedAt); at != "" {
			pinnedAt = " at " + at
		}
		fmt.Printf("%s is pinned%s and was not checked%s.\n", plan.Mod.Name, pinnedAt, lockedSuffix)
		// #142 round 5: -s/-p, same reasoning as the locked-refusal
		// remedies below - set-update is profile-scoped (SetModUpdatePolicy
		// takes profileName) and the mod ID may exist under more than one
		// configured source.
		fmt.Printf("Unpin with: lmm mod set-update -s %s -p %s %s --notify\n", plan.Mod.SourceID, profileName, plan.Mod.ID)
		return nil

	case plan.Update == nil:
		if jsonOutput {
			return emitJSON(planUpdateResult(plan, "", core.UpdateUpToDate, ""))
		}
		// #428: same content-id-vs-revision-date substitution as the
		// pinned branch above.
		if at := displayVersionAt(workshopVersioned(service, &plan.Mod.Mod, plan.Mod.SourceExternal()), plan.Mod.Version, plan.Mod.UpdatedAt); at != "" {
			fmt.Printf("%s is already up to date (%s).\n", plan.Mod.Name, at)
		} else {
			fmt.Printf("%s is already up to date.\n", plan.Mod.Name)
		}
		return nil

	case plan.RecompileNeeded:
		// #196: a base-pak staleness row carries no real version change
		// (NewVersion == mod.Version) - branched off before any of the
		// version-bump wording/JSON below, which would otherwise print a
		// misleading "Updating vX → vX...".
		if plan.Locked {
			if jsonOutput {
				return emitJSON(planUpdateResult(plan, plan.Mod.Version, core.UpdateSkipped, "locked"))
			}
			// #294 (Ruling 5): the context line says what is available,
			// then UpdatePlan.Refusal - the canonical refusal text, which
			// already names its -s/-p remedy inline - says why nothing
			// happened. Replaces the hand-worded refusal and its own
			// "Move the lock:" duplicate; that duplicate is not restored by
			// the unit Q review's I1 either, since ApplyUpdate refuses on
			// the lock alone and moving it changes nothing.
			fmt.Printf("Recompile needed for %s (base pak updated).\n", plan.Mod.Name)
			fmt.Println(plan.Refusal)
			return nil
		}

		if !jsonOutput {
			fmt.Printf("Recompiling %s (base pak updated)...\n", plan.Mod.Name)
		}

		if updateDryRun {
			if jsonOutput {
				return emitJSON(planUpdateResult(plan, plan.Mod.Version, core.UpdateRecompileAvailable, ""))
			}
			fmt.Println("(dry-run: no changes applied)")
			return nil
		}

		regen, err := applyRecompile(ctx, service, game, profileName)
		if err != nil {
			return err
		}

		if jsonOutput {
			// ApplyMergedPakRegen has no mod of its own to report (it
			// regenerates the profile's merged artifact), so its result
			// carries the run's diagnostics and this stamps the identity of
			// the mod the user named onto it.
			result := planUpdateResult(plan, plan.Mod.Version, core.UpdateRecompiled, "")
			result.Warnings, result.Notes = regen.Warnings, regen.Notes
			return emitJSON(result)
		}
		fmt.Printf("\n%s Recompiled: %s (base pak updated)\n", colorGreen("✓"), plan.Mod.Name)
		return nil

	default:
		oldVersion := plan.Mod.Version
		newVersion := plan.Update.NewVersion
		// #428: oldVersion/newVersion stay the raw content id for the
		// --json documents below (planUpdateResult, applyUpdate's result) -
		// oldDisplay/newDisplay are for the human-facing lines only.
		wv := workshopVersioned(service, &plan.Mod.Mod, plan.Mod.SourceExternal())
		oldDisplay := displayModVersion(wv, oldVersion, plan.Mod.UpdatedAt)
		newDisplay := displayUpdateTarget(wv, newVersion)

		// #97: refuse up front - the core gate (Service.ApplyUpdate)
		// backstops this regardless, but checking here avoids ever printing
		// the "Updating..." header/changelog for a call that will never
		// actually apply, and gives an actionable message naming both
		// remedy commands instead of surfacing the core gate's raw error.
		// #294 (Ruling 5): that message is now UpdatePlan.Refusal - the
		// canonical text, one wording for every lock refusal of this kind
		// - printed after a context line stating what is available. The
		// refusal names its remedy with -s/-p (#142 round 5: update honors
		// -p, and a mod ID may exist under more than one configured source,
		// so a bare copy-paste could otherwise resolve against the wrong
		// profile/an ambiguous source), which is why the hand-worded
		// "Move the lock:" line is gone. Since the unit Q review's I1 that
		// remedy is unlocking only: this gate refuses regardless of the
		// locked version, so "move the lock" was a no-op instruction.
		if plan.Locked {
			if jsonOutput {
				return emitJSON(planUpdateResult(plan, newVersion, core.UpdateSkipped, "locked"))
			}
			fmt.Printf("Update available: %s → %s\n", oldDisplay, newDisplay)
			fmt.Println(plan.Refusal)
			return nil
		}

		if !jsonOutput {
			fmt.Printf("Updating %s %s → %s...\n", plan.Mod.Name, oldDisplay, newDisplay)
			printReplacedFiles("  ", plan.ReplacedFiles)  // #683
			printCachePrunePreview("  ", plan.CachePrune) // #678
			if plan.Update.Changelog != "" {
				cl := plan.Changelog
				const maxChangelog = 500
				if len(cl) > maxChangelog {
					cl = cl[:maxChangelog] + "..."
				}
				fmt.Println("Changelog:")
				for _, line := range strings.Split(strings.TrimSpace(cl), "\n") {
					fmt.Printf("  %s\n", line)
				}
				fmt.Println()
			}
		}

		if updateDryRun {
			if jsonOutput {
				result := planUpdateResult(plan, newVersion, core.UpdateAvailable, "")
				// plan.Changelog is core's cleaned changelog (upstream ones
				// are HTML), untruncated - the 500-char cap above is a
				// display concern.
				result.Changelog = plan.Changelog
				return emitJSON(result)
			}
			fmt.Println("(dry-run: no changes applied)")
			return nil
		}

		result, err := applyUpdate(ctx, service, game, plan)
		if err != nil {
			return err
		}

		if jsonOutput {
			// core's own result document, with one substitution: it records
			// the RAW upstream changelog, while --json has always carried
			// core's cleaned one (plan.Changelog), untruncated.
			result.Changelog = plan.Changelog
			return emitJSON(result)
		}

		if n := replacedCount(result.ReplacedFiles); n > 0 {
			// #683: not a plain success - the game still has the files
			// that were replaced outside lmm, not the new version's.
			fmt.Printf("\n%s Updated: %s %s → %s, but %d file(s) replaced outside lmm were kept, so the game does not have the new version of them (%s)\n",
				colorYellow("⚠"), plan.Mod.Name, oldDisplay, newDisplay, n, restoreHint(result.ReplacedFiles))
		} else {
			fmt.Printf("\n%s Updated: %s %s → %s\n", colorGreen("✓"), plan.Mod.Name, oldDisplay, newDisplay)
		}
		fmt.Println("  Previous version preserved for rollback")
		return nil
	}
}

// applyUpdate applies plan: resolve -> call Service.ApplyUpdate -> print
// from its progress events. progress prints every diagnostic at its exact
// point of occurrence, driven entirely by core.ApplyUpdate's progress
// events - reproducing the pre-extraction CLI's exact console positioning
// (download progress, forced-hook warnings, after_each hook warnings, and
// the --verbose-gated link-method note).
//
// #196/#197: a RecompileNeeded plan carries no real version change
// (NewVersion == InstalledMod.Version) - it is routed to
// Service.ApplyMergedPakRegen instead, which has no hooks to run and no
// version/FileIDs to record, only the merge-and-redeploy step itself.
func applyUpdate(ctx context.Context, service *core.Service, game *domain.Game, plan *core.UpdatePlan) (*core.UpdateApplyResult, error) {
	if plan.RecompileNeeded {
		return applyRecompile(ctx, service, game, plan.Mod.ProfileName)
	}

	opts := core.UpdateOptions{
		Force:     updateForce,
		SkipHooks: noHooks,
	}

	// #615: a new version whose FOMOD installer no longer fits the
	// recorded choices asks; the answers re-run the same update.
	fa, err := newFomodAnswerer(service)
	if err != nil {
		return nil, err
	}
	return applyAnsweringFomod(fa, func(answers map[string]domain.FomodChoices) (*core.UpdateApplyResult, error) {
		opts.Fomod = answers
		return service.ApplyUpdate(ctx, game, plan, opts, quietSink(updateProgress))
	}, nil)
}

// updateProgress prints an update apply's progress events - shared by
// ApplyUpdate and ApplyUpdateFromArchive (#530), which emit one vocabulary.
func updateProgress(e core.Event) {
	p, ok := lineOf(e)
	if !ok {
		return
	}
	switch p.Phase {
	case core.UpdateDownloading:
		if verbose && !jsonOutput {
			printProgressLine("\r  Downloading: %.1f%%", p.Percent)
		}
	case core.UpdateDownloadDone:
		if verbose && !jsonOutput {
			endProgressLine()
		}
	case core.WorkshopFetchStarted, core.WorkshopFetchProgress, core.WorkshopFetchDone:
		// Not verbose-gated, unlike the download percentage above: a
		// Fetcher's shell-out can run for twenty minutes, and the
		// silence is the problem it exists to solve.
		if !jsonOutput {
			fmt.Printf("  %s\n", p.Detail)
		}
	case core.UpdateBeforeEachForced, core.UpdateWarning:
		fmt.Fprintf(os.Stderr, "Warning: %s\n", p.Detail)
	case core.CachePruneWarning, core.CachePruneDone, core.CachePruneRemoved:
		cachePruneLine(p) // #678
	case core.UpdateNote:
		if verbose && !jsonOutput {
			fmt.Printf("  %s\n", p.Detail)
		}
	default:
		printUpdateStep(p, true)
	}
}

// printUpdateStep prints one of an update's steps after its download (#664)
// - the archive's extraction, a hook, the Replace over the old version, the
// recording - and reports whether p was one. A single update prints the
// extraction and the deploy the way `lmm install` does (always true); a
// batch prints them under --verbose only. The hooks and the recording are
// --verbose detail either way. The download's carriage-returned progress
// line is ended first, so a step never prints over it.
func printUpdateStep(p flowLine, always bool) bool {
	shown := always || verbose
	switch p.Phase {
	case core.ArchiveExtracting:
		label := "to cache"
		if p.File != nil {
			label = displayFileLabel(*p.File)
		}
		printStepLine(shown, fmt.Sprintf("  Extracting %s...", label))
	case core.UpdateRunningHook:
		printStepLine(verbose, fmt.Sprintf("  Running %s hook...", p.Detail))
	case core.UpdateInstalling:
		printStepLine(shown, "  Deploying to game directory...")
	case core.UpdateRecording:
		printStepLine(verbose, "  Recording the update...")
	default:
		return false
	}
	return true
}

// printStepLine prints line when shown (and never under --json), ending an
// open progress line first.
func printStepLine(shown bool, line string) {
	if !shown || jsonOutput {
		return
	}
	endProgressLine()
	fmt.Println(line)
}

// applyRecompile applies a #197 merged-pak staleness row via
// Service.ApplyMergedPakRegen, printing from its progress events the same
// way applyUpdate does for its own (UpdateWarning/UpdateNote are the only
// phases ApplyMergedPakRegen emits - it runs no hooks and downloads
// nothing worth a progress bar).
func applyRecompile(ctx context.Context, service *core.Service, game *domain.Game, profileName string) (*core.UpdateApplyResult, error) {
	result, err := service.ApplyMergedPakRegen(ctx, game, profileName, nil)
	// #197 M4 fix: ApplyMergedPakRegen never emits UpdateWarning/UpdateNote
	// progress events (only UpdateDownloadDone) - its merge warnings (e.g.
	// an asset-path collision, "a loud warning" per the CHANGELOG) travel
	// through result.Warnings instead. A progress callback watching for
	// those phases would silently never fire; print result.Warnings
	// directly so `lmm update`'s apply path surfaces them the same way
	// DeployProfile already does.
	if result == nil {
		// ApplyMergedPakRegen always returns one, but a caller stamping
		// identity onto it must never have to nil-check.
		result = &core.UpdateApplyResult{}
	}
	// Under --json, printing here would both leak onto stderr and duplicate
	// the warnings the caller re-attaches to the document below (Ruling 15).
	if !jsonOutput {
		for _, w := range result.Warnings {
			fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
		}
	}
	return result, err
}

func runUpdateRollback(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doUpdateRollback(ctx, service, game, args[0])
	})
}

// doUpdateRollback resolves the target mod via Service.PlanRollback, which
// computes the pre-extraction CLI's four pre-checks (installed, previous
// version, lock state, cache existence) in one call instead of doUpdateRollback
// hand-rolling them (#289) -> prints its own "Rolling back %s %s → %s..."
// header from the plan's own fields (the guard errors "mod not found: %s"
// and "no previous version available for rollback" are PlanRollback errors,
// so the header never prints when either fails, matching the pre-extraction
// ordering exactly; a cache-missing or locked mod is likewise refused/
// skipped from plan data before the header, #143) -> calls
// Service.ApplyRollback, printing from its progress events exactly like
// applyUpdate does for ApplyUpdate (forced-hook warnings, after_each hook
// warnings, and the --verbose-gated link-method note all reuse the SAME
// UpdateBeforeEachForced/UpdateWarning/UpdateNote phases) -> prints the
// final "✓ Rolled back: ..." footer from the result's own fields.
func doUpdateRollback(ctx context.Context, service *core.Service, game *domain.Game, modID string) error {
	// Resolve source: use flag if set, otherwise first configured source
	var err error
	updateSource, err = resolveSource(service, game, updateSource, false)
	if err != nil {
		return err
	}

	profileName, err := resolveProfile(ctx, service, game.ID, updateProfile)
	if err != nil {
		return err
	}

	plan, err := service.PlanRollback(ctx, game, profileName, updateSource, modID)
	if err != nil {
		if errors.Is(err, domain.ErrModNotFound) {
			return fmt.Errorf("mod not found: %s", modID)
		}
		return err
	}

	// #428: plan.Mod.External/SourceID never change between here and the
	// final report below - a rollback moves the SAME mod's version, never
	// its source - so this is computed once and reused throughout.
	wv := workshopVersioned(service, &plan.Mod.Mod, plan.Mod.SourceExternal())

	if plan.CacheMissing {
		if wv {
			return errors.New("previous revision not found in cache")
		}
		return fmt.Errorf("previous version %s not found in cache", plan.ToVersion)
	}

	// #143: refuse a locked mod up front, mirroring applySingleUpdate's
	// locked pre-check - the core gate (Service.ApplyRollback) backstops
	// this regardless, but checking here avoids ever printing the "Rolling
	// back..." header for a call that will never apply, treats the refusal
	// as a skip (nil error / "skipped"+"locked" document) like the update
	// path does, and names both remedy commands instead of surfacing the
	// core gate's raw error.
	// #382: a refusal exits non-zero. It used to `return nil`, so
	// `lmm update rollback X && echo restored` printed "restored" over a
	// rollback that never happened - and `--json`'s {"status":"skipped",
	// "reason":"locked"} came with exit 0 too. ErrReported: both branches
	// below have already said what happened, in their own output format, so
	// Execute must exit 1 without printing a second thing (which under
	// --json would be a second document on stdout).
	if plan.Locked {
		if jsonOutput {
			// Nothing was written, so nothing changed - but Mod.Version is
			// still the version rolled back TO, per RollbackResult.Mod's own
			// doc comment, on every branch including this refusal one (final
			// review, Important #4 / #302): here that's the same value as
			// ToVersion below, since core never applies past this refusal.
			if err := emitJSON(&core.RollbackResult{
				Mod:         domain.ModReference{SourceID: plan.Mod.SourceID, ModID: plan.Mod.ID, Version: plan.ToVersion, Locked: true},
				ModName:     plan.Mod.Name,
				FromVersion: plan.FromVersion,
				ToVersion:   plan.ToVersion,
				Status:      core.UpdateSkipped,
				Reason:      "locked",
			}); err != nil {
				return err
			}
			return ErrReported
		}
		// #294 (Ruling 5): RollbackPlan.Refusal, the same canonical text
		// applySingleUpdate's locked branch prints - it carries -s/-p on
		// its remedy for the same reason (#142 round 5: a bare copy-paste
		// could resolve against the wrong profile or an ambiguous source),
		// and names unlocking only (unit Q review, I1: ApplyRollback
		// refuses on the lock alone).
		fmt.Printf("Rollback available: %s → %s\n",
			displayModVersion(wv, plan.FromVersion, plan.Mod.UpdatedAt), displayRollbackTarget(wv, plan.ToVersion))
		fmt.Println(plan.Refusal)
		return ErrReported
	}

	if !jsonOutput {
		fmt.Printf("Rolling back %s %s → %s...\n", plan.Mod.Name,
			displayModVersion(wv, plan.FromVersion, plan.Mod.UpdatedAt), displayRollbackTarget(wv, plan.ToVersion))
		printHandOffs("  ", plan.Handoffs)            // #638
		printCachePrunePreview("  ", plan.CachePrune) // #678
	}

	opts := core.RollbackOptions{
		Force:     updateForce,
		SkipHooks: noHooks,
	}

	progress := func(e core.Event) {
		p, ok := lineOf(e)
		if !ok {
			return
		}
		switch p.Phase {
		case core.UpdateBeforeEachForced, core.UpdateWarning:
			fmt.Fprintf(os.Stderr, "Warning: %s\n", p.Detail)
		case core.CachePruneWarning, core.CachePruneDone, core.CachePruneRemoved:
			cachePruneLine(p) // #678
		case core.UpdateNote:
			if verbose && !jsonOutput {
				fmt.Printf("  %s\n", p.Detail)
			}
		}
	}

	result, err := service.ApplyRollback(ctx, game, plan, opts, quietSink(progress))
	if err != nil {
		return err
	}

	if jsonOutput {
		return emitJSON(result)
	}

	fmt.Printf("\n%s Rolled back: %s %s → %s\n", colorGreen("✓"), result.ModName,
		displayModVersion(wv, result.FromVersion, plan.Mod.UpdatedAt), displayRollbackTarget(wv, result.ToVersion))
	return nil
}

// printCollectionRevision is #673's one line for a collection profile's
// collection, checked as the update unit: a newer revision with the
// command that takes it, up to date, or why it could not be asked. Silent
// for a profile that is not a collection's.
func printCollectionRevision(c *core.CollectionRevisionStatus, profile string) {
	if c == nil {
		return
	}
	sync := fmt.Sprintf("'lmm profile sync %s --collection'", cliArg(profile))
	switch {
	case c.Available:
		fmt.Printf("Collection %s: revision %d available (installed %d) — %s updates it.\n", c.Name, c.Latest, c.Installed, sync)
	case c.Checked && c.LatestUnknown:
		// #674 review: the collection the address serves has no version.
		fmt.Printf("Collection %s: checked, but its document carries no version, so lmm can't tell whether it's newer — %s shows what changed.\n", c.Name, sync)
	case c.Checked && c.InstalledUnknown:
		// #673 review: no installed revision recorded, nothing to compare.
		fmt.Printf("Collection %s: latest revision %d (the installed revision isn't recorded) — %s compares them.\n", c.Name, c.Latest, sync)
	case c.Checked:
		fmt.Printf("Collection %s: up to date (revision %d).\n", c.Name, c.Latest)
	case !c.HeldUntil.IsZero():
		// #673 review: #671's hold, said with when it ends.
		fmt.Printf("Collection %s: %s is holding requests until %s; revision not checked.\n",
			c.Name, cmp.Or(c.HeldBy, "its source"), c.HeldUntil.Local().Format("15:04"))
	case c.Reason == core.CollectionUncheckedURL:
		// #674: an address lmm does not fetch at all; Error says why.
		fmt.Printf("Collection %s: lmm can't fetch its address (%s), so it can't check it for a new version.\n", c.Name,
			cmp.Or(c.Error, "not an https address with a host"))
	case c.Error != "":
		fmt.Printf("Collection %s: couldn't check for a new revision (%s) — %s checks it.\n", c.Name, c.Error, sync)
	case c.Reason == core.CollectionUncheckedFile:
		fmt.Printf("Collection %s: imported from a file, so lmm can't check for a new version — import the new version with 'lmm profile import <file> --force'.\n", c.Name)
	default:
		fmt.Printf("Collection %s: its source can't be asked for a new revision — %s checks it.\n", c.Name, sync)
	}
}

// printSkipped notes the mods CheckUpdates filtered out, if any. No-op at zero
// so the common case stays quiet.
//
// Pinned and local get separate lines because the remedies differ: a pin is a
// reversible choice, a local mod has no remote and never will.
//
// Emits no leading blank line: when every mod is skipped this is the whole
// output, and a leading newline would render as a stray blank first line.
// Callers with preceding output add their own separator.
func printSkipped(skips core.UpdateSkips, profile string) {
	if skips.Locked > 0 {
		// #667: one line for every mod the collection locks - never a row
		// apiece. The remedy depends on whether the collection has an
		// origin to update from.
		them, it := "them", "their versions"
		if skips.Locked == 1 {
			them, it = "it", "its version"
		}
		if skips.CollectionSync {
			fmt.Printf("%d mod%s locked by collection %s (not checked) — 'lmm profile sync %s --collection' updates %s.\n",
				skips.Locked, plural(skips.Locked), skips.Collection, cliArg(profile), them)
		} else {
			fmt.Printf("%d mod%s locked by collection %s (not checked) — the collection sets %s; 'lmm mod unlock <mod-id>' checks one yourself.\n",
				skips.Locked, plural(skips.Locked), skips.Collection, it)
		}
	}
	if skips.Pinned > 0 {
		fmt.Printf("%d pinned mod%s skipped — see `lmm list -v`.\n", skips.Pinned, plural(skips.Pinned))
	}
	if skips.Local > 0 {
		fmt.Printf("%d local mod%s skipped (no remote source to check).\n", skips.Local, plural(skips.Local))
	}
	if skips.ManagedElsewhere > 0 {
		fmt.Printf("%d mod%s managed by another program skipped (that program keeps %s up to date).\n",
			skips.ManagedElsewhere, plural(skips.ManagedElsewhere), map[bool]string{true: "it", false: "them"}[skips.ManagedElsewhere == 1])
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func policyToString(policy domain.UpdatePolicy) string {
	return policy.String()
}

// checkUpdateResetFlags refuses --reset where it means nothing: it
// installs one named mod's update.
func checkUpdateResetFlags(args []string) error {
	if !updateReset {
		return nil
	}
	switch {
	case len(args) != 1:
		return errors.New("--reset installs one mod's update: give its mod ID")
	case updateAll:
		return errors.New("--reset cannot be combined with --all")
	case updateFromFile != "":
		return errors.New("--reset cannot be combined with --from-file")
	case updateSkipAll || updateUnskipAll:
		return errors.New("--reset cannot be combined with --skip-all or --unskip-all")
	}
	return nil
}
