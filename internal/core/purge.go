// Package core provides business logic orchestration for lmm.
// purge.go holds the purge flow: purgeSpec/purgeMods - THE shared purge
// loop (#61), consumed by both `lmm purge` and deploy.go's purgeForDeploy -
// plus PurgeOptions/PurgeResult and PurgeProfile. Moved verbatim out of
// flows.go by v2 Phase 2 Unit M (#293), completing the split deploy.go's
// header comment anticipated.
package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// purgeSpec parameterizes purgeMods' two consumers: purgeForDeploy
// (deploy --purge) and PurgeProfile (lmm purge). Every historical
// divergence between the pre-#61 copies (purgeDeployedMods vs doPurge) is
// an explicit forDeploy branch at its point of occurrence inside
// purgeMods, each pinned by a named test - see the branch comments.
// warnings/notes point into the consumer's result slices; skipped/purged
// are purge-command-only (nil in deploy mode, which neither counts
// successes nor tracks per-mod failures).
type purgeSpec struct {
	uninstall bool // PurgeProfile --uninstall; always false for deploy
	forDeploy bool

	// op is the calling flow's operation, stamped onto every event this
	// loop emits: OpDeploy for purgeForDeploy, OpPurge for PurgeProfile.
	op Op

	hooks   *ResolvedHooks
	runner  *HookRunner
	hookCtx HookContext
	force   bool
	skip    bool // SkipHooks: run no hooks even when hooks/runner are set

	emit     func(Event)
	warnings *[]string
	notes    *[]string
	skipped  *[]InstalledRef
	purged   *int
	// kept receives the paths the loop left for another game (purge
	// command only; nil in deploy mode, which reports them as warnings).
	kept *[]PurgeKeptPath
	// beforeAfterAll, when set, runs once every mod is removed and just
	// before the uninstall.after_all hook: the purge command puts the
	// game's plugin list back there, so the hook sees the final file
	// (#616).
	beforeAfterAll func()
}

// purgeMods is THE purge loop (#61): the one shared implementation of
// "undeploy every mod in mods", consumed via purgeForDeploy and
// PurgeProfile. An empty mods slice returns immediately - no hooks, no
// events. Cancellation is honored between mods and during a mod's file
// removal; the caller's accumulated result travels back through the spec's
// pointers (partial-result convention).
func (s *Service) purgeMods(ctx context.Context, game *domain.Game, profileName string, mods []domain.InstalledMod, spec purgeSpec) error {
	if len(mods) == 0 {
		return nil
	}

	hookCtx := spec.hookCtx
	if err := runHook(ctx, spec.skip, spec.runner, &hookCtx, "uninstall.before_all", spec.hooks.GetUninstallBeforeAll()); err != nil {
		if !spec.force {
			return fmt.Errorf("uninstall.before_all hook failed: %w", err)
		}
		msg := fmt.Sprintf("uninstall.before_all hook failed (forced): %v", err)
		*spec.warnings = append(*spec.warnings, msg)
		spec.emit(HookEvent{Scope: Scope{Op: spec.op}, Phase: DeployBeforeAllForced, Stage: "uninstall.before_all", Detail: msg})
	}

	installer, err := s.getInstallerForProfile(ctx, game, profileName)
	if err != nil {
		return err
	}
	installer.keepReplacedLinks = spec.op == OpPurge // #469
	spec.emit(StepEvent{Scope: Scope{Op: spec.op, Total: len(mods)}, Phase: DeployPurging})

	// deferredWarnings holds uninstall.after_each (per mod, in loop order)
	// and uninstall.after_all PurgeWarning events: both pre-#61 copies
	// accumulated these during/after the loop and only printed them
	// together, via printHookWarnings, once the whole loop had finished -
	// so emission is deferred to right after the loop, mirroring that.
	var deferredWarnings []Event

	// The paths this purge actually removed, accumulated across the loop:
	// #415's bounded prune runs ONCE at the end over the whole set, which
	// is what the single trailing CleanupEmptyDirs has always been. Doing
	// it per mod would be equivalent but would re-read the same directories
	// once per mod.
	var removed []domain.DeployPath

	total := len(mods)
	for idx, mod := range mods {
		if err := ctx.Err(); err != nil {
			return err
		}

		// scope is this mod's event scope: purge-command mode carries
		// Index/Total (a progress denominator for callers); deploy mode
		// keeps its historical event shape (mod name/ID only).
		scope := Scope{Op: spec.op, ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}}
		if !spec.forDeploy {
			scope.Index, scope.Total = idx+1, total
		}

		hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = mod.ID, mod.Name, mod.Version
		if err := runHook(ctx, spec.skip, spec.runner, &hookCtx, "uninstall.before_each", spec.hooks.GetUninstallBeforeEach()); err != nil {
			// Divergence 1 of 4 (#61) - both sides skip the mod (it stays
			// deployed) but report differently. Deploy: a Warning with the
			// "during purge (not purged)" wording, pinned by
			// TestService_DeployProfile_PurgeBeforeEachSkip_WarningTextExact.
			// Purge: a Skipped entry (doPurge's failed++) + PurgeModSkipped,
			// pinned by TestService_PurgeProfile_BeforeEachSkip_*.
			if spec.forDeploy {
				msg := fmt.Sprintf("uninstall.before_each hook failed for %s during purge (not purged): %v", mod.Name, err)
				*spec.warnings = append(*spec.warnings, msg)
				spec.emit(WarningEvent{Scope: scope, Phase: PurgeWarning, Message: msg})
			} else {
				detail := fmt.Sprintf("uninstall.before_each hook failed: %v", err)
				*spec.skipped = append(*spec.skipped, skippedRef(&mod, detail))
				spec.emit(ModEvent{Scope: scope, Phase: PurgeModSkipped, Detail: detail})
			}
			continue
		}

		modRemoved, held, err := installer.uninstall(ctx, game, &mod.Mod, profileName, nil)
		removed = append(removed, modRemoved...)
		// #445 gate 2, G2-1: the purge command reports what it left for
		// another game as a recorded-only purge does; deploy's pass puts it
		// on the deploy's Warnings.
		for _, h := range held {
			switch {
			case spec.kept == nil:
				installer.reportHeld(&mod.Mod, h)
			case h.userReason != "":
				*spec.kept = append(*spec.kept, keptPathOf(h.path, PurgeKeptPath{Reason: PurgeKeptUserFile, Note: h.userReason}))
			default:
				*spec.kept = append(*spec.kept, keptPathOf(h.path, PurgeKeptPath{Reason: PurgeKeptOtherGame, Games: h.games}))
			}
		}
		if err != nil {
			// Cancellation is not a best-effort file-removal failure. The
			// uninstall may have stopped partway through this mod, so leave
			// its installed/profile ownership intact and let a rerun reconcile
			// the retained deployed-file rows (#481).
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			// Best-effort: files may have been manually removed.
			msg := fmt.Sprintf("⚠ %s - %v", mod.Name, err)
			*spec.notes = append(*spec.notes, msg)
			spec.emit(StepEvent{Scope: scope, Phase: PurgeNote, Detail: msg})
		}

		// Divergence 4 of 4 (#61): --uninstall (purge-command-only)
		// deletes the DB record and profile-YAML entry; everything else
		// marks the record not-deployed. A record-delete failure skips the
		// rest of the mod (doPurge's failed++ + continue), including its
		// after_each hook and PurgeModPurged.
		if spec.uninstall {
			if err := s.deleteInstalledMod(ctx, mod.SourceID, mod.ID, game.ID, profileName); err != nil {
				msg := fmt.Sprintf("⚠ %s - failed to remove record: %v", mod.Name, err)
				*spec.notes = append(*spec.notes, msg)
				spec.emit(StepEvent{Scope: scope, Phase: PurgeNote, Detail: msg})
				*spec.skipped = append(*spec.skipped, skippedRef(&mod, fmt.Sprintf("failed to remove record: %v", err)))
				continue
			}
			// Ruling 16 (A): the record delete above already committed, so
			// the ref removal that completes it finishes regardless of
			// cancellation; the cancellation itself then ends the loop.
			if err := completeProfileWrite(ctx, func(ctx context.Context) error {
				return s.NewProfileManager().RemoveMod(ctx, game.ID, profileName, mod.SourceID, mod.ID)
			}); err != nil {
				if cerr := ctx.Err(); cerr != nil {
					return cerr
				}
				msg := fmt.Sprintf("Note: %s - %v", mod.Name, err)
				*spec.notes = append(*spec.notes, msg)
				spec.emit(StepEvent{Scope: scope, Phase: PurgeNote, Detail: msg})
			}
		} else {
			if err := s.setModDeployed(ctx, mod.SourceID, mod.ID, game.ID, profileName, false); err != nil {
				msg := fmt.Sprintf("⚠ %s - failed to mark as not deployed: %v", mod.Name, err)
				*spec.notes = append(*spec.notes, msg)
				spec.emit(StepEvent{Scope: scope, Phase: PurgeNote, Detail: msg})
			}
		}

		if err := runHook(ctx, spec.skip, spec.runner, &hookCtx, "uninstall.after_each", spec.hooks.GetUninstallAfterEach()); err != nil {
			// Divergence 2 of 4 (#61): deploy attributes by mod ID
			// (pinned by TestService_DeployProfile_PurgeAfterEachWarning_
			// UsesModID), purge by mod NAME (doPurge purge.go's historical
			// wording, pinned by TestService_PurgeProfile_AfterHookFailures_*).
			attr := mod.Name
			if spec.forDeploy {
				attr = mod.ID
			}
			msg := fmt.Sprintf("uninstall.after_each hook failed for %s: %v", attr, err)
			*spec.warnings = append(*spec.warnings, msg)
			deferredWarnings = append(deferredWarnings, WarningEvent{Scope: scope, Phase: PurgeWarning, Message: msg})
		}

		// Divergence 3 of 4 (#61): only the purge command counts and
		// announces per-mod completion (doPurge's "✓"/succeeded++); the
		// deploy pass's event stream stays byte-identical to pre-#61.
		if !spec.forDeploy {
			*spec.purged++
			spec.emit(ModEvent{Scope: scope, Phase: PurgeModPurged})
		}
	}

	if spec.beforeAfterAll != nil {
		spec.beforeAfterAll()
	}
	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = "", "", ""
	if err := runHook(ctx, spec.skip, spec.runner, &hookCtx, "uninstall.after_all", spec.hooks.GetUninstallAfterAll()); err != nil {
		msg := fmt.Sprintf("uninstall.after_all hook failed: %v", err)
		*spec.warnings = append(*spec.warnings, msg)
		deferredWarnings = append(deferredWarnings, WarningEvent{Scope: Scope{Op: spec.op}, Phase: PurgeWarning, Message: msg})
	}

	for _, w := range deferredWarnings {
		spec.emit(w)
	}

	cleanupRemoved(ctx, s.db, s.logger(), game, s.adapterOrNil(game), removed)
	spec.emit(StepEvent{Scope: Scope{Op: spec.op}, Phase: PurgeComplete})
	return nil
}

