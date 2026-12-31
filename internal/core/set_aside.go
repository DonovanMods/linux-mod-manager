// Package core: set_aside.go is the set-aside store (#689): files lmm moves
// out of a game directory because a flow decided they should not stay - a
// reset installation's leftovers today - kept, never deleted, so the user
// can put them back (set_aside_restore.go, `lmm mod restore-set-aside`).
//
// It is keyed by purpose, not by flow: SetAsidePurposeReset, and
// SetAsidePurposeEdited for a file the user edited in a cached copy lmm
// deletes. A profile switch that parks a mod's created files or a mod
// backup would add its own (docs/plans/2026-12-14-fresh-install-
// design.md, "Future callers"). Each set-aside is one folder,
//
//	<data>/set-aside/<game-id>/<UTC timestamp>-<source>-<mod-id>/
//	    manifest.json
//	    mod_path/<path relative to the mod path>
//	    install_path/<path relative to the game root>
//
// whose manifest alone is enough to put every file back: it names each
// file's original absolute path, where it is kept, its size and why it was
// set aside. A file is moved by a rename, or - across filesystems - copied,
// checked against the original, and only then removed.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"golang.org/x/sys/unix"
)

// SetAsidePurposeReset is a reset installation's set-aside: the files a
// mod made at runtime, moved before its files are installed again (#689).
const SetAsidePurposeReset = "reset"

// SetAsidePurposeEdited is a set-aside of the files the user edited in a
// mod's cached copy, kept as copies because the flow deleted or wrote over
// that copy (#702, edits.go).
const SetAsidePurposeEdited = "edited"

// setAsidePurposeFreshInstall is SetAsidePurposeReset's value before #694
// renamed "fresh install" to "reset installation": builds of develop
// between the two wrote it, and readSetAsideManifest reads it as
// SetAsidePurposeReset so those set-asides stay restorable.
const setAsidePurposeFreshInstall = "fresh-install"

// modSetAsideDirName is the store's folder under the data dir (the
// originals store's own set-aside/ is a different folder, under
// snapshots/), and setAsideManifestName each set-aside's manifest.
const (
	modSetAsideDirName   = "set-aside"
	setAsideManifestName = "manifest.json"
	setAsideFormat       = 1
)

// SetAsideManifest is one set-aside's record, kept beside its files: enough
// to put every file back with nothing else read.
type SetAsideManifest struct {
	// Format is the manifest's own version.
	Format int `json:"format"`
	// Purpose is why the files were set aside: SetAsidePurposeReset or
	// SetAsidePurposeEdited.
	Purpose string `json:"purpose"`
	// GameID, Profile and the mod fields name what the files belonged to.
	GameID     string `json:"game_id"`
	Profile    string `json:"profile"`
	SourceID   string `json:"source_id"`
	ModID      string `json:"mod_id"`
	ModName    string `json:"mod_name,omitempty"`
	ModVersion string `json:"mod_version,omitempty"`
	// CreatedAt is when the files were set aside, in UTC.
	CreatedAt time.Time `json:"created_at"`
	// Files is every file set aside, in deploy-path order.
	Files []SetAsideFile `json:"files"`
}

// SetAsideFile is one file of a set-aside.
type SetAsideFile struct {
	// Root and Path are the file's deploy path: Path relative to Root, in
	// slash form (Root absent for the mod_path).
	Root domain.DeployRoot `json:"root,omitzero"`
	Path string            `json:"path"`
	// Original is the absolute path the file was moved from, and is put
	// back to.
	Original string `json:"original"`
	// Stored is where it is kept, relative to the set-aside's folder.
	Stored string `json:"stored"`
	// Size is its length in bytes.
	Size int64 `json:"size"`
	// Reason is the attribution's (Leftover.Reason), Rule its adapter
	// convention.
	Reason string `json:"reason"`
	Rule   string `json:"rule,omitempty"`
}

