package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/app"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/spf13/cobra"
)

var gameShowCmd = &cobra.Command{
	Use:   "show <game-id>",
	Short: "Show one game's configuration and its mod-loader status",
	Long: `Print everything lmm knows about one configured game: its paths, its
source mappings, and - for a game that uses a mod loader - what that
loader's state actually is.

The loader section is the reason this command exists. BepInEx on Linux
needs a Steam LAUNCH OPTION, which lmm deliberately does not write for
you: Steam's launch options live in a file that must be edited with the
client closed, in an undocumented format, where a bad write loses every
option for every game in your account. So lmm works out which bootstrap
your game needs - a native Linux build uses BepInEx's run_bepinex.sh, a
Proton game uses the Windows winhttp proxy - and prints the exact string
to paste. 'lmm verify' then tells you whether it worked. For an Unreal
game with UE4SS installed it prints UE4SS's option instead. A game that is
not Unity's and uses neither loader gets no loader section.

It also prints the game's Wine/Proton prefix: the one games.yaml names
(prefix:), or Steam's compatdata prefix for the game, from whichever Steam
library holds it, and the Windows user directory inside it.

Nothing here launches the game or writes anything: the runtime and
bootstrap are read from files in the game's own install directory, and
the prefix from Steam's library list and the prefix directories.

Examples:
  lmm game show valheim
  lmm game show valheim --json`,
	Args: cobra.ExactArgs(1),
	RunE: runGameShow,
}

func init() {
	gameCmd.AddCommand(gameShowCmd)
}

func runGameShow(cmd *cobra.Command, args []string) error {
	// The loader section (or, under --json, loader_status.warnings) carries
	// this game's adapter warning, so the load-time copy is left out
	// (#413 re-review M2).
	return withServiceOpts(cmd, app.Options{OmitAdapterWarnings: []string{args[0]}}, func(ctx context.Context, service *core.Service) error {
		return doGameShow(ctx, service, args[0])
	})
}

// doGameShow renders core.GameDetail - Ruling 15: the document itself under
// --json, the console lines otherwise. Core owns every answer here; this
// function only formats.
func doGameShow(ctx context.Context, service *core.Service, gameID string) error {
	detail, err := service.GameDetail(ctx, gameID)
	if err != nil {
		return err
	}

	if jsonOutput {
		return emitJSON(detail)
	}

	fmt.Printf("%s %s\n", colorBold(detail.Name), colorDim("("+detail.ID+")"))
	if detail.Default {
		fmt.Printf("  %s\n", colorDim("default game"))
	}
	fmt.Printf("  Install path: %s\n", detail.InstallPath)
	fmt.Printf("  Mod path:     %s\n", detail.ModPath)
	if detail.ModPathError != "" {
		// #427: the repair, where the user is looking at the path.
		fmt.Printf("                %s\n", colorRed(detail.ModPathError))
	} else if detail.ModPath == detail.InstallPath {
		fmt.Printf("                %s\n", colorDim("mods deploy into the game root"))
	} else if _, err := os.Stat(detail.ModPath); errors.Is(err, fs.ErrNotExist) {
		// #427 review F3: where every new game starts - quiet, because
		// nothing is wrong.
		fmt.Printf("                %s\n", colorDim("not created yet - the first deploy creates it"))
	}
	fmt.Printf("  Link method:  %s\n", detail.LinkMethod)
	fmt.Printf("  Deploy mode:  %s\n", detail.DeployMode)
	// #353/#426: the same cell `lmm game list` prints - the adapter the
	// game USES - and, when games.yaml does not name it, a note saying lmm
	// derived it, so a reader comparing this with their file is not left
	// wondering where it came from.
	adapterLine := formatGameAdapter(detail.GameListEntry)
	if detail.Adapter == "" && detail.EffectiveAdapter != "" {
		adapterLine += " " + colorDim("(derived - games.yaml sets no adapter)")
	}
	fmt.Printf("  Adapter:      %s\n", adapterLine)
	if detail.AdapterError != "" {
		fmt.Printf("                %s\n", colorRed(detail.AdapterError))
	}
	fmt.Printf("  Sources:      %s\n", formatGameSources(detail.SourceIDs))
	// #606: which game in lmm's catalog games.yaml says this is.
	if detail.Catalog != "" {
		fmt.Printf("  Catalog:      %s\n", catalogLabel(service, detail.Catalog))
	}
	printPrefixStatus(detail.Prefix)

	printLoaderStatus(detail.Loader, detail.EffectiveAdapter == domain.LoaderKindBepInEx)
	return nil
}

// printPrefixStatus renders the game's Wine/Proton prefix (#605): the
// directory, where it came from (games.yaml, or which Steam library's
// compatdata), the Windows user inside it, and - when lmm cannot use it -
// why. Nothing at all for a game with no prefix set or found that needs
// none (core leaves Prefix nil), which is every native game.
func printPrefixStatus(st *core.PrefixStatus) {
	if st == nil {
		return
	}
	switch {
	case st.Path == "":
		fmt.Printf("  Prefix:       %s\n", colorDim("none found"))
	case st.Origin == core.PrefixOriginExplicit:
		fmt.Printf("  Prefix:       %s %s\n", st.Path, colorDim("(set in games.yaml)"))
	default:
		fmt.Printf("  Prefix:       %s %s\n", st.Path, colorDim("(Steam compatdata for app "+st.SteamAppID+", in library "+st.Library+")"))
	}
	if st.Note != "" {
		fmt.Printf("                %s\n", colorDim(st.Note))
	}
	if st.User != "" {
		how := map[string]string{
			core.PrefixUserExplicit: "set in games.yaml",
			core.PrefixUserProton:   "Proton's user",
			core.PrefixUserOnly:     "the only user in the prefix",
		}[st.UserOrigin]
		fmt.Printf("  Prefix user:  %s %s\n", st.User, colorDim("("+how+")"))
	}
	if st.Problem != "" {
		problem := st.Problem
		if st.Needed {
			problem = colorRed(problem)
		} else {
			problem = colorDim(problem)
		}
		fmt.Printf("                %s\n", problem)
	}
}