// PurgePlan is PlanPurge's side-effect-free description of what `lmm purge`
// would do: exactly which installed mods would be undeployed, whether their
// records go with them, and which hooks would run. Mods IS the set ApplyPurge
// purges - a frontend counts it in its confirmation prompt and hands the same
// object back, so the number shown and the number purged cannot disagree.
// ApplyPurge refuses a plan whose installed-mod set has changed since
// (Ruling 5).
type PurgePlan struct {
	Profile string `json:"profile"`

	// Mods is the profile's installed set, in GetInstalledMods' order -
	// the read the CLI used to do itself before prompting. Empty for a
	// profile with nothing installed, which is the frontend's "No mods
	// installed" early-out (PurgeProfile itself returns immediately for an
	// empty set: no hooks, no events).
	Mods []domain.InstalledMod `json:"mods"`

	// Uninstall echoes PurgeOptions.Uninstall: true also deletes each
	// purged mod's DB record and profile-YAML entry.
	Uninstall bool `json:"uninstall"`

	// Hooks names the uninstall.* hooks that would actually run, in run
	// order. Only configured hooks are listed, none at all under SkipHooks,
	// and none for an empty Mods set.
	Hooks []string `json:"hooks"`

	// External names every EXTERNAL mod in the profile (#269) - a Steam
	// Workshop item lmm tracks but never deploys - by display name. They
	// are absent from Mods because a purge does not touch them at all;
	// naming them here is how the preview says what it will NOT do, rather
	// than leaving the user to notice the count is short.
	External []string `json:"external,omitempty"`
	// ManagedElsewhere names the mods managed by another program (#684),
	// by display name: absent from Mods for External's reason - a purge
	// never touches their files or their tracking - and listed apart from
	// External because another program, not Steam, keeps them. omitempty.
	ManagedElsewhere []string `json:"managed_elsewhere,omitempty"`

	// MergedArtifact is what purgeMergedPak would do to the profile's
	// merged artifact on a DeployCompile game - an effect Mods cannot
	// express, since exmodz mods have no per-mod deployment of their own
	// (#197 I2). Always a removal when set; nil when the game does not
	// deploy by compilation, and nil when there is no deployed artifact to
	// remove (Ruling 8). See mergedArtifactEffectForPurge. omitzero
	// (phase-end review Minor 7): a non-compile game's plan omits the key
	// entirely instead of carrying merged_artifact: null, matching this
	// phase's own not-applicable-is-absent convention (convert_paks,
	// auth, cache_path, updated_at).
	MergedArtifact *MergedArtifactEffect `json:"merged_artifact,omitzero"`

	// RecordedOnly is set when Profile is not the game's active profile
	// (#445). The game directory holds the active profile's mods, so such a
	// purge is a cleanup of what Profile itself put there: it removes the
	// paths in Remove - the ones Profile has a deployed-file record for and
	// nothing else still claims, and the ones whose file is already gone -
	// and nothing else. A path it may not remove (PurgeKeptReason) is left
	// and listed in Kept; Profile's record of it goes unless it is kept as
	// PurgeKeptListed (PurgeKeptReason.DropsRecord), so every purge the
	// mod_path refusal names can clear the records it counts (#427), or the
	// refusal names what records the file under the active profile. It
	// runs no hooks, removes no mod records or profile entries (--uninstall
	// is refused with ErrProfileNotActive), and leaves a merged artifact to
	// the paths Profile recorded. Mods is then the installed mods with a
	// path in Remove or a record that goes.
	RecordedOnly bool `json:"recorded_only,omitzero"`
	// ActiveProfile names the game's active profile when RecordedOnly is
	// set.
	ActiveProfile string `json:"active_profile,omitempty"`
	// Remove is the paths a RecordedOnly purge removes, relative to the
	// game's mod directory, in path order - a file under the game root
	// (#629) spelled "<game root>/..." (domain.DeployPath's String), since
	// a list of strings has no room for a root beside each path.
	Remove []string `json:"remove,omitempty"`
	// Kept is the paths a RecordedOnly purge leaves, and why - and, for a
	// purge of the active profile, the files under a mod_path the game no
	// longer uses (#451) that it leaves (each with ModPath).
	Kept []PurgeKeptPath `json:"kept,omitempty"`
	// Unshipped is the paths in Remove whose mod the active profile lists
	// at a version that does not ship them (#469).
	Unshipped []PurgeUnshippedPath `json:"unshipped,omitempty"`
	// Stranded is the files Profile deployed under a mod_path the game no
	// longer uses (#451) that this purge removes from where they were
	// deployed, in path order - so a frontend can say which files go, even
	// when no installed mod is left to name them (#466 review F2). A
	// RecordedOnly purge lists them in Remove as well.
	Stranded []PurgeStrandedPath `json:"stranded,omitempty"`

	// snapshot is Ruling 5's precondition: the installed-mod set this plan
	// was computed from, re-derived and compared by ApplyPurge.
	snapshot installedSnapshot `json:"-"`
	// root is the game's mod_path (recordRoot) the plan was computed
	// against: its paths, and which of them are stranded, are relative to
	// it (#466 re-review R2).
	root string
	// removeSet is Remove as the deployed paths ApplyPurge matches by
	// (#629): root and relative path, never Remove's display spelling.
	removeSet map[domain.DeployPath]bool
}

// removeKeys is the deployed paths p's Remove names: removeSet, or - for a
// plan built by hand rather than by PlanPurge - Remove's entries read back
// from their display spelling (domain.ParseDisplayDeployPath), so a
// "<game root>/x" entry names the game-root file, as PlanPurge spelled it.
func (p *PurgePlan) removeKeys() map[domain.DeployPath]bool {
	if p.removeSet != nil {
		return p.removeSet
	}
	keys := make(map[domain.DeployPath]bool, len(p.Remove))
	for _, r := range p.Remove {
		keys[domain.ParseDisplayDeployPath(r)] = true
	}
	return keys
}

// PurgeKeptPath is a path a recorded-only purge (#445) leaves in place, and
// the first reason it found to (PurgeKeptReason). The purged profile's
// record of it goes too, unless the reason keeps it (Reason.DropsRecord).
type PurgeKeptPath struct {
	// Path is relative to Root, in slash form.
	Path string `json:"path"`
	// Root is the game directory Path is relative to: absent for the
	// mod_path, "install_path" for a file deployed under the game root
	// (#629). A frontend shows the latter as "<game root>/<path>".
	Root   domain.DeployRoot `json:"root,omitzero"`
	Reason PurgeKeptReason   `json:"reason"`
	// Profiles names the other profiles recording the path
	// (PurgeKeptRecorded), or the active profile listing its mod
	// (PurgeKeptListed).
	Profiles []string `json:"profiles,omitempty"`
	// Games names the other games recording the path (PurgeKeptOtherGame).
	Games []string `json:"games,omitempty"`
	// Note says, as a clause, why a PurgeKeptUserFile path is the user's
	// when the adapter is not the reason: a copy or hardlink whose content
	// is no longer what lmm deployed (#466), or a regular file where lmm
	// deployed a link - the user's replacement of it (#469).
	Note string `json:"note,omitempty"`
	// ModPath is the mod_path Path is under, when that is not the game's
	// current one (#451): the purge was clearing files deployed before the
	// mod_path changed.
	ModPath string `json:"mod_path,omitempty"`
}

// DeployPath is the deployed path k names: Path under Root.
func (k PurgeKeptPath) DeployPath() domain.DeployPath {
	return domain.DeployPath{Root: k.Root, Rel: filepath.FromSlash(k.Path)}
}

// keptPathOf is k reporting p: its Path and Root set from p.
func keptPathOf(p domain.DeployPath, k PurgeKeptPath) PurgeKeptPath {
	k.Path, k.Root = relOf(p), rootOf(p)
	return k
}

// replacedLinkNote explains a link the user replaced, shared by purge's kept
// path and the deployed-identity judge that protects every deploy (#483).
const replacedLinkNote = "lmm's link was replaced " + replacedOutside

// PurgeStrandedPath is a file a purge removes from a mod_path the game no
// longer uses (#451): Path relative to ModPath, the mod_path it was
// deployed under.
type PurgeStrandedPath struct {
	Path string `json:"path"`
	// Root is PurgeKeptPath.Root's: absent for the mod_path,
	// "install_path" for a game-root file (#629).
	Root    domain.DeployRoot `json:"root,omitzero"`
	ModPath string            `json:"mod_path"`
}

// DeployPath is the deployed path st names: Path under Root.
func (st PurgeStrandedPath) DeployPath() domain.DeployPath {
	return domain.DeployPath{Root: st.Root, Rel: filepath.FromSlash(st.Path)}
}

// HasWork reports whether applying p would change anything: a mod to
// purge, a file to remove, or a record to drop.
func (p *PurgePlan) HasWork() bool {
	if len(p.Mods) > 0 || len(p.Remove) > 0 || len(p.Stranded) > 0 {
		return true
	}
	for _, k := range p.Kept {
		if k.Reason.DropsRecord() {
			return true
		}
	}
	return false
}

