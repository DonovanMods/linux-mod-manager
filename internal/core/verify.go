package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source/httpclient"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// VerifyTier selects how much of the verify engine's work runs: VerifyLocal
// is entirely offline (cache/DB state only), VerifyFull additionally
// contacts each installed mod's source (version-record and merged-pak
// checks). Later tasks gate the network-touching phases on this.
type VerifyTier int

// VerifyLocal and VerifyFull are VerifyTier's two values, in strictness
// order: VerifyLocal is the default (offline) tier, VerifyFull the
// network-touching one VerifyOptions.Tier opts into (`lmm verify --full`).
const (
	VerifyLocal VerifyTier = iota
	VerifyFull
)

// verifyTierNames maps each VerifyTier to its wire name. Keep in declaration
// order.
var verifyTierNames = [...]string{
	VerifyLocal: "local",
	VerifyFull:  "full",
}

// String returns the tier's wire name.
func (t VerifyTier) String() string {
	if t >= 0 && int(t) < len(verifyTierNames) && verifyTierNames[t] != "" {
		return verifyTierNames[t]
	}
	return fmt.Sprintf("verify_tier(%d)", int(t))
}

// MarshalText implements encoding.TextMarshaler.
func (t VerifyTier) MarshalText() ([]byte, error) { return []byte(t.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (t *VerifyTier) UnmarshalText(b []byte) error {
	for i, n := range verifyTierNames {
		if n == string(b) {
			*t = VerifyTier(i)
			return nil
		}
	}
	return fmt.Errorf("unknown verify tier %q", b)
}

// VerifyOptions configures a verify run.
type VerifyOptions struct {
	Tier      VerifyTier `json:"tier"`
	Fix       bool       `json:"fix"`
	ModFilter string     `json:"mod_filter,omitempty"`
	// Force runs the tier even when an unchanged installation could be
	// answered from the last run's memo (#336), and replaces that memo with
	// the fresh answer.
	//
	// `lmm verify` always sets it: a user who types the command is asking
	// for a real look at the disk, and the memo's fingerprint cannot see a
	// file rewritten at the same size and mtime. The web UI's Health card
	// sets it for Re-verify and leaves it off for a plain hydrate, which is
	// the case the memo exists for.
	Force bool `json:"force,omitempty"`

	// Refresh makes the full tier's version check ask every mod's source
	// again (#672): without it, a mod whose recorded version verify already
	// confirmed, and that its source says has not changed since, is not
	// asked about again (VerifyResult.VersionUnchanged). `lmm verify
	// --refresh`, and the web UI's Re-verify. It implies Force: a memo's
	// answer would be no fresher.
	Refresh bool `json:"refresh,omitzero"`

	// observe makes a non-nil sink a watcher of whatever run happens rather
	// than a reason to run: the memo still answers (and stores) as if there
	// were no sink, and a hit reports nothing. Set only by
	// Service.VerifyReportWithProgress (#583).
	observe bool
}

// VerifyFinding is one reported row - a per-file or per-mod outcome from a
// verify run. FileID/Note are blank when the finding isn't about a single
// file (e.g. a mod-level file-count-mismatch row).
//
// Recorded/Effective/Version mirror the identically-named VerifyEvent extras
// (Recorded/Effective for version_mismatch, Version for missing) - additive
// fields (#224 follow-up) so a caller that only has the final VerifyResult
// (not a progress listener) can still render the recorded/effective
// versions. resolveLast clears them whenever a
// row's Status resolves away from missing/version_mismatch, so a repaired
// row never carries a stale pre-repair value. The CLI's own text/JSON
// rendering is untouched by these fields - it still reads the VerifyEvent
// extras (text mode), and its --json is the VerifyReport document itself
// (doVerify in cmd/lmm/verify.go), so a new field here reaches it as is.
type VerifyFinding struct {
	ModID   string `json:"mod_id,omitempty"`
	ModName string `json:"mod_name,omitempty"`
	FileID  string `json:"file_id,omitempty"`
	// Root is the game directory FileID is relative to when FileID names a
	// deployed file: absent for the mod_path, "install_path" for a file
	// deployed under the game root (#629). A frontend shows the latter as
	// "<game root>/<file_id>".
	Root      domain.DeployRoot `json:"root,omitzero"`
	Status    string            `json:"status,omitempty"`
	Note      string            `json:"note,omitempty"`
	Recorded  string            `json:"recorded,omitempty"`
	Effective string            `json:"effective,omitempty"`
	Version   string            `json:"version,omitempty"`
	// DisplayVersion is Version as a person reads it when it is a Workshop
	// content id (domain.Mod.DisplayVersion, #458).
	DisplayVersion string `json:"display_version,omitempty"`

	// Fixable reports whether a `verify --fix` run would ATTEMPT a repair
	// for this row as it stands (#332). It is set from the same decision
	// points the repairs themselves are gated on - not from a second,
	// drifting table - so a frontend offering a per-finding "Repair"
	// affordance never has to guess, and never has to reimplement the
	// question in JavaScript.
	//
	// The full table, derived from the engine (this file and
	// verify_repair.go):
	//
	//	stale_deployment      convergePass removes it under --fix, except one
	//	                      whose mod now belongs somewhere it is not
	//	                      deployed yet (#697, MovedReason)
	//	stale_compile         always, on a plain run: --fix's merged-pak
	//	                      resync (syncMergedPakPass) regenerates it
	//	missing               a non-local source: redownloadModFile
	//	cache_incomplete      a non-local source with a recorded file:
	//	                      redownloadModFile refills the row's own entry
	//	                      (#642); a mod with no recorded file is not,
	//	                      nor is a deployed copy convergence kept as the
	//	                      only one left (#645, LastCopyReason)
	//	cache_link            always: --fix removes the link or special
	//	                      file from the cache entry (#659); a recorded
	//	                      member it stood for is then a cache_incomplete
	//	                      row with that row's own fixability
	//	no_checksum           a non-local source: redownload-to-populate,
	//	                      or, for a file the source won't serve, a fill
	//	                      from the mod's own complete cache entry (#514)
	//	needs_reingest        a non-local source: redownload re-ingests
	//	external_stale        always, on a plain run: --fix records the
	//	                      revision Steam's manifest names for the
	//	                      item (#538) - a record write, no files
	//	version_mismatch      a non-local source AND an UNLOCKED ref - a
	//	                      locked ref's Version is the lock's target, and
	//	                      --fix refuses to rewrite it (#97)
	//	loader_plugin_unlinked
	//	                      always, on a plain run: --fix re-deploys the
	//	                      mod through the ordinary installer (#359)
	//	loader_deployed_outside_loader
	//	                      only when the mod's CACHE entry is a layout
	//	                      the BepInEx normaliser rewrites under
	//	                      BepInEx/ - otherwise a re-deploy would put
	//	                      the files straight back (#424)
	//	loader_nested_tree    on a plain run not scoped to one mod: --fix
	//	                      removes the untracked links into the game's
	//	                      own cache that make up the nested BepInEx/
	//	                      tree (#413); a ModFilter run leaves every
	//	                      nested tree alone, since none belongs to one
	//	                      mod
	//	deployed_modified     never: a copy or hardlink the user changed is
	//	                      theirs, and --fix leaves it (#466)
	//	deployed_overridden   never: a mod file the profile's overrides
	//	                      replace is the profile's choice (#630)
	//	override_stale        when the mod's cached copy is there, on the
	//	                      game's active profile: --fix puts the mod's
	//	                      own file back in place of an overridden copy
	//	                      the profile no longer overrides (#630)
	//	orphaned_record       only on the game's active profile: --fix drops
	//	                      deployed-file records no installed mod owns,
	//	                      removing nothing (#469); another profile's
	//	                      purge judges its own
	//	catalog_missing       never: re-link or uninstall is the user's
	//	                      call (#590), not --fix's
	//	listed_not_installed  never: installing the mod (lmm install) or
	//	                      removing the entry (lmm profile
	//	                      remove-entry) is the user's call (#687),
	//	                      not --fix's
	//	everything else       never - ok, skipped, file_count_mismatch,
	//	                      missing_cache (no recorded file to download
	//	                      again, #469),
	//	                      loader_foreign_nested_tree (lmm cannot prove
	//	                      the files are its own),
	//	                      version_unverifiable (nothing to repair it
	//	                      with) and conversion_failed (a conversion is
	//	                      retried only when a merge INPUT changes, which
	//	                      --fix does not itself decide)
	//
	// The four whose repair DEPLOYS - stale_compile, version_mismatch (its
	// re-link), loader_plugin_unlinked and loader_deployed_outside_loader -
	// are additionally never fixable on a game whose adapter refuses
	// (deployRefusal, #413): --fix leaves them as they are, and their
	// FixableReason is the refusal, remedy included.
	//
	// A row produced BY a --fix run always reports false: its repair has
	// already been attempted, refused, or completed, so "a --fix run would
	// act on this" is no longer true of it. That is what makes the field
	// useful on the verify_fix PLAN document (a Fix=false run), which is
	// where the web UI reads it.
	Fixable bool `json:"fixable,omitzero"`

	// FixableReason is the ENGINE's own reason this finding will not be
	// repaired, or empty when Fixable is true (or when the row is not a
	// problem at all - an "ok" or "skipped" row has nothing to explain).
	// Two kinds of "skipped" version-check row carry one. A check the
	// source refused for want of a key (AuthSource, #582): "<Source> needs
	// an API key" is the honest reason no repair is on offer, or "<Source>
	// rejected its API key" when the user has supplied one. And a check
	// lmm could not make for now (#671): "<Source> rate limit: try again in
	// 30s" for a throttle the retries could not outlast, or "lmm is not
	// asking <Source> again until 14:05:00" for a hold - a throttle's, a
	// spent quota's, or lmm's own after repeated failures.
	// #334: it exists so a frontend offering a per-finding "Repair"
	// affordance can say WHY the button is absent without reimplementing
	// the question - the web UI carried a hand-maintained status->sentence
	// table plus a locked/unlocked guess read off a separate library fetch,
	// which could not see the local-source case at all and had no honest
	// word for it.
	//
	// It is derived at the same decision points Fixable is, from the same
	// inputs, so the two can never disagree about a row. The wordings are
	// sentence fragments in the engine's own voice, meant to be rendered
	// after a lead-in like "Not fixable: ".
	//
	// One deliberate hedge (#325, review M2). A LOCKED ref's missing /
	// no_checksum / needs_reingest rows still report Fixable true with no
	// reason, even though the repair may refuse at attempt time: whether
	// the source can still serve the recorded version's own file is a
	// question only a network call answers, and a reporting-only run must
	// not pay for one. Fixable's own wording is what stays true here ("a
	// --fix run would ATTEMPT a repair" - it does attempt, then declines),
	// and Fixable must NOT be set false on the strength of the lock alone:
	// that would suppress the affordance for a source that CAN serve the
	// version, which is the common case. So the same locked mod can carry a
	// version_mismatch row that says "Not fixable: the ref is locked ..."
	// beside a missing row that offers Repair; the refusal for the second
	// one arrives on the repaired document, as note "locked".
	FixableReason string `json:"fixable_reason,omitzero"`

	// ModURL is the mod's page on its source, set on a row whose --fix
	// re-download failed (#514): the place to fetch the file by hand. Taken
	// from the failure's *DownloadError, so it is already limited to http(s)
	// by domain.SafeWebURL; empty when the source gave no usable page.
	ModURL string `json:"mod_url,omitzero"`

	// SourceID names the source ModURL is a page of (#517), set whenever
	// ModURL is: a frontend names the link "Open on <source>", and the row
	// carries no other source to name. Same key as DownloadError's details.
	// A catalog_missing row (#590) sets it too: the source to re-link in,
	// and a listed_not_installed row (#687): the entry's source.
	SourceID string `json:"source_id,omitzero"`

	// Repair is what a --fix run did to make this row healthy, in the
	// words of the repair's own sub-line (#517): "Re-downloaded OK",
	// "Checksum filled from the cached files (...)". It is set only on a
	// row a repair resolved to "ok", because that is the one outcome the
	// row cannot tell on its own - a repaired "ok" and an untouched "ok"
	// are otherwise the same document, and a run's repair sub-lines are
	// events, which a long run's bounded ring drops long before a person
	// opens the finished job. The "fixed_*" statuses are self-describing
	// (their Note says what was done) and leave it empty.
	Repair string `json:"repair,omitzero"`

	// AuthSource names the source that refused this row's check for want of
	// a credential (#582): a "skipped" version check whose GetModFiles
	// answered domain.ErrAuthRequired. A frontend links it to where that
	// source's key is configured - the web UI's Setup > Authentication,
	// `lmm auth login <source>` - and FixableReason says what is missing in
	// the source's own name. Most often it is a key set only in a login
	// shell, which `lmm serve` under its systemd unit never sees. omitzero,
	// so every other row is unchanged.
	AuthSource string `json:"auth_source,omitzero"`

	// External marks a row about a Steam Workshop item lmm tracks but never
	// deployed (#429): an "ok" row naming a present item, which the
	// presence check is ALL lmm can verify about it, or its
	// "external_missing" row. omitzero, so every other row is unchanged.
	External bool `json:"external,omitzero"`
	// ManagedElsewhere marks a row about a mod managed by another program
	// (#684), which is External too: its presence row, the only thing lmm
	// verifies about it. A frontend names the program from ManagedBy
	// rather than calling it a Steam item. omitzero.
	ManagedElsewhere bool `json:"managed_elsewhere,omitzero"`
	// ManagedBy is that row's program, the mod's managed-by note
	// (domain.InstalledMod.ManagedByLabel). omitempty.
	ManagedBy string `json:"managed_by,omitempty"`

	// Successors are a catalog_missing row's likely new identities (#590),
	// exactly as UpdateCheckReport.CatalogMissing carries them: one is a
	// suggested re-link target, several are ambiguous. SourceID names the
	// source on such a row, so a frontend can re-link from the row alone.
	// omitempty.
	Successors []CatalogSuccessor `json:"successors,omitempty"`

	// Paths is every file a grouped deployed_modified row names (#683):
	// one row per mod whose deployed files were replaced or changed
	// outside lmm, rather than one per file. Note names a sample; Paths
	// keeps them all. FileID and Root are then empty - the row is about
	// several files - and SourceID names the mod's source, so a frontend
	// can offer the restore (PlanRestoreReplaced) from the row alone.
	// omitempty.
	Paths []ReplacedPath `json:"paths,omitempty"`
	// Restorable reports that `lmm mod restore` (PlanRestoreReplaced) can
	// put lmm's files back for a grouped deployed_modified row (#683): the
	// row is the game's active profile's. Restore is never --fix:
	// it writes over files lmm judges the user's, so it is its own action,
	// planned and confirmed. omitzero.
	Restorable bool `json:"restorable,omitzero"`
}

// notFixableLocal is the reason shared by every repair gated on
// redownloadRepairs: a locally imported mod has no source to fetch from, so
// the missing / no_checksum / needs_reingest repairs have nothing to do.
const notFixableLocal = "the mod was imported locally, so there is no source to re-download from"

// redownloadRefusal is redownloadRepairs' reason half: empty when the
// repair applies, the local-source sentence when it does not. Declared
// beside it so VerifyFinding.Fixable and .FixableReason are computed from
// the same expression rather than from two that can drift.
func redownloadRefusal(mod *domain.InstalledMod) string {
	if redownloadRepairs(mod) {
		return ""
	}
	if mod.SourceID != domain.SourceLocal {
		return notFixableArchive
	}
	return notFixableLocal
}

// notFixableArchive is redownloadRefusal's sentence for a mod whose tree is
// an imported archive the source does not list (#644).
const notFixableArchive = "its files came from an imported archive its source does not list, so there is nothing to re-download"

// archiveGoneNote is the archive-entry pass's note: the cache entry of a
// mod imported from an archive the source does not list is gone (#644).
const archiveGoneNote = "the imported archive's files are gone from the cache; import the archive again"

// versionMismatchRefusal is versionMismatchRepairs' reason half, on the same
// terms: the two ways the version repair is refused get their own sentence,
// because "there is no source" and "the lock owns this version" are
// different problems with different remedies.
//
// The lock sentence carries no issue number (M2, unit 8 gate review): it is
// rendered verbatim in the web UI's Health card and by `lmm verify --json`,
// and "(#97)" means nothing to the person reading it. The issue behind the
// rule is #97, and this comment is where that belongs.
func versionMismatchRefusal(mod *domain.InstalledMod, ref *domain.ModReference) string {
	if !redownloadRepairs(mod) {
		return notFixableLocal
	}
	if ref != nil && ref.Locked {
		return fmt.Sprintf("the ref is locked at v%s, and --fix will not rewrite what a lock means - unlock it first", ref.Version)
	}
	return ""
}

// VerifyResult is the accumulated outcome of a verify run.
type VerifyResult struct {
	Findings []VerifyFinding `json:"findings"`
	Issues   int             `json:"issues"`
	Warnings int             `json:"warnings"`
	Checked  int             `json:"checked"`   // feeds the CLI's "No files found for mod X" gate
	HasFiles bool            `json:"has_files"` // false = no installed mod has recorded files (the #217 path)

	// Mods is how many installed mods the run covered - every installed mod
	// of the profile, or the one ModFilter names (#429). HasFiles says
	// whether any of them has files to checksum; this says whether there
	// was anything to verify at all, which is what "no installed mods"
	// means. External counts the Steam Workshop items among them, each
	// checked for presence and named by a row; Unverified counts the others
	// with no recorded files - a mod imported from disk, typically - which
	// lmm has nothing to compare against. All three are omitzero: an empty
	// profile's document is unchanged.
	Mods     int `json:"mods,omitzero"`
	External int `json:"external,omitzero"`
	// ManagedElsewhere counts the mods managed by another program among
	// Mods (#684), each checked for presence only and named by a row,
	// apart from External's Steam Workshop items. omitzero.
	ManagedElsewhere int `json:"managed_elsewhere,omitzero"`
	Unverified       int `json:"unverified,omitzero"`
	// CollectionLocked counts the mods the full tier's version check left
	// to their collection (#671): a ref both locked and from_collection is
	// never sent to its source, as #667 never sends it to the update check.
	// The collection pins such a mod's files - and their hashes, which the
	// checksum walk still checks - and moves them itself (`lmm profile sync
	// --collection`), so asking the source once per mod bought nothing but
	// requests: a 353-mod collection's verify was what NexusMods throttled.
	// omitzero.
	CollectionLocked int `json:"collection_locked,omitzero"`
	// VersionUnchanged counts the mods the full tier's version check did
	// not ask their source about again (#672): verify already confirmed
	// each one's recorded version against its source's file list, and the
	// source says the mod has not changed since. VerifyOptions.Refresh asks
	// about them all. omitzero.
	VersionUnchanged int `json:"version_unchanged,omitzero"`

	// CheckedAt is when the run began, in UTC (#334) - so a surface that
	// renders a stored or cached result ("last verified 2 hours ago") reads
	// it off the document rather than guessing from when it happened to
	// fetch it. Stamped at the START rather than the end because every
	// partial result a cancelled run returns carries it too; a run that
	// stops halfway still checked what it checked, at that moment.
	//
	// omitzero, so a VerifyResult built by hand (a test, a caller
	// assembling one) carries no key at all rather than a zero time.
	CheckedAt time.Time `json:"checked_at,omitzero"`

	// Cached reports that this answer came from #336's memo rather than
	// from a run just now: nothing the memo fingerprints has changed since
	// CheckedAt, so the previous verdict still stands. A surface renders it
	// as "unchanged since <checked_at>" and offers a forced re-run
	// (VerifyOptions.Force) beside it.
	//
	// omitzero: a real run carries no key at all, so every document
	// produced before this field existed is byte-identical to what it is
	// now.
	Cached bool `json:"cached,omitzero"`

	// Deferred is set when the check did not walk the installation because
	// a mutation was changing it (#588): a deploy, update or switch in this
	// process, or another lmm holding the cross-process operation lock. A
	// tree walked halfway through a deploy holds files lmm has placed but
	// not yet recorded, and verify would report lmm's own new files as
	// "not deployed - lmm did not put what is there".
	//
	// The only value is VerifyDeferredJobRunning. With it, Findings and the
	// counts are the last completed check of the same game, profile and tier
	// - CheckedAt says when it ran - or, with no such check, empty with a
	// zero CheckedAt. Either way nothing in it was read off the disk now; a
	// surface says the check is waiting for the job and asks again once it
	// is done. A walk a mutation overlapped is answered the same way and is
	// never memoised.
	//
	// omitzero: a check that ran carries no key at all.
	Deferred string `json:"deferred,omitzero"`
}

// VerifyDeferredJobRunning is VerifyResult.Deferred's one value: a mutation
// was changing the installation, so the check did not walk it (#588).
const VerifyDeferredJobRunning = "job_running"

// VerifyEventKind identifies what a VerifyEvent carries.
type VerifyEventKind int

// The VerifyEventKind values, in emission order within a run: VerifyEvBegin
// opens it, VerifyEvFinding/VerifyEvProgress are the per-mod/per-file ticks,
// VerifyEvRepairDetail is a --fix sub-line under a finding,
// VerifyEvSyncWarning/VerifyEvVerbose are diagnostics (stderr-bound and
// -v-gated respectively). The trailing comment on each names which
// VerifyEvent field the kind's extra data lives in.
const (
	VerifyEvBegin        VerifyEventKind = iota // HasFiles, Mods
	VerifyEvFinding                             // Finding + extras; row was appended to Findings
	VerifyEvRepairDetail                        // indented sub-line; Detail pre-formatted, Fixed tone flag
	VerifyEvSyncWarning                         // stderr-bound merged-pak sync warning (Detail)
	VerifyEvVerbose                             // verbose-gated diagnostic (Detail)
	VerifyEvProgress                            // a pass's position (Phase, Scope.Index/Total, Scope.ModName for the version pass)
)

// VerifyPhase names the pass a VerifyEvProgress tick reports on (#677), so
// a frontend can say what a long verify is doing rather than holding the
// version pass's last tick for the rest of the run. The passes report in
// this order; a run reports only the ones it runs (no versions below the
// full tier, no files on a profile with nothing checksummed).
type VerifyPhase string

// The VerifyPhase values. Index/Total count what the pass walks; a phase
// with nothing to count reports one tick with neither.
const (
	// VerifyPhaseVersions is the full tier's version pass: one tick per
	// installed mod, before it is asked about, with its name.
	VerifyPhaseVersions VerifyPhase = "versions"
	// VerifyPhaseFiles is the per-file walk over the profile's checksummed
	// file records.
	VerifyPhaseFiles VerifyPhase = "files"
	// VerifyPhaseDeployed is the deployed-content pass over the profile's
	// deployed files, each judged against what lmm deployed.
	VerifyPhaseDeployed VerifyPhase = "deployed"
	// VerifyPhaseBlocked is the blocked-paths pass over the installed mods,
	// each one's files looked for where lmm deployed none.
	VerifyPhaseBlocked VerifyPhase = "blocked"
	// VerifyPhaseRecords is the records pass: one tick, no position.
	VerifyPhaseRecords VerifyPhase = "records"
	// VerifyPhaseConvergence is the deploy convergence that closes the run:
	// one tick, no position.
	VerifyPhaseConvergence VerifyPhase = "convergence"
)

// verifyEventKindNames maps each VerifyEventKind to its wire name. Keep in
// declaration order.
var verifyEventKindNames = [...]string{
	VerifyEvBegin: "begin", VerifyEvFinding: "finding", VerifyEvRepairDetail: "repair_detail",
	VerifyEvSyncWarning: "sync_warning", VerifyEvVerbose: "verbose", VerifyEvProgress: "progress",
}

// String returns k's wire name.
func (k VerifyEventKind) String() string {
	if k >= 0 && int(k) < len(verifyEventKindNames) && verifyEventKindNames[k] != "" {
		return verifyEventKindNames[k]
	}
	return fmt.Sprintf("verify_event_kind(%d)", int(k))
}

// MarshalText implements encoding.TextMarshaler.
func (k VerifyEventKind) MarshalText() ([]byte, error) { return []byte(k.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (k *VerifyEventKind) UnmarshalText(b []byte) error {
	for i, n := range verifyEventKindNames {
		if n == string(b) {
			*k = VerifyEventKind(i)
			return nil
		}
	}
	return fmt.Errorf("unknown verify event kind %q", b)
}

// VerifyEvent is emitted via a verify run's EventSink as the engine works,
// so a caller can render incrementally instead of waiting for the final
// VerifyResult. Scope.Op is always OpVerify; Phase and Scope.Index/Total/
// ModName carry a VerifyEvProgress tick's position (verifyRun.emitEv fills
// Op, callers fill the rest of Scope where relevant).
type VerifyEvent struct {
	Scope
	Kind     VerifyEventKind `json:"kind"`
	Phase    VerifyPhase     `json:"phase,omitempty"` // VerifyEvProgress: the pass reporting (#677)
	HasFiles bool            `json:"has_files,omitempty"`
	Mods     int             `json:"mods,omitempty"` // VerifyEvBegin: VerifyResult.Mods (#429)
	Finding  VerifyFinding   `json:"finding"`        // valid for VerifyEvFinding

	// Main-line extras the CLI needs beyond the finding row itself:
	Recorded          string `json:"recorded,omitempty"`           // version_mismatch / missing
	Effective         string `json:"effective,omitempty"`          // version_mismatch
	Version           string `json:"version,omitempty"`            // missing
	ExpectedCount     int    `json:"expected_count,omitempty"`     // file_count_mismatch
	ChecksumPopulated bool   `json:"checksum_populated,omitempty"` // ok main line: a --fix redownload populated a previously-missing checksum (#164)

	// Sub-line payload (VerifyEvRepairDetail):
	Detail string `json:"detail,omitempty"`
	Fixed  bool   `json:"fixed,omitempty"` // this sub-line reports a completed repair
}

// EventType implements Event.
func (VerifyEvent) EventType() string { return "verify" }

// verifyRun carries the state threaded through verify's phase methods: the
// service/game/profile/options being verified, the (nil-safe) event sink,
// and the result being built up. Every phase method appends to result via
// finding/resolveLast so there's a single place that keeps Findings and the
// emitted events in sync.
type verifyRun struct {
	ctx     context.Context
	svc     *Service
	game    *domain.Game
	profile string
	opts    VerifyOptions
	sink    EventSink
	result  *VerifyResult

	// refusalAsked and refusal memoise repairRefusal: whether the game's
	// adapter lets a --fix repair deploy, asked at most once per run.
	refusalAsked bool
	refusal      error
	// liveAsked and liveRefusal memoise liveRepairRefusal's own half.
	liveAsked   bool
	liveRefusal error

	// held, while set, collects the repair sub-lines downloadWarningSink
	// would emit, for an arm whose row is not out yet (holdDetails).
	held *[]VerifyEvent

	// lost memoises lostFiles per mod (#642), and stranded the profile's
	// rows recorded under another mod_path, read at most once per run.
	lost     map[string]map[string]string
	stranded map[domain.DeployPath]bool

	// progressGate throttles the later passes' ticks (#677).
	progressGate verifyProgressGate
}

// verifyProgressGate caps how many VerifyEvProgress ticks one pass emits: a
// tick when the pass's whole percent moves, plus its first and last - at
// most 101 for a pass over any number of files, where a 23k-file pass
// ticking every file would flood a job's event ring and every sink.
type verifyProgressGate struct {
	phase VerifyPhase
	seen  bool
	last  int
}

// admit reports whether phase's tick index of total should be emitted. A
// new phase always is; a phase with no position only that once.
func (g *verifyProgressGate) admit(phase VerifyPhase, index, total int) bool {
	if !g.seen || phase != g.phase {
		g.phase, g.seen, g.last = phase, true, -1
	}
	if total <= 0 {
		if g.last == -1 {
			g.last = 0
			return true
		}
		return false
	}
	pct := index * 100 / total
	if pct == g.last && index != total {
		return false
	}
	g.last = pct
	return true
}

// progress emits phase's tick index of total, through the gate. A phase
// with nothing to count passes 0, 0.
func (r *verifyRun) progress(phase VerifyPhase, index, total int) {
	if r.sink == nil || !r.progressGate.admit(phase, index, total) {
		return
	}
	r.emitEv(VerifyEvent{Kind: VerifyEvProgress, Phase: phase, Scope: Scope{Index: index, Total: total}})
}

// lostFiles is the files of mod whose cache entry no longer holds them
// (rowLostFiles, #642), keyed by file id, asked once per mod per run. A
// check that fails reads as nothing lost, and is surfaced as a verbose
// diagnostic, as the pak-reingest check's own failure is: the unreadable
// entry is reported by the checks that list it (fileCountPrePass,
// convergence), so a row of its own here would count it twice.
func (r *verifyRun) lostFiles(mod *domain.InstalledMod) map[string]string {
	key := domain.ModKey(mod.SourceID, mod.ID)
	if lost, ok := r.lost[key]; ok {
		return lost
	}
	if r.lost == nil {
		r.lost = make(map[string]map[string]string)
	}
	lost, err := r.checkLostFiles(mod)
	if err != nil {
		r.emitEv(VerifyEvent{Kind: VerifyEvVerbose, Detail: fmt.Sprintf("could not check the cache entry of %s for lost files: %v", mod.Name, err)})
		lost = nil
	}
	r.lost[key] = lost
	return lost
}

func (r *verifyRun) checkLostFiles(mod *domain.InstalledMod) (map[string]string, error) {
	a, err := r.svc.AdapterFor(r.game)
	if err != nil {
		return nil, err
	}
	if r.stranded == nil {
		if r.stranded, err = r.svc.strandedRowPaths(r.ctx, r.game, r.profile); err != nil {
			return nil, err
		}
	}
	return r.svc.rowLostFiles(r.ctx, r.game, a, r.profile, mod, r.stranded)
}

// lostNote is the note of fileID's cache_incomplete row, or "" when its
// content is all there.
func lostNote(lost map[string]string, fileID string) string {
	return lost[fileID]
}

// holdDetails makes the repair sub-lines downloadWarningSink emits wait
// until the returned func is called, which stops holding and returns them -
// for a repair that runs BEFORE the row it belongs to is emitted, so its
// sub-lines can follow the row as they do everywhere else (#427 review F7).
func (r *verifyRun) holdDetails() func() []VerifyEvent {
	var held []VerifyEvent
	r.held = &held
	return func() []VerifyEvent {
		r.held = nil
		return held
	}
}

// repairRefusal reports why no --fix repair that DEPLOYS may run on this
// game, or nil when the adapter consents (#413): deployRefusal, the check
// every Plan makes, asked once per run. A plain run reads it to say, on the
// rows those repairs would act on, that --fix will not; the repairs
// themselves ask refuseDeploy.
func (r *verifyRun) repairRefusal() error {
	if !r.refusalAsked {
		r.refusalAsked = true
		r.refusal = r.svc.deployRefusal(r.ctx, r.game, r.profile)
	}
	return r.refusal
}

// liveRepairRefusal is repairRefusal for a repair that deploys the verified
// profile's own mods - the loader re-deploy and re-layout, the merged-pak
// resync (#462): the game directory holds the active profile's mods, so
// such a repair runs for that profile alone, and a run on another profile
// is told `lmm profile switch`. The version repair is not one: it re-links
// only the live profile's rows, whichever profile runs it (liveRelinker).
func (r *verifyRun) liveRepairRefusal() error {
	if err := r.repairRefusal(); err != nil {
		return err
	}
	if !r.liveAsked {
		r.liveAsked = true
		r.liveRefusal = r.svc.refuseInactive(r.ctx, r.game.ID, r.profile, "repair")
	}
	return r.liveRefusal
}

// refuseDeploy is the gate a verify repair that deploys passes before it
// changes anything - repairRefusal, under the name the I4 ratchet
// (adapter_precondition_ratchet_test.go) accepts as a gate, so a repair
// that stops asking it fails the build rather than deploying on a refused
// game. Removals (convergence, the nested-tree repair) do not ask it.
func (r *verifyRun) refuseDeploy() error { return r.repairRefusal() }

// refuseLiveDeploy is refuseDeploy for a repair that deploys the verified
// profile's own mods: liveRepairRefusal, under the name both gate ratchets
// accept.
func (r *verifyRun) refuseLiveDeploy() error { return r.liveRepairRefusal() }

// deployRefusedReason is the FixableReason of a row whose repair would
// deploy, on a game whose adapter refuses: the refusal itself, which
// carries its remedy.
func deployRefusedReason(err error) string {
	if errors.Is(err, ErrProfileNotActive) || errors.Is(err, ErrActiveProfileUnknown) {
		return "--fix deploys only for the game's active profile, so it leaves this as it is: " + err.Error()
	}
	return "lmm deploys nothing for this game while its adapter refuses, so --fix leaves this as it is: " + err.Error()
}

// deployRowFixability folds the adapter's say into the Fixable and
// FixableReason of a row a deploying repair acts on. fixable and reason are
// the row's own answer; attempts says whether this run would attempt the
// repair (a --fix run, on a row the repair applies to). On a refused game
// neither a plain run's offer nor a --fix run's attempt holds, so the row is
// not fixable and its reason is the refusal - never a claim that the
// repair ran.
//
// live says the repair deploys the verified profile's own mods, so the
// profile has to be the active one too (liveRepairRefusal).
func (r *verifyRun) deployRowFixability(fixable bool, reason string, attempts, live bool) (bool, string) {
	if !fixable && !attempts {
		return fixable, reason
	}
	refusal := r.repairRefusal
	if live {
		refusal = r.liveRepairRefusal
	}
	if err := refusal(); err != nil {
		return false, deployRefusedReason(err)
	}
	return fixable, reason
}

// emitEv stamps e's Scope.Op as OpVerify and forwards it to the sink, if
// any (a nil sink discards, matching EventSink's own contract).
func (r *verifyRun) emitEv(e VerifyEvent) {
	e.Op = OpVerify
	if r.sink != nil {
		r.sink(e)
	}
}

// finding appends f to the result and emits the matching VerifyEvFinding
// event, filling in extras.Kind/Finding. Every finding row MUST be appended
// through this method (not appended to result.Findings directly) so a
// progress listener never observes a row the result doesn't also have.
func (r *verifyRun) finding(f VerifyFinding, extras VerifyEvent) {
	r.result.Findings = append(r.result.Findings, f)
	extras.Kind, extras.Finding = VerifyEvFinding, f
	r.emitEv(extras)
}

// resolveLast rewrites the most recently appended finding's Status/Note in
// place - used by a --fix repair that resolves the row it just reported
// (e.g. "missing" -> "ok" after a successful re-download). When the new
// status leaves the missing/version_mismatch family entirely (repaired, or
// demoted to no_checksum), the row's Recorded/Effective/Version extras are
// cleared too - they described the pre-repair state, so a resolved row
// (e.g. "ok") must not keep reporting it. A row that stays missing (failed
// retry) or stays version_mismatch (refused/failed repair) keeps its
// extras, since it's still the same unresolved condition.
func (r *verifyRun) resolveLast(status, note string) {
	last := &r.result.Findings[len(r.result.Findings)-1]
	// Read BEFORE the two fields are cleared below. A row this run never
	// considered fixable in the first place was REFUSED, not attempted - a
	// locked ref is the case in practice - and its existing reason is the
	// accurate one (M4, unit 8 gate review: "this --fix run already
	// attempted a repair for it" is simply untrue of a refusal, and it
	// replaced the sentence naming the lock and how to lift it. The plain
	// run - what the web UI's Health card reads - kept the good sentence,
	// so the two runs disagreed about the same row).
	refused, refusalReason := !last.Fixable, last.FixableReason
	last.Status, last.Note = status, note
	// Every resolveLast call happens inside a --fix run, AFTER that row's
	// repair was attempted, refused or completed - so whatever the row now
	// says, "a --fix run would act on this" has stopped being true of it
	// (VerifyFinding.Fixable).
	last.Fixable = false
	last.FixableReason = ""
	unresolved := status == "missing" || status == "version_mismatch" || status == VerifyStatusCacheIncomplete
	switch {
	case !unresolved:
		// Resolved (or demoted): no reason to give.
	case refused && refusalReason != "":
		last.FixableReason = refusalReason
	default:
		// Still unresolved after a repair was actually attempted: say so,
		// rather than leaving a not-fixable row with no reason at all.
		last.FixableReason = "this --fix run already attempted a repair for it"
	}
	if !unresolved {
		last.Recorded, last.Effective, last.Version = "", "", ""
	}
}

// lockedSkipDetail renders a repair-refusal error as --fix's sub-line: the
// refusal sentence behind a "--fix skipped: " lead-in, with the ErrModLocked
// sentinel trimmed back off. All three file repairs (missing, no_checksum,
// needs_reingest) refuse through the SAME gate (verify_repair.go's #325
// check), so they render it the same way rather than three times over -
// leaving the sentinel on would read "mod is locked: <Name> is locked at
// v1.0 ...", the stutter lockedRefUnlockOnlyMessage exists to avoid.
func lockedSkipDetail(err error) string {
	return "--fix skipped: " + strings.TrimPrefix(err.Error(), ErrModLocked.Error()+": ")
}

// redownloadRepairs reports whether --fix's redownload repair applies to
// mod - the ONE gate the missing / no_checksum / needs_reingest repairs
// share (`r.opts.Fix && mod.SourceID != domain.SourceLocal` at each site):
// a locally imported mod has no source to fetch from, so there is nothing
// to redownload. Declared here so VerifyFinding.Fixable is computed from
// the same expression the repair is gated on rather than a copy of it.
//
// #644: nor does a mod whose tree is an imported archive the source does
// not list: a download would put another tree in its place.
func redownloadRepairs(mod *domain.InstalledMod) bool {
	return mod.SourceID != domain.SourceLocal && !isArchiveVariant(mod.Variant)
}

// versionMismatchRepairs reports whether --fix's version repair
// (repairModVersion) applies to mod with profile ref ref: a non-local
// source, AND an unlocked ref. #97: a locked ref's Version IS the lock's
// target, so rewriting it would silently move what the lock means instead
// of fixing anything - the mismatch stays reported, only the repair is
// refused (versionPass).
func versionMismatchRepairs(mod *domain.InstalledMod, ref *domain.ModReference) bool {
	if !redownloadRepairs(mod) {
		return false
	}
	return ref == nil || !ref.Locked
}

// staleCompileRefusal is the stale_compile row's reason half. Its Fixable
// is !opts.Fix - a plain run reports the staleness that --fix's own
// merged-pak resync (syncMergedPakPass) would regenerate - so on a --fix
// run the row is already past being actionable.
func staleCompileRefusal(fixing bool) string {
	if !fixing {
		return ""
	}
	return "this --fix run already resynced the merged artifact"
}

// verifyGated is the beginOp-gated entry point for a verify run: a --fix run
// mutates (repairs, redownloads, removes stale deployments) so it takes the
// same one-slot mutation semaphore every other mutating flow does; a plain
// (non-Fix) run is read-only and skips the gate entirely, matching every
// other query's freedom to run concurrently with a mutation.
//
// Unexported (final review, Important #3 / #301): VerifyReport is the only
// production entry point (cmd/lmm/verify.go calls it, not this), and core's
// own tests drive verify through it too.
//
// #588: "concurrently with a mutation" must not mean "walking a tree the
// mutation is half way through writing". A plain run therefore looks
// before it walks - the in-process slot, and the cross-process lock by a
// probe that never waits - and does not walk while a mutation is running;
// it answers deferredVerify instead. It looks again afterwards, and a walk
// a mutation overlapped is discarded the same way, never memoised.
func (s *Service) verifyGated(ctx context.Context, game *domain.Game, profile string, opts VerifyOptions, sink EventSink) (*VerifyResult, error) {
	var quiet func() bool
	if opts.Fix {
		release, err := s.beginOp(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	} else {
		before, busy := s.mutationMark()
		if busy {
			return s.deferredVerify(game.ID, profile, opts), nil
		}
		quiet = func() bool {
			after, busy := s.mutationMark()
			return !busy && after == before
		}
	}
	result, err := s.verifyMemoized(ctx, game, profile, opts, sink, quiet)
	if opts.Fix {
		// A --fix repair removes and deploys through the Installer, which
		// reports a file it left as the user's (#466) - and a path another
		// game holds - on the flow's pending list. Those are this run's, so
		// they are said here as repair details rather than left for
		// whichever flow drains the list next.
		if store := s.originalsStoreFor(game.ID); store != nil {
			for _, msg := range store.takeFailures() {
				if sink != nil {
					sink(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: msg})
				}
			}
		}
	}
	return result, err
}

// verifyMemoized is verify plus #336's memo: an installation whose
// fingerprint has not moved since the last run is answered from that run
// instead of walking it again.
//
// Mission Control hydrates on every route change, every job completion and
// every profile switch, and each hydrate ran the full tier - a source query
// per mod and a cache stat per file, for state that had not changed. It was
// honest and it was the one place a big install felt slow.
//
// FOUR shapes always run, and none of them is a cache-busting nicety:
//
//   - Force: `lmm verify` typed by a user, and the Health card's Re-verify.
//     A forced run also REPLACES the memo, so the next hydrate is handed
//     the fresh answer rather than re-running.
//   - Fix: a repair changes state; answering it from a memo would report a
//     repair that never happened.
//   - ModFilter: a single-mod run is not the whole-profile answer, and
//     storing it under the same key would let it stand in for one.
//   - A non-nil sink: a memo hit has no run, so it has no progress events
//     to emit. A caller that asked to watch gets something to watch -
//     unless it asked only to observe a run that happens anyway
//     (VerifyReportWithProgress, #583), which keeps the memo.
//
// A fingerprint that cannot be computed (an unreadable directory, a failed
// DB read) is not a match and not an error: the run simply happens, which
// is the behaviour that existed before the memo.
//
// quiet, when non-nil (every run but Fix, which holds the slot itself),
// reports whether no mutation has begun since the caller looked (#588). A
// run it denies is answered by deferredVerify instead, and not memoised.
func (s *Service) verifyMemoized(ctx context.Context, game *domain.Game, profile string, opts VerifyOptions, sink EventSink, quiet func() bool) (*VerifyResult, error) {
	key := verifyMemoKey(game.ID, profile, opts.Tier)
	// walk is verify, unless a mutation overlapped it.
	walk := func() (*VerifyResult, error) {
		result, err := s.verify(ctx, game, profile, opts, sink)
		if err == nil && quiet != nil && !quiet() {
			return s.deferredVerify(game.ID, profile, opts), nil
		}
		return result, err
	}
	if opts.Fix || opts.ModFilter != "" || (sink != nil && !opts.observe) {
		return walk()
	}

	gen := s.verifyMemoGen()
	fingerprint, err := s.verifyFingerprint(ctx, game, profile)
	if err != nil {
		s.logger().Debug("verify memo disabled for this run", "game", game.ID, "profile", profile, "err", err)
		return walk()
	}

	if !opts.Force && !opts.Refresh {
		if hit := s.verifyMemoLookup(key, fingerprint); hit != nil {
			// A copy, with the ORIGINAL CheckedAt: the answer really was
			// computed then, and a surface saying "unchanged since ..."
			// needs that moment, not this one. It is a DEEP copy (the same
			// cloneVerifyResult the store side uses since #366): without
			// it every hit would hand out the stored entry's own backing
			// array. Nothing outside core writes to it today, but "nobody
			// appends to this slice" is a comment, and one allocation per
			// hit removes the class instead (review N6).
			cached := cloneVerifyResult(hit)
			cached.Cached = true
			return cached, nil
		}
	}

	result, err := walk()
	if err != nil || result.Deferred != "" {
		return result, err // a partial (e.g. cancelled) or deferred result is never memoised
	}
	// The generation is read before the fingerprint, so a mutation that
	// began anywhere from there to here - the fingerprint's own walk
	// included - keeps this answer out of the memo even when quiet (a
	// separate look, outside the memo's lock) passed it a moment ago.
	if !s.verifyMemoStoreUnlessMutated(key, fingerprint, result, gen) {
		return s.deferredVerify(game.ID, profile, opts), nil
	}
	return result, nil
}

// mutationMark is where mutations stand as a plain verify run begins and
// ends (#588): mark identifies the last one begun - in this process
// (opGen) and, by the lock file's stamp, in any process - and busy says
// one is running now. Two marks that are equal and not busy bracket a walk
// no mutation touched.
func (s *Service) mutationMark() (mark mutationMark, busy bool) {
	mark.gen = s.verifyMemoGen()
	// opHeld, not the semaphore: a no-wait acquire the lock refuses holds
	// the semaphore for an instant without running anything (#588 review).
	if s.opHeld.Load() {
		return mark, true
	}
	if s.opLockPath != "" {
		busy, mark.lock = probeOpLock(s.opLockPath)
	}
	return mark, busy
}

// mutationMark is mutationMark's comparable answer.
type mutationMark struct {
	gen  uint64
	lock string
}

// verifyMemoGen is opGen, read under the lock the gate bumps it under.
func (s *Service) verifyMemoGen() uint64 {
	s.verifyMemoMu.Lock()
	defer s.verifyMemoMu.Unlock()
	return s.opGen
}

// deferredVerify is a plain verify's answer while a mutation is changing
// the installation (#588): the last check of this game, profile and tier,
// marked deferred and dated when it ran, or an empty deferred result when
// there is none - always empty for a single-mod run, which the
// whole-profile answer cannot stand in for. It reads nothing off the disk,
// and nothing that can block behind the mutation.
func (s *Service) deferredVerify(gameID, profile string, opts VerifyOptions) *VerifyResult {
	var result *VerifyResult
	if opts.ModFilter == "" {
		result = s.verifyMemoLast(verifyMemoKey(gameID, profile, opts.Tier))
	}
	if result == nil {
		result = &VerifyResult{}
	}
	result.Cached = false
	result.Deferred = VerifyDeferredJobRunning
	return result
}

// verify runs the verify engine for game/profile per opts, reporting
// incremental progress via sink (nil-safe: pass nil to skip events
// entirely). Called only through verifyGated, which applies the --fix
// mutation gate above.
//
// CONTRACT: verify never compares checksum VALUES; it only checks presence.
// A recorded checksum is reported "ok" whatever it says, and only an EMPTY
// one is "no_checksum" (perFileWalk's `f.Checksum == ""` test is the sole
// reader of the column here). That is load-bearing, not incidental: the
// values stored for one file are not all the same fingerprint - a fresh
// download records the archive-level md5, while a cache-warm install records
// checksumFromCache's fold over the entry's members for anything with no
// retained original to re-hash (see its doc comment). A future deep tier
// that compares values must re-ingest or re-derive first, or it will flag
// every cache-warm install; TestService_ApplyInstall_KeepCacheReinstall_-
// VerifyReportsOk pins the contract from the install side.
//
// #224 Task 6 completes the engine: the fix-mode merged-pak resync and the
// deploy-convergence sweep (convergeDeployedFiles) that close out every run,
// including the #217 empty-profile path, which now runs nothing BUT that
// sweep.
func (s *Service) verify(ctx context.Context, game *domain.Game, profile string, opts VerifyOptions, sink EventSink) (*VerifyResult, error) {
	result := &VerifyResult{CheckedAt: time.Now().UTC()}
	if opts.Refresh {
		// #676: an explicit refresh asks every source for its file lists.
		ctx = withFreshFileLists(ctx)
	}
	r := &verifyRun{ctx: ctx, svc: s, game: game, profile: profile, opts: opts, sink: sink, result: result}

	files, err := s.GetFilesWithChecksums(ctx, game.ID, profile)
	if err != nil {
		return nil, fmt.Errorf("getting files: %w", err)
	}
	installedMods, err := s.GetInstalledMods(ctx, game.ID, profile)
	if err != nil {
		return nil, fmt.Errorf("getting installed mods: %w", err)
	}
	// #684: a mod another program manages is verified for presence only
	// (externalPresencePass): its recorded files are lmm's copy, which no
	// longer says what is in the game, so no checksum or version row is
	// about it.
	files = withoutManagedElsewhere(files, installedMods)

	result.HasFiles = len(files) > 0
	result.Mods, result.Unverified = verifyScope(installedMods, files, opts.ModFilter)
	r.emitEv(VerifyEvent{Kind: VerifyEvBegin, HasFiles: result.HasFiles, Mods: result.Mods})
	if err := r.modPathPass(); err != nil {
		return result, err
	}
	// #659: before every pass that reads a cache entry, so a link --fix
	// removes is what they all see gone.
	if err := r.cacheLinkPass(installedMods); err != nil {
		return result, err
	}

	if !result.HasFiles {
		// #269: an all-external profile has no checksummed files at all, so
		// its presence tier has to run on this branch too - otherwise a
		// profile of nothing but Steam Workshop items would verify as
		// "nothing to check" and never notice an unsubscribed one.
		if err := r.externalPresencePass(installedMods); err != nil {
			return result, err
		}
		r.archiveEntryPass(installedMods)
		// #217: doVerify still runs a deploy-convergence sweep here even
		// with no checksummed files at all (a game dir can hold stray
		// lmm-deployed files after everything is uninstalled). The
		// checksum/version/count passes all have nothing to do here, so
		// this path is entirely the convergence pass - no sync phase (that
		// only ever reacts to a --fix repair that just ran, and nothing
		// ran here to react to).
		//
		// #353's adapter tier and #359's loader tier both run here too,
		// for externalPresencePass's reason: an adapter's checks and a
		// loader are properties of the GAME, not of its mods, so an empty
		// profile's loader can still be missing, the wrong version, or
		// never have run - and finding that out before installing anything
		// is exactly when it helps most. Same order as the file-bearing
		// path below.
		r.adapterPass(installedMods)
		// #616: deployed plugins need no recorded checksums to be listed.
		r.pluginListPass()
		// #620: nor does a load-order list.
		r.loadOrderPass()
		r.loaderPass(installedMods)
		if err := r.deployedContentPass(installedMods); err != nil {
			return result, err
		}
		r.recordsPassTolerant(installedMods, files)
		r.convergencePass()
		return result, nil
	}

	if err := r.fileCountPrePass(files); err != nil {
		// Cancelled mid-pass: return the partial result already
		// accumulated, same contract Task 3's brief specifies.
		return result, err
	}

	// #97 (Task 8 of the original CLI): load the profile once, up front, so
	// the version pass below can look up each ref's lock state
	// (Profile.FindRef) without reloading the profile per mod. A missing/
	// unreadable profile is treated as unlocked - FindRef's nil-receiver-
	// safe behavior on a nil *domain.Profile does the right thing here
	// without an extra guard.
	prof, _ := config.LoadProfile(s.ConfigDir(), game.ID, profile)

	if err := r.externalPresencePass(installedMods); err != nil {
		// Cancelled mid-pass: return the partial result already
		// accumulated, same contract Task 3's brief specifies.
		return result, err
	}
	r.archiveEntryPass(installedMods)

	r.mergedPakStalenessPass()
	if err := r.conversionOutcomesPass(installedMods); err != nil {
		// Cancelled mid-pass: return the partial result already
		// accumulated, same contract Task 3's brief specifies.
		return result, err
	}

	if err := r.versionPass(installedMods, prof); err != nil {
		// Cancelled mid-pass: return the partial result already
		// accumulated, same contract Task 3's brief specifies.
		return result, err
	}

	if err := r.perFileWalk(files, prof); err != nil {
		// Cancelled mid-pass: return the partial result already
		// accumulated, same contract Task 3's brief specifies.
		return result, err
	}

	// #224 Task 6: --fix's merged-pak resync and the deploy-convergence
	// sweep both close out the run, in that order - ported verbatim from
	// doVerify (originally cmd/lmm/verify.go:811-835). The sync is a --fix-
	// only reaction to repairs the passes above may have just made (a
	// version-mismatch repair or a redownload can change a merge's inputs);
	// convergence then reconciles the game dir against the resulting
	// reality, so it always runs AFTER the sync, in both modes.
	// #353: the adapter's own checks close out the pass list - the set core
	// cannot see (a loader's preloader present, declared-version drift).
	// Adapters report; core repairs, and no adapter finding is fixable in
	// 2.0. An adapter with no Verifier - every adapter U1 ships - appends
	// nothing.
	r.adapterPass(installedMods)
	// #616: the plugin list's findings and drift, before --fix's resync
	// (which rewrites the list too, finding nothing left to drift).
	r.pluginListPass()
	// #620: the file load-order lists' findings and drift, likewise.
	r.loadOrderPass()

	if r.opts.Fix {
		r.syncMergedPakPass()
	}
	// #359: after the per-file walk, so the loader's "did it run?" question
	// is asked about the deployment the passes above have just described.
	r.loaderPass(installedMods)
	if err := r.deployedContentPass(installedMods); err != nil {
		return result, err
	}
	r.recordsPassTolerant(installedMods, files)
	r.convergencePass()

	return result, nil
}

// VerifyStatusDeployedModified is the status of a verify row for a copy or
// hardlink the profile deployed whose content is no longer what lmm wrote
// there (#466), or for a symlink deployment whose path now holds a non-link
// (#483) - the user replaced or edited it. Every removal keeps such a file and
// every deploy leaves it, so --fix does too: the row is never fixable, and its
// note says how to take the mod's version back.
const VerifyStatusDeployedModified = "deployed_modified"

// VerifyStatusDeployedOverridden is the status of a verify row for a file a
// deployed mod ships that the profile's overrides replace (#630): the mod's
// link was broken into a regular copy holding the override, which is the
// profile's own choice rather than drift. It is reported so the copy is not
// a mystery, counted as neither an issue nor a warning, and never fixable -
// --fix leaves the override exactly where it is. Removing the override from
// the profile, or switching to a profile without it, puts the plain link
// back.
const VerifyStatusDeployedOverridden = "deployed_overridden"

// VerifyStatusOverrideStale is the status of a verify row for an
// overridden copy (#630) the profile no longer overrides - its override was
// taken out of the profile by hand, and nothing has deployed since: the
// copy lmm wrote still stands where the mod's own file belongs. A warning;
// --fix puts the mod's own file back (VerifyStatusFixedOverrideStale), as
// `lmm deploy` would. Looked for under the symlink and hardlink methods,
// where a plain deployment is never a regular file of its own, and at any
// path another profile overrides.
const VerifyStatusOverrideStale = "override_stale"

// VerifyStatusFixedOverrideStale is a VerifyStatusOverrideStale row a --fix
// run resolved by putting the mod's own file back.
const VerifyStatusFixedOverrideStale = "fixed_override_stale"

// VerifyStatusCatalogMissing is the status of a version-check row whose
// source's catalog no longer has the mod (#590): its files lookup answered
// domain.ErrModNotFound - the same typed condition the update check reports
// in UpdateCheckReport.CatalogMissing (#539), worded the same way. It is a
// warning, never fixable: re-linking the mod to its new ID (Successors
// suggests one) or uninstalling it is the remedy, and neither is --fix's to
// choose.
const VerifyStatusCatalogMissing = "catalog_missing"

// catalogMissingRemedy is a catalog_missing row's FixableReason.
const catalogMissingRemedy = "the mod has left its source's catalog - re-link it to its new ID if it moved, or uninstall it"

// deployedModifiedRemedy is VerifyStatusDeployedModified's remedy: delete
// the file and redeploy, or - for a hard link that is still the mod's
// cached copy, which the edit changed too - reinstall (#466 review D8).
func deployedModifiedRemedy(sharesCache bool) string {
	if sharesCache {
		return "it is a hard link to the mod's cached copy, so that copy changed too; run `lmm install --force` for the mod to extract its own version again"
	}
	return "delete it, then run `lmm deploy`, to take the mod's version"
}

// editedThroughLinkNote is a VerifyStatusDeployedModified row's note for a
// file edited through lmm's symlink (#702).
const editedThroughLinkNote = "you changed it through lmm's link, so lmm keeps your version, updates included"

// editedThroughLinkRemedy is its remedy.
func editedThroughLinkRemedy(sourceID, modID string) string {
	return fmt.Sprintf("nothing needs doing to keep it; `lmm mod reinstall %s --source %s --reset` sets your version aside and takes the mod's", ShellQuoteArg(modID), ShellQuoteArg(sourceID))
}

// deployedContentPass reports every file this profile deployed, under the
// game's current mod_path, that is no longer provably lmm's (#466/#483):
// VerifyStatusDeployedModified. A file that is missing is not this pass's
// row. A fingerprintless regular file is normally unverified, except when
// every owning installed row proves it replaced a symlink deployment. A file
// that could not be read to compare is reported the same way, since it is
// left alone the same way. Only a cancellation ends the run; a listing that
// fails is a skipped row.
func (r *verifyRun) deployedContentPass(installedMods []domain.InstalledMod) error {
	rows, err := r.svc.db.ListDeployedFiles(r.ctx, r.game.ID, r.profile)
	if err != nil {
		// Tolerated like every other pass's read failure: a skipped row,
		// not a verify that reports nothing.
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		r.result.Warnings++
		r.finding(VerifyFinding{Status: "skipped", Note: fmt.Sprintf("deployed content: listing deployed files: %v", err)}, VerifyEvent{})
		return nil
	}
	names := make(map[string]string, len(installedMods))
	byKey := make(map[string]*cachedMod, len(installedMods))
	gameCache := r.svc.GetGameCache(r.game)
	for i, m := range installedMods {
		names[domain.ModKey(m.SourceID, m.ID)] = m.Name
		byKey[domain.ModKey(m.SourceID, m.ID)] = &cachedMod{cache: gameCache, game: r.game, mod: &installedMods[i].Mod, method: m.LinkMethod}
	}
	// #630: the files the profile's overrides replace are its own choice,
	// reported as such rather than as drift.
	overridden := r.svc.overriddenModFiles(r.game, r.profile)
	stale := newStaleOverrideCheck(r, overridden)
	jd := deployedJudge{
		db: r.svc.db, game: r.game, profile: r.profile, cacheRoots: r.svc.cacheRoots(r.game),
		cached: func(st db.DeployedFileState, rel domain.DeployPath) string {
			return byKey[domain.ModKey(st.SourceID, st.ModID)].fileFor(st, rel)
		},
	}
	// #702: a file edited through lmm's link is an edit of the cached copy
	// it leads to, which is still lmm's own link to look at.
	edited := map[string]map[domain.DeployPath]cache.Edit{}
	for i, m := range installedMods {
		if r.opts.ModFilter != "" && m.ID != r.opts.ModFilter {
			continue
		}
		links, err := r.svc.editedLinks(r.ctx, r.game, r.profile, &installedMods[i])
		if err != nil {
			if cerr := r.ctx.Err(); cerr != nil {
				return cerr
			}
			// The passes that read the entry report that it cannot be read.
			r.svc.logger().Warn("could not look for edited files", "mod", m.ID, "err", err)
			continue
		}
		if len(links) > 0 {
			edited[domain.ModKey(m.SourceID, m.ID)] = links
		}
	}
	// #683: the replaced files are grouped per mod - one row, every path
	// on it - and emitted after the walk, in the order the mods came up.
	var replaced replacedGroups
	for i, row := range rows {
		r.progress(VerifyPhaseDeployed, i+1, len(rows))
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if r.opts.ModFilter != "" && row.ModID != r.opts.ModFilter {
			continue
		}
		if !underCurrentRoot(r.game, row.ModPath) || !filepath.IsLocal(filepath.FromSlash(row.Path.Rel)) {
			continue
		}
		// #636: a file in a prefix lmm cannot resolve cannot be looked
		// at; the prefix_unresolved row says why.
		if row.Path.IsPrefix() && r.game.PrefixRoot == nil {
			continue
		}
		dst := deployTarget(r.game, row.Path)
		shown := row.Path.String()
		if content, ok := overridden.content(row.Path); ok && holdsOverriddenCopy(dst, content) {
			r.finding(VerifyFinding{
				ModID:   row.ModID,
				ModName: names[domain.ModKey(row.SourceID, row.ModID)],
				FileID:  relOf(row.Path),
				Root:    rootOf(row.Path),
				Status:  VerifyStatusDeployedOverridden,
				Note:    shown + ": mod file, overridden by the profile",
			}, VerifyEvent{})
			continue
		}
		if stale.report(row, dst, names[domain.ModKey(row.SourceID, row.ModID)]) {
			continue
		}
		if m, ok := edited[domain.ModKey(row.SourceID, row.ModID)]; ok {
			if _, ok := m[row.Path]; ok {
				r.result.Warnings++
				r.finding(VerifyFinding{
					ModID:         row.ModID,
					ModName:       names[domain.ModKey(row.SourceID, row.ModID)],
					FileID:        relOf(row.Path),
					Root:          rootOf(row.Path),
					Status:        VerifyStatusDeployedModified,
					Note:          shown + ": " + editedThroughLinkNote,
					FixableReason: "--fix never writes over a file you changed - " + editedThroughLinkRemedy(row.SourceID, row.ModID),
				}, VerifyEvent{})
				continue
			}
		}
		j := jd.judge(r.ctx, row.Path, dst)
		if j.verdict != deployedUsers {
			continue
		}
		if ok, changed := isReplacement(j); ok {
			replaced.add(row.SourceID, row.ModID, names[domain.ModKey(row.SourceID, row.ModID)], row.Path, changed)
			continue
		}
		r.result.Warnings++
		r.finding(VerifyFinding{
			ModID:         row.ModID,
			ModName:       names[domain.ModKey(row.SourceID, row.ModID)],
			FileID:        relOf(row.Path),
			Root:          rootOf(row.Path),
			Status:        VerifyStatusDeployedModified,
			Note:          fmt.Sprintf("%s: %s, so lmm leaves it as yours", shown, j.reason),
			FixableReason: "--fix never writes over a file you changed - " + deployedModifiedRemedy(j.sharesCache),
		}, VerifyEvent{})
	}
	r.replacedRows(replaced.list(ReplacedFiles.verifyNote))
	return r.blockedPathsPass(installedMods, rows)
}

// replacedRows reports each mod's replaced files as one grouped
// deployed_modified row (#683): one warning per mod, every path on it.
func (r *verifyRun) replacedRows(groups []ReplacedFiles) {
	if len(groups) == 0 {
		return
	}
	live, err := r.svc.liveProfile(r.ctx, r.game.ID)
	active := err == nil && live == r.profile
	for _, g := range groups {
		reason := "--fix never writes over files lmm did not put there - " + restoreCommand(g.SourceID, g.ModID) + " puts lmm's back, after asking"
		if !active {
			reason = fmt.Sprintf("--fix never writes over files lmm did not put there - switch to the %s profile, then run %s to put lmm's back", r.profile, restoreCommand(g.SourceID, g.ModID))
		}
		r.result.Warnings++
		r.finding(VerifyFinding{
			ModID:         g.ModID,
			ModName:       g.ModName,
			SourceID:      g.SourceID,
			Status:        VerifyStatusDeployedModified,
			Note:          g.Note,
			FixableReason: reason,
			Paths:         g.Paths,
			Restorable:    active,
		}, VerifyEvent{})
	}
}

// VerifyStatusDeployedBlocked is the status of a verify row for a path a
// deployed mod ships that lmm did not deploy because something it could
// not preserve is there (#466 review D6): a file whose original the
// originals store already holds, a link or directory lmm did not make, or
// a file it could not copy. The deploy left it and recorded nothing, so no
// other pass sees it. Never fixable: --fix writes over nothing it cannot
// preserve either.
const VerifyStatusDeployedBlocked = "deployed_blocked"

// blockedPathsPass reports VerifyStatusDeployedBlocked for every path a
// deployed, enabled mod of the profile ships - one it has recorded others
// of, so its deployment is lmm's to describe - that no profile of the game
// records under its current mod_path and that holds something. A mod whose
// cache entry cannot be listed says nothing here; the other passes report
// it.
func (r *verifyRun) blockedPathsPass(installedMods []domain.InstalledMod, rows []db.DeployedPath) error {
	a, err := r.svc.AdapterFor(r.game)
	if err != nil {
		return nil //nolint:nilerr // adapterPass reports the refusal
	}
	records, err := r.svc.db.DeployedPathRecords(r.ctx, r.game.ID)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		r.finding(VerifyFinding{Status: "skipped", Note: fmt.Sprintf("deployed content: listing deployed files: %v", err)}, VerifyEvent{})
		return nil
	}
	recordedHere := func(rel domain.DeployPath) bool {
		for _, rec := range records[rel] {
			if underCurrentRoot(r.game, rec.ModPath) {
				return true
			}
		}
		return false
	}
	withRows := make(map[string]bool)
	for _, row := range rows {
		withRows[domain.ModKey(row.SourceID, row.ModID)] = true
	}
	gameCache := r.svc.GetGameCache(r.game)
	installer := r.svc.getInstaller(r.game)
	for i, m := range installedMods {
		r.progress(VerifyPhaseBlocked, i+1, len(installedMods))
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if !m.Enabled || !m.Deployed || !withRows[domain.ModKey(m.SourceID, m.ID)] {
			continue
		}
		if r.opts.ModFilter != "" && m.ID != r.opts.ModFilter {
			continue
		}
		files, err := deployableFiles(gameCache, a, r.game, modCacheKey(r.game.ID, m.Mod), m.ModType)
		if err != nil {
			continue
		}
		for _, file := range files {
			rel := file.path
			if installer.notLinkerOwned(r.game, file.member) || recordedHere(rel) {
				continue
			}
			if _, err := os.Lstat(deployTarget(r.game, rel)); err != nil {
				continue
			}
			r.result.Warnings++
			r.finding(VerifyFinding{
				ModID:   m.ID,
				ModName: m.Name,
				FileID:  relOf(rel),
				Root:    rootOf(rel),
				Status:  VerifyStatusDeployedBlocked,
				Note:    fmt.Sprintf("%s: not deployed - lmm did not put what is there, and could not preserve it to put the mod's file in its place", rel),

				FixableReason: "--fix never writes over what it cannot preserve - move it aside, then run `lmm deploy`, to take the mod's version",
			}, VerifyEvent{})
		}
	}
	return nil
}

// adapterPass appends the game adapter's read-only findings to the result.
//
// A failure to resolve or run the adapter is reported as a "skipped" row
// rather than failing the whole verify, matching every other pass's
// tolerance: a verify that reports nothing because one tier could not run
// is worse than one that says which tier did not. A "skipped" row is core's
// own and counts towards neither tally, exactly as the other passes' skips
// do.
func (r *verifyRun) adapterPass(installedMods []domain.InstalledMod) {
	r.adapterSuggestionPass()
	r.catalogPass()
	a, err := r.svc.AdapterFor(r.game)
	if err != nil {
		r.finding(VerifyFinding{Status: "skipped", Note: fmt.Sprintf("adapter: %v", err)}, VerifyEvent{})
		return
	}
	findings, err := adapter.Verify(r.ctx, a, adapter.VerifyRequest{Game: r.game, Mods: installedMods})
	if err != nil {
		r.finding(VerifyFinding{Status: "skipped", Note: fmt.Sprintf("adapter %s: %v", a.ID(), err)}, VerifyEvent{})
		return
	}
	for _, f := range findings {
		// The tally is core's, on the adapter's say-so: Issues and Warnings
		// decide `lmm verify`'s exit code, and only the adapter knows
		// whether "the loader has never run" is a problem or a remark
		// (#413). adapter.SeverityIssue is the zero value, so an adapter
		// that says nothing reports a problem.
		switch f.Severity {
		case adapter.SeverityIssue:
			r.result.Issues++
		case adapter.SeverityWarning:
			r.result.Warnings++
		case adapter.SeverityNote:
		}
		r.finding(VerifyFinding{
			Status:        f.Status,
			Note:          f.Note,
			Recorded:      f.Recorded,
			Effective:     f.Effective,
			Fixable:       f.Fixable,
			FixableReason: f.FixableReason,
		}, VerifyEvent{Recorded: f.Recorded, Effective: f.Effective})
	}

	// #605: a game whose adapter writes into its prefix is told here when
	// lmm cannot find it - before a deploy has anything to skip. A warning:
	// nothing is broken yet, and every other game says nothing at all.
	// #636: so is a game with files recorded in its prefix whatever its
	// adapter now (one switched away from baldurs-gate-3): its rows there
	// are skipped while the prefix does not resolve, and this says why.
	needed := adapter.UsesPrefix(a, r.game)
	if !needed && r.svc.db != nil {
		has, err := r.svc.db.HasDeployedFilesUnder(r.ctx, r.game.ID, domain.RootPrefix)
		needed = err == nil && has
	}
	if !needed {
		return
	}
	if st := r.svc.ResolvePrefix(r.game); !st.Resolved {
		r.result.Warnings++
		r.finding(VerifyFinding{
			Status:        VerifyStatusPrefixUnresolved,
			Note:          st.Problem,
			FixableReason: "--fix cannot choose a prefix: set prefix: (and prefix_user:) in games.yaml, or with `lmm game edit " + r.game.ID + " --prefix <dir>`",
		}, VerifyEvent{})
	}
}

// externalPresencePass is #269's verify tier for EXTERNAL mods: the only
// thing lmm can honestly check about a Steam Workshop item's FILES is that
// the directory Steam owns is still there and still has something in it.
//
// There is no checksum tier for these (lmm never downloaded the bytes, so
// it has nothing recorded to compare against - which is why versionPass
// skips them too), and a missing directory has no --fix: both file repairs
// verify offers, redownload and checksum backfill, presuppose an lmm-owned
// cache entry. It is reported and left for the user to resolve in the
// Steam client, which is the only place it CAN be resolved.
//
// What lmm CAN check is its own RECORD (#538): Steam updates an item
// without lmm, so the revision stamped at adopt goes stale. A present item
// whose record disagrees with Steam's manifest is an "external_stale" row,
// and --fix records Steam's revision through reconcileExternalMods - the
// same write ReconcileExternalMods makes, under the slot this --fix run
// already holds.
func (r *verifyRun) externalPresencePass(installedMods []domain.InstalledMod) error {
	drift, err := r.svc.readExternalDrift(r.ctx, r.game, installedMods)
	if err != nil {
		return err
	}
	reconciled := map[string]ExternalRevisionChange{}
	if r.opts.Fix && len(drift.revised) > 0 {
		res, err := r.svc.reconcileExternalMods(r.ctx, r.game, r.profile, r.opts.ModFilter)
		if res != nil {
			for _, c := range res.Reconciled {
				reconciled[domain.ModKey(c.SourceID, c.ModID)] = c
			}
		}
		if err != nil {
			return err // a cancellation: the only error it returns
		}
	}

	for i := range installedMods {
		mod := &installedMods[i]
		if !mod.External {
			continue
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if r.opts.ModFilter != "" && mod.ID != r.opts.ModFilter {
			continue
		}
		if mod.ManagedElsewhere {
			if err := r.managedPresence(mod); err != nil {
				return err
			}
			continue
		}
		r.result.External++
		if !externalContentPresent(mod.ExternalPath) {
			r.result.Issues++
			r.finding(VerifyFinding{
				ModID: mod.ID, ModName: mod.Name, Status: "external_missing", External: true,
				Note:          "Steam no longer has this item on disk - it may have been unsubscribed",
				FixableReason: "lmm does not own this item's files, so there is nothing for --fix to redownload - resubscribe in the Steam client, or uninstall it from lmm",
			}, VerifyEvent{})
			continue
		}
		key := domain.ModKey(mod.SourceID, mod.ID)
		if c, ok := reconciled[key]; ok {
			r.finding(VerifyFinding{
				ModID: mod.ID, ModName: mod.Name, Status: "fixed_external_stale", External: true,
				Note: "recorded the revision Steam has installed" + revisionDateSuffix(c.UpdatedAt),
			}, VerifyEvent{})
			continue
		}
		if rev, ok := drift.revised[key]; ok {
			r.result.Warnings++
			r.finding(VerifyFinding{
				ModID: mod.ID, ModName: mod.Name, Status: "external_stale", External: true,
				Note:     "Steam has updated this item since lmm recorded it" + revisionDateSuffix(rev.updatedAt) + " - lmm's record still names the earlier revision",
				Recorded: mod.Version, Effective: rev.version,
				Fixable: !r.opts.Fix,
			}, VerifyEvent{})
			continue
		}
		// #429: named, not skipped - "tracked, present, and not lmm's
		// to verify" is the whole report for this item, and silence
		// read as "not checked at all". An "ok" row, so no surface
		// counts it as a problem.
		r.finding(VerifyFinding{
			ModID: mod.ID, ModName: mod.Name, Status: "ok", External: true,
			Note: "tracked from Steam - present on disk; Steam owns its files, so lmm checks only that they are there",
		}, VerifyEvent{})
	}
	return nil
}

// archiveEntryPass reports each mod imported from an archive its source
// does not list (#644) whose cache entry is gone: it records no source
// file, so no checksum row and no other pass names it, and no download
// can put it back. Not fixable, and nothing is removed.
func (r *verifyRun) archiveEntryPass(installedMods []domain.InstalledMod) {
	gameCache := r.svc.GetGameCache(r.game)
	for i := range installedMods {
		mod := &installedMods[i]
		if r.opts.ModFilter != "" && mod.ID != r.opts.ModFilter {
			continue
		}
		// A row with recorded files is the per-file walk's to report.
		if mod.External || len(mod.FileIDs) > 0 || !isArchiveVariant(mod.Variant) {
			continue
		}
		if gameCache.Exists(modCacheKey(r.game.ID, mod.Mod)) {
			continue
		}
		r.result.Issues++
		r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, Status: "missing", Version: mod.Version, Note: archiveGoneNote,
			FixableReason: notFixableArchive}, VerifyEvent{Version: mod.Version})
	}
}

// revisionDateSuffix renders an external revision's date for a verify note
// - " (Steam's revision of 2026-10-05)" - or nothing when the installer gave
// none. The content id itself is never printed: it means nothing to a
// person (#458).
func revisionDateSuffix(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return " (Steam's revision of " + t.UTC().Format("2006-01-02") + ")"
}

// modPathPass reports a mod_path that needs attention (#427): the rows that
// missing directory causes do not say what is wrong, and ModPathProblem's
// sentence names the repair. ModPathProblem is also what decides it, so the
// row and every game document agree - an absent directory nobody has
// deployed into is where a new game starts, and a deploy creates it. --fix
// does not move a mod_path, so the row is never fixable.
func (r *verifyRun) modPathPass() error {
	problem, err := r.svc.ModPathProblem(r.ctx, r.game)
	if err != nil || problem == nil {
		return err
	}
	r.result.Warnings++
	r.finding(VerifyFinding{
		Status:        "mod_path_missing",
		Note:          problem.Error(),
		FixableReason: "--fix does not move a mod_path - the note names the command that does",
	}, VerifyEvent{})
	return nil
}

// verifyScope counts the installed mods a run covers (those ModFilter
// names, or all of them) and, of those, the ones that are neither external
// nor have a single recorded file - what VerifyResult.Mods and .Unverified
// report (#429).
func verifyScope(installedMods []domain.InstalledMod, files []DeployedFile, modFilter string) (mods, unverified int) {
	withFiles := make(map[string]bool, len(files))
	for _, f := range files {
		withFiles[domain.ModKey(f.SourceID, f.ModID)] = true
	}
	for _, mod := range installedMods {
		if modFilter != "" && mod.ID != modFilter {
			continue
		}
		mods++
		if !mod.External && !withFiles[domain.ModKey(mod.SourceID, mod.ID)] {
			unverified++
		}
	}
	return mods, unverified
}

// externalContentPresent reports whether path is a directory with at least
// one entry. An empty directory counts as absent: Steam leaves one behind
// after an unsubscribe, and reporting it as present would hide exactly the
// case this pass exists to catch.
func externalContentPresent(path string) bool {
	if path == "" {
		return false
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	return len(entries) > 0
}

// syncMergedPakPass ports cmd/lmm/verify.go's fix-mode merged-pak resync
// call verbatim (originally doVerify lines 811-825): --fix can repair a
// VERSION MISMATCH (repairModVersion moves the cache dir and the recorded
// version) or redownload a file whose content has since changed upstream
// (redownloadModFile) - both are merge-fingerprint inputs with no other
// seam to catch them. SyncMergedPak's own guard already no-ops for a
// non-DeployCompile game, so this dials it unconditionally under --fix.
// Only called when opts.Fix - a plain verify pass makes no changes for a
// sync to react to.
//
// It is the Health card's Repair for a stale merged artifact, and the
// Updates card's recompile is the same rebuild (applyMergedPakRegen), so it
// refuses the same way while a member's cache entry is missing (#589),
// rather than rebuilding without the member.
func (r *verifyRun) syncMergedPakPass() {
	if r.game.DeployMode == domain.DeployCompile {
		if mc, err := r.svc.adapterCompiler(r.game); err == nil {
			if err := r.svc.checkMergeMembersCached(r.ctx, r.game, r.profile, mc); err != nil {
				r.emitEv(VerifyEvent{Kind: VerifyEvSyncWarning, Detail: fmt.Sprintf("could not sync merged pak: %v", err)})
				return
			}
		}
	}
	syncWarnings, err := r.svc.syncMergedPak(r.ctx, r.game, r.profile)
	if err != nil {
		r.emitEv(VerifyEvent{Kind: VerifyEvSyncWarning, Detail: fmt.Sprintf("could not sync merged pak: %v", err)})
		return
	}
	for _, w := range syncWarnings {
		r.emitEv(VerifyEvent{Kind: VerifyEvSyncWarning, Detail: w})
	}
}

// convergencePass ports cmd/lmm/verify.go's reportConvergencePass verbatim
// (originally cmd/lmm/verify.go:865-916): reconciles the game dir against
// current reality (convergeDeployedFiles) - deployed_files rows no longer
// provided by any installed mod, and dangling cache-rooted symlinks with no
// row at all - and reports every stale/dangling path found. dryRun mirrors
// !opts.Fix: a plain verify pass reports candidates without mutating
// anything (each becomes a stale_deployment warning); --fix acts, and each
// path convergeDeployedFiles actually removed becomes a fixed_stale_
// deployment row instead - resolved, not outstanding, the same convention
// every other successful --fix repair in this engine follows (it does NOT
// add to Warnings). Runs both in the main flow (after perFileWalk/the
// fix-mode sync above) and, for the #217 empty-profile path (HasFiles
// false), as the entirety of that run beyond the Begin event - see verify's
// own doc comment.
//
// A fixed_stale_deployment row needs no event field of its own for this: the
// CLI renders the WHOLE main line green for it purely by keying on
// Finding.Status (unlike, say, a version repair, which prints a plain
// finding line with a separate green sub-line) - Task 7 wires that
// rendering contract up on the CLI side.
//
// Per-item convergence failures (an Undeploy or sweep os.Remove that
// failed) are joined into one error by convergeDeployedFiles rather than
// aborting the whole pass (ConvergeResult's own doc comment) - surfaced
// here the same way every other per-item problem in this engine is: a
// skipped row plus a warning, not a fatal verify failure.
func (r *verifyRun) convergencePass() {
	r.progress(VerifyPhaseConvergence, 0, 0)
	convResult, convErr := r.svc.convergeDeployedFiles(r.ctx, r.game, r.profile, !r.opts.Fix)
	if convResult != nil {
		r.lastCopyFindings(convResult.lastCopies)
		for _, cf := range convResult.moved {
			r.result.Warnings++
			r.finding(VerifyFinding{ModID: cf.ModID, FileID: cf.Path, Root: cf.Root, Status: "stale_deployment",
				Note: cf.Reason, FixableReason: MovedReason}, VerifyEvent{})
		}
		for _, cf := range convResult.Removed {
			if r.opts.Fix {
				r.finding(VerifyFinding{ModID: cf.ModID, FileID: cf.Path, Root: cf.Root, Status: "fixed_stale_deployment", Note: cf.Reason}, VerifyEvent{})
				continue
			}
			r.result.Warnings++
			r.finding(VerifyFinding{ModID: cf.ModID, FileID: cf.Path, Root: cf.Root, Status: "stale_deployment", Note: cf.Reason, Fixable: true}, VerifyEvent{})
		}
	}
	if convErr != nil {
		for _, e := range unwrapJoined(convErr) {
			r.result.Warnings++
			r.finding(VerifyFinding{Status: "skipped", Note: fmt.Sprintf("convergence: %v", e)}, VerifyEvent{})
		}
	}
}

// MovedReason is why --fix leaves a stale_deployment row whose file belongs
// somewhere else now (#697): it only ever removes, and a deploy moves it.
const MovedReason = "--fix only removes files, and this one has to move: run `lmm deploy`"

// lastCopyFindings reports each deployed copy convergence kept because it
// is the only one left (#645) as a cache_incomplete issue, not fixable -
// in a plain run and a --fix run alike, since neither removes it. A path
// another pass already reported for the mod as cache_incomplete, or a mod
// archiveEntryPass already reported missing, is not counted again: one
// finding per mod per path.
func (r *verifyRun) lastCopyFindings(kept []lastCopy) {
	for _, lc := range kept {
		if r.reportedLastCopy(lc) {
			continue
		}
		r.result.Issues++
		r.finding(VerifyFinding{ModID: lc.ModID, ModName: lc.modName, FileID: lc.Path, Root: lc.Root,
			Status: VerifyStatusCacheIncomplete, Note: lc.Reason, FixableReason: LastCopyReason}, VerifyEvent{})
	}
}

// reportedLastCopy reports whether this run already has a finding for lc's
// mod that covers its path (lastCopyFindings).
func (r *verifyRun) reportedLastCopy(lc lastCopy) bool {
	for _, f := range r.result.Findings {
		if f.ModID != lc.ModID {
			continue
		}
		switch {
		case f.Status == VerifyStatusCacheIncomplete && f.FileID == lc.Path && f.Root == lc.Root:
			return true
		case f.Status == "missing" && f.FileID == "":
			return true
		}
	}
	return false
}

// fileCountPrePass ports cmd/lmm/verify.go's per-mod file-count mismatch
// check verbatim (originally doVerify lines 339-415): report when a mod's
// cache entry exists but is empty (0 files) despite the DB recording more
// than zero expected files. Runs before perFileWalk, matching the CLI's
// current phase order.
func (r *verifyRun) fileCountPrePass(files []DeployedFile) error {
	fileCountByMod := make(map[string]int)
	for _, f := range files {
		key := domain.ModKey(f.SourceID, f.ModID)
		if r.opts.ModFilter != "" && f.ModID != r.opts.ModFilter {
			continue
		}
		fileCountByMod[key]++
	}

	gameCache := r.svc.GetGameCache(r.game)
	reportedMismatch := make(map[string]bool)
	for key, expectedCount := range fileCountByMod {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if expectedCount == 0 {
			continue
		}
		sourceID, modID, _ := strings.Cut(key, ":")
		mod, err := r.svc.GetInstalledMod(r.ctx, sourceID, modID, r.game.ID, r.profile)
		if err != nil {
			// A not-installed mod (an orphaned checksum row - perFileWalk
			// below reports this exact case itself, as "skipped") is a
			// normal, silent skip here; reporting it again in this
			// pre-pass would just duplicate that warning. Any OTHER lookup
			// error (a genuine DB failure) is NOT a normal skip and must
			// not be swallowed (epic98 audit Finding 5).
			if !errors.Is(err, domain.ErrModNotFound) {
				r.result.Warnings++
				r.finding(VerifyFinding{ModID: modID, Status: "skipped", Note: err.Error()}, VerifyEvent{})
			}
			continue
		}
		if r.opts.ModFilter != "" && mod.ID != r.opts.ModFilter {
			continue
		}
		// #197 I4 fix: a DeployCompile game's ".exmodz" mod is ingested as
		// validate+retain ONLY - it has zero deployment members of its own
		// by design (the shared merged pak, checked separately, is what
		// actually deploys), so ListFiles == 0 here is correct, healthy
		// state, not a mismatch.
		if r.game.DeployMode == domain.DeployCompile && HasRetainedCompileSource(gameCache, modCacheKey(r.game.ID, mod.Mod), mod.FileIDs) {
			continue
		}
		cacheExists := gameCache.Exists(cache.Key{GameID: r.game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant})
		if !cacheExists {
			continue
		}
		cachedFiles, err := gameCache.ListFiles(cache.Key{GameID: r.game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant})
		if err != nil {
			// A real filesystem error walking the cache dir (permission
			// denied, I/O error) is not the same as "cache is empty" - the
			// FILE COUNT MISMATCH case just below - and must be surfaced,
			// not silently treated as "nothing to report" (audit Finding 5).
			if !reportedMismatch[key] {
				r.result.Warnings++
				r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, Status: "skipped", Note: err.Error()}, VerifyEvent{})
				reportedMismatch[key] = true
			}
			continue
		}
		actualCount := len(cachedFiles)
		if expectedCount > 0 && actualCount == 0 {
			if !reportedMismatch[key] {
				r.result.Warnings++
				r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, Status: "file_count_mismatch",
					FixableReason: "there is nothing to repair a file-count mismatch with"}, VerifyEvent{ExpectedCount: expectedCount})
				reportedMismatch[key] = true
			}
		}
	}
	return nil
}

