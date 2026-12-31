// Package core: this file holds the profile-apply flow -
// PlanProfileApply/ApplyProfileApply and the types they own - lifted out of
// cmd/lmm/profile.go's doProfileApply by v2 Phase 2 Unit J (#290). The CLI
// keeps the prompt and every printed line; the diff, the source resolution
// and the disable/enable/install execution live here.
//
// Deliberately NOT unified with ApplyProfileSwitch (whose install loop is a
// near twin) or with ApplyInstall: the spec's Phase 2 row for this unit says
// to "lift its semantics faithfully first; unifying with ApplyInstall is a
// separate, named decision". What IS shared is the event vocabulary - every
// line doProfileApply prints has the same wording as its doProfileSwitch
// counterpart, so this flow emits the Switch* DeployPhase family rather than
// forking a byte-identical copy of it; Scope.Op (OpProfileApply) is what
// tells the two flows apart on the wire.
package core

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"
)

// ProfileApplyPlan is the pure, displayable diff between a profile and the
// mods installed under it - computed by PlanProfileApply with zero side
// effects, so a caller can render it (or a confirmation prompt) before
// deciding whether to call ApplyProfileApply.
type ProfileApplyPlan struct {
	GameID  string `json:"game_id"`
	Profile string `json:"profile"`

	// ToDisable is every mod installed under Profile whose files must come
	// down: one the profile no longer lists at all, or (#431) one it lists
	// with the document's `disabled:` marker while the row still says
	// enabled or still claims a deployment. Undeploy it, clear its enabled
	// flag and clear its deployed flag.
	ToDisable []domain.InstalledMod `json:"to_disable"`
	// ToEnable is every listed mod that is installed, disabled, NOT marked
	// disabled in the document, and still cached at its installed version:
	// deploy it, and set its enabled and deployed flags (#467). A disabled
	// mod whose cache entry is GONE cannot be deployed, so it lands in
	// ToInstall instead (carrying the DB row's own FileIDs).
	//
	// It also holds a listed mod with no row under Profile that another
	// profile of the game has, at the listed version and fully cached
	// (cachedRowElsewhere): that row, whose ProfileName is the other
	// profile's - how a frontend tells the version picked and whose cache
	// it comes from. The apply deploys it from the cache and gives Profile
	// a row of its own, rather than fetching the mod (#445 audit): Profile's
	// link method, the notify policy and no update history, whatever the
	// other profile's row says (copyRowToProfile, internal/core/row_copy.go).
	ToEnable []domain.InstalledMod `json:"to_enable"`

	// ToInstall is the (re)install list, in the order doProfileApply built
	// it: first the entries the installed-mods pass produced - #96
	// version-drift convergences and cache-miss re-downloads, in
	// orderByProfile order - then the profile's own not-installed mods, in
	// profile order. It is ONE ordered list rather than the task brief's
	// separate to_install/to_reinstall buckets precisely because those two
	// groups interleave: a cache-miss re-download can precede a
	// convergence, and the CLI prints (and executes) the whole sequence as
	// a single "Will install N mod(s)" block. Replaces marks the entries
	// that go through Installer.Replace; ProfileApplyResult counts the two
	// kinds separately.
	ToInstall []ProfileApplyInstall `json:"to_install"`

	// ExternalUnchanged counts the EXTERNAL mods (#269) this converge pass
	// left exactly as they are: lmm deploys none of their files, so there
	// is nothing for it to converge. Non-zero produces one advisory note in
	// the result - see NoteExternalProfileScope. omitzero.
	ExternalUnchanged int `json:"external_unchanged,omitzero"`
	// ManagedElsewhereUnchanged counts the mods managed by another
	// program (#684) it left exactly as they are, apart from
	// ExternalUnchanged (which counts only Steam Workshop items): lmm
	// leaves their files to that program. Non-zero produces one advisory
	// note - see NoteManagedElsewhereProfileScope. omitzero.
	ManagedElsewhereUnchanged int `json:"managed_elsewhere_unchanged,omitzero"`

	// Overrides is every file the apply changes because the profile's
	// overrides differ from what the game directory holds (#631): its
	// overrides on game files placed or updated, a game file an override it
	// no longer sets put back, and #630's overridden copies of the mods the
	// apply leaves in place. Additive; absent when there are none.
	Overrides []OverrideChange `json:"overrides,omitempty"`

	// Handoffs is each shared path a mod the apply turns off or moves to
	// another version passes to the next mod in load order that stays
	// deployed (#633/#638), by its final owner. Additive; absent when
	// there are none.
	Handoffs []HandOff `json:"handoffs,omitempty"`

	// Unresolved is the profile's collection items left to do (#660):
	// the apply leaves them alone - Finish collection resolves them - and
	// warns that the game may not behave as the curator intended. Absent
	// for a profile with none.
	Unresolved *CollectionIncomplete `json:"unresolved,omitempty"`

	// Heals is each ToInstall mod whose stored file ids still mix main
	// files of more than one version (#662): the apply installs one
	// version's main files with every secondary file, and records those
	// ids on the profile's reference. Additive; absent when there are
	// none.
	Heals []StoredFilesHeal `json:"heals,omitempty"`

	// CuratorMixed is each ToInstall mod of the profile's collection whose
	// curator's files mix main files of more than one version (#662):
	// installed exactly as the collection names them. Additive; absent
	// when there are none.
	CuratorMixed []CuratorMixedFiles `json:"curator_mixed,omitempty"`

	// ReplacedFiles is each mod the flow takes down or deploys again whose
	// deployed files were replaced or changed outside lmm (#683): the flow
	// keeps them, so the game will not get the mod's own files there until
	// they are restored (PlanRestoreReplaced). Additive; absent when there
	// are none.
	ReplacedFiles []ReplacedFiles `json:"replaced_files,omitempty"`

	// NoChanges is true when all three buckets are empty and no override
	// changes (#631) - the system already matches the profile and
	// ApplyProfileApply has nothing to do (the CLI prints "System already
	// matches profile <name>." and stops without even syncing the merged
	// pak, exactly as before).
	// CachePrune is what the prune that follows the apply frees (#678):
	// the old cached versions, beyond cache.keep_previous_versions, of the
	// mods it installs or replaces. A prediction; absent when it frees
	// nothing.
	CachePrune *CachePruneSummary `json:"cache_prune,omitempty"`
	NoChanges  bool               `json:"no_changes"`

	// snapshot is ruling 5's staleness precondition: the installed-mod set
	// this plan was computed from. ApplyProfileApply re-derives it and
	// returns ErrStalePlan when it no longer matches. Unexported and
	// outside the wire contract - a frontend round-trips the plan through
	// its own store, not through JSON.
	snapshot installedSnapshot `json:"-"`

	// overridesDigest is the profile's overrides as PlanProfileApply saw
	// them (#631 review): ApplyProfileApply refuses the plan once one
	// changed. Unset ("") for snapshot restore's converge step.
	overridesDigest string `json:"-"`
}

