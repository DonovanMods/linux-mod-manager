package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"

	"github.com/spf13/cobra"
)

var (
	modSource    string
	modProfile   string
	modSetAuto   bool
	modSetNotify bool
	modSetPin    bool

	modSetCategoryClear bool
)

var modCmd = &cobra.Command{
	Use:   "mod",
	Short: "Manage mod settings",
	Long:  `Commands for managing individual mod settings.`,
}

var modSetUpdateCmd = &cobra.Command{
	Use:   "set-update <mod-id>",
	Short: "Set update policy for a mod",
	Long: `Set the update policy for an installed mod.

Policies:
  --auto    Automatically apply updates when checking
  --notify  Show available updates, require manual approval (default)
  --pin     Mute update checks for this mod (to hold an exact version, use 'lmm mod lock')

Examples:
  lmm mod set-update 12345 --game skyrim-se --auto
  lmm mod set-update 12345 --game skyrim-se --pin
  lmm mod set-update 12345 --game skyrim-se --notify`,
	Args: cobra.ExactArgs(1),
	RunE: runModSetUpdate,
}

var modLockCmd = &cobra.Command{
	Use:   "lock <mod-id> [version]",
	Short: "Lock a mod at its current or a specific version",
	Long: `Lock an installed mod so 'lmm update' refuses to change it.

Locking is a metadata write, not a deploy: if the locked version differs
from what is currently installed, run 'lmm profile apply' (or 'lmm deploy')
afterward to converge the game directory.

With no version argument, locks the mod at its currently recorded version.
With a version argument, the version is resolved and validated against the
source before the lock is written.

Requires a source that can resolve versions. A version-less source cannot
be locked to a specific version this way - run 'lmm mod set-update' with
--pin to mute its update checks instead.

Examples:
  lmm mod lock 12345 --game skyrim-se
  lmm mod lock 12345 1.2.3 --game skyrim-se`,
	Args: cobra.RangeArgs(1, 2),
	RunE: runModLock,
}

var modUnlockCmd = &cobra.Command{
	Use:   "unlock <mod-id>",
	Short: "Unlock a mod, restoring normal update behavior",
	Long: `Clear a mod's lock marker.

The mod's recorded version is left untouched - only the lock itself is
cleared. 'lmm update' will consider the mod again, subject to its update
policy (see 'lmm mod set-update').

Examples:
  lmm mod unlock 12345 --game skyrim-se`,
	Args: cobra.ExactArgs(1),
	RunE: runModUnlock,
}

var modSetCategoryCmd = &cobra.Command{
	Use:   "set-category <mod-id> [name]",
	Short: "Give a mod your own category, or clear it",
	Long: `Set the category a mod is grouped under, or clear it with --clear.

Your category overrides the one the mod's source gives it. It is stored
in the profile, so it travels with 'lmm profile export', import, duplicate
and 'lmm mod copy'. After --clear the mod is grouped under its source's
category again, if the source has one. 'lmm list --group-by category'
shows the mods grouped.

A name is at most 64 characters, with surrounding spaces trimmed and no
control characters. Names are compared exactly: "UI" and "ui" are two
categories.

Examples:
  lmm mod set-category 12345 Gameplay --game skyrim-se
  lmm mod set-category 12345 "User Interface" --game skyrim-se
  lmm mod set-category 12345 --clear --game skyrim-se`,
	Args: cobra.RangeArgs(1, 2),
	RunE: runModSetCategory,
}

var modEnableCmd = &cobra.Command{
	Use:   "enable <mod-id>",
	Short: "Enable a disabled mod",
	Long: `Enable a mod that was previously disabled.

This deploys the mod files from the cache to the game directory.
The mod must already be installed and in the cache.

Examples:
  lmm mod enable 12345 --game skyrim-se
  lmm mod enable 12345 --game skyrim-se --profile survival`,
	Args: cobra.ExactArgs(1),
	RunE: runModEnable,
}

var modDisableCmd = &cobra.Command{
	Use:   "disable <mod-id>",
	Short: "Disable a mod without uninstalling",
	Long: `Disable a mod by removing its files from the game directory.

The mod remains installed and cached, so it can be re-enabled later
without downloading again.

Examples:
  lmm mod disable 12345 --game skyrim-se
  lmm mod disable 12345 --game skyrim-se --profile survival`,
	Args: cobra.ExactArgs(1),
	RunE: runModDisable,
}

var modFilesCmd = &cobra.Command{
	Use:   "files <mod-id>",
	Short: "List files deployed by a mod",
	Long: `Show all files that a mod has deployed to the game directory.

This helps identify which files a mod owns, useful for debugging
conflicts or understanding mod contents.

Examples:
  lmm mod files 12345 --game skyrim-se
  lmm mod files 12345 --game skyrim-se --profile survival`,
	Args: cobra.ExactArgs(1),
	RunE: runModFiles,
}

var modShowCmd = &cobra.Command{
	Use:   "show <mod-id>",
	Short: "Show mod details",
	Long: `Fetch and display mod details from the source (description, summary, image URL).

Does not require the mod to be installed. Use --json for scriptable output.

Examples:
  lmm mod show 12345 --game skyrim-se
  lmm mod show 12345 --game skyrim-se --json`,
	Args: cobra.ExactArgs(1),
	RunE: runModShow,
}