// PurgeKeptReason is why a recorded-only purge left a path the purged
// profile recorded. A path is removed only on proof that it is that
// profile's and nothing else anyone wants live (#445 review), so each of
// these keeps its file.
//
// A path is decided in this order (#445 audit, final gate F-A), and the
// first answer holds:
//
//  1. its file is already gone: nothing is kept, and the record goes (the
//     path is in PurgePlan.Remove);
//  2. PurgeKeptUserFile - the adapter's route, or (#466) a copy or
//     hardlink whose content is no longer what lmm deployed;
//  3. PurgeKeptListed - unless another record of the path keeps the file
//     for the same reason (listedHandedOn), or another game's record keeps
//     it for that game's active profile (otherGameRecords.heldForActive);
//  4. PurgeKeptRecorded, then PurgeKeptOtherGame;
//  5. otherwise the path is the purged profile's alone: it is removed.
//
// Only a listed path keeps the purged profile's record (DropsRecord).
// Every other kept file is still tracked by whoever else claims it, or is
// never lmm's to remove, so the record would only keep the game's mod_path
// locked (refuseModPathMove) with no purge able to clear it: two profiles
// recording one file used to keep it for each other forever. A listed path
// is different: the other claimant's purge asks whether the active profile
// lists ITS mod, in ITS game, so dropping this record could hand the file to
// a purge that removes it - a v1.30.1 import minted a key per profile, two
// mods can ship one file, and two games can share a directory.
type PurgeKeptReason string

const (
	// PurgeKeptUserFile: the game's adapter hands the file to the user
	// after its first deploy (adapter.RouteCopyOnce - BepInEx's config
	// files) or never deploys it, so it is never lmm's to remove - the rule
	// every other removal already follows (#413, review F1). Its record
	// goes, as an ordinary purge's does: v2 never records such a file, so
	// the record is a legacy one (a v1.30.1 deploy's). It is tested before
	// the claims below because it holds whoever else claims the file - and
	// no apply or deploy would ever record it for the active profile.
	//
	// It is also the reason for a copy or hardlink whose content no longer
	// matches the fingerprint its deploy recorded (#466), with Note saying
	// so: the user replaced lmm's file, and a purge keeps theirs.
	PurgeKeptUserFile PurgeKeptReason = "user_file"
	// PurgeKeptRecorded: another profile of the game records the path too.
	// That profile still tracks the file, and its own purge decides it.
	PurgeKeptRecorded PurgeKeptReason = "recorded"
	// PurgeKeptOtherGame: another game whose mod directory holds the path
	// records it (review F7), and still tracks it.
	PurgeKeptOtherGame PurgeKeptReason = "other_game"
	// PurgeKeptListed: the active profile's document lists the path's mod,
	// not marked off, and no other record keeps the file for that reason -
	// none whose mod it lists, under it or another profile, and none of
	// another game's that keeps it for that game's active profile - so the
	// file may be live for the active profile, and the purged profile's
	// record is its only claim to be lmm's. What a v1.30.1 switch between
	// profiles sharing a mod left (review F3). Asked on every purge, so the
	// last claimant's purge never removes a file the active profile lists.
	// Another profile or game may still record the path (Profiles names
	// only the active profile then): its purge would not keep the file.
	PurgeKeptListed PurgeKeptReason = "listed"
)

// describe says why k's file was kept, for a removal that reports it as a
// line rather than as a PurgeKeptPath.
func (k PurgeKeptPath) describe() string {
	switch k.Reason {
	case PurgeKeptUserFile:
		return cmp.Or(k.Note, "the game hands it to you") + ", so it is never lmm's to remove"
	case PurgeKeptRecorded:
		return fmt.Sprintf("profile(s) %s record it too", strings.Join(k.Profiles, ", "))
	case PurgeKeptOtherGame:
		return fmt.Sprintf("%s records it too", gamesText(k.Games))
	case PurgeKeptListed:
		return fmt.Sprintf("the active profile %s lists its mod", strings.Join(k.Profiles, ", "))
	default:
		return string(k.Reason)
	}
}

// DropsRecord reports whether a recorded-only purge drops the purged
// profile's record of a path it keeps for this reason: every reason but
// PurgeKeptListed (see PurgeKeptReason).
func (r PurgeKeptReason) DropsRecord() bool { return r != PurgeKeptListed }

// PlanPurge computes what PurgeProfile would do for game/profileName under
// opts, without touching anything - including the installed-mods read the
// pre-lift cmd/lmm/purge.go did itself before prompting (its "getting
// installed mods: …" wording is preserved on that read's failure).
//
// A profile that is not the game's active one gets a recorded-only plan
// (#445, PurgePlan.RecordedOnly): its files are not the ones the game
// directory is meant to hold, so only what it recorded putting there, and
// nothing else still claims (PurgeKeptReason), is removed.
//
// The returned plan is a snapshot: pass it to ApplyPurge promptly, and be
// ready for ErrStalePlan if the installed set moved underneath it.
func (s *Service) PlanPurge(ctx context.Context, game *domain.Game, profileName string, opts PurgeOptions) (*PurgePlan, error) {
	live, err := s.liveProfile(ctx, game.ID)
	if err != nil {
		return nil, err
	}
	if live != profileName {
		plan, installed, err := s.planRecordedPurge(ctx, game, profileName, live, opts)
		if err != nil {
			return nil, err
		}
		// A removal: the adapter has no say (removalSnapshotOf).
		plan.snapshot = removalSnapshotOf(installed)
		plan.root = recordRoot(game)
		return plan, nil
	}
	installed, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("getting installed mods: %w", err)
	}
	// #636: files recorded in a prefix that does not resolve cannot be
	// found, and are neither removed nor forgotten. (A recorded-only
	// purge, above, is refused by recordedPaths for its own rows.)
	if err := s.refusePrefixRecords(ctx, game); err != nil {
		return nil, err
	}
	// #269: external mods are excluded from the purge set and named
	// separately. The snapshot still covers the FULL installed set - the
	// staleness precondition is about the profile changing underneath the
	// plan, which an external mod appearing or vanishing absolutely is.
	mods, _ := partitionExternal(installed)
	external, managedElsewhere := splitExternalNames(installed)
	plan := &PurgePlan{
		Profile:          profileName,
		Mods:             mods,
		External:         external,
		ManagedElsewhere: managedElsewhere,
		Uninstall:        opts.Uninstall,
		MergedArtifact:   s.mergedArtifactEffectForPurge(ctx, game, profileName),
		// A removal: the adapter has no say (removalSnapshotOf).
		snapshot: removalSnapshotOf(installed),
		root:     recordRoot(game),
	}
	// #451: what the profile deployed under a mod_path the game no longer
	// uses goes too, and the plan says which files.
	remove, kept, err := s.recordedPaths(ctx, game, profileName, live, nil, nil, true)
	if err != nil {
		return nil, err
	}
	plan.Stranded = strandedOf(game, remove)
	for _, k := range kept {
		plan.Kept = append(plan.Kept, k.PurgeKeptPath)
	}
	if len(mods) > 0 {
		plan.Hooks = uninstallHookNames(s.resolvedHooksForPlan(ctx, game, profileName), opts.SkipHooks)
	}
	return plan, nil
}

// ApplyPurge carries out plan under the mutation lock. Ruling 5: the plan's
// recorded installed-mod set is re-derived first and a mismatch is refused
// with ErrStalePlan rather than applied.
//
// The mods purged are the plan's own - the same objects a frontend counted
// in its confirmation prompt - never a fresh read that could have grown or
// shrunk between the prompt and the answer.
//
// sink may be nil; see PurgeProfile for what it receives.
func (s *Service) ApplyPurge(ctx context.Context, game *domain.Game, plan *PurgePlan, opts PurgeOptions, sink EventSink) (*PurgeResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &PurgeResult{}, err
	}
	defer release()
	defer s.forgetUnusedBaselines(ctx, game)
	if plan == nil {
		return &PurgeResult{}, errors.New("purge plan is nil: call PlanPurge first")
	}
	live, err := s.liveProfile(ctx, game.ID)
	if err != nil {
		return &PurgeResult{}, err
	}
	switch {
	case plan.RecordedOnly && live == plan.Profile:
		return &PurgeResult{}, fmt.Errorf("%w: %s became the active profile of %s after this recorded-only purge was planned", ErrStalePlan, plan.Profile, game.ID)
	case plan.RecordedOnly:
		if err := s.refuseRecordedUninstall(game.ID, plan.Profile, live, opts); err != nil {
			return &PurgeResult{}, err
		}
		if err := s.checkRemovalPlanFresh(ctx, game.ID, plan.Profile, plan.snapshot); err != nil {
			return &PurgeResult{}, err
		}
		if err := s.checkPurgeRootFresh(game, plan); err != nil {
			return &PurgeResult{}, err
		}
		return s.purgeRecorded(ctx, game, plan, sink)
	}
	// A plan that is not recorded-only acts on the live directory for its
	// profile, so that profile has to be the live one.
	if err := s.refuseInactive(ctx, game.ID, plan.Profile, "purge"); err != nil {
		return &PurgeResult{}, err
	}
	if err := s.checkRemovalPlanFresh(ctx, game.ID, plan.Profile, plan.snapshot); err != nil {
		return &PurgeResult{}, err
	}
	if err := s.checkPurgeRootFresh(game, plan); err != nil {
		return &PurgeResult{}, err
	}
	return s.purgeProfile(ctx, game, plan.Profile, plan.Mods, plan, opts, sink)
}

// checkPurgeRootFresh refuses plan with ErrStalePlan when the game's
// mod_path is no longer the one it was computed against (#466 re-review
// R2): the game ApplyPurge was handed, and the one the Service holds now -
// a frontend may hand back the plan-time game.
func (s *Service) checkPurgeRootFresh(game *domain.Game, plan *PurgePlan) error {
	roots := []string{recordRoot(game)}
	if current, ok := s.game(game.ID); ok {
		roots = append(roots, recordRoot(current))
	}
	for _, root := range roots {
		if root != plan.root {
			return fmt.Errorf("%w: %s's mod_path changed from %q to %q since this purge was planned", ErrStalePlan, game.ID, plan.root, root)
		}
	}
	return nil
}

// refuseRecordedUninstall refuses --uninstall for a recorded-only purge of
// profileName (#445): it clears files, never records.
func (s *Service) refuseRecordedUninstall(gameID, profileName, live string, opts PurgeOptions) error {
	if !opts.Uninstall {
		return nil
	}
	return fmt.Errorf("%w: cannot purge --uninstall profile %q of %s - the game directory holds the active profile %q's mods, so a purge of %s only clears the files it recorded as deployed; run it without --uninstall, or `lmm profile switch %s` first",
		ErrProfileNotActive, profileName, gameID, live, profileName, profileName)
}