// String is f's deploy path as a person reads it.
func (f SetAsideFile) String() string {
	return domain.DeployPath{Root: f.Root, Rel: filepath.FromSlash(f.Path)}.String()
}

// setAsideRoot is the store's folder for gameID.
func (s *Service) setAsideRoot(gameID string) string {
	return filepath.Join(s.dataDir, modSetAsideDirName, gameID)
}

// setAside is one set-aside being written: its folder and its manifest.
type setAside struct {
	dir      string
	manifest SetAsideManifest
	// moved records, for undo, whether each file was renamed (true) or
	// copied (false).
	moved []bool
	// ownCopyAt, when set, reports whether a file's original path holds
	// lmm's own deployed copy of the mod (#689 re-review 2): there the
	// undo puts an edited file back over it, as it was before.
	ownCopyAt func(SetAsideFile) bool
	// copiedIn marks, by Stored, a file copied into the set-aside rather
	// than moved (Leftover.from): its original never left, so an undo
	// only drops the copy.
	copiedIn map[string]bool
}

// setAsideFiles moves files - each an absolute original path with the
// Leftover that named it - into a new set-aside under purpose. It moves
// what it can: a file that is no longer a regular file is skipped (and
// reported in skipped), and the first failure to move stops the walk with
// the files already moved kept and recorded. The manifest is written
// before the first move and after the last, so a set-aside interrupted
// half-way still names every file it might hold.
//
// It is called with nothing to move only by mistake: it returns nil then.
func (s *Service) setAsideFiles(game *domain.Game, purpose, profile string, mod *domain.InstalledMod, files []Leftover, now time.Time) (sa *setAside, skipped []string, err error) {
	if len(files) == 0 {
		return nil, nil, nil
	}
	if s.dataDir == "" {
		return nil, nil, errors.New("lmm has no data directory to set files aside in")
	}
	root := s.setAsideRoot(game.ID)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, nil, fmt.Errorf("creating the set-aside folder: %w", err)
	}
	now = now.UTC()
	base := fmt.Sprintf("%s-%s-%s", now.Format("20060102T150405Z"), safeSegment(mod.SourceID), safeSegment(mod.ID))
	dir := filepath.Join(root, base)
	for n := 2; ; n++ {
		err := os.Mkdir(dir, 0o755)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, nil, fmt.Errorf("creating the set-aside folder: %w", err)
		}
		dir = filepath.Join(root, fmt.Sprintf("%s-%d", base, n))
	}
	sa = &setAside{dir: dir, manifest: SetAsideManifest{
		Format: setAsideFormat, Purpose: purpose, GameID: game.ID, Profile: profile,
		SourceID: mod.SourceID, ModID: mod.ID, ModName: mod.Name, ModVersion: mod.Version,
		CreatedAt: now, Files: []SetAsideFile{},
	}}
	planned := make([]SetAsideFile, 0, len(files))
	from := map[string]string{}
	for _, l := range files {
		if l.from != "" {
			from[filepath.ToSlash(filepath.Join(l.Root.String(), l.DeployPath().Rel))] = l.from
		}
		dp := l.DeployPath()
		planned = append(planned, SetAsideFile{
			Root: l.Root, Path: l.Path, Original: deployTarget(game, dp),
			Stored: filepath.ToSlash(filepath.Join(l.Root.String(), dp.Rel)),
			Size:   l.Size, Reason: l.Reason, Rule: l.Rule,
		})
	}
	// Written first with every file it may hold: an interruption leaves a
	// manifest naming them, and a restore skips the ones never moved.
	sa.manifest.Files = planned
	if err := sa.writeManifest(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, err
	}
	sa.manifest.Files = []SetAsideFile{}
	var moveErr error
	for _, f := range planned {
		src, copyIn := f.Original, from[f.Stored]
		if copyIn != "" {
			src = copyIn
		}
		info, err := os.Lstat(src)
		if err != nil || !info.Mode().IsRegular() {
			skipped = append(skipped, f.String())
			continue
		}
		var renamed bool
		if copyIn != "" {
			err = copyInto(src, filepath.Join(dir, filepath.FromSlash(f.Stored)))
			if err == nil {
				if sa.copiedIn == nil {
					sa.copiedIn = map[string]bool{}
				}
				sa.copiedIn[f.Stored] = true
			}
		} else {
			renamed, err = moveFile(f.Original, filepath.Join(dir, filepath.FromSlash(f.Stored)))
		}
		if err != nil {
			moveErr = fmt.Errorf("setting aside %s: %w", f, err)
			break
		}
		f.Size = info.Size()
		sa.manifest.Files = append(sa.manifest.Files, f)
		sa.moved = append(sa.moved, renamed)
	}
	if err := sa.writeManifest(); err != nil && moveErr == nil {
		moveErr = err
	}
	if len(sa.manifest.Files) == 0 {
		_ = os.RemoveAll(dir)
		return nil, skipped, moveErr
	}
	// A copied file's original never left, so its folder is not judged.
	s.pruneEmptyLeftoverDirs(game, slices.DeleteFunc(slices.Clone(sa.manifest.Files), func(f SetAsideFile) bool { return sa.copiedIn[f.Stored] }))
	return sa, skipped, moveErr
}

