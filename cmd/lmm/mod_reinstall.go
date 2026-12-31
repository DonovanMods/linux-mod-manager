package main

// mod_reinstall.go is `lmm mod reinstall <mod-id> [--reset]`, `lmm update
// <mod-id> --reset` and `lmm mod restore-set-aside <mod-id>` (#689): core's
// PlanReinstall/ApplyReinstall and PlanRestoreSetAside/ApplyRestoreSetAside.

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

var (
	reinstallReset     bool
	reinstallDryRun    bool
	reinstallForce     bool
	reinstallSkipCheck bool
	restoreAsideDryRun bool
)

var modReinstallCmd = &cobra.Command{
	Use:   "reinstall <mod-id>",
	Short: "Install a mod's version again, or reset its installation with --reset",
	Long: `Install an installed mod's version again.

Without --reset, lmm puts the mod's files from its cache back in the game
directory - downloading the version again only when the cache does not
hold all of it. Nothing else changes.

With --reset, lmm resets the mod's installation, so it starts as if it
had never been installed. This is what mod authors call a fresh install:

  - every file its installed version deployed is removed;
  - the files the mod made while the game ran - its settings, logs and
    caches, where lmm can tell they are its own - are set aside: moved to
    lmm's set-aside folder, under $XDG_DATA_HOME/lmm/set-aside, never
    deleted;
  - a FOMOD installer asks its questions again, as on a first install. A
    mod a collection installed replays the curator's answers instead;
  - the version is installed again. The mod keeps its place in the load
    order, its lock, its update policy and the profile's overrides.

lmm can tell a file is the mod's when it appeared, after lmm first
deployed there, in a folder only this mod deploys into, or when the
game's adapter recognises its name (a script extender plugin's .ini, an
MCM settings file, a BepInEx plugin's config). Anything else is left in
place, and the plan says when lmm began tracking a folder, since files
made before then cannot be told apart.

lmm never touches save games. If a mod's author says to start a new save,
do that yourself.

'lmm mod restore-set-aside' puts the set-aside files back.

--dry-run prints the plan - every file it would set aside, and why - and
changes nothing. --json prints the plan (with --dry-run) or the result.

See also: lmm update --reset (the update, resetting the installation),
lmm mod restore-set-aside, lmm mod fomod.

Examples:
  lmm mod reinstall 3863 --game skyrim-se
  lmm mod reinstall 3863 --game skyrim-se --reset --dry-run
  lmm mod reinstall 3863 --game skyrim-se --reset`,
	Args: cobra.ExactArgs(1),
	RunE: runModReinstall,
}

var modRestoreSetAsideCmd = &cobra.Command{
	Use:   "restore-set-aside <mod-id>",
	Short: "Put back the files lmm set aside for a mod",
	Long: `Put back the files lmm set aside for a mod where they were: its
settings, logs and caches, which resetting its installation moves to lmm's
set-aside folder, and any of its files you edited, which lmm copies there
before it deletes the cached copy your edit was in (uninstalling the mod,
say).

It restores the newest set-aside of the mod; run it again for an older
one. It never overwrites anything: when a file is at one of the original
places again (the mod made a new one), nothing is restored until you move
or delete it. The mod need not be installed any more.

--dry-run lists the files it would put back.

See also: lmm mod reinstall --reset, lmm mod restore (which puts back a
mod's own files that were replaced outside lmm).

Examples:
  lmm mod restore-set-aside 3863 --game skyrim-se --dry-run
  lmm mod restore-set-aside 3863 --game skyrim-se`,
	Args: cobra.ExactArgs(1),
	RunE: runModRestoreSetAside,
}

func init() {
	modReinstallCmd.Flags().BoolVar(&reinstallReset, "reset", false, "reset its installation: install it as if it had never been installed - set aside the files it made, and ask its installer again")
	modReinstallCmd.Flags().BoolVar(&reinstallDryRun, "dry-run", false, "print what would be reinstalled and set aside, changing nothing")
	modReinstallCmd.Flags().BoolVarP(&reinstallForce, "force", "f", false, "overwrite other mods' files without asking, and continue past failing hooks")
	modReinstallCmd.Flags().BoolVar(&reinstallSkipCheck, "skip-verify", false, "skip checksum verification of a download")
	addFomodFlags(modReinstallCmd)
	modCmd.AddCommand(modReinstallCmd)

	modRestoreSetAsideCmd.Flags().BoolVar(&restoreAsideDryRun, "dry-run", false, "list the files it would put back, changing nothing")
	modCmd.AddCommand(modRestoreSetAsideCmd)
}