// planRecordedPurge is PlanPurge for a profileName that is not live (see
// PurgePlan.RecordedOnly), without the freshness snapshot - the caller
// takes that from the installed set it also returns.
func (s *Service) planRecordedPurge(ctx context.Context, game *domain.Game, profileName, live string, opts PurgeOptions) (*PurgePlan, []domain.InstalledMod, error) {
	if err := s.refuseRecordedUninstall(game.ID, profileName, live, opts); err != nil {
		return nil, nil, err
	}
	installed, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, nil, fmt.Errorf("getting installed mods: %w", err)
	}
	others, err := s.otherGamesRecording(ctx, game)
	if err != nil {
		return nil, nil, err
	}
	remove, kept, err := s.recordedPaths(ctx, game, profileName, live, others, nil, false)
	if err != nil {
		return nil, nil, err
	}
	withPaths := make(map[string]bool, len(remove))
	plan := &PurgePlan{
		Profile:       profileName,
		Mods:          []domain.InstalledMod{},
		RecordedOnly:  true,
		ActiveProfile: live,
		removeSet:     make(map[domain.DeployPath]bool, len(remove)),
	}
	for _, row := range remove {
		plan.Remove = append(plan.Remove, row.Path.String())
		plan.removeSet[row.Path] = true
		if row.unshipped != nil {
			plan.Unshipped = append(plan.Unshipped, *row.unshipped)
		}
		withPaths[domain.ModKey(row.SourceID, row.ModID)] = true
	}
	plan.Stranded = strandedOf(game, remove)
	for _, k := range kept {
		plan.Kept = append(plan.Kept, k.PurgeKeptPath)
		if k.Reason.DropsRecord() {
			withPaths[domain.ModKey(k.row.SourceID, k.row.ModID)] = true
		}
	}
	mods, _ := partitionExternal(installed)
	plan.External, plan.ManagedElsewhere = splitExternalNames(installed)
	for _, m := range mods {
		if withPaths[domain.ModKey(m.SourceID, m.ID)] {
			plan.Mods = append(plan.Mods, m)
		}
	}
	return plan, installed, nil
}

// strandedOf is the rows among remove recorded under a mod_path other
// than their game's current one, as PurgeStrandedPath.
func strandedOf(game *domain.Game, remove []recordedRemoval) []PurgeStrandedPath {
	var out []PurgeStrandedPath
	for _, row := range remove {
		if rowGame := gameUnderRoot(game, row.ModPath); rowGame != game {
			out = append(out, PurgeStrandedPath{Path: relOf(row.Path), Root: rootOf(row.Path), ModPath: rowGame.ModPath})
		}
	}
	return out
}

// keptRecord is a record recordedPaths keeps the path of, and why; row.Path
// is the path's identity (#629), PurgeKeptPath its wire report.
type keptRecord struct {
	PurgeKeptPath
	row db.DeployedPath
}

// recordedPaths splits profileName's deployed-file records into the ones a
// recorded-only purge may remove - a path whose file is already gone among
// them - and the ones whose file it keeps, each in path order, deciding
// each in PurgeKeptReason's order. live is the game's active profile, and
// others what the games overlapping its mod directory record
// (otherGamesRecording). only, when not nil, narrows the records to the
// mods whose domain.ModKey it holds (a recorded-only uninstall or disable,
// #462) - and to the current mod_path: a one-mod removal leaves a record
// under an earlier one to a purge, as the active profile's does (#451).
//
// Each record is judged under the mod_path it was deployed under (#451).
// One recorded under a mod_path the game no longer uses is not the active
// profile's live file wherever the active profile lists its mod, so
// PurgeKeptListed never keeps it; strandedOnly limits the split to those
// records, which is what a purge of the active profile clears this way.
//
// Anything that cannot be read to decide that is an error: the purge fails
// closed. A path that cannot be checked is not taken for gone.
func (s *Service) recordedPaths(ctx context.Context, game *domain.Game, profileName, live string, others *otherGameRecords, only map[string]bool, strandedOnly bool) (remove []recordedRemoval, kept []keptRecord, err error) {
	rows, err := s.db.ListDeployedFiles(ctx, game.ID, profileName)
	if err != nil {
		return nil, nil, fmt.Errorf("listing deployed files: %w", err)
	}
	records, err := s.db.DeployedPathRecords(ctx, game.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("listing deployed files: %w", err)
	}
	listed, err := s.liveListedMods(game.ID, live)
	if err != nil {
		return nil, nil, err
	}
	// #469: a listed path the listed version provably does not ship is not
	// kept for the active profile - no apply would ever record it.
	ships, err := s.listedVersionShips(ctx, game, live)
	if err != nil {
		return nil, nil, err
	}
	// The adapter's routing does not depend on the link method.
	installer := s.getInstaller(game)
	cached, err := s.installedCacheLookup(ctx, game, profileName)
	if err != nil {
		return nil, nil, err
	}
	othersUnder := map[string]*otherGameRecords{}
	for _, row := range rows {
		key := domain.ModKey(row.SourceID, row.ModID)
		if only != nil && !only[key] {
			continue
		}
		rowGame := gameUnderRoot(game, row.ModPath)
		stranded := rowGame != game
		if strandedOnly && !stranded || only != nil && stranded {
			continue
		}
		rowOthers, rowListed := others, listed
		if stranded {
			rowListed = nil
			if rowOthers = othersUnder[rowGame.ModPath]; rowOthers == nil {
				if rowOthers, err = s.otherGamesRecording(ctx, rowGame); err != nil {
					return nil, nil, err
				}
				othersUnder[rowGame.ModPath] = rowOthers
			}
		}
		// #636: a file recorded in a prefix that does not resolve cannot
		// be found, and is neither removed nor forgotten.
		if row.Path.IsPrefix() && rowGame.PrefixRoot == nil {
			return nil, nil, s.prefixUnresolved(game)
		}
		dst := deployTarget(rowGame, row.Path)
		if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
			remove = append(remove, recordedRemoval{DeployedPath: row})
			continue
		}
		keep := func(k PurgeKeptPath) {
			if stranded {
				k.ModPath = rowGame.ModPath
			}
			kept = append(kept, keptRecord{PurgeKeptPath: k, row: row})
		}
		pathRecords := recordsUnder(game, rowGame, records[row.Path])
		jd := deployedJudge{db: s.db, game: rowGame, profile: profileName, cacheRoots: s.cacheRoots(game), others: rowOthers, cached: cached}
		if _, ok := rowListed[key]; ok {
			if version, shipped := ships(key, row.Path); !shipped {
				if k, keepIt := keptPath(ctx, row, profileName, live, pathRecords, withoutKey(rowListed, key), rowOthers, installer, jd); keepIt {
					keep(k)
					continue
				}
				remove = append(remove, recordedRemoval{DeployedPath: row, unshipped: &PurgeUnshippedPath{
					Path: relOf(row.Path), Root: rootOf(row.Path), SourceID: row.SourceID, ModID: row.ModID, Version: version, Profile: live,
				}})
				continue
			}
		}
		if k, ok := keptPath(ctx, row, profileName, live, pathRecords, rowListed, rowOthers, installer, jd); ok {
			keep(k)
			continue
		}
		remove = append(remove, recordedRemoval{DeployedPath: row})
	}
	return remove, kept, nil
}

// recordedRemoval is a record recordedPaths lets a recorded-only purge
// remove the path of.
type recordedRemoval struct {
	db.DeployedPath
	// unshipped is set when the active profile lists the path's mod at a
	// version that does not ship the path (#469).
	unshipped *PurgeUnshippedPath
}

// PurgeUnshippedPath is a path a recorded-only purge removes although the
// active profile lists its mod (#469): the version it lists does not ship
// the path, so no apply of it would ever record the file, and keeping it
// for the active profile kept the mod_path refusal for good.
type PurgeUnshippedPath struct {
	Path string `json:"path"`
	// Root is PurgeKeptPath.Root's (#629).
	Root     domain.DeployRoot `json:"root,omitzero"`
	SourceID string            `json:"source_id"`
	ModID    string            `json:"mod_id"`
	// Version is the version the active profile lists (or, for a reference
	// with none, has installed).
	Version string `json:"version"`
	// Profile is the active profile.
	Profile string `json:"profile"`
}

// String says why the path went.
func (u PurgeUnshippedPath) String() string {
	return fmt.Sprintf("%s: the active profile %s lists %s:%s at %s, which does not ship it, so it was not kept for that profile",
		domain.DisplayDeployPath(u.Root, u.Path), u.Profile, u.SourceID, u.ModID, u.Version)
}

// withoutKey is listed less key.
func withoutKey(listed map[string]string, key string) map[string]string {
	out := make(map[string]string, len(listed))
	for k, v := range listed {
		if k != key {
			out[k] = v
		}
	}
	return out
}

// installedCacheLookup is a deployedJudge.cached for profileName's
// installed mods in game: each record's mod's cached copy at the version
// the profile has installed (#466 review D10).
func (s *Service) installedCacheLookup(ctx context.Context, game *domain.Game, profileName string) (func(db.DeployedFileState, domain.DeployPath) string, error) {
	installed, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("getting installed mods: %w", err)
	}
	byKey := make(map[string]*cachedMod, len(installed))
	gameCache := s.GetGameCache(game)
	for i := range installed {
		byKey[domain.ModKey(installed[i].SourceID, installed[i].ID)] = &cachedMod{cache: gameCache, game: game, mod: &installed[i].Mod, method: installed[i].LinkMethod}
	}
	return func(st db.DeployedFileState, rel domain.DeployPath) string {
		return byKey[domain.ModKey(st.SourceID, st.ModID)].fileFor(st, rel)
	}, nil
}

// gameUnderRoot is game as it was when a record under root was deployed
// (#451): game itself when root is its current mod_path or unrecorded,
// otherwise a copy whose ModPath is root.
func gameUnderRoot(game *domain.Game, root string) *domain.Game {
	if underCurrentRoot(game, root) {
		return game
	}
	moved := *game
	moved.ModPath = root
	return &moved
}

