package config_test

// #687 review: the pending_install mark is saved in place between `todo:`
// and `file_list:` (refKeys' order), round-trips, and clearing it restores
// the file byte for byte.

import (
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSaveProfile_PendingInstallIsInsertedBetweenTodoAndFileList(t *testing.T) {
	dir := t.TempDir()
	path := writeProfileFile(t, dir, "tg", "default", handEdited)
	save := func(change func(ref *domain.ModReference)) *domain.Profile {
		t.Helper()
		profile, err := config.LoadProfile(dir, "tg", "default")
		require.NoError(t, err)
		change(profile.FindRef("local", "beta"))
		require.NoError(t, config.SaveProfile(dir, profile))
		reloaded, err := config.LoadProfile(dir, "tg", "default")
		require.NoError(t, err)
		return reloaded
	}

	save(func(ref *domain.ModReference) {
		ref.Todo = &domain.CollectionTodo{Reason: domain.TodoDownloadFailed}
		ref.FileList = sampleFileList()
	})
	withBoth := readFile(t, path)
	reloaded := save(func(ref *domain.ModReference) { ref.PendingInstall = true })
	text := readFile(t, path)
	assert.True(t, reloaded.FindRef("local", "beta").PendingInstall, "the mark round-trips")
	assert.Equal(t, withBoth, strings.Replace(text, "    pending_install: true\n", "", 1), "only the mark's line is added")
	todo, mark, list := strings.Index(text, "    todo:"), strings.Index(text, "    pending_install: true"), strings.Index(text, "    file_list:")
	require.True(t, todo >= 0 && mark >= 0 && list >= 0, text)
	assert.Less(t, todo, mark, "after todo:")
	assert.Less(t, mark, list, "before file_list:")
	assert.Contains(t, text, "# My carefully curated profile\n", "the comments stay")

	reloaded = save(func(ref *domain.ModReference) { ref.PendingInstall = false })
	assert.False(t, reloaded.FindRef("local", "beta").PendingInstall)
	assert.Equal(t, withBoth, readFile(t, path), "clearing it removes exactly the line")
}
