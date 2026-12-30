package unreal

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
)

// layoutKind is the Layout's diagnostic label.
const layoutKind = "unreal-game-relative"

// notDeployedDir is the cache-entry folder the files with no place in the
// game are kept in, which RouteFile never deploys. A readme at the top of an
// archive is the common one: every mod has one, they would all deploy as the
// same file, and the game reads none of them.
const notDeployedDir = "not-deployed/"

// pakExts are the files of one pak set. Unreal pairs them by name within a
// folder, and a set's files share a folder in the archive, so placing each by
// its folder keeps a set together.
var pakExts = []string{".pak", ".utoc", ".ucas", ".sig"}

// docExts are the files a mod ships for its reader, left undeployed without
// a warning (isDoc).
var docExts = []string{".txt", ".csv", ".md", ".html", ".htm", ".pdf", ".rtf", ".url", ".png", ".jpg", ".jpeg", ".webp", ".gif"}

// ue4ssRefusal says why UE4SS itself is not installed as a mod.
const ue4ssRefusal = "it is UE4SS itself, which is set up once per game rather than installed as a mod: as a mod, a profile switch or an uninstall would remove it from under every script mod - unpack it into the game's Binaries/Win64 folder yourself (`lmm game show <game>` then prints the launch option to paste)"

// NormalizeArchive lays an archive out relative to the game folder, by what
// each file is:
//
//   - a pak set goes to the folder under Content/Paks the archive names for
//     it (LogicMods, ~mods, Mods), else to the game's own (site.paks),
//     keeping any folder it was in;
//   - a folder holding Scripts/main.lua or dlls/main.dll is a script mod and
//     goes to UE4SS's Mods folder whole, however deep the archive has it. An
//     archive that IS such a folder's content gets one named after the mod;
//   - a file already under <Project>/, Content/ or Binaries/Win64/ keeps its
//     path from there, one wrapper folder allowed;
//   - a file beside a pak in a folder of its own goes along with it;
//   - anything else is kept in the cache and not deployed (notDeployedDir),
//     with a warning unless it is only documentation.
//
// An archive in which nothing is recognised is left as packaged, with a
// warning, and so is one where two files would land in one place. The files
// no mod may replace (offLimits) are never deployed either way.
func (*Adapter) NormalizeArchive(req adapter.NormalizeRequest) (adapter.Layout, error) {
	for _, m := range req.Members {
		if strings.EqualFold(path.Base(m), "UE4SS.dll") {
			return adapter.Layout{}, fmt.Errorf("%w: %s", adapter.ErrNotAMod, ue4ssRefusal)
		}
	}
	asPackaged := func(format string, args ...any) (adapter.Layout, error) {
		var held []string
		var rewrites map[string]string
		for _, m := range req.Members {
			if offLimits(m) || offLimits(path.Join(modPathUnder(req.Game), m)) {
				if rewrites == nil {
					rewrites = make(map[string]string)
				}
				held, rewrites[m] = append(held, m), notDeployedDir+m
			}
		}
		l := adapter.NewLayout(layoutKind, rewrites)
		l.Warnings = []string{fmt.Sprintf(format, args...)}
		if len(held) > 0 {
			l.Warnings = append(l.Warnings, "lmm never replaces the engine's own files or UE4SS's, so it does not deploy "+strings.Join(held, ", "))
		}
		return l, nil
	}
	s, ok := siteOf(req.Game)
	if !ok {
		return asPackaged("lmm found no Unreal project folder (one holding Content/Paks and Binaries/Win64) in this game's install directory, so %s deploys as packaged", named(req.ModName))
	}

	p := placer{site: s, modName: req.ModName}
	p.read(req.Members)
	if slices.Contains(p.scriptRoots, "") && folderName(req.ModName) == "" {
		return asPackaged("this archive is a UE4SS script mod with no folder of its own, and lmm has no name to give it one, so it deploys as packaged")
	}

	dests := make(map[string]string, len(req.Members))
	taken := make(map[string]string, len(req.Members))
	var unplaced []string
	recognised := false
	for _, m := range req.Members {
		dest := p.place(m)
		switch {
		case strings.HasPrefix(m, notDeployedDir):
			dest = m
		case dest == "":
			dest = notDeployedDir + m
			if !isDoc(m) {
				unplaced = append(unplaced, m)
			}
		default:
			recognised = true
		}
		if other, clash := taken[strings.ToLower(dest)]; clash {
			return asPackaged("%s and %s would both land at %s, so %s deploys as packaged", other, m, dest, named(req.ModName))
		}
		taken[strings.ToLower(dest)] = m
		dests[m] = dest
	}
	if !recognised {
		return asPackaged("lmm recognised no pak or UE4SS script mod in %s, so it deploys as packaged", named(req.ModName))
	}

	rewrites := make(map[string]string)
	for m, dest := range dests {
		if dest != m {
			rewrites[m] = dest
		}
	}
	if len(rewrites) == 0 {
		rewrites = nil
	}
	l := adapter.NewLayout(layoutKind, rewrites)
	l.Warnings = p.notEnabled(req.Members)
	if len(unplaced) > 0 {
		l.Warnings = append(l.Warnings, fmt.Sprintf(
			"lmm does not know where these files of %s go, so it keeps them in its cache and does not deploy them: %s",
			named(req.ModName), strings.Join(unplaced, ", ")))
	}
	return l, nil
}

