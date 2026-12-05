package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/spf13/cobra"
)

var profileCmd = &cobra.Command{
	Use:   "profile",
	Short: "Manage mod profiles",
	Long: `Manage mod profiles for organizing different mod configurations.

Profiles allow you to maintain different sets of mods for the same game.
For example, you might have a "vanilla plus" profile and a "total conversion" profile.`,
}

var profileListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all profiles",
	Long: `List all profiles for the specified game.

Examples:
  lmm profile list --game skyrim-se`,
	RunE: runProfileList,
}

var profileCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a new profile",
	Long: `Create a new empty profile for the specified game.

Examples:
  lmm profile create survival --game skyrim-se`,
	Args: cobra.ExactArgs(1),
	RunE: runProfileCreate,
}

var profileDeleteCmd = &cobra.Command{
	Use:   "delete <name>",
	Short: "Delete a profile",
	Long: `Delete a profile and its configuration.

Note: This does not remove the installed mods, only the profile configuration.

The active profile cannot be deleted - its mods are the ones in the game
directory - unless it is the game's only profile and has nothing installed.
Switch to another profile first ('lmm profile switch').

Examples:
  lmm profile delete old-profile --game skyrim-se`,
	Args: cobra.ExactArgs(1),
	RunE: runProfileDelete,
}

var profileRenameCmd = &cobra.Command{
	Use:   "rename <old> <new>",
	Short: "Rename a profile",
	Long: `Rename a profile, moving its configuration and every record that names it.

The profile's mods, load order, hooks, config overrides and default-profile
status all move with it; nothing is re-downloaded and nothing already
deployed to the game directory changes. Renaming onto a name another profile
already uses is refused.

Examples:
  lmm profile rename default survival --game skyrim-se`,
	Args: cobra.ExactArgs(2),
	RunE: runProfileRename,
}

var profileDuplicateCmd = &cobra.Command{
	Use:   "duplicate <source> <new>",
	Short: "Duplicate a profile under a new name",
	Long: `Duplicate a profile as a new one.

The copy is faithful: load order, versions, locks, disabled marks, link
method, hooks and config overrides all carry over. A profile that is an lmm
collection becomes a new collection: the copy gets its own collection id on
its first export and starts again at version 1, keeping the title, author,
description, instructions and the original curator's credit. The new profile is not
made the active profile, and nothing is downloaded. Its mods are recorded as
installed but are deployed to the game directory only when you switch to it
('lmm profile switch'). Duplicating onto a name another profile already uses
is refused.

Examples:
  lmm profile duplicate default experiment --game skyrim-se`,
	Args: cobra.ExactArgs(2),
	RunE: runProfileDuplicate,
}

var profileSwitchCmd = &cobra.Command{
	Use:   "switch <name>",
	Short: "Make another profile the active one and deploy its mods",
	Long: `Switch to a different profile, deploying its mods to the game directory.

This will undeploy mods from the current profile and deploy mods from the new profile.
Prompts for confirmation before making any changes; pass -y/--yes to skip the prompt.

Examples:
  lmm profile switch survival --game skyrim-se
  lmm profile switch survival --game skyrim-se --yes`,
	Args: cobra.ExactArgs(1),
	RunE: runProfileSwitch,
}

var profileExportCmd = &cobra.Command{
	Use:   "export <name>",
	Short: "Export a profile as a shareable collection",
	Long: `Export a profile as an lmm collection: a portable, shareable document
(format version 1, see docs/collection-format.md).

Without -o the document is written to stdout as YAML, so it can be
redirected to a file, diffed or kept in git. -o <file> writes a compressed
.lmmc container instead; add --plain to write the YAML to the file.

The document lists the profile's mods (with their names, so a recipient
without the source still sees what each is), its hooks and config
overrides, and the game by a portable identity (its Steam app id and its
ids on each source) beside this machine's game id. Your link method and
the default flag stay on this machine.

A collection has a stable id: the first export of a profile records one in
the profile, and every later export keeps it. --title, --author,
--description and --instructions add the words a recipient sees before
importing, and --collection-version numbers each version you publish. What
these flags set is saved in the profile, so the next export reuses it and
you only pass what changes; the version is never raised for you.

A collection points at each mod on its source; it never carries a
source's files. Files of your own - a patch, a config pack - can travel
inside the .lmmc: import them into the profile as a mod first ('lmm
import <archive>'), then name that mod with --bundle (as source:id, its
id, or its name; repeatable). A mod from NexusMods, CurseForge or any
other source is refused. A mod a collection already bundled is carried
again whether or not you name it. Bundled files need the .lmmc container,
so --bundle needs -o and refuses --plain. So do binary patches a
collection installed the profile's mods with: the .lmmc carries them, a
plain YAML document only names them.

--json prints the profile document of #309 instead, unchanged.

Examples:
  lmm profile export survival --game skyrim-se > survival.yaml
  lmm profile export survival --game skyrim-se -o survival.lmmc
  lmm profile export survival --game skyrim-se -o survival.yaml --plain
  lmm profile export survival --game skyrim-se -o survival.lmmc --author me --collection-version 2
  lmm profile export survival --game skyrim-se -o survival.lmmc --bundle "My Patch"`,
	Args: cobra.ExactArgs(1),
	RunE: runProfileExport,
}

var profileImportCmd = &cobra.Command{
	Use:   "import [file|https-url]",
	Short: "Import a profile or a collection as a new profile",
	Long: `Import a profile from a file or an https address - an lmm collection
(.lmmc, or its YAML document) or an older profile export - or from a Steam
Workshop or NexusMods collection.

Missing mods are downloaded and installed automatically, after a
confirmation prompt; pass -y/--yes to skip the prompt and answer yes. Use
--no-install to skip that entirely and just save the profile, installing
nothing. Use --force to overwrite an existing profile with the same name
instead of failing.

An lmm collection (what 'lmm profile export' writes) is matched to one of
your games by its Steam app id, then by its source ids; when none or
several match, choose with --game. The plan shows the collection's
description and instructions, its hooks, its config overrides, the items
lmm cannot fetch (to get by hand), and mods from sources you do not have.
A collection that needs features this version of lmm does not have is
refused, with nothing written. --as names the imported profile.

An https address is downloaded (at most 64 MiB for a .lmmc, 4 MiB for a
YAML document; a redirect to plain http is refused) and imported the same
way, with one difference: hooks are never imported from an address, even
with --with-hooks; the plan lists them and the result counts them. The
address is recorded in the profile file as its collection origin, without
any user:password part; everywhere else, lmm shows it without its query
string. An older profile export from an address imports into --game, else
the game its game_id names, and unlike one from a file it takes --as.

Whatever the file's format, two things are held back until you ask, and
both are listed before anything is written. Hooks are scripts lmm would
run, so they are imported only with --with-hooks. Config overrides are
imported when they are text config files (.ini, .cfg, .conf, .txt, .json,
.xml, .toml, .yaml, .yml, .properties, .config, .ltx, .lsx, .cvars,
.ron), except loader configurations that can make the game load a DLL
(doorstop_config.ini, enblocal.ini); those and any other file type are
skipped unless you pass --allow-any-overrides. The result says what was
held back.

A .lmmc may carry its author's own files (bundled items: a patch, a
config pack), which install like any mod and are kept with the
collection, so lmm verify --fix can rebuild them. The plan lists each
with its file count and size. One that holds code (a DLL or other
executable, a system script, or a loader configuration) is skipped
unless you pass --allow-any-overrides. A plain YAML document cannot
carry files, so a bundled item in one is refused.

A collection may also record, per mod file, an exact file list (only the
listed files are installed, each checked against its md5) and binary
patches (BSDIFF40, carried in a .lmmc's patches/ or in a NexusMods
collection's own archive, with its bundled files). A patch is applied
only to the file it was made against, by its CRC32: any other file
refuses the import, with nothing written, where Vortex would install the
file unpatched. A collection that patches code (a DLL or other
executable, a system script, or a loader configuration) is refused
unless you pass --allow-any-overrides. The plan lists every file list and
patch.

--workshop-collection takes a Steam Workshop collection id or the URL of
its page, and imports the collection AS a profile: a collection is a mod
list, which is what a profile is. It needs no API key. The profile RECORDS
the list: items you are already subscribed to (and have tracked with 'lmm
import --workshop') are marked as such, and the rest are listed with what
to do about them - lmm cannot download a Workshop item you are not
subscribed to. The profile is named after the collection unless you name
it with --as.

A Workshop item is game-global: Steam has it on disk and the game loads it
whichever profile is active. So switching to a collection profile deploys
nothing, and the profile is a record of what the collection contains
rather than a set you turn on and off.

The game directory holds the active profile's mods, so an import into a
profile that is not the active one records its mods - downloading what
the cache lacks - and deploys nothing. --switch then switches to the
imported profile once the import finishes, as 'lmm profile switch' does:
the active profile's deployed mods are taken down and the imported
profile is deployed and made active. A collection with items left to
finish switches too, with a warning naming them. A switch that fails
never undoes the import; the import stands, and the switch's error is
reported beside it. --no-switch never switches. With neither, an
interactive run shows what the switch would do and asks "Switch to
<profile> now? [Y/n]" after the import; a run that is not interactive
(stdin is not a terminal, -y, or --json) does not switch.

Examples:
  lmm profile import survival.yaml --game skyrim-se
  lmm profile import survival.yaml --game skyrim-se --yes
  lmm profile import survival.yaml --game skyrim-se --no-install
  lmm profile import survival.yaml --game skyrim-se --force
  lmm profile import survival.lmmc
  lmm profile import survival.lmmc --yes --switch
  lmm profile import survival.lmmc --game skyrim-se --with-hooks --as survival-2
  lmm profile import https://example.com/survival.lmmc --as survival
  lmm profile import --workshop-collection 2500900001 --game space-engineers-2
  lmm profile import --workshop-collection https://steamcommunity.com/sharedfiles/filedetails/?id=2500900001 --as ships`,
	Args: cobra.MaximumNArgs(1),
	RunE: runProfileImport,
}

var profileSyncCmd = &cobra.Command{
	Use:   "sync [name]",
	Short: "Update the profile to match the installed mods (the opposite of apply)",
	Long: `Update the profile YAML to match currently installed/enabled mods in the database.
'lmm profile apply' goes the other way: it makes the game match the profile.

It rewrites the whole profile: enabled mods the profile does not list are
added, and every entry for a mod not installed under the profile at all
is removed, including the ones 'lmm profile import' saved for 'lmm profile
apply' to install. To remove one such entry alone, use 'lmm profile
remove-entry'. An entry for a mod that is
installed but switched off is always kept, with its load-order position and
pinned version: on the active profile a warning says when the database and
the file disagree about it.

Use this if the profile got out of sync, or to migrate from pre-profile installs.
If no name is given, uses the current/default profile. Prompts for
confirmation before making any changes; pass -y/--yes to skip the prompt.

With --collection, the sync updates a collection profile from its origin
instead: a profile imported from an https address fetches it again and
updates when the document is the same collection (its id) at a newer
version; one imported from a NexusMods collection updates to its newest
revision. The plan lists the mods the new version adds, the ones whose pin
it moves (a mod the collection brought in follows it, locked or not), the
ones it no longer lists, and conflicts: mods you changed yourself (locked,
unlocked, updated, rolled back, updated from a file, re-answered the
installer of, reinstalled at another version or with other answers, set to
update automatically, or re-linked) that it changes. A mod the new version drops is kept, as your own, unless
you name it with --remove (or pass --remove-obsolete); a conflict keeps
your version unless you name it with --override (or pass
--override-conflicts). The plugin list, file load orders and config
overrides follow the same rule: what you changed since the collection last
applied them stays yours, and where you both changed something the plan
names the conflict and its --override key (plugin:NAME, plugins:order,
plugins:rules, load_order:ID, override:PATH). The new version passes the same checks an import
does: features this lmm lacks refuse the update, its hooks are listed and
never applied, and overrides that are not text config files are held back
without --allow-any-overrides. --dry-run --json prints the plan.

Examples:
  lmm profile sync --game skyrim-se
  lmm profile sync survival --game skyrim-se
  lmm profile sync survival --game skyrim-se --yes
  lmm profile sync survival --game skyrim-se --collection --dry-run
  lmm profile sync survival --game skyrim-se --collection --remove-obsolete --override 3863`,
	Args: cobra.MaximumNArgs(1),
	RunE: runProfileSync,
}