// perFileWalk ports cmd/lmm/verify.go's main per-file loop verbatim
// (originally doVerify lines 678-854): for each checksummed file, report
// unknown-mod as "skipped", an absent cache entry as "missing", a
// stored-but-empty checksum as "no_checksum", and anything else as "ok".
// Checked is incremented once per row considered (after the ModFilter
// check, before any of those outcomes). #224 Task 4 adds the MISSING/NO
// CHECKSUM/NEEDS REINGEST --fix redownload repairs inline at each site;
// Task 5 adds the one repair this walk does NOT own (version_mismatch's,
// in versionPass below).
func (r *verifyRun) perFileWalk(files []DeployedFile, prof *domain.Profile) error {
	gameCache := r.svc.GetGameCache(r.game)
	for i, f := range files {
		r.progress(VerifyPhaseFiles, i+1, len(files))
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if r.opts.ModFilter != "" && f.ModID != r.opts.ModFilter {
			continue
		}
		r.result.Checked++

		mod, err := r.svc.GetInstalledMod(r.ctx, f.SourceID, f.ModID, r.game.ID, r.profile)
		if err != nil {
			r.result.Warnings++
			r.finding(VerifyFinding{ModID: f.ModID, FileID: f.FileID, Status: "skipped"}, VerifyEvent{})
			continue
		}
		// #325: every repair below redownloads into the RECORDED version's
		// cache slot, so each one has to know whether that record is a lock.
		ref := prof.FindRef(f.SourceID, f.ModID)

		// #221 lazy migration: a convert-eligible pak whose cache entry
		// predates pak retention (deployable pak present, no retained
		// source) needs re-ingesting before it can ever participate in a
		// merge - PakNeedsReingest is the one place that kind/retained
		// detection lives (verify must not reimplement it). Ported from
		// cmd/lmm/verify.go's doVerify (originally lines 696-753), including
		// the --fix re-ingest block below (#224 Task 4).
		need, nerr := r.svc.PakNeedsReingest(r.ctx, r.game, mod, f.FileID)
		if nerr != nil {
			// A real check failure (a Stat/ListFiles error, not "nothing
			// ingested yet") - not counted as a warning and not fatal to
			// the rest of this row's checks below, but not silently
			// dropped either: surfaced as a verbose diagnostic event, same
			// as every other soft diagnostic in this codebase. The exact
			// text (sans the CLI's own "  (verbose) " prefix) is a frozen
			// contract - the CLI renderer depends on it verbatim.
			r.emitEv(VerifyEvent{Kind: VerifyEvVerbose, Detail: fmt.Sprintf("could not check pak-reingest status for %s (%s): %v", mod.Name, f.FileID, nerr)})
		} else if need {
			note := "pak predates conversion support - run 'lmm verify --fix' to re-ingest"
			if mod.SourceID == domain.SourceLocal {
				note = "re-import the archive to enable conversion"
			}
			r.result.Warnings++
			r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, FileID: f.FileID, Status: "needs_reingest", Note: note,
				Fixable: redownloadRepairs(mod), FixableReason: redownloadRefusal(mod)}, VerifyEvent{})
			// #224 Task 4: --fix re-ingests through the same redownload path
			// as MISSING/NO CHECKSUM below - the widened ingest predicate
			// retains the source this time, and a later sync picks it up.
			// Ported verbatim from doVerify (originally lines 729-751).
			// Unlike MISSING/NO CHECKSUM, only the error is branched on -
			// redownloadModFile's persisted flag is irrelevant here (a
			// re-ingest either retains the source or it doesn't reach this
			// far).
			if r.opts.Fix && redownloadRepairs(mod) {
				if _, rerr := r.redownloadModFile(r.ctx, mod, f.FileID, ref); rerr != nil {
					if errors.Is(rerr, ErrModLocked) {
						// #325 (review I2): the SAME distinction the
						// missing branch below makes. The lock gate
						// declined before the download, so nothing failed
						// and a retry declines identically forever -
						// calling it a failure tells the user to retry,
						// and rendering the raw error stutters the
						// ErrModLocked sentinel against the sentence's own
						// "<Name> is locked at ..." head.
						r.resolveLast("needs_reingest", "locked")
						r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: lockedSkipDetail(rerr)})
					} else {
						r.resolveLast("needs_reingest", fmt.Sprintf("re-ingest failed: %v", rerr))
						page := downloadPage(rerr)
						r.setDownloadPage(mod, page)
						r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Re-ingest failed: %v", rerr)})
						r.emitDownloadPage(page)
					}
				} else {
					// Same convention as MISSING/NO CHECKSUM's own --fix
					// success path below, and stale_deployment's
					// fixed_stale_deployment: a resolved problem is not left
					// reading as an outstanding one in the SAME run that
					// just fixed it - rewrite the row to a fixed-state
					// status/note and back the count out.
					r.resolveLast("fixed_needs_reingest", "re-ingested with retained source for pak conversion")
					r.result.Warnings--
					r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Re-ingested for pak conversion", Fixed: true})
				}
			}
			continue
		}

		cacheExists := gameCache.Exists(cache.Key{GameID: r.game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant})
		if !cacheExists {
			r.result.Issues++
			r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, FileID: f.FileID, Status: "missing", Version: mod.Version,
				DisplayVersion: mod.DisplayVersion,
				Fixable:        redownloadRepairs(mod), FixableReason: redownloadRefusal(mod)}, VerifyEvent{Version: mod.Version})
			// #224 Task 4: ported verbatim from doVerify (originally lines
			// 765-799).
			r.redownloadRow(mod, f.FileID, ref, "missing")
			continue
		}

		// #642: the entry is there, but no longer holds this file's
		// content - a member deleted outside lmm, with or without its
		// marker. The same re-download repairs it.
		if note := lostNote(r.lostFiles(mod), f.FileID); note != "" {
			r.result.Issues++
			r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, FileID: f.FileID, Status: VerifyStatusCacheIncomplete, Note: note,
				Fixable: redownloadRepairs(mod), FixableReason: redownloadRefusal(mod)}, VerifyEvent{})
			r.redownloadRow(mod, f.FileID, ref, VerifyStatusCacheIncomplete)
			continue
		}

		if f.Checksum == "" {
			// #224 Task 4: --fix's redownload-to-populate-checksum repair
			// REPLACES the plain no_checksum row emission below - ported
			// verbatim from doVerify (originally lines 804-846), including
			// the "ok"+ChecksumPopulated main-line emission on success.
			if r.opts.Fix && redownloadRepairs(mod) {
				// The row waits for the re-download's outcome, so the
				// re-download's own sub-lines wait for the row.
				release := r.holdDetails()
				persisted, fromCache, err := r.populateChecksum(mod, f.FileID, ref)
				held := release()

				row := VerifyFinding{ModID: mod.ID, ModName: mod.Name, FileID: f.FileID, Status: "no_checksum"}
				var extras VerifyEvent
				var detail, page string
				var fixed bool
				switch {
				case errors.Is(err, ErrModLocked):
					// #325 (review I2): refused, not failed - see the
					// needs_reingest arm above. The warning stands (the
					// checksum is still unpopulated) with the short,
					// machine-checkable note; the sentence is the text
					// surface.
					r.result.Warnings++
					row.Note, detail = "locked", lockedSkipDetail(err)
				case err != nil:
					r.result.Warnings++
					row.Note, detail = err.Error(), fmt.Sprintf("Re-download to populate checksum failed: %v", err)
					page = downloadPage(err)
					row.ModURL = page
					if page != "" {
						row.SourceID = mod.SourceID
					}
				case fromCache:
					// #514: populated, but not by the re-download the
					// plain "checksum populated" line implies - say how.
					row.Status, extras.ChecksumPopulated = "ok", true
					detail, fixed = "Checksum filled from the cached files (the source won't serve this file)", true
					row.Repair = detail
				case persisted:
					row.Status, extras.ChecksumPopulated = "ok", true
					row.Repair = "Checksum recorded from a fresh download"
				default:
					// The download succeeded but produced no checksum to
					// store - nothing was written, so the warning stands
					// with an honest reason (#164: "checksum populated" was
					// a lie here, and the summary lied with it).
					r.result.Warnings++
					row.Note, detail = "re-downloaded, but no checksum was available to store", "Re-downloaded, but no checksum was available to store"
				}
				r.finding(row, extras)
				for _, ev := range held {
					r.emitEv(ev)
				}
				if detail != "" {
					r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: detail, Fixed: fixed})
				}
				r.emitDownloadPage(page)
				continue
			}
			r.result.Warnings++
			r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, FileID: f.FileID, Status: "no_checksum",
				Fixable: redownloadRepairs(mod), FixableReason: redownloadRefusal(mod)}, VerifyEvent{})
			continue
		}

		// Cache exists and checksum stored - consider OK.
		r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, FileID: f.FileID, Status: "ok"}, VerifyEvent{})
	}
	return nil
}

