// Package core: dir_baseline.go takes the deploy-time baseline (#689): when
// lmm deploys into a directory of a game's deployed tree for the first time,
// it records the names already there, BEFORE it writes anything. A name not
// in a directory's baseline appeared after lmm started deploying there, so
// it is not the game's own - which is what lets attribution
// (leftovers.go) tell a mod's leftover files from the game's.
//
// The rules (docs/plans/2026-12-14-fresh-install-design.md §1):
//
//   - The baseline covers the parent directory of every deployed file and
//     every directory between it and its deploy root, the root itself
//     excluded (a root is never attributed into, and a Data/ of ten
//     thousand entries is the one baseline not worth its rows). A
//     directory lmm creates on the way gets an empty baseline, marked
//     created.
//   - A baseline is taken once. A later deploy does not extend it: what
//     appears afterwards is not stock.
//   - A directory lmm removes loses its baseline: every such removal goes
//     through removeEmptyDirs or removeEmptyDir, which forget it
//     (dir_baseline_ratchet_test.go holds package core to that). One removed and made again outside lmm
//     is caught by its identity (device and inode): a baseline that names
//     another directory is taken again.
//   - A directory lmm created for one mod is marked SHARED the first time
//     another mod deploys anywhere under it, in any profile of any game
//     reaching it, and stays so: attribution never reads it, or anything
//     below it, as one mod's again.
//   - A directory deployed into before baselines existed gets a LATE one at
//     its next deploy: whatever is there then, old leftovers included,
//     counts as the game's.
//   - The prefix (#636) gets none: nothing there is ever attributed.
//
// Recording never changes what a deploy does: a baseline that cannot be
// read or written is logged and the deploy goes on, which only leaves that
// directory unattributable. Each write runs under context.WithoutCancel, so
// a cancelled flow never deploys into a directory whose baseline it had
// started (Ruling 16).
package core

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/linker"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// baseliner takes the baselines of the directories one Installer deploys
// into, reading and writing each at most once per Installer.
type baseliner struct {
	db  *db.DB
	log *slog.Logger
	// seen is every directory whose baseline this Installer has confirmed
	// or taken.
	seen map[string]bool
	// deployed is every file the game's records name, absolute, read on
	// first need: what tells a late baseline from a first one.
	deployed map[string]bool
	// removed is every file this Installer removed of a deployment, the
	// same answer for a directory the flow undeployed just before
	// deploying into it again (a deploy's Uninstall-then-Install).
	removed map[string]bool
	// marked is every directory and mod this Installer has marked shared
	// (markShared), "<dir>\x00<source>\x00<mod>".
	marked map[string]bool
	now    func() time.Time
}

// dirIdentityOf is a directory's identity: its device and inode, (0, 0)
// when the platform does not say. A variable so a test can stand in for a
// filesystem that reuses inode numbers (#689 review B3).
var dirIdentityOf = dirIdentity

// dirIdentity is a directory's device and inode, (0, 0) when the platform
// does not say.
func dirIdentity(info fs.FileInfo) (dev, ino uint64) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), st.Ino //nolint:unconvert // Dev's width differs by platform
	}
	return 0, 0
}

// baselines is the Installer's baseliner, made on first use; nil when the
// Installer records nothing (no database).
func (i *Installer) baselines() *baseliner {
	if i.db == nil {
		return nil
	}
	if i.baseline == nil {
		i.baseline = newBaseliner(i.db, i.log)
	}
	return i.baseline
}

// newBaseliner is a baseliner over database; nil when there is none.
func newBaseliner(database *db.DB, log *slog.Logger) *baseliner {
	if database == nil {
		return nil
	}
	return &baseliner{db: database, log: log, seen: map[string]bool{}, removed: map[string]bool{}, marked: map[string]bool{}, now: time.Now}
}

// seedBaseline baselines a copy-once seed (seedCopyOnceFiles) as a deploy's
// write is: a seeded default is the mod's file in the game directory, and
// the directory it creates - BepInEx/config - is one lmm made, so a
// plugin's config written there later is new since the baseline (#689).
type seedBaseline struct {
	ctx context.Context
	b   *baseliner
	mod *domain.Mod
}

// write runs write, the seed of rel at dest, with the baseline around it.
func (sb *seedBaseline) write(game *domain.Game, rel, dest string, write func() error) error {
	if sb == nil || sb.b == nil {
		return write()
	}
	created := sb.b.before(sb.ctx, game, sb.mod, domain.ModPathFile(rel), dest)
	if err := write(); err != nil {
		return err
	}
	sb.b.after(sb.ctx, game, sb.mod, created)
	return nil
}

