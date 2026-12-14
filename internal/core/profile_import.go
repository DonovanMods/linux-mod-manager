package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
)

// --- ImportPlan/ApplyImport (Phase 6b Task 8) ---

// ImportPlan is the pure, displayable result of PlanImport: everything the
// pre-extraction CLI's pre-import preview (doProfileImport :416-478) needs to
// render before a caller decides whether/how to proceed (ApplyImport then
// actually executes one of these). Computed with zero side effects - it
// parses the given data and inspects existing DB/cache/profile state, but
// never writes anything.
type ImportPlan struct {
	// todoMode says the plan runs as a collection import's (or its
	// finish's), where a failure is the item's to-do (#660): a FOMOD
	// question's text then names the to-do, not a command to run again.
	todoMode bool `json:"-"`

	// Profile is the parsed-but-not-yet-saved profile (ProfileManager.
	// ParseProfile's result) - its Name/Mods drive both the CLI's preview
	// print and ApplyImport's own save step.
	Profile *domain.Profile `json:"profile,omitempty"`

	// Installed holds every profile mod already installed IN THE PROFILE
	// BEING IMPORTED INTO (a DB row exists for that profile) at the
	// profile's own version (or with no version recorded in the profile at
	// all) AND cached at that exact version - nothing to do for these.
	//
	// AlreadyCached holds mods installed under some OTHER saved profile of
	// the same game (the cross-profile scan below): the bytes are already
	// downloaded, but installed_mods is keyed by profile, so this profile
	// still needs its own row (#371). ApplyImport installs these from the
	// existing cache entry - no fetch, no download, no network at all - and
	// records the row and the profile ref exactly as a fresh install would.
	// An EXTERNAL row (a Steam Workshop item Steam itself installed) lands
	// here too: it has nothing to install, so its row is simply copied.
	//
	// NeedsRedownload holds mods that must be re-fetched: a DB row with no
	// matching cache entry (installed somewhere, cache gone), or - #138's
	// convergence case, mirroring PlanProfileSwitch's #96 drift case - a row
	// installed at a DIFFERENT version than the imported profile records,
	// scheduled for reinstall at the profile's version (downgrades
	// included). Missing holds mods with no DB row anywhere. All four
	// preserve profile.Mods' own order.
	//
	// Independently of which of those four a ref lands in, a row deployed at
	// another version is recorded in priorVersions so the apply Replaces it
	// (see below). Which rows are consulted depends on whether this profile
	// already has the mod: for a ref this profile has a row of its own for,
	// that row - and only that row; for a ref it does not, EVERY other
	// profile's row (liveOtherVersion). The gap between those two, named
	// rather than papered over (P1a re-review F3): a re-import into an
	// existing profile whose own row is not deployed does not consult the
	// other profiles, so a live deployment of another version elsewhere is
	// installed alongside rather than Replaced.
	//
	// The rule for a cross-profile drift entry, settled and implemented
	// (P1a review F7 - this doc comment used to claim the opposite of the
	// code): the deployed tree is GAME-GLOBAL, one directory shared by every
	// profile, so a live older deployment of the very mod being installed is
	// Replaced - its obsolete files removed - rather than installed
	// alongside. Leaving them would put two versions of one mod in the game
	// directory at once, which is the state Replace exists to prevent.
	//
	// Known consequence, not yet addressed: the OTHER profile's own
	// installed_mods row still reads deployed = true over files this import
	// removed, so `lmm verify` reports drift against a profile the user did
	// not touch. Converging that row is a separate change (it is the same
	// game-global-tree bookkeeping gap `profile switch` has), and reporting
	// drift is a strictly better failure than silently serving a mixed
	// deployment.
	Installed       []domain.ModReference `json:"installed"`
	AlreadyCached   []domain.ModReference `json:"already_cached"`
	NeedsRedownload []domain.ModReference `json:"needs_redownload"`
	Missing         []domain.ModReference `json:"missing"`

	// ReinstallReasons says, keyed by domain.ModKey, why a NeedsRedownload
	// entry reinstalls a mod the profile already has at that version:
	// ReinstallFilesChanged, for a document that pins another set of its
	// files (#639). Absent for every other entry. Additive; omitted when
	// empty.
	ReinstallReasons map[string]string `json:"reinstall_reasons,omitempty"`

	// Heals is each NeedsRedownload or Missing mod whose stored file ids
	// still mix main files of more than one version (#662): the import
	// installs one version's main files with every secondary file, and
	// records those ids on the reference. Read from the source at plan
	// time for the user's own references with more than one file; a
	// collection's are installed as the curator chose them, which the
	// collection's own notes say. Additive; absent when there are none.
	Heals []StoredFilesHeal `json:"heals,omitempty"`
	// HealsUnchecked counts the user references with several stored files
	// that the plan did not look up (#662: it looks up at most 25); one
	// among them that needs a heal is healed when the import reaches it,
	// with a warning. omitzero.
	HealsUnchecked int `json:"heals_unchecked,omitzero"`

	// WorkshopCollection describes the Steam Workshop collection this plan
	// was built from, when it was built from one
	// (Service.PlanWorkshopCollectionImport, #269 W2): what the collection
	// is, and what importing it means item by item. Nil - and absent from
	// the document - for every ordinary file import, which is what keeps
	// this addition byte-identical for every existing golden.
	WorkshopCollection *WorkshopCollection `json:"workshop_collection,omitempty"`

	// Collection describes the lmm collection document (version 1, #621)
	// this plan was built from (Service.PlanCollectionImport): the gate's
	// verdict, the matched game, the hooks, overrides and external items.
	// Nil - and absent - for a version-0 import, so every existing golden
	// is unchanged.
	Collection *CollectionImport `json:"collection,omitempty"`

	// Hooks lists every hook the imported document carries (#621): scripts
	// lmm runs, so ApplyImport saves them only with
	// ProfileImportOptions.WithHooks. RestrictedOverrides lists the
	// document's overrides that do not target a text config file, which
	// ApplyImport skips unless ProfileImportOptions.AllowAnyOverrides
	// (import_gates.go). Both apply to every document import, version 0
	// included, and both are absent when empty, so a document with neither
	// plans exactly as before.
	Hooks               []ImportHook         `json:"hooks,omitempty"`
	RestrictedOverrides []RestrictedOverride `json:"restricted_overrides,omitempty"`
	// TreeInputs lists the mods that install with an exact file list or
	// binary patches (#610), every patch with why it needs
	// --allow-any-overrides when it does: without it, Apply refuses an
	// import with one (ErrCodePatch). For every document import, version 0
	// included; absent when no mod has either.
	TreeInputs []ImportTreeInputs `json:"tree_inputs,omitempty"`
	// Overrides lists every override path the document carries, held back
	// or not, in path order (#621 review N1): a file the import writes into
	// the game directory is never one the user did not see. Absent when
	// the document has none.
	Overrides []string `json:"overrides,omitempty"`

	// Exists reports whether a profile with this name is already saved for
	// the game - purely informational (e.g. so a caller can warn before even
	// attempting the save); ApplyImport does not consult it, instead letting
	// ProfileManager.importDocument' own existence check (driven by
	// ProfileImportOptions.Force) produce the authoritative error.
	Exists bool `json:"exists"`

	// RecordedOnly is set when the profile being imported into is not, and
	// will not be, the game's active profile (#462): the game directory
	// holds the active profile's mods, so the import records the profile's
	// mods - its document, and an installed row per mod, downloading what
	// the cache lacks - and deploys nothing. The mods reach the game
	// directory when `lmm profile switch` makes the profile active.
	// ActiveProfile names the active profile then. An import that creates a
	// game's first profile makes it the active one, so it deploys.
	RecordedOnly  bool   `json:"recorded_only,omitzero"`
	ActiveProfile string `json:"active_profile,omitempty"`

	// data is the raw import bytes, preserved so ApplyImport can hand them
	// to ProfileManager.importDocument unchanged - PlanImport parses via
	// ParseProfile purely for preview, without persisting anything.
	data []byte

	// collectionState is what a collection import adds to the saved profile
	// beyond its version-0 document (#621): nil for every other plan.
	collectionState *collectionState
	// bundle is a collection container's bundled files (#623): what the
	// apply keeps for the lmm-collection source, and what it holds back.
	bundle *pendingBundle
	// patchSources names the patch uses a collection import brings itself
	// (#610), by "<sha256>|<admission key>" (broughtUses): their patches
	// kept in the store at plan, admitted for those targets at apply. Nil
	// for an import that brings none, whose patches must be ones the store
	// keeps and admits.
	patchSources map[string]bool
	// patchListed limits what --allow-any-overrides admits to the patches
	// a plan listed, by "<sha256>|<admission key>" (#610 re-review: a
	// collection update lists only the new version's); nil admits every
	// patch the document names.
	patchListed map[string]bool
	// autoUpdate names the mods (domain.ModKey) whose installed rows the
	// import writes with the auto update policy (#607: a source
	// collection's "latest" items) - in the same write as the row, inside
	// the import's mutation, so no other job and no cancellation can leave
	// one on notify.
	autoUpdate map[string]bool

	// archiveMD5 is the md5 a collection records for each item's file
	// (#609), by domain.ModKey then file id: the archive the item's
	// recorded FOMOD choices were made against, which a replay checks
	// first (fomodInput.fileMD5). Nil for any other import.
	archiveMD5 map[string]map[string]string
	// phases is a source collection's install phase per item (#609), by
	// domain.ModKey: acquire runs in phase order, and an item's FOMOD
	// file conditions see only earlier phases' mods (importFileStates).
	// Nil for any other import, which has no phases.
	phases map[string]int

	// storedFileIDs maps domain.ModKey keys (for NeedsRedownload's cache-miss
	// entries only) to that mod's DB-recorded FileIDs - preserving
	// doProfileImport's :541-552 rule: a redownload uses the INSTALLED row's
	// own FileIDs, never the imported profile YAML's ref.FileIDs (which may
	// be empty or stale, since the row may have been updated - or reinstalled
	// under a different FileIDs set - after that profile was last exported).
	// A #138 version-drift entry is deliberately absent here: the stored
	// FileIDs describe the WRONG (installed) version, while the imported
	// ref's own FileIDs (if any) describe the target one - the same rule
	// PlanProfileSwitch's drift case applies.
	storedFileIDs map[string][]string

	// cachedRows maps domain.ModKey keys (for AlreadyCached entries only) to
	// the installed row this profile's own row is built from - the row
	// belonging to whichever other profile already has the mod (#371).
	// ApplyImport needs the whole row: its Mod (name/version, so nothing has
	// to be fetched to write the row), its FileIDs, and - for an external
	// row - External/ExternalPath. Private, like storedFileIDs: pure
	// plan-to-apply plumbing no preview renders.
	cachedRows map[string]domain.InstalledMod

	// archiveGone holds the NeedsRedownload keys whose own row is an
	// imported archive's tree whose cache entry is gone (#644): no download
	// rebuilds it, so the apply fails each with ReasonArchiveTree.
	archiveGone map[string]bool

	// priorVersions maps domain.ModKey keys to the installed row being
	// converged AWAY from - the import twin of SwitchPlan.PriorVersions (see
	// its doc comment): ApplyImport needs it to know whether a LIVE
	// deployment of another version exists that must be replaced (removing
	// files the new version doesn't serve) rather than merely installed
	// over. Private, like storedFileIDs: pure plan-to-apply plumbing no
	// preview renders.
	//
	// It is keyed by what is ON DISK, not by which bucket the ref landed in
	// (#404): an AlreadyCached entry has a live older deployment in the way
	// exactly as often as a NeedsRedownload one does - the buckets differ
	// only in where that entry's own bytes come from. For an entry in THIS
	// profile it is that row; for a cross-profile one it is whichever of the
	// other profiles' rows is deployed at another version (liveOtherVersion),
	// which is a different question from the one pickImportRow answers and
	// so is asked separately.
	priorVersions map[string]domain.InstalledMod

	// snapshot is the installed-mod set (for Profile.Name, the profile being
	// imported into) this plan was computed against (Ruling 5): ApplyImport
	// re-derives it under beginOp and returns ErrStalePlan when it no longer
	// matches, so a plan a frontend held while something else changed that
	// profile's installed mods is refused rather than applied against a
	// world it never saw. Unexported and outside the wire contract on
	// purpose - see InstallPlan.snapshot's doc comment.
	snapshot installedSnapshot `json:"-"`

	// supplied and fillNames are a profile fill's (#608, profile_fill.go):
	// per mod key, the user's own archive for each pinned file id, which
	// acquire copies instead of downloading, and the collection's name for
	// the mod, which stands in when the source cannot describe it. Nil for
	// every import.
	supplied  map[string]map[string]suppliedArchive
	fillNames map[string]string
}