var profileReorderCmd = &cobra.Command{
	Use:   "reorder [mod-id ...]",
	Short: "View or change load order",
	Long: `View or change the load order of mods in a profile (first = lowest priority).

With no arguments, prints the current load order.
With mod IDs as arguments, sets the new order (first ID = lowest priority).
Mods not listed are appended at the end. A mod ID shared by mods from
different sources is ambiguous; qualify it as "source:modid" instead.

With -i/--interactive, the load order is printed as a numbered list and you
type the positions in the order you want them - no mod IDs needed. Ranges
are accepted ("2-5,1"), positions you leave out keep their current relative
order at the end, Enter keeps the order as it is, and q cancels.

Use -p/--profile to target a profile other than the active one - this
flag belongs to 'reorder' itself, distinct from the game's active profile
used by other 'profile' subcommands.

Examples:
  lmm profile reorder --game skyrim-se
  lmm profile reorder --game skyrim-se --profile survival
  lmm profile reorder -i --game skyrim-se
  lmm profile reorder 12345 67890 11111 --game skyrim-se`,
	Args: cobra.ArbitraryArgs,
	RunE: runProfileReorder,
}

var profileApplyCmd = &cobra.Command{
	Use:   "apply [name]",
	Short: "Make the game match the profile: install, reinstall, enable and disable mods",
	Long: `Make the game match the profile by installing, reinstalling, enabling and
disabling mods. 'lmm profile sync' goes the other way: it updates the profile
to match what is installed.

Use this after manually editing a profile YAML to apply those changes.
If no name is given, uses the current/default profile. Prompts for
confirmation before making any changes; pass -y/--yes to skip the prompt.

The game directory holds the active profile's mods, so only the active
profile is applied; for any other, 'lmm profile switch' makes it active
and deploys it. A game whose profile files do not say which one is active
is not applied at all; 'lmm profile list' says why.

Examples:
  lmm profile apply --game skyrim-se
  lmm profile apply survival --game skyrim-se
  lmm profile apply survival --game skyrim-se --yes`,
	Args: cobra.MaximumNArgs(1),
	RunE: runProfileApply,
}

var (
	profileImportForce        bool
	profileImportNoInstall    bool
	profileImportYes          bool
	profileImportCollection   string
	profileImportNexus        string
	profileImportWithOptional bool
	profileImportGonePins     gonePinFlags
	profileImportOptional     []string
	profileImportAs           string
	profileImportWithHooks    bool
	profileImportAnyOverrides bool
	profileImportSwitch       bool
	profileImportNoSwitch     bool
	profileExportOutput       string
	profileExportPlain        bool
	profileExportMeta         core.CollectionExportOptions
	profileApplyYes           bool
	profileApplyDryRun        bool
	profileSwitchYes          bool
	profileSwitchDryRun       bool
	profileSyncYes            bool
	profileSyncDryRun         bool
	profileReorderProfile     string
	profileReorderInteract    bool
)

func init() {
	profileCmd.AddCommand(profileListCmd)
	profileCmd.AddCommand(profileCreateCmd)
	profileCmd.AddCommand(profileDeleteCmd)
	profileCmd.AddCommand(profileRenameCmd)
	profileCmd.AddCommand(profileDuplicateCmd)
	profileCmd.AddCommand(profileSwitchCmd)
	profileCmd.AddCommand(profileExportCmd)
	profileCmd.AddCommand(profileImportCmd)
	profileCmd.AddCommand(profileSyncCmd)
	profileCmd.AddCommand(profileReorderCmd)
	profileCmd.AddCommand(profileApplyCmd)

	// Switch flags
	profileSwitchCmd.Flags().BoolVarP(&profileSwitchYes, "yes", "y", false, "auto-confirm the switch")
	profileSwitchCmd.Flags().BoolVar(&profileSwitchDryRun, "dry-run", false, "print what the switch would do without changing anything")

	// Import flags
	profileImportCmd.Flags().StringVar(&profileImportCollection, "workshop-collection", "",
		"import a Steam Workshop collection (its id, or the URL of its page) instead of a file")
	profileImportCmd.Flags().StringVar(&profileImportNexus, "nexus-collection", "",
		"import a NexusMods collection (its slug, slug@revision, or the URL of its page) instead of a file")
	profileImportCmd.Flags().BoolVar(&profileImportWithOptional, "with-optional", false,
		"with --nexus-collection, install the collection's optional mods too (they are left out by default)")
	profileImportGonePins.register(profileImportCmd, "with --nexus-collection, ")
	profileImportCmd.Flags().StringSliceVar(&profileImportOptional, "optional", nil,
		"with --nexus-collection, install this optional item (its id as the plan lists it, mod-id:file-id; repeatable)")
	profileImportCmd.Flags().StringVar(&profileImportAs, "as", "",
		"name the imported profile (a collection, --workshop-collection or --nexus-collection; an older profile export names its own)")
	profileImportCmd.Flags().BoolVar(&profileImportWithHooks, "with-hooks", false,
		"import the hooks the file carries (they are scripts lmm runs; listed in the plan)")
	profileImportCmd.Flags().BoolVar(&profileImportAnyOverrides, "allow-any-overrides", false,
		"import overrides that are not text config files, bundled files that hold code, and patches to code, too (listed in the plan; without it the first two are skipped and a collection patching code is refused)")

	// Export flags
	profileExportCmd.Flags().StringVarP(&profileExportOutput, "output", "o", "", "write the collection to this file (a compressed .lmmc unless --plain)")
	profileExportCmd.Flags().BoolVar(&profileExportPlain, "plain", false, "with -o, write the YAML document instead of a .lmmc container")
	profileExportCmd.Flags().StringVar(&profileExportMeta.Title, "title", "", "the collection's display name")
	profileExportCmd.Flags().StringVar(&profileExportMeta.Author, "author", "", "the collection's author")
	profileExportCmd.Flags().StringVar(&profileExportMeta.Description, "description", "", "a description shown to the recipient")
	profileExportCmd.Flags().StringVar(&profileExportMeta.InstallInstructions, "instructions", "", "install instructions shown to the recipient")
	profileExportCmd.Flags().IntVar(&profileExportMeta.Version, "collection-version", 0, "this publish's version number (default: the profile's, else 1)")
	profileExportCmd.Flags().StringArrayVar(&profileExportMeta.Bundle, "bundle", nil,
		"carry this mod's files in the .lmmc as your own (repeatable; a mod imported from a file, named as source:id, its id or its name)")
	profileImportCmd.Flags().BoolVar(&profileImportForce, "force", false, "overwrite existing profile")
	profileImportCmd.Flags().BoolVar(&profileImportNoInstall, "no-install", false, "skip installing missing mods")
	profileImportCmd.Flags().BoolVarP(&profileImportYes, "yes", "y", false, "auto-confirm downloading/installing missing mods")
	profileImportCmd.Flags().BoolVar(&profileImportSwitch, "switch", false,
		"switch to the imported profile once the import finishes, deploying it (the active profile's mods are taken down)")
	profileImportCmd.Flags().BoolVar(&profileImportNoSwitch, "no-switch", false,
		"never switch to the imported profile, and do not ask")
	addFomodFlags(profileImportCmd)

	// Sync flags
	profileSyncCmd.Flags().BoolVarP(&profileSyncYes, "yes", "y", false, "auto-confirm the sync")
	profileSyncCmd.Flags().BoolVar(&profileSyncDryRun, "dry-run", false, "print what the sync would do without changing anything")

	// Apply flags
	profileApplyCmd.Flags().BoolVarP(&profileApplyYes, "yes", "y", false, "auto-confirm changes")
	profileApplyCmd.Flags().BoolVar(&profileApplyDryRun, "dry-run", false, "print what the apply would do without changing anything")

	// Reorder flags
	profileReorderCmd.Flags().StringVarP(&profileReorderProfile, "profile", "p", "", "profile (default: active profile)")
	profileReorderCmd.Flags().BoolVarP(&profileReorderInteract, "interactive", "i", false, "pick the new load order from a numbered list")

	rootCmd.AddCommand(profileCmd)
}

func getProfileManager(service *core.Service) *core.ProfileManager {
	return service.NewProfileManager()
}

func runProfileList(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileList(ctx, service, game)
	})
}

// doProfileList renders the ProfileListing query (#309): the plain
// NAME/MODS/DEFAULT table (and "No profiles found." for an empty one) is
// rebuilt from the same document --json emits, byte-identically to the
// pre-#309 table that formatted straight from pm.List.
func doProfileList(ctx context.Context, service *core.Service, game *domain.Game) error {
	listing, err := service.ListProfiles(ctx, game.ID)
	if err != nil {
		return fmt.Errorf("listing profiles: %w", err)
	}

	if jsonOutput {
		return emitJSON(listing)
	}

	// #446: a game without exactly one active profile is said out loud.
	for _, w := range listing.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}

	if len(listing.Profiles) == 0 {
		fmt.Println("No profiles found.")
		return nil
	}

	w := newDisplayWidthTableWriter(os.Stdout)
	if _, err := fmt.Fprintln(w, "NAME\tMODS\tDEFAULT"); err != nil {
		return fmt.Errorf("writing header: %w", err)
	}
	if _, err := fmt.Fprintln(w, "----\t----\t-------"); err != nil {
		return fmt.Errorf("writing separator: %w", err)
	}

	for _, p := range listing.Profiles {
		defaultMark := ""
		if p.IsDefault {
			defaultMark = "*"
		}
		if _, err := fmt.Fprintf(w, "%s\t%d\t%s\n", p.Name, p.ModCount, defaultMark); err != nil {
			return fmt.Errorf("writing row: %w", err)
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("flushing output: %w", err)
	}

	return nil
}

func runProfileCreate(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileCreate(ctx, service, game, args[0])
	})
}

func doProfileCreate(ctx context.Context, service *core.Service, game *domain.Game, name string) error {
	pm := getProfileManager(service)

	profile, err := pm.Create(ctx, game.ID, name)
	if err != nil {
		return fmt.Errorf("creating profile: %w", err)
	}

	// Ruling 15: the ProfileResult document - the profile as created.
	if jsonOutput {
		return emitJSON(core.NewProfileResult(*profile))
	}

	fmt.Printf("✓ Created profile: %s\n", profile.Name)
	return nil
}

func runProfileDelete(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileDelete(ctx, service, game, args[0])
	})
}