// ProfileApplyInstall is one entry of ProfileApplyPlan.ToInstall, resolved
// against its source AT PLAN TIME: the plan carries everything the apply
// needs, so ApplyProfileApply performs no lookups of its own (spec §4, "the
// plan is the contract"). Resolution is read-only - a caller may compute a
// plan speculatively and discard it.
type ProfileApplyInstall struct {
	// Ref is the reference the diff produced: the profile's own ref for a
	// new install or a #96 convergence (its Version/FileIDs describe the
	// TARGET version), or a ref rebuilt from the installed row for a
	// cache-miss re-download (the DB's FileIDs describe what was installed,
	// which the profile's may not).
	Ref domain.ModReference `json:"ref"`
	// Mod is the freshly fetched mod, with Version already stamped to the
	// selected file's version (#94's domain.EffectiveInstalledVersion) -
	// the version the DB row and the cache entry will carry. Nil exactly
	// when Error is set.
	Mod *domain.Mod `json:"mod,omitempty"`
	// Files is selectFilesForVersion's pick for Ref (its FileIDs when it
	// has any, else the version/primary heuristics) - what the apply
	// downloads, in order.
	Files []*domain.DownloadableFile `json:"files"`
	// Version is Mod.Version after the #94 stamp, repeated here so a
	// frontend rendering the plan needn't dereference Mod.
	Version string `json:"version"`
	// Cached is true when the cache already holds EVERY selected file's
	// completion marker at Version (#96's cache-first guard, by file ID -
	// never by file name, which an extracted archive's members never
	// match). The apply skips the download step entirely for these.
	Cached bool `json:"cached"`
	// Replaces is the installed row this entry converges away from, set
	// only when that row is genuinely deployed AND its own cache entry is
	// still present: Installer.Replace reads the old entry to work out
	// which files to retire and hard-fails without it, so a pruned old
	// cache falls back to a bare Install (leaving files the new version no
	// longer serves behind for `lmm verify` to surface - strictly better
	// than failing to converge at all).
	Replaces *domain.InstalledMod `json:"replaces,omitempty"`
	// External marks an entry that is TRACKED rather than installed: a
	// Steam Workshop item Steam itself put on disk, whose row lmm already
	// holds under some other profile of this game (#371, #269). installed_
	// mods is keyed by profile, so this profile still needs its own row -
	// but it is copied, never fetched. Resolving one against its source
	// would either fail outright (a delisted item) or, for a live one, run
	// the Tier 3 download and replace a Steam-managed item with an
	// lmm-managed copy, silently changing what the profile means. Mod and
	// Version come from that row, and Files is nil: there is nothing to
	// download and nothing to deploy. omitzero, so no existing document
	// gains a key.
	External bool `json:"external,omitzero"`
	// ExternalPath is the directory Steam owns, copied from the same row so
	// the apply can record it without a second lookup. Only meaningful when
	// External.
	ExternalPath string `json:"external_path,omitempty"`
	// Error is a plan-time resolution failure, already worded exactly as
	// the CLI prints it ("failed to fetch mod: ...", "failed to get files:
	// ...", "no downloadable files", or selectFilesForVersion's own text),
	// or ReasonArchiveTree for a row on an imported archive's tree whose
	// entry is gone (#644), which is never resolved against its source.
	// The entry keeps its place in ToInstall: ApplyProfileApply reports it
	// at that position and continues with the rest, matching
	// doProfileApply's per-mod continue.
	Error string `json:"error,omitempty"`
	// Reason says why an installed mod is reinstalled when its version does
	// not: ReinstallFilesChanged, for a profile that pins another set of
	// its files (#639). Empty otherwise.
	Reason string `json:"reason,omitempty"`

	// heal and mixed are what resolving the entry found about its stored
	// files (#662), which PlanProfileApply lists as the plan's Heals and
	// CuratorMixed; Files is already the healed selection.
	heal  *StoredFilesHeal
	mixed []MixedVersion
	// managed is the row an External entry copies when it is a mod another
	// program manages (#684): the copy keeps that state and the paths its
	// files hold, so it is the other program's here too.
	managed *domain.InstalledMod
}

// profileApplyFailure builds the InstalledRef ApplyProfileApply records for
// an entry it could not install. Identity comes from the plan entry's Ref
// (always present); Name/Version come from the resolved mod when there is
// one - a plan-time resolution failure has no mod to name.
func profileApplyFailure(entry *ProfileApplyInstall, reason string) InstalledRef {
	ref := InstalledRef{SourceID: entry.Ref.SourceID, ModID: entry.Ref.ModID, Reason: reason}
	if entry.Mod != nil {
		ref.Name = entry.Mod.Name
		ref.Version = entry.Version
	}
	return ref
}

// recordFailure records a mod the apply could not install or deploy, on
// both Failed and Outcomes. version is the version it meant to deploy.
func (r *ProfileApplyResult) recordFailure(failed InstalledRef, version string) {
	r.Failed = append(r.Failed, failed)
	r.Outcomes = append(r.Outcomes, ProfileApplyOutcome{
		SourceID: failed.SourceID, ModID: failed.ModID, Name: failed.Name,
		Version: version, Outcome: ProfileApplyFailed, Reason: failed.Reason,
	})
}

// failedVersion is the version an install entry meant to install: the
// resolved one, else the one its ref lists.
func failedVersion(entry *ProfileApplyInstall) string {
	if entry.Version != "" {
		return entry.Version
	}
	return entry.Ref.Version
}

// ProfileApplyOptions is ApplyProfileApply's option set. It is deliberately
// EMPTY today: `lmm profile apply` takes no flag the engine reads (--yes
// gates the frontend's own prompt, never core), and unlike
// deploy/install/update the flow runs no hooks at all, so there is no Force
// or SkipHooks to honor - a field nothing reads would be exactly the "flag
// lies" trap #93/#96/#140 keep re-teaching. It exists so options can be
// added without changing every caller.
type ProfileApplyOptions struct{}

// ProfileApplyResult reports the outcome of ApplyProfileApply. As with
// SwitchResult, every entry below is always recorded - there is no
// verbosity concept in core:
//
//   - Notes holds the diagnostics doProfileApply only printed under
//     --verbose: a failed Uninstall/SetModEnabled in the disable loop and a
//     failed Install/SetModEnabled in the enable loop. Each entry carries
//     its historical "Warning: " prefix already; a caller wanting
//     byte-identical output prints it to stdout ONLY under --verbose, as
//     `fmt.Printf("  %s\n", n)`. Every entry is also emitted as an event
//     where it happens, so a live renderer never needs this slice.
//   - Warnings holds the diagnostics that must reach the user
//     unconditionally: the install loop's refused UpsertMod
//     ("could not update profile: <err>", #294/Ruling 5 - it used to be a
//     --verbose-only Note, which hid a real DB-vs-profile divergence), then
//     the end-of-apply merged-pak sync's warnings, or "could not sync
//     merged pak: <err>" when the sync itself failed (#197). No entry
//     carries a prefix; a caller prints each to stderr as `Warning: %s`.
//     The install loop's entry is ALSO emitted as a SwitchInstallWarning
//     event at its point of occurrence (the merged-pak ones are not), so a
//     frontend rendering the stream live must not print this slice as well.
//   - Failed holds one InstalledRef per mod the apply could not install or
//     deploy - an install entry, or an enable whose deploy failed (#470) -
//     in the order it met them: the ref's identity plus the reason as data,
//     rather than the pre-formatted "<source>:<mod>: <reason>" line it used
//     to be (spec §4). Name is empty for an entry that failed to resolve at
//     plan time - there is no mod to name yet. ApplyProfileApply returns a
//     ProfileApplyIncompleteError whenever it is not empty.
//   - Outcomes is what the apply did with each mod, in the order it did it
//     (#470): the per-mod record behind the counters and Failed.
type ProfileApplyResult struct {
	Disabled  int                   `json:"disabled"`
	Enabled   int                   `json:"enabled"`
	Installed int                   `json:"installed"`
	Replaced  int                   `json:"replaced"`
	Failed    []InstalledRef        `json:"failed,omitempty"`
	Outcomes  []ProfileApplyOutcome `json:"outcomes,omitempty"`
	Notes     []string              `json:"notes,omitempty"`
	Warnings  []string              `json:"warnings,omitempty"`
	// ReplacedFiles is each mod whose files the flow kept because they were
	// replaced or changed outside lmm (#683): the game still has them, not
	// the mod's own, until they are restored (PlanRestoreReplaced). Its
	// Warnings carry the same, one line per mod. Additive; absent when
	// there are none.
	ReplacedFiles []ReplacedFiles `json:"replaced_files,omitempty"`
	// CachePruned is what the prune after the apply removed (#678): old
	// cached versions of the mods it installed or replaced. Absent when it
	// removed nothing.
	CachePruned *CachePruneSummary `json:"cache_pruned,omitempty"`
}