var modConvertCmd = &cobra.Command{
	Use:   "convert <mod-id> <on|off>",
	Short: "Enable or disable pak-to-exmod conversion for a mod",
	Long: `Control whether a prebuilt .pak mod is converted into the profile's
merged pak (rebased onto the game's current data.pak) or deployed raw.

Only meaningful for merge-compile games (deploy_mode: compile) whose game
config has convert_paks enabled (the default). Conversion is on by default
for every mod; turn it off to keep a specific mod's prebuilt pak deployed
as-is.

This is a metadata write, not a deploy: run 'lmm deploy' (or any merge-pak
mutation) afterward to re-sync the merged pak.

Examples:
  lmm mod convert 12345 off --game icarus
  lmm mod convert 12345 on --game icarus`,
	Args: cobra.ExactArgs(2),
	RunE: runModConvert,
}

func init() {
	modCmd.PersistentFlags().StringVarP(&modSource, "source", "s", "", `mod source; "local" names an imported mod (default: the source the installed mod carries, else the game's sole configured source; prompts when several are configured)`)
	modCmd.PersistentFlags().StringVarP(&modProfile, "profile", "p", "", "profile (default: active profile)")

	modSetUpdateCmd.Flags().BoolVar(&modSetAuto, "auto", false, "enable auto-update")
	modSetUpdateCmd.Flags().BoolVar(&modSetNotify, "notify", false, "notify only (default)")
	modSetUpdateCmd.Flags().BoolVar(&modSetPin, "pin", false, "mute update checks for this mod (to hold an exact version, use 'lmm mod lock')")

	modSetCategoryCmd.Flags().BoolVar(&modSetCategoryClear, "clear", false, "remove your category, so the source's applies again")

	modCmd.AddCommand(modSetUpdateCmd)
	modCmd.AddCommand(modSetCategoryCmd)
	modCmd.AddCommand(modLockCmd)
	modCmd.AddCommand(modUnlockCmd)
	modCmd.AddCommand(modEnableCmd)
	modCmd.AddCommand(modDisableCmd)
	modCmd.AddCommand(modFilesCmd)
	modCmd.AddCommand(modShowCmd)
	modCmd.AddCommand(modConvertCmd)
	rootCmd.AddCommand(modCmd)
}

func runModSetUpdate(cmd *cobra.Command, args []string) error {
	// Validate flags before initialising the service so bad CLI usage fails fast.
	if err := validateModSetUpdatePolicyFlags(); err != nil {
		return err
	}
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doModSetUpdate(ctx, service, game, args[0])
	})
}

func validateModSetUpdatePolicyFlags() error {
	policyCount := 0
	if modSetAuto {
		policyCount++
	}
	if modSetNotify {
		policyCount++
	}
	if modSetPin {
		policyCount++
	}
	if policyCount == 0 {
		return fmt.Errorf("specify a policy: --auto, --notify, or --pin")
	}
	if policyCount > 1 {
		return fmt.Errorf("specify only one policy: --auto, --notify, or --pin")
	}
	return nil
}

func doModSetUpdate(ctx context.Context, service *core.Service, game *domain.Game, modID string) error {
	profileName, err := resolveModTarget(ctx, service, game, modID)
	if err != nil {
		return err
	}

	// Verify the mod exists before touching its policy
	if _, err := service.GetInstalledMod(ctx, modSource, modID, game.ID, profileName); err != nil {
		return fmt.Errorf("mod not found: %s", modID)
	}

	// Determine the new policy
	var policy domain.UpdatePolicy
	var policyStr string
	switch {
	case modSetAuto:
		policy = domain.UpdateAuto
		policyStr = "auto"
	case modSetPin:
		policy = domain.UpdatePinned
		policyStr = "pinned"
	default:
		policy = domain.UpdateNotify
		policyStr = "notify"
	}

	// Update the policy
	result, err := service.SetModUpdatePolicy(ctx, modSource, modID, game.ID, profileName, policy)
	if err != nil {
		return fmt.Errorf("failed to update policy: %w", err)
	}

	// Ruling 15: the ModSettingResult document, in place of the console
	// readout - policyStr below is just result.Mod.UpdatePolicy in words.
	if jsonOutput {
		return emitJSON(result)
	}

	fmt.Printf("%s %s update policy: %s", colorGreen("✓"), result.Mod.Name, policyStr)
	// #269: a pin's target is the installed version, which for a Workshop
	// item is the 19-digit content id - so an external mod is reported as
	// pinned and nothing more (version_display.go).
	if pinTarget := displayLockTarget(workshopVersioned(service, &result.Mod.Mod, result.Mod.SourceExternal()), result.Mod.Version); modSetPin && pinTarget != "" {
		fmt.Printf(" (%s)", pinTarget)
	}
	fmt.Println()

	return nil
}

func runModSetCategory(cmd *cobra.Command, args []string) error {
	// Validate before initialising the service so bad CLI usage fails fast.
	if err := validateModSetCategoryArgs(args); err != nil {
		return err
	}
	name := ""
	if len(args) > 1 {
		name = args[1]
	}
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doModSetCategory(ctx, service, game, args[0], name)
	})
}

