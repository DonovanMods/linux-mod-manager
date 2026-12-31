// Package core: edits.go keeps what the user changed in a mod's files
// through lmm's symlinks (#702). Under the symlink method the file in the
// game folder is lmm's cached copy, so editing a mod's config there changes
// the cache entry itself, and a flow that replaces, leaves or deletes that
// entry takes the edit with it. cache.Edits says which members were
// changed; this file keeps them, in one of two ways:
//
//   - A flow that puts other files in the mod's place (an update, a
//     rollback, a reinstall, a switch to another version) first turns the
//     link into a file of its own holding the edit (keepLinkedEdits). From
//     there it is a file replaced outside lmm (#483, #683): kept, reported
//     and restorable as an edited copy or hard link is.
//   - A flow that deletes an entry (an uninstall, a cache prune) or writes
//     over it with no link left to turn into a file copies the edit to the
//     set-aside store (setAsideEdits), where `lmm mod restore-set-aside`
//     finds it.
//
// Both fail closed: an edit that cannot be kept fails the flow, or keeps
// the entry, rather than lose it.
package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// editsByMember is the edits of the cache entry at dir by member.
func editsByMember(dir string) (map[string]cache.Edit, error) {
	edits, err := cache.Edits(dir)
	if err != nil || len(edits) == 0 {
		return nil, err
	}
	out := make(map[string]cache.Edit, len(edits))
	for _, e := range edits {
		out[e.Member] = e
	}
	return out, nil
}

// shownEdit is an edit a deployed link shows: one member of the cache entry
// at dir.
type shownEdit struct {
	cache.Edit
	dir string
}

// path is the edited file.
func (e shownEdit) path() string { return filepath.Join(e.dir, e.Member) }

// editFinder finds cached files' entries and their edits, reading each entry
// once. It lives for one question: an edit made later is not in it.
type editFinder struct {
	entries map[string]entryAt
	edits   map[string]map[string]cache.Edit
}

// entryAt is where a directory's files are cached: the entry, and the
// directory's own path in it.
type entryAt struct {
	dir, sub string
	ok       bool
}

func newEditFinder() *editFinder {
	return &editFinder{entries: map[string]entryAt{}, edits: map[string]map[string]cache.Edit{}}
}

// entryAbove finds the entry dir is in. Every folder between the two is
// remembered with it, so an entry of many folders is looked for once.
func (f *editFinder) entryAbove(dir string) entryAt {
	for up := dir; up != filepath.Dir(up); up = filepath.Dir(up) {
		if known, seen := f.entries[up]; seen && known.ok {
			sub, err := filepath.Rel(known.dir, dir)
			return entryAt{dir: known.dir, sub: sub, ok: err == nil}
		}
	}
	entry, member, ok := cache.EntryOf(filepath.Join(dir, "x"))
	if !ok {
		return entryAt{}
	}
	for up := dir; up != entry && up != filepath.Dir(up); up = filepath.Dir(up) {
		if sub, err := filepath.Rel(entry, up); err == nil {
			f.entries[up] = entryAt{dir: entry, sub: sub, ok: true}
		}
	}
	f.entries[entry] = entryAt{dir: entry, sub: ".", ok: true}
	return entryAt{dir: entry, sub: filepath.Dir(member), ok: true}
}

// at is the edit of the cached file at path, if it is one's.
func (f *editFinder) at(path string) (e shownEdit, ok bool, err error) {
	parent := filepath.Dir(path)
	where, seen := f.entries[parent]
	if !seen {
		where = f.entryAbove(parent)
		f.entries[parent] = where
	}
	if !where.ok {
		return shownEdit{}, false, nil
	}
	edits, seen := f.edits[where.dir]
	if !seen {
		if edits, err = editsByMember(where.dir); err != nil {
			return shownEdit{}, false, err
		}
		f.edits[where.dir] = edits
	}
	found, ok := edits[filepath.Join(where.sub, filepath.Base(path))]
	return shownEdit{Edit: found, dir: where.dir}, ok, nil
}

