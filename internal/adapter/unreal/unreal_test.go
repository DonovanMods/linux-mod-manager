package unreal

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gameAt builds an Unreal game's install directory: Engine/ and the project
// folder, plus extra folders and files (a path ending in "/" is a folder),
// with its mod_path at modPath, both install-path-relative.
func gameAt(t *testing.T, project, modPath string, extra ...string) *domain.Game {
	t.Helper()
	root := t.TempDir()
	for _, p := range append([]string{
		"Engine/Binaries/Win64/", "Engine/Content/Paks/",
		project + "/Binaries/Win64/", project + "/Content/Paks/",
	}, extra...) {
		full := filepath.Join(root, filepath.FromSlash(p))
		if p[len(p)-1] == '/' {
			require.NoError(t, os.MkdirAll(full, 0o755))
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte("x"), 0o644))
	}
	return &domain.Game{ID: "g", InstallPath: root, ModPath: filepath.Join(root, filepath.FromSlash(modPath))}
}

// surroundead is SurrounDead as it is really set up: UE4SS v4, mod_path at
// its Mods folder, and a Content/Paks/Mods folder.
func surroundead(t *testing.T) *domain.Game {
	return gameAt(t, "SurrounDead", "SurrounDead/Binaries/Win64/ue4ss/Mods",
		"SurrounDead/Binaries/Win64/ue4ss/UE4SS.dll", "SurrounDead/Binaries/Win64/ue4ss/Mods/",
		"SurrounDead/Content/Paks/LogicMods/", "SurrounDead/Content/Paks/Mods/")
}

// windrose is Windrose as the catalog sets it up: mod_path at ~mods, no
// UE4SS.
func windrose(t *testing.T) *domain.Game {
	return gameAt(t, "R5", "R5/Content/Paks/~mods", "R5/Content/Paks/~mods/")
}

// layOut is where NormalizeArchive puts each of members, and its warnings.
func layOut(t *testing.T, g *domain.Game, modName string, members ...string) (map[string]string, []string) {
	t.Helper()
	slices.Sort(members)
	l, err := New().NormalizeArchive(adapter.NormalizeRequest{Game: g, ModName: modName, Members: members})
	require.NoError(t, err)
	got := make(map[string]string, len(members))
	for _, m := range members {
		dest, kept := l.Rewrite(m)
		require.True(t, kept, "the adapter drops nothing: %s", m)
		got[m] = dest
	}
	return got, l.Warnings
}

const (
	sdScripts = "SurrounDead/Binaries/Win64/ue4ss/Mods/"
	sdPaks    = "SurrounDead/Content/Paks/Mods/"
)