func runModReinstall(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		profileName, err := resolveModTarget(ctx, service, game, args[0])
		if err != nil {
			return err
		}
		return doReinstall(ctx, service, game, profileName, modSource, args[0],
			core.ReinstallPlanOptions{Reset: reinstallReset}, reinstallRun{dryRun: reinstallDryRun, force: reinstallForce, skipVerify: reinstallSkipCheck})
	})
}

// reinstallRun is how a reinstall runs: the flags `mod reinstall` and
// `update --reset` each carry.
type reinstallRun struct {
	dryRun, force, skipVerify bool
}

// doReinstall plans and applies a reinstall of sourceID/modID: the one
// path `lmm mod reinstall` and `lmm update --reset` share.
func doReinstall(ctx context.Context, service *core.Service, game *domain.Game, profileName, sourceID, modID string, popts core.ReinstallPlanOptions, run reinstallRun) error {
	fa, err := newFomodAnswerer(service)
	if err != nil {
		return err
	}
	plan, err := service.PlanReinstall(ctx, game, profileName, sourceID, modID, popts)
	if err != nil {
		return err
	}
	if run.dryRun {
		if jsonOutput {
			return emitJSON(plan)
		}
		fmt.Println("(dry run)")
		renderReinstallPlan(plan)
		return nil
	}
	if !jsonOutput {
		renderReinstallPlan(plan)
	}
	opts := core.ReinstallOptions{Force: run.force, SkipVerify: run.skipVerify, SkipHooks: noHooks}
	progress := func(e core.Event) {
		p, ok := lineOf(e)
		if !ok {
			return
		}
		switch p.Phase {
		case core.InstallDownloadStarted:
			fmt.Printf("\nDownloading %s...\n", displayFileLabel(*p.File))
		case core.InstallDownloading:
			if p.TotalBytes > 0 {
				printProgressLine("\r  [%s] %.1f%% (%s / %s)", progressBar(p.Percent, 30), p.Percent, formatSize(p.Downloaded), formatSize(p.TotalBytes))
			} else {
				printProgressLine("\r  Downloaded %s", formatSize(p.Downloaded))
			}
		case core.UpdateDownloading:
			printProgressLine("\r  [%s] %.1f%%", progressBar(p.Percent, 30), p.Percent)
		case core.InstallDownloadDone, core.UpdateDownloadDone:
			finishProgressLine()
		case core.InstallDeploying, core.UpdateInstalling:
			fmt.Println("Deploying to game directory...")
		case core.InstallBeforeAllForced, core.InstallBeforeEachForced, core.InstallWarning,
			core.UpdateBeforeEachForced, core.UpdateWarning:
			fmt.Fprintf(os.Stderr, "Warning: %s\n", p.Detail)
		}
	}
	apply := func(answers map[string]domain.FomodChoices) (*core.ReinstallResult, error) {
		opts.Fomod = answers
		return service.ApplyReinstall(ctx, game, plan, opts, quietSink(progress))
	}
	result, err := applyAnsweringFomod(fa, apply, nil)
	var conflictErr *core.ConflictError
	if errors.As(err, &conflictErr) && !jsonOutput {
		proceed, readErr := confirmInstallConflicts(ctx, service, game, profileName, conflictErr.Conflicts)
		if readErr != nil {
			return readErr
		}
		if !proceed {
			return ErrCancelled
		}
		opts.AcceptConflicts = true
		result, err = applyAnsweringFomod(fa, apply, nil)
	}
	if err != nil {
		return err
	}
	if jsonOutput {
		return emitJSON(result)
	}
	renderReinstallResult(result)
	return nil
}

// renderReinstallPlan prints what a reinstall does: its sentence, and for
// a reset installation every file it sets aside, with why.
func renderReinstallPlan(plan *core.ReinstallPlan) {
	fmt.Println(domain.SanitizeLine(plan.Note))
	// #689 ruling: where a reset installation's files come from, before the
	// user confirms.
	if plan.Reset && plan.Update == nil {
		switch {
		case plan.FromCache:
			fmt.Println("Files from: lmm's cache")
		default:
			fmt.Println("Files from: a new download")
		}
	}
	if plan.SetAside == nil {
		return
	}
	if n := len(plan.SetAside.Files); n > 0 {
		fmt.Printf("Files to set aside (%d):\n", n)
		for _, f := range plan.SetAside.Files {
			fmt.Printf("  %s (%s)\n", domain.SanitizeLine(f.String()), leftoverReason(f))
		}
	}
	if plan.SetAside.Note != "" {
		fmt.Println(plan.SetAside.Note)
	}
}

