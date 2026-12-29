package core_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGameDir builds a game installation carrying the on-disk markers that
// answer "Mono or IL2CPP" and "native Linux build or Proton" - the fixture
// per runtime/bootstrap combination #359 asks for.
//
// The markers are the ones the spike named (§4) plus the two that identify a
// Windows build: a native Unity Linux game ships UnityPlayer.so and a
// <Game>.x86_64 launcher, a Windows one ships UnityPlayer.dll and
// <Game>.exe. Nothing here launches anything or reads a Steam config.
func fakeGameDir(t *testing.T, runtime domain.LoaderRuntime, bootstrap domain.LoaderBootstrap) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o644))
	}

	switch runtime {
	case domain.LoaderRuntimeIL2CPP:
		write("Game_Data/il2cpp_data/Metadata/global-metadata.dat")
	case domain.LoaderRuntimeMono:
		write("Game_Data/Managed/Assembly-CSharp.dll")
	}
	switch bootstrap {
	case domain.LoaderBootstrapNative:
		write("UnityPlayer.so")
		write("Game.x86_64")
	case domain.LoaderBootstrapProton:
		write("UnityPlayer.dll")
		write("Game.exe")
	}
	return root
}

// TestDetectLoaderTarget covers every runtime/bootstrap combination, plus the
// honest answer for a directory with no markers at all: unknown, not a guess.
func TestDetectLoaderTarget(t *testing.T) {
	for _, runtime := range []domain.LoaderRuntime{domain.LoaderRuntimeMono, domain.LoaderRuntimeIL2CPP} {
		for _, bootstrap := range []domain.LoaderBootstrap{domain.LoaderBootstrapNative, domain.LoaderBootstrapProton} {
			t.Run(runtime.String()+"/"+bootstrap.String(), func(t *testing.T) {
				gotRuntime, gotBootstrap := core.DetectLoaderTarget(fakeGameDir(t, runtime, bootstrap))
				assert.Equal(t, runtime, gotRuntime)
				assert.Equal(t, bootstrap, gotBootstrap)
			})
		}
	}

	// Review F13: with markers for both, the answer used to be whichever
	// name os.ReadDir returned first - lexical sort deciding which BepInEx
	// build and which launch option a user is told to use. It is decided by
	// EVIDENCE now: UnityPlayer.so/.dll are Unity's own runtime and beat the
	// generic extension heuristics, and native wins a genuine tie because a
	// depot shipping both is one whose Linux build is what actually runs.
	t.Run("the specific markers beat the generic extension heuristics", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			files []string
			want  domain.LoaderBootstrap
		}{
			{"UnityPlayer.so beside a .exe", []string{"UnityPlayer.so", "Game.exe"}, domain.LoaderBootstrapNative},
			{"UnityPlayer.dll beside a .x86_64", []string{"UnityPlayer.dll", "Game.x86_64"}, domain.LoaderBootstrapProton},
			{"both runtimes: native wins", []string{"UnityPlayer.so", "UnityPlayer.dll"}, domain.LoaderBootstrapNative},
			{"both launchers: native wins", []string{"Game.x86_64", "Game.exe"}, domain.LoaderBootstrapNative},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				for _, f := range tc.files {
					require.NoError(t, os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644))
				}
				_, gotBootstrap := core.DetectLoaderTarget(root)
				assert.Equal(t, tc.want, gotBootstrap)
			})
		}
	})

	// Re-review N1: the two launcher heuristics disagreed about case -
	// .exe folded, .x86_64/.x86 did not - so `Game.EXE` read as proton
	// while `Game.X86_64` read as nothing at all. Both are filenames from
	// a depot, which is not a place a fixed spelling can be assumed.
	t.Run("both launcher heuristics fold case", func(t *testing.T) {
		for _, tc := range []struct {
			file string
			want domain.LoaderBootstrap
		}{
			{"Game.EXE", domain.LoaderBootstrapProton},
			{"Game.X86_64", domain.LoaderBootstrapNative},
			{"Game.X86", domain.LoaderBootstrapNative},
		} {
			t.Run(tc.file, func(t *testing.T) {
				root := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(root, tc.file), []byte("x"), 0o644))
				_, gotBootstrap := core.DetectLoaderTarget(root)
				assert.Equal(t, tc.want, gotBootstrap)
			})
		}
	})

	t.Run("no markers is unknown, never a guess", func(t *testing.T) {
		gotRuntime, gotBootstrap := core.DetectLoaderTarget(t.TempDir())
		assert.Equal(t, domain.LoaderRuntimeUnknown, gotRuntime)
		assert.Equal(t, domain.LoaderBootstrapUnknown, gotBootstrap)
	})

	t.Run("a missing directory is unknown, not an error", func(t *testing.T) {
		gotRuntime, gotBootstrap := core.DetectLoaderTarget(filepath.Join(t.TempDir(), "nope"))
		assert.Equal(t, domain.LoaderRuntimeUnknown, gotRuntime)
		assert.Equal(t, domain.LoaderBootstrapUnknown, gotBootstrap)
	})
}

