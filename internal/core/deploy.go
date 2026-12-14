// Package core provides business logic orchestration for lmm.
// deploy.go holds the deploy flow: DeployOptions/DeployResult, the
// DeployModClass readout enum, and DeployProfile with its private helpers
// (redeployFromSource, purgeForDeploy). Moved verbatim out of flows.go by
// v2 Phase 2 Unit M (#293); the purge loop it shares with PurgeProfile
// (purgeSpec/purgeMods) now lives in purge.go.
package core

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"
)

// DeployOptions configures DeployProfile.
type DeployOptions struct {
	Purge bool // --purge: undeploy every installed mod (regardless of ModID/All) before deploying, remembering which were enabled beforehand for the profile-wide selection below.

	// LinkMethod overrides the link method used for this deploy (--method).
	// nil (the zero value) means "use the profile's effective link method" via
	// Service.GetEffectiveLinkMethod. A pointer is used, rather than a bare
	// domain.LinkMethod with its zero value as the "unset" sentinel, because
	// domain.LinkMethod's zero value (LinkSymlink) is itself a valid,
	// explicit choice - it cannot double as "no override" without losing
	// the ability to explicitly request symlink. See the task report.
	LinkMethod *domain.LinkMethod

	// ModID/SourceID restrict the deploy to a single mod (`lmm deploy
	// <mod-id>`). Both empty (the default) deploys every mod in profile
	// order, subject to All. SourceID selects which source's copy of ModID
	// to deploy - the CLI's --source flag, resolved dynamically since
	// v1.22.0 (sole configured source, or an interactive prompt).
	ModID    string
	SourceID string

	All bool // --all: include disabled mods in a full-profile deploy, or allow deploying a disabled ModID.

	// Hook plumbing, mirroring UninstallOptions: DeployProfile resolves the
	// game/profile hooks and a HookRunner itself. The deploy pass runs
	// install.* hooks; the purge pass (when Purge is set) runs uninstall.*
	// hooks, matching the pre-extraction CLI's doDeploy/purgeDeployedMods
	// split.
	Force     bool // continue past a failing before_* hook (warn instead of fail)
	SkipHooks bool // run no hooks even when hooks are configured (the CLI's --no-hooks)
}

// DeployModClass classifies how a DeployDeployed mod's content reaches the
// game directory on a DeployCompile game (#255), so callers stop rendering
// merge participants - which individually deploy zero files by design
// (#197) - as ordinary per-mod deployments. Classification happens BEFORE
// the deploy loop (from enabledMergeSources), so it cannot know this sync's
// conversion outcomes yet: an opted-in pak that goes on to fail conversion
// is optimistically DeployModMerged here, and the correction is carried by
// the existing conversion-failure warning plus DeployMergeSynced's
// RawFallbacks count (issue #255's decided option (b); the stored
// fingerprint is deliberately NOT consulted pre-loop - it describes the
// previous sync, which is wrong on first deploy and after input changes).
type DeployModClass int

const (
	// DeployModIndividual (the zero value): an ordinary mod deploying its
	// own files - every mod on a non-compile game, and a loose-file mod
	// in a compile profile.
	DeployModIndividual DeployModClass = iota
	// DeployModMerged: a merge participant - its content reaches the game
	// via the profile-level merged artifact built after the deploy loop;
	// its own install step deploys nothing (native merge sources) or its
	// raw copy is claimed by the merge (converted artifacts).
	DeployModMerged
	// DeployModRaw: a convertible artifact excluded from the merge by the
	// game- or mod-level ConvertPaks opt-out (#221) - it deploys raw,
	// individually.
	DeployModRaw
	// DeployModExternal: a mod lmm TRACKS but never deploys (#269) - a
	// Steam Workshop item whose files the Steam client owns where they sit.
	// It is listed so a plan is a complete account of the profile, and it
	// links nothing: its Link and Remove are both empty, and the deploy
	// loop emits DeployExternalSkipped for it and moves on.
	DeployModExternal
	// DeployModOff: a mod the profile document marks disabled (#431) whose
	// files are still deployed. A deploy does not take files down (that is
	// `lmm profile apply`'s job), so the plan lists it as Skipped, saying
	// so, and the deploy emits DeployOffStillDeployed for it (fix round 2,
	// R9). Only a profile-wide plan without --purge or --all has one.
	DeployModOff
	// DeployModManagedElsewhere: a mod the user handed to another program
	// (#684, domain.InstalledMod.ManagedElsewhere) - external like
	// DeployModExternal, so it links nothing, but named for what it is:
	// the event's Detail is the program's label, not a Steam directory.
	DeployModManagedElsewhere
)

// deployModClassNames maps each DeployModClass to its wire name. Keep in
// declaration order.
var deployModClassNames = [...]string{
	DeployModIndividual: "individual",
	DeployModMerged:     "merged",
	DeployModRaw:        "raw",
	DeployModExternal:   "external",
	DeployModOff:        "off",
	// #684
	DeployModManagedElsewhere: "managed_elsewhere",
}

// offStillDeployedReason is why a profile-wide deploy leaves a mod the
// document switched off where it is, and what to do about it.
func offStillDeployedReason(profileName, modID string) string {
	return fmt.Sprintf("switched off in profile %q but still deployed - `lmm deploy` does not take mods down; run `lmm profile apply` to remove it, or `lmm mod enable %s` to keep it", profileName, modID)
}

// offButDeployed reports whether a profile-wide deploy without --all must
// report mod instead of deploying it: the document marks it off (#431)
// while its row still claims a deployment. External mods have none.
func offButDeployed(mod *domain.InstalledMod, docDisabled map[string]bool) bool {
	return docDisabled[domain.ModKey(mod.SourceID, mod.ID)] && mod.Deployed && !mod.External
}

// String returns the class's wire name.
func (c DeployModClass) String() string {
	if c >= 0 && int(c) < len(deployModClassNames) && deployModClassNames[c] != "" {
		return deployModClassNames[c]
	}
	return fmt.Sprintf("deploy_mod_class(%d)", int(c))
}

// MarshalText implements encoding.TextMarshaler.
func (c DeployModClass) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (c *DeployModClass) UnmarshalText(b []byte) error {
	for i, n := range deployModClassNames {
		if n == string(b) {
			*c = DeployModClass(i)
			return nil
		}
	}
	return fmt.Errorf("unknown deploy mod class %q", b)
}