// linkedEditsOf is the deployed paths of a mod in profileName whose link
// shows an edit of the mod's cached copy. The link says which copy: it can
// be another entry than own, the one the mod's row names - a re-linked mod's
// links may still lead to its former id's - and is the mod's as long as no
// other mod records the path.
func linkedEditsOf(ctx context.Context, d *db.DB, game *domain.Game, profileName, sourceID, modID, own string) (map[domain.DeployPath]shownEdit, error) {
	if d == nil {
		return nil, nil
	}
	paths, err := d.GetDeployedFilesForMod(ctx, game.ID, profileName, sourceID, modID)
	if err != nil {
		return nil, fmt.Errorf("reading %s's deployed files: %w", modID, err)
	}
	f := newEditFinder()
	var out map[domain.DeployPath]shownEdit
	for _, p := range paths {
		if p.IsPrefix() && game.PrefixRoot == nil {
			continue
		}
		dst := deployTarget(game, p)
		target, err := os.Readlink(dst)
		if err != nil {
			continue // not a link
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(dst), target)
		}
		e, ok, err := f.at(target)
		if err != nil {
			return nil, fmt.Errorf("looking for files you edited: %w", err)
		}
		if !ok {
			continue
		}
		if !samePath(e.dir, own) {
			states, err := d.DeployedFileStates(ctx, game.ID, p)
			if err != nil {
				return nil, fmt.Errorf("reading the records of %s: %w", p, err)
			}
			if slices.ContainsFunc(states, func(st db.DeployedFileState) bool { return st.SourceID != sourceID || st.ModID != modID }) {
				continue
			}
		}
		if out == nil {
			out = map[domain.DeployPath]shownEdit{}
		}
		out[p] = e
	}
	return out, nil
}

// keepLinkedEdits turns each deployed path of mod in profileName whose link
// shows an edit (linkedEditsOf; own is mod's entry) into a file of its own
// holding it, before the flow this Installer runs puts another file there or
// writes over the entry. The rest of the flow leaves the file as the user's
// (keepOnRemoval, keepOnDeploy). skip, when set, names an edit that needs no
// keeping.
func (i *Installer) keepLinkedEdits(ctx context.Context, game *domain.Game, profileName string, mod *domain.Mod, own string, skip func(domain.DeployPath, shownEdit) bool) error {
	if i.editsSetAside {
		return nil
	}
	linked, err := linkedEditsOf(ctx, i.db, game, profileName, mod.SourceID, mod.ID, own)
	if err != nil {
		return err
	}
	for p, e := range linked {
		if skip != nil && skip(p, e) {
			continue
		}
		if err := copyOverLink(game, p, e.path()); err != nil {
			return fmt.Errorf("keeping your edit of %s: %w", p, err)
		}
		i.rememberKept(p, keptFile{reason: contentChangedNote, replacement: true, detached: true})
	}
	return nil
}

// keepEditsInPlace is keepLinkedEdits for a flow that puts no file there
// itself, and so has no later step that reports the ones it kept.
func (i *Installer) keepEditsInPlace(ctx context.Context, game *domain.Game, profileName string, mod *domain.Mod, own string) error {
	var edited []domain.DeployPath
	err := i.keepLinkedEdits(ctx, game, profileName, mod, own, func(p domain.DeployPath, _ shownEdit) bool {
		edited = append(edited, p)
		return false
	})
	for _, p := range edited {
		if kf, ok := i.keptBefore(p); ok {
			i.reportHeld(mod, heldPath{path: p, userReason: kf.reason, replacement: true, changed: true})
		}
	}
	return err
}

// copyOverLink replaces the link at p with a copy of member, in one rename.
func copyOverLink(game *domain.Game, p domain.DeployPath, member string) error {
	src, err := os.Open(member)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	root := deployRootDir(game, p)
	rel, err := filepath.Rel(root, deployTarget(game, p))
	if err != nil {
		return err
	}
	dir, name, _, _, err := openPlace(root, rel)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return replaceAt(dir, name, src, info.Mode().Perm())
}

