package bepinex

import (
	"bytes"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/stretchr/testify/assert"
)

// #689: BepInEx names a plugin's config after its GUID, which the plugin's
// DLL carries as a string. A config whose name only one deployed DLL
// carries - this mod's - is this mod's; one several carry, or another
// mod's carries, is nobody's.
func TestAttributeLeftovers_ConfigNamedByExactlyOneDLL(t *testing.T) {
	dlls := map[string][]byte{
		"BepInEx/plugins/Mine/Mine.dll":   []byte("..com.me.mine..BepInEx..Shared.Lib.."),
		"BepInEx/plugins/Other/Other.dll": []byte("..com.other.thing..BepInEx..Shared.Lib.."),
	}
	req := adapter.LeftoverRequest{
		Mod:    []string{"BepInEx/plugins/Mine/Mine.dll", "BepInEx/plugins/Mine/readme.txt"},
		Others: []string{"BepInEx/plugins/Other/Other.dll"},
		List: func(dir string) []string {
			if dir == "BepInEx/config" {
				return []string{"com.me.mine.cfg", "com.other.thing.cfg", "BepInEx.cfg", "Shared.Lib.cfg", "unknown.cfg", "com.me.mine.txt"}
			}
			return nil
		},
		Contains: func(rel string, needle []byte) bool { return bytes.Contains(dlls[rel], needle) },
	}
	got := New().AttributeLeftovers(&domain.Game{ID: "valheim"}, req)
	assert.Equal(t, []adapter.LeftoverClaim{{Path: "BepInEx/config/com.me.mine.cfg", Rule: "bepinex-plugin-config"}}, got)
}

func TestStructuralDir(t *testing.T) {
	a, g := New(), &domain.Game{ID: "valheim"}
	for _, d := range []string{"", "BepInEx", "BepInEx/plugins", "bepinex/config", "BepInEx/patchers", "BepInEx/core"} {
		assert.True(t, a.StructuralDir(g, d), d)
	}
	assert.False(t, a.StructuralDir(g, "BepInEx/plugins/Mine"))
}
