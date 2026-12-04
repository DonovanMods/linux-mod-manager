package core_test

// #683 review: a restore writes only inside the folder each file belongs
// to - never through a folder that is a link out of it (a developer's
// checkout linked into AddOns) - deploys with the method a deploy would
// use, and refuses, having written nothing, when a file it needs from the
// cache is gone.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// linkOut moves dir out of where it is, to a directory elsewhere, and puts
// a link to it in its place - a developer's checkout linked into the game.
// It returns where the folder now really is.
func linkOut(t *testing.T, dir string) string {
	t.Helper()
	elsewhere := filepath.Join(t.TempDir(), "checkout")
	require.NoError(t, os.Rename(dir, elsewhere))
	require.NoError(t, os.Symlink(elsewhere, dir))
	return elsewhere
}

func skippedPaths(plan *core.RestoreReplacedPlan) map[string]string {
	out := map[string]string{}
	for _, s := range plan.Skipped {
		out[s.String()] = s.Reason
	}
	return out
}

func TestRestoreReplaced_SkipsAFileWhoseFolderLinksOutOfTheModFolder(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "DEV K")
	checkout := linkOut(t, filepath.Dir(f.kPath()))

	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	assert.False(t, plan.HasWork(), "nothing is written through the link: %+v", plan.Restore)
	assert.Contains(t, skippedPaths(plan)["Data/k.esp"], "link")
	assert.Equal(t, "DEV K", readLive(t, filepath.Join(checkout, "k.esp")))
}

func TestRestoreReplaced_ApplyRefusesAFolderLinkedOutAfterThePlan(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "DEV K")
	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	require.True(t, plan.HasWork())

	// The same file, moved with its folder: its own state is unchanged.
	checkout := linkOut(t, filepath.Dir(f.kPath()))

	_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, plan, nil)
	require.Error(t, err)
	assert.True(t, errors.Is(err, core.ErrStalePlan), "%v", err)
	assert.Equal(t, "DEV K", readLive(t, filepath.Join(checkout, "k.esp")), "the checkout's file is not removed")
	_, err = os.Lstat(filepath.Join(checkout, "k2.esp"))
	require.NoError(t, err)
	assert.False(t, isLink(t, filepath.Join(checkout, "k.esp")), "no cache link is written into the checkout")
}

