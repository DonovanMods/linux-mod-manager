// Package core: this file holds the update-from-archive flow (#530) -
// PlanUpdateFromArchive/ApplyUpdateFromArchive - `lmm update <mod>
// --from-file <archive>`, and the web UI's "Update from file...".
//
// The case it exists for: a source that will not serve a file through its API
// (source.ErrManualDownload - a CurseForge author's third-party opt-out). The
// user downloads the file by hand from the mod's page (#513's link), and
// before this flow had to re-enter the source and mod ID to `lmm import` it,
// which installed it as a fresh mod rather than updating the installed one:
// no previous_version, so no rollback.
//
// It is an UPDATE, not an import. The identity (source, mod ID, game,
// profile) is the installed row's; the lock, the update policy and the
// enabled state are kept; previous_version/previous_file_ids are recorded so
// `lmm update rollback` works; and the update hooks run around a Replace of
// the old deployment. Everything from "the new files are cached" on is
// ApplyUpdate's own tail (commitUpdate) - only the way the files reach the
// cache differs: the archive-import ingest (importWithIdentity) under the
// installed identity, instead of a download.
//
// Which version and file ID the archive is decides whether future update
// checks - file-ID based on CurseForge (#504) - stay correct, so the plan
// works it out from the source and the archive's name (see
// UpdateFromArchivePlan.Match), and a name that is not the file the update
// check advertised is a decision the user makes: Apply refuses it with
// *ArchiveMismatchError unless AcceptMismatch answers it (v2 Phase 3
// Ruling 1 - the conflict gate's shape).
package core

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
)

// UpdateFromArchiveOptions configures PlanUpdateFromArchive and
// ApplyUpdateFromArchive.
type UpdateFromArchiveOptions struct {
	// Version is `--version`: the version to record, overriding whatever
	// the plan worked out (never the file ID). Required only when nothing
	// else names one - see ArchiveVersionRequiredError.
	Version string
	// AcceptMismatch answers the filename gate: update from an archive that
	// is not the file the update check advertised (ArchiveMatchMismatch).
	// Apply-time only.
	AcceptMismatch bool
	// Force continues past a failing uninstall.before_each/
	// install.before_each hook, as UpdateOptions.Force. Apply-time only.
	Force bool
	// SkipHooks runs no hooks (`--no-hooks`).
	SkipHooks bool
	// Fomod answers FOMOD installer questions (#614), keyed by
	// domain.ModKey, as InstallOptions.Fomod does; without an answer the
	// mod's recorded choices replay. An installer they do not fit fails the
	// update with *FomodChoicesRequiredError before anything is cached.
	// Apply-time only.
	Fomod map[string]domain.FomodChoices
}

// ArchiveMatch classifies how an archive's name relates to the files the
// mod's source lists - see UpdateFromArchivePlan.Match, and
// ImportArchivePlan.Match for an install from a file (#535), where the
// "advertised" file is the one the install would download.
type ArchiveMatch string

// The ArchiveMatch values.
const (
	// ArchiveMatchAdvertised: the update check advertised a file, and the
	// archive is it. Its version and file ID are adopted.
	ArchiveMatchAdvertised ArchiveMatch = "advertised"
	// ArchiveMatchMismatch: the update check advertised a file, and the
	// archive is some other file - another flavor or loader's build, or a
	// name the source does not list. Apply refuses it unless
	// AcceptMismatch.
	ArchiveMatchMismatch ArchiveMatch = "mismatch"
	// ArchiveMatchListed: nothing is advertised, but the archive is a file
	// the source lists. Its version and file ID are adopted.
	ArchiveMatchListed ArchiveMatch = "listed"
	// ArchiveMatchNone: nothing is advertised and the source lists no file
	// of this name (or there is no source to ask), or several share it and
	// the archive's content is none of them. The version comes from
	// --version or the archive's name, and no file ID is recorded.
	ArchiveMatchNone ArchiveMatch = "none"
	// ArchiveMatchAmbiguous: several of the source's files share the
	// archive's name, and what the source declares about their content
	// (exact size, checksums) cannot tell which one it is - or declares
	// nothing to compare (#680). It is not a mismatch: Apply needs no
	// answer for it. The version comes from --version or the archive's
	// name, and no file ID is recorded - a guessed one is worse than none.
	ArchiveMatchAmbiguous ArchiveMatch = "ambiguous"
)

// The ways content identified an archive among same-named files
// (UpdateFromArchivePlan.MatchedBy, #680).
const (
	// MatchedByChecksum: a checksum the source declares (SHA-256, SHA-1
	// or MD5) is the archive's, and nothing it declares contradicts it.
	MatchedByChecksum = "checksum"
	// MatchedBySize: no same-named file's checksum matched, and exactly
	// one has the archive's exact size, none being unknown.
	MatchedBySize = "size"
)

// ArchiveFileRef names one file on the mod's source.
type ArchiveFileRef struct {
	ID       string `json:"id"`
	FileName string `json:"file_name"`
	Version  string `json:"version,omitempty"`
}

