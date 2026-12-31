// Package core: set_aside_restore.go is the restore-set-aside flow (#689,
// `lmm mod restore-set-aside`): put the files of a mod's newest set-aside
// (set_aside.go) back where they were.
//
// It reads nothing but the set-aside's manifest: the mod need not be
// installed any more, and the profile need not be active. It never writes
// over anything - a file whose original path is occupied again refuses the
// whole restore, naming it, so the user decides which copy to keep. A
// restore that puts every file back removes the set-aside; running it again
// then restores the next older one.
package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// RestoreSetAsidePlan is PlanRestoreSetAside's description of a restore.
type RestoreSetAsidePlan struct {
	// SetAside is the manifest of the set-aside the restore reads: what it
	// holds and why it was made.
	SetAside SetAsideManifest `json:"set_aside"`
	// Dir is the set-aside's folder.
	Dir string `json:"dir"`
	// Restore is every file the apply puts back, in path order.
	Restore []SetAsideFile `json:"restore"`
	// Occupied is every file whose original path holds something again:
	// any one refuses the restore until it is moved or deleted.
	Occupied []SetAsideFile `json:"occupied,omitempty"`
	// Missing is every file the manifest names that the set-aside does not
	// hold: an interrupted set-aside never moved it.
	Missing []SetAsideFile `json:"missing,omitempty"`
	// Note is the confirmation's sentence.
	Note string `json:"note,omitempty"`
}

// HasWork reports whether applying p would put anything back.
func (p *RestoreSetAsidePlan) HasWork() bool {
	return p != nil && len(p.Restore) > 0 && len(p.Occupied) == 0
}

// RestoreSetAsideResult is what ApplyRestoreSetAside did.
type RestoreSetAsideResult struct {
	Mod  domain.ModReference `json:"mod"`
	Name string              `json:"name,omitempty"`
	// Dir is the set-aside's folder; Removed reports that the restore
	// emptied it and removed it.
	Dir     string `json:"dir"`
	Removed bool   `json:"removed,omitzero"`
	// Restored is every file put back.
	Restored []SetAsideFile `json:"restored"`
	// Warnings are the flow's own reports.
	Warnings []string `json:"warnings,omitempty"`
}

// ErrNoSetAside is PlanRestoreSetAside's refusal when the game holds no
// set-aside for the mod.
var ErrNoSetAside = errors.New("no set-aside files")

// occupied reports whether something is at one of m's original paths.
func occupied(m *SetAsideManifest) bool {
	return slices.ContainsFunc(m.Files, func(f SetAsideFile) bool {
		_, err := os.Lstat(f.Original)
		return err == nil
	})
}

// PlanRestoreSetAside plans putting the newest set-aside of the mod
// sourceID/modID back (a bare modID matches any source, and refuses when
// the game holds set-asides of the id from more than one). It reads; it
// writes nothing.
func (s *Service) PlanRestoreSetAside(ctx context.Context, game *domain.Game, sourceID, modID string) (*RestoreSetAsidePlan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	found, err := s.setAsidesFor(game.ID, sourceID, modID)
	if err != nil {
		return nil, fmt.Errorf("reading the set-aside folder: %w", err)
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("%w for mod %s in %s: lmm sets files aside only when a reset finds files the mod made or you edited, or when it deletes a cached copy you edited", ErrNoSetAside, modID, game.ID)
	}
	if sourceID == "" {
		for _, e := range found[1:] {
			if e.manifest.SourceID != found[0].manifest.SourceID {
				return nil, fmt.Errorf("mod %s has set-aside files from more than one source (%s and %s); name one with -s/--source",
					modID, found[0].manifest.SourceID, e.manifest.SourceID)
			}
		}
	}
	newest := found[0]
	for _, e := range found {
		// #702: copies of edited files are set aside on their own, while the
		// mod's file is still in the way of them: an older set-aside that
		// can be put back is not hidden behind one.
		if e.manifest.Purpose != SetAsidePurposeEdited || !occupied(e.manifest) {
			newest = e
			break
		}
	}
	plan := &RestoreSetAsidePlan{SetAside: *newest.manifest, Dir: newest.dir, Restore: []SetAsideFile{}}
	for _, f := range newest.manifest.Files {
		if _, err := os.Lstat(filepath.Join(newest.dir, filepath.FromSlash(f.Stored))); err != nil {
			plan.Missing = append(plan.Missing, f)
			continue
		}
		if _, err := os.Lstat(f.Original); err == nil {
			plan.Occupied = append(plan.Occupied, f)
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("checking %s: %w", f.Original, err)
		}
		plan.Restore = append(plan.Restore, f)
	}
	name := setAsideModName(newest.manifest.ModName, modID)
	switch {
	case len(plan.Occupied) > 0:
		plan.Note = fmt.Sprintf("%d of the files set aside for %s are in the way of something there now, so nothing can be restored until you move or delete them.", len(plan.Occupied), name)
	case len(plan.Restore) > 0:
		plan.Note = fmt.Sprintf("Restoring puts %d %s set aside for %s on %s back where %s.", len(plan.Restore), plural(len(plan.Restore), "file", "files"),
			name, newest.manifest.CreatedAt.Local().Format("2006-01-02 15:04"), plural(len(plan.Restore), "it was", "they were"))
	}
	return plan, nil
}