// inOrLike is a keepLinkedEdits skip for a flow that deploys c's entry k: an
// edit in that very entry, whose link stays, or one whose content is what k
// has for the path already.
func inOrLike(game *domain.Game, c *cache.Cache, k cache.Key) func(domain.DeployPath, shownEdit) bool {
	dir := c.ModPath(k)
	return func(p domain.DeployPath, e shownEdit) bool {
		if samePath(e.dir, dir) {
			return true
		}
		for _, member := range cachedMembersOf(game, p) {
			if path := c.GetFilePath(k, member); isRegularFile(path) {
				sum, _, err := hashFile(path)
				return err == nil && sum == e.Sum
			}
		}
		return false
	}
}

// keepEditsOverwritten keeps the edits of game's cache entry k before the
// tree at stage takes its place: each edited member stage drops, or holds
// with other content. One some profile's link still shows becomes a file of
// its own there; any other is set aside. installer is the running flow's;
// a reset installation's (editsSetAside) sets the linked ones aside itself.
// The notes say what was set aside.
func (s *Service) keepEditsOverwritten(ctx context.Context, game *domain.Game, installer *Installer, k cache.Key, stage string) (notes []string, err error) {
	dir := s.GetGameCache(game).ModPath(k)
	edits, err := editsByMember(dir)
	if err != nil {
		return nil, fmt.Errorf("looking for files you edited: %w", err)
	}
	lost := map[string]bool{}
	for m, e := range edits {
		if path := filepath.Join(stage, m); isRegularFile(path) {
			sum, _, err := hashFile(path)
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", m, err)
			}
			if sum == e.Sum {
				continue
			}
		}
		lost[m] = true
	}
	if len(lost) == 0 {
		return nil, nil
	}
	if s.db != nil {
		rows, err := s.db.ModVersionRows(ctx, k.SourceID, k.ModID)
		if err != nil {
			return nil, fmt.Errorf("listing what uses the cache entry of %s: %w", domain.ModKey(k.SourceID, k.ModID), err)
		}
		notLost := func(_ domain.DeployPath, e shownEdit) bool { return !lost[e.Member] || !samePath(e.dir, dir) }
		for _, row := range rows {
			at, in := game, installer
			if row.GameID != game.ID {
				// Another game may share the cache directory, and so the
				// entry its links lead to.
				if at, err = s.GetGame(row.GameID); err != nil {
					continue // no longer configured: lmm has no folder of its to look in
				}
				other := k
				other.GameID = at.ID
				if !samePath(s.GetGameCache(at).ModPath(other), dir) {
					continue
				}
				in = s.getInstaller(at)
			}
			if in.editsSetAside {
				linked, err := linkedEditsOf(ctx, s.db, at, row.Profile, k.SourceID, k.ModID, dir)
				if err != nil {
					return nil, err
				}
				for p, e := range linked {
					if !notLost(p, e) {
						delete(lost, e.Member)
					}
				}
				continue
			}
			if err := in.keepLinkedEdits(ctx, at, row.Profile, &domain.Mod{SourceID: k.SourceID, ID: k.ModID}, dir, notLost); err != nil {
				return nil, err
			}
			if at.ID != game.ID {
				// Its own next deploy or verify reports the file: this flow's
				// report is about game.
				s.takeReplacedFiles(at.ID)
			}
		}
	}
	note, err := s.setAsideEdits(ctx, game, k, dir, func(m string) bool { return lost[m] })
	if note != "" {
		notes = append(notes, note)
	}
	return notes, err
}

