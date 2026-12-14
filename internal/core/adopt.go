// Package core: this file holds the local-scan + adopt flow - ScanLocal,
// PlanAdopt, ApplyAdoptBackfill/ApplyAdopt and the types they own - lifted
// out of cmd/lmm/import.go's runImportScan (plus its tryMatchSources,
// importExistingMod and duplicated copyFileStreaming helpers) by v2 Phase 2
// Unit K (#291).
//
// "Adopt" is the naming this flow uses for what the CLI still calls `lmm
// import` scan mode: bringing an UNTRACKED mod that is already sitting in
// the game's mod_path under lmm's management. "Import" stays reserved for
// the profile-import flow (PlanImport/ApplyImport) and for archive import
// (Task 19). The CLI command name is unchanged.
//
// Shape note (why there are two Apply entry points, not one). The pre-lift
// engine performed the metadata backfill - a mutation - BEFORE printing its
// outcome ("Updated metadata for N existing mod(s)"), and both of those
// happen BEFORE the "Import these mods? [y/N]" confirmation that gates the
// adoption itself; declining the prompt kept the backfill. A single Apply
// could not reproduce that: called after the prompt it would lose the
// backfill on a decline (and on the "All mods are already tracked!" early
// return), and called before it would have to move the prompt. So the
// backfill is its own small Apply - ApplyAdoptBackfill - which the frontend
// runs while rendering the scan, and ApplyAdopt is the adoption loop that
// runs after the decision. Both share one AdoptPlan and one staleness
// precondition.
package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
)

// LocalScan is the pure, displayable result of scanning a game's mod_path
// for files lmm does not track yet - the facts the CLI's leading caveat
// note and its "Found %d files, %d untracked" line are rendered from.
type LocalScan struct {
	// Tracked is every scanned entry lmm already knows about (a symlink it
	// deployed, or a name matching an installed mod). Tracked+Untracked is
	// the scan's total.
	Tracked []ScanResult `json:"tracked"`
	// Untracked is every scanned entry an adopt would take on, in scan
	// order. PlanAdopt upgrades these entries in place when a source match
	// is found, so Untracked[i] and AdoptPlan.Matches[i] describe the same
	// entry. In a plan that names its entries (AdoptOptions.Only), it holds
	// only the named ones; the rest are AdoptPlan.Unselected.
	Untracked []ScanResult `json:"untracked"`

	// Backfill is every installed mod whose row is source-linked (a real
	// SourceID, not local and not empty) but is missing its Author or
	// SourceURL - the candidates ApplyAdoptBackfill re-fetches metadata
	// for, and the count the CLI's "Backfilling metadata for %d mod(s)..."
	// line reports. ScanLocal reports every candidate; PlanAdopt drops them
	// all when AdoptOptions.SkipMatch is set, so a plan's Scan.Backfill is
	// exactly what ApplyAdoptBackfill will process. A candidate whose
	// source has no game-ID mapping is still counted here (the pre-lift
	// engine counted it too) and then silently skipped by the apply.
	Backfill []domain.InstalledMod `json:"backfill"`

	// UncheckedForLinks names the untracked entries the scan could not
	// finish looking inside for links into lmm's cache, because its
	// scan-wide budget ran out (#685): nothing proved them lmm's, so they
	// are offered like any untracked entry, but they may be. omitempty.
	UncheckedForLinks []string `json:"unchecked_for_links,omitempty"`

	// ExtractModeWarning is true for a game that is not in copy mode, where
	// adoption tracks mods in place without caching them - the caveat the
	// CLI prints before the scan.
	//
	// The CLI does NOT render from this field: its caveat must print BEFORE
	// the scan can fail (see runImportScan), and this field only exists once
	// the scan has already succeeded, so cmd derives the same fact from
	// game.DeployMode itself. The field carries the rule for a frontend that
	// renders a finished LocalScan rather than a live stream - `lmm serve`
	// is its intended consumer; nothing in-tree reads it today.
	ExtractModeWarning bool `json:"extract_mode_warning"`
}

// AdoptMatch is one untracked entry's source-matching outcome. There is one
// per LocalScan.Untracked entry, in the same order, whether or not any
// lookup was performed (AdoptOptions.SkipMatch leaves Mod/File/Error all
// zero).
type AdoptMatch struct {
	// Untracked is the entry AS PLANNED: the scanned ScanResult with the
	// match already folded in (Mod's identity fields, MatchedSource and
	// ResolvedFile), which is what ApplyAdopt adopts. It is the same value
	// as the corresponding LocalScan.Untracked entry.
	Untracked ScanResult `json:"untracked"`
	// Mod is the source hit itself - the best-scoring candidate across
	// every searchable source (#27) - kept as the match's provenance. nil
	// means no candidate cleared the confidence threshold, so the entry
	// stays untracked and is adopted as a local mod.
	Mod *domain.Mod `json:"mod,omitempty"`
	// File is the matched source's own file this archive corresponds to
	// (#139), resolved by EXACT FileName match only (no version fallback: a
	// name-search match is not strong enough evidence for a guess). nil when
	// nothing resolved.
	File *domain.DownloadableFile `json:"file,omitempty"`
	// Score is how confident the match is, 0..1, from adopt_score.go's
	// name-similarity rule plus its version-agreement bonus (#27). Present
	// only alongside a Mod: a refused candidate is not a match, so its
	// score is not part of the plan.
	Score float64 `json:"score,omitzero"`
	// ScoreClass is the band Score falls in - "exact", "strong" or
	// "probable" - so a frontend can say how sure the match is without
	// interpreting a float. Empty when Mod is nil.
	ScoreClass AdoptMatchClass `json:"score_class,omitzero"`
	// Error is set only when EVERY searchable source errored - the
	// tryMatchSources semantics this flow preserves: any source that
	// responds at all, even with zero results, makes "no match" the honest
	// outcome rather than a stale error from an unrelated source.
	Error string `json:"error,omitempty"`
	// ManagedElsewhere marks the entry to adopt as managed by another
	// program (#684, AdoptOptions.ManagedElsewhere): tracked, never
	// deployed, updated or deep-verified by lmm. An entry whose mod another
	// profile of the game already has in that state is marked too: the
	// state is the game's, so it is adopted that way whatever was asked.
	// omitzero.
	ManagedElsewhere bool `json:"managed_elsewhere,omitzero"`
	// DuplicateOf names the mod the entry duplicates (#685): an installed
	// one (AdoptPlan.Duplicates' reason, per entry), or the mod an entry
	// earlier in the plan adopts. The adopt skips it, and says so.
	// omitempty.
	DuplicateOf string `json:"duplicate_of,omitempty"`
	// DuplicateOfEntry, beside DuplicateOf, names the entry earlier in the
	// plan whose mod this one duplicates (#685: two entries that resolve to
	// the same source mod), when it is not an installed mod. omitempty.
	DuplicateOfEntry string `json:"duplicate_of_entry,omitempty"`
	// gameManagedBy is the program another profile of the game has this
	// entry's mod handed to (#684), which adopts it as managed whatever a
	// selection asks.
	gameManagedBy string
	// FileError is the reason File could not be resolved, when the source's
	// own file listing failed. Non-fatal and distinct from Error: the match
	// stands, the adoption is just marker-less (the CLI reports it as a
	// --verbose-only "could not resolve source file" line).
	FileError string `json:"file_error,omitempty"`
}