// undo puts every file sa moved back where it was and removes the
// set-aside: a flow that failed after setting files aside leaves the game
// directory as it found it. A file it cannot put back stays in the store,
// named by the manifest, and is reported.
func (sa *setAside) undo() error {
	if sa == nil {
		return nil
	}
	var errs []error
	kept := []SetAsideFile{}
	for _, f := range sa.manifest.Files {
		if sa.copiedIn[f.Stored] {
			// Its original never left: only the copy goes.
			if err := os.Remove(filepath.Join(sa.dir, filepath.FromSlash(f.Stored))); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, fmt.Errorf("%s: %w", f, err))
				kept = append(kept, f)
			}
			continue
		}
		err := restoreSetAsideFile(sa.dir, f)
		if errors.Is(err, errSetAsideOccupied) && f.Reason == LeftoverEdited && sa.ownCopyAt != nil && sa.ownCopyAt(f) {
			err = restoreSetAsideFileOver(sa.dir, f)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f, err))
			kept = append(kept, f)
		}
	}
	sa.manifest.Files = kept
	if len(kept) == 0 {
		return errors.Join(append(errs, os.RemoveAll(sa.dir))...)
	}
	return errors.Join(append(errs, sa.writeManifest())...)
}

// writeManifest writes sa's manifest atomically.
func (sa *setAside) writeManifest() error {
	return writeSetAsideManifest(sa.dir, &sa.manifest)
}

// writeSetAsideManifest writes m as dir's manifest, by a rename.
func writeSetAsideManifest(dir string, m *SetAsideManifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, setAsideManifestName+".*")
	if err != nil {
		return fmt.Errorf("writing the set-aside manifest: %w", err)
	}
	_, werr := tmp.Write(append(data, '\n'))
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("writing the set-aside manifest: %w", err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, setAsideManifestName)); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("writing the set-aside manifest: %w", err)
	}
	return nil
}

// readSetAsideManifest reads dir's manifest. A purpose written before #694
// (setAsidePurposeFreshInstall) reads as SetAsidePurposeReset.
func readSetAsideManifest(dir string) (*SetAsideManifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, setAsideManifestName))
	if err != nil {
		return nil, err
	}
	var m SetAsideManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("reading %s: %w", filepath.Join(dir, setAsideManifestName), err)
	}
	if m.Purpose == setAsidePurposeFreshInstall {
		m.Purpose = SetAsidePurposeReset
	}
	return &m, nil
}