// placeBaselined is place with the deploy-time baseline around it: every
// directory between file's root and its parent is baselined before the
// write, and the ones the write created are recorded as created for mod
// after it.
func (i *Installer) placeBaselined(ctx context.Context, game *domain.Game, mod *domain.Mod, file domain.DeployPath, srcPath, dstPath string) error {
	b := i.baselines()
	created := b.before(ctx, game, mod, file, dstPath)
	if err := i.place(game, file, srcPath, dstPath); err != nil {
		return err
	}
	b.after(ctx, game, mod, created)
	return nil
}

// baselineChain is the directories from just below root down to dir,
// outermost first; nil when dir is not strictly inside root.
func baselineChain(root, dir string) []string {
	root, dir = filepath.Clean(root), filepath.Clean(dir)
	prefix := root + string(os.PathSeparator)
	if root == "" || !strings.HasPrefix(dir, prefix) {
		return nil
	}
	var chain []string
	for d := dir; strings.HasPrefix(d, prefix); d = filepath.Dir(d) {
		chain = append(chain, d)
	}
	for l, r := 0, len(chain)-1; l < r; l, r = l+1, r-1 {
		chain[l], chain[r] = chain[r], chain[l]
	}
	return chain
}

// before baselines each existing directory on the way to dstPath that has
// none yet, marks shared each one lmm created for a mod other than mod
// (markShared), and returns the ones that do not exist: the write will
// create them, and after records them.
func (b *baseliner) before(ctx context.Context, game *domain.Game, mod *domain.Mod, file domain.DeployPath, dstPath string) (missing []string) {
	if b == nil || file.Root == domain.RootPrefix || dstPath == "" {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	for _, dir := range baselineChain(deployRootDir(game, file), filepath.Dir(dstPath)) {
		info, err := os.Lstat(dir)
		if err != nil {
			// The rest of the chain does not exist either.
			missing = append(missing, dir)
			continue
		}
		if !info.IsDir() {
			// A link or a file where a directory goes: the write does not
			// go through it, and nothing past it is baselined.
			return nil
		}
		b.markShared(ctx, game, mod, dir, info)
		if b.seen[dir] {
			continue
		}
		b.seen[dir] = true
		dev, ino := dirIdentityOf(info)
		have, err := b.db.DirBaseline(ctx, game.ID, dir)
		if err != nil {
			b.log.Warn("could not read a directory's baseline; its leftovers cannot be attributed", "dir", dir, "err", err)
			continue
		}
		if have != nil && (have.Dev == 0 || dev == 0 || (have.Dev == dev && have.Ino == ino)) {
			continue
		}
		b.take(ctx, game, dir, dev, ino)
	}
	return missing
}

// markShared marks dir's created baselines shared when mod, deploying
// under it, is not their creator (#689 re-review): in game, and in every
// game whose baseline names the same directory by identity. Once per
// directory and mod per Installer; a failure is logged, as every baseline
// write is.
func (b *baseliner) markShared(ctx context.Context, game *domain.Game, mod *domain.Mod, dir string, info fs.FileInfo) {
	if mod == nil {
		return
	}
	key := dir + "\x00" + mod.SourceID + "\x00" + mod.ID
	if b.marked[key] {
		return
	}
	b.marked[key] = true
	dev, ino := dirIdentityOf(info)
	if err := b.db.MarkDirBaselinesShared(ctx, game.ID, dir, dev, ino, mod.SourceID, mod.ID); err != nil {
		b.log.Warn("could not mark a directory shared; its leftovers may be attributed to its creator", "dir", dir, "err", err)
	}
}

// recordedWithout marks shared, for mod, each existing directory on the
// way to dstPath when a deploy records the path for mod without placing a
// file there - another game holds it, or the user's file is kept (#466):
// mod deploys under those directories all the same (#689 review).
func (b *baseliner) recordedWithout(ctx context.Context, game *domain.Game, mod *domain.Mod, file domain.DeployPath, dstPath string) {
	if b == nil || file.Root == domain.RootPrefix || dstPath == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	for _, dir := range baselineChain(deployRootDir(game, file), filepath.Dir(dstPath)) {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return
		}
		b.markShared(ctx, game, mod, dir, info)
	}
}