// PlanImport parses data (an exported profile) and categorizes its mods
// against game's current installed/cache state, without saving anything or
// touching the network - mirrors doProfileImport's preview step
// (:411-459) exactly.
//
// A document naming a collection's bundled item (source lmm-collection,
// #623) is refused: such an item comes in only with the `.lmmc` container
// that carries it (PlanCollectionImport), whose import decides whether it
// is admitted - a profile document must not bring in an item that import
// held back.
func (s *Service) PlanImport(ctx context.Context, game *domain.Game, data []byte) (*ImportPlan, error) {
	return s.planImport(ctx, game, data, nil)
}

// planImport is PlanImport; allowBundled says which bundled references
// (#623) the document may name - a container's own items, for its
// collection import (PlanCollectionImport), and the profile's own, for a
// collection update - and nil allows none. Any other is refused.
func (s *Service) planImport(ctx context.Context, game *domain.Game, data []byte, allowBundled func(domain.ModReference) bool) (*ImportPlan, error) {
	// #451 F3: a dry run must not promise what its own Apply refuses.
	if err := s.refuseUndeployable(ctx, game.ID); err != nil {
		return nil, err
	}
	pm := s.NewProfileManager()

	profile, err := pm.ParseProfile(data)
	if err != nil {
		return nil, fmt.Errorf("parsing profile: %w", err)
	}
	// #621: what no option lets through is refused before anything else.
	if err := checkImportedProfile(profile); err != nil {
		return nil, err
	}
	if err := refuseBundledRefs(profile.Mods, allowBundled); err != nil {
		return nil, err
	}

	_, existErr := pm.Get(ctx, game.ID, profile.Name)
	exists := existErr == nil

	live, recordedOnly, err := s.importScope(ctx, game.ID, profile.Name)
	if err != nil {
		return nil, err
	}

	// targetRows keeps each mod key's full installed row FOR THE PROFILE
	// BEING IMPORTED INTO (doProfileImport tracked only Version/FileIDs),
	// needed to (a) check the cache at the RIGHT version, (b) preserve the
	// redownload FileIDs rule above, and (c) record the prior row a #138
	// version-drift entry converges away from (priorVersions needs the whole
	// Mod for Installer.Replace).
	installedMods, _ := s.GetInstalledMods(ctx, game.ID, profile.Name)
	// Ruling 5: record the installed set this plan is being computed
	// against, so ApplyImport can refuse it once profile.Name's has moved on
	// - snapshotOf reuses installedMods rather than re-querying (see its own
	// doc comment).
	snapshot, err := s.snapshotOf(ctx, game.ID, installedMods)
	if err != nil {
		return nil, err
	}
	targetRows := make(map[string]domain.InstalledMod)
	for _, im := range installedMods {
		key := domain.ModKey(im.SourceID, im.ID)
		targetRows[key] = im
	}

	// Cross-profile scan (:428-438): a mod installed under some OTHER saved
	// profile has its bytes downloaded already - which answers "does this
	// need fetching", and NOT "does this profile have it" (#371):
	// installed_mods is keyed by profile, so such a row leaves the profile
	// being imported into with nothing at all. Kept separate from targetRows
	// for exactly that reason. Errors from List/GetInstalledMods are
	// ignored, matching doProfileImport exactly (a missing/unreadable
	// profile simply contributes nothing).
	//
	// EVERY other profile's row is collected, not just the first (P1a review
	// F1): pm.List is filename order, so keeping the first hit made the
	// answer to "is the version this document names already downloaded?"
	// depend on what the other profiles happen to be CALLED - an imported
	// build of mods you already own, held at a different version by an
	// earlier-sorting profile, fell into NeedsRedownload and, with the
	// source gone, back into #371's zero-row symptom. pickImportRow below
	// picks among the candidates by what they can answer, not by order.
	elsewhereRows := make(map[string][]domain.InstalledMod)
	allProfiles, _ := pm.List(ctx, game.ID)
	for _, p := range allProfiles {
		if p.Name == profile.Name {
			continue
		}
		mods, _ := s.GetInstalledMods(ctx, game.ID, p.Name)
		for _, im := range mods {
			key := domain.ModKey(im.SourceID, im.ID)
			if _, inTarget := targetRows[key]; inTarget {
				continue
			}
			elsewhereRows[key] = append(elsewhereRows[key], im)
		}
	}

	var installed, alreadyCached, needsRedownload, missing []domain.ModReference
	storedFileIDs := make(map[string][]string)
	archiveGone := make(map[string]bool)
	cachedRows := make(map[string]domain.InstalledMod) // #371 - see ImportPlan.cachedRows
	// pickedElsewhere records which candidate row answered for each
	// cross-profile mod, so the display stamping below describes the SAME
	// row the classification used rather than an arbitrary one.
	pickedElsewhere := make(map[string]domain.InstalledMod)
	var priorVersions map[string]domain.InstalledMod // #138 - see ImportPlan.priorVersions
	var reinstallReasons map[string]string           // #639 - see ImportPlan.ReinstallReasons
	gameCache := s.GetGameCache(game)
	// seen: a mod listed twice is decided by its first reference, as every
	// other flow decides it (firstRefs), and lands in one bucket at most.
	seen := make(map[string]bool, len(profile.Mods))
	for _, ref := range profile.Mods {
		key := domain.ModKey(ref.SourceID, ref.ModID)
		if seen[key] {
			continue
		}
		seen[key] = true

		if ref.Disabled {
			// #431: the document says this mod belongs to the profile but
			// is switched off. It keeps its place and its pinned version in
			// the imported document (importDocument writes the document
			// verbatim), and it reaches none of the four buckets below, so
			// the import neither fetches nor deploys a mod the profile says
			// is off. Enabling it later is what fetches it.
			continue
		}

		if im, inTarget := targetRows[key]; inTarget {
			switch {
			case im.External:
				// #269: an EXTERNAL row is a Steam Workshop item Steam
				// itself installed. There is no cache entry to look for and
				// nothing to re-download - it is simply present - and its
				// Version is a content id that would send the #138 drift
				// branch below into a reinstall lmm has no way to perform.
				// "Already installed" is the whole truth about it.
				installed = append(installed, ref)
			case (ref.Version != "" && im.Version != ref.Version) || fomodDrift(ref, &im) || fileSetDrift(ref, &im):
				// #138 convergence (and #614's FOMOD choices drift), mirroring PlanProfileSwitch's #96 drift
				// case: the imported profile names a different version than
				// the installed row - reinstall at the profile's version
				// (downgrades included). ref is passed as-is: its own
				// FileIDs (if any) describe the TARGET version; the
				// installed row's describe the wrong one (so no
				// storedFileIDs entry). The installed row itself is recorded
				// in priorVersions so ApplyImport's install loop can Replace
				// a live older deployment instead of installing over it.
				needsRedownload = append(needsRedownload, ref)
				if priorVersions == nil {
					priorVersions = make(map[string]domain.InstalledMod)
				}
				priorVersions[key] = im
				// #639: a file-set drift at the same version says why.
				if why := reinstallReason(ref, &im); why != "" {
					if reinstallReasons == nil {
						reinstallReasons = make(map[string]string)
					}
					reinstallReasons[key] = why
				}
			case gameCache.Exists(cache.Key{GameID: game.ID, SourceID: ref.SourceID, ModID: ref.ModID, Version: im.Version, Variant: im.Variant}):
				// Bare Exists, deliberately, where the cross-profile branch
				// below reads HasFileIDs (P1a re-review N5): the two ask
				// different questions of the cache. There, the answer
				// decides whether ApplyImport DEPLOYS from the entry, so a
				// half-populated one must not qualify. Here it only
				// separates "already installed in this very profile, with
				// its bytes still around" from a redownload - the entry
				// lands in Installed, which the apply skips entirely, and
				// tightening it would schedule a fetch for a mod that is
				// already installed and deployed.
				installed = append(installed, ref)
			default:
				needsRedownload = append(needsRedownload, ref)
				storedFileIDs[key] = im.FileIDs
				if isArchiveVariant(im.Variant) {
					// #644: an imported archive's tree; no download is it.
					archiveGone[key] = true
				}
			}
			continue
		}

		candidates := elsewhereRows[key]
		// The cross-profile branch asks the SAME question ApplyImport's own
		// install loop asks (:501) and must therefore ask it the same way
		// (P1a review F6): HasFileIDs, not bare Exists, because a version
		// directory can exist yet be only PARTIALLY populated by a
		// broken-off download run. Classified on Exists, such an entry
		// reached importCachedMod, which deployed whatever was on disk and
		// wrote a row claiming the whole FileIDs set and deployed = true.
		cached := func(row domain.InstalledMod) bool {
			return gameCache.HasFileIDs(cache.Key{GameID: game.ID, SourceID: ref.SourceID, ModID: ref.ModID, Version: row.Version, Variant: row.Variant}, row.FileIDs)
		}
		im := pickImportRow(candidates, ref, cached)
		if len(candidates) > 0 {
			pickedElsewhere[key] = im
		}

		// The SECOND question, asked of every candidate rather than of the
		// pick (#404, P1a re-review N1/N5). "Where do I get the bytes?" and
		// "is a live deployment of another version in the way?" are
		// different questions about the same rows, and answering both from
		// one pick loses the second whenever they disagree: a profile
		// holding this document's own version with no cache entry outscores
		// a DEPLOYED row at another version, so the entry fell into
		// NeedsRedownload with no prior recorded, installer.Install ran
		// instead of installer.Replace, and the obsolete files stayed -
		// two versions of one mod in a game-global tree, the exact state
		// Replace exists to prevent. Recorded for every bucket below, since
		// a live older deployment is in the way whether this profile's
		// bytes come from the cache (AlreadyCached) or from a fetch
		// (NeedsRedownload).
		if prior, ok := liveOtherVersion(candidates, ref); ok {
			if priorVersions == nil {
				priorVersions = make(map[string]domain.InstalledMod)
			}
			priorVersions[key] = prior
		}

		switch {
		case len(candidates) == 0:
			missing = append(missing, ref)
		case im.External:
			// #371/#269: nothing to fetch and nothing to deploy - this
			// profile needs the same tracking row, copied.
			alreadyCached = append(alreadyCached, ref)
			cachedRows[key] = im
		case ref.Version != "" && im.Version != ref.Version:
			// The other profile holds a DIFFERENT version, so this
			// profile's own version still has to be fetched - #138's
			// convergence. Any live older deployment to converge away from
			// was recorded above, by the candidate scan rather than by this
			// row: the pick is about bytes, not about what is on disk.
			needsRedownload = append(needsRedownload, ref)
		case fileSetDrift(ref, &im):
			// #639: the other profile holds this version from another set
			// of its files, so this profile's own set is fetched, as
			// another version would be.
			needsRedownload = append(needsRedownload, ref)
		case isArchiveVariant(im.Variant):
			// #644: the other profile's row is an archive it imported -
			// its own custom build, never this profile's: fetched from
			// the source, as a mod no profile caches would be.
			needsRedownload = append(needsRedownload, ref)
		case cached(im):
			// #371: the bytes are here - install this profile's own row
			// from the cache entry rather than calling it "installed" and
			// writing nothing.
			alreadyCached = append(alreadyCached, ref)
			cachedRows[key] = im
		default:
			needsRedownload = append(needsRedownload, ref)
			storedFileIDs[key] = im.FileIDs
		}
	}

	// #365: stamp the display facts every bucket's renderer needs, so no
	// surface has to print a Workshop content id where a version goes.
	displayRows := make(map[string]domain.InstalledMod, len(targetRows)+len(pickedElsewhere))
	for k, im := range pickedElsewhere {
		displayRows[k] = im
	}
	for k, im := range targetRows {
		displayRows[k] = im
	}
	s.stampRefDisplay(installed, displayRows)
	s.stampRefDisplay(alreadyCached, displayRows)
	s.stampRefDisplay(needsRedownload, displayRows)
	s.stampRefDisplay(missing, displayRows)
	s.stampRefDisplay(profile.Mods, displayRows)

	// #662: the user's own references this import replays, with the ids
	// it replays - a collection's are the curator's, never healed.
	var replayed []domain.ModReference
	for _, ref := range slices.Concat(needsRedownload, missing) {
		if ref.FromCollection {
			continue
		}
		if ids, ok := storedFileIDs[domain.ModKey(ref.SourceID, ref.ModID)]; ok {
			ref.FileIDs = ids
		}
		replayed = append(replayed, ref)
	}
	heals, unchecked := s.previewStoredFiles(ctx, game, replayed)

	return &ImportPlan{
		Heals:               heals,
		HealsUnchecked:      unchecked,
		Hooks:               listHooks(profile.Hooks, profile.HooksExplicit),
		RestrictedOverrides: restrictedOverrides(profile),
		TreeInputs:          s.importTreeInputs(game, profile.Mods, nil),
		Overrides:           overridePaths(profile),
		Profile:             profile,
		Installed:           installed,
		AlreadyCached:       alreadyCached,
		NeedsRedownload:     needsRedownload,
		Missing:             missing,
		ReinstallReasons:    reinstallReasons,
		Exists:              exists,
		RecordedOnly:        recordedOnly,
		ActiveProfile:       live,
		data:                data,
		storedFileIDs:       storedFileIDs,
		archiveGone:         archiveGone,
		cachedRows:          cachedRows,
		priorVersions:       priorVersions,
		snapshot:            snapshot,
	}, nil
}

