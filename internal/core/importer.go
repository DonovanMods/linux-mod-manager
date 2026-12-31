package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/google/uuid"
)

// ImportOptions configures the import operation
type ImportOptions struct {
	SourceID    string // Explicit source (empty = auto-detect or "local")
	ModID       string // Explicit mod ID (empty = auto-detect or generate)
	ProfileName string // Target profile

	// fomod is what a FOMOD installer in the archive is installed with
	// (#614); the zero value records no choices. Set by the service flows
	// that know the target profile and the caller's answers.
	fomod fomodInput
	// treeFileID is the source file the archive is (#610): its file list
	// and patches (fomod's, picked by forFile) apply to the archive's tree
	// after the resolve, and name its variant. Empty applies none.
	treeFileID string
	// entryFor, when set, names the cache entry the ingest commits to from
	// the one its identity and tree name (#639): the entry the archive's
	// set of source files is, never another set's of the same version.
	// Nil keeps that key.
	entryFor func(cache.Key) cache.Key
	// stage holds the ingested tree outside the cache (#644): the ingest
	// commits nothing, and ImportResult.staged is the tree, for the flow to
	// commit (stagedEntry.commit) once every refusal has passed - so a
	// refused import or update never changes an entry it would have
	// written over, another profile's included.
	stage bool
	// onExtract, when set, is called once, right before the ingest
	// extracts the archive (#664) - never for one it copies or keeps
	// whole. An update from a file reports its extracting step with it.
	onExtract func()
}

// entry is k, or the entry entryFor names for it.
func (o ImportOptions) entry(k cache.Key) cache.Key {
	if o.entryFor == nil {
		return k
	}
	return o.entryFor(k)
}

// ImportResult contains the outcome of importing a local mod
type ImportResult struct {
	Mod            *domain.Mod `json:"mod,omitempty"`
	FilesExtracted int         `json:"files_extracted"`
	LinkedSource   string      `json:"linked_source"` // "nexusmods", "local", etc.
	AutoDetected   bool        `json:"auto_detected"` // true if source/ID was parsed from filename
	// RetainedFileID is the identity importWithIdentity used to key a
	// retained compile source (cache.RetainedSourceName) - only set for the
	// DeployCompile ".exmodz" branch, where it is the archive's own
	// filename (importWithIdentity has no other stable identity to retain
	// under; see that branch's own doc comment). Callers MUST fold this into
	// the InstalledMod/ModReference's FileIDs (#197 C1 fix):
	// enabledMergeSources walks FileIDs to find each mod's retained source,
	// and a row whose FileIDs never includes this value is invisible to
	// every future merge - silently, forever, since it is also excluded
	// from the staleness fingerprint on both sides of the comparison. Empty
	// for every other deploy mode.
	RetainedFileID string `json:"retained_file_id,omitempty"`

	// fomod is the FOMOD resolve outcome when the archive was an installer
	// (#614): Mod.Variant is its variant, and the flow records its choices.
	fomod *fomodResolved
	// staged is the ingested tree when ImportOptions.stage held it outside
	// the cache, at Mod's key; nil otherwise.
	staged *stagedEntry
}

// stagedEntry is an ingest's tree held outside the cache until its flow
// commits it (#644: ImportOptions.stage). It is laid out as a cache entry
// of a private cache rooted in the staging directory, so a flow reads it -
// lists its files, asks its conflicts, stamps its markers - as it reads
// the entry it becomes.
type stagedEntry struct {
	// root is the staging directory; removing it discards the tree.
	root string
	// cache is the private cache rooted at root.
	cache *cache.Cache
	// key is the key the tree is staged at.
	key cache.Key
}

// path is the staged tree's directory.
func (st *stagedEntry) path() string { return st.cache.ModPath(st.key) }

