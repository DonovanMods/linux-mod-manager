// Package core: originals.go is the ORIGINALS STORE - the half of #350 that
// has to happen before a snapshot is ever taken.
//
// Everything else lmm does is reconstructible. A deployed mod file comes
// back from the cache; a profile comes back from its YAML; an installed row
// comes back from the database. The ONE thing lmm cannot rebuild is a file
// it REPLACED: stock game content, or a file some other tool put there,
// overwritten by a deploy the user accepted or by a profile override. Once
// those bytes are gone they are gone, and `lmm purge` puts the directory
// back to "no mods", not back to "as shipped".
//
// So before any such write, the original is copied aside and recorded. Two
// call sites reach this, and between them they cover every replacing write
// in the product:
//
//   - Installer.Install/Replace, immediately before linker.Deploy - the
//     path EVERY mod-file deploy funnels through, whether it came from
//     `lmm install`, `lmm deploy`, an accepted Overwrite conflict, an
//     archive import, a profile switch/apply, or a DeployCompile game's
//     merged artifact (which deploys as an ordinary synthetic mod). That
//     is the generalisation #350 asks for, and it needed no per-format
//     code: the rule is "a deploy that replaces a file lmm does not own",
//     which subsumes the compile case wherever it actually arises - a game
//     whose mod_path IS its install directory, the shape #267's BepInEx
//     spike describes. (On Icarus specifically the base pak is only ever
//     READ - ResolveBaseArtifact points into Content/Data while the merged
//     artifact deploys into Content/Paks/mods - so nothing is replaced
//     there at all.)
//   - ApplyProfileOverrides, immediately before it writes an override over
//     a file in the game's install directory.
//
// LAYOUT. The whole store lives under <DataDir>/snapshots/<game-id>/
// _originals/ - manifest.json (the manifest) beside files/ (the stored
// bytes). The leading underscore is load-bearing: snapshot documents are
// <DataDir>/snapshots/<game-id>/<name>.json, and validSnapshotName refuses
// a leading "_", so NO snapshot name can ever name a file in the store.
// (Before review finding 1 the manifest was originals.json in that same
// directory, which `snapshot create --name originals` overwrote and
// `snapshot delete originals` removed. Nothing released has written either
// path, so there is no migration.) The stored tree is split by ROOT -
// files/mod_path/... and files/install_path/... - because the two call
// sites above resolve their relative paths against DIFFERENT directories
// (game.ModPath and game.InstallPath), and a single flat tree would
// silently conflate "Data/a.esp" under one with "Data/a.esp" under the
// other.
//
// FIRST ORIGINAL WINS. Capture is idempotent per (root, relative path): a
// path already in the manifest is left alone. The second write's "original"
// is lmm's OWN first write, so overwriting the stored copy would replace
// the only surviving stock bytes with a mod's.
package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// OriginalRoot names which of a game's directories an original's relative
// path is relative to. It is a wire value (the manifest, and every
// snapshot document that carries the originals in force), so it is typed
// rather than a bare string: a stray "modpath" cannot compile into a switch.
type OriginalRoot string

const (
	// OriginalRootModPath means the path is relative to game.ModPath - the
	// root every mod-file deploy writes under.
	OriginalRootModPath OriginalRoot = "mod_path"
	// OriginalRootInstallPath means the path is relative to
	// game.InstallPath - the root a profile override writes under.
	OriginalRootInstallPath OriginalRoot = "install_path"
	// OriginalRootPrefix means the path is relative to the game's prefix
	// user directory (#636, domain.ResolvedPrefix.UserDir) - the root a
	// .pak mod Baldur's Gate 3 loads from its prefix deploys under.
	OriginalRootPrefix OriginalRoot = "prefix"
)

// String returns the root's wire name.
func (r OriginalRoot) String() string { return string(r) }

// MarshalText implements encoding.TextMarshaler.
func (r OriginalRoot) MarshalText() ([]byte, error) { return []byte(r), nil }

// UnmarshalText implements encoding.TextUnmarshaler, refusing a root this
// build does not know rather than carrying it forward as a directory name.
func (r *OriginalRoot) UnmarshalText(b []byte) error {
	switch OriginalRoot(b) {
	case OriginalRootModPath, OriginalRootInstallPath, OriginalRootPrefix:
		*r = OriginalRoot(b)
		return nil
	default:
		return fmt.Errorf("unknown original root %q", b)
	}
}

// Op values recorded on an OriginalFile. They name the KIND of write that
// replaced the file, not the command that drove it: every mod-file deploy
// arrives through one code path whatever flow called it, and the mod
// identity recorded beside it is the more useful provenance anyway.
const (
	// OriginalOpDeploy means a mod's file was deployed over it.
	OriginalOpDeploy = "deploy"
	// OriginalOpProfileOverride means a profile's configuration override
	// was written over it.
	OriginalOpProfileOverride = "profile_override"
)