// TestBepInExLaunchOption is the string a user pastes into Steam. Getting it
// wrong is the difference between a modded game and a vanilla one that gives
// no sign anything is missing, so both are pinned exactly (spike §1.2).
func TestBepInExLaunchOption(t *testing.T) {
	assert.Equal(t, "./run_bepinex.sh %command%", core.BepInExLaunchOption(domain.LoaderBootstrapNative))
	assert.Equal(t, `WINEDLLOVERRIDES="winhttp=n,b" %command%`, core.BepInExLaunchOption(domain.LoaderBootstrapProton))
	assert.Empty(t, core.BepInExLaunchOption(domain.LoaderBootstrapUnknown),
		"an unanswered bootstrap has no launch option to print - lmm does not pick one")
}

// TestLoaderStatus_ReportsWhatIsThereAndWhatToPaste is the document `lmm game
// show` and the web game page render: the declaration, what the disk says,
// the launch option for that bootstrap, and whether the preloader is actually
// installed.
func TestLoaderStatus_ReportsWhatIsThereAndWhatToPaste(t *testing.T) {
	svc := newFlowsTestService(t)
	install := fakeGameDir(t, domain.LoaderRuntimeMono, domain.LoaderBootstrapProton)
	require.NoError(t, os.MkdirAll(filepath.Join(install, "BepInEx", "core"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(install, "BepInEx", "core", "BepInEx.Preloader.dll"), []byte("x"), 0o644))

	game := &domain.Game{
		ID: "valheim", Name: "Valheim", InstallPath: install, ModPath: install,
		Loader: &domain.GameLoader{Kind: domain.LoaderKindBepInEx, Version: "5.4.23.5"},
	}
	require.NoError(t, svc.SaveGame(context.Background(), game))

	status, err := svc.LoaderStatus(context.Background(), "valheim")
	require.NoError(t, err)
	require.NotNil(t, status.Declared)
	assert.Equal(t, domain.LoaderKindBepInEx, status.Declared.Kind)

	// The declaration answered neither question, so the report carries what
	// the disk says - and the launch option for THAT bootstrap.
	assert.Equal(t, domain.LoaderRuntimeMono, status.DetectedRuntime)
	assert.Equal(t, domain.LoaderBootstrapProton, status.DetectedBootstrap)
	assert.Equal(t, domain.LoaderBootstrapProton, status.EffectiveBootstrap)
	assert.Equal(t, `WINEDLLOVERRIDES="winhttp=n,b" %command%`, status.LaunchOption)
	assert.True(t, status.Installed, "the preloader is present")
}

// A DECLARED bootstrap wins over the detected one: the user has seen their
// own installation and lmm's markers are inference. The report still carries
// both, so a disagreement is visible rather than silently resolved.
func TestLoaderStatus_DeclarationWinsOverDetection(t *testing.T) {
	svc := newFlowsTestService(t)
	install := fakeGameDir(t, domain.LoaderRuntimeMono, domain.LoaderBootstrapProton)
	game := &domain.Game{
		ID: "g", Name: "G", InstallPath: install, ModPath: install,
		Loader: &domain.GameLoader{Kind: domain.LoaderKindBepInEx, Bootstrap: domain.LoaderBootstrapNative},
	}
	require.NoError(t, svc.SaveGame(context.Background(), game))

	status, err := svc.LoaderStatus(context.Background(), "g")
	require.NoError(t, err)
	assert.Equal(t, domain.LoaderBootstrapNative, status.EffectiveBootstrap)
	assert.Equal(t, "./run_bepinex.sh %command%", status.LaunchOption)
	assert.Equal(t, domain.LoaderBootstrapProton, status.DetectedBootstrap)
	require.NotEmpty(t, status.Warnings, "a declaration that contradicts the disk is worth saying out loud")
}

// A game with NO loader block still gets a report: it is what tells a user
// which build they would need and which launch option would apply, which is
// the whole point of printing guidance rather than automating the setup.
func TestLoaderStatus_UndeclaredGameStillReportsWhatItWouldNeed(t *testing.T) {
	svc := newFlowsTestService(t)
	install := fakeGameDir(t, domain.LoaderRuntimeIL2CPP, domain.LoaderBootstrapNative)
	game := &domain.Game{ID: "g", Name: "G", InstallPath: install, ModPath: install}
	require.NoError(t, svc.SaveGame(context.Background(), game))

	status, err := svc.LoaderStatus(context.Background(), "g")
	require.NoError(t, err)
	assert.Nil(t, status.Declared)
	assert.False(t, status.Installed)
	assert.Equal(t, domain.LoaderRuntimeIL2CPP, status.DetectedRuntime)
	assert.Equal(t, "./run_bepinex.sh %command%", status.LaunchOption)
}

// unrealGameDir is an Unreal game's install directory as Steam lays one out:
// a bootstrap <Game>.exe beside Engine/ and the project folder. extra are
// more files to write, install-path-relative.
func unrealGameDir(t *testing.T, extra ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, rel := range append([]string{
		"Game.exe",
		"Engine/Binaries/Win64/CrashReportClient.exe",
		"Project/Binaries/Win64/Project-Win64-Shipping.exe",
		"Project/Content/Paks/Project-Windows.pak",
	}, extra...) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o644))
	}
	return root
}