// placer holds what one archive's members say together, so each can then be
// placed on its own.
type placer struct {
	site    site
	modName string
	// scriptRoots are the folders that are script mods, longest first; ""
	// when the archive's own root is one.
	scriptRoots []string
	// pakDirs maps each folder of the archive holding a pak to where its
	// paks go.
	pakDirs map[string]string
}

// read finds the archive's script mods, then where its paks go.
func (p *placer) read(members []string) {
	for _, m := range members {
		dir, file := path.Split(m)
		dir = strings.TrimSuffix(dir, "/")
		kind := path.Base(dir)
		if (strings.EqualFold(kind, "Scripts") && strings.EqualFold(file, "main.lua")) ||
			(strings.EqualFold(kind, "dlls") && strings.EqualFold(file, "main.dll")) {
			if root := parentDir(dir); !foldContains(p.scriptRoots, root) {
				p.scriptRoots = append(p.scriptRoots, root)
			}
		}
	}
	slices.SortFunc(p.scriptRoots, func(a, b string) int { return len(b) - len(a) })

	p.pakDirs = make(map[string]string)
	for _, m := range members {
		if hasExt(m, pakExts) && !strings.HasPrefix(m, notDeployedDir) {
			p.pakDirs[parentDir(m)] = parentDir(p.placePak(m))
		}
	}
}

// place is where member goes, relative to the game folder; "" when nothing
// says, or no mod may write there.
func (p *placer) place(member string) string {
	if dest := p.find(member); !offLimits(member) && !offLimits(dest) {
		return dest
	}
	return ""
}

// find is place before that last check.
func (p *placer) find(member string) string {
	if hasExt(member, pakExts) {
		return p.placePak(member)
	}
	if root, rest, ok := p.scriptRootOf(member); ok {
		return path.Join(p.site.scripts, p.scriptFolder(root), rest)
	}
	parts := strings.Split(member, "/")
	if rest, ok := p.underScripts(parts); ok {
		if len(rest) < 2 {
			return "" // UE4SS loads folders, not files
		}
		return path.Join(p.site.scripts, path.Join(rest...))
	}
	if dest := p.underProject(parts); dest != "" {
		return dest
	}
	// Beside a pak, or below it, in a folder of the mod's own.
	for dir := parentDir(member); dir != ""; dir = parentDir(dir) {
		if to, ok := p.pakDirs[dir]; ok {
			if p.isSharedPakDir(to) {
				return ""
			}
			return path.Join(to, strings.TrimPrefix(member, dir+"/"))
		}
	}
	return ""
}

// placePak is where a file of a pak set goes.
func (p *placer) placePak(member string) string {
	rel := member
	if root, rest, ok := p.scriptRootOf(member); ok && root != "" {
		// Packed inside a script mod's folder: UE4SS's Mods folder above it
		// is not one of the pak folders of the same name.
		rel = rest
	}
	parts := strings.Split(rel, "/")
	folders := parts[:len(parts)-1]
	for i := len(folders) - 1; i >= 0; i-- {
		above, below := "", path.Join(parts[i+1:]...)
		if i > 0 {
			above = folders[i-1]
		}
		switch {
		case strings.EqualFold(folders[i], paksDir):
			if i == len(folders)-1 {
				return path.Join(p.site.project, contentDir, paksDir, below)
			}
			return path.Join(p.site.pakFolder(parts[i+1]), path.Join(parts[i+2:]...))
		case foldContains(pakFolders, folders[i]):
			if strings.EqualFold(above, paksDir) {
				continue // the next one up says it
			}
			if p.isUE4SSParent(above) {
				return path.Join(p.site.paks, below)
			}
			return path.Join(p.site.pakFolder(folders[i]), below)
		}
	}
	return path.Join(p.site.paks, rel)
}

// scriptRootOf is the script mod member belongs to, and its path in it.
func (p *placer) scriptRootOf(member string) (root, rest string, ok bool) {
	for _, r := range p.scriptRoots {
		if r == "" {
			return "", member, true
		}
		if foldPrefix(member, r) {
			return r, member[len(r)+1:], true
		}
	}
	return "", "", false
}

// scriptFolder names the folder a script mod gets: its own, or the mod's
// name when the archive has no folder for it.
func (p *placer) scriptFolder(root string) string {
	if base := path.Base(root); root != "" && !strings.EqualFold(base, modsDir) {
		return base
	}
	return folderName(p.modName)
}

