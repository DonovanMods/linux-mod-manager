package main

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeMatchSource is a minimal source.ModSource test double for import's
// scan-matching and --id default resolution tests. Duplicated rather than
// shared with install_test.go's fakeInstallSource because this task's scope
// (deploy.go/import.go and their own tests only) forbids touching
// install_test.go, and because these tests need an explicit
// CapabilityReporter (to drive the "no searchable sources" case) that
// fakeInstallSource doesn't provide.
type fakeMatchSource struct {
	id         string
	caps       source.Capabilities
	searchMods []domain.Mod // returned verbatim by Search, regardless of query
	searchErr  error
	mods       map[string]*domain.Mod
	files      []domain.DownloadableFile // returned verbatim by GetModFiles
	filesErr   error
	// notice, when set, is raised on Search's context (T3 review F2).
	notice *source.Notice
}

func newFakeMatchSource(id string) *fakeMatchSource {
	return &fakeMatchSource{
		id:   id,
		caps: source.Capabilities{Search: true, Dependencies: true, Updates: true, Auth: true},
		mods: make(map[string]*domain.Mod),
	}
}

func (s *fakeMatchSource) ID() string                        { return s.id }
func (s *fakeMatchSource) Name() string                      { return s.id }
func (s *fakeMatchSource) AuthURL() string                   { return "" }
func (s *fakeMatchSource) Capabilities() source.Capabilities { return s.caps }
func (s *fakeMatchSource) ExchangeToken(ctx context.Context, code string) (*source.Token, error) {
	return nil, nil
}
func (s *fakeMatchSource) Search(ctx context.Context, query source.SearchQuery) (source.SearchResult, error) {
	if s.notice != nil {
		source.Notify(ctx, *s.notice)
	}
	if s.searchErr != nil {
		return source.SearchResult{}, s.searchErr
	}
	return source.SearchResult{Mods: s.searchMods, TotalCount: len(s.searchMods)}, nil
}
func (s *fakeMatchSource) GetMod(ctx context.Context, gameID, modID string) (*domain.Mod, error) {
	if mod, ok := s.mods[modID]; ok {
		return mod, nil
	}
	return nil, domain.ErrModNotFound
}
func (s *fakeMatchSource) GetDependencies(ctx context.Context, mod *domain.Mod) ([]domain.ModReference, error) {
	return nil, nil
}
func (s *fakeMatchSource) GetModFiles(ctx context.Context, mod *domain.Mod) ([]domain.DownloadableFile, error) {
	if s.filesErr != nil {
		return nil, s.filesErr
	}
	return s.files, nil
}
func (s *fakeMatchSource) GetDownloadURL(ctx context.Context, mod *domain.Mod, fileID string) (string, error) {
	return "", nil
}
func (s *fakeMatchSource) CheckUpdates(ctx context.Context, installed []domain.InstalledMod) ([]domain.Update, error) {
	return nil, nil
}

// The seven TestTryMatchSources_* tests that stood here moved to
// internal/core/adopt_match_internal_test.go with the engine they pin, when
// v2 Phase 2 Unit K Task 18 (#291) lifted scan-mode import into
// core.PlanAdopt; they are TestMatchScannedMod_* there.

// --- scan summary sourceTag (PR #124 Copilot round 1, finding 1) ---
//
// internal/core/importer.go's ScanModPath initializes every detected,
// unmatched ScanResult's MatchedSource to domain.SourceLocal ("local"), not
// "" (see importer.go:397/429) - a fact this cmd's generalization away from
// the old `== "curseforge"` check missed: `!= ""` is true for "local" too,
// so an unmatched mod's summary line got a spurious "local #<id>" tag where
// the pre-generalization code (which only ever matched the literal string
// "curseforge") rendered a plain "local" untagged.

// TestRunImportScan_SummaryTag_NoMatch_ShowsPlainLocalNotLocalHash pins the
// no-match summary rendering directly against ScanModPath's real default
// (domain.SourceLocal), with --skip-match set so the assertion is isolated
// from core's matchScannedMod entirely.
func TestRunImportScan_SummaryTag_NoMatch_ShowsPlainLocalNotLocalHash(t *testing.T) {
	svc, game := setupDoImportTest(t)
	game.DeployMode = domain.DeployCopy
	require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "MyMod-1-0.zip"), []byte("data"), 0644))

	importSkipMatch = true
	importDryRun = true

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	out, err := captureStdoutErr(t, func() error {
		return runImportScan(cmd.Context(), game, svc, "default")
	})

	require.NoError(t, err)
	// No ", v…": this fixture's filename carries no version, and an empty
	// one is omitted rather than rendered as a dangling "v" (#398).
	assert.Contains(t, out, "(local)", "an unmatched mod must show a plain \"local\" tag")
	assert.NotContains(t, out, "local #", "an unmatched mod must not be tagged with a fake source ID like \"local #<id>\"")
}

