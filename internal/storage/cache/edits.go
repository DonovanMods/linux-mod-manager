package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SumsName is an entry's record of what lmm wrote into it (#702): each
// member's checksum, size and modification time as committed. Under the
// symlink method the file in the game folder IS the cached member, so a
// user's edit of it changes the entry, and nothing else can tell the edit
// from the mod's own content. Reserved (ReservedPrefix), so it is never
// listed, sized for deploy or deployed.
//
// The body is sumsHeader, then one line per member:
//
//	<sha256> <size> <mtime ns> <sha256 of the edit already kept elsewhere> <member>
//
// "-" stands for a checksum there is none of: in the first field, a member
// known to be edited whose committed content is not known.
const SumsName = ReservedPrefix + "sums"

const (
	sumsHeader = "lmm-sums/1"
	noSum      = "-"
)

// legacyEditSlack is how much later than the entry's last commit a member
// of an entry with no recorded checksum must have been written to count as
// edited: a commit writes its members and its markers moments apart, in
// either order.
const legacyEditSlack = 2 * time.Second

// memberSum is one line of an entry's SumsName.
type memberSum struct {
	sum   string
	size  int64
	mtime int64
	kept  string
}

// Edit is one member of an entry changed since lmm committed it.
type Edit struct {
	// Member is relative to the entry, with OS separators, as ListFiles
	// spells it.
	Member string
	// Sum is the sha256 of its content now.
	Sum string
	// Size is its size now.
	Size int64
	// Kept reports that this very content was kept somewhere else already
	// (MarkEditKept), so losing the entry does not lose it.
	Kept bool
}

// Edits lists the members of the entry at dir that were changed after lmm
// committed them, in member order: by their recorded checksum, or - for a
// member with none, in an entry from before SumsName existed - by having
// been written after the entry's last commit. A missing dir has none.
//
// The recorded size and modification time answer for a member they still
// match, so an entry nothing touched costs one lstat per member.
func Edits(dir string) ([]Edit, error) {
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return nil, nil // not an entry: what commits there refuses it
	}
	members, err := walkEntries(dir, false)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	sums, err := readSums(dir)
	if err != nil {
		return nil, err
	}
	var edits []Edit
	var unrecorded []string
	for _, m := range members {
		rec, ok := sums[m]
		if !ok || rec.sum == "" {
			unrecorded = append(unrecorded, m)
			continue
		}
		path := filepath.Join(dir, m)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, fmt.Errorf("checking cached file: %w", err)
		}
		if rec.sum != noSum && rec.size == info.Size() && rec.mtime == info.ModTime().UnixNano() {
			continue
		}
		sum, err := sha256File(path)
		if err != nil {
			return nil, err
		}
		if sum != rec.sum {
			edits = append(edits, Edit{Member: m, Sum: sum, Size: info.Size(), Kept: sum == rec.kept})
		}
	}
	legacy, err := legacyEdits(dir, unrecorded, len(members))
	if err != nil {
		return nil, err
	}
	for _, m := range legacy {
		path := filepath.Join(dir, m)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, fmt.Errorf("checking cached file: %w", err)
		}
		sum, err := sha256File(path)
		if err != nil {
			return nil, err
		}
		edits = append(edits, Edit{Member: m, Sum: sum, Size: info.Size(), Kept: sum == sums[m].kept})
	}
	slices.SortFunc(edits, func(a, b Edit) int { return strings.Compare(a.Member, b.Member) })
	return edits, nil
}

// legacyEdits is the members of unrecorded written after the last commit to
// the entry at dir, which its newest bookkeeping file dates. An entry of
// whose total members more than half look that way was copied without its
// file times - a restored backup - which says nothing about edits: it has
// none.
func legacyEdits(dir string, unrecorded []string, total int) ([]string, error) {
	if len(unrecorded) == 0 {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading cache entry: %w", err)
	}
	var committed time.Time
	for _, e := range entries {
		if !isReserved(e.Name()) || e.Name() == SumsName || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, fmt.Errorf("checking cache marker: %w", err)
		}
		if info.ModTime().After(committed) {
			committed = info.ModTime()
		}
	}
	if committed.IsZero() {
		return nil, nil
	}
	var late []string
	for _, m := range unrecorded {
		info, err := os.Lstat(filepath.Join(dir, m))
		if err != nil {
			return nil, fmt.Errorf("checking cached file: %w", err)
		}
		if info.ModTime().After(committed.Add(legacyEditSlack)) {
			late = append(late, m)
		}
	}
	if 2*len(late) > total {
		return nil, nil
	}
	return late, nil
}

