package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"
)

// SwitchPlan is the pure, displayable diff between the currently-active
// default profile and a target profile - computed by PlanProfileSwitch with
// zero side effects, so a caller can render it (in a print block or a
// confirmation prompt) before deciding whether to call
// ApplyProfileSwitch. This is a behavior-preserving extraction of
// cmd/lmm/profile.go's doProfileSwitch's diff computation (through its
// "Show changes" print block) - see the task report for the exact mapping.
//
// CRITICAL: this mirrors the CLI's OWN diff algorithm. (An older, unused
// ProfileManager.Switch implementation coexisted with it until #60 retired
// it - this flow is the only switch implementation now.)
type SwitchPlan struct {
	GameID string `json:"game_id"`
	From   string `json:"from"`
	To     string `json:"to"`

	ToEnable []domain.InstalledMod `json:"to_enable"` // installed+disabled (or installed under a different profile) -> enable, deployed under To

	// ToDisable is every installed row this switch has to turn off. Each
	// entry names the profile it belongs to in ProfileName, and
	// ApplyProfileSwitch undeploys and clears it under THAT profile - not
	// unconditionally under From, as it did while every entry came from the
	// outgoing profile's own set.
	//
	// Two kinds reach it (#431). The first is the historical one: enabled
	// under From and absent from To, or listed by To with the document's
	// `disabled:` marker set - either way From's own row, undeployed with
	// From's link method. The second is To's own row when the target
	// document marks the mod disabled while that row still says enabled -
	// a pair nothing in lmm writes, but one `profile import --force` and
	// `snapshot restore` both produce by replacing the document under live
	// rows.
	//
	// One mod is one entry even when both rows are present (fix-round F5,
	// which is what a plan preview and the Disabled count both read): the
	// entry kept is the one that owns the live deployment, and
	// ApplyProfileSwitch clears the OTHER profile's row alongside it rather
	// than undeploying the same files twice.
	ToDisable []domain.InstalledMod `json:"to_disable"`
	ToInstall []domain.ModReference `json:"to_install"` // in To but not installed anywhere -> download+install (FileIDs preserved from the installed mod's own record when this is really a cache-miss redeploy - see PlanProfileSwitch)

	// Unresolved is the target profile's collection items left to do
	// (#660): the switch leaves them out of ToInstall - Finish collection
	// resolves them - and warns that the game may not behave as the
	// curator intended. Absent for a profile with none.
	Unresolved *CollectionIncomplete `json:"unresolved,omitempty"`

	// PriorVersions carries, keyed by domain.ModKey(SourceID, ModID), the
	// installed row a ToInstall or ToEnable entry converges AWAY from -
	// review round 1 finding 1: neither list's element type has room for
	// it, but ApplyProfileSwitch needs it to know whether a LIVE deployment
	// of another version exists that must be replaced (removing files the
	// new version doesn't serve) rather than merely installed over,
	// mirroring ApplyUpdate's Installer.Replace semantics.
	//
	// Two kinds of entry get one. A #96 version-drift convergence (the
	// target ref pins a version its row does not hold), and - fix round 2,
	// R7 - any entry whose OUTGOING profile has the mod live at a different
	// version than the one this switch deploys: two profiles can hold one
	// unpinned mod at two versions (an `lmm update` under one of them is
	// enough), and only one of them is on disk. The prior row is then the
	// outgoing one, because its version is what is live. Absent for every
	// other entry (brand-new installs, same-version enables, cache-miss
	// redeploys of the live version).
	PriorVersions map[string]domain.InstalledMod `json:"prior_versions,omitempty"`

	// ReinstallReasons says, keyed by domain.ModKey, why a ToInstall entry
	// reinstalls a mod at the version it already has:
	// ReinstallFilesChanged, for a target profile that pins another set of
	// its files (#639). Absent for every other entry. Additive; omitted
	// when empty.
	ReinstallReasons map[string]string `json:"reinstall_reasons,omitempty"`

	// ReplacedFiles is each mod the flow takes down or deploys again whose
	// deployed files were replaced or changed outside lmm (#683): the flow
	// keeps them, so the game will not get the mod's own files there until
	// they are restored (PlanRestoreReplaced). Additive; absent when there
	// are none.
	ReplacedFiles []ReplacedFiles `json:"replaced_files,omitempty"`

	// ExternalUnchanged counts the EXTERNAL mods (#269) this switch leaves
	// exactly as they are because it cannot do anything else: a Steam
	// Workshop item is game-global, lmm profiles are not, and changing what
	// Steam has on disk would mean unsubscribing on the user's behalf
	// (a documented NO-GO). Non-zero means the outgoing and incoming
	// profiles differ in external mods, and ApplyProfileSwitch emits one
	// advisory note saying so - see NoteExternalProfileScope. omitzero.
	ExternalUnchanged int `json:"external_unchanged,omitzero"`
	// ManagedElsewhereUnchanged counts the mods managed by another
	// program (#684) it left exactly as they are, apart from
	// ExternalUnchanged (which counts only Steam Workshop items): lmm
	// leaves their files to that program. Non-zero produces one advisory
	// note - see NoteManagedElsewhereProfileScope. omitzero.
	ManagedElsewhereUnchanged int `json:"managed_elsewhere_unchanged,omitzero"`

	// Overrides is every file the switch changes because To's profile
	// overrides differ from what the game directory holds (#631): its
	// overrides on game files placed or updated, a game file an override
	// To does not set put back, and #630's overridden copies of the mods
	// the switch leaves in place. Additive; absent when there are none.
	Overrides []OverrideChange `json:"overrides,omitempty"`

	// Handoffs is each shared path a mod the switch turns off or replaces
	// passes to the next mod in the target profile's load order that stays
	// deployed (#633/#638), by its final owner. Additive; absent when
	// there are none.
	Handoffs []HandOff `json:"handoffs,omitempty"`

	// Heals is each ToInstall mod whose stored main files are of more than
	// one version (#662): copies of one file at several versions keep one
	// (the switch records the ids it keeps on To's reference), a separate
	// component is kept and said so. Read from the source at plan time for
	// up to 25 user references with more than one file (Warnings counts
	// the rest); a mod the plan did not look up is healed all the same,
	// with a warning, and a collection's mod installs the curator's files
	// with one when they mix versions. Additive; absent when there are
	// none.
	Heals []StoredFilesHeal `json:"heals,omitempty"`

	// CachePrune is what the prune that follows the switch frees (#678):
	// the old cached versions, beyond cache.keep_previous_versions, of the
	// mods it installs. A prediction; absent when it frees nothing.
	CachePrune    *CachePruneSummary `json:"cache_prune,omitempty"`
	NoChanges     bool               `json:"no_changes"`     // To's mod set matches From's content-wise and no override changes (#631); only SetDefault is needed
	AlreadyActive bool               `json:"already_active"` // To is already the active default profile; nothing to plan

	// FlagOnly is set when no single profile of the game is marked active
	// (#445 review F2, ruling C): none of several profile files says
	// `is_default: true`, or several do. lmm then cannot tell whose mods the
	// game directory holds, so there is no From to take down and nothing to
	// diff against: the switch deploys and removes nothing and only marks
	// To as the active profile - the way out of the refusal every deploy
	// and purge gives in that state. From is empty and the three lists are
	// too; Warnings says so.
	FlagOnly bool `json:"flag_only,omitzero"`
	// Warnings is what a frontend shows before the switch is confirmed:
	// today only a FlagOnly plan's explanation.
	Warnings []string `json:"warnings,omitempty"`

	// snapshot is From's installed-mod set this plan was computed against
	// (Ruling 5): ApplyProfileSwitch re-derives it under beginOp and returns
	// ErrStalePlan when it no longer matches, so a plan a frontend held while
	// something else changed From's installed mods is refused rather than
	// applied against a world it never saw. Unexported and outside the wire
	// contract on purpose - see InstallPlan.snapshot's doc comment. Zero
	// value (unset) on the AlreadyActive early return, whose plan is never
	// passed to ApplyProfileSwitch.
	snapshot installedSnapshot `json:"-"`

	// targetSnapshot is the same precondition for To's own installed set.
	// One snapshot was complete while every row this flow read or wrote
	// belonged to From; it no longer is (#430/#431): the disable loop
	// clears target-profile rows, the enable loop writes them, and
	// ToDisable can name one outright. A plan applied over a target row
	// that moved in between would undeploy or enable a stale identity, so
	// the freshness check covers both profiles. It is a marked snapshot
	// (markedSnapshotOf): To's `disabled:` markers decide what this plan
	// enables.
	targetSnapshot installedSnapshot `json:"-"`

	// archiveGone holds, keyed by domain.ModKey, the ToInstall entries
	// whose installed row is an imported archive's tree whose cache entry
	// is gone (#644): no download rebuilds it, so the apply fails each
	// with ReasonArchiveTree instead of fetching the source's file.
	archiveGone map[string]bool `json:"-"`

	// overridesDigest is To's overrides as this plan saw them (#631
	// review): ApplyProfileSwitch refuses the plan once one changed.
	overridesDigest string `json:"-"`
}

