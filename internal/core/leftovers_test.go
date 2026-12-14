package core_test

// #689: attribution - which files lmm did not deploy are an installed mod's
// own. A directory's deploy-time baseline decides in a directory only that
// mod deploys into; an adapter's naming convention may claim one in a
// shared directory; everything else is never attributed.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/bethesda"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// leftoverGame deploys mod a (and b, when bFiles is non-nil) into a fresh
// game with the given link method.
func leftoverGame(t *testing.T, method domain.LinkMethod, aFiles, bFiles map[string][]byte) (*core.Service, *domain.Game) {
	t.Helper()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: method, LinkMethodExplicit: true}
	require.NoError(t, svc.SaveGame(context.Background(), game))
	deployMods(t, svc, game, aFiles, bFiles)
	return svc, game
}

func deployMods(t *testing.T, svc *core.Service, game *domain.Game, aFiles, bFiles map[string][]byte) {
	t.Helper()
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, aFiles)
	seedProfileWithMod(t, svc, game.ID, "default", "src", "a", "1.0")
	if bFiles != nil {
		seedNamedInstalledMod(t, svc, game, "src", "b", "B", "1.0", true, bFiles)
		seedProfileWithMod(t, svc, game.ID, "default", "src", "b", "1.0")
	}
	_, err := svc.DeployProfile(context.Background(), game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
}

func leftoverPaths(t *testing.T, svc *core.Service, game *domain.Game, modID string) (map[string]string, *core.LeftoverReport) {
	t.Helper()
	report, err := svc.AttributeLeftovers(context.Background(), game, "default", "src", modID)
	require.NoError(t, err)
	out := map[string]string{}
	for _, f := range report.Files {
		out[f.String()] = f.Reason
	}
	return out, report
}

func TestAttributeLeftovers_ANewFileInAnExclusiveDirectoryIsTheMods(t *testing.T) {
	for _, method := range []domain.LinkMethod{domain.LinkSymlink, domain.LinkHardlink, domain.LinkCopy} {
		t.Run(method.String(), func(t *testing.T) {
			svc := newFlowsTestService(t)
			game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: method, LinkMethodExplicit: true}
			require.NoError(t, svc.SaveGame(context.Background(), game))
			writeStock(t, filepath.Join(game.ModPath, "MyMod", "stock.txt"), "the game shipped this")
			deployMods(t, svc, game, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
			writeStock(t, filepath.Join(game.ModPath, "MyMod", "settings.ini"), "made at runtime")

			got, report := leftoverPaths(t, svc, game, "a")
			assert.Equal(t, map[string]string{"MyMod/settings.ini": core.LeftoverByBaseline}, got,
				"the stock file and the deployed file are never the mod's leftovers")
			assert.Empty(t, report.Note, "every directory is tracked")
			require.Len(t, report.Files, 1)
			assert.Equal(t, int64(len("made at runtime")), report.Files[0].Size)
		})
	}
}

func TestAttributeLeftovers_ANewSubdirectoryGoesWhole(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "cache", "one.bin"), "1")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "cache", "deep", "two.bin"), "2")
	require.NoError(t, os.Symlink("/etc/hostname", filepath.Join(game.ModPath, "MyMod", "cache", "link")))

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{
		"MyMod/cache/one.bin":      core.LeftoverByBaseline,
		"MyMod/cache/deep/two.bin": core.LeftoverByBaseline,
	}, got, "a link lmm did not make is never moved")
}

func TestAttributeLeftovers_ASharedDirectoryIsNobodys(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink,
		map[string][]byte{"Shared/a.esp": []byte("A")},
		map[string][]byte{"Shared/b.esp": []byte("B")})
	writeStock(t, filepath.Join(game.ModPath, "Shared", "who-made-this.ini"), "?")

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got)
}

func TestAttributeLeftovers_ADeployRootIsNeverAttributedInto(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"a.esp": []byte("A")}, nil)
	writeStock(t, filepath.Join(game.ModPath, "new.ini"), "x")
	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got)
}

func TestAttributeLeftovers_SavesAreNeverAttributed(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "quick.ess"), "save")
	writeStock(t, filepath.Join(game.ModPath, "MyMod", "Saves", "slot1.dat"), "save")
	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got)
}