// setAsideEdits copies the edits of game's cache entry k, at dir, that are
// kept nowhere else to the set-aside store, before the entry is deleted or
// written over: every one, or those only accepts. note says what was kept
// and where, for the user; it is empty when there was nothing to keep.
func (s *Service) setAsideEdits(ctx context.Context, game *domain.Game, k cache.Key, dir string, only func(member string) bool) (note string, err error) {
	if k.SourceID == domain.SourceMerged {
		return "", nil // lmm's own output, rebuilt at will
	}
	edits, err := cache.Edits(dir)
	if err != nil {
		return "", fmt.Errorf("looking for files you edited: %w", err)
	}
	edits = slices.DeleteFunc(edits, func(e cache.Edit) bool { return only != nil && !only(e.Member) })
	if len(edits) == 0 {
		return "", nil
	}
	mod, profile := s.anyRowOf(ctx, game, k)
	members := make([]string, len(edits))
	for i, e := range edits {
		members[i] = e.Member
	}
	a, err := s.AdapterFor(game)
	if err != nil {
		a = nil
	}
	index := map[string]domain.DeployPath{}
	for _, it := range deployItems(a, game, mod.ModType, members) {
		index[it.member] = it.path
	}
	aside, err := s.setAsidesFor(game.ID, k.SourceID, k.ModID)
	if err != nil {
		return "", fmt.Errorf("reading the set-aside folder: %w", err)
	}
	files := make([]Leftover, 0, len(edits))
	names := make([]string, 0, len(edits))
	for _, e := range edits {
		p, ok := index[e.Member]
		if !ok {
			p = domain.DeployPath{Rel: e.Member}
		}
		// Kept already? Only a copy that is there now counts: one an earlier
		// flow made may be gone since.
		if holdsEdit(game, p, e, dir) || heldAside(aside, p, e) {
			continue
		}
		files = append(files, Leftover{Root: p.Root, Path: filepath.ToSlash(p.Rel), Size: e.Size, Reason: LeftoverEdited, from: filepath.Join(dir, e.Member)})
		names = append(names, p.String())
	}
	if len(files) == 0 {
		return "", nil
	}
	sa, skipped, err := s.setAsideFiles(game, SetAsidePurposeEdited, profile, mod, files, time.Now())
	if err == nil && len(skipped) > 0 {
		err = fmt.Errorf("%s could not be read", strings.Join(skipped, ", "))
	}
	if err != nil {
		return "", fmt.Errorf("keeping the files you edited: %w", err)
	}
	shown := strings.Join(names[:min(len(names), replacedSampleSize)], ", ")
	if n := len(names) - replacedSampleSize; n > 0 {
		shown += fmt.Sprintf(" and %d more", n)
	}
	name := mod.Name
	if name == "" {
		name = domain.ModKey(k.SourceID, k.ModID)
	}
	return fmt.Sprintf("%s %s: you had edited %d of its files (%s), so lmm kept %s in %s",
		name, k.Version, len(names), shown, plural(len(names), "a copy", "copies"), sa.dir), nil
}

// holdsEdit reports whether the game's file at p has e's content without
// the cache entry at dir: a file of its own - an edited hard link, or one
// lmm made to keep the edit - or a link that leads elsewhere.
func holdsEdit(game *domain.Game, p domain.DeployPath, e cache.Edit, dir string) bool {
	if p.IsPrefix() && game.PrefixRoot == nil {
		return false
	}
	dst := deployTarget(game, p)
	if !isRegularFile(dst) {
		return false
	}
	if info, err := os.Lstat(dst); err != nil {
		return false
	} else if info.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(dst)
		if err != nil {
			return false
		}
		entry, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return false
		}
		if rel, err := filepath.Rel(entry, target); err != nil || filepath.IsLocal(rel) {
			return false
		}
	}
	sum, _, err := hashFile(dst)
	return err == nil && sum == e.Sum
}

// heldAside reports whether one of aside's set-asides has e's content for p.
func heldAside(aside []setAsideEntry, p domain.DeployPath, e cache.Edit) bool {
	for _, a := range aside {
		for _, f := range a.manifest.Files {
			if f.Size != e.Size || f.DeployPath() != p {
				continue
			}
			if sum, _, err := hashFile(filepath.Join(a.dir, filepath.FromSlash(f.Stored))); err == nil && sum == e.Sum {
				return true
			}
		}
	}
	return false
}