// validateModSetCategoryArgs requires exactly one of a category name or
// --clear, and a name core.NormalizeCategory accepts - its refusal is
// returned as is, so it stays errors.Is core.ErrInvalidCategory. A name
// that trims to nothing is refused rather than read as a clear: clearing
// is what --clear is for.
func validateModSetCategoryArgs(args []string) error {
	hasName := len(args) > 1
	switch {
	case hasName && modSetCategoryClear:
		return fmt.Errorf("specify a category name or --clear, not both")
	case !hasName && !modSetCategoryClear:
		return fmt.Errorf("specify a category name, or --clear to remove it")
	case modSetCategoryClear:
		return nil
	}
	name, err := core.NormalizeCategory(args[1])
	if err != nil {
		return err
	}
	if name == "" {
		return fmt.Errorf("the category name is empty; use --clear to remove it")
	}
	return nil
}

// doModSetCategory sets modID's user category to name, or clears it when
// name is empty (--clear) - core.Service.SetModCategory (#592).
func doModSetCategory(ctx context.Context, service *core.Service, game *domain.Game, modID, name string) error {
	profileName, err := resolveModTarget(ctx, service, game, modID)
	if err != nil {
		return err
	}

	if _, err := service.GetInstalledMod(ctx, modSource, modID, game.ID, profileName); err != nil {
		return fmt.Errorf("mod not found: %s", modID)
	}
	// Whether there is a category of the user's to clear, so --clear on a
	// mod with none says so rather than "cleared".
	hadOwn := false
	if profile, err := service.NewProfileManager().Get(ctx, game.ID, profileName); err == nil {
		if ref := profile.FindRef(modSource, modID); ref != nil {
			hadOwn = ref.Category != ""
		}
	}

	result, err := service.SetModCategory(ctx, modSource, modID, game.ID, profileName, name)
	if err != nil {
		return err
	}

	// Ruling 15: the ModSettingResult document.
	if jsonOutput {
		return emitJSON(result)
	}

	if result.CategorySource == core.CategorySourceUser {
		fmt.Printf("%s %s category: %s\n", colorGreen("✓"), result.Mod.Name, result.EffectiveCategory)
		return nil
	}
	if hadOwn {
		fmt.Printf("%s %s category cleared", colorGreen("✓"), result.Mod.Name)
	} else {
		fmt.Printf("%s %s has no category of yours to clear", colorGreen("✓"), result.Mod.Name)
	}
	if result.EffectiveCategory != "" {
		fmt.Printf(" (source category: %s)", result.EffectiveCategory)
	}
	fmt.Println()
	return nil
}

func runModLock(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		version := ""
		if len(args) > 1 {
			version = args[1]
		}
		return doModLock(ctx, service, game, args[0], version)
	})
}

// doModLock locks modID's profile ref at version (or, when version is
// empty, at whatever version is currently recorded). Task 2's sequencing
// constraint: SetModLock persists any version string verbatim with no
// upstream validation of its own, so a version argument MUST be resolved
// against the source via ResolveModVersion (#96) before SetModLock is ever
// called - ResolveModVersion's own errors (ErrVersionNotFound listing
// available versions, ErrNotSupported for a dynamic version-less source) are
// surfaced verbatim.
func doModLock(ctx context.Context, service *core.Service, game *domain.Game, modID, version string) error {
	profileName, err := resolveModTarget(ctx, service, game, modID)
	if err != nil {
		return err
	}

	mod, err := service.GetInstalledMod(ctx, modSource, modID, game.ID, profileName)
	if err != nil {
		return fmt.Errorf("mod not found: %s", modID)
	}

	// Static capability gate: a source that cannot carry per-file version
	// info has nothing for ResolveModVersion to resolve against, and
	// SetModLock's own "any string goes" persistence makes that a silent
	// footgun rather than a clean rejection - so this is checked before any
	// upstream call.
	//
	// An imported mod (#447) has no source at all - nothing is registered
	// as `local` - so it has no versions to resolve either, and gets the
	// same refusal rather than a registry lookup's "source not found".
	var caps source.Capabilities
	if modSource != domain.SourceLocal {
		caps, err = service.SourceCapabilities(modSource)
		if err != nil {
			return err
		}
	}
	if !caps.Versions {
		// #142 round 5: set-update is profile-scoped too (SetModUpdatePolicy
		// takes profileName, same as SetModLock) - name -s/-p here, same as
		// every other lock/unlock/set-update remedy, so a copy-paste can't
		// land on the wrong profile/an ambiguous source.
		return fmt.Errorf("source %q cannot resolve versions; to freeze this mod use 'lmm mod set-update -s %s -p %s %s --pin'", modSource, modSource, profileName, modID)
	}

	pm := service.NewProfileManager()

	// target is the version displayed and written to the lock: the
	// resolved version argument, or - when none was given - whatever the
	// profile ref is currently recorded at (SetModLock leaves Version
	// untouched in that case).
	target := version
	if version != "" {
		// core.SourceMappedMod: mod.Mod's GameID is the LMM game ID
		// (installed rows persist normalized IDs), but Service.GetModFiles -
		// which ResolveModVersion calls into - forwards straight to the
		// source with no game-ID translation, unlike Service.GetMod. Sources
		// like NexusMods address games by their own domain, so an unmapped
		// GameID would silently query the wrong upstream game whenever this
		// game's per-source mapping differs from its LMM ID.
		if _, err := service.ResolveModVersion(ctx, game, modSource, core.SourceMappedMod(game, &mod.Mod), version); err != nil {
			return err
		}
	} else {
		profile, err := pm.Get(ctx, game.ID, profileName)
		if err != nil {
			return fmt.Errorf("loading profile: %w", err)
		}
		// FindRef (domain/profile.go): the canonical ref lookup this PR
		// itself introduced - target simply stays "" when the ref is
		// absent, same as before; SetModLock's own not-found error handles
		// that case below, so no new error path is added here.
		if ref := profile.FindRef(modSource, modID); ref != nil {
			target = ref.Version
		}
	}

	result, err := service.SetModLock(ctx, modSource, modID, game.ID, profileName, version)
	if err != nil {
		return err
	}

	// Ruling 15: the ModSettingResult document. result.LockedVersion is
	// target, so the convergence hint below is derivable from it.
	if jsonOutput {
		return emitJSON(result)
	}

	// #269: the same rule `mod show`'s Lock line reads. Unreachable for a
	// Workshop item today - the capability gate above refuses it, since the
	// source reports Versions:false - and spelled once here anyway so a
	// source that later CAN resolve versions cannot reintroduce the shape.
	if lockTarget := displayLockTarget(workshopVersioned(service, &result.Mod.Mod, result.Mod.SourceExternal()), target); lockTarget != "" {
		fmt.Printf("%s %s locked at %s\n", colorGreen("✓"), result.Mod.Name, lockTarget)
		// Locking is a metadata write, not a deploy (design decision): when
		// the target differs from what is actually installed, the game
		// directory won't match the lock until convergence, so say so.
		if target != result.Mod.Version {
			installed := labelledVersion(result.Mod.Version)
			if installed == "" {
				installed = "not recorded" // #459: an imported mod with no version
			}
			fmt.Printf("Installed version is %s — run 'lmm profile apply' (or 'lmm deploy') to converge.\n", installed)
		}
	} else {
		fmt.Printf("%s %s locked\n", colorGreen("✓"), result.Mod.Name)
	}

	return nil
}

