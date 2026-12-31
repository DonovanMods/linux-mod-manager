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

// linkedEdit is the edit the deployed path p of game shows: p is a symlink
// to a member of the cache entry at dir that edits names.
func linkedEdit(game *domain.Game, p domain.DeployPath, dir string, edits map[string]cache.Edit) (cache.Edit, bool) {
	if len(edits) == 0 || (p.IsPrefix() && game.PrefixRoot == nil) {
		return cache.Edit{}, false
	}
	dst := deployTarget(game, p)
	if info, err := os.Lstat(dst); err != nil || info.Mode()&os.ModeSymlink == 0 {
		return cache.Edit{}, false
	}
	live, err := os.Stat(dst)
	if err != nil {
		return cache.Edit{}, false
	}
	for _, member := range cachedMembersOf(game, p) {
		e, ok := edits[member]
		if !ok {
			continue
		}
		if cached, err := os.Lstat(filepath.Join(dir, member)); err == nil && os.SameFile(live, cached) {
			return e, true
		}
	}
	return cache.Edit{}, false
}

// linkedEditsOf is the deployed paths of a mod in profileName that show an
// edit of the cache entry at dir through lmm's link to it.
func linkedEditsOf(ctx context.Context, d *db.DB, game *domain.Game, profileName, sourceID, modID, dir string) (map[domain.DeployPath]cache.Edit, error) {
	if d == nil {
		return nil, nil
	}
	edits, err := editsByMember(dir)
	if err != nil {
		return nil, fmt.Errorf("looking for files you edited: %w", err)
	}
	if len(edits) == 0 {
		return nil, nil
	}
	paths, err := d.GetDeployedFilesForMod(ctx, game.ID, profileName, sourceID, modID)
	if err != nil {
		return nil, fmt.Errorf("reading %s's deployed files: %w", modID, err)
	}
	out := map[domain.DeployPath]cache.Edit{}
	for _, p := range paths {
		if e, ok := linkedEdit(game, p, dir, edits); ok {
			out[p] = e
		}
	}
	return out, nil
}

// keepLinkedEdits turns each deployed path of mod in profileName that links
// to an edited member of the cache entry at dir into a file of its own
// holding the edit, before the flow this Installer runs puts another file
// there or writes over the entry. The rest of the flow leaves the file as
// the user's (keepOnRemoval, keepOnDeploy). skip, when set, names an edit
// that needs no keeping: what takes the path's place has the same content.
func (i *Installer) keepLinkedEdits(ctx context.Context, game *domain.Game, profileName string, mod *domain.Mod, dir string, skip func(domain.DeployPath, cache.Edit) bool) error {
	if i.editsSetAside {
		return nil
	}
	linked, err := linkedEditsOf(ctx, i.db, game, profileName, mod.SourceID, mod.ID, dir)
	if err != nil {
		return err
	}
	for p, e := range linked {
		if skip != nil && skip(p, e) {
			continue
		}
		if err := copyOverLink(game, p, filepath.Join(dir, e.Member)); err != nil {
			return fmt.Errorf("keeping your edit of %s: %w", p, err)
		}
		i.rememberKept(p, keptFile{reason: contentChangedNote, replacement: true, detached: true})
		if err := cache.MarkEditKept(dir, e); err != nil {
			// Kept all the same: a later prune only keeps it twice.
			i.log.Warn("could not record that an edited file was kept", "path", p.String(), "err", err)
		}
	}
	return nil
}

// copyOverLink replaces the link at p with a copy of member, in one rename.
func copyOverLink(game *domain.Game, p domain.DeployPath, member string) error {
	info, err := os.Stat(member)
	if err != nil {
		return err
	}
	content, err := os.ReadFile(member)
	if err != nil {
		return err
	}
	root := deployRootDir(game, p)
	rel, err := filepath.Rel(root, deployTarget(game, p))
	if err != nil {
		return err
	}
	if err := writeOverriddenCopy(root, rel, content); err != nil {
		return err
	}
	return os.Chmod(deployTarget(game, p), info.Mode().Perm())
}