// recordsUnder keeps the records, of a path in game, that were deployed
// under rowGame's mod_path: a record of the same relative path under
// another mod_path names another file.
func recordsUnder(game, rowGame *domain.Game, records []db.PathRecord) []db.PathRecord {
	var out []db.PathRecord
	for _, r := range records {
		if gameUnderRoot(game, r.ModPath).ModPath == rowGame.ModPath {
			out = append(out, r)
		}
	}
	return out
}

// keptPath is recordedPaths' decision for one row whose file is there (or
// could not be checked), in PurgeKeptReason's order. records are every
// record of the row's path in its game, the purged profile's included.
func keptPath(ctx context.Context, row db.DeployedPath, profileName, live string, records []db.PathRecord, listed map[string]string, others *otherGameRecords, installer *Installer, jd deployedJudge) (PurgeKeptPath, bool) {
	game := jd.game
	k := keptPathOf(row.Path, PurgeKeptPath{})
	if installer.notLinkerOwned(game, row.Path.Rel) {
		k.Reason = PurgeKeptUserFile
		return k, true
	}
	// #466: a copy or hardlink the user has replaced is theirs, whoever
	// else claims the path. One that cannot be judged is decided at the
	// removal, which keeps it with its record (removeRecordedPaths), and so
	// is one only its difference from the mod's cached copy says is the
	// user's: the claims below still decide whether its record stays, so a
	// purge order cannot change what is left recorded (#445's handoffs).
	dst := deployTarget(game, row.Path)
	if j := jd.judge(ctx, row.Path, dst); j.verdict == deployedUsers && !j.unchecked && !j.cacheProof {
		k.Reason, k.Note = PurgeKeptUserFile, j.reason
		return k, true
	}
	var profiles []string
	for _, r := range records {
		if r.Profile != profileName {
			profiles = append(profiles, r.Profile)
		}
	}
	if profile, ok := listed[domain.ModKey(row.SourceID, row.ModID)]; ok && !listedHandedOn(records, profileName, listed) && len(others.heldForActive(row.Path)) == 0 {
		k.Reason, k.Profiles = PurgeKeptListed, []string{profile}
		return k, true
	}
	if len(profiles) > 0 {
		k.Reason, k.Profiles = PurgeKeptRecorded, profiles
		return k, true
	}
	if games := others.recording(row.Path); len(games) > 0 {
		k.Reason, k.Games = PurgeKeptOtherGame, games
		return k, true
	}
	return PurgeKeptPath{}, false
}

// listedHandedOn reports whether a path the active profile lists stays
// protected once profileName's record of it goes (#445 final gate F-A):
// another record of it in the same game names a mod the active profile
// lists - under the active profile, whose purge or deploy decides it, or
// under another, whose purge keeps the file as PurgeKeptListed in turn. A
// record under the active profile of a mod its document does not list
// protects nothing (#445 gate 2, V9): the document was edited and not yet
// applied, and the apply takes that mod's file down. Another game's record
// qualifies only as otherGameRecords.heldForActive says: its purge asks
// about that game's active profile.
func listedHandedOn(records []db.PathRecord, profileName string, listed map[string]string) bool {
	for _, r := range records {
		if r.Profile == profileName {
			continue
		}
		if _, ok := listed[domain.ModKey(r.SourceID, r.ModID)]; ok {
			return true
		}
	}
	return false
}

// listedVersionShips returns whether the version live's document lists a
// mod at - or, for a reference with no version, the version of live's row
// of it - ships a path, answering true whenever that cannot be proven: the
// version is unknown, or its cache entry cannot be listed (#469). A remote
// mod whose listed version no longer ships a path another profile recorded
// kept that record as PurgeKeptListed forever, since no apply the refusal
// named could ever record the path under live.
func (s *Service) listedVersionShips(ctx context.Context, game *domain.Game, live string) (func(key string, rel domain.DeployPath) (version string, shipped bool), error) {
	yes := func(string, domain.DeployPath) (string, bool) { return "", true }
	names, err := config.ListProfiles(s.configDir, game.ID)
	if err != nil {
		return nil, fmt.Errorf("listing profiles: %w", err)
	}
	if !slices.Contains(names, live) {
		return yes, nil
	}
	profile, err := config.LoadProfile(s.configDir, game.ID, live)
	if err != nil {
		return nil, fmt.Errorf("%w for %s: reading %s's profile file: %w", ErrActiveProfileUnknown, game.ID, live, err)
	}
	refs := firstRefs(profile.Mods)
	gameAdapter, err := s.AdapterFor(game)
	if err != nil {
		return yes, nil //nolint:nilerr // no adapter, no proof: every path may ship
	}
	gameCache := s.GetGameCache(game)
	shipped := make(map[string]map[domain.DeployPath]bool)
	return func(key string, rel domain.DeployPath) (string, bool) {
		ref := refs[key]
		version, variant := ref.Version, ""
		files, seen := shipped[key]
		// A row that cannot be read leaves the version unknown, and an
		// unknown version ships every path. The row also names the
		// version's tree (#614) - read for that only where there can be
		// one. ASSUMPTION: today a variant is built only from FOMOD
		// choices, which the ref then records, so a ref without choices
		// has the plain tree. C5's file-list and patch variants break that
		// assumption and must read the row here whenever it may have one.
		if version == "" || (!seen && !ref.FomodRecord().IsZero()) {
			if row, err := s.GetInstalledMod(ctx, ref.SourceID, ref.ModID, game.ID, live); err == nil {
				if version == "" {
					version = row.Version
				}
				if row.Version == version {
					variant = row.Variant
				}
			}
		}
		if !seen {
			if version != "" {
				k := cache.Key{GameID: game.ID, SourceID: ref.SourceID, ModID: ref.ModID, Version: version, Variant: variant}
				if listing, err := deployableFiles(gameCache, gameAdapter, game, k, ref.ModType); err == nil {
					files = make(map[domain.DeployPath]bool, len(listing))
					for _, f := range listing {
						files[f.path] = true
					}
				}
			}
			shipped[key] = files
		}
		return version, files == nil || files[rel]
	}, nil
}

// recordedLinkMethods returns the link method each of profileName's mods
// was deployed with - its row's, or the profile's effective one for a
// record with no row. only, when not nil, is the mods asked about, read one
// by one: a one-mod removal does not depend on every other row reading.
func (s *Service) recordedLinkMethods(ctx context.Context, game *domain.Game, profileName string, only map[string]bool) (func(key string) domain.LinkMethod, error) {
	var rows []domain.InstalledMod
	if only == nil {
		all, err := s.GetInstalledMods(ctx, game.ID, profileName)
		if err != nil {
			return nil, fmt.Errorf("getting installed mods: %w", err)
		}
		rows = all
	} else {
		for key := range only {
			sourceID, modID, _ := strings.Cut(key, ":")
			row, err := s.GetInstalledMod(ctx, sourceID, modID, game.ID, profileName)
			switch {
			case errors.Is(err, domain.ErrModNotFound):
			case err != nil:
				return nil, fmt.Errorf("getting installed mod %s: %w", key, err)
			default:
				rows = append(rows, *row)
			}
		}
	}
	fallback, err := s.GetEffectiveLinkMethod(ctx, game, profileName)
	if err != nil {
		return nil, err
	}
	methods := make(map[string]domain.LinkMethod, len(rows))
	for _, row := range rows {
		methods[domain.ModKey(row.SourceID, row.ID)] = row.LinkMethod
	}
	return func(key string) domain.LinkMethod {
		if m, ok := methods[key]; ok {
			return m
		}
		return fallback
	}, nil
}

// liveListedMods is the mods live's document lists and does not mark off,
// each decided by its first reference, mapped to live - none for a game
// with no profile file, whose "default" has no document. A document that
// cannot be read now is an error.
func (s *Service) liveListedMods(gameID, live string) (map[string]string, error) {
	names, err := config.ListProfiles(s.configDir, gameID)
	if err != nil {
		return nil, fmt.Errorf("listing profiles: %w", err)
	}
	if !slices.Contains(names, live) {
		return nil, nil
	}
	profile, err := config.LoadProfile(s.configDir, gameID, live)
	if err != nil {
		return nil, fmt.Errorf("%w for %s: reading %s's profile file: %w", ErrActiveProfileUnknown, gameID, live, err)
	}
	listed := make(map[string]string)
	for key, ref := range firstRefs(profile.Mods) {
		if !ref.Disabled {
			listed[key] = live
		}
	}
	return listed, nil
}

// otherGameRecords is every path, as a path under one game's mod
// directory, that another game whose mod directory overlaps it records -
// the same directory, one inside the other, or either reached through a
// link.
type otherGameRecords struct {
	root string // the purged game's mod directory, links resolved
	// installRoot is its install directory, links resolved: what a
	// game-root path (#629) is under. "" when it has none apart from root.
	installRoot string
	// prefixRoot is its prefix user directory, links resolved: what a
	// prefix path (#636) is under. "" when it has none resolved.
	prefixRoot string
	games      []*otherGame
	// claimsOf reads a game's active profile and the mods its document
	// lists, for heldForActive (Service.gameClaims).
	claimsOf func(gameID string) gameClaims
	// statesOf reads a game's records of one of its paths, for
	// fingerprints (db.DeployedFileStates).
	statesOf func(ctx context.Context, gameID string, rel domain.DeployPath) ([]db.DeployedFileState, error)
}

type otherGame struct {
	id      string
	modPath string // its mod directory, as configured
	root    string // its mod directory, links resolved
	// installRoot is its install directory, links resolved, when its
	// game-root paths (#629) are somewhere other than root.
	installRoot string
	// prefixRoot is its prefix user directory, links resolved, when it
	// has one resolved (#636).
	prefixRoot string
	paths      map[domain.DeployPath][]db.PathRecord // its recorded paths (DeployedPathRecords)
	// claims is claimsOf's answer for the game, read on first use.
	claims *gameClaims
}

// gameClaims is a game's active profile and the mods its document lists
// (liveListedMods), or err when its profile files do not say.
type gameClaims struct {
	live   string
	listed map[string]string
	err    error
}

// gameClaims reads gameID's gameClaims.
func (s *Service) gameClaims(ctx context.Context, gameID string) gameClaims {
	live, err := s.liveProfile(ctx, gameID)
	if err != nil {
		return gameClaims{err: err}
	}
	listed, err := s.liveListedMods(gameID, live)
	if err != nil {
		return gameClaims{err: err}
	}
	return gameClaims{live: live, listed: listed}
}