// AdoptPlan is the pure, displayable plan for adopting a game's untracked
// mod_path entries: the scan, each entry's source-matching outcome, and the
// duplicates an adopt would skip. Computing it performs source reads but no
// writes, so a caller may compute it speculatively, render it, and discard
// it.
type AdoptPlan struct {
	GameID  string `json:"game_id"`
	Profile string `json:"profile"`

	// Scan is the underlying LocalScan, with Untracked already upgraded by
	// whatever matching ran.
	Scan *LocalScan `json:"scan"`
	// Matches has one entry per Scan.Untracked entry, in the same order.
	Matches []AdoptMatch `json:"matches"`
	// Duplicates names every untracked entry (by file name) whose detected
	// mod name normalizes onto an ALREADY-INSTALLED mod's name - the
	// plan-time preview of what ApplyAdopt will skip. ApplyAdopt re-checks
	// as it goes, against a set that grows with each adoption, so it also
	// catches duplicates that exist only WITHIN the batch; those are marked
	// per entry instead (AdoptMatch.DuplicateOfEntry, #685), and the
	// installed set may change before Apply, which is why this is a preview
	// and not the contract.
	Duplicates []string `json:"duplicates"`
	// SkipMatch records the option the plan was computed with, so a reader
	// can tell "no source matched" from "no lookup was attempted".
	SkipMatch bool `json:"skip_match"`
	// ManagedBy is the program the entries marked ManagedElsewhere are
	// adopted as managed by (AdoptOptions.ManagedBy). omitempty.
	ManagedBy string `json:"managed_by,omitempty"`
	// Unselected is every untracked entry a plan that names its entries
	// leaves alone (#685, AdoptOptions.Only): scanned, not looked up, not
	// adopted - so Matches is exactly what the adopt takes on. omitempty:
	// a plan that adopts everything has none.
	Unselected []ScanResult `json:"unselected,omitempty"`

	// installed is the installed-mod set the plan was computed against, for
	// WithSelection's duplicate marks.
	installed []domain.InstalledMod `json:"-"`

	// snapshot is ruling 5's staleness precondition: the installed-mod set
	// this plan was computed from. Both applies re-derive it and return
	// ErrStalePlan when it no longer matches. Unexported and outside the
	// wire contract - a frontend round-trips the plan through its own
	// store, not through JSON.
	snapshot installedSnapshot `json:"-"`
}

// AdoptOptions configures PlanAdopt. Ruling 6: the confirmation the CLI
// prompts for is not here - the frontend inspects the plan, decides, and
// simply does not call ApplyAdopt when the answer is no.
type AdoptOptions struct {
	// SkipMatch suppresses BOTH source matching and the metadata backfill,
	// exactly as `lmm import --skip-match` does.
	SkipMatch bool
	// DryRun is passed through to the scan. It does not make the flow dry
	// by itself: a dry run is a caller that plans and never applies.
	DryRun bool
	// Only names the untracked entries to adopt, by file name (as the scan
	// reports them) (#685). A plan that names entries - Only is not nil, or
	// ManagedElsewhere names any - adopts exactly those (a ManagedElsewhere
	// entry is named by being there) and leaves every other untracked entry
	// alone; one that names none adopts every untracked entry. A non-nil,
	// empty Only names nothing, so such a plan adopts only ManagedElsewhere's
	// entries, if any: the web UI's "Select none".
	//
	// Every named entry is adopted or the plan refuses it: a name the scan
	// does not report at all is ErrUnknownAdoptEntry, and one it reports as
	// already tracked is ErrAdoptEntryTracked, naming the mod it belongs
	// to. A named entry that duplicates an installed mod stays in the plan
	// with its AdoptMatch.DuplicateOf, and the adopt reports its skip.
	Only []string
	// ManagedElsewhere names the untracked entries, by file name (as the
	// scan reports them), to adopt as managed by another program (#684):
	// lmm tracks such a mod where it sits and never deploys, updates or
	// deep-verifies it. Naming one selects it, as Only does.
	ManagedElsewhere []string
	// ManagedBy is the user's note naming that program; it may be empty.
	ManagedBy string
}

// ErrUnknownAdoptEntry refuses AdoptOptions.Only or ManagedElsewhere
// naming an entry the scan did not find in the mod folder.
var ErrUnknownAdoptEntry = errors.New("no untracked entry by that name")

// ErrAdoptEntryTracked refuses AdoptOptions.Only or ManagedElsewhere naming
// an entry the scan reports as already tracked (#685): the error names the
// mod it belongs to. An installed mod is handed to another program with
// SetModManagedElsewhere, not adopted again.
var ErrAdoptEntryTracked = errors.New("already tracked by lmm")

// AdoptBackfillResult reports ApplyAdoptBackfill's outcome. Backfilled
// counts rows whose metadata was fetched AND saved; a fetch failure, a save
// failure and an unmapped source all leave it unchanged.
type AdoptBackfillResult struct {
	Backfilled int `json:"backfilled"`
}