// PlanProfileSwitch computes the diff between game's currently-active
// default profile and target, without mutating anything (no DB writes, no
// filesystem changes, no deploys) - callers may call this speculatively (to
// render a confirmation prompt) and discard the result without consequence.
// See SwitchPlan's doc comment. The one exception is #431's backfill: what
// it still owes is settled first (settleOwedProfileBackfill), since the
// plan is decided from the target profile's markers.
func (s *Service) PlanProfileSwitch(ctx context.Context, game *domain.Game, target string) (*SwitchPlan, error) {
	// #451 F3: a dry run must not promise what its own Apply refuses.
	if err := s.refuseUndeployable(ctx, game.ID); err != nil {
		return nil, err
	}
	s.settleOwedProfileBackfill(ctx)
	plan, err := s.planProfileSwitchSettled(ctx, game, target)
	if err != nil {
		return nil, err
	}
	// #683: the files the switch keeps because they were replaced outside
	// lmm - every mod it takes down or deploys, read from the profile whose
	// files are there now.
	removing, deploying := map[string]bool{}, map[string]bool{}
	for _, m := range plan.ToDisable {
		removing[domain.ModKey(m.SourceID, m.ID)] = true
	}
	for _, m := range plan.ToEnable {
		deploying[domain.ModKey(m.SourceID, m.ID)] = true
	}
	for _, r := range plan.ToInstall {
		deploying[domain.ModKey(r.SourceID, r.ModID)] = true
	}
	if plan.ReplacedFiles, err = s.flowReplaced(ctx, game, plan.From, removing, deploying, nil); err != nil {
		return nil, err
	}
	return plan, nil
}

// planProfileSwitchHeld is PlanProfileSwitch for a caller already holding
// the mutation slot (#666's switch after an import), whose beginOp has
// discharged any backfill owed: settling it would wait on that slot.
func (s *Service) planProfileSwitchHeld(ctx context.Context, game *domain.Game, target string) (*SwitchPlan, error) {
	if err := s.refuseUndeployable(ctx, game.ID); err != nil {
		return nil, err
	}
	return s.planProfileSwitchSettled(ctx, game, target)
}