// ApplyRestoreSetAside carries out plan under the mutation lock: every
// file in plan.Restore is moved back. It refuses, having moved nothing,
// when any of them has a file at its original path again, or the
// set-aside no longer holds it.
//
// sink may be nil.
func (s *Service) ApplyRestoreSetAside(ctx context.Context, game *domain.Game, plan *RestoreSetAsidePlan, sink EventSink) (*RestoreSetAsideResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &RestoreSetAsideResult{}, err
	}
	defer release()
	if plan == nil {
		return &RestoreSetAsideResult{}, errors.New("restore plan is nil: call PlanRestoreSetAside first")
	}
	m := plan.SetAside
	result := &RestoreSetAsideResult{
		Mod:  domain.ModReference{SourceID: m.SourceID, ModID: m.ModID, Version: m.ModVersion},
		Name: m.ModName, Dir: plan.Dir, Restored: []SetAsideFile{},
	}
	if m.GameID != game.ID {
		return result, fmt.Errorf("this set-aside belongs to %s, not %s", m.GameID, game.ID)
	}
	if len(plan.Occupied) > 0 {
		return result, occupiedError(plan.Occupied)
	}
	var occupied, gone []SetAsideFile
	for _, f := range plan.Restore {
		if _, err := os.Lstat(filepath.Join(plan.Dir, filepath.FromSlash(f.Stored))); err != nil {
			gone = append(gone, f)
		}
		if _, err := os.Lstat(f.Original); err == nil || !errors.Is(err, fs.ErrNotExist) {
			occupied = append(occupied, f)
		}
	}
	if len(occupied) > 0 {
		return result, fmt.Errorf("%w: %w", ErrStalePlan, occupiedError(occupied))
	}
	if len(gone) > 0 {
		return result, fmt.Errorf("%w: the set-aside no longer holds %s, so nothing was restored; plan the restore again", ErrStalePlan, joinSetAside(gone))
	}
	var restoreErr error
	restored := map[string]bool{}
	for _, f := range plan.Restore {
		if err := ctx.Err(); err != nil {
			restoreErr = err
			break
		}
		if err := restoreSetAsideFile(plan.Dir, f); err != nil {
			restoreErr = fmt.Errorf("restoring %s: %w", f, err)
			break
		}
		restored[f.Stored] = true
		result.Restored = append(result.Restored, f)
	}
	// What is left in the set-aside is what its manifest now names.
	left := []SetAsideFile{}
	for _, f := range m.Files {
		if restored[f.Stored] {
			continue
		}
		if _, err := os.Lstat(filepath.Join(plan.Dir, filepath.FromSlash(f.Stored))); err == nil {
			left = append(left, f)
		}
	}
	if len(left) == 0 {
		if err := os.RemoveAll(plan.Dir); err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("the emptied set-aside folder %s could not be removed: %v", plan.Dir, err))
		} else {
			result.Removed = true
		}
	} else {
		m.Files = left
		if err := writeSetAsideManifest(plan.Dir, &m); err != nil {
			result.Warnings = append(result.Warnings, err.Error())
		}
	}
	if restoreErr != nil {
		return result, restoreErr
	}
	if sink != nil {
		sink(ModEvent{Scope: Scope{Op: OpRestoreSetAside, Mod: &result.Mod, ModName: m.ModName}, Phase: DeployDeployed,
			Version: m.ModVersion, Detail: fmt.Sprintf("restored %d set-aside file(s)", len(result.Restored))})
	}
	return result, nil
}

// occupiedError is the refusal naming the set-aside files something is in
// the way of.
func occupiedError(files []SetAsideFile) error {
	return fmt.Errorf("something is at the original place of %s now, so nothing was restored; move or delete it, then restore again", joinSetAside(files))
}

// joinSetAside is files' deploy paths, comma-separated.
func joinSetAside(files []SetAsideFile) string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.String()
	}
	return strings.Join(names, ", ")
}

// setAsideModName is name, or the mod id when the manifest has none.
func setAsideModName(name, modID string) string {
	if name != "" {
		return name
	}
	return "mod " + modID
}