// ProfileApplyOutcome is what ApplyProfileApply did with one mod (#470).
type ProfileApplyOutcome struct {
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
	// Name is empty for an entry that failed to resolve at plan time.
	Name string `json:"name,omitempty"`
	// Version is the version the mod was disabled, enabled or installed
	// at, or - for a failure - the version the apply meant to install.
	Version string                  `json:"version,omitempty"`
	Outcome ProfileApplyOutcomeKind `json:"outcome"`
	// Reason is why a failed mod failed.
	Reason string `json:"reason,omitempty"`
	// FromProfile names the other profile whose cached copy an enabled mod
	// was deployed from (cachedRowElsewhere).
	FromProfile string `json:"from_profile,omitempty"`
}

// ProfileApplyOutcomeKind is a ProfileApplyOutcome's Outcome.
type ProfileApplyOutcomeKind string

const (
	// ProfileApplyDisabled: the mod was undeployed and disabled.
	ProfileApplyDisabled ProfileApplyOutcomeKind = "disabled"
	// ProfileApplyEnabled: the mod was deployed from the cache and enabled.
	ProfileApplyEnabled ProfileApplyOutcomeKind = "enabled"
	// ProfileApplyInstalled: the mod was installed (or, for a tracked Steam
	// Workshop item, recorded).
	ProfileApplyInstalled ProfileApplyOutcomeKind = "installed"
	// ProfileApplyReplaced: the mod was installed over its live deployment
	// of another version.
	ProfileApplyReplaced ProfileApplyOutcomeKind = "replaced"
	// ProfileApplyFailed: the mod could not be installed or deployed.
	ProfileApplyFailed ProfileApplyOutcomeKind = "failed"
)

// outcomeOf is the ProfileApplyOutcome for an installed row.
func outcomeOf(im *domain.InstalledMod, outcome ProfileApplyOutcomeKind) ProfileApplyOutcome {
	return ProfileApplyOutcome{SourceID: im.SourceID, ModID: im.ID, Name: im.Name, Version: im.Version, Outcome: outcome}
}

// PlanProfileApply computes what it would take to make the mods installed
// under profileName match the profile itself, without mutating anything (no
// DB writes, no filesystem changes, no downloads) - callers may call it
// speculatively, render it, and discard it. The one exception is #431's
// backfill: what it still owes is settled first (settleOwedProfileBackfill),
// since the plan is decided from the very markers it writes.
//
// The three buckets are built exactly as doProfileApply built them,
// including their deterministic ordering (orderByProfile for the
// installed-mods pass, profile order for the profile pass - never Go map
// order). Each ToInstall entry is then resolved against its source; a
// resolution failure fails that ONE entry (recorded as Error text) rather
// than the plan, because doProfileApply printed those failures per mod,
// inside its install loop, and carried on.
//
// An apply deploys, so it acts for the game's active profile only (#462,
// #445), as a deploy does: any other profile is refused with
// ErrProfileNotActive, and a game whose profile files do not say which
// profile is active with ErrActiveProfileUnknown.
func (s *Service) PlanProfileApply(ctx context.Context, game *domain.Game, profileName string) (*ProfileApplyPlan, error) {
	// #451 F3: a converge plan must not promise what its Apply refuses -
	// currentMarkedSnapshot (the freshness precondition this plan's Apply
	// checks) deliberately does NOT ask this, so it is asked here instead.
	if err := s.refuseUndeployable(ctx, game.ID); err != nil {
		return nil, err
	}
	if err := s.refuseInactive(ctx, game.ID, profileName, "apply"); err != nil {
		// A profile that does not exist is that, not a profile to switch
		// to. Listed, not loaded: the plan's own load is the read it
		// decides from.
		if names, listErr := config.ListProfiles(s.configDir, game.ID); errors.Is(err, ErrProfileNotActive) && listErr == nil && !slices.Contains(names, profileName) {
			return nil, fmt.Errorf("profile not found: %s", profileName)
		}
		return nil, err
	}
	s.settleOwedProfileBackfill(ctx)
	plan, err := s.planProfileApply(ctx, game, profileName)
	if err != nil {
		return nil, err
	}
	// #631: the override changes the apply makes. Here, not in
	// planProfileApply: snapshot restore's converge step applies the mods
	// alone, and restores the originals itself.
	if profile, err := s.NewProfileManager().Get(ctx, game.ID, profileName); err == nil {
		plan.Overrides = s.planOverrideChanges(ctx, game, profile, applySkipKeys(plan))
		plan.NoChanges = plan.NoChanges && !overrideChanged(plan.Overrides)
		plan.overridesDigest = overridesDigest(profile)
	}
	// #638: the shared paths the apply hands on, named before it runs.
	plan.Handoffs = s.planApplyHandOffs(ctx, game, plan)
	// #683: the files the apply keeps because they were replaced outside
	// lmm, for every mod it takes down or deploys again.
	removing, deploying := map[string]bool{}, map[string]bool{}
	for _, m := range plan.ToDisable {
		removing[domain.ModKey(m.SourceID, m.ID)] = true
	}
	for _, m := range plan.ToEnable {
		deploying[domain.ModKey(m.SourceID, m.ID)] = true
	}
	to := map[string]string{}
	for _, in := range plan.ToInstall {
		deploying[domain.ModKey(in.Ref.SourceID, in.Ref.ModID)] = true
		to[domain.ModKey(in.Ref.SourceID, in.Ref.ModID)] = in.Ref.Version
	}
	if plan.ReplacedFiles, err = s.flowReplaced(ctx, game, plan.Profile, removing, deploying, to); err != nil {
		return nil, err
	}
	plan.CachePrune = s.predictCachePrune(ctx, game, convergeChanges(game.ID, plan.Profile, plan.ToInstall, plan.snapshot))
	return plan, nil
}

// planProfileApply is PlanProfileApply without the backfill settlement, for
// a caller already inside the mutation slot (snapshot restore's converge
// step), where beginOp has settled it.
func (s *Service) planProfileApply(ctx context.Context, game *domain.Game, profileName string) (*ProfileApplyPlan, error) {
	pm := s.NewProfileManager()

	profile, err := pm.Get(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("profile not found: %s", profileName)
	}

	installedMods, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("getting installed mods: %w", err)
	}

	plan, _ := s.diffProfileApply(ctx, pm, game, profileName, profile, installedMods)

	// The snapshot below asks the adapter about this profile's rows; the
	// rows it borrows from another profile's cache are deployed as its own,
	// so the adapter has its say on them too (#445 final gate F-D).
	if err := s.checkBorrowedPreconditions(ctx, game.ID, profileName, installedMods, plan.ToEnable); err != nil {
		return nil, err
	}

	for i := range plan.ToInstall {
		entry := &plan.ToInstall[i]
		s.resolveProfileApplyInstall(ctx, game, entry)
		if entry.heal != nil {
			plan.Heals = append(plan.Heals, *entry.heal)
		}
		if len(entry.mixed) > 0 {
			plan.CuratorMixed = append(plan.CuratorMixed, CuratorMixedFiles{SourceID: entry.Ref.SourceID, ModID: entry.Ref.ModID, Name: entry.Mod.Name, Versions: entry.mixed})
		}
	}

	// The rows and the document this plan was decided from (see
	// markedSnapshotOf).
	snapshot, err := s.markedSnapshotOf(ctx, game.ID, installedMods, disabledKeysOf(profile))
	if err != nil {
		return nil, err
	}
	plan.snapshot = snapshot

	return plan, nil
}