func doProfileDelete(ctx context.Context, service *core.Service, game *domain.Game, name string) error {
	pm := getProfileManager(service)

	// Under --json the document reports WHICH profile was deleted, which
	// means reading it before it is gone; the read happens only on that
	// path so the plain path's behaviour (and its single Delete call) is
	// unchanged. A load failure here is not fatal: Delete below reports a
	// missing profile authoritatively, and a readable-but-unparseable
	// profile still deletes - the document then names it and nothing else.
	var deleted domain.Profile
	if jsonOutput {
		if p, err := pm.Get(ctx, game.ID, name); err == nil {
			deleted = *p
		} else {
			deleted = domain.Profile{Name: name, GameID: game.ID}
		}
	}

	if err := pm.Delete(ctx, game.ID, name); err != nil {
		return fmt.Errorf("deleting profile: %w", err)
	}

	// Ruling 15: the ProfileResult document - the profile as it stood
	// immediately before the delete (see core.ProfileResult).
	if jsonOutput {
		return emitJSON(core.NewProfileResult(deleted))
	}

	fmt.Printf("✓ Deleted profile: %s\n", name)
	return nil
}

func runProfileRename(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileRename(ctx, service, game, args[0], args[1])
	})
}

// doProfileRename renames oldName to newName through the gated core seam
// (core.Service.RenameProfile), which moves the profile file and every DB
// row keyed by profile as one completion chain.
func doProfileRename(ctx context.Context, service *core.Service, game *domain.Game, oldName, newName string) error {
	result, err := service.RenameProfile(ctx, game.ID, oldName, newName)
	if err != nil {
		return fmt.Errorf("renaming profile: %w", err)
	}

	// Ruling 15: the ProfileResult document - the profile under its new name.
	if jsonOutput {
		return emitJSON(result)
	}

	fmt.Printf("✓ Renamed profile: %s → %s\n", oldName, newName)
	return nil
}

func runProfileDuplicate(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileDuplicate(ctx, service, game, args[0], args[1])
	})
}

// doProfileDuplicate clones source as newName through the gated core seam
// (core.Service.DuplicateProfile).
func doProfileDuplicate(ctx context.Context, service *core.Service, game *domain.Game, source, newName string) error {
	result, err := service.DuplicateProfile(ctx, game.ID, source, newName)
	if err != nil {
		return fmt.Errorf("duplicating profile: %w", err)
	}

	// Ruling 15: the ProfileResult document - the new profile.
	if jsonOutput {
		return emitJSON(result)
	}

	fmt.Printf("✓ Duplicated profile: %s → %s\n", source, newName)
	return nil
}

func runProfileSwitch(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileSwitch(ctx, service, game, args[0])
	})
}

// doProfileSwitch owns plan-printing, the "Proceed?" confirmation prompt,
// and event-driven console output; the diff computation and execution live
// in core.PlanProfileSwitch/core.ApplyProfileSwitch (see the task report).
// The prompt deliberately stays here rather than in core: core never blocks
// on user input.
func doProfileSwitch(ctx context.Context, service *core.Service, game *domain.Game, targetName string) error {
	return runSwitch(ctx, service, game, targetName, switchRun{yes: profileSwitchYes, dryRun: profileSwitchDryRun, prompt: "\nProceed? [Y/n]: "})
}

// switchRun is how runSwitch runs: `lmm profile switch`'s --yes and
// --dry-run, and the question it asks before applying - "Proceed?", or an
// import's offer to switch to the profile it imported (#666).
//
// offer marks an import's offer to switch to the profile it imported
// (#666): it asks before every switch, a plan with no mod changes and a
// flag-only plan included, which `lmm profile switch` applies on its own
// confirmation of the target.
type switchRun struct {
	yes, dryRun, offer bool
	prompt             string
}

// confirmSwitch asks prompt unless run.yes, and returns ErrCancelled for
// anything but yes (the default).
func confirmSwitch(run switchRun, prompt string) error {
	if run.yes {
		return nil
	}
	if !jsonOutput {
		fmt.Print(prompt)
	}
	input, err := readPromptLine()
	if err != nil {
		return err
	}
	if input != "" && input != "y" && input != "yes" {
		return ErrCancelled
	}
	return nil
}

// runSwitch is doProfileSwitch, run as run says.
func runSwitch(ctx context.Context, service *core.Service, game *domain.Game, targetName string, run switchRun) error {
	plan, err := service.PlanProfileSwitch(ctx, game, targetName)
	if err != nil {
		return err
	}

	// Ruling 15: --dry-run --json is the Plan document, emitted before any
	// preview - including the already-active and no-changes readouts, both
	// of which the plan itself states (AlreadyActive/NoChanges).
	if run.dryRun && jsonOutput {
		return emitJSON(plan)
	}

	if plan.AlreadyActive {
		if jsonOutput {
			// A run that changes nothing still owes a document: the
			// Result an empty switch produces.
			return emitJSON(&core.SwitchResult{})
		}
		fmt.Printf("Already on profile: %s\n", targetName)
		return nil
	}

	if !jsonOutput {
		if run.dryRun {
			fmt.Printf("Switch plan for profile %q (dry run)\n\n", targetName)
		} else {
			fmt.Printf("Switching to profile: %s\n\n", targetName)
		}
		// #445 review F2: a FlagOnly plan says why it can only mark the
		// target - before the prompt, since that is what is being asked.
		for _, w := range plan.Warnings {
			fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
		}
		printIncomplete(plan.Unresolved) // #660
	}

	if plan.FlagOnly {
		return applyFlagOnlySwitch(ctx, service, game, plan, run)
	}

	// progress prints every diagnostic and per-mod status line at its exact
	// point of occurrence, driven entirely by core.ApplyProfileSwitch's
	// events. result.Notes is never separately batch-printed below: every
	// Notes entry (the disable/enable loops' --verbose-gated warnings, and
	// #269's profile-scope advisory) has a corresponding event here already.
	// The install loop's UpsertMod refusal is a SwitchInstallWarning now, not
	// a Note (#294, Ruling 5's class extension - Task 13b) - it reaches the
	// user unconditionally through result.Warnings below instead of a case
	// here.
	//
	// Declared HERE, above the no-work branch, rather than beside the Apply
	// call it usually feeds: a profile holding only Steam Workshop items has
	// nothing to disable, enable or install, so plan.NoChanges is true - and
	// that branch used to pass core a nil sink, throwing away the one event
	// core does emit on that path (#345, N3).
	progress := switchProgress

	if plan.NoChanges {
		// #631 review: a file the switch keeps as the user changed it is
		// listed here too, as in every other plan.
		if !jsonOutput {
			printOverrideChanges(plan.Overrides)
		}
		// No mod changes, just switch the default - ApplyProfileSwitch's
		// three loops are all empty, so this is exactly a SetDefault call.
		// A dry run must not make even that one write.
		if run.dryRun {
			return nil
		}
		// #666 review: an import's offer asks even here - the switch still
		// makes another profile the active one.
		if run.offer {
			if !jsonOutput {
				fmt.Printf("%s lists the same mods as %s: switching deploys and takes down nothing, and makes %s the active profile.\n",
					targetName, plan.From, targetName)
			}
			if err := confirmSwitch(run, run.prompt); err != nil {
				return err
			}
		}
		result, err := service.ApplyProfileSwitch(ctx, game, plan, quietSink(progress))
		if err != nil {
			return err
		}
		if jsonOutput {
			return emitJSON(result)
		}
		// #631: a file the user changed, which the switch's override
		// convergence left in place, is said even here.
		for _, w := range result.Warnings {
			fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
		}
		fmt.Printf("✓ Switched to profile: %s\n", targetName)
		return nil
	}

	// The preview is the plan rendered for the human about to confirm it;
	// under --json the document is the whole output (Ruling 15).
	if !jsonOutput {
		if len(plan.ToDisable) > 0 {
			fmt.Printf("Will disable %d mod(s):\n", len(plan.ToDisable))
			for _, im := range plan.ToDisable {
				fmt.Printf("  - %s (%s)\n", im.Name, im.ID)
			}
		}

		if len(plan.ToEnable) > 0 {
			fmt.Printf("Will enable %d mod(s):\n", len(plan.ToEnable))
			for _, im := range plan.ToEnable {
				fmt.Printf("  + %s (%s)\n", im.Name, im.ID)
			}
		}

		if len(plan.ToInstall) > 0 {
			fmt.Printf("Will install %d mod(s):\n", len(plan.ToInstall))
			for _, ref := range plan.ToInstall {
				fmt.Printf("  ↓ %s%s\n", planRefLine(ref), reinstallNote(plan.ReinstallReasons[domain.ModKey(ref.SourceID, ref.ModID)]))
			}
		}
		printOverrideChanges(plan.Overrides)
		printHandOffs("", plan.Handoffs)            // #638
		printStoredFiles("", plan.Heals, nil)       // #662
		printReplacedFiles("", plan.ReplacedFiles)  // #683
		printCachePrunePreview("", plan.CachePrune) // #678
	}

	// A dry run stops here: it has shown the plan and must change nothing.
	if run.dryRun {
		return nil
	}

	// Confirm unless --yes. #382: a decline is ErrCancelled, exit 2, like
	// every other declined confirmation - this used to print "Cancelled."
	// and exit 0, so `lmm profile switch p && echo switched` printed
	// "switched" over a switch that never happened. Execute prints the
	// notice.
	if err := confirmSwitch(run, run.prompt); err != nil {
		return err
	}

	result, err := service.ApplyProfileSwitch(ctx, game, plan, quietSink(progress))
	// #470's twin: a switch that ran to the end with a mod it could not
	// install or deploy is not "Switched", though the target is now active.
	// The error names each failed mod and exits non-zero; under --json its
	// envelope's details are the whole result, warnings and per-mod
	// outcomes included.
	var incomplete *core.ProfileSwitchIncompleteError
	if errors.As(err, &incomplete) {
		if !jsonOutput {
			for _, w := range result.Warnings {
				fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
			}
			fmt.Printf("\n✗ Profile %s is now active, but %d mod(s) failed.\n", targetName, len(result.Failed))
		}
		return err
	}
	if err != nil {
		// Task 13 review round 1, Important 1: ApplyProfileSwitch's
		// error-path convention returns diagnostics accumulated before the
		// failure alongside it, but the #294 install-loop warning below
		// lives on result.Warnings, not on a live progress event - it was
		// never printed above, so it must be surfaced here or it is
		// silently dropped on the fatal path. Unit Q review M3: under
		// --json stderr is off limits (Ruling 15), so the warnings ride the
		// error into the envelope's "details" instead of vanishing.
		if result != nil && len(result.Warnings) > 0 {
			if jsonOutput {
				return &core.ProfileWarningsError{Err: err, Warnings: result.Warnings}
			}
			for _, w := range result.Warnings {
				fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
			}
		}
		return err
	}

	// Ruling 15: the SwitchResult document, which carries Warnings itself.
	if jsonOutput {
		return emitJSON(result)
	}

	// #197 postsmoke fix / #294 Ruling 5's class extension (Task 13b):
	// SwitchResult.Warnings (unconditional stderr, unlike .Notes above) -
	// the install loop's refused UpsertMod (a LOCKED profile ref, #143),
	// then a merged-pak sync failure for the target profile. Previously
	// this whole result was discarded.
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}

	printCachePruned("", result.CachePruned) // #678
	fmt.Printf("\n✓ Switched to profile: %s\n", targetName)
	return nil
}