// anyRowOf is an installed row of k's mod in game to name a set-aside by,
// and its profile: one at k's version when there is one. A mod no profile
// installs is named by k alone.
func (s *Service) anyRowOf(ctx context.Context, game *domain.Game, k cache.Key) (*domain.InstalledMod, string) {
	bare := &domain.InstalledMod{Mod: domain.Mod{ID: k.ModID, SourceID: k.SourceID, Version: k.Version, GameID: game.ID}}
	if s.db == nil {
		return bare, ""
	}
	rows, err := s.db.ModVersionRows(ctx, k.SourceID, k.ModID)
	if err != nil {
		return bare, ""
	}
	found, profile := bare, ""
	for _, r := range rows {
		if r.GameID != game.ID || (profile != "" && r.Version != k.Version) {
			continue
		}
		if row, err := s.GetInstalledMod(ctx, k.SourceID, k.ModID, game.ID, r.Profile); err == nil {
			found, profile = row, r.Profile
			found.Version = k.Version
		}
	}
	return found, profile
}

// editedLinks is the deployed paths of m in profileName that show an edit
// made through lmm's link to m's cached copy.
func (s *Service) editedLinks(ctx context.Context, game *domain.Game, profileName string, m *domain.InstalledMod) (map[domain.DeployPath]shownEdit, error) {
	if m.External || m.ManagedElsewhere {
		return nil, nil
	}
	return linkedEditsOf(ctx, s.db, game, profileName, m.SourceID, m.ID, s.cachedEntryDir(game, m))
}

// cachedEntryDir is the directory of m's cache entry in game.
func (s *Service) cachedEntryDir(game *domain.Game, m *domain.InstalledMod) string {
	return s.GetGameCache(game).ModPath(modCacheKey(game.ID, m.Mod))
}

// setAsideLeft is setAsideEdits for a flow that moved game's mod off its
// cache entry k and put its new files down: the edits no file in the game
// shows - the mod was disabled, say, so none was a link to turn into one.
func (s *Service) setAsideLeft(ctx context.Context, game *domain.Game, k cache.Key) (string, error) {
	return s.setAsideEdits(ctx, game, k, s.GetGameCache(game).ModPath(k), nil)
}

// repointLinks points the deployed links of m in profileName that lead into
// the cache entry at from to the same members of the one at to, m's own now
// (a re-link copied it): an edit made through one is then an edit of the
// entry m is updated and removed by. A link it cannot move still leads to
// the old entry, which stays.
func (s *Service) repointLinks(ctx context.Context, game *domain.Game, profileName string, m *domain.Mod, from, to string) error {
	paths, err := s.db.GetDeployedFilesForMod(ctx, game.ID, profileName, m.SourceID, m.ID)
	if err != nil {
		return fmt.Errorf("reading %s's deployed files: %w", m.ID, err)
	}
	var errs []error
	for _, p := range paths {
		if p.IsPrefix() && game.PrefixRoot == nil {
			continue
		}
		dst := deployTarget(game, p)
		target, err := os.Readlink(dst)
		if err != nil {
			continue
		}
		member, err := filepath.Rel(from, target)
		if err != nil || !filepath.IsLocal(member) || !isRegularFile(filepath.Join(to, member)) {
			continue
		}
		tmp := dst + ".lmm-relink"
		_ = os.Remove(tmp)
		if err := os.Symlink(filepath.Join(to, member), tmp); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// warnEdits puts a set-aside's note (setAsideEdits) on the result and emit.
func (r *InstallResult) warnEdits(emit func(Event), scope Scope, note string) {
	r.Warnings = append(r.Warnings, note)
	emit(WarningEvent{Scope: scope, Phase: InstallWarning, Message: note})
}
