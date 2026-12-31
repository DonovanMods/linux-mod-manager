// Package core: leftovers.go is attribution (#689): which files lmm did not
// deploy are an installed mod's own - the configs, logs and caches it made
// at runtime - so a flow may set them aside. It is a primitive, not a part
// of any one flow: a reset installation is its first caller, and a profile switch
// that keeps a mod's created files or a mod backup are meant to be the next
// (docs/plans/2026-12-14-fresh-install-design.md, "Future callers").
//
// A leftover E - a regular file or a directory that no deployed-file record
// names, no profile override wrote, and the originals store does not keep,
// in this game or any game whose directories overlap it (#445) - in a
// directory D is the mod's by baseline only when (#689 review A1):
//
//   - lmm CREATED D for this mod: D's deploy-time baseline (dir_baseline.go)
//     is a created one naming this mod as its creator, still installed;
//   - no other mod, in any profile of any of those games, deploys anywhere
//     under D - or ever has: a created directory another mod deployed under
//     is marked shared at that deploy and stays so (#689 re-review). Each
//     directory is judged by its own mark: one below a shared directory
//     that only this mod ever deployed under is still its own;
//   - D is not a deploy root, not a directory the game's adapter marks
//     structural (adapter.StructuralDirs: where mods install, whoever
//     created it), and not one of its file load orders' directories.
//
// Nor is mod content a leftover (#689 review): an entry whose extension
// is that of a file any record deploys into the same directory - a new
// .archive beside deployed ones, a .dll beside a .dll - or a new folder
// holding one, unless the extension is one a mod generates (.ini, .json,
// .log, .cfg and the like: generatedExts).
//
// D is each directory the mod deploys into, and each directory above it
// up to the first that fails those rules. A directory lmm did not create -
// a stock one, one that was there before lmm deployed into it (a late
// baseline included), or one whose creator is gone - attributes nothing by
// baseline: new since the baseline is no proof the mod made a file, when a
// game patch, the user or another tool writes there too. There only the
// adapter's naming conventions may claim a leftover
// (adapter.LeftoverAttributor), and only one that is new since the nearest
// baseline above it in every overlapping game.
//
// A directory E goes whole, file by file - except a directory below it
// lmm deployed into for anyone else, which is left. A link, a save game
// and anything outside the game's mod_path and install_path - the prefix
// included - are never attributed. Every path is compared resolved, so a
// game whose mod_path is another's through a link is the same directory.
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
	"github.com/DonovanMods/linux-mod-manager/v2/internal/clrmeta"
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
	// from, when set, is a file whose content is set aside for Path rather
	// than the file at Path, which stays: a cached copy an edit made
	// through a link changed (#689 ruling). Never serialized.
	from string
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

// leftoverScan is one AttributeLeftovers call's state. Paths named
// "phys" are resolved (physPath): what every set of records is kept in, so
// overlapping games compare as the same directories.
type leftoverScan struct {
	svc             *Service
	game            *domain.Game
	sourceID, modID string
	report          *LeftoverReport
	now             func() time.Time
	since           *time.Time
	mine            []domain.DeployPath // the mod's records in the profile
	// modDir and installDir are the game's roots as configured, modPhys
	// and installPhys resolved.
	modDir, modPhys, installDir, installPhys string
	recorded                                 map[string]bool // every record's phys target, any mod, any game
	othersFiles                              []string        // every other mod's (and other game's) phys target, sorted
	allFiles                                 []string        // every record's phys target, sorted
	protected                                map[string]bool // originals, override writes and copies, phys
	protectedSorted                          []string
	added                                    map[string]bool
	baselines                                map[string]*db.DirBaseline
	siblings                                 []leftoverSibling
	attributor                               adapter.LeftoverAttributor
	adapterID                                string
	// structurer is the adapter's install locations; loadOrderDirs the
	// directories of its file load orders, phys - both structural.
	structurer    adapter.StructuralDirs
	loadOrderDirs map[string]bool
	// contentExts is, per phys directory, the extensions (lower case) of
	// every file any record deploys into it: mod content, never a
	// leftover there (contentExt).
	contentExts      map[string]map[string]bool
	modRel, otherRel []string // mod_path-relative records, for the adapter
}

// leftoverSibling is another configured game whose directories overlap the
// game's (#445): its records count, and so do its baselines.
type leftoverSibling struct {
	game                 *domain.Game
	modPhys, installPhys string
}

// path is g's own (configured) path of the resolved phys, when phys is
// under one of its roots.
func (g leftoverSibling) path(phys string) (string, bool) {
	if rel, ok := relWithin(g.modPhys, phys); ok {
		return filepath.Join(filepath.Clean(g.game.ModPath), rel), true
	}
	if g.installPhys != "" {
		if rel, ok := relWithin(g.installPhys, phys); ok {
			return filepath.Join(filepath.Clean(g.game.InstallPath), rel), true
		}
	}
	return "", false
}