// DeployResult reports the outcome of DeployProfile. As with UninstallResult
// (see its doc comment), every entry below is always recorded - there is no
// verbosity concept in core - but Warnings and Notes carry the same two
// display contracts Task 2 established:
//
//   - Warnings holds diagnostics the pre-extraction CLI printed
//     unconditionally to stderr: install.before_all/uninstall.before_all
//     (when forced), a skipped uninstall.before_each during purge,
//     install/uninstall after_each/after_all hook failures, and a
//     profile-overrides application failure. Callers should print each
//     entry to stderr, unconditionally, e.g.
//     `fmt.Fprintf(os.Stderr, "Warning: %v\n", w)`.
//   - Notes holds operational diagnostics the pre-extraction CLI only
//     printed under --verbose: a failed undeploy-before-redeploy, a failed
//     SetModLinkMethod, and a failed SetModDeployed, all per mod, plus (for
//     a --purge pass) the equivalent per-mod undeploy/SetModDeployed
//     failures from purging. Each entry already carries its historical
//     prefix ("Warning: " for the deploy-loop trio, "⚠ " for the purge
//     trio) baked into the text, matching each one's pre-extraction
//     wording; a caller wanting byte-identical pre-extraction output should
//     print each entry to stdout ONLY under --verbose, verbatim, e.g.
//     `fmt.Printf("  %s\n", n)`.
//
// Every entry in both slices is ALSO reported via the event stream at
// the exact point it is appended (DeployBeforeAllForced/DeployNote/
// DeployWarning/PurgeWarning/PurgeNote - see each DeployPhase constant's
// doc comment for which), with Detail equal to the slice entry verbatim and
// the phase itself indicating which display contract above applies. A
// caller driving its console output entirely from the event stream (as
// cmd/lmm's doDeploy does) gets pre-extraction-accurate positioning; the
// slices remain here, unconditionally, for callers that only want the
// final, order-independent summary.
//
// Skipped carries one InstalledRef per mod that did not deploy, for any
// reason (hook failure, download failure, install failure), naming the mod
// and carrying the reason as data rather than as a pre-formatted
// "<name>: <reason>" line (spec §4 - JSON carries data, never formatted
// text); the pre-extraction CLI printed each of these unconditionally as it
// happened; the DeployBeforeEachSkipped/DeployDownloadFailed/DeploySkipped
// events carry the same reason text in real time for callers that want to
// print them as they occur instead of (or in addition to) at the end.
//
// On error, the returned result carries any diagnostics accumulated before
// the failure; callers should surface them alongside the error.
type DeployResult struct {
	Deployed int            `json:"deployed"`
	Skipped  []InstalledRef `json:"skipped,omitempty"`
	Warnings []string       `json:"warnings,omitempty"`
	Notes    []string       `json:"notes,omitempty"`
	// ReplacedFiles is each mod whose files the flow kept because they were
	// replaced or changed outside lmm (#683): the game still has them, not
	// the mod's own, until they are restored (PlanRestoreReplaced). Its
	// Warnings carry the same, one line per mod. Additive; absent when
	// there are none.
	ReplacedFiles []ReplacedFiles `json:"replaced_files,omitempty"`

	// MergedArtifact/MergedMods/RawFallbacks mirror the DeployMergeSynced
	// event for callers with no event sink (#255 - a caller may pass
	// nil): the merged artifact's file name
	// (adapter.MergeCompiler.MergedArtifactName), how many mods' content it
	// carries, and how many participants fell back to an individual raw
	// deploy (failed conversion). All zero when the deploy produced/kept
	// no merged artifact: non-compile games, or a compile profile with no
	// merge participants.
	MergedArtifact string `json:"merged_artifact,omitempty"`
	MergedMods     int    `json:"merged_mods"`
	RawFallbacks   int    `json:"raw_fallbacks"`

	// Plugins is what the deploy did to the game's plugin list (#616): nil
	// on a game whose adapter manages none. Its findings are also
	// Warnings, so a reader of Warnings alone misses nothing.
	Plugins *PluginListResult `json:"plugins,omitempty"`
	// LoadOrders is what the deploy did to the game's file load-order
	// lists (#620: Cyberpunk 2077's modlist.txt); absent for a game with
	// none, and for one whose profile orders nothing.
	LoadOrders []FileLoadOrderResult `json:"load_orders,omitempty"`
}

// DeployPlan is PlanDeploy's side-effect-free description of what a deploy
// would do: which mods it would touch (in load order), which game-dir paths
// each one would link or leave removed, what a --purge pass would undeploy
// first, which hooks would run, and - on a DeployCompile game - what the
// merged artifact would carry. ApplyDeploy re-derives the same selection
// under the mutation lock and refuses a plan whose installed-mod set has
// changed since (Ruling 5).
type DeployPlan struct {
	Profile string          `json:"profile"`
	Mods    []DeployPlanMod `json:"mods"`

	// Purge lists the game-dir-relative paths a --purge pass would
	// undeploy before the deploy loop runs: each installed mod's
	// removal-direction union (deployedPathsFor), narrowed to the paths
	// actually present under game.ModPath right now (an os.Lstat check -
	// still a pure read), deduplicated and in purge order. Empty when
	// opts.Purge is false, or when opts.Purge is true but nothing
	// installed is currently deployed. A path here may well be re-linked
	// moments later by the deploy loop - purge undeploys everything
	// currently there, then the loop redeploys the selection.
	Purge []string `json:"purge"`

	// Hooks names the hooks that would actually run, in run order: the
	// uninstall.* family (the purge pass) ahead of the install.* family
	// (the deploy loop). Only configured hooks are listed, only for a pass
	// that has at least one mod to work on, and none at all under
	// SkipHooks.
	Hooks []string `json:"hooks"`

	// Merged is the DeployCompile merge readout (#255) - nil on any other
	// game, and on a compile game whose selection contributes neither a
	// merge source nor a raw fallback.
	Merged *MergePlan `json:"merged,omitempty"`

	// Overrides is every game file the deploy's override pass changes
	// (#631): the profile's overrides on files no mod ships placed or
	// updated, and a game file an override the profile no longer sets
	// put back. A mod's own overridden file (#630) is not listed: the
	// mod's redeploy places it. Additive; absent when there are none, and
	// whenever no mod is selected (the deploy then writes no override).
	Overrides []OverrideChange `json:"overrides,omitempty"`

	// Unresolved is the profile's collection items left to do (#660): the
	// deploy may run, and warns that the game may not behave as the
	// curator intended. Absent for a profile with none.
	Unresolved *CollectionIncomplete `json:"unresolved,omitempty"`

	// ReplacedFiles is each mod the deploy touches whose deployed files were
	// replaced or changed outside lmm (#683): the deploy keeps them, so
	// the game will not get the mod's own files there until they are
	// restored (PlanRestoreReplaced). Every path is listed; Note says it
	// in a sentence. Additive; absent when there are none.
	ReplacedFiles []ReplacedFiles `json:"replaced_files,omitempty"`

	// NoChanges reports that this deploy has nothing to act on at all: no
	// mod selected and no purge pass. It is NOT a claim that the deploy
	// would write no bytes - a selected mod always redeploys its files,
	// whether or not they are already on disk.
	NoChanges bool `json:"no_changes"`

	// snapshot is Ruling 5's precondition: the installed-mod set this plan
	// was computed from, re-derived and compared by ApplyDeploy.
	snapshot installedSnapshot `json:"-"`
}

// DeployPlanMod is one mod's row in a DeployPlan, in the load order the
// deploy loop walks.
type DeployPlanMod struct {
	Ref  domain.ModReference `json:"ref"`
	Name string              `json:"name"`

	// Class is the #255 readout: how this mod's content reaches the game
	// directory on a DeployCompile game. Always DeployModIndividual
	// elsewhere. Classification is optimistic in exactly the way
	// classifyCompileDeployMods documents.
	Class DeployModClass `json:"class"`

	// Link lists the game-dir-relative paths the deploy would link/copy
	// for this mod - a file under the game root (#629) spelled
	// "<game root>/..." (domain.DeployPath's String) - in cache listing order - deployableFiles' result, which
	// is precisely what Installer.Install deploys. On a DeployCompile game
	// a DeployModMerged entry's own Link is empty (#197 - it deploys zero
	// files of its own): its content reaches the game dir only via the
	// profile-level MergePlan.Artifact, written AFTER every mod's Link is
	// applied. A merge participant's contribution is therefore represented
	// EXCLUSIVELY by MergePlan, never inside any mod's Link (Task 24
	// review, Minor #2).
	Link []string `json:"link"`

	// Remove lists the game-dir-relative paths the undeploy-before-redeploy
	// step would remove and NOT put back: the removal direction's full
	// union (or, for an absent cache entry, the DB's tracked deployed
	// paths) minus Link. This is normally empty; it is non-empty exactly
	// where #210's narrowing self-heals a stale, unclaimed deployment.
	// Always empty when Redownload is set - a plan cannot enumerate files
	// it has not fetched yet.
	Remove []string `json:"remove"`

	// Redownload reports that this mod's cache entry is missing: the live
	// deploy heals this by re-downloading from source before installing,
	// so it WOULD deploy this mod (optimistically - Link just cannot be
	// enumerated without doing the fetch), not skip it. Task 24 review,
	// Important #2: this is what tells a renderer apart from a genuine
	// Skipped mod, which never deploys.
	Redownload bool `json:"redownload,omitzero"`

	// Skipped, when set, is why this mod would not deploy its files: "mod
	// not found", a disabled single-mod selection, or ReasonArchiveTree
	// (#644: its cache entry is gone, and no download rebuilds it). A selection problem
	// the pre-lift flow reported only AFTER its --purge pass is plan DATA
	// here, never a PlanDeploy error - see PlanDeploy's doc comment.
	Skipped string `json:"skipped,omitempty"`

	// ManagedBy is the program a DeployModManagedElsewhere mod is managed
	// by (#684, domain.InstalledMod.ManagedByLabel), for a renderer to
	// name. omitempty.
	ManagedBy string `json:"managed_by,omitempty"`
}