// take records dir's current names as its baseline - late when the game's
// records already name a file in it, or this Installer just removed one of
// lmm's from it: either means lmm deployed there before it kept baselines.
func (b *baseliner) take(ctx context.Context, game *domain.Game, dir string, dev, ino uint64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		b.log.Warn("could not list a directory for its baseline; its leftovers cannot be attributed", "dir", dir, "err", err)
		return
	}
	deployed := b.deployedFiles(ctx, game)
	rec := db.DirBaseline{GameID: game.ID, Path: dir, TakenAt: b.now().UTC(), Dev: dev, Ino: ino, Late: b.removed[dir]}
	for _, e := range entries {
		rec.Names = append(rec.Names, e.Name())
		if p := filepath.Join(dir, e.Name()); deployed[p] || b.removed[p] {
			rec.Late = true
		}
	}
	if err := b.db.RecordDirBaseline(ctx, rec); err != nil {
		b.log.Warn("could not record a directory's baseline; its leftovers cannot be attributed", "dir", dir, "err", err)
	}
}

// noteRemoved remembers the files a removal through this Installer took
// away: a directory that held one is one lmm deployed into before.
func (b *baseliner) noteRemoved(game *domain.Game, removed []domain.DeployPath) {
	if b == nil {
		return
	}
	for _, p := range removed {
		if t := deployTarget(game, p); t != "" {
			b.removed[filepath.Clean(t)] = true
			// A file in a directory the removal emptied and pruned
			// leaves its parents' names behind it too.
			for d := filepath.Dir(t); d != filepath.Dir(d) && d != filepath.Clean(deployRootDir(game, p)); d = filepath.Dir(d) {
				b.removed[d] = true
			}
		}
	}
}

// after records each directory in created that the write made as an
// empty baseline, created for mod.
func (b *baseliner) after(ctx context.Context, game *domain.Game, mod *domain.Mod, created []string) {
	if b == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	for _, dir := range created {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		b.seen[dir] = true
		dev, ino := dirIdentityOf(info)
		rec := db.DirBaseline{GameID: game.ID, Path: dir, TakenAt: b.now().UTC(), Created: true, Dev: dev, Ino: ino}
		if mod != nil {
			rec.CreatorSourceID, rec.CreatorModID = mod.SourceID, mod.ID
		}
		if err := b.db.RecordDirBaseline(ctx, rec); err != nil {
			b.log.Warn("could not record a created directory's baseline; its leftovers cannot be attributed", "dir", dir, "err", err)
		}
	}
}

// deployedFiles is every file the game's records name, absolute: its
// deployed_files rows and those of mods another program manages (#684).
func (b *baseliner) deployedFiles(ctx context.Context, game *domain.Game) map[string]bool {
	if b.deployed != nil {
		return b.deployed
	}
	b.deployed = recordedTargets(ctx, b.db, game, b.log)
	return b.deployed
}

// recordedTargets is every path gameID's deployed-file records (and the
// set-aside records of managed-elsewhere mods) name, as absolute targets
// under game's current roots. A read that fails leaves its half out,
// logged.
func recordedTargets(ctx context.Context, database *db.DB, game *domain.Game, log *slog.Logger) map[string]bool {
	out := map[string]bool{}
	for _, read := range []func(context.Context, string) (map[domain.DeployPath][]db.PathRecord, error){
		database.DeployedPathRecords, database.ManagedElsewherePathRecords,
	} {
		records, err := read(ctx, game.ID)
		if err != nil {
			log.Warn("could not read the game's deployed-file records", "game", game.ID, "err", err)
			continue
		}
		for p := range records {
			if t := deployTarget(game, p); t != "" {
				out[filepath.Clean(t)] = true
			}
		}
	}
	return out
}

// forgetBaselines drops the baselines of dirs, directories lmm just
// removed. A failure is logged: the identity check catches a directory
// made again in its place.
func forgetBaselines(ctx context.Context, database *db.DB, log *slog.Logger, gameID string, dirs []string) {
	if database == nil || len(dirs) == 0 {
		return
	}
	if err := database.ForgetDirBaselines(context.WithoutCancel(ctx), gameID, dirs); err != nil {
		log.Warn("could not forget removed directories' baselines", "game", gameID, "err", err)
	}
}