// physPath is p, a path under the game's roots as configured, resolved: the
// root's links resolved and the rest as it is (a deploy never goes
// through a link below its root). A path outside both is only cleaned.
func (a *leftoverScan) physPath(p string) string {
	p = filepath.Clean(p)
	if rel, ok := relWithin(a.modDir, p); ok {
		return filepath.Join(a.modPhys, rel)
	}
	if a.installDir != "" {
		if rel, ok := relWithin(a.installDir, p); ok {
			return filepath.Join(a.installPhys, rel)
		}
	}
	return p
}

// load reads the records attribution judges by.
func (a *leftoverScan) load(ctx context.Context, profileName string) error {
	s, game := a.svc, a.game
	mine, err := s.db.GetDeployedFilesForMod(ctx, game.ID, profileName, a.sourceID, a.modID)
	if err != nil {
		return fmt.Errorf("reading the mod's deployed files: %w", err)
	}
	a.mine = mine
	a.modDir, a.modPhys = filepath.Clean(game.ModPath), resolvedDir(game.ModPath)
	if game.InstallPath != "" {
		a.installDir, a.installPhys = filepath.Clean(game.InstallPath), resolvedDir(game.InstallPath)
	}
	a.recorded, a.added, a.baselines, a.protected = map[string]bool{}, map[string]bool{}, map[string]*db.DirBaseline{}, map[string]bool{}
	a.contentExts = map[string]map[string]bool{}
	note := func(phys string, other bool) {
		a.recorded[phys] = true
		a.allFiles = append(a.allFiles, phys)
		dir := filepath.Dir(phys)
		if a.contentExts[dir] == nil {
			a.contentExts[dir] = map[string]bool{}
		}
		a.contentExts[dir][strings.ToLower(filepath.Ext(phys))] = true
		if other {
			a.othersFiles = append(a.othersFiles, phys)
			if rel, ok := relWithin(a.modPhys, phys); ok {
				a.otherRel = append(a.otherRel, filepath.ToSlash(rel))
			}
		}
	}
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
			other := false
			for _, r := range recs {
				if r.SourceID != a.sourceID || r.ModID != a.modID {
					other = true
				}
			}
			note(a.physPath(t), other)
		}
	}
	for _, p := range mine {
		// Every record under the mod_path, whichever root it names: a game
		// whose mod_path is its install path (BepInEx's) records the game
		// root's.
		if t := deployTarget(game, p); t != "" {
			if rel, ok := relWithin(a.modDir, filepath.Clean(t)); ok && rel != "." {
				a.modRel = append(a.modRel, filepath.ToSlash(rel))
			}
		}
	}
	if err := a.addProtected(game); err != nil {
		return err
	}
	// #445: every game whose directories overlap this one's - the same
	// mod_path, one inside the other, or either through a link. Whatever
	// it records, holds or keeps is another's, whichever mod it names.
	others, err := s.otherGamesRecording(ctx, game)
	if err != nil {
		return err
	}
	byID := map[string]*domain.Game{}
	for _, g := range s.ListGames() {
		byID[g.ID] = g
	}
	for _, og := range others.games {
		g := byID[og.id]
		if g == nil {
			continue
		}
		sib := leftoverSibling{game: g, modPhys: og.root}
		if g.InstallPath != "" {
			sib.installPhys = resolvedDir(g.InstallPath)
		}
		a.siblings = append(a.siblings, sib)
		held, err := s.db.ManagedElsewherePathRecords(ctx, g.ID)
		if err != nil {
			return fmt.Errorf("reading %s's held files: %w", g.ID, err)
		}
		for _, paths := range []map[domain.DeployPath][]db.PathRecord{og.paths, held} {
			for p := range paths {
				switch {
				case p.IsPrefix():
					continue
				case p.IsGameRoot() && og.installRoot != "":
					note(filepath.Join(og.installRoot, p.Rel), true)
				default:
					note(filepath.Join(og.root, p.Rel), true)
				}
			}
		}
		if err := a.addProtected(g); err != nil {
			return err
		}
	}
	slices.Sort(a.allFiles)
	slices.Sort(a.othersFiles)
	for p := range a.protected {
		a.protectedSorted = append(a.protectedSorted, p)
	}
	slices.Sort(a.protectedSorted)
	a.loadOrderDirs = map[string]bool{}
	if ad, err := s.AdapterFor(game); err == nil {
		if la, ok := ad.(adapter.LeftoverAttributor); ok {
			a.attributor, a.adapterID = la, ad.ID()
		}
		if sd, ok := ad.(adapter.StructuralDirs); ok {
			a.structurer = sd
		}
		// #689 review: where a file load order's files live, and its list.
		if game.InstallPath != "" {
			for _, spec := range adapter.FileLoadOrders(ad, game) {
				for _, d := range []adapter.RootedPath{spec.Dir, spec.ListDirectory()} {
					if d.Root == adapter.SpecRootGame && d.Path != "" {
						a.loadOrderDirs[a.physPath(filepath.Join(game.InstallPath, filepath.FromSlash(d.Path)))] = true
					}
				}
			}
		}
	}
	return nil
}