// applyFlagOnlySwitch is doProfileSwitch for a core.SwitchPlan with
// FlagOnly set (#445 review F2): there is nothing to preview but the plan's
// warning, already printed, so it confirms, marks the target and reports
// the result's warning - that nothing was deployed or removed, and what to
// run next.
func applyFlagOnlySwitch(ctx context.Context, service *core.Service, game *domain.Game, plan *core.SwitchPlan, run switchRun) error {
	if run.dryRun {
		return nil
	}
	prompt := fmt.Sprintf("Mark %s as the active profile? [Y/n]: ", plan.To)
	if run.offer {
		// #666 review: an import's offer says what this switch is - it
		// only marks the profile active - and asks its own question.
		if !jsonOutput {
			fmt.Printf("Switching to %s only marks it as the active profile: nothing is deployed or taken down.\n", plan.To)
		}
		prompt = run.prompt
	}
	if err := confirmSwitch(run, prompt); err != nil {
		return err
	}
	result, err := service.ApplyProfileSwitch(ctx, game, plan, nil)
	if err != nil {
		return err
	}
	if jsonOutput {
		return emitJSON(result)
	}
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	fmt.Printf("✓ Marked %s as the active profile of %s\n", plan.To, game.ID)
	return nil
}

// switchProgress prints a profile switch's events at their exact point of
// occurrence (doProfileSwitch's, and an import's switch, #666). Nothing
// prints Notes afterwards: each has its event here already.
func switchProgress(e core.Event) {
	p, ok := lineOf(e)
	if !ok {
		return
	}
	switch p.Phase {
	case core.SwitchDisableNote:
		if verbose {
			fmt.Printf("  %s\n", p.Detail)
		}
	case core.SwitchDisabled:
		fmt.Printf("  ✓ Disabled: %s\n", p.ModName)
	case core.SwitchEnableNote:
		if verbose {
			fmt.Printf("  %s\n", p.Detail)
		}
	case core.SwitchEnabled:
		fmt.Printf("  ✓ Enabled: %s\n", p.ModName)
	case core.SwitchInstalling:
		fmt.Println("\nInstalling missing mods...")
	case core.SwitchInstallingMod:
		fmt.Printf("  Installing %s:%s...\n", p.SourceID, p.ModID)
	case core.SwitchInstallError:
		fmt.Printf("    Error: %s\n", p.Detail)
	case core.SwitchDownloading:
		printProgressLine("\r    Downloading: %.1f%%", p.Percent)
	case core.SwitchDownloadFailed:
		fmt.Println()
		fmt.Printf("    Error: %s\n", p.Detail)
	case core.SwitchDownloadDone:
		fmt.Println()
	case core.SwitchInstalled:
		fmt.Printf("    ✓ Installed: %s\n", p.ModName)
	case core.DeployExternalSkipped:
		// #269/#345 N3: design §2's advisory - "N Steam Workshop items
		// stay active regardless of profile". Unconditional, not
		// --verbose-gated: it explains a fact about the switch the user
		// cannot see any other way.
		fmt.Printf("  %s\n", p.Detail)
	}
}

func runProfileExport(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileExport(ctx, service, game, args[0])
	})
}

// doProfileExport writes the profile as a version-1 collection (#621):
// YAML on stdout, or with -o a .lmmc container (or YAML with --plain).
// --json keeps #309's document (core.Service.ExportProfile), unchanged.
// The export's notes go to stderr, so stdout carries exactly one document.
func doProfileExport(ctx context.Context, service *core.Service, game *domain.Game, name string) error {
	if jsonOutput {
		if profileExportOutput != "" || profileExportPlain || exportMetaSet(profileExportMeta) {
			return fmt.Errorf("--json prints the profile document; it cannot be combined with -o, --plain, --bundle or the collection metadata flags")
		}
		exported, err := service.ExportProfile(ctx, game.ID, name)
		if err != nil {
			return fmt.Errorf("exporting profile: %w", err)
		}
		return emitJSON(exported)
	}

	// #623: bundled files travel only in a container.
	if len(profileExportMeta.Bundle) > 0 && (profileExportOutput == "" || profileExportPlain) {
		return fmt.Errorf("--bundle carries files, which only a .lmmc container holds: export with -o <file>.lmmc (without --plain)")
	}
	export, err := service.ExportCollection(ctx, game.ID, name, profileExportMeta)
	if err != nil {
		return fmt.Errorf("exporting profile: %w", err)
	}
	for _, note := range export.Notes {
		fmt.Fprintf(os.Stderr, "Note: %s\n", note)
	}
	if n := len(export.Bundled); n > 0 && (profileExportOutput == "" || profileExportPlain) {
		fmt.Fprintf(os.Stderr, "Note: this profile's %d bundled item(s) (%s) travel only in a .lmmc container: this YAML document lists them, and an import of it refuses them. Export with -o <file>.lmmc to share them.\n",
			n, strings.Join(export.Bundled, ", "))
	}
	if profileExportOutput == "" {
		_, err := os.Stdout.Write(export.Document)
		return err
	}
	data := export.Document
	if !profileExportPlain {
		if data, err = export.Container(); err != nil {
			return fmt.Errorf("exporting profile: %w", err)
		}
	}
	if err := os.WriteFile(profileExportOutput, data, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", profileExportOutput, err)
	}
	fmt.Printf("✓ Exported %s to %s\n", name, profileExportOutput)
	return nil
}

// exportMetaSet reports whether any collection metadata or --bundle flag
// was given.
func exportMetaSet(meta core.CollectionExportOptions) bool {
	return meta.ID != "" || meta.Version != 0 || meta.Title != "" || meta.Author != "" ||
		meta.Description != "" || meta.InstallInstructions != "" || len(meta.Bundle) > 0 || meta.NoRecord
}

// planRefLine renders one mod reference of a plan document - a core.
// ImportPlan bucket entry, or a core.ProfileApplyPlan install entry.
//
// The version goes through displayModVersion, never raw (#365): a profile
// document can name a Steam Workshop item, whose Version is the 19-digit
// content id, and since #365 core stamps the ref's own external /
// updated_at so this line can say the revision date instead. A ref with
// neither prints no version at all rather than a bare "v".
func planRefLine(ref domain.ModReference) string {
	// #607: a stated mod type changes where the mod deploys, so a plan
	// says so.
	if ref.ModType != "" {
		t := ref.ModType
		ref.ModType = ""
		return planRefLine(ref) + " (type " + t + ")"
	}
	workshop := ref.DisplayVersion != "" || ref.External
	shown := displayModVersion(workshop, ref.Version, ref.UpdatedAt)
	if ref.DisplayVersion != "" {
		shown = ref.DisplayVersion
	}
	if core.VersionText(&domain.Mod{Version: shown}) == "" || shown == core.NoRevisionDate {
		return fmt.Sprintf("%s:%s", ref.SourceID, ref.ModID)
	}
	if workshop {
		return fmt.Sprintf("%s:%s (%s)", ref.SourceID, ref.ModID, shown)
	}
	return fmt.Sprintf("%s:%s v%s", ref.SourceID, ref.ModID, shown)
}

// reinstallNote is a plan line's suffix for a converge plan's reinstall
// reason (#639): a mod reinstalled at the version it has, because the
// profile pins another set of its files. Empty for no reason.
func reinstallNote(reason string) string {
	if reason == core.ReinstallFilesChanged {
		return " (reinstall: files changed)"
	}
	return ""
}

func runProfileImport(cmd *cobra.Command, args []string) error {
	if err := checkImportSwitchFlags(); err != nil {
		return err
	}
	// #607: --nexus-collection is a third input, exclusive of the other
	// two; --with-optional means something only for it.
	if profileImportNexus != "" {
		if len(args) > 0 || profileImportCollection != "" {
			return fmt.Errorf("--nexus-collection imports a NexusMods collection; it cannot also take a file path or --workshop-collection")
		}
		return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
			return doNexusCollectionImport(ctx, service, game)
		})
	}
	if profileImportWithOptional {
		return fmt.Errorf("--with-optional opts a NexusMods collection's optional mods in; use it with --nexus-collection")
	}
	if used := profileImportGonePins.used(); len(used) > 0 {
		return fmt.Errorf("%s decide a NexusMods collection's pinned files the source no longer offers; use them with --nexus-collection", strings.Join(used, ", "))
	}
	if len(profileImportOptional) > 0 {
		return fmt.Errorf("--optional opts one of a NexusMods collection's optional mods in; use it with --nexus-collection")
	}
	// #269 W2: --workshop-collection is a second INPUT to the same flow,
	// mutually exclusive with a file - a collection is not a document on
	// disk, and taking both would leave lmm guessing which one the user
	// meant.
	if profileImportCollection != "" {
		if len(args) > 0 {
			return fmt.Errorf("--workshop-collection imports a Steam Workshop collection; it cannot also take a file path")
		}
		return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
			return doProfileImportCollection(ctx, service, game)
		})
	}
	if len(args) == 0 {
		return fmt.Errorf("a profile file or https address is required (or use --workshop-collection <id|url>, or --nexus-collection <ref>)")
	}
	filePath := args[0]
	// #622: an https address is fetched by core, whatever the document's
	// version: a collection or a version-0 export. Its hooks are never
	// imported. The game is --game's when given, else the document's own.
	if core.IsCollectionURL(filePath) {
		explicitGame := gameID
		return withService(cmd, func(ctx context.Context, service *core.Service) error {
			return doCollectionURLImport(ctx, service, filePath, explicitGame)
		})
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("reading file: %w", err)
	}
	// #621: a collection (a .lmmc container, or YAML with lmm_collection)
	// takes the collection path; anything else is a version-0 export and
	// keeps today's path exactly. The game is the one --game names, never
	// the default: a collection names its own game, matched by portable
	// identity.
	if core.IsCollectionDocument(data) {
		explicitGame := gameID
		return withService(cmd, func(ctx context.Context, service *core.Service) error {
			return doCollectionImport(ctx, service, data, explicitGame)
		})
	}
	if profileImportAs != "" {
		return fmt.Errorf("--as names a profile imported from a collection; an older profile export names its own profile")
	}
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileImport(ctx, service, game, data)
	})
}