// loaderStatusOf saves a game installed at root, declaring loader, and
// returns its loader report.
func loaderStatusOf(t *testing.T, root string, loader *domain.GameLoader) *core.LoaderStatus {
	t.Helper()
	svc := newFlowsTestService(t)
	require.NoError(t, svc.SaveGame(context.Background(), &domain.Game{
		ID: "g", Name: "G", InstallPath: root, ModPath: root, Loader: loader,
	}))
	status, err := svc.LoaderStatus(context.Background(), "g")
	require.NoError(t, err)
	return status
}

// #697: a .exe says a game runs under Proton, not that it loads mods through
// BepInEx. Every Windows game without a Unity marker - Skyrim, Cyberpunk, an
// Unreal game - was told to paste BepInEx's winhttp option.
func TestLoaderStatus_AWindowsGameThatIsNotUnityGetsNoLaunchOption(t *testing.T) {
	status := loaderStatusOf(t, unrealGameDir(t), nil)
	assert.Equal(t, domain.LoaderBootstrapProton, status.DetectedBootstrap, "the .exe still says it runs under Proton")
	assert.Empty(t, status.LaunchOption, "but nothing says it uses BepInEx")
	assert.Empty(t, status.DetectedLoader)
	assert.Empty(t, status.Warnings)
	assert.False(t, status.Relevant(), "so there is no loader section to show")
}