// OriginalFile is one manifest row: a file lmm replaced, and enough to put
// it back and to say what replaced it.
type OriginalFile struct {
	// Root says which game directory RelativePath is relative to.
	Root OriginalRoot `json:"root"`
	// RelativePath is the file's path under Root, in slash form on the
	// wire so a manifest is portable.
	RelativePath string `json:"relative_path"`
	// SHA256 is the stored copy's checksum, hex-encoded. A restore
	// re-hashes the stored copy and refuses to write one that does not
	// match, rather than putting corrupted bytes into a game directory.
	SHA256 string `json:"sha256"`
	// Size is the original's length in bytes.
	Size int64 `json:"size"`
	// Mode is the original's PERMISSION bits (info.Mode().Perm()), so an
	// executable file lmm replaced comes back executable (review finding
	// 6). Additive and omitzero: a row written before this build carries
	// none, and a restore falls back to 0644 for it. The type is uint32
	// because a wire document should not encode Go's fs.FileMode bit
	// layout.
	Mode uint32 `json:"mode,omitzero"`
	// CapturedAt is when the copy was taken.
	CapturedAt time.Time `json:"captured_at"`
	// Op is OriginalOpDeploy or OriginalOpProfileOverride.
	Op string `json:"op"`
	// SourceID/ModID name the mod whose file replaced it, for the deploy
	// op. Empty for a profile override, which belongs to no mod.
	SourceID string `json:"source_id,omitempty"`
	ModID    string `json:"mod_id,omitempty"`
	// Profile is the profile that was active when the write happened.
	Profile string `json:"profile,omitempty"`
}

// originalsManifest is the on-disk manifest document. A named wrapper
// rather than a bare array so the file can grow a sibling member later
// without every existing manifest becoming unreadable.
type originalsManifest struct {
	Originals []OriginalFile `json:"originals"`
	// KeptUser is the mod-directory paths (slash form) a removal left in
	// place as the user's file and stopped tracking (#466 review F5), so
	// the deploy that later sets such a file aside to replace it says so.
	KeptUser []string `json:"kept_user,omitempty"`
	// KeptUserGameRoot is KeptUser for files under the game's
	// install_path (#629), relative to it, in slash form.
	KeptUserGameRoot []string `json:"kept_user_game_root,omitempty"`
	// KeptUserPrefix is KeptUser for files under the game's prefix user
	// directory (#636), relative to it, in slash form.
	KeptUserPrefix []string `json:"kept_user_prefix,omitempty"`
	// OverrideWrites is what a profile override last wrote at each file
	// under the game's install_path that is no mod's own (#631), so a
	// switch or an apply that takes the override away can tell the file
	// is still lmm's write before it puts the original back. Additive: an
	// older lmm ignores it, and drops it when it rewrites the manifest,
	// which costs only that later restore.
	OverrideWrites []overrideWrite `json:"override_writes,omitempty"`
	// OverrideCopies is the mod_path files (slash form) a profile
	// override replaced with an overridden copy (#630, #631): where a copy
	// an override left may still be, which under the copy method nothing
	// on disk tells apart from the mod's own file without hashing it.
	OverrideCopies []string `json:"override_copies,omitempty"`
	// OverrideCopiesGameRoot is OverrideCopies for files under the game's
	// install_path (#629), relative to it, in slash form.
	OverrideCopiesGameRoot []string `json:"override_copies_game_root,omitempty"`
	// OverrideCopiesPrefix is OverrideCopies for files under the game's
	// prefix user directory (#636). No override writes there today; the
	// list keeps the manifest total over every root.
	OverrideCopiesPrefix []string `json:"override_copies_prefix,omitempty"`
	// SetAside is the files lmm set aside before an override replaced
	// them where the game's original was kept already (#631): the user's
	// changed file, kept under set-aside/.
	SetAside []setAsideFile `json:"set_aside,omitempty"`
}

// overrideCopyList is the manifest's OverrideCopies list rel's root is kept
// in.
func (m *originalsManifest) overrideCopyList(rel domain.DeployPath) *[]string {
	switch rel.Root {
	case domain.RootInstallPath:
		return &m.OverrideCopiesGameRoot
	case domain.RootPrefix:
		return &m.OverrideCopiesPrefix
	}
	return &m.OverrideCopies
}

// keptUserList is the manifest's KeptUser list rel's root is kept in.
func (m *originalsManifest) keptUserList(rel domain.DeployPath) *[]string {
	switch rel.Root {
	case domain.RootInstallPath:
		return &m.KeptUserGameRoot
	case domain.RootPrefix:
		return &m.KeptUserPrefix
	}
	return &m.KeptUser
}