// underScripts is the part of a path below UE4SS's Mods folder: ue4ss/Mods
// or Win64/Mods anywhere in it, or the shared/ libraries beside a script mod.
func (p *placer) underScripts(parts []string) ([]string, bool) {
	for i := 0; i+2 < len(parts); i++ {
		if p.isUE4SSParent(parts[i]) && strings.EqualFold(parts[i+1], modsDir) {
			return parts[i+2:], true
		}
	}
	for i := 0; i+1 < len(parts); i++ {
		if strings.EqualFold(parts[i], "shared") && slices.ContainsFunc(p.scriptRoots, func(root string) bool {
			return root != "" && parentDir(root) == path.Join(parts[:i]...)
		}) {
			return parts[i:], true
		}
	}
	return nil, false
}

// underProject is the path of a file the archive already places in the
// project folder, "" for any other: <Project>/Content or
// <Project>/Binaries anywhere in it, or Content/, Binaries/Win64/ or Win64/
// at the top of the archive or of its one wrapper folder. A file in a folder
// every mod's paks go to has no place there: two mods' would be one file.
func (p *placer) underProject(parts []string) string {
	var in []string
	for i := 0; i+2 < len(parts) && in == nil; i++ {
		if strings.EqualFold(parts[i], p.site.project) &&
			(strings.EqualFold(parts[i+1], contentDir) || strings.EqualFold(parts[i+1], binariesDir)) {
			in = parts[i+1:]
		}
	}
	for i := 0; i < 2 && i+1 < len(parts) && in == nil; i++ {
		switch top := parts[i:]; {
		case strings.EqualFold(top[0], contentDir),
			len(top) > 2 && strings.EqualFold(top[0], binariesDir) && strings.EqualFold(top[1], win64Dir):
			in = top
		case strings.EqualFold(top[0], win64Dir):
			in = append([]string{binariesDir}, top...)
		}
	}
	if in == nil {
		return ""
	}
	if !strings.EqualFold(in[0], contentDir) {
		if strings.EqualFold(in[1], win64Dir) {
			return path.Join(p.site.project, binariesDir, win64Dir, path.Join(in[2:]...))
		}
		return path.Join(p.site.project, binariesDir, path.Join(in[1:]...))
	}
	if len(in) < 3 || !strings.EqualFold(in[1], paksDir) {
		return path.Join(p.site.project, contentDir, path.Join(in[1:]...))
	}
	dest := path.Join(p.site.pakFolder(in[2]), path.Join(in[3:]...))
	if p.isSharedPakDir(parentDir(dest)) {
		return ""
	}
	return dest
}

// isUE4SSParent reports whether a Mods folder inside name is UE4SS's rather
// than a pak folder.
func (p *placer) isUE4SSParent(name string) bool {
	return strings.EqualFold(name, ue4ssDir) || strings.EqualFold(name, win64Dir)
}

// isSharedPakDir reports whether dir is a folder every mod's paks go to.
func (p *placer) isSharedPakDir(dir string) bool {
	if strings.EqualFold(dir, p.site.paks) || strings.EqualFold(dir, path.Join(p.site.project, contentDir, paksDir)) {
		return true
	}
	return slices.ContainsFunc(pakFolders, func(f string) bool { return strings.EqualFold(dir, p.site.pakFolder(f)) })
}

// notEnabled warns about each script mod with no enabled.txt: UE4SS then
// loads it only when its own mods.txt lists it.
func (p *placer) notEnabled(members []string) []string {
	var out []string
	for _, root := range p.scriptRoots {
		if !slices.ContainsFunc(members, func(m string) bool { return strings.EqualFold(m, path.Join(root, "enabled.txt")) }) {
			name := p.scriptFolder(root)
			out = append(out, fmt.Sprintf(
				"the script mod %s has no enabled.txt, so UE4SS loads it only if you add the line `%s : 1` to the mods.txt in its Mods folder", name, name))
		}
	}
	return out
}

// folderName is modName as a folder's name: without the characters Windows
// refuses in one, "" when nothing is left.
func folderName(modName string) string {
	name := strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, modName)
	return strings.Trim(name, " .")
}

// named is modName for a sentence.
func named(modName string) string {
	if modName == "" {
		return "this archive"
	}
	return modName
}

// parentDir is path.Dir with "" for the archive's root.
func parentDir(p string) string {
	if d := path.Dir(p); d != "." && d != "/" {
		return d
	}
	return ""
}

// isDoc reports whether member is only for the mod's reader. A .txt or .csv
// inside a folder may be configuration instead, unless it is named a readme.
func isDoc(member string) bool {
	base := strings.ToLower(path.Base(member))
	if ext := path.Ext(base); (ext == ".txt" || ext == ".csv") && parentDir(member) != "" {
		return strings.Contains(base, "readme")
	}
	return hasExt(member, docExts) && !foldContains(modLists, base)
}

// hasExt reports whether member's extension is one of exts, ignoring case.
func hasExt(member string, exts []string) bool { return foldContains(exts, path.Ext(member)) }

// foldContains reports whether list holds s, ignoring case.
func foldContains(list []string, s string) bool {
	return slices.ContainsFunc(list, func(v string) bool { return strings.EqualFold(v, s) })
}
