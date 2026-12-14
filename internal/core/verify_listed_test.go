package core_test

// #687: verify reports a profile entry that is listed, switched on and not
// installed, with no reason to be waiting for an install - and leaves alone
// every entry that has one.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listedRows(result *core.VerifyResult) []core.VerifyFinding {
	var out []core.VerifyFinding
	for _, f := range result.Findings {
		if f.Status == core.VerifyStatusListedNotInstalled {
			out = append(out, f)
		}
	}
	return out
}

// TestVerify_ListedNotInstalled_ReportsTheOwnersStrayEntries rebuilds the
// owner's profile after the adopt (#687): two version-less CurseForge
// entries with no installed row, beside an installed mod.
func TestVerify_ListedNotInstalled_ReportsTheOwnersStrayEntries(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	seedNamedInstalledMod(t, svc, game, "src", "kept", "Kept Mod", "1.0", true, map[string][]byte{"kept.esp": []byte("x")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "kept", "1.0")
	seedProfileWithMod(t, svc, game.ID, "default", "curseforge", "1815567", "")
	seedProfileWithMod(t, svc, game.ID, "default", "curseforge", "26886", "")

	for _, fix := range []bool{false, true} {
		result, err := svc.VerifyForTest(ctx, game, "default", core.VerifyOptions{Fix: fix}, nil)
		require.NoError(t, err)
		rows := listedRows(result)
		require.Len(t, rows, 2, "fix=%t: %+v", fix, result.Findings)
		assert.Equal(t, "1815567", rows[0].ModID)
		assert.Equal(t, "26886", rows[1].ModID)
		for _, row := range rows {
			assert.Equal(t, "curseforge", row.SourceID)
			assert.Equal(t, "listed in the profile but not installed", row.Note)
			assert.False(t, row.Fixable, "removing the entry is never --fix's to decide")
			assert.Contains(t, row.FixableReason, "lmm install --id "+row.ModID+" --source curseforge --profile default --game g1")
			assert.Contains(t, row.FixableReason, "lmm profile remove-entry curseforge:"+row.ModID+" --profile default --game g1")
			assert.NotContains(t, row.FixableReason, "profile sync", "sync rewrites the whole profile")
		}
		assert.GreaterOrEqual(t, result.Warnings, 2)
	}

	p, err := svc.NewProfileManager().Get(ctx, game.ID, "default")
	require.NoError(t, err)
	assert.Len(t, p.Mods, 3, "--fix leaves the entries where they are")
}

// TestVerify_ListedNotInstalled_NamedFromAnotherProfile names the entry
// as the drift summary does, from another profile's row.
func TestVerify_ListedNotInstalled_NamedFromAnotherProfile(t *testing.T) {
	svc, game := newAdoptTestService(t)
	ctx := context.Background()
	_, err := svc.NewProfileManager().Create(ctx, game.ID, "other")
	require.NoError(t, err)
	require.NoError(t, svc.SaveInstalledMod(ctx, &domain.InstalledMod{
		Mod:         domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: game.ID},
		ProfileName: "other", Enabled: true,
	}))
	seedProfileWithMod(t, svc, game.ID, "default", "curseforge", "26886", "")

	result, err := svc.VerifyForTest(ctx, game, "default", core.VerifyOptions{}, nil)
	require.NoError(t, err)
	rows := listedRows(result)
	require.Len(t, rows, 1)
	assert.Equal(t, "TradeSkillMaster", rows[0].ModName)
}

func TestVerify_ListedNotInstalled_LeavesWaitingEntriesAlone(t *testing.T) {
	ctx := context.Background()
	waiting := map[string]domain.ModReference{
		"switched off":      {SourceID: "src", ModID: "off", Disabled: true},
		"a to-do":           {SourceID: "src", ModID: "todo", Todo: &domain.CollectionTodo{Reason: domain.TodoNotInstalled}},
		"pending":           {SourceID: "src", ModID: "pending", PendingInstall: true},
		"from a collection": {SourceID: "src", ModID: "fromcoll", FromCollection: true},
	}
	for name, ref := range waiting {
		t.Run(name, func(t *testing.T) {
			svc, game := newAdoptTestService(t)
			require.NoError(t, svc.NewProfileManager().AddMod(ctx, game.ID, "default", ref))
			result, err := svc.VerifyForTest(ctx, game, "default", core.VerifyOptions{}, nil)
			require.NoError(t, err)
			assert.Empty(t, listedRows(result))
		})
	}

	t.Run("a collection profile", func(t *testing.T) {
		svc, game := newAdoptTestService(t)
		seedProfileWithMod(t, svc, game.ID, "default", "src", "item", "1.0")
		p, err := svc.NewProfileManager().Get(ctx, game.ID, "default")
		require.NoError(t, err)
		p.Collection = &domain.CollectionInfo{ID: "c1", Version: 1}
		require.NoError(t, config.SaveProfile(svc.ConfigDir(), p))
		result, err := svc.VerifyForTest(ctx, game, "default", core.VerifyOptions{}, nil)
		require.NoError(t, err)
		assert.Empty(t, listedRows(result), "a collection's items are its to-do list and fill's (#660, #608)")
	})
}