// originalsStore is one game's originals directory plus its manifest.
//
// Concurrency: the Service serializes mutations through beginOp, so only
// one flow captures at a time in production. The mutex is still here
// because a single flow's deploy loop and its override write are two
// separate callers into the same store, and a manifest is read-modify
// -written - so nothing about the correctness of "first original wins"
// should depend on the caller's serialization.
type originalsStore struct {
	dir string // <DataDir>/snapshots/<game-id>
	log *slog.Logger
	mu  sync.Mutex

	// warn is ServiceConfig.WarnWriter: the always-on user-facing channel
	// (review finding 5). A capture failure is the moment lmm is about to
	// overwrite an irreplaceable file and could not preserve it, and the
	// CLI's default --log-level is "off" - so the diagnostic logger alone
	// meant no output at all until the restore that could not put the file
	// back. nil is silent, which is what the white-box tests get.
	warn io.Writer
	// failures collects one line per capture that could not be taken since
	// the last drain, so the flow that is running can put them on its
	// result's Warnings as well (takeFailures).
	failures []string
	// unverified collects the paths removed since the last drain with no
	// fingerprint to check them against (#466); a drain reports them as
	// one line.
	unverified []unverifiedPath
	// handOffs is every shared path the running flow's removals handed to
	// the next mod in load order since the last drain (#633), one entry per
	// path: handed on again, it keeps the mod that first gave it up and
	// names the new heir, so a drain reports the final owner alone.
	handOffs []handedPath
	// kept is Installer.keptUser for every Installer of the running flow,
	// cleared by the same drain and at the end of every mutation
	// (Service.beginOp): a value is the fingerprinted record the path was
	// judged against and why it was kept.
	kept map[domain.DeployPath]keptFile
	// putBack is every path the running flow put a displaced file back at,
	// cleared with kept: what is there is not lmm's any more, whatever
	// another profile's record of the path says (#705).
	putBack map[domain.DeployPath]bool
	// replaced is every file the running flow kept since the last drain
	// because it was replaced or changed outside lmm (#683); a drain
	// reports them as one line per mod, and keeps the grouping in
	// lastReplaced for the flow's result (takeReplacedReport).
	replaced     []keptReplaced
	lastReplaced replacedReport
}

// snapshotsDirFor returns a game's snapshot directory,
// <DataDir>/snapshots/<game-id> - the one place the layout is spelled, so
// the originals store, `snapshot create` and `snapshot list` cannot
// disagree about where they live.
func snapshotsDirFor(dataDir, gameID string) string {
	return filepath.Join(dataDir, "snapshots", gameID)
}

// newOriginalsStore returns the store for gameID under dataDir. Nothing is
// created here: a game that never has a file replaced never grows a
// directory. A nil logger discards; a nil warn writer is silent.
func newOriginalsStore(dataDir, gameID string, log *slog.Logger, warn io.Writer) *originalsStore {
	if log == nil {
		log = discardLogger
	}
	return &originalsStore{dir: snapshotsDirFor(dataDir, gameID), log: log, warn: warn}
}

// noteFailure records a capture that could not be taken: onto the always-on
// user channel immediately, and onto the pending list for whichever flow
// drains it next (review finding 5).
//
// Non-fatal, still - a backup that blocks the operation it exists to
// protect is worse than no backup - but never silent.
func (s *originalsStore) noteFailure(msg string) {
	s.mu.Lock()
	s.failures = append(s.failures, msg)
	s.mu.Unlock()
	if s.warn != nil {
		fmt.Fprintf(s.warn, "warning: %s\n", msg) //nolint:errcheck // best effort; a warning that cannot be printed is not worth failing a deploy for
	}
}

// note records msg on the pending list alone, for the running flow to put on
// its result's Warnings: a path a removal or an overwrite left for another
// game (#445 gate 2, G2-1, heldPath), which that flow reports. Unlike
// noteFailure it is not echoed on the always-on channel - the flow's own
// Warnings are where it is read.
func (s *originalsStore) note(msg string) {
	s.mu.Lock()
	s.failures = append(s.failures, msg)
	s.mu.Unlock()
}

// noteReplaced records k on the running flow's grouped report (#683).
func (s *originalsStore) noteReplaced(k keptReplaced) {
	s.mu.Lock()
	s.replaced = append(s.replaced, k)
	s.mu.Unlock()
}

// takeReplacedReport is the grouping the last drain reported, cleared.
func (s *originalsStore) takeReplacedReport() replacedReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.lastReplaced
	s.lastReplaced = replacedReport{}
	return out
}

// rememberKept records that a removal left rel as the user's (#466).
func (s *originalsStore) rememberKept(rel domain.DeployPath, kf keptFile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kept == nil {
		s.kept = make(map[domain.DeployPath]keptFile)
	}
	s.kept[rel] = kf
}

// keptBefore reports whether a removal in the running flow left rel as the
// user's, and the record it was judged against.
func (s *originalsStore) keptBefore(rel domain.DeployPath) (keptFile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kf, ok := s.kept[rel]
	return kf, ok
}

