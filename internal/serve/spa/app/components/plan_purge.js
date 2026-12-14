// plan_purge.js - the confirm modal's renderer for a core.PurgePlan
// (kind_purge.go, `lmm purge`), C-3 of the epic live review: purge had no
// plan kind, no route and no control at all, in a UI whose design Scope
// claims full bidirectional parity.
//
// It is the most destructive single click in this application. `lmm purge`
// undeploys the whole profile; with --uninstall it also deletes every mod
// record behind it. So this renderer is the one that draws a
// type-the-profile-name gate, and confirmplan.js is what enforces it - the
// modal owns Confirm, and a renderer that owned its own disabled state
// would be asking the modal to trust it.
//
// plan.mods is the exact set the apply purges (internal/core/purge.go: "so
// the number shown and the number purged cannot disagree"), which is why
// the count in the sentence is read off the list rather than computed.

import { deployedKey, deployedPath } from "../deploypath.js";
import { html } from "../render.js";
import { PlanAdvanced, PlanOption, ApplyOption } from "./planoptions.js";

/** PurgePlanView renders core.PurgePlan (internal/core/purge.go). */
export function PurgePlanView({ plan, modal, actions }) {
  const mods = plan.mods ?? [];
  const hooks = plan.hooks ?? [];
  // issue 269: the display names of the mods purge will NOT touch, so the shorter
  // mod count above has an explanation on the same screen.
  const external = plan.external ?? [];
  // issue 684: the mods another program manages - left alone the same way.
  const managed = plan.managed_elsewhere ?? [];

  // The type-the-name gate renders on BOTH branches (MIN-4, the closing
  // wave's gate review). confirmplan.js's typedNameFor.purge demands
  // plan.profile back for this kind whatever the plan says, so an early
  // return without the input left Confirm permanently disabled with nothing
  // on screen explaining why. Harmless - there is nothing to purge - but
  // undocumented, and it would break outright the moment the input moved.
  const confirmName = html`
    <label class="form-field plan__confirm-name">
      <span>Type <span class="mono">${plan.profile}</span> to confirm</span>
      <input
        type="text"
        name="purge-confirm"
        autocomplete="off"
        aria-label=${`Type ${plan.profile} to confirm the purge`}
        value=${modal?.confirmationText ?? ""}
        onInput=${(e) => actions.setPlanConfirmationText(e.currentTarget.value)}
      />
    </label>
  `;

  if (plan.recorded_only) {
    return html`<${RecordedPurgeView}
      plan=${plan}
      confirmName=${confirmName}
    />`;
  }

  if (mods.length === 0) {
    return html`
      <div class="plan plan--purge">
        <p class="plan__note">
          ${
            external.length + managed.length > 0
              ? html`Nothing to purge: profile${" "}
                  <span class="mono">${plan.profile}</span> holds only mods
                  whose files Steam or another program owns, and lmm never
                  touches them.`
              : html`Nothing to purge: profile${" "}
                  <span class="mono">${plan.profile}</span> has no installed
                  mods.`
          }
        </p>
        ${confirmName}
      </div>
    `;
  }

  return html`
    <div class="plan plan--purge">
      <p class="plan__summary">
        This will undeploy ${mods.length} mod${mods.length === 1 ? "" : "s"}
        from profile${" "}
        <span class="mono">${plan.profile}</span>.
      </p>

      <p class="plan__note plan__note--warn" data-testid="purge-records-note">
        ${
          plan.uninstall
            ? "Mod records will also be removed from the database."
            : "Mod records will be preserved. Use Deploy to restore them."
        }
      </p>

      <section class="plan__section">
        <h3 class="plan__heading">Mods (${mods.length})</h3>
        <ul class="plan__mods">
          ${mods.map(
            (mod) => html`
              <li key=${`${mod.source_id}/${mod.id}`} class="plan__mod">
                <span class="plan__mod-name">${mod.name}</span>${" "}
                <span class="mono">${mod.version}</span>
              </li>
            `,
          )}
        </ul>
      </section>

      ${
        external.length > 0 &&
        html`
          <section class="plan__section" data-testid="purge-external">
            <h3 class="plan__heading">
              Left alone — tracked from Steam (${external.length})
            </h3>
            <ul class="plan__mods">
              ${external.map(
                (name) =>
                  html`<li key=${name} class="plan__mod">
                    <span class="plan__mod-name">${name}</span>
                  </li>`,
              )}
            </ul>
          </section>
        `
      }
      ${
        managed.length > 0 &&
        html`
          <section class="plan__section" data-testid="purge-managed">
            <h3 class="plan__heading">
              Left alone — managed by another program (${managed.length})
            </h3>
            <ul class="plan__mods">
              ${managed.map(
                (name) =>
                  html`<li key=${name} class="plan__mod">
                    <span class="plan__mod-name">${name}</span>
                  </li>`,
              )}
            </ul>
          </section>
        `
      }
      ${
        plan.merged_artifact &&
        html`
          <section class="plan__section">
            <h3 class="plan__heading">Merged artifact</h3>
            <p class="mono">${plan.merged_artifact}</p>
          </section>
        `
      }
      ${
        hooks.length > 0 &&
        html`
          <section class="plan__section">
            <h3 class="plan__heading">Hooks (${hooks.length})</h3>
            <p class="mono plan__hooks">${hooks.join(" → ")}</p>
          </section>
        `
      }
      ${confirmName}

      <${PlanAdvanced}>
        <${PlanOption}
          modal=${modal}
          actions=${actions}
          name="uninstall"
          alsoApply
          label="Also remove the mod records"
          hint="lmm purge --uninstall. The sentence above updates to match."
        />
        <${PlanOption}
          modal=${modal}
          actions=${actions}
          name="skip_hooks"
          alsoApply
          label="Skip hooks"
          hint="lmm --no-hooks."
        />
        <${ApplyOption}
          modal=${modal}
          actions=${actions}
          name="force"
          label="Force"
          hint="lmm purge --force. Continue even if hooks fail."
        />
      <//>
    </div>
  `;
}