func TestRestoreReplaced_GameRootFolderLinkedOutIsNeverWritten(t *testing.T) {
	ctx := context.Background()
	svc, _ := newOriginalsService(t)
	game := newRootGame(t, svc, domain.LinkSymlink)
	seedNamedInstalledMod(t, svc, game, "src", "enb", "ENB", "1.0", true, enbFiles)
	seedProfileWithMod(t, svc, "g1", "default", "src", "enb", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	shader := filepath.Join(game.InstallPath, "enbseries", "effect.fx")
	replaceWithFile(t, shader, "MY SHADER")

	plan, err := svc.PlanRestoreReplaced(ctx, game, "default", "src", "enb")
	require.NoError(t, err)
	require.Equal(t, []string{"enbseries/effect.fx"}, pathsOf(plan.Restore))
	checkout := linkOut(t, filepath.Dir(shader))
	_, err = svc.ApplyRestoreReplaced(ctx, game, plan, nil)
	require.Error(t, err)
	assert.Equal(t, "MY SHADER", readLive(t, filepath.Join(checkout, "effect.fx")))

	plan, err = svc.PlanRestoreReplaced(ctx, game, "default", "src", "enb")
	require.NoError(t, err)
	assert.False(t, plan.HasWork())
	assert.Contains(t, skippedPaths(plan)["<game root>/enbseries/effect.fx"], "link")
}

func TestRestoreReplaced_PrefixFolderLinkedOutIsNeverWritten(t *testing.T) {
	ctx := context.Background()
	svc, _ := newOriginalsService(t)
	prefix := newPrefixDir(t)
	game := newBG3Game(t, svc, domain.LinkSymlink, prefix)
	seedNamedInstalledMod(t, svc, game, "src", "pak", "MyMod", "1.0", true, bg3PakMod)
	seedProfileWithMod(t, svc, "bg3", "default", "src", "pak", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	pak := filepath.Join(modsDir(prefix), "MyMod.pak")
	replaceWithFile(t, pak, "MY PAK")

	plan, err := svc.PlanRestoreReplaced(ctx, game, "default", "src", "pak")
	require.NoError(t, err)
	require.Len(t, plan.Restore, 1)
	checkout := linkOut(t, modsDir(prefix))
	_, err = svc.ApplyRestoreReplaced(ctx, game, plan, nil)
	require.Error(t, err)
	assert.Equal(t, "MY PAK", readLive(t, filepath.Join(checkout, "MyMod.pak")))

	plan, err = svc.PlanRestoreReplaced(ctx, game, "default", "src", "pak")
	require.NoError(t, err)
	assert.False(t, plan.HasWork())
	require.Len(t, plan.Skipped, 1)
	assert.Contains(t, plan.Skipped[0].Reason, "link")
}

// A restore inside the game root and the prefix, with nothing linked out,
// puts the mod's files back.
func TestRestoreReplaced_GameRootAndPrefixFilesAreRestored(t *testing.T) {
	ctx := context.Background()
	svc, _ := newOriginalsService(t)
	game := newRootGame(t, svc, domain.LinkSymlink)
	seedNamedInstalledMod(t, svc, game, "src", "enb", "ENB", "1.0", true, enbFiles)
	seedProfileWithMod(t, svc, "g1", "default", "src", "enb", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	shader := filepath.Join(game.InstallPath, "enbseries", "effect.fx")
	replaceWithFile(t, shader, "MY SHADER")
	plan, err := svc.PlanRestoreReplaced(ctx, game, "default", "src", "enb")
	require.NoError(t, err)
	_, err = svc.ApplyRestoreReplaced(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, "shader", readLive(t, shader))

	svc2, _ := newOriginalsService(t)
	prefix := newPrefixDir(t)
	bg3 := newBG3Game(t, svc2, domain.LinkSymlink, prefix)
	seedNamedInstalledMod(t, svc2, bg3, "src", "pak", "MyMod", "1.0", true, bg3PakMod)
	seedProfileWithMod(t, svc2, "bg3", "default", "src", "pak", "1.0")
	_, err = svc2.DeployProfile(ctx, bg3, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	pak := filepath.Join(modsDir(prefix), "MyMod.pak")
	replaceWithFile(t, pak, "MY PAK")
	plan, err = svc2.PlanRestoreReplaced(ctx, bg3, "default", "src", "pak")
	require.NoError(t, err)
	_, err = svc2.ApplyRestoreReplaced(ctx, bg3, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, "the mod's pak", readLive(t, pak))
}

// A cached file gone after the plan: nothing is overwritten, not even the
// files whose cached copy is still there.
func TestRestoreReplaced_AMissingCacheFileWritesNothing(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")
	replaceWithFile(t, f.k2Path(), "UPDATER K2")
	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	require.Len(t, plan.Restore, 2)

	key := cache.Key{GameID: f.game.ID, SourceID: "local", ModID: "k", Version: "unknown"}
	require.NoError(t, os.Remove(f.svc.GetGameCache(f.game).GetFilePath(key, "Data/k2.esp")))

	_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, plan, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nothing was overwritten")
	assert.Equal(t, "UPDATER K", readLive(t, f.kPath()), "refused before the first write")
	assert.Equal(t, "UPDATER K2", readLive(t, f.k2Path()))
}

// The method a deploy would use now - the game's, after it changed - not
// the one the mod was last deployed with.
func TestRestoreReplaced_UsesTheEffectiveLinkMethod(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")
	f.game.LinkMethod = domain.LinkCopy
	f.game.LinkMethodExplicit = true
	require.NoError(t, f.svc.SaveGame(ctx, f.game))

	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, plan, nil)
	require.NoError(t, err)
	assert.False(t, isLink(t, f.kPath()), "deployed as a copy, as a deploy now would")
	assert.Equal(t, "mod k", readLive(t, f.kPath()))
}

func TestRestoreReplaced_SkipsADirectoryAndAFileTheModNoLongerShips(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	// k.esp: a directory where lmm's link was.
	require.NoError(t, os.Remove(f.kPath()))
	require.NoError(t, os.MkdirAll(filepath.Join(f.kPath(), "inside"), 0o755))
	// k2.esp: replaced, and gone from the installed version's files.
	replaceWithFile(t, f.k2Path(), "UPDATER K2")
	key := cache.Key{GameID: f.game.ID, SourceID: "local", ModID: "k", Version: "unknown"}
	require.NoError(t, os.Remove(f.svc.GetGameCache(f.game).GetFilePath(key, "Data/k2.esp")))

	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	skipped := skippedPaths(plan)
	assert.False(t, plan.HasWork(), "%+v", plan.Restore)
	assert.Contains(t, skipped["Data/k2.esp"], "no longer ships it")
	if reason, ok := skipped["Data/k.esp"]; ok {
		assert.Contains(t, reason, "directory")
	}
	_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, plan, nil)
	require.NoError(t, err)
	info, err := os.Stat(f.kPath())
	require.NoError(t, err)
	assert.True(t, info.IsDir(), "a directory is never removed")
	assert.Equal(t, "UPDATER K2", readLive(t, f.k2Path()))
}

// A copy edited after the plan at the same size, its mtime put back: only
// its content tells, and the restore refuses.
func TestRestoreReplaced_ASameSizeEditWithItsMtimePutBackIsStale(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkCopy)
	replaceWithFile(t, f.kPath(), "UPDATER K")
	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	require.True(t, plan.HasWork())

	info, err := os.Stat(f.kPath())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.kPath(), []byte("UPDATER Q"), 0o644)) // same 9 bytes
	require.NoError(t, os.Chtimes(f.kPath(), time.Now(), info.ModTime()))

	_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, plan, nil)
	require.Error(t, err)
	assert.True(t, errors.Is(err, core.ErrStalePlan), "%v", err)
	assert.Equal(t, "UPDATER Q", readLive(t, f.kPath()))
}

