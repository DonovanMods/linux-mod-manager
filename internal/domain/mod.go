package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SourceLocal is the source ID for mods imported from local files
const SourceLocal = "local"

// SourceMerged is the source ID for the synthetic, profile-scoped "mod"
// that tracks a game's merged compiled pak (#197 - Icarus's cross-mod
// table merge). Follows the SourceLocal precedent: a reserved sentinel
// string, not a real ModSource registration.
const SourceMerged = "lmm-merged"

// SourceCollection is the source ID of a bundled collection item (#623):
// an author's own files carried inside a `.lmmc` container's files/<item>/
// tree, rather than fetched from a mod source. Like SourceMerged it is a
// reserved sentinel, not a registered source a user configures: core
// serves it from the containers it keeps (docs/collection-format.md,
// "Bundled files"). A mod of this source has the id
// "<collection id>.<item>" and its version is its files' digest.
const SourceCollection = "lmm-collection"

// IsReservedSourceID reports whether id is one of lmm's own source ids -
// SourceLocal, SourceMerged, SourceCollection - which name no source a user
// configures: a game's sources, a custom source definition and a login
// refuse them (#623 review B2).
func IsReservedSourceID(id string) bool {
	switch id {
	case SourceLocal, SourceMerged, SourceCollection:
		return true
	}
	return false
}

// UpdatePolicy determines how a mod handles updates
type UpdatePolicy int

// UpdateNotify, UpdateAuto, and UpdatePinned are UpdatePolicy's three
// values: notify is the default (an available update is reported but
// requires explicit `lmm update`), auto applies an update as soon as
// CheckGameUpdates finds one, pinned refuses every update (distinct from a
// lock - see ModReference.Locked - which pins to a specific version rather
// than refusing all update checks).
const (
	UpdateNotify UpdatePolicy = iota // Default: show available, require approval
	UpdateAuto                       // Automatically apply updates
	UpdatePinned                     // Never update
)

// String returns the policy's wire/config name ("notify", "auto", or
// "pinned"; "notify" also for an out-of-range value).
func (p UpdatePolicy) String() string {
	switch p {
	case UpdateAuto:
		return "auto"
	case UpdatePinned:
		return "pinned"
	default:
		return "notify"
	}
}