// removeEmptyDirs is how lmm removes the directories a removal emptied
// beneath root: linker.CleanupEmptyDirs over the removed paths (relative to
// root), then each removed directory's baseline forgotten. It returns the
// directories removed.
//
// keep, when set, names a directory to leave, empty or not.
func removeEmptyDirs(ctx context.Context, database *db.DB, log *slog.Logger, gameID, root string, removed []string, keep func(dir string) bool) []string {
	if len(removed) == 0 {
		return nil
	}
	dirs := linker.CleanupEmptyDirsExcept(root, removed, keep)
	forgetBaselines(ctx, database, log, gameID, dirs)
	return dirs
}

// gamesOwnFolder is cleanupRemoved's keep: a folder where game's mods
// install (adapter.StructuralDirs) that lmm has no record of creating - or
// one made again since in the place of a folder it created. It is
// the game's or the user's, and on Linux its name is all that says how the
// game spells it - with Paks/mods gone, the next mod would go to a second
// folder, Paks/Mods (#699). Nil when the adapter names no such folders.
func gamesOwnFolder(ctx context.Context, database *db.DB, log *slog.Logger, game *domain.Game, ad adapter.GameAdapter) func(dir string) bool {
	sd, ok := ad.(adapter.StructuralDirs)
	if !ok || database == nil {
		return nil
	}
	return func(dir string) bool {
		if !structuralDir(sd, game, dir) {
			return false
		}
		b, err := database.DirBaseline(context.WithoutCancel(ctx), game.ID, dir)
		if err != nil {
			log.Warn("could not read an emptied folder's baseline; leaving it", "dir", dir, "err", err)
			return true
		}
		if b == nil || !b.Created {
			return true
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return true
		}
		dev, ino := dirIdentityOf(info)
		return dev != 0 && b.Dev != 0 && (dev != b.Dev || ino != b.Ino)
	}
}

// removeEmptyDir removes the one empty directory dir (os.Remove: a
// directory with anything in it stays) and forgets its baseline.
func removeEmptyDir(ctx context.Context, database *db.DB, log *slog.Logger, gameID, dir string) error {
	if err := os.Remove(dir); err != nil {
		return err
	}
	forgetBaselines(ctx, database, log, gameID, []string{dir})
	return nil
}

// cleanupRemoved removes the directories game's removal of the deployed
// paths in removed emptied, under whichever root each path deploys to, and
// forgets their baselines; it returns the directories removed. ad is game's
// adapter, whose own folders stay (gamesOwnFolder).
func cleanupRemoved(ctx context.Context, database *db.DB, log *slog.Logger, game *domain.Game, ad adapter.GameAdapter, removed []domain.DeployPath) (dirs []string) {
	var mod, root []string
	for _, p := range removed {
		switch p.Root {
		case domain.RootInstallPath:
			root = append(root, filepath.FromSlash(p.Rel))
		case domain.RootModPath:
			mod = append(mod, filepath.FromSlash(p.Rel))
		}
	}
	keep := gamesOwnFolder(ctx, database, log, game, ad)
	dirs = append(dirs, removeEmptyDirs(ctx, database, log, game.ID, game.ModPath, mod, keep)...)
	if game.InstallPath != "" {
		dirs = append(dirs, removeEmptyDirs(ctx, database, log, game.ID, game.InstallPath, root, keep)...)
	}
	return dirs
}

// forgetUnusedBaselines drops game's baselines of the directories nothing
// the game's records name is in or beneath any more (#689 review B7): what
// a purge leaves. A directory a leftover keeps is no longer one lmm deploys
// into, and the next deploy into it takes a new baseline - whatever is
// there then counts as the game's, which errs toward keeping files.
func (s *Service) forgetUnusedBaselines(ctx context.Context, game *domain.Game) {
	ctx = context.WithoutCancel(ctx)
	dirs, err := s.db.DirBaselinePaths(ctx, game.ID)
	if err != nil {
		s.logger().Warn("could not read the game's baselines", "game", game.ID, "err", err)
		return
	}
	if len(dirs) == 0 {
		return
	}
	targets := recordedTargets(ctx, s.db, game, s.logger())
	used := map[string]bool{}
	for t := range targets {
		for d := filepath.Dir(t); !used[d]; d = filepath.Dir(d) {
			used[d] = true
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	var unused []string
	for _, d := range dirs {
		if !used[filepath.Clean(d)] {
			unused = append(unused, d)
		}
	}
	forgetBaselines(ctx, s.db, s.logger(), game.ID, unused)
}

// adapterOrNil is game's adapter, nil when it names one lmm does not have.
func (s *Service) adapterOrNil(game *domain.Game) adapter.GameAdapter {
	ad, err := s.AdapterFor(game)
	if err != nil {
		return nil
	}
	return ad
}
