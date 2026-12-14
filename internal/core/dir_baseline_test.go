package core_test

// #689: the deploy-time baseline. A deploy records, before it writes, the
// names each directory it deploys into already held; a later deploy never
// extends it; a removal that takes the directory away drops it.

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeStock(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func TestBaseline_FirstDeployRecordsWhatWasThere(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	writeStock(t, filepath.Join(game.ModPath, "Shared", "stock.txt"), "game's")
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, map[string][]byte{
		"Shared/a.esp":     []byte("A"),
		"New/Deeper/a.dll": []byte("DLL"),
		"top.esp":          []byte("TOP"),
	})
	seedProfileWithMod(t, svc, "g1", "default", "src", "a", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)

	shared, err := svc.DirBaselineForTest(ctx, "g1", filepath.Join(game.ModPath, "Shared"))
	require.NoError(t, err)
	require.NotNil(t, shared)
	assert.Equal(t, []string{"stock.txt"}, shared.Names, "taken before the mod's file went in")
	assert.False(t, shared.Late)
	assert.False(t, shared.Created)
	assert.Empty(t, shared.CreatorModID, "lmm made no stock directory")

	for _, dir := range []string{"New", "New/Deeper"} {
		b, err := svc.DirBaselineForTest(ctx, "g1", filepath.Join(game.ModPath, filepath.FromSlash(dir)))
		require.NoError(t, err)
		require.NotNil(t, b, dir)
		assert.True(t, b.Created, "%s: lmm made it", dir)
		assert.Empty(t, b.Names, dir)
		assert.Equal(t, "src", b.CreatorSourceID, dir)
		assert.Equal(t, "a", b.CreatorModID, "%s: made for a", dir)
	}

	root, err := svc.DirBaselineForTest(ctx, "g1", game.ModPath)
	require.NoError(t, err)
	assert.Nil(t, root, "a deploy root is never baselined")
}

func TestBaseline_ALaterDeployDoesNotExtendIt(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, map[string][]byte{"Shared/a.esp": []byte("A")})
	seedProfileWithMod(t, svc, "g1", "default", "src", "a", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)

	writeStock(t, filepath.Join(game.ModPath, "Shared", "made-at-runtime.ini"), "x")
	seedNamedInstalledMod(t, svc, game, "src", "b", "B", "1.0", true, map[string][]byte{"Shared/b.esp": []byte("B")})
	seedProfileWithMod(t, svc, "g1", "default", "src", "b", "1.0")
	_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)

	b, err := svc.DirBaselineForTest(ctx, "g1", filepath.Join(game.ModPath, "Shared"))
	require.NoError(t, err)
	require.NotNil(t, b)
	assert.True(t, b.Created)
	assert.Empty(t, b.Names, "what appeared after the first deploy is never stock")
}

func TestBaseline_ADirectoryDeployedIntoBeforeGetsALateOne(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, map[string][]byte{"Mod/a.esp": []byte("A")})
	seedProfileWithMod(t, svc, "g1", "default", "src", "a", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	dir := filepath.Join(game.ModPath, "Mod")
	// As a game deployed by an lmm before baselines: no record, and a
	// leftover the mod made since.
	require.NoError(t, svc.ForgetDirBaselinesForTest(ctx, "g1", dir))
	writeStock(t, filepath.Join(dir, "old-leftover.ini"), "x")

	// The first deploy into it after the upgrade - here another mod's.
	seedNamedInstalledMod(t, svc, game, "src", "b", "B", "1.0", true, map[string][]byte{"Mod/b.esp": []byte("B")})
	seedProfileWithMod(t, svc, "g1", "default", "src", "b", "1.0")
	_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	b, err := svc.DirBaselineForTest(ctx, "g1", dir)
	require.NoError(t, err)
	require.NotNil(t, b)
	assert.True(t, b.Late, "the mod's own file was already recorded there")
	assert.Contains(t, b.Names, "old-leftover.ini", "a late baseline keeps the leftovers already there")
}

func TestBaseline_RemovingTheDirectoryDropsIt(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkSymlink}
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, map[string][]byte{"Mod/a.esp": []byte("A")})
	seedProfileWithMod(t, svc, "g1", "default", "src", "a", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	dir := filepath.Join(game.ModPath, "Mod")

	_, err = svc.UninstallMod(ctx, game, "default", "src", "a", core.UninstallOptions{})
	require.NoError(t, err)
	assert.NoDirExists(t, dir)
	b, err := svc.DirBaselineForTest(ctx, "g1", dir)
	require.NoError(t, err)
	assert.Nil(t, b, "the directory went, and its baseline with it")
}

func TestBaseline_ADirectoryMadeAgainOutsideLmmIsBaselinedAgain(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkCopy}
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, map[string][]byte{"Mod/a.esp": []byte("A")})
	seedProfileWithMod(t, svc, "g1", "default", "src", "a", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	dir := filepath.Join(game.ModPath, "Mod")

	// Removed by hand (lmm's baseline stays) and made again, with a file of
	// the game's. Whether the new directory gets the old inode number is
	// the filesystem's choice (ext4 reuses it at once), so the identity is
	// injected: the directory made again is another one.
	require.NoError(t, os.RemoveAll(dir))
	writeStock(t, filepath.Join(dir, "verified.txt"), "steam put this back")
	restore := core.SetDirIdentityForTest(func(info fs.FileInfo) (uint64, uint64) {
		dev, ino := core.DirIdentityForTest(info)
		if info.Name() == "Mod" {
			ino += 1 << 40
		}
		return dev, ino
	})
	defer restore()

	_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	b, err := svc.DirBaselineForTest(ctx, "g1", dir)
	require.NoError(t, err)
	require.NotNil(t, b)
	assert.Contains(t, b.Names, "verified.txt", "another directory's baseline is never used")
	assert.False(t, b.Created)
}

// TestBaseline_APurgeDropsTheBaselinesOfWhatItEmptied (#689 review B7): a
// purge leaves no deployment of the game in a directory - a stock one, or
// one lmm created that a leftover keeps - so lmm no longer holds a
// baseline for it. The next deploy takes a new one.
func TestBaseline_APurgeDropsTheBaselinesOfWhatItEmptied(t *testing.T) {
	ctx := context.Background()
	svc := newFlowsTestService(t)
	game := &domain.Game{ID: "g1", Name: "Game", ModPath: t.TempDir(), LinkMethod: domain.LinkCopy}
	writeStock(t, filepath.Join(game.ModPath, "Shared", "stock.txt"), "the game's")
	seedNamedInstalledMod(t, svc, game, "src", "a", "A", "1.0", true, map[string][]byte{
		"Shared/a.esp": []byte("A"),
		"Mod/a.esp":    []byte("A"),
	})
	seedProfileWithMod(t, svc, "g1", "default", "src", "a", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	paths, err := svc.DirBaselinePathsForTest(ctx, "g1")
	require.NoError(t, err)
	require.Len(t, paths, 2)
	writeStock(t, filepath.Join(game.ModPath, "Mod", "settings.ini"), "the mod wrote this")

	mods, err := svc.GetInstalledMods(ctx, "g1", "default")
	require.NoError(t, err)
	_, err = svc.PurgeProfile(ctx, game, "default", mods, core.PurgeOptions{}, nil)
	require.NoError(t, err)
	require.DirExists(t, filepath.Join(game.ModPath, "Shared"))
	require.DirExists(t, filepath.Join(game.ModPath, "Mod"), "the leftover keeps it")
	paths, err = svc.DirBaselinePathsForTest(ctx, "g1")
	require.NoError(t, err)
	assert.Empty(t, paths, "nothing of the game's is deployed under either")
}