// MergePlan is the DeployCompile merge readout in plan form (#255): the
// artifact the deploy would produce, the mods whose content it would carry,
// and the mods that deploy raw instead because conversion is unavailable to
// them (the game- or mod-level ConvertPaks opt-out, #221). Names, not refs,
// because this is the same rendering vocabulary DeployMergeSynced uses.
type MergePlan struct {
	Artifact     string   `json:"artifact"`
	Sources      []string `json:"sources"`
	RawFallbacks []string `json:"raw_fallbacks"`
}

// PlanDeploy computes what DeployProfile would do for game/profileName under
// opts, without touching anything. It reads the same installed set, applies
// the same selection rules, and resolves each selected mod's deploy-direction
// files (deployableFiles) and removal-direction files (the cache union, or
// the DB's tracked paths for an absent entry) - so a frontend can show the
// exact file-level consequences of a deploy before running one.
//
// PlanDeploy deliberately does NOT fail on a selection problem. `lmm deploy
// --purge <unknown-id>` historically ran its whole purge pass - hooks,
// warnings and all - and only then failed with "mod not found"; a Plan that
// errored first would silently skip that purge. Such problems are therefore
// recorded as DeployPlanMod.Skipped entries and left for ApplyDeploy to
// raise at the historical point.
//
// A deploy acts for the game's active profile only (#445): any other
// profile is refused with ErrProfileNotActive, since the game directory
// holds the active profile's deployment.
//
// The returned plan is a snapshot: pass it to ApplyDeploy promptly, and be
// ready for ErrStalePlan if the installed set moved underneath it.
func (s *Service) PlanDeploy(ctx context.Context, game *domain.Game, profileName string, opts DeployOptions) (*DeployPlan, error) {
	return s.planDeploy(ctx, game, profileName, opts)
}

