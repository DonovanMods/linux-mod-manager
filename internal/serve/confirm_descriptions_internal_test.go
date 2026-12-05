package serve

// #686: every plan's Confirm says what the click does. confirmplan.js reads
// the words from descriptions.js's CONFIRM_DESCRIPTIONS by plan kind, so a
// kind registered here with no entry there would draw an undescribed
// Confirm - this holds the two lists together.

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// confirmDescriptionKey matches one CONFIRM_DESCRIPTIONS entry's key.
var confirmDescriptionKey = regexp.MustCompile(`(?m)^\s+([a-z_]+):\s`)

func TestEveryPlanKindDescribesItsConfirm(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("spa", "app", "descriptions.js"))
	require.NoError(t, err)
	src := string(data)
	start := regexp.MustCompile(`export const CONFIRM_DESCRIPTIONS = \{`).FindStringIndex(src)
	require.NotNil(t, start, "descriptions.js defines CONFIRM_DESCRIPTIONS")
	end := regexp.MustCompile(`(?m)^\};`).FindStringIndex(src[start[1]:])
	require.NotNil(t, end)
	var keys []string
	for _, m := range confirmDescriptionKey.FindAllStringSubmatch(src[start[1]:start[1]+end[0]], -1) {
		keys = append(keys, m[1])
	}
	require.NotEmpty(t, keys)
	for name := range planKinds {
		if name == fallbackKindName {
			continue // a test-only kind (plankind_fallback_test.go)
		}
		assert.True(t, slices.Contains(keys, name), "plan kind %q has no CONFIRM_DESCRIPTIONS entry in spa/app/descriptions.js", name)
	}
	for _, key := range keys {
		_, ok := planKinds[key]
		assert.True(t, ok, "CONFIRM_DESCRIPTIONS describes %q, which is no plan kind", key)
	}
}