// The archives are the real ones: the member lists of the mods #697 names,
// by NexusMods id.
func TestNormalizeArchive_RealArchives(t *testing.T) {
	for _, tc := range []struct {
		name string
		game func(*testing.T) *domain.Game
		mod  string
		want map[string]string
	}{
		{"165 SD Crafting: scripts and a pak", surroundead, "SD Crafting", map[string]string{
			"SD_Crafting/enabled.txt":        sdScripts + "SD_Crafting/enabled.txt",
			"SD_Crafting/config.lua":         sdScripts + "SD_Crafting/config.lua",
			"SD_Crafting/Scripts/main.lua":   sdScripts + "SD_Crafting/Scripts/main.lua",
			"SD_Crafting/Scripts/nearby.lua": sdScripts + "SD_Crafting/Scripts/nearby.lua",
			"SD_Crafting_P.pak":              sdPaks + "SD_Crafting_P.pak",
			"README.txt":                     "not-deployed/README.txt",
			"SD Crafting Tier Gates.csv":     "not-deployed/SD Crafting Tier Gates.csv",
		}},
		{"166 SD Logistics: a readme inside the script mod stays with it", surroundead, "SD Logistics", map[string]string{
			"SD_Logistics/enabled.txt":      sdScripts + "SD_Logistics/enabled.txt",
			"SD_Logistics/README.txt":       sdScripts + "SD_Logistics/README.txt",
			"SD_Logistics/saves/README.txt": sdScripts + "SD_Logistics/saves/README.txt",
			"SD_Logistics/Scripts/main.lua": sdScripts + "SD_Logistics/Scripts/main.lua",
			"SD_Logistics_P.pak":            sdPaks + "SD_Logistics_P.pak",
			"README.txt":                    "not-deployed/README.txt",
		}},
		{"166 SD Radio Fix: a pak and its readme", surroundead, "SD Logistics", map[string]string{
			"SD_Radio_Fix_P.pak":   sdPaks + "SD_Radio_Fix_P.pak",
			"README_Radio_Fix.txt": "not-deployed/README_Radio_Fix.txt",
		}},
		{"186 SD Armory: a folder of one pak", surroundead, "SD Armory", map[string]string{
			"SD_Armory_VanillaPlus/SD_Armory_VanillaPlus_P.pak": sdPaks + "SD_Armory_VanillaPlus/SD_Armory_VanillaPlus_P.pak",
			"SD_Armory_VanillaPlus/weapon_changes.csv":          sdPaks + "SD_Armory_VanillaPlus/weapon_changes.csv",
		}},
		{"157 BetterUI: carries its own ue4ss/Mods", surroundead, "BetterUI", map[string]string{
			"ue4ss/Mods/BetterUI/enabled.txt":      sdScripts + "BetterUI/enabled.txt",
			"ue4ss/Mods/BetterUI/README.md":        sdScripts + "BetterUI/README.md",
			"ue4ss/Mods/BetterUI/Scripts/main.lua": sdScripts + "BetterUI/Scripts/main.lua",
		}},
		{"Windrose 134: no mod folder at all", windrose, "Quick Stack", map[string]string{
			"enabled.txt":      "R5/Binaries/Win64/ue4ss/Mods/Quick Stack/enabled.txt",
			"Scripts/main.lua": "R5/Binaries/Win64/ue4ss/Mods/Quick Stack/Scripts/main.lua",
		}},
		{"Windrose 160: a pak set per folder", windrose, "Enhanced Consumables", map[string]string{
			"Client Only/z_Ship_P.pak":  "R5/Content/Paks/~mods/Client Only/z_Ship_P.pak",
			"Client Only/z_Ship_P.ucas": "R5/Content/Paks/~mods/Client Only/z_Ship_P.ucas",
			"Client Only/z_Ship_P.utoc": "R5/Content/Paks/~mods/Client Only/z_Ship_P.utoc",
			"Shared/z_Other_P.pak":      "R5/Content/Paks/~mods/Shared/z_Other_P.pak",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			members := make([]string, 0, len(tc.want))
			for m := range tc.want {
				members = append(members, m)
			}
			g := tc.game(t)
			got, warnings := layOut(t, g, tc.mod, members...)
			assert.Equal(t, tc.want, got)
			assert.Empty(t, warnings)

			// The laid-out tree laid out again stays where it is: a repair
			// runs these rules over a cache entry that may already be right.
			placed := make([]string, 0, len(got))
			for _, dest := range got {
				placed = append(placed, dest)
			}
			again, _ := layOut(t, g, tc.mod, placed...)
			for from, to := range again {
				assert.Equal(t, from, to, "laying out twice")
			}
		})
	}
}