func runModUnlock(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doModUnlock(ctx, service, game, args[0])
	})
}

// doModUnlock clears modID's lock marker. Version is left exactly as-is -
// core.ProfileManager.ClearModLock already guarantees this; unlocking is
// policy-neutral (#97 decision), so the update policy reported here is
// whatever it already was.
func doModUnlock(ctx context.Context, service *core.Service, game *domain.Game, modID string) error {
	profileName, err := resolveModTarget(ctx, service, game, modID)
	if err != nil {
		return err
	}

	if _, err := service.GetInstalledMod(ctx, modSource, modID, game.ID, profileName); err != nil {
		return fmt.Errorf("mod not found: %s", modID)
	}

	result, err := service.ClearModLock(ctx, modSource, modID, game.ID, profileName)
	if err != nil {
		return err
	}

	// Ruling 15: the ModSettingResult document.
	if jsonOutput {
		return emitJSON(result)
	}

	fmt.Printf("%s %s unlocked (update policy: %s)\n", colorGreen("✓"), result.Mod.Name, policyToString(result.Mod.UpdatePolicy))
	if result.LeftCollection {
		// #667: the lock was the collection's; the mod is the user's now.
		fmt.Println("  The collection no longer manages its version; 'lmm update' checks it again.")
	}
	return nil
}

// resolveModTarget is how EVERY `lmm mod` subcommand resolves the mod it
// acts on (#447): the profile (-p, else the active one), then the source,
// which it stores in modSource for the subcommand's readouts and remedies.
//
//   - -s/--source names a source the game maps, or domain.SourceLocal: an
//     `lmm import`ed mod is recorded under `local`, which no game maps, and
//     `lmm uninstall` has always accepted it for that reason.
//   - Without -s, the source is the one the installed mod carries - the
//     bare-id rule `lmm uninstall` and `lmm mod edit` follow
//     (core.ResolveInstalledByID) - and an id installed under two sources is
//     refused with the flag that chooses (#373). An id installed under none
//     falls back to the game's own source (resolveSource, which prompts
//     when several are mapped): `lmm mod show` browses mods that are not
//     installed, and every other subcommand then reports "mod not found"
//     as it always has.
func resolveModTarget(ctx context.Context, svc *core.Service, game *domain.Game, modID string) (profileName string, err error) {
	profileName, err = resolveProfile(ctx, svc, game.ID, modProfile)
	if err != nil {
		return "", err
	}
	if modSource == domain.SourceLocal {
		return profileName, nil
	}
	if modSource != "" {
		modSource, err = resolveSource(svc, game, modSource, false)
		return profileName, err
	}

	installed, err := svc.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return "", fmt.Errorf("getting installed mods: %w", err)
	}
	mod, err := core.ResolveInstalledByID(installed, modID, profileName, "-s/--source")
	var ambiguous *core.AmbiguousModError
	switch {
	case err == nil:
		modSource = mod.SourceID
		return profileName, nil
	case errors.As(err, &ambiguous):
		return "", err
	}
	modSource, err = resolveSource(svc, game, "", false)
	return profileName, err
}