func (s *Service) planDeploy(ctx context.Context, game *domain.Game, profileName string, opts DeployOptions) (*DeployPlan, error) {
	if err := s.refuseInactive(ctx, game.ID, profileName, "deploy"); err != nil {
		return nil, err
	}
	// Read directly (not via currentInstalledSnapshot) to keep the
	// pre-lift error text ("getting installed mods: …") on this
	// reachable failure path - see planDeploy's doc comment and
	// TestPlanDeploy_InstalledModsReadFailure_PreservesHistoricalErrorText.
	installedMods, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("getting installed mods: %w", err)
	}
	// #451 F3 and #636: a moved mod_path, or a prefix the game deploys
	// into that does not resolve.
	if err := s.refuseUndeployable(ctx, game.ID); err != nil {
		return nil, err
	}
	snapshot, err := s.snapshotOf(ctx, game.ID, installedMods)
	if err != nil {
		return nil, err
	}
	plan := &DeployPlan{Profile: profileName, snapshot: snapshot}
	gameCache := s.GetGameCache(game)

	// #380: a plan's refs are built from the installed ROW, which carries no
	// lock - the lock lives on the PROFILE ref. Without this the deploy
	// preview reported locked:false for every locked mod while
	// GET /api/v1/mods reported the same mod as locked. Read once here; a
	// profile that will not load simply stamps nothing, exactly as the purge
	// pass below treats one. A mod listed twice is stamped from its first
	// copy, the one the update gate enforces (#457).
	profileRefs := map[string]domain.ModReference{}
	if profile, perr := config.LoadProfile(s.configDir, game.ID, profileName); perr == nil {
		profileRefs = firstRefs(profile.Mods)
		installedKeys := make(map[string]bool, len(installedMods))
		for _, m := range installedMods {
			installedKeys[domain.ModKey(m.SourceID, m.ID)] = true
		}
		plan.Unresolved = incompleteOf(collectionTodos(profile, installedKeys))
	}
	// stampLock marks ref locked when the profile says so. Version is
	// deliberately left as the installed row's: it is what this deploy will
	// actually link, and a preview must say that rather than the lock's
	// target when the two have drifted apart.
	stampLock := func(ref domain.ModReference) domain.ModReference {
		if profileRef, ok := profileRefs[domain.ModKey(ref.SourceID, ref.ModID)]; ok {
			ref.Locked = profileRef.Locked
		}
		return ref
	}

	// --purge pass, mirroring deployProfile's own ordering (and its nil-safe
	// profile fallback) so the listed paths come out in purge order. Reuses
	// the read above instead of re-querying the same rows.
	purgeMods := 0
	if opts.Purge {
		profile, _ := config.LoadProfile(s.configDir, game.ID, profileName)
		mods, _ := partitionExternal(orderByProfile(profile, installedMods))
		purgeMods = len(mods)
		seen := make(map[domain.DeployPath]bool)
		installer := s.getInstaller(game)
		// Read once for every mod the pass splits (#683 review).
		others, err := installer.otherGamesFor(ctx, game)
		if err != nil {
			return nil, err
		}
		for i := range mods {
			var fresh []domain.DeployPath
			for _, f := range s.deployedPathsFor(ctx, installer, game, profileName, &mods[i]) {
				if !seen[f] {
					seen[f] = true
					fresh = append(fresh, f)
				}
			}
			// #683: what the pass keeps - replaced outside lmm, another
			// game's - is not counted as removed (Replaced names the
			// former).
			remove, _, err := s.removalSplit(ctx, installer, game, profileName, &mods[i], fresh, others)
			if err != nil {
				return nil, err
			}
			for _, f := range remove {
				plan.Purge = append(plan.Purge, f.String())
			}
		}
	}

	// Selection, mirroring deployProfile's three branches. The --purge
	// variant's enabledBeforePurge map is exactly "Enabled as it stands
	// now" (a purge marks mods not-deployed, never not-enabled), so all
	// three collapse to All-or-Enabled here.
	var modsToDeploy []*domain.InstalledMod
	switch {
	case opts.ModID != "":
		mod, err := s.GetInstalledMod(ctx, opts.SourceID, opts.ModID, game.ID, profileName)
		switch {
		case err != nil:
			plan.Mods = append(plan.Mods, DeployPlanMod{
				Ref:     stampLock(domain.ModReference{SourceID: opts.SourceID, ModID: opts.ModID}),
				Name:    opts.ModID,
				Skipped: "mod not found",
			})
		case (!mod.Enabled || s.profileDisabledKeys(ctx, game.ID, profileName)[domain.ModKey(mod.SourceID, mod.ID)]) && !opts.All:
			// #431: the document marking it off is refused the same way
			// deployProfile refuses it.
			plan.Mods = append(plan.Mods, DeployPlanMod{
				Ref:     stampLock(domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version}),
				Name:    mod.Name,
				Skipped: fmt.Sprintf("mod %s is disabled - use --all to deploy disabled mods, or enable it with 'lmm mod enable %s'", mod.Name, opts.ModID),
			})
		default:
			modsToDeploy = append(modsToDeploy, mod)
		}
	default:
		mods, err := s.GetInstalledModsInProfileOrder(ctx, game.ID, profileName)
		if err != nil {
			return nil, fmt.Errorf("getting installed mods: %w", err)
		}
		// #431: deployProfile's own selection - the document marking a mod
		// off keeps it out, and one whose files are still live is listed as
		// skipped, saying why (R9), unless a --purge takes it down first.
		docDisabled := s.profileDisabledKeys(ctx, game.ID, profileName)
		for i := range mods {
			switch {
			case opts.All:
				modsToDeploy = append(modsToDeploy, &mods[i])
			case docDisabled[domain.ModKey(mods[i].SourceID, mods[i].ID)]:
				if !opts.Purge && offButDeployed(&mods[i], docDisabled) {
					plan.Mods = append(plan.Mods, DeployPlanMod{
						Ref:     stampLock(domain.ModReference{SourceID: mods[i].SourceID, ModID: mods[i].ID, Version: mods[i].Version}),
						Name:    mods[i].Name,
						Class:   DeployModOff,
						Skipped: offStillDeployedReason(profileName, mods[i].ID),
					})
				}
			case mods[i].Enabled:
				modsToDeploy = append(modsToDeploy, &mods[i])
			}
		}
	}

	// #353: one adapter resolution for the whole plan, so a games.yaml
	// naming an adapter this build does not ship fails the plan rather
	// than each mod row.
	planAdapter, err := s.AdapterFor(game)
	if err != nil {
		return nil, err
	}

	classes := s.classifyCompileDeployMods(ctx, game, profileName, modsToDeploy)
	for _, mod := range modsToDeploy {
		entry := DeployPlanMod{
			Ref:   stampLock(domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version}),
			Name:  mod.Name,
			Class: classes[domain.ModKey(mod.SourceID, mod.ID)],
		}
		// #269: an external mod is listed and links nothing. This pass is
		// unconditional and comes FIRST, ahead of the cache lookup below:
		// there is no cache entry to find, and "missing cache" must never
		// read as "re-download this" for a mod lmm never downloaded.
		if mod.External {
			entry.Class = externalDeployClass(mod)
			if mod.ManagedElsewhere {
				entry.ManagedBy = mod.ManagedByLabel()
			}
			plan.Mods = append(plan.Mods, entry)
			continue
		}
		if !gameCache.Exists(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant}) {
			if isArchiveVariant(mod.Variant) {
				// #644: no download rebuilds an imported archive's tree.
				entry.Skipped = ReasonArchiveTree
				plan.Mods = append(plan.Mods, entry)
				continue
			}
			// The deploy loop heals this by re-downloading from source and
			// then deploying it - this mod WOULD deploy, so it is not a
			// Skipped entry (Important #2). What it would then link is not
			// knowable without doing the fetch, so Link stays empty.
			entry.Redownload = true
			plan.Mods = append(plan.Mods, entry)
			continue
		}
		// One ListFiles call serves both directions: the cache's existence
		// was just confirmed above, so this mirrors deployedPathsFor's own
		// success path (its full removal-direction union IS this raw
		// listing) without listing the same entry a second time (Task 24
		// review, Minor #5).
		files, err := gameCache.ListFiles(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant})
		if err != nil {
			// A readout, never a reason to fail a plan: the deploy itself
			// would surface this as that mod's own skip reason.
			s.logger().Warn("resolving deployable files failed while planning a deploy",
				"game_id", game.ID, "profile", profileName, "mod", domain.ModKey(mod.SourceID, mod.ID), "err", err)
			plan.Mods = append(plan.Mods, entry)
			continue
		}
		link, err := deployableFilesFromListing(gameCache, planAdapter, game, modCacheKey(game.ID, mod.Mod), mod.ModType, files)
		if err != nil {
			s.logger().Warn("resolving deployable files failed while planning a deploy",
				"game_id", game.ID, "profile", profileName, "mod", domain.ModKey(mod.SourceID, mod.ID), "err", err)
			plan.Mods = append(plan.Mods, entry)
			continue
		}
		// #636: the plan refuses what its Apply would - a file the adapter
		// places in a prefix that does not resolve.
		if err := refusePrefixItems(game, link); err != nil {
			return nil, s.prefixUnresolved(game)
		}
		linked := make(map[domain.DeployPath]bool, len(link))
		entry.Link = make([]string, 0, len(link))
		for _, f := range link {
			linked[f.path] = true
			entry.Link = append(entry.Link, f.path.String())
		}
		for _, f := range deployItems(planAdapter, game, mod.ModType, files) {
			if !linked[f.path] {
				entry.Remove = append(entry.Remove, f.path.String())
			}
		}
		plan.Mods = append(plan.Mods, entry)
	}

	plan.Hooks = planDeployHooks(s.resolvedHooksForPlan(ctx, game, profileName), opts, purgeMods, len(modsToDeploy))
	plan.Merged = s.planMerge(game, plan.Mods)
	if len(plan.Mods) > 0 {
		plan.Overrides = s.planDeployOverrides(ctx, game, profileName)
	}
	plan.NoChanges = len(plan.Mods) == 0 && len(plan.Purge) == 0
	if !plan.NoChanges {
		touched := make([]domain.InstalledMod, 0, len(modsToDeploy))
		for _, m := range modsToDeploy {
			touched = append(touched, *m)
		}
		if opts.Purge {
			touched = installedMods
		}
		if plan.ReplacedFiles, err = s.replacedFilesOf(ctx, game, profileName, touched, func(r ReplacedFiles) string { return r.planNote("") }, true); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

// deployedPathsFor returns the game-dir-relative paths an Installer.Uninstall
// of mod would consider removing: installer's own removalPaths, so the
// preview and the removal walk one list (#413 fix round 4). installer is
// the one the plan's Apply would build (getInstaller: the link method does
// not change which paths are named). Best-effort - a listing failure is
// logged and reported as "nothing known", never an error that fails the
// plan.
func (s *Service) deployedPathsFor(ctx context.Context, installer *Installer, game *domain.Game, profileName string, mod *domain.InstalledMod) []domain.DeployPath {
	// #269: an external mod has no lmm-deployed files at all - nothing to
	// list, nothing to remove. Answering "nothing known" here is what keeps
	// it out of every purge preview and every removal set.
	if mod.External {
		return nil
	}
	files, err := installer.removalPaths(ctx, game, &mod.Mod, profileName)
	if err != nil {
		s.logger().Warn("listing the files a removal would take failed while planning",
			"game_id", game.ID, "mod", domain.ModKey(mod.SourceID, mod.ID), "err", err)
		return nil
	}
	return pathsOf(files)
}

// resolvedHooksForPlan is resolvedHooks for a read-only caller: hook
// resolution never actually fails (see its doc comment), and a plan has no
// business inventing an error path the flow itself does not have.
func (s *Service) resolvedHooksForPlan(ctx context.Context, game *domain.Game, profileName string) *ResolvedHooks {
	hooks, err := s.resolvedHooks(ctx, game, profileName)
	if err != nil {
		s.logger().Warn("resolving hooks failed while planning a deploy", "game_id", game.ID, "profile", profileName, "err", err)
		return ResolveHooks(game, nil)
	}
	return hooks
}

// planDeployHooks lists the hook names a deploy would run, in run order.
// A pass with nothing to work on runs none of its hooks (purgeMods == 0
// returns from purgeMods before its before_all; an empty selection returns
// from deployProfile before install.before_all), and SkipHooks suppresses
// every one of them.
func planDeployHooks(hooks *ResolvedHooks, opts DeployOptions, purgeMods, deployMods int) []string {
	if opts.SkipHooks {
		return nil
	}
	var names []string
	if opts.Purge && purgeMods > 0 {
		names = append(names, uninstallHookNames(hooks, false)...)
	}
	if deployMods > 0 {
		names = append(names, installHookNames(hooks, false)...)
	}
	return names
}

// planMerge builds the DeployCompile merge readout from the already-computed
// per-mod classes, so the plan and the DeployDeployed events a later apply
// emits cannot disagree about which mod is which. Returns nil unless this is
// a compile game whose selection actually contributes to (or is excluded
// from) a merge.
func (s *Service) planMerge(game *domain.Game, mods []DeployPlanMod) *MergePlan {
	if game.DeployMode != domain.DeployCompile {
		return nil
	}
	merged := &MergePlan{}
	for _, m := range mods {
		switch m.Class {
		case DeployModMerged:
			merged.Sources = append(merged.Sources, m.Name)
		case DeployModRaw:
			merged.RawFallbacks = append(merged.RawFallbacks, m.Name)
		case DeployModIndividual:
		}
	}
	if len(merged.Sources) == 0 && len(merged.RawFallbacks) == 0 {
		return nil
	}
	mc, err := s.adapterCompiler(game)
	if err != nil {
		// Same best-effort stance as classifyCompileDeployMods: name what
		// we can, never fail a readout.
		s.logger().Warn("resolving the compile adapter failed while planning a deploy", "game_id", game.ID, "err", err)
		return merged
	}
	merged.Artifact = mc.MergedArtifactName()
	return merged
}

// ApplyDeploy carries out plan under the mutation lock. Ruling 5: the plan's
// recorded installed-mod set is re-derived first and a mismatch is refused
// with ErrStalePlan rather than applied.
//
// The plan supplies the profile and the freshness precondition; the deploy
// itself re-derives its own selection from opts, exactly as it always has -
// which is also why a selection PlanDeploy could only record as Skipped (an
// unknown or disabled mod ID) still fails here, at the historical point,
// after any --purge pass has run and recorded its diagnostics.
//
// sink may be nil. When non-nil, it is called synchronously for every
// notable event - see DeployPhase's constants for what each one means, and
// each event type's own doc comment for the payload it carries.
func (s *Service) ApplyDeploy(ctx context.Context, game *domain.Game, plan *DeployPlan, opts DeployOptions, sink EventSink) (*DeployResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &DeployResult{}, err
	}
	defer release()
	return s.applyDeploy(ctx, game, plan, opts, sink)
}