// TestRunImportScan_ScanFailure_StillPrintsTheLeadingNotices pins the order
// v2 Phase 2 Unit K's lift had to preserve: the extract-mode caveat and the
// "Scanning ..." notice are printed BEFORE the scan runs, so a game with a
// mod_path that does not exist still shows both before its error. That is
// why runImportScan reads game.DeployMode itself rather than rendering
// core.LocalScan.ExtractModeWarning, which only exists once the scan has
// already succeeded.
func TestRunImportScan_ScanFailure_StillPrintsTheLeadingNotices(t *testing.T) {
	svc, game := setupDoImportTest(t)
	game.ModPath = filepath.Join(t.TempDir(), "does-not-exist")

	importSkipMatch = true

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	out, err := captureStdoutErr(t, func() error {
		return runImportScan(cmd.Context(), game, svc, "default")
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), game.ModPath+" does not exist")
	assert.Contains(t, err.Error(), "lmm game edit "+game.ID+" --mod-path", "the refusal names the repair (#427)")
	expected := "Note: Scan import for extract- and compile-mode games tracks mods in-place without caching.\n" +
		"      Uninstall will only remove the database entry, not the files.\n" +
		"\n" +
		"Scanning " + game.ModPath + " for untracked mods...\n"
	assert.Equal(t, expected, out)
}

// errCallerIsCompletingProfileWrite reports whether the caller of the
// current Err() method (one frame further up, i.e. two frames from HERE) is
// core's completing profile write, core.completeProfileWrite - mirrors
// internal/core/cancellation_ruling16_test.go's identically-named helper,
// duplicated here because that one is unexported to a test-only file in a
// different package.
func errCallerIsCompletingProfileWrite() bool {
	pc, _, _, ok := runtime.Caller(2)
	if !ok {
		return false
	}
	name := runtime.FuncForPC(pc).Name()
	return strings.HasSuffix(name, "core.completeProfileWrite")
}

// cancelAtCompletingProfileWrite cancels itself the moment core reaches its
// first completing profile write - see errCallerIsCompletingProfileWrite and
// internal/core/cancellation_ruling16_test.go's identical harness.
type cancelAtCompletingProfileWrite struct {
	context.Context
	cancel context.CancelFunc
	fired  atomic.Bool
}

func (c *cancelAtCompletingProfileWrite) Err() error {
	if errCallerIsCompletingProfileWrite() && c.fired.CompareAndSwap(false, true) {
		c.cancel()
	}
	return c.Context.Err()
}

// TestRunImportScan_CancellationAtCompletingProfileWrite_EndsFatallyNoSuccessSummary
// pins re-review round 2 NEW-1 at the cmd boundary: a Ctrl-C landing on
// adopt's completing profile write must reach the user as a non-zero exit
// (runImportScan returning a non-nil error propagates straight to
// Execute()'s os.Exit(1)) with no "Imported: N, Skipped: N, Failed: N"
// success line - the CHANGELOG bullet's own promise for every class-(A)
// site.
func TestRunImportScan_CancellationAtCompletingProfileWrite_EndsFatallyNoSuccessSummary(t *testing.T) {
	svc, game := setupDoImportTest(t)
	game.DeployMode = domain.DeployCopy
	require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "LooseMod-1.0.zip"), []byte("loose-payload"), 0644))

	importSkipMatch = true
	importForce = true

	inner, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ctx := &cancelAtCompletingProfileWrite{Context: inner, cancel: cancel}

	cmd := &cobra.Command{}
	cmd.SetContext(ctx)

	out, err := captureStdoutErr(t, func() error {
		return runImportScan(cmd.Context(), game, svc, "default")
	})

	require.Error(t, err, "the run must end fatally, not exit 0")
	assert.ErrorIs(t, err, context.Canceled)
	require.True(t, ctx.fired.Load(), "the cancellation must have landed on a completing profile write")
	assert.NotContains(t, out, "Imported:", "a cancelled run must not print the success summary")
}

// --- import --id default resolution (Task 3 of #76's PR2 plan) ---
//
// import --id's "prefer curseforge, else first available" block becomes a
// plain resolveSource(service, game, importSource, false) call - the same
// dynamic sole-source-auto/multi-source-prompt semantics as
// deploy/search/update/mod.