func runModEnable(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doModEnable(ctx, service, game, args[0])
	})
}

func doModEnable(ctx context.Context, service *core.Service, game *domain.Game, modID string) error {
	profileName, err := resolveModTarget(ctx, service, game, modID)
	if err != nil {
		return err
	}

	// Get the mod to verify it exists and get its name for display
	mod, err := service.GetInstalledMod(ctx, modSource, modID, game.ID, profileName)
	if err != nil {
		return fmt.Errorf("mod not found: %s", modID)
	}

	result, err := service.EnableMod(ctx, game, profileName, modSource, modID)
	if err != nil {
		// EnableMod's error-path convention returns any diagnostics
		// accumulated before the fatal error alongside it (mirrors
		// UninstallMod's own convention - see uninstall.go's
		// printUninstallDiagnostics); print them now, or they'd otherwise be
		// lost even though they already happened (e.g. a SetModDeployed
		// failure Note recorded, then a later SetModEnabled failure, #183).
		// result is nil only when EnableMod failed before it could allocate
		// the result struct, exactly like doModDisable below.
		if result != nil {
			printModNotes(result.Notes)
			printModWarnings(result.Warnings)
		}
		return err
	}
	printModNotes(result.Notes)
	printModWarnings(result.Warnings)

	// Ruling 15: the EnableResult document - Changed and the diagnostics
	// the two printers above would have rendered are all in it.
	if jsonOutput {
		return emitJSON(result)
	}

	if !result.Changed {
		fmt.Printf("%s is already enabled.\n", mod.Name)
		return nil
	}

	fmt.Printf("%s Enabled: %s\n", colorGreen("✓"), mod.Name)
	return nil
}

func runModDisable(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doModDisable(ctx, service, game, args[0])
	})
}

func doModDisable(ctx context.Context, service *core.Service, game *domain.Game, modID string) error {
	profileName, err := resolveModTarget(ctx, service, game, modID)
	if err != nil {
		return err
	}

	// Get the mod to verify it exists and get its name for display
	mod, err := service.GetInstalledMod(ctx, modSource, modID, game.ID, profileName)
	if err != nil {
		return fmt.Errorf("mod not found: %s", modID)
	}

	result, err := service.DisableMod(ctx, game, profileName, modSource, modID)
	if err != nil {
		// DisableMod's error-path convention returns any diagnostics
		// accumulated before the fatal error alongside it (see DisableMod's
		// doc comment in mod_toggle.go, and mirrors UninstallMod's own convention
		// - see uninstall.go's printUninstallDiagnostics); print them now,
		// or they'd otherwise be lost even though they already happened
		// (e.g. an undeploy-failure Note recorded, then a later
		// SetModEnabled failure). result is nil only when DisableMod failed
		// before it could allocate the result struct.
		if result != nil {
			printModNotes(result.Notes)
			printModWarnings(result.Warnings)
		}
		return err
	}
	printModNotes(result.Notes)
	printModWarnings(result.Warnings)

	// Ruling 15: the DisableResult document (see doModEnable's twin).
	if jsonOutput {
		return emitJSON(result)
	}

	if !result.Changed {
		fmt.Printf("%s is already disabled.\n", mod.Name)
		return nil
	}

	if result.RecordedOnly {
		fmt.Printf("%s Disabled: %s in profile %s\n", colorGreen("✓"), mod.Name, profileName)
		printRecordedOnlyRemoval(profileName, result.ActiveProfile, result.Removed, result.Kept)
		return nil
	}
	fmt.Printf("%s Disabled: %s (files removed from game, kept in cache)\n", colorGreen("✓"), mod.Name)
	return nil
}

// printModNotes prints notes (EnableResult.Notes/DisableResult.Notes) to
// stdout, only under --verbose — the historical display contract
// UninstallResult's doc comment documents (each entry already carries its
// prefix word baked in, e.g. DisableResult's restored pre-5a "Warning:
// failed to undeploy some files: %v"). Safe to call with a nil/empty slice —
// but NOT with a nil *EnableResult/*DisableResult itself; callers on the
// error path (doModEnable/doModDisable above) must check that pointer for
// nil before passing its .Notes field, since it panics on a nil receiver
// otherwise (EnableMod/DisableMod both return a nil result on some error
// paths - see their own doc comments in mod_toggle.go).
func printModNotes(notes []string) {
	// Ruling 15: nothing but the document under --json - the Result carries
	// Notes itself. Guarded here, not at each call site, because the error
	// paths call this too.
	if !verbose || jsonOutput {
		return
	}
	for _, n := range notes {
		fmt.Printf("  %s\n", n)
	}
}

// printModWarnings prints EnableResult.Warnings/DisableResult.Warnings
// unconditionally to stderr (#197 postsmoke fix) - unlike printModNotes,
// these must reach the user regardless of --verbose. Today the only
// producer is a merged-pak sync failure; nil-safe like printModNotes.
func printModWarnings(warnings []string) {
	if jsonOutput {
		return
	}
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
}