// otherGamesRecording reads the records of every other configured game
// whose mod directory overlaps game's (review F7).
func (s *Service) otherGamesRecording(ctx context.Context, game *domain.Game) (*otherGameRecords, error) {
	records := &otherGameRecords{
		root:     resolvedDir(game.ModPath),
		claimsOf: func(id string) gameClaims { return s.gameClaims(ctx, id) },
		statesOf: s.db.DeployedFileStates,
	}
	if routesToGameRoot(game) {
		records.installRoot = resolvedDir(game.InstallPath)
	}
	if dir := game.PrefixRoot.UserDir(); dir != "" {
		records.prefixRoot = resolvedDir(dir)
	}
	overlaps := func(a, b string) bool { return a != "" && b != "" && (pathWithin(a, b) || pathWithin(b, a)) }
	for _, other := range s.ListGames() {
		if other.ID == game.ID || other.ModPath == "" {
			continue
		}
		root := resolvedDir(other.ModPath)
		installRoot := ""
		if routesToGameRoot(other) {
			installRoot = resolvedDir(other.InstallPath)
		}
		prefixRoot := ""
		if dir := other.PrefixRoot.UserDir(); dir != "" {
			prefixRoot = resolvedDir(dir)
		}
		// The mod directories overlap, as they always had to; or a game
		// root (#629) or a prefix user directory (#636) of either one
		// overlaps a directory of the other.
		mine := []string{records.root, records.installRoot, records.prefixRoot}
		theirs := []string{root, installRoot, prefixRoot}
		overlap := false
		for _, a := range mine {
			for _, b := range theirs {
				overlap = overlap || overlaps(a, b)
			}
		}
		if !overlap {
			continue
		}
		paths, err := s.db.DeployedPathRecords(ctx, other.ID)
		if err != nil {
			return nil, fmt.Errorf("listing %s's deployed files: %w", other.ID, err)
		}
		records.games = append(records.games, &otherGame{id: other.ID, modPath: other.ModPath, root: root, installRoot: installRoot, prefixRoot: prefixRoot, paths: paths})
	}
	return records, nil
}

// abs is where rel, a deployed path of the purged game, is on disk, links
// resolved in its root.
func (r *otherGameRecords) abs(rel domain.DeployPath) string {
	if rel.IsGameRoot() && r.installRoot != "" {
		return filepath.Join(r.installRoot, filepath.FromSlash(rel.Rel))
	}
	if rel.IsPrefix() {
		if r.prefixRoot == "" {
			return "" // nowhere: no other game's path can be there
		}
		return filepath.Join(r.prefixRoot, filepath.FromSlash(rel.Rel))
	}
	return filepath.Join(r.root, filepath.FromSlash(rel.Rel))
}

// pathAt is g's deployed path for abs, an absolute path, when g records
// one there: under its mod directory, its game root, or its prefix user
// directory (#636).
func (g *otherGame) pathAt(abs string) (domain.DeployPath, bool) {
	if abs == "" {
		return domain.DeployPath{}, false
	}
	if g.prefixRoot != "" {
		if theirs, ok := relWithin(g.prefixRoot, abs); ok {
			if key := domain.PrefixFile(filepath.ToSlash(theirs)); len(g.paths[key]) > 0 {
				return key, true
			}
		}
	}
	if theirs, ok := relWithin(g.root, abs); ok {
		if key := domain.ModPathFile(filepath.ToSlash(theirs)); len(g.paths[key]) > 0 {
			return key, true
		}
	}
	if g.installRoot != "" {
		if theirs, ok := relWithin(g.installRoot, abs); ok {
			if key := domain.GameRootFile(filepath.ToSlash(theirs)); len(g.paths[key]) > 0 {
				return key, true
			}
		}
	}
	return domain.DeployPath{}, false
}

// recording names the other games that record rel, a path under the purged
// game's mod directory.
func (r *otherGameRecords) recording(rel domain.DeployPath) []string {
	var games []string
	for _, h := range r.holding(rel) {
		games = append(games, h.game.id)
	}
	return games
}

// otherGameHold is one other game's records of a path.
type otherGameHold struct {
	game    *otherGame
	records []db.PathRecord
	path    domain.DeployPath // the other game's deployed path of the file
}

// holding is each other game that records rel, a path under the purged
// game's mod directory, with its records of it.
func (r *otherGameRecords) holding(rel domain.DeployPath) []otherGameHold {
	if r == nil {
		return nil
	}
	abs := r.abs(rel)
	var holds []otherGameHold
	for _, g := range r.games {
		if theirs, ok := g.pathAt(abs); ok {
			holds = append(holds, otherGameHold{game: g, records: g.paths[theirs], path: theirs})
		}
	}
	return holds
}

// fingerprints is every fingerprinted record the other games hold of rel,
// a path under the purged game's mod directory, deployed under their
// current mod_path (#466 review D5): what they deployed there.
func (r *otherGameRecords) fingerprints(ctx context.Context, rel domain.DeployPath) ([]db.DeployedFileState, error) {
	var out []db.DeployedFileState
	for _, h := range r.holding(rel) {
		states, err := r.statesOf(ctx, h.game.id, h.path)
		if err != nil {
			return nil, fmt.Errorf("reading %s's record of %s: %w", h.game.id, rel, err)
		}

		for _, st := range states {
			if st.Fingerprint != nil && (st.ModPath == "" || samePath(st.ModPath, h.game.modPath)) {
				out = append(out, st)
			}
		}
	}
	return out, nil
}

// claims is g's gameClaims, read once.
func (r *otherGameRecords) claims(g *otherGame) gameClaims {
	if g.claims == nil {
		c := r.claimsOf(g.id)
		g.claims = &c
	}
	return *g.claims
}

// heldForActive names the other games whose records of rel keep the file
// for their own active profile (#445 gate 2, G2-1): one is that profile's
// own, or names a mod it lists. Such a game's own purges and deploys decide
// the file, as the active profile's own record does in its game, and lmm
// never removes or replaces a file another game records - so a profile of
// this game that lists the path's mod cannot take the file over, and its
// file is that game's. A game whose active profile lmm cannot tell is not
// among them: nothing is handed to it.
func (r *otherGameRecords) heldForActive(rel domain.DeployPath) []string {
	var games []string
	for _, h := range r.holding(rel) {
		c := r.claims(h.game)
		if c.err != nil {
			continue
		}
		for _, rec := range h.records {
			if _, listed := c.listed[domain.ModKey(rec.SourceID, rec.ModID)]; listed || rec.Profile == c.live {
				games = append(games, h.game.id)
				break
			}
		}
	}
	return games
}

// resolvedDir is dir made absolute and clean, with its links resolved when
// it exists.
func resolvedDir(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return resolvedPath(dir)
}

// relWithin returns path relative to root, when path is root or below it
// (pathWithin).
func relWithin(root, path string) (string, bool) {
	if !pathWithin(path, root) {
		return "", false
	}
	rel, err := filepath.Rel(root, path)
	return rel, err == nil
}

// purgeRecorded carries out a recorded-only purge plan (#445). The records
// are read again: a path is removed only when the plan named it and no
// other profile records it NOW - one that another profile started
// recording since the plan is kept and reported - and a path's record goes
// only once its file has, or, for a kept file whose record goes
// (PurgeKeptReason.DropsRecord), when the plan listed it so. A mod whose
// recorded paths all went is marked not deployed; one with a record left
// is reported as skipped, and stays as it is. Removing a file puts back
// whatever it had replaced.
func (s *Service) purgeRecorded(ctx context.Context, game *domain.Game, plan *PurgePlan, sink EventSink) (*PurgeResult, error) {
	result := &PurgeResult{}
	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}
	live, err := s.liveProfile(ctx, game.ID)
	if err != nil {
		return result, err
	}
	approved := plan.removeKeys()
	untrack := make(map[domain.DeployPath]bool)
	for _, k := range plan.Kept {
		if k.Reason.DropsRecord() {
			untrack[k.DeployPath()] = true
		}
	}
	emit(StepEvent{Scope: Scope{Op: OpPurge, Total: len(plan.Mods)}, Phase: DeployPurging})
	cleared, err := s.clearRecorded(ctx, game, plan.Profile, live, purgeClearOptions(approved, untrack, result, emit))
	if err != nil {
		return result, err
	}

	total := len(plan.Mods)
	for idx := range plan.Mods {
		mod := plan.Mods[idx]
		scope := Scope{Op: OpPurge, Index: idx + 1, Total: total, ModName: mod.Name, Mod: &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID}}
		if n := cleared.left[domain.ModKey(mod.SourceID, mod.ID)]; n > 0 {
			detail := fmt.Sprintf("%d of its file(s) left in place: something else still claims them, or they could not be removed", n)
			result.Skipped = append(result.Skipped, skippedRef(&mod, detail))
			emit(ModEvent{Scope: scope, Phase: PurgeModSkipped, Detail: detail})
			continue
		}
		if err := s.setModDeployed(ctx, mod.SourceID, mod.ID, game.ID, plan.Profile, false); err != nil {
			msg := fmt.Sprintf("⚠ %s - failed to mark as not deployed: %v", mod.Name, err)
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: scope, Phase: PurgeNote, Detail: msg})
		}
		result.Purged++
		emit(ModEvent{Scope: scope, Phase: PurgeModPurged})
	}

	emit(StepEvent{Scope: Scope{Op: OpPurge}, Phase: PurgeComplete})
	s.takeCaptureWarnings(game.ID, OpPurge, PurgeWarning, &result.Warnings, emit)
	return result, nil
}