// importScope is whether an import into profileName deploys (#462): it
// does when profileName is the game's active profile, or will be - the
// game has no profile file yet, so the import creates its first, active
// one (createsFirstProfile). Otherwise recordedOnly is set and live names
// the active profile. A game whose active profile cannot be told is
// ErrActiveProfileUnknown.
func (s *Service) importScope(ctx context.Context, gameID, profileName string) (live string, recordedOnly bool, err error) {
	first, _, err := s.createsFirstProfile(ctx, gameID, profileName)
	if err != nil || first {
		return "", false, err
	}
	live, recordedOnly, err = s.profileScope(ctx, gameID, profileName)
	if err != nil || !recordedOnly {
		return "", false, err
	}
	return live, true, nil
}

// pickImportRow chooses which of a mod's rows from the OTHER saved profiles
// answers PlanImport's cross-profile question: "is what this document names
// already downloaded, or does this import have to fetch it?" (P1a review F1).
//
// The scan used to keep whichever row came first in profile-FILENAME order,
// which made the answer depend on what the other profiles were called: a
// profile holding an older version of the same mod, sorting before the one
// holding the version the document names, sent the ref to NeedsRedownload
// over bytes that were sitting in the cache - and with a delisted or offline
// source, straight back to #371's zero-row symptom.
//
// So the pick is by what a row can ANSWER, best first:
//
//  1. an EXTERNAL row - there is nothing to fetch or deploy for it in any
//     profile, so no other candidate can beat it;
//  2. a row at the version this document names, whose cache entry is
//     complete - the AlreadyCached bucket, the whole point of the scan;
//  3. a row at that version with no usable cache entry - a redownload that
//     can at least reuse the row's own FileIDs;
//  4. a DEPLOYED row at some other version - the #138 drift case, whose
//     live deployment the install has to Replace rather than install over;
//  5. anything else.
//
// A ref with no version at all matches every row's version (the drift branch
// cannot fire for it), so it simply prefers a cached row. Ties keep scan
// order, which is itself deterministic - among equally-scoring rows the
// classification is identical, so nothing observable depends on the choice.
//
// cached reports whether row's cache entry is complete; it is a parameter
// rather than a cache lookup here so the rule stays a pure function of the
// rows.
func pickImportRow(rows []domain.InstalledMod, ref domain.ModReference, cached func(domain.InstalledMod) bool) domain.InstalledMod {
	best := domain.InstalledMod{}
	bestScore := -1
	for _, row := range rows {
		// #614: a row of another tree (other FOMOD choices) is not the
		// one the reference names.
		// #639: nor is a row of another set of the version's files.
		// #644: nor is another profile's imported archive, which is never
		// borrowed (cachedRowElsewhere, PlanImport).
		versionMatches := (ref.Version == "" || row.Version == ref.Version) && rowFitsRef(&row, &ref) && !fileSetDrift(ref, &row) && !isArchiveVariant(row.Variant)
		score := 0
		switch {
		case row.External:
			score = 4
		case versionMatches && cached(row):
			score = 3
		case versionMatches:
			score = 2
		case row.Deployed:
			score = 1
		}
		if score > bestScore {
			best, bestScore = row, score
		}
	}
	return best
}

