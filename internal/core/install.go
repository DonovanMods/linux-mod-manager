// Package core: this file holds the install flow - PlanInstall/ApplyInstall,
// their options/plan/result types and every private helper they own - moved
// verbatim out of flows.go by v2 Phase 2 Unit H (#288), per the phase plan's
// "flows.go shrinks every unit" constraint. The move commit changed nothing
// but the file the code lives in; the batch-install lift that follows it is
// its own commit.
package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// --- PlanInstall (Phase 5b Task 1) ---

// InstallPlan is the pure, displayable result of PlanInstall: everything the
// pre-extraction CLI's pre-install prompts (dependency tree, conflict
// warnings, "already installed" notice) need to render before a caller
// decides whether to proceed (Phase 5b Task 2 adds ApplyInstall to actually
// execute one of these). Computed with zero side effects - see
// PlanInstall's doc comment.
type InstallPlan struct {
	SourceID string `json:"source_id"`
	GameID   string `json:"game_id"`
	Profile  string `json:"profile"`

	Mod domain.Mod `json:"mod"` // the mod that would be installed, freshly fetched via GetMod

	// Files is the file(s) that WOULD be downloaded: GetModFiles' result
	// after FilterAndSortFiles (also doInstall's default filter/sort - strips
	// ARCHIVED/OLD_VERSION/DELETED unless showArchived, sorts
	// MAIN>OPTIONAL>UPDATE>MISCELLANEOUS>other), then the same non-interactive
	// default cmd/lmm/install.go's selectInstallFiles falls back to (the
	// primary file, or the sole/first file) absent --file or an interactive
	// choice - reusing selectDeployFiles rather than porting
	// selectInstallFiles verbatim, since selectInstallFiles's --file flag and
	// interactive prompt both consume a plan rather than being part of one
	// (see the task report). Always exactly one file in practice: neither
	// selectDeployFiles nor this non-interactive default ever picks more
	// than one without a stored/explicit multi-file selection.
	Files []domain.DownloadableFile `json:"files"`

	// Dependencies is target's resolved, not-yet-installed dependency chain,
	// deepest dependency first (install order) - target itself is excluded
	// (it's Mod, above). Mirrors cmd/lmm/install.go's resolveDependencies
	// exactly, including one quirk worth calling out: every dependency is
	// fetched using the TOP-LEVEL SourceID field above, not each
	// ModReference's own SourceID - a dependency listed for a different
	// source therefore always ends up in MissingDependencies unless that
	// source happens to stamp the same SourceID onto the Mod it returns (see
	// resolveInstallDependencies). Empty (with a nil error) whenever the
	// source lacks the Dependencies capability, returns
	// source.ErrNotSupported, or Mod is a local (domain.SourceLocal) mod -
	// resolveInstallDependencies degrades to "no dependencies" rather than
	// failing the plan either way, but (#52 item 10) only records a
	// DependencyWarnings entry when the failure was something OTHER than
	// source.ErrNotSupported - see DependencyWarnings.
	Dependencies []domain.Mod `json:"dependencies"`

	// MissingDependencies records dependency references resolveDependencies
	// found but couldn't resolve (source fetch failure, or a SourceID
	// mismatch - see Dependencies) - the pre-extraction CLI's showInstallPlan
	// printed these as a warning, never a failure. Not part of the task
	// brief's directional API struct; added because the brief's own framing
	// ("output contains everything the CLI's pre-install prompts... need to
	// display") requires it to reproduce that warning - see the task report.
	MissingDependencies []domain.ModReference `json:"missing_dependencies,omitempty"`
	// CycleDetected mirrors resolveDependencies' cycleDetected: a circular
	// reference was found while resolving Dependencies (install order is
	// best-effort). Same rationale as MissingDependencies.
	CycleDetected bool `json:"cycle_detected"`

	// DependencyWarnings records one entry per GetDependencies call that
	// failed with something OTHER than source.ErrNotSupported while
	// resolving Dependencies (#52 item 10) - a real fetch failure (rate
	// limit, network blip, malformed response), as opposed to "this source
	// simply doesn't have the Dependencies capability" (ErrNotSupported),
	// which stays silent exactly as before. Either way resolution degrades
	// to "no dependencies found for that mod" and the plan still succeeds -
	// this field exists purely so a caller can tell the user dependency
	// resolution didn't run cleanly, the same way MissingDependencies/
	// CycleDetected surface their own non-fatal degradations. Each entry
	// names the mod whose GetDependencies call failed (SourceID/ModID) and
	// carries the raw error text (Message) - structured data, not the
	// pre-extraction CLI's "<sourceID:modID>: <error>" joined string (v2
	// Phase 3 Task 2, #301: a caller reconstructs that exact text via
	// domain.ModKey(w.SourceID, w.ModID)+": "+w.Message - see
	// resolveInstallDependencies).
	DependencyWarnings []DependencyWarning `json:"dependency_warnings,omitempty"`

	// ReenabledDependencies names each Dependencies entry the profile
	// document marks `disabled: true` (#431) - a mod the user switched off
	// in Profile, which this install switches back ON there, because Mod
	// cannot work without it and a dependency left marked would be taken
	// straight back down by the next converge run (fix round 2, R8). The
	// user did not name it, so a frontend says so before asking to
	// proceed; InstallResult.ReenabledDependencies and a Warning say so
	// again afterwards. Identity only - the name is on the matching
	// Dependencies entry. Empty unless a dependency is marked off.
	ReenabledDependencies []domain.ModReference `json:"reenabled_dependencies,omitempty"`

	// Conflicts lists files installing Mod would overwrite from OTHER
	// installed mods, exactly as installer.GetConflicts reports them - but
	// ONLY when Mod's exact (SourceID, ID, Version) is already cached:
	// GetConflicts inspects the cache's extracted file list, and PlanInstall
	// must never download to populate it (see the function doc comment). A
	// mod that has never been downloaded before therefore always reports
	// empty Conflicts here; this mirrors the pre-extraction CLI's own
	// confirmInstallConflicts, which likewise treats ANY GetConflicts error
	// (a cache-miss included) as "no conflicts, continue" rather than an
	// install-blocking failure - see the task report.
	Conflicts []Conflict `json:"conflicts,omitempty"`

	// Replaces is the currently-installed row for (SourceID, Mod.ID,
	// Profile), if any - non-nil means installing this plan would use
	// Installer.Replace (or its reinstall-cache-transaction variants, an
	// Apply-time concern) rather than Installer.Install. Mirrors doInstall's
	// existingMod exactly: populated regardless of whether the installed
	// version matches Mod.Version, so both a same-version reinstall and a
	// version upgrade set this.
	Replaces *domain.InstalledMod `json:"replaces,omitempty"`

	// TotalDownloadBytes is the sum of Files' declared sizes, or -1 if any
	// selected file's size is unreported (Size <= 0, matching the
	// DownloadEvent convention used elsewhere in this file: only a
	// positive TotalBytes/Size is treated as "known").
	TotalDownloadBytes int64 `json:"total_download_bytes"`

	// FilePool is the candidate list Files' single default pick was chosen
	// FROM: GetModFiles' result after the same FilterAndSortFiles(showArchived)
	// filter Files applies, but WITHOUT selectDeployFiles' further narrowing
	// to one - a frontend's version/file picker (#331's "install candidate
	// pool disclosure" carry-in) groups it by each entry's own Version to
	// offer a version choice, and by file when more than one file shares a
	// version. Computed from the exact same fetch Files was picked from, so
	// there is no second network round trip and the two can never disagree
	// about what the source actually offers. Length <= 1 means there is
	// nothing to pick - Files already names the only candidate there is.
	// Empty (like every other single-mod field) on a Batch plan.
	FilePool []domain.DownloadableFile `json:"file_pool,omitempty"`

	// FileCopies is each FilePool file's copy group, by file id, named by
	// the id of the group's first file (#662, domain.GroupCopies): two main
	// files in one group are copies of one file, so only those must share
	// a version, and a picker offers a version choice only among them. Set
	// only when the pool's main files are of more than one group; absent,
	// every main file is a copy of one file. Additive.
	FileCopies map[string]string `json:"file_copies,omitempty"`

	// ShowArchived is the showArchived value PlanInstall was called with -
	// stored on the plan (Phase 5b Task 2) so ApplyInstall can resolve each
	// Dependencies entry's own downloadable files (at apply time - see
	// Dependencies' doc comment) using the identical filter the CLI showed
	// the user at plan time, without a second, possibly-inconsistent
	// parameter on InstallOptions. "The plan is the contract."
	ShowArchived bool `json:"show_archived"`

	// Two items on the #288 brief's "Files → Modify" list are deliberately
	// untouched by the batch engine below, not missed: InstallOptions'
	// ConflictsBlock (both batch paths already warn-and-continue on
	// conflicts, so a block flag would have no reader) and InstallResult
	// (Skipped/Failed/Warnings/MergedPakSyncFailed already carry everything
	// a batch install needs - see task-7-review.md Minor M1).

	// Batch, when non-nil, makes this a MULTI-MOD plan produced by
	// PlanInstallMany rather than PlanInstall, and ApplyInstall runs the
	// batch engine over these entries, in order, instead of consulting
	// Mod/Files/Dependencies at all. It is `lmm install <query>`'s
	// multi-select path (cmd/lmm's batchInstallMods before v2 Phase 2 Unit
	// H, #288): a flat list of independent mods, each installed with the
	// same skip-and-continue semantics a dependency gets, with NO
	// dependency expansion of its own. Mod/SourceID/Files/Dependencies/
	// Conflicts/Replaces/TotalDownloadBytes are all zero on such a plan -
	// there is no single "the mod" for them to describe; every per-mod fact
	// lives on the entry (see InstallPlanEntry). A nil Batch is the
	// single-mod plan every other caller builds.
	Batch []*InstallPlanEntry `json:"batch,omitempty"`

	// snapshot is the installed-mod set this plan was computed against
	// (ruling 5): ApplyInstall re-derives it under beginOp and returns
	// ErrStalePlan when it no longer matches, so a plan a frontend held
	// while something else installed, removed, or disabled a mod is
	// refused rather than applied against a world it never saw. Unexported
	// and outside the wire contract on purpose - it is a precondition, not
	// a displayable fact, and a JSON frontend re-plans rather than
	// round-tripping one.
	snapshot installedSnapshot `json:"-"`
}

// DependencyWarning is one InstallPlan.DependencyWarnings entry: a
// GetDependencies call that failed for (SourceID, ModID) with something
// other than source.ErrNotSupported, carrying the raw error text as Message
// rather than a pre-joined "<sourceID:modID>: <error>" string (v2 Phase 3
// Task 2, #301 - JSON carries data, never formatted text). See
// InstallPlan.DependencyWarnings' doc comment for how a plain-text renderer
// reconstructs the historical joined line.
type DependencyWarning struct {
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
	Message  string `json:"message"`
}

// InstallPlanEntry is one mod's worth of a PlanInstallMany plan: what the
// batch engine would do for it, decided BEFORE anything is touched. Each
// entry is planned exactly the way the pre-lift batchInstallMods planned a
// mod inline - GetModFiles, FilterAndSortFiles, then the primary file -
// with no dependency expansion and no interactive selection.
type InstallPlanEntry struct {
	// Mod is the mod to install, with its version exactly as the caller
	// supplied it (the search result's own). Deliberately NOT re-stamped
	// with Version below: install.before_each fires before file selection
	// on this path and has always seen the mod-level version, so the
	// distinction is load-bearing, not cosmetic.
	Mod *domain.Mod `json:"mod"`

	// File is the primary file this entry would download - primaryFile's
	// pick from the FilterAndSortFiles-filtered list. Exactly one file: the
	// multi-select path has never had a --file/--version pin or an
	// interactive picker to widen it. Nil when FetchError is set.
	File *domain.DownloadableFile `json:"file,omitempty"`

	// Version is the version this entry would RECORD - File's
	// domain.EffectiveInstalledVersion stamp (#94) - which is what the DB
	// row, the profile ref, the cache key, and the lock comparison below
	// all use. May differ from Mod.Version when the source stamps its
	// version on the file rather than the mod. Empty when FetchError is set.
	Version string `json:"version"`

	// Reinstall reports that (Mod.SourceID, Mod.ID) is ALREADY installed in
	// this profile, at any version: the batch path has no same-version
	// dedup, so Apply uninstalls the existing deployment and deletes its
	// cache entry before downloading, unconditionally.
	Reinstall bool `json:"reinstall"`

	// Locked, when non-nil, is the LOCKED profile ref that will make Apply
	// skip this entry (recording it in InstallResult.Skipped/Failed with
	// LockedRefRefusalError's text) rather than install it - the ref's
	// version differs from Version above, and only an explicit lock/unlock
	// may move it (#143). Apply re-derives this under its own lock rather
	// than trusting the field, so a lock taken between plan and apply is
	// still honored; the field exists so a frontend can say so up front.
	Locked *domain.ModReference `json:"locked,omitempty"`

	// Conflicts lists files this entry would overwrite from OTHER installed
	// mods, on the same best-effort terms as InstallPlan.Conflicts: only a
	// mod already in the cache can report any, since GetConflicts inspects
	// the extracted file list and a plan never downloads. Purely
	// informational here - the batch path warns and overwrites, it has
	// never blocked - and Apply recomputes it post-download (the earliest
	// point a never-cached mod's conflicts exist at all) for the warning it
	// actually emits.
	Conflicts []Conflict `json:"conflicts,omitempty"`

	// FetchError, when non-empty, is the plan-time refusal that will make
	// Apply report this entry as Failed - with its previous installation
	// still intact, since the skip happens before the uninstall step (#143
	// finding F1). Carries the fully-worded reason verbatim: "failed to get
	// mod files: <err>" for a GetModFiles failure, "no downloadable files
	// available" when the filter leaves nothing, or an ExternalModError's
	// own sentence for an item lmm already tracks from Steam (Q2, #269).
	// One entry's failure never fails the plan - the rest of the batch
	// still installs, exactly as it did mid-loop before the lift.
	FetchError string `json:"fetch_error,omitempty"`
}

// SkipDependencies drops every dependency the plan resolved, so
// ApplyInstall installs the primary mod alone - `lmm install --no-deps`,
// and the same clearing a local-source mod gets (its "dependencies" can
// only ever be unresolvable references).
//
// It lives here rather than in each frontend because it is FOUR coupled
// fields, not one: the resolved set, the unresolvable references, the
// cycle flag and the resolution warnings all describe the dependency pass,
// and a frontend that cleared three of them would leave a confirm screen
// warning about dependencies it is not going to install. The CLI and
// `lmm serve`'s "install" plan kind both call this, so the option cannot
// mean two different things in the two frontends (#326).
//
// It mutates the plan in place, before Apply: PlanInstall's doc comment
// already names this as the sanctioned way to express --no-deps ("a caller
// that wants to skip Dependencies can simply ignore or clear them before
// calling ApplyInstall").
func (p *InstallPlan) SkipDependencies() {
	p.Dependencies = nil
	p.MissingDependencies = nil
	p.CycleDetected = false
	p.DependencyWarnings = nil
	p.ReenabledDependencies = nil
}