// redownloadRow is --fix's re-download repair of the row perFileWalk just
// reported with status - "missing" (#224 Task 4), or cache_incomplete
// (#642): it resolves the row to "ok" (or no_checksum, when the download
// gave no checksum to store), or leaves it at status with the refusal or
// the failure. A plain run, or a local mod, does nothing.
func (r *verifyRun) redownloadRow(mod *domain.InstalledMod, fileID string, ref *domain.ModReference, status string) {
	if !r.opts.Fix || !redownloadRepairs(mod) {
		return
	}
	persisted, err := r.redownloadModFile(r.ctx, mod, fileID, ref)
	switch {
	case errors.Is(err, ErrModLocked):
		// #325: refused, not failed - the slot is untouched and the row
		// keeps reporting its status. Note is the short, machine-checkable
		// reason versionPass's own lock refusal already uses; the sentence
		// is the text surface (VerifyEvRepairDetail).
		r.resolveLast(status, "locked")
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: lockedSkipDetail(err)})
	case err != nil:
		r.resolveLast(status, err.Error())
		page := downloadPage(err)
		r.setDownloadPage(mod, page)
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Re-download failed: %v", err)})
		r.emitDownloadPage(page)
	case persisted:
		r.resolveLast("ok", "")
		r.result.Findings[len(r.result.Findings)-1].Repair = "Re-downloaded OK"
		r.result.Issues--
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Re-downloaded OK", Fixed: true})
	default:
		// The re-download restored the cache - the row's issue is
		// genuinely repaired - but no checksum was available to store, so
		// the row remains a NO CHECKSUM warning (#164: don't report "ok"
		// for a write that never happened).
		r.resolveLast("no_checksum", "re-downloaded, but no checksum was available to store")
		r.result.Issues--
		r.result.Warnings++
		r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Re-downloaded, but no checksum was available to store - NO CHECKSUM remains"})
	}
}