// AdoptResult reports ApplyAdopt's outcome. Adopted/Skipped/Failed count
// untracked entries, and every entry with a detected mod lands in exactly
// one of them.
//
// Warnings holds the per-mod merged-pak sync's own diagnostics (#197). They
// are ALSO emitted as AdoptSyncWarning events at their point of occurrence,
// which is how the CLI renders them (interleaved with the per-mod lines,
// exactly as the pre-lift engine did) - a streaming frontend must therefore
// NOT print Warnings as well, or every warning appears twice. The field is
// for callers that take the result and never watched the stream.
type AdoptResult struct {
	Adopted int `json:"adopted"`
	Skipped int `json:"skipped"`
	Failed  int `json:"failed"`

	// Backfilled is how many EXISTING installed rows had their metadata
	// re-fetched by the ApplyAdoptBackfill that ran as part of the same
	// user-level adopt (AdoptBackfillResult.Backfilled, folded in).
	//
	// ApplyAdopt never sets it, and that is deliberate rather than an
	// oversight: the backfill is its own Apply (see the file's shape note -
	// the pre-lift engine ran it BEFORE the "import these mods?" prompt, so
	// declining kept it), and a convenience wrapper that ran both would be
	// exactly the kind of thing v2 Phase 3 forbids. What varies is whether
	// a frontend reports the two separately or together, so the field is
	// the caller's to fill: the CLI prints the backfill line while
	// rendering the scan and leaves this zero, while `lmm serve` runs both
	// applies inside ONE job and folds the count in here, because a job has
	// exactly one result document to answer with.
	//
	// It is NOT foldable into Adopted/Skipped/Failed: those three count
	// UNTRACKED ENTRIES the adopt considered, and every such entry lands in
	// exactly one of them. A backfilled row is an already-installed mod
	// that was never a candidate for adoption at all; adding it to any of
	// the three would make all three lie.
	//
	// omitzero, so a document that carries no backfill is byte-identical to
	// what it was before this field existed.
	Backfilled int `json:"backfilled,omitzero"`

	Warnings []string `json:"warnings,omitempty"`

	// SkippedEntries carries one entry per SKIPPED untracked entry (#685),
	// appended where Skipped is bumped, with Reason the skip's own reason
	// ("duplicate of \"<mod>\""), so a caller that never watched the stream
	// still learns which entry was skipped and why. omitempty.
	SkippedEntries []ItemFailure `json:"skipped_entries,omitempty"`

	// Failures carries one entry per FAILED untracked entry, appended at
	// the point Failed is bumped, with Reason equal to the AdoptFailed
	// event's own reason verbatim (#308) - so `--json`, which suppresses
	// events by design, still says WHICH entry failed and why instead of
	// only how many did. Name is the scanned file name, the way the plain
	// line names it. omitempty: a clean adopt carries no key.
	Failures []ItemFailure `json:"failures,omitempty"`
}

// ScanLocal scans game's mod_path for entries lmm does not track yet and
// reports them split into Tracked/Untracked, alongside the installed rows
// whose source metadata is incomplete (Backfill) and whether this game's
// deploy mode makes adoption an in-place, uncached affair. The profile
// scanned against is opts.ProfileName.
//
// It is side-effect-free: no DB writes, no filesystem changes, no source
// calls.
//
// It stays EXPORTED with no production caller: PlanAdopt reads through its
// own unexported scanLocal twin below (Task 18 review Minor 3, #291) so the
// precondition snapshot and the reported scan can share one read, which
// leaves ScanLocal itself called by tests only today. It is the scan-only
// query a non-mutating frontend needs - `lmm serve` is its intended
// consumer, same reasoning as LocalScan.ExtractModeWarning above.
func (s *Service) ScanLocal(ctx context.Context, game *domain.Game, opts ScanOptions) (*LocalScan, error) {
	scan, _, err := s.scanLocal(ctx, game, opts)
	return scan, err
}

// scanLocal is ScanLocal's internal twin: it ALSO returns the installed-mod
// set the scan was computed against, so PlanAdopt can build its duplicate
// preview and its staleness snapshot from the same read instead of asking
// the DB three times for three views that could disagree (Task 18 review,
// minor 3). The pre-lift engine likewise read the set exactly once.
func (s *Service) scanLocal(ctx context.Context, game *domain.Game, opts ScanOptions) (*LocalScan, []domain.InstalledMod, error) {
	installedMods, err := s.GetInstalledMods(ctx, game.ID, opts.ProfileName)
	if err != nil {
		return nil, nil, fmt.Errorf("getting installed mods: %w", err)
	}

	// #685: lmm's own records and cache links mark an entry as tracked, in
	// any profile, alongside the profile's installed names.
	tracking, err := s.scanTrackingFor(ctx, game, game.ModPath)
	if err != nil {
		return nil, nil, fmt.Errorf("reading what lmm deployed: %w", err)
	}
	results, err := s.newImporter(game).scanModPath(ctx, game, installedMods, opts, tracking)
	if err != nil {
		return nil, nil, fmt.Errorf("scanning mod_path: %w", err)
	}

	scan := &LocalScan{ExtractModeWarning: game.DeployMode != domain.DeployCopy}
	for _, r := range results {
		if r.AlreadyTracked {
			scan.Tracked = append(scan.Tracked, r)
			continue
		}
		scan.Untracked = append(scan.Untracked, r)
		if slices.Contains(tracking.unchecked, r.FileName) {
			scan.UncheckedForLinks = append(scan.UncheckedForLinks, r.FileName)
		}
	}

	for _, im := range installedMods {
		if im.SourceID == domain.SourceLocal || im.SourceID == "" {
			continue
		}
		if im.Author != "" && im.SourceURL != "" {
			continue
		}
		scan.Backfill = append(scan.Backfill, im)
	}

	return scan, installedMods, nil
}