// diffProfileApply is THE comparison of profile (profileName's document)
// against the rows installed under it (installedMods): the plan's three buckets, unresolved - no
// source is asked, nothing is downloaded, and no file's content is read
// (only a cache entry's existence, and another profile's rows when a listed
// mod has none here). PlanProfileApply resolves what it returns; the drift
// summary (#641, ProfileDrift) counts it, by reason - one function, so the
// two can never disagree about what an apply would change.
func (s *Service) diffProfileApply(ctx context.Context, pm *ProfileManager, game *domain.Game, profileName string, profile *domain.Profile, installedMods []domain.InstalledMod) (*ProfileApplyPlan, ProfileDrift) {
	drift := ProfileDrift{Profile: profileName}
	installedByKey := make(map[string]*domain.InstalledMod, len(installedMods))
	for i := range installedMods {
		installedByKey[domain.ModKey(installedMods[i].SourceID, installedMods[i].ID)] = &installedMods[i]
	}

	// A mod listed twice is decided by its first reference, as pass 2 below
	// and every other flow decide it (firstRefs).
	profileKeys := firstRefs(profile.Mods)

	plan := &ProfileApplyPlan{GameID: game.ID, Profile: profileName}
	gameCache := s.GetGameCache(game)

	// Pass 1 - installed mods against the profile. Deterministic order:
	// orderByProfile(profile, installedMods), not a range over
	// installedByKey (which iterates map order); installedByKey stays for
	// the membership lookup in pass 2.
	ordered := orderByProfile(profile, installedMods)
	for i := range ordered {
		im := &ordered[i]
		key := domain.ModKey(im.SourceID, im.ID)

		// #269: an external mod is never disabled, enabled, or installed by
		// a converge pass. lmm deploys none of its files, so there is
		// nothing to converge; Steam has it where the game reads it,
		// whatever this profile says. Counted as unchanged so the apply can
		// say so once, exactly as a profile switch does.
		if im.External {
			if im.ManagedElsewhere {
				plan.ManagedElsewhereUnchanged++
			} else {
				plan.ExternalUnchanged++
			}
			continue
		}

		ref, inProfile := profileKeys[key]
		if !inProfile {
			// Installed but no longer listed - disable it.
			if im.Enabled {
				plan.ToDisable = append(plan.ToDisable, *im)
				drift.Unlisted++
				addName(&drift.UnlistedNames, rowName(im))
			}
			continue
		}

		if ref.Disabled {
			// #431: the document lists this mod and says it is off, which
			// is a different statement from "not listed" - the load-order
			// position and the pinned version stay - but converges to the
			// same place. A row that still says enabled (or still claims a
			// deployment) is what an imported or restored document leaves
			// behind, and converging it off is the whole point of an apply.
			// No version drift is chased for it either: there is nothing to
			// download for a mod the user switched off.
			if im.Enabled || im.Deployed {
				plan.ToDisable = append(plan.ToDisable, *im)
				drift.SwitchedOff++
			}
			continue
		}

		if (ref.Version != "" && im.Version != ref.Version) || fomodDrift(ref, im) || im.ModType != ref.ModType || fileSetDrift(ref, im) {
			// #96 convergence (and #614's: the profile records FOMOD choices
			// whose tree is not the installed one): the profile names a different version than
			// the installed row - reinstall at the profile's version
			// (downgrades included), regardless of enabled state. ref is
			// passed as-is: its own FileIDs (if any) describe the TARGET
			// version; the installed row's describe the wrong one. A live
			// older deployment whose cache entry survives is recorded so
			// the apply can Replace it - see ProfileApplyInstall.Replaces.
			// This Exists check runs at PLAN time, not after the download as
			// doProfileApply's did; only an external process pruning the old
			// cache entry between plan and apply could flip the verdict (no
			// in-tree code path does - downloadModToCache only removes its
			// own temp/stage dirs), and if it did, Installer.Replace would
			// hard-fail with "old mod not in cache" where the old code fell
			// back to a bare Install.
			var replaces *domain.InstalledMod
			if im.Deployed && gameCache.Exists(cache.Key{GameID: game.ID, SourceID: im.SourceID, ModID: im.ID, Version: im.Version, Variant: im.Variant}) {
				prior := *im
				replaces = &prior
			}
			plan.ToInstall = append(plan.ToInstall, ProfileApplyInstall{Ref: ref, Replaces: replaces, Reason: reinstallReason(ref, im)})
			drift.countReinstall(ref, im)
			continue
		}

		if !im.Enabled {
			drift.NotEnabled++
			if gameCache.Exists(cache.Key{GameID: game.ID, SourceID: im.SourceID, ModID: im.ID, Version: im.Version, Variant: im.Variant}) {
				plan.ToEnable = append(plan.ToEnable, *im)
				continue
			}
			// Cache gone - it must be fetched again before it can be
			// deployed. The DB row's FileIDs describe what was installed;
			// the profile's ref may carry none at all.
			entry := ProfileApplyInstall{Ref: domain.ModReference{
				SourceID: im.SourceID,
				ModID:    im.ID,
				Version:  im.Version,
				FileIDs:  im.FileIDs,
				// #662: a collection's mod keeps the curator's files.
				FromCollection: ref.FromCollection,
			}}
			if isArchiveVariant(im.Variant) {
				// #644: an imported archive's tree; no download is it.
				entry.Error = ReasonArchiveTree
			}
			plan.ToInstall = append(plan.ToInstall, entry)
		}
	}

	// Pass 2 - profile mods against what is installed. Deterministic order:
	// profile.Mods, not a range over profileKeys; seen reproduces the dedup
	// profileKeys gave that pass for free.
	seen := make(map[string]bool, len(profile.Mods))
	// #660: a collection item left to do is Finish collection's to
	// resolve, not the converge's to retry (or refuse) mid-run.
	installedKeys := make(map[string]bool, len(installedByKey))
	for key := range installedByKey {
		installedKeys[key] = true
	}
	plan.Unresolved = incompleteOf(recordedTodos(profile, installedKeys))
	// #371/#269: resolved once, and only if pass 2 actually finds a ref
	// with no row here - the common apply has nothing to look up.
	var externalElsewhere map[string]domain.InstalledMod
	var elsewhere map[string][]domain.InstalledMod
	var snapshotNames map[string]string
	for _, ref := range profile.Mods {
		key := domain.ModKey(ref.SourceID, ref.ModID)
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, installed := installedByKey[key]; installed {
			continue
		}
		if ref.Disabled {
			// #431: a listed-but-off ref with no row at all - what an
			// imported profile looks like on a machine with no database.
			// A converge run must not fetch and deploy a mod the document
			// says is switched off; enabling it later is what fetches it.
			continue
		}
		if ref.Todo != nil {
			drift.Unresolved++
			continue
		}
		drift.NotInstalled++
		if externalElsewhere == nil {
			externalElsewhere = s.externalRowsElsewhere(ctx, pm, game.ID, profileName)
		}
		if len(drift.NotInstalledNames) < DriftNamesMax {
			// #686: named from another profile's row, as the card shows it.
			if elsewhere == nil {
				elsewhere = s.rowsElsewhere(ctx, pm, game.ID, profileName)
			}
			name := ref.ModID
			if rows := elsewhere[key]; len(rows) > 0 {
				name = rowName(&rows[0])
			} else {
				// No profile has it: a snapshot that recorded it, else
				// its id (drift_names.go).
				if snapshotNames == nil {
					snapshotNames = s.snapshotModNames(game.ID)
					if snapshotNames == nil {
						snapshotNames = map[string]string{}
					}
				}
				if recorded := snapshotNames[key]; recorded != "" {
					name = recorded
				}
			}
			addName(&drift.NotInstalledNames, name)
		}
		entry := ProfileApplyInstall{Ref: ref}
		if row, ok := externalElsewhere[key]; ok {
			// Tracked, not installed: copy the row rather than fetching a
			// mod Steam already owns - see ProfileApplyInstall.External.
			mod := row.Mod
			mod.GameID = game.ID
			entry.External = true
			entry.ExternalPath = row.ExternalPath
			if row.ManagedElsewhere {
				managed := row
				entry.managed = &managed
			}
			entry.Mod = &mod
			entry.Version = mod.Version
			// #365: stamp the ref's own display facts, so no renderer has
			// to print a Workshop content id where a version goes - the
			// same two additive fields PlanImport/PlanProfileSync stamp
			// (see domain.ModReference.External's doc comment: core stamps
			// them, nothing else may).
			entry.Ref.External = true
			entry.Ref.UpdatedAt = mod.UpdatedAt
			plan.ToInstall = append(plan.ToInstall, entry)
			continue
		}
		if elsewhere == nil {
			elsewhere = s.rowsElsewhere(ctx, pm, game.ID, profileName)
		}
		if row, ok := cachedRowElsewhere(gameCache, game.ID, ref, elsewhere[key]); ok {
			plan.ToEnable = append(plan.ToEnable, row)
			continue
		}
		plan.ToInstall = append(plan.ToInstall, entry)
	}

	plan.NoChanges = len(plan.ToDisable) == 0 && len(plan.ToEnable) == 0 && len(plan.ToInstall) == 0
	return plan, drift
}