// PlanInstall computes what installing (sourceID, modID) into profileName
// would do - the pure, read-only half of the pre-extraction CLI's doInstall
// (cmd/lmm/install.go), extracted with zero mutations so a caller can
// render it and decide whether to proceed before Phase 5b Task 2's
// ApplyInstall executes it. See
// InstallPlan's doc comment for what each field means, and the task report
// for the exact mapping back to doInstall.
//
// Deliberately NOT reproduced here (both consume a plan rather than being
// part of one, matching PlanProfileSwitch's precedent):
//   - doInstall's interactive file picking / --file flag (selectInstallFiles)
//     and its "Install N mod(s)? [Y/n]" dependency confirm prompt - Files
//     always reflects the same non-interactive default cmd/lmm's own --yes
//     flag would pick; a caller that resolves a different selection
//     overrides plan.Files before calling ApplyInstall.
//   - --no-deps: a caller that wants to skip Dependencies can simply ignore
//     or clear them before calling ApplyInstall.
//
// showArchived mirrors doInstall's --show-archived flag exactly: it is
// threaded straight into FilterAndSortFiles (same ARCHIVED/OLD_VERSION/DELETED
// filter set, same MAIN>OPTIONAL>UPDATE>MISCELLANEOUS>other sort as
// doInstall's own default), which runs
// BEFORE the "no downloadable files" check and BEFORE selectDeployFiles - so
// a mod whose files are all archived reports the CLI's exact error instead
// of a plan, and the no-IsPrimary fallback picks the CLI's post-sort file,
// not GetModFiles' raw-order first. This parameter exists so Task 2's CLI
// refit can pass installShowArchived straight through without re-porting
// filterAndSortFiles into cmd/lmm a second time - see the task report's Fix
// wave 1 for why a parameter (rather than a hardcoded false, or a separate
// options type/overload) is the shape picked here.
//
// Network reads (GetMod, GetDependencies, GetModFiles) are expected; no DB
// write, filesystem write, cache write, hook execution, or download ever
// happens here - see TestService_PlanInstall_PerformsZeroMutations.
func (s *Service) PlanInstall(ctx context.Context, game *domain.Game, profileName, sourceID, modID string, showArchived bool) (*InstallPlan, error) {
	// #462: an install writes into the game directory, which holds the active
	// profile's mods, so it acts for that profile alone.
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbInstall); err != nil {
		return nil, err
	}
	// Q2 (#269), before any source read: installing an lmm-managed copy of
	// an item Steam already loads would put the mod in the game twice. Asked
	// FIRST so the ruled wording is what the user sees - a Tier-1 workshop
	// source answers GetModFiles with ErrNotSupported, and "failed to get
	// mod files: not supported" explains nothing about what to do.
	if err := s.CheckExternalInstallExclusivity(ctx, game.ID, profileName, sourceID, modID); err != nil {
		return nil, err
	}

	mod, err := s.GetMod(ctx, sourceID, game.ID, modID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch mod: %w", err)
	}

	// #409 §3.4, as early as the metadata allows: a source that says this
	// mod needs a loader the game does not declare refuses the plan here,
	// in front of the download rather than behind it. #359's archive-shape
	// rule still fires at ingest for every source that cannot say.
	if err := s.requireSourceDeclaredLoader(ctx, sourceID, game, mod); err != nil {
		return nil, err
	}

	// Ruling 5: record the installed set this plan is being computed
	// against, so ApplyInstall can refuse it once that set has moved on.
	snapshot, err := s.currentInstalledSnapshot(ctx, game.ID, profileName)
	if err != nil {
		return nil, err
	}

	plan := &InstallPlan{
		SourceID:     sourceID,
		GameID:       game.ID,
		Profile:      profileName,
		Mod:          *mod,
		ShowArchived: showArchived,
		snapshot:     snapshot,
	}

	existing, err := s.GetInstalledMod(ctx, sourceID, modID, game.ID, profileName)
	switch {
	case err == nil:
		plan.Replaces = existing
	case errors.Is(err, domain.ErrModNotFound):
		// Not installed anywhere for this profile - Replaces stays nil,
		// matching doInstall's own errors.Is(err, domain.ErrModNotFound)
		// branch exactly.
	default:
		return nil, fmt.Errorf("checking existing installed mod: %w", err)
	}

	// NOTE: kept for doInstall fidelity (cmd/lmm/install.go:478 gates
	// dependency resolution the same way); unreachable via any registered
	// source today - domain.SourceLocal is never a source.ModSource's own
	// ID (see internal/source/registry.go), only a marker other commands
	// (list/verify/import/uninstall) stamp onto locally-imported mods, so
	// GetMod's returned mod.SourceID here can never equal it in practice.
	if mod.SourceID != domain.SourceLocal {
		// installedMods error ignored, matching doInstall/PlanProfileSwitch's
		// own "a missing/unreadable profile is simply empty" convention.
		installedMods, _ := s.GetInstalledMods(ctx, game.ID, profileName)
		installedIDs := make(map[string]bool, len(installedMods))
		for _, im := range installedMods {
			installedIDs[domain.ModKey(im.SourceID, im.ID)] = true
		}
		plan.Dependencies, plan.MissingDependencies, plan.CycleDetected, plan.DependencyWarnings = s.resolveInstallDependencies(ctx, sourceID, game.ID, mod, installedIDs)
		if len(plan.Dependencies) > 0 {
			off := s.profileDisabledKeys(ctx, game.ID, profileName)
			for _, dep := range plan.Dependencies {
				if off[domain.ModKey(dep.SourceID, dep.ID)] {
					plan.ReenabledDependencies = append(plan.ReenabledDependencies, domain.ModReference{SourceID: dep.SourceID, ModID: dep.ID})
				}
			}
		}
	}

	// #676 review: an install the user asked for picks the mod's current
	// file, so its list is the source's own, never a stored one inside the
	// change signal's lag.
	files, err := s.GetModFiles(withFreshFileLists(ctx), game, sourceID, mod)
	if err != nil {
		return nil, fmt.Errorf("failed to get mod files: %w", err)
	}
	files = FilterAndSortFiles(files, showArchived)
	// This explicit check is intentionally NOT redundant with
	// selectDeployFiles's own len==0 guard below: that guard returns
	// ErrNoDownloadableFiles ("no downloadable files"), which is NOT
	// byte-identical to doInstall's message - so it stays here to reproduce
	// doInstall's exact wording on the FILTERED list.
	if len(files) == 0 {
		return nil, fmt.Errorf("no downloadable files available for this mod")
	}
	plan.FilePool = files
	plan.FileCopies = fileCopyKeys(files)
	selected, _, err := selectDeployFiles(files, nil, false)
	if err != nil {
		return nil, fmt.Errorf("failed to select files: %w", err)
	}
	plan.Files = make([]domain.DownloadableFile, len(selected))
	var totalBytes int64
	unknownSize := false
	for i, f := range selected {
		plan.Files[i] = *f
		if f.Size <= 0 {
			unknownSize = true
			continue
		}
		totalBytes += f.Size
	}
	if unknownSize {
		plan.TotalDownloadBytes = -1
	} else {
		plan.TotalDownloadBytes = totalBytes
	}

	// Conflict detection mirrors confirmInstallConflicts exactly: ANY
	// GetConflicts error - including "mod not in cache" for a mod PlanInstall
	// has (by construction) never downloaded - degrades to "no conflicts
	// detected", never fails the plan. See Conflicts' doc comment. Extended
	// (#189) to GetInstallerForProfile's own error (e.g. an invalid
	// profile link_method): this is a read-only preview, not a deploy, so
	// the existing "never fails the plan" policy still applies - the
	// installer's resolution simply doesn't get to say whether this
	// specific plan conflicts with anything already on disk.
	//
	// #639: read from the entry the install will actually use - the
	// selected files' own (fileSetEntry), at the version they install as -
	// so a preview never shows the conflicts of another set's tree that
	// happens to sit at the same version. Not cached there, it previews
	// none, as before.
	if installer, err := s.getInstallerForProfile(ctx, game, profileName); err == nil {
		target := *mod
		target.Version = domain.EffectiveInstalledVersion(mod.Version, selected)
		ids := make([]string, len(selected))
		for i, f := range selected {
			ids[i] = f.ID
		}
		key, _ := s.fileSetEntry(ctx, s.GetGameCache(game), modCacheKey(game.ID, target), ids, false)
		target.Variant = key.Variant
		if conflicts, err := installer.GetConflicts(ctx, game, &target, profileName); err == nil {
			plan.Conflicts = conflicts
		}
	}

	return plan, nil
}

// PlanInstallMany computes what installing every mod in mods (in the given
// order) into profileName would do - the multi-mod counterpart of
// PlanInstall, and the read-only half of `lmm install <query>`'s
// multi-select path (cmd/lmm's batchInstallMods before v2 Phase 2 Unit H,
// #288). The returned plan's Batch drives ApplyInstall's batch engine; every
// other InstallPlan field except GameID/Profile/ShowArchived is left zero
// (see InstallPlan.Batch).
//
// Each entry is planned exactly the way batchInstallMods planned a mod
// inline, in the same order, with the same three deliberate omissions:
//
//   - NO dependency expansion. batchInstallMods never resolved one, and the
//     lifted path installs exactly the mods the user selected - not their
//     transitive requirements. (`lmm install --id <mod>` is the path that
//     expands dependencies; it goes through PlanInstall.)
//   - NO interactive/--file/--version selection. The primary file
//     (primaryFile over the FilterAndSortFiles-filtered list) is the whole
//     policy; there is no flag on this path that could widen or pin it.
//   - NO plan-level failure for one mod's problem. A GetModFiles failure or
//     an empty filtered list is recorded on that ENTRY (FetchError) and the
//     rest of the batch still plans - mirroring the pre-lift loop, where
//     one mod's fetch failure printed an Error line and continued.
//
// mod.SourceID (not a single plan-level source) is used for every source
// call, matching batchInstallMods' own `sourceID := mod.SourceID`: the
// selection this plans came from a search whose results each carry their
// own source.
//
// Network reads (GetModFiles) and read-only cache/DB/profile reads are
// expected; no DB write, filesystem write, cache write, hook execution, or
// download ever happens here.
func (s *Service) PlanInstallMany(ctx context.Context, game *domain.Game, profileName string, mods []*domain.Mod, showArchived bool) (*InstallPlan, error) {
	// #462: an install writes into the game directory, which holds the active
	// profile's mods, so it acts for that profile alone.
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbInstall); err != nil {
		return nil, err
	}
	// Ruling 5: the installed set this plan is computed against, re-derived
	// (and compared) by ApplyInstall. Doubles as the Reinstall oracle below
	// - it is exactly GetInstalledMods' keys for this game/profile, which is
	// what the pre-lift loop's per-mod GetInstalledMod call asked - so the
	// batch costs one query instead of one per mod.
	snapshot, err := s.currentInstalledSnapshot(ctx, game.ID, profileName)
	if err != nil {
		return nil, err
	}

	plan := &InstallPlan{
		GameID:       game.ID,
		Profile:      profileName,
		ShowArchived: showArchived,
		Batch:        make([]*InstallPlanEntry, 0, len(mods)),
		snapshot:     snapshot,
	}

	// A missing/unreadable profile simply holds no locks - PlanInstall's and
	// lockedInstallRefusal's own tolerant convention.
	var profile *domain.Profile
	if p, err := s.NewProfileManager().Get(ctx, game.ID, profileName); err == nil {
		profile = p
	} else if cerr := ctx.Err(); cerr != nil {
		// Ruling 16 (C): "unreadable profile means no locks" is right for a
		// missing or corrupt file and wrong for a cancellation, which would
		// otherwise plan every locked mod as installable.
		return nil, cerr
	}
	// Conflict detection is best-effort on exactly PlanInstall.Conflicts'
	// terms (see InstallPlanEntry.Conflicts): a resolution failure here just
	// means no entry reports conflicts, never a failed plan.
	installer, installerErr := s.getInstallerForProfile(ctx, game, profileName)

	for _, mod := range mods {
		entry := &InstallPlanEntry{Mod: mod}
		plan.Batch = append(plan.Batch, entry)

		// Q2 (#269), the batch path's own copy of PlanInstall's gate. One
		// entry's refusal never fails the plan, so it is recorded the way
		// every other plan-time refusal for this batch is.
		if err := s.CheckExternalInstallExclusivity(ctx, game.ID, profileName, mod.SourceID, mod.ID); err != nil {
			entry.FetchError = err.Error()
			continue
		}

		// #409 §3.4, the batch path's own copy of PlanInstall's gate. Like
		// every other refusal here it is recorded against the ENTRY rather
		// than failing the batch: one package needing a loader must not
		// stop the other nine being planned. The typed error's setup steps
		// still reach the user, from the single-mod path or from the
		// archive-shape refusal at ingest.
		if err := s.requireSourceDeclaredLoader(ctx, mod.SourceID, game, mod); err != nil {
			entry.FetchError = err.Error()
			continue
		}

		files, err := s.GetModFiles(withFreshFileLists(ctx), game, mod.SourceID, mod) // #676 review: as PlanInstall
		if err != nil {
			entry.FetchError = fmt.Sprintf("failed to get mod files: %v", err)
			continue
		}
		files = FilterAndSortFiles(files, showArchived)
		if len(files) == 0 {
			entry.FetchError = "no downloadable files available"
			continue
		}
		entry.File = primaryFile(files)
		entry.Version = domain.EffectiveInstalledVersion(mod.Version, []*domain.DownloadableFile{entry.File}) // #94

		if _, installed := snapshot[domain.ModKey(mod.SourceID, mod.ID)]; installed {
			entry.Reinstall = true
		}
		if profile != nil {
			if ref := profile.FindRef(mod.SourceID, mod.ID); ref != nil && ref.Locked && ref.Version != entry.Version {
				entry.Locked = ref
			}
		}
		if installerErr == nil {
			if conflicts, err := installer.GetConflicts(ctx, game, mod, profileName); err == nil {
				entry.Conflicts = conflicts
			}
		}
	}

	return plan, nil
}

// resolveInstallDependencies is PlanInstall's copy of cmd/lmm/install.go's
// resolveDependencies (duplicated rather than shared: internal/core cannot
// import cmd/lmm, and hoisting the CLI helper out is outside this task's
// scope - see the task report): a depth-first,
// cycle-detecting traversal of target's dependency graph that returns
// resolved dependencies in install order (deepest first). Every fetch uses
// sourceID - NOT each domain.ModReference's own SourceID - matching
// serviceDepFetcher's own fixed-source behavior exactly (see Dependencies'
// doc comment). Already-installed dependencies (per installedIDs) are
// skipped; a dependency this can't resolve (source fetch failure, or a
// SourceID mismatch) is recorded in missing rather than failing the whole
// resolution; a circular reference sets cycleDetected and is otherwise
// skipped.
//
// GetDependencies failures (#52 item 10) split in two: source.ErrNotSupported
// - "this source doesn't have the Dependencies capability at all" - degrades
// to "no dependencies for this mod" SILENTLY, unchanged from before. Any
// OTHER error degrades the same way (the plan still succeeds) but is also
// appended to warnings, since it represents an actual failure the caller
// couldn't otherwise tell apart from "this mod genuinely has none".
//
// gameID is the LMM game id (game.ID), NOT a mod's stamped GameID: sources
// stamp their own SOURCE-DOMAIN id onto the mods they return (e.g. NexusMods
// echoes "skyrimspecialedition"), and Service.GetMod translates an LMM id
// into that domain id via game.SourceIDs. Feeding a stamped id back into
// GetMod (#230) only worked while s.games[<source-domain-id>] happened to
// miss - LMM ids are user-chosen in games.yaml, so a collision with another
// game's LMM id would translate the already-translated id and silently fetch
// dependencies from the wrong game.
func (s *Service) resolveInstallDependencies(ctx context.Context, sourceID, gameID string, target *domain.Mod, installedIDs map[string]bool) (deps []domain.Mod, missing []domain.ModReference, cycleDetected bool, warnings []DependencyWarning) {
	visited := make(map[string]bool)
	stack := make(map[string]bool) // keys currently being visited (cycle detection)

	var collect func(mod *domain.Mod)
	collect = func(mod *domain.Mod) {
		key := domain.ModKey(mod.SourceID, mod.ID)
		if visited[key] {
			return
		}
		visited[key] = true
		stack[key] = true
		defer delete(stack, key)

		if sourceID == domain.SourceCollection {
			return // #623: a collection's bundled item has no dependencies
		}
		modDeps, err := s.GetDependencies(source.WithGame(ctx, s.gameOrNil(gameID)), sourceID, mod)
		if err != nil {
			// Degrade to "no dependencies for this mod" either way - but
			// only a REAL failure (not a plain capability gap) is worth
			// telling the caller about.
			if !errors.Is(err, source.ErrNotSupported) {
				warnings = append(warnings, DependencyWarning{SourceID: mod.SourceID, ModID: mod.ID, Message: err.Error()})
			}
			return
		}

		for _, ref := range modDeps {
			depKey := domain.ModKey(ref.SourceID, ref.ModID)

			switch {
			case installedIDs[depKey]:
				continue
			case stack[depKey]:
				cycleDetected = true
				continue
			case visited[depKey]:
				continue
			}

			depMod, err := s.GetMod(ctx, sourceID, gameID, ref.ModID)
			if err != nil {
				// Dependency not available on this source (e.g. an external
				// requirement like SKSE).
				missing = append(missing, ref)
				continue
			}
			if depMod.SourceID != "" && depMod.SourceID != ref.SourceID {
				// Listed for a different source than the one that actually
				// served it.
				missing = append(missing, ref)
				continue
			}
			if depMod.SourceID == "" {
				depMod.SourceID = ref.SourceID
			}

			// Recurse into transitive dependencies before recording this
			// one, so Dependencies ends up deepest-first (install order).
			collect(depMod)
			deps = append(deps, *depMod)
		}
	}

	collect(target)
	return deps, missing, cycleDetected, warnings
}

// --- ApplyInstall (Phase 5b Task 2) ---

// InstallOptions configures ApplyInstall.
type InstallOptions struct {
	// TargetVersion, when non-empty, pins the exact version to install for
	// plan.Mod ONLY (#96 decision 6: batch dependencies always install at
	// latest, untouched by this field). Honored on BOTH paths (#140 item 2
	// closed the STRICT gap - previously it was documented-inert there and
	// the CLI compensated by overriding plan.Files, a "flag lies" trap for
	// any other core caller):
	//
	//   - STRICT (no-deps): resolved by resolveStrictInstallFiles at the
	//     very top of ApplyInstall - before the #143 lock gate, any hook,
	//     or any side effect - overwriting plan.Files with the version's
	//     matches (TargetFileIDs' picks within them, else the primary-or-
	//     first heuristic). A plan.Files selection that already sits
	//     entirely inside TargetVersion is kept VERBATIM (no refetch): that
	//     is how the CLI's interactive/--file sub-selection, applied to
	//     plan.Files before this is called, survives unclobbered.
	//   - BATCH (Dependencies-present): the per-mod selection
	//     (applyInstallBatchMod) never consults plan.Files, so the
	//     primary's selection is resolved from this field up front - see
	//     below (#93's silent---version class, found again in #96 review).
	//
	// Resolved ONCE, up front, before any mod (dependency or primary) is
	// touched - not lazily when the loop reaches the primary's turn. A
	// version that doesn't resolve is fatal to the WHOLE install and
	// returned immediately, with zero dependencies installed: the user
	// explicitly asked for this version, so a quiet per-mod "Failed: 1 (X)"
	// summary line is not loud enough, and installing dependencies for a
	// primary that is about to fail to install at all would leave a
	// confusing half-applied state.
	TargetVersion string

	// TargetFileIDs, when non-empty, pins the exact file selection for
	// plan.Mod ONLY - the core-side counterpart of the CLI's --file flag
	// (#140, same silent-flag family as #93/#96: previously --file was
	// silently ignored whenever the named mod had resolvable dependencies).
	// Each ID must resolve within the primary's candidate pool - the
	// TargetVersion matches when TargetVersion is also set, else the
	// plan.ShowArchived-filtered list - and ANY miss is fatal to the WHOLE
	// install, up front (BATCH path: zero dependencies installed, the #96
	// TargetVersion loudness precedent). Dependencies are never affected:
	// they always auto-select their own primary file at latest. Empty means
	// no pin - the BATCH path auto-selects from the pool, the STRICT path
	// installs plan.Files.
	TargetFileIDs []string

	// Fomod answers FOMOD installer questions (#614): the choices for a
	// mod, keyed by domain.ModKey(sourceID, modID), in the profile's
	// `fomod:` shape (ConfigSHA256 may be left empty). An install whose
	// installer needs answers refuses with *FomodChoicesRequiredError, with
	// nothing written and the download kept; the frontend asks, then
	// re-runs Apply with the answers here. A mod with no entry installs with
	// the choices its profile reference records, if any. Answers that leave
	// a later step unanswered are asked about again.
	Fomod map[string]domain.FomodChoices

	// SkipVerify mirrors doInstall's --skip-verify: when true, a downloaded
	// file's checksum is neither saved (SaveFileChecksum) nor reported via
	// an InstallChecksumComputed event, matching downloadSelectedFiles' "if
	// !skipVerify && checksum != ..." gate exactly for every mod (primary
	// and dependencies alike - batchInstallMods honors the same flag).
	SkipVerify bool

	// Hook plumbing, mirroring UninstallOptions/DeployOptions: ApplyInstall
	// resolves the game/profile hooks and a HookRunner itself.
	//
	// Force gates install.before_all (once, always) and, in the STRICT
	// (no-deps) path ONLY, the primary's own install.before_each - matching
	// doInstall's own single-mod code exactly (a failure aborts with an
	// error unless Force is set, in which case it is recorded as a Warning
	// and the install proceeds). In the BATCH (Dependencies-present) path,
	// NO mod's before_each - dependency or primary alike - is EVER
	// Force-gated: it unconditionally skips that one mod and continues,
	// matching batchInstallMods exactly (Fix wave 1 - see
	// task-2-report.md's "Fix wave 1" entry - restored this for the primary
	// too; pre-extraction doInstall delegated the WHOLE list, target
	// included, to batchInstallMods whenever Dependencies was non-empty).
	Force     bool
	SkipHooks bool // run no hooks even when hooks are configured (the CLI's --no-hooks)

	// AcceptConflicts answers the STRICT (no-deps) path's conflict gate in
	// fillPrimaryCache up front: the caller has already decided that
	// overwriting another mod's deployed files is fine, so ApplyInstall
	// neither computes nor refuses on conflicts. Force implies it.
	//
	// The gate sits immediately AFTER the primary is downloaded and
	// extracted to cache - installer.GetConflicts can only inspect a mod's
	// cache once something has actually been downloaded into it (see
	// InstallPlan.Conflicts' doc comment for why a pre-download PlanInstall
	// call can't do this for a mod that has never been cached before) - and
	// BEFORE install.before_all/before_each and the deploy (the 2026-08-29
	// Apply-order ruling; the pre-extraction CLI's confirmInstallConflicts
	// prompt sat after the hooks, which made a refusal cost a hook run).
	//
	// Left false (the default), a non-empty conflict list makes ApplyInstall
	// return *ConflictError carrying it - no callback into the frontend
	// (v2 Phase 3 Ruling 1). The refusal state is a warm cache and nothing
	// else: NO hook has run, nothing is deployed, and nothing is saved to
	// the DB or the profile (a fresh/upgrade install's cache entry is left
	// in place; a same-version reinstall's staged reinstall-cache
	// transaction is rolled back via the caller's deferred
	// primaryStage.rollback, restoring the live cache/deployed files exactly
	// as they were). A frontend that prompts re-runs ApplyInstall with this
	// set, and that re-run finds the cache warm: it downloads nothing and
	// runs each hook exactly once for the one user-level install.
	//
	// The BATCH path (applyInstallBatchMod) never consults it: it has its
	// own separate, always-non-blocking inline conflict warning - and it
	// already computed its conflicts after its own download.
	AcceptConflicts bool

	// fomodReconfigure, set only by ApplyFomodReconfigure (#615), names the
	// mod (domain.ModKey) whose FOMOD installer asks even when its recorded
	// choices fit, unless Fomod answers it.
	fomodReconfigure string
	// fomodReconfigureFile narrows it to one file's installer of a mod
	// whose files each carry one (#634); "" asks every installer.
	fomodReconfigureFile string
	// reset, set only by ApplyReinstall (#689), makes the install reset
	// the installation: the installer answered as on a first install, and the mod's
	// leftovers set aside right before its old files are replaced.
	reset *resetInstall
	// reinstall, set only by ApplyReinstall (#689): the version installed
	// again keeps the replaced row's rollback target (Previous*), as a
	// reconfigure does.
	reinstall bool
}