func runModFiles(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, svc *core.Service, game *domain.Game) error {
		return doModFiles(ctx, svc, game, args[0])
	})
}

func doModFiles(ctx context.Context, svc *core.Service, game *domain.Game, modID string) error {
	profileName, err := resolveModTarget(ctx, svc, game, modID)
	if err != nil {
		return err
	}

	report, err := svc.ModFiles(ctx, game, profileName, modSource, modID)
	if err != nil {
		return err
	}

	// Ruling 15: the report IS the document - every line below renders one
	// of its fields, and --json is a persistent root flag, so rendering the
	// listing under it would leave the flag silently doing nothing (unit P
	// review, Minor 4).
	if jsonOutput {
		return emitJSON(report)
	}

	fmt.Printf("Files deployed by %s (%s):\n\n", report.Mod.Name, modID)

	if len(report.Files) == 0 {
		if report.MergedPakOnly {
			fmt.Println("  No files of its own - this mod participates in the profile's merged pak.")
			fmt.Printf("  (See zzz_LMM_Merged_P.pak; run `lmm verify` to check the merged pak is up to date)\n")
			return nil
		}
		fmt.Println("  No deployed files tracked.")
		fmt.Println("  (Files are tracked on install; existing mods may need to be redeployed)")
		return nil
	}

	for _, f := range report.Files {
		fmt.Printf("  %s\n", domain.DisplayDeployPath(f.Root, f.Path))
	}
	fmt.Printf("\nTotal: %d file(s)\n", len(report.Files))

	return nil
}

func runModShow(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, svc *core.Service, game *domain.Game) error {
		return doModShow(ctx, svc, game, args[0])
	})
}