// commit moves the staged tree into c as k's entry - replacing the entry
// k names, never another key's (cache.Claim), and never anything at k's
// path that is not a directory - and reports whether that entry did not
// exist until now - what a failed flow may discard, never an entry it
// found (#639). discard still owns the staging directory either way.
func (st *stagedEntry) commit(ctx context.Context, c *cache.Cache, k cache.Key) (created bool, err error) {
	dst := c.ModPath(k)
	if info, err := os.Lstat(dst); err == nil && !info.IsDir() {
		return false, fmt.Errorf("%s is not a cache entry", dst)
	}
	if err := c.Claim(k); err != nil {
		return false, err
	}
	created = entryAbsent(dst)
	staging := dst + ".staging"
	if err := os.RemoveAll(staging); err != nil {
		return false, fmt.Errorf("clearing staging cache: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, fmt.Errorf("creating cache directory: %w", err)
	}
	if err := stagedRename(st.path(), staging); err != nil {
		// A staging root on another filesystem than the cache.
		if err := copyDir(ctx, st.path(), staging); err != nil {
			_ = os.RemoveAll(staging)
			return false, fmt.Errorf("moving to cache: %w", err)
		}
	}
	// #702: the tree is the archive's own content, all of it.
	if err := cache.RecordSums(staging, dst, nil); err != nil {
		_ = os.RemoveAll(staging)
		return false, err
	}
	if err := commitStagedCache(k, dst, staging); err != nil {
		_ = os.RemoveAll(staging)
		return false, err
	}
	return created, nil
}

// stagedRename moves a staged tree beside its cache entry: os.Rename, a
// variable only so a test can make it fail as a rename across filesystems
// does, which commit answers with a copy.
var stagedRename = os.Rename

// discard removes the staging directory and whatever tree is left in it.
// Safe on a nil entry and after a commit.
func (st *stagedEntry) discard() error {
	if st == nil {
		return nil
	}
	return os.RemoveAll(st.root)
}

// entryAbsent reports that nothing lives at path: a commit there creates
// its entry (stagedEntry.commit).
func entryAbsent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// Importer handles importing mods from local archive files
type Importer struct {
	cache     *cache.Cache
	extractor *Extractor
	// log carries the ingest's own diagnostics - today, the BepInEx
	// archive-root normaliser's "I could not place this layout" warning
	// (#358), which has no result field to ride on (the PLAN carries it
	// where a frontend can still act on it; this is the record for an
	// import that ran anyway). Never nil: NewImporter discards by default,
	// matching Installer.
	log *slog.Logger
	// stagingRoot is where archives are extracted before being committed to the
	// cache. Empty means fall back to $TMPDIR — see newStagingDir.
	stagingRoot string
	// resolveMergeCompiler resolves a DeployCompile game's MergeCompiler
	// (#197), consulted for every import into such a game (#256: it answers
	// the native/convertible format questions too). Since U2 (#412) that is
	// the game's ADAPTER - it used to be a walk over every source the game
	// mapped, because importWithIdentity has no per-archive source pinned
	// the way DownloadModToCache does.
	//
	// It stays a func field rather than becoming adapter.Compiler(i.adapter)
	// because nil is a distinct, load-bearing state: an Importer built via
	// the standalone NewImporter (no Service context) carries the identity
	// adapter, which is indistinguishable from a generic game's, and a
	// DeployCompile import through such an Importer must fail loud rather
	// than silently cache an unvalidated archive.
	resolveMergeCompiler func(game *domain.Game) (adapter.MergeCompiler, error)
	// adapter is the game adapter whose NormalizeArchive decides how an
	// extracted archive is laid out inside the cache entry (#353). Never
	// nil: NewImporter defaults it to the built-in identity, which is
	// exactly what every import did before the seam existed, and
	// Service.newImporter replaces it with the game's resolved adapter.
	adapter adapter.GameAdapter
	// claimArchive refuses an extracted archive that some OTHER registered
	// adapter recognises as unmistakably its own (#359/#413 - a BepInEx
	// plugin going into a game with no BepInEx). It is a func field rather
	// than a call on i.adapter because the question is asked of the
	// REGISTRY, which only a Service holds; a standalone NewImporter leaves
	// it nil and makes no such refusal, exactly as it makes none of the
	// other Service-scoped checks.
	claimArchive func(game *domain.Game, modName string, members []string) error
	// resolveFomod is the FOMOD resolve step (#614), run on the extracted
	// tree before the adapter's layout. Nil for a standalone NewImporter,
	// which has no service to run it with: such an archive is cached as
	// extracted, as before.
	resolveFomod func(mod *domain.Mod, archiveName, tree string, in fomodInput) (*fomodResolved, error)
	// applyTree is the tree-inputs step (#610, Service.applyTreeInputs):
	// a file list and patches, after the resolve.
	applyTree func(mod *domain.Mod, fileID, tree string, in domain.TreeInputs) error
}

// NewImporter creates a new Importer that stages extraction in the OS temp
// dir. Prefer the service-backed importer (Service.newImporter, reached
// through the import flows), which stages under the data dir instead.
func NewImporter(cache *cache.Cache) *Importer {
	return &Importer{
		cache:     cache,
		extractor: NewExtractor(),
		log:       slog.New(slog.DiscardHandler),
		adapter:   adapter.Generic{},
	}
}

// newImporter creates an Importer for game, staging archive extraction under
// the service's data dir rather than $TMPDIR. Unexported with the archive-
// import lift (#291): ScanLocal/PlanAdopt/ApplyAdopt/ImportArchive are
// production's only callers, and a frontend reaches an import through one of
// those.
func (s *Service) newImporter(game *domain.Game) *Importer {
	imp := NewImporter(s.GetGameCache(game))
	imp.stagingRoot = s.stagingRoot()
	imp.resolveMergeCompiler = s.adapterCompiler
	imp.claimArchive = s.requireAdapterClaim
	imp.resolveFomod = s.resolveFomod
	imp.applyTree = func(mod *domain.Mod, fileID, tree string, in domain.TreeInputs) error {
		return s.applyTreeInputs(game, mod, fileID, tree, in)
	}
	imp.log = s.logger()
	// #353: a resolution failure here (a games.yaml naming an adapter this
	// build does not ship) is reported by the flow's own AdapterFor call,
	// which every import path makes before it reaches an Importer; falling
	// back to the identity keeps this constructor error-free rather than
	// inventing a second, quieter failure channel for the same fault.
	if a, err := s.AdapterFor(game); err == nil {
		imp.adapter = a
	}
	return imp
}

// importIdentity is the cache identity Import keys an archive's entry by,
// derived from the archive's filename and the caller's explicit linking.
type importIdentity struct {
	sourceID     string
	modID        string
	version      string
	autoDetected bool
	// minted reports that modID is a freshly generated uuid rather than a
	// value derived from the filename or the options - so the identity is
	// NOT reproducible across calls, and by construction cannot name a
	// cache entry that already existed (see ImportArchive's refusal
	// cleanup, which is the only caller that asks).
	minted bool
}

// resolveImportIdentity derives the identity Import will cache filename
// under: the caller's explicit --source/--id pair, else a NexusMods
// filename pattern, else a pure-local mod under a freshly minted uuid.
// Extracted from Import so ImportArchive can ask - BEFORE Import runs -
// whether the entry Import is about to (re)create already existed.
//
// Every branch but the minted one is a pure function of filename and opts;
// calling this twice for the same archive therefore reproduces the same
// identity except where minted is true.
func resolveImportIdentity(filename string, opts ImportOptions) importIdentity {
	nameNoExt := strings.TrimSuffix(filename, filepath.Ext(filename))
	versionOrUnknown := func() string {
		if v := domain.ExtractVersionFromName(nameNoExt); v != "" {
			return v
		}
		return VersionUnknown
	}

	if opts.SourceID != "" && opts.ModID != "" {
		// Explicit linking provided
		return importIdentity{sourceID: opts.SourceID, modID: opts.ModID, version: versionOrUnknown()}
	}
	if parsed := ParseNexusModsFilename(filename); parsed != nil {
		// Auto-detected from filename. Still local until verified via API.
		return importIdentity{sourceID: domain.SourceLocal, modID: parsed.ModID, version: parsed.Version, autoDetected: true}
	}
	// No pattern - pure local mod
	return importIdentity{sourceID: domain.SourceLocal, modID: uuid.New().String(), version: versionOrUnknown(), minted: true}
}

// importWithIdentity imports a mod from a local archive file, under a
// CALLER-SUPPLIED identity - the one PlanImportArchive already resolved
// (#314). It matters for an unlinked archive, whose identity is a freshly
// minted uuid: letting the ingest mint its own would give the apply a
// different ID from the one the plan printed and the frontend prompted
// about (Ruling 18). For every other identity the resolution is a pure
// function of filename and opts, so passing it in changes nothing.
//
// The exported Import this used to sit behind (a one-line delegate calling
// resolveImportIdentity itself) lost its last production caller in the same
// change: every production import site resolves its own identity up front
// and calls this directly. It was removed rather than kept as a redundant
// wrapper (Global Constraint: an export whose last external caller a task
// removes is unexported or deleted in that task); ImportForTest
// (export_test.go) reproduces its exact behavior for core's own tests.
func (i *Importer) importWithIdentity(ctx context.Context, archivePath string, game *domain.Game, opts ImportOptions, ident importIdentity) (result *ImportResult, err error) {
	// Validate archive exists
	if _, err := os.Stat(archivePath); err != nil {
		return nil, fmt.Errorf("archive not found: %w", err)
	}

	filename := filepath.Base(archivePath)

	sourceID, modID, version, autoDetected := ident.sourceID, ident.modID, ident.version, ident.autoDetected

	// c is the cache the ingest writes: the real one, or - staged (#644) -
	// a private one in the staging root, handed to the flow to commit.
	c := i.cache
	var staged *stagedEntry
	if opts.stage {
		root, err := newStagingDir(i.stagingRoot, importEntryStagingPrefix+"*")
		if err != nil {
			return nil, err
		}
		staged = &stagedEntry{root: root, cache: cache.New(root)}
		c = staged.cache
		defer func() {
			if err != nil {
				_ = staged.discard()
			}
		}()
	}

	var modName string
	var fileCount int
	var retainedFileID string
	var resolved *fomodResolved
	// committed is the entry the ingest wrote (#639: ImportOptions.entry).
	var committed cache.Key

	// #256: whether filename is the game's NATIVE merge format
	// (mc.IsNativeMergeSource - the seam-routed successor to core's static
	// ".exmodz" test) or a convertible artifact (mc.IsConvertibleArtifact)
	// is the compile adapter's call, so the compiler is resolved up front
	// for EVERY DeployCompile import, and a resolution failure is a hard
	// error for every one of them - not just the native case the old
	// static test could single out. Falling through instead would be
	// unsafe: with no compiler, core cannot tell a native merge archive
	// from anything else, and the legacy extract path CONTENT-SNIFFS zip
	// magic (detectFormatFromPath), so a real, zip-backed native archive
	// would be silently extracted and cached without ValidateSource -
	// exactly the "never silently cache an unvalidated native archive"
	// invariant the resolver error protects. This supersedes #221 I1's
	// import-side pak fall-through: that was safe only while core itself
	// knew which files were native. (The DOWNLOAD path's I1 fall-through
	// stands - a raw pak for a game that cannot compile is still a legal
	// download.) The resolver error names the fix - set `adapter:` to one
	// that compiles - which is accurate for any import into a compile game
	// whose adapter cannot.
	//
	// A NIL RESOLVER fails the same way for the same reason, with its own
	// message: core.NewImporter (no Service context) cannot answer the
	// format question for ANY file, and there is a correct importer to use
	// instead. Production only ever constructs the service-backed importer;
	// this path is reachable only by direct core.NewImporter use.
	var mc adapter.MergeCompiler
	if game.DeployMode == domain.DeployCompile {
		if i.resolveMergeCompiler == nil {
			return nil, fmt.Errorf("game %q requires DeployCompile to import %q, but this Importer was constructed without service context (via core.NewImporter, not the service-backed importer) and has no compiler resolver to consult - import via the service-backed importer instead", game.ID, filename)
		}
		var mcErr error
		if mc, mcErr = i.resolveMergeCompiler(game); mcErr != nil {
			return nil, mcErr
		}
	}
	// #314: which branch this archive takes is answered ONCE, by the
	// function PlanImportArchive consults too, so a plan and this ingest
	// cannot disagree about what an archive contributes.
	kind := classifyImportArchive(game, mc, filename)
	convertEligiblePak := kind == importKindConvertPak

	// Handle based on game's deploy mode
	switch kind {
	case importKindMergeSource, importKindConvertPak:
		// Validate mode (#197): importWithIdentity has no real source file
		// ID the way a download does (DownloadableFile.ID is resolved
		// later, outside importWithIdentity, only when --id was given), so
		// the retained source is keyed by the archive's own filename
		// instead - stable across re-imports of the same name, and the
		// ONLY identity importWithIdentity ever has for this content.
		if err := mc.ValidateSource(archivePath); err != nil {
			return nil, fmt.Errorf("validating %s: %w", filename, err)
		}

		modName = importedModName(game, kind, filename, version, nil)

		committed = opts.entry(cache.Key{GameID: game.ID, SourceID: sourceID, ModID: modID, Version: version})
		cacheMod := &domain.Mod{ID: modID, SourceID: sourceID, Version: version, GameID: game.ID, Variant: committed.Variant}
		cachePath, stagePath, err := prepareUnseededStaging(c, game, cacheMod)
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(stagePath) //nolint:errcheck

		if err := os.MkdirAll(stagePath, 0755); err != nil {
			return nil, fmt.Errorf("preparing cache staging: %w", err)
		}
		retainedPath := filepath.Join(stagePath, cache.RetainedSourceName(filename))
		if err := copyFileStreaming(archivePath, retainedPath); err != nil {
			return nil, fmt.Errorf("retaining %s: %w", filename, err)
		}
		// pak (#221): ALSO keep a deployable copy as the sole member, so the
		// default state is raw-deploy until the first successful merge
		// flips the manifest - mirrors DownloadModToCache's identical
		// widening. exmodz keeps fileCount 0 (#197: merged-only, no per-mod
		// deployment artifact).
		if convertEligiblePak {
			deployablePath := filepath.Join(stagePath, filename)
			if err := copyFileStreaming(archivePath, deployablePath); err != nil {
				return nil, fmt.Errorf("staging deployable pak %s: %w", filename, err)
			}
			fileCount = 1
		}
		if err := commitStagedCache(committed, cachePath, stagePath); err != nil {
			return nil, err
		}
		retainedFileID = filename
	case importKindCopy:
		// Copy mode: just copy the file as-is to cache (don't extract)
		modName = importedModName(game, kind, filename, version, nil)

		entryKey := opts.entry(cache.Key{GameID: game.ID, SourceID: sourceID, ModID: modID, Version: version})
		committed = entryKey
		cachePath := c.ModPath(entryKey)

		// Remove existing cache if present (re-import case) - only this
		// key's own entry, never a colliding key's (#614). A failed removal
		// can leave stale content that an otherwise successful copy would not
		// expose, so surface it instead of relying on a later write to fail.
		if err := c.Claim(entryKey); err != nil {
			return nil, err
		}
		// #678: read before the removal below, so a re-import restores the
		// entry's first commit time (its stamp, or its modification time
		// for an entry from before stamps); a new entry is committed now.
		firstCommit, existed := cache.PreviousCommit(cachePath)
		if !existed {
			firstCommit = time.Now()
		}
		if err := os.RemoveAll(cachePath); err != nil {
			return nil, fmt.Errorf("removing existing cache directory: %w", err)
		}
		if err := os.MkdirAll(cachePath, 0755); err != nil {
			return nil, fmt.Errorf("creating cache directory: %w", err)
		}
		if err := cache.StampKey(cachePath, entryKey); err != nil {
			return nil, err
		}
		if err := cache.MarkCommitted(cachePath, firstCommit); err != nil {
			return nil, err
		}

		// Copy the file to cache using streaming to avoid memory spikes
		destPath := filepath.Join(cachePath, filename)
		if err := copyFileStreaming(archivePath, destPath); err != nil {
			return nil, fmt.Errorf("copying to cache: %w", err)
		}
		fileCount = 1
	default:
		// Extract mode: validate and extract the archive
		if !i.extractor.CanExtract(archivePath) {
			return nil, fmt.Errorf("%w: %s", ErrUnsupportedArchive, filepath.Ext(archivePath))
		}

		// Extract to a staging directory first
		tempDir, err := newStagingDir(i.stagingRoot, "lmm-import-*")
		if err != nil {
			return nil, err
		}
		defer func() {
			if cerr := os.RemoveAll(tempDir); err == nil && cerr != nil {
				err = fmt.Errorf("removing temp directory: %w", cerr)
			}
		}()

		// The extraction checks the staging filesystem's free space; the
		// cache's is checked here too when it is another one, since the
		// tree is then copied rather than renamed into it (#658).
		realEntry := i.cache.ModPath(cache.Key{GameID: game.ID, SourceID: sourceID, ModID: modID, Version: version})
		if err := i.extractor.preflightOtherFilesystem(ctx, archivePath, tempDir, realEntry); err != nil {
			return nil, err
		}

		extractedPath := filepath.Join(tempDir, "extracted")
		if opts.onExtract != nil {
			opts.onExtract()
		}
		if err := i.extractor.Extract(ctx, archivePath, extractedPath); err != nil {
			return nil, fmt.Errorf("extracting archive: %w", err)
		}

		// #314/#353: the mod name is derived ONCE, off the archive's own
		// shape, BEFORE the BepInEx normalisation and BEFORE the adapter is
		// allowed to move anything - the same rule (modNameFromMembers) and
		// the same pre-rewrite content PlanImportArchive derives from, so
		// the plan and this ingest name the mod identically and hand
		// NormalizeArchive the same ModName. Deriving it after either
		// rewrite would make the name a function of that rewrite's own
		// output, which is both circular for an adapter that consults
		// ModName and a plan/ingest disagreement (I1). A normalised shape-A
		// tree has BepInEx as its sole top-level directory, and
		// DetectModName's "one top-level directory names the mod" rule
		// would otherwise name every plugin "BepInEx".
		modName = DetectModName(game, extractedPath, filename)

		// #353: the game's adapter lays the extracted tree out. It runs
		// against the PRISTINE extracted tree - this staging directory
		// holds exactly this archive's members - and before the move into
		// the cache, so the cache entry, whose layout IS the game
		// directory's layout, is already correct for every later deploy.
		//
		// The refusal PlanImportArchive makes is repeated here because a
		// caller can reach the ingest without planning first (#359). It
		// lands before the cache commit, so nothing is deployed and nothing
		// is recorded.
		// #614: a FOMOD installer becomes the tree its choices install,
		// after the name is derived (the plan names it from the archive)
		// and before the adapter lays it out.
		if i.resolveFomod != nil {
			fx := opts.fomod
			if fx.archiveMD5 == nil {
				// #609: hashed only if a pinned replay asks.
				fx.archiveMD5 = archiveSum("", archivePath)
			}
			if resolved, err = i.resolveFomod(&domain.Mod{ID: modID, SourceID: sourceID, Name: modName, Version: version, GameID: game.ID}, filename, extractedPath, fx); err != nil {
				return nil, err
			}
		}
		// #610: the file's list and patches, as an acquire applies them.
		if tree := opts.fomod.forFile(opts.treeFileID).tree; opts.treeFileID != "" && !tree.IsZero() && i.applyTree != nil {
			if err := i.applyTree(&domain.Mod{ID: modID, SourceID: sourceID, Name: modName, Version: version, GameID: game.ID}, opts.treeFileID, extractedPath, tree); err != nil {
				return nil, err
			}
			fomodPart := ""
			if resolved != nil {
				fomodPart = resolved.variant
			}
			withTree := fomodResolved{}
			if resolved != nil {
				withTree = *resolved
			}
			withTree.variant = treeInputsVariant(fomodPart, map[string]domain.TreeInputs{opts.treeFileID: tree})
			resolved = &withTree
		}

		layout, err := i.layoutExtracted(game, modName, extractedPath)
		if err != nil {
			return nil, err
		}
		for _, w := range layout.Warnings {
			i.log.Warn(w, "archive", filename, "game", game.ID)
		}

		// Move extracted files to cache, stamped as this key's entry (#614),
		// a FOMOD's under its resolved variant.
		entryKey := cache.Key{GameID: game.ID, SourceID: sourceID, ModID: modID, Version: version}
		if resolved != nil {
			entryKey.Variant = resolved.variant
		}
		entryKey = opts.entry(entryKey)
		committed = entryKey
		cachePath := c.ModPath(entryKey)
		if err := os.MkdirAll(filepath.Dir(cachePath), 0755); err != nil {
			return nil, fmt.Errorf("creating cache directory: %w", err)
		}
		if err := cache.StampKey(extractedPath, entryKey); err != nil {
			return nil, err
		}

		// Remove existing cache if present (re-import case) - only this
		// key's own entry, never a colliding key's (#614).
		if err := c.Claim(entryKey); err != nil {
			return nil, err
		}
		if err := os.RemoveAll(cachePath); err != nil {
			return nil, fmt.Errorf("removing existing cache for re-import: %w", err)
		}

		if err := os.Rename(extractedPath, cachePath); err != nil {
			// If rename fails (cross-device), fall back to copy
			if err := copyDir(ctx, extractedPath, cachePath); err != nil {
				return nil, fmt.Errorf("moving to cache: %w", err)
			}
		}

		// Count extracted files
		files, err := c.ListFiles(entryKey)
		if err != nil {
			return nil, fmt.Errorf("listing cached files: %w", err)
		}
		fileCount = len(files)
	}

	mod := &domain.Mod{
		ID:       modID,
		SourceID: sourceID,
		Name:     modName,
		Version:  version,
		GameID:   game.ID,
	}
	// The entry written: the resolved installer's variant (#614), or the
	// file-set entry entryFor named (#639).
	mod.Variant = committed.Variant

	if staged != nil {
		staged.key = committed
	}
	return &ImportResult{
		Mod:            mod,
		FilesExtracted: fileCount,
		LinkedSource:   sourceID,
		AutoDetected:   autoDetected,
		RetainedFileID: retainedFileID,
		fomod:          resolved,
		staged:         staged,
	}, nil
}

// matchImportedFile picks the source file an imported archive corresponds
// to (#139): exact FileName match first, then - only when allowVersionFallback
// is set (the --id archive path, where the user asserted the mod identity) -
// the sole file carrying the imported version. Any ambiguity (several
// candidates) resolves to nil rather than a guess: a marker stamped with the
// wrong file ID is worse provenance than no marker at all. version "" and
// the importer's "unknown" sentinel never version-match. A file whose ID the
// cache layer cannot round-trip through a marker filename
// (cache.VerifiableFileID) is no candidate at all: stamping it would
// silently no-op and HasFileIDs could never verify it, so recording it buys
// nothing.
func matchImportedFile(files []domain.DownloadableFile, archiveFilename, version string, allowVersionFallback bool) *domain.DownloadableFile {
	var exact *domain.DownloadableFile
	for i := range files {
		if files[i].FileName != archiveFilename || !cache.VerifiableFileID(files[i].ID) {
			continue
		}
		if exact != nil {
			return nil
		}
		exact = &files[i]
	}
	if exact != nil {
		return exact
	}
	if !allowVersionFallback || version == "" || version == VersionUnknown {
		return nil
	}
	var byVersion *domain.DownloadableFile
	for i := range files {
		if files[i].Version != version || !cache.VerifiableFileID(files[i].ID) {
			continue
		}
		if byVersion != nil {
			return nil
		}
		byVersion = &files[i]
	}
	return byVersion
}

// resolveImportedFile resolves the source file an imported archive
// corresponds to (#139): sourceMod is the already-fetched source mod (the
// import flow fetched it for metadata enrichment or scan matching), version
// the version the import recorded locally. Matching follows
// matchImportedFile's rules; a clean no-match or ambiguity is (nil, nil), an
// error only reports a failed source listing - callers treat it as
// non-fatal and keep the import marker-less. Unexported with the archive-
// import lift (#291): PlanAdopt and ImportArchive are its only callers.
func (s *Service) resolveImportedFile(ctx context.Context, game *domain.Game, sourceID string, sourceMod *domain.Mod, archiveFilename, version string, allowVersionFallback bool) (*domain.DownloadableFile, error) {
	files, err := s.GetModFiles(withFreshFileLists(ctx), game, sourceID, sourceMod) // #676: matched against a file in hand - the source's own list
	if err != nil {
		return nil, fmt.Errorf("listing source files: %w", err)
	}
	return matchImportedFile(files, archiveFilename, version, allowVersionFallback), nil
}

// markImportedFileComplete stamps fileID's completion marker - with the
// entry's member manifest - onto mod's import-written cache entry (#139), so
// the file-granular cache-first guards (Cache.HasFileIDs) recognize the
// entry instead of forcing one redundant redownload, and provenance-based
// undeploy narrowing can attribute its members. Import writes the cache
// directly (no staging commit), so the marker is stamped after the fact;
// the members are whatever the entry actually holds.
//
// The exported wrapper this replaced was removed with the archive-import
// lift (#291): ApplyAdopt and ImportArchive call it from inside their own
// beginOp, and core's tests reach it through MarkImportedFileCompleteForTest.
func (s *Service) markImportedFileComplete(ctx context.Context, game *domain.Game, mod *domain.Mod, fileID string) error {
	return markFileCompleteIn(s.GetGameCache(game), modCacheKey(game.ID, *mod), fileID)
}

// markFileCompleteIn stamps fileID's completion marker, every member of the
// entry k in c attributed to it, into that entry - the real cache's, or a
// staged tree's (#644).
func markFileCompleteIn(c *cache.Cache, k cache.Key, fileID string) error {
	members, err := c.ListFiles(k)
	if err != nil {
		return fmt.Errorf("listing cache members: %w", err)
	}
	return cache.MarkFileCompleteWithMembers(c.ModPath(k), fileID, members)
}

// copyDir recursively copies a directory using streaming I/O to avoid loading
// entire files into memory (important for large mod archives). It is the
// cross-device-rename fallback in Import, so it must handle whatever an
// extracted archive contains - including directory symlinks (some mod
// packages vendor shared assets that way) - while treating that content as
// untrusted (it came from a downloaded archive).
//
// It deliberately does not use filepath.Walk: Walk classifies entries with
// Lstat, which never follows symlinks, so a symlinked subdirectory reports
// IsDir()==false and falls through to a plain file copy. Reading a directory
// fd as a byte stream then fails with EISDIR. copyDir instead os.Stat's each
// entry (following symlinks) to classify it, and materializes symlinked
// directories as real directories in the destination.
//
// The copy root (src) itself may be, or resolve through, a symlink - that's
// the intended top-level symlinked-mod-dir feature (#52) - so it is resolved
// once up front and exempted from the containment check below. Every NESTED
// symlink (directory or file, at any depth), however, must resolve to a path
// within that resolved root: an extracted archive is untrusted content, and
// a nested symlink to e.g. /etc or $HOME would otherwise pull arbitrary
// external content into the mod cache (path traversal). Escaping symlinks
// fail the copy with an error naming the entry, rather than being silently
// skipped - the mod is malformed or hostile, and the user should see why.
//
// ctx is honored per entry (see copyDirFollowing): a mod directory can hold
// thousands of files, and on the directory-source local-ingest path
// (ingestLocalToCache's copy branch) this is the ONLY cancellation guard
// below the caller's per-file loop - nothing else in that branch consults
// ctx. Aborting mid-copy is safe because every caller copies into a staging
// directory and only publishes it (commitStagedCache*, os.Rename) after a
// nil error, so a cancelled copy never leaves a cache entry marked complete.
func copyDir(ctx context.Context, src, dst string) error {
	resolvedRoot, err := filepath.EvalSymlinks(src)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", src, err)
	}
	return copyDirFollowing(ctx, src, dst, resolvedRoot, map[string]bool{})
}

