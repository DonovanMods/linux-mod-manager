// planrenderers.js - which component renders which plan kind.
//
// THE EXTENSION POINT. The confirm-plan framework (confirmplan.js) is one
// framework for every mutation this UI will ever have: a later unit that
// wires install, uninstall, an update batch, a profile switch or a verify
// repair adds ONE line to the table below and one renderer file beside it.
// It does not add a second modal, a second plan/confirm/job pipeline, or a
// bespoke confirm dialog of its own - the implementation plan's pre-flight
// is explicit that Unit 3 lands this and later units consume it
// (docs/plans/2026-08-31-webui-impl.md §Pre-flight, "U3 confirm framework ↔
// U4-U7 mutations").
//
// A kind with no entry is NOT an error: it falls back to GenericPlanView,
// which renders the plan document as it stands. That is deliberate - a
// mutation wired before its renderer exists still previews honestly rather
// than showing an empty modal with a live Confirm button under it.
//
// The table is a plain object of explicit imports rather than a
// self-registering side-effect import, so a renderer that stops being
// imported is a build-visible missing name here rather than a kind that
// silently degrades to the generic fallback.

import { html } from "../render.js";
import { DocumentView } from "./documentview.js";
import { DeployPlanView } from "./plan_deploy.js";
import { UninstallPlanView } from "./plan_uninstall.js";
import { RollbackPlanView } from "./plan_rollback.js";
import { InstallPlanView } from "./plan_install.js";
import { UpdatesBatchPlanView } from "./plan_updates.js";
import { VerifyFixPlanView } from "./plan_verify_fix.js";
import { ProfileImportPlanView } from "./plan_profile_import.js";
import { ImportArchivePlanView } from "./plan_import_archive.js";
import { UpdateFromArchivePlanView } from "./plan_update_from_archive.js";
import { AdoptPlanView } from "./plan_adopt.js";
import { WorkshopAdoptPlanView } from "./plan_workshop_adopt.js";
import { SwitchPlanView } from "./plan_switch.js";
import { ProfileApplyPlanView } from "./plan_profile_apply.js";
import { PurgePlanView } from "./plan_purge.js";
import { ProfileSyncPlanView } from "./plan_profile_sync.js";
import { RelinkPlanView } from "./plan_mod_relink.js";
import { CopyModPlanView } from "./plan_mod_copy.js";
import { FomodReconfigurePlanView } from "./plan_mod_fomod.js";
import { RestoreReplacedPlanView } from "./plan_mod_restore.js";
import { ReinstallPlanView } from "./plan_mod_reinstall.js";
import { RestoreSetAsidePlanView } from "./plan_mod_restore_set_aside.js";
import { SnapshotRestorePlanView } from "./plan_snapshot_restore.js";
import { CollectionUpdatePlanView } from "./plan_collection_update.js";
import { ProfileFillPlanView } from "./plan_profile_fill.js";
import { CollectionFinishPlanView } from "./plan_collection_finish.js";
import { GamePrunePlanView } from "./plan_game_prune.js";
import { ProfileRemoveEntryPlanView } from "./plan_profile_remove_entry.js";
import { CachePrunePlanView } from "./plan_cache_prune.js";

// issue 332 (issue 330 carry-2's own promise kept): "updates", "verify_fix" and
// "profile_import" each get their real renderer here, replacing the
// GenericPlanView fallback they ran on since the units that first wired
// their own kind (updates: issue 330; verify_fix, profile_import: this
// unit's own kind_verify_fix.go/kind_profile_import.go).
const renderers = {
  deploy: DeployPlanView,
  uninstall: UninstallPlanView,
  rollback: RollbackPlanView,
  install: InstallPlanView,
  updates: UpdatesBatchPlanView,
  verify_fix: VerifyFixPlanView,
  profile_import: ProfileImportPlanView,
  // issue 333's two Setup-surface kinds.
  import_archive: ImportArchivePlanView,
  adopt: AdoptPlanView,
  // issue 530: "Update from file…" over an uploaded archive.
  update_from_archive: UpdateFromArchivePlanView,
  // issue 269 Tier 1: tracking the Steam Workshop items Steam already
  // downloaded. Its preview leads with what the job will NOT do.
  workshop_adopt: WorkshopAdoptPlanView,
  // issue 334: the m8 carry's two remaining kinds. GenericPlanView stays
  // the honest fallback for the NEXT kind wired before its renderer
  // exists - it is not dead code once this table is complete.
  switch: SwitchPlanView,
  profile_apply: ProfileApplyPlanView,
  // issue 326's closing wave: the four commands the epic live review found
  // web-unreachable (C-3).
  purge: PurgePlanView,
  profile_sync: ProfileSyncPlanView,
  mod_relink: RelinkPlanView,
  // issue 437: "Copy to profile…" on a library row and the mod panel.
  mod_copy: CopyModPlanView,
  // issue 615: "Reconfigure installer…" - its questions follow in the
  // installer wizard.
  mod_fomod: FomodReconfigurePlanView,
  // issue 683: "Restore lmm's files…" on a Health row of files replaced
  // outside lmm - every file it overwrites, listed.
  mod_restore: RestoreReplacedPlanView,
  mod_reinstall: ReinstallPlanView,
  mod_restore_set_aside: RestoreSetAsidePlanView,
  // issue 613: "Update collection…" in the profiles modal.
  collection_update: CollectionUpdatePlanView,
  // issue 608: filling a collection profile's pending mods from the
  // archives the user dropped.
  profile_fill: ProfileFillPlanView,
  // issue 660: Finish collection - resolving a collection profile's items
  // left to finish.
  collection_finish: CollectionFinishPlanView,
  // issue 350's one job-shaped snapshot operation. Create and delete are
  // single-step writes with nothing to preview (api_snapshots.go), so
  // they have no plan kind and need no renderer.
  snapshot_restore: SnapshotRestorePlanView,
  // issue 678: Setup > Storage's "Prune…" - every version it removes, with
  // its size.
  cache_prune: CachePrunePlanView,
  // issue 687: Setup > Games' "Unknown games" - lmm's records of game ids
  // games.yaml does not list, and the one-entry removal a Health row's
  // "Remove from profile…" opens.
  game_prune: GamePrunePlanView,
  profile_remove_entry: ProfileRemoveEntryPlanView,
};

/** GenericPlanView is the fallback: the plan document, rendered as data. */
export function GenericPlanView({ plan }) {
  return html`
    <div class="plan plan--generic">
      <p class="plan__note">
        This mutation has no dedicated preview yet; here is the plan exactly as
        the server computed it.
      </p>
      <${DocumentView} value=${plan} />
    </div>
  `;
}

/** planRendererFor returns kind's renderer, or the generic fallback. */
export function planRendererFor(kind) {
  return renderers[kind] ?? GenericPlanView;
}