// UpdateFromArchivePlan is the pure, displayable plan for updating one
// installed mod from a local archive. Computing it reads the archive's
// listing, the source (one update check, one file listing) and the DB, and
// writes nothing.
type UpdateFromArchivePlan struct {
	// Archive is the archive path as given; ArchiveName its base name.
	Archive     string `json:"archive"`
	ArchiveName string `json:"archive_name"`
	// Mod is the installed mod being updated, as it stands now.
	Mod domain.InstalledMod `json:"mod"`
	// FromVersion is Mod.Version; ToVersion the version the update records.
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	// FileIDs is the file identity the update records on the row and the
	// profile ref - the matched file's ID, or empty when the archive is no
	// file the source lists. Never nil.
	FileIDs []string `json:"file_ids"`

	// Match is how the archive's name relates to the source's files. Names
	// are compared case-insensitively, and the suffix a browser adds to a
	// repeated download (" (1)", "-1", ...) is ignored when the name without
	// it is a listed file and the name with it is not (MatchNormalized).
	Match ArchiveMatch `json:"match"`
	// MatchedFile is the listed file the archive's name matched, or nil.
	MatchedFile *ArchiveFileRef `json:"matched_file,omitempty"`
	// MatchNormalized reports that MatchedFile matched only once the
	// download-duplicate suffix was ignored.
	MatchNormalized bool `json:"match_normalized,omitzero"`
	// SameName lists the source's files that share the archive's name,
	// when several do (#680) - the files its content was compared with.
	// Absent when the name is one file's, or none's. MatchedFile is then
	// the one the content identified (MatchedBy says how); nil when it
	// could not tell (Match ambiguous) or the content is none of them.
	SameName []ArchiveFileRef `json:"same_name,omitempty"`
	// MatchedBy is MatchedByChecksum or MatchedBySize when the content
	// picked MatchedFile among SameName; empty when the name alone did.
	MatchedBy string `json:"matched_by,omitempty"`
	// Candidates are the files of SameName the archive's content could
	// not rule out, when it could not tell which one the archive is: an
	// ambiguous match (the expected file among them, or none expected),
	// or a mismatch when the expected file is not among them. Absent
	// otherwise.
	Candidates []ArchiveFileRef `json:"candidates,omitempty"`
	// MatchNote is core's sentence for a name several files share
	// (SameName): which file the content identified, that it could not
	// tell, or that it matches none of them - for a mismatch, the
	// mismatch's own sentence (ArchiveMismatchError.Sentence) - ending,
	// when no file ID is recorded for it, with that consequence. Empty
	// when SameName is. A frontend shows it as is.
	MatchNote string `json:"match_note,omitempty"`
	// Advertised is the file the update check advertised for this mod, or
	// nil when it advertised none (no update, a pinned or local mod, or a
	// check that failed - that failure is in Warnings).
	Advertised *ArchiveFileRef `json:"advertised,omitempty"`

	// Locked/LockedVersion are the profile ref's lock state; Refusal is the
	// lock refusal's sentence when Locked (UpdatePlan.Refusal's wording) -
	// Apply refuses a locked mod.
	Locked        bool   `json:"locked"`
	LockedVersion string `json:"locked_version,omitempty"`
	Refusal       string `json:"refusal,omitempty"`

	// Files is the sorted, game-dir-relative list of files the new version
	// would deploy, read off the archive's listing (ImportArchivePlan.Files).
	Files []string `json:"files"`
	// Hooks lists the update hooks Apply would run, in run order.
	Hooks []string `json:"hooks"`
	// Warnings holds the plan's diagnostics, unprefixed: a failed update
	// check, no file ID to record, the adapter's layout notes. A mismatch is
	// not among them - Match states it, and a frontend words it beside its
	// own way to proceed (ArchiveMismatchError.Sentence). Never nil.
	Warnings []string `json:"warnings"`
	// Handoffs is each shared path the update passes to the next mod in
	// load order, because the new version does not ship it (#638).
	// Additive; absent when there are none.
	Handoffs []HandOff `json:"handoffs,omitempty"`
	// CachePrune is what the prune that follows the update frees (#678),
	// as UpdatePlan.CachePrune.
	CachePrune *CachePruneSummary `json:"cache_prune,omitempty"`

	// matchedFileID is the file whose completion marker Apply stamps.
	matchedFileID string `json:"-"`
	// sourceManualOnly: the source classified the mod manual-only in the
	// metadata identifyUpdateArchive fetched (#543), so Apply records it.
	sourceManualOnly bool `json:"-"`
	// sourceDistributable: the source said explicitly that it serves the
	// mod (#627), so Apply clears any manual-only record of it.
	sourceDistributable bool               `json:"-"`
	fingerprint         archiveFingerprint `json:"-"`
	snapshot            installedSnapshot  `json:"-"`
}

// ArchiveMismatchError is the refusal of an archive that is not the file
// lmm expected it to be, when AcceptMismatch did not answer it: for
// ApplyUpdateFromArchive the file the update check advertised, and for an
// install from a file (ApplyImportArchive with InstallFromFile, #535) the
// file the install would download. Nothing has changed when it is returned.
type ArchiveMismatchError struct {
	ArchiveName string
	// Advertised is the file expected: the advertised update, or the file
	// the install would download.
	Advertised ArchiveFileRef
	// Matched is the listed file the archive is, or nil for a name the
	// source does not list.
	Matched *ArchiveFileRef
	// Install reports an install from a file rather than an update.
	Install bool
	// SameName and MatchedBy are the plan's (#680): the listed files that
	// share the archive's name, and what identified Matched among them -
	// nil Matched with SameName is content that matches none of them.
	SameName  []ArchiveFileRef
	MatchedBy string
	// Candidates are the plan's: the same-named files the content could
	// not tell apart, none of them Advertised, when Matched is nil.
	Candidates []ArchiveFileRef
}

// Error names both files and the way to proceed anyway.
func (e *ArchiveMismatchError) Error() string {
	if e.Install {
		return e.Sentence() + "; install from it anyway with --accept-mismatch"
	}
	return e.Sentence() + "; update from it anyway with --accept-mismatch"
}

// Sentence is the refusal without its remedy, for a frontend that words its
// own way to proceed beside it - the CLI's plan warning.
func (e *ArchiveMismatchError) Sentence() string {
	if len(e.SameName) > 0 {
		return e.sameNameSentence()
	}
	is := "a file the source does not list"
	if e.Matched != nil {
		is = fmt.Sprintf("the source's file %s", e.Matched.FileName)
	}
	expected := "the update the source advertised"
	if e.Install {
		expected = "the file lmm would install"
	}
	return fmt.Sprintf("%s is %s, not %s (%s) - it may be another flavor or loader's build",
		e.ArchiveName, is, expected, e.Advertised.FileName)
}

// sameNameSentence is Sentence for a name several listed files share
// (#680): the names are the same, so it says which file by version, and
// how the content told.
func (e *ArchiveMismatchError) sameNameSentence() string {
	expected := expectedPhrase(e.Install)
	if e.Matched == nil && len(e.Candidates) > 0 {
		return fmt.Sprintf("%s is one of %d of the source's files named %s that its content cannot tell apart, and none of them is %s, %s - it may be another flavor or loader's build",
			e.ArchiveName, len(e.Candidates), e.SameName[0].FileName, describeFileRef(e.Advertised), expected)
	}
	if e.Matched == nil {
		return fmt.Sprintf("%s is named like %d of the source's files, but its content matches none of them - it is not %s, %s, but a different build",
			e.ArchiveName, len(e.SameName), describeFileRef(e.Advertised), expected)
	}
	return fmt.Sprintf("%s is the source's %s, identified by its %s among %d files named %s - not %s, %s; it may be another flavor or loader's build",
		e.ArchiveName, describeFileRef(*e.Matched), e.MatchedBy, len(e.SameName), e.SameName[0].FileName, describeFileRef(e.Advertised), expected)
}