// copyDirFollowing does the recursive work for copyDir. resolvedRoot is the
// symlink-free real path of the copy root, fixed for the whole walk, against
// which every nested symlink is containment-checked. visited holds the
// resolved (symlink-free) real path of every directory currently on the
// active recursion stack (root down to src) - not every directory ever seen.
// It is added on entry and removed via defer on exit, so it only ever
// contains true ancestors of the node being processed. That distinction
// matters: two sibling symlinks/dirs that both resolve to the same real path
// are legal (just duplicated content) and must not be flagged, but a symlink
// that points back at a directory still being walked - an actual cycle -
// would recurse forever without this guard.
func copyDirFollowing(ctx context.Context, src, dst, resolvedRoot string, visited map[string]bool) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("stat %s: %w", src, err)
	}

	real, err := filepath.EvalSymlinks(src)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", src, err)
	}
	if visited[real] {
		return fmt.Errorf("copying %s: symlink cycle detected", src)
	}
	visited[real] = true
	defer delete(visited, real)

	if err := os.MkdirAll(dst, info.Mode()); err != nil {
		return err
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("reading %s: %w", src, err)
	}

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		// Containment check happens before anything else touches this entry
		// (both directories and files: copyFileStreaming's os.Open follows
		// symlinks too, so a symlinked file is just as capable of escaping
		// the root as a symlinked directory).
		lst, err := os.Lstat(srcPath)
		if err != nil {
			return fmt.Errorf("stat %s: %w", srcPath, err)
		}
		if lst.Mode()&os.ModeSymlink != 0 {
			resolvedTarget, err := filepath.EvalSymlinks(srcPath)
			if err != nil {
				return fmt.Errorf("resolving symlink %s: %w", srcPath, err)
			}
			if !pathWithinRoot(resolvedRoot, resolvedTarget) {
				return fmt.Errorf("copying %s: symlink target %s escapes the mod directory %s; refusing to follow", srcPath, resolvedTarget, resolvedRoot)
			}
		}

		entryInfo, err := os.Stat(srcPath) // follow symlinks for classification
		if err != nil {
			return fmt.Errorf("stat %s: %w", srcPath, err)
		}

		if entryInfo.IsDir() {
			if err := copyDirFollowing(ctx, srcPath, dstPath, resolvedRoot, visited); err != nil {
				return err
			}
			continue
		}

		if err := copyFileStreaming(srcPath, dstPath); err != nil {
			return err
		}
	}

	return nil
}