// doProfileImportCollection renders `lmm profile import
// --workshop-collection` (#269 W2).
//
// The engine is core.PlanWorkshopCollectionImport /
// ApplyWorkshopCollectionImport - which is the ordinary import flow with the
// collection resolved into a profile document in front of it. This function
// only prints: the collection, what each item means for this machine, and
// the result.
//
// There is no "download and install?" prompt, because there is nothing to
// answer: core forces NoInstall for a collection import (see
// ApplyWorkshopCollectionImport), and every un-subscribed item already
// carries the one sentence that resolves it.
func doProfileImportCollection(ctx context.Context, service *core.Service, game *domain.Game) error {
	plan, err := service.PlanWorkshopCollectionImport(ctx, game, profileImportAs, profileImportCollection)
	if err != nil {
		return err
	}
	c := plan.WorkshopCollection

	if !jsonOutput {
		name := c.Name
		if name == "" {
			name = "Collection " + c.CollectionID
		}
		fmt.Printf("Importing collection: %s\n", name)
		if c.URL != "" {
			fmt.Printf("  %s\n", c.URL)
		}
		fmt.Printf("\nFound %d item(s); importing as profile %q.\n", len(c.Items), c.ProfileName)
		for _, item := range c.Items {
			label := item.Name
			if label == "" {
				label = "Workshop item " + item.FileID
			}
			if item.Tracked {
				fmt.Printf("  ✓ %s\n", label)
				continue
			}
			fmt.Printf("  ↓ %s — %s\n", label, item.Note)
		}
		if plan.Exists {
			fmt.Printf("\nA profile named %q already exists.\n", c.ProfileName)
		}
		printImportSwitchNotice(plan, game) // #666
	}

	switching := false
	progress := func(e core.Event) {
		p, ok := lineOf(e)
		if !ok {
			return
		}
		if switching {
			switchProgress(e)
			return
		}
		if importSwitchPhase(p) {
			switching = true
			return
		}
		if p.Phase == core.ImportSaved {
			fmt.Printf("\n✓ Imported profile: %s\n", p.ModName)
		}
	}

	result, err := service.ApplyWorkshopCollectionImport(ctx, game, plan,
		core.ProfileImportOptions{Force: profileImportForce, Switch: profileImportSwitch}, quietSink(progress))
	if err != nil {
		return err
	}
	if jsonOutput {
		// The collection AND the result: the counts alone say nothing about
		// WHICH items need subscribing, and that per-item remedy is the
		// only part of this flow a script can act on (#346, W2 Minor 6).
		if err := emitJSON(&core.WorkshopCollectionImportResult{Collection: c, Result: result}); err != nil {
			return err
		}
		return reportImportSwitch(result.Switch, nil)
	}
	for _, note := range result.Notes {
		fmt.Printf("  %s\n", note)
	}
	// Deliberately NOT the file-import path's "switch ... to make it
	// active": every ref in a collection profile is a game-global Workshop
	// item, so a switch to it deploys nothing of the collection's and
	// changes nothing about what the game loads for it (W2 review,
	// Important 5). It does take down what the active profile deployed
	// (#666), which the switch's own plan shows before it is offered.
	fmt.Printf("\nThe profile records the collection's list. "+
		"Steam decides what the game loads for these items, so switching to %s deploys none of them.\n",
		result.ProfileName)
	return finishImportSwitch(ctx, service, game, result, true, nil)
}

// doNexusCollectionImport is `lmm profile import --nexus-collection <ref>`
// (#607): core converts the collection into an lmm collection document and
// plans it (PlanSourceCollectionImport); the preview, prompt and apply are
// every collection import's (runImportPlan), whose collection preview adds
// the source collection's own part.
func doNexusCollectionImport(ctx context.Context, service *core.Service, game *domain.Game) error {
	plan, err := service.PlanSourceCollectionImport(ctx, game, core.SourceCollectionImportRequest{
		SourceID: "nexusmods", Ref: profileImportNexus, ProfileName: profileImportAs, WithOptional: profileImportWithOptional,
		GonePins: profileImportGonePins.choices("nexusmods"),
		Optional: profileImportOptional,
	})
	if err != nil {
		return err
	}
	return runImportPlan(ctx, service, game, plan)
}

// doProfileImport owns preview-printing, the "Download and install mods?"
// confirmation prompt, and event-driven console output; the categorization,
// save, and download/install loop all live in core.PlanImport/
// core.ApplyImport (Phase 6b Task 8 - see the task report for the full
// mapping).
//
// Ruling 7 delta (v2 Phase 3): the prompt now runs BEFORE ApplyImport and
// its answer travels as core.ProfileImportOptions.Install - the decision is
// fully derivable from the plan (NeedsRedownload/Missing), so core never
// calls back into the frontend (Ruling 1). The visible consequence is
// ordering: the prompt (and, on a decline, its "Skipped." line) now precede
// "✓ Imported profile: <name>" instead of following it - the profile is no
// longer saved before the question is asked.
func doProfileImport(ctx context.Context, service *core.Service, game *domain.Game, data []byte) error {
	plan, err := service.PlanImport(ctx, game, data)
	if err != nil {
		// PlanImport's only failure mode is a parse error, already wrapped
		// ("parsing profile: %w") - matching doProfileImport's own historical
		// wrapping exactly.
		return err
	}
	return runImportPlan(ctx, service, game, plan)
}

// doCollectionImport is `lmm profile import <file>` for an lmm collection
// (#621): core.PlanCollectionImport matches the game (explicitGame when
// --game named one) and plans; the preview, prompt and summary are the
// ordinary import's (runImportPlan), with the collection's own part
// printed first.
func doCollectionImport(ctx context.Context, service *core.Service, data []byte, explicitGame string) error {
	plan, err := service.PlanCollectionImport(ctx, core.CollectionImportRequest{
		Data: data, Input: core.CollectionFromFile, GameID: explicitGame, ProfileName: profileImportAs,
	})
	if err != nil {
		return err
	}
	game, err := service.GetGame(plan.Collection.GameID)
	if err != nil {
		return fmt.Errorf("%w: %s", err, plan.Collection.GameID)
	}
	return runImportPlan(ctx, service, game, plan)
}

// doCollectionURLImport is `lmm profile import https://…` (#622):
// core.PlanCollectionImportURL fetches the document and plans it as a
// collection import (a version-0 export included), recording the address
// as the profile's origin; the rest is every collection import's.
func doCollectionURLImport(ctx context.Context, service *core.Service, link, explicitGame string) error {
	plan, err := service.PlanCollectionImportURL(ctx, core.CollectionURLImportRequest{
		URL: link, GameID: explicitGame, ProfileName: profileImportAs,
	})
	if err != nil {
		return err
	}
	game, err := service.GetGame(plan.Collection.GameID)
	if err != nil {
		return fmt.Errorf("%w: %s", err, plan.Collection.GameID)
	}
	return runImportPlan(ctx, service, game, plan)
}