// Details implements the --json error envelope's extension point.
func (e *ArchiveMismatchError) Details() any {
	return archiveMismatchDetails{ArchiveName: e.ArchiveName, Advertised: e.Advertised, Matched: e.Matched, Install: e.Install,
		SameName: e.SameName, MatchedBy: e.MatchedBy, Candidates: e.Candidates}
}

type archiveMismatchDetails struct {
	ArchiveName string           `json:"archive_name"`
	Advertised  ArchiveFileRef   `json:"advertised"`
	Matched     *ArchiveFileRef  `json:"matched,omitempty"`
	Install     bool             `json:"install,omitzero"`
	SameName    []ArchiveFileRef `json:"same_name,omitempty"`
	MatchedBy   string           `json:"matched_by,omitempty"`
	Candidates  []ArchiveFileRef `json:"candidates,omitempty"`
}

// MismatchError is the refusal ApplyUpdateFromArchive returns for this
// plan when it is a mismatch, for a frontend that words it beforehand;
// nil when it is not.
func (p *UpdateFromArchivePlan) MismatchError() *ArchiveMismatchError {
	if p.Match != ArchiveMatchMismatch || p.Advertised == nil {
		return nil
	}
	return &ArchiveMismatchError{ArchiveName: p.ArchiveName, Advertised: *p.Advertised, Matched: p.MatchedFile,
		SameName: p.SameName, MatchedBy: p.MatchedBy, Candidates: p.Candidates}
}

// ErrArchiveIsInstalledVersion is PlanUpdateFromArchive's refusal of an
// archive that resolves to the version already installed: the ingest keys
// the cache by version, so it would overwrite the live entry the deployment
// and a rollback both read. Callers branch with errors.Is.
var ErrArchiveIsInstalledVersion = errors.New("the archive is the installed version")

// ArchiveVersionRequiredError is PlanUpdateFromArchive's refusal when
// nothing says which version an archive is: no advertised or listed file
// matches its name, its name carries no version, and no --version was given.
type ArchiveVersionRequiredError struct {
	ArchiveName string
	SourceID    string
	ModID       string
	// SameName and Note are set when several listed files share the
	// archive's name (#680): those files, and the plan's MatchNote - lmm
	// could not tell which one the archive is, or its content is none of
	// them.
	SameName []ArchiveFileRef
	Note     string
}

// Error names the archive, why nothing names its version, and the remedy.
func (e *ArchiveVersionRequiredError) Error() string {
	if e.Note != "" {
		return fmt.Sprintf("cannot tell which version %s is: %s; its name carries no version - give it with --version", e.ArchiveName, e.Note)
	}
	return fmt.Sprintf("cannot tell which version %s is: it is no file the source lists and its name carries no version - give it with --version", e.ArchiveName)
}

// Details implements the --json error envelope's extension point; the web
// UI reads version_required to ask for the version, and shows note.
func (e *ArchiveVersionRequiredError) Details() any {
	return archiveVersionRequiredDetails{ArchiveName: e.ArchiveName, SourceID: e.SourceID, ModID: e.ModID, VersionRequired: true,
		SameName: e.SameName, Note: e.Note}
}

type archiveVersionRequiredDetails struct {
	ArchiveName     string           `json:"archive_name"`
	SourceID        string           `json:"source_id"`
	ModID           string           `json:"mod_id"`
	VersionRequired bool             `json:"version_required"`
	SameName        []ArchiveFileRef `json:"same_name,omitempty"`
	Note            string           `json:"note,omitempty"`
}

// PlanUpdateFromArchive computes what updating (sourceID, modID) in
// profileName from archivePath would do. Network reads (one update check
// for this mod, one file listing) are expected; nothing is written.
//
// It refuses outright - an error, no plan - what can never be applied: an
// archive that cannot be ingested, a Workshop item (Steam updates those), an
// archive whose version nothing names (*ArchiveVersionRequiredError), and
// one that resolves to the installed version (the ingest keys the cache by
// version, so it would overwrite the live entry the deployment and a
// rollback both read). A locked mod gets a plan carrying Refusal, as
// PlanUpdate's does; Apply refuses it.
func (s *Service) PlanUpdateFromArchive(ctx context.Context, game *domain.Game, profileName, sourceID, modID, archivePath string, opts UpdateFromArchiveOptions) (*UpdateFromArchivePlan, error) {
	// #462: an update writes into the game directory, which holds the active
	// profile's mods, so it acts for that profile alone.
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbUpdate); err != nil {
		return nil, err
	}
	mod, err := s.GetInstalledMod(ctx, sourceID, modID, game.ID, profileName)
	if err != nil {
		return nil, err
	}
	if err := refuseExternal("update", mod, ReasonExternalNoUpdate); err != nil {
		return nil, err
	}
	fingerprint, err := fingerprintArchive(archivePath)
	if err != nil {
		return nil, err
	}

	plan := &UpdateFromArchivePlan{
		Archive:     archivePath,
		ArchiveName: filepath.Base(archivePath),
		Mod:         *mod,
		FromVersion: mod.Version,
		FileIDs:     []string{},
		Warnings:    []string{},
		fingerprint: fingerprint,
	}
	warn := func(format string, args ...any) {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(format, args...))
	}

	if err := s.identifyUpdateArchive(ctx, game, plan, warn); err != nil {
		return nil, err
	}
	if err := resolveUpdateArchiveVersion(plan, opts.Version); err != nil {
		return nil, err
	}
	if plan.ToVersion == mod.Version {
		return nil, fmt.Errorf("%w: %s is already at v%s, the version %s holds - nothing to update", ErrArchiveIsInstalledVersion, mod.Name, mod.Version, plan.ArchiveName)
	}
	// A mismatch is not repeated here: Match/Advertised/MatchedFile state
	// it, and each frontend words it beside its own way to proceed.
	if plan.Match != ArchiveMatchMismatch && len(plan.FileIDs) == 0 && mod.SourceID != domain.SourceLocal {
		noFileID(&plan.MatchNote, plan.ArchiveName, warn)
	}

	contents, err := s.planArchiveContents(ctx, game, archivePath, plan.ToVersion)
	if err != nil {
		return nil, err
	}
	gameAdapter, err := s.AdapterFor(game)
	if err != nil {
		return nil, err
	}
	plan.Files = withoutCacheOnly(gameAdapter, game, contents.files)
	plan.Warnings = append(plan.Warnings, contents.warnings...)
	if plan.Files == nil {
		plan.Files = []string{}
	}
	plan.Handoffs = s.planArchiveUpdateHandOffs(ctx, game, profileName, &mod.Mod, plan.ToVersion, contents.files)

	locked, lockedVersion, err := s.lockState(ctx, game.ID, profileName, mod.SourceID, mod.ID)
	if err != nil {
		return nil, err
	}
	if locked {
		plan.Locked, plan.LockedVersion = true, lockedVersion
		plan.Refusal = lockedRefUnlockOnlyMessage(mod.Mod, profileName, &domain.ModReference{Version: lockedVersion})
	}

	plan.Hooks = updateHookNames(s.resolvedHooksForPlan(ctx, game, profileName), opts.SkipHooks)
	if plan.snapshot, err = s.currentInstalledSnapshot(ctx, game.ID, profileName); err != nil {
		return nil, err
	}
	if !plan.Locked {
		plan.CachePrune = s.predictCachePrune(ctx, game, []pruneChange{{
			GameID: game.ID, Profile: profileName, SourceID: plan.Mod.SourceID, ModID: plan.Mod.ID,
			Version: plan.ToVersion, Previous: plan.FromVersion,
		}})
	}
	return plan, nil
}

