// Package core: this file holds the archive-import flow - PlanImportArchive/
// ApplyImportArchive, the ImportArchive convenience that runs both, and the
// types they own - lifted out of cmd/lmm/import.go's doImport tail by v2
// Phase 2 Unit K (#291) and given its Plan/Apply pair by #314. It is `lmm
// import <archive>`: take ONE local mod file, cache it, optionally enrich it
// from its source (--id), deploy it, and register it in a profile.
//
// Shape note (how the plan became possible). Unit K recorded that this flow
// could not be previewed: the only decision point is the file-conflict
// overwrite question, and conflicts were computed from the mod's CACHE
// ENTRY, which does not exist until the archive has been extracted into it.
// #314 removes that premise rather than living with it. The plan LISTS the
// archive instead of ingesting it (archive_listing.go), normalises the
// members through the very functions the ingest uses, and asks the DB for
// conflicts on that path list - so a preview costs one archive read and
// leaves nothing on disk.
//
// What survives is the mid-Apply gate. An ingest can still turn up a
// conflict set the plan did not predict (the archive or the profile moved
// under it), and v2 Phase 3 Ruling 1 keeps that decision a typed error
// (*ConflictError) the frontend answers with opts.AcceptConflicts, so core
// never calls back into it. The difference Ruling 18 makes is that the
// frontend now answers it from the PLAN, before Apply runs at all: there is
// one ingest, one identity, and one import readout per user-level import.
package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
)

// ImportArchiveOptions configures ImportArchive.
type ImportArchiveOptions struct {
	// SourceID and ModID are the CLI's --source/--id: setting BOTH (to a
	// real, non-local source) is what turns the import into a source-linked
	// one - the mod's metadata is fetched, its file resolved (#139), and the
	// cache entry renamed onto the resolved version. Either one alone
	// imports the archive under its own detected identity. The frontend
	// resolves an empty SourceID against the game's configured sources
	// before calling (that resolution can prompt, so it stays in cmd).
	SourceID string
	ModID    string

	// Force is `--force`: it skips the conflict CHECK entirely (not merely
	// the refusal - GetConflicts is never called), and it downgrades a
	// failed install.before_all/before_each hook from fatal to a warning.
	Force bool
	// SkipHooks runs no hooks at all (the CLI's --no-hooks).
	SkipHooks bool

	// AcceptConflicts answers the deploy-step conflict gate up front: the
	// caller has already decided that overwriting another mod's deployed
	// files is fine. Force implies it.
	//
	// Left false (the default), a non-empty conflict list makes
	// ApplyImportArchive return *ConflictError carrying it, before the
	// hooks, the deploy, the DB row and the profile ref. The archive's tree
	// is staged outside the cache until every refusal has passed (#644), so
	// a refusal leaves the cache untouched too - an entry the import would
	// have replaced, another profile's included, stays exactly as it was
	// (before #644 a re-import wrote over it before the gate, #310).
	//
	// Since #314 a frontend answers the question from the PLAN
	// (ImportArchivePlan.Conflicts, computed with no ingest at all) and
	// calls ApplyImportArchive ONCE with this set - the Ruling 7 accept
	// re-run, and the second import readout it printed, are gone (Ruling
	// 18). Apply still recomputes the conflicts from what it actually
	// ingested: a set that no longer matches the plan's is ErrStalePlan, and
	// a non-empty one this flag has not answered is *ConflictError.
	AcceptConflicts bool

	// InstallFromFile makes the import `lmm install --id <id> -s <source>
	// --from-file <archive>` (#535): the install of a mod whose source
	// refused the download, from the archive the user fetched by hand.
	// SourceID and ModID are then required (a mapped source), a mod already
	// installed is refused (ErrArchiveModInstalled - it is updated from a
	// file instead), and the archive is matched against the file the
	// install would download, as #530 matches an update's: see
	// ImportArchivePlan.Match. The four fields below apply only with it.
	InstallFromFile bool
	// ExpectedFileID is the file the install tried to download - a failed
	// install's DownloadError.FileID, the CLI's --file. Empty, the expected
	// file is the one the install would pick: the primary file (or the one
	// at Version), by PlanInstall's own selection.
	ExpectedFileID string
	// Version is --version: the version the install picks the expected file
	// at when ExpectedFileID is empty, and the version to record, overriding
	// whatever the plan worked out (never the file ID). Required only when
	// nothing else names one - see ArchiveVersionRequiredError.
	Version string
	// ShowArchived lets that selection pick an archived file
	// (--show-archived), as PlanInstall's does.
	ShowArchived bool
	// AcceptMismatch answers the filename gate: install from an archive that
	// is not the expected file (ArchiveMatchMismatch). Apply-time only.
	AcceptMismatch bool

	// Fomod answers FOMOD installer questions (#614), keyed by
	// domain.ModKey of the mod the plan resolved, as InstallOptions.Fomod
	// does. An archive whose installer needs answers fails the import with
	// *FomodChoicesRequiredError before anything is cached; the frontend
	// asks and calls again with the answers here.
	Fomod map[string]domain.FomodChoices
}