// mergedPakStalenessPass ports cmd/lmm/verify.go's merged-pak staleness
// check verbatim (originally doVerify lines 449-474): for a DeployCompile
// game, compares the profile's merged pak's recorded fingerprint against
// the game's CURRENT enabled-mod set/order/versions/base pak. Entirely
// local/offline - runs regardless of opts.Tier. Independent of ModFilter:
// the merged pak is profile-scoped, not per-mod, so a single-mod verify
// still checks it.
func (r *verifyRun) mergedPakStalenessPass() {
	if r.game.DeployMode != domain.DeployCompile {
		return
	}

	staleUpd, serr := r.svc.CheckMergedPakStaleness(r.ctx, r.game, r.profile)
	if serr != nil {
		r.result.Warnings++
		r.finding(VerifyFinding{Status: "skipped", Note: fmt.Sprintf("could not check merged pak staleness: %v", serr)}, VerifyEvent{})
	}
	r.result.Checked++
	if staleUpd != nil {
		r.result.Warnings++
		// The resync rebuilds and deploys the artifact, so the adapter has
		// its say (syncMergedPak asks it again before deploying).
		fixable, reason := r.deployRowFixability(!r.opts.Fix, staleCompileRefusal(r.opts.Fix), r.opts.Fix, true)
		r.finding(VerifyFinding{ModID: staleUpd.InstalledMod.ID, ModName: staleUpd.InstalledMod.Name, Status: "stale_compile",
			Note: staleUpd.RecompileReason, Fixable: fixable, FixableReason: reason}, VerifyEvent{})
	}
}