// planProfileSwitchSettled is the plan itself, once refuseUndeployable has
// passed and the backfill is settled.
func (s *Service) planProfileSwitchSettled(ctx context.Context, game *domain.Game, target string) (*SwitchPlan, error) {
	pm := s.NewProfileManager()

	targetProfile, err := pm.Get(ctx, game.ID, target)
	if err != nil {
		return nil, fmt.Errorf("profile not found: %s", target)
	}

	// The profile switched away from is the active one, decided the way
	// every deploy and purge decides it (#445 review F2): an unreadable
	// profile file refuses the switch, and a game with no single profile
	// marked active gets a switch that only marks the target.
	flags, err := readProfileFlags(s.configDir, game.ID)
	if err != nil {
		return nil, fmt.Errorf("resolving the active profile for %s: %w", game.ID, err)
	}
	if len(flags.unreadable) > 0 {
		return nil, flags.unknown()
	}
	if flags.ambiguous() {
		if err := s.checkActiveMarkWritable(game.ID, target, flags); err != nil {
			return nil, err
		}
		return &SwitchPlan{
			GameID: game.ID, To: target, FlagOnly: true,
			Warnings: []string{flagOnlyPlanNotice(flags, target)},
		}, nil
	}
	currentName, err := flags.active()
	if err != nil {
		return nil, err
	}
	// The outgoing document orders the plan; flags just read every file,
	// so a failure here is a file that vanished since (nil orders by key).
	currentProfile, err := pm.Get(ctx, game.ID, currentName)
	if err != nil {
		currentProfile = nil
	}

	if currentName == target {
		return &SwitchPlan{GameID: game.ID, From: currentName, To: target, AlreadyActive: true}, nil
	}
	if err := s.checkActiveMarkWritable(game.ID, target, flags); err != nil {
		return nil, err
	}

	// currentMods/allMods errors are ignored, matching doProfileSwitch
	// exactly (a missing/unreadable profile's mods are simply treated as
	// empty rather than aborting the plan).
	currentMods, _ := s.GetInstalledMods(ctx, game.ID, currentName)
	// Ruling 5: record the installed set this plan is being computed
	// against, so ApplyProfileSwitch can refuse it once From has moved on -
	// snapshotOf reuses currentMods rather than re-querying (see its own doc
	// comment).
	snapshot, err := s.snapshotOf(ctx, game.ID, currentMods)
	if err != nil {
		return nil, err
	}

	currentEnabled := make(map[string]*domain.InstalledMod)
	for i := range currentMods {
		if currentMods[i].Enabled {
			currentEnabled[domain.ModKey(currentMods[i].SourceID, currentMods[i].ID)] = &currentMods[i]
		}
	}

	// A mod listed twice is decided by its first reference, as the target
	// loop below and every other flow decide it (firstRefs).
	targetKeys := firstRefs(targetProfile.Mods)

	// allInstalled merges what's installed under the target profile with
	// what's installed under the current one (current wins on key
	// collision) - doProfileSwitch's "Get all installed mods (any profile)
	// to check what's available", which despite the comment only actually
	// considers these two profiles.
	allInstalled := make(map[string]*domain.InstalledMod)
	allMods, _ := s.GetInstalledMods(ctx, game.ID, target)
	// #430: the merge below is lossy on purpose - it answers "is this mod
	// available anywhere, and at what version?" - so the TARGET's own rows
	// are also kept unmerged. Whether a mod ends the switch enabled is a
	// question about the target profile's row, and reading it off a merged
	// map where the outgoing profile wins is exactly the bug: a mod both
	// profiles list took the "already enabled" path and the target profile
	// never got a row at all.
	targetInstalled := make(map[string]*domain.InstalledMod, len(allMods))
	for i := range allMods {
		targetInstalled[domain.ModKey(allMods[i].SourceID, allMods[i].ID)] = &allMods[i]
		allInstalled[domain.ModKey(allMods[i].SourceID, allMods[i].ID)] = &allMods[i]
	}
	for i := range currentMods {
		allInstalled[domain.ModKey(currentMods[i].SourceID, currentMods[i].ID)] = &currentMods[i]
	}

	var toDisable, toEnable []domain.InstalledMod
	var toInstall []domain.ModReference
	var priorVersions map[string]domain.InstalledMod // #96 - see SwitchPlan.PriorVersions
	var reinstallReasons map[string]string           // #639 - see SwitchPlan.ReinstallReasons
	var archiveGone map[string]bool                  // #644 - see SwitchPlan.archiveGone
	// disableKeys is which mods already have a ToDisable entry, so the
	// target loop below does not list one a second time under its own
	// profile (fix-round F5).
	disableKeys := make(map[string]bool)
	// liveOutgoing is the outgoing profile's row for key when that row's
	// files are what is on disk - the version an enable or install for the
	// same mod has to replace (fix round 2, R7). The outgoing profile is the
	// active one, so its enabled-and-deployed claim is the one to trust.
	liveOutgoing := func(key string) *domain.InstalledMod {
		if im, ok := currentEnabled[key]; ok && im.Deployed && !im.External {
			return im
		}
		return nil
	}
	recordPrior := func(key string, prior domain.InstalledMod) {
		if priorVersions == nil {
			priorVersions = make(map[string]domain.InstalledMod)
		}
		priorVersions[key] = prior
	}

	// Deterministic order: iterate currentMods in fromProfile's load order
	// (mods enabled but absent from fromProfile.Mods sort first by key - see
	// orderByProfile), filtered down to currentEnabled's members - not `for
	// key, im := range currentEnabled`, which iterates map order.
	externalUnchanged, managedUnchanged := 0, 0
	for _, im := range orderByProfile(currentProfile, currentMods) {
		key := domain.ModKey(im.SourceID, im.ID)
		if _, enabled := currentEnabled[key]; !enabled {
			continue
		}
		// #431: absent from the target document and listed there with the
		// off marker mean the same thing for the outgoing deployment -
		// these files must come down either way.
		ref, inTarget := targetKeys[key]
		if !inTarget || ref.Disabled {
			// #269: an external mod is never disabled by a profile switch -
			// lmm cannot unsubscribe it, and marking it disabled while the
			// game still loads it would be a lie. It is counted instead, so
			// the switch can say what it left alone.
			if im.External {
				if im.ManagedElsewhere {
					managedUnchanged++
				} else {
					externalUnchanged++
				}
				continue
			}
			toDisable = append(toDisable, im)
			disableKeys[key] = true
		}
	}

	// Deterministic order: iterate targetProfile.Mods in its own load
	// order - not `for key, ref := range targetKeys`, which iterates map
	// order - keeping the exact per-key classification logic. seenTarget
	// guards the same dedup targetKeys gave for free (a mod repeated in
	// targetProfile.Mods, which shouldn't normally happen, is only
	// classified once).
	seenTarget := make(map[string]bool, len(targetProfile.Mods))
	for _, ref := range targetProfile.Mods {
		key := domain.ModKey(ref.SourceID, ref.ModID)
		if seenTarget[key] {
			continue
		}
		seenTarget[key] = true

		im, installed := allInstalled[key]
		// #430, fix-round F6: every branch below classifies the row that
		// OWNS the state this switch has to make true - the target
		// profile's own, whenever it has one. allInstalled answers a
		// different question ("is this mod available anywhere, and at what
		// version?") and the OUTGOING profile wins its key collisions, so
		// reading a version, a FileID list or a flag off it describes the
		// wrong row: the enable then deployed the outgoing version's files
		// while the write landed on a target row that kept its own.
		row := im
		tr, hasOwn := targetInstalled[key]
		if hasOwn {
			row = tr
		}
		if ref.Todo != nil && !hasOwn {
			// #660: a collection item the target profile has left to do
			// is Finish collection's to resolve - never installed, enabled
			// from another profile's copy, or converged here, whatever the
			// outgoing profile has of it (SwitchPlan.Unresolved).
			continue
		}
		if installed && !hasOwn && !im.External && isArchiveVariant(im.Variant) {
			// #644: the row is another profile's imported archive - its
			// own custom build, never this profile's. Installed from the
			// source, over that tree when it is the live one.
			toInstall = append(toInstall, ref)
			if live := liveOutgoing(key); live != nil {
				recordPrior(key, *live)
			}
			continue
		}
		// #269: an external mod the target profile lists needs no enable
		// and no install - Steam already has it in place, whatever profile
		// is active. EITHER row saying so is enough (fix-round F8):
		// external is a fact about the mod, not about one profile's copy of
		// it, and the `default:` branch below reads the target row's other
		// two flags without re-checking this one.
		if installed && (im.External || row.External) {
			continue
		}
		// #684 review: a mod another program manages is so for the whole
		// game, whichever profile's row says it - a target that lists it
		// without a row of its own (or with only the outgoing profile's
		// ordinary one beside it) must not install or enable it over that
		// program's files.
		if managed, _ := s.db.ManagedElsewhereRow(ctx, ref.SourceID, ref.ModID, game.ID); managed != nil {
			continue
		}
		if ref.Disabled {
			// #431: the document says this mod is in the profile but off,
			// so the switch neither installs nor enables it. The one thing
			// left to do is converge a target row that still says
			// otherwise - see SwitchPlan.ToDisable for how that row gets
			// there. Fix-round F5: one mod is one entry, so this is skipped
			// when the outgoing loop already listed the same mod; that
			// entry carries the row that owns the live deployment, and
			// ApplyProfileSwitch clears the target profile's row alongside
			// it.
			if tr, ok := targetInstalled[key]; ok && !tr.External && (tr.Enabled || tr.Deployed) && !disableKeys[key] {
				toDisable = append(toDisable, *tr)
				disableKeys[key] = true
			}
			continue
		}

		live := liveOutgoing(key)
		switch {
		case !installed:
			toInstall = append(toInstall, ref)
		case (ref.Version != "" && row.Version != ref.Version) || fomodDrift(ref, row) || row.ModType != ref.ModType || fileSetDrift(ref, row):
			// #607: a row routed by another stated type than the target
			// reference's is a drift too - reinstalled by the reference's.
			// #96 convergence (and #614's FOMOD choices drift): the profile names a different version than
			// the installed row - reinstall at the profile's version
			// (downgrades included). ref is passed as-is: its own FileIDs
			// (if any) describe the TARGET version; the installed row's
			// describe the wrong one. The row being converged away from is
			// recorded in priorVersions (review finding 1) so
			// ApplyProfileSwitch's install loop can Replace a live
			// deployment instead of installing over it - the outgoing row
			// when its files are the live ones (R7), since the target row's
			// own claim says nothing about what is on disk.
			toInstall = append(toInstall, ref)
			// #639: a file-set drift at the same version says why.
			if why := reinstallReason(ref, row); why != "" {
				if reinstallReasons == nil {
					reinstallReasons = make(map[string]string)
				}
				reinstallReasons[key] = why
			}
			prior := *row
			if live != nil {
				prior = *live
			}
			if prior.Version != ref.Version || fomodDrift(ref, &prior) || prior.ModType != ref.ModType || fileSetDrift(ref, &prior) {
				recordPrior(key, prior)
			}
		case !s.GetGameCache(game).Exists(cache.Key{GameID: game.ID, SourceID: row.SourceID, ModID: row.ID, Version: row.Version, Variant: row.Variant}):
			// Cache missing - needs a redownload; preserve the installed
			// mod's own FileIDs (not the profile YAML's, which may be
			// empty or stale).
			refWithFileIDs := ref
			refWithFileIDs.FileIDs = row.FileIDs
			toInstall = append(toInstall, refWithFileIDs)
			if isArchiveVariant(row.Variant) {
				// #644: an imported archive's tree; no download is it.
				if archiveGone == nil {
					archiveGone = make(map[string]bool)
				}
				archiveGone[key] = true
			}
			// #639: another tree of the version on disk (another set of its
			// files) is in the way too.
			if live != nil && (live.Version != row.Version || live.Variant != row.Variant || filesDiffer(live.FileIDs, row.FileIDs)) {
				recordPrior(key, *live)
			}
		default:
			// Installed at the right version with its bytes in the cache,
			// so the only question left is whether it is already live under
			// the TARGET profile (#430). It is not, unless the target has a
			// row of its own that says both enabled and deployed:
			//
			//   - no row at all - the mod is installed under some other
			//     profile only, and the target needs its own row minted
			//     (ApplyProfileSwitch's ErrModNotFound fallback does that);
			//   - a disabled row - the ordinary enable;
			//   - an enabled row that is not deployed - the flag says on
			//     while the game directory does not, which a switch to this
			//     profile is exactly the moment to fix.
			//
			// This used to ask whether the mod was enabled under the
			// profile being switched AWAY from, which answered "already
			// done" for every mod the two profiles share and left the
			// target profile rowless with the files deployed.
			//
			// R7: nor is it live when the outgoing profile has a DIFFERENT
			// version on disk, whatever the target row claims - only one
			// version can be deployed, and the enable has to replace it.
			tr, hasTargetRow := targetInstalled[key]
			// #614: another tree of the same version (other FOMOD
			// choices) on disk is a drift too.
			// #607: so is a live copy routed by another stated type.
			// #639: and so is another set of the version's files.
			drifted := live != nil && (live.Version != row.Version || live.Variant != row.Variant || live.ModType != ref.ModType || filesDiffer(live.FileIDs, row.FileIDs))
			if !hasTargetRow || !tr.Enabled || !tr.Deployed || drifted {
				toEnable = append(toEnable, *row)
				if drifted {
					recordPrior(key, *live)
				}
			}
		}
	}

	// Fix-round F9: the target profile's own precondition, built from the
	// set already read above (snapshotOf, not a second query, for the
	// reason its doc comment gives - and so the game adapter has its say
	// about this profile's mods too). It records the target document's
	// markers as well (merge gate G1): the loop above enables every
	// unmarked reference over a disabled row, so a marker written before
	// the Apply - a kept backfill retried in its own slot, or another lmm -
	// makes this plan stale. The From snapshot needs none: the outgoing
	// loop reads only the TARGET's markers.
	targetSnapshot, err := s.markedSnapshotOf(ctx, game.ID, allMods, disabledKeysOf(targetProfile))
	if err != nil {
		return nil, err
	}

	// #458: the preview names each install by a version a person reads.
	s.stampRefDisplay(toInstall, nil)

	// #631: and the override changes the switch makes once To is live.
	skip := planSkipKeys(toDisable, toEnable)
	for _, ref := range toInstall {
		skip[domain.ModKey(ref.SourceID, ref.ModID)] = true
	}
	overrides := s.planOverrideChanges(ctx, game, targetProfile, skip)
	installedKeys := make(map[string]bool, len(targetInstalled))
	for key := range targetInstalled {
		installedKeys[key] = true
	}

	plan := &SwitchPlan{
		Unresolved: incompleteOf(recordedTodos(targetProfile, installedKeys)),
		GameID:     game.ID, From: currentName, To: target,
		ToDisable: toDisable, ToEnable: toEnable, ToInstall: toInstall,
		PriorVersions:             priorVersions,
		ReinstallReasons:          reinstallReasons,
		ExternalUnchanged:         externalUnchanged,
		ManagedElsewhereUnchanged: managedUnchanged,
		Overrides:                 overrides,
		NoChanges:                 len(toDisable) == 0 && len(toEnable) == 0 && len(toInstall) == 0 && !overrideChanged(overrides),
		overridesDigest:           overridesDigest(targetProfile),
		snapshot:                  snapshot,
		targetSnapshot:            targetSnapshot,
		archiveGone:               archiveGone,
	}
	// #638: the shared paths the switch hands on, named before it runs.
	plan.Handoffs = s.planSwitchHandOffs(ctx, game, plan)
	var unchecked int
	plan.Heals, unchecked = s.previewStoredFiles(ctx, game, plan.ToInstall)
	if unchecked > 0 {
		plan.Warnings = append(plan.Warnings, uncheckedStoredFilesNote(unchecked))
	}
	plan.CachePrune = s.predictCachePrune(ctx, game, switchChanges(plan))
	return plan, nil
}

