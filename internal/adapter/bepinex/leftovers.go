package bepinex

import (
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

var _ adapter.LeftoverAttributor = (*Adapter)(nil)

// structuralDirs are BepInEx's own folders (#689), relative to the game
// folder (BepInEx content is game-root-relative; the catalog's mod_path is
// the game folder), compared case-insensitively: every plugin deploys
// into them.
var structuralDirs = []string{
	"", "BepInEx", "BepInEx/plugins", "BepInEx/config", "BepInEx/patchers",
	"BepInEx/core", "BepInEx/monomod", "BepInEx/cache",
}

// configDir is where BepInEx writes each plugin's configuration.
const configDir = "BepInEx/config"

// StructuralDir reports whether rel, under the game folder, is one of
// BepInEx's own folders.
func (*Adapter) StructuralDir(g *domain.Game, root adapter.DeployRoot, rel string) bool {
	return adapter.GameFolder(g, root) && adapter.FoldDir(rel, structuralDirs)
}

// AttributeLeftovers claims a leftover BepInEx/config/<GUID>.cfg for the
// mod (#689) when GUID is what one of the mod's own plugin DLLs declares
// in its [BepInPlugin(GUID, name, version)] attribute: BepInEx names a
// plugin's configuration after it. The attribute is read from the DLL's
// metadata (req.AttributeStrings), so a dependency's GUID
// ([BepInDependency]) or any other string the DLL carries never claims a
// file (#689 review A3) - and the loader's own configuration is never a
// plugin's, whatever an attribute says.
func (*Adapter) AttributeLeftovers(_ *domain.Game, req adapter.LeftoverRequest) []adapter.LeftoverClaim {
	if req.List == nil || req.AttributeStrings == nil {
		return nil
	}
	mine := pluginDLLs(req.Mod)
	if len(mine) == 0 {
		return nil
	}
	entries := map[string]bool{}
	for _, e := range req.List(configDir) {
		entries[e] = true
	}
	var out []adapter.LeftoverClaim
	claimed := map[string]bool{}
	for _, dll := range mine {
		for _, guid := range req.AttributeStrings(dll, "BepInEx", "BepInPlugin") {
			cfg := guid + ".cfg"
			if !pluginGUID(guid) || claimed[cfg] || !entries[cfg] {
				continue
			}
			claimed[cfg] = true
			out = append(out, adapter.LeftoverClaim{Path: configDir + "/" + cfg, Rule: "bepinex-plugin-config"})
		}
	}
	return out
}

// pluginGUID reports whether guid can name a plugin's own configuration:
// one path segment, and not the loader's - BepInEx.cfg and any
// BepInEx.<part>.cfg are BepInEx's own.
func pluginGUID(guid string) bool {
	if guid == "" || guid == "." || guid == ".." || strings.ContainsAny(guid, "/\\\x00") {
		return false
	}
	lower := strings.ToLower(guid)
	return lower != "bepinex" && !strings.HasPrefix(lower, "bepinex.")
}

// pluginDLLs is the files among files that are BepInEx plugin DLLs: .dll
// files under BepInEx/plugins/.
func pluginDLLs(files []string) []string {
	var out []string
	for _, f := range files {
		lower := strings.ToLower(f)
		if strings.HasPrefix(lower, "bepinex/plugins/") && strings.HasSuffix(lower, ".dll") {
			out = append(out, f)
		}
	}
	return out
}