// conversionOutcomesPass ports cmd/lmm/verify.go's per-mod pak-conversion
// outcome report verbatim (originally doVerify lines 484-514): reports
// every non-Converted entry recorded on the merged pak's own fingerprint
// (mergedPakOutcomes) - a mod whose pak failed to convert stays
// raw-deployed, and the user needs to know why. Independent of the
// staleness check above: a merge can be perfectly up to date while still
// recording a PRIOR conversion failure for one of its contributing mods. A
// warning, not an issue - deploying raw is a documented, working fallback,
// not corruption.
func (r *verifyRun) conversionOutcomesPass(installedMods []domain.InstalledMod) error {
	if r.game.DeployMode != domain.DeployCompile {
		return nil
	}

	modNames := make(map[string]string, len(installedMods))
	for _, m := range installedMods {
		modNames[domain.ModKey(m.SourceID, m.ID)] = m.Name
	}

	outcomes, ok := r.svc.mergedPakOutcomes(r.ctx, r.game, r.profile)
	if !ok {
		return nil
	}
	for _, entry := range outcomes {
		// The check belongs to the loop that EMITS findings, not to the
		// in-memory name-map build above (final-review Minor 2): a pass with
		// no installed mods still walks the outcomes, and this is the loop a
		// reader expects the cancellation guard to protect.
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if entry.Converted {
			continue
		}
		// The fingerprint entry can outlive the mod it names - if the mod
		// was since uninstalled, modNames has no entry and name would be
		// blank. Fall back to the raw entry.ModID, same as the
		// unknown-mod skip in perFileWalk does when a checksum row's mod
		// can't be found - a stable, non-empty identifier beats silence
		// either way.
		name := modNames[domain.ModKey(entry.SourceID, entry.ModID)]
		if name == "" {
			name = entry.ModID
		}
		r.result.Warnings++
		r.finding(VerifyFinding{ModID: entry.ModID, ModName: name, Status: "conversion_failed", Note: entry.FailReason,
			FixableReason: "a conversion is only retried when a merge input changes - reinstall the mod to retry it"}, VerifyEvent{})
	}
	return nil
}