// An archive may start anywhere along the path to where its files belong.
func TestNormalizeArchive_RootedPartwayDown(t *testing.T) {
	const script = "MyMod/Scripts/main.lua"
	for from, want := range map[string]string{
		"SurrounDead/Binaries/Win64/ue4ss/Mods/" + script:             sdScripts + script,
		"SurrounDead/SurrounDead/Binaries/Win64/ue4ss/Mods/" + script: sdScripts + script,
		"Binaries/Win64/ue4ss/Mods/" + script:                         sdScripts + script,
		"Win64/ue4ss/Mods/" + script:                                  sdScripts + script,
		"Win64/Mods/" + script:                                        sdScripts + script,
		"Mods/" + script:                                              sdScripts + script,
		"MyMod v1.2/" + script:                                        sdScripts + script,
		"MyMod/scripts/Main.lua":                                      sdScripts + "MyMod/scripts/Main.lua",
		"MyMod/dlls/main.dll":                                         sdScripts + "MyMod/dlls/main.dll",
		"surroundead/content/paks/~mods/a_P.pak":                      "SurrounDead/Content/Paks/~mods/a_P.pak",
		"Content/Paks/LogicMods/a.pak":                                "SurrounDead/Content/Paks/LogicMods/a.pak",
		"Paks/logicmods/a.pak":                                        "SurrounDead/Content/Paks/LogicMods/a.pak",
		"LogicMods/a.pak":                                             "SurrounDead/Content/Paks/LogicMods/a.pak",
		"~mods/Sub/a_P.pak":                                           "SurrounDead/Content/Paks/~mods/Sub/a_P.pak",
		"mods/a_P.pak":                                                sdPaks + "a_P.pak",
		"MyMod v1.2/LogicMods/a.pak":                                  "SurrounDead/Content/Paks/LogicMods/a.pak",
		"Content/Movies/intro.mp4":                                    "SurrounDead/Content/Movies/intro.mp4",
		"SurrounDead/Binaries/Win64/version.dll":                      "SurrounDead/Binaries/Win64/version.dll",
	} {
		t.Run(from, func(t *testing.T) {
			got, _ := layOut(t, surroundead(t), "Named", from)
			assert.Equal(t, want, got[from])
		})
	}
}

// A pak packed inside the script mod's own folder still belongs in Paks, and
// UE4SS's shared Lua libraries stay beside the mod that brings them.
func TestNormalizeArchive_MixedFolders(t *testing.T) {
	got, _ := layOut(t, surroundead(t), "Named",
		"MyMod/enabled.txt", "MyMod/Scripts/main.lua", "MyMod/MyMod_P.pak", "MyMod/LogicMods/Ui.pak",
		"shared/Lib/Lib.lua")
	assert.Equal(t, map[string]string{
		"MyMod/enabled.txt":      sdScripts + "MyMod/enabled.txt",
		"MyMod/Scripts/main.lua": sdScripts + "MyMod/Scripts/main.lua",
		"MyMod/MyMod_P.pak":      sdPaks + "MyMod_P.pak",
		"MyMod/LogicMods/Ui.pak": "SurrounDead/Content/Paks/LogicMods/Ui.pak",
		"shared/Lib/Lib.lua":     sdScripts + "shared/Lib/Lib.lua",
	}, got)
}

// Where each kind goes is read off the game: mod_path first, then what is on
// disk.
func TestNormalizeArchive_FindsTheGamesFolders(t *testing.T) {
	const script, pak = "M/Scripts/main.lua", "a_P.pak"
	for _, tc := range []struct {
		name            string
		modPath         string
		extra           []string
		scriptTo, pakTo string
	}{
		{"mod_path is the pak folder", "P/Content/Paks/~mods", []string{"P/Content/Paks/Mods/"},
			"P/Binaries/Win64/ue4ss/Mods/" + script, "P/Content/Paks/~mods/" + pak},
		{"UE4SS v3, beside the executable", "P/Content/Paks/~mods", []string{"P/Binaries/Win64/UE4SS.dll"},
			"P/Binaries/Win64/Mods/" + script, "P/Content/Paks/~mods/" + pak},
		{"mod_path is UE4SS v3's Mods", "P/Binaries/Win64/Mods", nil,
			"P/Binaries/Win64/Mods/" + script, "P/Content/Paks/Mods/" + pak},
		{"only a ~mods folder on disk", "P/Binaries/Win64/ue4ss/Mods", []string{"P/Content/Paks/~mods/"},
			"P/Binaries/Win64/ue4ss/Mods/" + script, "P/Content/Paks/~mods/" + pak},
		{"mod_path is the game folder", "", []string{"P/Content/Paks/mods/"},
			"P/Binaries/Win64/ue4ss/Mods/" + script, "P/Content/Paks/mods/" + pak},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, warnings := layOut(t, gameAt(t, "P", tc.modPath, tc.extra...), "Named", script, "M/enabled.txt", pak)
			assert.Equal(t, tc.scriptTo, got[script])
			assert.Equal(t, tc.pakTo, got[pak])
			assert.Empty(t, warnings)
		})
	}
}