// PlanAdopt scans game's mod_path and resolves every untracked entry
// against the game's configured sources, producing the plan both applies
// consume. It performs source READS (search, and one file listing per
// match) but writes nothing.
func (s *Service) PlanAdopt(ctx context.Context, game *domain.Game, profileName string, opts AdoptOptions) (*AdoptPlan, error) {
	// #451 F3: a dry run must not promise what its own Apply refuses.
	if err := s.refuseModPathMoved(ctx, game.ID); err != nil {
		return nil, err
	}
	// #462: adopting records files in the game directory as this
	// profile's deployment, and that directory holds the active profile's.
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbAdopt); err != nil {
		return nil, err
	}
	scan, installedMods, err := s.scanLocal(ctx, game, ScanOptions{ProfileName: profileName, DryRun: opts.DryRun})
	if err != nil {
		return nil, err
	}
	if opts.SkipMatch {
		// --skip-match suppresses the backfill as well as the matching, so
		// the plan carries nothing for ApplyAdoptBackfill to do.
		scan.Backfill = nil
	}

	managedBy, err := cleanManagedBy(opts.ManagedBy)
	if err != nil {
		return nil, err
	}
	plan := &AdoptPlan{
		GameID:    game.ID,
		Profile:   profileName,
		Scan:      scan,
		SkipMatch: opts.SkipMatch,
	}
	// #685: a named entry is adopted or refused with its reason, never
	// dropped; naming any leaves the others alone.
	for _, name := range opts.Only {
		if err := checkAdoptEntry(scan, name, false); err != nil {
			return nil, err
		}
	}
	for _, name := range opts.ManagedElsewhere {
		if err := checkAdoptEntry(scan, name, true); err != nil {
			return nil, err
		}
	}
	managed := make(map[string]bool, len(opts.ManagedElsewhere))
	for _, name := range opts.ManagedElsewhere {
		managed[name] = true
	}
	if opts.Only != nil || len(managed) > 0 {
		var selected []ScanResult
		for _, r := range scan.Untracked {
			if managed[r.FileName] || slices.Contains(opts.Only, r.FileName) {
				selected = append(selected, r)
			} else {
				plan.Unselected = append(plan.Unselected, r)
			}
		}
		scan.Untracked = selected
	}
	plan.Matches = make([]AdoptMatch, len(scan.Untracked))
	if len(managed) > 0 {
		plan.ManagedBy = managedBy
	}

	for i := range scan.Untracked {
		if !opts.SkipMatch {
			s.matchUntracked(ctx, game, &scan.Untracked[i], &plan.Matches[i])
		}
		s.stampDisplayVersion(scan.Untracked[i].Mod, false) // #458
		plan.Matches[i].Untracked = scan.Untracked[i]
		plan.Matches[i].ManagedElsewhere = managed[scan.Untracked[i].FileName]
		// #684 re-review (4): the state is the game's, so a mod another
		// profile has handed to another program is adopted the same way.
		if by, ok := s.gameManagedBy(ctx, game, scan.Untracked[i]); ok {
			plan.Matches[i].gameManagedBy = by
			if !plan.Matches[i].ManagedElsewhere {
				plan.Matches[i].ManagedElsewhere = true
				if plan.ManagedBy == "" {
					plan.ManagedBy = by
				}
			}
		}
	}

	// Both the duplicate preview and the staleness snapshot read the SAME
	// installed-mod set the scan classified against - one read, one view.
	plan.installed = installedMods
	plan.markDuplicates()
	if plan.snapshot, err = s.snapshotOf(ctx, game.ID, installedMods); err != nil {
		return nil, err
	}

	return plan, nil
}

// markDuplicates sets each match's DuplicateOf (and DuplicateOfEntry) and
// the plan's Duplicates the way ApplyAdopt will decide them (#685): an
// entry whose mod name normalizes onto an installed mod's, or onto an
// entry's earlier in the plan - two entries that resolve to the same
// source mod - is skipped.
func (p *AdoptPlan) markDuplicates() {
	var importer Importer
	seen := slices.Clone(p.installed)
	entryOf := map[int]string{} // index into seen -> the entry that put it there
	p.Duplicates = nil
	for i := range p.Matches {
		m := &p.Matches[i]
		m.DuplicateOf, m.DuplicateOfEntry = "", ""
		r := m.Untracked
		if r.Mod == nil {
			continue
		}
		if dup := importer.findDuplicateMod(r.Mod.Name, seen); dup != nil {
			m.DuplicateOf = cmp.Or(dup.Name, domain.ModKey(dup.SourceID, dup.ID))
			// findDuplicateMod answers with a pointer into seen.
			idx := -1
			for j := range seen {
				if &seen[j] == dup {
					idx = j
				}
			}
			if entry, ok := entryOf[idx]; ok {
				m.DuplicateOfEntry = entry
			} else {
				p.Duplicates = append(p.Duplicates, r.FileName)
			}
			continue
		}
		entryOf[len(seen)] = r.FileName
		seen = append(seen, domain.InstalledMod{Mod: *r.Mod})
	}
}

// AdoptSelection narrows an AdoptPlan to the entries a frontend picked
// after planning (#685, AdoptPlan.WithSelection): the web UI's per-entry
// boxes, applied when the adopt is confirmed rather than by re-planning -
// a re-plan would repeat every entry's source search on every tick.
type AdoptSelection struct {
	// Only, ManagedElsewhere and ManagedBy mean what AdoptOptions' fields
	// of the same names mean.
	Only             []string
	ManagedElsewhere []string
	ManagedBy        string
}

// Empty reports whether sel names nothing at all: the plan is applied as
// it was computed.
func (sel AdoptSelection) Empty() bool {
	return sel.Only == nil && len(sel.ManagedElsewhere) == 0 && sel.ManagedBy == ""
}