// versionPass ports cmd/lmm/verify.go's per-mod version-record check
// verbatim (originally doVerify lines 516-676, minus the --fix repair
// branch - Task 5): for each source-backed installed mod with recorded
// FileIDs, compares the recorded Version against what the source currently
// reports for those FileIDs (issue #94's detection half). Gated on
// opts.Tier == VerifyFull - this is the engine's one network-touching
// phase, and the only one skipped entirely under VerifyLocal.
//
// Emits VerifyEvProgress (VerifyPhaseVersions) at the top of every mod's
// iteration, unthrottled - one per mod - and honors ctx cancellation between
// mods: on cancellation the loop stops and returns
// ctx.Err(), leaving the caller (verify) to return the partial result
// already accumulated rather than a phantom "everything checked out"
// result.
func (r *verifyRun) versionPass(installedMods []domain.InstalledMod, prof *domain.Profile) error {
	if r.opts.Tier != VerifyFull {
		return nil
	}
	// #672: the mods whose version this pass already confirmed, and that
	// their source says have not changed since - asked about once per
	// source, before the loop - are not asked about again.
	started := time.Now()
	var unchanged map[string]bool
	if !r.opts.Refresh {
		// Only the mods the loop below would ask about (#672 review): a
		// skipped mod's record must cost no request either.
		var candidates []domain.InstalledMod
		for _, mod := range installedMods {
			if r.versionAskable(mod, prof) {
				candidates = append(candidates, mod)
			}
		}
		unchanged = r.svc.unchangedVersions(r.ctx, r.game, candidates)
	}

	for i := range installedMods {
		mod := &installedMods[i]
		r.emitEv(VerifyEvent{Kind: VerifyEvProgress, Phase: VerifyPhaseVersions, Scope: Scope{Index: i + 1, Total: len(installedMods), ModName: mod.Name}})
		if err := r.ctx.Err(); err != nil {
			return err
		}

		if r.opts.ModFilter != "" && mod.ID != r.opts.ModFilter {
			continue
		}
		if !versionCheckable(*mod) {
			continue
		}

		ref := prof.FindRef(mod.SourceID, mod.ID)
		if collectionLockedRef(ref) {
			r.result.CollectionLocked++
			continue
		}
		if unchanged[domain.ModKey(mod.SourceID, mod.ID)] {
			r.result.VersionUnchanged++
			continue
		}

		sourceFiles, err := r.svc.modFilesWanting(r.ctx, r.game, mod.SourceID, SourceMappedMod(r.game, &mod.Mod), mod.FileIDs) // #676
		if err != nil && errors.Is(err, domain.ErrModNotFound) {
			// #590: the typed condition #539 reports, not a check that
			// could not run - said as such, with the likely new ID.
			r.result.Warnings++
			successors, _ := r.svc.catalogSuccessors(r.ctx, r.game.ID, mod.Mod)
			r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, Status: VerifyStatusCatalogMissing,
				Note:          fmt.Sprintf("no longer in %s's catalog (removed, or republished under a new ID)", r.svc.sourceDisplayName(mod.SourceID)),
				FixableReason: catalogMissingRemedy,
				SourceID:      mod.SourceID,
				Successors:    successors}, VerifyEvent{})
			continue
		}
		if err != nil {
			r.result.Warnings++
			f := VerifyFinding{ModID: mod.ID, ModName: mod.Name, Status: "skipped", Note: fmt.Sprintf("could not check version: %v", err)}
			f.FixableReason = sourceWaitReason(err) // #671: "" unless the source is rate limiting lmm or held off
			if errors.Is(err, domain.ErrAuthRequired) {
				f.AuthSource = mod.SourceID
				f.FixableReason = r.svc.sourceDisplayName(mod.SourceID) + " needs an API key"
				// A refusal despite a key means that key is expired,
				// revoked or mistyped, not missing.
				if src, srcErr := r.svc.GetSource(mod.SourceID); srcErr == nil && r.svc.sourceHasCredential(r.ctx, src, mod.SourceID) {
					f.FixableReason = r.svc.sourceDisplayName(mod.SourceID) + " rejected its API key"
				}
			}
			r.finding(f, VerifyEvent{})
			continue
		}

		var matched []*domain.DownloadableFile
		for _, id := range mod.FileIDs {
			for j := range sourceFiles {
				if sourceFiles[j].ID == id {
					matched = append(matched, &sourceFiles[j])
					break
				}
			}
		}

		if len(matched) == 0 {
			r.svc.recordVersion(r.ctx, r.game, *mod, false, started)
			r.result.Warnings++
			r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, Status: "version_unverifiable",
				FixableReason: "there is nothing to check the recorded version against"}, VerifyEvent{})
			continue
		}

		// When every matched file reports an empty Version (custom sources
		// whose mappings carry no per-file versions), the fallback inside
		// EffectiveInstalledVersion returns mod.Version and this comparison
		// passes vacuously - a deliberate quiet OK, not a missed
		// VERSION UNVERIFIABLE: install-time stamping applies the same
		// fallback, so a per-file version mis-stamp cannot exist for
		// versionless sources.
		effective := domain.EffectiveInstalledVersion(mod.Version, matched)
		// #672: confirmed (or no longer) - recorded for the next pass.
		r.svc.recordVersion(r.ctx, r.game, *mod, effective == mod.Version, started)
		if effective != mod.Version {
			recorded := mod.Version
			r.result.Issues++
			// The repair re-links a symlink deployment into the renamed
			// cache entry - a deploy, so the adapter has its say.
			repairs := versionMismatchRepairs(mod, ref)
			fixable, reason := r.deployRowFixability(repairs, versionMismatchRefusal(mod, ref), r.opts.Fix && repairs, false)
			r.finding(VerifyFinding{
				ModID: mod.ID, ModName: mod.Name, Status: "version_mismatch",
				Recorded: recorded, Effective: effective,
				Fixable:       fixable,
				FixableReason: reason,
			}, VerifyEvent{Recorded: recorded, Effective: effective})
			if r.opts.Fix && mod.SourceID != domain.SourceLocal {
				// #97 (Task 8): a locked ref's Version is the lock's
				// TARGET, not a repairable mistake - rewriting it here
				// would silently move what the lock means instead of
				// fixing anything. The mismatch stays reported/counted
				// above (verify stays honest about state); only the
				// repair itself is refused.
				if ref != nil && ref.Locked {
					// #142 round 5: name the source/profile in both remedies -
					// same "copy-paste acts on the wrong target" fix already
					// applied to the core gates (internal/core/update.go's
					// LockedRefRefusalError) and the sibling-repair warning
					// below - a bare 'lmm mod lock <id> <version>' would
					// resolve against the active profile/an ambiguous source
					// if this mod's lock lives elsewhere.
					// #311 (review I1): the sixth site the issue's own
					// comment names. It was hand-worded and had drifted
					// from the canonical sentence in three ways the
					// unification exists to prevent (an em-dash, an
					// interposed clause, a trailing full stop). It is
					// LockedRefRefusalError's KIND - this gate refuses
					// because the RECORD differs from what the lock names,
					// so moving the lock genuinely unblocks it - and
					// lockedRefRefusalMessage is that constructor's
					// sentence half, i.e. the same builder without an
					// ErrModLocked prefix to trim back off.
					refusal := "--fix skipped: " + lockedRefRefusalMessage(mod.Mod, r.profile, ref)
					r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: refusal})
					// The Note field already exists on this contract
					// (repair-failure/rename-blocked detail) - this is an
					// additive use of it, not a new field. Kept short
					// ("locked") rather than the full refusal sentence
					// since a --json caller mainly needs the
					// machine-checkable reason; the sentence itself is the
					// text-mode surface. Status stays version_mismatch -
					// the repair was refused, not performed.
					r.resolveLast("version_mismatch", "locked")
					continue
				}
				// #413: the repair renames the cache entry and then re-links
				// the deployment into it, so on a refused game none of it
				// runs - half of it would leave every link dangling. The row
				// already names the refusal (deployRepairable); resolveLast
				// keeps that reason, as it does the lock's.
				if err := r.refuseDeploy(); err != nil {
					r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "--fix skipped: " + deployRefusedReason(err)})
					r.resolveLast("version_mismatch", "adapter refused")
					continue
				}
				note, siblingFailures, repairErr := r.repairModVersion(r.ctx, mod, effective)
				// Sibling failures are warnings regardless of how the
				// PRIMARY row's own repair turned out - a failed sibling
				// repair is real, surfaced work left undone, and the
				// warnings counter must reflect it either way, not just
				// when the primary repair also happened to succeed.
				r.result.Warnings += siblingFailures
				if repairErr != nil {
					// The PRIMARY row keeps reporting version_mismatch
					// (status/issues stay as already recorded above), but
					// the repair may have PARTIALLY succeeded: a step-4
					// re-link failure surfaces here after the cache
					// rename and the DB/profile version correction have
					// already landed and are not rolled back (see
					// repairModVersion's doc). The failure reason itself
					// (audit Finding 7) and note can still carry a
					// successful SIBLING repair - see repairModVersion's
					// doc comment - and dropping either here would make
					// them invisible to a --json caller even though they
					// genuinely happened.
					r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Repair failed: %v", repairErr)})
					repairNote := "repair failed: " + repairErr.Error()
					if note != "" {
						repairNote += "; " + note
					}
					r.resolveLast("version_mismatch", repairNote)
				} else {
					r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: fmt.Sprintf("Repaired: %s → %s", recorded, effective), Fixed: true})
					if note != "" {
						r.emitEv(VerifyEvent{Kind: VerifyEvRepairDetail, Detail: "Note: " + note})
					}
					r.resolveLast("ok", note)
					r.result.Findings[len(r.result.Findings)-1].Repair = fmt.Sprintf("Repaired: %s → %s", recorded, effective)
					r.result.Issues--
				}
			}
			continue
		}

		// Recorded version matches what the source reports - OK, but not
		// reported as its own row (same quiet-ok convention as the file
		// loop) - UNLESS the mod is locked and the DB version hasn't yet
		// converged to the lock's target (ref.Version): that's expected
		// drift pending a `profile apply`, not corruption, so it gets its
		// own informational note instead of pure silence. Never counted in
		// issues or warnings - it isn't a problem.
		if ref != nil && ref.Locked && ref.Version != mod.Version {
			convergenceNote := fmt.Sprintf("lock pending convergence (installed v%s, locked v%s)", mod.Version, ref.Version)
			r.finding(VerifyFinding{ModID: mod.ID, ModName: mod.Name, Status: "ok", Note: convergenceNote}, VerifyEvent{})
		}
		r.result.Checked++
	}

	// The LAST mod's own iteration (its repair included) can cancel without
	// ever reaching the head-of-loop check above - without this, that
	// cancellation would render as an ordinary "repair failed: context
	// canceled" finding and versionPass would still return nil (task 18
	// re-review round 2, NEW-3).
	if err := r.ctx.Err(); err != nil {
		return err
	}
	return nil
}