// setupDoImportTest builds a *core.Service plus a game for exercising
// doImport's archive-mode path directly, mirroring setupDoDeployTest/
// setupDoInstallTest's pattern. importForce defaults true so the
// conflict-confirmation prompt (unrelated to source resolution) never
// blocks tests that don't drive stdin themselves.
func setupDoImportTest(t *testing.T) (*core.Service, *domain.Game) {
	t.Helper()

	configDir = t.TempDir()
	dataDir = t.TempDir()
	gameDir := t.TempDir()

	svc, err := core.NewService(core.ServiceConfig{
		ConfigDir: configDir, DataDir: dataDir, CacheDir: t.TempDir(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })

	game := &domain.Game{ID: "g1", Name: "Game", ModPath: gameDir, LinkMethod: domain.LinkSymlink}

	oldProfile, oldSource, oldModID, oldForce, oldDryRun, oldSkipMatch :=
		importProfile, importSource, importModID, importForce, importDryRun, importSkipMatch
	oldVerbose, oldNoColor, oldNoHooks := verbose, noColor, noHooks
	importProfile = ""
	importSource = ""
	importModID = ""
	importForce = true
	importDryRun = false
	importSkipMatch = true
	verbose = false
	noColor = true
	noHooks = false
	t.Cleanup(func() {
		importProfile, importSource, importModID, importForce, importDryRun, importSkipMatch =
			oldProfile, oldSource, oldModID, oldForce, oldDryRun, oldSkipMatch
		verbose, noColor, noHooks = oldVerbose, oldNoColor, oldNoHooks
	})
	oldManaged, oldManagedBy, oldOnly := importManaged, importManagedBy, importOnly
	importManaged, importManagedBy, importOnly = nil, "", nil
	t.Cleanup(func() { importManaged, importManagedBy, importOnly = oldManaged, oldManagedBy, oldOnly })

	return svc, game
}

// TestDoImport_ArchiveDryRun_PreviewsWithNoSideEffects replaces the Phase 3
// close wave's rejection test: `import <archive> --dry-run` now renders
// ImportArchivePlan (#314) instead of erroring, and it must still produce no
// side effect at all - the same end-state assertions the rejection carried.
func TestDoImport_ArchiveDryRun_PreviewsWithNoSideEffects(t *testing.T) {
	svc, game := setupDoImportTest(t)
	archivePath := filepath.Join(t.TempDir(), "mymod.zip")
	createTestArchive(t, archivePath, map[string]string{"mymod.esp": "data"})

	importDryRun = true

	out, err := captureStdoutErr(t, func() error {
		return doImport(context.Background(), &cobra.Command{}, svc, game, []string{archivePath})
	})

	require.NoError(t, err)
	assert.Contains(t, out, "Would import: mymod\n")
	assert.Contains(t, out, "  Would deploy 1 file(s)\n")
	assert.Contains(t, out, "  Would add to profile: default\n")
	assert.Contains(t, out, "(dry run - no changes made)\n")

	mods, err := svc.GetInstalledMods(context.Background(), game.ID, "default")
	require.NoError(t, err)
	assert.Empty(t, mods, "no DB row")

	assert.Equal(t, "<empty>\n", dumpTree(t, game.ModPath), "no files deployed")
	assert.Equal(t, "<empty>\n", dumpTree(t, svc.GetGameCachePath(game)), "no cache entry")
}

// TestDoImport_ArchiveDryRun_JSON_EmitsThePlan pins the --json half: Ruling
// 15's one document on stdout is the plan, stderr stays empty, and nothing
// is mutated.
func TestDoImport_ArchiveDryRun_JSON_EmitsThePlan(t *testing.T) {
	svc, game := setupDoImportTest(t)
	withJSONOutput(t)
	archivePath := filepath.Join(t.TempDir(), "mymod.zip")
	createTestArchive(t, archivePath, map[string]string{"mymod.esp": "data"})

	importDryRun = true

	out, stderr, err := captureStdoutStderrErr(t, func() error {
		return doImport(context.Background(), &cobra.Command{}, svc, game, []string{archivePath})
	})

	require.NoError(t, err)
	assert.Empty(t, stderr)

	var plan core.ImportArchivePlan
	decodeStrict(t, out, &plan)
	assert.Equal(t, archivePath, plan.Archive)
	assert.Equal(t, []string{"mymod.esp"}, plan.Files)

	mods, err := svc.GetInstalledMods(context.Background(), game.ID, "default")
	require.NoError(t, err)
	assert.Empty(t, mods, "a dry run must not install anything")
	assert.Equal(t, "<empty>\n", dumpTree(t, svc.GetGameCachePath(game)), "no cache entry")
}

// TestDoImport_ConflictDecline_LeavesAPreExistingCacheEntryIntact pins what
// the Plan/Apply shape buys beyond Ruling 18 (#314): the conflict question is
// answered from the PLAN, before anything is ingested, so a declined import
// never touches the cache. That closes #310's residue - under Ruling 7 the
// archive was cached on the way to the question, so a re-import at a
// REPRODUCIBLE identity (--source/--id, or a NexusMods filename) had already
// overwritten the entry that was there, and declining did not restore it.
func TestDoImport_ConflictDecline_LeavesAPreExistingCacheEntryIntact(t *testing.T) {
	svc, game, archiveBPath := setupImportConflictTest(t)
	importForce = false

	// The archive's own filename carries the version, so the identity the
	// ingest keys by is the SAME before and after enrichment - a
	// reproducible identity, and the shape #310 is about (a minted or
	// renamed one cannot collide with a pre-existing entry).
	archiveBPath = filepath.Join(filepath.Dir(archiveBPath), "second-1.0.zip")
	createTestArchive(t, archiveBPath, map[string]string{"shared.txt": "from-B"})

	// An entry already lives at exactly that identity.
	require.NoError(t, svc.GetGameCache(game).Store(cache.Key{GameID: "g1", SourceID: "acme-source", ModID: "B1", Version: "1.0"}, "shared.txt", []byte("pre-existing")))
	before := dumpTree(t, svc.GetGameCachePath(game))

	var err error
	withStdin(t, "n\n", func() {
		_, _, err = captureStdoutAndStderr(t, func() error {
			return doImport(context.Background(), &cobra.Command{}, svc, game, []string{archiveBPath})
		})
	})

	require.Error(t, err)
	// #382: the shared cancellation sentinel, so a declined import exits 2.
	assert.ErrorIs(t, err, ErrCancelled)
	assert.Equal(t, before, dumpTree(t, svc.GetGameCachePath(game)),
		"a declined conflict must leave the cache tree exactly as it found it")

	entryDir := svc.GetGameCache(game).ModPath(cache.Key{GameID: "g1", SourceID: "acme-source", ModID: "B1", Version: "1.0"})
	cached, rErr := os.ReadFile(filepath.Join(entryDir, "shared.txt"))
	require.NoError(t, rErr)
	assert.Equal(t, "pre-existing", string(cached),
		"the pre-existing entry must not have been overwritten on the way to the question")
}

// TestDoImport_ArchiveUnsupportedFormat_FailsAndRendersTheEnvelope pins the
// frontend half of Ruling 18's error-surface move: an archive that cannot be
// imported still fails (a non-nil error, so a non-zero exit) and, under
// --json, reportError renders it as the standard {"error": ...} envelope on
// stdout with nothing on stderr. The wording itself is pinned byte-exactly
// in internal/core (TestPlanImportArchive_ErrorWording).
func TestDoImport_ArchiveUnsupportedFormat_FailsAndRendersTheEnvelope(t *testing.T) {
	run := func(t *testing.T) (string, string, error) {
		t.Helper()
		svc, game := setupDoImportTest(t)
		archivePath := filepath.Join(t.TempDir(), "notes.txt")
		require.NoError(t, os.WriteFile(archivePath, []byte("not an archive"), 0o644))
		return captureStdoutStderrErr(t, func() error {
			return doImport(context.Background(), &cobra.Command{}, svc, game, []string{archivePath})
		})
	}

	t.Run("plain", func(t *testing.T) {
		_, _, err := run(t)
		require.EqualError(t, err, "unsupported archive format: .txt")
	})

	t.Run("json", func(t *testing.T) {
		withJSONOutput(t)
		stdout, stderr, err := run(t)
		require.Error(t, err)
		assert.Empty(t, stdout, "doImport itself prints nothing; reportError owns the document")
		assert.Empty(t, stderr)

		envelope := captureStdout(t, func() error { reportError(err); return nil })
		var doc struct {
			Error string `json:"error"`
		}
		decodeSingleDoc(t, envelope, &doc)
		assert.Equal(t, "unsupported archive format: .txt", doc.Error)
	})
}

// TestDoImport_IDDefault_SoleConfiguredSource_AutoResolves guards
// resolveSource's auto-select path reached through --id with no --source:
// exactly one configured source resolves without prompting.
func TestDoImport_IDDefault_SoleConfiguredSource_AutoResolves(t *testing.T) {
	svc, game := setupDoImportTest(t)
	src := newFakeMatchSource("acme-source")
	src.mods["999"] = &domain.Mod{ID: "999", SourceID: "acme-source", Name: "Acme Mod", Version: "2.0"}
	svc.RegisterSource(src)
	game.SourceIDs = map[string]string{"acme-source": "g1"}

	archivePath := filepath.Join(t.TempDir(), "mymod.zip")
	createTestArchive(t, archivePath, map[string]string{"mymod.esp": "data"})

	importModID = "999"
	importSource = ""

	out, err := captureStdoutErr(t, func() error {
		return doImport(context.Background(), &cobra.Command{}, svc, game, []string{archivePath})
	})

	require.NoError(t, err)
	assert.Contains(t, out, "Fetching metadata from acme-source...")
	assert.Equal(t, "acme-source", importSource)
}

// TestDoImport_IDDefault_MultipleConfiguredSources_PromptsForSelection
// guards the interactive-prompt path: several configured sources and no
// --source prompts for a selection. getConfiguredSources sorts
// alphabetically ("acme-source" < "beta-source"), so choice "1" picks
// "acme-source".
func TestDoImport_IDDefault_MultipleConfiguredSources_PromptsForSelection(t *testing.T) {
	svc, game := setupDoImportTest(t)
	srcA := newFakeMatchSource("beta-source")
	srcA.mods["7"] = &domain.Mod{ID: "7", SourceID: "beta-source", Name: "Beta Mod", Version: "1.0"}
	srcB := newFakeMatchSource("acme-source")
	srcB.mods["7"] = &domain.Mod{ID: "7", SourceID: "acme-source", Name: "Acme Mod", Version: "1.0"}
	svc.RegisterSource(srcA)
	svc.RegisterSource(srcB)
	game.SourceIDs = map[string]string{"beta-source": "g1", "acme-source": "g1"}

	archivePath := filepath.Join(t.TempDir(), "mymod.zip")
	createTestArchive(t, archivePath, map[string]string{"mymod.esp": "data"})

	importModID = "7"
	importSource = ""

	var out string
	var err error
	withStdin(t, "1\n", func() {
		out, err = captureStdoutErr(t, func() error {
			return doImport(context.Background(), &cobra.Command{}, svc, game, []string{archivePath})
		})
	})

	require.NoError(t, err)
	assert.Contains(t, out, "multiple mod sources configured")
	assert.Contains(t, out, "Fetching metadata from acme-source...")
}

func createTestArchive(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	w := zip.NewWriter(f)
	for name, content := range files {
		fw, err := w.Create(name)
		require.NoError(t, err)
		_, err = fw.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
}

// --- #139 item 2: import stamps completion markers with resolved file IDs ---
//
// Import's direct cache writers used to bypass MarkFileComplete entirely, so
// an import-written entry always failed the file-granular cache-first guard
// (Cache.HasFileIDs) once and ate one redundant redownload. The issue's
// premise that "import knows the file ID at write time" doesn't hold - no
// import path ever sees a source file ID - so source-linked imports now
// RESOLVE it: GetModFiles on the already-fetched source mod, exact FileName
// match first (version-match fallback only on the explicit --id path), then
// stamp the manifest-bearing marker and record the FileIDs on the DB row and
// profile ref. Unresolvable/offline/local imports keep today's marker-less
// behavior.

// TestDoImport_ArchiveWithID_ResolvesFileIDAndStampsMarker is the archive-mode
// happy path: --id import resolves the archive to the source's file by exact
// FileName, adopts its version, stamps the completion marker (with the member
// manifest) and records the FileIDs on the DB row and profile ref.
func TestDoImport_ArchiveWithID_ResolvesFileIDAndStampsMarker(t *testing.T) {
	svc, game := setupDoImportTest(t)
	src := newFakeMatchSource("acme-source")
	src.mods["999"] = &domain.Mod{ID: "999", SourceID: "acme-source", Name: "Acme Mod", Version: "2.0", GameID: "g1"}
	src.files = []domain.DownloadableFile{
		{ID: "55", FileName: "mymod.zip", Version: "2.0", IsPrimary: true},
		{ID: "56", FileName: "other.zip", Version: "1.0"},
	}
	svc.RegisterSource(src)
	game.SourceIDs = map[string]string{"acme-source": "g1"}

	archivePath := filepath.Join(t.TempDir(), "mymod.zip")
	createTestArchive(t, archivePath, map[string]string{"mymod.esp": "data"})

	importModID = "999"

	_, err := captureStdoutErr(t, func() error {
		return doImport(context.Background(), &cobra.Command{}, svc, game, []string{archivePath})
	})
	require.NoError(t, err)

	installed, err := svc.GetInstalledMod(context.Background(), "acme-source", "999", "g1", "default")
	require.NoError(t, err)
	assert.Equal(t, []string{"55"}, installed.FileIDs,
		"the resolved source file ID must be recorded on the DB row")

	gameCache := svc.GetGameCache(game)
	assert.True(t, gameCache.HasFileIDs(cache.Key{GameID: "g1", SourceID: "acme-source", ModID: "999", Version: "2.0"}, []string{"55"}),
		"the import-written cache entry must carry the resolved file's completion marker")

	manifests, err := gameCache.FileManifests(cache.Key{GameID: "g1", SourceID: "acme-source", ModID: "999", Version: "2.0"})
	require.NoError(t, err)
	require.Contains(t, manifests, "55")
	assert.True(t, manifests["55"].Recorded, "the marker must carry a recorded member manifest")
	assert.Equal(t, []string{"mymod.esp"}, manifests["55"].Members)

	prof, err := svc.NewProfileManager().Get(context.Background(), "g1", "default")
	require.NoError(t, err)
	require.Len(t, prof.Mods, 1)
	assert.Equal(t, []string{"55"}, prof.Mods[0].FileIDs,
		"the resolved source file ID must be recorded on the profile ref")
}

// TestDoImport_ArchiveWithID_FileListingFails_DegradesToMarkerless pins
// guardrail 1: a failed GetModFiles (offline, source hiccup) must not fail
// the import - it degrades to today's marker-less, empty-FileIDs behavior.
func TestDoImport_ArchiveWithID_FileListingFails_DegradesToMarkerless(t *testing.T) {
	svc, game := setupDoImportTest(t)
	src := newFakeMatchSource("acme-source")
	src.mods["999"] = &domain.Mod{ID: "999", SourceID: "acme-source", Name: "Acme Mod", Version: "2.0", GameID: "g1"}
	src.filesErr = errors.New("source offline")
	svc.RegisterSource(src)
	game.SourceIDs = map[string]string{"acme-source": "g1"}

	archivePath := filepath.Join(t.TempDir(), "mymod.zip")
	createTestArchive(t, archivePath, map[string]string{"mymod.esp": "data"})

	importModID = "999"

	_, err := captureStdoutErr(t, func() error {
		return doImport(context.Background(), &cobra.Command{}, svc, game, []string{archivePath})
	})
	require.NoError(t, err, "a failed source file listing must not fail the import")

	installed, err := svc.GetInstalledMod(context.Background(), "acme-source", "999", "g1", "default")
	require.NoError(t, err)
	assert.Empty(t, installed.FileIDs, "no resolved file means no recorded FileIDs")
}

// TestRunImportScan_MatchedSource_ResolvesFileIDAndStampsMarker is the scan-mode
// twin: a scan import whose source match resolves the file by exact FileName
// stamps the marker on the cache entry it writes (copy mode) and records the
// FileIDs, while keeping the manual-download semantics scan imports always had.
func TestRunImportScan_MatchedSource_ResolvesFileIDAndStampsMarker(t *testing.T) {
	svc, game := setupDoImportTest(t)
	// core's matchScannedMod resolves sources via SourcesForGame, which
	// consults the service's own game registry - the game must actually be
	// registered.
	require.NoError(t, svc.SaveGame(context.Background(), game))
	game.DeployMode = domain.DeployCopy
	require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "AcmeMod-1.0.zip"), []byte("payload"), 0644))

	src := newFakeMatchSource("acme-source")
	src.searchMods = []domain.Mod{{ID: "42", SourceID: "acme-source", Name: "AcmeMod", GameID: "g1"}}
	src.files = []domain.DownloadableFile{
		{ID: "77", FileName: "AcmeMod-1.0.zip", Version: "1.0"},
		{ID: "78", FileName: "AcmeMod-2.0.zip", Version: "2.0"},
	}
	svc.RegisterSource(src)
	game.SourceIDs = map[string]string{"acme-source": "g1"}
	require.NoError(t, svc.SaveGame(context.Background(), game))

	importSkipMatch = false

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	_, err := captureStdoutErr(t, func() error {
		return runImportScan(cmd.Context(), game, svc, "default")
	})
	require.NoError(t, err)

	installed, err := svc.GetInstalledMod(context.Background(), "acme-source", "42", "g1", "default")
	require.NoError(t, err)
	assert.Equal(t, []string{"77"}, installed.FileIDs,
		"the resolved source file ID must be recorded on the DB row")
	assert.True(t, installed.AdoptedInPlace,
		"scan imports keep their manual-download semantics regardless of file resolution")

	assert.True(t, svc.GetGameCache(game).HasFileIDs(cache.Key{GameID: "g1", SourceID: "acme-source", ModID: "42", Version: installed.Version}, []string{"77"}),
		"the scan-written cache entry must carry the resolved file's completion marker")
}