// TestApplyImportNoInstall_MarksTheEntriesPending: `profile import
// --no-install` saves entries meant to wait for `profile apply`, so verify
// does not report them; the mark is this machine's record, never exported.
func TestApplyImportNoInstall_MarksTheEntriesPending(t *testing.T) {
	svc := newFlowsTestService(t)
	ctx := context.Background()
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	require.NoError(t, svc.SaveGame(ctx, game))
	mock := newMockSourceWithDownloads("src")
	defer mock.Close()
	svc.RegisterSource(mock)
	mock.AddMod("g1", &domain.Mod{ID: "mod1", SourceID: "src", Name: "Mod One", Version: "1.0", GameID: "g1"})

	data, err := config.ExportProfile(&domain.Profile{Name: "target", GameID: "g1", Mods: []domain.ModReference{{SourceID: "src", ModID: "mod1", Version: "1.0"}}})
	require.NoError(t, err)
	plan, err := svc.PlanImport(ctx, game, data)
	require.NoError(t, err)
	_, err = svc.ApplyImport(ctx, game, plan, core.ProfileImportOptions{NoInstall: true}, nil)
	require.NoError(t, err)

	saved, err := svc.NewProfileManager().Get(ctx, "g1", "target")
	require.NoError(t, err)
	require.Len(t, saved.Mods, 1)
	assert.True(t, saved.Mods[0].PendingInstall)
	raw, err := os.ReadFile(filepath.Join(svc.ConfigDir(), "games", "g1", "profiles", "target.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "pending_install: true")

	exported, err := svc.NewProfileManager().Export(ctx, "g1", "target")
	require.NoError(t, err)
	assert.NotContains(t, string(exported), "pending_install", "an export never carries this machine's record")
	doc, err := svc.ExportProfile(ctx, "g1", "target")
	require.NoError(t, err)
	for _, ref := range doc.Mods {
		assert.False(t, ref.PendingInstall)
	}

	result, err := svc.VerifyForTest(ctx, game, "target", core.VerifyOptions{}, nil)
	require.NoError(t, err)
	assert.Empty(t, listedRows(result))
}

// TestApplyImport_AnInstallClearsThePendingMark: the import marks what it
// has not installed, each install clears its mark, and a failed one keeps
// it - the entry still waits for `profile apply`.
func TestApplyImport_AnInstallClearsThePendingMark(t *testing.T) {
	svc := newFlowsTestService(t)
	ctx := context.Background()
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	mock := newMockSourceWithDownloads("src")
	defer mock.Close()
	svc.RegisterSource(mock)
	zipPath := createTestZip(t, t.TempDir(), map[string]string{"good.esp": "payload"})
	zipContent, err := os.ReadFile(zipPath)
	require.NoError(t, err)
	mock.AddDownload("1", zipContent)
	mock.AddMod("g1", &domain.Mod{ID: "good-mod", SourceID: "src", Name: "Good Mod", Version: "1.0", GameID: "g1"})

	data, err := config.ExportProfile(&domain.Profile{Name: "target", GameID: "g1", Mods: []domain.ModReference{
		{SourceID: "src", ModID: "bad-mod", Version: "1.0"},
		{SourceID: "src", ModID: "good-mod", Version: "1.0"},
	}})
	require.NoError(t, err)
	plan, err := svc.PlanImport(ctx, game, data)
	require.NoError(t, err)
	_, err = svc.ApplyImport(ctx, game, plan, core.ProfileImportOptions{Install: true}, nil)
	require.Error(t, err, "bad-mod fails")

	saved, err := svc.NewProfileManager().Get(ctx, "g1", "target")
	require.NoError(t, err)
	pending := map[string]bool{}
	for _, ref := range saved.Mods {
		pending[ref.ModID] = ref.PendingInstall
	}
	assert.Equal(t, map[string]bool{"bad-mod": true, "good-mod": false}, pending)
	raw, err := os.ReadFile(filepath.Join(svc.ConfigDir(), "games", "g1", "profiles", "target.yaml"))
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(raw), "pending_install"))
}