// identifyUpdateArchive fills plan's Advertised, MatchedFile and Match from
// the source - one update check for this mod and one listing of its files. Every source failure is a warning: the plan then
// knows less, and says so, rather than refusing an archive the user has in
// hand. A local mod has no source to ask. The one error is ctx's, while
// the archive is read (#680).
func (s *Service) identifyUpdateArchive(ctx context.Context, game *domain.Game, plan *UpdateFromArchivePlan, warn func(string, ...any)) error {
	plan.Match = ArchiveMatchNone
	mod := &plan.Mod
	if mod.SourceID == domain.SourceLocal {
		return nil
	}

	var upd *domain.Update
	if UpdateCheckable(*mod) {
		updates, err := s.NewUpdater().CheckUpdates(ctx, game, []domain.InstalledMod{*mod}, nil, UpdateCheckOptions{})
		if err != nil {
			warn("could not check %s for an update: %v", mod.SourceID, err)
		}
		for i := range updates {
			u := &updates[i]
			if u.InstalledMod.SourceID == mod.SourceID && u.InstalledMod.ID == mod.ID && !u.RecompileNeeded {
				upd = u
				break
			}
		}
	}

	srcMod, err := s.GetMod(ctx, mod.SourceID, game.ID, mod.ID)
	if err != nil {
		warn("could not fetch %s's files from %s: %v", mod.Name, mod.SourceID, err)
		return nil
	}
	plan.sourceManualOnly = srcMod.ManualOnly
	plan.sourceDistributable = explicitlyDistributable(srcMod)                       // #627
	files, err := s.GetModFiles(withFreshFileLists(ctx), game, mod.SourceID, srcMod) // #676: matched against a file in hand - the source's own list
	if err != nil {
		warn("could not fetch %s's files from %s: %v", mod.Name, mod.SourceID, err)
		return nil
	}

	if upd != nil {
		if adv := advertisedFile(files, *upd); adv != nil {
			plan.Advertised = fileRef(adv)
			if plan.Advertised.Version == "" {
				// A file with no label of its own is the version the check
				// advertised it as.
				plan.Advertised.Version = upd.NewVersion
			}
		}
	}
	m, err := classifyArchive(ctx, files, plan.Archive, plan.ArchiveName, plan.Advertised, false)
	if err != nil {
		return err
	}
	plan.Match, plan.MatchedFile, plan.MatchNormalized = m.match, m.ref, m.normalized
	plan.SameName, plan.MatchedBy, plan.Candidates, plan.MatchNote = m.sameName, m.matchedBy, m.candidates, m.note
	return nil
}

// archiveClassification is how an archive relates to a mod's listed files
// and the one file expected of it - see classifyArchive.
type archiveClassification struct {
	match ArchiveMatch
	// ref is the listed file the archive is, nil for none; file is the
	// listing's own entry for it.
	ref        *ArchiveFileRef
	file       *domain.DownloadableFile
	normalized bool
	// sameName, matchedBy, candidates and note are the plan's SameName,
	// MatchedBy, Candidates and MatchNote (#680).
	sameName   []ArchiveFileRef
	matchedBy  string
	candidates []ArchiveFileRef
	note       string
}