// switchChanges is a switch plan's installs as prune changes, for its
// prediction (convergeChanges' rule): one that replaces the target's own
// row rolls back to that row's version, one the target has no row of is
// new, and any other is left out.
func switchChanges(plan *SwitchPlan) []pruneChange {
	var out []pruneChange
	for _, ref := range plan.ToInstall {
		key := domain.ModKey(ref.SourceID, ref.ModID)
		change := pruneChange{GameID: plan.GameID, Profile: plan.To, SourceID: ref.SourceID, ModID: ref.ModID, Version: ref.Version}
		if prior, ok := plan.PriorVersions[key]; ok && prior.ProfileName == plan.To {
			change.Previous = prior.Version
		} else if _, had := plan.targetSnapshot[key]; had || plan.targetSnapshot == nil {
			continue
		}
		out = append(out, change)
	}
	return out
}

// SwitchResult reports the outcome of ApplyProfileSwitch. As with
// DeployResult/UninstallResult, every entry below is always recorded - there
// is no verbosity concept in core.
//
//   - Notes holds every diagnostic doProfileSwitch only printed under
//     --verbose: failed Uninstall/SetModEnabled during the disable loop and
//     failed Install/SetModEnabled during the enable loop. Each entry
//     already carries its historical "Warning: " prefix, matching
//     doProfileSwitch's exact wording; a caller wanting byte-identical
//     output should print each entry to stdout ONLY under --verbose, e.g.
//     `fmt.Printf("  %s\n", n)`. Every entry is also emitted as an event
//     where it happens (SwitchDisableNote/SwitchEnableNote), so a live
//     renderer never needs this slice.
//   - Warnings holds the diagnostics that must reach the user
//     unconditionally: the install loop's refused UpsertMod
//     ("could not update profile: <err>", #294/Ruling 5's class extension,
//     Task 13b - it used to be a --verbose-only Note, mirroring
//     ProfileApplyResult.Warnings' identical #294 entry exactly), then the
//     end-of-switch merged-pak sync's warnings, or "could not sync merged
//     pak: <err>" when the sync itself failed (#197). No entry carries a
//     prefix; a caller prints each to stderr as `Warning: %s`. The install
//     loop's entry is ALSO emitted as a SwitchInstallWarning event at its
//     point of occurrence (the merged-pak ones are not), so a frontend
//     rendering the stream live must not print this slice as well.
//
// On error, the returned result carries any diagnostics/counts accumulated
// before the failure; callers should surface them alongside the error.
//   - Failed holds one InstalledRef per mod the switch could not install or
//     deploy (#470's twin): an enable whose deploy failed, or an install
//     entry, in the order it met them, the reason as data.
//     ApplyProfileSwitch returns a ProfileSwitchIncompleteError whenever it
//     is not empty.
//   - Outcomes is what the switch did with each mod, in the order it did
//     it - the per-mod record ProfileApplyResult.Outcomes carries for an
//     apply: disabled, enabled (FromProfile naming the profile whose row
//     it was), installed, replaced or failed.
type SwitchResult struct {
	Disabled  int                   `json:"disabled"`
	Enabled   int                   `json:"enabled"`
	Installed int                   `json:"installed"`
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
	// CachePruned is what the prune after the switch removed (#678): old
	// cached versions of the mods it installed. Absent when it removed
	// nothing.
	CachePruned *CachePruneSummary `json:"cache_pruned,omitempty"`
}

// ApplyProfileSwitch executes a plan produced by PlanProfileSwitch: disables
// every ToDisable mod, then enables every ToEnable mod, then downloads and
// installs every ToInstall mod, and finally calls ProfileManager.SetDefault
// to make plan.To the active profile - in that order, matching
// doProfileSwitch exactly. sink may be nil.
//
// doProfileSwitch runs no install/uninstall hooks at all (unlike
// DeployProfile/UninstallMod), so ApplyProfileSwitch doesn't either - there
// is deliberately no hook plumbing in its signature or DeployOptions-style
// options struct, since profile switch takes no CLI flags beyond the target
// profile name.
//
// plan is executed EXACTLY as given - this method never re-plans or
// re-validates it against current state. A caller that computed plan some
// time ago (e.g. to show a user a preview) and only calls this later, after
// showing that preview, accepts whatever has changed in the interim as
// already baked into plan; PlanProfileSwitch's own doc comment documents
// why speculative plans are cheap enough to discard and recompute instead.
//
// A mod it could not install or deploy does not stop it (#470's twin): it
// carries on with the rest, makes plan.To the active profile, and then
// returns the result together with a ProfileSwitchIncompleteError, so no
// frontend reports the switch as done.
func (s *Service) ApplyProfileSwitch(ctx context.Context, game *domain.Game, plan *SwitchPlan, sink EventSink) (*SwitchResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &SwitchResult{}, err
	}
	defer release()
	return s.applyProfileSwitchHeld(ctx, game, plan, sink)
}

// applyProfileSwitchHeld is ApplyProfileSwitch for a caller already
// holding the mutation slot (#666's switch after an import, planned and
// applied under one op).
func (s *Service) applyProfileSwitchHeld(ctx context.Context, game *domain.Game, plan *SwitchPlan, sink EventSink) (*SwitchResult, error) {
	result, err := s.applyProfileSwitch(ctx, game, plan, sink)
	if err == nil && !plan.AlreadyActive {
		// #630: the profile now live may override mod files the one it
		// replaced did not, and the other way round - even when the two
		// list the same mods and nothing above redeployed.
		// #631: and its overrides on game files.
		result.Warnings = append(result.Warnings, s.convergeProfileOverrides(ctx, game, plan.To)...)
	}
	if err == nil && len(result.Failed) > 0 {
		err = &ProfileSwitchIncompleteError{Profile: plan.To, Result: result}
	}
	return result, err
}

// recordFailure records a mod the switch could not install or deploy, on
// both Failed and Outcomes. version is the version it meant to deploy.
func (r *SwitchResult) recordFailure(failed InstalledRef, version string) {
	r.Failed = append(r.Failed, failed)
	r.Outcomes = append(r.Outcomes, ProfileApplyOutcome{
		SourceID: failed.SourceID, ModID: failed.ModID, Name: failed.Name,
		Version: version, Outcome: ProfileApplyFailed, Reason: failed.Reason,
	})
}