// sourceWaitReason says, in a line, why lmm could not ask the source for
// now and when it will again (#671), or "" when err is neither: a rate
// limit the retries could not outlast, or a hold lmm has in force for the
// source. A hold is worded as lmm's own decision, because it may be a
// throttle's wait, a spent quota or lmm's breaker after repeated server
// failures - an outage is no rate limit. The finding's Note keeps the
// whole error; this is what a frontend shows beside "could not check
// version" instead of "source unreachable".
func sourceWaitReason(err error) string {
	var status *httpclient.StatusError
	if errors.As(err, &status) && status.RateLimited() {
		if status.RetryIn > 0 {
			return fmt.Sprintf("%s rate limit: try again in %s", status.Service, status.RetryIn.Round(time.Second))
		}
		return fmt.Sprintf("%s rate limit: try again later", status.Service)
	}
	var later *source.RetryLaterError
	if errors.As(err, &later) {
		at := later.Until.Local().Format("15:04:05")
		if time.Until(later.Until) >= 12*time.Hour {
			at = later.Until.Local().Format("2006-01-02 15:04:05")
		}
		return fmt.Sprintf("lmm is not asking %s again until %s", later.Source, at)
	}
	return ""
}

// versionCheckable reports whether the version pass has anything to check
// mod's recorded version against. Local imports and mods adopted in place
// (#516) have no source to query, and a mod with no recorded file IDs
// predates even the buggy stamping this check exists to catch. #269: an
// external mod has no source file list to check a recorded version against
// - and no lmm-owned cache entry a repair could act on. Its own check is
// externalPresencePass.
func versionCheckable(mod domain.InstalledMod) bool {
	return mod.SourceID != domain.SourceLocal && !mod.AdoptedInPlace && !mod.External && len(mod.FileIDs) > 0
}

