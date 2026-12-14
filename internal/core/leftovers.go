// Package core: leftovers.go is attribution (#689): which files lmm did not
// deploy are an installed mod's own - the configs, logs and caches it made
// at runtime - so a flow may set them aside. It is a primitive, not a part
// of any one flow: a fresh install is its first caller, and a profile switch
// that keeps a mod's created files or a mod backup are meant to be the next
// (docs/plans/2026-12-14-fresh-install-design.md, "Future callers").
//
// A leftover E - a regular file or a directory that no deployed-file record
// of the game names, no profile override wrote, and the originals store
// does not keep - in a directory D is the mod's when:
//
//   - D has a deploy-time baseline (dir_baseline.go) that does not hold E's
//     name;
//   - the mod is the only one, in any profile of the game, with deployed
//     files directly in D; a directory E holds no deployed file of any
//     mod and no override write;
//   - D is not a deploy root and not a directory the game's adapter marks
//     structural.
//
// In a shared or structural directory, the adapter's naming conventions may
// still claim a leftover (adapter.LeftoverAttributor), judged by the same
// rules against the nearest baseline above it. A directory E goes whole,
// file by file. A link, a save game and anything outside the game's mod_path
// and install_path - the prefix included - are never attributed.
//
// What it cannot attribute it does not list: a directory with no baseline,
// or a late one, makes the report say once that files made before lmm began
// tracking cannot be identified (LeftoverReport.Note).
package core

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// LeftoverByBaseline is a Leftover's reason when its directory's baseline
// attributes it: a name that appeared after lmm began deploying into a
// directory only the mod deploys into. An adapter's convention is
// "adapter:<adapter id>" (LeftoverByAdapter).
const LeftoverByBaseline = "baseline"

// LeftoverByAdapter is the reason of a leftover adapterID's naming
// convention attributes.
func LeftoverByAdapter(adapterID string) string { return "adapter:" + adapterID }

// Leftover is one file attribution says is a mod's own, though lmm did not
// deploy it.
type Leftover struct {
	// Root is the game directory Path is relative to: absent for the
	// mod_path, "install_path" for the game root (#629).
	Root domain.DeployRoot `json:"root,omitzero"`
	// Path is relative to Root, in slash form.
	Path string `json:"path"`
	// Size is its length in bytes.
	Size int64 `json:"size"`
	// Reason is why it is the mod's: LeftoverByBaseline, or an adapter's
	// convention ("adapter:bethesda").
	Reason string `json:"reason"`
	// Rule names the adapter's convention, for an adapter's reason.
	Rule string `json:"rule,omitempty"`
}

// DeployPath is the deployed-tree path l names.
func (l Leftover) DeployPath() domain.DeployPath {
	return domain.DeployPath{Root: l.Root, Rel: filepath.FromSlash(l.Path)}
}

// String is l as a person reads it: "<game root>/..." for a game-root file.
func (l Leftover) String() string { return l.DeployPath().String() }

// LeftoverReport is AttributeLeftovers' answer for one installed mod.
type LeftoverReport struct {
	// Files are the mod's leftovers, by root then path. Never nil.
	Files []Leftover `json:"files"`
	// TrackingSince, when set, is the day lmm began tracking what appears
	// in a directory the mod deploys into: one has a late baseline, or none
	// yet (then it is today - the next deploy takes it). Files the mod made
	// before then cannot be told from the game's.
	TrackingSince *time.Time `json:"tracking_since,omitempty"`
	// Note says that once, in a sentence, when TrackingSince is set.
	Note string `json:"note,omitempty"`
}

// trackingNote is LeftoverReport.Note for tracking since since.
func trackingNote(since time.Time) string {
	return fmt.Sprintf("lmm started tracking files this mod creates on %s; files it created before then cannot be identified and are left in place.", since.Format("2006-01-02"))
}

