package unreal

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// The folder names an Unreal game and UE4SS fix, in their own spelling.
const (
	contentDir  = "Content"
	paksDir     = "Paks"
	binariesDir = "Binaries"
	win64Dir    = "Win64"
	ue4ssDir    = "ue4ss"
	modsDir     = "Mods"
	engineDir   = "Engine"
)

// pakFolders are the folders under Content/Paks an archive may name for
// itself.
var pakFolders = []string{"LogicMods", "~mods", modsDir}

// ue4ssFiles are the files UE4SS v3 keeps beside the game's executable, and
// the proxy DLL that loads either version.
var ue4ssFiles = []string{"dwmapi.dll", "UE4SS.dll", "UE4SS-settings.ini"}

// modLists are the files in UE4SS's Mods folder that say which mods it loads.
var modLists = []string{"mods.txt", "mods.json"}

// site is where a game loads each kind of mod from, relative to its install
// directory and slash-separated.
type site struct {
	root    string // the install directory
	project string // the project folder ("SurrounDead")
	scripts string // UE4SS's Mods folder
	paks    string // the folder a pak goes to when its archive names none
}

// siteOf reads g's folders off its mod_path and install directory. It
// reports false when neither shows a project folder.
func siteOf(g *domain.Game) (site, bool) {
	project := projectOf(g)
	if project == "" {
		return site{}, false
	}
	s := site{root: g.InstallPath, project: project}
	modRel := modPathUnder(g)
	mod := strings.Split(modRel, "/")

	win64 := path.Join(s.project, binariesDir, win64Dir)
	switch {
	case len(mod) > 3 && foldPrefix(modRel, win64) && strings.EqualFold(mod[len(mod)-1], modsDir):
		s.scripts = modRel
	case s.entry(win64, ue4ssDir) == "" && s.entry(win64, "UE4SS.dll") != "":
		s.scripts = path.Join(win64, modsDir)
	default:
		s.scripts = path.Join(win64, s.spelled(win64, ue4ssDir), modsDir)
	}

	// Mods before ~mods, and Mods when there is neither, so that a purge,
	// which removes a folder lmm created once it is empty, does not send the
	// next pak from Mods to ~mods.
	paks := path.Join(s.project, contentDir, paksDir)
	switch {
	case strings.EqualFold(modRel, paks) || foldPrefix(modRel, paks):
		s.paks = modRel
	case s.entry(paks, modsDir) == "" && s.entry(paks, "~mods") != "":
		s.paks = path.Join(paks, s.entry(paks, "~mods"))
	default:
		s.paks = path.Join(paks, s.spelled(paks, modsDir))
	}
	return s, true
}

// pakFolder is the game-relative path of the folder named name under
// Content/Paks: one of pakFolders in its own spelling, or as the folder
// already on disk spells it, since on Linux ~mods and ~Mods are two folders.
func (s site) pakFolder(name string) string {
	paks := path.Join(s.project, contentDir, paksDir)
	for _, f := range pakFolders {
		if strings.EqualFold(name, f) {
			name = f
		}
	}
	return path.Join(paks, s.spelled(paks, name))
}

// entry is the on-disk spelling of name in the game-relative folder dir, ""
// when there is none.
func (s site) entry(dir, name string) string {
	entries, err := os.ReadDir(filepath.Join(s.root, filepath.FromSlash(dir)))
	if err != nil {
		return ""
	}
	found := ""
	for _, e := range entries {
		if e.Name() == name {
			return name
		}
		if found == "" && strings.EqualFold(e.Name(), name) {
			found = e.Name()
		}
	}
	return found
}

// spelled is entry, or name itself when there is none.
func (s site) spelled(dir, name string) string {
	if e := s.entry(dir, name); e != "" {
		return e
	}
	return name
}

// projectOf is g's project folder: the one its mod_path is in, else the one
// on disk; "" when neither says.
func projectOf(g *domain.Game) string {
	if g == nil || g.InstallPath == "" {
		return ""
	}
	mod := strings.Split(modPathUnder(g), "/")
	if len(mod) > 1 && !strings.EqualFold(mod[0], engineDir) &&
		(strings.EqualFold(mod[1], contentDir) || strings.EqualFold(mod[1], binariesDir)) {
		return mod[0]
	}
	return projectOnDisk(g.InstallPath)
}

// projectOnDisk is the one folder of the install directory that holds both
// Content/Paks and Binaries/Win64, "" when there is none or more than one.
// Engine/ is the engine's own.
func projectOnDisk(root string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	isDir := func(parts ...string) bool {
		info, err := os.Stat(filepath.Join(append([]string{root}, parts...)...))
		return err == nil && info.IsDir()
	}
	project := ""
	for _, e := range entries {
		name := e.Name()
		if strings.EqualFold(name, engineDir) || !isDir(name, contentDir, paksDir) || !isDir(name, binariesDir, win64Dir) {
			continue
		}
		if project != "" {
			return ""
		}
		project = name
	}
	return project
}

// modPathUnder is g's mod_path relative to its install_path,
// slash-separated: "" when they are the same folder, or when the mod_path is
// not inside it.
func modPathUnder(g *domain.Game) string {
	if g == nil || g.ModPath == "" || g.InstallPath == "" {
		return ""
	}
	rel, err := filepath.Rel(g.InstallPath, g.ModPath)
	if err != nil {
		return ""
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return rel
}

// foldPrefix reports whether p lies under dir, ignoring case.
func foldPrefix(p, dir string) bool {
	return len(p) > len(dir) && p[len(dir)] == '/' && strings.EqualFold(p[:len(dir)], dir)
}