// TestRunImportScan_ManagedAdoptsTheNamedEntryAsManagedElsewhere pins scan
// mode's --managed/--managed-by (#684): the named entry is listed as managed
// by the program and adopted that way, the other one - named with --only
// (#685) - as an ordinary mod.
func TestRunImportScan_ManagedAdoptsTheNamedEntryAsManagedElsewhere(t *testing.T) {
	svc, game := setupDoImportTest(t)
	game.DeployMode = domain.DeployCopy
	require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "TSMAddon-1.0.zip"), []byte("app"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "Other-1.0.zip"), []byte("mine"), 0644))
	importManaged = []string{"TSMAddon-1.0.zip"}
	importManagedBy = "TSM app"
	importOnly = []string{"Other-1.0.zip"}

	out, err := captureStdoutErr(t, func() error {
		return runImportScan(context.Background(), game, svc, "default")
	})
	require.NoError(t, err)
	assert.Contains(t, out, "  - TSMAddon (local, v1.0) — managed by TSM app\n")
	assert.Contains(t, out, "  - Other (local, v1.0)\n")

	mods, err := svc.GetInstalledMods(context.Background(), game.ID, "default")
	require.NoError(t, err)
	require.Len(t, mods, 2)
	for _, m := range mods {
		assert.Equal(t, m.Name == "TSMAddon", m.ManagedElsewhere, m.Name)
		if m.ManagedElsewhere {
			assert.Equal(t, "TSM app", m.ManagedBy)
		}
	}
}