// AttributeLeftovers returns the leftovers attribution gives sourceID/
// modID in profileName of game (see this file's doc comment), from the
// directories that profile's records say the mod deploys into. It reads the
// database and the game directory and changes nothing.
func (s *Service) AttributeLeftovers(ctx context.Context, game *domain.Game, profileName, sourceID, modID string) (*LeftoverReport, error) {
	a := leftoverScan{svc: s, game: game, sourceID: sourceID, modID: modID, report: &LeftoverReport{Files: []Leftover{}}, now: time.Now}
	if err := a.load(ctx, profileName); err != nil {
		return nil, err
	}
	a.scanDirs(ctx)
	a.scanClaims(ctx)
	slices.SortFunc(a.report.Files, func(x, y Leftover) int {
		if x.Root != y.Root {
			return int(x.Root) - int(y.Root)
		}
		return strings.Compare(x.Path, y.Path)
	})
	if a.since != nil {
		since := a.since.UTC()
		a.report.TrackingSince = &since
		a.report.Note = trackingNote(since)
	}
	return a.report, nil
}

// leftoverScan is one AttributeLeftovers call's state.
type leftoverScan struct {
	svc              *Service
	game             *domain.Game
	sourceID, modID  string
	report           *LeftoverReport
	now              func() time.Time
	since            *time.Time
	mine             []domain.DeployPath // the mod's records in the profile
	recorded         map[string]bool     // every record's target, any mod, any profile
	othersDirs       map[string]bool     // directories another mod has a file directly in
	othersFiles      []string            // every other mod's target, sorted
	allFiles         []string            // every record's target, sorted
	protected        map[string]bool     // originals, override writes and copies
	protectedSorted  []string
	added            map[string]bool
	baselines        map[string]*db.DirBaseline
	attributor       adapter.LeftoverAttributor
	adapterID        string
	modRel, otherRel []string // mod_path-relative records, for the adapter
}

// load reads the records attribution judges by.
func (a *leftoverScan) load(ctx context.Context, profileName string) error {
	s, game := a.svc, a.game
	mine, err := s.db.GetDeployedFilesForMod(ctx, game.ID, profileName, a.sourceID, a.modID)
	if err != nil {
		return fmt.Errorf("reading the mod's deployed files: %w", err)
	}
	a.mine = mine
	a.recorded, a.othersDirs, a.added, a.baselines = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]*db.DirBaseline{}
	for _, read := range []func(context.Context, string) (map[domain.DeployPath][]db.PathRecord, error){
		s.db.DeployedPathRecords, s.db.ManagedElsewherePathRecords,
	} {
		records, err := read(ctx, game.ID)
		if err != nil {
			return fmt.Errorf("reading the game's deployed files: %w", err)
		}
		for p, recs := range records {
			t := deployTarget(game, p)
			if t == "" {
				continue
			}
			t = filepath.Clean(t)
			a.recorded[t] = true
			a.allFiles = append(a.allFiles, t)
			other := false
			for _, r := range recs {
				if r.SourceID != a.sourceID || r.ModID != a.modID {
					other = true
				}
			}
			if other {
				a.othersDirs[filepath.Dir(t)] = true
				a.othersFiles = append(a.othersFiles, t)
			}
			if p.Root == domain.RootModPath {
				if other {
					a.otherRel = append(a.otherRel, filepath.ToSlash(p.Rel))
				}
			}
		}
	}
	slices.Sort(a.allFiles)
	slices.Sort(a.othersFiles)
	for _, p := range mine {
		if p.Root == domain.RootModPath {
			a.modRel = append(a.modRel, filepath.ToSlash(p.Rel))
		}
	}
	a.protected, err = s.originalsStoreFor(game.ID).protectedTargets(game)
	if err != nil {
		return err
	}
	for p := range a.protected {
		a.protectedSorted = append(a.protectedSorted, p)
	}
	slices.Sort(a.protectedSorted)
	if ad, err := s.AdapterFor(game); err == nil {
		if la, ok := ad.(adapter.LeftoverAttributor); ok {
			a.attributor, a.adapterID = la, ad.ID()
		}
	}
	return nil
}

// noteSince records that a directory's leftovers cannot all be told apart
// before t.
func (a *leftoverScan) noteSince(t time.Time) {
	if a.since == nil || t.After(*a.since) {
		a.since = &t
	}
}

// baseline is game's current baseline of dir, read once: nil when it has
// none, or the one it has names another directory (identity).
func (a *leftoverScan) baseline(ctx context.Context, dir string) *db.DirBaseline {
	if b, ok := a.baselines[dir]; ok {
		return b
	}
	b, err := a.svc.db.DirBaseline(ctx, a.game.ID, dir)
	if err != nil {
		a.svc.logger().Warn("could not read a directory's baseline", "dir", dir, "err", err)
		b = nil
	}
	if b != nil && b.Dev != 0 {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			b = nil
		} else if dev, ino := dirIdentity(info); dev != 0 && (dev != b.Dev || ino != b.Ino) {
			b = nil
		}
	}
	a.baselines[dir] = b
	return b
}