func TestAttributeLeftovers_NoBaselineMeansTheStatementAndNothing(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	dir := filepath.Join(game.ModPath, "MyMod")
	require.NoError(t, svc.ForgetDirBaselinesForTest(context.Background(), "g1", dir))
	writeStock(t, filepath.Join(dir, "settings.ini"), "x")

	got, report := leftoverPaths(t, svc, game, "a")
	assert.Empty(t, got)
	require.NotNil(t, report.TrackingSince)
	assert.Contains(t, report.Note, "lmm started tracking files this mod creates on ")
	assert.Contains(t, report.Note, "cannot be identified and are left in place")
}

func TestAttributeLeftovers_ALateBaselineKeepsWhatWasAlreadyThere(t *testing.T) {
	ctx := context.Background()
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	dir := filepath.Join(game.ModPath, "MyMod")
	require.NoError(t, svc.ForgetDirBaselinesForTest(ctx, "g1", dir))
	writeStock(t, filepath.Join(dir, "before-tracking.ini"), "old")
	// The first deploy after the upgrade takes a late baseline.
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	writeStock(t, filepath.Join(dir, "after-tracking.ini"), "new")

	got, report := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{"MyMod/after-tracking.ini": core.LeftoverByBaseline}, got)
	require.NotNil(t, report.TrackingSince)
	assert.NotEmpty(t, report.Note)
}

func TestAttributeLeftovers_GameRootDeploys(t *testing.T) {
	svc := newFlowsTestService(t)
	game := newRootGame(t, svc, domain.LinkSymlink)
	seedNamedInstalledMod(t, svc, game, "src", "enb", "ENB", "1.0", true, enbFiles)
	seedProfileWithMod(t, svc, "g1", "default", "src", "enb", "1.0")
	writeStock(t, filepath.Join(game.InstallPath, "enbseries", "stock.fx"), "stock")
	_, err := svc.DeployProfile(context.Background(), game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	writeStock(t, filepath.Join(game.InstallPath, "enbseries", "enblocal.ini"), "made")
	writeStock(t, filepath.Join(game.InstallPath, "new-in-root.log"), "root")

	report, err := svc.AttributeLeftovers(context.Background(), game, "default", "src", "enb")
	require.NoError(t, err)
	require.Len(t, report.Files, 1)
	assert.Equal(t, domain.RootInstallPath, report.Files[0].Root)
	assert.Equal(t, "enbseries/enblocal.ini", report.Files[0].Path)
}

// An adapter's naming convention claims a leftover in a shared, structural
// folder - but never one the folder held before lmm deployed there.
func TestAttributeLeftovers_AdapterConventionsInSharedFolders(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	svc.RegisterAdapter(bethesda.New())
	install := t.TempDir()
	game := &domain.Game{ID: "skyrim-se", Name: "Skyrim", InstallPath: install, ModPath: filepath.Join(install, "Data"),
		LinkMethod: domain.LinkSymlink, LinkMethodExplicit: true, Adapter: "bethesda"}
	require.NoError(t, svc.SaveGame(ctx, game))
	plugins := filepath.Join(game.ModPath, "SKSE", "Plugins")
	writeStock(t, filepath.Join(plugins, "Old.ini"), "there before lmm")
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, map[string][]byte{
		"SKSE/Plugins/Tweaks.dll": []byte("dll"), "SKSE/Plugins/Old.dll": []byte("dll"),
	})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "a", "1.0")
	seedNamedInstalledMod(t, svc, game, "src", "b", "B", "1.0", true, map[string][]byte{"SKSE/Plugins/Other.dll": []byte("dll")})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "b", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	writeStock(t, filepath.Join(plugins, "Tweaks.ini"), "made")
	writeStock(t, filepath.Join(plugins, "Tweaks", "data.json"), "made")
	writeStock(t, filepath.Join(plugins, "Other.ini"), "b's")
	writeStock(t, filepath.Join(plugins, "Unclaimed.log"), "?")

	got, _ := leftoverPaths(t, svc, game, "a")
	assert.Equal(t, map[string]string{
		"SKSE/Plugins/Tweaks.ini":       core.LeftoverByAdapter("bethesda"),
		"SKSE/Plugins/Tweaks/data.json": core.LeftoverByAdapter("bethesda"),
	}, got, "Old.ini is in the baseline; Other.ini is b's; Unclaimed.log is nobody's")
}

func TestAttributeLeftovers_ADisabledOrUnknownModHasNone(t *testing.T) {
	svc, game := leftoverGame(t, domain.LinkSymlink, map[string][]byte{"MyMod/a.esp": []byte("A")}, nil)
	got, report := leftoverPaths(t, svc, game, "nope")
	assert.Empty(t, got)
	assert.NotNil(t, report.Files)
	assert.Empty(t, report.Note)
}