// leftoverReason is why a leftover is the mod's, as a person reads it.
func leftoverReason(f core.Leftover) string {
	switch f.Reason {
	case core.LeftoverByBaseline:
		return "made in a folder only this mod deploys into"
	case core.LeftoverEdited:
		return "one of its files, changed outside lmm: its own copy goes back"
	}
	if f.Rule != "" {
		return f.Reason + ": " + f.Rule
	}
	return f.Reason
}

// renderReinstallResult prints what a reinstall did.
func renderReinstallResult(r *core.ReinstallResult) {
	switch {
	case r.Reset && r.FromVersion != r.Version:
		fmt.Printf("\n%s Updated and reset: %s %s → %s\n", colorGreen("✓"), domain.SanitizeLine(r.Name), domain.SanitizeLine(r.FromVersion), domain.SanitizeLine(r.Version))
	case r.Reset:
		fmt.Printf("\n%s Reset installation: %s %s\n", colorGreen("✓"), domain.SanitizeLine(r.Name), domain.SanitizeLine(r.Version))
	default:
		fmt.Printf("\n%s Reinstalled: %s %s\n", colorGreen("✓"), domain.SanitizeLine(r.Name), domain.SanitizeLine(r.Version))
	}
	if r.SetAside != nil {
		fmt.Printf("  %s\n", r.SetAside.Note)
	}
	if r.Note != "" {
		fmt.Printf("  %s\n", domain.SanitizeLine(r.Note))
	}
	if r.CacheUnverified != "" {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", domain.SanitizeLine(r.CacheUnverified))
	}
	for _, rf := range r.ReplacedFiles {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", rf.Note)
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	if verbose {
		for _, n := range r.Notes {
			fmt.Printf("  %s\n", n)
		}
	}
}

func runModRestoreSetAside(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doModRestoreSetAside(ctx, service, game, args[0])
	})
}

// doModRestoreSetAside restores the newest set-aside of modID. It reads
// only the set-aside store, so -s/--source narrows it but is never
// resolved against the installed mods: the mod need not be installed.
func doModRestoreSetAside(ctx context.Context, service *core.Service, game *domain.Game, modID string) error {
	plan, err := service.PlanRestoreSetAside(ctx, game, modSource, modID)
	if err != nil {
		return err
	}
	if restoreAsideDryRun {
		if jsonOutput {
			return emitJSON(plan)
		}
		fmt.Println("(dry run)")
		renderRestoreSetAsidePlan(plan)
		return nil
	}
	if !plan.HasWork() {
		if !jsonOutput {
			renderRestoreSetAsidePlan(plan)
		}
		if len(plan.Occupied) > 0 {
			_, err := service.ApplyRestoreSetAside(ctx, game, plan, nil)
			return err
		}
		if jsonOutput {
			return emitJSON(&core.RestoreSetAsideResult{
				Mod:  domain.ModReference{SourceID: plan.SetAside.SourceID, ModID: plan.SetAside.ModID, Version: plan.SetAside.ModVersion},
				Name: plan.SetAside.ModName, Dir: plan.Dir, Restored: []core.SetAsideFile{},
			})
		}
		return nil
	}
	result, err := service.ApplyRestoreSetAside(ctx, game, plan, nil)
	if err != nil {
		return err
	}
	if jsonOutput {
		return emitJSON(result)
	}
	fmt.Printf("%s Put back %d set-aside file(s) of %s\n", colorGreen("✓"), len(result.Restored), domain.SanitizeLine(setAsideName(plan)))
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	return nil
}

// renderRestoreSetAsidePlan prints what a restore would put back, and what
// is in the way.
func renderRestoreSetAsidePlan(plan *core.RestoreSetAsidePlan) {
	if plan.Note != "" {
		fmt.Println(plan.Note)
	}
	fmt.Printf("Set aside in %s\n", plan.Dir)
	if len(plan.Occupied) > 0 {
		fmt.Printf("In the way (%d):\n", len(plan.Occupied))
		for _, f := range plan.Occupied {
			fmt.Printf("  %s\n", domain.SanitizeLine(f.Original))
		}
	}
	if len(plan.Restore) > 0 {
		fmt.Printf("Would put back %d file(s):\n", len(plan.Restore))
		for _, f := range plan.Restore {
			fmt.Printf("  %s\n", domain.SanitizeLine(f.String()))
		}
	}
	if len(plan.Missing) > 0 {
		fmt.Printf("Not in the set-aside (never moved): %d file(s)\n", len(plan.Missing))
	}
}

// setAsideName is the mod a set-aside belongs to, by name or id.
func setAsideName(plan *core.RestoreSetAsidePlan) string {
	if plan.SetAside.ModName != "" {
		return plan.SetAside.ModName
	}
	return plan.SetAside.ModID
}
