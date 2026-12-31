package core_test

// The baseline-forgetting ratchet (#689 review B3): a directory lmm removes
// must lose its deploy-time baseline, or a later attribution reads a stale
// one. Every removal of a directory an emptied deploy left goes through
// dir_baseline.go's removeEmptyDirs, which forgets; a direct
// linker.CleanupEmptyDirs anywhere else in package core fails here unless
// it is listed below with why no baseline can name what it removes.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cleanupEmptyDirsExempt are the non-test files allowed a direct
// linker.CleanupEmptyDirs, each with why.
var cleanupEmptyDirsExempt = map[string]string{
	"dir_baseline.go":   "removeEmptyDirs itself: it forgets what it removes",
	"adapter_layout.go": "the extraction staging tree, which is never deployed into and so never baselined",
}

func TestDirectoryRemovalsForgetTheirBaselines(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	var offenders []string
	used := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		if !strings.Contains(string(src), "linker.CleanupEmptyDirs(") && !strings.Contains(string(src), "linker.CleanupEmptyDirsExcept(") {
			continue
		}
		if _, ok := cleanupEmptyDirsExempt[f]; ok {
			used[f] = true
			continue
		}
		offenders = append(offenders, f)
	}
	sort.Strings(offenders)
	assert.Empty(t, offenders, "a direct linker.CleanupEmptyDirs: call removeEmptyDirs, which forgets the removed directories' baselines")
	for f := range cleanupEmptyDirsExempt {
		assert.True(t, used[f], "cleanupEmptyDirsExempt lists %s, which no longer calls linker.CleanupEmptyDirs: drop it", f)
	}
}
