package core

// drift_names.go names the mods the drift summary counts (#686) when no
// profile has a row for one: a mod uninstalled since, or added to the
// profile by hand. The names come from local documents only - a snapshot
// records the installed rows it saw, names included - never a source, so
// GameStatus stays a read of what lmm already has.

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// snapshotNamesEntry is one snapshot file's mod names, by domain.ModKey,
// and the file state they were read from.
type snapshotNamesEntry struct {
	size    int64
	modTime time.Time
	names   map[string]string
	created time.Time
}

// snapshotModNames is every mod name gameID's snapshots record, by
// domain.ModKey, the newest snapshot's name winning. Each file is read
// once and kept until its size or modification time changes (GameStatus
// asks on every poll); a file that is no snapshot names nothing.
func (s *Service) snapshotModNames(gameID string) map[string]string {
	if s.dataDir == "" {
		return nil
	}
	dir := snapshotsDirFor(s.dataDir, gameID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	s.snapshotNamesMu.Lock()
	defer s.snapshotNamesMu.Unlock()
	if s.snapshotNames == nil {
		s.snapshotNames = map[string]snapshotNamesEntry{}
	}
	var current []snapshotNamesEntry
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), snapshotFileExt) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		seen[path] = true
		cached, ok := s.snapshotNames[path]
		if !ok || cached.size != info.Size() || !cached.modTime.Equal(info.ModTime()) {
			cached = readSnapshotNames(path)
			cached.size, cached.modTime = info.Size(), info.ModTime()
			s.snapshotNames[path] = cached
		}
		current = append(current, cached)
	}
	for path := range s.snapshotNames {
		if strings.HasPrefix(path, dir+string(filepath.Separator)) && !seen[path] {
			delete(s.snapshotNames, path)
		}
	}
	// Oldest first, so the newest snapshot's name is the one left.
	sort.SliceStable(current, func(i, j int) bool { return current[i].created.Before(current[j].created) })
	out := map[string]string{}
	for _, e := range current {
		for key, name := range e.names {
			out[key] = name
		}
	}
	return out
}

// readSnapshotNames reads one snapshot file's installed rows' names.
func readSnapshotNames(path string) snapshotNamesEntry {
	entry := snapshotNamesEntry{names: map[string]string{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return entry
	}
	var doc struct {
		CreatedAt time.Time `json:"created_at"`
		Installed []struct {
			ID       string `json:"id"`
			SourceID string `json:"source_id"`
			Name     string `json:"name"`
		} `json:"installed"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return entry
	}
	entry.created = doc.CreatedAt
	for _, im := range doc.Installed {
		if im.Name != "" {
			entry.names[domain.ModKey(im.SourceID, im.ID)] = im.Name
		}
	}
	return entry
}