func (s *Service) applyDeploy(ctx context.Context, game *domain.Game, plan *DeployPlan, opts DeployOptions, sink EventSink) (*DeployResult, error) {
	if plan == nil {
		return &DeployResult{}, errors.New("deploy plan is nil: call PlanDeploy first")
	}
	// #445: re-checked here, since the active profile can change between a
	// plan and its apply.
	if err := s.refuseInactive(ctx, game.ID, plan.Profile, "deploy"); err != nil {
		return &DeployResult{}, err
	}
	if err := s.checkPlanFresh(ctx, game.ID, plan.Profile, plan.snapshot); err != nil {
		return &DeployResult{}, err
	}
	// #350's opt-in auto-snapshot, after the freshness check (a refused
	// plan changes nothing, so it needs no backup) and before the first
	// mutation. Off by default; a failure is a warning on the result, never
	// a reason to refuse the deploy.
	autoName, autoWarn := s.autoSnapshot(ctx, game, plan.Profile, OpDeploy)
	result, err := s.deployProfile(ctx, game, plan.Profile, opts, sink)
	if result != nil {
		result.Warnings = prependWarning(result.Warnings, autoWarn)
		result.Notes = prependSnapshotNote(result.Notes, autoName)
	}
	return result, err
}

// prependWarning puts an auto-snapshot warning at the FRONT of a result's
// warnings: it happened before everything else the flow reports, and a
// reader scanning a warning list should not have to look past the
// operation's own diagnostics to find out the backup did not happen. An
// empty warning is a no-op.
func prependWarning(warnings []string, warning string) []string {
	if warning == "" {
		return warnings
	}
	return append([]string{warning}, warnings...)
}

// prependSnapshotNote records a successful auto-snapshot as the first note,
// for the same reason. Empty name (the feature is off) is a no-op.
func prependSnapshotNote(notes []string, name string) []string {
	if name == "" {
		return notes
	}
	return append([]string{fmt.Sprintf("recorded snapshot %s before this operation", name)}, notes...)
}

// DeployProfile redeploys the mods of a profile in profile order: an
// optional --purge pass first (undeploying every installed mod), then for
// each mod to deploy - re-downloading from source if its cache entry is
// missing - an undeploy-then-install cycle recording the effective link
// method and deployed state, and finally applying any profile overrides.
// This is a behavior-preserving extraction of the pre-extraction CLI's
// doDeploy (cmd/lmm/deploy.go) and purgeDeployedMods (cmd/lmm/purge.go's
// --purge-before-deploy variant; the standalone `lmm purge` command was
// later extracted too, as PurgeProfile, and since #61 both purges share
// purgeMods); see the task report for the exact mapping.
//
// It is PlanDeploy + ApplyDeploy in one call, under a single mutation slot,
// for callers with no prompt to show between the two (core's own flows and
// tests). Frontends plan first, render, then apply.
//
// Convenience = PlanDeploy + ApplyDeploy; kept exported for core tests and
// for frontends that want one call, even though it has no non-test caller
// today (Task 25 review Important #1; ruling recorded in the 2026-08-29
// decisions-log row of docs/plans/2026-08-27-v2-core-refactor-design.md).
//
// sink may be nil. When non-nil, it is called synchronously from this
// function for every notable event - see DeployPhase's constants for what
// each one means, and each event type's own doc comment for the payload it
// carries.
func (s *Service) DeployProfile(ctx context.Context, game *domain.Game, profileName string, opts DeployOptions, sink EventSink) (*DeployResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &DeployResult{}, err
	}
	defer release()
	plan, err := s.planDeploy(ctx, game, profileName, opts)
	if err != nil {
		return &DeployResult{}, err
	}
	return s.applyDeploy(ctx, game, plan, opts, sink)
}

// adviseLaunch appends the game adapter's launch advice (#546) to a
// deploy's result, each line a warning event too.
func (s *Service) adviseLaunch(ctx context.Context, game *domain.Game, profileName string, result *DeployResult, emit func(Event)) {
	for _, w := range s.launchAdvice(ctx, game, profileName, true) {
		result.Warnings = append(result.Warnings, w)
		emit(WarningEvent{Scope: Scope{Op: OpDeploy}, Phase: DeployWarning, Message: w})
	}
}