func doModShow(ctx context.Context, svc *core.Service, game *domain.Game, modID string) error {
	// #92/#86: mod show works for any mod on the source, installed or not,
	// so a resolveProfile failure is a real problem (mirrors every other mod
	// subcommand's error handling), but "not installed" is the ordinary
	// case - Service.ModDetail's own convention leaves Installed nil rather
	// than erroring. Profile resolves BEFORE the detail call now that the
	// composition lives in core (#86) - accepted deviation: when BOTH the
	// profile and the mod ID are invalid, the profile error surfaces first.
	profileName, err := resolveModTarget(ctx, svc, game, modID)
	if err != nil {
		return err
	}

	detail, err := svc.ModDetail(ctx, game, profileName, modSource, modID)
	if err != nil {
		return err
	}
	mod := detail.Mod

	// #87/#318: Notes carries best-effort degradations (e.g. a failed
	// changelog fetch) - printModNotes' own --verbose gate applies here too,
	// same as every other Notes-bearing command.
	printModNotes(detail.Notes)

	// #86: the raw source description survives onto the wire (--json is a
	// machine contract); only the human rendering below cleans it.
	if jsonOutput {
		return emitJSON(detail)
	}

	installedInfo := detail.Installed

	// Human-readable output
	fmt.Printf("%s\n", strings.Repeat("=", 60))
	fmt.Printf("%s\n", colorHeader(mod.Name))
	fmt.Printf("%s\n", strings.Repeat("=", 60))
	// #269: an external item's catalog Version is Steam's 19-digit content
	// id. The header shows the revision date; the labelled "Steam content
	// id" line in the Managed-by-Steam block below is where the manifest
	// belongs, and it is the ONLY place it appears.
	headerVersion := core.VersionText(mod)
	switch {
	case installedInfo != nil && workshopVersioned(svc, &domain.Mod{SourceID: mod.SourceID, DisplayVersion: installedInfo.DisplayVersion}, installedInfo.External && !installedInfo.ManagedElsewhere):
		headerVersion = displayRevision(installedInfo.UpdatedAt)
	case (mod.DisplayVersion != "" || sourceIsWorkshop(svc, mod.SourceID)) && !mod.UpdatedAt.IsZero():
		// Not adopted: there is no installed row to carry External, and no
		// "Installed:" line below either - so without this branch the header
		// is the only version text on screen and it is the forbidden one.
		headerVersion = displayRevision(mod.UpdatedAt)
	}
	// #420: a resolved persona name leads, with the id it names beside it.
	// #459: a field with no value is left out rather than printed with
	// nothing after its label - an imported archive with no version and no
	// author reads "ID: <id>" alone.
	header := "ID: " + mod.ID
	if headerVersion != "" {
		header += "  Version: " + colorCyan(headerVersion)
	}
	if author := core.AuthorText(mod); author != "" {
		if mod.AuthorName != "" && mod.Author != "" {
			author += " (" + mod.Author + ")"
		}
		header += "  Author: " + author
	}
	fmt.Println(header)
	if mod.Category != "" {
		fmt.Printf("Category: %s\n", mod.Category)
	}
	if mod.Endorsements != nil {
		fmt.Printf("Endorsements: %d\n", *mod.Endorsements)
	}
	if pageURL := mod.PageURL(); pageURL != "" {
		fmt.Printf("URL: %s\n", pageURL)
	}
	if mod.ManualOnly {
		// #543: what the user needs before trying an install or update.
		fmt.Println("Download: manual only — the source will not serve this mod's files to lmm")
		fmt.Printf("  %s\n", manualOnlyFromFileLine(mod, installedInfo != nil))
	}
	if mod.PictureURL != "" {
		fmt.Printf("Image: %s\n", mod.PictureURL)
	}
	fmt.Println()

	if mod.Summary != "" {
		fmt.Println("Summary:")
		fmt.Println(strings.TrimSpace(mod.Summary))
		fmt.Println()
	}

	if mod.Description != "" {
		fmt.Println("Description:")
		// #86: descriptions are source HTML. Clean them with the same shared
		// cleaner the update flow already uses, so both render identically.
		// CleanChangelog trims for us, so no TrimSpace here.
		// The cap stays: this is a one-shot terminal dump, not a scrollable view.
		desc := core.CleanChangelog(mod.Description)
		const maxDesc = 2000
		if len(desc) > maxDesc {
			desc = desc[:maxDesc] + "\n... (truncated; view on site for full description)"
		}
		fmt.Println(desc)
	}

	// #87: Changelog is best-effort (a source without the capability, or a
	// failed live call, both leave it empty) - only render the section when
	// there's something to show.
	if detail.Changelog != "" {
		fmt.Println("Changelog:")
		cl := core.CleanChangelog(detail.Changelog)
		const maxChangelog = 2000
		if len(cl) > maxChangelog {
			cl = cl[:maxChangelog] + "\n... (truncated; view on site for full changelog)"
		}
		fmt.Println(cl)
	}

	if installedInfo != nil {
		fmt.Println()
		// #428: an item lmm downloaded from the Workshop itself is not
		// external, and its Version is the same content id.
		installedContentID := workshopVersioned(svc, &domain.Mod{SourceID: mod.SourceID, DisplayVersion: installedInfo.DisplayVersion}, installedInfo.External && !installedInfo.ManagedElsewhere)
		if installedContentID {
			// #269: for an external mod the installed line is a DATE - the
			// Version field holds Steam's 19-digit content id, which is the
			// item's version identity and not a version anybody can read.
			// The content id is still shown, labelled as itself, below.
			// Same displayRevision the header above reads, so the two lines
			// cannot word the same instant differently.
			fmt.Printf("Installed: %s (profile: %s)\n", colorCyan(displayRevision(installedInfo.UpdatedAt)), installedInfo.Profile)
		} else {
			// #459: a mod with no version says it is installed, and no more.
			if v := core.VersionText(&domain.Mod{Version: installedInfo.Version}); v != "" {
				fmt.Printf("Installed: v%s (profile: %s)\n", colorCyan(v), installedInfo.Profile)
			} else {
				fmt.Printf("Installed (profile: %s)\n", installedInfo.Profile)
			}
		}
		policyDisplay := policyToString(installedInfo.UpdatePolicy)
		switch policyDisplay {
		case "pinned":
			policyDisplay = colorYellow(policyDisplay)
		case "auto":
			// Auto is a positive, hands-off state - green, matching #193's
			// "colored values, not just the odd count" (notify, the
			// default, stays plain - there's nothing notable to flag).
			policyDisplay = colorGreen(policyDisplay)
		}
		fmt.Printf("  Update policy: %s\n", policyDisplay)
		// #615: a FOMOD mod says how its installer was answered, and how to
		// change it - or that it was installed before lmm ran installers.
		switch {
		case installedInfo.FomodNotRun:
			fmt.Printf("  Installer: not run - installed before lmm ran FOMOD installers, so every option is deployed; 'lmm mod fomod %s' runs it\n", modID)
		case len(installedInfo.FomodFiles) > 1:
			// #634: one installer per file.
			fmt.Printf("  Installer: FOMOD, one per file (%d files) - 'lmm mod fomod %s --file <file-id>' changes one file's choices\n", len(installedInfo.FomodFiles), modID)
		case installedInfo.Fomod != nil:
			fmt.Printf("  Installer: FOMOD - 'lmm mod fomod %s' changes its choices\n", modID)
		}
		if installedInfo.SkippedVersion != "" {
			// #542
			fmt.Printf("  Skipped update: %s — 'lmm mod unskip-update %s' to show it again\n",
				skippedTarget(svc, domain.InstalledMod{Mod: domain.Mod{SourceID: mod.SourceID, DisplayVersion: installedInfo.DisplayVersion}, External: installedInfo.External && !installedInfo.ManagedElsewhere}, installedInfo.SkippedVersion), modID)
		}
		if installedInfo.Locked {
			// #269: an external mod's lock TARGET is the content id, so the
			// line says only that it is locked (version_display.go). The
			// converge hint goes with it: it compares two content ids, and
			// the run it recommends is one `profile apply` deliberately
			// skips for this mod.
			lockLine := "locked"
			if target := displayLockTarget(installedContentID, installedInfo.LockedVersion); target != "" {
				lockLine += " at " + target
				// Locking is a metadata write, not a deploy (same #97 design
				// decision doModLock's own convergence hint follows): only say
				// so when the lock's target actually differs from what's
				// installed.
				if installedInfo.LockedVersion != installedInfo.Version {
					lockLine += " — run 'lmm profile apply' to converge"
				}
			}
			fmt.Printf("  Lock: %s\n", colorYellow(lockLine))
		} else {
			fmt.Println("  Lock: none")
		}
		// #592: the category `lmm list --group-by category` files it
		// under, and whose it is. No line when it has none.
		switch installedInfo.CategorySource {
		case core.CategorySourceUser:
			fmt.Printf("  Category: %s (yours)\n", installedInfo.EffectiveCategory)
		case core.CategorySourceSource:
			fmt.Printf("  Category: %s (from the source)\n", installedInfo.EffectiveCategory)
		}
		if installedInfo.ConvertPaks != nil {
			convertState := "on"
			if !*installedInfo.ConvertPaks {
				convertState = "off"
			}
			fmt.Printf("  Pak conversion: %s\n", convertState)
		}
		if installedInfo.ManagedElsewhere {
			// #684: the same place and shape as the Steam block below.
			fmt.Println()
			fmt.Printf("Managed by: %s\n", domain.SanitizeLine(cmp.Or(installedInfo.ManagedBy, "another program")))
			fmt.Println("  lmm tracks this mod and leaves its files alone: it does not deploy,")
			fmt.Println("  update or check its content, and enable/disable and rollback are not")
			fmt.Printf("  available. 'lmm mod set-managed %s --unset' makes lmm manage it again.\n", modID)
		} else if installedInfo.External {
			// #269: last, after the settings that DO apply, so the block
			// reads as the qualification on everything above it.
			fmt.Println()
			fmt.Println("Managed by: Steam Workshop")
			fmt.Printf("  Location: %s\n", installedInfo.ExternalPath)
			if installedInfo.Version != "" {
				fmt.Printf("  Steam content id: %s\n", installedInfo.Version)
			}
			fmt.Println("  lmm tracks this item and checks it for updates; Steam owns its")
			fmt.Println("  files and applies its updates. Deploy, enable/disable, update and")
			fmt.Println("  rollback are not available for it.")
		}
	}

	return nil
}