// WithSelection returns a copy of p narrowed to sel, with no source
// request: every picked entry keeps the match p computed for it. It picks
// only among p's Matches - an entry p left Unselected was never looked up,
// so naming it is ErrUnknownAdoptEntry (re-plan with it named) - and
// refuses a tracked or unknown name as PlanAdopt does. The copy keeps p's
// staleness precondition, and its duplicate marks are recomputed for the
// narrowed set.
func (p *AdoptPlan) WithSelection(sel AdoptSelection) (*AdoptPlan, error) {
	managedBy, err := cleanManagedBy(sel.ManagedBy)
	if err != nil {
		return nil, err
	}
	all := &LocalScan{Tracked: p.Scan.Tracked}
	for _, m := range p.Matches {
		all.Untracked = append(all.Untracked, m.Untracked)
	}
	check := func(name string, managed bool) error {
		if slices.ContainsFunc(p.Unselected, func(r ScanResult) bool { return r.FileName == name }) {
			return fmt.Errorf("%w: %q was not looked up in this plan; plan again with it named", ErrUnknownAdoptEntry, name)
		}
		return checkAdoptEntry(all, name, managed)
	}
	for _, name := range sel.Only {
		if err := check(name, false); err != nil {
			return nil, err
		}
	}
	for _, name := range sel.ManagedElsewhere {
		if err := check(name, true); err != nil {
			return nil, err
		}
	}

	out := *p
	scan := *p.Scan
	out.Scan = &scan
	out.Matches, out.Unselected, scan.Untracked = nil, slices.Clone(p.Unselected), nil
	out.ManagedBy = ""
	if len(sel.ManagedElsewhere) > 0 {
		out.ManagedBy = managedBy
	}
	named := sel.Only != nil || len(sel.ManagedElsewhere) > 0
	for _, m := range p.Matches {
		name := m.Untracked.FileName
		managed := slices.Contains(sel.ManagedElsewhere, name)
		if named && !managed && !slices.Contains(sel.Only, name) {
			out.Unselected = append(out.Unselected, m.Untracked)
			continue
		}
		m.ManagedElsewhere = managed || m.gameManagedBy != ""
		if !managed && m.gameManagedBy != "" && out.ManagedBy == "" {
			out.ManagedBy = m.gameManagedBy
		}
		out.Matches = append(out.Matches, m)
		scan.Untracked = append(scan.Untracked, m.Untracked)
	}
	out.markDuplicates()
	return &out, nil
}

// matchUntracked resolves one untracked entry against the game's sources,
// folding a hit into r (identity fields, MatchedSource, ResolvedFile) and
// recording the outcome in m. Every failure is recorded, never returned:
// the pre-lift engine treated a lookup failure and a file-listing failure
// alike as non-fatal, keeping the entry adoptable as a local mod.
func (s *Service) matchUntracked(ctx context.Context, game *domain.Game, r *ScanResult, m *AdoptMatch) {
	if r.Mod == nil {
		return
	}

	matched, score, err := s.matchScannedMod(ctx, game, r.Mod.Name, r.Mod.Version)
	if err != nil {
		m.Error = err.Error()
		return
	}
	if matched == nil {
		return
	}

	m.Mod = matched
	m.Score = score
	m.ScoreClass = adoptMatchClass(score)
	r.Mod.ID = matched.ID
	r.Mod.SourceID = matched.SourceID
	r.Mod.Name = matched.Name
	r.Mod.Author = matched.Author
	r.Mod.Summary = matched.Summary
	r.Mod.SourceURL = matched.SourceURL
	r.Mod.PictureURL = matched.PictureURL
	r.Mod.ManualOnly = matched.ManualOnly       // #543: the source's own classification
	r.Mod.Distributable = matched.Distributable // #627
	// #687: r.Mod.GameID stays lmm's game id, as the scan set it. A
	// source answers with its OWN game id (CurseForge's numeric one), and
	// copying that here saved the adopted row under another game than the
	// profile ref that completes it.
	r.MatchedSource = matched.SourceID

	// #139: resolve which of the matched source's files this is. Exact
	// FileName match only - a name-search match is not strong enough
	// evidence for a version-based guess. Non-fatal: failure keeps the
	// marker-less adoption.
	file, ferr := s.resolveImportedFile(ctx, game, matched.SourceID, matched, r.FileName, r.Mod.Version, false)
	if ferr != nil {
		m.FileError = ferr.Error()
		return
	}
	if file != nil {
		m.File = file
		r.ResolvedFile = file
	}
}

// matchScannedMod searches every source configured for game that declares
// search capability, in SourcesForGame's ID-sorted order, SCORES every
// candidate the searches turn up against the scanned archive's own detected
// name and version, and returns the best one - or nil when none of them
// clears adoptMatchThreshold (#27).
//
// It used to return the first hit from the first source that had one, which
// mis-attributed an archive whenever a source's own relevance ranking put a
// different mod first: searching "skyui" returns "SkyUI Flashlite", and the
// archive would then be tracked as that mod, with its version history and
// its update target. Candidates are now compared across ALL sources rather
// than within the first one that answers, because the best match for an
// archive is not necessarily in the alphabetically-first source; see
// adopt_score.go for the rule and its tie-breaks. A source whose search
// returns an EXACT name match ends the round early - nothing can beat it,
// so the remaining sources are not worth a round trip.
//
// The returned score is the best one seen even when it was refused, so a
// caller can report how close the nearest miss came.
//
// Error semantics (PR #124 review round 1) are unchanged: a single source
// failing does not make the overall round a failure - any source that
// responds at all, even with zero results, proves a real search happened
// and "no match" is the honest outcome (nil, nil), not a stale error from
// an unrelated source that happened to fail first. An error is returned
// only when EVERY searchable source failed - lastErr then reports the most
// recent one. No search-capable sources configured is likewise a clean
// no-match, not an error.
func (s *Service) matchScannedMod(ctx context.Context, game *domain.Game, modName, modVersion string) (*domain.Mod, float64, error) {
	sources, err := s.SourcesForGame(game.ID)
	if err != nil {
		return nil, 0, err
	}

	var candidates []domain.Mod
	var lastErr error
	anySucceeded := false
	for _, src := range sources {
		if !source.CapabilitiesOf(src).Search {
			continue
		}

		searchResult, err := s.SearchMods(ctx, src.ID(), game.ID, modName, "", nil, 0, 0)
		if err != nil {
			lastErr = err
			continue
		}
		anySucceeded = true
		candidates = append(candidates, searchResult.Mods...)

		if best, score := adoptBestCandidate(modName, modVersion, candidates); best != nil && score >= 1 {
			return best, score, nil
		}
	}

	if !anySucceeded && lastErr != nil {
		return nil, 0, lastErr
	}

	best, score := adoptBestCandidate(modName, modVersion, candidates)
	return best, score, nil
}