// A game known to be Unity's only by UnityPlayer.dll (no <Game>_Data marker)
// keeps the BepInEx guidance: it is the game someone may be setting up.
func TestLoaderStatus_AUnityPlayerAloneKeepsTheBepInExGuidance(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "UnityPlayer.dll"), []byte("x"), 0o644))

	status := loaderStatusOf(t, root, nil)
	assert.Equal(t, domain.LoaderRuntimeUnknown, status.DetectedRuntime, "the fixture must be the runtime-unknown state")
	assert.Equal(t, core.BepInExLaunchOptionProton, status.LaunchOption)
	assert.True(t, status.Relevant())
}

// #697: UE4SS loads through a dwmapi.dll proxy beside the game's executable,
// so its override names dwmapi. Pasting BepInEx's winhttp option in its place
// stops every UE4SS mod from loading, with no error to read.
func TestLoaderStatus_UE4SSGetsItsOwnLaunchOption(t *testing.T) {
	const want = `WINEDLLOVERRIDES="dwmapi=n,b" %command%`
	for _, tc := range []struct {
		name  string
		files []string
	}{
		{"v4 layout, in ue4ss/", []string{"Project/Binaries/Win64/dwmapi.dll", "Project/Binaries/Win64/ue4ss/UE4SS.dll"}},
		{"v3 layout, beside the executable", []string{"Project/Binaries/Win64/dwmapi.dll", "Project/Binaries/Win64/UE4SS.dll"}},
		{"unpacked in another case", []string{"Project/Binaries/Win64/DWMAPI.dll", "Project/Binaries/Win64/UE4SS/ue4ss.dll"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := loaderStatusOf(t, unrealGameDir(t, tc.files...), nil)
			assert.Equal(t, core.LoaderUE4SS, status.DetectedLoader)
			assert.Equal(t, want, status.LaunchOption)
			assert.True(t, status.Relevant())
			assert.False(t, status.Installed, "Installed is about BepInEx's preloader")
			assert.Empty(t, status.Warnings)
		})
	}

	t.Run("an install path that is the project folder", func(t *testing.T) {
		root := unrealGameDir(t, "Project/Binaries/Win64/dwmapi.dll", "Project/Binaries/Win64/ue4ss/UE4SS.dll")
		status := loaderStatusOf(t, filepath.Join(root, "Project"), nil)
		assert.Equal(t, want, status.LaunchOption)
		assert.Empty(t, status.Warnings, "no .exe here answers the bootstrap, and UE4SS does not need it answered")
	})
}

// Half a UE4SS install is not one: the override makes Wine load a dwmapi.dll
// from the game folder, so without that file there is nothing to name, and a
// dwmapi.dll alone may be some other proxy (ReShade ships one).
func TestLoaderStatus_HalfOfUE4SSIsNotUE4SS(t *testing.T) {
	for _, file := range []string{"Project/Binaries/Win64/dwmapi.dll", "Project/Binaries/Win64/ue4ss/UE4SS.dll"} {
		t.Run(file, func(t *testing.T) {
			status := loaderStatusOf(t, unrealGameDir(t, file), nil)
			assert.Empty(t, status.DetectedLoader)
			assert.Empty(t, status.LaunchOption)
		})
	}
}

// #697 review: BepInEx is a Unity loader, so on an Unreal game with UE4SS in
// it a BepInEx declaration (likely made on lmm's own old advice), a stray
// preloader or an old log changes nothing: following BepInEx's guidance
// there stops every UE4SS mod.
func TestLoaderStatus_UE4SSOutranksBepInExOnAGameThatIsNotUnity(t *testing.T) {
	ue4ss := []string{"Project/Binaries/Win64/dwmapi.dll", "Project/Binaries/Win64/ue4ss/UE4SS.dll"}
	for _, tc := range []struct {
		name   string
		files  []string
		loader *domain.GameLoader
	}{
		{"declared", ue4ss, &domain.GameLoader{Kind: domain.LoaderKindBepInEx}},
		{"a stray preloader", append([]string{domain.BepInExPreloaderPath}, ue4ss...), nil},
		{"an old log", append([]string{domain.BepInExLogPath}, ue4ss...), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := loaderStatusOf(t, unrealGameDir(t, tc.files...), tc.loader)
			assert.Equal(t, core.LoaderUE4SS, status.DetectedLoader)
			assert.Equal(t, core.UE4SSLaunchOption, status.LaunchOption)
			if tc.loader == nil {
				assert.Empty(t, status.Warnings, "no BepInEx setup advice")
				return
			}
			require.Len(t, status.Warnings, 1, "%q", status.Warnings)
			assert.Contains(t, status.Warnings[0], `lmm game edit g --loader ""`, "how to take the declaration back")
		})
	}
}