// classifyArchive finds the listed file the archive at archivePath is - by
// its name (archiveName, nameCandidates), and among several files sharing
// that name by its content (identifyByContent, #680) - and says how that
// relates to expected: the advertised update (#530) or the file an install
// would download (#535, install), nil when nothing is expected. expected
// itself is ArchiveMatchAdvertised (the matched file then carries
// expected's version, which may be one the listing does not label), any
// other file or name is ArchiveMatchMismatch, and with nothing expected a
// listed file is ArchiveMatchListed and anything else ArchiveMatchNone.
//
// Same-named files the content cannot tell apart are ArchiveMatchAmbiguous
// only while the archive may still be the expected one - nothing is
// expected, or the expected file is among the files the content did not
// rule out. When it is not among them the archive is one of the others: a
// mismatch, as any other file is. Several files whose declared checksum
// is the archive's are the same bytes under several IDs, so when the
// expected file is one of them it is the match. The one error is ctx's,
// while the archive is read.
func classifyArchive(ctx context.Context, files []domain.DownloadableFile, archivePath, archiveName string, expected *ArchiveFileRef, install bool) (archiveClassification, error) {
	c := archiveClassification{match: ArchiveMatchNone}
	candidates, normalized := nameCandidates(files, archiveName)
	refOf := func(f *domain.DownloadableFile) ArchiveFileRef {
		ref := *fileRef(f)
		if expected != nil && f.ID == expected.ID {
			ref.Version = expected.Version
		}
		return ref
	}
	isExpected := func(f *domain.DownloadableFile) bool { return expected != nil && f.ID == expected.ID }

	var matched *domain.DownloadableFile
	var undecided []*domain.DownloadableFile
	switch len(candidates) {
	case 0:
	case 1:
		matched = candidates[0]
	default:
		for _, f := range candidates {
			c.sameName = append(c.sameName, refOf(f))
		}
		digest, err := digestArchive(ctx, archivePath, digestsDeclared(candidates))
		if ctxErr := ctx.Err(); ctxErr != nil {
			return c, ctxErr
		}
		survivors, by := identifyByContent(candidates, digest, err == nil)
		switch i := slices.IndexFunc(survivors, isExpected); {
		case by != "" && len(survivors) == 1:
			matched, c.matchedBy = survivors[0], by
		case by == MatchedByChecksum && i >= 0:
			matched, c.matchedBy = survivors[i], by
		default:
			undecided = survivors
		}
	}
	if matched != nil {
		c.ref, c.file, c.normalized = fileRef(matched), matched, normalized
	}
	for _, f := range undecided {
		c.candidates = append(c.candidates, refOf(f))
	}
	switch {
	case len(undecided) > 0 && (expected == nil || slices.ContainsFunc(undecided, isExpected)):
		c.match = ArchiveMatchAmbiguous
	case expected != nil && matched != nil && matched.ID == expected.ID:
		c.match = ArchiveMatchAdvertised
		c.ref.Version = expected.Version
	case expected != nil:
		c.match = ArchiveMatchMismatch
	case matched != nil:
		c.match = ArchiveMatchListed
	}
	if len(c.sameName) > 0 {
		c.note = sameNameNote(c, archiveName, expected, install)
	}
	return c, nil
}

// sameNameNote is the plan's MatchNote for c, whose name several listed
// files share (#680).
func sameNameNote(c archiveClassification, archiveName string, expected *ArchiveFileRef, install bool) string {
	n, listedName := len(c.sameName), c.sameName[0].FileName
	switch c.match {
	case ArchiveMatchMismatch:
		e := &ArchiveMismatchError{ArchiveName: archiveName, Advertised: *expected, Matched: c.ref, Install: install,
			SameName: c.sameName, MatchedBy: c.matchedBy, Candidates: c.candidates}
		return e.Sentence()
	case ArchiveMatchAmbiguous:
		note := fmt.Sprintf("%d of the source's files are named %s, and lmm could not tell which one this is from what the source declares about them", n, listedName)
		if left := len(c.candidates); left < n {
			note = fmt.Sprintf("%d of the source's files are named %s; this archive's content rules out %d of them, and lmm could not tell which of the other %d this is",
				n, listedName, n-left, left)
		}
		if expected != nil && slices.ContainsFunc(c.candidates, func(r ArchiveFileRef) bool { return r.ID == expected.ID }) {
			note += fmt.Sprintf(" - it may be %s, %s", describeFileRef(*expected), expectedPhrase(install))
		}
		return note
	case ArchiveMatchAdvertised:
		return fmt.Sprintf("%d of the source's files are named %s, and this archive's %s identifies it as %s, %s",
			n, listedName, c.matchedBy, describeFileRef(*c.ref), expectedPhrase(install))
	case ArchiveMatchListed:
		return fmt.Sprintf("%d of the source's files are named %s, and this archive's %s identifies it as %s",
			n, listedName, c.matchedBy, describeFileRef(*c.ref))
	default:
		return fmt.Sprintf("%s is named like %d of the source's files, but its content matches none of them, so it is a different build", archiveName, n)
	}
}

// expectedPhrase names the file an archive was expected to be.
func expectedPhrase(install bool) string {
	if install {
		return "the file lmm would install"
	}
	return "the update the source advertised"
}

// describeFileRef names a listed file by version and ID - the way to tell
// apart files that share a name: "v4.15.9 (file 5001)", or "file 5001"
// when it has no version.
func describeFileRef(r ArchiveFileRef) string {
	if r.Version == "" {
		return "file " + r.ID
	}
	return fmt.Sprintf("v%s (file %s)", strings.TrimPrefix(r.Version, "v"), r.ID)
}

// archiveDigest is an archive's exact size and checksums (lowercase hex),
// for telling apart listed files that share its name (#680). A checksum no
// candidate declares is not computed, and is empty.
type archiveDigest struct {
	size              int64
	md5, sha1, sha256 string
}

// digestNeed is which checksums some candidate declares - the only ones
// worth reading the archive for.
type digestNeed struct{ md5, sha1, sha256 bool }

// digestsDeclared is the checksums any of files declares.
func digestsDeclared(files []*domain.DownloadableFile) digestNeed {
	var n digestNeed
	for _, f := range files {
		n.md5 = n.md5 || f.MD5 != ""
		n.sha1 = n.sha1 || f.SHA1 != ""
		n.sha256 = n.sha256 || f.SHA256 != ""
	}
	return n
}

// digestArchive is path's size and the checksums need names, read once;
// with none needed it only stats the file. It stops when ctx is done,
// checking between chunks, and then returns ctx's error.
func digestArchive(ctx context.Context, path string, need digestNeed) (archiveDigest, error) {
	if !need.md5 && !need.sha1 && !need.sha256 {
		info, err := os.Stat(path)
		if err != nil {
			return archiveDigest{}, err
		}
		return archiveDigest{size: info.Size()}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return archiveDigest{}, err
	}
	defer func() { _ = f.Close() }()
	var writers []io.Writer
	hashers := map[*string]hash.Hash{}
	var d archiveDigest
	for _, h := range []struct {
		on  bool
		dst *string
		new func() hash.Hash
	}{{need.md5, &d.md5, md5.New}, {need.sha1, &d.sha1, sha1.New}, {need.sha256, &d.sha256, sha256.New}} {
		if h.on {
			hashers[h.dst] = h.new()
			writers = append(writers, hashers[h.dst])
		}
	}
	w := io.MultiWriter(writers...)
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return archiveDigest{}, err
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			_, _ = w.Write(buf[:n])
			d.size += int64(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return archiveDigest{}, rerr
		}
	}
	for dst, h := range hashers {
		*dst = hex.EncodeToString(h.Sum(nil))
	}
	return d, nil
}