// resolveProfileApplyInstall fills in entry's Mod/Files/Version/Cached from
// its source, or records the failure in entry.Error - doProfileApply's
// fetch/get-files/select sequence, verbatim, with each failure worded as it
// printed it.
func (s *Service) resolveProfileApplyInstall(ctx context.Context, game *domain.Game, entry *ProfileApplyInstall) {
	if entry.External || entry.Error != "" {
		// #371: already resolved from the tracking row it was built from,
		// and the one entry that must never reach a source - nor one the
		// plan already refused (#644: an imported archive's tree).
		return
	}

	mod, err := s.GetMod(ctx, entry.Ref.SourceID, game.ID, entry.Ref.ModID)
	if err != nil {
		entry.Error = fmt.Sprintf("failed to fetch mod: %v", err)
		return
	}

	files, stored, err := s.modFilesFrom(ctx, game, entry.Ref.SourceID, mod, entry.Ref.FileIDs) // #676
	if err != nil {
		entry.Error = fmt.Sprintf("failed to get files: %v", err)
		return
	}
	if len(files) == 0 {
		entry.Error = "no downloadable files"
		return
	}

	// Ref.FileIDs is the single selection input on both paths: a cache-miss
	// re-download carries the DB row's IDs, every other entry the profile's
	// own (empty for an unpinned ref, which selectFilesForVersion then
	// resolves by version/primary). #662: stored ids whose main files mix
	// versions heal to one (a collection's are installed as they are).
	_, sel, err := reselectFresh(ctx, s, game, entry.Ref.SourceID, mod, entry.Ref.FileIDs, files, stored, func(fs []domain.DownloadableFile) (storedSelection, error) {
		return selectStoredFiles(fs, entry.Ref.FileIDs, entry.Ref.Version, entry.Ref.FromCollection, mod.Version)
	}) // #676 review
	if err != nil {
		entry.Error = err.Error()
		return
	}
	selected := sel.files
	if sel.heal != nil {
		sel.heal.SourceID, sel.heal.ModID, sel.heal.Name = entry.Ref.SourceID, entry.Ref.ModID, mod.Name
		entry.heal = sel.heal
	}
	entry.mixed = sel.mixed

	mod.Version = sel.version // #94
	// #614: a FOMOD mod's entry is the variant its recorded choices name;
	// #639: and the file-set variant of it when that entry holds another
	// set of the version's files.
	mod.Variant = refVariant(&entry.Ref)
	ids := profileApplyFileIDs(selected)
	key, cached := s.fileSetEntry(ctx, s.GetGameCache(game), modCacheKey(game.ID, *mod), ids, false)
	mod.Variant = key.Variant

	entry.Mod = mod
	entry.Files = selected
	entry.Version = mod.Version
	// #96 cache-first, by FILE ID (the per-file completion markers
	// commitStagedCacheWithMarker stamps), never by bare directory presence
	// (a partially-populated version directory would be skipped forever) or
	// by file name (an extracted archive's members match no
	// DownloadableFile, so every archive-based mod would redownload).
	entry.Cached = cached
}

// rowsElsewhere collects the installed rows of every saved profile of
// gameID except exceptProfile, keyed by domain.ModKey - best-effort, as
// externalRowsElsewhere is.
func (s *Service) rowsElsewhere(ctx context.Context, pm *ProfileManager, gameID, exceptProfile string) map[string][]domain.InstalledMod {
	rows := make(map[string][]domain.InstalledMod)
	profiles, _ := pm.List(ctx, gameID)
	for _, p := range profiles {
		if p.Name == exceptProfile {
			continue
		}
		mods, _ := s.GetInstalledMods(ctx, gameID, p.Name)
		for _, im := range mods {
			key := domain.ModKey(im.SourceID, im.ID)
			rows[key] = append(rows[key], im)
		}
	}
	return rows
}

// cachedRowElsewhere picks, from a listed mod's rows in the game's other
// profiles, one an apply can deploy from the cache and enable here instead
// of fetching (#445 audit): at the version ref names (any, for a ref with
// none) and with every file in the cache (pickImportRow, PlanImport's rule,
// #371). An external row is left to the copy above, and nothing is picked
// while another version of the mod is live (liveOtherVersion): an enable
// cannot replace it, so the fetch path handles that as it always has.
//
// A local mod has no source to fetch from, so without this an apply of a
// profile that lists one another profile installed failed - and that
// apply is how the active profile comes to record a file a v1.30.1 switch
// left live under another profile's record only, which the mod_path
// refusal names it for.
func cachedRowElsewhere(gameCache *cache.Cache, gameID string, ref domain.ModReference, rows []domain.InstalledMod) (domain.InstalledMod, bool) {
	if len(rows) == 0 {
		return domain.InstalledMod{}, false
	}
	cached := func(row domain.InstalledMod) bool {
		return gameCache.HasFileIDs(cache.Key{GameID: gameID, SourceID: row.SourceID, ModID: row.ID, Version: row.Version, Variant: row.Variant}, row.FileIDs)
	}
	row := pickImportRow(rows, ref, cached)
	// #644: an imported archive's tree is its own profile's custom build;
	// it never silently becomes another profile's mod.
	if row.External || isArchiveVariant(row.Variant) || (ref.Version != "" && row.Version != ref.Version) || !rowFitsRef(&row, &ref) || fileSetDrift(ref, &row) || !cached(row) {
		return domain.InstalledMod{}, false
	}
	if _, drift := liveOtherVersion(rows, ref); drift {
		return domain.InstalledMod{}, false
	}
	return row, true
}

// checkBorrowedPreconditions asks game's adapter about profileName's
// installed rows together with the rows toEnable borrows from another
// profile's cache (cachedRowElsewhere) - nothing when it borrows none,
// since the plan's snapshot already asks about installed alone.
func (s *Service) checkBorrowedPreconditions(ctx context.Context, gameID, profileName string, installed, toEnable []domain.InstalledMod) error {
	mods := slices.Clone(installed)
	for _, im := range toEnable {
		if im.ProfileName != profileName {
			mods = append(mods, im)
		}
	}
	if len(mods) == len(installed) {
		return nil
	}
	return s.checkAdapterPreconditions(ctx, gameID, mods)
}

// externalRowsElsewhere collects the EXTERNAL installed rows (#269) of every
// saved profile of gameID EXCEPT exceptProfile, keyed by domain.ModKey.
//
// An external row records a mod another agent - Steam - installed for the
// whole game, so which profile happens to hold the row says nothing about
// where the files are; that is what makes copying one into another profile
// the right answer, and fetching it the wrong one (#371). Best-effort: a
// missing or unreadable profile simply contributes nothing, exactly as
// PlanImport's own cross-profile scan treats one.
func (s *Service) externalRowsElsewhere(ctx context.Context, pm *ProfileManager, gameID, exceptProfile string) map[string]domain.InstalledMod {
	rows := make(map[string]domain.InstalledMod)
	profiles, _ := pm.List(ctx, gameID)
	for _, p := range profiles {
		if p.Name == exceptProfile {
			continue
		}
		mods, _ := s.GetInstalledMods(ctx, gameID, p.Name)
		for _, im := range mods {
			// #684: a mod another program manages is so for the whole
			// game, like a Steam item: copied, never fetched.
			if !im.External {
				continue
			}
			key := domain.ModKey(im.SourceID, im.ID)
			if _, seen := rows[key]; !seen {
				rows[key] = im
			}
		}
	}
	return rows
}

