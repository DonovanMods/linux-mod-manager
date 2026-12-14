package bepinex

import (
	"path"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

var _ adapter.LeftoverAttributor = (*Adapter)(nil)

// structuralDirs are BepInEx's own folders (#689), mod_path-relative,
// compared case-insensitively: every plugin deploys into them.
var structuralDirs = []string{
	"", "BepInEx", "BepInEx/plugins", "BepInEx/config", "BepInEx/patchers",
	"BepInEx/core", "BepInEx/monomod", "BepInEx/cache",
}

// configDir is where BepInEx writes each plugin's configuration.
const configDir = "BepInEx/config"

// StructuralDir reports whether rel is one of BepInEx's own folders.
func (*Adapter) StructuralDir(_ *domain.Game, rel string) bool {
	return adapter.FoldDir(rel, structuralDirs)
}

// AttributeLeftovers claims a leftover BepInEx/config/<name>.cfg for the
// mod (#689) when <name> occurs as a byte string in exactly one deployed
// plugin DLL of the game, across every mod, and that DLL is this mod's.
//
// BepInEx names a plugin's configuration after the GUID its
// [BepInPlugin(GUID, ...)] attribute declares, and an attribute's string
// argument is stored in the assembly as UTF-8 bytes. Searching the DLLs
// for the name approximates reading that attribute: a name more than one
// DLL carries (BepInEx.cfg - every plugin references BepInEx - or a
// library's name) is nobody's, and so is one no DLL carries.
func (*Adapter) AttributeLeftovers(_ *domain.Game, req adapter.LeftoverRequest) []adapter.LeftoverClaim {
	if req.List == nil || req.Contains == nil {
		return nil
	}
	mine := pluginDLLs(req.Mod)
	if len(mine) == 0 {
		return nil
	}
	all := append(append([]string(nil), mine...), pluginDLLs(req.Others)...)
	isMine := map[string]bool{}
	for _, d := range mine {
		isMine[d] = true
	}
	var out []adapter.LeftoverClaim
	for _, entry := range req.List(configDir) {
		if !strings.EqualFold(path.Ext(entry), ".cfg") {
			continue
		}
		name := strings.TrimSuffix(entry, path.Ext(entry))
		if name == "" {
			continue
		}
		var carriers []string
		for _, dll := range all {
			if req.Contains(dll, []byte(name)) {
				carriers = append(carriers, dll)
				if len(carriers) > 1 {
					break
				}
			}
		}
		if len(carriers) == 1 && isMine[carriers[0]] {
			out = append(out, adapter.LeftoverClaim{Path: configDir + "/" + entry, Rule: "bepinex-plugin-config"})
		}
	}
	return out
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