// rootOfDir is the deploy root dir is under, with its wire root: the
// install_path when dir is under it and not under the mod_path, else the
// mod_path. ok is false outside both.
func (a *leftoverScan) rootOfDir(dir string) (root string, wire domain.DeployRoot, ok bool) {
	if under(dir, a.game.ModPath) {
		return filepath.Clean(a.game.ModPath), domain.RootModPath, true
	}
	if a.game.InstallPath != "" && under(dir, a.game.InstallPath) {
		return filepath.Clean(a.game.InstallPath), domain.RootInstallPath, true
	}
	return "", domain.RootModPath, false
}

// under reports whether p is root or inside it.
func under(p, root string) bool {
	if root == "" {
		return false
	}
	p, root = filepath.Clean(p), filepath.Clean(root)
	return p == root || strings.HasPrefix(p, root+string(os.PathSeparator))
}

// anyUnder reports whether a sorted list of absolute paths holds one
// strictly inside dir.
func anyUnder(sorted []string, dir string) bool {
	prefix := filepath.Clean(dir) + string(os.PathSeparator)
	i, _ := slices.BinarySearch(sorted, prefix)
	return i < len(sorted) && strings.HasPrefix(sorted[i], prefix)
}

// structural reports whether the adapter marks dir, under the mod_path,
// structural.
func (a *leftoverScan) structural(dir string) bool {
	if a.attributor == nil || !under(dir, a.game.ModPath) {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(a.game.ModPath), dir)
	if err != nil {
		return true
	}
	if rel == "." {
		rel = ""
	}
	return a.attributor.StructuralDir(a.game, filepath.ToSlash(rel))
}

// scanDirs attributes by baseline: every directory the mod deploys into.
func (a *leftoverScan) scanDirs(ctx context.Context) {
	dirs := map[string]bool{}
	for _, p := range a.mine {
		if p.Root == domain.RootPrefix {
			continue
		}
		if t := deployTarget(a.game, p); t != "" {
			dirs[filepath.Dir(filepath.Clean(t))] = true
		}
	}
	sorted := make([]string, 0, len(dirs))
	for d := range dirs {
		sorted = append(sorted, d)
	}
	slices.Sort(sorted)
	for _, dir := range sorted {
		root, _, ok := a.rootOfDir(dir)
		if !ok || dir == root || a.structural(dir) {
			continue
		}
		b := a.baseline(ctx, dir)
		if b == nil {
			a.noteSince(a.now())
			continue
		}
		if b.Late {
			a.noteSince(b.TakenAt)
		}
		if a.othersDirs[dir] {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if _, stock := slices.BinarySearch(b.Names, e.Name()); stock {
				continue
			}
			a.attribute(filepath.Join(dir, e.Name()), LeftoverByBaseline, "")
		}
	}
}

// scanClaims attributes by the adapter's conventions.
func (a *leftoverScan) scanClaims(ctx context.Context) {
	if a.attributor == nil || len(a.modRel) == 0 || a.game.ModPath == "" {
		return
	}
	modRoot := filepath.Clean(a.game.ModPath)
	reads := map[string][]byte{}
	claims := a.attributor.AttributeLeftovers(a.game, adapter.LeftoverRequest{
		Mod:    a.modRel,
		Others: a.otherRel,
		List: func(dir string) []string {
			entries, err := os.ReadDir(filepath.Join(modRoot, filepath.FromSlash(dir)))
			if err != nil {
				return nil
			}
			names := make([]string, len(entries))
			for i, e := range entries {
				names[i] = e.Name()
			}
			return names
		},
		Contains: func(rel string, needle []byte) bool {
			data, ok := reads[rel]
			if !ok {
				data, _ = os.ReadFile(filepath.Join(modRoot, filepath.FromSlash(rel)))
				reads[rel] = data
			}
			return len(needle) > 0 && strings.Contains(string(data), string(needle))
		},
	})
	for _, c := range claims {
		abs := filepath.Join(modRoot, filepath.FromSlash(c.Path))
		if !under(abs, modRoot) || abs == modRoot || !a.newSinceBaseline(ctx, abs, modRoot) {
			continue
		}
		a.attribute(abs, LeftoverByAdapter(a.adapterID), c.Rule)
	}
}

