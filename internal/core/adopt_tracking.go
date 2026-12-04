// Package core: this file holds what makes a scanned mod_path entry
// TRACKED for the adopt scan (#685): lmm deployed something under it, a mod
// handed to another program holds a file there, or it holds a link into
// lmm's cache - for any profile of the game, never only by the entry's
// name. A mod that ships several top-level folders (EllesmereUI's
// EllesmereUIBags, Questie's QuestieTrace) is tracked under every one of
// them, not only the one that shares the mod's name.
package core

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// maxCacheLinkWalk caps how many files the scan looks at under one entry
// for a link into lmm's cache: past it, the entry stays untracked, as a
// folder lmm never deployed into would.
const maxCacheLinkWalk = 20000

// scanTracking is what the adopt scan knows about the game's mod_path
// beyond the profile's installed rows: the owner of every top-level entry
// lmm recorded a file under, and where lmm's cache is.
type scanTracking struct {
	// owners maps a top-level mod_path entry name to the label of the mod
	// a deployed-file or managed-elsewhere record under it names.
	owners map[string]string
	// cacheRoot is the game's cache directory, symlinks resolved: a link
	// into it is one lmm made.
	cacheRoot string
	// containers maps a cache mod container ("<source>-<mod>") to the
	// label of an installed row of that mod, for a link whose entry has no
	// record.
	containers map[string]string
}

// scanTrackingFor reads the records scanTracking is built from. A read
// failure is returned: a scan that cannot tell lmm's folders from the
// user's would offer lmm's own files for adoption.
func (s *Service) scanTrackingFor(ctx context.Context, game *domain.Game, modPath string) (*scanTracking, error) {
	rows, err := s.db.GameVersionRows(ctx, game.ID)
	if err != nil {
		return nil, err
	}
	labels := make(map[string]string, len(rows))
	containers := make(map[string]string, len(rows))
	for _, r := range rows {
		key := domain.ModKey(r.SourceID, r.ModID)
		if _, ok := labels[key]; !ok {
			labels[key] = cmp.Or(domain.SanitizeLine(r.Name), key)
			containers[cache.ModDirName(r.SourceID, r.ModID)] = labels[key]
		}
	}
	t := &scanTracking{
		owners:     map[string]string{},
		cacheRoot:  resolvedCacheDir(s.cacheRootOf(game)),
		containers: containers,
	}
	for _, read := range []func(context.Context, string) (map[domain.DeployPath][]db.PathRecord, error){
		s.db.DeployedPathRecords, s.db.ManagedElsewherePathRecords,
	} {
		records, err := read(ctx, game.ID)
		if err != nil {
			return nil, err
		}
		for path, recs := range records {
			if path.Root != domain.RootModPath {
				continue
			}
			top, _, _ := strings.Cut(filepath.ToSlash(path.Rel), "/")
			if top == "" || t.owners[top] != "" {
				continue
			}
			for _, r := range recs {
				// A record from another mod_path (#451) says nothing
				// about this one's entries.
				if r.ModPath != "" && !sameDir(r.ModPath, modPath) {
					continue
				}
				key := domain.ModKey(r.SourceID, r.ModID)
				t.owners[top] = cmp.Or(labels[key], key)
				break
			}
		}
	}
	return t, nil
}

// trackedBy reports whether the scanned entry name (at path) is lmm's, and
// the label of the mod it belongs to: a record under it first, then a mod
// named after it (installed, the profile's rows), then a link into lmm's
// cache anywhere under it (not looked for when path is empty). A nil t
// answers from the name alone.
func (t *scanTracking) trackedBy(name, path string, installed *domain.InstalledMod) (string, bool) {
	if t != nil {
		if owner := t.owners[name]; owner != "" {
			return owner, true
		}
	}
	if installed != nil {
		return cmp.Or(installed.Name, domain.ModKey(installed.SourceID, installed.ID)), true
	}
	if t == nil || t.cacheRoot == "" || path == "" {
		return "", false
	}
	return t.cacheLinkOwner(path)
}

// cacheLinkOwner looks under path, without following links out of it, for
// a symlink into lmm's cache; when it finds one it reports the label of the
// cache container the link points into.
func (t *scanTracking) cacheLinkOwner(path string) (string, bool) {
	errFound := errors.New("found")
	var owner string
	seen := 0
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable corner proves nothing either way
		}
		if seen++; seen > maxCacheLinkWalk {
			return filepath.SkipAll
		}
		if d.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		target, ok, terr := symlinkTarget(p)
		if terr != nil || !ok || !pathWithinRoot(t.cacheRoot, target) || target == t.cacheRoot {
			return nil
		}
		rel, rerr := filepath.Rel(t.cacheRoot, target)
		if rerr != nil {
			return nil
		}
		container, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		owner = cmp.Or(t.containers[container], container)
		return errFound
	})
	if errors.Is(err, errFound) {
		return owner, true
	}
	return "", false
}