// ApplyAdoptBackfill re-fetches and saves the source metadata missing from
// plan.Scan.Backfill's rows (Author/Summary/SourceURL), leaving every other
// field alone. Every per-row failure is non-fatal and reported as a
// --verbose-only note; only a stale plan or a cancelled context aborts.
// sink may be nil.
//
// See this file's package comment for why the backfill is its own Apply.
func (s *Service) ApplyAdoptBackfill(ctx context.Context, game *domain.Game, plan *AdoptPlan, sink EventSink) (*AdoptBackfillResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &AdoptBackfillResult{}, err
	}
	defer release()

	result := &AdoptBackfillResult{}
	// #462: adopting records files in the game directory as this
	// profile's deployment, and that directory holds the active profile's.
	if err := s.requireActiveProfile(ctx, game.ID, plan.Profile, VerbAdopt); err != nil {
		return result, err
	}
	if err := s.checkPlanFresh(ctx, plan.GameID, plan.Profile, plan.snapshot); err != nil {
		return result, err
	}

	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}
	note := func(im domain.InstalledMod, phase DeployPhase, msg string) {
		emit(StepEvent{
			Scope: Scope{
				Op:      OpAdopt,
				Mod:     &domain.ModReference{SourceID: im.SourceID, ModID: im.ID},
				ModName: im.Name,
			},
			Phase:  phase,
			Detail: msg,
		})
	}

	for _, im := range plan.Scan.Backfill {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		// A source with no game-ID mapping cannot be queried at all; the
		// pre-lift engine skipped it silently, without a note.
		sourceGameID, ok := game.SourceIDs[im.SourceID]
		if !ok {
			continue
		}

		mod, err := s.GetMod(ctx, im.SourceID, sourceGameID, im.ID)
		if err != nil {
			note(im, AdoptBackfillNote, fmt.Sprintf("%s: metadata fetch failed: %v", im.Name, err))
			continue
		}

		updated := im
		if im.Author == "" && mod.Author != "" {
			updated.Author = mod.Author
		}
		if im.Summary == "" && mod.Summary != "" {
			updated.Summary = mod.Summary
		}
		if im.SourceURL == "" && mod.SourceURL != "" {
			updated.SourceURL = mod.SourceURL
		}
		// #514: the full-row save re-keys installed_mod_files, dropping every
		// checksum; a metadata backfill changes no file, so they are carried
		// across.
		checksums, msgs := s.rowChecksums(ctx, game, im)
		if err := s.saveInstalledMod(ctx, &updated); err != nil {
			note(im, AdoptBackfillNote, fmt.Sprintf("%s: metadata save failed: %v", im.Name, err))
			continue
		}
		for _, msg := range append(msgs, s.recordFileChecksums(ctx, im.SourceID, im.ID, game.ID, im.ProfileName, checksums)...) {
			note(im, AdoptBackfillNote, fmt.Sprintf("%s: %s", im.Name, strings.TrimPrefix(msg, "Warning: ")))
		}

		result.Backfilled++
		note(im, AdoptBackfilled, fmt.Sprintf("✓ %s: metadata updated (author: %s)", im.Name, mod.Author))
	}

	return result, nil
}

// ApplyAdopt adopts every untracked entry in plan that has a detected mod:
// for a copy-mode game it copies the file into the cache (stamping the
// resolved file's completion marker when the plan resolved one), then saves
// the DB row as a manual-download install, upserts the profile ref, and
// syncs the merged pak. sink may be nil.
//
// A duplicate of an already-installed mod is skipped, and the skip set
// grows as the loop adopts, so two files that normalize to the same mod
// name adopt only once. A per-entry failure is counted and reported, never
// fatal.
//
// Ruling 5: the plan is refused with ErrStalePlan when the profile's
// installed-mod set has changed since it was computed.
func (s *Service) ApplyAdopt(ctx context.Context, game *domain.Game, plan *AdoptPlan, sink EventSink) (*AdoptResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &AdoptResult{}, err
	}
	defer release()
	result, err := s.applyAdopt(ctx, game, plan, sink)
	// #466 review D7: what the deploys left in place is this adopt's to
	// report.
	s.takeCaptureWarnings(game.ID, OpAdopt, AdoptSyncWarning, &result.Warnings, sink)
	return result, err
}

func (s *Service) applyAdopt(ctx context.Context, game *domain.Game, plan *AdoptPlan, sink EventSink) (*AdoptResult, error) {
	result := &AdoptResult{}
	// #462: adopting records files in the game directory as this
	// profile's deployment, and that directory holds the active profile's.
	if err := s.requireActiveProfile(ctx, game.ID, plan.Profile, VerbAdopt); err != nil {
		return result, err
	}
	if err := s.checkPlanFresh(ctx, plan.GameID, plan.Profile, plan.snapshot); err != nil {
		return result, err
	}

	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}
	step := func(r ScanResult, phase DeployPhase, msg string) {
		scope := Scope{Op: OpAdopt}
		if r.Mod != nil {
			scope.Mod = &domain.ModReference{SourceID: r.Mod.SourceID, ModID: r.Mod.ID}
			scope.ModName = r.Mod.Name
		}
		emit(StepEvent{Scope: scope, Phase: phase, Detail: msg})
	}

	linkMethod, err := s.GetEffectiveLinkMethod(ctx, game, plan.Profile)
	if err != nil {
		return result, err
	}

	// The duplicate set starts from what is installed now and grows with
	// each adoption, so a batch cannot adopt the same mod twice.
	currentMods, _ := s.GetInstalledMods(ctx, plan.GameID, plan.Profile)
	importer := s.newImporter(game)

	for _, m := range plan.Matches {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		r := m.Untracked
		if r.Mod == nil {
			continue
		}

		if dup := importer.findDuplicateMod(r.Mod.Name, currentMods); dup != nil {
			reason := fmt.Sprintf("duplicate of \"%s\"", dup.Name)
			step(r, AdoptDuplicateSkipped, fmt.Sprintf("⊘ %s: skipped (%s)", r.FileName, reason))
			result.Skipped++
			// #685: the document says which entry was skipped and why.
			result.SkippedEntries = append(result.SkippedEntries, ItemFailure{Name: r.FileName, Reason: reason})
			continue
		}

		var managedBy *string
		if m.ManagedElsewhere {
			managedBy = &plan.ManagedBy
		}
		if err := s.adoptScannedMod(ctx, game, r, plan.Profile, linkMethod, managedBy, result, step); err != nil {
			// Ruling 16 (A): adoptScannedMod's own completing profile write
			// already finished under context.WithoutCancel before returning
			// this error, so a cancellation here means the mod's DB row AND
			// profile ref are BOTH committed - it is not a per-mod failure.
			// Count it adopted and end the run fatally instead of rendering
			// it as AdoptFailed and looping past it (re-review round 2,
			// NEW-1).
			if cerr := ctx.Err(); cerr != nil {
				result.Adopted++
				return result, cerr
			}
			step(r, AdoptFailed, fmt.Sprintf("✗ %s: %v", r.FileName, err))
			result.Failed++
			failure := ItemFailure{Name: r.FileName, Reason: err.Error()}
			if r.Mod != nil {
				failure.SourceID, failure.ModID = r.Mod.SourceID, r.Mod.ID
			}
			result.Failures = append(result.Failures, failure)
			continue
		}

		step(r, AdoptAdopted, fmt.Sprintf("✓ %s", r.Mod.Name))
		result.Adopted++
		currentMods = append(currentMods, domain.InstalledMod{Mod: *r.Mod})
	}

	// A cancellation landing on the LAST match's own iteration never reaches
	// another loop-top ctx.Err() check above - without this, ApplyAdopt
	// would return (result, nil) (mirrors install.go's batch-loop post-loop
	// checks, review finding I2; re-review round 2, NEW-1).
	if err := ctx.Err(); err != nil {
		return result, err
	}

	// #476: what the adoption's merged-pak sync left for another game, and
	// any original it could not put back, are this flow's to report.
	s.takeCaptureWarnings(game.ID, OpAdopt, AdoptSyncWarning, &result.Warnings, emit)
	return result, nil
}