// liveOtherVersion answers PlanImport's OTHER question about a mod's rows in
// the other saved profiles - "is a live deployment of a DIFFERENT version in
// the way?" - which is not the question pickImportRow answers and must not be
// derived from its answer (#404).
//
// The deployed tree is game-global: one directory every profile shares. So a
// row that is deployed at a version this document does not name describes
// files that are on disk right now and that the version being installed will
// not serve. ApplyImport hands it to installer.Replace, which removes them;
// without it installer.Install deploys the new version alongside the old one
// and the game reads two versions of one mod at once.
//
// The rules, and why:
//
//   - a ref with no version at all names no version to drift FROM, so
//     nothing here is "another" version and nothing is replaced;
//   - an EXTERNAL row is Steam's own item, whose files lmm did not deploy
//     and must never remove;
//   - first match wins. In a consistent world there is at most one live
//     deployment of a mod to find; two rows deployed at two different
//     versions is already the mixed state this exists to resolve, and
//     resolving one of them is strictly better than resolving neither.
//
// Whether the prior's own cache entry still exists is deliberately NOT asked
// here: Replace needs it to read what to remove, so ApplyImport re-checks it
// at the moment it acts and falls back to a bare Install (see its install
// loop and importCachedMod).
func liveOtherVersion(rows []domain.InstalledMod, ref domain.ModReference) (domain.InstalledMod, bool) {
	if ref.Version == "" {
		return domain.InstalledMod{}, false
	}
	for _, row := range rows {
		if row.Deployed && !row.External && (row.Version != ref.Version || fileSetDrift(ref, &row)) {
			return row, true
		}
	}
	return domain.InstalledMod{}, false
}