// #697 review: the same answer everywhere else. verify told a UE4SS game to
// paste the winhttp option, and one with its mod_path at the game root was
// laid out by the bepinex adapter. The control is a declaration and a
// preloader with no UE4SS beside them, which verify still speaks up about.
func TestUE4SSGame_IsNotABepInExGameAnywhere(t *testing.T) {
	setup := func(t *testing.T, modPath string, files ...string) (*core.Service, *domain.Game, *core.VerifyResult) {
		t.Helper()
		svc := newFlowsTestService(t)
		root := unrealGameDir(t, append([]string{domain.BepInExPreloaderPath}, files...)...)
		game := &domain.Game{
			ID: "g", Name: "G", InstallPath: root, ModPath: filepath.Join(root, filepath.FromSlash(modPath)),
			Loader: &domain.GameLoader{Kind: domain.LoaderKindBepInEx},
		}
		require.NoError(t, os.MkdirAll(game.ModPath, 0o755))
		require.NoError(t, svc.SaveGame(context.Background(), game))
		_, err := svc.NewProfileManager().CreateOrResetDefaultAfterGameSave(context.Background(), game.ID)
		require.NoError(t, err)
		res, err := svc.VerifyReport(context.Background(), game, "default", core.VerifyOptions{Force: true}, nil)
		require.NoError(t, err)
		return svc, game, res.Result
	}

	svc, game, res := setup(t, "")
	require.Equal(t, "bepinex", svc.AdapterName(game))
	require.NotNil(t, findingWithStatus(res, "loader_never_ran"), "statuses were %v", findingStatuses(res))

	for _, modPath := range []string{"", "Project/Binaries/Win64/ue4ss/Mods"} {
		t.Run("mod_path /"+modPath, func(t *testing.T) {
			svc, game, res := setup(t, modPath, "Project/Binaries/Win64/dwmapi.dll", "Project/Binaries/Win64/ue4ss/UE4SS.dll")
			assert.Equal(t, "generic-files", svc.AdapterName(game))
			assert.Empty(t, svc.AdapterConfigWarning(game.ID))
			assert.Empty(t, svc.AdapterConfigWarnings())
			for _, f := range res.Findings {
				assert.NotContains(t, f.Status, "loader_", f.Note)
			}
		})
	}
}

// #697 review: a BepInEx mod cannot load in a UE4SS game, so it is refused as
// it is for a game without the loader - but the setup steps would be a loop:
// installing and declaring BepInEx there changes nothing, and `lmm game show`
// says to take the declaration back.
func TestUE4SSGame_RefusesABepInExModWithNoSetupSteps(t *testing.T) {
	svc := newFlowsTestService(t)
	root := unrealGameDir(t, domain.BepInExPreloaderPath, "Project/Binaries/Win64/dwmapi.dll", "Project/Binaries/Win64/ue4ss/UE4SS.dll")
	game := &domain.Game{
		ID: "g", Name: "G", InstallPath: root, ModPath: root,
		Loader: &domain.GameLoader{Kind: domain.LoaderKindBepInEx},
	}
	require.NoError(t, svc.SaveGame(context.Background(), game))
	archive := filepath.Join(t.TempDir(), "Cool-1.0.0.zip")
	createImportTestZip(t, archive, map[string]string{"BepInEx/plugins/Cool.dll": "assembly"})

	_, err := svc.PlanImportArchive(context.Background(), game, "default", archive, core.ImportArchiveOptions{})
	var loaderErr *core.LoaderRequiredError
	require.ErrorAs(t, err, &loaderErr)
	assert.Equal(t, core.LoaderUE4SS, loaderErr.GameLoader)
	assert.Empty(t, loaderErr.Setup)
	assert.Contains(t, loaderErr.Error(), "runs on UE4SS")
	assert.NotContains(t, loaderErr.Error(), "lmm game edit")
}

