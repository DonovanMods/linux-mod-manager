// plan_mod_reinstall.js - the confirm modal's renderer for a
// core.ReinstallPlan (kind_mod_reinstall.go, issue 689): the library row
// menu's and the mod panel's "Reinstall…" and "Reset installation…" (`lmm
// mod reinstall [--reset]`), and a single update's "Reset installation"
// option (`lmm update <mod-id> --reset`).
//
// A reset installation lists EVERY file it sets aside, with why - they are
// moved to lmm's set-aside folder, never deleted, and "Restore set-aside
// files…" on the mod's page puts them back. Save games are never touched.

import { html } from "../render.js";
import { deployedKey, deployedPath } from "../deploypath.js";
import { modKey } from "../modrows.js";
import { PlanAdvanced, ApplyOption } from "./planoptions.js";

/** sharedApplyOptions are the apply-time choices an update and a
 * reinstall both take, which the "Reset installation" option carries across
 * when it swaps one confirmation for the other (issue 689 review C4). */
const sharedApplyOptions = ["skip_hooks", "force"];

/** carriedApplyOptions is modal's apply-time choices both kinds take. */
export function carriedApplyOptions(modal) {
  const out = {};
  for (const name of sharedApplyOptions) {
    if (modal?.applyOptions?.[name]) out[name] = true;
  }
  return out;
}

/**
 * openReinstall opens the confirm-plan modal for a reinstall of mod
 * ({source_id, id, name}): reset for "Reset installation…", update for
 * the mod's update with its installation reset. from, when the update
 * confirmation's "Reset installation" option opens it, is that confirmation's modal: its apply-time
 * choices, its context and its on-confirm callback carry over, and
 * unticking the option goes back to it as it was.
 */
export function openReinstall({
  actions,
  mod,
  reset,
  update,
  origin,
  openerSelector,
  from,
}) {
  const title = update
    ? `Update ${mod.name} and reset its installation`
    : reset
      ? `Reset installation of ${mod.name}`
      : `Reinstall ${mod.name}`;
  actions.openPlan({
    kind: "mod_reinstall",
    origin,
    title,
    confirmLabel: update ? "Update and reset" : reset ? "Reset" : "Reinstall",
    options: {
      source_id: mod.source_id,
      mod_id: mod.id,
      ...(reset ? { reset: true } : {}),
      ...(update ? { update: true } : {}),
    },
    openerSelector,
    ...(from
      ? {
          applyOptions: carriedApplyOptions(from),
          onConfirmed: from.onConfirmed,
          context: from.context,
          extra: {
            updates: { title: from.title, confirmLabel: from.confirmLabel },
          },
        }
      : {}),
  });
}

/** leftoverReason says why a set-aside file is the mod's. */
function leftoverReason(f) {
  if (f.reason === "baseline") {
    return "made in a folder only this mod deploys into";
  }
  if (f.reason === "edited") {
    return "one of its files, changed outside lmm: its own copy goes back";
  }
  return f.rule ? `${f.reason}: ${f.rule}` : f.reason;
}

/** ReinstallPlanView renders core.ReinstallPlan (internal/core/reinstall.go). */
export function ReinstallPlanView({ plan, modal, actions }) {
  const files = plan.set_aside?.files ?? [];
  const mod = plan.mod ?? {};
  return html`
    <div class="plan plan--mod-reinstall">
      <p class="plan__note" data-testid="reinstall-note">${plan.note}</p>
      ${
        // Issue 689: where a reset installation's files come from, before
        // Confirm - a new download unless lmm can prove its cache unedited.
        plan.reset &&
        !plan.update &&
        html`<p class="plan__note" data-testid="reinstall-source">
          ${plan.from_cache ? "Files from: lmm's cache" : "Files from: a new download"}
        </p>`
      }
      ${
        files.length > 0 &&
        html`
          <section class="plan__section">
            <h3 class="plan__heading">${`Will set aside (${files.length})`}</h3>
            <ul class="plan__paths" data-testid="reinstall-set-aside">
              ${files.map(
                (f) => html`
                  <li key=${deployedKey(f.path, f.root)}>
                    <span class="mono">${deployedPath(f.path, f.root)}</span
                    >${" "}
                    <span class="plan__mod-detail">— ${leftoverReason(f)}</span>
                  </li>
                `,
              )}
            </ul>
            <p class="form-hint">
              They are moved to lmm's set-aside folder, never deleted. Restore
              set-aside files… on the mod's page puts them back (lmm mod
              restore-set-aside).
            </p>
          </section>
        `
      }
      ${
        plan.set_aside?.note &&
        html`<p class="plan__note" data-testid="reinstall-tracking">
          ${plan.set_aside.note}
        </p>`
      }
      ${
        // An update that resets the installation came from the update
        // confirmation's "Reset installation" option; unticking it goes
        // back to the plain update.
        plan.update &&
        html`<div class="form-section" data-testid="reset-option">
          <label class="form-check">
            <input
              type="checkbox"
              name="reset"
              checked
              disabled=${modal?.status !== "ready"}
              onChange=${() =>
                actions.openPlan({
                  kind: "updates",
                  origin: modal.origin,
                  title: modal.extra?.updates?.title ?? `Update ${mod.name}`,
                  confirmLabel: modal.extra?.updates?.confirmLabel ?? "Update",
                  options: { mods: [modKey(mod)] },
                  // issue 689 review C4: what the user chose in either
                  // confirmation stays chosen.
                  applyOptions: carriedApplyOptions(modal),
                  onConfirmed: modal.onConfirmed,
                  context: modal.context,
                  openerSelector: modal.openerSelector,
                })}
            />
            <span class="plan__option-label">
              Reset installation
              <span class="form-hint plan__option-hint"
                >lmm update --reset. Remove the old version's files and set
                aside the files the mod made, as if it had never been
                installed.</span
              >
            </span>
          </label>
        </div>`
      }
      <${PlanAdvanced}>
        <${ApplyOption}
          modal=${modal}
          actions=${actions}
          name="skip_hooks"
          label="Skip hooks"
          hint="lmm --no-hooks."
        />
        <${ApplyOption}
          modal=${modal}
          actions=${actions}
          name="force"
          label="Force"
          hint="lmm --force. Carry on past a failing hook."
        />
      <//>
    </div>
  `;
}