// profileApplyFileIDs is the ID list of the files an entry will download -
// the cache's completion-marker keys and the FileIDs the installed row and
// the profile ref both end up recording.
func profileApplyFileIDs(files []*domain.DownloadableFile) []string {
	ids := make([]string, 0, len(files))
	for _, f := range files {
		ids = append(ids, f.ID)
	}
	return ids
}

// ApplyProfileApply executes a plan produced by PlanProfileApply: disables
// every ToDisable mod, then enables every ToEnable mod, then downloads and
// deploys every ToInstall entry, then syncs the merged pak - in that order,
// matching doProfileApply exactly. sink may be nil.
//
// Ruling 5: the plan is refused with ErrStalePlan when the profile's
// installed-mod set has changed since it was computed. Beyond that the plan
// is executed exactly as given - it already carries each entry's resolved
// mod, file selection and cache verdict. A plan whose profile is no longer
// the active one is refused as PlanProfileApply refuses it (#462).
//
// doProfileApply runs no install/uninstall hooks at all (unlike
// DeployProfile/ApplyInstall), so this doesn't either - see
// ProfileApplyOptions.
//
// A mod it could not install or deploy does not stop it (#470): it carries
// on with the rest, and then returns the result together with a
// ProfileApplyIncompleteError, so no frontend reports the apply as done.
func (s *Service) ApplyProfileApply(ctx context.Context, game *domain.Game, plan *ProfileApplyPlan, opts ProfileApplyOptions, sink EventSink) (*ProfileApplyResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &ProfileApplyResult{}, err
	}
	defer release()
	if plan == nil {
		return &ProfileApplyResult{}, errors.New("profile apply plan is nil: call PlanProfileApply first")
	}
	// #451 F3: checked BEFORE any mutation - checkPlanFresh's own
	// currentMarkedSnapshot deliberately does not ask this (so `profile
	// sync`, which is DB-only, is unaffected), which used to let this flow's
	// disable loop run and only fail later, in the enable/install loop's
	// Installer call - disabling a mod without ever redeploying it.
	if err := s.refuseUndeployable(ctx, game.ID); err != nil {
		return &ProfileApplyResult{}, err
	}
	// #462: re-checked here, since the active profile can change between a
	// plan and its apply. Snapshot restore's converge step calls
	// applyProfileApply itself, for the profile it has just made active.
	if err := s.refuseInactive(ctx, game.ID, plan.Profile, "apply"); err != nil {
		return &ProfileApplyResult{}, err
	}
	// #631 review: an override edited since the plan makes it stale.
	if err := s.checkOverridesFresh(plan.GameID, plan.Profile, plan.overridesDigest); err != nil {
		return &ProfileApplyResult{}, err
	}
	result, err := s.applyProfileApply(ctx, game, plan, opts, sink)
	if err == nil {
		// #630: the mods the apply left in place still take the profile's
		// overrides, and lose another profile's.
		// #631: and its overrides on game files.
		result.Warnings = append(result.Warnings, s.convergeProfileOverrides(ctx, game, plan.Profile)...)
	}
	if err == nil && len(result.Failed) > 0 {
		err = &ProfileApplyIncompleteError{Profile: plan.Profile, Result: result}
	}
	return result, err
}