// adoptScannedMod registers one already-deployed mod in lmm: cache entry
// (copy mode only), DB row, profile ref, merged-pak sync - the order the
// pre-lift importExistingMod used. Only the cache write and the DB save are
// fatal to the entry; the profile upsert and the merged-pak sync are
// reported and moved past.
//
// managedBy, when not nil, adopts the mod as managed by that program
// (#684): no cache entry is written (lmm keeps no copy of files it does
// not manage), the row is marked, and the entry's path is recorded as the
// mod's set-aside file record rather than claimed in the ledger.
func (s *Service) adoptScannedMod(ctx context.Context, game *domain.Game, r ScanResult, profileName string, linkMethod domain.LinkMethod, managedBy *string, result *AdoptResult, step func(ScanResult, DeployPhase, string)) error {
	// #139: an exact-filename source match carries the file's own version -
	// adopt it before the cache write so the entry, DB row, and marker all
	// agree with what future source-side resolutions will report.
	if r.ResolvedFile != nil && r.ResolvedFile.Version != "" {
		r.Mod.Version = r.ResolvedFile.Version
	}

	// #684 re-review (4): a mod another profile of the game has handed to
	// another program is that program's here too - adopted that way, under
	// the game's label, whatever the plan asked.
	if by, ok := s.gameManagedBy(ctx, game, r); ok {
		if managedBy == nil {
			label := domain.InstalledMod{ManagedBy: by}.ManagedByLabel()
			step(r, AdoptNote, fmt.Sprintf("%s is managed by %s in another profile of this game, so it is adopted that way here too", r.FileName, label))
		}
		managedBy = &by
	}
	// For deploy_mode: copy, the mod is already in place - all that is
	// missing is a cache entry pointing at the same bytes.
	if game.DeployMode == domain.DeployCopy && managedBy == nil {
		gameCache := s.GetGameCache(game)
		entryKey := modCacheKey(game.ID, *r.Mod)
		cachePath := gameCache.ModPath(entryKey)

		// Never into a colliding key's entry (#614).
		if err := gameCache.Claim(entryKey); err != nil {
			return err
		}
		// #678: an entry already there keeps when it was first committed
		// (its stamp, or its modification time before the writes below
		// move it); a new one is committed now.
		committed, existed := cache.PreviousCommit(cachePath)
		if !existed {
			committed = time.Now()
		}
		if err := os.MkdirAll(cachePath, 0755); err != nil {
			return fmt.Errorf("creating cache: %w", err)
		}
		if err := cache.StampKey(cachePath, entryKey); err != nil {
			return err
		}
		if err := cache.MarkCommitted(cachePath, committed); err != nil {
			return err
		}

		destPath := filepath.Join(cachePath, r.FileName)
		if err := copyFileStreaming(r.FilePath, destPath); err != nil {
			return fmt.Errorf("copying to cache: %w", err)
		}

		// #139: stamp the resolved file's completion marker onto the entry
		// just written. Non-fatal - a missing marker only costs the one
		// redundant redownload marker-less adoptions always paid.
		if r.ResolvedFile != nil {
			if err := s.markImportedFileComplete(ctx, game, r.Mod, r.ResolvedFile.ID); err != nil {
				step(r, AdoptNote, fmt.Sprintf("Warning: could not mark cache entry complete: %v", err))
			}
		}
	}

	// FileIDs are recorded whenever the source file was resolved - even in
	// extract mode, where no cache entry is written: the row's file identity
	// is real either way (#139).
	fileIDs := []string{}
	if r.ResolvedFile != nil {
		fileIDs = []string{r.ResolvedFile.ID}
	}

	installedMod := &domain.InstalledMod{
		Mod:            *r.Mod,
		ProfileName:    profileName,
		UpdatePolicy:   domain.UpdateNotify,
		Enabled:        true,
		Deployed:       true,
		LinkMethod:     linkMethod,
		AdoptedInPlace: true, // #516: lmm never downloaded it; verify reads this
		FileIDs:        fileIDs,
	}
	// #687: the row is the game's, under the profile its ref is written to
	// below - never under whatever game id the plan's mod carries.
	installedMod.GameID = game.ID
	if managedBy != nil {
		// #684: the row, its state and where its files are land in one
		// transaction (Ruling 16) - a cancelled adopt never leaves a row
		// lmm would treat as its own.
		installedMod.ManagedElsewhere, installedMod.ManagedBy, installedMod.External = true, *managedBy, true
		paths, err := adoptedFilePaths(game.ModPath, r.FileName)
		if err != nil {
			return fmt.Errorf("listing its files: %w", err)
		}
		profiles, err := s.db.SaveManagedElsewhereMod(ctx, installedMod, game.ModPath, paths)
		if err != nil {
			return fmt.Errorf("saving to database: %w", err)
		}
		s.supersedePendingProfileBackfill(ctx, game.ID, profileName, r.Mod.SourceID, r.Mod.ID)
		// The state is the game's (#684 re-review): every other profile's
		// row of the mod was marked with it, and none of them stays disabled.
		for _, p := range profiles {
			if p == profileName {
				continue
			}
			if msg := s.recordProfileDisabled(ctx, game.ID, p, r.Mod.SourceID, r.Mod.ID, false); msg != "" {
				step(r, AdoptNote, "Warning: "+msg)
			}
		}
	} else if err := s.saveInstalledMod(ctx, installedMod); err != nil {
		return fmt.Errorf("saving to database: %w", err)
	}
	s.noteSourceClassification(ctx, game.ID, r.Mod) // #543
	// #514: a copy-mode adoption cached the scanned file's own bytes, so its
	// md5 is what a download of the resolved file records. Extract mode
	// writes no cache entry, so there is nothing of lmm's to fingerprint and
	// the row is left as it was (verify reports that entry missing anyway).
	if game.DeployMode == domain.DeployCopy && managedBy == nil {
		warn := func(format string, args ...any) {
			step(r, AdoptNote, "Warning: "+fmt.Sprintf(format, args...))
		}
		for _, msg := range s.recordFileChecksums(ctx, r.Mod.SourceID, r.Mod.ID, game.ID, profileName, archiveChecksums(r.FilePath, fileIDs, warn)) {
			warn("%s", msg)
		}
	}

	pm := s.NewProfileManager()
	modRef := domain.ModReference{
		SourceID: r.Mod.SourceID,
		ModID:    r.Mod.ID,
		Version:  r.Mod.Version,
		FileIDs:  fileIDs,
	}
	// Ruling 16 (A): the DB row is already saved, so the profile ref that
	// completes it is written even under a cancelled ctx; the cancellation
	// itself is then fatal rather than a Note.
	if err := completeProfileWrite(ctx, func(ctx context.Context) error {
		return pm.UpsertMod(ctx, game.ID, profileName, modRef)
	}); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		// Non-fatal (ruling 9: today this can only be a LOCKED ref, #143).
		step(r, AdoptNote, fmt.Sprintf("Warning: could not update profile: %v", err))
	}

	// #197 I3 fix: mirrors the archive import's tail - an adopted mod is a
	// mod-set change for whatever profile it's registered into.
	if syncWarnings, syncErr := s.syncMergedPak(ctx, game, profileName); syncErr != nil {
		step(r, AdoptNote, fmt.Sprintf("Warning: could not sync merged pak: %v", syncErr))
	} else {
		for _, w := range syncWarnings {
			result.Warnings = append(result.Warnings, w)
			step(r, AdoptSyncWarning, w)
		}
	}

	return nil
}