// clearRowUnderProfile clears enabled and deployed on mod's installed row
// under profileName, and returns the diagnostics to record as Notes (none,
// on the common path). "There is no such row" is the expected answer, not a
// diagnostic: the caller asks about the OTHER profile's copy of a mod
// without knowing whether one exists, and a profile that never installed it
// has nothing to clear.
func (s *Service) clearRowUnderProfile(ctx context.Context, gameID, profileName string, mod *domain.InstalledMod) []string {
	var notes []string
	if err := s.setModEnabled(ctx, mod.SourceID, mod.ID, gameID, profileName, false); err != nil {
		if errors.Is(err, domain.ErrModNotFound) {
			return nil
		}
		notes = append(notes, fmt.Sprintf("Warning: failed to update %s under %s: %v", mod.Name, profileName, err))
	}
	if err := s.setModDeployed(ctx, mod.SourceID, mod.ID, gameID, profileName, false); err != nil &&
		!errors.Is(err, domain.ErrModNotFound) {
		notes = append(notes, fmt.Sprintf("Warning: could not mark %s as not deployed under %s: %v", mod.Name, profileName, err))
	}
	return notes
}

// switchReplacement returns the prior row a switch entry for key replaces,
// and whether to replace it at all: only when that row's files are live, are
// another version or another tree of it (#614: a variant) than the one being
// deployed, and are still in the cache
// for Replace to read. Otherwise the entry is a plain Install - with a
// missing old cache entry the old version's own files cannot be told apart,
// the caveat doProfileApply shares.
//
// modType is the entry's stated mod type (#607): a live copy routed by
// another type (the same version under another profile, deployed to the
// game root where this one routes to Data/, or the other way round) is a
// replacement too, so the old routing's files are undeployed rather than
// left live beside the new ones.
func (s *Service) switchReplacement(game *domain.Game, plan *SwitchPlan, key, version, variant, modType string) (domain.InstalledMod, bool) {
	prior, ok := plan.PriorVersions[key]
	if !ok || !prior.Deployed || (prior.Version == version && prior.Variant == variant && prior.ModType == modType) {
		return prior, false
	}
	return prior, s.GetGameCache(game).Exists(cache.Key{GameID: game.ID, SourceID: prior.SourceID, ModID: prior.ID, Version: prior.Version, Variant: prior.Variant})
}

// releaseReplacedRow records that prior - a row under a profile OTHER than
// the one being switched to, whose live files a switch entry just replaced -
// no longer has a deployment: its deployed flag and its deployed-file
// ownership rows go (#183's pair). Its enabled flag stays; that profile
// still wants the mod, at its own version, and the next switch back to it
// is what puts that version back (R7). A prior row of the target profile's
// own is left to the entry's own row write. Returns the diagnostics to
// record, none on the common path.
func (s *Service) releaseReplacedRow(ctx context.Context, gameID string, plan *SwitchPlan, prior *domain.InstalledMod) []string {
	profile := prior.ProfileName
	if profile == "" {
		profile = plan.From
	}
	if profile == plan.To {
		return nil
	}
	var notes []string
	if err := s.setModDeployed(ctx, prior.SourceID, prior.ID, gameID, profile, false); err != nil && !errors.Is(err, domain.ErrModNotFound) {
		notes = append(notes, fmt.Sprintf("could not mark %s as not deployed under %s: %v", prior.Name, profile, err))
	}
	if err := s.db.DeleteDeployedFiles(ctx, gameID, profile, prior.SourceID, prior.ID); err != nil {
		notes = append(notes, fmt.Sprintf("could not clear %s's deployed files under %s: %v", prior.Name, profile, err))
	}
	return notes
}

// clearMovedFiles takes away the files of mod that the profile being left
// recorded at a place the target's deployment, just made, does not use
// (#705, Installer.uninstallMoved), and records that the profile has no
// deployment of it any more, so a switch back deploys it again. It runs
// before releaseReplacedRow forgets where those files are, and to its end
// once the target's files are in place. It returns what went wrong.
func (s *Service) clearMovedFiles(ctx context.Context, game *domain.Game, plan *SwitchPlan, fromInstaller *Installer, sourceID, modID string) []string {
	ctx = context.WithoutCancel(ctx)
	if plan.From == "" || plan.From == plan.To {
		return nil
	}
	prior, err := s.GetInstalledMod(ctx, sourceID, modID, game.ID, plan.From)
	if errors.Is(err, domain.ErrModNotFound) {
		return nil
	}
	if err != nil {
		return []string{fmt.Sprintf("could not look for old files of %s: %v", modID, err)}
	}
	if !prior.Deployed || prior.External {
		return nil
	}
	moved, err := fromInstaller.uninstallMoved(ctx, game, &prior.Mod, plan.From, plan.To)
	if err != nil {
		return []string{fmt.Sprintf("could not remove old files of %s: %v", prior.Name, err)}
	}
	if !moved {
		return nil
	}
	if err := s.setModDeployed(ctx, sourceID, modID, game.ID, plan.From, false); err != nil && !errors.Is(err, domain.ErrModNotFound) {
		return []string{fmt.Sprintf("could not mark %s as not deployed under %s: %v", prior.Name, plan.From, err)}
	}
	return nil
}

