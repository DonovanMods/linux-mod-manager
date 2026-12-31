package unreal

import (
	"path"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// RouteRoots sends every file NormalizeArchive laid out to the game folder,
// which it is relative to: those in the game's own <Project>/Content or
// <Project>/Binaries, spelled as it spells them. Anything else is packaged
// some other way, and stays relative to the mod_path - as does an offLimits
// file, which only an entry from before the game used this adapter still has.
func (*Adapter) RouteRoots(g *domain.Game, files []string) []adapter.DeployRoot {
	out := make([]adapter.DeployRoot, len(files))
	project := projectOf(g)
	if project == "" {
		return out
	}
	for i, f := range files {
		if (strings.HasPrefix(f, project+"/"+contentDir+"/") || strings.HasPrefix(f, project+"/"+binariesDir+"/")) && !offLimits(f) {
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

// RouteFile keeps out of the game the files NormalizeArchive found no place
// for. It never asks offLimits: a skipped file is one lmm never deployed,
// and a mod installed before the game used this adapter may have deployed
// one that lmm still has to take away.
func (*Adapter) RouteFile(_ *domain.Game, rel string) adapter.FileRoute {
	if strings.HasPrefix(rel, notDeployedDir) {
		return adapter.RouteSkip
	}
	return adapter.RouteLink
}

// offLimits reports whether p, relative to the game folder, is a file no mod
// may replace: anything of the engine's, and what the user set up with UE4SS
// - its DLLs and settings, and the lists of which mods it loads.
func offLimits(p string) bool {
	parts := strings.Split(p, "/")
	if len(parts) > 1 && strings.EqualFold(parts[0], engineDir) {
		return true
	}
	for i := 0; i < 2 && i+2 < len(parts); i++ {
		if !strings.EqualFold(parts[i], binariesDir) || !strings.EqualFold(parts[i+1], win64Dir) {
			continue
		}
		rest := parts[i+2:]
		v4 := strings.EqualFold(rest[0], ue4ssDir)
		if v4 {
			rest = rest[1:]
		}
		if len(rest) > 1 && strings.EqualFold(rest[0], modsDir) {
			return len(rest) == 2 && foldContains(modLists, rest[1])
		}
		return v4 || len(rest) == 1 && foldContains(ue4ssFiles, rest[0])
	}
	return false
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

// SpellFolders spells each of structuralDirs a file is in as the folder on
// disk is spelled, unless it is there as the file has it, or not at all: an
// entry keeps the spelling the folder had when its mod was imported (#704).
func (*Adapter) SpellFolders(g *domain.Game, files []string) []string {
	s := site{root: g.InstallPath}
	onDisk := make(map[string]string)
	var spell func(dir string) string
	spell = func(dir string) string {
		parent := parentDir(dir)
		if parent == "" {
			return dir // the project folder, which RouteRoots matched exactly
		}
		if _, ok := onDisk[dir]; !ok {
			in := spell(parent)
			onDisk[dir] = path.Join(in, s.spelled(in, path.Base(dir)))
		}
		return onDisk[dir]
	}
	out := make([]string, len(files))
	for i, f := range files {
		project, rest, _ := strings.Cut(f, "/")
		shared := 0
		for _, dir := range structuralDirs {
			if len(dir) > shared && foldPrefix(rest, dir) {
				shared = len(dir)
			}
		}
		out[i] = f
		if shared > 0 {
			out[i] = spell(project+"/"+rest[:shared]) + rest[shared:]
		}
	}
	return out
}