// sameContent is a keepLinkedEdits skip: an edit whose content is what c's
// entry k has for the path already.
func sameContent(game *domain.Game, c *cache.Cache, k cache.Key) func(domain.DeployPath, cache.Edit) bool {
	return func(p domain.DeployPath, e cache.Edit) bool {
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
		for _, row := range rows {
			if row.GameID != game.ID {
				continue
			}
			if installer.editsSetAside {
				linked, err := linkedEditsOf(ctx, s.db, game, row.Profile, k.SourceID, k.ModID, dir)
				if err != nil {
					return nil, err
				}
				for _, e := range linked {
					delete(lost, e.Member)
				}
				continue
			}
			err := installer.keepLinkedEdits(ctx, game, row.Profile, &domain.Mod{SourceID: k.SourceID, ID: k.ModID}, dir,
				func(_ domain.DeployPath, e cache.Edit) bool { return !lost[e.Member] })
			if err != nil {
				return nil, err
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
	edits = slices.DeleteFunc(edits, func(e cache.Edit) bool { return e.Kept || (only != nil && !only(e.Member)) })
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
	files := make([]Leftover, 0, len(edits))
	names := make([]string, 0, len(edits))
	for _, e := range edits {
		p, ok := index[e.Member]
		if !ok {
			p = domain.DeployPath{Rel: e.Member}
		}
		if holdsEdit(game, p, e) {
			continue // the user's own file in the game has it already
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
	for _, e := range edits {
		if err := cache.MarkEditKept(dir, e); err != nil {
			s.logger().Warn("could not record that an edited file was kept", "mod", k.ModID, "file", e.Member, "err", err)
		}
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

// holdsEdit reports whether the game's file at p is a file of its own - an
// edited hard link, or one lmm made to keep the edit - with e's content.
func holdsEdit(game *domain.Game, p domain.DeployPath, e cache.Edit) bool {
	if p.IsPrefix() && game.PrefixRoot == nil {
		return false
	}
	dst := deployTarget(game, p)
	if !isRegularFile(dst) {
		return false
	}
	sum, _, err := hashFile(dst)
	return err == nil && sum == e.Sum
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
func (s *Service) editedLinks(ctx context.Context, game *domain.Game, profileName string, m *domain.InstalledMod) (map[domain.DeployPath]cache.Edit, error) {
	if m.External || m.ManagedElsewhere {
		return nil, nil
	}
	return linkedEditsOf(ctx, s.db, game, profileName, m.SourceID, m.ID, s.cachedEntryDir(game, m))
}

// cachedEntryDir is the directory of m's cache entry in game.
func (s *Service) cachedEntryDir(game *domain.Game, m *domain.InstalledMod) string {
	return s.GetGameCache(game).ModPath(modCacheKey(game.ID, m.Mod))
}

// markEditsSetAside records that files, a set-aside's, hold the edits they
// were copied from in m's cache entry, once nothing puts them back.
func (s *Service) markEditsSetAside(game *domain.Game, m *domain.InstalledMod, files []Leftover) {
	from := map[string]bool{}
	for _, l := range files {
		if l.from != "" {
			from[l.from] = true
		}
	}
	if len(from) == 0 {
		return
	}
	dir := s.cachedEntryDir(game, m)
	edits, err := cache.Edits(dir)
	for _, e := range edits {
		if from[filepath.Join(dir, e.Member)] {
			err = errors.Join(err, cache.MarkEditKept(dir, e))
		}
	}
	if err != nil {
		s.logger().Warn("could not record that edited files were set aside", "mod", m.ID, "err", err)
	}
}

// warnEdits puts a set-aside's note (setAsideEdits) on the result and emit.
func (r *InstallResult) warnEdits(emit func(Event), scope Scope, note string) {
	r.Warnings = append(r.Warnings, note)
	emit(WarningEvent{Scope: scope, Phase: InstallWarning, Message: note})
}