// notePutBack records that the running flow put a displaced file back at
// rel.
func (s *originalsStore) notePutBack(rel domain.DeployPath) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.putBack == nil {
		s.putBack = make(map[domain.DeployPath]bool)
	}
	s.putBack[rel] = true
}

// putAnyBack reports whether the running flow put any displaced file back.
func (s *originalsStore) putAnyBack() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.putBack) > 0
}

// putBackBefore reports whether the running flow put a displaced file back
// at rel. A nil store never did.
func (s *originalsStore) putBackBefore(rel domain.DeployPath) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putBack[rel]
}

// noteHandOff records that a removal handed h.path on (#633). A path the
// flow already handed on keeps its first giver and takes the new heir.
func (s *originalsStore) noteHandOff(h handedPath) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for j := range s.handOffs {
		if s.handOffs[j].path == h.path && s.handOffs[j].profile == h.profile {
			s.handOffs[j].heir = h.heir
			return
		}
	}
	s.handOffs = append(s.handOffs, h)
}

// takeHandOffs drains the hand-off ledger.
func (s *originalsStore) takeHandOffs() []handedPath {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.handOffs
	s.handOffs = nil
	return out
}

// noteUnverified records rel as removed without a content check (#466);
// legacy says its records all predate schema v18.
func (s *originalsStore) noteUnverified(rel domain.DeployPath, legacy bool) {
	s.mu.Lock()
	s.unverified = append(s.unverified, unverifiedPath{rel: rel, legacy: legacy})
	s.mu.Unlock()
}

// markKeptUser records, in the manifest, that a removal left rel in place
// as the user's file and stopped tracking it (#466 review F5). Best effort:
// a mark that cannot be written costs only the warning takeKeptUser gives.
func (s *originalsStore) markKeptUser(path domain.DeployPath) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.read()
	rel := filepath.ToSlash(path.Rel)
	if err != nil {
		return
	}
	list := m.keptUserList(path)
	if slices.Contains(*list, rel) {
		return
	}
	*list = append(*list, rel)
	slices.Sort(*list)
	if err := s.write(m); err != nil {
		s.log.Debug("could not record a file lmm left as yours", "path", rel, "err", err)
	}
}

// takeKeptUser reports whether rel carries markKeptUser's mark, and clears
// it.
func (s *originalsStore) takeKeptUser(path domain.DeployPath) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.read()
	if err != nil {
		return false
	}
	rel := filepath.ToSlash(path.Rel)
	list := m.keptUserList(path)
	i := slices.Index(*list, rel)
	if i < 0 {
		return false
	}
	*list = slices.Delete(*list, i, i+1)
	if err := s.write(m); err != nil {
		s.log.Debug("could not clear the mark of a file lmm left as yours", "path", rel, "err", err)
	}
	return true
}

// forgetKept ends the running flow's memory of the files its removals
// kept (#466 review D3): a later flow judges them again, from the records.
// The notes it has not drained go too (re-review R6): a flow that failed
// before its drain reported its error, and the next flow's warnings are
// that flow's own.
func (s *originalsStore) forgetKept() {
	s.mu.Lock()
	s.kept, s.putBack, s.failures, s.unverified, s.handOffs = nil, nil, nil, nil, nil
	s.replaced, s.lastReplaced = nil, replacedReport{}
	s.mu.Unlock()
}

// takeFailures drains the pending capture failures, so a flow can put them
// on its own result's Warnings - and, after them, one line for every path
// removed unverified since the last drain. A note made twice - one path,
// one reason, from two passes of the same flow, such as `deploy --purge`'s
// purge and deploy (#466 re-review R5) - is reported once. It ends the
// flow's memory of the files its removals kept, too.
func (s *originalsStore) takeFailures() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	seen := make(map[string]bool, len(s.failures))
	for _, msg := range s.failures {
		if !seen[msg] {
			seen[msg] = true
			out = append(out, msg)
		}
	}
	out = append(out, unverifiedNotes(s.unverified)...)
	// #683: the files kept because they were replaced outside lmm, one
	// line per mod rather than one per file.
	if len(s.replaced) > 0 {
		s.lastReplaced = groupKeptReplaced(s.replaced)
		out = append(out, s.lastReplaced.lines()...)
	}
	s.failures, s.unverified, s.kept, s.putBack, s.replaced = nil, nil, nil, nil, nil
	return out
}

// holds reports whether the store already keeps an original of relPath
// under root - so a capture there would keep nothing (first original wins).
func (s *originalsStore) holds(root OriginalRoot, relPath string) (bool, error) {
	rel, err := cleanOriginalRelPath(relPath)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.read()
	if err != nil {
		return false, err
	}
	for _, existing := range m.Originals {
		if existing.Root == root && existing.RelativePath == rel {
			return true, nil
		}
	}
	return false, nil
}