// pathWithinRoot reports whether target is root itself or a descendant of
// root. Both must already be resolved (symlink-free, filepath.Clean'd)
// absolute paths. A plain strings.HasPrefix(target, root) would wrongly
// match a sibling like "/root-evil" against root "/root"; requiring the
// match be exact or followed by a path separator rules that out.
func pathWithinRoot(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if target == root {
		return true
	}
	return strings.HasPrefix(target, root+string(filepath.Separator))
}

// ScanResult contains the outcome of scanning a single mod file
type ScanResult struct {
	FilePath       string      `json:"file_path"`       // Original path in mod_path
	FileName       string      `json:"file_name"`       // Base filename
	Mod            *domain.Mod `json:"mod,omitempty"`   // Detected/created mod info
	MatchedSource  string      `json:"matched_source"`  // a configured source's ID (any registered source, not just curseforge/nexusmods), or "local"
	AlreadyTracked bool        `json:"already_tracked"` // True if already in lmm database
	// TrackedBy names the installed mod a tracked entry belongs to (#685):
	// the mod lmm deployed files under it for, in any profile of the game,
	// the mod another program manages there, the mod it is named after, or
	// the mod whose cache entry a link under it points into. Empty for an
	// untracked entry, and for a copy-mode link lmm cannot attribute.
	TrackedBy string `json:"tracked_by,omitempty"`

	// ResolvedFile is the matched source's own file this scanned archive
	// corresponds to (#139), when the import flow could resolve one (exact
	// FileName match via resolveImportedFile); nil otherwise. Set by the
	// import flow after source matching, not by ScanModPath itself.
	ResolvedFile *domain.DownloadableFile `json:"resolved_file,omitempty"`
}