// MarshalText implements encoding.TextMarshaler.
//
// NOTE: yaml.v3 also honours TextMarshaler — a struct that yaml-marshals this
// type will now emit the name, not the int. The storage/config DTOs use
// plain strings; keep it that way.
//
// Out-of-range values marshal as the default name ("notify"), not an error —
// this is String()'s pre-existing behaviour, preserved on purpose (unlike
// LinkMethod/VerifyTier, which reject).
func (p UpdatePolicy) MarshalText() ([]byte, error) { return []byte(p.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (p *UpdatePolicy) UnmarshalText(b []byte) error {
	switch string(b) {
	case "notify":
		*p = UpdateNotify
	case "auto":
		*p = UpdateAuto
	case "pinned":
		*p = UpdatePinned
	default:
		return fmt.Errorf("unknown update policy %q", b)
	}
	return nil
}

// ModFile represents a single file within a mod archive (after extraction)
type ModFile struct {
	Path     string `json:"path"` // Relative path within mod archive
	Size     int64  `json:"size"`
	Checksum string `json:"checksum"` // SHA256
}

// DownloadableFile represents a file available for download from a mod source
type DownloadableFile struct {
	ID          string `json:"id"`                    // Source-specific file ID
	Name        string `json:"name"`                  // Display name
	FileName    string `json:"file_name"`             // Actual filename (e.g., "mod-1.0.zip")
	Version     string `json:"version"`               // File version
	Size        int64  `json:"size"`                  // Size in bytes
	IsPrimary   bool   `json:"is_primary"`            // Whether this is the primary/main file
	Category    string `json:"category,omitempty"`    // Category: "MAIN", "OPTIONAL", "UPDATE", etc.
	Description string `json:"description,omitempty"` // File description
	SHA256      string `json:"sha256,omitempty"`      // Expected SHA-256 of the download (hex); empty = source declares no checksum
	// MD5 and SHA1 are the other checksums a source may declare for the
	// file (lowercase hex; CurseForge's hashes), empty when it declares
	// none (#680). They identify an archive in hand among files that share
	// its name; a download is verified against SHA256 alone.
	MD5  string `json:"md5,omitempty"`
	SHA1 string `json:"sha1,omitempty"`
	// UploadedAt is when the source published this file (or, for a source
	// whose "files" are versions, that version), for the install picker's
	// date column (#433). Zero when the source reports none; omitzero, so
	// such a file's document is unchanged.
	UploadedAt time.Time `json:"uploaded_at,omitzero"`
}

// EffectiveInstalledVersion resolves the version string that describes what
// the selected files actually are: a main file's Version, the primary one's
// first, else the primary selected file's Version when it carries one, else
// the first selected file with a non-empty Version, else modVersion (the
// mod-level version). Install-recording flows stamp this onto the mod
// before downloading so the DB row, the profile ModReference, and the cache
// directory key all describe the bytes on disk (issue #94) instead of the
// mod-level latest.
//
// A main file names the version first (#662): an optional, update or
// miscellaneous file (IsSecondaryFileCategory) may carry its own version
// beside any main file - a 1.2 patch for a 4.3 main file - and the mod is
// still at 4.3, whichever of the two its source lists first.
func EffectiveInstalledVersion(modVersion string, selected []*DownloadableFile) string {
	if v := firstFileVersion(selected, true); v != "" {
		return v
	}
	if v := firstFileVersion(selected, false); v != "" {
		return v
	}
	return modVersion
}

// firstFileVersion is the version of the primary selected file that carries
// one, else of the first that does - among the main files only when
// mainOnly.
func firstFileVersion(selected []*DownloadableFile, mainOnly bool) string {
	fits := func(f *DownloadableFile) bool {
		return f != nil && f.Version != "" && (!mainOnly || !IsSecondaryFileCategory(f.Category))
	}
	for _, f := range selected {
		if fits(f) && f.IsPrimary {
			return f.Version
		}
	}
	for _, f := range selected {
		if fits(f) {
			return f.Version
		}
	}
	return ""
}

// IsSecondaryFileCategory reports whether a source's file category names a
// file that goes beside a main one - OPTIONAL, UPDATE or MISCELLANEOUS, in
// any case - rather than a main file (#662). Every other category counts as
// main: an empty one (a source that does not classify its files), one lmm
// does not know, and the archived ones (ARCHIVED, OLD_VERSION, DELETED),
// where a source moves a file of any role, so an old main file there is
// still a main file.
func IsSecondaryFileCategory(category string) bool {
	switch strings.ToUpper(category) {
	case "OPTIONAL", "UPDATE", "MISCELLANEOUS":
		return true
	}
	return false
}

// ModReference is a pointer to a mod (used in profiles, dependencies)
type ModReference struct {
	SourceID string   `yaml:"source_id" json:"source_id"`                   // "nexusmods", "curseforge", etc.
	ModID    string   `yaml:"mod_id" json:"mod_id"`                         // Source-specific identifier
	Version  string   `yaml:"version" json:"version,omitempty"`             // The installed-version record (#94/#96): always stamped by installs, moved by updates, converged to by deploy. When Locked, also the lock's target.
	FileIDs  []string `yaml:"file_ids,omitempty" json:"file_ids,omitempty"` // Source-specific file IDs that were installed
	Locked   bool     `yaml:"locked,omitempty" json:"locked,omitempty"`     // #97 lock marker: lmm update refuses this mod; Version is the lock's target. Set/cleared only by lock/unlock; survives UpsertMod (in-place update) and export/import.

	// Disabled is the #431 per-profile "listed here, but switched off"
	// marker: the profile document is the desired state a converge run
	// restores, so the intent has to live HERE and not only in the
	// installed_mods row, which every profile switch overwrote and no
	// export ever carried. Set/cleared only by DisableMod/EnableMod, the
	// same rule Locked follows; UpsertMod preserves it, so an
	// install/update/converge write can never silently switch a mod back on.
	//
	// ABSENT MEANS ENABLED. That is the invariant every profile file
	// written before this field existed already satisfies, and it is why
	// this is a plain bool named for the OFF state rather than the
	// `Enabled *bool` the field could also have been: a value type keeps
	// ModReference copyable and comparable (it is passed by value
	// everywhere, and a *bool shared between two copies is an aliasing bug
	// waiting to happen), the zero value already means "enabled" with no
	// nil-check at any read site, and `omitempty` then guarantees that a
	// profile file or an export produced before this change stays
	// byte-identical - nothing is written until someone actually disables
	// a mod, and nothing rewrites a hand-edited file to add the key.
	//
	// The two tags are deliberately different words for the same intent.
	// yaml.v3's `omitempty` drops a false bool; encoding/json/v2's does
	// NOT (it omits only empty strings, objects, arrays and null - which
	// is why Locked, tagged omitempty, still marshals as "locked": false
	// in every recorded golden). `omitzero` is json/v2's spelling of the
	// rule this field needs, the same one External already uses, and it is
	// what keeps every `--json` document that carries a ModReference
	// byte-identical until a mod is actually disabled.
	Disabled bool `yaml:"disabled,omitempty" json:"disabled,omitzero"`

	// Category is the user's category for the mod in this profile (#592),
	// which overrides the source's own (Mod.CategoryName) wherever the mod
	// list is grouped. One per mod. It follows Disabled's rules exactly: it
	// is user intent, so it lives in the profile document and travels with
	// export/import/duplicate/copy; it is set and cleared only by
	// Service.SetModCategory, and UpsertMod preserves it, so no
	// install/update/converge write can drop it. ABSENT MEANS NONE, and
	// both tags omit the empty string, so every profile file and document
	// written before the field existed is byte-identical.
	Category string `yaml:"category,omitempty" json:"category,omitempty"`

	// Fomod is the mod's recorded FOMOD installer choices (#614), user
	// intent like Disabled and Category: it lives in the profile document
	// and travels with export/import/duplicate/copy. The zero value means
	// none are recorded, and both encodings omit it (FomodChoices.IsZero),
	// so every profile file and document written before the field existed is
	// byte-identical. An older lmm drops the key when it rewrites the file.
	Fomod FomodChoices `yaml:"fomod,omitempty" json:"fomod,omitzero"`

	// FomodFiles is the mod's recorded FOMOD choices PER FILE (#634), keyed
	// by file id: the form a mod whose pinned files each carry their own
	// installer records instead of Fomod (a mod with one installer keeps
	// Fomod, written exactly as before). Profile state like Fomod, and
	// omitted when empty, so every document without it is byte-identical.
	// An older lmm ignores the key: it reads the mod as having no recorded
	// choices, and a collection document that carries it requires the
	// fomod_multi_file feature, which an older lmm refuses.
	FomodFiles FomodFiles `yaml:"fomod_files,omitempty" json:"fomod_files,omitempty"`

	// FomodOrder is the order a FomodFiles mod's files layer in its one
	// cache entry, as file ids (#634): a later file's tree wins a path an
	// earlier one also writes. Only an order something chose is recorded -
	// a NexusMods collection's before/after rules between the mod's own
	// files - and the files it does not name follow it by file id; absent,
	// every file layers by file id. Part of the tree, so of its variant.
	// Omitted when empty, and never written without FomodFiles.
	FomodOrder []string `yaml:"fomod_order,omitempty" json:"fomod_order,omitempty"`

	// FileList is the mod's exact file lists (#610, a NexusMods
	// collection's replicate-mode `hashes`), keyed by file id: installing a
	// file with one extracts only the listed paths and checks each one's
	// md5. Patches is the mod's binary patches (#610), keyed by file id:
	// each is applied to its file when the file's CRC32 is the recorded
	// baseline, and refuses the install when it is not. Both change the
	// tree a file installs to, so both are inputs of its cache variant.
	// Profile state like Fomod: they travel with export/import/duplicate/
	// copy, and both encodings omit them when empty, so every document
	// without them is byte-identical. An older lmm ignores the keys; a
	// collection document that carries them requires file_list or patches,
	// which an older lmm refuses.
	FileList FileLists   `yaml:"file_list,omitempty" json:"file_list,omitempty"`
	Patches  FilePatches `yaml:"patches,omitempty" json:"patches,omitempty"`

	// ModType is the mod's STATED type (#607): where the game deploys the
	// whole mod, as a NexusMods collection records it (Vortex's
	// details.type - "dinput" for a script extender, deployed to the game's
	// install folder rather than its mod_path). The game's adapter maps it
	// to a deploy root (adapter.RootForModType); a type the adapter does not
	// know refuses the deploy rather than putting the files where they do
	// nothing. Profile state, like Fomod: it travels with export/import/
	// duplicate/copy, and the installed row keeps a copy (Mod.ModType) for
	// the deploy to read. Empty - the game's default, per-file routing - for
	// every mod but a collection's typed ones, and both encodings omit it,
	// so every document written before the field existed is byte-identical.
	ModType string `yaml:"mod_type,omitempty" json:"mod_type,omitempty"`

	// FromCollection marks an entry the profile's collection brought in
	// (#613, design §1 "Per-file pinning and locks"): a collection update
	// moves such an entry to the new revision's pin, locked or not, through
	// a sync-only bypass of the lock (the lock is the collection's). A user
	// who locks, unlocks or otherwise edits the entry by hand clears it,
	// and the entry is theirs from then on: an update that changes it is a
	// conflict the user's version wins by default. It is this machine's
	// record, like the import address: the profile file carries it
	// (`from_collection: true`, config.ModReferenceConfig), an export or a
	// collection document never does (yaml "-"), and a collection import
	// sets it itself. omitzero in JSON, so every document for an entry
	// without it is byte-identical.
	FromCollection bool `yaml:"-" json:"from_collection,omitzero"`

	// SubstitutedFor records that the collection pinned a file its source
	// no longer offered, and the import installed the mod's current file
	// instead (#657): the pin it stands in for. A collection update then
	// knows the entry is not the user's edit - a new revision pinning the
	// same gone file leaves it as it is, and one pinning another file is
	// offered as the collection's change. This machine's record, like
	// FromCollection: the profile file carries it, no export or document
	// does (yaml "-"), and a user who takes the entry over clears both.
	// nil for every other entry, and omitted.
	SubstitutedFor *CollectionPin `yaml:"-" json:"substituted_for,omitempty"`

	// Todo records why a collection item is not installed and what
	// resolves it (#660): the import installs every item it can and leaves
	// each one it could not in the profile, in its place, with this
	// record. This machine's record, like SubstitutedFor: the profile file
	// carries it (`todo:`), no export or document does (yaml "-"), and a
	// successful install of the item clears it. nil for every other entry,
	// and omitted.
	Todo *CollectionTodo `yaml:"-" json:"todo,omitempty"`

	// PendingInstall records that a profile import saved the entry without
	// installing it (#687): `profile import --no-install`, a manual
	// download, an install that failed. The entry is meant to be there with
	// no install under the profile - `lmm profile apply` installs it - so
	// verify does not report it as listed but not installed. This
	// machine's record, like Todo: the profile file carries it
	// (`pending_install: true`), no export or document does (yaml "-"),
	// and any install of the mod under the profile clears it. omitzero.
	PendingInstall bool `yaml:"-" json:"pending_install,omitzero"`

	// External and UpdatedAt are DISPLAY facts a plan document carries so a
	// renderer never has to print Version raw (#365, part of #269).
	//
	// A Steam Workshop item's Version is Steam's 19-digit content id - its
	// version IDENTITY, and not a version anybody can read - so no
	// human-facing surface may print it (issue 269's approval note). The
	// listing documents solved that with domain.InstalledMod.External plus
	// the mod's UpdatedAt; the PLAN documents (core.ProfileSyncPlan,
	// core.ImportPlan, core.SwitchPlan.ToInstall, ...) are bare
	// ModReferences, which carried neither, so their renderers had no way to
	// tell an external ref from a managed one and printed the content id.
	//
	// They are marked `yaml:"-"`: a profile FILE records what to install,
	// not how to draw it, so an export is byte-identical to every export
	// made before this and an import fills them in from the world it is
	// being imported into. In JSON they are omitzero, so every document that
	// does not carry one is byte-identical too. Core stamps them (see
	// Service.stampRefDisplay); nothing else may - a ref a caller built by
	// hand simply renders as it always did.
	External  bool      `yaml:"-" json:"external,omitzero"`
	UpdatedAt time.Time `yaml:"-" json:"updated_at,omitzero"`
	// DisplayVersion is Mod.DisplayVersion for the ref (#458): set when
	// Version is a Workshop content id, whether lmm tracks the item or
	// downloaded it itself.
	DisplayVersion string `yaml:"-" json:"display_version,omitempty"`
}

// Mod represents a mod from any source
type Mod struct {
	ID       string `json:"id"`
	SourceID string `json:"source_id"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Author   string `json:"author"`
	// AuthorName is Author as a person reads it, where the source's author
	// field is an opaque id (#420: a Steam Workshop creator's steamid64
	// resolves to its persona name). Empty when Author is already a name
	// or no name resolved - a surface shows AuthorName when set and Author
	// otherwise. Never stored.
	AuthorName  string `json:"author_name,omitempty"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
	GameID      string `json:"game_id"`
	Category    string `json:"category"`
	// CategoryName is the source's category for the mod as a person reads
	// it (#592): CurseForge's primary category name, NexusMods' category_id
	// resolved through the game's category list. Category keeps its
	// historical meaning (the source's own id for it, numeric for both), so
	// every document that already carried it reads the same. Empty when
	// the source has no category or no name resolved. Unlike AuthorName it
	// IS stored (installed_mods.category_name), so a mod list can group by
	// it with no network read.
	CategoryName string         `json:"category_name,omitempty"`
	Downloads    int64          `json:"downloads"`
	Endorsements *int64         `json:"endorsements,omitempty"`
	PictureURL   string         `json:"picture_url"` // Main image URL (e.g. NexusMods picture_url)
	SourceURL    string         `json:"source_url"`  // Web page URL (e.g. CurseForge mod page)
	Files        []ModFile      `json:"files"`
	Dependencies []ModReference `json:"dependencies"`
	UpdatedAt    time.Time      `json:"updated_at,omitzero"`
	// DisplayVersion is what a surface shows in a version's place when
	// Version is not a version a person reads (#458): a Steam Workshop
	// item's Version is Steam's content id whether lmm tracks the item
	// (Tier 1) or downloaded it itself (Tier 3), and the item is shown by
	// its revision date, YYYY-MM-DD - or "-" when lmm has no date for it.
	// Empty for every other mod, whose Version is its display. Core stamps
	// it on the documents it returns; it is never stored.
	DisplayVersion string `json:"display_version,omitempty"`
	// ManualOnly reports that the source will not serve this mod's files
	// through its API: they can only be downloaded by hand from its page
	// and installed with "Update from file" (#543). A source sets it from
	// its own classification when it has one (CurseForge's
	// allowModDistribution: false); core sets it on an installed row once
	// the source has refused a download of the mod (source.ErrManualDownload)
	// or classified it so, and clears it when the source serves one. Not a
	// column of the row - core stamps it from its own record of the fact,
	// which outlives the row so an install the source refused carries it to
	// the from-file install that follows. omitzero, so every document for a
	// mod its source serves is byte-identical to what it was before.
	ManualOnly bool `json:"manual_only,omitzero"`
	// Distributable is the source's own explicit word on whether it serves
	// this mod's files through its API (#627): non-nil only when the source
	// said so either way (CurseForge's allowModDistribution, set only when
	// the response carries the field). ManualOnly cannot carry it, because
	// its false means both "the source serves it" and "the source said
	// nothing". Core clears its manual-only record of a mod on an explicit
	// true, and on nothing else: nil leaves the record as it is. Not on the
	// wire - it is the source's report to core, not something a frontend
	// shows (ManualOnly is).
	Distributable *bool `json:"-"`
	// Variant names which tree of Version's files this is, when the tree
	// depends on more than the source file (#614: FOMOD installer choices,
	// later an exact file list or applied patches). It is the cache key's
	// Variant and the installed_mods.variant column, and it is NEVER part
	// of Version: update checks, locks and version comparisons see the
	// source's version only. Empty - the plain tree - for every mod whose
	// files are just the source's. Not on the wire: it is a cache detail,
	// not something a frontend shows or sends.
	Variant string `json:"-"`
	// ModType is the installed row's copy of its reference's stated mod type
	// (ModReference.ModType, #607): the installed_mods.mod_type column, which
	// every deploy of the row routes by. Not on the wire.
	ModType string `json:"-"`
}

// InstalledMod tracks a mod installed in a profile
type InstalledMod struct {
	Mod
	ProfileName  string       `json:"profile_name"`
	UpdatePolicy UpdatePolicy `json:"update_policy"`
	InstalledAt  time.Time    `json:"installed_at"`
	// LastUpdatedAt is when lmm last changed this row's installed version
	// (#596): stamped at insert, so it starts equal to InstalledAt, and moved
	// by every write that changes Version - an update, a rollback, an update
	// from file, a relink to another version, Steam updating a Workshop item
	// it owns. InstalledAt never moves after the insert. Not UpdatedAt,
	// which is when the SOURCE published the installed version.
	LastUpdatedAt   time.Time `json:"last_updated_at,omitzero"`
	Enabled         bool      `json:"enabled"`                     // User intent: wants this mod active
	Deployed        bool      `json:"deployed"`                    // Current state: files are in game directory
	PreviousVersion string    `json:"previous_version,omitempty"`  // Version before last update (for rollback)
	PreviousFileIDs []string  `json:"previous_file_ids,omitempty"` // File IDs before last update (for rollback)
	// PreviousVariant is the Variant of PreviousVersion's tree (#614), so a
	// rollback restores the right cache entry. Moves with PreviousVersion;
	// not on the wire, like Variant.
	PreviousVariant string `json:"-"`
	// PreviousFomod is the FOMOD installer choices PreviousVersion was
	// installed with (#614), restored to the profile by a rollback. Not on
	// the wire.
	PreviousFomod FomodChoices `json:"-"`
	// PreviousFomodFiles is PreviousFomod's per-file form (#634), for a
	// mod whose previous version was installed with several installers.
	// Not on the wire.
	PreviousFomodFiles FomodFiles `json:"-"`
	// PreviousFomodOrder is PreviousFomodFiles' layer-order hint (#634).
	// Not on the wire.
	PreviousFomodOrder []string   `json:"-"`
	LinkMethod         LinkMethod `json:"link_method"`        // How the mod was deployed (symlink, hardlink, copy)
	FileIDs            []string   `json:"file_ids,omitempty"` // Source-specific file IDs that were downloaded
	// AdoptedInPlace marks a mod `lmm import` scan mode adopted where it
	// sat in the game directory (#516): lmm never downloaded it, so on a
	// game not in copy mode it has no cache entry, and verify neither calls
	// that entry missing nor checks its version against the source. It is
	// not "the source will not serve this file" - that is Mod.ManualOnly
	// (#543).
	//
	// The wire name and the installed_mods column both keep the historical
	// name manual_download, so every --json document and /api/v1 reader
	// sees what it did before the Go rename, and an older lmm can still
	// read the database.
	AdoptedInPlace bool `json:"manual_download"`

	ConvertPaks bool `json:"convert_paks"` // #221: pak-to-exmod conversion enabled (default true; only meaningful for DeployCompile games)

	// External marks a mod lmm TRACKS but never deploys: another agent
	// (today, the Steam client for a Workshop item) owns its files where
	// they sit, and the game loads them from there. lmm never links,
	// copies, downloads, moves or removes an external mod's content
	// (#269).
	//
	// Enabled keeps its meaning (user intent). Deployed is set true at
	// adopt and no flow ever mutates it on an external mod - the field
	// means "its files are where the game reads them", which for a
	// Workshop item is true the moment Steam finished downloading it; any
	// other choice makes `lmm status` report a permanent, un-actionable
	// "not deployed" backlog.
	//
	// omitzero, so every document for an ordinary managed mod is
	// byte-identical to what it was before this field existed.
	External bool `json:"external,omitzero"`
	// ExternalPath is the absolute directory that agent owns. Only
	// meaningful when External; recorded at adopt time so no flow needs to
	// re-scan Steam's libraries just to report where a mod lives.
	ExternalPath string `json:"external_path,omitempty"`
	// ManagedElsewhere marks a mod the user handed to another program
	// (#684): something other than lmm - an addon's own updater, a game
	// launcher, a self-updating tool - installs and updates its files, so
	// lmm tracks and shows the mod and leaves its files alone. Such a row
	// is External too: External is "lmm does not own these files", and
	// this is the second kind of it, beside the Steam Workshop item a
	// source's own client owns (SourceExternal). Unlike that kind it is
	// per profile, applies to a mod from any source, can be turned off,
	// and still takes part in conflict detection. omitzero.
	ManagedElsewhere bool `json:"managed_elsewhere,omitzero"`
	// ManagedBy is the user's free-text note naming that program, e.g.
	// "TradeSkillMaster app"; empty when the user named none. Only
	// meaningful when ManagedElsewhere. omitempty.
	ManagedBy string `json:"managed_by,omitempty"`
	// SkippedVersion is the pending update the user chose to skip (#542),
	// without pinning the mod: an update check leaves out any offer that is
	// not newer than it, so the skip lasts until the source publishes
	// something newer. It is local UI state, kept on the installed row like
	// UpdatePolicy and never written to a profile; an applied update clears
	// it. Empty when nothing is skipped.
	SkippedVersion string `json:"skipped_version,omitempty"`
}

// SourceExternal reports whether the mod is external because its source's
// own client owns its files - a Steam Workshop item (#269) - rather than
// because the user handed it to another program (ManagedElsewhere, #684).
// The Steam-specific behaviour (revision tracking, the revision-date
// version display, game-global scope) is this kind's alone.
func (m InstalledMod) SourceExternal() bool { return m.External && !m.ManagedElsewhere }

// ManagedByLabel is how a surface names the program that manages a
// managed-elsewhere mod: the user's note, else "another program".
func (m InstalledMod) ManagedByLabel() string {
	if m.ManagedBy != "" {
		return m.ManagedBy
	}
	return "another program"
}

// Update represents an available update for an installed mod
type Update struct {
	InstalledMod       InstalledMod      `json:"installed_mod"`
	NewVersion         string            `json:"new_version"`
	Changelog          string            `json:"changelog,omitempty"`
	FileIDReplacements map[string]string `json:"file_id_replacements,omitempty"` // Old file ID -> new file ID when a file was superseded (e.g. NexusMods FileUpdates)
	// RecompileNeeded marks a DeployCompile mod whose deployed compile no
	// longer matches the game's live base data.pak (#196, "the Friday
	// problem": a weekly base-pak refresh silently reverts the tables a
	// compiled mod patches, with nothing before #196 to notice). NewVersion
	// equals InstalledMod.Version in this case - the mod itself hasn't
	// changed, only the base pak has - so callers must not treat NewVersion
	// as a real version bump when this is set.
	RecompileNeeded bool `json:"recompile_needed"`
	// RecompileReason qualifies RecompileNeeded with why a recompile/resync
	// is needed (#197 postsmoke UX fix): "base pak updated" when the
	// merged/compiled fingerprint no longer matches current inputs, "not
	// deployed" when the fingerprint still matches but the artifact is
	// missing from the game directory (#197 I5's wedge case). Empty when
	// RecompileNeeded is false.
	RecompileReason string `json:"recompile_reason,omitempty"`
	// Locked/LockedVersion mirror the profile ref's lock state for this
	// entry (#289): stamped once by Service.CheckGameUpdates from a single
	// profile read, so callers (cmd/lmm) never need their own scan of the
	// profile's Mods to find out. LockedVersion is only meaningful (and only
	// ever set) when Locked is true - the profile ref's own Version, which
	// may differ from InstalledMod.Version.
	Locked        bool   `json:"locked,omitempty"`
	LockedVersion string `json:"locked_version,omitempty"`
}

// FomodRecord is the reference's recorded FOMOD choices in either form
// (#634).
func (r ModReference) FomodRecord() FomodRecord {
	return FomodRecord{Choices: r.Fomod, Files: r.FomodFiles, Order: r.FomodOrder}
}

// SetFomodRecord records rec on the reference: the per-file form clears the
// single one and the other way round, so the reference never carries both.
func (r *ModReference) SetFomodRecord(rec FomodRecord) {
	if rec.PerFile() {
		r.Fomod, r.FomodFiles, r.FomodOrder = FomodChoices{}, rec.Files.Clone(), slices.Clone(rec.Order)
		if len(r.FomodOrder) == 0 {
			r.FomodOrder = nil
		}
		return
	}
	r.Fomod, r.FomodFiles, r.FomodOrder = rec.Choices, nil, nil
}

// PreviousFomodRecord is the row's previous FOMOD choices in either form
// (#634).
func (m InstalledMod) PreviousFomodRecord() FomodRecord {
	return FomodRecord{Choices: m.PreviousFomod, Files: m.PreviousFomodFiles, Order: m.PreviousFomodOrder}
}

// ModKey returns a unique lookup key for a mod: "sourceID:modID".
// Use this instead of ad-hoc string concatenation throughout the codebase.
func ModKey(sourceID, modID string) string {
	return sourceID + ":" + modID
}

// CompareVersions compares two version strings.
// Returns: -1 if v1 < v2, 0 if v1 == v2, 1 if v1 > v2.
// Handles common prefixes (v/V) and pre-release suffixes (e.g. "1.0.0-beta").
func CompareVersions(v1, v2 string) int {
	parts1 := parseVersionParts(v1)
	parts2 := parseVersionParts(v2)

	maxLen := max(len(parts1), len(parts2))

	for i := range maxLen {
		var p1, p2 int
		if i < len(parts1) {
			p1 = parts1[i]
		}
		if i < len(parts2) {
			p2 = parts2[i]
		}
		if p1 < p2 {
			return -1
		}
		if p1 > p2 {
			return 1
		}
	}

	return 0
}

// IsNewerVersion returns true if newVersion is newer than currentVersion.
func IsNewerVersion(currentVersion, newVersion string) bool {
	return CompareVersions(currentVersion, newVersion) < 0
}

// parseVersionParts splits a version string into numeric parts.
// Strips v/V prefixes and extracts the leading numeric portion of each dotted segment.
func parseVersionParts(v string) []int {
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")

	parts := strings.Split(v, ".")
	result := make([]int, 0, len(parts))

	for _, part := range parts {
		// Find the end of the leading digit run
		end := 0
		for end < len(part) && part[end] >= '0' && part[end] <= '9' {
			end++
		}

		if end == 0 {
			result = append(result, 0)
		} else {
			n, _ := strconv.Atoi(part[:end])
			result = append(result, n)
		}
	}

	return result
}

// versionPattern matches version-like strings such as 1.2.3, v1.2.3, or
// 1.0.0-beta2. The optional suffix must start with a letter so compound
// strings like "1.20.1-15.3.0" parse as two versions, not one.
var versionPattern = regexp.MustCompile(`[vV]?(\d+\.\d+(?:\.\d+)?(?:\.\d+)?(?:[-+][a-zA-Z][\w.]*)?)`)

// ExtractVersionFromName extracts the last version-like pattern from a file or
// directory name (mod version typically follows the game version in names like
// "jei-1.20.1-15.3.0"). Returns "" when no version is present.
func ExtractVersionFromName(name string) string {
	matches := versionPattern.FindAllStringSubmatch(name, -1)
	if len(matches) > 0 {
		return matches[len(matches)-1][1]
	}
	return ""
}