// ProfileImportOptions configures ApplyImport.
type ProfileImportOptions struct {
	// Force mirrors doProfileImport's --force: passed straight through to
	// ProfileManager.importDocument, allowing the save to overwrite an
	// already-saved profile of the same name instead of failing.
	Force bool
	// NoInstall mirrors --no-install: a hard override that skips the install
	// loop even when Install is set, counting every pending mod in
	// ProfileImportResult.Skipped instead.
	NoInstall bool

	// Install is the caller's decision to actually download and install the
	// plan's pending mods ([NeedsRedownload..., Missing...]). v2 Phase 3
	// Ruling 1: the decision is fully derivable from the plan
	// (ImportPlan.NeedsRedownload/Missing) BEFORE Apply runs, so it is an
	// option the frontend sets rather than a callback core reaches back
	// through - the CLI asks "Download and install mods? [Y/n]" before
	// calling ApplyImport.
	//
	// Left false, the profile is still saved and every pending mod is
	// counted in Skipped - the same outcome a declined prompt produced.
	Install bool

	// RecordTodos is a collection import's mode (#660, owner ruling
	// 2026-11-15, replacing C2's all-or-nothing): no acquire failure
	// blocks - an installer's question included - so every item that can
	// be installed is, and each item that failed stays in the profile with
	// a to-do record (domain.ModReference.Todo) saying why and what
	// resolves it. The result lists them (Todos). An ordinary import
	// leaves it false: a question still refuses the import with nothing
	// written, and a failed mod is only counted.
	RecordTodos bool
	// heldTodos are the to-dos of the items a collection flow held back
	// from the apply, saved with the profile (importAdjust.todos).
	heldTodos map[string]*domain.CollectionTodo

	// Fomod answers FOMOD installer questions (#614), keyed by
	// domain.ModKey, as InstallOptions.Fomod does. A mod with no entry
	// installs with the choices its imported reference records. An import
	// with an unanswered installer refuses with *FomodChoicesRequiredError
	// (the result's FomodChoicesRequired), nothing written.
	Fomod map[string]domain.FomodChoices

	// WithHooks saves the imported document's hooks (#621): `--with-hooks`.
	// Without it the profile is saved without them, and the result says so
	// (HooksWithheld). Every document import, version 0 included: a hook is
	// a script lmm runs, and the older format must not be a way around
	// the choice (owner ruling, 2026-11-12).
	WithHooks bool

	// AllowAnyOverrides saves every override the imported document carries
	// (#621): `--allow-any-overrides`. Without it, an override that does not
	// target a text config file (ImportPlan.RestrictedOverrides) is
	// skipped, and the result lists it (OverridesSkipped).
	AllowAnyOverrides bool

	// Switch makes the imported profile the game's active one once the
	// import finishes (#666): `--switch`, and the web UI's "Switch to this
	// profile when the import finishes". It matters only for an import that
	// is recorded-only (ImportPlan.RecordedOnly): the switch is `lmm
	// profile switch`'s own Plan/Apply, run after the import, so the active
	// profile's deployed files come down and the imported profile deploys.
	// A switch that fails never undoes the import: the result's Switch
	// reports it beside the import's own outcome, and the import's error is
	// the import's alone. An import that refused, or stopped on an error
	// other than *ProfileImportIncompleteError, does not switch; one that
	// left mods failed or a collection's items to do does (#660).
	Switch bool
}

// ImportSwitch is what ProfileImportOptions.Switch did (#666): the switch
// to the imported profile, run once the import finished.
//
// Switched says the imported profile is now the active one: true for a
// switch that ran to the end, and for one that made the profile active
// with some mods it could not install or deploy (Result.Failed, Error).
// Error is the switch's own failure, as text, when it had one; the
// import's result stands either way. From is the profile switched away
// from. Unresolved is the imported collection's items left to do, which the
// switch leaves out with the warning `lmm profile switch` gives (#660);
// Warnings are the switch plan's own. Result is the switch's result, absent
// when the switch never ran (its plan failed).
type ImportSwitch struct {
	From       string                `json:"from,omitempty"`
	To         string                `json:"to"`
	Switched   bool                  `json:"switched"`
	Error      string                `json:"error,omitempty"`
	Unresolved *CollectionIncomplete `json:"unresolved,omitempty"`
	Warnings   []string              `json:"warnings,omitempty"`
	Result     *SwitchResult         `json:"result,omitempty"`
}

// ProfileImportResult reports the outcome of ApplyImport. As with every other
// flow's result type, every field is always recorded - there is no
// verbosity concept in core.
//
//   - Notes holds the install loop's sole --verbose-gated diagnostic (a
//     failed UpsertMod), matching ApplyProfileSwitch's SwitchInstallNote
//     convention; a caller wanting byte-identical pre-extraction output
//     should print each entry to stdout ONLY under --verbose, e.g.
//     `fmt.Printf("    %s\n", n)` (4-space indent).
//   - Warnings holds one "source:mod: reason" entry per failed mod (#131),
//     appended at the same point Failed is bumped - so an outcome-driven
//     caller keeps the reason and any remediation hint it carries
//     (e.g. #95's stored-files-gone message) after the live progress
//     line is gone.
//   - Failures is the same information STRUCTURED (#308): one ItemFailure
//     per failed mod, appended at that same point, so a `--json` consumer
//     does not have to parse the "source:mod: reason" string back apart.
//     Warnings stays for compatibility and for callers that just want a
//     line to print.
//
// Every Notes entry is ALSO reported via the event stream at the exact
// point it is appended (ImportNote - see its DeployPhase doc comment), with
// Detail equal to the slice entry verbatim; likewise every Warnings entry
// has a corresponding ImportModFailed event with Detail equal to the bare
// reason - a live-printing caller (the CLI) must NOT batch-print Warnings
// afterward or it would double-report every failure.
//
// On error (a failed save), the returned result carries any diagnostics
// accumulated before the failure (none, today, since the save is the very
// first step) - callers should surface it alongside the error.
type ProfileImportResult struct {
	ProfileName string   `json:"profile_name"`
	Installed   int      `json:"installed"`
	Failed      int      `json:"failed"`
	Skipped     int      `json:"skipped"`
	Warnings    []string `json:"warnings,omitempty"`
	Notes       []string `json:"notes,omitempty"`
	// Failures carries one entry per failed mod, in the order they failed,
	// with Reason equal to that mod's ImportModFailed event Detail verbatim
	// (#308). omitempty: a clean import carries no key.
	Failures []ItemFailure `json:"failures,omitempty"`

	// RecordedOnly and ActiveProfile echo ImportPlan's (#462): the import
	// deployed nothing, and Recorded - not Installed - counts the mods it
	// recorded in the profile, each with an installed row that is not
	// deployed.
	RecordedOnly  bool   `json:"recorded_only,omitzero"`
	ActiveProfile string `json:"active_profile,omitempty"`
	Recorded      int    `json:"recorded,omitzero"`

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

	// HooksWithheld counts the hooks the imported document carried that
	// the import did not save (#621): no --with-hooks, or a collection
	// from a URL. OverridesSkipped lists the overrides it skipped because
	// they do not target a text config file and --allow-any-overrides was
	// not given. Both are absent when nothing was held back, so every
	// other result is unchanged.
	HooksWithheld    int                  `json:"hooks_withheld,omitzero"`
	OverridesSkipped []RestrictedOverride `json:"overrides_skipped,omitempty"`
	// BundledSkipped names the collection's bundled items (#623) the
	// import left out because they hold code - native code, a system
	// script or a loader configuration - and --allow-any-overrides was not
	// given. Absent when none was, so every other result is unchanged.
	BundledSkipped []string `json:"bundled_skipped,omitempty"`

	// Todos are a collection import's items left to do (#660): every item
	// the profile lists that is not installed, each with why and the one
	// action that resolves it - "Finish collection". Total counts the
	// items the profile lists, so "imported Total-len(Todos) of Total".
	// Both are absent for an ordinary import, and Todos for a collection
	// import that installed everything.
	Todos []CollectionTodoItem `json:"todos,omitempty"`
	Total int                  `json:"total,omitzero"`
	// ReusedDownloads counts the archives an earlier attempt downloaded
	// and kept that this run installed from rather than downloading again
	// (#660; retained_download.go). Absent when none.
	ReusedDownloads int `json:"reused_downloads,omitzero"`

	// Switch is the switch to the imported profile that
	// ProfileImportOptions.Switch asked for (#666), once the import
	// finished. Absent when none was asked for, and when there was nothing
	// to switch: the import went into the active profile, or did not finish.
	Switch *ImportSwitch `json:"switch,omitempty"`

	// todoRecords are the to-dos this run's failures record, by
	// domain.ModKey, for the collection flow to write with its own
	// (recordCollectionTodos).
	todoRecords map[string]*domain.CollectionTodo
}

