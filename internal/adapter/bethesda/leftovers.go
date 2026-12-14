package bethesda

import (
	"path"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

var _ adapter.LeftoverAttributor = (*Adapter)(nil)

// structuralDirs are the Data/ folders every mod of a kind deploys into
// (#689): the game's own top-level folders, the script extenders' plugin
// folders and MCM Helper's. A leftover in one is never a mod's by the
// directory alone. Mod_path-relative, compared case-insensitively.
var structuralDirs = []string{
	"",
	"SKSE", "SKSE/Plugins", "F4SE", "F4SE/Plugins", "SFSE", "SFSE/Plugins",
	"MCM", "MCM/Config", "MCM/Settings",
	"Scripts", "Scripts/Source", "Source", "Source/Scripts",
	"Meshes", "Textures", "Sound", "Sound/Voice", "Sound/FX", "Music",
	"Interface", "Interface/Translations", "Strings", "Video", "Seq",
	"Shadersfx", "LODSettings", "Grass", "Terrain", "Materials", "Platform",
	"Geometries", "Particles", "Space",
}

// scriptExtenders are the Data/ folders of the script extenders this
// adapter's games load (SKSE for Skyrim SE, AE, VR and LE; F4SE for
// Fallout 4 and its VR build; SFSE for Starfield).
var scriptExtenders = []string{"SKSE", "F4SE", "SFSE"}

// pluginSideFiles are the extensions of the files an SKSE-style plugin
// writes beside its DLL: its settings, its log.
var pluginSideFiles = []string{".ini", ".toml", ".json", ".log"}

// StructuralDir reports whether rel, under the mod_path (Data/), is one of
// the game's structural Data/ folders (#689). It names none at the game
// root: what a root mod (an ENB, a script extender's loader) brings there
// is its own.
func (*Adapter) StructuralDir(_ *domain.Game, root adapter.DeployRoot, rel string) bool {
	return root == adapter.RootModPath && adapter.FoldDir(rel, structuralDirs)
}

// AttributeLeftovers claims, for a mod's deployed files (#689):
//
//   - beside each script-extender plugin DLL it deploys
//     (Data/<SE>/Plugins/<name>.dll), the files <name>.ini, .toml, .json
//     and .log and a folder <name>/ - what such a plugin writes;
//   - for each MCM Helper configuration it deploys
//     (Data/MCM/Config/<X>/...), Data/MCM/Settings/<X>.ini, where MCM
//     Helper keeps the user's settings for it.
//
// Names are compared case-insensitively; a claim keeps the spelling the
// directory has.
func (*Adapter) AttributeLeftovers(_ *domain.Game, req adapter.LeftoverRequest) []adapter.LeftoverClaim {
	if req.List == nil {
		return nil
	}
	var out []adapter.LeftoverClaim
	seen := map[string]bool{}
	claim := func(p, rule string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, adapter.LeftoverClaim{Path: p, Rule: rule})
		}
	}
	for _, f := range req.Mod {
		parts := strings.Split(f, "/")
		switch {
		case len(parts) == 3 && adapter.FoldDir(parts[0], scriptExtenders) && strings.EqualFold(parts[1], "Plugins") &&
			strings.EqualFold(path.Ext(parts[2]), ".dll"):
			dir := parts[0] + "/" + parts[1]
			name := strings.TrimSuffix(parts[2], path.Ext(parts[2]))
			for _, entry := range req.List(dir) {
				if strings.EqualFold(entry, name) || sideFileOf(entry, name) {
					claim(dir+"/"+entry, "script-extender-plugin")
				}
			}
		case len(parts) >= 4 && strings.EqualFold(parts[0], "MCM") && strings.EqualFold(parts[1], "Config"):
			dir := parts[0] + "/Settings"
			for _, entry := range req.List(dir) {
				if strings.EqualFold(entry, parts[2]+".ini") {
					claim(dir+"/"+entry, "mcm-settings")
				}
			}
		}
	}
	return out
}

// sideFileOf reports whether entry is <name> with one of pluginSideFiles'
// extensions.
func sideFileOf(entry, name string) bool {
	ext := path.Ext(entry)
	if !strings.EqualFold(strings.TrimSuffix(entry, ext), name) {
		return false
	}
	for _, e := range pluginSideFiles {
		if strings.EqualFold(ext, e) {
			return true
		}
	}
	return false
}