func (s *Service) applyProfileSwitch(ctx context.Context, game *domain.Game, plan *SwitchPlan, sink EventSink) (*SwitchResult, error) {
	result := &SwitchResult{}
	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}

	if plan.FlagOnly {
		return s.applyFlagOnlySwitch(ctx, game, plan, emit)
	}
	// #445 review F2: the profile this plan takes down must still be the
	// active one - an unreadable or re-flagged profile file since the plan
	// refuses it before anything moves.
	live, err := s.liveProfile(ctx, game.ID)
	if err != nil {
		return result, err
	}
	if live != plan.From {
		return result, fmt.Errorf("%w: %s is no longer the active profile of %s (%s is); plan the switch again", ErrStalePlan, plan.From, game.ID, live)
	}

	// Ruling 5: the plan is a contract about a world that may have moved.
	// First statement inside the op (ApplyProfileSwitch took beginOp just
	// above), so nothing this call does can race the re-derivation - a stale
	// plan is refused having changed nothing at all.
	if err := s.checkPlanFresh(ctx, plan.GameID, plan.From, plan.snapshot); err != nil {
		return result, err
	}
	// Fix-round F9: and the target profile's, which this flow both reads
	// (the enabled/deployed predicate) and writes (the enable loop, and the
	// disable loop's cross-profile clear below).
	if err := s.checkPlanFresh(ctx, plan.GameID, plan.To, plan.targetSnapshot); err != nil {
		return result, err
	}
	// #631 review: and To's overrides, which the plan previewed.
	if err := s.checkOverridesFresh(plan.GameID, plan.To, plan.overridesDigest); err != nil {
		return result, err
	}
	// #445 review F5: and the profile files the switch ends by writing
	// must still be writable, or it would leave To's files live with From
	// still marked active.
	if err := s.checkSwitchMarkWritable(game.ID, plan.To); err != nil {
		return result, err
	}

	// #350's opt-in auto-snapshot, of the profile being switched AWAY from
	// - that is the state a user would want back. After the freshness
	// check, before the first mutation; a failure is a warning, never a
	// refusal.
	// Both are recorded, not one or the other: since the prune ruling a
	// successful snapshot can still carry a warning (the prune that could
	// not run), and prependWarning/prependSnapshotNote both no-op on "".
	autoName, autoWarn := s.autoSnapshot(ctx, game, plan.From, OpSwitch)
	result.Warnings = prependWarning(result.Warnings, autoWarn)
	result.Notes = prependSnapshotNote(result.Notes, autoName)

	// #269: said once, up front, so the user reads it before the per-mod
	// lines rather than wondering afterwards why their Workshop items
	// followed them across the switch.
	if plan.ExternalUnchanged > 0 {
		note := fmt.Sprintf(NoteExternalProfileScope, plan.ExternalUnchanged)
		result.Notes = append(result.Notes, note)
		emit(StepEvent{Scope: Scope{Op: OpSwitch}, Phase: DeployExternalSkipped, Detail: note})
	}
	if plan.ManagedElsewhereUnchanged > 0 {
		note := fmt.Sprintf(NoteManagedElsewhereProfileScope, plan.ManagedElsewhereUnchanged)
		result.Notes = append(result.Notes, note)
		emit(StepEvent{Scope: Scope{Op: OpSwitch}, Phase: DeployExternalSkipped, Detail: note})
	}

	// #81: a switch spans two profiles that may carry different explicit
	// link methods - the disable loop undeploys the FROM profile's
	// deployments (which were made with plan.From's method), while the
	// enable and install loops deploy into plan.To.
	fromInstaller, err := s.getInstallerForProfile(ctx, game, plan.From)
	if err != nil {
		return result, err
	}
	toInstaller, err := s.getInstallerForProfile(ctx, game, plan.To)
	if err != nil {
		return result, err
	}
	// #663: nothing this flow does changes either profile's overrides (its
	// ref writes touch none, and beginOp keeps every other writer out), so
	// its deploys - and the hand-off's, placed by toInstaller - read them
	// once.
	fromInstaller.readOverridesOnce()
	toInstaller.readOverridesOnce()
	toInstaller.editsStay = true
	// #633: a path a disabled mod gives up passes to the next mod in the
	// TARGET profile's load order that stays deployed through the switch,
	// placed by the target's Installer and recorded under the target - not
	// to one the switch turns off or deploys itself.
	// The switch's own installs are left out too: each one's live row is
	// another version, which its own deploy replaces.
	s.wireSwitchHeirs(plan, fromInstaller, toInstaller)
	pm := s.NewProfileManager()

	totalDisable := len(plan.ToDisable)
	for idx := range plan.ToDisable {
		// Task 6 item d (cancel-then-drain): checked between mods, never
		// mid-file-operation - see DeployProfile's identical check.
		if err := ctx.Err(); err != nil {
			return result, err
		}

		im := plan.ToDisable[idx]
		scope := Scope{Op: OpSwitch, Index: idx + 1, Total: totalDisable, ModName: im.Name, Mod: &domain.ModReference{SourceID: im.SourceID, ModID: im.ID}}

		// #431: the entry names its own profile, because ToDisable can now
		// carry the TARGET's row as well as the outgoing one (see
		// SwitchPlan.ToDisable). An entry with no ProfileName - a plan a
		// caller built by hand - keeps the historical From scoping.
		disableProfile, disableInstaller := plan.From, fromInstaller
		if im.ProfileName == plan.To {
			disableProfile, disableInstaller = plan.To, toInstaller
		}

		if err := disableInstaller.uninstallHandingOff(ctx, game, &im.Mod, disableProfile, nil); err != nil {
			msg := fmt.Sprintf("Warning: failed to undeploy %s: %v", im.Name, err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: SwitchDisableNote, Detail: msg})
			// #471: files still in the game directory are not a disabled
			// mod. The row keeps saying enabled and deployed - so a
			// recorded-only purge of that profile, or its next switch,
			// still finds them - and the mod is a failure (#475).
			result.recordFailure(skippedRef(&im, fmt.Sprintf("undeploy failed: %v", err)), im.Version)
			continue
		}
		if err := s.setModEnabled(ctx, im.SourceID, im.ID, game.ID, disableProfile, false); err != nil {
			msg := fmt.Sprintf("Warning: failed to update %s: %v", im.Name, err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: SwitchDisableNote, Detail: msg})
		}
		// #183's pair, the one DisableMod already makes and this loop did
		// not: a row whose files just came down must stop claiming they are
		// deployed. It matters most for the target row #431 admits here,
		// whose profile is the one about to become active - but an outgoing
		// row left saying deployed = true was just as wrong, and `lmm
		// verify` had no way to tell that apart from a real deployment.
		if im.Deployed {
			if err := s.setModDeployed(ctx, im.SourceID, im.ID, game.ID, disableProfile, false); err != nil {
				msg := fmt.Sprintf("Warning: could not mark %s as not deployed: %v", im.Name, err)
				result.Notes = append(result.Notes, msg)
				emit(StepEvent{Scope: scope, Phase: SwitchDisableNote, Detail: msg})
			}
		}
		// Fix-round F5's other half. One mod is one entry, and the entry
		// carries the row that owns the live deployment - the outgoing
		// one. The profile about to become the active default can have a
		// row of its own for the same mod, and leaving it saying
		// enabled/deployed after this loop took the files down is the lie
		// #183 exists to stop: `lmm list` under the new default would show
		// a mod that is not in the game directory, and the next plan would
		// schedule the same disable again.
		if disableProfile != plan.To {
			for _, msg := range s.clearRowUnderProfile(ctx, game.ID, plan.To, &im) {
				result.Notes = append(result.Notes, msg)
				emit(StepEvent{Scope: scope, Phase: SwitchDisableNote, Detail: msg})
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
		scope := Scope{Op: OpSwitch, Index: idx + 1, Total: totalEnable, ModName: im.Name, Mod: &domain.ModReference{SourceID: im.SourceID, ModID: im.ID}}
		if im.ProfileName != plan.To {
			// #607: another profile's row; the target profile's reference
			// says where the mod deploys.
			im.ModType = statedType(s.recordedRef(ctx, game.ID, plan.To, im.SourceID, im.ID))
		}

		// R7: another version of this mod is live, so the enable replaces
		// it rather than installing beside it.
		prior, replacing := s.switchReplacement(game, plan, domain.ModKey(im.SourceID, im.ID), im.Version, im.Variant, im.ModType)
		deploy := func() error { return toInstaller.Install(ctx, game, &im.Mod, plan.To) }
		if replacing {
			deploy = func() error { return toInstaller.Replace(ctx, game, &prior.Mod, &im.Mod, plan.To) }
		}
		if err := deploy(); err != nil {
			msg := fmt.Sprintf("Warning: failed to deploy %s: %v", im.Name, err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: SwitchEnableNote, Detail: msg})
			// #470's twin: a failure, not only a --verbose note.
			result.recordFailure(skippedRef(&im, fmt.Sprintf("deploy failed: %v", err)), im.Version)
			continue
		}
		if err := s.setModEnabled(ctx, im.SourceID, im.ID, game.ID, plan.To, true); err != nil {
			if errors.Is(err, domain.ErrModNotFound) {
				// im's row lives under a different profile (PlanProfileSwitch
				// admits such mods into ToEnable), so the UPDATE-only
				// SetModEnabled matched nothing; create the target-profile row
				// so the deployment we just made isn't orphaned (#60).
				// The copy keeps the row's own settings - it is the same
				// mod the user installed, enabled under another profile -
				// and its checksums (#514, via copyRowToProfile).
				var msgs []string
				msgs, err = s.copyRowToProfile(ctx, game, im, plan.To, rowCopy{enabled: true, deployed: true, carrySettings: true})
				if err == nil {
					if cerr := s.clearPendingInstall(ctx, game.ID, plan.To, im.SourceID, im.ID); cerr != nil {
						msgs = append(msgs, fmt.Sprintf("could not clear %s's pending mark in %s: %v", im.Name, plan.To, cerr))
					}
					for _, msg := range msgs {
						msg = "Warning: " + msg
						result.Notes = append(result.Notes, msg)
						emit(StepEvent{Scope: scope, Phase: SwitchEnableNote, Detail: msg})
					}
				}
			}
			if err != nil {
				msg := fmt.Sprintf("Warning: failed to update %s: %v", im.Name, err)
				result.Notes = append(result.Notes, msg)
				emit(StepEvent{Scope: scope, Phase: SwitchEnableNote, Detail: msg})
			}
		}
		// #183's pair, and the mirror of the disable loop's own
		// setModDeployed above (fix-round F3): the files are live now, so
		// the target row has to say so. Nothing else writes it on this
		// path - Installer.Install does not touch the column, and the
		// ErrModNotFound fallback above only runs when the row is absent -
		// so without this the row kept deployed = false forever and
		// PlanProfileSwitch's "enabled AND deployed" predicate re-planned
		// the same enable on every later switch into this profile, while
		// `lmm verify`'s loader-layout repair skipped the mod for having
		// no deployment to re-link.
		if err := s.setModDeployed(ctx, im.SourceID, im.ID, game.ID, plan.To, true); err != nil {
			msg := fmt.Sprintf("Warning: could not mark %s as deployed: %v", im.Name, err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: SwitchEnableNote, Detail: msg})
		}
		for _, msg := range s.clearMovedFiles(ctx, game, plan, fromInstaller, im.SourceID, im.ID) {
			result.Warnings = append(result.Warnings, msg)
			emit(WarningEvent{Scope: scope, Phase: SwitchInstallWarning, Message: msg})
		}
		if replacing {
			for _, msg := range s.releaseReplacedRow(ctx, game.ID, plan, &prior) {
				msg = "Warning: " + msg
				result.Notes = append(result.Notes, msg)
				emit(StepEvent{Scope: scope, Phase: SwitchEnableNote, Detail: msg})
			}
		}

		result.Enabled++
		enabled := outcomeOf(&im, ProfileApplyEnabled)
		if im.ProfileName != plan.To {
			enabled.FromProfile = im.ProfileName
		}
		result.Outcomes = append(result.Outcomes, enabled)
		emit(ModEvent{Scope: scope, Phase: SwitchEnabled})
	}

	// #663: the install loop's refs in the target profile, a batch at a
	// time (#661's profileRefBatch); closed once the loop ends - done or
	// cancelled - before the active mark below rewrites the target's file,
	// and flushed by the defer should an item panic.
	refs := s.newRefBatch(pm, game.ID, plan.To)
	defer func() { _ = refs.flush() }()
	var loopErr error
	if totalInstall := len(plan.ToInstall); totalInstall > 0 {
		emit(StepEvent{Scope: Scope{Op: OpSwitch, Total: totalInstall}, Phase: SwitchInstalling})

	install:
		for idx, ref := range plan.ToInstall {
			if err := ctx.Err(); err != nil {
				loopErr = err
				break
			}

			scope := Scope{Op: OpSwitch, Index: idx + 1, Total: totalInstall, Mod: &domain.ModReference{SourceID: ref.SourceID, ModID: ref.ModID}}
			emit(ModEvent{Scope: scope, Phase: SwitchInstallingMod})

			// failed names the entry for Failed: the mod once it resolved.
			failed := InstalledRef{SourceID: ref.SourceID, ModID: ref.ModID}
			version := ref.Version
			fail := func(reason string) {
				failed.Reason = reason
				result.recordFailure(failed, version)
				emit(ModEvent{Scope: scope, Phase: SwitchInstallError, Detail: reason})
			}

			if plan.archiveGone[domain.ModKey(ref.SourceID, ref.ModID)] {
				fail(ReasonArchiveTree)
				continue
			}
			mod, err := s.GetMod(ctx, ref.SourceID, game.ID, ref.ModID)
			if err != nil {
				fail(fmt.Sprintf("failed to fetch mod: %v", err))
				continue
			}
			scope.ModName = mod.Name
			failed.Name = mod.Name

			files, stored, err := s.modFilesFrom(ctx, game, ref.SourceID, mod, ref.FileIDs) // #676
			if err != nil {
				fail(fmt.Sprintf("failed to get files: %v", err))
				continue
			}
			if len(files) == 0 {
				fail("no downloadable files")
				continue
			}

			// #662: stored ids whose main files mix versions heal to one
			// (a collection's are installed as they are), as the plan said.
			_, sel, err := reselectFresh(ctx, s, game, ref.SourceID, mod, ref.FileIDs, files, stored, func(fs []domain.DownloadableFile) (storedSelection, error) {
				return selectStoredFiles(fs, ref.FileIDs, ref.Version, ref.FromCollection, mod.Version)
			}) // #676 review
			if err != nil {
				fail(err.Error())
				continue
			}
			filesToDownload := sel.files
			for _, msg := range unpreviewedStoredFiles(sel, ref, mod.Name, plan.Heals, nil) {
				result.Warnings = append(result.Warnings, msg)
				emit(WarningEvent{Scope: scope, Phase: SwitchInstallWarning, Message: msg})
			}

			mod.Version = sel.version // #94
			version = mod.Version

			downloadedFileIDs := make([]string, 0, len(filesToDownload))
			for _, f := range filesToDownload {
				downloadedFileIDs = append(downloadedFileIDs, f.ID)
			}
			// #96 review finding 2: HasFileIDs (not bare Exists) - a version
			// directory can exist yet be only PARTIALLY populated by a
			// previous download run that broke off partway through a
			// multi-file mod; skipping the download on directory presence
			// alone would silently leave it that way forever. Round 2: the
			// check is by FILE ID (the per-file completion markers
			// commitStagedCacheWithMarker stamps), never by FileName - a
			// cache entry for an extracted archive holds member names that
			// match no DownloadableFile, so a name-based check would miss
			// every archive-based mod and redownload a complete cache.
			//
			// #614: a FOMOD mod's entry is the variant the target ref's
			// recorded choices name, and a download replays them.
			var checksums []fileChecksum // #372 - saved after the DB row below
			fx := s.fomodInputFor(ctx, game, plan.To, &ref, ref.SourceID, ref.ModID, nil)
			mod.ModType = ref.ModType // #607
			var resolved *fomodResolved
			mod.Variant = refVariant(&ref)
			// #639: another set of the version's files than its entry
			// holds has an entry of its own.
			treeKey, warm := s.fileSetEntry(ctx, s.GetGameCache(game), modCacheKey(game.ID, *mod), downloadedFileIDs, true)
			mod.Variant = treeKey.Variant
			if warm {
				if mod.Variant != "" {
					resolved = resolvedFromRef(&ref, mod.Variant)
				}
			} else {
				mod.Variant = ""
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
				results, got, err := s.downloadModFiles(ctx, s.GetGameCache(game), ref.SourceID, game, mod, filesToDownload, fx,
					modFileHooks{sink: func(int, *domain.DownloadableFile) EventSink { return progressFn }, fileSet: true})
				if err != nil {
					// Not fail(): SwitchDownloadFailed renders this
					// mod's Error line already.
					failed.Reason = fmt.Sprintf("download failed: %v", err)
					result.recordFailure(failed, version)
					emit(ModEvent{Scope: scope, Phase: SwitchDownloadFailed, Detail: failed.Reason})
					emit(StepEvent{Scope: scope, Phase: SwitchDownloadDone})
					continue
				}
				emit(StepEvent{Scope: scope, Phase: SwitchDownloadDone})
				resolved = got
				for i, file := range filesToDownload {
					checksums = appendChecksum(checksums, file.ID, results[i])
				}
			}

			// #96 convergence (review finding 1): a version-drift entry
			// whose prior installed row is actually live on disk must be
			// replaced (removing files the new version doesn't serve), not
			// just installed over - mirrors ApplyUpdate's Installer.Replace
			// semantics. prior.Deployed alone isn't enough: only Replace
			// when the OLD version's cache entry is still there for it to
			// read from (a corrupted/missing old cache falls back to a
			// bare Install, same as any other toInstall entry - Replace
			// would otherwise hard-fail with "old mod not in cache" and
			// abort convergence). The caveat, shared with the cmd twin
			// (cmd/lmm/profile.go's doProfileApply): without the old file
			// list, files the new version no longer serves stay behind as
			// stale deployments (`lmm verify` surfaces them) - strictly
			// better than failing to converge at all.
			prior, replacing := s.switchReplacement(game, plan, domain.ModKey(ref.SourceID, ref.ModID), mod.Version, mod.Variant, mod.ModType)
			if replacing {
				if err := toInstaller.Replace(ctx, game, &prior.Mod, mod, plan.To); err != nil {
					fail(fmt.Sprintf("deploy failed: %v", err))
					continue
				}
			} else if err := toInstaller.Install(ctx, game, mod, plan.To); err != nil {
				fail(fmt.Sprintf("deploy failed: %v", err))
				continue
			}

			// Save to DB. Normalize GameID to the lmm game (not the
			// source-mapped value Service.GetMod may have stamped onto
			// mod.GameID for querying the source) so every DB read, which
			// queries by the lmm game ID, can find this row again.
			installedMod := &domain.InstalledMod{
				Mod:          *mod,
				ProfileName:  plan.To,
				UpdatePolicy: domain.UpdateNotify,
				Enabled:      true,
				Deployed:     true, // review finding 3: Install/Replace above just succeeded
				FileIDs:      downloadedFileIDs,
			}
			installedMod.GameID = game.ID
			if err := s.saveInstalledMod(ctx, installedMod); err != nil {
				fail(fmt.Sprintf("save failed: %v", err))
				continue
			}

			for _, msg := range s.clearMovedFiles(ctx, game, plan, fromInstaller, mod.SourceID, mod.ID) {
				result.Warnings = append(result.Warnings, msg)
				emit(WarningEvent{Scope: scope, Phase: SwitchInstallWarning, Message: msg})
			}
			if replacing {
				for _, msg := range s.releaseReplacedRow(ctx, game.ID, plan, &prior) {
					result.Warnings = append(result.Warnings, msg)
					emit(WarningEvent{Scope: scope, Phase: SwitchInstallWarning, Message: msg})
				}
			}

			// #372: the row exists now, so what was downloaded above finally
			// has somewhere to record its checksum - without this the switch
			// left every converged file unverifiable.
			for _, msg := range s.recordFileChecksums(ctx, mod.SourceID, mod.ID, game.ID, plan.To, checksums) {
				result.Warnings = append(result.Warnings, msg)
				emit(WarningEvent{Scope: scope, Phase: SwitchInstallWarning, Message: msg})
			}

			modRef := domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, FileIDs: downloadedFileIDs}
			fomodRec := fomodRecordOf(resolved)
			if err := completeProfileWrite(ctx, func(ctx context.Context) error {
				return refs.upsert(ctx, modRef, fomodRec)
			}); err != nil {
				// Ruling 16 (A): the DB row and the deployment are already in
				// place, so the ref that completes them is written even under
				// a cancelled ctx - and the cancellation stays fatal instead
				// of being absorbed into the #294 warning below, which is for
				// a business refusal.
				if cerr := ctx.Err(); cerr != nil {
					loopErr = cerr
					break install
				}
				// #294 (Ruling 5's class extension, Task 13b): a refusal
				// here (today, only a LOCKED ref, #143) leaves the profile
				// ref unwritten while the DB row moved, so it is a Warning
				// - unconditional - not the --verbose-only note this used
				// to be, mirroring ApplyProfileApply/ApplyProfileSync's
				// identical #294 fix.
				msg := fmt.Sprintf("could not update profile: %v", err)
				result.Warnings = append(result.Warnings, msg)
				emit(StepEvent{Scope: scope, Phase: SwitchInstallWarning, Detail: msg})
			}

			result.Installed++
			installed := ProfileApplyInstalled
			if replacing {
				installed = ProfileApplyReplaced
			}
			result.Outcomes = append(result.Outcomes, outcomeOf(installedMod, installed))
			emit(ModEvent{Scope: scope, Phase: SwitchInstalled})
		}
	}
	// #663: what the loop recorded is on disk before SetDefault loads and
	// rewrites the target's file; a save that fails even on its retry is
	// the warning a failed per-item write was, naming the installed mods
	// the profile does not record.
	if err := refs.close(); err != nil {
		msg := fmt.Sprintf("could not update profile: %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(StepEvent{Scope: Scope{Op: OpSwitch}, Phase: SwitchInstallWarning, Detail: msg})
	}
	if loopErr != nil {
		return result, loopErr
	}

	if err := pm.SetDefault(ctx, game.ID, plan.To); err != nil {
		return result, fmt.Errorf("setting default profile: %w", err)
	}

	// #197 postsmoke fix: Warnings, not Notes - SwitchResult.Notes is
	// --verbose-gated in the CLI, so a sync failure here used to be
	// silent by default.
	if syncWarnings, syncErr := s.syncMergedPak(ctx, game, plan.To); syncErr != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("could not sync merged pak: %v", syncErr))
	} else {
		result.Warnings = append(result.Warnings, syncWarnings...)
	}
	// #445 gate 2, G2-1: the files it left for another game, and any
	// original it could not put back, are this flow's to report.
	s.takeCaptureWarnings(game.ID, OpSwitch, SwitchInstallWarning, &result.Warnings, nil)
	result.ReplacedFiles = s.takeReplacedFiles(game.ID)
	// #546: this deployed the profile, so it ends with what a deploy says
	// the user must still do for the mods to load (Diablo II: Resurrected's
	// -mod argument): in the result for the CLI, which prints Warnings, and
	// as an event for the web UI's job stream, as a deploy's is.
	for _, w := range s.launchAdvice(ctx, game, plan.To, true) {
		result.Warnings = append(result.Warnings, w)
		emit(WarningEvent{Scope: Scope{Op: OpSwitch}, Phase: SwitchInstallWarning, Message: w})
	}

	// #678: the old versions of what it installed go. Never fatal.
	pruned, pruneWarnings := s.pruneAfterFlow(ctx, game, changedOutcomeMods(result.Outcomes), Scope{Op: OpSwitch}, sink)
	result.CachePruned = pruned
	result.Warnings = append(result.Warnings, pruneWarnings...)

	return result, nil
}

