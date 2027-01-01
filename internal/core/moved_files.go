// Package core: moved_files.go takes away what a deployment of a mod under
// another profile left at a place the mod does not use any more (#705). The
// game directory is one tree every profile shares, so once the mod's files
// belong somewhere else - the game's adapter changed, or a folder is spelled
// another way - a deploy under one profile puts them at the new place while
// the old ones, which only the other profile's records name, would stay and
// go on loading.
package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// clearMovedFiles takes away the files every other profile's deployment of
// mod left where profile's, just made through i, does not put them. Each is
// judged as an uninstall under its own profile judges it: one the user
// changed stays and is reported, and an original goes back. A profile whose
// files were taken away has no deployment of mod any more, so its records of
// one go and its row says so; a switch to it deploys the mod again.
//
// The deploy it follows stands whatever happens here: a file that cannot be
// taken away is reported and keeps its record, for the next deploy of the
// mod to try again. Its profile's row says not deployed all the same: what
// is live is profile's deployment, which a switch back must make again.
func (i *Installer) clearMovedFiles(ctx context.Context, game *domain.Game, mod *domain.Mod, profile string) {
	if i.db == nil || i.forProfile == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	failed := func(err error) {
		i.noteHeld(fmt.Sprintf("could not remove old files of %s: %v", mod.Name, err))
	}
	profiles, err := i.db.ProfilesWithFilesOf(ctx, mod.SourceID, mod.ID, game.ID)
	if err != nil {
		failed(err)
		return
	}
	for _, other := range profiles {
		if other == profile {
			continue
		}
		left, err := i.movedFiles(ctx, game, mod, other, profile)
		if err != nil {
			failed(err)
			continue
		}
		if len(left) == 0 {
			if err := i.forgetPutBack(ctx, game, mod, other, profile); err != nil {
				failed(err)
			}
			continue
		}
		if err := i.clearMovedFilesOf(ctx, game, mod, other, left); err != nil {
			failed(err)
		}
	}
}

// forgetPutBack drops other's record of mod at each path this flow put a
// displaced file back at and profile has nothing at: the record names a file
// of lmm's that is gone, and the next deploy would take what is there now
// for one the user changed.
// clearMovedFilesOf drops them with the rest.
func (i *Installer) forgetPutBack(ctx context.Context, game *domain.Game, mod *domain.Mod, other, profile string) error {
	if !i.originals.putAnyBack() {
		return nil
	}
	recorded, err := i.db.GetDeployedFilesForMod(ctx, game.ID, other, mod.SourceID, mod.ID)
	if err != nil {
		return err
	}
	for _, p := range recorded {
		if !i.originals.putBackBefore(p) {
			continue
		}
		owner, err := i.db.GetFileOwner(ctx, game.ID, profile, p)
		if err != nil {
			return err
		}
		if owner != nil {
			continue // placed again since
		}
		if err := i.db.DeleteDeployedFile(ctx, game.ID, other, p); err != nil {
			return err
		}
	}
	return nil
}

// clearMovedFilesOf is clearMovedFiles for other, whose files left is.
func (i *Installer) clearMovedFilesOf(ctx context.Context, game *domain.Game, mod *domain.Mod, other string, left []deployItem) error {
	row, err := i.db.GetInstalledMod(ctx, mod.SourceID, mod.ID, game.ID, other)
	if err != nil {
		return err
	}
	theirs, err := i.forProfile(ctx, game, other)
	if err != nil {
		return err
	}
	removed, held, err := theirs.uninstallFiles(ctx, game, &row.Mod, other, left, nil)
	for _, h := range held {
		// Not reportHeld: the mod's file is at its new place, so there is
		// nothing for `lmm mod restore` to put back here.
		i.noteHeld(h.removalNote())
	}
	cleanupRemoved(ctx, i.db, i.log, game, i.adapter, removed)
	if ferr := i.db.SetModDeployed(ctx, mod.SourceID, mod.ID, game.ID, other, false); ferr != nil && !errors.Is(ferr, domain.ErrModNotFound) {
		err = errors.Join(err, fmt.Errorf("marking it as not deployed under %s: %w", other, ferr))
	}
	return err
}