// A preloader nobody declared derives bepinex for any other game, and moves
// the default mod_path to the game root with it (#413); not for this one.
func TestUE4SSGame_AStrayPreloaderDerivesNothing(t *testing.T) {
	svc := newFlowsTestService(t)
	ue4ss := []string{"Project/Binaries/Win64/dwmapi.dll", "Project/Binaries/Win64/ue4ss/UE4SS.dll"}
	for _, tc := range []struct {
		name    string
		files   []string
		adapter string
		modPath string
	}{
		{"with UE4SS", ue4ss, "generic-files", "mods"},
		{"without", nil, "bepinex", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := unrealGameDir(t, append([]string{domain.BepInExPreloaderPath}, tc.files...)...)
			assert.Equal(t, tc.adapter, svc.AdapterName(&domain.Game{ID: "g", InstallPath: root, ModPath: root}))
			assert.Equal(t, filepath.Join(root, tc.modPath), core.GameSpec{InstallPath: root}.DefaultModPath())
		})
	}
}

// On a Unity game BepInEx keeps the report, whatever else is lying there:
// UE4SS is an Unreal loader and cannot be what loads its mods.
func TestLoaderStatus_AUnityGameIsNeverUE4SS(t *testing.T) {
	root := unrealGameDir(t, "UnityPlayer.dll", "Project/Binaries/Win64/dwmapi.dll", "Project/Binaries/Win64/ue4ss/UE4SS.dll")
	status := loaderStatusOf(t, root, nil)
	assert.Empty(t, status.DetectedLoader)
	assert.Equal(t, core.BepInExLaunchOptionProton, status.LaunchOption)
}

// The two weaker signs of a BepInEx game, each on its own: a Unity build
// whose only marker is its scripting backend (older builds ship no
// UnityPlayer.dll), and a log BepInEx left behind.
func TestLoaderStatus_WhatElseKeepsTheBepInExGuidance(t *testing.T) {
	for _, file := range []string{"Game_Data/Managed/Assembly-CSharp.dll", domain.BepInExLogPath} {
		t.Run(file, func(t *testing.T) {
			status := loaderStatusOf(t, unrealGameDir(t, file), nil)
			assert.Equal(t, core.BepInExLaunchOptionProton, status.LaunchOption)
			assert.True(t, status.Relevant())
		})
	}
}

// An unknown game is domain.ErrGameNotFound, the 404 every other
// game-scoped surface answers with.
func TestLoaderStatus_UnknownGame(t *testing.T) {
	svc := newFlowsTestService(t)
	_, err := svc.LoaderStatus(context.Background(), "nope")
	assert.ErrorIs(t, err, domain.ErrGameNotFound)
}