// runImportPlan previews, confirms and applies an import plan - a
// version-0 document's, or a collection's (plan.Collection set), which
// adds its own preview, refuses on the feature gate before any prompt,
// and applies through core.ApplyCollectionImport.
func runImportPlan(ctx context.Context, service *core.Service, game *domain.Game, plan *core.ImportPlan) error {
	collection := plan.Collection
	if collection != nil && !jsonOutput {
		printCollectionPlan(collection, game)
	}
	if collection != nil && len(collection.Unsupported) > 0 {
		// The plan always renders; the apply refuses, writing nothing,
		// and there is nothing to ask first: an unsupported feature. (A
		// pinned file the source no longer offers no longer refuses,
		// #660: it defaults to the current file, or is left to finish.)
		_, err := service.ApplyCollectionImport(ctx, game, plan, core.ProfileImportOptions{}, nil)
		return err
	}

	noInstall := profileImportNoInstall
	// #607: an account the source serves no downloads to records every item
	// that would need one; only a mod another profile already has (no
	// download) is installed, and asked about.
	manual := collection != nil && collection.Source != nil && collection.Source.ManualDownload

	// Show summary - printed purely from the plan, matching the
	// pre-extraction CLI's preview exactly. Not under --json: the document
	// is the run's whole output (Ruling 15).
	if !jsonOutput {
		fmt.Printf("Importing profile: %s\n\n", plan.Profile.Name)
		totalMods := len(plan.Installed) + len(plan.AlreadyCached) + len(plan.NeedsRedownload) + len(plan.Missing)
		fmt.Printf("Found %d mod(s) in profile.\n", totalMods)
		if len(plan.Installed) > 0 {
			fmt.Printf("  ✓ %d already installed\n", len(plan.Installed))
		}
		if noInstall {
			// #472: under --no-install every pending mod gets the same one
			// accurate line - the document names it, nothing installs or
			// deploys it - instead of a bucket that promised an install.
			printNoInstallRefs(slices.Concat(plan.AlreadyCached, plan.NeedsRedownload, plan.Missing), "--no-install")
		} else if manual {
			toFetch, bundled := splitBundledRefs(slices.Concat(plan.NeedsRedownload, plan.Missing))
			printNoInstallRefs(toFetch, "manual downloads")
			// #610: the collection carries its bundled items, so they need
			// no download on any account.
			if len(bundled) > 0 {
				fmt.Printf("  ↓ %d bundled in the collection, will be installed:\n", len(bundled))
				for _, ref := range bundled {
					fmt.Printf("    - %s\n", planRefLine(ref))
				}
			}
		}
		// #371: these are installed under ANOTHER profile - the bytes are
		// here, but this profile still needs its own rows, so they are
		// pending work, not "already installed".
		if len(plan.AlreadyCached) > 0 && !noInstall {
			fmt.Printf("  + %d already downloaded, will be added to this profile:\n", len(plan.AlreadyCached))
			for _, ref := range plan.AlreadyCached {
				fmt.Printf("    - %s\n", planRefLine(ref))
			}
		}
		if len(plan.NeedsRedownload) > 0 && !noInstall && !manual {
			fmt.Printf("  ⚠ %d cache missing, need re-download:\n", len(plan.NeedsRedownload))
			for _, ref := range plan.NeedsRedownload {
				fmt.Printf("    - %s%s\n", planRefLine(ref), reinstallNote(plan.ReinstallReasons[domain.ModKey(ref.SourceID, ref.ModID)]))
			}
		}
		if len(plan.Missing) > 0 && !noInstall && !manual {
			fmt.Printf("  ↓ %d need to be downloaded:\n", len(plan.Missing))
			for _, ref := range plan.Missing {
				fmt.Printf("    - %s\n", planRefLine(ref))
			}
		}
		if !noInstall {
			printStoredFiles("  ", plan.Heals, nil) // #662
			if plan.HealsUnchecked > 0 {
				fmt.Printf("  %d more mod(s) with several stored files were not looked up; any heal is said when the import reaches it.\n", plan.HealsUnchecked)
			}
		}
		if plan.RecordedOnly && !noInstall && !profileImportSwitch && len(plan.AlreadyCached)+len(plan.NeedsRedownload)+len(plan.Missing) > 0 {
			// #462: the game directory holds the active profile's mods.
			fmt.Printf("\n%s is not the active profile of %s (%s is), so the import records these mods in it - downloading what the cache lacks - and deploys nothing; `lmm profile switch %s` deploys them.\n",
				plan.Profile.Name, game.Name, plan.ActiveProfile, plan.Profile.Name)
		}
		printImportSwitchNotice(plan, game) // #666
		printImportGates(plan)
	}

	// #371: AlreadyCached counts as pending too - it is installed, just not
	// downloaded, and declining leaves the profile without those rows.
	pendingCount := len(plan.AlreadyCached) + len(plan.NeedsRedownload) + len(plan.Missing)
	if manual {
		_, bundled := splitBundledRefs(slices.Concat(plan.NeedsRedownload, plan.Missing))
		pendingCount = len(plan.AlreadyCached) + len(bundled)
	}

	declined := false

	opts := core.ProfileImportOptions{
		Force: profileImportForce, NoInstall: profileImportNoInstall,
		WithHooks: profileImportWithHooks, AllowAnyOverrides: profileImportAnyOverrides,
		Switch: profileImportSwitch, // #666
	}
	if pendingCount > 0 && !noInstall {
		if profileImportYes {
			opts.Install = true
		} else {
			if !jsonOutput {
				if plan.RecordedOnly {
					fmt.Print("\nRecord mods in the profile (downloading what is missing)? [Y/n]: ")
				} else {
					fmt.Print("\nDownload and install mods? [Y/n]: ")
				}
			}
			input, err := readPromptLine()
			if err != nil {
				// A genuine stdin read failure, not an ordinary decline (see
				// readPromptLine's own doc comment): propagate it verbatim and
				// print nothing further - and, now that the prompt precedes
				// Apply, without saving the profile either.
				return err
			}
			if input != "" && input != "y" && input != "yes" {
				declined = true
				fmt.Printf("Skipped. %s\n", installLaterHint(plan.Profile.Name))
				// #666: a switch would install what was just declined.
				if opts.Switch {
					opts.Switch = false
					fmt.Printf("Not switching to %s: switching would install the mods just skipped.\n", plan.Profile.Name)
				}
				// Unreachable under --json: readPromptLine above refuses to
				// read stdin there (Ruling 2), so a decline is impossible.
			} else {
				opts.Install = true
			}
		}
	}

	// progress prints every diagnostic and status line at its exact point of
	// occurrence, driven entirely by core.ApplyImport's progress events -
	// including the sole diagnostic that also lands in result.Notes (see
	// core.ProfileImportResult's doc comment). Notes is never separately
	// batch-printed below: it has a corresponding event here already.
	// --switch's switch (#666) prints as `lmm profile switch` does.
	switching := false
	progress := func(e core.Event) {
		p, ok := lineOf(e)
		if !ok {
			return
		}
		if switching {
			switchProgress(e)
			return
		}
		if importSwitchPhase(p) {
			switching = true
			return
		}
		switch p.Phase {
		case core.ImportSaved:
			fmt.Printf("\n✓ Imported profile: %s\n", p.ModName)
		case core.ImportInstalling:
			if plan.RecordedOnly {
				fmt.Println("\nDownloading and recording mods...")
			} else {
				fmt.Println("\nDownloading and installing mods...")
			}
		case core.ImportModInstalling:
			// #462: a recorded-only import installs nothing.
			verb := "Installing"
			if plan.RecordedOnly {
				verb = "Recording"
			}
			fmt.Printf("  %s %s:%s...\n", verb, p.SourceID, p.ModID)
		case core.ImportDownloading:
			printProgressLine("\r    Downloading: %.1f%%", p.Percent)
		case core.ImportModFailed:
			if strings.HasPrefix(p.Detail, "download failed:") {
				fmt.Println()
			}
			fmt.Printf("    Error: %s\n", p.Detail)
		case core.ImportDownloadReused:
			fmt.Printf("    %s\n", p.Detail)
		case core.ImportDownloadDone:
			fmt.Println()
		case core.ImportModInstalled:
			if plan.RecordedOnly {
				fmt.Printf("    ✓ Recorded: %s\n", p.ModName)
			} else {
				fmt.Printf("    ✓ Installed: %s\n", p.ModName)
			}
		case core.ImportNote:
			if verbose {
				fmt.Printf("    %s\n", p.Detail)
			}
		}
	}

	// #615: FOMOD questions the import reports on its result are answered
	// and the import re-run (it refused with nothing written).
	fa, err := newFomodAnswerer(service)
	if err != nil {
		return err
	}
	result, err := applyAnsweringFomod(fa, func(answers map[string]domain.FomodChoices) (*core.ProfileImportResult, error) {
		opts.Fomod = answers
		if collection != nil {
			return service.ApplyCollectionImport(ctx, game, plan, opts, quietSink(progress))
		}
		return service.ApplyImport(ctx, game, plan, opts, quietSink(progress))
	}, func(r *core.ProfileImportResult) *core.FomodChoicesRequiredError {
		if r == nil {
			return nil
		}
		return r.FomodChoicesRequired
	})
	// #660: a collection import never stops to ask; once it has installed
	// everything else, the answers --fomod-choices or --fomod-defaults give
	// answer the installers it left to finish.
	if collection != nil && (fomodDefaults || fomodChoicesPath != "") && result != nil && len(result.Todos) > 0 &&
		(err == nil || errors.As(err, new(*core.ProfileImportIncompleteError))) {
		if ferr := finishInstallersAfterImport(ctx, service, game, fa, result); ferr != nil {
			return ferr
		}
		if result.Failed == 0 {
			err = nil
		}
	}
	// #485: saving the profile and continuing past a failed mod remains a
	// useful partial outcome, but it is not a successful import. The typed
	// error carries result for --json; plain output keeps the summary below.
	var incomplete *core.ProfileImportIncompleteError
	var incompleteErr error
	if errors.As(err, &incomplete) {
		if jsonOutput {
			return err
		}
		incompleteErr = err
		err = nil
	}
	if err != nil {
		// Diagnostics accumulated before a fatal error were already printed
		// above, live, via progress. ApplyImport's own error is already
		// appropriately wrapped (e.g. "importing profile: %w" for a failed
		// save) or bare (ctx cancellation) - no additional wrapping here.
		return err
	}

	// Ruling 15: the ProfileImportResult document, which carries Warnings
	// and the Installed/Failed/Skipped counters the summary below renders.
	if jsonOutput {
		doc := any(result)
		if collection != nil {
			doc = &core.CollectionImportResult{Collection: collection, Result: result}
		}
		if err := emitJSON(doc); err != nil {
			return err
		}
		return reportImportSwitch(result.Switch, fomodUnanswered(result.FomodChoicesRequired))
	}

	// #621: a collection's notes (its external items) are appended after
	// the apply, never as events, so they print here; and what the import
	// gates held back prints for every import, plainly, with its flag.
	if collection != nil {
		for _, note := range result.Notes {
			fmt.Printf("  %s\n", note)
		}
	}
	printImportGatesResult(plan, result)

	// #197 postsmoke fix: result.Warnings was never read - a merged-pak
	// sync failure only ever reached the ImportNote progress event above
	// (--verbose-gated), so it was silent by default. Print unconditionally
	// as the loud backstop, matching applyRecompile's identical fix (M4).
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}

	// #660: a collection import installs what it can and lists the rest as
	// items left to do, each with the command that resolves it; its last
	// line is the command to run next.
	if collection != nil && !noInstall && !declined && result.Total > 0 {
		fmt.Printf("\n--- Summary ---\n")
		if result.ReusedDownloads > 0 {
			fmt.Printf("Reused %d downloaded file(s) from an earlier attempt.\n", result.ReusedDownloads)
		}
		printCollectionImportSummary(result)
		if incompleteErr != nil {
			// Already said, in full: the exit status says it is unfinished.
			incompleteErr = fmt.Errorf("%w", ErrReported)
		}
		return finishImportSwitch(ctx, service, game, result, !noInstall && !declined, incompleteErr)
	}

	switch {
	case noInstall:
		if result.Skipped > 0 {
			fmt.Printf("\nNothing was installed or deployed. %s\n", installLaterHint(result.ProfileName))
		}
	case declined:
		// The decline message was already printed at the prompt above.
	case pendingCount == 0:
		// Nothing to install - the pre-extraction CLI's early-out never
		// printed anything further in this case either.
	case result.Refused:
		// #602: nothing was written, the profile included. The error
		// returned below names the refusal and prints its setup steps.
		fmt.Printf("\n--- Summary ---\n")
		fmt.Printf("Nothing was imported: profile %s was not saved and no mod was written.\n", result.ProfileName)
		items := make([]refusedItem, 0, len(result.Failures))
		for _, f := range result.Failures {
			items = append(items, refusedItem{Name: f.Name, SourceID: f.SourceID, ModID: f.ModID, Reason: f.Reason, Refusal: f.Refusal})
		}
		printRefusedItems(items)
		if err := fomodUnanswered(result.FomodChoicesRequired); err != nil && incompleteErr == nil {
			incompleteErr = err
		}
	default:
		fmt.Printf("\n--- Summary ---\n")
		switch {
		case result.RecordedOnly && result.Switch != nil:
			// #666: the switch, reported below, deployed them.
			fmt.Printf("Recorded: %d\n", result.Recorded)
		case result.RecordedOnly:
			fmt.Printf("Recorded: %d (not deployed: %s is not the active profile - `lmm profile switch %s` deploys them)\n",
				result.Recorded, result.ProfileName, result.ProfileName)
		default:
			fmt.Printf("Installed: %d\n", result.Installed)
		}
		if result.Failed > 0 {
			fmt.Printf("Failed: %d\n", result.Failed)
		}
	}

	return finishImportSwitch(ctx, service, game, result, !noInstall && !declined, incompleteErr)
}

// finishImportSwitch ends a non-JSON import run (#666): it reports what
// --switch did, or - for an interactive run given neither flag, whose
// import recorded (offerable: not --no-install, not declined) - offers the
// switch. err is the import's own outcome, which the switch never changes:
// a failed switch adds an exit status only to an import that succeeded.
func finishImportSwitch(ctx context.Context, service *core.Service, game *domain.Game, result *core.ProfileImportResult, offerable bool, err error) error {
	if result.Switch != nil {
		return reportImportSwitch(result.Switch, err)
	}
	if !offerable || !importSwitchOffered() {
		return err
	}
	serr := offerImportSwitch(ctx, service, game, result)
	switch {
	case serr == nil:
	case err == nil:
		return serr
	case !errors.Is(serr, ErrReported):
		fmt.Fprintf(os.Stderr, "Error: switching to %s: %v\n", result.ProfileName, serr)
	}
	return err
}

func runProfileSync(cmd *cobra.Command, args []string) error {
	// #613: --collection is the collection update; its flags mean nothing
	// to the ordinary sync, which is unchanged.
	if profileSyncCollection {
		return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
			return doCollectionUpdate(ctx, service, game, args)
		})
	}
	if used := collectionSyncFlagsUsed(); len(used) > 0 {
		slices.Sort(used)
		return fmt.Errorf("%s update a collection profile; use them with --collection", strings.Join(used, ", "))
	}
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileSync(ctx, service, game, args)
	})
}