// movedFiles lists the files from's records name for mod that are on disk at
// a place to's deployment of it does not use. That to has no record of a
// path is not enough: a deploy records nothing for a file it left as the
// user's, and nothing for one it only ever seeds. So each of these is left
// out:
//
//   - a path the mod's entry has a file for, deployed or not;
//   - a path that is another name for such a file's, on a file system that
//     ignores case or through a linked folder;
//   - a path to records for another mod, whose file it is now;
//   - a link that is not into lmm's cache, which is the user's own: a link
//     deployment's record cannot tell;
//   - a file that holds what to's overrides write there, a game file's
//     override now that the mod's file is elsewhere: from's record of it
//     matches when from has the same override;
//   - a file a removal in this flow already left as the user's, and said so,
//     or put back: the game's own, or the user's, that lmm's had replaced.
func (i *Installer) movedFiles(ctx context.Context, game *domain.Game, mod *domain.Mod, from, to string) ([]deployItem, error) {
	recorded, err := i.db.GetDeployedFilesForMod(ctx, game.ID, from, mod.SourceID, mod.ID)
	if err != nil {
		return nil, fmt.Errorf("reading file tracking: %w", err)
	}
	current, err := i.db.GetDeployedFilesForMod(ctx, game.ID, to, mod.SourceID, mod.ID)
	if err != nil {
		return nil, fmt.Errorf("reading file tracking: %w", err)
	}
	places := make(map[domain.DeployPath]bool, len(current))
	for _, p := range current {
		places[p] = true
	}
	differ := false
	for _, p := range recorded {
		if p.IsPrefix() && game.PrefixRoot == nil {
			// #636: what is there cannot be told until the prefix
			// resolves, so from's records stay as they are.
			return nil, nil
		}
		differ = differ || !places[p]
	}
	if !differ {
		return nil, nil
	}

	listing, err := i.cache.ListFiles(modCacheKey(game.ID, *mod))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing cached files: %w", err)
	}
	for _, it := range deployItems(i.adapter, game, mod.ModType, listing) {
		places[it.path] = true
		if i.notLinkerOwned(game, it.member) {
			places[domain.ModPathFile(it.member)] = true
		}
	}

	jd := i.judgeFor(game, from, nil, nil)
	overrides := i.overridesFor(game, to)
	var left []deployItem
	var onDisk map[diskEntry]bool
	for _, p := range recorded {
		if places[p] {
			continue
		}
		dst := deployTarget(game, p)
		info, err := os.Lstat(dst)
		if err != nil {
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 && !jd.linksIntoCache(dst) {
			continue
		}
		if _, kept := i.keptBefore(p); kept || i.originals.putBackBefore(p) {
			continue
		}
		if content, ok := overrides.content(p); ok && info.Mode().IsRegular() && holds(dst, content) {
			continue
		}
		if onDisk == nil {
			onDisk = make(map[diskEntry]bool, len(places))
			for place := range places {
				if place.IsPrefix() && game.PrefixRoot == nil {
					continue
				}
				if e, ok := diskEntryAt(deployTarget(game, place)); ok {
					onDisk[e] = true
				}
			}
		}
		// Not known to be another file than one of the mod's: it stays.
		if e, ok := diskEntryAt(dst); !ok || onDisk[e] {
			continue
		}
		owner, err := i.db.GetFileOwner(ctx, game.ID, to, p)
		if err != nil {
			return nil, err
		}
		if owner == nil {
			left = append(left, recordedItem(p))
		}
	}
	return left, nil
}

// holds reports whether the file at path has exactly content.
func holds(path string, content []byte) bool {
	if info, err := os.Stat(path); err != nil || info.Size() != int64(len(content)) {
		return false
	}
	got, err := os.ReadFile(path)
	return err == nil && bytes.Equal(got, content)
}

// diskEntry identifies an entry of a directory whatever path names it: the
// directory, and what the entry holds. The file alone would not do - two
// hard links to one cached file are one file at two places.
type diskEntry struct{ dirDev, dirIno, dev, ino uint64 }

// diskEntryAt is the entry at path; false when there is none, or the
// platform does not say.
func diskEntryAt(path string) (diskEntry, bool) {
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return diskEntry{}, false
	}
	info, err := os.Lstat(path)
	if err != nil {
		return diskEntry{}, false
	}
	var e diskEntry
	e.dirDev, e.dirIno = dirIdentity(dir)
	e.dev, e.ino = dirIdentity(info)
	return e, e.dirIno != 0 && e.ino != 0
}

// stayingMods tells which files a deploy made only for a leftover leaves to
// the mod that wins them (Installer.leaveHeld).
type stayingMods struct {
	// moving is every mod the running switch turns off, enables or
	// installs, by domain.ModKey: what such a mod has now says nothing of
	// what the switch leaves, and it deploys its own files itself.
	moving map[string]bool
	// live caches whether a mod's row says enabled and deployed.
	live map[string]bool
}

// hold reports whether another mod of profileName has its file at path,
// and still will after the switch. The record alone does not say so: the
// other profile's deployments are what is on disk.
func (m *stayingMods) hold(ctx context.Context, i *Installer, game *domain.Game, mod *domain.Mod, profileName string, path domain.DeployPath) bool {
	if m == nil || i.db == nil {
		return false
	}
	owner, err := i.db.GetFileOwner(ctx, game.ID, profileName, path)
	if err != nil || owner == nil || (owner.SourceID == mod.SourceID && owner.ModID == mod.ID) {
		return false
	}
	key := domain.ModKey(owner.SourceID, owner.ModID)
	if m.moving[key] {
		return false
	}
	live, known := m.live[key]
	if !known {
		row, err := i.db.GetInstalledMod(ctx, owner.SourceID, owner.ModID, game.ID, profileName)
		live = err == nil && row.Enabled && row.Deployed
		if m.live == nil {
			m.live = make(map[string]bool)
		}
		m.live[key] = live
	}
	if !live {
		return false
	}
	_, err = os.Lstat(deployTarget(game, path))
	return err == nil
}
