package bethesda

import (
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/stretchr/testify/assert"
)

// dirs is a fake directory listing for LeftoverRequest.List.
type dirs map[string][]string

func (d dirs) list(dir string) []string { return d[dir] }

func claimsOf(mod []string, listing dirs) map[string]string {
	got := New().AttributeLeftovers(&domain.Game{ID: "skyrim-se"}, adapter.LeftoverRequest{Mod: mod, List: listing.list})
	out := map[string]string{}
	for _, c := range got {
		out[c.Path] = c.Rule
	}
	return out
}

// #689: an SKSE plugin's settings, log and data folder beside its DLL are
// the plugin's, whatever case they are spelled in; another plugin's are not.
func TestAttributeLeftovers_ScriptExtenderPlugin(t *testing.T) {
	got := claimsOf([]string{"SKSE/Plugins/po3_Tweaks.dll", "po3_Tweaks.esp"}, dirs{
		"SKSE/Plugins": {"po3_Tweaks.dll", "po3_Tweaks.ini", "PO3_TWEAKS.log", "po3_Tweaks.toml", "po3_Tweaks.json", "po3_Tweaks", "po3_Tweaks.txt", "Other.ini", "po3_Tweaks_extra.ini"},
	})
	assert.Equal(t, map[string]string{
		"SKSE/Plugins/po3_Tweaks.ini":  "script-extender-plugin",
		"SKSE/Plugins/PO3_TWEAKS.log":  "script-extender-plugin",
		"SKSE/Plugins/po3_Tweaks.toml": "script-extender-plugin",
		"SKSE/Plugins/po3_Tweaks.json": "script-extender-plugin",
		"SKSE/Plugins/po3_Tweaks":      "script-extender-plugin",
	}, got, "the DLL itself is core's to skip: it is deployed")

	for _, se := range []string{"F4SE", "SFSE", "skse"} {
		got := claimsOf([]string{se + "/plugins/x.dll"}, dirs{se + "/plugins": {"x.ini"}})
		assert.Equal(t, map[string]string{se + "/plugins/x.ini": "script-extender-plugin"}, got, se)
	}
}

func TestAttributeLeftovers_MCMSettings(t *testing.T) {
	got := claimsOf([]string{"MCM/Config/MyMod/config.json", "MCM/Config/MyMod/settings.ini"}, dirs{
		"MCM/Settings": {"MyMod.ini", "OtherMod.ini", "MyMod.json"},
	})
	assert.Equal(t, map[string]string{"MCM/Settings/MyMod.ini": "mcm-settings"}, got)
}

func TestAttributeLeftovers_NothingForOtherFiles(t *testing.T) {
	assert.Empty(t, claimsOf([]string{"textures/a.dds", "Mod.esp", "SKSE/Plugins/readme.txt"}, dirs{
		"SKSE/Plugins": {"readme.ini"}, "MCM/Settings": {"Mod.ini"},
	}))
}

func TestStructuralDir(t *testing.T) {
	a, g := New(), &domain.Game{ID: "skyrim-se"}
	for _, d := range []string{"", "SKSE", "skse/plugins", "SKSE/Plugins", "F4SE/Plugins", "MCM", "MCM/Config", "MCM/Settings", "Scripts", "meshes", "Textures", "Interface", "Sound/Voice"} {
		assert.True(t, a.StructuralDir(g, adapter.RootModPath, d), d)
		assert.False(t, a.StructuralDir(g, adapter.RootInstallPath, d), "the folders are Data/'s, not the game root's: %s", d)
	}
	for _, d := range []string{"SKSE/Plugins/MyMod", "MCM/Config/MyMod", "meshes/mymod", "Scripts/Source/x"} {
		assert.False(t, a.StructuralDir(g, adapter.RootModPath, d), d)
	}
}