// restoreSetAsideFile moves f from the set-aside in dir back to its
// original path. It refuses an occupied original path, and creates the
// folders on the way.
func restoreSetAsideFile(dir string, f SetAsideFile) error {
	if _, err := os.Lstat(f.Original); err == nil {
		return errSetAsideOccupied
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.Original), 0o755); err != nil {
		return err
	}
	_, err := moveFile(filepath.Join(dir, filepath.FromSlash(f.Stored)), f.Original)
	return err
}

// copyInto copies the regular file src to dst, which must not exist,
// through a verified temporary copy beside dst (copyToTemp): src stays.
func copyInto(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := copyToTemp(src, filepath.Dir(dst))
	if err != nil {
		return err
	}
	if err := renameNoReplace(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s already exists", dst)
		}
		return err
	}
	syncDir(filepath.Dir(dst))
	return nil
}

// errSetAsideOccupied is a set-aside file whose original path holds
// something now.
var errSetAsideOccupied = errors.New("something is there now")

// restoreSetAsideFileOver puts f back over what is at its original path -
// for an edited file whose path holds lmm's own copy of the mod, which the
// caller has judged (#689 re-review 2). The file is moved to a new name
// beside the original first (moveFile: across filesystems a verified
// copy), then renamed over it in one step, so the path never lacks a
// file; a failure puts it back in the store.
func restoreSetAsideFileOver(dir string, f SetAsideFile) error {
	stored := filepath.Join(dir, filepath.FromSlash(f.Stored))
	tmpFile, err := os.CreateTemp(filepath.Dir(f.Original), ".lmm-restore-*")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	_ = tmpFile.Close()
	if err := os.Remove(tmp); err != nil {
		return err
	}
	if _, err := moveFile(stored, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, f.Original); err != nil {
		if _, berr := moveFile(tmp, stored); berr != nil {
			return errors.Join(err, fmt.Errorf("it is at %s: %w", tmp, berr))
		}
		return err
	}
	syncDir(filepath.Dir(f.Original))
	return nil
}

// moveFile moves the regular file src to dst, creating dst's folder and
// refusing to replace anything at dst. A rename does it within one
// filesystem; across two, the file is copied to a temporary name beside
// dst, the copy checked against the original and synced, renamed into
// place, and only then the original removed - so a crash at any point
// leaves the original whole, and never a partial file under dst's name.
// renamed reports which.
func moveFile(src, dst string) (renamed bool, err error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	err = renameNoReplace(src, dst)
	if err == nil {
		syncDir(filepath.Dir(dst))
		return true, nil
	}
	if errors.Is(err, fs.ErrExist) {
		return false, fmt.Errorf("%s already exists", dst)
	}
	if !errors.Is(err, syscall.EXDEV) {
		return false, err
	}
	tmp, err := copyToTemp(src, filepath.Dir(dst))
	if err != nil {
		return false, err
	}
	if err := renameNoReplace(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		if errors.Is(err, fs.ErrExist) {
			return false, fmt.Errorf("%s already exists", dst)
		}
		return false, err
	}
	syncDir(filepath.Dir(dst))
	if err := os.Remove(src); err != nil {
		// The original stays where it was; the verified copy goes.
		_ = os.Remove(dst)
		return false, err
	}
	return false, nil
}