// printLoaderStatus renders the loader half of `lmm game show`.
//
// A game with no declaration still gets a section when its install directory
// looks like a loader game's (Unity's, or one with UE4SS in it, #697), because the useful thing to tell someone who
// is about to set BepInEx up is which build and which launch option their
// game needs - which lmm can answer before anything is declared at all.
//
// A game that declares no loader, carries no marker and has no BepInEx on
// disk gets NO section: core.LoaderStatus.Relevant owns that rule so the
// server-side warning answers it the same way. Printing "Declared: none /
// Runtime: unknown / Bootstrap: unknown" and then advising
// `--loader-bootstrap` for an Unreal game is advice to configure something
// it neither has nor needs.
//
// laysOut reports that the game resolves to the bepinex adapter, which is
// the only case the "declare it" hint below is advice for.
func printLoaderStatus(status *core.LoaderStatus, laysOut bool) {
	if !status.Relevant() {
		return
	}
	fmt.Println()
	fmt.Println(colorBold("Mod loader"))

	// #697: a game on UE4SS has nothing to declare, and the runtime and
	// bootstrap are Unity's questions, so the section is the loader's name
	// and its launch option.
	if status.DetectedLoader == core.LoaderUE4SS {
		fmt.Printf("  Loader:       %s\n", colorGreen("UE4SS (found in the game directory)"))
		printLaunchOption(status)
		return
	}

	if status.Declared == nil {
		// An UNDECLARED game with the preloader actually on disk is the
		// one state where the missing declaration is the whole story
		// (re-review R3): lmm acts on the BepInEx it found (#424), but
		// every verify check that compares the installation against a
		// declaration stays silent until one exists, and the fix is one
		// command. Saying "none" and moving on left that user with nothing
		// to act on.
		//
		// Only while lmm DOES act on it (laysOut). On a game whose adapter
		// is another one - an explicit key, a compile game, a mod_path off
		// the game root - declaring the loader creates the contradiction
		// decision 11 warns about, so the hint would be advice that causes
		// a warning (#413 re-review M1); the loader report's own warning,
		// if any, says what to do there instead.
		// The command that declares it is the report's own warning (#443),
		// printed below with the others.
		if status.Installed && laysOut {
			fmt.Printf("  Declared:     %s\n", colorRed("none - BepInEx is in the game directory but this game does not declare it"))
		} else {
			fmt.Printf("  Declared:     %s\n", colorDim("none"))
		}
	} else {
		version := status.Declared.Version
		if version == "" {
			version = colorDim("(no version declared)")
		}
		fmt.Printf("  Declared:     %s %s\n", status.Declared.Kind, version)
	}
	if status.Installed {
		fmt.Printf("  Installed:    %s\n", colorGreen("yes"))
	} else if status.Declared != nil {
		fmt.Printf("  Installed:    %s\n", colorRed("no - the preloader is not in the game directory"))
	}

	fmt.Printf("  Runtime:      %s\n", loaderValueOrUnknown(status.EffectiveRuntime.String()))
	fmt.Printf("  Bootstrap:    %s\n", loaderValueOrUnknown(status.EffectiveBootstrap.String()))
	if status.LoadedAt != "" {
		fmt.Printf("  Last loaded:  %s\n", status.LoadedAt)
	}

	printLaunchOption(status)
}

// printLaunchOption ends the loader section: the launch option to paste,
// when there is one, and the report's own warnings.
func printLaunchOption(status *core.LoaderStatus) {
	if status.LaunchOption != "" {
		fmt.Println()
		fmt.Println("  Steam launch options for this game:")
		fmt.Printf("    %s\n", colorBold(status.LaunchOption))
		fmt.Println(colorDim("    (paste this into Steam > Properties > Launch Options; lmm never writes it for you)"))
	}

	for _, w := range status.Warnings {
		fmt.Printf("  %s %s\n", colorYellow("!"), w)
	}
}

// loaderValueOrUnknown renders an unanswered enum as a word rather than an
// empty column - "unknown" is a real answer here, and a blank line reads as
// a rendering bug.
func loaderValueOrUnknown(value string) string {
	if value == "" {
		return colorDim("unknown")
	}
	return value
}

// loaderSpecFromFlags builds the core.LoaderSpec a game-add or game-edit run
// declares, or nil when no --loader flag was given.
//
// The three detail flags are meaningless without --loader naming a kind, so
// they are rejected on their own rather than silently ignored: a user who
// typed `--loader-bootstrap proton` and nothing else has said something
// specific, and doing nothing about it is the wrong answer.
func loaderSpecFromFlags(kind, version, runtime, bootstrap string) (*core.LoaderSpec, error) {
	if kind == "" {
		if version != "" || runtime != "" || bootstrap != "" {
			return nil, fmt.Errorf("--loader-version/--loader-runtime/--loader-bootstrap need --loader <kind> (today: %s)", domain.LoaderKindBepInEx)
		}
		return nil, nil
	}
	return &core.LoaderSpec{Kind: kind, Version: version, Runtime: runtime, Bootstrap: bootstrap}, nil
}
