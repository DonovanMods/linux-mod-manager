// Package unreal is the game adapter for Unreal Engine games (#697), and for
// the UE4SS script mods many of them use. It is selected by `adapter: unreal`
// in games.yaml, which the Steam catalog sets for the Unreal games it knows.
//
// Such a game loads mods from two folders, and one archive often ships files
// for both:
//
//	<Project>/Content/Paks/<Mods|~mods|LogicMods>/   .pak, .utoc and .ucas
//	<Project>/Binaries/Win64/ue4ss/Mods/<Mod>/       Lua and C++ script mods
//
// So the adapter lays every archive out relative to the GAME folder
// (NormalizeArchive, layout.go) and routes the result there (RootRouter,
// route.go), whichever of the two folders the game's mod_path names. Core
// deploys it as #629 does a script extender's files, and names a file that
// lands inside the mod_path by its mod_path name. A cache entry made before
// the game used this adapter is not laid out that way, and keeps deploying
// where it did.
//
// Which folders those are is read off the game (site.go): the mod_path first,
// then the install directory, because the project folder's name is the
// game's own and UE4SS has moved its Mods folder between versions. That is
// the one thing here that touches the disk, and it only looks. A deploy asks
// again how those folders are spelled (FolderSpeller), since they may have
// been removed or made anew since the import (#704).
//
// Facts, and where they come from:
//
//   - UE4SS loads Mods/<Mod>/Scripts/main.lua and Mods/<Mod>/dlls/main.dll,
//     for a mod listed in Mods/mods.txt or holding an enabled.txt, from
//     ue4ss/ beside the game's executable since v4 and from the executable's
//     own folder before that (docs.ue4ss.com; the UE4SS.log of a v4 install
//     names both steps). Mods/shared holds Lua libraries mods share.
//   - LogicMods is the folder UE4SS's BPModLoaderMod loads Blueprint mods
//     from. Mods and ~mods are conventions; each mod's own page says which.
//
// Like every adapter it imports only internal/adapter and internal/domain.
package unreal

import (
	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
)

// ID is this adapter's games.yaml value and registry key.
const ID = "unreal"

// Adapter is the Unreal Engine game adapter. It holds no state.
type Adapter struct{}

// New returns the Unreal Engine adapter.
func New() *Adapter { return &Adapter{} }

// ID returns the adapter's games.yaml value ("unreal").
func (*Adapter) ID() string { return ID }

// Label returns the display name a frontend shows.
func (*Adapter) Label() string { return "Unreal Engine (pak and UE4SS mods)" }

// Compile-time proof of the capabilities the package documents.
var (
	_ adapter.GameAdapter    = (*Adapter)(nil)
	_ adapter.FileRouter     = (*Adapter)(nil)
	_ adapter.RootRouter     = (*Adapter)(nil)
	_ adapter.FolderSpeller  = (*Adapter)(nil)
	_ adapter.StructuralDirs = (*Adapter)(nil)
)