/**
 * keptReason is a kept path's PurgeKeptReason in words (issues 463 and 445).
 * Each keeps the file; the words say for whom.
 */
export function keptReason(k) {
  const names = (list) => (list ?? []).join(", ");
  // andNames joins the last item with "and" rather than a comma, so a kept
  // reason with more than one name reads as a sentence ("profiles default
  // and imported record it too") rather than a list glued to a verb that
  // does not agree with it (review F6).
  const andNames = (list) => {
    const l = list ?? [];
    if (l.length < 2) return l[0] ?? "";
    return `${l.slice(0, -1).join(", ")} and ${l[l.length - 1]}`;
  };
  switch (k.reason) {
    case "listed":
      return `the active profile ${names(k.profiles)} lists its mod, so it may be live`;
    case "recorded": {
      const noun = (k.profiles?.length ?? 0) > 1 ? "profiles" : "profile";
      const verb = (k.profiles?.length ?? 0) > 1 ? "record" : "records";
      return `${noun} ${andNames(k.profiles)} ${verb} it too`;
    }
    case "other_game": {
      const noun = (k.games?.length ?? 0) > 1 ? "games" : "game";
      const verb = (k.games?.length ?? 0) > 1 ? "record" : "records";
      return `${noun} ${andNames(k.games)} ${verb} it too`;
    }
    case "user_file":
      return "kept your file; lmm no longer tracks it";
    default:
      return k.reason;
  }
}

/**
 * RecordedPurgeView is the plan for a profile that is NOT the game's
 * active one (core.PurgePlan.recorded_only, issue 445): the game directory holds
 * the active profile's mods, so this purge is a cleanup of what this
 * profile itself put there - the paths it will remove, and the paths it
 * keeps with why - and nothing else. It runs no hooks and removes no mod
 * records, so neither option applies (--uninstall is refused outright).
 */
function RecordedPurgeView({ plan, confirmName }) {
  const remove = plan.remove ?? [];
  const kept = plan.kept ?? [];
  return html`
    <div class="plan plan--purge" data-testid="purge-recorded-only">
      <p class="plan__summary">
        ${
          // One string, for htm's whitespace rule (cards.js#conflictLabel).
          `${plan.profile} is not the active profile (${plan.active_profile} is). This clean-up removes only the files ${plan.profile} recorded deploying that nothing else still uses. Of the files it keeps, it forgets its own record - except one the active profile lists.`
        }
      </p>
      <p class="plan__note">
        No hooks run, and the profile's mod records stay.
      </p>

      <section class="plan__section">
        <h3 class="plan__heading">Will remove (${remove.length})</h3>
        ${
          remove.length === 0
            ? html`<p class="plan__note">
                Nothing: no file here is this profile's alone.
              </p>`
            : html`<ul class="plan__paths" data-testid="purge-remove">
                ${remove.map((p) => html`<li key=${p} class="mono">${p}</li>`)}
              </ul>`
        }
      </section>

      ${
        kept.length > 0 &&
        html`
          <section class="plan__section">
            <h3 class="plan__heading">Kept (${kept.length})</h3>
            <ul class="plan__paths" data-testid="purge-kept">
              ${kept.map(
                (k) => html`
                  <li
                    key=${deployedKey(k.path, k.root)}
                    data-reason=${k.reason}
                  >
                    <span class="mono">${deployedPath(k.path, k.root)}</span
                    >${" "}
                    <span class="plan__mod-detail">— ${keptReason(k)}</span>
                  </li>
                `,
              )}
            </ul>
          </section>
        `
      }
      ${confirmName}
    </div>
  `;
}
