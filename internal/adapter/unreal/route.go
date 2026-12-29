package unreal

import (
	"path"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// RouteRoots sends every file NormalizeArchive laid out to the game folder,
// which it is relative to. The shape says which those are: <Project>/Content
// or <Project>/Binaries. Anything else is from an entry installed before the
// game used this adapter, and stays relative to the mod_path.
func (*Adapter) RouteRoots(_ *domain.Game, files []string) []adapter.DeployRoot {
	out := make([]adapter.DeployRoot, len(files))
	for i, f := range files {
		if parts := strings.Split(f, "/"); len(parts) > 2 &&
			(strings.EqualFold(parts[1], contentDir) || strings.EqualFold(parts[1], binariesDir)) {
			out[i] = adapter.RootInstallPath
		}
	}
	return out
}

// RootForModType knows no mod type: none a collection states for an Unreal
// game has been verified to mean one of its folders.
func (*Adapter) RootForModType(*domain.Game, string) (adapter.DeployRoot, bool) {
	return adapter.RootModPath, false
}

// RouteFile keeps the files NormalizeArchive found no place for in the cache
// and out of the game.
func (*Adapter) RouteFile(_ *domain.Game, rel string) adapter.FileRoute {
	if strings.HasPrefix(rel, notDeployedDir) {
		return adapter.RouteSkip
	}
	return adapter.RouteLink
}

// structuralDirs are the folders mods install into, relative to the project
// folder: never one mod's, whichever mod made lmm create them.
var structuralDirs = []string{
	"Content", "Content/Paks", "Content/Paks/Mods", "Content/Paks/~mods", "Content/Paks/LogicMods",
	"Binaries", "Binaries/Win64", "Binaries/Win64/Mods", "Binaries/Win64/Mods/shared",
	"Binaries/Win64/ue4ss", "Binaries/Win64/ue4ss/Mods", "Binaries/Win64/ue4ss/Mods/shared",
}

// StructuralDir reports whether rel is one of those folders, or the project
// folder or game folder above them.
func (*Adapter) StructuralDir(g *domain.Game, root adapter.DeployRoot, rel string) bool {
	switch root {
	case adapter.RootInstallPath:
	case adapter.RootModPath:
		rel = path.Join(modPathUnder(g), rel)
	default:
		return false
	}
	_, inProject, nested := strings.Cut(strings.Trim(rel, "/"), "/")
	return !nested || adapter.FoldDir(inProject, structuralDirs)
}