// "Warns, never guesses."
func TestNormalizeArchive_Warnings(t *testing.T) {
	t.Run("a script mod with no enabled.txt is not loaded by itself", func(t *testing.T) {
		_, warnings := layOut(t, surroundead(t), "Named", "MyMod/Scripts/main.lua")
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], "enabled.txt")
		assert.Contains(t, warnings[0], "MyMod")
	})
	t.Run("a file with no known place is kept, not deployed, and named", func(t *testing.T) {
		got, warnings := layOut(t, surroundead(t), "Named", "a_P.pak", "Radio/song.mp3")
		assert.Equal(t, "not-deployed/Radio/song.mp3", got["Radio/song.mp3"])
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], "Radio/song.mp3")
	})
	t.Run("UE4SS's own mods.txt is never replaced", func(t *testing.T) {
		got, warnings := layOut(t, surroundead(t), "Named",
			"ue4ss/Mods/mods.txt", "ue4ss/Mods/M/enabled.txt", "ue4ss/Mods/M/Scripts/main.lua")
		assert.Equal(t, "not-deployed/ue4ss/Mods/mods.txt", got["ue4ss/Mods/mods.txt"])
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], "mods.txt")
	})
	t.Run("an archive with nothing recognisable is left as packaged", func(t *testing.T) {
		got, warnings := layOut(t, surroundead(t), "Named", "Stuff/data.bin", "README.txt")
		assert.Equal(t, map[string]string{"Stuff/data.bin": "Stuff/data.bin", "README.txt": "README.txt"}, got)
		require.Len(t, warnings, 1)
	})
	t.Run("two files with one place are left as packaged", func(t *testing.T) {
		got, warnings := layOut(t, surroundead(t), "Named", "a_P.pak", "Mods/A_P.pak")
		assert.Equal(t, "a_P.pak", got["a_P.pak"])
		assert.Equal(t, "Mods/A_P.pak", got["Mods/A_P.pak"])
		require.Len(t, warnings, 1)
	})
	t.Run("no Unreal project folder", func(t *testing.T) {
		root := t.TempDir()
		got, warnings := layOut(t, &domain.Game{ID: "g", InstallPath: root, ModPath: filepath.Join(root, "mods")}, "Named", "a_P.pak")
		assert.Equal(t, "a_P.pak", got["a_P.pak"])
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], "Content/Paks")
	})
}

// lmm never writes UE4SS's own files or the engine's, whichever way an
// archive is laid out: with nothing else in it, with two files that clash,
// or for either UE4SS layout (#697 review).
func TestOffLimitsFilesAreNeverDeployed(t *testing.T) {
	const win64 = "SurrounDead/Binaries/Win64/"
	for _, file := range []string{
		win64 + "ue4ss/Mods/mods.txt", win64 + "ue4ss/Mods/mods.json", win64 + "ue4ss/UE4SS-settings.ini",
		win64 + "Mods/mods.txt", win64 + "UE4SS-settings.ini", win64 + "dwmapi.dll",
		"Binaries/Win64/dwmapi.dll", "MyMod v1/Binaries/Win64/dwmapi.dll", "Engine/Binaries/Win64/stock.dll", "engine/Content/x.bin",
	} {
		for name, others := range map[string][]string{
			"alone": nil, "with a pak": {"a_P.pak"}, "with two that clash": {"a_P.pak", "Mods/A_P.pak"},
		} {
			for _, g := range []*domain.Game{surroundead(t), gameAt(t, "SurrounDead", "")} {
				t.Run(file+" "+name, func(t *testing.T) {
					got, warnings := layOut(t, g, "Named", append([]string{file}, others...)...)
					assert.Equal(t, "not-deployed/"+file, got[file])
					assert.Contains(t, strings.Join(warnings, "\n"), file, "and the user is told")
				})
			}
		}
	}
}

// An archive of nothing but a mods.txt deploys as packaged, which for a
// mod_path at UE4SS's Mods folder would be over UE4SS's own.
func TestOffLimits_AModsTxtAlone(t *testing.T) {
	g := surroundead(t)
	got, warnings := layOut(t, g, "Named", "mods.txt")
	assert.Equal(t, "not-deployed/mods.txt", got["mods.txt"])
	assert.Contains(t, strings.Join(warnings, "\n"), "never replaces")
}

