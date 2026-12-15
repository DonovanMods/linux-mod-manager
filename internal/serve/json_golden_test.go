package serve

// JSON contract goldens for internal/serve's OWN wire types
// (docs/plans/2026-08-30-serve-impl.md Task 7). Everything under
// /api/v1 that is a frozen core document is already goldened in
// internal/core; what is pinned HERE is the small set of documents serve
// itself defines - the job status document, the plan and job-start
// request/response envelopes, and the error envelope every failure uses.
// They are wire surface a client parses, so they get the same treatment
// every other wire type in this repo gets: a recorded golden, plus the
// go/ast ratchet (json_contract_coverage_test.go) that fails the build if a
// serve type gains json tags without gaining one.

import (
	"bytes"
	"encoding/json/jsontext"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/stretchr/testify/require"
)

// updateServeJSONGoldens re-records this package's wire goldens. Run ONCE:
//
//	go test ./internal/serve/ -run TestServeJSONGoldens -update-serve-json-goldens
//
// After that the files are frozen. Named -update-serve-json-goldens rather
// than -update for the same reason every other package's flag has its own
// name (internal/core's -update-json-goldens, cmd/lmm's -update): a
// re-record must only ever touch the goldens the author meant to change.
var updateServeJSONGoldens = flag.Bool("update-serve-json-goldens", false, "rewrite internal/serve/testdata/json/*.golden")

// goldenTime is the fixed timestamp every golden with a time field uses, so
// a golden diff is never just "the clock moved".
var goldenTime = time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)

// goldenDeployResult is the core result document the succeeded-job goldens
// carry. internal/core already pins DeployResult's own shape; it appears
// here only so jobStatus's "result" member is pinned as carrying the core
// document verbatim rather than some serve-side re-rendering of it.
var goldenDeployResult = &core.DeployResult{
	Deployed:       2,
	Skipped:        []core.InstalledRef{{SourceID: "fake", ModID: "m2", Name: "Mod Two", Reason: "disabled"}},
	Warnings:       []string{"could not sync merged pak"},
	Notes:          []string{"1 mod was already deployed"},
	MergedArtifact: "zzz-lmm-merged.pak",
	MergedMods:     3,
	RawFallbacks:   1,
}

func boolPtr(b bool) *bool { return &b }