// TestRunImportScan_ManagedRefusals: --managed-by alone names no entry, and
// an entry the scan did not find is refused before anything is adopted.
func TestRunImportScan_ManagedRefusals(t *testing.T) {
	svc, game := setupDoImportTest(t)
	game.DeployMode = domain.DeployCopy
	require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "Other-1.0.zip"), []byte("mine"), 0644))

	importManagedBy = "TSM app"
	_, err := captureStdoutErr(t, func() error {
		return runImportScan(context.Background(), game, svc, "default")
	})
	require.ErrorContains(t, err, "--managed")

	importManaged = []string{"Nope.zip"}
	_, err = captureStdoutErr(t, func() error {
		return runImportScan(context.Background(), game, svc, "default")
	})
	require.ErrorIs(t, err, core.ErrUnknownAdoptEntry)
	mods, err := svc.GetInstalledMods(context.Background(), game.ID, "default")
	require.NoError(t, err)
	assert.Empty(t, mods)
}

// TestRunImportScan_ManagedAloneAdoptsOnlyThatEntry is #685's owner case in
// the CLI: `lmm import --managed TradeSkillMaster --managed-by "TSM app"`
// adopts exactly that entry, as managed, lists exactly it, and says the
// other untracked entry is left alone.
func TestRunImportScan_ManagedAloneAdoptsOnlyThatEntry(t *testing.T) {
	svc, game := setupDoImportTest(t)
	game.DeployMode = domain.DeployExtract
	for _, d := range []string{"TradeSkillMaster", "TradeSkillMaster_AppHelper"} {
		require.NoError(t, os.MkdirAll(filepath.Join(game.ModPath, d), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, d, d+".toc"), []byte("x"), 0o644))
	}
	importManaged = []string{"TradeSkillMaster"}
	importManagedBy = "TSM app"

	out, err := captureStdoutErr(t, func() error {
		return runImportScan(context.Background(), game, svc, "default")
	})
	require.NoError(t, err)
	assert.Contains(t, out, "Ready to import 1 mod(s):\n  - TradeSkillMaster (local) — managed by TSM app\n")
	assert.Contains(t, out, "Not adopting 1 other untracked entry (not named with --only or --managed)\n")
	assert.NotContains(t, out, "  - TradeSkillMaster_AppHelper")

	mods, err := svc.GetInstalledMods(context.Background(), game.ID, "default")
	require.NoError(t, err)
	var names []string
	for _, m := range mods {
		names = append(names, m.Name)
		if m.Name == "TradeSkillMaster" {
			assert.True(t, m.ManagedElsewhere)
			assert.Equal(t, "TSM app", m.ManagedBy)
		}
	}
	assert.Contains(t, names, "TradeSkillMaster")
	assert.NotContains(t, names, "TradeSkillMaster_AppHelper")
}