// maxAdoptedFilePaths caps how many files an adopt records for a mod
// handed to another program: they serve conflict detection and verify's
// presence check, and a folder past the cap is recorded by name.
const maxAdoptedFilePaths = 10000

// adoptedFilePaths is where a scanned mod handed to another program (#684)
// has its files under modPath: each regular file under the scanned entry
// name, sorted - what conflict detection compares with another mod's
// files - or the entry itself when it is a file, a link, or a folder past
// maxAdoptedFilePaths files. Nothing is followed out of the folder.
func adoptedFilePaths(modPath, name string) ([]domain.DeployPath, error) {
	top := filepath.Join(modPath, name)
	info, err := os.Lstat(top)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []domain.DeployPath{domain.ModPathFile(name)}, nil
	}
	var paths []domain.DeployPath
	errTooMany := errors.New("too many files")
	err = filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if len(paths) == maxAdoptedFilePaths {
			return errTooMany
		}
		rel, err := filepath.Rel(modPath, p)
		if err != nil {
			return err
		}
		paths = append(paths, domain.ModPathFile(filepath.ToSlash(rel)))
		return nil
	})
	if errors.Is(err, errTooMany) || (err == nil && len(paths) == 0) {
		return []domain.DeployPath{domain.ModPathFile(name)}, nil
	}
	if err != nil {
		return nil, err
	}
	slices.SortFunc(paths, domain.CompareDeployPaths)
	return paths, nil
}

// gameManagedBy reports the program another profile of the game has r's
// mod handed to (#684), and whether any has: the state is the game's, so
// an adopt of the mod anywhere in the game takes it on. A local entry's
// identity is new on every adopt, so its files answer too: a path a
// managed mod of the game holds is the other program's. A failed read
// reports none - the adopt goes on as asked, as install's own check does.
func (s *Service) gameManagedBy(ctx context.Context, game *domain.Game, r ScanResult) (string, bool) {
	if r.Mod == nil {
		return "", false
	}
	if row, err := s.db.ManagedElsewhereRow(ctx, r.Mod.SourceID, r.Mod.ID, game.ID); err == nil && row != nil {
		return row.ManagedBy, true
	}
	paths, err := adoptedFilePaths(game.ModPath, r.FileName)
	if err != nil {
		return "", false
	}
	for _, p := range paths {
		if row, err := s.db.ManagedElsewhereHolder(ctx, game.ID, p); err == nil && row != nil {
			return row.ManagedBy, true
		}
	}
	return "", false
}

// checkAdoptEntry refuses a name AdoptOptions.Only or ManagedElsewhere
// gives that the plan cannot adopt (#685): one the scan did not find
// (ErrUnknownAdoptEntry), or one it found already tracked
// (ErrAdoptEntryTracked, naming the mod it belongs to).
func checkAdoptEntry(scan *LocalScan, name string, managed bool) error {
	if slices.ContainsFunc(scan.Untracked, func(r ScanResult) bool { return r.FileName == name }) {
		return nil
	}
	idx := slices.IndexFunc(scan.Tracked, func(r ScanResult) bool { return r.FileName == name })
	if idx < 0 {
		return fmt.Errorf("%w: %q", ErrUnknownAdoptEntry, name)
	}
	owner := "an installed mod"
	if by := scan.Tracked[idx].TrackedBy; by != "" {
		owner = fmt.Sprintf("%q", by)
	}
	if managed {
		return fmt.Errorf("%w: %q belongs to %s; to hand an installed mod to another program, mark it managed by that program instead ('lmm mod set-managed', or the mod's menu in the web UI)", ErrAdoptEntryTracked, name, owner)
	}
	return fmt.Errorf("%w: %q belongs to %s, so there is nothing to adopt", ErrAdoptEntryTracked, name, owner)
}