// ScanOptions configures the scan operation
type ScanOptions struct {
	ProfileName string
	DryRun      bool // If true, don't actually import, just report what would be done
}

// scanModPath scans the game's mod_path for untracked mods. Unexported
// with the scan-import lift (#291): ScanLocal is the only caller, and a
// frontend reaches it through that.
//
// tracking (#685), when not nil, is what else marks an entry as lmm's: a
// deployed-file or managed-elsewhere record under it, in any profile, or a
// link into lmm's cache inside it.
func (i *Importer) scanModPath(ctx context.Context, game *domain.Game, installedMods []domain.InstalledMod, opts ScanOptions, tracking *scanTracking) ([]ScanResult, error) {
	if game.ModPath == "" {
		return nil, fmt.Errorf("game has no mod_path configured")
	}

	// Expand mod path
	modPath := game.ModPath
	if strings.HasPrefix(modPath, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			modPath = filepath.Join(home, modPath[2:])
		}
	}

	// A mod_path that is not a directory refuses with the repair (#427),
	// not a bare "does not exist" the user has no next step from. Absent
	// counts here even for a game nobody has deployed to: there is nothing
	// to scan.
	expanded := *game
	expanded.ModPath = modPath
	if problem := modPathStatProblem(&expanded); problem != nil {
		return nil, problem
	}

	var results []ScanResult

	// Scan based on deploy mode
	if game.DeployMode == domain.DeployCopy {
		// For copy mode, scan for files (.jar, .zip, etc.)
		entries, err := os.ReadDir(modPath)
		if err != nil {
			return nil, fmt.Errorf("reading mod_path: %w", err)
		}

		for _, entry := range entries {
			if entry.IsDir() {
				continue // Skip directories in copy mode
			}

			filename := entry.Name()
			ext := strings.ToLower(filepath.Ext(filename))

			// Only process mod file extensions
			if ext != ".jar" && ext != ".zip" {
				continue
			}

			filePath := filepath.Join(modPath, filename)

			// Check if it's a symlink (already deployed by lmm)
			info, err := os.Lstat(filePath)
			if err == nil && info.Mode()&os.ModeSymlink != 0 {
				// It's a symlink - already tracked
				result := ScanResult{
					FilePath:       filePath,
					FileName:       filename,
					AlreadyTracked: true,
				}
				if tracking != nil {
					result.TrackedBy, _ = tracking.cacheLinkOwner(filename, filePath)
				}
				results = append(results, result)
				continue
			}

			// Check if already tracked: a record of lmm's for it, or an
			// installed mod it is named after (#685).
			// A file is not walked for links: the symlink check above is
			// that test for one.
			trackedBy, alreadyTracked := tracking.trackedBy(filename, "", i.trackingMod(filename, installedMods))

			result := ScanResult{
				FilePath:       filePath,
				FileName:       filename,
				AlreadyTracked: alreadyTracked,
				TrackedBy:      trackedBy,
			}

			if !alreadyTracked {
				// Try to detect mod info from filename
				result.Mod = i.detectModFromFilename(filename, game.ID)
				result.MatchedSource = domain.SourceLocal // Default, can be upgraded later
			}

			results = append(results, result)
		}
	} else {
		// For extract mode, scan for directories
		entries, err := os.ReadDir(modPath)
		if err != nil {
			return nil, fmt.Errorf("reading mod_path: %w", err)
		}

		for _, entry := range entries {
			if !entry.IsDir() {
				continue // Skip files in extract mode
			}

			dirName := entry.Name()
			dirPath := filepath.Join(modPath, dirName)

			// #685: tracked when lmm deployed anything under it (any
			// profile), a mod another program manages holds a file there,
			// it is named after an installed mod, or it holds a link into
			// lmm's cache - never by the name alone, which missed every
			// extra top-level folder a mod ships.
			trackedBy, alreadyTracked := tracking.trackedBy(dirName, dirPath, i.trackingMod(dirName, installedMods))

			result := ScanResult{
				FilePath:       dirPath,
				FileName:       dirName,
				AlreadyTracked: alreadyTracked,
				TrackedBy:      trackedBy,
			}

			if !alreadyTracked {
				// Create mod info from directory name
				result.Mod = i.detectModFromFilename(dirName, game.ID)
				result.MatchedSource = domain.SourceLocal
			}

			results = append(results, result)
		}
	}
	// #685 review: a cancelled scan ends, rather than reporting entries it
	// never finished looking at.
	if tracking != nil && tracking.err != nil {
		return nil, tracking.err
	}

	return results, nil
}