// originalsStoreDirName is the store's own subdirectory of a game's
// snapshot directory. It starts with "_" because validSnapshotName refuses
// a leading underscore, which is what makes the store unreachable from the
// snapshot-name namespace (review finding 1).
const originalsStoreDirName = "_originals"

// storeDir is the store's own directory, <DataDir>/snapshots/<game>/_originals.
func (s *originalsStore) storeDir() string {
	return filepath.Join(s.dir, originalsStoreDirName)
}

// manifestPath is where the manifest lives.
func (s *originalsStore) manifestPath() string {
	return filepath.Join(s.storeDir(), "manifest.json")
}

// storedPath is where a captured original's bytes live.
func (s *originalsStore) storedPath(root OriginalRoot, relPath string) string {
	return filepath.Join(s.storeDir(), "files", string(root), filepath.FromSlash(relPath))
}

// list returns the manifest, oldest capture first. A store that has never
// captured anything returns no rows and no error - that is a normal state,
// not a missing file.
func (s *originalsStore) list() ([]OriginalFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.read()
	if err != nil {
		return nil, err
	}
	return m.Originals, nil
}

// read loads the manifest without taking the lock; callers hold it.
func (s *originalsStore) read() (originalsManifest, error) {
	var m originalsManifest
	data, err := os.ReadFile(s.manifestPath())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return m, nil
		}
		return m, fmt.Errorf("reading the originals manifest %s: %w", s.manifestPath(), err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("parsing the originals manifest %s: %w", s.manifestPath(), err)
	}
	return m, nil
}

// write replaces the manifest atomically - a temp file in the same
// directory, then a rename - so a crash mid-write cannot leave a manifest
// that names originals whose bytes are not all there, or truncate one that
// was complete.
func (s *originalsStore) write(m originalsManifest) error {
	if err := os.MkdirAll(s.storeDir(), 0700); err != nil {
		return fmt.Errorf("creating the originals store directory %s: %w", s.storeDir(), err)
	}
	data, err := json.Marshal(m, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return fmt.Errorf("encoding the originals manifest: %w", err)
	}
	tmp, err := os.CreateTemp(s.storeDir(), "manifest-*.json")
	if err != nil {
		return fmt.Errorf("creating a temporary originals manifest: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name) //nolint:errcheck // best effort; a successful rename removes it already
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing the originals manifest: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing the originals manifest: %w", err)
	}
	if err := os.Rename(name, s.manifestPath()); err != nil {
		return fmt.Errorf("replacing the originals manifest: %w", err)
	}
	return nil
}

// capture copies absPath aside and records it, unless there is nothing to
// capture. It answers nil - not an error - for every "nothing to do" case,
// because a caller about to deploy a file is not in a position to treat
// "the destination is empty" as a failure:
//
//   - the manifest already has this (root, relative path): first original
//     wins, and the stored copy is never replaced;
//   - absPath does not exist: nothing is being replaced;
//   - absPath is not a regular file: a symlink is lmm's own deployment (or
//     another manager's link), and a directory is not a file being
//     overwritten.
//
// A relative path that escapes its root is refused - a manifest is a list
// of things a restore will WRITE, so it must never be able to name
// something outside the game's directories.
func (s *originalsStore) capture(row OriginalFile, absPath string) error {
	rel, err := cleanOriginalRelPath(row.RelativePath)
	if err != nil {
		return err
	}
	row.RelativePath = rel

	info, err := os.Lstat(absPath)
	if err != nil || !info.Mode().IsRegular() {
		return nil //nolint:nilerr // nothing there to preserve; see the doc comment
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	m, err := s.read()
	if err != nil {
		return err
	}
	for _, existing := range m.Originals {
		if existing.Root == row.Root && existing.RelativePath == rel {
			return nil
		}
	}

	dest := s.storedPath(row.Root, rel)
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return fmt.Errorf("creating the originals directory for %s: %w", rel, err)
	}
	sum, size, err := copyAndHash(absPath, dest)
	if err != nil {
		return err
	}

	row.SHA256, row.Size = sum, size
	row.Mode = uint32(info.Mode().Perm())
	if row.CapturedAt.IsZero() {
		// Truncated to the second, for the same reason Snapshot.CreatedAt
		// is: a manifest's byte length should not depend on nanoseconds.
		row.CapturedAt = time.Now().UTC().Truncate(time.Second)
	}
	m.Originals = append(m.Originals, row)
	if err := s.write(m); err != nil {
		// The bytes are on disk but unrecorded, which a later capture
		// would silently treat as "not captured yet" and overwrite. Remove
		// them so the store stays consistent with its manifest.
		_ = os.Remove(dest)
		return err
	}
	s.log.Debug("stored the original of a file a write replaced",
		"root", row.Root, "path", rel, "op", row.Op, "sha256", row.SHA256)
	return nil
}

// cleanOriginalRelPath normalises a game-dir-relative path to slash form
// and refuses anything that is absolute, empty, or escapes its root.
func cleanOriginalRelPath(relPath string) (string, error) {
	cleaned := filepath.Clean(filepath.FromSlash(strings.TrimSpace(relPath)))
	if cleaned == "" || cleaned == "." || filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("original path %q is not a relative path inside the game directory", relPath)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("original path %q escapes the game directory", relPath)
	}
	return filepath.ToSlash(cleaned), nil
}