func TestServeJSONGoldens(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{
			// The succeeded shape: a result document, no error, and the
			// event counters that let a late viewer say whether the history
			// it can still replay is complete.
			"job_status",
			jobStatus{
				ID:            "0123456789abcdef0123456789abcdef",
				Kind:          "deploy",
				State:         jobSucceeded,
				StartedAt:     goldenTime,
				EndedAt:       goldenTime.Add(3 * time.Second),
				Result:        goldenDeployResult,
				EventCount:    12,
				DroppedEvents: 4,
			},
		},
		{
			// The failed shape: no result, and the same {"error","details"}
			// envelope /api/v1's synchronous failures use - typed details
			// included, so a client parses one failure shape everywhere.
			"job_status_failed",
			jobStatus{
				ID:        "fedcba9876543210fedcba9876543210",
				Kind:      "install",
				State:     jobFailed,
				StartedAt: goldenTime,
				EndedAt:   goldenTime.Add(time.Second),
				Error: &apiErrorEnvelope{
					Error: "file conflicts detected",
					Details: (&core.ConflictError{Conflicts: []core.Conflict{{
						RelativePath:    "Mods/a.pak",
						CurrentSourceID: "fake",
						CurrentModID:    "m9",
					}}}).Details(),
				},
				EventCount: 3,
			},
		},
		{
			// A running job: no result, no error, no end time.
			"job_status_running",
			jobStatus{
				ID:         "aaaabbbbccccddddeeeeffff00001111",
				Kind:       "deploy",
				State:      jobRunning,
				StartedAt:  goldenTime,
				EventCount: 1,
			},
		},
		{
			// The activity tray's index row: jobStatus without the result
			// document, which is the whole point of the type (activity.go).
			// The failed shape, because that is the one carrying an
			// envelope - the fact the tray offers a next step from.
			"job_summary",
			jobSummary{
				ID:        "fedcba9876543210fedcba9876543210",
				Kind:      "install",
				State:     jobFailed,
				StartedAt: goldenTime,
				EndedAt:   goldenTime.Add(time.Second),
				Error: &apiErrorEnvelope{
					Error: "file conflicts detected",
					Details: (&core.ConflictError{Conflicts: []core.Conflict{{
						RelativePath:    "Mods/a.pak",
						CurrentSourceID: "fake",
						CurrentModID:    "m9",
					}}}).Details(),
				},
				EventCount:    3,
				DroppedEvents: 1,
			},
		},
		{
			// Issue 364: a finished update batch's index row carries its
			// outcome tally, so the control that started it renders the
			// count on the same frame that says it is over. Succeeded, and
			// still not all good - the reason the tally exists at all.
			"job_summary_tally",
			jobSummary{
				ID:        "0123456789abcdef0123456789abcdef",
				Kind:      "updates",
				State:     jobSucceeded,
				StartedAt: goldenTime,
				EndedAt:   goldenTime.Add(2 * time.Second),
				Tally: &jobTally{
					Kind:         "updates",
					Applied:      1,
					Skipped:      1,
					SkippedNotes: []string{"Better Boots — Better Boots is locked at v1.0; run lmm mod unlock to update it"},
				},
				EventCount: 6,
			},
		},
		{
			// #587: the automatic update pass's job - an ordinary updates
			// job that says no user started it.
			"job_summary_auto",
			jobSummary{
				ID:        "0123456789abcdef0123456789abcdef",
				Kind:      "updates",
				Origin:    jobOriginAuto,
				State:     jobSucceeded,
				StartedAt: goldenTime,
				EndedAt:   goldenTime.Add(2 * time.Second),
				Tally: &jobTally{
					Kind:    "updates",
					Applied: 2,
				},
				EventCount: 9,
			},
		},
		{
			// #655: a running collection import names its game and the
			// collection, so a reloaded page can still call it one.
			"job_summary_collection",
			jobSummary{
				ID:         "0123456789abcdef0123456789abcdef",
				Kind:       "profile_import",
				State:      jobRunning,
				StartedAt:  goldenTime,
				Game:       "skyrim-se",
				Profile:    "default",
				Collection: "Long Collection",
				EventCount: 0,
			},
		},
		{
			// The updates shape: applied/failed/skipped and the skipped
			// items' own sentences.
			"job_tally",
			jobTally{
				Kind:         "updates",
				Applied:      2,
				Failed:       1,
				Skipped:      1,
				SkippedNotes: []string{"Workshop Map — Steam updates this item itself"},
			},
		},
		{
			// The catalog_relink shape (#590): the re-links made, and each
			// one in words.
			"job_tally_catalog_relink",
			jobTally{
				Kind:    "catalog_relink",
				Applied: 1,
				Notes:   []string{"Bear Mount moved to a new ID in Icarus (Project Daedalus); re-linked (dLs3nvmWj5uOPnXxezGe -> 8m1z04vNo2CCdKcD2C0H)"},
			},
		},
		{
			// The profile_import shape: installed/failed/skipped and a
			// warnings count, with no applied member at all.
			"job_tally_profile_import",
			jobTally{
				Kind:      "profile_import",
				Installed: 3,
				Failed:    1,
				Skipped:   2,
				Warnings:  1,
			},
		},
		{
			// #685 review: the adopt modal's picks, sent when the adopt is
			// confirmed instead of re-planning on every tick.
			"adopt_apply_request",
			adoptApplyRequest{Only: []string{}, ManagedElsewhere: []string{"TradeSkillMaster"}, ManagedBy: "TSM app"},
		},
		{
			// #685: an adopt - what it adopted, and each entry it skipped
			// or could not adopt, in words.
			"job_tally_adopt",
			jobTally{
				Kind:         "adopt",
				Applied:      2,
				Failed:       1,
				Skipped:      1,
				SkippedNotes: []string{`TradeSkillMaster — duplicate of "TradeSkillMaster"`},
				Notes:        []string{"BrokenAddon — failed: listing its files: permission denied"},
			},
		},
		{
			// #608: a fill - installed, failed, and the pins still pending.
			"job_tally_profile_fill",
			jobTally{Kind: "profile_fill", Installed: 2, Failed: 1, Skipped: 5, Warnings: 1},
		},
		{
			// GET /api/v1/jobs, newest first: one running job above one
			// finished one, so the golden pins both row shapes and the
			// order in the same document.
			"jobs_index",
			jobsIndex{Jobs: []jobSummary{
				{
					ID:         "aaaabbbbccccddddeeeeffff00001111",
					Kind:       "deploy",
					State:      jobRunning,
					StartedAt:  goldenTime.Add(10 * time.Second),
					EventCount: 1,
				},
				{
					ID:         "0123456789abcdef0123456789abcdef",
					Kind:       "deploy",
					State:      jobSucceeded,
					StartedAt:  goldenTime,
					EndedAt:    goldenTime.Add(3 * time.Second),
					EventCount: 12,
				},
			}},
		},
		{
			// One job_progress frame of the multiplexed activity stream: a
			// SUMMARY of one core event, not core.MarshalEvent's frozen
			// {"type","data"} envelope, which stays the per-job stream's
			// contract (activity.go's frame vocabulary). Downloaded and
			// TotalBytes are the byte-delta fallback's fields
			// (task-2-review.md Important 1) - pinned here alongside the
			// step-style fields even though no single core event sets both
			// halves at once, so one golden covers the whole wire shape.
			"job_progress_frame",
			jobProgressFrame{
				JobID:      "0123456789abcdef0123456789abcdef",
				Kind:       "install",
				Type:       "step",
				Op:         "install",
				Phase:      core.InstallDeploying.String(),
				Detail:     "linking files",
				ModName:    "Mod One",
				Index:      1,
				Total:      2,
				Downloaded: 12582912,
				TotalBytes: 20971520,
			},
		},
		{
			// #664: a frame that says which of one mod's files it is about
			// - an update's download tick for its second file of two. Its
			// own golden, so the frame above stays as it was.
			"job_progress_frame_file",
			jobProgressFrame{
				JobID:     "0123456789abcdef0123456789abcdef",
				Kind:      "updates",
				Type:      "download",
				Op:        "update",
				Phase:     core.UpdateDownloading.String(),
				ModName:   "Mod One",
				Percent:   40,
				FileIndex: 2,
				FileTotal: 2,
			},
		},
		{
			// #677: a verify --fix job's progress tick names its pass
			// (verify_ + core.VerifyPhase) and counts what that pass walks.
			"job_progress_frame_verify",
			jobProgressFrame{
				JobID: "0123456789abcdef0123456789abcdef",
				Kind:  "verify_fix",
				Type:  "verify",
				Op:    "verify",
				Phase: verifyFramePhase(core.VerifyPhaseDeployed),
				Index: 1200,
				Total: 23236,
			},
		},
		{
			// One read_progress frame (#583): how far a GET that named a
			// ?progress= token has got - the update check here, the Health
			// card's verify the other Read value.
			"read_progress_frame",
			readProgressFrame{
				Token:   "r1a2b3",
				Read:    readUpdates,
				GameID:  "g1",
				Profile: "default",
				ModName: "Mod One",
				Index:   17,
				Total:   42,
			},
		},
		{
			// #671: a frame saying what the read is waiting on - a source
			// waiting out a rate limit - at the position the read reached.
			"read_progress_frame_notice",
			readProgressFrame{
				Token:   "r1a2b3",
				Read:    readHealth,
				GameID:  "g1",
				Profile: "default",
				ModName: "Mod One",
				Index:   17,
				Total:   42,
				Notice:  "Rate limited by NexusMods; retrying in 30s (attempt 2 of 3).",
			},
		},
		{
			// #677: a verify's frame names the pass it is in; the
			// deployed-content pass counts files, not mods.
			"read_progress_frame_phase",
			readProgressFrame{
				Token:   "r1a2b3",
				Read:    readHealth,
				GameID:  "g1",
				Profile: "default",
				Phase:   string(core.VerifyPhaseDeployed),
				Index:   1200,
				Total:   23236,
			},
		},
		{
			"plan_response",
			planResponse{
				PlanID: "0123456789abcdef0123456789abcdef",
				Kind:   "deploy",
				Plan: &core.DeployPlan{
					Profile: "default",
					Mods: []core.DeployPlanMod{{
						Ref:  domain.ModReference{SourceID: "fake", ModID: "m1", Version: "1.0"},
						Name: "Mod One",
						Link: []string{"Mods/one.pak"},
					}},
					Purge: []string{},
					Hooks: []string{},
				},
			},
		},
		{
			"plan_kind_details",
			// A literal, not supportedPlanKinds() - this golden pins the
			// document's SHAPE, not the registry's live contents, so it
			// doesn't churn every time a new kind is registered (task-7
			// review Minor 3). The unknown-kind test separately asserts
			// the registry's actual generated content.
			planKindDetails{SupportedKinds: []string{
				"deploy",
				"install",
				"profile_apply",
				"switch",
				"uninstall",
				"updates",
				"verify_fix",
			}},
		},
		{
			"job_start_request",
			jobStartRequest{
				PlanID:  "0123456789abcdef0123456789abcdef",
				Options: jsontext.Value(`{"accept_conflicts":true}`),
			},
		},
		{
			// PUT /api/v1/settings/auto-update's body (#586): Setup >
			// Updates' switch.
			"auto_update_request",
			autoUpdateRequest{Enabled: new(false)},
		},
		{
			// PUT /api/v1/settings/cache's body (#678): Setup > Storage's
			// setting; -1 is unlimited.
			"cache_setting_request",
			cacheSettingRequest{KeepPreviousVersions: new(3)},
		},
		{
			// POST /api/v1/plans/cache_prune's body (#678).
			"cache_prune_plan_request",
			cachePrunePlanRequest{AllGames: true, IncludeUninstalled: true},
		},
		{
			// POST /api/v1/plans/game_prune's body (#687).
			"game_prune_plan_request",
			gamePrunePlanRequest{GameIDs: []string{"1"}},
		},
		{
			// POST /api/v1/plans/profile_remove_entry's body (#687 review).
			"profile_remove_entry_plan_request",
			profileRemoveEntryPlanRequest{SourceID: "curseforge", ModID: "26886"},
		},
		{
			"job_start_response",
			newJobStartResponse("fedcba9876543210fedcba9876543210"),
		},
		{
			"deploy_plan_request",
			deployPlanRequest{
				Purge:      true,
				All:        true,
				ModID:      "m1",
				SourceID:   "fake",
				LinkMethod: "hardlink",
				Force:      true,
				SkipHooks:  true,
			},
		},
		{
			// #225's install options, both halves: what the PLAN previews
			// (which version's files the candidate pool is drawn from) and
			// what the confirm page finally applies - including the
			// conflict answer v2 Phase 3 Ruling 1 says a caller re-runs
			// Apply with.
			"install_plan_request",
			installPlanRequest{
				SourceID:     "fake",
				ModID:        "m2",
				Version:      "2.0",
				ShowArchived: true,
				// #326: `lmm install --no-deps`. Populated here for the same
				// reason every other optional member is - this golden pins
				// every key's shape, not one plausible request.
				NoDeps: true,
			},
		},
		{
			"install_apply_request",
			installApplyRequest{
				Version:         "2.0",
				FileIDs:         []string{"f1", "f2"},
				AcceptConflicts: true,
				Force:           true,
				SkipHooks:       true,
				// #326: `lmm install --skip-verify`, the closing wave's
				// last parity-ledger flag. Populated for the same reason
				// every other optional member is - this golden pins every
				// key's shape, not one plausible request.
				SkipVerify: true,
			},
		},
		{
			// #226's uninstall options, both halves: what the PLAN is
			// computed with, and what the confirm page's checkboxes finally
			// apply.
			"uninstall_plan_request",
			uninstallPlanRequest{
				ModID:     "m1",
				SourceID:  "fake",
				KeepCache: true,
				SkipHooks: true,
			},
		},
		{
			"uninstall_apply_request",
			uninstallApplyRequest{KeepCache: true, Force: true, SkipHooks: true},
		},
		{
			// #74's batch, both halves of its options. The batch's own two
			// documents are NOT here: since #324 they are core's
			// UpdateBatchPlan/UpdateBatchResult, goldened in
			// internal/core/testdata/json - this kind only decodes the
			// request halves now (kind_updates.go).
			"updates_plan_request",
			updatesPlanRequest{Mods: []string{"fake:m1", "fake:m2"}},
		},
		{
			"updates_apply_request",
			updatesApplyRequest{Force: true, SkipHooks: true},
		},
		// #615: the FOMOD answers every install-shaped job accepts, keyed
		// by "<source-id>:<mod-id>" - the installer wizard's re-post. One
		// golden per request, each with only the new member set, so the
		// existing goldens above stay byte-identical.
		{"install_apply_request_fomod", installApplyRequest{Fomod: sampleServeFomodAnswers()}},
		{"profile_import_apply_request_fomod", profileImportApplyRequest{Install: true, Fomod: sampleServeFomodAnswers()}},
		{"import_archive_apply_request_fomod", importArchiveApplyRequest{Fomod: sampleServeFomodAnswers()}},
		{"update_from_archive_apply_request_fomod", updateFromArchiveApplyRequest{Fomod: sampleServeFomodAnswers()}},
		{"updates_apply_request_fomod", updatesApplyRequest{Fomod: sampleServeFomodAnswers()}},
		// #615: "Reconfigure installer…" (kind_mod_fomod.go), both halves.
		{"mod_fomod_plan_request", modFomodPlanRequest{SourceID: "nexusmods", ModID: "12604"}},
		// #683: "Restore lmm's files…" names the mod; its apply takes nothing.
		{"mod_restore_plan_request", modRestorePlanRequest{SourceID: "nexusmods", ModID: "12604"}},
		// #689: "Reinstall…", "Reset installation…" and the update confirmation's
		// "Reset installation"; "Restore set-aside files…" names the mod.
		{"mod_reinstall_plan_request", modReinstallPlanRequest{SourceID: "nexusmods", ModID: "12604", Reset: true, Update: true}},
		{"mod_reinstall_apply_request", modReinstallApplyRequest{Fomod: sampleServeFomodAnswers(), AcceptConflicts: true, Force: true, SkipHooks: true, SkipVerify: true}},
		{"mod_restore_set_aside_plan_request", modRestoreSetAsidePlanRequest{SourceID: "nexusmods", ModID: "12604"}},
		{
			"mod_fomod_apply_request",
			modFomodApplyRequest{Fomod: sampleServeFomodAnswers(), AcceptConflicts: true, Force: true, SkipHooks: true, SkipVerify: true},
		},
		{
			// api_mod_settings.go's two request bodies: an explicit version
			// (the full mod page's versions-table "lock this version"
			// affordance - the slide-over's own lock checkbox sends an
			// empty one, which carries no json key and pins nothing new).
			"mod_lock_request",
			modLockRequest{Version: "1.2.0"},
		},
		{
			// #668: the Conflicts card's "Mark as intended" / "Unmark".
			"known_conflicts_request",
			knownConflictsRequest{Pairs: []core.ConflictPair{{Winner: "nexusmods:7", Loser: "nexusmods:42"}}},
		},
		{
			// #668: accept every present conflict as it stands.
			"known_conflicts_request_all_current",
			knownConflictsRequest{AllCurrent: true},
		},
		{
			// #592: the mod panel's category Save; "" clears.
			"mod_category_request",
			modCategoryRequest{Category: "Weapons"},
		},
		{
			// #592: the category picker's suggestions.
			"categories_document",
			categoriesDocument{Categories: []string{"armour", "Weapons"}},
		},
		{
			// #542: the Updates card's Skip sends the row's own new_version.
			"mod_skip_update_request",
			modSkipUpdateRequest{Version: "2.0"},
		},
		{
			// #684: "Managed by another program…" names the program.
			"mod_managed_elsewhere_request",
			modManagedElsewhereRequest{By: "TradeSkillMaster app"},
		},
		{
			// #667: Skip all sends the rows the Updates card shows.
			"updates_skip_all_request",
			updatesSkipAllRequest{Updates: []core.UpdateSkipItem{{SourceID: "nexusmods", ModID: "42", NewVersion: "2.0"}}},
		},
		{
			// #679: the Updates card's Dismiss on one notice...
			"notices_dismiss_request",
			noticesDismissRequest{Kind: noticeManualOnlyCleared, SourceID: "curseforge", ModID: "42"},
		},
		{
			// ...and its Dismiss all.
			"notices_dismiss_request_all",
			noticesDismissRequest{All: true},
		},
		{
			"notices_dismiss_result",
			noticesDismissResult{Dismissed: 1},
		},
		{
			"mod_update_policy_request",
			modUpdatePolicyRequest{Policy: domain.UpdatePinned},
		},
		{
			// #330's new "rollback" plan kind (kind_rollback.go), both
			// halves: what the PLAN is computed with, and RollbackOptions'
			// own Force/SkipHooks as the confirm page's apply-time choice -
			// the same plan/apply split uninstall's own two requests use.
			"rollback_plan_request",
			rollbackPlanRequest{ModID: "m1", SourceID: "fake"},
		},
		{
			"rollback_apply_request",
			rollbackApplyRequest{Force: true, SkipHooks: true},
		},
		{
			// #326's pak-conversion body (epic live review C-3): a REQUIRED
			// boolean (I-1: enforced by handleAPIModConvert refusing a nil
			// Enabled, since json/v2 has no "required" tag), so the key is
			// always present on the wire - `lmm mod convert <mod-id>
			// <on|off>` makes the caller say which way, and an omitted
			// member must never silently mean "off".
			"mod_convert_request",
			modConvertRequest{Enabled: boolPtr(true)},
		},
		{
			// #326's three parity kinds (epic live review C-3). purge
			// carries the same three options at plan and apply time for the
			// reason #226 gives for uninstall's: the plan is computed with
			// them so the preview tells the truth, and the apply carries
			// what the confirm modal finally chose.
			"purge_plan_request",
			purgePlanRequest{Uninstall: true, SkipHooks: true},
		},
		{
			"purge_apply_request",
			purgeApplyRequest{Uninstall: true, Force: true, SkipHooks: true},
		},
		{
			// #350's three snapshot request bodies. The create's name is
			// optional (an empty one gets core's shared default, which is
			// what the card's "Snapshot now" button relies on); the
			// restore names its snapshot in the body, like every kind that
			// acts on something you picked from a list rather than on the
			// current selection.
			"snapshot_create_request",
			snapshotCreateRequest{Name: "before-tweaks"},
		},
		{
			"snapshot_restore_plan_request",
			snapshotRestorePlanRequest{Snapshot: "before-tweaks"},
		},
		{
			// no_safety_snapshot is named in the NEGATIVE, as the CLI flag
			// is, because the safety copy is the default: a restore's whole
			// purpose is to discard the present state, so a caller should
			// not have to remember to ask for a way back.
			"snapshot_restore_apply_request",
			snapshotRestoreApplyRequest{SkipHooks: true, Force: true, NoSafetySnapshot: true},
		},
		{
			// profile_sync names its target profile in the body, like its
			// two siblings; ApplyProfileSync takes no options, so its apply
			// struct has no json tags and pins nothing (the same shape
			// switch and profile_apply have).
			"profile_sync_plan_request",
			profileSyncPlanRequest{Profile: "survival"},
		},
		{
			// #613: collection_update names its profile in the body, and
			// --with-optional is plan-time, as on the import.
			"collection_update_plan_request",
			collectionUpdatePlanRequest{Profile: "survival", WithOptional: true, Optional: []string{"12:120"}},
		},
		{
			// #613: every `lmm profile sync --collection` choice is an
			// apply-time option, so the plan view's checkboxes never
			// re-fetch the collection.
			"collection_update_apply_request",
			collectionUpdateApplyRequest{
				Remove: []string{"nexusmods:2"}, RemoveObsolete: true,
				Override: []string{"nexusmods:4"}, OverrideConflicts: true,
				AllowAnyOverrides: true, Fomod: sampleServeFomodAnswers(),
			},
		},
		{
			// issue 269's workshop adopt: refresh is the ONE choice it
			// offers, and it is a plan-time one - the decision itself is
			// expressed by starting the job or not. Its apply struct has
			// no json tags and pins nothing, the same shape adopt has.
			"workshop_adopt_plan_request",
			workshopAdoptPlanRequest{Refresh: true},
		},
		{
			// mod_relink's split follows core's own: the RE-LINK is plan
			// time (it is what the plan describes - From, To, the lock
			// refusal), the metadata overrides are apply time
			// (core.RelinkOptions is what ApplyRelinkMod reads them from).
			"mod_relink_plan_request",
			modRelinkPlanRequest{
				ModID:       "m1",
				SourceID:    "fake",
				NewSourceID: "curseforge",
				NewModID:    "999",
			},
		},
		{
			"mod_relink_apply_request",
			modRelinkApplyRequest{Name: "Renamed", Version: "2.0", Author: "Somebody"},
		},
		{
			// #437's mod copy: WHERE to copy is plan time (it is what the
			// plan describes - the destination, the mod or all, already
			// listed or not); Replace is apply time, the answer to an
			// already-listed destination (core.CopyModOptions).
			"mod_copy_plan_request",
			modCopyPlanRequest{To: "survival", SourceID: "fake", ModID: "m1"},
		},
		{
			"mod_copy_plan_request_all",
			modCopyPlanRequest{To: "survival", All: true},
		},
		{
			"mod_copy_apply_request",
			modCopyApplyRequest{Replace: true},
		},
		{
			// The two profile flows' plan requests. Neither has an apply
			// request with anything in it - ApplyProfileSwitch and
			// ProfileApplyOptions both take no options - so their empty
			// structs carry no json tags and pin nothing.
			"switch_plan_request",
			switchPlanRequest{Profile: "modded"},
		},
		{
			"profile_apply_plan_request",
			profileApplyPlanRequest{Profile: "modded"},
		},
		{
			// #332's profile-import halves: the exported document arrives
			// as TEXT (the SPA reads the picked file and posts its
			// contents), and the apply half is core.ProfileImportOptions'
			// three fields - `lmm profile import`'s own flags.
			"profile_import_plan_request",
			profileImportPlanRequest{Data: "name: survival\ngame_id: g1\nmods: []\n"},
		},
		{
			"profile_import_apply_request",
			profileImportApplyRequest{Install: true, Force: true, NoInstall: true},
		},
		{
			// #621: a .lmmc is binary, so the SPA posts it base64-encoded,
			// optionally naming the profile; the apply half's with_hooks is
			// `--with-hooks`.
			"profile_import_plan_request_lmmc",
			profileImportPlanRequest{DataBase64: "UEsDBA==", ProfileName: "coop"},
		},
		{
			// #621 web parity: a document staged by POST /api/v1/uploads,
			// so the web UI imports what the CLI does.
			"profile_import_plan_request_upload",
			profileImportPlanRequest{UploadID: "a1b2c3", ProfileName: "coop"},
		},
		{
			// #607: a NexusMods collection, with one optional item opted in.
			"profile_import_plan_request_nexus_collection",
			profileImportPlanRequest{NexusCollection: "xk05aw@325", Optional: []string{"3863:1"}, ProfileName: "essentials"},
		},
		{
			// #622: an lmm collection (or profile export) at an https
			// address, which core fetches.
			"profile_import_plan_request_url",
			profileImportPlanRequest{URL: "https://example.invalid/shared/coop.lmmc", ProfileName: "coop"},
		},
		{
			// #623: the mods an export about to be downloaded bundles,
			// checked when its collection identity is recorded.
			"profile_collection_request",
			profileCollectionRequest{Bundle: []string{"local:6f1d…"}},
		},
		{
			"profile_import_apply_request_with_hooks",
			profileImportApplyRequest{Install: true, WithHooks: true},
		},
		{
			// #621's override gate: allow_any_overrides is
			// `--allow-any-overrides`.
			"profile_import_apply_request_any_overrides",
			profileImportApplyRequest{Install: true, AllowAnyOverrides: true},
		},
		{
			// #666: switch is `--switch`, the import modal's "Switch to
			// this profile when the import finishes".
			"profile_import_apply_request_switch",
			profileImportApplyRequest{Install: true, Switch: true},
		},
		{
			// #332's one-member profile body, shared by POST
			// /api/v1/profiles (the name to create) and POST
			// /api/v1/profiles/{name}/rename (the name to rename TO).
			"profile_name_request",
			profileNameRequest{Name: "survival"},
		},
		{
			// #332's reorder request: the new load order as the same mod
			// identifiers `lmm profile reorder` takes, lowest priority
			// first (api_profiles.go).
			"profile_reorder_request",
			profileReorderRequest{IDs: []string{"fake:m2", "fake:m1"}},
		},
		{
			// #617's plugin edit request: the Plugins tab's move, as the
			// core.PluginEdit `lmm plugins move` builds, run for real.
			"plugin_edit_request",
			pluginEditRequest{Edit: core.PluginEdit{Op: core.PluginOpMove, Plugin: "Patch.esp", Before: "SkyUI_SE.esp"}},
		},
		{
			// #617's sort preview: dry_run stops at the plan.
			"plugin_edit_request_dry_run",
			pluginEditRequest{Edit: core.PluginEdit{Op: core.PluginOpSort}, DryRun: true},
		},
		{
			// #620's load-order edit request: the load-order tab's move, as
			// the core.FileLoadOrderEdit `lmm load-order move` builds.
			"load_order_edit_request",
			loadOrderEditRequest{Edit: core.FileLoadOrderEdit{ID: "cyberpunk2077-archive", Op: core.LoadOrderOpMove, File: "b.archive", To: core.LoadOrderMoveFirst}},
		},
		{
			// #332's per-finding Repair: `lmm verify --mod <id>`'s own
			// filter, set on both halves of the flow from this one request
			// (kind_verify_fix.go).
			"verify_fix_plan_request",
			verifyFixPlanRequest{ModFilter: "42"},
		},
		{
			// #333's adopt plan request. Its apply half carries the
			// modal's picks (#685 review, adopt_apply_request).
			"adopt_plan_request",
			adoptPlanRequest{SkipMatch: true},
		},
		{
			// #684: the adopt modal's per-entry "Managed by another
			// program" and the program's name.
			"adopt_plan_request_managed",
			adoptPlanRequest{ManagedElsewhere: []string{"TradeSkillMaster"}, ManagedBy: "TSM app"},
		},
		{
			// #685: the adopt modal's per-entry "Adopt" boxes - the entries
			// picked, beside the managed one.
			"adopt_plan_request_only",
			adoptPlanRequest{Only: []string{"Questie"}, ManagedElsewhere: []string{"TradeSkillMaster"}, ManagedBy: "TSM app"},
		},
		{
			// #608: a fill over staged uploads; an empty list plans the
			// pending pins alone.
			"profile_fill_plan_request",
			profileFillPlanRequest{UploadIDs: []uploadID{"0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"}},
		},
		{
			// #608: where the fill's folder chooser opens.
			"downloads_folder",
			downloadsFolder{Path: "/home/user/Downloads"},
		},
		{
			"profile_fill_plan_request_folder",
			profileFillPlanRequest{Folder: "/home/user/Downloads"},
		},
		{
			"profile_fill_apply_request",
			profileFillApplyRequest{Fomod: sampleServeFomodAnswers()},
		},
		{
			// #660: the Finish collection panel's actions.
			"collection_finish_plan_request",
			collectionFinishPlanRequest{Retry: []string{"nexusmods:4044"}, UseCurrent: []string{"nexusmods:266"},
				SkipFile: []string{"nexusmods:105"}, Skip: []string{"nexusmods:999"}},
		},
		{
			"collection_finish_plan_request_retry_all",
			collectionFinishPlanRequest{RetryAll: true},
		},
		{
			"collection_finish_apply_request",
			collectionFinishApplyRequest{Fomod: sampleServeFomodAnswers()},
		},
		{
			// #333's import_archive halves. The plan request names a STAGED
			// UPLOAD, never a path; the apply request's accept_conflicts is
			// the Overwrite affordance, which maps to
			// ImportArchiveOptions.AcceptConflicts rather than Force (see
			// kind_import_archive.go for why the two are not the same
			// question).
			"import_archive_plan_request",
			importArchivePlanRequest{
				UploadID: "0123456789abcdef0123456789abcdef",
				SourceID: "nexusmods",
				ModID:    "1234",
			},
		},
		{
			"import_archive_apply_request",
			importArchiveApplyRequest{AcceptConflicts: true, Force: true, SkipHooks: true},
		},
		{
			// #535's "Install from file…": the failed install's identity
			// and the file it tried; version only once a plan has answered
			// version_required. The apply's accept_mismatch is "Install
			// anyway".
			"import_archive_plan_request_install_from_file",
			importArchivePlanRequest{
				UploadID:        "0123456789abcdef0123456789abcdef",
				SourceID:        "curseforge",
				ModID:           "8939586",
				InstallFromFile: true,
				ExpectedFileID:  "5001",
				Version:         "1.2.3",
			},
		},
		{
			"import_archive_apply_request_install_from_file",
			importArchiveApplyRequest{AcceptMismatch: true},
		},
		{
			// #530's update_from_archive halves. The plan request names a
			// staged upload and the INSTALLED mod it updates; version is
			// only sent once a plan has answered version_required. The apply
			// request's accept_mismatch is "Update anyway".
			"update_from_archive_plan_request",
			updateFromArchivePlanRequest{
				UploadID: "0123456789abcdef0123456789abcdef",
				SourceID: "curseforge",
				ModID:    "8939586",
				Version:  "339-1",
			},
		},
		{
			"update_from_archive_apply_request",
			updateFromArchiveApplyRequest{AcceptMismatch: true, Force: true, SkipHooks: true},
		},
		{
			// #333's upload receipt: the opaque handle a plan request names
			// the archive by, and what was actually staged.
			"upload_response",
			uploadResponse{
				UploadID: "0123456789abcdef0123456789abcdef",
				Filename: "SomeMod-1.2.zip",
				Size:     418209792,
			},
		},
		{
			// #333's custom-source editor bodies: the draft a validate
			// request carries (with `lmm source validate`'s two probe
			// flags), and the definition text a save carries. The id a save
			// targets is in the PATH, never here - "save THIS source" must
			// not be able to retarget another one, the same rule the
			// profile and auth routes follow.
			"source_validate_request",
			sourceValidateRequest{
				YAML:    "id: my-mods\nname: My Mods\ntype: directory\ndirectory:\n  path: ~/mods\n",
				Probe:   true,
				ProbeID: "12345",
			},
		},
		{
			"source_save_request",
			sourceSaveRequest{YAML: "id: my-mods\nname: My Mods\ntype: directory\ndirectory:\n  path: ~/mods\n"},
		},
		{
			// #410: POST /api/v1/sources/{id}/index's body - refresh skips
			// the index TTL, like `lmm source index --refresh`.
			"source_index_refresh_request",
			sourceIndexRefreshRequest{Refresh: true},
		},
		{
			// #410: POST /api/v1/indexes/prune's body. only carries a
			// preview's "source/community" keys, binding the confirmed run
			// to exactly what the preview listed.
			"index_prune_request",
			indexPruneRequest{All: true, Only: []string{"thunderstore/content-warning", "thunderstore/lethal-company"}},
		},
		{
			"api_error_envelope",
			apiErrorEnvelope{
				Error:   "profile switch finished with warnings",
				Details: (&core.ProfileWarningsError{Warnings: []string{"1 mod could not be undeployed"}}).Details(),
			},
		},
		{
			// #655: a failure naming several mods lists them, one entry
			// each, after details.
			"api_error_envelope_items",
			apiErrorEnvelope{
				Error: "nexusmods:266: stored file no longer available upstream\nnexusmods:57339: zip: unsupported compression algorithm",
				Items: []core.ItemFailure{
					{SourceID: "nexusmods", ModID: "266", Name: "Skyrim Upscaled", Reason: "stored file no longer available upstream", Refusal: core.RefusalOther},
					{SourceID: "nexusmods", ModID: "57339", Reason: "zip: unsupported compression algorithm", Refusal: core.RefusalOther},
				},
			},
		},
		{
			// #330's un-orphaning of AvailableModVersions: the wrapper
			// document the full mod page's versions table renders. The
			// Supported-false shape (a source with no version metadata) is
			// covered live by api_mod_files_test.go rather than a second
			// golden row - it is the same two fields with different values,
			// not a different wire shape.
			"mod_versions_document",
			modVersionsDocument{Versions: []string{"1.0", "2.0"}, Supported: true},
		},
		{
			"selection_error_details",
			selectionErrorDetails{
				Games: []core.GameListEntry{{
					Game: domain.Game{
						ID: "g1", Name: "Fixture Game",
						InstallPath: "/games/g1", ModPath: "/games/g1/Mods",
						LinkMethod: domain.LinkSymlink,
					},
					Default: true,
				}},
				Profiles: []string{"default", "modded"},
			},
		},
		{
			// #307/#333's game-add body: core.GameSpec's wire fields, so a
			// core.GameSpecError's "field" member points straight at the
			// input that produced it. game_id, mod_path, (#206)
			// from_steam_app_id and (#545) from_detected are the optional
			// members - all populated
			// here, since the golden's job is to pin every key's shape, not
			// one plausible request.
			"game_add_request",
			gameAddRequest{
				SourceID:       "curseforge",
				Identifier:     "432",
				Name:           "Minecraft",
				GameID:         "minecraft",
				InstallPath:    "/games/minecraft",
				ModPath:        "/games/minecraft/mods",
				FromSteamAppID: "526870",
				FromDetected:   "battlenet:wow_classic",
			},
		},
		{
			// #359's additive loader member on the same body, in its own
			// golden rather than folded into the one above: the loaderless
			// add is the overwhelmingly common request and its shape must
			// stay pinned as the one it always was.
			"game_add_request_loader",
			gameAddRequest{
				SourceID:    "nexusmods",
				Identifier:  "valheim",
				Name:        "Valheim",
				InstallPath: "/games/valheim",
				ModPath:     "/games/valheim",
				Loader: &core.LoaderSpec{
					Kind: "bepinex", Version: "5.4.23.5", Runtime: "mono", Bootstrap: "proton",
				},
			},
		},
		{
			// #326's source<->game mapping body (epic live review C-4): the
			// FULL map the game ends up with, keyed by registered source id.
			// Two entries with one empty identifier, because both shapes are
			// real - a NexusMods slug, and a directory source that keys the
			// game by nothing at all.
			"game_sources_request",
			gameSourcesRequest{Sources: map[string]string{
				"nexusmods":  "skyrimspecialedition",
				"local-mods": "",
			}},
		},
		{
			// #359: the loader member. Since #527 it may share a body with
			// the others (game_edit_request); this golden carries it alone,
			// and loader_set is what
			// distinguishes "remove the declaration" (present, null) from
			// "leave it alone" (absent).
			"game_loader_request",
			gameSourcesRequest{
				Loader:    &core.LoaderSpec{Kind: "bepinex", Version: "5.4.23.5", Bootstrap: "native"},
				LoaderSet: true,
			},
		},
		{
			// #427/#456: the mod_path repair, with the adapter edit a BepInEx
			// game's remedy pairs it with - the mod path is written first.
			"game_mod_path_request",
			gameSourcesRequest{ModPath: new("/games/valheim"), Adapter: new("bepinex")},
		},
		{
			// #527: the Setup page's one game editor - every field it
			// changed, in one body, written once or not at all.
			"game_edit_request",
			gameSourcesRequest{
				Name: new("Valheim (modded)"), InstallPath: new("/mnt/library/valheim"),
				ModPath: new("BepInEx/plugins"), Sources: map[string]string{"thunderstore": "valheim"},
				Loader: &core.LoaderSpec{Kind: "bepinex", Version: "5.4.23.5"}, LoaderSet: true,
			},
		},
		{
			// #528: the install-path edit, with the relative mod_path the
			// same body may carry - relative to the NEW install path.
			"game_install_path_request",
			gameSourcesRequest{InstallPath: new("/mnt/library/valheim"), ModPath: new("BepInEx/plugins")},
		},
		{
			// #605: the prefix members - the Wine/Proton prefix and the
			// Windows user inside it; "" clears either.
			"game_prefix_request",
			gameSourcesRequest{Prefix: new("/home/user/Games/Heroic/Prefixes/skyrim"), PrefixUser: new("dyoung")},
		},
		{
			// #606: the catalog member - which known-games catalog entry
			// the game is; "" clears it.
			"game_catalog_request",
			gameSourcesRequest{Catalog: new("skyrim-se")},
		},
		{
			// The detect apply's body: which listing rows to add, named by
			// 1-based index or slug (core.SelectDetectedGames resolves
			// both, so the golden carries one of each).
			"game_detect_select_request",
			gameDetectSelectRequest{Select: []string{"1", "valheim"}},
		},
		{
			// The Play button's body (#501, api_launch.go): a profile and
			// force, and nothing else - no member can name what runs.
			"game_launch_request",
			gameLaunchRequest{Profile: "default", Force: true},
		},
		{
			// The credential body (api_auth.go). One member: the source is
			// named in the PATH, never here, so "authenticate THIS source"
			// cannot be retargeted by the body. The value is a dummy - a
			// golden is a committed file, and no real key belongs in one.
			"auth_key_request",
			authKeyRequest{APIKey: "example-api-key"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			require.NoError(t, core.EncodeJSON(&buf, tc.value))

			path := filepath.Join("testdata", "json", tc.name+".golden")
			if *updateServeJSONGoldens {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o644))
				return
			}

			want, err := os.ReadFile(path)
			require.NoError(t, err, "missing golden - re-record with -update-serve-json-goldens")
			require.Equal(t, string(want), buf.String())
		})
	}
}

// sampleServeFomodAnswers is one mod's FOMOD answer, as the installer
// wizard sends it (#615).
func sampleServeFomodAnswers() map[string]domain.FomodChoices {
	return map[string]domain.FomodChoices{
		"nexusmods:12604": {ConfigSHA256: "9f2c4e1d", Steps: []domain.FomodStepChoice{{Name: "Main Files",
			Groups: []domain.FomodGroupChoice{{Name: "Texture Resolution", Choices: []domain.FomodOptionChoice{{Name: "2K", Idx: 0}}}}}}},
	}
}