// identifyByContent narrows candidates that share an archive's name to the
// ones its content may be (#680), using only what the source declares:
//
//   - a file whose declared size or any declared checksum differs from the
//     archive's is ruled out;
//   - files whose declared checksum matches are preferred: they are the
//     survivors, by MatchedByChecksum (several are identical copies);
//   - else exactly one whose declared size matches, with no remaining file
//     declaring neither, is the survivor by MatchedBySize;
//   - else every file not ruled out survives, by nothing - lmm cannot tell
//     which (a file is never identified by eliminating the others alone).
//
// No survivor is a different build. ok false (the archive could not be
// read) rules nothing out.
func identifyByContent(candidates []*domain.DownloadableFile, d archiveDigest, ok bool) (survivors []*domain.DownloadableFile, by string) {
	if !ok {
		return candidates, ""
	}
	var bySum, rest []*domain.DownloadableFile
	sized := 0
	for _, f := range candidates {
		declared, contradicted := false, f.Size > 0 && f.Size != d.size
		for _, pair := range [][2]string{{f.SHA256, d.sha256}, {f.SHA1, d.sha1}, {f.MD5, d.md5}} {
			if pair[0] == "" {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(pair[0]), pair[1]) {
				declared = true
			} else {
				contradicted = true
			}
		}
		switch {
		case contradicted:
		case declared:
			bySum = append(bySum, f)
		default:
			rest = append(rest, f)
			if f.Size > 0 {
				sized++
			}
		}
	}
	switch {
	case len(bySum) > 0:
		return bySum, MatchedByChecksum
	case len(rest) == 1 && sized == 1:
		return rest, MatchedBySize
	}
	return rest, ""
}

// advertisedFile is the listed file upd advertises: the file its
// FileIDReplacements names (#504/#505 - the check stated that exact file),
// else the sole file listed at upd.NewVersion. Several candidates, or none
// listed, advertise nothing a name can be compared with.
func advertisedFile(files []domain.DownloadableFile, upd domain.Update) *domain.DownloadableFile {
	var named []string
	for _, id := range upd.FileIDReplacements {
		if !slices.Contains(named, id) {
			named = append(named, id)
		}
	}
	pick := func(match func(f *domain.DownloadableFile) bool) *domain.DownloadableFile {
		var found *domain.DownloadableFile
		for i := range files {
			if !match(&files[i]) {
				continue
			}
			if found != nil {
				return nil
			}
			found = &files[i]
		}
		return found
	}
	if len(named) > 0 {
		if len(named) != 1 {
			return nil
		}
		return pick(func(f *domain.DownloadableFile) bool { return f.ID == named[0] })
	}
	if upd.NewVersion == "" {
		return nil
	}
	return pick(func(f *domain.DownloadableFile) bool { return f.Version == upd.NewVersion })
}

// resolveUpdateArchiveVersion sets plan's ToVersion and FileIDs from its
// Match (#530) - see resolveArchiveVersion.
func resolveUpdateArchiveVersion(plan *UpdateFromArchivePlan, override string) error {
	version, fileID, err := resolveArchiveVersion(plan.MatchedFile, plan.ArchiveName, override, plan.Mod.SourceID, plan.Mod.ID, plan.SameName, plan.MatchNote)
	if err != nil {
		return err
	}
	if fileID != "" {
		plan.FileIDs = []string{fileID}
		plan.matchedFileID = fileID
	}
	plan.ToVersion = version
	return nil
}

// resolveArchiveVersion is the version and file ID an archive records, from
// the listed file its name matched (#530, and #535's install from a file):
//
//   - a matched file: its version and ID (an advertised or expected file
//     without a label of its own carries the version it was offered as);
//     a matched file without a label takes the archive name's version.
//   - no matched file: the archive name's version, no file ID.
//
// A mismatch records the matched file's identity too - what Apply records if
// the user accepts it. override (--version) replaces the version in every
// case, never the ID. A version nothing names is
// *ArchiveVersionRequiredError, carrying sameName and note (#680) when
// several listed files share the archive's name.
func resolveArchiveVersion(matched *ArchiveFileRef, archiveName, override, sourceID, modID string, sameName []ArchiveFileRef, note string) (version, fileID string, err error) {
	if matched != nil && cache.VerifiableFileID(matched.ID) {
		fileID = matched.ID
	}
	if matched != nil {
		version = matched.Version
	}
	if version == "" {
		version = domain.ExtractVersionFromName(strings.TrimSuffix(archiveName, filepath.Ext(archiveName)))
	}
	if override != "" {
		version = override
	}
	if version == "" {
		return "", "", &ArchiveVersionRequiredError{ArchiveName: archiveName, SourceID: sourceID, ModID: modID, SameName: sameName, Note: note}
	}
	return version, fileID, nil
}

// noFileIDWarning is the plan warning for an archive that records no file
// ID, shared by the update and the install from a file.
func noFileIDWarning(archiveName string) string {
	return archiveName + " is no file the source lists, so no file ID is recorded: future update checks compare versions only"
}

// noFileIDTail ends a same-name MatchNote whose archive records no file ID
// (#680): the note already says why, so the consequence joins it rather
// than repeating the reason as a warning.
const noFileIDTail = "; no file ID is recorded, so future update checks compare versions only"

// noFileID states that an archive records no file ID: at the end of its
// same-name note when it has one (#680), else as noFileIDWarning.
func noFileID(note *string, archiveName string, warn func(string, ...any)) {
	if *note != "" {
		*note += noFileIDTail
		return
	}
	warn("%s", noFileIDWarning(archiveName))
}

// fileRef is f as an ArchiveFileRef.
func fileRef(f *domain.DownloadableFile) *ArchiveFileRef {
	return &ArchiveFileRef{ID: f.ID, FileName: f.FileName, Version: f.Version}
}

// downloadDuplicateSuffix is what a browser appends to a file name it has
// already saved once: " (1)" / "(1)" (Chrome, Firefox) or "-1" / "_1".
var downloadDuplicateSuffix = regexp.MustCompile(`(?: ?\(\d+\)|[-_]\d+)$`)

