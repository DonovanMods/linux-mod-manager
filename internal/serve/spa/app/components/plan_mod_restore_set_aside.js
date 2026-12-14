// plan_mod_restore_set_aside.js - the confirm modal's renderer for a
// core.RestoreSetAsidePlan (kind_mod_restore_set_aside.go, issue 689): the
// full mod page's "Restore set-aside files…" (`lmm mod restore-set-aside`).
//
// It lists every file it puts back, and every file in the way: core never
// overwrites one, so while any is in the way Confirm stays off and the
// plan says to move or delete it first.

import { html } from "../render.js";
import { deployedKey, deployedPath } from "../deploypath.js";

/** openRestoreSetAside opens the confirm-plan modal for mod's newest
 * set-aside. */
export function openRestoreSetAside({ actions, mod, origin, openerSelector }) {
  actions.openPlan({
    kind: "mod_restore_set_aside",
    origin,
    title: `Restore ${mod.name}'s set-aside files`,
    confirmLabel: "Restore",
    options: { source_id: mod.source_id, mod_id: mod.id },
    openerSelector,
  });
}

/** restoreSetAsideHasWork reports whether a plan puts anything back - the
 * Confirm gate (confirmplan.js). */
export function restoreSetAsideHasWork(plan) {
  return (
    (plan?.restore?.length ?? 0) > 0 && (plan?.occupied?.length ?? 0) === 0
  );
}

function PathList({ files, testID }) {
  return html`<ul class="plan__paths" data-testid=${testID}>
    ${files.map(
      (f) =>
        html`<li key=${deployedKey(f.path, f.root)} class="mono">
          ${deployedPath(f.path, f.root)}
        </li>`,
    )}
  </ul>`;
}

/** RestoreSetAsidePlanView renders core.RestoreSetAsidePlan
 * (internal/core/set_aside_restore.go). */
export function RestoreSetAsidePlanView({ plan }) {
  const restore = plan.restore ?? [];
  const occupied = plan.occupied ?? [];
  return html`
    <div class="plan plan--mod-restore-set-aside">
      ${
        plan.note &&
        html`<p
          class=${`plan__note${occupied.length > 0 ? " plan__note--warn" : ""}`}
          data-testid="restore-set-aside-note"
        >
          ${plan.note}
        </p>`
      }
      ${
        occupied.length > 0 &&
        html`<section class="plan__section">
          <h3 class="plan__heading plan__heading--warn">
            ${`In the way (${occupied.length})`}
          </h3>
          <${PathList} files=${occupied} testID="restore-set-aside-occupied" />
        </section>`
      }
      ${
        restore.length > 0 &&
        html`<section class="plan__section">
          <h3 class="plan__heading">${`Will put back (${restore.length})`}</h3>
          <${PathList} files=${restore} testID="restore-set-aside-paths" />
        </section>`
      }
      <p class="form-hint mono">${plan.dir}</p>
    </div>
  `;
}