// flagOnlyPlanNotice is a FlagOnly plan's Warnings entry: why the switch
// can only mark target, and that it does nothing else.
func flagOnlyPlanNotice(flags profileFlags, target string) string {
	why := fmt.Sprintf("none of %s is", strings.Join(flags.names, ", "))
	if len(flags.flagged) > 1 {
		why = fmt.Sprintf("%s all are", strings.Join(flags.flagged, ", "))
	}
	return fmt.Sprintf("no single profile of %s is marked active (%s), so lmm cannot tell whose mods the game directory holds: this switch only marks %s as the active profile - nothing is deployed or removed",
		flags.gameID, why, target)
}

// flagOnlyResultNotice is what a FlagOnly switch reports once it has marked
// target: the game directory is as it was, which is not the same as clean,
// and the two commands that make it target's - naming others, the game's
// other profiles, and the game, so a copied command cannot reach another
// game's profile of the same name.
func flagOnlyResultNotice(gameID, target string, others []string) string {
	msg := fmt.Sprintf("%s is now the active profile of %s, but nothing was deployed or removed: the game directory may still hold files another profile deployed. Run `lmm profile apply %s --game %s` to deploy its mods",
		target, gameID, target, gameID)
	if len(others) == 0 {
		return msg + "."
	}
	purges := make([]string, len(others))
	for i, name := range others {
		purges[i] = fmt.Sprintf("`lmm purge -p %s --game %s`", name, gameID)
	}
	list := purges[0]
	whose := others[0]
	if n := len(purges); n > 1 {
		list = strings.Join(purges[:n-1], ", ") + " and " + purges[n-1]
		whose = "each of those profiles"
	}
	return fmt.Sprintf("%s, then %s to clear the files %s recorded (a purge of a profile that is not active removes only those, and keeps what %s uses).",
		msg, list, whose, target)
}