// InstalledRef identifies one mod on an InstallResult.Installed/Skipped/
// Failed entry (v2 Phase 3 Task 2, #301: replaces the pre-extraction CLI's
// "<name>: <reason>" joined strings with structured data - JSON carries
// data, never formatted text). Version is the version that was (or would
// have been) installed; Reason is set only on a Skipped/Failed entry.
type InstalledRef struct {
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
	Name     string `json:"name"`
	Version  string `json:"version,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Refusal is ItemFailure.Refusal's code, for a Failed entry of an
	// install that refused before writing anything (#602).
	Refusal string `json:"refusal,omitempty"`
}

// skippedRef builds the InstalledRef a flow records when a mod is not
// processed: the mod's identity plus the reason, as data. Shared by
// DeployResult.Skipped and PurgeResult.Skipped so the two can never drift
// in which identity fields they populate.
func skippedRef(mod *domain.InstalledMod, reason string) InstalledRef {
	return InstalledRef{SourceID: mod.SourceID, ModID: mod.ID, Name: mod.Name, Version: mod.Version, Reason: reason}
}

// InstallResult reports the outcome of ApplyInstall. As with DeployResult/
// UninstallResult/SwitchResult, every entry below is always recorded - there
// is no verbosity concept in core.
//
//   - Warnings holds diagnostics doInstall/batchInstallMods printed
//     unconditionally: install.before_all/before_each (STRICT-path primary
//     only, when forced), a failed SaveFileChecksum (note: unconditional,
//     NOT --verbose-gated - doInstall/batchInstallMods print this one to
//     stderr regardless), and install.after_each/after_all hook failures.
//     Callers should print each entry to stderr, unconditionally, e.g.
//     `fmt.Fprintf(os.Stderr, "Warning: %v\n", w)`.
//   - Notes holds diagnostics doInstall/batchInstallMods only printed under
//     --verbose: a failed profile-create, a failed UpsertMod, a failed
//     reinstall-cache-transaction commit, a failed old-cache cleanup after
//     a version upgrade (all STRICT-path), or - BATCH path only - a failed
//     Uninstall/cache-Delete while removing a mod's previous installation
//   - each already carrying its historical "Warning: " prefix baked into
//     the text, matching the pre-extraction CLI's exact wording; a caller
//     wanting byte-identical output should print each entry to stdout ONLY
//     under --verbose, e.g. `fmt.Printf("  %s\n", n)`.
//
// Every entry in both slices is ALSO reported via the event stream at
// the exact point it is appended (InstallBeforeAllForced/
// InstallBeforeEachForced/InstallWarning/InstallNote - see each DeployPhase
// constant's doc comment), with Detail equal to the slice entry verbatim.
//
// On error, the returned result carries any diagnostics/counts accumulated
// before the failure; callers should surface them alongside the error.
type InstallResult struct {
	// Installed holds one entry per mod in install order: dependencies
	// first, then the primary. In the STRICT (no-deps) path, a primary
	// failure is FATAL - it returns an error instead of appending here. In
	// the BATCH (Dependencies-present) path, the primary follows the exact
	// same skip-and-continue semantics as every dependency (Fix wave 1 -
	// see task-2-report.md's "Fix wave 1" entry) - a primary failure there
	// populates Failed/Skipped below instead of returning an error. Reason
	// is always empty here (see DependencyWarnings' Skipped/Failed
	// counterpart for that).
	Installed []InstalledRef `json:"installed"`
	// Skipped holds one entry (Reason populated) per mod that failed in the
	// BATCH (Dependencies-present) path - dependency OR primary alike
	// (Fix wave 1 restored the primary's participation; see InstallOptions'
	// Force doc comment). Always empty in the STRICT (no-deps) path, since
	// a primary failure there returns an error instead. A plain-text
	// renderer wanting the pre-extraction CLI's "<name>: <reason>" line
	// reconstructs it via fmt.Sprintf("%s: %s", r.Name, r.Reason).
	Skipped []InstalledRef `json:"skipped,omitempty"`
	// Failed holds the SAME entries as Skipped, in the same order - mirrors
	// batchInstallMods' own parallel `failed []string` accumulator, which
	// the pre-extraction CLI's restored terminal "--- Summary ---\n
	// Installed: %d\nFailed: %d (%s)\n" block joined by name alone
	// (task-2-report.md's Fix wave 1) - a renderer wanting that exact line
	// reads each entry's Name and ignores Reason. Always empty in the
	// STRICT (no-deps) path.
	Failed []InstalledRef `json:"failed,omitempty"`

	// FilesDeployed is the number of files the STRICT path's PRIMARY mod
	// has for the game: its cache entry's, without the ones the game's
	// adapter keeps in the cache (#697) - the CLI's final
	// "Files deployed: %d" line. Always 0 in the BATCH path
	// (batchInstallMods' terminal summary
	// never printed a file count, only Installed/Failed - see Failed).
	FilesDeployed int `json:"files_deployed"`

	// MergedPakSyncFailed is true when this call's own end-of-install
	// syncMergedPak attempt returned a hard error (#197 postsmoke review
	// fix - Copilot flagged that a DeployCompile zero-file mod's success
	// line unconditionally claimed "merged pak updated" even when the
	// non-fatal sync failed, contradicting the loud Warning already on
	// stderr). False when the sync succeeded, including when it returned
	// its own non-fatal merge warnings - those still leave the pak
	// deployed. Always false for a non-DeployCompile game.
	MergedPakSyncFailed bool `json:"merged_pak_sync_failed"`

	// ProfileWriteFailed is true when this install could not record its
	// profile ref - the profile could not be created, or the UpsertMod that
	// writes the ref failed. The mod IS installed (cached, deployed and in
	// the database) either way; only the profile entry is missing, so a
	// renderer must not claim it was added to the profile (#312). It is a
	// FLAG rather than something a frontend recovers by reading the
	// matching Notes entry: the note is an English sentence, this is the
	// datum. True in the BATCH path when ANY mod's profile write failed.
	// omitzero, so an ordinary install's document is unchanged (#312).
	ProfileWriteFailed bool `json:"profile_write_failed,omitzero"`

	// ReenabledDependencies holds one entry per dependency this install
	// switched back ON in the profile - its `disabled: true` marker cleared
	// (#431, fix round 2 R8) - in install order: InstallPlan.
	// ReenabledDependencies, as it actually happened. Each also has a
	// Warnings entry saying so, emitted as an InstallWarning event where it
	// happens. Empty unless one did.
	ReenabledDependencies []InstalledRef `json:"reenabled_dependencies,omitempty"`

	// Refused is true when the Apply refused before writing anything
	// (#602): an item needed an answer - today, a mod loader the game does
	// not declare - discovered only after its download, so no item was
	// written. Every item is then in the failure list, each with its
	// Refusal code. omitzero, so an ordinary document is unchanged.
	Refused bool `json:"refused,omitzero"`
	// LoaderRequired is the loader refusal behind Refused, when that is
	// what it was: the same document `lmm install --json` carries in its
	// error envelope for a single mod, naming every mod that needs the
	// loader, with the setup steps both frontends render.
	LoaderRequired *LoaderRequiredError `json:"loader_required,omitempty"`
	// FomodChoicesRequired is the FOMOD question behind Refused, when the
	// refusal includes one (#614): the question document for every mod
	// whose installer needs answers, which the frontend answers and sends
	// back in the Apply's Options.Fomod.
	FomodChoicesRequired *FomodChoicesRequiredError `json:"fomod_choices_required,omitempty"`

	Warnings []string `json:"warnings,omitempty"`
	Notes    []string `json:"notes,omitempty"`
}

// ensureProfileExists creates profileName if it doesn't exist yet, matching
// doInstall/batchInstallMods' lazy profile-creation convention ("Ensure
// profile exists, create if needed") - failures are non-fatal (mirroring
// doInstall's own "Log but don't fail - mod is installed" comment) and
// reported by the caller via the returned error. It returns nil only when
// the profile is known to exist, either because it already did or because
// this call created it (v2 Phase 3 Ruling 16 (B)): a read that could not
// answer the question - a cancelled ctx, a YAML parse error, an EACCES -
// is returned rather than mapped onto "the profile is fine", which is what
// let a cancellation reach the caller's profile write as an ordinary note.
func ensureProfileExists(ctx context.Context, pm *ProfileManager, gameID, profileName string) error {
	if _, err := pm.Get(ctx, gameID, profileName); err != nil {
		if !errors.Is(err, domain.ErrProfileNotFound) {
			return err
		}
		if _, err := pm.Create(ctx, gameID, profileName); err != nil {
			return err
		}
	}
	return nil
}

// downloadFailedError is an install's download that the source refused or
// that failed (#689 ruling): a reset installation that downloads only to prove
// its files pristine goes on from the cache instead. Its text is err's.
type downloadFailedError struct {
	err   error
	cause error
}

func (e *downloadFailedError) Error() string { return e.err.Error() }
func (e *downloadFailedError) Unwrap() error { return e.err }

// reinstallsSameFiles reports whether a same-version reinstall of row
// installs the very files its entry holds (#639), so the transaction may
// replace that entry in place: the row records exactly ids, or - a row
// from before lmm recorded its files - the entry's markers name exactly
// ids, or it is gone (the wiped-entry recovery the transaction exists
// for). Any other set is another tree, which must never overwrite the live
// one (another row may deploy it).
func (s *Service) reinstallsSameFiles(game *domain.Game, row *domain.InstalledMod, ids []string) bool {
	if len(row.FileIDs) > 0 {
		return sameFileIDs(row.FileIDs, ids)
	}
	c, k := s.GetGameCache(game), modCacheKey(game.ID, row.Mod)
	if !c.Exists(k) {
		return true
	}
	manifests, err := c.FileManifests(k)
	if err != nil || len(manifests) == 0 {
		return false
	}
	marked := make([]string, 0, len(manifests))
	for id := range manifests {
		marked = append(marked, id)
	}
	return sameFileIDs(marked, ids)
}

// reinstallCacheTransaction stages a same-version reinstall's freshly
// downloaded files in a temporary cache, separate from the live game cache,
// so a failure partway through (download, deploy, or DB save) can restore
// the ORIGINAL cached files exactly as they were - ported verbatim from
// cmd/lmm/install.go's identically-named type (Phase 5b Task 2 moves this
// into core since ApplyInstall, not the CLI, now owns the whole
// download-then-deploy-then-save sequence it coordinates; see the task
// report). Only ever used for the PRIMARY mod, and only when plan.Replaces
// is set AND its Version matches the mod being installed (a same-version
// reinstall) - a version upgrade downloads into a distinct cache path
// already (version is part of the cache key) and needs no staging.
type reinstallCacheTransaction struct {
	live     *cache.Cache
	snapshot *cache.Cache
	staged   *cache.Cache
	tempDir  string
	// key is the live entry the reinstall replaces, variant included (#614).
	key cache.Key
	// hasOriginal distinguishes a genuinely absent cache entry from an empty
	// one. The latter still has a directory CloneMod can restore; the former
	// must be removed again on rollback rather than materialized as empty.
	hasOriginal bool
	activated   bool
	// published is set only after the staged entry has been fully copied to
	// live. With no original entry, a failed activation must discard a partial
	// copy, but a later deploy/save failure must keep the repaired cache so
	// compensation can deploy from it and existing symlinks remain valid.
	published bool
}

func prepareReinstallCacheTransaction(ctx context.Context, live *cache.Cache, key cache.Key, logger *slog.Logger) (*reinstallCacheTransaction, error) {
	// A directory that is another key's entry (#614) is not this mod's to
	// snapshot, replace or restore.
	if err := live.Claim(key); err != nil {
		return nil, err
	}
	tempDir, err := os.MkdirTemp("", "lmm-reinstall-cache-*")
	if err != nil {
		return nil, fmt.Errorf("creating cache snapshot: %w", err)
	}
	snapshot := cache.New(filepath.Join(tempDir, "snapshot"))
	snapshot.SetLogger(logger)
	staged := cache.New(filepath.Join(tempDir, "staged"))
	staged.SetLogger(logger)
	txn := &reinstallCacheTransaction{
		live:     live,
		snapshot: snapshot,
		staged:   staged,
		tempDir:  tempDir,
		key:      key,
	}

	// A wiped cache entry is the precise recovery case this transaction must
	// allow: the reinstall will download a replacement. Check the entry itself
	// before cloning, rather than treating any ENOENT from CloneMod as absent;
	// a missing member underneath an existing entry is still an I/O failure.
	if _, err := os.Lstat(live.ModPath(key)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// ReplaceWithOldCache needs an old-side cache directory even when
			// there are no old files to remove. This empty snapshot represents
			// the missing entry only for the forward replace; hasOriginal keeps
			// recovery from restoring it as a new empty live entry.
			if err := os.MkdirAll(snapshot.ModPath(key), 0755); err != nil {
				_ = os.RemoveAll(tempDir)
				return nil, fmt.Errorf("preparing empty cache snapshot: %w", err)
			}
			return txn, nil
		}
		_ = os.RemoveAll(tempDir)
		return nil, fmt.Errorf("checking existing cache: %w", err)
	}
	if err := live.CloneMod(ctx, snapshot, key); err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, fmt.Errorf("snapshotting existing cache: %w", err)
	}
	txn.hasOriginal = true
	return txn, nil
}

// Activate publishes the staged download over the live cache entry. It is
// the FORWARD path, so it takes the caller's own ctx and a cancellation
// legitimately aborts the install - but the Delete below has already
// destroyed the live entry by the time the clone can fail, so activated is
// set the moment the delete succeeds: it is what tells RestoreLive there is
// something to put back. (Before that, a cancelled clone left the entry
// deleted with the recovery path early-returning nil - review finding C1.)
func (s *reinstallCacheTransaction) Activate(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if s.activated {
		return nil
	}
	if err := s.live.Delete(s.key); err != nil {
		return err
	}
	s.activated = true
	if err := s.staged.CloneMod(ctx, s.live, s.key); err != nil {
		return err
	}
	s.published = true
	return nil
}

// RestoreLive puts an original cache entry back when one existed. With no
// original, it removes an incomplete activation but keeps a fully published
// repair: the replacement recovery still needs that live entry, and the
// preexisting installed row may have game links pointing into it. Its
// Delete-then-CloneMod sequence for an original entry destroys the live
// entry before it can rewrite it, so every call site passes
// context.WithoutCancel(ctx) - a cancelled clone here would leave the mod's
// cache entry gone for good (review finding C1). ctx is still threaded rather
// than dropped so the copy stays interruptible by a future non-cancellation
// signal.
func (s *reinstallCacheTransaction) RestoreLive(ctx context.Context) error {
	if s == nil || !s.activated {
		return nil
	}
	if !s.hasOriginal && s.published {
		s.activated = false
		return nil
	}
	if err := s.live.Delete(s.key); err != nil {
		return err
	}
	if !s.hasOriginal {
		s.activated = false
		return nil
	}
	if err := s.snapshot.CloneMod(ctx, s.live, s.key); err != nil {
		return err
	}
	s.activated = false
	return nil
}

// Rollback restores the live entry and ALWAYS removes the temp dir, even
// when the restore failed: the old early return leaked the snapshot into
// $TMPDIR on exactly the paths that most need cleaning up (review finding
// C1). Both errors are reported together.
func (s *reinstallCacheTransaction) Rollback(ctx context.Context) error {
	if s == nil {
		return nil
	}
	restoreErr := s.RestoreLive(ctx)
	rmErr := os.RemoveAll(s.tempDir)
	*s = reinstallCacheTransaction{}
	return errors.Join(restoreErr, rmErr)
}

// Commit discards the temp-dir snapshot RestoreLive would otherwise restore
// from - called once the reinstall has fully succeeded and the snapshot is
// no longer needed.
func (s *reinstallCacheTransaction) Commit() error {
	if s == nil {
		return nil
	}
	err := os.RemoveAll(s.tempDir)
	*s = reinstallCacheTransaction{}
	return err
}

// lockedInstallRefusal implements ApplyInstall's #143 up-front gate: it
// returns LockedRefRefusalError when plan.Profile holds a LOCKED ref for
// plan.Mod AND the version this install would record differs from the
// locked version, and nil otherwise (no profile, no ref, no lock, same
// version, or a would-be version that cannot be determined here - the flow
// itself then produces its own authoritative error/skip, with UpsertMod's
// ErrModLocked guard as the final backstop). A missing/unreadable profile
// cannot hold a lock - ApplyUpdate's tolerant precedent.
func (s *Service) lockedInstallRefusal(ctx context.Context, plan *InstallPlan, opts InstallOptions) error {
	prof, err := s.NewProfileManager().Get(ctx, plan.GameID, plan.Profile)
	if err != nil {
		// Ruling 16 (C): a cancelled read tells us nothing about the lock,
		// so it must not read as "not locked" - and it is not the profile
		// fault the log lines below describe.
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if errors.Is(err, domain.ErrProfileNotFound) {
			// A profile that hasn't been materialized as a YAML file yet is
			// the everyday case on a first-ever install, not a fault -
			// Warn here would fire on essentially every fresh install.
			s.logger().Debug("profile not found while checking lock", "game_id", plan.GameID, "profile", plan.Profile, "err", err)
		} else {
			s.logger().Warn("profile load failed while checking lock", "game_id", plan.GameID, "profile", plan.Profile, "err", err)
		}
		return nil
	}
	ref := prof.FindRef(plan.Mod.SourceID, plan.Mod.ID)
	if ref == nil || !ref.Locked {
		return nil
	}
	target, ok := s.resolveInstallTargetVersion(ctx, plan, opts)
	if !ok || target == ref.Version {
		return nil
	}
	return LockedRefRefusalError(plan.Mod, plan.Profile, ref)
}

// resolveInstallTargetVersion computes the version ApplyInstall would record
// for plan.Mod - mirroring each path's own later derivation exactly, without
// side effects - solely so lockedInstallRefusal can compare it against a
// locked ref. ok is false when the derivation fails (no files, unresolvable
// TargetVersion/TargetFileIDs, source error); the caller must then let the
// flow proceed to its own authoritative handling of that failure rather than
// refusing on a version this couldn't determine.
//
//   - STRICT (no dependencies): the primary path installs exactly
//     plan.Files - by the time lockedInstallRefusal runs, ApplyInstall's own
//     resolveStrictInstallFiles call has already folded opts.TargetVersion/
//     TargetFileIDs into plan.Files (#140; the CLI's interactive/--file
//     sub-selection was applied to the plan even earlier) - so the would-be
//     version is plan.Files' effective version, the same
//     domain.EffectiveInstalledVersion stamp (#94) fillPrimaryCache
//     itself performs.
//   - BATCH: applyInstallBatchMod never consults plan.Files - the primary's
//     selection is re-derived here exactly as ApplyInstall's own #96/#140
//     pre-resolution derives it (resolveInstallCandidatePool +
//     selectInstallTargetFiles). The GetModFiles network read here happens
//     ONLY when the ref is locked (lockedInstallRefusal checks the lock
//     first).
func (s *Service) resolveInstallTargetVersion(ctx context.Context, plan *InstallPlan, opts InstallOptions) (version string, ok bool) {
	if len(plan.Dependencies) == 0 {
		if len(plan.Files) == 0 {
			return "", false
		}
		selected := make([]*domain.DownloadableFile, len(plan.Files))
		for i := range plan.Files {
			selected[i] = &plan.Files[i]
		}
		return domain.EffectiveInstalledVersion(plan.Mod.Version, selected), true
	}

	primary := plan.Mod // local, addressable copy - distinct from plan.Mod
	pool, err := s.resolveInstallCandidatePool(ctx, s.gameOrNil(plan.GameID), primary.SourceID, &primary, plan.ShowArchived, opts.TargetVersion, opts.TargetFileIDs)
	if err != nil {
		return "", false
	}
	selected, err := selectInstallTargetFiles(pool, opts.TargetFileIDs)
	if err != nil {
		return "", false
	}
	refs := make([]*domain.DownloadableFile, len(selected))
	for i := range selected {
		refs[i] = &selected[i]
	}
	return domain.EffectiveInstalledVersion(primary.Version, refs), true
}

// resolveInstallCandidatePool fetches mod's downloadable files and narrows
// them to the pool an explicit file pin (or the auto-pick heuristic) may
// select from: targetVersion's exact matches when targetVersion is non-empty
// (resolved against the RAW list - a version pin usually names an archived
// file, #96), else the showArchived-filtered, category-sorted list. Shared
// by ApplyInstall's up-front primary resolution on both paths (#140) and the
// #143 lock gate's dry-run derivation, so the gate can never judge a
// different selection than the install performs.
//
// want is the file IDs the install pins (#676): a stored list that lacks
// one is fetched again, and so is one in which targetVersion does not
// resolve, before either is an error.
func (s *Service) resolveInstallCandidatePool(ctx context.Context, game *domain.Game, sourceID string, mod *domain.Mod, showArchived bool, targetVersion string, want []string) ([]domain.DownloadableFile, error) {
	files, stored, err := s.modFilesFrom(ctx, game, sourceID, mod, want)
	if err != nil {
		return nil, fmt.Errorf("failed to get mod files: %w", err)
	}
	_, pool, err := reselectFresh(ctx, s, game, sourceID, mod, want, files, stored, func(files []domain.DownloadableFile) ([]domain.DownloadableFile, error) {
		return installCandidatePool(sourceID, files, showArchived, targetVersion)
	})
	return pool, err
}

// installCandidatePool narrows a mod's listed files to the ones an install
// chooses among: every file at targetVersion when one is pinned, else the
// FilterAndSortFiles(showArchived) list. Shared with an install from a file
// (#535), which asks it which file the install would download.
func installCandidatePool(sourceID string, files []domain.DownloadableFile, showArchived bool, targetVersion string) ([]domain.DownloadableFile, error) {
	if targetVersion != "" {
		return ResolveVersionFiles(sourceID, files, targetVersion)
	}
	return FilterAndSortFiles(files, showArchived), nil
}

// selectInstallTargetFiles applies targetFileIDs to pool (every ID must
// resolve - see resolveTargetFiles), or falls back to the primary-or-first
// heuristic (selectDeployFiles) when no IDs are pinned - the single
// selection rule behind ApplyInstall's TargetVersion/TargetFileIDs handling
// on both paths (#140).
func selectInstallTargetFiles(pool []domain.DownloadableFile, targetFileIDs []string) ([]domain.DownloadableFile, error) {
	if len(targetFileIDs) > 0 {
		return resolveTargetFiles(pool, targetFileIDs)
	}
	selected, _, err := selectDeployFiles(pool, nil, false)
	if err != nil {
		return nil, err
	}
	out := make([]domain.DownloadableFile, len(selected))
	for i := range selected {
		out[i] = *selected[i]
	}
	return out, nil
}

// resolveTargetFiles returns the pool entries matching ids, in ids order,
// with duplicate ids collapsed to their first occurrence (a repeated pin is
// the same request twice, and letting it through would fail
// SaveInstalledMod's PK-constrained installed_mod_files INSERT only after
// download and deploy). EVERY id must match - any miss fails with the CLI
// selectInstallFiles' historical wording ("file ID %s not found"), never a
// silent partial selection (#95's silent-fallback class). Unlike
// selectDeployFiles' storedFileIDs matching, which tolerates misses by
// design (stored IDs go stale when sources prune files), these ids are an
// explicit, present-tense user request.
func resolveTargetFiles(pool []domain.DownloadableFile, ids []string) ([]domain.DownloadableFile, error) {
	seen := make(map[string]bool, len(ids))
	out := make([]domain.DownloadableFile, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		found := false
		for i := range pool {
			if pool[i].ID == id {
				out = append(out, pool[i])
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("file ID %s not found", id)
		}
	}
	return out, nil
}

// installSelectionSatisfiesTargets reports whether files (a caller-supplied
// plan.Files selection) already honors opts' TargetVersion/TargetFileIDs
// pins: non-empty, every file at exactly TargetVersion (when set), and the
// file-ID set exactly TargetFileIDs' (when set). resolveStrictInstallFiles
// keeps a satisfying selection VERBATIM - and skips the GetModFiles refetch
// entirely - so the CLI's interactive/--file sub-selection (applied to
// plan.Files from the same version pool before ApplyInstall runs) survives,
// while a stale default (e.g. PlanInstall's latest-primary pick under a
// TargetVersion naming an older version) is re-resolved in core (#140).
func installSelectionSatisfiesTargets(files []domain.DownloadableFile, opts InstallOptions) bool {
	if len(files) == 0 {
		return false
	}
	if opts.TargetVersion != "" {
		for _, f := range files {
			if f.Version != opts.TargetVersion {
				return false
			}
		}
	}
	if len(opts.TargetFileIDs) > 0 {
		want := make(map[string]bool, len(opts.TargetFileIDs))
		for _, id := range opts.TargetFileIDs {
			want[id] = true
		}
		got := make(map[string]bool, len(files))
		for _, f := range files {
			if !want[f.ID] {
				return false
			}
			got[f.ID] = true
		}
		if len(got) != len(want) {
			return false
		}
	}
	return true
}

// resolveStrictInstallFiles computes the STRICT (no-deps) path's final
// plan.Files selection under opts' TargetVersion/TargetFileIDs pins (#140
// item 2: previously TargetVersion was inert here and only a CLI-side
// plan.Files override made --version real, a trap for any other core
// caller). Returns (nil, nil) when there is nothing to do - no pins set, or
// plan.Files already satisfies them (kept verbatim, no refetch - see
// installSelectionSatisfiesTargets); otherwise fetches the candidate pool
// and returns the pinned (or auto-picked) selection. Any resolution failure
// is fatal to the install: the user explicitly asked for this version/file,
// so silently installing something else is never acceptable (#93).
func (s *Service) resolveStrictInstallFiles(ctx context.Context, plan *InstallPlan, opts InstallOptions) ([]domain.DownloadableFile, error) {
	if opts.TargetVersion == "" && len(opts.TargetFileIDs) == 0 {
		return nil, nil
	}
	if installSelectionSatisfiesTargets(plan.Files, opts) {
		return nil, nil
	}
	primary := plan.Mod // local, addressable copy - distinct from plan.Mod
	pool, err := s.resolveInstallCandidatePool(ctx, s.gameOrNil(plan.GameID), plan.SourceID, &primary, plan.ShowArchived, opts.TargetVersion, opts.TargetFileIDs)
	if err != nil {
		return nil, err
	}
	return selectInstallTargetFiles(pool, opts.TargetFileIDs)
}

// ApplyInstall executes a plan produced by PlanInstall, gated on
// len(plan.Dependencies) - see the DeployPhase Install* constants' doc
// comments (starting at InstallBeforeAllForced) for the full restored-
// fidelity design this reproduces, and task-2-report.md's "Fix wave 1
// (dep-path fidelity)" entry for the review trace that drove it:
//
//   - Empty: the STRICT (no-deps) path - only plan.Mod installs, via
//     fillPrimaryCache + deployPrimary's doInstall-derived single-mod
//     mechanics (Force-gated hooks, Install-or-Replace, SaveFileChecksum;
//     INTERACTIVE selection is the CALLER's job, applied to plan.Files
//     before this is ever called, while opts.TargetVersion/TargetFileIDs
//     pins are folded into plan.Files HERE, up front, when the caller's
//     selection doesn't already satisfy them (#140 - see
//     resolveStrictInstallFiles) - but the conflict gate is NOT: it fires
//     INSIDE fillPrimaryCache, post-download and BEFORE any hook, and an
//     unaccepted conflict returns *ConflictError - see
//     opts.AcceptConflicts' doc comment for why a caller-side,
//     plan.Conflicts-driven prompt can never detect an uncached mod's
//     conflicts, the C1 review finding this restores fidelity for).
//   - Non-empty: the BATCH path - plan.Dependencies (in plan order) THEN
//     plan.Mod all install via applyInstallBatchMod, IDENTICALLY, matching
//     batchInstallMods' own "every mod in the list is treated the same"
//     design byte-for-byte - the primary is NOT special-cased here at all
//     (no Replace, no interactive selection, no blocking conflict prompt -
//     see applyInstallBatchMod's own doc comment; its ONE divergence is the
//     opts.TargetVersion/TargetFileIDs pre-resolution, #96/#140, which pins
//     the primary's file selection only). Like the STRICT path's own fold
//     above, this now happens HERE, up front - before the #143 lock gate
//     and before install.before_all - rather than inside the BATCH branch
//     itself (#214: an unhonorable pin must fail before any hook or side
//     effect, on BOTH paths alike).
//
// install.before_all runs once, before any mod is touched - and, on either
// path, only after that path's own up-front pre-resolution has already
// succeeded (see above) - matching both doInstall's own single-mod code and
// batchInstallMods, which each had their own, functionally-identical,
// Force-gated install.before_all call. install.after_all runs once, at the
// very end: in the STRICT path, only if the primary's own install fully
// succeeded (an early return skips it entirely, matching doInstall's
// single-mod code); in the BATCH path, unconditionally once the loop
// finishes, since no per-mod failure there is ever fatal (matching
// batchInstallMods, which always reaches its own install.after_all call
// regardless of how many mods in its list failed). sink may be nil.
//
// On error, the returned result carries any diagnostics/Installed entries
// accumulated before the failure - callers should surface them alongside the
// error (see InstallResult's doc comment).
func (s *Service) ApplyInstall(ctx context.Context, game *domain.Game, plan *InstallPlan, opts InstallOptions, sink EventSink) (*InstallResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &InstallResult{}, err
	}
	defer release()
	return s.applyInstall(ctx, game, plan, opts, sink)
}

func (s *Service) applyInstall(ctx context.Context, game *domain.Game, plan *InstallPlan, opts InstallOptions, sink EventSink) (*InstallResult, error) {
	result := &InstallResult{}
	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}

	if err := ctx.Err(); err != nil {
		return result, err
	}

	// Ruling 5: the plan is a contract about a world that may have moved.
	// First statement inside the op (ApplyInstall took beginOp just above),
	// so nothing this call does can race the re-derivation, and BEFORE any
	// pin resolution, lock gate, hook, or side effect - a stale plan is
	// refused having changed nothing at all.
	if err := s.requireActiveProfile(ctx, game.ID, plan.Profile, VerbInstall); err != nil {
		return result, err
	}
	if err := s.checkPlanFresh(ctx, plan.GameID, plan.Profile, plan.snapshot); err != nil {
		return result, err
	}

	// The BATCH-of-independent-mods path (PlanInstallMany) shares nothing
	// with the single-mod machinery below - no primary, no dependencies, no
	// pins - so it branches here rather than threading a flag through all
	// of it. See applyInstallBatch.
	if plan.Batch != nil {
		return s.applyInstallBatch(ctx, game, plan, opts, result, emit)
	}

	// #140: fold opts.TargetVersion/TargetFileIDs into the STRICT path's
	// plan.Files up front, BEFORE the #143 lock gate below judges the
	// would-be version and before any hook or side effect - a caller-
	// supplied selection that already satisfies the pins is kept verbatim
	// (see resolveStrictInstallFiles). An unresolvable pin is fatal here,
	// with zero side effects, mirroring the BATCH path's own #96 up-front
	// abort. The BATCH path resolves the same pins inside its own branch
	// below (applyInstallBatchMod never consults plan.Files).
	if len(plan.Dependencies) == 0 {
		strictFiles, err := s.resolveStrictInstallFiles(ctx, plan, opts)
		if err != nil {
			return result, err
		}
		if strictFiles != nil {
			plan.Files = strictFiles
		}
		// #211: validate the STRICT path's final selection - covers BOTH an
		// explicit --file pin resolved just above (strictFiles) AND a
		// caller-supplied plan.Files left untouched (resolveStrictInstallFiles
		// returned nil, nil: no pins set, or the caller's selection already
		// satisfied them - the CLI's interactive-override shape). One call
		// here is correct rather than a second one inside
		// resolveStrictInstallFiles: that helper has no other caller (see its
		// doc comment), so validating its result immediately after this fold
		// is equivalent to validating inside it, and plan.Files is the only
		// value that matters to fillPrimaryCache either way.
		if err := s.ValidateInstallFileSelection(game, plan.Files); err != nil {
			return result, err
		}
	}

	// #214: the BATCH path's primary pre-resolution (#96/#140 - pins the
	// primary's file selection only) runs HERE, before the lock gate and
	// install.before_all, for the same reason the STRICT path resolves
	// pins up front: a selection the user asked for that cannot be honored
	// must fail before any hook or side effect. The block is read-only
	// (candidate-pool fetch + pure selection), so a successful install is
	// byte-identical to the previous ordering.
	//
	// #96/#140: opts.TargetVersion/TargetFileIDs pin the PRIMARY only
	// (see their doc comments) - resolved here, once, to the FINAL
	// file selection, before any mod in mods is touched, so an
	// unresolvable version or file ID aborts the whole install with
	// zero side effects rather than surfacing as a per-mod "Failed"
	// line after dependencies already installed. primaryOverrideFiles
	// is passed to applyInstallBatchMod ONLY for the primary's own
	// iteration (the last entry in mods, by construction above); every
	// dependency iteration gets nil and re-derives its own selection
	// exactly as before.
	var primaryOverrideFiles []domain.DownloadableFile
	if len(plan.Dependencies) > 0 && (opts.TargetVersion != "" || len(opts.TargetFileIDs) > 0) {
		primary := plan.Mod // local, addressable copy - distinct from plan.Mod
		pool, err := s.resolveInstallCandidatePool(ctx, game, primary.SourceID, &primary, plan.ShowArchived, opts.TargetVersion, opts.TargetFileIDs)
		if err != nil {
			return result, err
		}
		primaryOverrideFiles, err = selectInstallTargetFiles(pool, opts.TargetFileIDs)
		if err != nil {
			return result, err
		}
		// #211: validate the primary's up-front resolved selection
		// before any dependency (or the primary itself) is touched -
		// mirrors the STRICT path's fold-site validation above for the
		// BATCH path's one place a caller can pin more than one file.
		if err := s.ValidateInstallFileSelection(game, primaryOverrideFiles); err != nil {
			return result, err
		}
	}

	// #143: refuse up front - before any hook, download, deploy, or DB/
	// profile write - when the target profile holds a LOCKED ref for
	// plan.Mod and this install would record a DIFFERENT version. Only
	// explicit lock/unlock may move a locked version; installing at exactly
	// the locked version (converge/repair) stays allowed. In the BATCH path
	// this deliberately aborts the WHOLE install with zero dependencies
	// installed, mirroring the #96 TargetVersion precedent (see
	// InstallOptions.TargetVersion). UpsertMod's own ErrModLocked guard
	// backstops this check; refusing here is what keeps a refused install
	// from deploying first and leaving drift behind a mere Note.
	if err := s.lockedInstallRefusal(ctx, plan, opts); err != nil {
		return result, err
	}

	// Hook RESOLUTION (a read) stays here, ahead of the cache fill, so an
	// unresolvable hook config still fails with zero side effects; hook
	// EXECUTION moved below the cache fill - see the ruled order there.
	hooks, err := s.resolvedHooks(ctx, game, plan.Profile)
	if err != nil {
		return result, err
	}
	runner, err := s.hookRunner(ctx)
	if err != nil {
		return result, err
	}
	hookCtx := hookContextFor(game)

	// Read-only (the profile file plus the game's own default), so resolving
	// it here rather than after install.before_all only moves a possible
	// failure EARLIER, to a point with nothing to undo. The STRICT cache
	// fill below needs it to bind its installer for the conflict check.
	linkMethod, err := s.GetEffectiveLinkMethod(ctx, game, plan.Profile)
	if err != nil {
		return result, err
	}
	pm := s.NewProfileManager()

	// RULED ORDER (2026-08-29): on the STRICT path the cache fill and the
	// conflict computation both precede install.before_all/before_each. The
	// conflict list cannot be computed before the mod is in the cache (see
	// InstallOptions.AcceptConflicts), so putting the gate after the hooks
	// made a REFUSED conflict cost a hook run - and its accept re-run a
	// second one. A cache fill is not a mutation of managed state (Ruling
	// 1), so a refusal here leaves nothing behind but a warm cache, which is
	// exactly what lets the re-run skip the download.
	var stage *primaryStage
	if len(plan.Dependencies) == 0 {
		stage, err = s.fillPrimaryCache(ctx, game, plan, linkMethod, opts, result, emit)
		// The reinstall-cache transaction (when one was opened) outlives
		// this call now that the two halves are separate functions: every
		// path that returns before deployPrimary commits it - the conflict
		// refusal, a failing install.before_all, a deploy or save failure -
		// must restore the live cache exactly as it was.
		defer func() { stage.rollback(ctx) }()
		if err != nil {
			return result, err
		}
	}

	// The BATCH path runs install.before_all inside runInstallBatch, once
	// every mod is acquired (#602); the STRICT path's single cache fill is
	// already done above.
	if len(plan.Dependencies) == 0 {
		if err := runInstallBeforeAll(ctx, opts, runner, hooks, &hookCtx, result, emit); err != nil {
			return result, err
		}
	}

	// deferredWarnings holds every install.after_each (BATCH path: every mod
	// in loop order, primary included; STRICT path: the primary's own) and
	// the final install.after_all warning, flushed together at the very end
	// - mirroring DeployProfile/purgeForDeploy's deferredWarnings pattern
	// (itself modeled on batchInstallMods' own printHookWarnings, which
	// accumulated hook errors across the WHOLE loop - deps and primary
	// alike - and printed them together only after everything else had
	// already happened).
	var deferredWarnings []Event

	if len(plan.Dependencies) > 0 {
		// --- BATCH path: every mod, primary included, treated identically. ---
		mods := make([]*domain.Mod, 0, len(plan.Dependencies)+1)
		for i := range plan.Dependencies {
			mods = append(mods, &plan.Dependencies[i])
		}
		primary := plan.Mod // local, addressable copy - distinct from plan.Mod
		mods = append(mods, &primary)

		// primaryOverrideFiles was resolved (and validated) up front, above
		// - see #214's comment there - before the lock gate and
		// install.before_all. It is passed to applyInstallBatchMod ONLY for
		// the primary's own iteration (the last entry in mods, by
		// construction above); every dependency iteration gets nil and
		// re-derives its own selection exactly as before.
		total := len(mods)
		targets := make([]batchTarget, 0, total)
		for idx, mod := range mods {
			target := batchTarget{mod: mod, idx: idx, total: total, dependency: idx < total-1}
			if idx == total-1 {
				target.files = primaryOverrideFiles
			}
			targets = append(targets, target)
		}
		warnings, refused, err := s.runInstallBatch(ctx, game, plan, targets, linkMethod, pm, opts, hooks, runner, result, emit)
		if err != nil {
			return result, err
		}
		if refused {
			return result, nil
		}
		deferredWarnings = append(deferredWarnings, warnings...)
		// The primary is mods' LAST entry, so a cancellation inside its own
		// iteration never reaches the head-of-loop check above - without
		// this, install.after_all would run and ApplyInstall would return
		// (result, nil) (review finding I2).
		if err := ctx.Err(); err != nil {
			return result, err
		}
	} else {
		// --- STRICT path: only the primary, doInstall's own mechanics. ---
		afterEachWarning, err := s.deployPrimary(ctx, game, plan, stage, pm, opts, hooks, runner, result, emit)
		if err != nil {
			return result, err
		}
		if afterEachWarning != nil {
			deferredWarnings = append(deferredWarnings, *afterEachWarning)
		}
	}

	// #616: the game's plugin list is written before install.after_all, so
	// the hook sees the final Plugins.txt; the sync below reports it.
	ctx = s.syncPluginListBeforeHooks(ctx, game, plan.Profile)

	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = "", "", ""
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.after_all", hooks.GetInstallAfterAll()); err != nil {
		msg := fmt.Sprintf("install.after_all hook failed: %v", err)
		result.Warnings = append(result.Warnings, msg)
		deferredWarnings = append(deferredWarnings, WarningEvent{Scope: Scope{Op: OpInstall}, Phase: InstallWarning, Message: msg})
	}

	for _, w := range deferredWarnings {
		emit(w)
	}

	s.syncMergedPakAfterInstall(ctx, game, plan.Profile, result, emit)

	return result, nil
}

// syncMergedPakAfterInstall is the unconditional end-of-install merged-pak
// sync every ApplyInstall path ends with (#197: a DeployCompile ".exmodz"
// mod deploys zero files of its own - this sync is what actually puts its
// content on disk, so skipping it left the merged pak generated in cache but
// never deployed, with nothing to warn the user).
//
// #197 postsmoke fix: appending to result.Warnings alone is not loud - the
// CLI never reads result.Warnings back, only the progress events emitted
// live. A sync failure here used to be completely silent, the exact
// plumbing gap that let the postsmoke bug through even on the
// already-fixed single-mod install path. The hard failure gets its own
// InstallMergedPakSyncFailed phase (#288) carrying the RAW error, because
// the multi-select frontend words the line differently from the other two;
// the sync's non-fatal warnings stay ordinary InstallWarnings, which every
// frontend prints identically.
func (s *Service) syncMergedPakAfterInstall(ctx context.Context, game *domain.Game, profileName string, result *InstallResult, emit func(Event)) {
	// Review finding 5: an accepted Overwrite is one of the two capture
	// triggers, and every ApplyInstall path ends here - so this is where a
	// capture the install could not take becomes a visible warning.
	s.takeCaptureWarnings(game.ID, OpInstall, InstallWarning, &result.Warnings, emit)

	syncWarnings, syncErr := s.syncMergedPak(ctx, game, profileName)
	if syncErr != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("syncing merged pak: %v", syncErr))
		result.MergedPakSyncFailed = true
		emit(WarningEvent{Scope: Scope{Op: OpInstall}, Phase: InstallMergedPakSyncFailed, Message: syncErr.Error()})
		return
	}
	for _, w := range syncWarnings {
		result.Warnings = append(result.Warnings, w)
		emit(WarningEvent{Scope: Scope{Op: OpInstall}, Phase: InstallWarning, Message: w})
	}
}

// applyInstallBatch runs plan.Batch - PlanInstallMany's flat list of
// independent mods - through the same per-mod engine the dependency path
// uses (applyInstallBatchMod), reproducing cmd/lmm's pre-lift
// batchInstallMods sequence exactly: ensure the profile exists (a create
// failure is fatal, before anything else happens), resolve the link method,
// run install.before_all once (Force downgrades a failure to a warning),
// install every entry with skip-and-continue semantics, run
// install.after_all once regardless of how many entries failed, flush the
// accumulated after_each/after_all hook warnings together, then sync the
// merged pak unconditionally.
//
// No entry is ever fatal to the batch: a locked ref, a plan-time fetch
// failure, a failing before_each, a download/deploy/save failure - each
// records the mod in Skipped/Failed and moves on, which is why the terminal
// summary counts rather than an error is how this path reports trouble.
func (s *Service) applyInstallBatch(ctx context.Context, game *domain.Game, plan *InstallPlan, opts InstallOptions, result *InstallResult, emit func(Event)) (*InstallResult, error) {
	pm := s.NewProfileManager()
	if err := ensureProfileExists(ctx, pm, game.ID, plan.Profile); err != nil {
		return result, fmt.Errorf("could not create profile: %w", err)
	}

	linkMethod, err := s.GetEffectiveLinkMethod(ctx, game, plan.Profile)
	if err != nil {
		return result, err
	}

	hooks, err := s.resolvedHooks(ctx, game, plan.Profile)
	if err != nil {
		return result, err
	}
	runner, err := s.hookRunner(ctx)
	if err != nil {
		return result, err
	}
	hookCtx := hookContextFor(game)

	total := len(plan.Batch)
	targets := make([]batchTarget, 0, total)
	for idx, entry := range plan.Batch {
		// A local copy: the engine stamps the effective version onto the
		// mod it installs, and a plan a caller may re-inspect (or re-apply
		// after ErrStalePlan) must not be quietly rewritten by applying it.
		mod := *entry.Mod
		target := batchTarget{mod: &mod, idx: idx, total: total, planError: entry.FetchError}
		if entry.File != nil {
			target.files = []domain.DownloadableFile{*entry.File}
		}
		targets = append(targets, target)
	}
	// deferredWarnings mirrors the dependency path's own convention (itself
	// modeled on batchInstallMods' printHookWarnings, which accumulated hook
	// errors across the WHOLE loop and printed them together only after
	// everything else had already happened).
	deferredWarnings, refused, err := s.runInstallBatch(ctx, game, plan, targets, linkMethod, pm, opts, hooks, runner, result, emit)
	if err != nil {
		return result, err
	}
	if refused {
		return result, nil
	}
	// A cancellation inside the LAST entry's own iteration never reaches the
	// head-of-loop check above - without this, install.after_all would run
	// and the call would return (result, nil) (review finding I2).
	if err := ctx.Err(); err != nil {
		return result, err
	}

	// #616: the game's plugin list is written before install.after_all, so
	// the hook sees the final Plugins.txt; the sync below reports it.
	ctx = s.syncPluginListBeforeHooks(ctx, game, plan.Profile)

	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = "", "", ""
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.after_all", hooks.GetInstallAfterAll()); err != nil {
		msg := fmt.Sprintf("install.after_all hook failed: %v", err)
		result.Warnings = append(result.Warnings, msg)
		deferredWarnings = append(deferredWarnings, WarningEvent{Scope: Scope{Op: OpInstall}, Phase: InstallWarning, Message: msg})
	}

	for _, w := range deferredWarnings {
		emit(w)
	}

	s.syncMergedPakAfterInstall(ctx, game, plan.Profile, result, emit)

	return result, nil
}

// batchTarget is one mod's worth of input to applyInstallBatchMod - what
// the two BATCH callers resolve differently, gathered into one value rather
// than four more positional parameters.
type batchTarget struct {
	// mod is the mod to install and idx/total its 1-based position in the
	// batch (used for the "[idx/total]" readout every frontend renders).
	mod        *domain.Mod
	idx, total int

	// files, when non-nil, is the FINAL file selection - every entry
	// downloads and is recorded, in order, with no further sub-selection.
	// The dependency path sets it only for the primary's own iteration, to
	// carry ApplyInstall's #96/#140 opts.TargetVersion/TargetFileIDs
	// resolution (dependencies pass nil and re-derive their own selection
	// at latest - decision 6); the multi-select path sets it for EVERY
	// entry, since PlanInstallMany already picked each mod's primary file.
	// Nil means "derive it here" (GetModFiles + FilterAndSortFiles +
	// primary-or-first), which is also the one place more than one file per
	// mod can appear (--file can name several).
	files []domain.DownloadableFile

	// dependency is true for an entry installed only because the primary
	// depends on it - a mod the user did not name (R8).
	dependency bool

	// planError, when non-empty, is a failure decided BEFORE this call -
	// PlanInstallMany's own file-resolution step - to be reported in place
	// of installing the mod, after install.before_each has run. Always
	// empty on the dependency path, which resolves files inline instead.
	planError string
}

// runInstallBeforeAll runs install.before_all: a failure aborts the
// install unless forced, in which case it is a warning.
func runInstallBeforeAll(ctx context.Context, opts InstallOptions, runner *HookRunner, hooks *ResolvedHooks, hookCtx *HookContext, result *InstallResult, emit func(Event)) error {
	if err := runHook(ctx, opts.SkipHooks, runner, hookCtx, "install.before_all", hooks.GetInstallBeforeAll()); err != nil {
		if !opts.Force {
			return fmt.Errorf("install.before_all hook failed: %w", err)
		}
		msg := fmt.Sprintf("install.before_all hook failed (forced): %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(HookEvent{Scope: Scope{Op: OpInstall}, Phase: InstallBeforeAllForced, Stage: "install.before_all", Detail: msg})
	}
	return nil
}

// runInstallBatch drives a BATCH install's mods through the acquire /
// decide / commit engine (acquire_engine.go, #602): every mod is acquired -
// selected, lock-checked, downloaded - before install.before_all runs and
// before any mod is written, then each is committed in order
// (commitBatchMod). Failures that do not block keep the batch's per-mod
// skip-and-continue counting. A refusal that blocks (an answerable one: a
// mod loader the game does not declare) refuses the WHOLE batch with
// nothing written and no hook run: refused is true, and result lists every
// mod with its refusal code (refusedInstall). It returns the after_each
// warnings to defer.
func (s *Service) runInstallBatch(ctx context.Context, game *domain.Game, plan *InstallPlan, targets []batchTarget, linkMethod domain.LinkMethod, pm *ProfileManager, opts InstallOptions, hooks *ResolvedHooks, runner *HookRunner, result *InstallResult, emit func(Event)) (deferred []Event, refused bool, err error) {
	failed := make(map[string]string)
	run := acquireRun[*batchStaged]{
		policy: acquirePolicy{mode: acquirePhased},
		n:      len(targets),
		key:    func(i int) string { return domain.ModKey(targets[i].mod.SourceID, targets[i].mod.ID) },
		acquire: func(ctx context.Context, i int) (*batchStaged, *acquireFailure) {
			return s.acquireBatchMod(ctx, game, plan, targets[i], pm, opts, result, emit, failed)
		},
		begin: func(ctx context.Context) error {
			hookCtx := hookContextFor(game)
			return runInstallBeforeAll(ctx, opts, runner, hooks, &hookCtx, result, emit)
		},
		commit: func(ctx context.Context, _ int, st *batchStaged) error {
			if warn := s.commitBatchMod(ctx, game, plan, st, linkMethod, pm, opts, hooks, runner, result, emit); warn != nil {
				deferred = append(deferred, *warn)
			}
			return nil
		},
		release: func(st *batchStaged, blocked bool) { s.releaseAcquired(st.files, blocked) },
	}
	err = runAcquire(ctx, run)
	var acq *AcquireRefusedError
	if errors.As(err, &acq) {
		refusedInstall(targets, acq, failed, result)
		return nil, true, nil
	}
	return deferred, false, err
}

// refusedInstall shapes a BATCH install the engine refused (#602) into the
// InstallResult a batch with failed mods already had: Skipped and Failed list
// EVERY mod - each refused one with its refusal code, each one that failed
// on its own with its reason, each one held back with RefusalHeldBack -
// and Refused is set, with the loader refusal (when that is what it was)
// under LoaderRequired. Nothing was written and no hook ran.
func refusedInstall(targets []batchTarget, refused *AcquireRefusedError, failed map[string]string, result *InstallResult) {
	byKey := make(map[string]AcquireRefusal, len(refused.Refusals))
	for _, r := range refused.Refusals {
		byKey[domain.ModKey(r.SourceID, r.ModID)] = r
	}
	result.Refused = true
	result.Skipped, result.Failed = nil, nil
	listed := make(map[string]bool, len(targets))
	for _, t := range targets {
		key := domain.ModKey(t.mod.SourceID, t.mod.ID)
		if listed[key] {
			continue // a duplicate the engine skipped (acquireRun.key)
		}
		listed[key] = true
		ref := InstalledRef{SourceID: t.mod.SourceID, ModID: t.mod.ID, Name: t.mod.Name, Version: t.mod.Version}
		switch r, isRefused := byKey[key]; {
		case isRefused:
			ref.Reason, ref.Refusal = failed[key], refusalCode(r.Err)
		case failed[key] != "":
			ref.Reason = failed[key]
		default:
			ref.Reason, ref.Refusal = heldBackReason, RefusalHeldBack
		}
		recordBatchFailure(result, ref)
	}
	var loaderErr *LoaderRequiredError
	if errors.As(refused, &loaderErr) {
		result.LoaderRequired = loaderErr
	}
	var fomodErr *FomodChoicesRequiredError
	if errors.As(refused, &fomodErr) {
		result.FomodChoicesRequired = fomodErr
	}
}

// batchStaged is one BATCH-path mod between its acquire and its commit.
type batchStaged struct {
	t     batchTarget
	mod   *domain.Mod
	scope Scope
	// files are the acquired files, in selection order; checksums what
	// their downloads computed (#372), saved once the DB row exists.
	files     []*acquiredFile
	checksums []fileChecksum
	// fomod is the mod's FOMOD resolve outcome (#614), recorded on its
	// profile ref; nil when no file was an installer.
	fomod *fomodResolved
}

// recordBatchFailure counts one failed BATCH-path mod: Skipped and Failed
// hold the same entries, in the same order (see InstallResult).
func recordBatchFailure(result *InstallResult, ref InstalledRef) {
	result.Skipped = append(result.Skipped, ref)
	result.Failed = append(result.Failed, ref)
}

// acquireBatchMod is acquire for one mod of the BATCH path's combined
// [Dependencies..., primary] list (or a multi-select batch's entry): file
// selection, the #143 lock gate, and the download of every selected file -
// writing nothing (#602). It mirrors cmd/lmm's pre-extraction
// batchInstallMods per-mod loop, as applyInstallBatchMod did, with one
// ruled move: install.before_each runs in commitBatchMod, immediately before
// the mod's writes, so no hook fires for an install that then writes
// nothing.
//
// A failure is reported LIVE - the same InstallDepSkipped/InstallLockRefusal
// event, at the same point in the mod's own lines - and COUNTED only when it
// settles (recordBatchFailure), so an install the engine refuses counts
// nothing. failed receives each failure's reason, for the refused document.
func (s *Service) acquireBatchMod(ctx context.Context, game *domain.Game, plan *InstallPlan, t batchTarget, pm *ProfileManager, opts InstallOptions, result *InstallResult, emit func(Event), failed map[string]string) (*batchStaged, *acquireFailure) {
	mod, overrideFiles := t.mod, t.files
	scope := Scope{Op: OpInstall, Index: t.idx + 1, Total: t.total, ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}}
	key := domain.ModKey(mod.SourceID, mod.ID)
	// fail records this mod's failure for its settle; every caller pairs
	// it with an event of its own, because the skip reason and the sentence
	// a frontend prints are not always the same string (see the lock gate).
	fail := func(reason string, err error) *acquireFailure {
		failed[key] = reason
		ref := InstalledRef{SourceID: mod.SourceID, ModID: mod.ID, Name: mod.Name, Version: mod.Version, Reason: reason}
		if err == nil {
			err = errors.New(reason)
		}
		return &acquireFailure{
			refusal: AcquireRefusal{SourceID: mod.SourceID, ModID: mod.ID, Name: mod.Name, Err: err},
			settle:  func() { recordBatchFailure(result, ref) },
		}
	}
	skip := func(label, reason string, err error) *acquireFailure {
		emit(ModEvent{Scope: scope, Phase: InstallDepSkipped, Detail: fmt.Sprintf("%s: %s", label, reason)})
		return fail(reason, err)
	}

	emit(ModEvent{Scope: scope, Phase: InstallDepInstalling, Version: mod.Version})

	// A plan-time file-resolution failure (PlanInstallMany's own GetModFiles
	// /empty-list step, which the dependency path performs inline below
	// instead) is reported HERE, right under the mod's header line, with
	// its previous installation still intact.
	if t.planError != "" {
		return nil, skip("Error", t.planError, nil)
	}

	// mod.SourceID (NOT plan.SourceID) is used for every source call below,
	// matching batchInstallMods' own `sourceID := mod.SourceID` exactly -
	// this only ever differs from plan.SourceID in the SourceLocal edge
	// case InstallPlan.Dependencies' doc comment already documents as
	// unreachable via any registered source in practice.
	//
	// File selection is derived BEFORE anything is removed (#143 review
	// finding F2, mirroring cmd/lmm's batchInstallMods after its own F1
	// reorder): the #143 lock check must judge the selected version before
	// anything is removed, and a fetch/selection failure skips this mod
	// while its previous installation is still intact.
	var selected []*domain.DownloadableFile
	if overrideFiles != nil {
		// #96/#140: the primary's --version/--file-resolved FINAL selection,
		// already fetched and matched by ApplyInstall before the loop
		// started - see batchTarget.files.
		selected = make([]*domain.DownloadableFile, len(overrideFiles))
		for i := range overrideFiles {
			selected[i] = &overrideFiles[i]
		}
	} else {
		listCtx := ctx
		if t.dependency {
			// #676 re-review: an install the user asked for installs its
			// dependencies' current files, as PlanInstall picks the
			// primary's - never from a stored list inside the change
			// signal's lag. The primary's own list was fetched fresh by its
			// plan a moment ago.
			listCtx = withFreshFileLists(ctx)
		}
		files, err := s.GetModFiles(listCtx, game, mod.SourceID, mod)
		if err != nil {
			return nil, skip("Error", fmt.Sprintf("failed to get mod files: %v", err), err)
		}
		files = FilterAndSortFiles(files, plan.ShowArchived)
		if len(files) == 0 {
			return nil, skip("Error", "no downloadable files available", nil)
		}
		selected, _, err = selectDeployFiles(files, nil, false)
		if err != nil {
			return nil, skip("Error", err.Error(), err)
		}
	}
	mod.Version = domain.EffectiveInstalledVersion(mod.Version, selected) // #94

	// #143: a LOCKED profile ref converges only via explicit lock/unlock -
	// skip (batch per-mod semantics) when the selected version differs from
	// the lock, BEFORE this mod's download. This is NOT redundant with
	// ApplyInstall's up-front lockedInstallRefusal, for the PRIMARY
	// included: that gate deliberately passes when its own derivation
	// fails transiently (ok=false), and a locked, already-installed primary
	// with a missing dependency then reaches this loop (review finding F2).
	// It equally covers a DEPENDENCY whose ref is locked in the profile but
	// absent from the DB (drift) - only a ref without a DB row still
	// resolves as a dependency - which would otherwise deploy and leave
	// drift behind UpsertMod's refusal Note.
	if prof, err := pm.Get(ctx, game.ID, plan.Profile); err == nil {
		if ref := prof.FindRef(mod.SourceID, mod.ID); ref != nil && ref.Locked && ref.Version != mod.Version {
			// InstallLockRefusal, not the generic InstallDepSkipped: the
			// event carries the refusal SENTENCE and the result carries the
			// ErrModLocked-wrapped error, because the two frontends print
			// this one line differently (see InstallLockRefusal's doc
			// comment).
			emit(ModEvent{Scope: scope, Phase: InstallLockRefusal, Detail: lockedRefRefusalMessage(*mod, plan.Profile, ref)})
			lockErr := LockedRefRefusalError(*mod, plan.Profile, ref)
			return nil, fail(lockErr.Error(), lockErr)
		}
	} else if cerr := ctx.Err(); cerr != nil {
		// Ruling 16 (C): a cancelled read must not degrade this lock gate
		// open.
		return nil, &acquireFailure{abort: cerr}
	}

	st := &batchStaged{t: t, mod: mod, scope: scope}
	// #140: overrideFiles may pin several files (--file A,B) - download
	// EVERY selected file, in order, matching the STRICT path's own
	// plan.Files loop. The nil-override derivation above always selects
	// exactly one file, so dependencies and unpinned primaries keep
	// batchInstallMods' historical single-file mechanics (and event
	// stream) unchanged.
	gameCache := s.GetGameCache(game)
	// #614: a FOMOD installer installs with this run's answers, else the
	// profile's recorded choices (a reinstall).
	recorded := s.recordedRef(ctx, game.ID, plan.Profile, mod.SourceID, mod.ID)
	fx := s.fomodInputFor(ctx, game, plan.Profile, recorded, mod.SourceID, mod.ID, opts.Fomod)
	mod.ModType = statedType(recorded) // #607
	// The mod's files are not in the run's item set until this returns, so
	// a panic in a later file's acquire releases the earlier ones here
	// (#628).
	defer releaseOnPanic(func() { s.releaseAcquired(st.files, false) })
	var asks modFomodAsks // #634: every file's installer asks in one round
	for _, file := range selected {
		if err := ctx.Err(); err != nil {
			s.releaseAcquired(st.files, false)
			return nil, &acquireFailure{abort: err}
		}
		emit(StepEvent{Scope: scope, Phase: InstallDepFileSelected, File: file})

		progressFn := func(e Event) {
			collectDownloadWarning(e, &result.Warnings)
			if forwardFetchStep(e, scope, emit) {
				return
			}
			d, ok := e.(DownloadEvent)
			if !ok || d.TotalBytes <= 0 {
				return
			}
			emit(DownloadEvent{Scope: scope, Phase: InstallDepDownloading, Percent: d.Percent})
		}
		a, err := s.acquireFile(ctx, gameCache, mod.SourceID, game, mod, file, fx, progressFn)

		// Unconditional (success OR failure alike), mirroring batchInstallMods'
		// own `fmt.Println()` immediately after the download call returns -
		// see InstallDepDownloadDone's doc comment for why this precedes the
		// failure branch's own InstallDepSkipped event.
		emit(StepEvent{Scope: scope, Phase: InstallDepDownloadDone})

		if err != nil {
			if asks.take(err, file) {
				continue
			}
			f := skip("Error", fmt.Sprintf("download failed: %v", err), err)
			// The mod's earlier files go with the failure, so a refusal
			// that blocks retains them too.
			f.release = s.releaseFilesFunc(st.files)
			return nil, f
		}
		st.files = append(st.files, a)

		if !opts.SkipVerify && a.checksum != "" {
			emit(StepEvent{Scope: scope, Phase: InstallChecksumComputed, Detail: a.checksum})
			st.checksums = append(st.checksums, fileChecksum{fileID: file.ID, checksum: a.checksum})
		}
	}
	if err := asks.finish(mod, fx, st.files); err != nil {
		f := skip("Error", fmt.Sprintf("download failed: %v", err), err)
		f.release = s.releaseFilesFunc(st.files)
		return nil, f
	}
	// #634: a mod with several installers comes back in its layer order.
	ordered, resolved, err := unifyFomod(mod, st.files, fx.orderHint)
	if err != nil {
		f := skip("Error", err.Error(), err)
		f.release = s.releaseFilesFunc(st.files)
		return nil, f
	}
	// #639: the files commit to the entry that is exactly their tree,
	// never into another set's of the same version.
	s.restampFileSet(ctx, gameCache, game.ID, mod, ordered)
	st.files = ordered
	st.fomod = resolved
	return st, nil
}

// commitBatchMod is commit for one acquired BATCH-path mod: its
// install.before_each hook, then - only if that passes - the old
// installation's removal, the cache commit, the deployment, the DB row and
// the profile ref, under the Ruling 16 pairing the single loop had. Any
// failure (hook, cache commit, deploy, or save) skips this mod and continues
// - never Force-gated, never fatal to the overall ApplyInstall call, primary
// included. No Replace/reinstall-cache-transaction (an existing same-key
// install is uninstalled+cache-deleted first, then a fresh Install always),
// and a non-blocking inline conflict warning (never a blocking prompt).
// Returns the install.after_each warning event to defer (nil if none),
// matching ApplyInstall's deferredWarnings convention.
func (s *Service) commitBatchMod(ctx context.Context, game *domain.Game, plan *InstallPlan, st *batchStaged, linkMethod domain.LinkMethod, pm *ProfileManager, opts InstallOptions, hooks *ResolvedHooks, runner *HookRunner, result *InstallResult, emit func(Event)) *WarningEvent {
	mod, t, scope := st.mod, st.t, st.scope
	fail := func(reason string) {
		recordBatchFailure(result, InstalledRef{SourceID: mod.SourceID, ModID: mod.ID, Name: mod.Name, Version: mod.Version, Reason: reason})
	}
	skip := func(label, reason string) {
		emit(ModEvent{Scope: scope, Phase: InstallDepSkipped, Detail: fmt.Sprintf("%s: %s", label, reason)})
		fail(reason)
	}

	// #602: before_each runs here, immediately before this mod's writes,
	// rather than before its download - every mod is acquired before any
	// is committed, so a hook that ran in acquire could fire for an
	// install that then refuses with nothing written. Its environment
	// (hookContextFor + the mod's id, name and version) is unchanged; the
	// version is the selected one.
	hookCtx := hookContextFor(game)
	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = mod.ID, mod.Name, mod.Version
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.before_each", hooks.GetInstallBeforeEach()); err != nil {
		skip("Skipped", fmt.Sprintf("install.before_each hook failed: %v", err))
		return nil
	}

	installer := s.newInstallerWithLinker(game, s.getLinker(linkMethod))

	if existing, err := s.GetInstalledMod(ctx, mod.SourceID, mod.ID, game.ID, plan.Profile); err == nil && existing != nil {
		emit(ModEvent{Scope: scope, Phase: InstallDepReinstalling})
		// #702: what the user edited through a link stays, as a file.
		if err := installer.keepLinkedEdits(ctx, game, plan.Profile, &existing.Mod, s.cachedEntryDir(game, existing), nil); err != nil {
			skip("Skipped", err.Error())
			return nil
		}
		if err := installer.Uninstall(ctx, game, &existing.Mod, plan.Profile); err != nil {
			msg := fmt.Sprintf("Warning: could not remove old files: %v", err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: InstallNote, Detail: msg})
		}
		// #445 gate 2, G2-2: not while another row still uses it.
		usedBy, kept, err := s.removeCacheEntry(ctx, game, plan.Profile, modCacheKey(game.ID, existing.Mod))
		if kept != "" {
			result.warnEdits(emit, scope, kept)
		}
		if err != nil {
			msg := fmt.Sprintf("Warning: could not clear old cache: %v", err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: InstallNote, Detail: msg})
		} else if len(usedBy) > 0 {
			msg := cacheKeptNote(existing.SourceID, existing.ID, existing.Version, usedBy)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: InstallNote, Detail: msg})
		}
	}

	fileIDs := make([]string, 0, len(st.files))
	for _, a := range st.files {
		if _, err := s.commitAcquired(ctx, a); err != nil {
			skip("Error", fmt.Sprintf("download failed: %v", err))
			return nil
		}
		fileIDs = append(fileIDs, a.file.ID)
	}
	// Counted as fillPrimaryCache counts it: the whole entry, read once,
	// without what the adapter keeps in the cache (#697).
	filesExtracted := 0
	if files, err := s.GetGameCache(game).ListFiles(modCacheKey(game.ID, *mod)); err == nil {
		filesExtracted = len(withoutCacheOnly(installer.adapter, game, files))
	}
	checksums := st.checksums

	if !opts.Force {
		if conflicts, err := installer.GetConflicts(ctx, game, mod, plan.Profile); err == nil && len(conflicts) > 0 {
			msg := fmt.Sprintf("%d file conflict(s) - will overwrite", len(conflicts))
			result.Warnings = append(result.Warnings, msg)
			emit(WarningEvent{Scope: scope, Phase: InstallDepConflictWarning, Message: msg})
		}
	}

	if err := installer.Install(ctx, game, mod, plan.Profile); err != nil {
		skip("Error", fmt.Sprintf("deployment failed: %v", err))
		return nil
	}

	installedMod := &domain.InstalledMod{
		Mod:          *mod,
		ProfileName:  plan.Profile,
		UpdatePolicy: domain.UpdateNotify,
		Enabled:      true,
		Deployed:     true,
		LinkMethod:   linkMethod,
		FileIDs:      fileIDs,
	}
	// Normalize GameID to the lmm game: sources stamp their own domain id
	// onto the mods they return (see deployPrimary's identical save site).
	installedMod.GameID = game.ID
	if err := s.saveInstalledMod(ctx, installedMod); err != nil {
		skip("Error", fmt.Sprintf("failed to save mod: %v", err))
		return nil
	}

	for _, cs := range checksums {
		if err := s.saveFileChecksum(ctx, mod.SourceID, mod.ID, game.ID, plan.Profile, cs.fileID, cs.checksum); err != nil {
			msg := fmt.Sprintf("failed to save checksum: %v", err)
			result.Warnings = append(result.Warnings, msg)
			emit(WarningEvent{Scope: scope, Phase: InstallChecksumSaveFailed, Message: msg})
		}
	}

	if s.afterInstallSave != nil {
		s.afterInstallSave()
	}
	if err := ensureProfileExists(ctx, pm, game.ID, plan.Profile); err != nil {
		// NEW-6 (v2 Phase 3 Ruling 16 (B) review): a cancellation here means
		// the profile was never created, so the completeProfileWrite below
		// is doomed to fail (UpsertMod's LoadProfile finds nothing) - report
		// it now, ahead of that doomed write, rather than recording a Note
		// and falling through to a failure that gets silently swallowed as
		// "just a cancellation" once it happens.
		if ctx.Err() != nil {
			skip("Error", fmt.Sprintf("cancelled: %v", err))
			return nil
		}
		msg := fmt.Sprintf("Warning: could not create profile: %v", err)
		result.ProfileWriteFailed = true
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: scope, Phase: InstallNote, Detail: msg})
	}
	modRef := domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, FileIDs: fileIDs}
	fomodRec := fomodRecordOf(st.fomod)
	disowns := reconfigures(opts, modRef) || installEditsRef(s.recordedRef(ctx, game.ID, plan.Profile, mod.SourceID, mod.ID), modRef, fomodRec)
	// Ruling 16 (A): the DB row and the deployment are already in place, so
	// the profile ref that completes them is written even under a cancelled
	// ctx. Returning here skips this mod's Installed entry and its
	// after_each hook; both batch loops re-check ctx.Err() after the loop
	// (review finding I2), which turns the cancellation into ApplyInstall's
	// own fatal return.
	if err := completeProfileWrite(ctx, func(ctx context.Context) error {
		return pm.upsertModRef(ctx, game.ID, plan.Profile, modRef, fomodRec, disowns)
	}); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		msg := fmt.Sprintf("Warning: could not update profile: %v", err)
		result.ProfileWriteFailed = true
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: scope, Phase: InstallNote, Detail: msg})
	}
	// #431 (fix round F4): UpsertMod preserves the document's off marker,
	// which is right for an update or a convergence and wrong here. An
	// install names the mod, and asking for a mod by name is the clearest
	// statement of intent there is - so the marker is cleared rather than
	// leaving the next converge run to undo the install. A no-op (and no
	// file write) whenever the marker was not set.
	//
	// A DEPENDENCY is the one entry nobody named (R8). Its marker is
	// cleared all the same - the primary cannot work without it - but that
	// is a change to the user's own setting, so it is said out loud.
	wasOff := t.dependency && s.profileDisabledKeys(ctx, game.ID, plan.Profile)[domain.ModKey(mod.SourceID, mod.ID)]
	if msg := s.recordProfileDisabled(ctx, game.ID, plan.Profile, mod.SourceID, mod.ID, false); msg != "" {
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: scope, Phase: InstallNote, Detail: msg})
	} else if wasOff && ctx.Err() == nil {
		msg := fmt.Sprintf("%s was switched off in profile %q and is now switched back on there, because %s depends on it",
			mod.Name, plan.Profile, plan.Mod.Name)
		result.ReenabledDependencies = append(result.ReenabledDependencies, InstalledRef{SourceID: mod.SourceID, ModID: mod.ID, Name: mod.Name, Version: mod.Version})
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: scope, Phase: InstallWarning, Message: msg})
	}

	result.Installed = append(result.Installed, InstalledRef{SourceID: mod.SourceID, ModID: mod.ID, Name: mod.Name, Version: mod.Version})
	emit(ModEvent{Scope: scope, Phase: InstallDepInstalled, FilesExtracted: filesExtracted})

	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.after_each", hooks.GetInstallAfterEach()); err != nil {
		msg := fmt.Sprintf("install.after_each hook failed for %s: %v", mod.ID, err)
		result.Warnings = append(result.Warnings, msg)
		return &WarningEvent{Scope: scope, Phase: InstallWarning, Message: msg}
	}
	return nil
}

// fileChecksum pairs a downloaded file's ID with its computed checksum, in
// download order - an ordered alternative to a map so
// deployPrimary's later SaveFileChecksum loop is deterministic (the
// pre-extraction CLI's own map-based fileChecksums had no ordering
// guarantee across multiple files, so this is a harmless, if anything more
// correct, deviation - see the task report).
type fileChecksum struct {
	fileID, checksum string
}

// appendChecksum records what downloadMod just computed for fileID, so the
// flow can persist it once the installed_mod_files row it belongs to exists
// (#372). A download that produced no checksum - a local/directory source
// has nothing to hash - simply contributes nothing.
func appendChecksum(checksums []fileChecksum, fileID string, res *DownloadModResult) []fileChecksum {
	if res == nil || res.Checksum == "" {
		return checksums
	}
	return append(checksums, fileChecksum{fileID: fileID, checksum: res.Checksum})
}

// recordFileChecksums persists every checksum a flow's download loop
// collected, giving update / deploy convergence / profile apply / profile
// switch / profile import the treatment `install` always had (#372): without
// it `installed_mod_files.checksum` stays NULL and `lmm verify` reports NO
// CHECKSUM for a file lmm downloaded seconds earlier.
//
// MUST be called AFTER the flow's own installed_mods write: the row has to
// exist, and a write that rewrites installed_mod_files (applyModUpdate,
// setModFileIDs, saveInstalledMod) would otherwise discard what was just
// saved.
//
// Never fatal - the files are installed and correct either way - so each
// failure comes back as a message the caller surfaces the way it surfaces
// its other diagnostics.
func (s *Service) recordFileChecksums(ctx context.Context, sourceID, modID, gameID, profileName string, checksums []fileChecksum) []string {
	var msgs []string
	for _, cs := range checksums {
		if err := s.saveFileChecksum(ctx, sourceID, modID, gameID, profileName, cs.fileID, cs.checksum); err != nil {
			msgs = append(msgs, fmt.Sprintf("failed to save checksum: %v", err))
		}
	}
	return msgs
}

// checksumFromCache computes a checksum for fileID's ALREADY-CACHED content
// when fillPrimaryCache's cache-first guard (2026-08-29 ruling) skips the
// download entirely (task-8 review, Important 2) - the warm-cache
// counterpart to downloadModToCache's own DownloadModResult.Checksum, so a
// cached install still has something for deployPrimary's SaveFileChecksum
// loop to save instead of leaving the row NO CHECKSUM until the next
// `verify --fix` re-ingests.
//
// A retained compile source (cache.RetainedSourceName - the validate+retain
// model, #210/#221) is hashed directly when present: it is an untouched copy
// of the ORIGINAL downloaded bytes, so this reproduces the exact value a
// fresh download would have computed. Everything else has no retained
// original to re-hash - a plain DeployExtract archive's cache entry holds
// only its EXTRACTED members, never the archive itself - so its checksum is
// computed from what IS on disk instead, via the same digestDirectoryMembers
// fold ingestLocalToCache's directory branch already uses for #164: a real,
// stable fingerprint of the cache's current content that a later read
// reproduces bit for bit, even though it cannot equal the archive-level hash
// a fresh download once produced. A fileID with no recorded members (a
// legacy pre-manifest entry) returns "" - honest emptiness, the same
// convention ingestLocalToCache's own empty-directory case uses.
//
// k names the entry, variant included (#614).
func checksumFromCache(gameCache *cache.Cache, k cache.Key, fileID string) (string, error) {
	retainedPath := gameCache.GetFilePath(k, cache.RetainedSourceName(fileID))
	if _, err := os.Stat(retainedPath); err == nil {
		return md5File(retainedPath)
	} else if !os.IsNotExist(err) {
		return "", err
	}

	manifests, err := gameCache.FileManifests(k)
	if err != nil {
		return "", err
	}
	members := manifests[fileID].Members
	if len(members) == 0 {
		return "", nil
	}
	return digestDirectoryMembers(gameCache.ModPath(k), members)
}

// primaryStage is the STRICT path's cache fill handed to its deploy half.
// The two halves are separate functions because the ruled Apply order
// (2026-08-29) puts install.before_all BETWEEN them: the cache fill and the
// conflict computation run first, so a REFUSED conflict costs no hook run,
// and the accept re-run finds the cache warm and pays for no download.
type primaryStage struct {
	// mod is plan.Mod's local, addressable copy carrying the #94 effective
	// version - the value the DB row, the profile ref and the cache key all
	// agree on. Distinct from plan.Mod, which a caller may re-inspect.
	mod domain.Mod
	// scope carries the download/checksum events; modScope the mod-lifecycle
	// ones. Both settled during the cache fill and replayed by the deploy.
	scope, modScope Scope
	// installer is bound to linkMethod - the SAME instance that computed the
	// conflict list, so the deploy cannot disagree with what was gated on.
	installer  *Installer
	linkMethod domain.LinkMethod
	// reinstallTxn is the same-version reinstall's staged cache, nil
	// otherwise. Its rollback is deferred by the CALLER now that its
	// lifetime spans both halves - see rollback.
	reinstallTxn *reinstallCacheTransaction
	// downloadedFileIDs is the selection actually recorded (every entry of
	// plan.Files, in order), and checksums the ones the fill computed - a
	// warm-cache fill recomputes none, exactly as the other cache-first
	// guards (#96/#138) already behave.
	downloadedFileIDs []string
	checksums         []fileChecksum
	// fomod is the FOMOD resolve outcome when the mod is an installer
	// (#614): its choices are recorded on the profile ref, and mod.Variant
	// is its variant. Nil otherwise.
	fomod *fomodResolved
}

// rollback restores the live cache when a reinstall transaction is still
// pending - every path that returns before deployPrimary commits it: the
// conflict refusal, a failing install.before_all, a deploy or save failure.
// A no-op once Commit (or the recovery path) has cleared it, and on the
// nil stage the BATCH path leaves behind.
func (st *primaryStage) rollback(ctx context.Context) {
	if st == nil || st.reinstallTxn == nil {
		return
	}
	// WithoutCancel: this cleanup fires precisely when the caller's ctx may
	// already be dead, and its restore must not be interrupted halfway
	// (review finding C1).
	_ = st.reinstallTxn.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // best-effort cleanup on an already-erroring path
}

// fillPrimaryCache is the first half of installing plan.Mod on the STRICT
// (no-dependencies) path: it downloads and extracts every selected file into
// the cache, then computes the conflict list and refuses with *ConflictError
// unless the caller has already accepted it. NOTHING it does mutates managed
// state - no hook, no deploy, no DB row, no profile ref - which is what makes
// a refusal free to re-run (Ruling 1, and the 2026-08-29 order ruling that
// moved it ahead of install.before_all).
//
// ONLY ever called from ApplyInstall's STRICT (no-deps) path - see
// ApplyInstall's doc comment - matching doInstall's own early return:
// whenever Dependencies was non-empty, pre-extraction doInstall delegated the
// WHOLE list, target included, to batchInstallMods instead
// (applyInstallBatchMod, in the BATCH path), and this machinery never ran at
// all for that mod (Fix wave 1 - see task-2-report.md's "Fix wave 1" entry -
// restored this; Task 2's original design incorrectly ran it unconditionally,
// primary included, even when Dependencies was non-empty).
//
// A non-nil stage is returned even alongside an error whenever a reinstall
// transaction was opened, so the caller's deferred rollback can still fire.
func (s *Service) fillPrimaryCache(ctx context.Context, game *domain.Game, plan *InstallPlan, linkMethod domain.LinkMethod, opts InstallOptions, result *InstallResult, emit func(Event)) (*primaryStage, error) {
	mod := plan.Mod // local, addressable copy - distinct from plan.Mod

	// #94: record what is actually being installed. plan.Files is the final
	// selection (the CLI --file/picker path overwrites it after PlanInstall),
	// and mod.Version keys the cache, the DB row, and the profile ref below.
	selectedFiles := make([]*domain.DownloadableFile, len(plan.Files))
	for i := range plan.Files {
		selectedFiles[i] = &plan.Files[i]
	}
	mod.Version = domain.EffectiveInstalledVersion(mod.Version, selectedFiles)

	// scope carries the download/checksum events; modScope carries the
	// mod-lifecycle events below. Both now carry the same full identity
	// (source + mod ID) - kept as separate values because they're read at
	// different points as selectedFiles/mod.Version settle.
	scope := Scope{Op: OpInstall, ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}}
	modScope := Scope{Op: OpInstall, ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}}

	st := &primaryStage{mod: mod, scope: scope, modScope: modScope, linkMethod: linkMethod}
	st.installer = s.newInstallerWithLinker(game, s.getLinker(linkMethod))
	downloadCache := s.GetGameCache(game)

	// #614: a FOMOD installer is installed with this run's answers, else
	// the profile's recorded choices; recorded (canonical) choices name the
	// entry a warm cache already holds (fomodVariant). Answers that are not
	// canonical - no config hash, say - name no entry, so they always
	// download, which is slower but never wrong.
	recorded := s.recordedRef(ctx, game.ID, plan.Profile, mod.SourceID, mod.ID)
	fx := s.fomodInputFor(ctx, game, plan.Profile, recorded, mod.SourceID, mod.ID, opts.Fomod)
	mod.ModType = statedType(recorded) // #607
	st.mod.ModType = mod.ModType       // st holds its own copy, made above
	// #615: a reconfigure asks about choices that fit, so the installer
	// must be read again - never skipped for a warm entry.
	fx.ask = opts.fomodReconfigure != "" && opts.fomodReconfigure == domain.ModKey(mod.SourceID, mod.ID) && !fx.answered
	if fx.ask {
		// #634: one file's installer of a mod with several, or every one.
		fx.askFile = opts.fomodReconfigureFile
	}
	// #689: a reset installation answers the installer as a first install does.
	opts.reset.answerFirst(&fx)
	// #634: the warm entry is the one these files' canonical order names.
	fx.fileIDs = plannedFileIDsOf(plan.Files)
	expectedVariant := fx.expectedVariant()

	// A same-version reinstall stages its download apart from the live
	// entry whatever tree it will resolve to: which variant it is is known
	// only after the download, and committing over a live deployed entry is
	// exactly what the transaction exists to avoid (#614 review).
	//
	// #639: only a reinstall of the same files replaces the live entry in
	// place. Another set of the version's files is another tree, which
	// lands in the entry fileSetEntry names for it (a variant of its own
	// while the live entry holds the old set), so nothing another row
	// deploys is overwritten.
	plannedFileIDs := make([]string, 0, len(plan.Files))
	for i := range plan.Files {
		plannedFileIDs = append(plannedFileIDs, plan.Files[i].ID)
	}
	if plan.Replaces != nil && plan.Replaces.Version == mod.Version &&
		s.reinstallsSameFiles(game, plan.Replaces, plannedFileIDs) {
		txn, txnErr := prepareReinstallCacheTransaction(ctx, s.GetGameCache(game), modCacheKey(game.ID, plan.Replaces.Mod), s.logger())
		if txnErr != nil {
			return st, fmt.Errorf("preparing reinstall cache: %w", txnErr)
		}
		st.reinstallTxn = txn
		downloadCache = txn.staged
		if s.reinstallTxnOpened != nil {
			s.reinstallTxnOpened(txn.key)
		}
	}

	// Resolve the source the plan names - the download still needs it -
	// and ask the GAME's adapter about compile capability for .pak gating
	// (#221). Since U2 (#412) the adapter is the only thing asked: the
	// source type-assertion that stood beside it is gone, so a .pak served
	// by any source compiles for a compiling game.
	// sourceByID: the install path, so a collection's admitted bundled
	// item (#623, lmm-collection, never registered) installs too.
	src, err := s.sourceByID(plan.SourceID)
	if err != nil {
		return st, fmt.Errorf("resolving source %q: %w", plan.SourceID, err)
	}
	mc, isMergeCompiler := s.optionalCompiler(game)

	// Cache-first guard (2026-08-29 ruling), the same one ApplyProfileSwitch
	// and ApplyProfileImport already use (#96/#138): HasFileIDs - the
	// per-file completion markers - never bare Exists (a version directory
	// can exist yet be only PARTIALLY populated by a run that broke off
	// mid-download) and never FileName (an extracted archive's cache entry
	// holds member names that match no DownloadableFile). It is the CACHE
	// that decides, not opts.AcceptConflicts: a refused conflict leaves a
	// complete entry behind, so the accept re-run reads warm and downloads
	// nothing. A same-version reinstall routes into the transaction's EMPTY
	// staged cache, so it never reads warm and always re-downloads.
	//
	// A LOCAL-serving source (a directory source) is deliberately never
	// skipped: its cache entry MIRRORS a directory on disk that can change
	// between runs, and the re-ingest is exactly what drops members the
	// source removed (#166). It also costs no network, so a cache-first
	// guard would save nothing there in the first place. Same predicate
	// downloadModToCache gates its own file:// ingest branch on.
	lfs, servesLocal := src.(source.LocalFileServer)
	servesLocalFiles := servesLocal && lfs.ServesLocalFiles()
	warmKey := modCacheKey(game.ID, mod)
	warmKey.Variant = expectedVariant
	warm := downloadCache.HasFileIDs(warmKey, plannedFileIDs)
	if st.reinstallTxn == nil {
		// #639: the entry these files are, which is never another set's.
		warmKey, warm = s.fileSetEntry(ctx, downloadCache, warmKey, plannedFileIDs, true)
	}
	cacheWarm := !servesLocalFiles && !fx.ask &&
		len(plannedFileIDs) > 0 && warm
	if cacheWarm && warmKey.Variant == "" && holdsFomodInstaller(downloadCache, warmKey) {
		// #614: a plain entry that still holds a FOMOD installer is a legacy
		// raw install's (another profile's, from before lmm ran installers):
		// not this install's tree. Download and resolve, which asks.
		cacheWarm = false
	}
	if cacheWarm && warmKey.Variant != "" {
		// The entry these choices (#614) or these files (#639) build is
		// cached: nothing to resolve.
		mod.Variant = warmKey.Variant
		if expectedVariant != "" {
			st.fomod = fx.warmResolved(warmKey.Variant)
		}
	}

	// compiledFiles accumulates every file this loop actually compiled (game
	// DeployCompile + a ".exmodz" file - the same condition
	// DownloadModToCache itself gates on), re-derived here rather than read
	// back from DownloadModToCache's result since this file already has
	// everything the condition needs. Drives the InstallCompiling
	// announcement below in place of the generic InstallExtracting one.
	// #221: convert-eligible .pak files are only included if the source
	// implements MergeCompiler, matching the ingest path's predicate.
	var compiledFiles []*domain.DownloadableFile
	filesTotal := len(plan.Files)
	if !cacheWarm {
		// #614: every file is acquired before any is committed
		// (downloadModFiles), so a mod whose installer is not its first file
		// still lands in one entry, the resolved variant's, committed
		// unseeded so it replaces whatever an earlier resolve left there.
		fileScope := func(i int) Scope {
			fs := scope
			fs.Index, fs.Total = i+1, filesTotal
			return fs
		}
		failedEmitted := false
		_, resolved, dlErr := s.downloadModFiles(ctx, downloadCache, plan.SourceID, game, &mod, selectedFiles, fx, modFileHooks{
			checkCtx: true,
			// #639: a reinstall's staged cache is empty; every other
			// install keeps out of another set's entry.
			fileSet: st.reinstallTxn == nil,
			before: func(i int, file *domain.DownloadableFile) {
				emit(StepEvent{Scope: fileScope(i), Phase: InstallDownloadStarted, File: file})
			},
			sink: func(i int, file *domain.DownloadableFile) EventSink {
				fs := fileScope(i)
				return func(e Event) {
					collectDownloadWarning(e, &result.Warnings)
					if forwardFetchStep(e, fs, emit) {
						return
					}
					d, ok := e.(DownloadEvent)
					if !ok {
						return
					}
					emit(DownloadEvent{
						Scope: fs, Phase: InstallDownloading, File: file,
						Percent: d.Percent, Downloaded: d.Downloaded, TotalBytes: d.TotalBytes,
					})
				}
			},
			after: func(i int, file *domain.DownloadableFile, checksum string, err error) {
				fs := fileScope(i)
				emit(StepEvent{Scope: fs, Phase: InstallDownloadDone, File: file})
				if err != nil {
					emit(ModEvent{Scope: fs, Phase: InstallDownloadFailed, Detail: fmt.Sprintf("download failed: %v", err)})
					failedEmitted = true
					return
				}
				if !opts.SkipVerify && checksum != "" {
					emit(StepEvent{Scope: fs, Phase: InstallChecksumComputed, File: file, Detail: checksum})
					st.checksums = append(st.checksums, fileChecksum{fileID: file.ID, checksum: checksum})
				}
			},
		})
		if dlErr != nil {
			if cerr := ctx.Err(); cerr != nil && errors.Is(dlErr, cerr) {
				return st, dlErr
			}
			if !failedEmitted {
				emit(ModEvent{Scope: scope, Phase: InstallDownloadFailed, Detail: fmt.Sprintf("download failed: %v", dlErr)})
			}
			if (errors.Is(dlErr, source.ErrManualDownload) || errors.Is(dlErr, source.ErrAccountRestricted)) && mod.PageURL() != "" {
				return st, &downloadFailedError{err: fmt.Errorf("download unavailable via API: %w", dlErr), cause: dlErr}
			}
			return st, &downloadFailedError{err: fmt.Errorf("download failed: %w", dlErr), cause: dlErr}
		}
		st.fomod = resolved
	}

	for i := range plan.Files {
		if err := ctx.Err(); err != nil {
			return st, err
		}
		file := &plan.Files[i]

		if cacheWarm && !opts.SkipVerify {
			// Ruling 2 (task-8 review, Important 2): the cache-first guard
			// skips the download for ANY install, not only the accept
			// re-run - so this is the only place left that can still save a
			// checksum for it. No InstallChecksumComputed event: emitting
			// one would print a "Checksum: ..." line the warm path never
			// printed before (Important 1's recorded exceptions aside, a
			// warm fill prints nothing at all - see the CHANGELOG's #303
			// bullet), and this is a silent DB-only repair of that gap, not
			// a new user-visible step.
			if checksum, csErr := checksumFromCache(downloadCache, modCacheKey(game.ID, mod), file.ID); csErr == nil && checksum != "" {
				st.checksums = append(st.checksums, fileChecksum{fileID: file.ID, checksum: checksum})
			}
		}

		st.downloadedFileIDs = append(st.downloadedFileIDs, file.ID)

		// Copilot round 1 (PR #222): compiledFiles collects BOTH kinds -
		// .exmodz files and convert-eligible raw files alike - so the
		// InstallCompiling/"Retaining ... for merge" messaging below (and
		// in cmd/lmm/install.go's InstallCompiling case) fires for a
		// convert-eligible raw pak exactly as it does for a native
		// .exmodz; len(compiledFiles) > 0 doesn't care which kind matched.
		// #221: gate raw files on MergeCompiler capability, matching the
		// ingest path's predicate. Native merge archives are still included
		// when only the GAME's compile source (not this file's own source)
		// recognizes them - isNativeMergeFile's fallback - because ingest
		// hard-errors on exactly that mismatch later (#256).
		if game.DeployMode == domain.DeployCompile && (s.isNativeMergeFile(game, mc, file.FileName) || (isMergeCompiler && isConvertEligibleArtifact(game, mc, file.FileName))) {
			compiledFiles = append(compiledFiles, file)
		}
	}

	// The count the frontend prints ("Files deployed: N") describes the
	// CACHE ENTRY, not the transfer - so it is read back ONCE, here, the
	// same way downloadModToCache's own extract branch counts it, for a warm
	// fill (which transferred nothing) and a cold one alike.
	//
	// task-8 review Minor 3 / unit P review Minor 6: the cold path used to
	// accumulate downloadResult.FilesExtracted per file instead, and on the
	// extract branch that value is ALREADY the whole entry's listing
	// (service.go's "Count extracted files") - so a 2-file mod reported
	// a + (a+b). files_deployed is a json-tagged contract field; both fills
	// now report the same, correct number.
	// #614: the entry the fill committed to - the resolved installer's
	// variant - is the one the conflict gate, the deploy, the row and the
	// ref all name. A same-version reinstall's transaction swaps exactly
	// the entry it snapshotted, so it cannot take a different tree.
	st.mod.Variant = mod.Variant
	if st.reinstallTxn != nil && mod.Variant != st.reinstallTxn.key.Variant {
		// The reinstall resolved to ANOTHER tree than the installed one: a
		// different entry, so nothing live is overwritten. Publish the
		// staged entry beside the old one and drop the transaction; the
		// deploy replaces the old tree with it and its cache entry goes as
		// any replaced entry does.
		live := s.GetGameCache(game)
		newKey := modCacheKey(game.ID, mod)
		// Built beside any entry of that variant already there and swapped
		// in, so a failed publish leaves it as it was (PublishMod).
		// #702: that entry may hold edits another profile made.
		notes, err := s.keepEditsOverwritten(ctx, game, st.installer, newKey, downloadCache.ModPath(newKey))
		for _, n := range notes {
			result.warnEdits(emit, modScope, n)
		}
		if err != nil {
			return st, err
		}
		if err := downloadCache.PublishMod(ctx, live, newKey); err != nil {
			return st, fmt.Errorf("publishing the reinstalled tree: %w", err)
		}
		if err := st.reinstallTxn.Rollback(context.WithoutCancel(ctx)); err != nil {
			s.logger().Debug("dropping the reinstall transaction", "err", err)
		}
		st.reinstallTxn = nil
		downloadCache = live
	}

	if files, lerr := downloadCache.ListFiles(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant}); lerr == nil {
		result.FilesDeployed += len(withoutCacheOnly(st.installer.adapter, game, files))
	}

	// A retained-for-merge file was never "extracted" - announce the step
	// by name instead of the generic message, which is actively misleading
	// here (#190 item 1). Only fires for files that actually go through
	// ingest's validate+retain branch, so every non-DeployCompile (or
	// non-exmodz) install keeps today's exact "Extracting to cache..." text
	// unchanged. #197: this no longer compiles a per-mod pak - the merge
	// happens later, batched across the whole profile, via
	// Service.syncMergedPak - so there is no compiled output filename left
	// to announce (Detail is unset).
	if len(compiledFiles) > 0 {
		for _, cf := range compiledFiles {
			emit(StepEvent{Scope: scope, Phase: InstallCompiling, File: cf})
		}
	} else {
		emit(StepEvent{Scope: modScope, Phase: InstallExtracting})
	}

	// The conflict gate sits at doInstall's ORIGINAL prompt position (C1
	// review finding): AFTER the primary is downloaded/extracted to cache,
	// BEFORE it is deployed - installer.GetConflicts can only see what's
	// actually in the cache at this point, so this is the earliest point a
	// fresh (never-before-cached) mod's conflicts can be detected at all.
	// Ruling 1: an unaccepted conflict is a typed error the frontend
	// answers by re-running with AcceptConflicts, never a callback. It now
	// also precedes install.before_all/before_each (2026-08-29), so the
	// refusal costs no hook run. See InstallOptions.AcceptConflicts' doc
	// comment for the exact gating and the refusal state this leaves behind.
	if !opts.Force && !opts.AcceptConflicts {
		if conflicts, err := st.installer.GetConflicts(ctx, game, &st.mod, plan.Profile); err == nil && len(conflicts) > 0 {
			return st, &ConflictError{Conflicts: conflicts}
		}
	}

	return st, nil
}

// deployPrimary is the second half of the STRICT path: doInstall's OWN
// single-mod mechanics from install.before_each onward (Force-gated
// before_each, Install-or-Replace incl. the reinstall-cache transaction for a
// same-version reinstall, SaveFileChecksum, --skip-verify). It runs only
// after fillPrimaryCache has filled the cache and cleared the conflict gate,
// and after ApplyInstall has run install.before_all - the ruled order. Returns
// the install.after_each warning event to defer (nil if none). A non-nil error
// is always fatal to ApplyInstall as a whole, matching doInstall's own early
// returns; the caller's deferred stage.rollback undoes the reinstall
// transaction on every such path.
func (s *Service) deployPrimary(ctx context.Context, game *domain.Game, plan *InstallPlan, st *primaryStage, pm *ProfileManager, opts InstallOptions, hooks *ResolvedHooks, runner *HookRunner, result *InstallResult, emit func(Event)) (*WarningEvent, error) {
	mod, scope, modScope := st.mod, st.scope, st.modScope
	installer := st.installer
	installer.editsSetAside = opts.reset != nil
	downloadedFileIDs := st.downloadedFileIDs
	var oldOnlyRecords []db.DeployedFileRecord
	if st.reinstallTxn != nil && !st.reinstallTxn.hasOriginal && plan.Replaces != nil {
		newFiles, err := deployableFiles(st.reinstallTxn.staged, installer.adapter, game, modCacheKey(game.ID, mod), mod.ModType)
		if err != nil {
			return nil, fmt.Errorf("resolving repaired files: %w", err)
		}
		newSet := make(map[domain.DeployPath]bool, len(newFiles))
		for _, file := range newFiles {
			newSet[file.path] = true
		}
		oldRecords, err := s.db.DeployedFileRecordsForMod(ctx, game.ID, plan.Profile, plan.Replaces.SourceID, plan.Replaces.ID)
		if err != nil {
			return nil, fmt.Errorf("reading old deployment: %w", err)
		}
		for _, rec := range oldRecords {
			if !newSet[rec.Path] {
				oldOnlyRecords = append(oldOnlyRecords, rec)
			}
		}
	}
	restoreOldOnlyRecords := func(ctx context.Context) error {
		var errs []error
		for _, rec := range oldOnlyRecords {
			if err := s.db.RecordDeployedFile(ctx, rec); err != nil {
				errs = append(errs, fmt.Errorf("restoring old deployment record %s: %w", rec.Path, err))
			}
		}
		return errors.Join(errs...)
	}

	hookCtx := hookContextFor(game)
	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = mod.ID, mod.Name, mod.Version
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.before_each", hooks.GetInstallBeforeEach()); err != nil {
		if !opts.Force {
			return nil, fmt.Errorf("install.before_each hook failed: %w", err)
		}
		msg := fmt.Sprintf("install.before_each hook failed (forced): %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(HookEvent{Scope: scope, Phase: InstallBeforeEachForced, Stage: "install.before_each", Detail: msg})
	}

	emit(StepEvent{Scope: modScope, Phase: InstallDeploying})

	if plan.Replaces != nil {
		// #689: a reset installation's leftovers go right before the old files
		// are replaced - after every refusal, so a refused install moves
		// nothing.
		if txn := st.reinstallTxn; txn != nil && opts.reset != nil {
			// #689 ruling: before the download replaces the live entry, a
			// deployed path's old and fresh cached copies, for the set-aside
			// to keep an edit made through a link.
			opts.reset.staged = func(p domain.DeployPath) (string, string) {
				live, staged := txn.live.ModPath(txn.key), txn.staged.ModPath(txn.key)
				old := cachedCopy(live, game, p)
				if old == "" {
					return "", ""
				}
				if fresh := cachedCopy(staged, game, p); fresh != "" {
					return old, fresh
				}
				return old, filepath.Join(staged, p.Rel) // not there: the mod no longer has it
			}
		}
		if err := opts.reset.setAsideNow(ctx); err != nil {
			return nil, err
		}
		if txn := st.reinstallTxn; txn != nil {
			// #702: the download is about to take the place of the cached
			// copies the user may have edited through lmm's links.
			notes, err := s.keepEditsOverwritten(ctx, game, installer, txn.key, txn.staged.ModPath(txn.key))
			for _, n := range notes {
				result.warnEdits(emit, modScope, n)
			}
			if err != nil {
				return nil, err
			}
			if err := txn.Activate(ctx); err != nil {
				return nil, fmt.Errorf("activating reinstall cache: %w", err)
			}
			if s.beforeInstallReplace != nil {
				s.beforeInstallReplace()
			}
		}
		var replaceErr error
		if st.reinstallTxn != nil {
			if st.reinstallTxn.hasOriginal {
				replaceErr = installer.ReplaceWithOldCache(ctx, game, st.reinstallTxn.snapshot, &plan.Replaces.Mod, &mod, plan.Profile)
			} else {
				replaceErr = installer.ReplaceWithMissingOldCache(ctx, game, st.reinstallTxn.snapshot, &plan.Replaces.Mod, &mod, plan.Profile)
			}
		} else {
			replaceErr = installer.Replace(ctx, game, &plan.Replaces.Mod, &mod, plan.Profile)
		}
		if replaceErr != nil {
			var recoveryErr error
			if st.reinstallTxn != nil {
				// recovery must not inherit the caller's cancellation (v2 Phase 1 Task 3 C1 class)
				rctx := context.WithoutCancel(ctx)
				if err := st.reinstallTxn.RestoreLive(rctx); err != nil {
					recoveryErr = errors.Join(recoveryErr, fmt.Errorf("restoring live cache: %w", err))
				}
				if err := installer.ReplaceWithCaches(rctx, game, st.reinstallTxn.snapshot, s.GetGameCache(game), &plan.Replaces.Mod, &plan.Replaces.Mod, plan.Profile); err != nil {
					recoveryErr = errors.Join(recoveryErr, fmt.Errorf("restoring deployment: %w", err))
				}
				recoveryErr = errors.Join(recoveryErr, restoreOldOnlyRecords(rctx))
			}
			return nil, fmt.Errorf("deployment failed: %w", errors.Join(replaceErr, recoveryErr))
		}
	} else if err := installer.Install(ctx, game, &mod, plan.Profile); err != nil {
		return nil, fmt.Errorf("deployment failed: %w", err)
	}

	installedMod := &domain.InstalledMod{
		Mod:          mod,
		ProfileName:  plan.Profile,
		UpdatePolicy: domain.UpdateNotify,
		Enabled:      true,
		Deployed:     true,
		LinkMethod:   st.linkMethod,
		FileIDs:      downloadedFileIDs,
	}
	installedMod.GameID = game.ID
	if (opts.fomodReconfigure != "" || opts.reinstall) && plan.Replaces != nil {
		// #615: a reconfigure changes the choices, not the version, so the
		// update before it stays the rollback target: the replaced row's
		// Previous* move forward rather than being dropped.
		installedMod.PreviousVersion = plan.Replaces.PreviousVersion
		installedMod.PreviousFileIDs = plan.Replaces.PreviousFileIDs
		installedMod.PreviousVariant = plan.Replaces.PreviousVariant
		installedMod.PreviousFomod = plan.Replaces.PreviousFomod
		installedMod.PreviousFomodFiles = plan.Replaces.PreviousFomodFiles
		installedMod.PreviousFomodOrder = plan.Replaces.PreviousFomodOrder
	}

	if s.beforeSaveInstalled != nil {
		s.beforeSaveInstalled()
	}
	if err := s.saveInstalledMod(ctx, installedMod); err != nil {
		// recovery must not inherit the caller's cancellation (v2 Phase 1 Task 3 C1 class)
		rctx := context.WithoutCancel(ctx)
		var recoveryErr error
		if plan.Replaces != nil {
			if st.reinstallTxn != nil {
				if err := st.reinstallTxn.RestoreLive(rctx); err != nil {
					recoveryErr = errors.Join(recoveryErr, fmt.Errorf("restoring live cache: %w", err))
				}
				if err := installer.ReplaceWithCaches(rctx, game, st.reinstallTxn.staged, s.GetGameCache(game), &mod, &plan.Replaces.Mod, plan.Profile); err != nil {
					recoveryErr = errors.Join(recoveryErr, fmt.Errorf("restoring deployment: %w", err))
				}
				recoveryErr = errors.Join(recoveryErr, restoreOldOnlyRecords(rctx))
			} else {
				if err := installer.Replace(rctx, game, &mod, &plan.Replaces.Mod, plan.Profile); err != nil {
					recoveryErr = errors.Join(recoveryErr, fmt.Errorf("restoring deployment: %w", err))
				}
			}
		} else {
			if err := installer.Uninstall(rctx, game, &mod, plan.Profile); err != nil {
				recoveryErr = errors.Join(recoveryErr, fmt.Errorf("removing failed deployment: %w", err))
			}
		}
		return nil, fmt.Errorf("failed to save mod: %w", errors.Join(err, recoveryErr))
	}
	// #689: the new install is in place; a failure after this keeps the
	// leftovers set aside.
	opts.reset.commit()
	if st.reinstallTxn != nil {
		if !st.reinstallTxn.hasOriginal {
			if err := installer.ReconcileMissingCacheDepartures(context.WithoutCancel(ctx), game, plan.Profile, oldOnlyRecords); err != nil {
				msg := fmt.Sprintf("Warning: could not finish old deployment cleanup: %v", err)
				result.Warnings = append(result.Warnings, msg)
				emit(WarningEvent{Scope: modScope, Phase: InstallWarning, Message: msg})
			}
		}
		if err := st.reinstallTxn.Commit(); err != nil {
			msg := fmt.Sprintf("Warning: could not finalize reinstall cache transaction: %v", err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: modScope, Phase: InstallNote, Detail: msg})
		}
		st.reinstallTxn = nil
	}

	for _, fc := range st.checksums {
		if err := s.saveFileChecksum(ctx, plan.SourceID, mod.ID, game.ID, plan.Profile, fc.fileID, fc.checksum); err != nil {
			msg := fmt.Sprintf("failed to save checksum for file %s: %v", fc.fileID, err)
			result.Warnings = append(result.Warnings, msg)
			emit(WarningEvent{Scope: modScope, Phase: InstallWarning, Message: msg})
		}
	}

	if err := ensureProfileExists(ctx, pm, game.ID, plan.Profile); err != nil {
		// NEW-6 (v2 Phase 3 Ruling 16 (B) review): a cancellation here means
		// the profile was never created, so the completeProfileWrite below
		// is doomed to fail (UpsertMod's LoadProfile finds nothing) - report
		// it now, ahead of that doomed write, rather than recording a Note
		// on a result this return is about to discard anyway.
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		msg := fmt.Sprintf("Warning: could not create profile: %v", err)
		result.ProfileWriteFailed = true
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: modScope, Phase: InstallNote, Detail: msg})
	}
	modRef := domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, FileIDs: downloadedFileIDs}
	fomodRec := fomodRecordOf(st.fomod)
	disowns := reconfigures(opts, modRef) || installEditsRef(s.recordedRef(ctx, game.ID, plan.Profile, mod.SourceID, mod.ID), modRef, fomodRec)
	// Ruling 16 (A): the DB row and the deployment are already in place, so
	// the profile ref that completes them is written even under a cancelled
	// ctx; the cancellation is then fatal to ApplyInstall as a whole.
	if err := completeProfileWrite(ctx, func(ctx context.Context) error {
		return pm.upsertModRef(ctx, game.ID, plan.Profile, modRef, fomodRec, disowns)
	}); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		msg := fmt.Sprintf("Warning: could not update profile: %v", err)
		result.ProfileWriteFailed = true
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: modScope, Phase: InstallNote, Detail: msg})
	}
	// #431 (fix round F4): the explicit install clears the document's off
	// marker - see the dependency loop's identical call for why.
	if msg := s.recordProfileDisabled(ctx, game.ID, plan.Profile, mod.SourceID, mod.ID, false); msg != "" {
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: modScope, Phase: InstallNote, Detail: msg})
	}

	if plan.Replaces != nil && (plan.Replaces.Version != mod.Version || plan.Replaces.Variant != mod.Variant) {
		// #445 gate 2, G2-2: not while another row still uses it.
		usedBy, kept, err := s.removeCacheEntry(ctx, game, plan.Profile, modCacheKey(game.ID, plan.Replaces.Mod))
		if kept != "" {
			result.warnEdits(emit, modScope, kept)
		}
		if err != nil {
			msg := fmt.Sprintf("Warning: could not clear old cache: %v", err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: modScope, Phase: InstallNote, Detail: msg})
		} else if len(usedBy) > 0 {
			msg := cacheKeptNote(plan.Replaces.SourceID, plan.Replaces.ID, plan.Replaces.Version, usedBy)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: modScope, Phase: InstallNote, Detail: msg})
		}
	}

	result.Installed = append(result.Installed, InstalledRef{SourceID: mod.SourceID, ModID: mod.ID, Name: mod.Name, Version: mod.Version})
	emit(ModEvent{Scope: modScope, Phase: InstallDone})

	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.after_each", hooks.GetInstallAfterEach()); err != nil {
		msg := fmt.Sprintf("install.after_each hook failed: %v", err)
		result.Warnings = append(result.Warnings, msg)
		return &WarningEvent{Scope: modScope, Phase: InstallWarning, Message: msg}, nil
	}
	return nil, nil
}

// plannedFileIDsOf is files' ids.
func plannedFileIDsOf(files []domain.DownloadableFile) []string {
	ids := make([]string, len(files))
	for i := range files {
		ids[i] = files[i].ID
	}
	return ids
}

// reconfigures reports whether opts is a FOMOD reconfigure of ref's mod
// (#615): the user re-answering its installer, which makes the entry
// theirs (#613: its from_collection marker is cleared in the same write).
func reconfigures(opts InstallOptions, ref domain.ModReference) bool {
	return opts.fomodReconfigure != "" && opts.fomodReconfigure == domain.ModKey(ref.SourceID, ref.ModID)
}

// installEditsRef reports whether an install writes ref differently from
// prev, the entry the profile records (#613 re-review, owner ruling):
// another version, another file set, or other installer answers - the
// user's edit, which clears from_collection. What prev leaves unsaid (no
// version, no files) is not a difference, and answers are compared by the
// steps, groups and options they pick, not by the installer hash an
// install adds to a curator's recording.
func installEditsRef(prev *domain.ModReference, ref domain.ModReference, rec fomodRecord) bool {
	if prev == nil {
		return false
	}
	if prev.Version != "" && prev.Version != ref.Version {
		return true
	}
	if len(prev.FileIDs) > 0 && !sameFileIDs(prev.FileIDs, ref.FileIDs) {
		return true
	}
	switch rec.op {
	case fomodSet:
		return !slices.Equal(fomodPickLines(prev.FomodRecord()), fomodPickLines(rec.rec))
	case fomodClear:
		return !prev.FomodRecord().IsZero()
	}
	return false
}

// fomodPickLines is r's picks as comparable lines, per file in file order
// for the per-file form.
func fomodPickLines(r domain.FomodRecord) []string {
	if !r.PerFile() {
		return installerChoiceLines(r.Choices)
	}
	ids := make([]string, 0, len(r.Files))
	for id := range r.Files {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []string
	for _, id := range ids {
		for _, line := range installerChoiceLines(r.Files[id]) {
			out = append(out, id+": "+line)
		}
	}
	return out
}