// manualOnlyFromFileLine is `mod show`'s from-file command for a mod its
// source will not serve (#543): an update for an installed one, an install
// otherwise, with the -g/-p this run was given.
func manualOnlyFromFileLine(mod *domain.Mod, installed bool) string {
	verb, label := "lmm install --id", "Install from a file you download: "
	if installed {
		verb, label = "lmm update", "Update from a file you download: "
	}
	parts := []string{verb, mod.ID, "-s", mod.SourceID}
	if gameID != "" {
		parts = append(parts, "-g", gameID)
	}
	if modProfile != "" {
		parts = append(parts, "-p", modProfile)
	}
	return label + strings.Join(append(parts, "--from-file", "<downloaded-file>"), " ")
}

func runModConvert(cmd *cobra.Command, args []string) error {
	var convert bool
	switch strings.ToLower(args[1]) {
	case "on":
		convert = true
	case "off":
		convert = false
	default:
		return fmt.Errorf("second argument must be on|off, got %q", args[1])
	}
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doModConvert(ctx, service, game, args[0], convert)
	})
}

func doModConvert(ctx context.Context, service *core.Service, game *domain.Game, modID string, convert bool) error {
	profileName, err := resolveModTarget(ctx, service, game, modID)
	if err != nil {
		return err
	}

	mod, err := service.GetInstalledMod(ctx, modSource, modID, game.ID, profileName)
	if err != nil {
		if errors.Is(err, domain.ErrModNotFound) {
			return fmt.Errorf("mod not found: %s", modID)
		}
		return fmt.Errorf("looking up mod %s: %w", modID, err)
	}

	// Pak conversion only applies to mods with a pak-kind merge source.
	// Exmodz-only mods have no pak to convert or leave raw, so reject the request.
	if !service.ModHasPakMergeSource(game, mod) {
		return fmt.Errorf("mod %s has no pak merge source: pak conversion does not apply", modID)
	}

	result, err := service.SetModConvertPaks(ctx, modSource, modID, game.ID, profileName, convert)
	if err != nil {
		return fmt.Errorf("setting pak conversion for %s: %w", mod.Name, err)
	}

	// Ruling 15: the ModSettingResult document - result.ConvertPaks is the
	// on/off state, and the notes below are advice derived from the game's
	// own config, not from the result.
	if jsonOutput {
		return emitJSON(result)
	}

	state := "on"
	if !convert {
		state = "off"
	}
	fmt.Printf("%s %s pak conversion: %s\n", colorGreen("✓"), result.Mod.Name, state)
	switch {
	case game.DeployMode != domain.DeployCompile:
		fmt.Println("  note: this game is not merge-compile (deploy_mode: compile); the flag has no effect until it is")
	case !game.ConvertPaks:
		// Copilot round 1 (PR #222): the generic "run 'lmm deploy'" hint is
		// misleading here - the game-level convert_paks: false in
		// games.yaml disables conversion for every mod, so no deploy will
		// convert this one no matter what the per-mod flag says until the
		// game flag is flipped back on.
		fmt.Println("  note: per-mod setting saved, but this game's convert_paks: false in games.yaml currently disables pak conversion for the whole game")
	default:
		fmt.Println("  run 'lmm deploy' to re-sync the merged pak")
	}
	return nil
}
