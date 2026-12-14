package bepinex

import (
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/stretchr/testify/assert"
)

// #689 review A3: BepInEx names a plugin's config after the GUID its
// [BepInPlugin] attribute declares. That config is the mod's; a
// dependency's GUID, a string the DLL merely carries and the loader's own
// BepInEx.cfg never are - and only the mod's own DLLs are read.
func TestAttributeLeftovers_ThePluginAttributesGUID(t *testing.T) {
	plugins := map[string][]string{
		"BepInEx/plugins/Mine/Mine.dll":   {"com.me.mine", "BepInEx", "BepInEx.Preloader"},
		"BepInEx/plugins/Other/Other.dll": {"com.other.thing"},
	}
	deps := map[string][]string{"BepInEx/plugins/Mine/Mine.dll": {"com.other.lib"}}
	var read []string
	req := adapter.LeftoverRequest{
		Mod:    []string{"BepInEx/plugins/Mine/Mine.dll", "BepInEx/plugins/Mine/readme.txt"},
		Others: []string{"BepInEx/plugins/Other/Other.dll"},
		List: func(dir string) []string {
			if dir == "BepInEx/config" {
				return []string{"com.me.mine.cfg", "com.other.thing.cfg", "com.other.lib.cfg", "BepInEx.cfg", "BepInEx.Preloader.cfg", "unknown.cfg"}
			}
			return nil
		},
		AttributeStrings: func(rel, namespace, name string) []string {
			read = append(read, rel)
			switch namespace + "." + name {
			case "BepInEx.BepInPlugin":
				return plugins[rel]
			case "BepInEx.BepInDependency":
				return deps[rel]
			}
			return nil
		},
	}
	got := New().AttributeLeftovers(&domain.Game{ID: "valheim"}, req)
	assert.Equal(t, []adapter.LeftoverClaim{{Path: "BepInEx/config/com.me.mine.cfg", Rule: "bepinex-plugin-config"}}, got)
	assert.Equal(t, []string{"BepInEx/plugins/Mine/Mine.dll"}, read, "only the mod's own plugin DLLs are read")
}

func TestStructuralDir(t *testing.T) {
	a, g := New(), &domain.Game{ID: "valheim", InstallPath: "/games/valheim", ModPath: "/games/valheim"}
	for _, root := range []adapter.DeployRoot{adapter.RootModPath, adapter.RootInstallPath} {
		for _, d := range []string{"", "BepInEx", "BepInEx/plugins", "bepinex/config", "BepInEx/patchers", "BepInEx/core"} {
			assert.True(t, a.StructuralDir(g, root, d), d)
		}
		assert.False(t, a.StructuralDir(g, root, "BepInEx/plugins/Mine"))
	}
	// The folders are the game folder's: a mod_path elsewhere names none.
	g.ModPath = "/games/valheim/elsewhere"
	assert.False(t, a.StructuralDir(g, adapter.RootModPath, "BepInEx/plugins"))
	assert.True(t, a.StructuralDir(g, adapter.RootInstallPath, "BepInEx/plugins"))
}