// RecordSums records the members of stage, the directory about to become
// the entry at entry, as lmm's own content. fresh reports the members this
// commit writes; nil means all of them. Any other member was carried over
// from entry, and keeps what entry's record says of it - an edited one
// stays edited.
//
// It runs before stage is renamed into place, so the record and what it
// describes become visible together.
func RecordSums(stage, entry string, fresh func(member string) bool) error {
	members, err := walkEntries(stage, false)
	if err != nil {
		return err
	}
	var old map[string]memberSum
	edited := map[string]bool{}
	if fresh != nil {
		if old, err = readSums(entry); err != nil {
			return err
		}
		edits, err := Edits(entry)
		if err != nil {
			return err
		}
		for _, e := range edits {
			edited[e.Member] = true
		}
	}
	sums := make(map[string]memberSum, len(members))
	for _, m := range members {
		path := filepath.Join(stage, m)
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("checking cached file: %w", err)
		}
		carried := fresh != nil && !fresh(m)
		if carried && edited[m] {
			rec := old[m]
			if rec.sum == "" {
				rec.sum = noSum
			}
			rec.size, rec.mtime = -1, 0
			sums[m] = rec
			continue
		}
		rec := memberSum{size: info.Size(), mtime: info.ModTime().UnixNano()}
		if carried {
			rec.sum, rec.kept = old[m].sum, old[m].kept
		}
		if rec.sum == "" {
			if rec.sum, err = sha256File(path); err != nil {
				return err
			}
		}
		sums[m] = rec
	}
	return writeSums(stage, sums)
}

// MoveSums carries src's record into dst, an entry rebuilt from src with
// its members moved: rewrite is where each went, and whether it was kept.
// An entry with no record gets one of its edited members alone: dst's
// markers are written anew, after any edit, so legacyEdits could not tell
// them there.
func MoveSums(src, dst string, rewrite func(member string) (string, bool)) error {
	sums, err := readSums(src)
	if err != nil {
		return err
	}
	edits, err := Edits(src)
	if err != nil {
		return err
	}
	if sums == nil {
		sums = map[string]memberSum{}
	}
	for _, e := range edits {
		rec := sums[e.Member]
		if rec.sum == "" {
			rec.sum = noSum
		}
		rec.size, rec.mtime = -1, 0
		sums[e.Member] = rec
	}
	if len(sums) == 0 {
		return nil
	}
	moved := make(map[string]memberSum, len(sums))
	for m, rec := range sums {
		if to, ok := rewrite(m); ok {
			moved[to] = rec
		}
	}
	return writeSums(dst, moved)
}

// MarkEditKept records that the content e found at its member of the entry
// at dir was kept somewhere else, so later flows need not keep it again. A
// later edit of the member is a new one.
func MarkEditKept(dir string, e Edit) error {
	sums, err := readSums(dir)
	if err != nil {
		return err
	}
	if sums == nil {
		sums = map[string]memberSum{}
	}
	rec := sums[e.Member]
	if rec.sum == "" {
		rec.sum = noSum
	}
	rec.kept = e.Sum
	sums[e.Member] = rec
	return writeSums(dir, sums)
}

// readSums reads dir's record; nil when it has none. A line it cannot read
// is skipped, and a body in another format is no record: those members
// fall back to legacyEdits.
func readSums(dir string) (map[string]memberSum, error) {
	body, err := os.ReadFile(filepath.Join(dir, SumsName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading cache checksums: %w", err)
	}
	lines := strings.Split(string(body), "\n")
	if lines[0] != sumsHeader {
		return nil, nil
	}
	sums := make(map[string]memberSum, len(lines))
	for _, line := range lines[1:] {
		f := strings.SplitN(line, " ", 5)
		if len(f) != 5 {
			continue
		}
		size, err1 := strconv.ParseInt(f[1], 10, 64)
		mtime, err2 := strconv.ParseInt(f[2], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rec := memberSum{sum: f[0], size: size, mtime: mtime}
		if f[3] != noSum {
			rec.kept = f[3]
		}
		sums[filepath.FromSlash(f[4])] = rec
	}
	return sums, nil
}

// writeSums writes sums as dir's record, by a rename. A member whose name
// a line cannot hold is left out, and so falls back to legacyEdits.
func writeSums(dir string, sums map[string]memberSum) error {
	names := make([]string, 0, len(sums))
	for m := range sums {
		if !strings.ContainsAny(m, "\n\r") {
			names = append(names, m)
		}
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString(sumsHeader + "\n")
	for _, m := range names {
		rec := sums[m]
		kept := rec.kept
		if kept == "" {
			kept = noSum
		}
		fmt.Fprintf(&b, "%s %d %d %s %s\n", rec.sum, rec.size, rec.mtime, kept, filepath.ToSlash(m))
	}
	path := filepath.Join(dir, SumsName)
	if err := os.WriteFile(path+".new", []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("writing cache checksums: %w", err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		return fmt.Errorf("writing cache checksums: %w", err)
	}
	return nil
}

// sha256File hashes the file at path.
func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("reading cached file: %w", err)
	}
	defer f.Close() //nolint:errcheck // read-only
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hashing cached file: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