func doProfileSync(ctx context.Context, service *core.Service, game *domain.Game, args []string) error {
	profileName := profileSyncTarget(ctx, service, game, args)

	plan, err := service.PlanProfileSync(ctx, game, profileName)
	if err != nil {
		return err
	}

	// Ruling 15: --dry-run --json is the Plan document, emitted before any
	// preview - the plan itself states NoChanges/Missing.
	if profileSyncDryRun && jsonOutput {
		return emitJSON(plan)
	}

	if plan.NoChanges {
		// The pre-lift engine called pm.Create unconditionally before ever
		// computing the diff, so a missing profile always got a profile.yaml
		// even with nothing to sync into it. ApplyProfileSync still must be
		// reached for that side effect - it creates on plan.Missing
		// regardless of the buckets. A dry run makes no such write.
		var result *core.ProfileSyncResult
		if plan.Missing && !profileSyncDryRun {
			var err error
			if result, err = service.ApplyProfileSync(ctx, game, plan, nil); err != nil {
				return err
			}
		}
		if jsonOutput {
			if result == nil {
				// #444: what the plan kept and why is the result's too.
				result = &core.ProfileSyncResult{Warnings: plan.Warnings}
			}
			return emitJSON(result)
		}
		printSyncWarnings(plan.Warnings)
		fmt.Printf("Profile %s is already in sync.\n", profileName)
		return nil
	}

	// The preview is the plan rendered for the human about to confirm it;
	// under --json the document is the whole output (Ruling 15).
	if !jsonOutput {
		if profileSyncDryRun {
			fmt.Printf("Sync plan for profile %q (dry run)\n\n", profileName)
		} else {
			fmt.Printf("Syncing profile: %s\n\n", profileName)
		}

		if len(plan.ToAdd) > 0 {
			fmt.Println("Will add to profile:")
			for _, ref := range plan.ToAdd {
				if name, ok := plan.Names[domain.ModKey(ref.SourceID, ref.ModID)]; ok {
					fmt.Printf("  + %s (%s:%s)\n", name, ref.SourceID, ref.ModID)
				} else {
					fmt.Printf("  + %s:%s\n", ref.SourceID, ref.ModID)
				}
			}
		}

		if len(plan.ToRemove) > 0 {
			fmt.Println("Will remove from profile:")
			for _, ref := range plan.ToRemove {
				fmt.Printf("  - %s:%s\n", ref.SourceID, ref.ModID)
			}
		}

		if len(plan.ToUpdate) > 0 {
			fmt.Println("Will update FileIDs for:")
			for _, ref := range plan.ToUpdate {
				if name, ok := plan.Names[domain.ModKey(ref.SourceID, ref.ModID)]; ok {
					fmt.Printf("  ~ %s (%s:%s)\n", name, ref.SourceID, ref.ModID)
				} else {
					fmt.Printf("  ~ %s:%s\n", ref.SourceID, ref.ModID)
				}
			}
		}
	}

	// A dry run stops here: it has shown the plan and must change nothing.
	if profileSyncDryRun {
		printSyncWarnings(plan.Warnings)
		return nil
	}

	// Confirm unless --yes
	if !profileSyncYes {
		if !jsonOutput {
			fmt.Print("\nProceed? [Y/n]: ")
		}
		input, err := readPromptLine()
		if err != nil {
			return err
		}
		if input != "" && input != "y" && input != "yes" {
			// #382: exit 2, like every other declined confirmation - this
			// used to print "Cancelled." and exit 0, so `lmm profile switch
			// p && echo switched` printed "switched" over a switch that
			// never happened. Execute prints the notice.
			return ErrCancelled
		}
	}

	// progress prints the add/remove loops' --verbose-only diagnostics at
	// their exact point of occurrence, driven by core.ApplyProfileSync's
	// events - the same 2-space "  Warning: ..." rendering for both buckets
	// (see core's profile_sync.go). The toUpdate loop's refusal is a
	// SyncUpdateWarning since #294 (Ruling 5) and arrives on
	// result.Warnings instead, alongside the end-of-apply merged-pak
	// warnings - unconditional, printed below.
	progress := func(e core.Event) {
		p, ok := lineOf(e)
		if !ok {
			return
		}
		switch p.Phase {
		case core.SyncAddNote, core.SyncRemoveNote:
			if verbose {
				fmt.Printf("  %s\n", p.Detail)
			}
		}
	}

	result, err := service.ApplyProfileSync(ctx, game, plan, quietSink(progress))
	if err != nil {
		// Task 13 review round 1, Important 1: the #294 warning below lives
		// on result.Warnings, not a live progress event, so it was never
		// printed live - it must be surfaced here or it is silently dropped
		// on the fatal path (ctx cancellation is the only reachable fatal
		// error once a toUpdate entry has already warned). Unit Q review
		// M3: under --json the envelope's "details" carries them, since
		// Ruling 15 forbids the stderr line.
		if result != nil && len(result.Warnings) > 0 {
			if jsonOutput {
				return &core.ProfileWarningsError{Err: err, Warnings: result.Warnings}
			}
			for _, w := range result.Warnings {
				fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
			}
		}
		return err
	}

	// Ruling 15: the ProfileSyncResult document, which carries Warnings
	// itself.
	if jsonOutput {
		return emitJSON(result)
	}

	// #197 postsmoke fix / #294 (Ruling 5): result.Warnings (unconditional
	// stderr, unlike the --verbose-gated warnings above) - the plan's kept
	// mods (#444), the toUpdate loop's refused UpsertMod (a LOCKED profile
	// ref, #143), then a merged-pak sync failure for the profile.
	printSyncWarnings(result.Warnings)

	fmt.Printf("✓ Synced profile: %s\n", profileName)
	return nil
}

// printSyncWarnings writes each of a sync's warnings to stderr.
func printSyncWarnings(warnings []string) {
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
}

// profileSyncTarget resolves which profile `lmm profile sync` acts on: the
// positional argument when given, else the game's default profile, else the
// literal "default" (an unreadable default is not an error here - the
// plan's own profile lookup handles a missing profile via Plan.Missing).
func profileSyncTarget(ctx context.Context, service *core.Service, game *domain.Game, args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	defaultProfile, err := getProfileManager(service).GetDefault(ctx, game.ID)
	if err != nil {
		return "default"
	}
	return defaultProfile.Name
}

func runProfileReorder(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileReorder(ctx, service, game, args, os.Stdin)
	})
}

// doProfileReorder renders `lmm profile reorder`'s three forms: the bare
// readout, the positional-args set, and -i's numbered picker (#254). in is
// the picker's input, threaded from runProfileReorder as os.Stdin and
// replaced by a plain io.Reader in tests.
func doProfileReorder(ctx context.Context, service *core.Service, game *domain.Game, args []string, in io.Reader) error {

	profileName, err := resolveProfile(ctx, service, game.ID, profileReorderProfile)
	if err != nil {
		return err
	}

	if profileReorderInteract {
		if len(args) > 0 {
			return errors.New("--interactive takes no mod IDs: pick the order from the numbered list, or pass the IDs without -i")
		}
		ids, err := reorderInteractively(ctx, service, game, profileName, in)
		if err != nil || ids == nil {
			return err
		}
		args = ids
	}

	if len(args) == 0 {
		profile, err := getProfileManager(service).Get(ctx, game.ID, profileName)
		if err != nil {
			return fmt.Errorf("loading profile: %w", err)
		}
		// Ruling 15: the load-order READOUT is the same profile document a
		// reorder emits - profile.Mods IS the load order, in order.
		if jsonOutput {
			return emitJSON(core.NewProfileResult(*profile))
		}
		// Show current load order
		if len(profile.Mods) == 0 {
			fmt.Printf("No mods in profile %s.\n", profileName)
			return nil
		}
		installed, _ := service.GetInstalledMods(ctx, game.ID, profileName)
		nameByKey := make(map[string]string)
		for i := range installed {
			key := installed[i].SourceID + ":" + installed[i].ID
			nameByKey[key] = installed[i].Name
		}
		fmt.Printf("Load order for %s (first = lowest priority):\n", profileName)
		w := newDisplayWidthTableWriter(os.Stdout)
		if _, err := fmt.Fprintln(w, "#\tMOD_ID\tNAME"); err != nil {
			return fmt.Errorf("writing header: %w", err)
		}
		for i, ref := range profile.Mods {
			key := ref.SourceID + ":" + ref.ModID
			name := nameByKey[key]
			if name == "" {
				name = "(unknown)"
			}
			if _, err := fmt.Fprintf(w, "%d\t%s\t%s\n", i+1, ref.ModID, name); err != nil {
				return fmt.Errorf("writing row: %w", err)
			}
		}
		if err := w.Flush(); err != nil {
			return fmt.Errorf("flushing output: %w", err)
		}
		return nil
	}

	// args are mod IDs (or "source:modid") in desired order (first = lowest priority).
	newRefs, err := service.ResolveReorder(ctx, game, profileName, args)
	if err != nil {
		return err
	}

	if err := service.ReorderProfileMods(ctx, game.ID, profileName, newRefs); err != nil {
		return fmt.Errorf("reordering: %w", err)
	}

	// Ruling 15: the ProfileResult document - the profile as it now stands,
	// re-read so the document reports what was persisted rather than what
	// was requested.
	if jsonOutput {
		profile, err := getProfileManager(service).Get(ctx, game.ID, profileName)
		if err != nil {
			return fmt.Errorf("loading profile: %w", err)
		}
		return emitJSON(core.NewProfileResult(*profile))
	}

	fmt.Printf("✓ Load order updated for profile %s.\n", profileName)
	return nil
}

// reorderInteractively runs the -i picker and returns the mod keys the user
// chose, in typed order, for the shared ResolveReorder path below to apply.
// A nil slice with a nil error means "nothing to do" - an empty profile, or
// the user pressing Enter to keep the order as it stands - and the caller
// returns without writing anything.
//
// Ruling 2: --json never reads stdin, so -i under --json is refused with
// core.ErrInteractiveOnly naming the form that does work non-interactively,
// rather than blocking on a prompt no one will answer.
func reorderInteractively(ctx context.Context, service *core.Service, game *domain.Game, profileName string, in io.Reader) ([]string, error) {
	if jsonOutput {
		return nil, fmt.Errorf("%w: pass the mod IDs as arguments in the order you want them", core.ErrInteractiveOnly)
	}

	profile, err := getProfileManager(service).Get(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("loading profile: %w", err)
	}
	if len(profile.Mods) == 0 {
		fmt.Printf("No mods in profile %s.\n", profileName)
		return nil, nil
	}

	installed, _ := service.GetInstalledMods(ctx, game.ID, profileName)
	names := make(map[string]string, len(installed))
	for i := range installed {
		names[domain.ModKey(installed[i].SourceID, installed[i].ID)] = installed[i].Name
	}

	ids, err := promptReorderFrom(in, profileName, profile.Mods, names)
	if err != nil {
		return nil, err
	}
	if ids == nil {
		fmt.Println("\nLoad order unchanged.")
		return nil, nil
	}
	return ids, nil
}

func runProfileApply(cmd *cobra.Command, args []string) error {
	return withGameService(cmd, func(ctx context.Context, service *core.Service, game *domain.Game) error {
		return doProfileApply(ctx, service, game, args)
	})
}