// TestRunImportScan_OnlyAdoptsTheNamedEntries pins --only (#685): the plan
// lists exactly the named entries and the adopt takes on exactly those.
func TestRunImportScan_OnlyAdoptsTheNamedEntries(t *testing.T) {
	svc, game := setupDoImportTest(t)
	game.DeployMode = domain.DeployCopy
	for _, n := range []string{"Alpha-1.0.zip", "Beta-1.0.zip", "Gamma-1.0.zip"} {
		require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, n), []byte(n), 0o644))
	}
	before, err := svc.GetInstalledMods(context.Background(), game.ID, "default")
	require.NoError(t, err)
	importOnly = []string{"Alpha-1.0.zip", "Gamma-1.0.zip"}

	out, err := captureStdoutErr(t, func() error {
		return runImportScan(context.Background(), game, svc, "default")
	})
	require.NoError(t, err)
	assert.Contains(t, out, "Ready to import 2 mod(s):\n  - Alpha (local, v1.0)\n  - Gamma (local, v1.0)\n")
	assert.Contains(t, out, "Not adopting 1 other untracked entry")
	assert.Contains(t, out, "Imported: 2, Skipped: 0, Failed: 0")

	after, err := svc.GetInstalledMods(context.Background(), game.ID, "default")
	require.NoError(t, err)
	assert.Len(t, after, len(before)+2)
	for _, m := range after {
		assert.NotEqual(t, "Beta", m.Name, "an entry not named is left alone")
	}
}