func TestPublicGameQueriesOwnNestedFields(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), InstallPath: t.TempDir(),
		SourceIDs: map[string]string{"src": "original"}, Loader: &domain.GameLoader{Kind: "bepinex", Version: "original"}}
	require.NoError(t, svc.SaveGame(ctx, game))

	assertUnchanged := func() {
		t.Helper()
		got, err := svc.GetGame("g1")
		require.NoError(t, err)
		assert.Equal(t, "original", got.SourceIDs["src"])
		assert.Equal(t, "original", got.Loader.Version)
	}
	entries, err := svc.ListGameEntries(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	entries[0].SourceIDs["src"] = "list mutation"
	entries[0].Loader.Version = "list mutation"
	assertUnchanged()

	detail, err := svc.GameDetail(ctx, "g1")
	require.NoError(t, err)
	detail.SourceIDs["src"] = "detail mutation"
	detail.Game.Loader.Version = "detail mutation"
	detail.Loader.Declared.Version = "declared mutation"
	assertUnchanged()

	status, err := svc.LoaderStatus(ctx, "g1")
	require.NoError(t, err)
	status.Declared.Version = "status mutation"
	assertUnchanged()
	assert.Equal(t, "original", game.Loader.Version, "queries must not mutate the caller's game")
}

// TestLoaderStatus_AGameWithNothingLoaderShapedIsNotRelevant is review F7's
// core half: the "set it with --loader-bootstrap" warning was appended
// unconditionally, so `lmm game show icarus` - an Unreal game that neither
// has nor needs a mod loader - was told to configure one. The warning is
// only honest for a game something says is loader-relevant.
func TestLoaderStatus_AGameWithNothingLoaderShapedIsNotRelevant(t *testing.T) {
	svc := newFlowsTestService(t)
	install := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(install, "Content", "Paks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(install, "Content", "Paks", "game.pak"), []byte("pak"), 0o644))
	require.NoError(t, svc.SaveGame(context.Background(), &domain.Game{
		ID: "icarus", Name: "Icarus", InstallPath: install, ModPath: install,
	}))

	status, err := svc.LoaderStatus(context.Background(), "icarus")
	require.NoError(t, err)
	assert.False(t, status.Relevant(), "nothing declares or looks like a loader game")
	assert.Empty(t, status.Warnings, "so there is no loader advice to give: %v", status.Warnings)
}

// The declaration alone makes a game relevant, whatever the disk says - and
// there the unanswered bootstrap IS worth saying out loud, because it is the
// difference between a launch option lmm can hand over and one it cannot.
func TestLoaderStatus_ADeclaredGameStillWarnsAboutAnUnansweredBootstrap(t *testing.T) {
	svc := newFlowsTestService(t)
	install := t.TempDir()
	require.NoError(t, svc.SaveGame(context.Background(), &domain.Game{
		ID: "declared", Name: "Declared", InstallPath: install, ModPath: install,
		Loader: &domain.GameLoader{Kind: domain.LoaderKindBepInEx},
	}))

	status, err := svc.LoaderStatus(context.Background(), "declared")
	require.NoError(t, err)
	assert.True(t, status.Relevant())
	require.NotEmpty(t, status.Warnings)
	assert.Contains(t, status.Warnings[0], "--loader-bootstrap")
}

// TestLoaderStatus_AnInstalledButUndeclaredLoaderIsRelevant is re-review R3:
// Relevant() consulted only the declaration and the two DETECTED enums, so a
// game with BepInEx actually installed - and a LogOutput.log proving it has
// run - but no declaration and no Unity/launcher marker was told nothing at
// all. That is the user the report exists for: undeclared, mid-setup, one
// `lmm game edit --loader bepinex` from working.
func TestLoaderStatus_AnInstalledButUndeclaredLoaderIsRelevant(t *testing.T) {
	svc := newFlowsTestService(t)
	install := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(install, "BepInEx", "core"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(install, "BepInEx", "core", "BepInEx.Preloader.dll"), []byte("pe"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(install, "BepInEx", "LogOutput.log"), []byte("log"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(install, "start.sh"), []byte("#!/bin/sh\n"), 0o755))
	require.NoError(t, svc.SaveGame(context.Background(), &domain.Game{
		ID: "mid-setup", Name: "Mid Setup", InstallPath: install, ModPath: install,
	}))

	status, err := svc.LoaderStatus(context.Background(), "mid-setup")
	require.NoError(t, err)
	require.True(t, status.Installed, "the fixture must be the installed-but-undeclared state")
	assert.Equal(t, domain.LoaderBootstrapUnknown, status.DetectedBootstrap, "and nothing on disk answers the bootstrap")
	assert.True(t, status.Relevant(), "BepInEx being ON DISK is as loader-relevant as a declaration")
	require.NotEmpty(t, status.Warnings, "so the bootstrap question is worth asking")
	assert.Contains(t, status.Warnings[0], "--loader-bootstrap")
}

// TestLoaderStatus_NamesWhatABepInExGameStillLacks walks the three states a
// user meets on the way to a working BepInEx install, in order - the advice
// the bepinex adapter's guidance notes held until that capability was
// dropped (#443) - and says nothing about a working one.
func TestLoaderStatus_NamesWhatABepInExGameStillLacks(t *testing.T) {
	declared := &domain.GameLoader{Kind: domain.LoaderKindBepInEx, Bootstrap: domain.LoaderBootstrapNative}
	statusOf := func(t *testing.T, root string, loader *domain.GameLoader) *core.LoaderStatus {
		t.Helper()
		svc := newFlowsTestService(t)
		game := &domain.Game{ID: "valheim", Name: "Valheim", InstallPath: root, ModPath: root, Loader: loader}
		require.NoError(t, svc.SaveGame(context.Background(), game))
		status, err := svc.LoaderStatus(context.Background(), "valheim")
		require.NoError(t, err)
		return status
	}

	t.Run("nothing installed", func(t *testing.T) {
		status := statusOf(t, t.TempDir(), declared)
		require.Len(t, status.Warnings, 1, "%q", status.Warnings)
		assert.Contains(t, status.Warnings[0], "BepInEx is not installed in this game's directory")
		assert.Contains(t, status.Warnings[0], "BepInEx_linux_x64", "the build for the game's bootstrap")
		assert.NotContains(t, status.Warnings[0], "winhttp.dll", "and only that one")
		assert.Contains(t, status.Warnings[0], "does not choose or download it")
	})

	t.Run("nothing installed, bootstrap unknown", func(t *testing.T) {
		status := statusOf(t, t.TempDir(), &domain.GameLoader{Kind: domain.LoaderKindBepInEx})
		assert.True(t, containsLine(status.Warnings, "BepInEx_linux_x64", "winhttp.dll"), "both builds: %q", status.Warnings)
	})

	t.Run("installed but never run", func(t *testing.T) {
		root := t.TempDir()
		bepinexInstall(t, root, "5.4.23.5", domain.LoaderBootstrapNative, time.Time{})
		status := statusOf(t, root, declared)
		require.Len(t, status.Warnings, 1, "%q", status.Warnings)
		assert.Contains(t, status.Warnings[0], "BepInEx has never written BepInEx/LogOutput.log")
		assert.Contains(t, status.Warnings[0], "the Steam launch option above")
		assert.Equal(t, core.BepInExLaunchOptionNative, status.LaunchOption, "which the report carries")
	})

	t.Run("installed but undeclared", func(t *testing.T) {
		root := fakeGameDir(t, domain.LoaderRuntimeMono, domain.LoaderBootstrapNative)
		bepinexInstall(t, root, "5.4.23.5", domain.LoaderBootstrapNative, time.Now())
		status := statusOf(t, root, nil)
		assert.Equal(t, []string{"BepInEx is installed here but this game does not declare it, so lmm is acting on what it found; declare it with `lmm game edit valheim --loader bepinex`"},
			status.Warnings)
	})

	t.Run("a working install has nothing to say", func(t *testing.T) {
		root := t.TempDir()
		bepinexInstall(t, root, "5.4.23.5", domain.LoaderBootstrapNative, time.Now())
		assert.Empty(t, statusOf(t, root, declared).Warnings)
	})

	t.Run("a game with no loader at all has nothing to say", func(t *testing.T) {
		assert.Empty(t, statusOf(t, t.TempDir(), nil).Warnings)
	})
}