// copyAndHash copies src to dst and returns the content's hex SHA-256 and
// its length, hashing the bytes as they are written so the file is read
// once. dst is created 0600: an original may be game content the user's
// own umask would have made group-readable, and nothing else needs it.
func copyAndHash(src, dst string) (sum string, size int64, err error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, fmt.Errorf("reading %s: %w", src, err)
	}
	defer in.Close() //nolint:errcheck // read-only

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return "", 0, fmt.Errorf("creating %s: %w", dst, err)
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, h), in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return "", 0, fmt.Errorf("copying %s to %s: %w", src, dst, copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return "", 0, fmt.Errorf("closing %s: %w", dst, closeErr)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// hashFile returns path's hex SHA-256 and length. Used by `snapshot
// create` for the deployed-files manifest and by a restore to verify a
// stored original before writing it back.
func hashFile(path string) (sum string, size int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, fmt.Errorf("reading %s: %w", path, err)
	}
	defer f.Close() //nolint:errcheck // read-only

	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, fmt.Errorf("hashing %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// originalsStoreFor returns the originals store for game, or nil when this
// Service has no data directory to keep one in (a struct-literal Service in
// a white-box test). A nil store makes every capture a no-op, which is what
// keeps those tests working unchanged.
func (s *Service) originalsStoreFor(gameID string) *originalsStore {
	if s == nil || s.dataDir == "" {
		return nil
	}
	// MEMOISED per game. Two callers in one flow - the Installer's deploy
	// loop and applyProfileOverrides - must share a store, or a capture
	// failure recorded by one would not be drained by the other (review
	// finding 5). It also means "first original wins" is serialized by one
	// mutex per game rather than one per call.
	s.originalsMu.Lock()
	defer s.originalsMu.Unlock()
	if store, ok := s.originalsStores[gameID]; ok {
		return store
	}
	store := newOriginalsStore(s.dataDir, gameID, s.logger(), s.warnWriter)
	if s.originalsStores == nil {
		s.originalsStores = map[string]*originalsStore{}
	}
	s.originalsStores[gameID] = store
	return store
}

// forgetKeptFiles ends every game's memory of the files the running flow's
// removals kept, and its undrained notes (originalsStore.forgetKept).
func (s *Service) forgetKeptFiles() {
	if s == nil {
		return
	}
	s.originalsMu.Lock()
	stores := make([]*originalsStore, 0, len(s.originalsStores))
	for _, store := range s.originalsStores {
		stores = append(stores, store)
	}
	s.originalsMu.Unlock()
	for _, store := range stores {
		store.forgetKept()
	}
}

// takeCaptureWarnings drains gameID's pending originals failures onto
// warnings and emits one WarningEvent each, so a failed capture is visible
// at DEFAULT verbosity in every frontend (review finding 5). No-op when
// there is no store or nothing failed.
//
// "Capture" is the historical name; the pending list holds failed PUT-BACKS
// too (ruling (a)), which is why the removal flows drain it as well - a
// purge and an uninstall through re-review finding N2 - and the paths a
// removal or an overwrite left for another game (#445 gate 2, G2-1).
func (s *Service) takeCaptureWarnings(gameID string, op Op, phase DeployPhase, warnings *[]string, emit func(Event)) {
	store := s.originalsStoreFor(gameID)
	if store == nil {
		return
	}
	// #633: and, after them, the shared paths handed to the next mod in
	// load order, each by its final owner.
	msgs := append(store.takeFailures(), s.handOffWarnings(gameID, store.takeHandOffs())...)
	for _, msg := range msgs {
		*warnings = append(*warnings, msg)
		if emit != nil {
			emit(WarningEvent{Scope: Scope{Op: op}, Phase: phase, Message: msg})
		}
	}
}

// restore writes a stored original back to absPath, verifying the stored
// copy's checksum first.
//
// The verification is the point: a stored original is the only surviving
// copy of stock content, and writing a corrupted copy into a game
// directory would turn "lmm kept your original" into "lmm broke your
// install". A mismatch or a missing stored copy is reported, never written.
func (s *originalsStore) restore(row OriginalFile, absPath string) error {
	// ALREADY back? Then this is done, whatever the store still holds.
	// A restore purges first, and a purge now puts each original back as it
	// removes the file that replaced it (coordinator ruling (a) on the
	// review's note 13), taking the stored copy with it - so by the time
	// the originals stage runs, the file it is there to write is often
	// already exactly right. Reporting that as "the stored copy is
	// missing" would turn a correct restore into a partial one.
	if row.SHA256 != "" {
		if sum, _, err := hashFile(absPath); err == nil && sum == row.SHA256 {
			return applyOriginalMode(absPath, row)
		}
	}

	stored := s.storedPath(row.Root, row.RelativePath)
	sum, _, err := hashFile(stored)
	if err != nil {
		return fmt.Errorf("reading the stored original of %s: %w", row.RelativePath, err)
	}
	if row.SHA256 != "" && sum != row.SHA256 {
		return fmt.Errorf("the stored original of %s does not match its recorded checksum (%s, expected %s); it is not safe to write back",
			row.RelativePath, sum, row.SHA256)
	}
	// An original under the game's install_path (#629 - a stock d3d11.dll
	// a game-root mod file replaced, or a file a profile override wrote
	// over) goes back the way lmm's own game-root files are written:
	// beneath the install_path only, through the no-follow walk.
	if row.Root == OriginalRootInstallPath {
		if base, ok := baseOf(absPath, row.RelativePath); ok {
			return restoreContained(row, stored, base, absPath)
		}
	}
	// #636: one under the prefix's user directory - a user's own .pak a
	// mod's replaced - goes back the way lmm's prefix files are written:
	// the user directory re-checked, then the case-insensitive no-follow
	// walk beneath it. It never goes back any other way.
	if row.Root == OriginalRootPrefix {
		return restorePrefixContained(row, stored, absPath)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0755); err != nil {
		return fmt.Errorf("creating the directory for %s: %w", row.RelativePath, err)
	}
	// The destination may still hold the mod file that replaced it - a
	// symlink into the cache, which a plain write would follow and thereby
	// CORRUPT THE CACHE ENTRY. Remove it first.
	if err := os.Remove(absPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("clearing %s before restoring the original: %w", absPath, err)
	}
	if _, _, err := copyAndHash(stored, absPath); err != nil {
		return err
	}
	// The stored copy is 0600 (it may be game content the user's umask
	// would have widened); what goes BACK into a game directory is the
	// mode the file HAD - review finding 6: an unconditional 0644 came
	// back non-executable, which for the mod_path == install_path shape
	// this store exists to cover means launcher scripts, wrappers and
	// shipped binaries. 0644 remains the fallback for a row written before
	// the mode was recorded.
	return applyOriginalMode(absPath, row)
}

// baseOf is the directory absPath is rel under: absPath with rel's
// components taken off its end, when they are its end.
func baseOf(absPath, rel string) (string, bool) {
	clean, relOS := filepath.Clean(absPath), filepath.Clean(filepath.FromSlash(rel))
	if relOS == "." || !strings.HasSuffix(clean, string(filepath.Separator)+relOS) {
		return "", false
	}
	return strings.TrimSuffix(clean, string(filepath.Separator)+relOS), true
}

// restoreContained writes the stored original back at absPath, beneath
// base, through rootLinker's contained walk: a folder on the way that is a
// link is refused, and whatever is at absPath (lmm's link into the cache,
// its copy) is replaced by a rename, never written through.
//
// A profile override's original (OriginalOpProfileOverride) goes back by
// the override write's own rule (rootLinker.followInRoot): a folder that is
// a link staying inside the install_path is followed, as it was when the
// override was written and as v2.3.0 restored it. A game-root mod file's
// original is held to the strict rule.
func restoreContained(row OriginalFile, stored, base, absPath string) error {
	rl := rootLinker{root: base, followInRoot: row.Op == OriginalOpProfileOverride}
	dir, name, err := rl.open(absPath, true)
	if err != nil {
		return fmt.Errorf("restoring the original of %s: %w", row.RelativePath, err)
	}
	defer func() { _ = dir.Close() }()
	st, exists, err := lstatAt(dir, name)
	if err != nil {
		return err
	}
	if exists && !isRegularOrLink(st) {
		return fmt.Errorf("restoring the original of %s: %w", row.RelativePath, errNotRegularTarget)
	}
	mode := fs.FileMode(0644)
	if row.Mode != 0 {
		mode = fs.FileMode(row.Mode).Perm()
	}
	if err := copyAt(dir, name, stored, mode); err != nil {
		return fmt.Errorf("restoring the original of %s: %w", row.RelativePath, err)
	}
	return nil
}

// restorePrefixContained writes the stored original of a prefix file back
// at absPath through a rootLinker held to the prefix user directory absPath
// is under (#636). The prefix is read back from that directory's own path
// (prefixOfUserDir), so the restore re-checks the very user directory it
// writes beneath. absPath is deployTarget's answer, whose directories carry
// their on-disk spelling, so the original lands beside the name it was
// captured from.
func restorePrefixContained(row OriginalFile, stored, absPath string) error {
	base, ok := prefixBaseOf(absPath, row.RelativePath)
	if !ok {
		return fmt.Errorf("restoring the original of %s: %s is not where a prefix file goes", row.RelativePath, absPath)
	}
	prefix, ok := prefixOfUserDir(base)
	if !ok {
		return fmt.Errorf("restoring the original of %s: %s is not a prefix user directory", row.RelativePath, base)
	}
	rl := rootLinker{root: base, prefix: prefix}
	dir, name, err := rl.open(absPath, true)
	if err != nil {
		return fmt.Errorf("restoring the original of %s: %w", row.RelativePath, err)
	}
	defer func() { _ = dir.Close() }()
	st, exists, err := lstatAt(dir, name)
	if err != nil {
		return err
	}
	if exists && !isRegularOrLink(st) {
		return fmt.Errorf("restoring the original of %s: %w", row.RelativePath, errNotRegularTarget)
	}
	mode := fs.FileMode(0644)
	if row.Mode != 0 {
		mode = fs.FileMode(row.Mode).Perm()
	}
	if err := copyAt(dir, name, stored, mode); err != nil {
		return fmt.Errorf("restoring the original of %s: %w", row.RelativePath, err)
	}
	return nil
}

// prefixBaseOf is baseOf for a prefix path, whose directories absPath may
// spell in another case than rel does (prefixTarget): absPath with as many
// components taken off its end as rel has.
func prefixBaseOf(absPath, rel string) (string, bool) {
	clean := filepath.Clean(absPath)
	n := len(strings.Split(filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel))), "/"))
	for range n {
		parent := filepath.Dir(clean)
		if parent == clean {
			return "", false
		}
		clean = parent
	}
	return clean, true
}