// The same, where the inode change time cannot be trusted: the content
// hash decides.
func TestRestoreReplaced_ASameSizeEditIsStaleWhereCtimeIsUntrusted(t *testing.T) {
	defer core.SetChangeTimeUntrustedForTest()()
	TestRestoreReplaced_ASameSizeEditWithItsMtimePutBackIsStale(t)
}

// A plan where the inode change time cannot be trusted takes a copy whose
// size and mtime are what lmm recorded as lmm's, without hashing it - an
// estimate; the apply's own judgement still hashes, keeps the edit, and
// says so.
func TestReplacedFiles_PlanEstimatesBySizeAndMtimeWhereCtimeIsUntrusted(t *testing.T) {
	ctx := context.Background()
	defer core.SetChangeTimeUntrustedForTest()()
	f := ledgerState(t, domain.LinkCopy)
	replaceWithFile(t, f.k2Path(), "UPDATER K2")
	info, err := os.Stat(f.kPath())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.kPath(), []byte("USER!"), 0o644)) // "mod k" is 5 bytes
	require.NoError(t, os.Chtimes(f.kPath(), info.ModTime(), info.ModTime()))

	plan, err := f.svc.PlanDeploy(ctx, f.game, "default", core.DeployOptions{})
	require.NoError(t, err)
	require.Len(t, plan.ReplacedFiles, 1)
	assert.Equal(t, []string{"Data/k2.esp"}, pathsOf(plan.ReplacedFiles[0].Paths),
		"the plan estimates: k.esp's size and mtime are what lmm recorded")

	// A restore hashes: it lists the edited copy too.
	restore, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	assert.Equal(t, []string{"Data/k.esp", "Data/k2.esp"}, pathsOf(restore.Restore))
}

// A file another game on the same mod directory records is never listed:
// it may be that game's own, and a restore must never overwrite it.
func TestRestoreReplaced_NeverListsAFileAnotherGameRecords(t *testing.T) {
	ctx := context.Background()
	sky, _, live := bothActiveState(t, domain.LinkSymlink)
	replaceWithFile(t, live, "SKY2'S UPDATER")
	replaceWithFile(t, filepath.Join(sky.game.ModPath, "Data", "k.esp"), "SKY'S UPDATER")

	plan, err := sky.svc.PlanRestoreReplaced(ctx, sky.game, "default", "local", "k")
	require.NoError(t, err)
	assert.Equal(t, []string{"Data/k.esp"}, pathsOf(plan.Restore), "only sky's own file")
	_, err = sky.svc.ApplyRestoreReplaced(ctx, sky.game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, "SKY2'S UPDATER", readLive(t, live))
}