// Only the game's own project folder is routed to the game folder: a path
// that merely looks like one stays under the mod_path.
func TestRouteRoots_OnlyTheProjectFolder(t *testing.T) {
	g := surroundead(t)
	for _, f := range []string{"Engine/Binaries/Win64/x.dll", "MyMod v1/Content/Movies/i.mp4", "Other/Binaries/Win64/x.dll"} {
		assert.Equal(t, []adapter.DeployRoot{adapter.RootModPath}, New().RouteRoots(g, []string{f}), f)
	}
}

// #697 review: odd but real shapes.
func TestNormalizeArchive_OddShapes(t *testing.T) {
	for name, tc := range map[string]struct {
		want map[string]string
		warn string // in the warnings; "" for none
	}{
		"a wrapper folder over project content": {map[string]string{
			"MyMod v1/a.pak":                      sdPaks + "MyMod v1/a.pak",
			"MyMod v1/Content/Movies/i.mp4":       "SurrounDead/Content/Movies/i.mp4",
			"MyMod v1/Binaries/Win64/version.dll": "SurrounDead/Binaries/Win64/version.dll",
		}, ""},
		"a readme in a shared pak folder": {map[string]string{
			"SurrounDead/Content/Paks/~mods/a_P.pak":    "SurrounDead/Content/Paks/~mods/a_P.pak",
			"SurrounDead/Content/Paks/~mods/README.txt": "not-deployed/SurrounDead/Content/Paks/~mods/README.txt",
		}, ""},
		"a text file that may be configuration": {map[string]string{
			"LogicMods/M.pak":        "SurrounDead/Content/Paks/LogicMods/M.pak",
			"LogicMods/M/config.txt": "not-deployed/LogicMods/M/config.txt",
		}, "LogicMods/M/config.txt"},
		"a script mod's folder spelled two ways": {map[string]string{
			"M/scripts/main.lua": sdScripts + "M/scripts/main.lua",
			"m/enabled.txt":      sdScripts + "M/enabled.txt",
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			members := make([]string, 0, len(tc.want))
			for m := range tc.want {
				members = append(members, m)
			}
			got, warnings := layOut(t, surroundead(t), "Named", members...)
			assert.Equal(t, tc.want, got)
			if tc.warn == "" {
				assert.Empty(t, warnings)
			} else {
				assert.Contains(t, strings.Join(warnings, "\n"), tc.warn)
			}
		})
	}
}

// UE4SS itself is installed once per game by the user, like BepInEx: as a
// mod, a profile switch would remove the loader from under every script mod.
func TestNormalizeArchive_RefusesUE4SSItself(t *testing.T) {
	for _, members := range [][]string{
		{"dwmapi.dll", "ue4ss/UE4SS.dll", "ue4ss/Mods/mods.txt"},
		{"UE4SS.dll", "xinput1_3.dll", "Mods/ConsoleEnablerMod/Scripts/main.lua"},
	} {
		_, err := New().NormalizeArchive(adapter.NormalizeRequest{Game: surroundead(t), ModName: "UE4SS", Members: members})
		require.ErrorIs(t, err, adapter.ErrNotAMod)
		assert.Contains(t, err.Error(), "UE4SS")
	}
}