// ImportArchiveResult reports ImportArchive's outcome. As with every other
// core Result there is no verbosity concept: each diagnostic is recorded
// once here and emitted once as an event, and a streaming frontend renders
// one or the other, never both.
//
//   - Warnings holds the diagnostics the pre-lift CLI printed to stderr
//     unconditionally, each with no prefix baked in (print them as
//     `Warning: %s`): an unmapped source, a failed metadata fetch, a failed
//     source-file resolution, a failed marker stamp, a failed merged-pak
//     sync, one entry per warning FROM a successful sync, and a forced
//     install.before_all/before_each hook failure. The first three are
//     raised at PLAN time since #314 (that is where the enrichment runs);
//     ApplyImportArchive copies ImportArchivePlan.Warnings in ahead of its
//     own, so a Result-only consumer still sees every one of them.
//   - Notes holds the diagnostics it printed only under --verbose, each
//     already carrying its historical "Warning: " prefix: the
//     conflict-check failure (no indent), and the profile-create and
//     profile-upsert failures (2-space indent - the event phase tells the
//     two apart). The cache-rename failure note is gone with the rename
//     (#644): the archive's tree commits straight to its final identity,
//     and a commit that fails fails the import.
//   - HookWarnings holds the non-fatal install.after_each/after_all
//     failures, in call order. They are NOT events: the pre-lift CLI
//     accumulated them and printed them together at the very end, so the
//     frontend prints this slice as
//     `Warning: %s` after the flow returns. Nothing in the flow can fail
//     once they are populated.
//
// On error the result still carries everything accumulated before the
// failure, including Mod once the archive has been cached.
type ImportArchiveResult struct {
	// Mod is the imported mod as finally recorded - post-enrichment,
	// post-version-adoption. nil only when Import itself failed.
	Mod *domain.Mod `json:"mod,omitempty"`
	// LinkedSource is the source the row is linked to ("local" for an
	// unlinked import), mirroring ImportResult.LinkedSource; a "local" value
	// is what the CLI's closing "won't receive update notifications" note is
	// rendered from.
	LinkedSource string `json:"linked_source"`
	// AutoDetected reports that the mod's identity was parsed from the
	// archive's filename rather than given, mirroring
	// ImportResult.AutoDetected - the readout's "(auto-detected from
	// filename)" line.
	AutoDetected bool `json:"auto_detected"`
	// Renamed reports that enrichment moved the cache entry onto a new
	// ID/version: the archive's tree was committed under an identity other
	// than the one its name gave it. False when no move was needed, and on
	// any failure before the commit (#644: the tree is staged, and a
	// commit that fails fails the import).
	Renamed bool `json:"renamed"`
	// FileID is the source file this archive resolved to (#139), or empty
	// when nothing resolved - the identity the completion marker was
	// stamped with.
	FileID string `json:"file_id,omitempty"`
	// FileIDs is what was actually recorded on the DB row and the profile
	// ref: FileID when one resolved, plus ImportResult.RetainedFileID folded
	// in for a DeployCompile import (#197 C1 - a row missing that value is
	// invisible to every future merge). Distinct from FileID, which is only
	// ever the resolved source file.
	FileIDs []string `json:"file_ids,omitempty"`
	// Deployed is the number of files the archive contributed to the game
	// directory: ImportResult.FilesExtracted, without the files the game's
	// adapter keeps in the cache (#697) and the ones the deploy skipped.
	// Zero is legitimate for a DeployCompile ".exmodz" import, which is validate+retain only and
	// reaches the game through the merged pak instead.
	Deployed int `json:"deployed"`
	// MergedPakSynced reports that the end-of-import merged-pak sync
	// actually ran and produced no hard error (#197 I3/C1). syncMergedPak
	// no-ops with a nil error on a non-DeployCompile game (task-19 review
	// Minor 1), so this stays false there - a constant true would carry no
	// information for the only field that tells a frontend the sync
	// happened at all. Its non-fatal warnings, if any, are in Warnings.
	MergedPakSynced bool `json:"merged_pak_synced"`

	HookWarnings []string `json:"hook_warnings,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
	Notes        []string `json:"notes,omitempty"`
}

// ImportArchivePlan is the pure, displayable plan for importing ONE local
// archive into a profile (#314): the identity the import would record, the
// files it would contribute to the game directory, the conflicts that would
// have to be accepted, and the consequences (hooks, merged artifact) the
// file list cannot express. Computing it reads the archive's table of
// contents, the source's metadata and the DB, and writes NOTHING - a caller
// may compute it speculatively, render it, and discard it.
type ImportArchivePlan struct {
	// Archive is the archive path as given, echoed so a rendered plan names
	// the file it describes.
	Archive string `json:"archive"`

	// Mod is the RESOLVED identity the import would record: source, ID,
	// name and version, post-enrichment. For an unlinked archive the local
	// uuid is minted HERE, once, and carried into the apply - which is what
	// makes the ID a rendered plan prints the ID that gets persisted
	// (Ruling 18).
	Mod domain.Mod `json:"mod"`
	// LinkedSource is the source the row would be linked to ("local" for an
	// unlinked import), mirroring ImportArchiveResult.LinkedSource.
	LinkedSource string `json:"linked_source"`
	// AutoDetected reports that the identity was parsed from the archive's
	// filename rather than given, mirroring ImportArchiveResult.AutoDetected.
	AutoDetected bool `json:"auto_detected"`

	// Files is the sorted, game-dir-relative list of files the import would
	// contribute - empty for a DeployCompile native merge source, which is
	// validate+retain only and reaches the game through the merged artifact.
	// It is derived from the archive's LISTING through the same
	// normalisation the ingest applies (importDeployablePaths), so it is
	// exactly what the cache entry will hold, without the files the game's
	// adapter keeps there and never deploys (#697).
	Files []string `json:"files"`
	// Conflicts is every file in Files another mod already owns in this
	// profile - the question opts.AcceptConflicts answers. Computed even
	// under opts.Force (a preview states what WOULD be overwritten); it is
	// the GATE, not the computation, that Force skips.
	Conflicts []Conflict `json:"conflicts"`

	// MergedArtifact is what the import would do to the profile's merged
	// artifact, or nil for no merged-artifact consequence - the same Ruling
	// 8 modelling `uninstall --dry-run` and `purge --dry-run` use.
	MergedArtifact *MergedArtifactEffect `json:"merged_artifact,omitzero"`
	// Hooks lists the install.* hooks the import would run, in run order.
	Hooks []string `json:"hooks"`

	// EntryPreExists reports that a cache entry already lived at this
	// archive's identity before the import, as best the plan can tell (#310):
	// the import replaces it. A preview hint only (#639, #644): the apply
	// commits the archive's tree only once nothing refuses it, so a refused
	// import never changes it.
	EntryPreExists bool `json:"entry_pre_exists"`

	// Match is how the archive's name relates to the source's files, set
	// for an install from a file only (ImportArchiveOptions.InstallFromFile,
	// #535) - #530's classification, where "advertised" means the file the
	// install would download (Expected): the name is it, and its version and
	// file ID are adopted; "mismatch", it is another listed file or a name
	// the source does not list, and Apply refuses it unless AcceptMismatch;
	// "listed"/"none" when no file is expected (the listing failed, or the
	// expected file is no longer listed); "ambiguous" when several listed
	// files share the name and its content cannot tell which (#680).
	Match ArchiveMatch `json:"match,omitempty"`
	// Expected is the file the install would download, or nil.
	Expected *ArchiveFileRef `json:"expected,omitempty"`
	// MatchedFile is the listed file the archive's name matched, or nil;
	// MatchNormalized reports that it matched only once a browser's
	// duplicate-download suffix was ignored (UpdateFromArchivePlan's rule).
	MatchedFile     *ArchiveFileRef `json:"matched_file,omitempty"`
	MatchNormalized bool            `json:"match_normalized,omitzero"`
	// SameName, MatchedBy, Candidates and MatchNote are
	// UpdateFromArchivePlan's (#680): the listed files that share the
	// archive's name when several do, what identified MatchedFile among
	// them, the ones the content could not tell apart, and core's sentence
	// for it - "ambiguous" is the Match for files the content cannot tell
	// apart while the expected one may be among them.
	SameName   []ArchiveFileRef `json:"same_name,omitempty"`
	MatchedBy  string           `json:"matched_by,omitempty"`
	Candidates []ArchiveFileRef `json:"candidates,omitempty"`
	MatchNote  string           `json:"match_note,omitempty"`
	// UnmetDependencies names the dependencies of an install from a file
	// that are not installed: installing from a file installs the one mod,
	// so a frontend says what else to install, and by what. A dependency
	// the source could not resolve has no Name.
	UnmetDependencies []UnmetDependency `json:"unmet_dependencies,omitempty"`

	// Warnings holds the enrichment diagnostics raised while COMPUTING this
	// plan - an unmapped source, a failed metadata fetch, a failed
	// source-file resolution - each with no prefix baked in (print them as
	// `Warning: %s`). Never nil. ApplyImportArchive copies them into
	// ImportArchiveResult.Warnings ahead of its own, so a Result-only
	// consumer still sees them.
	Warnings []string `json:"warnings"`

	// ident is the identity the INGEST keys its cache write by, before any
	// enrichment rename moves it onto Mod's. Carried so the apply writes
	// where the plan said it would - and so an unlinked import's uuid is
	// minted exactly once.
	ident importIdentity `json:"-"`
	// resolvedFile is the source file this archive resolved to (#139), or
	// nil. Resolved here because the enrichment that finds it also finalises
	// Mod's version; the apply only stamps its marker.
	resolvedFile *domain.DownloadableFile `json:"-"`
	// fingerprint is the archive's own size+mtime at plan time: the apply
	// refuses a plan whose archive changed underneath it.
	fingerprint archiveFingerprint `json:"-"`
	// archiveSum is the archive's sha256 when the plan hashed it - an
	// archive no source file is, whose entry it names (#644) - so the
	// apply does not hash it again. Empty otherwise.
	archiveSum string `json:"-"`
	// snapshot is the installed-mod staleness precondition every Apply
	// re-checks (checkPlanFresh).
	snapshot installedSnapshot `json:"-"`
}

// archiveFingerprint is the cheap identity of the FILE a plan was computed
// from - its size and modification time. It is not a checksum: hashing a
// multi-gigabyte archive to guard a plan a user will act on within seconds
// costs far more than it buys, and any edit that leaves both size and mtime
// untouched is indistinguishable from no edit to every other tool too.
type archiveFingerprint struct {
	size    int64
	modTime time.Time
}

// fingerprintArchive stats path. A missing or unreadable archive fails with
// the same "archive not found" wording importWithIdentity uses, so planning and
// ingesting an absent file report it identically.
func fingerprintArchive(path string) (archiveFingerprint, error) {
	info, err := os.Stat(path)
	if err != nil {
		return archiveFingerprint{}, fmt.Errorf("archive not found: %w", err)
	}
	return archiveFingerprint{size: info.Size(), modTime: info.ModTime()}, nil
}

// PlanImportArchive computes what importing archivePath into profileName
// would do, WITHOUT touching managed state: no cache entry, no DB row, no
// profile write, and nothing left in the staging root (R-B2). The archive is
// listed, not extracted - archive/zip natively, `7z l -slt` for .7z/.rar,
// with the extractor's own "install p7zip-full" error when 7z is missing.
//
// The metadata enrichment (opts.ModID with a configured opts.SourceID) runs
// HERE, because it is a read and because it is what finalises the mod's
// identity and version: a plan whose printed ID were provisional would defeat
// the point (Ruling 18). Its diagnostics land in plan.Warnings.
//
// ERROR PREFIXES (Ruling 18, recorded plain-text delta). Every reason an
// archive CANNOT be imported at all - an unsupported format, an unresolvable
// compile source, a failed ValidateSource, a member claiming lmm's reserved
// namespace or escaping via zip-slip, a missing `7z` - is this layer's, and
// is returned unprefixed. Before #314 those same checks ran inside
// importWithIdentity, so they reached the user wrapped in ApplyImportArchive's
// "import failed: " (and, for a member rejection, "extracting archive: " on
// top of that). ApplyImportArchive keeps "import failed: " for what it owns:
// failures of the ingest it actually performs. A plan that never extracts
// must not claim to be extracting.
func (s *Service) PlanImportArchive(ctx context.Context, game *domain.Game, profileName, archivePath string, opts ImportArchiveOptions) (*ImportArchivePlan, error) {
	// #462: an import deploys into the game directory, which holds the
	// active profile's mods, so it acts for that profile alone.
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbImportArchive); err != nil {
		return nil, err
	}
	// #623 review B1: an archive is never filed under lmm's own synthetic
	// sources - a collection's bundled item, or the merged pak - whose
	// content comes only from what lmm itself builds or admits.
	if opts.SourceID == domain.SourceCollection || opts.SourceID == domain.SourceMerged {
		return nil, fmt.Errorf("%w: %q is lmm's own source; import the archive as a local mod, or under the source it came from", ErrUnsafeImport, opts.SourceID)
	}
	fingerprint, err := fingerprintArchive(archivePath)
	if err != nil {
		return nil, err
	}

	if opts.InstallFromFile {
		if err := s.checkInstallFromFile(ctx, game, profileName, archivePath, opts); err != nil {
			return nil, err
		}
	}

	filename := filepath.Base(archivePath)
	importOpts := ImportOptions{SourceID: opts.SourceID, ModID: opts.ModID, ProfileName: profileName}
	ident := resolveImportIdentity(filename, importOpts)

	// A MINTED identity is a fresh uuid: it cannot name a pre-existing
	// entry, and the apply uses this very uuid, so the question is only
	// meaningful for a reproducible identity (unit P review, Important 3).
	gameCache := s.GetGameCache(game)
	entryPreExists := !ident.minted &&
		gameCache.Exists(cache.Key{GameID: game.ID, SourceID: ident.sourceID, ModID: ident.modID, Version: ident.version})

	contents, err := s.planArchiveContents(ctx, game, archivePath, ident.version)
	if err != nil {
		return nil, err
	}
	kind, modName, files, warnings := contents.kind, contents.modName, contents.files, contents.warnings

	plan := &ImportArchivePlan{
		Archive:        archivePath,
		LinkedSource:   ident.sourceID,
		AutoDetected:   ident.autoDetected,
		Files:          files,
		Conflicts:      []Conflict{},
		EntryPreExists: entryPreExists,
		// The adapter's own diagnostics (an archive its layout rules could
		// not place, a loader lmm noticed but the game does not declare)
		// reach the user on the plan, which is the surface both frontends
		// render BEFORE committing to an import - the one place a "this is
		// not the layout I expected" note can still change the answer.
		Warnings:    append([]string{}, warnings...),
		ident:       ident,
		fingerprint: fingerprint,
	}
	plan.Mod = domain.Mod{
		ID:       ident.modID,
		SourceID: ident.sourceID,
		Name:     modName,
		Version:  ident.version,
		GameID:   game.ID,
	}

	warn := func(format string, args ...any) {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(format, args...))
	}
	var srcMod *domain.Mod
	srcMod, plan.resolvedFile = s.enrichImportedMod(ctx, game, archivePath, &plan.Mod, opts, warn)
	if opts.InstallFromFile {
		if err := s.identifyInstallArchive(ctx, game, profileName, plan, srcMod, opts, warn); err != nil {
			return nil, err
		}
	} else if plan.resolvedFile != nil && !ident.minted {
		// #639: an archive resolved to a source file is ingested into that
		// file's own entry (ImportOptions.entryFor, judged at the identity
		// the import persists), so the preview hint asks about that entry -
		// at the ingest's identity and, when enrichment renames it, at the
		// final one. A hint only: the discard is the ingest's own answer.
		ids := []string{plan.resolvedFile.ID}
		final := s.ingestEntry(ctx, game, profileName, plan.Mod, ids, plan.resolvedFile.ID, opts.Fomod)
		at := final
		at.SourceID, at.ModID, at.Version = ident.sourceID, ident.modID, ident.version
		plan.EntryPreExists = gameCache.Exists(at) || (final != at && gameCache.Exists(final))
	} else if !ident.minted && archiveEntryApplies(plan.Mod.SourceID, nil) {
		// #644: an archive no source file is fills its own entry, keyed by
		// its sha256, at the identity the import persists.
		var entry cache.Key
		entry, plan.archiveSum = s.archiveIngestEntry(ctx, game, profileName, plan.Mod, archivePath, opts.Fomod)
		plan.EntryPreExists = gameCache.Exists(entry)
	}

	// #684 review B3: an archive imported under a mod another program
	// manages - or a Steam Workshop item - would deploy over that
	// program's files. Both the identity asked for and the one enrichment
	// settled on are checked.
	for _, id := range [][2]string{{ident.sourceID, ident.modID}, {plan.Mod.SourceID, plan.Mod.ID}} {
		if err := s.checkExternalExclusivity(ctx, "import", game.ID, profileName, id[0], id[1]); err != nil {
			return nil, err
		}
	}

	// Conflicts come from the plan's own path list, not from a cache entry
	// that does not exist yet - the Installer.GetConflicts twin that takes
	// paths (#314). The linker is irrelevant to a conflict question, so the
	// game's default installer answers it without reading the profile.
	// #629: as the deployed paths the files take, game-root ones included.
	installer := s.getInstaller(game)
	// #607: an archive imported over a typed reference deploys by its type,
	// so the preview checks the root the files will take.
	plan.Mod.ModType = statedType(s.recordedRef(ctx, game.ID, profileName, plan.Mod.SourceID, plan.Mod.ID))
	// Only what the linker deploys can conflict, as the apply's own check
	// (conflictsIn) judges it; routing looks at the whole listing first.
	keyed := make(itemIndex, len(files))
	for _, it := range deployItems(installer.adapter, game, plan.Mod.ModType, files) {
		keyed[it.member] = it
	}
	conflicts, err := installer.conflictsForPaths(ctx, game, &plan.Mod, profileName, pathsOf(keyed.of(routeDeployables(installer.adapter, game, files))))
	if err != nil {
		return nil, err
	}
	if len(conflicts) > 0 {
		plan.Conflicts = conflicts
	}
	plan.Files = withoutCacheOnly(installer.adapter, game, files)

	plan.Hooks = installHookNames(s.resolvedHooksForPlan(ctx, game, profileName), opts.SkipHooks)
	plan.MergedArtifact = s.mergedArtifactEffectForImport(ctx, game, profileName,
		kind == importKindMergeSource || kind == importKindConvertPak)

	if plan.snapshot, err = s.currentInstalledSnapshot(ctx, game.ID, profileName); err != nil {
		return nil, err
	}
	return plan, nil
}

// archiveContents is what ONE archive would contribute to a game, read off
// its listing without extracting it: how the ingest will treat it, the mod
// name it derives, the game-dir-relative files it places (after the game
// adapter's layout), and the adapter's layout diagnostics.
type archiveContents struct {
	kind     importArchiveKind
	modName  string
	files    []string
	warnings []string
}

// planArchiveContents lists archivePath and derives archiveContents through
// the very functions the ingest (importWithIdentity) uses, so a plan can
// never promise a path the ingest places somewhere else. version is the
// version the ingest will cache under; it only feeds the derived mod name.
// Shared by PlanImportArchive and PlanUpdateFromArchive (#530). Every
// reason an archive cannot be ingested at all is returned unprefixed - see
// PlanImportArchive's ERROR PREFIXES note.
func (s *Service) planArchiveContents(ctx context.Context, game *domain.Game, archivePath, version string) (*archiveContents, error) {
	// The game's ADAPTER answers the format questions for a DeployCompile
	// game (#256/#412), and a game whose adapter cannot compile fails HERE
	// for the same reason importWithIdentity fails: without it core cannot
	// tell a native merge archive from anything else.
	var mc adapter.MergeCompiler
	var err error
	if game.DeployMode == domain.DeployCompile {
		if mc, err = s.adapterCompiler(game); err != nil {
			return nil, err
		}
	}
	filename := filepath.Base(archivePath)
	kind := classifyImportArchive(game, mc, filename)

	var members []archiveMember
	switch kind {
	case importKindMergeSource, importKindConvertPak:
		// The ingest validates before it retains; a plan that skipped this
		// would promise an import that cannot happen.
		if err := mc.ValidateSource(archivePath); err != nil {
			return nil, fmt.Errorf("validating %s: %w", filename, err)
		}
	case importKindExtract:
		if !NewExtractor().CanExtract(archivePath) {
			return nil, fmt.Errorf("%w: %s", ErrUnsupportedArchive, filepath.Ext(archivePath))
		}
		if members, err = listArchiveMembers(ctx, NewExtractor(), archivePath); err != nil {
			return nil, err
		}
	}

	// modName comes from the RAW listing (importedModName), before any
	// rewrite, for the same reason the ingest derives it before normalising:
	// a normalised shape-A BepInEx tree has BepInEx as its sole top-level
	// directory, and naming the mod after that would be absurd.
	modName := importedModName(game, kind, filename, version, members)
	files, err := importDeployablePaths(kind, filename, members)
	if err != nil {
		return nil, err
	}

	// #353: the plan and the ingest share ONE Layout AND one derivation of
	// its inputs - the same member list and the same mod name, read off the
	// archive before either side rewrites anything - so a plan can never
	// promise a path the ingest places somewhere else. An extract-mode
	// import is the only kind whose members an adapter has a say over - a
	// retained merge source and a copied artifact are single files under
	// their own names.
	var warnings []string
	if kind == importKindExtract {
		// #359/#413: refuse before computing a plan that would promise a
		// plugin the game has nothing to load it with. Plan time is the
		// earliest an archive import can answer this, and the answer costs
		// nothing beyond the listing already read.
		if err := s.requireAdapterClaim(game, modName, files); err != nil {
			return nil, err
		}
		layout, lerr := s.archiveLayout(game, modName, files)
		if lerr != nil {
			return nil, lerr
		}
		warnings = layout.Warnings
		if files, lerr = rewritePlannedPaths(layout, files); lerr != nil {
			return nil, lerr
		}
	}

	return &archiveContents{kind: kind, modName: modName, files: files, warnings: warnings}, nil
}

// ImportArchive imports one local archive into profileName: PlanImportArchive
// then ApplyImportArchive, with the plan's import readout emitted in between
// so this convenience produces the same event stream it always has. sink may
// be nil.
//
// It is the documented Ruling 10 convenience for a caller that has no
// decision to make (nothing to preview, no conflict to prompt about): a
// frontend that renders a preview, or that must answer the conflict question,
// calls the two halves itself - which is exactly what `lmm import <archive>`
// does since #314.
func (s *Service) ImportArchive(ctx context.Context, game *domain.Game, profileName, archivePath string, opts ImportArchiveOptions, sink EventSink) (*ImportArchiveResult, error) {
	plan, err := s.PlanImportArchive(ctx, game, profileName, archivePath, opts)
	if err != nil {
		return &ImportArchiveResult{}, err
	}
	if sink != nil && ImportEnrichmentRuns(game, opts) {
		// The progress line for work PlanImportArchive already did. A
		// frontend that renders a preview prints it AHEAD of the plan
		// instead, where a progress line belongs - so its Scope carries no
		// mod on either path (before #314 it did, because the fetch ran
		// after the ingest had already resolved one). Nothing renders from
		// that scope; the readout below carries the identity.
		sink(StepEvent{
			Scope: Scope{Op: OpImport}, Phase: ImportArchiveFetching,
			Detail: "Fetching metadata from " + opts.SourceID + "...",
		})
	}
	EmitImportArchiveReadout(plan, sink)
	return s.ApplyImportArchive(ctx, game, profileName, plan, opts, sink)
}

// EmitImportArchiveReadout emits the import readout a frontend renders from a
// finished plan: the plan's enrichment warnings, then the
// Mod/Source/ID/Version/Author/URL/Files block.
//
// It is the ONE place that readout is produced (Ruling 18: it prints once per
// user-level import, and the ID it prints is the ID the apply persists), so a
// frontend never restates the vocabulary. The metadata-fetch progress line is
// deliberately NOT here: it announces work the plan does, so a caller emits it
// before planning (see ImportEnrichmentRuns). sink may be nil.
func EmitImportArchiveReadout(plan *ImportArchivePlan, sink EventSink) {
	if sink == nil {
		return
	}
	scope := Scope{
		Op:      OpImport,
		Mod:     &domain.ModReference{SourceID: plan.Mod.SourceID, ModID: plan.Mod.ID},
		ModName: plan.Mod.Name,
	}
	step := func(phase DeployPhase, msg string) {
		sink(StepEvent{Scope: scope, Phase: phase, Detail: msg})
	}

	for _, w := range plan.Warnings {
		step(ImportArchiveWarning, w)
	}

	step(ImportArchiveDetected, "Mod: "+plan.Mod.Name)
	step(ImportArchiveDetail, "Source: "+plan.LinkedSource)
	step(ImportArchiveDetail, "ID: "+plan.Mod.ID)
	if plan.Mod.Version != VersionUnknown {
		step(ImportArchiveDetail, "Version: "+plan.Mod.Version)
	}
	if plan.Mod.Author != "" {
		step(ImportArchiveDetail, "Author: "+plan.Mod.Author)
	}
	if plan.Mod.SourceURL != "" {
		step(ImportArchiveDetail, "URL: "+plan.Mod.SourceURL)
	}
	if plan.AutoDetected {
		step(ImportArchiveDetail, "(auto-detected from filename)")
	}
	step(ImportArchiveDetail, fmt.Sprintf("Files: %d", len(plan.Files)))
}

// importPinsRealSource reports whether opts names a real, non-local source
// alongside a mod ID - the first of the two tests ImportEnrichmentRuns and
// enrichImportedMod must not disagree about (#314 review M2). It says
// nothing about whether that source is actually MAPPED for the game; each
// caller asks that itself afterward, since only enrichImportedMod needs to
// warn about the answer.
func importPinsRealSource(opts ImportArchiveOptions) bool {
	return opts.ModID != "" && opts.SourceID != "" && opts.SourceID != domain.SourceLocal
}

// ImportEnrichmentRuns reports whether PlanImportArchive would fetch source
// metadata for this import - a real, non-local source that is mapped for the
// game, plus a mod ID. It is what gates the "Fetching metadata from <source>..."
// progress line, which a frontend prints immediately BEFORE calling
// PlanImportArchive (that is the work it announces); exported so cmd and the
// ImportArchive convenience cannot disagree about when it applies.
func ImportEnrichmentRuns(game *domain.Game, opts ImportArchiveOptions) bool {
	if !importPinsRealSource(opts) {
		return false
	}
	_, mapped := game.SourceIDs[opts.SourceID]
	return mapped
}

// ApplyImportArchive performs plan: it caches the archive under the plan's
// identity, stamps the resolved file's completion marker, deploys it and
// records it on the DB row and the profile ref, running the install.* hook
// quartet around the deploy exactly as the pre-lift CLI did. sink may be nil.
//
// It is ONE mutation and runs under beginOp, behind two preconditions: the
// profile's installed-mod set must still match the plan's (checkPlanFresh)
// and the archive must still be the file the plan was computed from
// (fingerprint) - either mismatch is ErrStalePlan and the frontend re-plans.
// The conflict set is recomputed from what was actually ingested and must
// still match plan.Conflicts; see opts.AcceptConflicts for the gate itself.
//
// ERROR PREFIXES: this layer owns "import failed: ", and only for failures of
// the ingest it performs. Everything that makes an archive unimportable in
// the first place is PlanImportArchive's and is reported unprefixed - see
// that method's own note.
func (s *Service) ApplyImportArchive(ctx context.Context, game *domain.Game, profileName string, plan *ImportArchivePlan, opts ImportArchiveOptions, sink EventSink) (*ImportArchiveResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &ImportArchiveResult{}, err
	}
	defer release()

	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbImportArchive); err != nil {
		return &ImportArchiveResult{}, err
	}
	// #684 review B3: handed to another program since the plan.
	if plan != nil {
		if err := s.checkExternalExclusivity(ctx, "import", game.ID, profileName, plan.Mod.SourceID, plan.Mod.ID); err != nil {
			return &ImportArchiveResult{}, err
		}
	}
	if err := s.checkPlanFresh(ctx, game.ID, profileName, plan.snapshot); err != nil {
		return &ImportArchiveResult{}, err
	}
	current, err := fingerprintArchive(plan.Archive)
	if err != nil {
		return &ImportArchiveResult{}, err
	}
	if current != plan.fingerprint {
		return &ImportArchiveResult{}, fmt.Errorf("%w: %s changed since the plan was computed", ErrStalePlan, plan.Archive)
	}
	// #535: an install from a file that is not the file the install would
	// download is the user's decision (Ruling 1), refused before anything is
	// written.
	if e := plan.MismatchError(); e != nil && !opts.AcceptMismatch {
		return &ImportArchiveResult{}, e
	}

	result, err := s.applyImportArchive(ctx, game, profileName, plan, opts, sink)
	// #466 review D7: what the deploy left in place - a file the user
	// changed, one lmm could not preserve - is this import's to report.
	s.takeCaptureWarnings(game.ID, OpImport, ImportArchiveWarning, &result.Warnings, sink)
	return result, err
}

func (s *Service) applyImportArchive(ctx context.Context, game *domain.Game, profileName string, plan *ImportArchivePlan, opts ImportArchiveOptions, sink EventSink) (*ImportArchiveResult, error) {
	result := &ImportArchiveResult{}
	archivePath := plan.Archive

	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}
	scope := func() Scope {
		sc := Scope{Op: OpImport}
		if result.Mod != nil {
			sc.Mod = &domain.ModReference{SourceID: result.Mod.SourceID, ModID: result.Mod.ID}
			sc.ModName = result.Mod.Name
		}
		return sc
	}
	step := func(phase DeployPhase, msg string) {
		emit(StepEvent{Scope: scope(), Phase: phase, Detail: msg})
	}
	warn := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		result.Warnings = append(result.Warnings, msg)
		step(ImportArchiveWarning, msg)
	}
	note := func(phase DeployPhase, format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		result.Notes = append(result.Notes, msg)
		step(phase, msg)
	}

	// The plan's enrichment diagnostics are this result's first warnings, so
	// a Result-only consumer sees every warning the flow produced, in order
	// (R-B1, as ruled). They are NOT re-emitted: the readout that carried
	// them was already rendered from the plan (Ruling 18).
	result.Warnings = append(result.Warnings, plan.Warnings...)

	importOpts := ImportOptions{
		SourceID:    opts.SourceID,
		ModID:       opts.ModID,
		ProfileName: profileName,
		// #614: a FOMOD installer installs with this call's answers for
		// the mod, else the choices its profile ref records.
		fomod: s.fomodInputFor(ctx, game, profileName, s.recordedRef(ctx, game.ID, profileName, plan.Mod.SourceID, plan.Mod.ID), plan.Mod.SourceID, plan.Mod.ID, opts.Fomod),
		// #644: the ingest commits nothing; this flow commits its tree once
		// every refusal below has passed.
		stage: true,
	}
	// #610: the archive is the resolved source file, so that file's list
	// and patches apply to it, as a download's would.
	if plan.resolvedFile != nil {
		importOpts.treeFileID = plan.resolvedFile.ID
		// #639: the archive is that file; it fills the entry its set is
		// at the identity the import persists, never another set's.
		importOpts.entryFor = s.fileSetEntryFor(ctx, game, []string{plan.resolvedFile.ID}, &plan.Mod)
	} else if archiveEntryApplies(plan.Mod.SourceID, nil) {
		// #644: an archive no source file is, under a source's mod ID, is
		// a tree of its own - never the entry the source's file builds.
		// The plan's sha256 when it hashed the archive: the fingerprint
		// check above holds it to the same file.
		entryFor, err := archiveEntryFor(archivePath, plan.archiveSum)
		if err != nil {
			return result, fmt.Errorf("import failed: %w", err)
		}
		importOpts.entryFor = entryFor
	}
	// #607: an archive imported over a typed reference deploys by its type.
	plan.Mod.ModType = statedType(s.recordedRef(ctx, game.ID, profileName, plan.Mod.SourceID, plan.Mod.ID))

	gameCache := s.GetGameCache(game)
	// The identity the plan resolved - one uuid per user-level import, so an
	// accepted conflict no longer mints a second one (Ruling 18).
	ident := plan.ident
	imported, err := s.newImporter(game).importWithIdentity(ctx, archivePath, game, importOpts, ident)
	if err != nil {
		return result, fmt.Errorf("import failed: %w", err)
	}
	// #644: the staged tree is this call's until it commits; every return
	// before the commit discards it, so a refusal changes no cache entry.
	// The staging directory goes either way (a commit moved the tree out
	// of it); removing an absent one reports nothing.
	staged := imported.staged
	discardStaged := func() []string {
		if err := staged.discard(); err != nil {
			s.logger().Warn("removing an import's staged tree", "path", staged.root, "err", err)
			return []string{fmt.Sprintf("could not remove the import's staged files %s: %v", staged.root, err)}
		}
		return nil
	}
	defer func() {
		for _, w := range discardStaged() {
			warn("%s", w)
		}
	}()
	// The mod as the PLAN resolved it - post-enrichment, and the identity the
	// readout already printed - rather than the ingest's own pre-enrichment
	// value, so the ID printed is the ID persisted.
	planned := plan.Mod
	planned.Variant = imported.Mod.Variant // #614: the entry the ingest resolved
	result.Mod = &planned
	result.LinkedSource = plan.LinkedSource
	result.AutoDetected = plan.AutoDetected
	result.Deployed = imported.FilesExtracted

	// The entry the tree commits to: the ingest's own key, moved onto the
	// identity the enrichment resolved (#644: the commit IS the rename the
	// enrichment used to make in the cache, after the ingest wrote there).
	finalKey := cache.Key{GameID: game.ID, SourceID: result.Mod.SourceID, ModID: result.Mod.ID, Version: result.Mod.Version, Variant: result.Mod.Variant}
	renames := ident.modID != result.Mod.ID || ident.version != result.Mod.Version

	resolvedFile := plan.resolvedFile

	// #139: stamp the resolved file's completion marker onto the staged
	// tree, so it commits with it. Non-fatal, and the FileIDs are recorded
	// on the row/ref below even if stamping fails - the row's file identity
	// is resolved either way; a missing marker only costs the one redundant
	// redownload every marker-less import always paid.
	result.FileIDs = []string{}
	if resolvedFile != nil {
		result.FileID = resolvedFile.ID
		result.FileIDs = []string{resolvedFile.ID}
		if err := markFileCompleteIn(staged.cache, staged.key, resolvedFile.ID); err != nil {
			warn("could not mark cache entry complete: %v", err)
		}
	}
	// #197 C1 fix: a DeployCompile ".exmodz" import retains its source under
	// RetainedFileID (the archive's own filename - importWithIdentity's
	// only stable identity), which is NEVER resolvedFile.ID (a real source
	// file ID, or nothing at all without --id). Without folding it into
	// FileIDs too, enabledMergeSources can never find this mod's retained
	// source - it silently never participates in any merge, forever, and is
	// invisible to update/verify since it's excluded from both sides of the
	// staleness fingerprint as well.
	if imported.RetainedFileID != "" && !slices.Contains(result.FileIDs, imported.RetainedFileID) {
		result.FileIDs = append(result.FileIDs, imported.RetainedFileID)
	}

	// The import readout is NOT emitted here: Ruling 18 makes it the plan's
	// (EmitImportArchiveReadout), so it prints once per user-level import
	// and names the identity this apply is about to persist.

	// The installer is built from the already-resolved method so both stay
	// consistent (and the profile file is only read once).
	linkMethod, err := s.GetEffectiveLinkMethod(ctx, game, profileName)
	if err != nil {
		return result, err
	}
	installer := s.newInstallerWithLinker(game, s.getLinker(linkMethod))
	if files, err := staged.cache.ListFiles(staged.key); err == nil {
		// #697: what the adapter keeps in the cache is not deployed.
		result.Deployed -= len(files) - len(withoutCacheOnly(installer.adapter, game, files))
	}

	// Force skips the conflict CHECK entirely, not merely the refusal - the
	// contract this flow has always had. The check reads the staged tree,
	// which is exactly what the commit puts in the cache (#644).
	if !opts.Force {
		conflicts, cerr := installer.conflictsIn(ctx, staged.cache, staged.key, game, result.Mod, profileName)
		switch {
		case cerr != nil:
			note(ImportArchiveNote, "Warning: could not check conflicts: %v", cerr)
		case !sameConflicts(conflicts, plan.Conflicts):
			// What was actually ingested conflicts differently from what the
			// plan promised, so the decision the caller made (or is about to
			// make) was made about a different set. Re-plan (#314, R-B3).
			return result, fmt.Errorf("%w: file conflicts changed since the plan was computed", ErrStalePlan)
		case len(conflicts) > 0 && !opts.AcceptConflicts:
			// The refusal's cleanup rides the typed error (#310 item 1); the
			// deferred discard then finds nothing left.
			return result, &ConflictError{Conflicts: conflicts, CleanupWarnings: discardStaged()}
		}
	}

	hooks, err := s.resolvedHooks(ctx, game, profileName)
	if err != nil {
		return result, err
	}
	runner, err := s.hookRunner(ctx)
	if err != nil {
		return result, err
	}
	hookCtx := hookContextFor(game)

	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.before_all", hooks.GetInstallBeforeAll()); err != nil {
		if !opts.Force {
			return result, fmt.Errorf("install.before_all hook failed: %w", err)
		}
		msg := fmt.Sprintf("install.before_all hook failed (forced): %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(HookEvent{Scope: scope(), Phase: InstallBeforeAllForced, Stage: "install.before_all", Detail: msg})
	}

	// The mod fields are set only AFTER install.before_all, which the
	// pre-lift tail ran with an empty mod scope, and cleared again before
	// install.after_all for the same reason.
	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = result.Mod.ID, result.Mod.Name, result.Mod.Version
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.before_each", hooks.GetInstallBeforeEach()); err != nil {
		if !opts.Force {
			return result, fmt.Errorf("install.before_each hook failed: %w", err)
		}
		msg := fmt.Sprintf("install.before_each hook failed (forced): %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(HookEvent{Scope: scope(), Phase: InstallBeforeEachForced, Stage: "install.before_each", Detail: msg})
	}

	// #644: every refusal has passed, so the staged tree becomes the cache
	// entry now - replacing the one it names, under the enrichment's
	// identity.
	// #702: importing another version leaves the installed one's entry.
	was, werr := s.GetInstalledMod(ctx, finalKey.SourceID, finalKey.ModID, game.ID, profileName)
	if werr != nil && !errors.Is(werr, domain.ErrModNotFound) {
		return result, fmt.Errorf("reading the installed mod: %w", werr)
	}
	if werr == nil {
		if err := installer.keepLinkedEdits(ctx, game, profileName, &was.Mod, s.cachedEntryDir(game, was), inOrLike(game, staged.cache, staged.key)); err != nil {
			return result, fmt.Errorf("import failed: %w", err)
		}
	}
	editNotes, err := s.keepEditsOverwritten(ctx, game, installer, finalKey, staged.path())
	for _, n := range editNotes {
		warn("%s", n)
	}
	if err != nil {
		return result, fmt.Errorf("import failed: %w", err)
	}
	created, err := staged.commit(ctx, gameCache, finalKey)
	if err != nil {
		return result, fmt.Errorf("import failed: %w", err)
	}
	result.Renamed = renames

	step(ImportArchiveDeploying, "Deploying to game directory...")
	// #607: the importer builds its own mod; the ref's stated type is the
	// plan's, and the deploy and the row route by it.
	result.Mod.ModType = plan.Mod.ModType
	if err := installer.Install(ctx, game, result.Mod, profileName); err != nil {
		for _, w := range s.discardFailedImportEntry(ctx, game, profileName, finalKey, created) {
			warn("%s", w)
		}
		return result, fmt.Errorf("deployment failed: %w", err)
	}
	// Only the files the deploy wrote are deployed (#466 review D7, #476):
	// a path it left in place is reported, not counted.
	result.Deployed = max(0, result.Deployed-installer.lastSkipped)
	if werr == nil && modCacheKey(game.ID, was.Mod) != finalKey {
		kept, err := s.setAsideLeft(ctx, game, modCacheKey(game.ID, was.Mod))
		if err != nil {
			kept = fmt.Sprintf("%v; they are still in lmm's cached copy of %s", err, was.Version)
		}
		if kept != "" {
			warn("%s", kept)
		}
	}

	installedMod := &domain.InstalledMod{
		Mod:          *result.Mod,
		ProfileName:  profileName,
		UpdatePolicy: domain.UpdateNotify,
		Enabled:      true,
		Deployed:     true,
		LinkMethod:   linkMethod,
		FileIDs:      result.FileIDs, // empty unless resolved against the source (#139)
	}
	if err := s.saveInstalledMod(ctx, installedMod); err != nil {
		return result, fmt.Errorf("failed to save mod: %w", err)
	}
	s.noteSourceClassification(ctx, game.ID, result.Mod) // #543
	// #514: the row exists now, so its files get a checksum. The import has
	// the archive in hand, so that is the archive's md5 - the value a
	// download of the same file records. Left empty, the row read NO
	// CHECKSUM, which only a re-download could fill, and a file its source
	// will not serve (the reason most imports happen) never could.
	for _, msg := range s.recordFileChecksums(ctx, result.Mod.SourceID, result.Mod.ID, game.ID, profileName, archiveChecksums(archivePath, result.FileIDs, warn)) {
		warn("%s", msg)
	}

	// v2 Phase 3 Ruling 16 (B): the same lazy profile creation the install
	// flows do, through the same helper - which compares with errors.Is
	// (this site used ==, so a wrapped ErrProfileNotFound would have fallen
	// through silently) and reports a read it could not answer instead of
	// treating it as "the profile is fine".
	pm := s.NewProfileManager()
	if err := ensureProfileExists(ctx, pm, game.ID, profileName); err != nil {
		// NEW-6 (v2 Phase 3 Ruling 16 (B) review): a cancellation here means
		// the profile was never created, so the completeProfileWrite below
		// is doomed to fail (UpsertMod's LoadProfile finds nothing) - report
		// it now, ahead of that doomed write, rather than a Note.
		if cerr := ctx.Err(); cerr != nil {
			return result, cerr
		}
		note(ImportArchiveProfileNote, "Warning: could not create profile: %v", err)
	}
	modRef := domain.ModReference{
		SourceID: result.Mod.SourceID,
		ModID:    result.Mod.ID,
		Version:  result.Mod.Version,
		FileIDs:  result.FileIDs,
	}
	fomodRec := fomodRecordOf(cmpFomod(imported.fomod))
	// Ruling 16 (A): the DB row is already saved, so the profile ref that
	// completes it is written even under a cancelled ctx; the cancellation
	// itself is then fatal rather than a Note.
	if err := completeProfileWrite(ctx, func(ctx context.Context) error {
		return pm.upsertMod(ctx, game.ID, profileName, modRef, fomodRec)
	}); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return result, cerr
		}
		// Non-fatal (ruling 9: today this can only be a LOCKED ref, #143).
		note(ImportArchiveProfileNote, "Warning: could not update profile: %v", err)
	}

	// #197 I3/C1 fix: a DeployCompile ".exmodz" import deploys zero files of
	// its own (validate+retain only) - without this, the imported mod's
	// content never reaches the game directory until some OTHER flow happens
	// to sync the merged pak.
	//
	// Ruling 8: MergedPakSynced is set from the sync HAVING RUN, inside the
	// branch that ran it - syncMergedPak returns immediately for a
	// non-DeployCompile game, so the call is guarded by the same predicate
	// rather than re-derived from game.DeployMode next to the assignment,
	// where the two could drift apart.
	// #616: the game's plugin list follows every import, compile game or
	// not, and before the install hooks below, so they see the final list.
	ctx = s.syncPluginListBeforeHooks(ctx, game, profileName)
	if game.DeployMode == domain.DeployCompile {
		if syncWarnings, syncErr := s.syncMergedPak(ctx, game, profileName); syncErr != nil {
			warn("could not sync merged pak: %v", syncErr)
		} else {
			result.MergedPakSynced = true
			for _, w := range syncWarnings {
				warn("%s", w)
			}
		}
	} else {
		if res, _ := pluginListSyncedOn(ctx, game.ID, profileName); res != nil {
			for _, w := range res.warnings() {
				warn("%s", w)
			}
		}
		orders, _ := loadOrdersSyncedOn(ctx, game.ID, profileName)
		for _, w := range loadOrderWarnings(orders) {
			warn("%s", w)
		}
	}

	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = result.Mod.ID, result.Mod.Name, result.Mod.Version
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.after_each", hooks.GetInstallAfterEach()); err != nil {
		result.HookWarnings = append(result.HookWarnings, fmt.Sprintf("install.after_each hook failed: %v", err))
	}
	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = "", "", ""
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.after_all", hooks.GetInstallAfterAll()); err != nil {
		result.HookWarnings = append(result.HookWarnings, fmt.Sprintf("install.after_all hook failed: %v", err))
	}

	// #476: the files the import left for another game, and any original
	// it could not put back, are this flow's to report.
	s.takeCaptureWarnings(game.ID, OpImport, ImportArchiveWarning, &result.Warnings, emit)
	return result, nil
}

// archiveChecksums gives every one of fileIDs the md5 of the archive at
// path: each is a file ID this one archive was recorded under (#514). A
// hashing failure is reported through warn and records nothing - the import
// itself succeeded, and the row is only as it was before.
func archiveChecksums(path string, fileIDs []string, warn func(string, ...any)) []fileChecksum {
	if len(fileIDs) == 0 {
		return nil
	}
	sum, err := md5File(path)
	if err != nil {
		warn("could not checksum %s: %v", filepath.Base(path), err)
		return nil
	}
	checksums := make([]fileChecksum, 0, len(fileIDs))
	for _, id := range fileIDs {
		checksums = append(checksums, fileChecksum{fileID: id, checksum: sum})
	}
	return checksums
}

// discardFailedImportEntry removes the cache entry an import committed
// when its deploy then failed (#644): only an entry the commit created
// (never one it replaced, which another profile may deploy), and only
// while nothing deployed from it is recorded - a deploy that broke off
// with files still linked keeps the entry they point into. It returns
// what it could not remove.
func (s *Service) discardFailedImportEntry(ctx context.Context, game *domain.Game, profileName string, k cache.Key, created bool) []string {
	if !created {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	if records, err := s.db.DeployedFileRecordsForMod(ctx, game.ID, profileName, k.SourceID, k.ModID); err != nil || len(records) > 0 {
		return nil
	}
	if err := s.GetGameCache(game).Delete(k); err != nil {
		s.logger().Warn("removing a failed import's cache entry", "mod", k.ModID, "version", k.Version, "err", err)
		return []string{fmt.Sprintf("could not remove the failed import's cache entry %s@%s: %v", k.ModID, k.Version, err)}
	}
	return nil
}

// enrichImportedMod folds the source's metadata into imported when the
// caller pinned a real source and mod ID (--id/--source), and returns the
// mod the source described (nil when it was not asked or did not answer)
// and the source file this archive corresponds to (#139), or nil. An
// install from a file (#535) resolves its file and version itself
// (identifyInstallArchive), so it gets the source's mod and nothing else. Every failure
// here is a warning and never fatal: an unconfigured source, an offline
// metadata fetch and a failed file listing each leave the import to proceed
// under the archive's own detected identity.
//
// It runs at PLAN time (#314): it is a pure read, and it is what finalises
// the identity and version the plan's readout prints and the apply persists.
// Its "Fetching metadata from..." progress line is therefore NOT emitted
// from here - a plan emits nothing - but rendered from the plan alongside
// the readout (EmitImportArchiveReadout / importEnrichmentRuns).
func (s *Service) enrichImportedMod(ctx context.Context, game *domain.Game, archivePath string, imported *domain.Mod, opts ImportArchiveOptions, warn func(string, ...any)) (*domain.Mod, *domain.DownloadableFile) {
	if !importPinsRealSource(opts) {
		return nil, nil
	}

	sourceGameID, ok := game.SourceIDs[opts.SourceID]
	if !ok {
		warn("source %s is not configured for this game; skipping metadata fetch", opts.SourceID)
		return nil, nil
	}

	mod, err := s.GetMod(ctx, opts.SourceID, sourceGameID, opts.ModID)
	if err != nil {
		warn("could not fetch metadata: %v", err)
		return nil, nil
	}

	// Apply metadata from source, keeping local file info.
	imported.Name = mod.Name
	imported.Author = mod.Author
	imported.Summary = mod.Summary
	imported.SourceURL = mod.SourceURL
	imported.PictureURL = mod.PictureURL
	imported.ManualOnly = mod.ManualOnly       // #543: the source's own classification
	imported.Distributable = mod.Distributable // #627: and its explicit word the other way
	if opts.InstallFromFile {
		return mod, nil
	}
	if mod.Version != "" && imported.Version == VersionUnknown {
		imported.Version = mod.Version
	}

	// #139: resolve which of the source's files this archive is (exact
	// filename first, else the sole file at the imported version - the user
	// asserted the mod identity via --id), so the cache entry can be
	// marker-stamped and the row records real FileIDs. Non-fatal: an
	// offline/failed listing keeps today's marker-less import.
	file, ferr := s.resolveImportedFile(ctx, game, opts.SourceID, mod, filepath.Base(archivePath), imported.Version, true)
	if ferr != nil {
		warn("could not resolve source file for archive: %v", ferr)
		return mod, nil
	}
	if file == nil {
		return mod, nil
	}
	// The matched file's own version is authoritative - adopt it so the
	// cache entry, DB row, and marker all agree with what future source-side
	// resolutions will report.
	if file.Version != "" && file.Version != imported.Version {
		imported.Version = file.Version
	}
	return mod, file
}

// sameConflicts reports whether two conflict lists describe the same set,
// order-independent: the plan derives its list from the archive's sorted
// member paths and the apply's from the cache entry's own walk order, so
// comparing them positionally would flag a difference that is not one.
func sameConflicts(got, want []Conflict) bool {
	if len(got) != len(want) {
		return false
	}
	key := func(c Conflict) string {
		return c.RelativePath + "\x00" + c.CurrentSourceID + "\x00" + c.CurrentModID
	}
	seen := make(map[string]int, len(want))
	for _, c := range want {
		seen[key(c)]++
	}
	for _, c := range got {
		k := key(c)
		if seen[k] == 0 {
			return false
		}
		seen[k]--
	}
	return true
}