// addProtected adds what g's originals store speaks for to a.protected.
func (a *leftoverScan) addProtected(g *domain.Game) error {
	protected, err := a.svc.originalsStoreFor(g.ID).protectedTargets(g)
	if err != nil {
		return err
	}
	for p := range protected {
		a.protected[p] = true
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
	return a.baselineOf(ctx, a.game.ID, dir)
}

// baselineOf is gameID's current baseline of dir, read once.
func (a *leftoverScan) baselineOf(ctx context.Context, gameID, dir string) *db.DirBaseline {
	key := gameID + "\x00" + dir
	if b, ok := a.baselines[key]; ok {
		return b
	}
	b, err := a.svc.db.DirBaseline(ctx, gameID, dir)
	if err != nil {
		a.svc.logger().Warn("could not read a directory's baseline", "dir", dir, "err", err)
		b = nil
	}
	if b != nil && b.Dev != 0 {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			b = nil
		} else if dev, ino := dirIdentityOf(info); dev != 0 && (dev != b.Dev || ino != b.Ino) {
			b = nil
		}
	}
	a.baselines[key] = b
	return b
}

// createdForMod reports whether b is a baseline lmm took of a directory it
// created for this mod, which is still installed, and no other mod has
// deployed under.
func (a *leftoverScan) createdForMod(b *db.DirBaseline) bool {
	return b != nil && b.Created && !b.Shared && b.CreatorSourceID == a.sourceID && b.CreatorModID == a.modID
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

// structural reports whether dir is where mods install (#689 review): a
// directory the adapter marks structural under the root it is under - the
// mod_path, the install_path (#629's game-root deploys), each asked
// relative to itself - or one of its file load orders' directories,
// whoever created it.
func (a *leftoverScan) structural(dir string) bool {
	if a.loadOrderDirs[a.physPath(dir)] {
		return true
	}
	return structuralDir(a.structurer, a.game, dir)
}

// structuralDir reports whether sd (nil: no) names dir, absolute, as one of
// game's structural directories, asked relative to each root it is under.
func structuralDir(sd adapter.StructuralDirs, game *domain.Game, dir string) bool {
	if sd == nil {
		return false
	}
	for _, r := range []struct {
		root string
		wire domain.DeployRoot
	}{{game.ModPath, domain.RootModPath}, {game.InstallPath, domain.RootInstallPath}} {
		if !under(dir, r.root) {
			continue
		}
		rel, err := filepath.Rel(filepath.Clean(r.root), dir)
		if err != nil {
			return true
		}
		if rel == "." {
			rel = ""
		}
		if sd.StructuralDir(game, r.wire, filepath.ToSlash(rel)) {
			return true
		}
	}
	return false
}

// modsOwn reports whether dir is the mod's own by baseline (this file's
// doc comment): lmm created it for the mod, and nothing anyone else
// deploys is under it, in any overlapping game.
func (a *leftoverScan) modsOwn(ctx context.Context, dir string) bool {
	root, _, ok := a.rootOfDir(dir)
	if !ok || dir == root || a.structural(dir) || !a.createdForMod(a.baseline(ctx, dir)) {
		return false
	}
	return !anyUnder(a.othersFiles, a.physPath(dir))
}

// scanDirs attributes by baseline: every directory the mod deploys into,
// and each one above it, while it is the mod's own.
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
	scanned := map[string]bool{}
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
		for d := dir; !scanned[d] && a.modsOwn(ctx, d); d = filepath.Dir(d) {
			scanned[d] = true
			a.scanEntries(ctx, d)
		}
	}
}

// scanEntries attributes every entry of dir, one of the mod's own
// directories, that its baseline does not hold.
func (a *leftoverScan) scanEntries(ctx context.Context, dir string) {
	b := a.baseline(ctx, dir)
	entries, err := os.ReadDir(dir)
	if err != nil || b == nil {
		return
	}
	exts := a.contentExts[a.physPath(dir)]
	for _, e := range entries {
		if _, stock := slices.BinarySearch(b.Names, e.Name()); stock {
			continue
		}
		abs := filepath.Join(dir, e.Name())
		// #689 review: mod content - a file like the ones lmm deploys
		// here, or a folder holding one - is not output a mod made.
		if e.IsDir() {
			if holdsModContent(abs, exts) {
				continue
			}
		} else if contentExt(e.Name(), exts) {
			continue
		}
		a.attribute(ctx, abs, LeftoverByBaseline, "")
	}
}