// newSinceBaseline reports whether abs appeared after lmm began deploying
// near it: the nearest directory above it, inside root, with a baseline
// does not hold the name on abs's path below it. With no such directory
// nothing proves it, and it is not.
func (a *leftoverScan) newSinceBaseline(ctx context.Context, abs, root string) bool {
	child := abs
	for dir := filepath.Dir(abs); under(dir, root) && dir != root; dir = filepath.Dir(dir) {
		if b := a.baseline(ctx, dir); b != nil {
			_, stock := slices.BinarySearch(b.Names, filepath.Base(child))
			return !stock
		}
		child = dir
	}
	return false
}

// attribute adds the leftover at abs - a file, or every file of a
// directory - unless a rule keeps it.
func (a *leftoverScan) attribute(abs, reason, rule string) {
	info, err := os.Lstat(abs)
	if err != nil {
		return
	}
	switch {
	case info.Mode().IsRegular():
		a.addFile(abs, info, reason, rule)
	case info.IsDir():
		if a.recorded[abs] || anyUnder(a.allFiles, abs) || a.protected[abs] || anyUnder(a.protectedSorted, abs) {
			return
		}
		_ = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
				a.addFile(p, fi, reason, rule)
			}
			return nil
		})
	}
}

// addFile adds the regular file at abs unless it is a record's, an
// override's, an original, a save, or already added.
func (a *leftoverScan) addFile(abs string, info fs.FileInfo, reason, rule string) {
	if a.added[abs] || a.recorded[abs] || a.protected[abs] || isSaveGame(abs) {
		return
	}
	root, wire, ok := a.rootOfDir(filepath.Dir(abs))
	if !ok {
		return
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	a.added[abs] = true
	l := Leftover{Root: wire, Path: filepath.ToSlash(rel), Size: info.Size(), Reason: reason, Rule: rule}
	a.report.Files = append(a.report.Files, l)
}

// saveDirNames and saveExts are what marks a save game (#689: never set
// aside): a path through a folder named like a save folder, or a file with
// a save game's extension - Creation Engine saves and their script-extender
// co-saves, Starfield's, Baldur's Gate 3's, and the generic ones.
var (
	saveDirNames = []string{"save", "saves", "savegame", "savegames", "saved", "savedgames", "savedata", "my games"}
	saveExts     = []string{".ess", ".fos", ".sfs", ".lsv", ".skse", ".f4se", ".sfse", ".sav", ".save"}
)

// isSaveGame reports whether path looks like a save game or lives in a
// save folder. Deliberately broad: a file it wrongly calls a save is only
// left where it is.
func isSaveGame(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if slices.Contains(saveDirNames, strings.ToLower(part)) {
			return true
		}
	}
	return slices.Contains(saveExts, strings.ToLower(filepath.Ext(path)))
}

// protectedTargets is every path in game's directories the originals store
// speaks for, absolute: the files it keeps originals of, the files and
// folders a profile override wrote, and the overridden copies (#350,
// #630, #631). Attribution never moves one. A store that cannot be read
// is an error: nothing could be attributed safely.
func (s *originalsStore) protectedTargets(game *domain.Game) (map[string]bool, error) {
	out := map[string]bool{}
	if s == nil {
		return out, nil
	}
	s.mu.Lock()
	m, err := s.read()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	add := func(root OriginalRoot, rel string) {
		var base string
		switch root {
		case OriginalRootModPath:
			base = game.ModPath
		case OriginalRootInstallPath:
			base = game.InstallPath
		default:
			return
		}
		if base != "" && rel != "" {
			out[filepath.Join(filepath.Clean(base), filepath.FromSlash(rel))] = true
		}
	}
	for _, o := range m.Originals {
		add(o.Root, o.RelativePath)
	}
	for _, w := range m.OverrideWrites {
		add(OriginalRootInstallPath, w.RelativePath)
		for _, d := range w.CreatedDirs {
			add(OriginalRootInstallPath, d)
		}
	}
	for _, rel := range m.OverrideCopies {
		add(OriginalRootModPath, rel)
	}
	for _, rel := range m.OverrideCopiesGameRoot {
		add(OriginalRootInstallPath, rel)
	}
	return out, nil
}