// nameCandidates finds the listed files an archive's name names (#530).
// In order, the first rule that names any file wins:
//
//  1. the name exactly, when exactly one file has it;
//  2. the name, case-insensitively;
//  3. the name without a download-duplicate suffix before its extension,
//     case-insensitively (normalized reports this rule).
//
// Because the raw name is tried first, normalisation can never move a match
// from one listed file to another: "Mod-1.2-1.zip" stays itself when it is
// listed, and is read as "Mod-1.2.zip" only when it is not. Several
// distinct files of one name are all returned, for identifyByContent to
// tell apart (#680) - never one guessed by name.
func nameCandidates(files []domain.DownloadableFile, name string) (candidates []*domain.DownloadableFile, normalized bool) {
	collect := func(eq func(string) bool) []*domain.DownloadableFile {
		var found []*domain.DownloadableFile
		for i := range files {
			if files[i].FileName == "" || !eq(files[i].FileName) {
				continue
			}
			if !slices.ContainsFunc(found, func(f *domain.DownloadableFile) bool { return f.ID == files[i].ID }) {
				found = append(found, &files[i])
			}
		}
		return found
	}
	if c := collect(func(n string) bool { return n == name }); len(c) == 1 {
		return c, false
	}
	if c := collect(func(n string) bool { return strings.EqualFold(n, name) }); len(c) > 0 {
		return c, false
	}
	stems := undupedNames(name)
	if len(stems) == 0 {
		return nil, false
	}
	c := collect(func(n string) bool {
		return slices.ContainsFunc(stems, func(c string) bool { return strings.EqualFold(n, c) })
	})
	return c, len(c) > 0
}

// undupedNames is name with its download-duplicate suffix removed, once per
// way of reading its extension (".zip", and ".tar.gz" for a name ending in
// it); empty when no reading has such a suffix.
func undupedNames(name string) []string {
	ext := filepath.Ext(name)
	exts := []string{ext}
	if inner := filepath.Ext(strings.TrimSuffix(name, ext)); strings.EqualFold(inner, ".tar") {
		exts = append(exts, inner+ext)
	}
	var out []string
	for _, e := range exts {
		stem := strings.TrimSuffix(name, e)
		if loc := downloadDuplicateSuffix.FindStringIndex(stem); loc != nil && loc[0] > 0 {
			out = append(out, stem[:loc[0]]+e)
		}
	}
	return out
}

// updateHookNames lists the hooks an update runs, in run order, skipping
// unconfigured ones: uninstall.before_each and install.before_each, the
// Replace, then uninstall.after_each and install.after_each.
func updateHookNames(hooks *ResolvedHooks, skipHooks bool) []string {
	names := []string{}
	if skipHooks || hooks == nil {
		return names
	}
	for _, h := range []struct{ name, cmd string }{
		{"uninstall.before_each", hooks.GetUninstallBeforeEach()},
		{"install.before_each", hooks.GetInstallBeforeEach()},
		{"uninstall.after_each", hooks.GetUninstallAfterEach()},
		{"install.after_each", hooks.GetInstallAfterEach()},
	} {
		if h.cmd != "" {
			names = append(names, h.name)
		}
	}
	return names
}

// ApplyUpdateFromArchive performs plan: it ingests the archive into the cache
// under the installed mod's identity at plan.ToVersion, stamps the matched
// file's completion marker, and hands over to ApplyUpdate's own tail
// (commitUpdate) - hooks, Replace, the DB swap that records
// previous_version/previous_file_ids, the archive's checksum (#514), the
// profile ref, the merged-pak sync. sink may be nil.
//
// Refused before anything is written: a stale plan (the installed set or
// the archive changed - ErrStalePlan), a Workshop item, a locked mod
// (ErrModLocked, #325), and a mismatched archive opts.AcceptMismatch has not
// answered (*ArchiveMismatchError). A failure after the ingest removes the
// cache entry this call created - unless the row already records it, which
// only a failed compensation can leave behind.
func (s *Service) ApplyUpdateFromArchive(ctx context.Context, game *domain.Game, plan *UpdateFromArchivePlan, opts UpdateFromArchiveOptions, sink EventSink) (*UpdateApplyResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &UpdateApplyResult{}, err
	}
	defer release()
	return s.applyUpdateFromArchive(ctx, game, plan, opts, sink)
}