// doProfileApply owns profile-name resolution, plan-printing, the
// "Proceed?" confirmation prompt and event-driven console output; the diff,
// the source resolution and the disable/enable/install execution live in
// core.PlanProfileApply/core.ApplyProfileApply (#290). The prompt
// deliberately stays here rather than in core: core never blocks on user
// input.
func doProfileApply(ctx context.Context, service *core.Service, game *domain.Game, args []string) error {
	profileName := profileApplyTarget(ctx, service, game, args)

	plan, err := service.PlanProfileApply(ctx, game, profileName)
	if err != nil {
		return err
	}

	// Ruling 15: --dry-run --json is the Plan document, emitted before any
	// preview is rendered.
	if profileApplyDryRun && jsonOutput {
		return emitJSON(plan)
	}
	printIncomplete(plan.Unresolved) // #660

	if plan.NoChanges {
		if jsonOutput {
			// Nothing to do is still a run that owes a document: the
			// Result an apply with no work produces.
			return emitJSON(&core.ProfileApplyResult{})
		}
		fmt.Printf("System already matches profile %s.\n", profileName)
		// #631 review: and the files it leaves as the user changed them.
		printOverrideChanges(plan.Overrides)
		// #269/#345 N6: design §2's advisory, on the path core cannot emit
		// it. ApplyProfileApply's own `if plan.NoChanges { return }` sits
		// ABOVE its DeployExternalSkipped emit - a deliberate contract, so a
		// frontend calling Apply unconditionally never gets a sync the CLI
		// did not perform - and this branch never calls Apply at all. A
		// profile holding ONLY Workshop items is exactly this case, and it
		// is the run most likely to leave a user wondering what happened.
		// Gated on the human path only by position: --json returned its
		// document above, so stdout stays one document (Ruling 15). That
		// document is a zero-valued ProfileApplyResult, which - unlike the
		// with-work path, where core appends the note to Result.Notes
		// itself - carries no trace of the advisory. Closing THAT half is a
		// core change (an external_unchanged field on the Result, or the
		// note in Notes), so it is left to the follow-up issue rather than
		// synthesized here.
		if plan.ExternalUnchanged > 0 {
			fmt.Printf("  %s\n", fmt.Sprintf(core.NoteExternalProfileScope, plan.ExternalUnchanged))
		}
		if plan.ManagedElsewhereUnchanged > 0 {
			fmt.Printf("  %s\n", fmt.Sprintf(core.NoteManagedElsewhereProfileScope, plan.ManagedElsewhereUnchanged))
		}
		return nil
	}

	// The preview is the plan rendered for the human about to confirm it.
	// Under --json it is not printed at all (the document is the whole
	// output, Ruling 15); under --dry-run the header names it a dry run,
	// matching `deploy --dry-run`'s "<verb> plan for profile %q (dry run)".
	if !jsonOutput {
		if profileApplyDryRun {
			fmt.Printf("Apply plan for profile %q (dry run)\n\n", profileName)
		} else {
			fmt.Printf("Applying profile: %s\n\n", profileName)
		}

		if len(plan.ToDisable) > 0 {
			fmt.Printf("Will disable %d mod(s):\n", len(plan.ToDisable))
			for _, im := range plan.ToDisable {
				fmt.Printf("  - %s (%s)\n", im.Name, im.ID)
			}
		}

		if len(plan.ToEnable) > 0 {
			fmt.Printf("Will enable %d mod(s):\n", len(plan.ToEnable))
			for _, im := range plan.ToEnable {
				fmt.Printf("  + %s (%s)%s\n", im.Name, im.ID, borrowedFrom(im, profileName))
			}
		}

		if len(plan.ToInstall) > 0 {
			fmt.Printf("Will install %d mod(s):\n", len(plan.ToInstall))
			for _, entry := range plan.ToInstall {
				// P1a review F5: an EXTERNAL entry is a Steam Workshop item
				// lmm already tracks - the apply copies its row and
				// downloads nothing - so the download arrow would describe
				// work that never happens, and entry.Ref.Version is Steam's
				// content id, which no human-facing surface may print
				// (#365/#269). planRefLine reads the display facts core
				// stamped.
				if entry.External {
					fmt.Printf("  = %s (tracked - Steam already has it)\n", planRefLine(entry.Ref))
					continue
				}
				fmt.Printf("  ↓ %s%s\n", planRefLine(entry.Ref), reinstallNote(entry.Reason))
			}
		}
		printOverrideChanges(plan.Overrides)
		printHandOffs("", plan.Handoffs)                    // #638
		printStoredFiles("", plan.Heals, plan.CuratorMixed) // #662
		printReplacedFiles("", plan.ReplacedFiles)          // #683
		printCachePrunePreview("", plan.CachePrune)         // #678
	}

	// A dry run stops here: it has shown the plan and must change nothing.
	if profileApplyDryRun {
		return nil
	}

	// Confirm unless --yes
	if !profileApplyYes {
		if !jsonOutput {
			fmt.Print("\nProceed? [Y/n]: ")
		}
		input, err := readPromptLine()
		if err != nil {
			return err
		}
		if input != "" && input != "y" && input != "yes" {
			// #382: exit 2, like every other declined confirmation - this
			// used to print "Cancelled." and exit 0, so `lmm profile switch
			// p && echo switched` printed "switched" over a switch that
			// never happened. Execute prints the notice.
			return ErrCancelled
		}
	}

	// progress prints every diagnostic and per-mod status line at its exact
	// point of occurrence, driven entirely by core.ApplyProfileApply's
	// events - the same Switch* phase vocabulary doProfileSwitch renders,
	// because the two flows print the same lines (see core's profile_apply.go).
	// Everything here is stdout; result.Notes is never batch-printed below
	// since every entry already has an event here. The install loop's
	// UpsertMod refusal is a SwitchInstallWarning, not the --verbose-only
	// SwitchInstallNote it used to be (ApplyProfileSwitch's identical
	// refusal followed suit in Task 13b) - it reaches the user
	// unconditionally through result.Warnings below instead of a case here
	// (printing it here as well would duplicate it).
	progress := func(e core.Event) {
		p, ok := lineOf(e)
		if !ok {
			return
		}
		switch p.Phase {
		case core.SwitchDisableNote, core.SwitchEnableNote:
			if verbose {
				fmt.Printf("  %s\n", p.Detail)
			}
		case core.SwitchDisabled:
			fmt.Printf("  ✓ Disabled: %s\n", p.ModName)
		case core.SwitchEnabled:
			fmt.Printf("  ✓ Enabled: %s\n", p.ModName)
		case core.SwitchInstalling:
			fmt.Println("\nInstalling missing mods...")
		case core.SwitchInstallingMod:
			fmt.Printf("  Installing %s:%s...\n", p.SourceID, p.ModID)
		case core.SwitchInstallError:
			fmt.Printf("    Error: %s\n", p.Detail)
		case core.SwitchDownloading:
			printProgressLine("\r    Downloading: %.1f%%", p.Percent)
		case core.SwitchDownloadFailed:
			fmt.Println()
			fmt.Printf("    Error: %s\n", p.Detail)
		case core.SwitchDownloadDone:
			fmt.Println()
		case core.SwitchInstalled:
			fmt.Printf("    ✓ Installed: %s\n", p.ModName)
		case core.DeployExternalSkipped:
			// #269/#345 N3: design §2's advisory - "N Steam Workshop items
			// stay active regardless of profile". Unconditional, for the
			// reason doProfileSwitch's identical case states.
			fmt.Printf("  %s\n", p.Detail)
		}
	}

	result, err := service.ApplyProfileApply(ctx, game, plan, core.ProfileApplyOptions{}, quietSink(progress))
	// #470: an apply that ran to the end with a mod it could not install or
	// deploy is not "Applied". The error names each failed mod and exits
	// non-zero; under --json its envelope's details are the whole result,
	// warnings and per-mod outcomes included.
	var incomplete *core.ProfileApplyIncompleteError
	if errors.As(err, &incomplete) {
		if !jsonOutput {
			for _, w := range result.Warnings {
				fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
			}
			fmt.Printf("\n✗ Profile %s was not fully applied: %d mod(s) failed.\n", profileName, len(result.Failed))
		}
		return err
	}
	if err != nil {
		// Task 13 review round 1, Important 1: the #294 warning above lives
		// on result.Warnings, not a live progress event, so it was never
		// printed live - it must be surfaced here or it is silently dropped
		// on the fatal path (ctx cancellation is the only reachable fatal
		// error once a ToInstall entry has already warned). Unit Q review
		// M3: under --json the envelope's "details" carries them, since
		// Ruling 15 forbids the stderr line.
		if result != nil && len(result.Warnings) > 0 {
			if jsonOutput {
				return &core.ProfileWarningsError{Err: err, Warnings: result.Warnings}
			}
			for _, w := range result.Warnings {
				fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
			}
		}
		return err
	}

	// Ruling 15: the ProfileApplyResult document, which carries Warnings
	// itself - so the unconditional stderr line below is not printed.
	if jsonOutput {
		return emitJSON(result)
	}

	// #197 postsmoke fix / #294 (Ruling 5): result.Warnings (unconditional
	// stderr, unlike the --verbose-gated Notes above) - the install loop's
	// refused UpsertMod (a LOCKED profile ref, #143), then a merged-pak sync
	// failure for the profile.
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}

	printCachePruned("", result.CachePruned) // #678
	fmt.Printf("\n✓ Applied profile: %s\n", profileName)
	return nil
}

// borrowedFrom is the suffix of a "Will enable" line for a mod the apply
// deploys from another profile's cache (#445 final gate F-D): the version
// it picked, and whose cache that is. A mod of the profile's own has none.
func borrowedFrom(im domain.InstalledMod, profile string) string {
	if im.ProfileName == profile {
		return ""
	}
	version := ""
	if shown := displayModVersion(im.SourceExternal(), im.Version, im.UpdatedAt); shown != "" && shown != "-" {
		version = " v" + shown
	}
	return fmt.Sprintf("%s, from profile %s's cache", version, im.ProfileName)
}

// installLaterHint names the commands that install an imported profile's
// skipped mods later. An apply acts for the active profile only (#462), so
// a profile that is not active is switched to, which installs them too.
// printNoInstallRefs is doProfileImport's preview of the mods a
// --no-install import leaves pending (#472): one line per mod, saying what
// happens to it - the saved document lists it, and nothing is installed or
// deployed.
func printNoInstallRefs(pending []domain.ModReference, why string) {
	if len(pending) == 0 {
		return
	}
	fmt.Printf("  - %d recorded in the profile only (%s: not installed or deployed):\n", len(pending), why)
	for _, ref := range pending {
		fmt.Printf("    - %s\n", planRefLine(ref))
	}
}

func installLaterHint(profile string) string {
	return fmt.Sprintf("Use 'lmm profile switch %s' to install them later, or 'lmm profile apply %s' if it is already the active profile.", profile, profile)
}

// profileApplyTarget resolves which profile `lmm profile apply` acts on: the
// positional argument when given, else the game's default profile, else the
// literal "default" (an unreadable default is not an error here - the plan's
// own profile lookup reports a missing profile).
func profileApplyTarget(ctx context.Context, service *core.Service, game *domain.Game, args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	defaultProfile, err := getProfileManager(service).GetDefault(ctx, game.ID)
	if err != nil {
		return "default"
	}
	return defaultProfile.Name
}

// splitBundledRefs splits refs into the ones to download and a
// collection's bundled items (#610), which the collection carries.
func splitBundledRefs(refs []domain.ModReference) (toFetch, bundled []domain.ModReference) {
	for _, r := range refs {
		if r.SourceID == domain.SourceCollection {
			bundled = append(bundled, r)
		} else {
			toFetch = append(toFetch, r)
		}
	}
	return toFetch, bundled
}

// printOverrideChanges prints a switch or apply plan's override changes
// (#631): each file the profile's overrides change, game files under
// "<game root>/", a mod's own file (#630) by its deployed path and mod.
func printOverrideChanges(changes []core.OverrideChange) {
	if len(changes) == 0 {
		return
	}
	changing := 0
	for _, c := range changes {
		if c.Action != core.OverrideKeep {
			changing++
		}
	}
	if changing > 0 {
		fmt.Printf("Will change %d file(s) for the profile's overrides:\n", changing)
	} else {
		fmt.Println("The profile's overrides change no file:")
	}
	for _, c := range changes {
		mark, what := "+", "write the override"
		switch c.Action {
		case core.OverrideUpdate:
			mark, what = "~", "rewrite the override"
		case core.OverrideReplaceChanged:
			mark, what = "!", "it changed since lmm wrote an override there: keep your file, then write the override"
		case core.OverrideRestore:
			mark, what = "-", "take the override away"
		case core.OverrideKeep:
			mark, what = "=", "kept as it is: it changed since lmm wrote the override"
		}
		if c.ModID != "" {
			what += ", over " + c.SourceID + ":" + c.ModID + "'s own file"
		}
		fmt.Printf("  %s %s (%s)\n", mark, domain.DisplayDeployPath(c.Root, c.Path), what)
	}
}