// purgeStranded clears the active profile's records under a mod_path the
// game no longer uses (#451) before a purge of it removes the rest: each
// file there is removed on the recorded-only purge's terms, since nothing
// the active profile deploys lives there any more. With a plan, only the
// files it named are removed and only the records it said go are dropped
// (#466 review F2); a file stranded since stays, with its record, for the
// next purge. What it removed and kept goes on result.
func (s *Service) purgeStranded(ctx context.Context, game *domain.Game, profileName string, plan *PurgePlan, result *PurgeResult, emit func(Event)) error {
	live, err := s.liveProfile(ctx, game.ID)
	if err != nil {
		return err
	}
	remove, kept, err := s.recordedPaths(ctx, game, profileName, live, nil, nil, true)
	if err != nil || len(remove)+len(kept) == 0 {
		return err
	}
	approved := make(map[domain.DeployPath]bool, len(remove))
	untrack := make(map[domain.DeployPath]bool)
	if plan != nil {
		for _, st := range plan.Stranded {
			approved[st.DeployPath()] = true
		}
		for _, k := range plan.Kept {
			if k.ModPath != "" && k.Reason.DropsRecord() {
				untrack[k.DeployPath()] = true
			}
		}
	} else {
		for _, row := range remove {
			approved[row.Path] = true
		}
		for _, k := range kept {
			if k.Reason.DropsRecord() {
				untrack[k.row.Path] = true
			}
		}
	}
	_, err = s.removeRecordedPaths(ctx, game, profileName, remove, kept, purgeClearOptions(approved, untrack, result, emit))
	return err
}

// purgeClearOptions is the recordedClearOptions of a purge: approved names
// the paths it removes, untrack the kept paths whose records it drops -
// both by deployed path, root and all (#629) - and what it removes, keeps
// and warns of goes on result, as events too.
func purgeClearOptions(approved, untrack map[domain.DeployPath]bool, result *PurgeResult, emit func(Event)) recordedClearOptions {
	return recordedClearOptions{
		approve: func(path domain.DeployPath) bool { return approved[path] },
		untrack: func(path domain.DeployPath) bool { return untrack[path] },
		note: func(msg string) {
			result.Notes = append(result.Notes, msg)
			emit(StepEvent{Scope: Scope{Op: OpPurge}, Phase: PurgeNote, Detail: msg})
		},
		// A path this purge meant to remove and did not is a warning, not
		// a --verbose note: the plan the user confirmed said it would go.
		warn: func(msg string) {
			result.Warnings = append(result.Warnings, msg)
			emit(WarningEvent{Scope: Scope{Op: OpPurge}, Phase: PurgeWarning, Message: msg})
		},
		kept:    func(k PurgeKeptPath) { result.Kept = append(result.Kept, k) },
		removed: func(domain.DeployPath) { result.RemovedPaths++ },
	}
}

// recordedClearOptions steers clearRecorded and removeRecordedPaths.
type recordedClearOptions struct {
	// only, when not nil, narrows the clearing to the mods whose
	// domain.ModKey it holds.
	only map[string]bool
	// approve says whether a path the records say may go is removed - the
	// plan named it. untrack says whether the record of a kept path whose
	// reason drops it (PurgeKeptReason.DropsRecord) goes.
	approve, untrack func(path domain.DeployPath) bool
	// note receives a --verbose diagnostic; warn a path the caller meant to
	// remove and could not.
	note, warn func(msg string)
	// kept, when set, receives each path left in place, and why; removed
	// each path removed, its record gone with it.
	kept    func(PurgeKeptPath)
	removed func(path domain.DeployPath)
}

// recordedClearing is what clearRecorded did.
type recordedClearing struct {
	removed []domain.DeployPath // the paths removed, their records gone with them
	kept    []PurgeKeptPath     // the paths left, and why
	left    map[string]int      // mod key -> recorded paths whose record stays
}

// clearRecorded removes what profileName - not the game's active profile,
// live - recorded putting into the game directory, the way a recorded-only
// purge does (#445, PurgePlan.RecordedOnly), and a recorded-only uninstall
// or disable does for one mod (#462). The records are read again: a path is
// removed only when opts.approve names it and no other profile records it
// NOW - one that another profile started recording since the plan is kept
// and reported - and a path's record goes only once its file has, or, for a
// kept file whose record goes (PurgeKeptReason.DropsRecord), when
// opts.untrack says so. Each file is judged again as it is removed (#466),
// under the mod_path its record names (#451): one the user changed is kept.
// Removing a file puts back whatever it had replaced.
//
// It returns what it did so far alongside an error: the paths already
// removed stay removed.
func (s *Service) clearRecorded(ctx context.Context, game *domain.Game, profileName, live string, opts recordedClearOptions) (*recordedClearing, error) {
	others, err := s.otherGamesRecording(ctx, game)
	if err != nil {
		return nil, err
	}
	remove, kept, err := s.recordedPaths(ctx, game, profileName, live, others, opts.only, false)
	if err != nil {
		return nil, err
	}
	cleared := &recordedClearing{left: map[string]int{}}
	inner := opts
	inner.kept = func(k PurgeKeptPath) {
		cleared.kept = append(cleared.kept, k)
		if opts.kept != nil {
			opts.kept(k)
		}
	}
	inner.removed = func(path domain.DeployPath) {
		cleared.removed = append(cleared.removed, path)
		if opts.removed != nil {
			opts.removed(path)
		}
	}
	left, err := s.removeRecordedPaths(ctx, game, profileName, remove, kept, inner)
	if left != nil {
		cleared.left = left
	}
	return cleared, err
}

// removeRecordedPaths removes the recorded paths recordedPaths split out
// for profileName - those opts.approve names, each under the mod_path its
// record names - and drops the records of the kept paths opts.untrack names,
// telling opts what it kept and removed. It returns, per mod key, how many
// of that mod's records it did not clear.
func (s *Service) removeRecordedPaths(ctx context.Context, game *domain.Game, profileName string, remove []recordedRemoval, kept []keptRecord, opts recordedClearOptions) (map[string]int, error) {
	reportKept := func(k PurgeKeptPath) {
		if opts.kept != nil {
			opts.kept(k)
		}
	}
	for _, k := range kept {
		reportKept(k.PurgeKeptPath)
	}
	methods, err := s.recordedLinkMethods(ctx, game, profileName, opts.only)
	if err != nil {
		return nil, err
	}
	cached, err := s.installedCacheLookup(ctx, game, profileName)
	if err != nil {
		return nil, err
	}
	othersUnder := map[string]*otherGameRecords{}

	left := make(map[string]int) // mod key -> recorded paths not cleared
	for _, k := range kept {
		key := domain.ModKey(k.row.SourceID, k.row.ModID)
		// The file stays either way; only a record the plan said goes, goes -
		// so a path another profile started recording since the plan, which
		// the plan meant to remove, keeps its record too.
		if !k.Reason.DropsRecord() || !opts.untrack(k.row.Path) {
			left[key]++
			continue
		}
		if err := s.db.DeleteDeployedFile(ctx, game.ID, profileName, k.row.Path); err != nil {
			left[key]++
			opts.note(fmt.Sprintf("⚠ %s - %v", k.row.Path, err))
			continue
		}
		if k.Reason == PurgeKeptUserFile && k.Note != "" && k.ModPath == "" {
			if store := s.originalsStoreFor(game.ID); store != nil {
				store.markKeptUser(k.row.Path)
			}
		}
	}
	warn := func(path domain.DeployPath, err error, what string) {
		opts.warn(fmt.Sprintf("%s was left in place, with its record: %s: %v", path, what, err))
	}

	installers := make(map[domain.LinkMethod]*Installer)
	removed := make(map[string][]domain.DeployPath) // mod_path -> paths removed under it
	rootGames := make(map[string]*domain.Game)
	var roots []string
	for _, row := range remove {
		if err := ctx.Err(); err != nil {
			return left, err
		}
		key := domain.ModKey(row.SourceID, row.ModID)
		if !opts.approve(row.Path) {
			left[key]++
			continue
		}
		method := methods(key)
		installer, ok := installers[method]
		if !ok {
			installer = s.newInstallerWithLinker(game, s.getLinker(method))
			installers[method] = installer
		}
		rowGame := gameUnderRoot(game, row.ModPath)
		if row.Path.IsPrefix() && rowGame.PrefixRoot == nil {
			return nil, s.prefixUnresolved(game)
		}
		dst := deployTarget(rowGame, row.Path)
		_, err := os.Lstat(dst)
		switch {
		case err == nil:
			// #466: judged again at the moment of removal, which is what
			// counts. A file found to be the user's is kept and no longer
			// tracked; one that could not be judged keeps its record too.
			others := othersUnder[rowGame.ModPath]
			if others == nil {
				if others, err = s.otherGamesRecording(ctx, rowGame); err != nil {
					return left, err
				}
				othersUnder[rowGame.ModPath] = others
			}
			j := deployedJudge{db: s.db, game: rowGame, profile: profileName, cacheRoots: s.cacheRoots(game), others: others, cached: cached}.judge(ctx, row.Path, dst)
			switch {
			case j.verdict == deployedUsers && j.unchecked:
				left[key]++
				warn(row.Path, errors.New(j.reason), "it could not be compared with what lmm deployed")
				continue
			case j.verdict == deployedUsers:
				k := keptPathOf(row.Path, PurgeKeptPath{Reason: PurgeKeptUserFile, Note: j.reason})
				if rowGame != game {
					k.ModPath = rowGame.ModPath
				}
				reportKept(k)
				if err := s.db.DeleteDeployedFile(ctx, game.ID, profileName, row.Path); err != nil {
					left[key]++
					opts.note(fmt.Sprintf("⚠ %s - %v", row.Path, err))
					continue
				}
				if rowGame == game {
					installer.markKeptUser(row.Path)
				}
				continue
			}
			if err := removeDeployed(linkerFor(installer.linker, rowGame, row.Path), dst, j.verdict == deployedOurs && j.regular); err != nil {
				left[key]++
				warn(row.Path, err, "it could not be removed")
				continue
			}
			if j.verdict == deployedUnverified {
				installer.noteUnverified(row.Path, j.legacy)
			}
			installer.restoreReplacedOriginal(row.Path, dst)
		case !errors.Is(err, fs.ErrNotExist):
			// Only "not there" lets the record go without the file
			// (review F4): anything else means it was not checked.
			left[key]++
			warn(row.Path, err, "it could not be checked")
			continue
		}
		if err := s.db.DeleteDeployedFile(ctx, game.ID, profileName, row.Path); err != nil {
			left[key]++
			opts.note(fmt.Sprintf("⚠ %s - %v", row.Path, err))
			continue
		}
		if _, ok := removed[rowGame.ModPath]; !ok {
			roots = append(roots, rowGame.ModPath)
			rootGames[rowGame.ModPath] = rowGame
		}
		removed[rowGame.ModPath] = append(removed[rowGame.ModPath], row.Path)
		if opts.removed != nil {
			opts.removed(row.Path)
		}
		if row.unshipped != nil {
			opts.note(row.unshipped.String())
		}
	}
	for _, root := range roots {
		cleanupRemoved(ctx, s.db, s.logger(), rootGames[root], s.adapterOrNil(rootGames[root]), removed[root])
	}
	return left, nil

}