func (s *Service) applyUpdateFromArchive(ctx context.Context, game *domain.Game, plan *UpdateFromArchivePlan, opts UpdateFromArchiveOptions, sink EventSink) (*UpdateApplyResult, error) {
	result := &UpdateApplyResult{}
	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}
	mod := plan.Mod
	profileName := mod.ProfileName

	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbUpdate); err != nil {
		return result, err
	}
	if err := s.checkPlanFresh(ctx, mod.GameID, profileName, plan.snapshot); err != nil {
		return result, err
	}
	current, err := fingerprintArchive(plan.Archive)
	if err != nil {
		return result, err
	}
	if current != plan.fingerprint {
		return result, fmt.Errorf("%w: %s changed since the plan was computed", ErrStalePlan, plan.Archive)
	}
	if err := refuseExternal("update", &mod, ReasonExternalNoUpdate); err != nil {
		return result, err
	}
	if err := s.refuseLockedUpdate(ctx, game, profileName, &mod); err != nil {
		return result, err
	}
	if e := plan.MismatchError(); e != nil && !opts.AcceptMismatch {
		return result, e
	}

	autoName, autoWarn := s.autoSnapshot(ctx, game, profileName, OpUpdate)
	result.Warnings = prependWarning(result.Warnings, autoWarn)
	result.Notes = prependSnapshotNote(result.Notes, autoName)

	hooks, err := s.resolvedHooks(ctx, game, profileName)
	if err != nil {
		return result, err
	}
	runner, err := s.hookRunner(ctx)
	if err != nil {
		return result, err
	}

	scope := Scope{Op: OpUpdate, ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}}
	warn := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: scope, Phase: UpdateWarning, Message: msg})
	}

	ident := importIdentity{sourceID: mod.SourceID, modID: mod.ID, version: plan.ToVersion}
	importOpts := ImportOptions{SourceID: mod.SourceID, ModID: mod.ID, ProfileName: profileName,
		// #614: the new version's installer replays the recorded choices,
		// unless this call answers it.
		fomod: s.fomodInputFor(ctx, game, profileName, s.recordedRef(ctx, game.ID, profileName, mod.SourceID, mod.ID), mod.SourceID, mod.ID, opts.Fomod),
		// #639: the archive is the files the row will record; it fills the
		// entry that set is, never another set's at the same version.
		entryFor: s.fileSetEntryFor(ctx, game, plan.FileIDs, nil),
		// #644: committed by commitUpdate, after its last refusal.
		stage: true,
		// #664: the ingest's extraction is the update's first step.
		onExtract: func() {
			emit(StepEvent{Scope: scope, Phase: ArchiveExtracting, File: &domain.DownloadableFile{FileName: plan.ArchiveName}})
		},
	}
	if archiveEntryApplies(mod.SourceID, plan.FileIDs) {
		// #644: an archive no source file is: a tree of its own.
		entryFor, err := archiveEntryFor(plan.Archive, "")
		if err != nil {
			return result, fmt.Errorf("import failed: %w", err)
		}
		importOpts.entryFor = entryFor
	}
	imported, err := s.newImporter(game).importWithIdentity(ctx, plan.Archive, game, importOpts, ident)
	if err != nil {
		return result, fmt.Errorf("import failed: %w", err)
	}
	staged := imported.staged
	defer func() {
		if err := staged.discard(); err != nil {
			s.logger().Warn("removing failed update's staged tree", "path", staged.root, "err", err)
		}
	}()

	newMod := mod.Mod
	newMod.Version = plan.ToVersion
	// The tree the ingest wrote: the resolved installer's variant, or the
	// plain entry - never the installed row's own (#614), which becomes the
	// row's PREVIOUS variant after the update.
	newMod.Variant = imported.Mod.Variant
	fileIDs := slices.Clone(plan.FileIDs)
	// #197 C1: a DeployCompile merge source is retained under its own
	// filename, and a row that does not record it is invisible to every
	// future merge - the archive import's own rule.
	if imported.RetainedFileID != "" && !slices.Contains(fileIDs, imported.RetainedFileID) {
		fileIDs = append(fileIDs, imported.RetainedFileID)
	}
	if plan.matchedFileID != "" {
		if err := markFileCompleteIn(staged.cache, staged.key, plan.matchedFileID); err != nil {
			warn("could not mark cache entry complete: %v", err)
		}
	}
	checksums := archiveChecksums(plan.Archive, fileIDs, warn)
	// created is the commit's answer: whether the entry the tree became did
	// not exist until it did (#639). Nothing is created before the commit.
	created := false

	err = s.commitUpdate(ctx, game, profileName, updateCommit{
		mod:       mod,
		newMod:    &newMod,
		fileIDs:   fileIDs,
		checksums: checksums,
		scope:     scope,
		hooks:     hooks,
		runner:    runner,
		hookCtx:   hookContextFor(game),
		fomod:     cmpFomod(imported.fomod),
		// A file the user picked is their version of the mod (#613).
		byUser: true,
		// #644: the staged tree becomes the new version's entry only once
		// the before_each hooks have passed.
		commitEntry: func() error {
			key := modCacheKey(game.ID, newMod)
			notes, err := s.keepEditsOverwritten(ctx, game, s.getInstaller(game), key, staged.path())
			for _, n := range notes {
				warn("%s", n)
			}
			if err != nil {
				return fmt.Errorf("import failed: %w", err)
			}
			created, err = staged.commit(ctx, s.GetGameCache(game), modCacheKey(game.ID, newMod))
			if err != nil {
				return fmt.Errorf("import failed: %w", err)
			}
			return nil
		},
	}, UpdateOptions{Force: opts.Force, SkipHooks: opts.SkipHooks}, result, emit)
	if err != nil {
		s.discardUpdateArchiveEntry(game, plan, newMod.Variant, created, warn)
		return result, err
	}
	switch {
	case plan.sourceManualOnly:
		s.recordManualOnly(ctx, game.ID, mod.SourceID, mod.ID) // #543
	case plan.sourceDistributable:
		s.clearManualOnly(ctx, game.ID, mod.SourceID, mod.ID) // #627
	}
	return result, nil
}

// discardUpdateArchiveEntry removes the cache entry a failed
// ApplyUpdateFromArchive created, so a refusal or failure leaves the cache as
// it found it. It leaves an entry the ingest did not create (created is the
// ingest's own answer at the key it wrote, #639 - never a plan's
// prediction, which another set's entry could make wrong), and one the row
// records after all (a compensation that itself failed): deleting that would
// strand the deployment it backs.
func (s *Service) discardUpdateArchiveEntry(game *domain.Game, plan *UpdateFromArchivePlan, variant string, created bool, warn func(string, ...any)) {
	if !created {
		return
	}
	ctx := context.Background()
	mod := plan.Mod
	if row, err := s.GetInstalledMod(ctx, mod.SourceID, mod.ID, game.ID, mod.ProfileName); err != nil || row.Version == plan.ToVersion {
		return
	}
	if err := s.GetGameCache(game).Delete(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: plan.ToVersion, Variant: variant}); err != nil && !errors.Is(err, context.Canceled) {
		s.logger().Warn("removing failed update's cache entry", "mod", mod.ID, "version", plan.ToVersion, "err", err)
		warn("could not remove the failed update's cache entry %s@%s: %v", mod.ID, plan.ToVersion, err)
	}
}

// refuseLockedUpdate is the lock gate both update applies share (#97, #325):
// a locked ref refuses an update entirely. A profile that cannot be read
// cannot hold a lock and falls through - unless the read was cancelled
// (Ruling 16 (C)), which is a profile never asked.
func (s *Service) refuseLockedUpdate(ctx context.Context, game *domain.Game, profileName string, mod *domain.InstalledMod) error {
	prof, err := s.NewProfileManager().Get(ctx, game.ID, profileName)
	if err != nil {
		return ctx.Err()
	}
	if ref := prof.FindRef(mod.SourceID, mod.ID); ref != nil && ref.Locked {
		return LockedRefUnlockOnlyRefusalError(mod.Mod, profileName, ref)
	}
	return nil
}