// applyFlagOnlySwitch carries out a FlagOnly plan: it marks plan.To as the
// active profile and nothing else. A game whose profile files name one
// active profile again, or cannot all be read, refuses the plan - the first
// as stale, since a real switch is possible now.
func (s *Service) applyFlagOnlySwitch(ctx context.Context, game *domain.Game, plan *SwitchPlan, emit func(Event)) (*SwitchResult, error) {
	result := &SwitchResult{}
	flags, err := readProfileFlags(s.configDir, game.ID)
	if err != nil {
		return result, fmt.Errorf("resolving the active profile for %s: %w", game.ID, err)
	}
	if len(flags.unreadable) > 0 {
		return result, flags.unknown()
	}
	if !flags.ambiguous() {
		return result, fmt.Errorf("%w: the profiles of %s mark one active profile again; plan the switch again", ErrStalePlan, game.ID)
	}
	if err := s.checkActiveMarkWritable(game.ID, plan.To, flags); err != nil {
		return result, err
	}
	if err := s.NewProfileManager().SetDefault(ctx, game.ID, plan.To); err != nil {
		return result, fmt.Errorf("setting default profile: %w", err)
	}
	others := slices.DeleteFunc(slices.Clone(flags.names), func(n string) bool { return n == plan.To })
	msg := flagOnlyResultNotice(game.ID, plan.To, others)
	result.Warnings = append(result.Warnings, msg)
	emit(WarningEvent{Scope: Scope{Op: OpSwitch}, Phase: SwitchFlagOnly, Message: msg})
	return result, nil
}

// checkSwitchMarkWritable is checkActiveMarkWritable for the profile files
// as they are now.
func (s *Service) checkSwitchMarkWritable(gameID, target string) error {
	flags, err := readProfileFlags(s.configDir, gameID)
	if err != nil {
		return fmt.Errorf("resolving the active profile for %s: %w", gameID, err)
	}
	return s.checkActiveMarkWritable(gameID, target, flags)
}

// checkActiveMarkWritable refuses a switch to target, before it changes
// anything, when SetDefault could not then record target as the active
// profile (#445 review F5): target's file must take `is_default: true`, and
// every other marked profile's file must lose it. A switch that deployed
// target and then failed that write would leave target's files live with
// another profile still marked active - the state every guard then reads
// wrong.
func (s *Service) checkActiveMarkWritable(gameID, target string, flags profileFlags) error {
	names := []string{target}
	for _, name := range flags.flagged {
		if name != target {
			names = append(names, name)
		}
	}
	for _, name := range names {
		profile, err := config.LoadProfile(s.configDir, gameID, name)
		if err != nil {
			return err
		}
		profile.IsDefault = name == target
		if err := config.CheckProfileSave(s.configDir, profile); err != nil {
			return fmt.Errorf("cannot switch %s to %s, so nothing was changed: lmm could not record which profile is active afterwards - %w", gameID, target, err)
		}
	}
	return nil
}