func (s *Service) deployProfile(ctx context.Context, game *domain.Game, profileName string, opts DeployOptions, sink EventSink) (*DeployResult, error) {
	result := &DeployResult{}
	emit := func(e Event) {
		if sink != nil {
			sink(e)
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

	var enabledBeforePurge map[string]bool
	// purgedAny: the purge pass removed at least one mod, so the deploy
	// resyncs even when it then has nothing to deploy.
	purgedAny := false
	if opts.Purge {
		mods, err := s.GetInstalledMods(ctx, game.ID, profileName)
		if err != nil {
			return result, fmt.Errorf("getting installed mods: %w", err)
		}
		// Deterministic purge order: profile.Mods order (nil-safe - an
		// unreadable profile falls back to orderByProfile's nil handling
		// rather than aborting the purge).
		profile, _ := config.LoadProfile(s.configDir, game.ID, profileName)
		mods = orderByProfile(profile, mods)
		// #269: a --purge pass undeploys lmm's own deployments, and an
		// external mod has none. enabledBeforePurge is still computed over
		// the FULL set, external mods included, because it is the deploy
		// half's selection - dropping them here would make `deploy --purge`
		// silently stop listing them.
		enabledBeforePurge = make(map[string]bool)
		for _, m := range mods {
			if m.Enabled {
				enabledBeforePurge[domain.ModKey(m.SourceID, m.ID)] = true
			}
		}
		mods, _ = partitionExternal(mods)
		if err := s.purgeForDeploy(ctx, game, profileName, mods, opts, hooks, runner, result, emit); err != nil {
			return result, fmt.Errorf("purging mods: %w", err)
		}
		purgedAny = len(mods) > 0
	}

	var linkMethod domain.LinkMethod
	if opts.LinkMethod != nil {
		linkMethod = *opts.LinkMethod
	} else {
		method, err := s.GetEffectiveLinkMethod(ctx, game, profileName)
		if err != nil {
			return result, err
		}
		linkMethod = method
	}
	installer := s.newInstallerWithLinker(game, s.getLinker(linkMethod))

	var modsToDeploy, offStillDeployed []*domain.InstalledMod
	if opts.ModID != "" {
		mod, err := s.GetInstalledMod(ctx, opts.SourceID, opts.ModID, game.ID, profileName)
		if err != nil {
			return result, fmt.Errorf("mod not found: %s", opts.ModID)
		}
		// #269: asking to deploy ONE external mod is a request lmm cannot
		// honour, so it is refused rather than silently skipped - a
		// targeted command that does nothing and says nothing is worse
		// than one that explains itself.
		if err := refuseExternal("deploy", mod, ReasonExternalNoDeploy); err != nil {
			return result, err
		}
		// #431 (fix round F7): the document marking the mod off is the same
		// statement about the same mod as the row's own flag, so it gets
		// the same answer - a refusal that names the remedy, not a silent
		// deploy. A targeted command that quietly did the opposite of what
		// the profile says is worse than one that explains itself.
		docOff := s.profileDisabledKeys(ctx, game.ID, profileName)[domain.ModKey(mod.SourceID, mod.ID)]
		if (!mod.Enabled || docOff) && !opts.All {
			return result, fmt.Errorf("mod %s is disabled - use --all to deploy disabled mods, or enable it with 'lmm mod enable %s'", mod.Name, opts.ModID)
		}
		modsToDeploy = append(modsToDeploy, mod)
	} else {
		mods, err := s.GetInstalledModsInProfileOrder(ctx, game.ID, profileName)
		if err != nil {
			return result, fmt.Errorf("getting installed mods: %w", err)
		}
		// #431 (fix round F7): the profile document is the desired state,
		// so a mod it marks off is not deployed by the profile-wide deploy
		// - the flow the web UI's Mission Control button drives - however
		// the installed row's own enabled flag reads. That drift is what
		// `profile import --force`, `snapshot restore` and a hand-edited
		// document all leave behind, and deploy was the one flow of the
		// five that still carried it into the game directory. --all is
		// unaffected: it exists to deploy mods that are switched off, and
		// overrides the marker exactly as it overrides the row's flag.
		docDisabled := s.profileDisabledKeys(ctx, game.ID, profileName)
		for i := range mods {
			var shouldDeploy bool
			switch {
			case opts.All:
				shouldDeploy = true
			case docDisabled[domain.ModKey(mods[i].SourceID, mods[i].ID)]:
				// R9: not deployed, and - when its files are live, which a
				// purge above has already changed - reported rather than
				// left silent. A deploy is not a converge run.
				if offButDeployed(&mods[i], docDisabled) {
					offStillDeployed = append(offStillDeployed, &mods[i])
				}
				shouldDeploy = false
			case enabledBeforePurge != nil:
				shouldDeploy = enabledBeforePurge[domain.ModKey(mods[i].SourceID, mods[i].ID)]
			default:
				shouldDeploy = mods[i].Enabled
			}
			if shouldDeploy {
				modsToDeploy = append(modsToDeploy, &mods[i])
			}
		}
	}

	// #269: external mods are reported and then set aside BEFORE the hook
	// and installer machinery runs. They contribute nothing to deploy, so
	// a profile of nothing but external mods must not run install hooks
	// for work that will not happen.
	modsToDeploy, externalMods := partitionExternalPtrs(modsToDeploy)
	for _, mod := range externalMods {
		emit(ModEvent{
			Scope:  Scope{Op: OpDeploy, ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}},
			Phase:  DeployExternalSkipped,
			Detail: externalDeployDetail(mod),
			Class:  externalDeployClass(mod),
		})
	}

	for _, mod := range offStillDeployed {
		reason := offStillDeployedReason(profileName, mod.ID)
		result.Skipped = append(result.Skipped, skippedRef(mod, reason))
		emit(ModEvent{
			Scope:  Scope{Op: OpDeploy, Total: len(modsToDeploy), ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}},
			Phase:  DeployOffStillDeployed,
			Detail: reason,
			Class:  DeployModOff,
		})
	}

	if len(modsToDeploy) == 0 {
		// A purge pass that removed mods changed what is deployed even
		// with nothing to deploy after it: the merged artifact and the
		// plugin list follow it (#616 re-review 2).
		if purgedAny {
			s.resyncAfterDeploy(ctx, game, profileName, result, emit)
		}
		// #546: a deploy of nothing still says what the launch needs - the
		// -mod the last deploy advised, now to be removed.
		s.adviseLaunch(ctx, game, profileName, result, emit)
		return result, nil
	}

	hookCtx := hookContextFor(game)
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.before_all", hooks.GetInstallBeforeAll()); err != nil {
		if !opts.Force {
			return result, fmt.Errorf("install.before_all hook failed: %w", err)
		}
		msg := fmt.Sprintf("install.before_all hook failed (forced): %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(HookEvent{Scope: Scope{Op: OpDeploy}, Phase: DeployBeforeAllForced, Stage: "install.before_all", Detail: msg})
	}

	// deferredWarnings holds install.after_each (per mod, in loop order)
	// and install.after_all DeployWarning events: the pre-extraction CLI
	// printed these together, AFTER the profile-overrides warning below,
	// even though both hooks run earlier in the function - see
	// DeployWarning's doc comment. Emission (and therefore printing) is
	// deferred to preserve that order; the Warnings slice itself is still
	// appended to at the natural point, unchanged.
	var deferredWarnings []Event

	// #255: on a compile game, classify each mod up front so its
	// DeployDeployed event can say whether it deploys files individually or
	// rides the merged artifact built after the loop (nil map - and
	// therefore the zero class - everywhere else).
	modClasses := s.classifyCompileDeployMods(ctx, game, profileName, modsToDeploy)

	total := len(modsToDeploy)
	for idx, mod := range modsToDeploy {
		// Task 6 item d (cancel-then-drain): checked between mods, never
		// mid-file-operation - a cancelled ctx aborts here with whatever
		// result has accumulated so far (the partial-result convention -
		// see this function's doc comment and DeployResult's).
		if err := ctx.Err(); err != nil {
			return result, err
		}

		scope := Scope{Op: OpDeploy, Index: idx + 1, Total: total, ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}}

		hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = mod.ID, mod.Name, mod.Version
		if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.before_each", hooks.GetInstallBeforeEach()); err != nil {
			reason := fmt.Sprintf("install.before_each hook failed: %v", err)
			emit(ModEvent{Scope: scope, Phase: DeployBeforeEachSkipped, Detail: reason})
			result.Skipped = append(result.Skipped, skippedRef(mod, reason))
			continue
		}

		if !s.GetGameCache(game).Exists(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant}) {
			if skipped := s.redeployFromSource(ctx, game, mod, scope, emit, result); skipped {
				continue
			}
		}

		if err := installer.Uninstall(ctx, game, &mod.Mod, profileName); err != nil {
			msg := fmt.Sprintf("Warning: undeploy %s: %v", mod.Name, err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: DeployNote, Detail: msg})
		}

		if err := installer.Install(ctx, game, &mod.Mod, profileName); err != nil {
			reason := err.Error()
			emit(ModEvent{Scope: scope, Phase: DeploySkipped, Detail: reason})
			result.Skipped = append(result.Skipped, skippedRef(mod, reason))
			continue
		}

		if err := s.setModLinkMethod(ctx, mod.SourceID, mod.ID, game.ID, profileName, linkMethod); err != nil {
			msg := fmt.Sprintf("Warning: could not update link method: %v", err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: DeployNote, Detail: msg})
		}
		if err := s.setModDeployed(ctx, mod.SourceID, mod.ID, game.ID, profileName, true); err != nil {
			msg := fmt.Sprintf("Warning: could not mark as deployed: %v", err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: DeployNote, Detail: msg})
		}

		result.Deployed++
		emit(ModEvent{Scope: scope, Phase: DeployDeployed, Class: modClasses[domain.ModKey(mod.SourceID, mod.ID)]})

		if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.after_each", hooks.GetInstallAfterEach()); err != nil {
			msg := fmt.Sprintf("install.after_each hook failed for %s: %v", mod.ID, err)
			result.Warnings = append(result.Warnings, msg)
			deferredWarnings = append(deferredWarnings, WarningEvent{Scope: scope, Phase: DeployWarning, Message: msg})
		}
	}

	// The head-of-loop check above cannot see a cancellation that lands
	// during the LAST mod's iteration, which would otherwise fall through to
	// after_all/merged-pak sync and return (result, nil) - review finding I1.
	if err := ctx.Err(); err != nil {
		return result, err
	}

	// #616: the game's plugin list is written before install.after_all, so
	// the hook sees the final Plugins.txt; syncMergedPak below reports it.
	ctx = s.syncPluginListBeforeHooks(ctx, game, profileName)

	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = "", "", ""
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.after_all", hooks.GetInstallAfterAll()); err != nil {
		msg := fmt.Sprintf("install.after_all hook failed: %v", err)
		result.Warnings = append(result.Warnings, msg)
		deferredWarnings = append(deferredWarnings, WarningEvent{Scope: Scope{Op: OpDeploy}, Phase: DeployWarning, Message: msg})
	}

	if profile, err := config.LoadProfile(s.configDir, game.ID, profileName); err == nil {
		var skipped []string
		if len(profile.Overrides) > 0 {
			skipped, err = s.applyOverrides(ctx, game, profileName, profile)
			if err != nil {
				skipped = append(skipped, err.Error())
			}
		}
		// #621: each override stands on its own, so each one refused or
		// skipped is its own warning, and the rest were written.
		for _, w := range skipped {
			msg := fmt.Sprintf("applying profile overrides: %s", w)
			result.Warnings = append(result.Warnings, msg)
			emit(WarningEvent{Scope: Scope{Op: OpDeploy}, Phase: DeployWarning, Message: msg})
		}
		// #631: and a game file an override the profile no longer sets
		// replaced goes back, while it is still lmm's write.
		for _, msg := range s.restoreDroppedOverrides(ctx, game, profileName, profile) {
			result.Warnings = append(result.Warnings, msg)
			emit(WarningEvent{Scope: Scope{Op: OpDeploy}, Phase: DeployWarning, Message: msg})
		}
	}

	// #353: the adapter's copy-once files land beside the profile's own
	// overrides, with the same semantics and at the same moment. A warning,
	// not a failure, for the reason the overrides above are: the mods are
	// already deployed.
	if err := s.applyAdapterCopyOnce(game, modsToDeploy); err != nil {
		msg := fmt.Sprintf("applying adapter files: %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: Scope{Op: OpDeploy}, Phase: DeployWarning, Message: msg})
	}

	s.resyncAfterDeploy(ctx, game, profileName, result, emit)

	// #546: what the user must still do for the deployed mods to load -
	// Diablo II: Resurrected's -mod argument - at default verbosity, as a
	// warning, in both frontends.
	s.adviseLaunch(ctx, game, profileName, result, emit)

	// Review finding 5: any capture the deploy loop or the overrides above
	// could not take becomes a result warning here - visible at default
	// verbosity, in the CLI and in the SPA, rather than only in a log the
	// default --log-level discards.
	s.takeCaptureWarnings(game.ID, OpDeploy, DeployWarning, &result.Warnings, emit)
	result.ReplacedFiles = s.takeReplacedFiles(game.ID)

	for _, w := range deferredWarnings {
		emit(w)
	}

	return result, nil
}