func (s *Service) applyProfileApply(ctx context.Context, game *domain.Game, plan *ProfileApplyPlan, _ ProfileApplyOptions, sink EventSink) (*ProfileApplyResult, error) {
	result := &ProfileApplyResult{}
	if err := s.checkPlanFresh(ctx, plan.GameID, plan.Profile, plan.snapshot); err != nil {
		return result, err
	}
	// The freshness check asks the adapter about this profile's rows only;
	// it has its say on the borrowed ones again too, as at the plan.
	if slices.ContainsFunc(plan.ToEnable, func(im domain.InstalledMod) bool { return im.ProfileName != plan.Profile }) {
		installed, err := s.GetInstalledMods(ctx, plan.GameID, plan.Profile)
		if err != nil {
			return result, fmt.Errorf("loading installed mods: %w", err)
		}
		if err := s.checkBorrowedPreconditions(ctx, plan.GameID, plan.Profile, installed, plan.ToEnable); err != nil {
			return result, err
		}
	}

	// doProfileApply returned before the merged-pak sync when all three
	// buckets were empty; the CLI still gets that today because it checks
	// plan.NoChanges itself and never calls Apply at all (cmd/lmm/profile.go),
	// but this guard keeps the rule here too so a future frontend calling
	// Apply unconditionally doesn't get a sync the CLI never performed.
	if plan.NoChanges {
		return result, nil
	}

	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}
	// #269: said once, up front - see ApplyProfileSwitch's identical note.
	if plan.ExternalUnchanged > 0 {
		msg := fmt.Sprintf(NoteExternalProfileScope, plan.ExternalUnchanged)
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: Scope{Op: OpProfileApply}, Phase: DeployExternalSkipped, Detail: msg})
	}
	if plan.ManagedElsewhereUnchanged > 0 {
		msg := fmt.Sprintf(NoteManagedElsewhereProfileScope, plan.ManagedElsewhereUnchanged)
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: Scope{Op: OpProfileApply}, Phase: DeployExternalSkipped, Detail: msg})
	}
	// #631: a plan whose only changes are overrides has no mods to act on;
	// ApplyProfileApply converges the overrides, and nothing here syncs
	// what no mod change touched - as before #631, when such a plan said
	// it had no changes.
	if len(plan.ToDisable) == 0 && len(plan.ToEnable) == 0 && len(plan.ToInstall) == 0 {
		return result, nil
	}
	note := func(scope Scope, phase DeployPhase, msg string) {
		result.Notes = append(result.Notes, msg)
		emit(StepEvent{Scope: scope, Phase: phase, Detail: msg})
	}
	// warn is note's unconditional sibling (#294): the diagnostic lands on
	// Warnings, which the CLI prints to stderr regardless of --verbose. msg
	// carries no "Warning: " prefix - the caller renders one.
	warn := func(scope Scope, phase DeployPhase, msg string) {
		result.Warnings = append(result.Warnings, msg)
		emit(StepEvent{Scope: scope, Phase: phase, Detail: msg})
	}

	installer, err := s.getInstallerForProfile(ctx, game, plan.Profile)
	if err != nil {
		return result, err
	}
	// #663: nothing this flow does changes the profile's overrides (its
	// ref writes touch none, and beginOp keeps every other writer out), so
	// its deploys read them once.
	installer.readOverridesOnce()
	// #633: a path a disabled mod gives up passes to the next mod in load
	// order this apply leaves deployed - not to one it turns off or
	// deploys again itself. A mod it reinstalls at another version does
	// take one: its row is the version on disk, which keeps the path if
	// the reinstall fails, and the reinstall's own replace hands the path
	// on again if the new version no longer ships it. (A switch differs:
	// its heirs are the target profile's rows, whose version need not be
	// the one on disk.)
	installer.heirs = s.applyHeirs(plan)
	pm := s.NewProfileManager()

	totalDisable := len(plan.ToDisable)
	for idx := range plan.ToDisable {
		// Cancellation is checked between mods, never mid-file-operation -
		// the convention every other flow follows.
		if err := ctx.Err(); err != nil {
			return result, err
		}

		im := plan.ToDisable[idx]
		scope := Scope{Op: OpProfileApply, Index: idx + 1, Total: totalDisable, ModName: im.Name,
			Mod: &domain.ModReference{SourceID: im.SourceID, ModID: im.ID}}

		if err := installer.uninstallHandingOff(ctx, game, &im.Mod, plan.Profile, nil); err != nil {
			// #471: files still in the game directory are not a disabled
			// mod. The row keeps saying enabled and deployed - the next
			// apply plans the disable again - and the mod is a failure,
			// as a failed enable is (#470).
			note(scope, SwitchDisableNote, fmt.Sprintf("Warning: failed to undeploy %s: %v", im.Name, err))
			result.recordFailure(skippedRef(&im, fmt.Sprintf("undeploy failed: %v", err)), im.Version)
			continue
		}
		if err := s.setModEnabled(ctx, im.SourceID, im.ID, game.ID, plan.Profile, false); err != nil {
			note(scope, SwitchDisableNote, fmt.Sprintf("Warning: failed to update %s: %v", im.Name, err))
		}
		// #183's pair, the same one DisableMod makes: a row whose files
		// just came down must stop claiming they are deployed. It matters
		// now that #431 admits a row the document turned off - a converge
		// pass that left deployed = true would re-plan the same disable on
		// every run.
		if im.Deployed {
			if err := s.setModDeployed(ctx, im.SourceID, im.ID, game.ID, plan.Profile, false); err != nil {
				note(scope, SwitchDisableNote, fmt.Sprintf("Warning: could not mark %s as not deployed: %v", im.Name, err))
			}
		}

		result.Disabled++
		result.Outcomes = append(result.Outcomes, outcomeOf(&im, ProfileApplyDisabled))
		emit(ModEvent{Scope: scope, Phase: SwitchDisabled})
	}

	totalEnable := len(plan.ToEnable)
	for idx := range plan.ToEnable {
		if err := ctx.Err(); err != nil {
			return result, err
		}

		im := plan.ToEnable[idx]
		scope := Scope{Op: OpProfileApply, Index: idx + 1, Total: totalEnable, ModName: im.Name,
			Mod: &domain.ModReference{SourceID: im.SourceID, ModID: im.ID}}
		if im.ProfileName != plan.Profile {
			// #607: another profile's row; this profile's reference says
			// where the mod deploys.
			im.ModType = statedType(s.recordedRef(ctx, game.ID, plan.Profile, im.SourceID, im.ID))
		}

		if err := installer.Install(ctx, game, &im.Mod, plan.Profile); err != nil {
			// Unlike the disable loop's, a failed deploy is fatal FOR THIS
			// MOD: it is skipped without its enabled flag being set, and
			// reported as a failure (#470).
			note(scope, SwitchEnableNote, fmt.Sprintf("Warning: failed to deploy %s: %v", im.Name, err))
			result.recordFailure(skippedRef(&im, fmt.Sprintf("deploy failed: %v", err)), im.Version)
			continue
		}
		if im.ProfileName != plan.Profile {
			// Another profile's row (cachedRowElsewhere): this profile gets
			// its own copy, enabled and deployed, as a switch mints one
			// (#60) and an import copies one (#371).
			msgs, err := s.copyRowToProfile(ctx, game, im, plan.Profile, rowCopy{enabled: true, deployed: true, method: installer.linker.Method()})
			if err != nil {
				msgs = append(msgs, fmt.Sprintf("could not record %s under %s: %v", im.Name, plan.Profile, err))
			} else if err := s.clearPendingInstall(ctx, game.ID, plan.Profile, im.SourceID, im.ID); err != nil {
				msgs = append(msgs, fmt.Sprintf("could not clear %s's pending mark in %s: %v", im.Name, plan.Profile, err))
			}
			for _, msg := range msgs {
				warn(scope, SwitchInstallWarning, msg)
			}
		} else if err := s.setModEnabled(ctx, im.SourceID, im.ID, game.ID, plan.Profile, true); err != nil {
			note(scope, SwitchEnableNote, fmt.Sprintf("Warning: failed to update %s: %v", im.Name, err))
		}
		// #467: the files are live now, so the row says so - as a switch's
		// enable loop does, and as this flow's own install loop always did.
		// A row left at deployed = 0 made a later switch miss this live
		// version and install another one beside it.
		if err := s.setModDeployed(ctx, im.SourceID, im.ID, game.ID, plan.Profile, true); err != nil {
			note(scope, SwitchEnableNote, fmt.Sprintf("Warning: could not mark %s as deployed: %v", im.Name, err))
		}

		result.Enabled++
		enabled := outcomeOf(&im, ProfileApplyEnabled)
		if im.ProfileName != plan.Profile {
			enabled.FromProfile = im.ProfileName
		}
		result.Outcomes = append(result.Outcomes, enabled)
		emit(ModEvent{Scope: scope, Phase: SwitchEnabled})
	}

	// #663: the install loop's profile refs, a batch at a time (#661's
	// profileRefBatch); closed once the loop ends - done or cancelled -
	// before anything below reads or writes the profile, and flushed by
	// the defer should an item panic.
	refs := s.newRefBatch(pm, game.ID, plan.Profile)
	defer func() { _ = refs.flush() }()
	var loopErr error
	if totalInstall := len(plan.ToInstall); totalInstall > 0 {
		emit(StepEvent{Scope: Scope{Op: OpProfileApply, Total: totalInstall}, Phase: SwitchInstalling})

	install:
		for idx := range plan.ToInstall {
			if err := ctx.Err(); err != nil {
				loopErr = err
				break
			}

			entry := &plan.ToInstall[idx]
			scope := Scope{Op: OpProfileApply, Index: idx + 1, Total: totalInstall,
				Mod: &domain.ModReference{SourceID: entry.Ref.SourceID, ModID: entry.Ref.ModID}}
			emit(ModEvent{Scope: scope, Phase: SwitchInstallingMod})

			fail := func(reason string) {
				result.recordFailure(profileApplyFailure(entry, reason), failedVersion(entry))
				emit(ModEvent{Scope: scope, Phase: SwitchInstallError, Detail: reason})
			}

			if entry.Error != "" {
				// A plan-time resolution failure, reported at this mod's
				// position in the loop - the frontend prints it under the
				// "Installing <source>:<mod>..." line it just rendered.
				fail(entry.Error)
				continue
			}

			mod := entry.Mod
			scope.ModName = mod.Name

			if entry.External && entry.managed != nil {
				// #684: another program manages the files, for the whole
				// game; this profile's copy says so too, with the paths
				// its files hold. Nothing is downloaded or deployed.
				msgs, err := s.copyRowToProfile(ctx, game, *entry.managed, plan.Profile, rowCopy{enabled: true, deployed: true, carrySettings: true})
				if err != nil {
					fail(fmt.Sprintf("save failed: %v", err))
					continue
				}
				for _, msg := range msgs {
					result.Notes = append(result.Notes, "Warning: "+msg)
				}
				clearPendingNote(ctx, refs, entry.Ref, result)
				copied := *entry.managed
				copied.ProfileName = plan.Profile
				result.Installed++
				result.Outcomes = append(result.Outcomes, outcomeOf(&copied, ProfileApplyInstalled))
				emit(ModEvent{Scope: scope, Phase: SwitchInstalled})
				continue
			}
			if entry.External {
				// #371/#269: Steam owns the files; this profile only needs
				// the same tracking row. Nothing is downloaded and nothing
				// is deployed - see ProfileApplyInstall.External.
				external := &domain.InstalledMod{
					Mod:          *mod,
					ProfileName:  plan.Profile,
					UpdatePolicy: domain.UpdateNotify,
					Enabled:      true,
					Deployed:     true, // Steam has it where the game reads it
					External:     true,
					ExternalPath: entry.ExternalPath,
				}
				external.GameID = game.ID
				if err := s.saveInstalledMod(ctx, external); err != nil {
					fail(fmt.Sprintf("save failed: %v", err))
					continue
				}
				clearPendingNote(ctx, refs, entry.Ref, result)
				result.Installed++
				result.Outcomes = append(result.Outcomes, outcomeOf(external, ProfileApplyInstalled))
				emit(ModEvent{Scope: scope, Phase: SwitchInstalled})
				continue
			}

			fileIDs := profileApplyFileIDs(entry.Files)
			// #607: the ref's stated type is the row's whether the files come
			// from the cache or a download - a cached mod deploys by it too.
			mod.ModType = entry.Ref.ModType

			var checksums []fileChecksum // #372 - saved after the DB row below
			// #614: a cached FOMOD entry is the recorded choices' tree; a
			// download replays them and records what it resolved.
			var resolved *fomodResolved
			if entry.Cached {
				// #639: an unmarked entry the plan reused for this set
				// carries its markers from now on.
				backfillMarkers(s.GetGameCache(game), modCacheKey(game.ID, *mod), fileIDs)
			}
			if entry.Cached && mod.Variant != "" {
				resolved = resolvedFromRef(&entry.Ref, mod.Variant)
			}
			if !entry.Cached {
				mod.Variant = ""
				fx := s.fomodInputFor(ctx, game, plan.Profile, &entry.Ref, entry.Ref.SourceID, entry.Ref.ModID, nil)
				progressFn := func(e Event) {
					if forwardFetchStep(e, scope, emit) {
						return
					}
					d, ok := e.(DownloadEvent)
					if !ok || d.TotalBytes <= 0 {
						return
					}
					emit(DownloadEvent{Scope: scope, Phase: SwitchDownloading, Percent: d.Percent})
				}
				results, got, err := s.downloadModFiles(ctx, s.GetGameCache(game), entry.Ref.SourceID, game, mod, entry.Files, fx,
					modFileHooks{sink: func(int, *domain.DownloadableFile) EventSink { return progressFn }, fileSet: true})
				if err != nil {
					emit(ModEvent{Scope: scope, Phase: SwitchDownloadFailed, Detail: fmt.Sprintf("download failed: %v", err)})
					// Cannot use fail(): SwitchDownloadFailed above already
					// renders this mod's Error line; fail() would emit a
					// second SwitchInstallError and print a duplicate one.
					result.recordFailure(profileApplyFailure(entry, fmt.Sprintf("download failed: %v", err)), failedVersion(entry))
				}
				// Fires on success AND failure: doProfileApply's own
				// unconditional Println after the download loop, which
				// terminates the carriage-returned progress line.
				emit(StepEvent{Scope: scope, Phase: SwitchDownloadDone})
				if err != nil {
					continue
				}
				resolved = got
				for i, file := range entry.Files {
					checksums = appendChecksum(checksums, file.ID, results[i])
				}
			}

			replaced := false
			if prior := entry.Replaces; prior != nil {
				if err := installer.Replace(ctx, game, &prior.Mod, mod, plan.Profile); err != nil {
					fail(fmt.Sprintf("deploy failed: %v", err))
					continue
				}
				replaced = true
			} else if err := installer.Install(ctx, game, mod, plan.Profile); err != nil {
				fail(fmt.Sprintf("deploy failed: %v", err))
				continue
			}

			// Normalize GameID to the lmm game (not the source-mapped value
			// Service.GetMod may have stamped onto mod.GameID for querying
			// the source) so every DB read, which queries by the lmm game
			// ID, can find this row again.
			installedMod := &domain.InstalledMod{
				Mod:          *mod,
				ProfileName:  plan.Profile,
				UpdatePolicy: domain.UpdateNotify,
				Enabled:      true,
				Deployed:     true, // the Install/Replace above just succeeded
				FileIDs:      fileIDs,
			}
			installedMod.GameID = game.ID // the embedded Mod's field
			if err := s.saveInstalledMod(ctx, installedMod); err != nil {
				fail(fmt.Sprintf("save failed: %v", err))
				continue
			}

			// #372: the row exists now, so what was downloaded above finally
			// has somewhere to record its checksum.
			for _, msg := range s.recordFileChecksums(ctx, mod.SourceID, mod.ID, game.ID, plan.Profile, checksums) {
				warn(scope, SwitchInstallWarning, msg)
			}

			modRef := domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, FileIDs: fileIDs}
			fomodRec := fomodRecordOf(resolved)
			if err := completeProfileWrite(ctx, func(ctx context.Context) error {
				return refs.upsert(ctx, modRef, fomodRec)
			}); err != nil {
				// Ruling 16 (A), #663: the DB row and the deployment are
				// already in place, so the ref that completes them is
				// written even under a cancelled ctx, as switch's always
				// was - and the cancellation stays fatal here exactly as
				// it would at this loop's top-of-iteration check, not
				// absorbed into the #294 warning below, which is for a
				// business refusal (a locked ref), or the run would report
				// success despite never finishing.
				if ctxErr := ctx.Err(); ctxErr != nil {
					loopErr = ctxErr
					break install
				}
				// #294 (Ruling 5), the Phase 3 behaviour fix ruling 9
				// deferred: a refusal here (today, only a LOCKED ref, #143)
				// leaves the profile ref unwritten while the DB row moved,
				// so it is a Warning - unconditional - not the
				// --verbose-only note doProfileApply used to swallow it
				// into.
				warn(scope, SwitchInstallWarning, fmt.Sprintf("could not update profile: %v", err))
			}

			if replaced {
				result.Replaced++
				result.Outcomes = append(result.Outcomes, outcomeOf(installedMod, ProfileApplyReplaced))
			} else {
				result.Installed++
				result.Outcomes = append(result.Outcomes, outcomeOf(installedMod, ProfileApplyInstalled))
			}
			emit(ModEvent{Scope: scope, Phase: SwitchInstalled})
		}
	}
	// #663: what the loop recorded is on disk before the merged-pak sync
	// reads the profile (and writes its plugin list); a save that fails
	// even on its retry is the warning a failed per-item write was, naming
	// the installed mods the profile does not record.
	if err := refs.close(); err != nil {
		warn(Scope{Op: OpProfileApply}, SwitchInstallWarning, fmt.Sprintf("could not update profile: %v", err))
	}
	if loopErr != nil {
		return result, loopErr
	}

	// #197: the sync's diagnostics are Warnings, not Notes - a failure here
	// used to be silent by default.
	if syncWarnings, syncErr := s.syncMergedPak(ctx, game, plan.Profile); syncErr != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("could not sync merged pak: %v", syncErr))
	} else {
		result.Warnings = append(result.Warnings, syncWarnings...)
	}
	// #445 gate 2, G2-1: the files it left for another game, and any
	// original it could not put back, are this flow's to report.
	s.takeCaptureWarnings(game.ID, OpProfileApply, SwitchInstallWarning, &result.Warnings, nil)
	result.ReplacedFiles = s.takeReplacedFiles(game.ID)
	// #546: this deployed the profile, so it ends with what a deploy says
	// the user must still do for the mods to load (Diablo II: Resurrected's
	// -mod argument): in the result for the CLI, which prints Warnings, and
	// as an event for the web UI's job stream, as a deploy's is.
	for _, w := range s.launchAdvice(ctx, game, plan.Profile, true) {
		result.Warnings = append(result.Warnings, w)
		emit(WarningEvent{Scope: Scope{Op: OpProfileApply}, Phase: SwitchInstallWarning, Message: w})
	}

	// #678: the old versions of what it installed or replaced go. Never
	// fatal.
	pruned, pruneWarnings := s.pruneAfterFlow(ctx, game, changedOutcomeMods(result.Outcomes), Scope{Op: OpProfileApply}, sink)
	result.CachePruned = pruned
	result.Warnings = append(result.Warnings, pruneWarnings...)

	return result, nil
}

// clearPendingNote clears ref's pending-install mark (#687) in the loop's
// held document when ref carries it, for an item recorded installed
// without an upsert; a failure is a note, as a refused upsert is.
func clearPendingNote(ctx context.Context, refs *profileRefBatch, ref domain.ModReference, result *ProfileApplyResult) {
	if !ref.PendingInstall {
		return
	}
	if err := completeProfileWrite(ctx, func(ctx context.Context) error {
		return refs.clearPending(ctx, ref.SourceID, ref.ModID)
	}); err != nil {
		result.Notes = append(result.Notes, fmt.Sprintf("Warning: could not clear %s's pending mark: %v", domain.ModKey(ref.SourceID, ref.ModID), err))
	}
}