// TestRunImportScan_NamingATrackedEntryIsRefused pins #685's refusal: an
// entry lmm already tracks is not adopted again, and the error names the
// mod it belongs to.
func TestRunImportScan_NamingATrackedEntryIsRefused(t *testing.T) {
	svc, game := setupDoImportTest(t)
	game.DeployMode = domain.DeployCopy
	require.NoError(t, os.WriteFile(filepath.Join(game.ModPath, "Mine.zip"), []byte("x"), 0o644))
	require.NoError(t, svc.SaveInstalledMod(context.Background(), &domain.InstalledMod{
		Mod:         domain.Mod{ID: "m9", SourceID: "acme-source", Name: "Mine", Version: "1.0", GameID: game.ID},
		ProfileName: "default", UpdatePolicy: domain.UpdateNotify, Enabled: true,
	}))
	importOnly = []string{"Mine.zip"}

	_, err := captureStdoutErr(t, func() error {
		return runImportScan(context.Background(), game, svc, "default")
	})
	require.ErrorIs(t, err, core.ErrAdoptEntryTracked)
	assert.ErrorContains(t, err, `belongs to "Mine", so there is nothing to adopt`)

	// Naming it as managed points at handing the installed mod over.
	importOnly, importManaged = nil, []string{"Mine.zip"}
	_, err = captureStdoutErr(t, func() error {
		return runImportScan(context.Background(), game, svc, "default")
	})
	require.ErrorIs(t, err, core.ErrAdoptEntryTracked)
	assert.ErrorContains(t, err, "lmm mod set-managed")
}

// TestDoImport_OnlyIsScanModeOnly: --only names scanned entries, so an
// archive import and --workshop refuse it.
func TestDoImport_OnlyIsScanModeOnly(t *testing.T) {
	svc, game := setupDoImportTest(t)
	importOnly = []string{"Alpha"}
	archive := filepath.Join(t.TempDir(), "a.zip")
	require.NoError(t, os.WriteFile(archive, []byte("x"), 0o644))
	err := doImport(context.Background(), importCmd, svc, game, []string{archive})
	require.ErrorContains(t, err, "--only applies to scan mode")

	oldWorkshop := importWorkshop
	importWorkshop, importSkipMatch = true, false
	t.Cleanup(func() { importWorkshop = oldWorkshop })
	err = doImport(context.Background(), importCmd, svc, game, nil)
	require.ErrorContains(t, err, "--only applies to scan mode")
}