// redeployFromSource re-fetches mod from source and downloads its file(s)
// into the cache when DeployProfile finds the cache entry missing,
// mirroring doDeploy's cache-miss branch exactly, including its one
// preserved quirk: the freshly-fetched *domain.Mod (not the InstalledMod's
// own, possibly-stale, Mod) is what gets downloaded, while the InstalledMod
// row's own Mod is what DeployProfile installs from afterward - see the
// task report. Returns true if the mod was skipped (added to
// result.Skipped and reported via emit) and the caller must not proceed to
// undeploy/install it.
func (s *Service) redeployFromSource(ctx context.Context, game *domain.Game, mod *domain.InstalledMod, scope Scope, emit func(Event), result *DeployResult) bool {
	skip := func(reason string) bool {
		emit(ModEvent{Scope: scope, Phase: DeploySkipped, Detail: reason})
		result.Skipped = append(result.Skipped, skippedRef(mod, reason))
		return true
	}

	// #644: the row's tree is an archive no source file is; a download
	// would build another tree, never this one.
	if isArchiveVariant(mod.Variant) {
		return skip(ReasonArchiveTree)
	}

	emit(StepEvent{Scope: scope, Phase: DeployRedownloading})

	fetchedMod, err := s.GetMod(ctx, mod.SourceID, game.ID, mod.ID)
	if err != nil {
		return skip(fmt.Sprintf("failed to fetch: %v", err))
	}

	files, stored, err := s.modFilesFrom(ctx, game, mod.SourceID, fetchedMod, mod.FileIDs) // #676
	if err != nil || len(files) == 0 {
		return skip("no files available")
	}

	// #662: a row whose stored main files mix versions heals to one - a
	// collection's mod keeps the curator's files - and the deploy says so:
	// it has no plan that could have.
	fromCollection := false
	if ref := s.recordedRef(ctx, game.ID, mod.ProfileName, mod.SourceID, mod.ID); ref != nil {
		fromCollection = ref.FromCollection
	}
	// #676 review: a version a stored list lacks is looked for once in the
	// source's own.
	_, sel, err := reselectFresh(ctx, s, game, mod.SourceID, fetchedMod, mod.FileIDs, files, stored, func(fs []domain.DownloadableFile) (storedSelection, error) {
		return selectStoredFiles(fs, mod.FileIDs, mod.Version, fromCollection, mod.Version)
	})
	if err != nil {
		return skip(err.Error())
	}
	if sel.heal != nil && sel.heal.RecordedVersion != "" {
		// The heal would move the row to another version (none of the
		// copies it keeps is at the recorded one), which this deploy -
		// installing the row as recorded - cannot do.
		return skip(fmt.Sprintf("its stored main files are copies of one file at versions other than its recorded version %s - reinstall the mod at the version you want", mod.Version))
	}
	filesToDownload := sel.files
	for _, msg := range unpreviewedStoredFiles(sel, domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}, mod.Name, nil, nil) {
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: scope, Phase: DeployWarning, Message: msg})
	}

	// fetchedMod (not the InstalledMod's own mod.Mod - see this function's
	// doc comment) is what actually gets downloaded and cached below, so its
	// Version must be stamped to match the resolved file's effective version
	// (#94's convention, applied here for #96): otherwise a healed/pinned
	// version (mod.Version) that differs from the source's mod-level
	// Version - exactly the drift case this function now resolves - caches
	// under the WRONG version, and the installer.Install call that follows
	// (using the InstalledMod's own, unmodified mod.Version) fails with "mod
	// not in cache" even though the download just succeeded.
	// #662: the row's own version while any selected file carries it, so
	// a row stamped by an older rule rebuilds the entry it names.
	fetchedMod.Version = sel.version

	// #614: a FOMOD mod's tree is rebuilt from the profile's recorded
	// choices - the same tree only if they still fit and name the row's
	// own variant, which is checked after the download. A row installed
	// before FOMOD support (the plain entry, no recorded choices) is
	// rebuilt raw, exactly as it was installed (rebuildInput).
	fx := s.rebuildInput(ctx, game, mod)

	var checksums []fileChecksum // #372 - saved at the end of this function
	if err := ctx.Err(); err != nil {
		// Record the skip like every other early exit here: the caller
		// only sees `continue`, so a bare `true` on the LAST mod of the
		// profile made a cancelled deploy look successful (review
		// finding I1).
		return skip(fmt.Sprintf("cancelled: %v", err))
	}
	progressFn := func(e Event) {
		collectDownloadWarning(e, &result.Warnings)
		if forwardFetchStep(e, scope, emit) {
			return
		}
		d, ok := e.(DownloadEvent)
		if !ok || d.TotalBytes <= 0 {
			return
		}
		emit(DownloadEvent{Scope: scope, Phase: DeployDownloading, Percent: d.Percent})
	}
	// #639: a heal to another set of the version's files is checked
	// against the row's own tree, and commits to the entry that set's tree
	// is - another entry than the row's when the base entry holds another
	// set.
	healed := len(mod.FileIDs) > 0 && !sameFileIDSet(filesToDownload, mod.FileIDs)
	hooks := modFileHooks{sink: func(int, *domain.DownloadableFile) EventSink { return progressFn }, requireVariant: &mod.Variant}
	if healed {
		hooks.healFrom = mod.FileIDs
	}
	results, _, err := s.downloadModFiles(ctx, s.GetGameCache(game), mod.SourceID, game, fetchedMod, filesToDownload, fx, hooks)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return skip(fmt.Sprintf("cancelled: %v", cerr))
		}
		reason := fmt.Sprintf("download failed: %v", err)
		emit(ModEvent{Scope: scope, Phase: DeployDownloadFailed, Detail: reason})
		result.Skipped = append(result.Skipped, skippedRef(mod, reason))
		return true
	}
	for i, file := range filesToDownload {
		checksums = appendChecksum(checksums, file.ID, results[i])
	}
	if !healed && fetchedMod.Variant != mod.Variant {
		return skip(ReasonFomodReanswer)
	}

	emit(StepEvent{Scope: scope, Phase: DeployDownloadDone})

	// #139: a successful heal must outlive this deploy - persist the resolved
	// FileIDs onto the DB row (via the targeted SetModFileIDs setter, never a
	// full-row save, which would wipe fields this flow didn't load) so
	// `profile export` emits the live IDs and the next cache miss resolves
	// them directly instead of re-healing. Failure is a note, not a skip: the
	// download itself succeeded and the deploy should proceed (the same
	// non-fatal idiom as DeployProfile's SetModLinkMethod/SetModDeployed).
	// The write is skipped when the resolved set equals the stored one (no
	// heal happened - the stored IDs were simply redownloaded): SetModFileIDs
	// rewrites the installed_mod_files rows, and rewriting an unchanged set
	// would silently drop their recorded checksums.
	if !sameFileIDSet(filesToDownload, mod.FileIDs) {
		healedIDs := make([]string, 0, len(filesToDownload))
		for _, f := range filesToDownload {
			if err := ctx.Err(); err != nil {
				return skip(fmt.Sprintf("cancelled: %v", err))
			}
			healedIDs = append(healedIDs, f.ID)
		}
		// #639: the row's variant moves with its files - the entry the
		// healed set was committed to - in the same write.
		if err := s.db.SetModFileSet(ctx, mod.SourceID, mod.ID, game.ID, mod.ProfileName, healedIDs, fetchedMod.Variant); err != nil {
			msg := fmt.Sprintf("Warning: could not persist healed file IDs for %s: %v", mod.Name, err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: DeployNote, Detail: msg})
			if fetchedMod.Variant != mod.Variant {
				// The row still names its old entry, which this deploy
				// cannot install from.
				return skip(fmt.Sprintf("could not record the healed files: %v", err))
			}
		} else {
			// #639: the profile follows its row (Ruling 16: written even
			// under a cancelled ctx once the row moved), so the next apply
			// sees no file drift and reinstalls nothing.
			if err := completeProfileWrite(ctx, func(ctx context.Context) error {
				return s.NewProfileManager().healRefFileIDs(ctx, game.ID, mod.ProfileName, mod.SourceID, mod.ID, mod.FileIDs, healedIDs)
			}); err != nil {
				if cerr := ctx.Err(); cerr != nil {
					return skip(fmt.Sprintf("cancelled: %v", cerr))
				}
				msg := fmt.Sprintf("Warning: could not record healed file IDs for %s in profile %s: %v", mod.Name, mod.ProfileName, err)
				result.Notes = append(result.Notes, msg)
				emit(StepEvent{Scope: scope, Phase: DeployNote, Detail: msg})
			}
			mod.FileIDs = healedIDs
			mod.Variant = fetchedMod.Variant
		}
	}

	// #372: last, because the heal above rewrites the installed_mod_files
	// rows these checksums attach to. Without this a cache-miss redownload
	// left the row NO CHECKSUM for a file the deploy had just fetched.
	for _, msg := range s.recordFileChecksums(ctx, mod.SourceID, mod.ID, game.ID, mod.ProfileName, checksums) {
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: scope, Phase: DeployWarning, Message: msg})
	}

	return false
}