// collectionLockedRef reports whether ref is locked on its collection's
// behalf (#671): such a mod is the collection's - its files pinned, with
// the hashes the checksum walk checks, and moved only by a collection sync
// - so the version pass does not ask its source, as #667 never asks the
// update check. On a large collection these requests were the burst
// NexusMods throttled.
func collectionLockedRef(ref *domain.ModReference) bool {
	return ref != nil && ref.Locked && ref.FromCollection
}

// versionAskable reports whether the version pass would ask mod's source
// about it: the filter names it, it is checkable, and its collection does
// not lock it. The record is consulted for exactly these mods (#672
// review), so a mod the pass skips anyway costs no request.
func (r *verifyRun) versionAskable(mod domain.InstalledMod, prof *domain.Profile) bool {
	if r.opts.ModFilter != "" && mod.ID != r.opts.ModFilter {
		return false
	}
	return versionCheckable(mod) && !collectionLockedRef(prof.FindRef(mod.SourceID, mod.ID))
}

// withoutManagedElsewhere is files less the ones of a mod managed by
// another program (#684).
func withoutManagedElsewhere(files []DeployedFile, installed []domain.InstalledMod) []DeployedFile {
	managed := make(map[string]bool)
	for _, m := range installed {
		if m.ManagedElsewhere {
			managed[domain.ModKey(m.SourceID, m.ID)] = true
		}
	}
	if len(managed) == 0 {
		return files
	}
	return slices.DeleteFunc(slices.Clone(files), func(f DeployedFile) bool {
		return managed[domain.ModKey(f.SourceID, f.ModID)]
	})
}

// managedPresence is externalPresencePass's row for a mod managed by
// another program (#684): the mod is present when any of the files lmm
// knows for it (managedElsewhereKnownPaths) is in the game - not merely
// the folder they start with, which can outlive the mod or be one every
// mod shares (#684 review) - and not all of them: an updater removes the
// files a new version no longer ships. Nothing about their content is
// checked, and no row says a file was replaced: the other program
// replaces them by design. A missing mod
// has no --fix; the other program is where it is put back.
func (r *verifyRun) managedPresence(mod *domain.InstalledMod) error {
	r.result.ManagedElsewhere++
	label := mod.ManagedByLabel()
	row := VerifyFinding{ModID: mod.ID, ModName: mod.Name, SourceID: mod.SourceID, External: true, ManagedElsewhere: true, ManagedBy: label}
	known, err := r.svc.managedElsewhereKnownPaths(r.ctx, r.game, mod)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		r.result.Warnings++
		row.Status = "skipped"
		row.Note = fmt.Sprintf("managed by %s - could not read where its files are: %v", label, err)
		r.finding(row, VerifyEvent{})
		return nil
	}
	if len(known) == 0 {
		row.Status = "ok"
		row.Note = fmt.Sprintf("managed by %s - lmm knows none of its files, so it cannot check they are there", label)
		r.finding(row, VerifyEvent{})
		return nil
	}
	for _, p := range known {
		if _, err := os.Lstat(deployTarget(r.game, p)); err == nil {
			row.Status = "ok"
			row.Note = fmt.Sprintf("managed by %s - present; %s keeps its files, so lmm checks only that they are there", label, label)
			r.finding(row, VerifyEvent{})
			return nil
		}
	}
	r.result.Issues++
	row.Status = "external_missing"
	row.Note = fmt.Sprintf("managed by %s, and none of its files are in the game directory - %s may have removed it", label, label)
	row.FixableReason = fmt.Sprintf("lmm does not manage this mod's files, so there is nothing for --fix to put back - reinstall it with %s, or uninstall it from lmm", label)
	r.finding(row, VerifyEvent{})
	return nil
}