// ApplyImport executes a plan produced by PlanImport. With nothing to
// download (or NoInstall set, or opts.Install false) it saves the profile
// (ProfileManager.importDocument) and stops. Otherwise it runs the
// acquire/decide/commit engine (acquire_engine.go, #602): every
// AlreadyCached/NeedsRedownload/Missing mod, in that order, is resolved and
// downloaded first, with nothing written; then the profile is saved and each
// mod is committed - cache, deployment, DB row, profile ref. A fully-cached
// target version (by per-file completion marker) deploys from cache without
// redownloading, and a version-drift entry with a live prior deployment is
// Replaced rather than installed over (#138). sink may be nil.
//
// A mod that fails on its own (a download error) is counted and the rest
// continue, as before; the result is then a *ProfileImportIncompleteError.
// A refusal the user answers before re-running (a mod loader the game does
// not declare) stops the whole import with NOTHING written, the profile
// included: the same error, its Result marked Refused, every mod listed with
// its refusal code, and the downloads kept so the re-run fetches nothing
// again. opts.AllOrNothing makes every acquire failure refuse that way, and
// returns the bare *AcquireRefusedError.
//
// plan is executed EXACTLY as given - like PlanProfileSwitch/ApplyProfileSwitch,
// this method never re-plans or re-validates it against current state (see
// that pair's own doc comments for why a speculative plan is cheap enough to
// simply discard and recompute instead, for a caller that wants to guard
// against drift).
//
// opts.Switch then switches to the imported profile (#666;
// switchToImported), after the import's own mutation has ended.
func (s *Service) ApplyImport(ctx context.Context, game *domain.Game, plan *ImportPlan, opts ProfileImportOptions, sink EventSink) (*ProfileImportResult, error) {
	result, err := s.applyImportOp(ctx, game, plan, opts, sink)
	if opts.Switch {
		s.switchToImported(ctx, game, result, err, importInstalls(plan, opts), sink)
	}
	return result, err
}

// importInstalls reports whether an import of plan with opts installs what
// it records: nothing is pending, or Install is set and NoInstall is not.
// A switch to the imported profile (#666) runs only then - switching
// installs every mod the profile lists, which an import told to install
// none of them must not do behind the user's back.
func importInstalls(plan *ImportPlan, opts ProfileImportOptions) bool {
	pending := len(plan.AlreadyCached) + len(plan.NeedsRedownload) + len(plan.Missing)
	return !opts.NoInstall && (opts.Install || pending == 0)
}

// applyImportOp is ApplyImport without its switch: the import, under its
// own mutation slot. ApplyCollectionImport runs it, and switches once its
// collection's to-dos are recorded.
func (s *Service) applyImportOp(ctx context.Context, game *domain.Game, plan *ImportPlan, opts ProfileImportOptions, sink EventSink) (*ProfileImportResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &ProfileImportResult{}, err
	}
	defer release()
	return s.applyImportHeld(ctx, game, plan, opts, sink)
}

// switchToImported is ProfileImportOptions.Switch (#666): once an import
// that ended with result and err has finished, it switches the game to the
// imported profile through PlanProfileSwitch/ApplyProfileSwitch - exactly
// `lmm profile switch`, under its own mutation slot - and records what
// happened on result.Switch. Nothing it does changes result's import
// fields or err: a failed switch leaves the import as it was.
//
// It switches only an import that saved its profile recorded-only (one
// into the active profile, or a game's first, deployed already), and that
// finished: cleanly, or with mods failed or a collection's items left to
// do (*ProfileImportIncompleteError, #660). Not a refused import, one that
// stopped on another error, or a cancelled one. An import that left its
// mods pending (installed false: importInstalls) is not switched either -
// the switch would install them - and result.Switch says so.
func (s *Service) switchToImported(ctx context.Context, game *domain.Game, result *ProfileImportResult, err error, installed bool, sink EventSink) {
	if result == nil || result.ProfileName == "" || result.Refused || !result.RecordedOnly || ctx.Err() != nil {
		return
	}
	if err != nil && !errors.As(err, new(*ProfileImportIncompleteError)) {
		return
	}
	sw := &ImportSwitch{To: result.ProfileName}
	result.Switch = sw
	if !installed {
		sw.Error = ErrImportSwitchUninstalled.Error()
		return
	}
	if sink != nil {
		sink(StepEvent{Scope: Scope{Op: OpImport, ModName: result.ProfileName}, Phase: ImportSwitching})
	}
	// #666 review: planned and applied under one mutation slot. A job
	// queued behind the import may run before this slot is taken, and the
	// plan sees what it did; nothing runs between the plan and its apply,
	// so the apply is never refused as stale.
	release, oerr := s.beginOp(ctx)
	if oerr != nil {
		sw.Error = oerr.Error()
		return
	}
	defer release()
	plan, perr := s.planProfileSwitchHeld(ctx, game, result.ProfileName)
	if perr != nil {
		sw.Error = perr.Error()
		return
	}
	sw.From, sw.Unresolved, sw.Warnings = plan.From, plan.Unresolved, plan.Warnings
	if plan.AlreadyActive {
		sw.Switched = true
		return
	}
	if s.importSwitchPlanned != nil {
		s.importSwitchPlanned()
	}
	res, aerr := s.applyProfileSwitchHeld(ctx, game, plan, sink)
	sw.Result = res
	if aerr != nil {
		sw.Error = aerr.Error()
	}
	sw.Switched = aerr == nil || errors.As(aerr, new(*ProfileSwitchIncompleteError))
}

// applyImportHeld is ApplyImport for a caller already holding the
// mutation slot (#613: a collection update, which imports and then
// removes, under one op).
func (s *Service) applyImportHeld(ctx context.Context, game *domain.Game, plan *ImportPlan, opts ProfileImportOptions, sink EventSink) (*ProfileImportResult, error) {
	result, err := s.applyImport(ctx, game, plan, opts, sink)
	// #466 review D7: what the installs left in place is this import's to
	// report (the CLI prints Warnings, not events, for this flow).
	s.takeCaptureWarnings(game.ID, OpImport, ImportNote, &result.Warnings, nil)
	if err == nil && result.Failed > 0 {
		err = &ProfileImportIncompleteError{Profile: result.ProfileName, Result: result}
	}
	return result, err
}