// purgeForDeploy undeploys every currently-installed mod in profileName
// before DeployProfile redeploys them, mirroring the pre-extraction CLI's
// purgeDeployedMods (used only by `lmm deploy --purge`). Since #61 it is a
// thin adapter over purgeMods - the single purge loop it shares with
// PurgeProfile (the standalone `lmm purge` command's flow). See
// DeployResult's doc comment for where each diagnostic ends up.
func (s *Service) purgeForDeploy(ctx context.Context, game *domain.Game, profileName string, mods []domain.InstalledMod, opts DeployOptions, hooks *ResolvedHooks, runner *HookRunner, result *DeployResult, emit func(Event)) error {
	return s.purgeMods(ctx, game, profileName, mods, purgeSpec{
		op:        OpDeploy,
		forDeploy: true,
		hooks:     hooks,
		runner:    runner,
		hookCtx:   hookContextFor(game),
		force:     opts.Force,
		skip:      opts.SkipHooks,
		emit:      emit,
		warnings:  &result.Warnings,
		notes:     &result.Notes,
	})
}

// orderByProfile returns mods in a stable, deterministic order for
// multi-mod operations (deploy, plan/apply): mods absent from profile.Mods
// first - sorted by "SourceID:ID" key (domain.ModKey) for a reproducible
// tie-break - followed by mods present in profile.Mods, in profile.Mods
// order. domain.Profile.Mods documents "first = lowest priority" (see its
// doc comment), so later entries in that order deploy later and win file
// conflicts; this function preserves that meaning end to end.
//
// profile may be nil - treated as an empty profile, so every mod is
// "absent" and the whole result is simply sorted by key. Callers with a
// profile that failed to load (e.g. an unreadable/missing YAML file) use
// this to stay deterministic without aborting the caller's own operation.
//
// Keys are deduplicated: a mod repeated in profile.Mods (which shouldn't
// normally happen - ReorderMods already dedupes on save) or in mods
// contributes only its single occurrence to the result, at its first
// resolved position.
func orderByProfile(profile *domain.Profile, mods []domain.InstalledMod) []domain.InstalledMod {
	byKey := make(map[string]domain.InstalledMod, len(mods))
	for _, m := range mods {
		byKey[domain.ModKey(m.SourceID, m.ID)] = m
	}

	var profileMods []domain.ModReference
	if profile != nil {
		profileMods = profile.Mods
	}

	inProfile := make(map[string]bool, len(profileMods))
	for _, ref := range profileMods {
		inProfile[domain.ModKey(ref.SourceID, ref.ModID)] = true
	}

	var unlisted []domain.InstalledMod
	for key, m := range byKey {
		if !inProfile[key] {
			unlisted = append(unlisted, m)
		}
	}
	sort.Slice(unlisted, func(i, j int) bool {
		return domain.ModKey(unlisted[i].SourceID, unlisted[i].ID) < domain.ModKey(unlisted[j].SourceID, unlisted[j].ID)
	})

	ordered := make([]domain.InstalledMod, 0, len(mods))
	ordered = append(ordered, unlisted...)

	seen := make(map[string]bool, len(profileMods))
	for _, ref := range profileMods {
		key := domain.ModKey(ref.SourceID, ref.ModID)
		if seen[key] {
			continue
		}
		seen[key] = true
		if m, ok := byKey[key]; ok {
			ordered = append(ordered, m)
		}
	}

	return ordered
}

// resyncAfterDeploy is a deploy's closing resync: the merged artifact and
// the game's plugin list (syncMergedPak, the choke point), its warnings,
// and the merged-artifact readout. It ends every deploy that changed what
// is deployed - including a `deploy --purge` whose purge removed mods and
// left nothing to deploy (#616 re-review 2), which used to return before
// it and leave a removed plugin in Plugins.txt.
func (s *Service) resyncAfterDeploy(ctx context.Context, game *domain.Game, profileName string, result *DeployResult, emit func(Event)) {
	plugins := &pluginListRecorder{}
	syncWarnings, syncErr := s.syncMergedPak(withPluginListRecorder(ctx, plugins), game, profileName)
	if syncErr != nil {
		msg := fmt.Sprintf("syncing merged pak: %v", syncErr)
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: Scope{Op: OpDeploy}, Phase: DeployWarning, Message: msg})
		return
	}
	result.Plugins = plugins.result
	result.LoadOrders = plugins.loadOrders
	for _, w := range syncWarnings {
		result.Warnings = append(result.Warnings, w)
		emit(WarningEvent{Scope: Scope{Op: OpDeploy}, Phase: DeployWarning, Message: w})
	}
	// #255: the sync succeeded, so the just-written fingerprint is the
	// authoritative record of what the merged artifact carries - report it
	// (result fields + one DeployMergeSynced event).
	s.recordMergeOutcome(ctx, game, profileName, OpDeploy, result, emit)
}
