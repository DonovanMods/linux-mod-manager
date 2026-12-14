// plan_mod_restore.js - the confirm modal's renderer for a
// core.RestoreReplacedPlan (kind_mod_restore.go, `lmm mod restore`, issue
// 683): "Restore lmm's files…" on a Health row that groups a mod's files
// replaced outside lmm.
//
// It is the one flow that overwrites files lmm judges the user's, so the
// preview lists EVERY file it will overwrite - not a sample - and the
// files it will leave, each with why. Confirm says "Overwrite"; Apply
// refuses, writing nothing, when any listed file changed after this plan.

import { html } from "../render.js";
import { deployedKey, deployedPath } from "../deploypath.js";
import { displayVersion } from "../version.js";

/**
 * openRestoreReplaced opens the confirm-plan modal for a grouped
 * replaced-files finding (core.VerifyFinding with paths, issue 683).
 */
export function openRestoreReplaced({ actions, finding, origin }) {
  const name = finding.mod_name || finding.mod_id;
  actions.openPlan({
    kind: "mod_restore",
    origin,
    title: `Restore ${name}'s files`,
    confirmLabel: "Overwrite",
    options: { source_id: finding.source_id, mod_id: finding.mod_id },
  });
}

/** restoreHasWork reports whether a plan lists a file to overwrite - the
 * Confirm gate (confirmplan.js): a plan with none has nothing to start. */
export function restoreHasWork(plan) {
  return (plan?.restore?.length ?? 0) > 0;
}

/** RestoreReplacedPlanView renders core.RestoreReplacedPlan
 * (internal/core/mod_restore.go). */
export function RestoreReplacedPlanView({ plan }) {
  const restore = plan.restore ?? [];
  const skipped = plan.skipped ?? [];
  const name = plan.mod?.name || plan.mod?.id;
  return html`
    <div class="plan plan--mod-restore">
      ${
        restore.length === 0
          ? html`<p class="plan__note" data-testid="restore-nothing">
              ${`Nothing to restore: no file of ${name} is replaced outside lmm now.`}
            </p>`
          : html`
              <p class="plan__note plan__note--warn" data-testid="restore-note">
                ${plan.note}
              </p>
              <section class="plan__section">
                <h3 class="plan__heading">
                  ${`Will overwrite (${restore.length}) with ${name} ${displayVersion(plan.mod)}`}
                </h3>
                <ul class="plan__paths" data-testid="restore-paths">
                  ${restore.map(
                    (p) =>
                      html`<li key=${deployedKey(p.path, p.root)} class="mono">
                        ${deployedPath(p.path, p.root)}
                      </li>`,
                  )}
                </ul>
              </section>
            `
      }
      ${
        skipped.length > 0 &&
        html`
          <section class="plan__section">
            <h3 class="plan__heading">${`Left as is (${skipped.length})`}</h3>
            <ul class="plan__paths" data-testid="restore-skipped">
              ${skipped.map(
                (p) => html`
                  <li key=${deployedKey(p.path, p.root)}>
                    <span class="mono">${deployedPath(p.path, p.root)}</span
                    >${" "}
                    <span class="plan__mod-detail">— ${p.reason}</span>
                  </li>
                `,
              )}
            </ul>
          </section>
        `
      }
    </div>
  `;
}