// isFileTracked checks if a file is already tracked by comparing to installed mods
func (i *Importer) isFileTracked(filename string, installedMods []domain.InstalledMod) bool {
	return i.trackingMod(filename, installedMods) != nil
}

// trackingMod is the installed mod isFileTracked matches filename to, or
// nil.
func (i *Importer) trackingMod(filename string, installedMods []domain.InstalledMod) *domain.InstalledMod {
	// Strip extension for comparison
	baseName := strings.TrimSuffix(filename, filepath.Ext(filename))
	baseNameLower := strings.ToLower(baseName)
	filenameLower := strings.ToLower(filename)

	for idx := range installedMods {
		mod := &installedMods[idx]
		modNameLower := strings.ToLower(mod.Name)

		// Check various ways the mod might be identified (case-insensitive)
		if modNameLower == baseNameLower || modNameLower == filenameLower {
			return mod
		}
		// Check if the mod's cached filename carries its ID ("Mod-12345-
		// 1-0.7z"), as a whole word: a one-letter or short ID inside
		// another word ("a" in "Beta Mod") is no match (#685), and an empty
		// ID never is.
		if containsWord(filenameLower, strings.ToLower(mod.ID)) {
			return mod
		}
	}
	return nil
}

// containsWord reports whether word occurs in s with no letter or digit
// directly before or after it.
func containsWord(s, word string) bool {
	if word == "" {
		return false
	}
	isWordByte := func(b byte) bool {
		return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
	}
	for from := 0; from <= len(s)-len(word); {
		idx := strings.Index(s[from:], word)
		if idx < 0 {
			return false
		}
		start, end := from+idx, from+idx+len(word)
		if (start == 0 || !isWordByte(s[start-1])) && (end == len(s) || !isWordByte(s[end])) {
			return true
		}
		from = start + 1
	}
	return false
}