// RouteRoots sends what NormalizeArchive laid out to the game folder, and
// leaves an entry installed before the game used this adapter where it was.
func TestRouting(t *testing.T) {
	a, g := New(), surroundead(t)
	files := []string{
		sdScripts + "M/Scripts/main.lua", sdPaks + "a_P.pak", "SurrounDead/Content/Movies/x.mp4",
		"SD_Crafting/Scripts/main.lua", "SD_Crafting_P.pak", "README.txt",
	}
	in, mod := adapter.RootInstallPath, adapter.RootModPath
	assert.Equal(t, []adapter.DeployRoot{in, in, in, mod, mod, mod}, a.RouteRoots(g, files))

	assert.Equal(t, adapter.RouteSkip, a.RouteFile(g, "not-deployed/README.txt"))
	assert.Equal(t, adapter.RouteLink, a.RouteFile(g, sdPaks+"a_P.pak"))
	// An entry installed before the switch stays lmm's to remove, off-limits
	// files included, and none of those is moved over the real one.
	for _, installed := range []string{"README.txt", "SD_Crafting_P.pak", "ue4ss/Mods/BetterUI/Scripts/main.lua",
		"mods.txt", "SurrounDead/Binaries/Win64/ue4ss/Mods/mods.txt", "SurrounDead/Binaries/Win64/dwmapi.dll"} {
		assert.Equal(t, adapter.RouteLink, a.RouteFile(g, installed), installed)
		assert.Equal(t, []adapter.DeployRoot{mod}, a.RouteRoots(g, []string{installed}), installed)
	}

	_, known := a.RootForModType(g, "ue4ss")
	assert.False(t, known, "no Vortex type is known to mean one of these folders")
}

// The folders mods install into are nobody's own (#689); a script mod's
// folder inside them is that mod's.
func TestStructuralDir(t *testing.T) {
	a, g := New(), surroundead(t)
	for _, dir := range []string{"", "SurrounDead", "SurrounDead/Content/Paks", "SurrounDead/Content/Paks/Mods",
		"SurrounDead/Content/Paks/~mods", "surroundead/content/paks/logicmods", "SurrounDead/Binaries/Win64",
		"SurrounDead/Binaries/Win64/ue4ss/Mods", "SurrounDead/Binaries/Win64/ue4ss/Mods/shared"} {
		assert.True(t, a.StructuralDir(g, adapter.RootInstallPath, dir), dir)
	}
	assert.False(t, a.StructuralDir(g, adapter.RootInstallPath, "SurrounDead/Binaries/Win64/ue4ss/Mods/SD_Crafting"))
	assert.True(t, a.StructuralDir(g, adapter.RootModPath, ""), "mod_path is UE4SS's Mods folder")
	assert.True(t, a.StructuralDir(g, adapter.RootModPath, "shared"))
	assert.False(t, a.StructuralDir(g, adapter.RootModPath, "SD_Crafting"))
}

// A folder mods share that is on disk only under another spelling is spelled
// that way; nothing else about a path changes (#704).
func TestSpellFolders(t *testing.T) {
	g := gameAt(t, "SurrounDead", "SurrounDead/Binaries/Win64/ue4ss/Mods",
		"SurrounDead/Content/Paks/mods/Sub/", "SurrounDead/Content/Paks/~MODS/", "SurrounDead/Content/Paks/~mods/",
		"SurrounDead/Binaries/Win64/UE4SS/mods/")
	for in, want := range map[string]string{
		"SurrounDead/Content/Paks/Mods/x.pak":                        "SurrounDead/Content/Paks/mods/x.pak",
		"SurrounDead/Content/Paks/Mods/sub/X.pak":                    "SurrounDead/Content/Paks/mods/sub/X.pak",
		"SurrounDead/Content/Paks/~MODS/x.pak":                       "SurrounDead/Content/Paks/~MODS/x.pak",
		"SurrounDead/Content/Paks/logicmods/x.pak":                   "SurrounDead/Content/Paks/logicmods/x.pak",
		"SurrounDead/Content/Paks/ModsExtra/x.pak":                   "SurrounDead/Content/Paks/ModsExtra/x.pak",
		"SurrounDead/Content/Paks/x.pak":                             "SurrounDead/Content/Paks/x.pak",
		"SurrounDead/Content/Movies/Intro.mp4":                       "SurrounDead/Content/Movies/Intro.mp4",
		"SurrounDead/Binaries/Win64/ue4ss/Mods/A/Scripts/main.lua":   "SurrounDead/Binaries/Win64/UE4SS/mods/A/Scripts/main.lua",
		"SurrounDead/Binaries/Win64/ue4ss/Mods/Shared/UEHelpers.lua": "SurrounDead/Binaries/Win64/UE4SS/mods/Shared/UEHelpers.lua",
		"readme.txt": "readme.txt",
	} {
		assert.Equal(t, []string{want}, New().SpellFolders(g, []string{in}), in)
	}
}