// renameNoReplace renames src to dst unless something is at dst: the
// kernel's renameat2(RENAME_NOREPLACE), so nothing that appears at dst
// between a check and the rename is ever replaced. A filesystem without
// it gets a hard link and an unlink, which refuse an existing dst the
// same way. A variable, so a test can stand in a rename across
// filesystems.
var renameNoReplace = func(src, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	if err == nil {
		return nil
	}
	if !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EOPNOTSUPP) {
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
	if err := os.Link(src, dst); err != nil {
		return err
	}
	if err := os.Remove(src); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

// syncDir flushes dir's entries to disk, so a rename into it survives a
// crash; best effort.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// copyToTemp copies the regular file src to a new temporary file in dir -
// mode and modification time kept, synced - checks the copy's content
// against the original, and returns its path. On any failure nothing is
// left in dir.
func copyToTemp(src, dir string) (tmp string, err error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", src)
	}
	out, err := os.CreateTemp(dir, ".lmm-move-*")
	if err != nil {
		return "", err
	}
	tmp = out.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	_, cerr := io.Copy(out, in)
	merr := out.Chmod(info.Mode().Perm())
	serr := out.Sync()
	clerr := out.Close()
	if err := errors.Join(cerr, merr, serr, clerr); err != nil {
		return "", err
	}
	_ = os.Chtimes(tmp, info.ModTime(), info.ModTime())
	want, wantSize, err := hashFile(src)
	if err != nil {
		return "", err
	}
	got, gotSize, err := hashFile(tmp)
	if err != nil {
		return "", err
	}
	if want != got || wantSize != gotSize {
		return "", fmt.Errorf("the copy of %s does not match the original", src)
	}
	return tmp, nil
}

// pruneEmptyLeftoverDirs removes the folders moving files emptied: each
// moved file's folder, then its parents, while empty - stopping at a deploy
// root, at any folder lmm holds a baseline for (one it deploys into, whose
// emptiness is the uninstall's to judge), and at one where the game's mods
// install (gamesOwnFolder).
func (s *Service) pruneEmptyLeftoverDirs(game *domain.Game, files []SetAsideFile) {
	ctx := context.Background()
	ad, err := s.AdapterFor(game)
	if err != nil {
		ad = nil
	}
	keep := gamesOwnFolder(ctx, s.db, s.logger(), game, ad)
	seen := map[string]bool{}
	for _, f := range files {
		root := deployRootDir(game, f.DeployPath())
		if root == "" {
			continue
		}
		for dir := filepath.Dir(f.Original); dir != root && strings.HasPrefix(dir, root+string(filepath.Separator)); dir = filepath.Dir(dir) {
			if seen[dir] {
				break
			}
			seen[dir] = true
			if b, err := s.db.DirBaseline(ctx, game.ID, dir); err != nil || b != nil {
				break
			}
			if keep != nil && keep(dir) {
				break
			}
			if err := removeEmptyDir(ctx, s.db, s.logger(), game.ID, dir); err != nil {
				break
			}
		}
	}
}

// DeployPath is f's deploy path.
func (f SetAsideFile) DeployPath() domain.DeployPath {
	return domain.DeployPath{Root: f.Root, Rel: filepath.FromSlash(f.Path)}
}

// safeSegment is s made safe as one path segment of a set-aside's folder
// name.
func safeSegment(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 || r == ':' {
			return '_'
		}
		return r
	}, s)
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	return s
}

// setAsidesFor is every set-aside of game for the mod sourceID/modID (any
// source when sourceID is empty), newest first. An unreadable manifest is
// skipped.
func (s *Service) setAsidesFor(gameID, sourceID, modID string) ([]setAsideEntry, error) {
	root := s.setAsideRoot(gameID)
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []setAsideEntry
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		m, err := readSetAsideManifest(dir)
		if err != nil || m.ModID != modID || sourceID != "" && m.SourceID != sourceID {
			continue
		}
		out = append(out, setAsideEntry{dir: dir, manifest: m})
	}
	slices.SortFunc(out, func(a, b setAsideEntry) int {
		if c := b.manifest.CreatedAt.Compare(a.manifest.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.dir, a.dir)
	})
	return out, nil
}

// setAsideEntry is one set-aside found on disk.
type setAsideEntry struct {
	dir      string
	manifest *SetAsideManifest
}

// HasSetAside reports whether game holds a set-aside for the mod
// sourceID/modID: what the web UI's "Restore set-aside files…" is shown
// for.
func (s *Service) HasSetAside(gameID, sourceID, modID string) bool {
	if s.dataDir == "" {
		return false
	}
	found, err := s.setAsidesFor(gameID, sourceID, modID)
	return err == nil && len(found) > 0
}