func (s *Service) applyImport(ctx context.Context, game *domain.Game, plan *ImportPlan, opts ProfileImportOptions, sink EventSink) (*ProfileImportResult, error) {
	result := &ProfileImportResult{}
	if opts.RecordTodos && !plan.todoMode {
		todo := *plan
		todo.todoMode = true
		plan = &todo
	}
	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}

	// Ruling 5: the plan is a contract about a world that may have moved.
	// First statement inside the op (ApplyImport took beginOp just above),
	// so nothing this call does can race the re-derivation - a stale plan is
	// refused having changed nothing at all (before the profile is even
	// saved).
	if err := s.checkPlanFresh(ctx, game.ID, plan.Profile.Name, plan.snapshot); err != nil {
		return result, err
	}
	live, recordedOnly, err := s.importScope(ctx, game.ID, plan.Profile.Name)
	if err != nil {
		return result, err
	}
	if recordedOnly != plan.RecordedOnly {
		return result, fmt.Errorf("%w: whether %s is the active profile of %s changed since this import was planned", ErrStalePlan, plan.Profile.Name, game.ID)
	}
	result.RecordedOnly, result.ActiveProfile = recordedOnly, live
	deploy := !recordedOnly

	// #610 review B1: every import's patches are gated before anything is
	// written - recomputed here, never trusted from the plan - and
	// admitted for their targets only once nothing else can refuse the
	// import (admit, below); a refusal after that takes them back, so a
	// refused import changes nothing.
	if err := s.checkPatchGate(game, plan.Profile.Mods, plan.patchSources, opts.AllowAnyOverrides); err != nil {
		return result, err
	}
	undoAdmit, profileSaved := func() {}, false
	defer func() {
		if !profileSaved {
			undoAdmit()
		}
	}()
	admit := func() error {
		undo, err := s.admitImportPatches(game, plan.Profile.Mods, plan.patchSources, plan.patchListed, opts.AllowAnyOverrides)
		undoAdmit = undo
		return err
	}

	pm := s.NewProfileManager()

	// #371: AlreadyCached leads, since those install straight from the cache
	// entry another profile already has - no fetch, no download.
	toInstall := make([]domain.ModReference, 0, len(plan.AlreadyCached)+len(plan.NeedsRedownload)+len(plan.Missing))
	toInstall = append(toInstall, plan.AlreadyCached...)
	toInstall = append(toInstall, plan.NeedsRedownload...)
	toInstall = append(toInstall, plan.Missing...)

	var profile *domain.Profile
	saveProfile := func(ctx context.Context) error {
		adj := importAdjust{collection: plan.collectionState, withholdHooks: !opts.WithHooks, todos: opts.heldTodos}
		// #687: what the import has not installed yet is meant to be in
		// the profile with no install - `profile apply` installs it - and
		// each install clears its mark. A collection's items have their
		// own record (#660's to-dos), so they are not marked.
		if plan.collectionState == nil && len(toInstall) > 0 {
			adj.pending = make(map[string]bool, len(toInstall))
			for _, ref := range toInstall {
				adj.pending[domain.ModKey(ref.SourceID, ref.ModID)] = true
			}
		}
		if !opts.AllowAnyOverrides {
			adj.dropOverrides = plan.RestrictedOverrides
		}
		saved, err := pm.importDocument(ctx, plan.data, opts.Force, adj)
		if err != nil {
			return fmt.Errorf("importing profile: %w", err)
		}
		// #621: what the gates held back is the result's to say.
		if adj.withholdHooks {
			result.HooksWithheld = len(plan.Hooks)
		}
		result.OverridesSkipped = adj.dropOverrides
		profile = saved
		profileSaved = true
		result.ProfileName = profile.Name
		emit(StepEvent{Scope: Scope{Op: OpImport, ModName: profile.Name}, Phase: ImportSaved})
		return nil
	}

	if len(toInstall) == 0 || opts.NoInstall || !opts.Install {
		if err := admit(); err != nil {
			return result, err
		}
		if err := saveProfile(ctx); err != nil {
			return result, err
		}
		if len(toInstall) > 0 {
			result.Skipped = len(toInstall)
		}
		return result, nil
	}

	// #602: the profile is saved only once every mod has been acquired, so
	// a document that cannot be saved (it would replace a profile without
	// --force) must fail now, before anything is downloaded - not after.
	if err := pm.checkImportable(plan.data, opts.Force); err != nil {
		return result, fmt.Errorf("importing profile: %w", err)
	}
	// The acquire reads the admissions; the loader and installer refusals
	// it collects come after, and take them back (the deferred undo).
	if err := admit(); err != nil {
		return result, err
	}

	if len(plan.phases) > 0 {
		// #609: a source collection installs phase by phase, as Vortex
		// does, so an item's installer can see the earlier phases' files.
		slices.SortStableFunc(toInstall, func(a, b domain.ModReference) int {
			return cmp.Compare(plan.phases[domain.ModKey(a.SourceID, a.ModID)], plan.phases[domain.ModKey(b.SourceID, b.ModID)])
		})
	}

	total := len(toInstall)
	emit(StepEvent{Scope: Scope{Op: OpImport, Total: total}, Phase: ImportInstalling})

	// names and failed remember, per mod key, what acquire learned - for
	// the refused document, which lists every item (refusedImport).
	names := make(map[string]string, total)
	failed := make(map[string]string)
	failedErrs := make(map[string]error)
	var installer *Installer
	// refs holds the install loop's profile refs (#661), made once the
	// document is saved; a commit that panics still has the refs of the
	// items before it written.
	var refs *profileRefBatch
	defer func() { _ = refs.flush() }()
	// staged are the items acquired so far, for a later phase's file
	// states (importFileStates).
	var staged []*importStaged
	inRun := make(map[string]bool, len(toInstall))
	for _, ref := range toInstall {
		inRun[domain.ModKey(ref.SourceID, ref.ModID)] = true
	}
	run := acquireRun[*importStaged]{
		policy: acquirePolicy{mode: acquirePhased, blockNone: opts.RecordTodos},
		n:      total,
		key:    func(i int) string { return domain.ModKey(toInstall[i].SourceID, toInstall[i].ModID) },
		acquire: func(ctx context.Context, i int) (*importStaged, *acquireFailure) {
			key := domain.ModKey(toInstall[i].SourceID, toInstall[i].ModID)
			states := s.importFileStates(game, plan, key, staged, inRun)
			st, failure := s.acquireImportItem(ctx, game, plan, toInstall[i], Scope{Op: OpImport, Index: i + 1, Total: total}, opts.Fomod, states, result, emit, failed, failedErrs)
			if st != nil {
				staged = append(staged, st)
			}
			switch {
			case st != nil:
				names[key] = st.scope.ModName
			case failure != nil:
				names[key] = failure.refusal.Name
			}
			return st, failure
		},
		begin: func(ctx context.Context) error {
			if err := saveProfile(ctx); err != nil {
				return err
			}
			refs = s.newRefBatch(pm, game.ID, profile.Name)
			var err error
			installer, err = s.getInstallerForProfile(ctx, game, profile.Name)
			if err == nil {
				installer.readOverridesOnce()
			}
			return err
		},
		commit: func(ctx context.Context, _ int, st *importStaged) error {
			return s.commitImportItem(ctx, game, plan, profile.Name, refs, installer, st, deploy, result, emit)
		},
		release: func(st *importStaged, blocked bool) { s.releaseAcquired(st.files, blocked) },
	}
	runErr := runAcquire(ctx, run)
	// #661: what the loop committed is on disk before anything reads the
	// profile again (the merged-pak sync below, a collection's to-dos).
	flushImportedRefs(refs, Scope{Op: OpImport}, result, emit)
	if opts.RecordTodos {
		// #660: each failed item's to-do, for the collection flow to
		// write: a failure at acquire carries its error, one at commit (a
		// deploy, a save) only its text. A run stopped part-way (a
		// cancellation) records the failures that settled before it.
		result.todoRecords = make(map[string]*domain.CollectionTodo, len(result.Failures))
		for _, f := range result.Failures {
			key := domain.ModKey(f.SourceID, f.ModID)
			result.todoRecords[key] = carryTodo(todoFor(f.Name, f.Reason, failedErrs[key]), nil, plan.archiveMD5[key])
		}
	}
	if err := runErr; err != nil {
		var refused *AcquireRefusedError
		if errors.As(err, &refused) {
			return result, refusedImport(plan, toInstall, refused, names, failed, result)
		}
		return result, err
	}

	// #197 I3 fix: profile import deploys mods (installer.Install above) the
	// same way ApplyInstall/DeployProfile do - without this, an imported
	// profile's exmodz mods (zero per-mod deployment members of their own,
	// Task 2/3) put NO content in the game directory at all until some
	// OTHER flow happens to sync the merged pak.
	if syncWarnings, syncErr := s.syncMergedPak(ctx, game, profile.Name); syncErr != nil {
		msg := fmt.Sprintf("syncing merged pak: %v", syncErr)
		result.Warnings = append(result.Warnings, msg)
		emit(StepEvent{Scope: Scope{Op: OpImport}, Phase: ImportNote, Detail: msg})
	} else {
		for _, w := range syncWarnings {
			result.Warnings = append(result.Warnings, w)
			emit(StepEvent{Scope: Scope{Op: OpImport}, Phase: ImportNote, Detail: w})
		}
	}
	// #476: the files the import left for another game, and any original
	// it could not put back, are this flow's to report - as the sync's own
	// warnings are, on the ImportNote step.
	var held []string
	s.takeCaptureWarnings(game.ID, OpImport, ImportNote, &held, nil)
	for _, w := range held {
		result.Warnings = append(result.Warnings, w)
		emit(StepEvent{Scope: Scope{Op: OpImport}, Phase: ImportNote, Detail: w})
	}

	return result, nil
}

// countImported counts one imported mod: installed, or - for a
// recorded-only import (#462) - recorded.
func (r *ProfileImportResult) countImported(deployed bool) {
	if deployed {
		r.Installed++
	} else {
		r.Recorded++
	}
}