// findDuplicateMod checks if a mod with similar name already exists (for
// duplicate prevention). Unexported with the scan-import lift (#291):
// PlanAdopt/ApplyAdopt are the only callers.
func (i *Importer) findDuplicateMod(modName string, installedMods []domain.InstalledMod) *domain.InstalledMod {
	modNameLower := strings.ToLower(modName)
	// Normalize: remove common suffixes like version numbers, underscores, dashes
	normalized := normalizeModName(modNameLower)

	for idx := range installedMods {
		existingNorm := normalizeModName(strings.ToLower(installedMods[idx].Name))
		if existingNorm == normalized {
			return &installedMods[idx]
		}
	}
	return nil
}

// normalizeModName removes version suffixes and normalizes separators for comparison
func normalizeModName(name string) string {
	// Remove common version patterns like -1.0.5, _v2, etc.
	re := regexp.MustCompile(`[-_]?v?\d+(\.\d+)*$`)
	name = re.ReplaceAllString(name, "")
	// Normalize separators
	name = strings.ReplaceAll(name, "-", "")
	name = strings.ReplaceAll(name, "_", "")
	name = strings.ReplaceAll(name, " ", "")
	return name
}

// detectModFromFilename attempts to parse mod info from a filename
func (i *Importer) detectModFromFilename(filename string, gameID string) *domain.Mod {
	// Strip extension
	baseName := strings.TrimSuffix(filename, filepath.Ext(filename))

	// Try to extract version
	version := domain.ExtractVersionFromName(baseName)

	// Extract mod name (everything before the version)
	name := baseName
	if version != "" {
		// Find where the version starts and take everything before
		idx := strings.LastIndex(baseName, version)
		if idx > 0 {
			name = strings.TrimRight(baseName[:idx], "-_ ")
		}
	}

	return &domain.Mod{
		ID:       uuid.New().String(),
		SourceID: domain.SourceLocal,
		Name:     name,
		Version:  version,
		GameID:   gameID,
	}
}

// copyFileStreaming copies a file using streaming to avoid loading it all into memory
func copyFileStreaming(src, dst string) (err error) {
	srcFile, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("opening source: %w", err)
	}
	defer func() { _ = srcFile.Close() }()

	srcInfo, err := srcFile.Stat()
	if err != nil {
		return fmt.Errorf("stat source: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return fmt.Errorf("creating destination directory: %w", err)
	}

	dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, srcInfo.Mode())
	if err != nil {
		return fmt.Errorf("creating destination: %w", err)
	}
	defer func() {
		if closeErr := dstFile.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing destination: %w", closeErr))
		}
	}()

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return fmt.Errorf("copying: %w", err)
	}

	return dstFile.Sync()
}