// applyOriginalMode puts row's recorded permission bits back on absPath,
// falling back to 0644 for a row written before the mode was recorded
// (review finding 6).
func applyOriginalMode(absPath string, row OriginalFile) error {
	mode := fs.FileMode(0644)
	if row.Mode != 0 {
		mode = fs.FileMode(row.Mode).Perm()
	}
	if err := os.Chmod(absPath, mode); err != nil {
		return fmt.Errorf("setting permissions on the restored %s: %w", row.RelativePath, err)
	}
	return nil
}

// release puts back the original recorded for (root, relPath) at absPath,
// for the moment lmm REMOVES the file that replaced it - an uninstall, a
// purge, a convergence, or the rollback of a failed install.
//
// Coordinator ruling on review note 13. "Undo what lmm did" has to include
// the file lmm displaced: without this, an ordinary uninstall left a HOLE
// where stock content used to be, and the only way back was `snapshot
// restore`, which is a whole-state operation nobody wants for one mod.
// `snapshot restore` stays the whole-state path; this is the per-file one.
//
// The manifest row survives until the bytes are actually back in place: a
// restore that fails leaves the row (and the stored copy) exactly where a
// later `snapshot restore` can still find them. Once the original IS back,
// the row goes - lmm no longer holds the only copy, and a later deploy over
// that same file captures it afresh.
//
// Returns whether anything was put back. A row this store has never heard
// of is (false, nil), not an error: most removals are of files that
// replaced nothing.
func (s *originalsStore) release(root OriginalRoot, relPath, absPath string) (bool, error) {
	rel, err := cleanOriginalRelPath(relPath)
	if err != nil {
		return false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	m, err := s.read()
	if err != nil {
		return false, err
	}
	idx := -1
	for j, existing := range m.Originals {
		if existing.Root == root && existing.RelativePath == rel {
			idx = j
			break
		}
	}
	if idx < 0 {
		return false, nil
	}
	row := m.Originals[idx]
	if err := s.restore(row, absPath); err != nil {
		return false, err
	}

	stored := s.storedPath(row.Root, row.RelativePath)
	m.Originals = append(m.Originals[:idx:idx], m.Originals[idx+1:]...)
	if err := s.write(m); err != nil {
		// The file is back; the row merely outlives it. A later
		// `snapshot restore` would rewrite identical bytes over it, which
		// is harmless - so this is reported, not fatal.
		return true, err
	}
	_ = os.Remove(stored) //nolint:errcheck // the record is what matters; orphaned bytes are inert
	return true, nil
}

// verify reports whether row's stored copy is present and matches its
// recorded checksum, so a PLAN can say what a restore would do without
// writing anything.
func (s *originalsStore) verify(row OriginalFile) error {
	stored := s.storedPath(row.Root, row.RelativePath)
	sum, _, err := hashFile(stored)
	if err != nil {
		return err
	}
	if row.SHA256 != "" && sum != row.SHA256 {
		return fmt.Errorf("checksum %s does not match the recorded %s", sum, row.SHA256)
	}
	return nil
}