// generatedExts are the extensions of what a mod writes as it runs -
// settings, logs, caches - which attribution still finds in a mod's own
// folder when the mod also ships a file of the kind (a default .ini).
var generatedExts = map[string]bool{
	".ini": true, ".json": true, ".log": true, ".cfg": true, ".toml": true,
	".yaml": true, ".yml": true, ".txt": true, ".bak": true, ".tmp": true, ".cache": true,
}

// contentExt reports whether name has the extension of a file lmm deployed
// into the same directory, from any mod (exts), and is not one of the
// kinds a mod generates: mod content, which a user adds by hand - a new
// .archive beside deployed ones - rather than a mod's output.
func contentExt(name string, exts map[string]bool) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return exts[ext] && !generatedExts[ext]
}

// holdsModContent reports whether the directory dir holds, anywhere below
// it, a file with a content extension of dir's parent (contentExt).
func holdsModContent(dir string, exts map[string]bool) bool {
	if len(exts) == 0 {
		return false
	}
	found := false
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || found {
			return filepath.SkipDir
		}
		if !d.IsDir() && contentExt(d.Name(), exts) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// scanClaims attributes by the adapter's conventions.
func (a *leftoverScan) scanClaims(ctx context.Context) {
	if a.attributor == nil || len(a.modRel) == 0 || a.game.ModPath == "" {
		return
	}
	modRoot := filepath.Clean(a.game.ModPath)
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
		AttributeStrings: func(rel, namespace, name string) []string {
			return assemblyAttributeStrings(filepath.Join(modRoot, filepath.FromSlash(rel)), namespace, name)
		},
	})
	for _, c := range claims {
		abs := filepath.Join(modRoot, filepath.FromSlash(c.Path))
		if !under(abs, modRoot) || abs == modRoot || !a.newSinceBaseline(ctx, abs, modRoot) {
			continue
		}
		a.attribute(ctx, abs, LeftoverByAdapter(a.adapterID), c.Rule)
	}
}

// newSinceBaseline reports whether abs appeared after lmm began deploying
// near it: the nearest directory above it, inside root, with a baseline
// does not hold the name on abs's path below it - nor does any overlapping
// game's baseline of that same directory. With no such directory nothing
// proves it, and it is not.
func (a *leftoverScan) newSinceBaseline(ctx context.Context, abs, root string) bool {
	child := abs
	for dir := filepath.Dir(abs); under(dir, root) && dir != root; dir = filepath.Dir(dir) {
		if b := a.baseline(ctx, dir); b != nil {
			name := filepath.Base(child)
			if _, stock := slices.BinarySearch(b.Names, name); stock {
				return false
			}
			phys := a.physPath(dir)
			for _, sib := range a.siblings {
				if theirs, ok := sib.path(phys); ok {
					if sb := a.baselineOf(ctx, sib.game.ID, theirs); sb != nil {
						if _, stock := slices.BinarySearch(sb.Names, name); stock {
							return false
						}
					}
				}
			}
			return true
		}
		child = dir
	}
	return false
}

// ownSubtree reports whether dir, a directory below one being attributed,
// may go with it: lmm never deployed into it, or did only for this mod.
func (a *leftoverScan) ownSubtree(ctx context.Context, dir string) bool {
	b := a.baseline(ctx, dir)
	return b == nil || a.createdForMod(b)
}

// attribute adds the leftover at abs - a file, or every file of a
// directory - unless a rule keeps it.
func (a *leftoverScan) attribute(ctx context.Context, abs, reason, rule string) {
	info, err := os.Lstat(abs)
	if err != nil {
		return
	}
	switch {
	case info.Mode().IsRegular():
		a.addFile(abs, info, reason, rule)
	case info.IsDir():
		phys := a.physPath(abs)
		if a.recorded[phys] || anyUnder(a.allFiles, phys) || a.protected[phys] || anyUnder(a.protectedSorted, phys) || !a.ownSubtree(ctx, abs) {
			return
		}
		_ = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != abs && !a.ownSubtree(ctx, p) {
					return filepath.SkipDir
				}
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
	phys := a.physPath(abs)
	if a.added[abs] || a.recorded[phys] || a.protected[phys] || isSaveGame(abs) {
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
// speaks for, absolute and resolved: the files it keeps originals of, the files and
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
			// Resolved, as attribution compares every path (#445).
			out[filepath.Join(resolvedDir(base), filepath.FromSlash(rel))] = true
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

// assemblyAttributeStrings is clrmeta.AttributeStrings for the deployed
// file at path - the mod's own, reached through its link under the
// symlink method - nil when it is not a regular file or no assembly.
func assemblyAttributeStrings(path, namespace, name string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	out, err := clrmeta.AttributeStrings(f, info.Size(), namespace, name)
	if err != nil {
		return nil
	}
	return out
}