// linkWithin moves dir to a sibling inside the same root and puts a link
// to it in its place: a folder that is a link, but one staying inside the
// root. It returns where the folder now really is.
func linkWithin(t *testing.T, dir string) string {
	t.Helper()
	real := filepath.Join(filepath.Dir(dir), "real-"+filepath.Base(dir))
	require.NoError(t, os.Rename(dir, real))
	require.NoError(t, os.Symlink(real, dir))
	return real
}

// #683 re-review: beneath the game root and the prefix, a deploy never
// follows a folder that is a link at all, even one staying inside the root
// (rootLinker's strict rule) - so a restore must not list such a file:
// its apply would remove the user's file and then fail to place the mod's.
func TestRestoreReplaced_GameRootFolderLinkedWithinTheRootIsSkipped(t *testing.T) {
	ctx := context.Background()
	svc, _ := newOriginalsService(t)
	game := newRootGame(t, svc, domain.LinkSymlink)
	seedNamedInstalledMod(t, svc, game, "src", "enb", "ENB", "1.0", true, enbFiles)
	seedProfileWithMod(t, svc, "g1", "default", "src", "enb", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	shader := filepath.Join(game.InstallPath, "enbseries", "effect.fx")
	replaceWithFile(t, shader, "MY SHADER")
	real := linkWithin(t, filepath.Dir(shader))

	plan, err := svc.PlanRestoreReplaced(ctx, game, "default", "src", "enb")
	require.NoError(t, err)
	assert.False(t, plan.HasWork(), "%+v", plan.Restore)
	assert.Contains(t, skippedPaths(plan)["<game root>/enbseries/effect.fx"], "link")
	_, err = svc.ApplyRestoreReplaced(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, "MY SHADER", readLive(t, filepath.Join(real, "effect.fx")), "the user's file stays")
}

func TestRestoreReplaced_PrefixFolderLinkedWithinTheRootIsSkipped(t *testing.T) {
	ctx := context.Background()
	svc, _ := newOriginalsService(t)
	prefix := newPrefixDir(t)
	game := newBG3Game(t, svc, domain.LinkSymlink, prefix)
	seedNamedInstalledMod(t, svc, game, "src", "pak", "MyMod", "1.0", true, bg3PakMod)
	seedProfileWithMod(t, svc, "bg3", "default", "src", "pak", "1.0")
	_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	pak := filepath.Join(modsDir(prefix), "MyMod.pak")
	replaceWithFile(t, pak, "MY PAK")
	real := linkWithin(t, modsDir(prefix))

	plan, err := svc.PlanRestoreReplaced(ctx, game, "default", "src", "pak")
	require.NoError(t, err)
	assert.False(t, plan.HasWork(), "%+v", plan.Restore)
	require.Len(t, plan.Skipped, 1)
	assert.Contains(t, plan.Skipped[0].Reason, "link")
	_, err = svc.ApplyRestoreReplaced(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, "MY PAK", readLive(t, filepath.Join(real, "MyMod.pak")), "the user's file stays")
}

// Under the mod path a folder that is a link staying inside it is followed,
// as a deploy follows it: the file goes back where the link leads.
func TestRestoreReplaced_ModPathFolderLinkedWithinTheRootIsRestored(t *testing.T) {
	ctx := context.Background()
	f := ledgerState(t, domain.LinkSymlink)
	replaceWithFile(t, f.kPath(), "UPDATER K")
	real := linkWithin(t, filepath.Dir(f.kPath()))

	plan, err := f.svc.PlanRestoreReplaced(ctx, f.game, "default", "local", "k")
	require.NoError(t, err)
	require.Equal(t, []string{"Data/k.esp"}, pathsOf(plan.Restore))
	_, err = f.svc.ApplyRestoreReplaced(ctx, f.game, plan, nil)
	require.NoError(t, err)
	assert.True(t, isLink(t, filepath.Join(real, "k.esp")))
	assert.Equal(t, "mod k", readLive(t, filepath.Join(real, "k.esp")))
}