// PurgeOptions configures PurgeProfile.
type PurgeOptions struct {
	// Uninstall additionally deletes each purged mod's DB record and
	// profile-YAML entry (like uninstalling it), instead of just marking
	// it not deployed - `lmm purge --uninstall`.
	Uninstall bool

	// Hook plumbing, mirroring DeployOptions/InstallOptions: PurgeProfile
	// resolves the game/profile hooks and a HookRunner itself; all four
	// uninstall.* hooks fire (purge is an uninstall-family operation).
	// Force continues past a failing uninstall.before_all hook (recorded
	// as a Warning) instead of aborting the purge.
	Force     bool
	SkipHooks bool
}

// PurgeResult reports the outcome of PurgeProfile. Warnings and Notes
// follow DeployResult's display contract (Warnings: unconditional stderr;
// Notes: --verbose-gated stdout, historical text baked in). Skipped holds
// one InstalledRef per mod that was NOT fully purged (a before_each-skipped
// mod, or an --uninstall record-delete failure), naming the mod and
// carrying the reason as data rather than as a pre-formatted
// "<name>: <reason>" line (spec §4); len(Skipped) is doPurge's historical
// `failed` counter, so the CLI's "Purged: N, Failed: M" summary comes from
// Purged and len(Skipped).
//
// A recorded-only purge (#445, PurgePlan.RecordedOnly) also reports how
// many recorded paths it removed and which it kept, and why; a path it
// meant to remove and could not remove, or check, is a Warnings entry. A
// purge of the active profile reports in Kept the paths it left because
// another game records them (PurgeKeptOtherGame, #445 gate 2, G2-1) or
// because the user changed them (PurgeKeptUserFile, #466), and in
// RemovedPaths the files it removed from a mod_path the game no longer
// uses (#451) - its other removals are counted per mod, in Purged.
type PurgeResult struct {
	Purged   int            `json:"purged"`
	Skipped  []InstalledRef `json:"skipped,omitempty"`
	Warnings []string       `json:"warnings,omitempty"`
	Notes    []string       `json:"notes,omitempty"`

	RemovedPaths int             `json:"removed_paths,omitzero"`
	Kept         []PurgeKeptPath `json:"kept,omitempty"`

	// Plugins is the game's plugin list put back as it was before lmm
	// first wrote it (#616): nil when lmm never wrote one. Its findings
	// are also Warnings.
	Plugins *PluginListResult `json:"plugins,omitempty"`
	// LoadOrders is what the purge did to the game's file load-order
	// lists (#620): each list lmm wrote, put back.
	LoadOrders []FileLoadOrderResult `json:"load_orders,omitempty"`
}

// PurgeProfile undeploys every mod in mods from game's directory - the
// `lmm purge` command's flow, a behavior-preserving extraction of
// cmd/lmm/purge.go's doPurge (#61). The caller fetches mods (via
// GetInstalledMods) and confirms with the user first, so the set shown in
// the confirmation prompt is exactly the set purged; an empty mods slice
// returns immediately - no hooks, no events (the "No mods installed"
// message stays caller-side). Without opts.Uninstall each mod's record is
// kept and marked not-deployed; with it, records and profile entries are
// removed. Undeploy and DB-mark failures are best-effort (Notes); a
// before_each hook failure or --uninstall record-delete failure skips
// that mod (Skipped).
//
// sink may be nil. Cancellation is honored between mods and during a mod's
// file removal (the partial-result convention: the accumulated result comes
// back alongside ctx.Err()); one cancellation-behavior delta from the
// pre-extraction doPurge, which never checked ctx mid-loop.
//
// It is PlanPurge + ApplyPurge in one call, under a single mutation slot,
// for callers with no prompt to show between the two (core's own tests) -
// which is why it takes the mod set directly. Frontends plan first, prompt
// against the plan, then apply it.
//
// Convenience = PlanPurge + ApplyPurge; kept exported for core tests and
// for frontends that want one call, even though it has no non-test caller
// today (Task 25 review Important #1; ruling recorded in the 2026-08-29
// decisions-log row of docs/plans/2026-08-27-v2-core-refactor-design.md).
// No freshness check: with no plan, there is nothing for ApplyPurge's
// checkPlanFresh to compare against, so a profile mutated between the
// caller's mod fetch and this call is not caught the way the Plan+Apply
// pair catches it (Task 25 review Minor #5).
func (s *Service) PurgeProfile(ctx context.Context, game *domain.Game, profileName string, mods []domain.InstalledMod, opts PurgeOptions, sink EventSink) (*PurgeResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &PurgeResult{}, err
	}
	defer release()
	defer s.forgetUnusedBaselines(ctx, game)
	// A profile that is not live gets the recorded-only purge PlanPurge
	// would plan for it (#445), whatever mods says.
	live, err := s.liveProfile(ctx, game.ID)
	if err != nil {
		return &PurgeResult{}, err
	}
	if live != profileName {
		plan, _, err := s.planRecordedPurge(ctx, game, profileName, live, opts)
		if err != nil {
			return &PurgeResult{}, err
		}
		return s.purgeRecorded(ctx, game, plan, sink)
	}
	return s.purgeProfile(ctx, game, profileName, mods, nil, opts, sink)
}

// purgeProfile purges mods from profileName, the active profile. plan, when
// set, is the plan the user confirmed: its stranded files (#451) are the
// only ones removed from an earlier mod_path. Nil removes what is stranded
// now.
func (s *Service) purgeProfile(ctx context.Context, game *domain.Game, profileName string, mods []domain.InstalledMod, plan *PurgePlan, opts PurgeOptions, sink EventSink) (*PurgeResult, error) {
	result := &PurgeResult{}

	// #269: a caller may hand this the full installed set (PurgeProfile's
	// own signature invites it), so the exclusion is enforced HERE as well
	// as in PlanPurge - a purge must never remove a Steam Workshop item's
	// tracking or reach for files Steam owns, whichever entry point was used.
	all := mods
	mods, _ = partitionExternal(mods)
	if sink != nil {
		for _, m := range all {
			if !m.External {
				continue
			}
			detail := "tracked from Steam - purge leaves it alone"
			if m.ManagedElsewhere {
				detail = "managed by " + m.ManagedByLabel() + " - purge leaves it alone"
			}
			sink(StepEvent{Scope: Scope{Op: OpPurge, ModName: externalDisplayName(m)}, Phase: PurgeExternalSkipped, Detail: detail})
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

	// #451: what this profile deployed under a mod_path the game no longer
	// uses goes first, from where it was deployed.
	if err := s.purgeStranded(ctx, game, profileName, plan, result, func(e Event) {
		if sink != nil {
			sink(e)
		}
	}); err != nil {
		return result, err
	}

	// #616: the plugin list the user had before lmm's first write comes
	// back once every mod is gone, before uninstall.after_all runs (or
	// after the loop, when it had no mod to run hooks for). A warning, not
	// a failure: the mods are purged either way.
	var plugins *PluginListResult
	var loadOrders []FileLoadOrderResult
	restored := false
	restorePlugins := func() {
		if !restored {
			restored = true
			plugins = s.restorePluginList(game)
			loadOrders = s.restoreLoadOrders(game)
		}
	}
	err = s.purgeMods(ctx, game, profileName, mods, purgeSpec{
		beforeAfterAll: restorePlugins,
		op:             OpPurge,
		uninstall:      opts.Uninstall,
		hooks:          hooks,
		runner:         runner,
		hookCtx:        hookContextFor(game),
		force:          opts.Force,
		skip:           opts.SkipHooks,
		emit: func(e Event) {
			if sink != nil {
				sink(e)
			}
		},
		warnings: &result.Warnings,
		notes:    &result.Notes,
		skipped:  &result.Skipped,
		purged:   &result.Purged,
		kept:     &result.Kept,
	})
	if err != nil {
		return result, err
	}

	// #197 I2 fix: see PurgeMergedPak's own doc comment - exmodz mods have
	// no per-mod deployment for the loop above to have already undeployed.
	// #197 postsmoke fix: Warnings, not Notes, AND emit PurgeWarning -
	// cmd/lmm/purge.go's own doc comment claims every Notes/Warnings entry
	// has a corresponding live event; this one didn't, so it was
	// completely invisible (not even --verbose-gated).
	if perr := s.purgeMergedPak(ctx, game, profileName, opts.Uninstall); perr != nil {
		msg := fmt.Sprintf("could not remove merged pak: %v", perr)
		result.Warnings = append(result.Warnings, msg)
		if sink != nil {
			sink(WarningEvent{Scope: Scope{Op: OpPurge}, Phase: PurgeWarning, Message: msg})
		}
	}

	restorePlugins()
	if res := plugins; res != nil {
		result.Plugins = res
		for _, w := range res.warnings() {
			result.Warnings = append(result.Warnings, w)
			if sink != nil {
				sink(WarningEvent{Scope: Scope{Op: OpPurge}, Phase: PurgeWarning, Message: w})
			}
		}
	}
	result.LoadOrders = loadOrders
	for _, w := range loadOrderWarnings(loadOrders) {
		result.Warnings = append(result.Warnings, w)
		if sink != nil {
			sink(WarningEvent{Scope: Scope{Op: OpPurge}, Phase: PurgeWarning, Message: w})
		}
	}

	// #350 re-review finding N2: a purge is now a REMOVAL path that puts
	// originals back (ruling (a)), so it is a path a put-back can fail on -
	// and WarnWriter alone is the CLI's stderr but the SERVER's stderr under
	// `lmm serve`, where a browser user would never see it and the pending
	// entry would be drained onto whatever deploy/install/update ran next.
	// Drained here, exactly as deployProfile/ApplyInstall/applyUpdate do it.
	s.takeCaptureWarnings(game.ID, OpPurge, PurgeWarning, &result.Warnings, func(e Event) {
		if sink != nil {
			sink(e)
		}
	})

	return result, nil
}