// deployImportedMod puts mod on disk for an import, REPLACING a live
// deployment of another version when the plan recorded one (#138's
// convergence, from PlanImport's priorVersions) and installing plainly when
// it did not. prior is the zero InstalledMod when there is nothing to
// converge away from - the map read the callers hand it produces exactly
// that.
//
// Same gate, with the same caveats, as ApplyProfileSwitch's install loop
// (see its comment): prior.Deployed alone is not enough - only Replace when
// the OLD version's cache entry is still there for it to read the file list
// from, since a corrupted or evicted one would hard-fail with "old mod not
// in cache" and abort the convergence entirely. The fallback's cost is the
// one that flow documents too: files the new version no longer serves stay
// behind as stale deployments, which `lmm verify` surfaces - strictly better
// than not converging at all.
//
// Both of the import's deploy sites go through it (#404): the install loop's
// downloaded mods AND importCachedMod's copies. Which of the two a mod takes
// is a question about where its BYTES are, and a live older deployment is in
// the way either way.
func (s *Service) deployImportedMod(ctx context.Context, game *domain.Game, installer *Installer, prior domain.InstalledMod, mod *domain.Mod, profileName string) error {
	if prior.Deployed && !prior.External &&
		s.GetGameCache(game).Exists(cache.Key{GameID: game.ID, SourceID: prior.SourceID, ModID: prior.ID, Version: prior.Version, Variant: prior.Variant}) {
		if err := installer.Replace(ctx, game, &prior.Mod, mod, profileName); err != nil {
			return fmt.Errorf("deploy failed: %v", err)
		}
		return nil
	}
	if err := installer.Install(ctx, game, mod, profileName); err != nil {
		return fmt.Errorf("deploy failed: %v", err)
	}
	return nil
}

// importCachedMod writes profileName's own installed_mods row for a mod that
// is already installed under some OTHER saved profile of the same game
// (#371's AlreadyCached bucket). row is that other profile's row: it carries
// everything this one needs, so nothing is fetched and nothing is downloaded
// - the deploy reads the cache entry the plan already confirmed.
//
// An EXTERNAL row is copied without deploying anything: Steam put the item
// where the game reads it, and lmm only tracks it (see PlanImport's own
// external branch).
//
// #372 reaches here too, by copying rather than by downloading (P1a review
// F2): nothing is fetched, so there is no DownloadModResult to record, but
// the new row describes the SAME BYTES as the row it was cloned from - so it
// carries the same checksums. Without them one profile's copy verified and
// the other reported NO CHECKSUM for a file lmm never touched. Returns the
// profile ref the caller records, plus any checksum-copy failures as
// messages the caller surfaces with its other diagnostics (never fatal - the
// files are installed and correct either way, exactly as
// recordFileChecksums' own failures are). Both ends of the copy report: a
// failed READ of the source row's checksum as well as a failed write of the
// new one (P1a re-review N2).
//
// deploy is false for a recorded-only import (#462): the row is written
// not deployed, and nothing reaches the game directory.
//
// policy is the new row's update policy: notify, unless the import names the
// mod for auto (ImportPlan.autoUpdate).
func (s *Service) importCachedMod(ctx context.Context, game *domain.Game, profileName string, installer *Installer, row, prior domain.InstalledMod, deploy bool, policy domain.UpdatePolicy) (domain.ModReference, []string, error) {
	mod := row.Mod
	// Normalize GameID to the lmm game (see ApplyProfileSwitch's own
	// identical save site for why).
	mod.GameID = game.ID

	if !row.External && deploy {
		// #404: the same convergence gate the install loop uses. Bytes
		// already in the cache say nothing about what is LIVE, so an entry
		// that needs no download can still have a live deployment of
		// another version to replace.
		if err := s.deployImportedMod(ctx, game, installer, prior, &mod, profileName); err != nil {
			return domain.ModReference{}, nil, err
		}
	}

	// The shared per-profile mint (#437/#438): a fresh row - this profile's
	// own update policy and history, not row's - deployed when
	// installer.Install just succeeded, or when Steam or another program
	// (#684, whose state the copy keeps: it is per game) has it.
	msgs, err := s.copyRowToProfile(ctx, game, row, profileName, rowCopy{enabled: true, deployed: deploy || row.External, policy: policy})
	if err != nil {
		return domain.ModReference{}, nil, fmt.Errorf("save failed: %v", err)
	}

	return domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, FileIDs: row.FileIDs}, msgs, nil
}

// rowChecksums reads the stored checksum of each of row's files, for a copy
// of row under another profile (#371) - read before that copy is saved,
// because saveInstalledMod rewrites installed_mod_files and
// recordFileChecksums must run after it. A read that fails is a
// "Warning: ..." message, not an error.
func (s *Service) rowChecksums(ctx context.Context, game *domain.Game, row domain.InstalledMod) ([]fileChecksum, []string) {
	var checksums []fileChecksum
	var msgs []string
	for _, fileID := range row.FileIDs {
		checksum, err := s.db.GetFileChecksum(ctx, row.SourceID, row.ID, game.ID, row.ProfileName, fileID)
		if err != nil {
			// A genuine DB failure, which is NOT the same thing as the
			// empty answer below (P1a re-review N2): GetFileChecksum
			// reports ("", nil) for a row that simply has no checksum, so
			// an error here means the read itself failed. Reported, never
			// swallowed - exactly as the WRITE half of this copy
			// (recordFileChecksums) reports its own failures - and
			// non-fatal for the same reason: the files are installed and
			// correct either way, the row is merely unverifiable until
			// something rewrites it.
			msgs = append(msgs, fmt.Sprintf("Warning: could not read checksum for %s/%s file %s: %v",
				row.SourceID, row.ID, fileID, err))
			continue
		}
		if checksum == "" {
			// A row with no checksum of its own has nothing to copy - a
			// legacy install, or a source that hashes nothing. Honest
			// emptiness, not a failure.
			continue
		}
		checksums = append(checksums, fileChecksum{fileID: fileID, checksum: checksum})
	}
	return checksums, msgs
}

// recordImportedRef writes the profile ref completing an installed row the
// import loop just saved, turning a refusal into the flow's --verbose-gated
// note (ProfileImportResult.Notes + ImportNote). The ref goes into the
// flow's batch (#661), which saves it with the batch's others; the flow
// flushes the batch when its loop ends (flushImportedRefs).
//
// Ruling 16 (A): the DB row and the deployment are already in place, so the
// profile ref that completes them is written even under a cancelled ctx
// (completeProfileWrite). A write that FAILED under a cancelled ctx failed
// because of the cancellation, so it is returned - fatal to the loop - rather
// than swallowed into a note; anything else is the note. A write that
// SUCCEEDED returns nil whatever the ctx says, so the caller counts the mod
// it genuinely finished and stops at its next top-of-loop check.
func (s *Service) recordImportedRef(ctx context.Context, refs *profileRefBatch, ref domain.ModReference, fomodRec fomodRecord, scope Scope, result *ProfileImportResult, emit func(Event)) error {
	err := completeProfileWrite(ctx, func(ctx context.Context) error {
		return refs.upsert(ctx, ref, fomodRec)
	})
	if err == nil {
		return nil
	}
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	noteProfileWriteFailure(err, scope, result, emit)
	return nil
}

// flushImportedRefs saves what the flow's batch still holds once its
// install loop has ended - done, failed or cancelled (#661) - so every row
// the loop wrote has its ref on disk (Ruling 16). A save that fails is the
// note a failed per-item write was.
func flushImportedRefs(refs *profileRefBatch, scope Scope, result *ProfileImportResult, emit func(Event)) {
	if err := refs.close(); err != nil {
		noteProfileWriteFailure(err, scope, result, emit)
	}
}

// noteProfileWriteFailure is an import's note for a profile ref it could
// not write.
func noteProfileWriteFailure(err error, scope Scope, result *ProfileImportResult, emit func(Event)) {
	msg := fmt.Sprintf("Warning: could not update profile: %v", err)
	result.Notes = append(result.Notes, msg)
	emit(StepEvent{Scope: scope, Phase: ImportNote, Detail: msg})
}
