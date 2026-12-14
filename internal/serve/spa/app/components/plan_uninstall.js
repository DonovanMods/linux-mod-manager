// plan_uninstall.js - the confirm modal's renderer for a core.UninstallPlan
// (issue 330's registration of the second kind, following plan_deploy.js's
// own "read the frozen plan document, render the facts it carries, add
// nothing" pattern - planrenderers.js's own doc comment names it the
// reference implementation for every later kind's renderer).

import { html } from "../render.js";
import { PlanAdvanced, PlanOption, ApplyOption } from "./planoptions.js";
import { PlanHandOffs } from "./planhandoffs.js";
import { keptReason } from "./plan_purge.js";
import { deployedKey, deployedPath } from "../deploypath.js";

/** UNINSTALL_EXTERNAL_NOTE mirrors core.UninstallExternalNote verbatim
 * (internal/core/external.go). issue 269: an external mod's uninstall removes
 * lmm's TRACKING and nothing else, so the deployed-files and cache notes
 * below - both false of it - are replaced by this one, and the "Keep the
 * cached download" option is not offered at all, since there is no cache
 * entry for it to keep (present-and-inert is the thing this panel's own
 * "Managed by Steam" rule exists to avoid). */
const UNINSTALL_EXTERNAL_NOTE =
  "this only stops lmm tracking it; the item stays subscribed in Steam - unsubscribe in the Steam client to remove it";

/** uninstallExternalNote is the note for either kind of external mod:
 * core.UninstallManagedElsewhereNote, naming the program, for a mod another
 * program manages (issue 684), else UNINSTALL_EXTERNAL_NOTE. */
function uninstallExternalNote(mod) {
  if (!mod?.managed_elsewhere) return UNINSTALL_EXTERNAL_NOTE;
  return `this only stops lmm tracking it; its files stay as ${mod.managed_by || "another program"} has them`;
}

function shellQuoteArg(value) {
  if (/^[A-Za-z0-9_./-]+$/.test(value)) return value;
  return `'${value.replaceAll("'", `'"'"'`)}'`;
}

/** keptGroups counts the files an uninstall keeps by why (issue 683): one
 * line per reason, in core's own words, so 756 files an addon's updater
 * replaced read as one line, their paths behind a disclosure. */
export function keptGroups(kept) {
  const by = new Map();
  for (const k of kept ?? []) {
    const why = k.note || keptReason(k);
    by.set(why, (by.get(why) ?? 0) + 1);
  }
  return [...by].map(([why, count]) => ({ why, count }));
}

/** UninstallPlanView renders core.UninstallPlan (internal/core/uninstall.go). */
export function UninstallPlanView({ plan, modal, actions }) {
  const files = plan.files ?? [];
  const hooks = plan.hooks ?? [];
  const stranded = plan.stranded ?? [];
  // issue 683: the deployed files Apply leaves in place - one replaced
  // outside lmm, or one another game records - so "Files removed" counts
  // only what Apply removes.
  const kept = plan.kept ?? [];
  const purgeCommand = `lmm purge -p ${shellQuoteArg(plan.mod.profile_name)} --game ${shellQuoteArg(plan.mod.game_id)}`;

  return html`
    <div class="plan plan--uninstall">
      <p class="plan__summary">
        Uninstalling <span class="mono">${plan.mod.name}</span>${" "}
        ${
          // issue 269, the approval note's version DISPLAY rule: an external
          // mod's `version` is Steam's 19-digit content id, and no
          // human-facing surface prints one where a version goes.
          // core.UninstallPlan carries no timestamp to show the revision date
          // instead and the modal's own header already names the mod, so the
          // span is omitted rather than filled - exactly what
          // plan_deploy.js does for its external row.
          (!plan.external || plan.mod.managed_elsewhere) &&
          html`<span class="mono">${plan.mod.version}</span>${" "}`
        }from
        profile${" "} <span class="mono">${plan.mod.profile_name}</span>.
      </p>

      ${
        plan.external
          ? html`
              <p class="plan__note" data-testid="uninstall-external-note">
                ${uninstallExternalNote(plan.mod)}
              </p>
              ${
                plan.mod.external_path &&
                html`<p class="plan__note mono">${plan.mod.external_path}</p>`
              }
            `
          : html`
              ${
                files.length > 0
                  ? html`
                      <section class="plan__section">
                        <h3 class="plan__heading">
                          Files removed (${files.length})
                        </h3>
                        <ul class="plan__paths">
                          ${files.map(
                            (f) => html`<li key=${f} class="mono">${f}</li>`,
                          )}
                        </ul>
                      </section>
                    `
                  : html`<p class="plan__note">
                      Not currently deployed - nothing to remove from the game
                      directory.
                    </p>`
              }
              ${
                kept.length > 0 &&
                html`
                  <section class="plan__section">
                    <h3 class="plan__heading">
                      Kept in place (${kept.length})
                    </h3>
                    <ul class="plan__warnings" data-testid="uninstall-kept">
                      ${keptGroups(kept).map(
                        (g) =>
                          html`<li key=${g.why} class="plan__note">
                            ${`${g.count} ${g.count === 1 ? "file" : "files"} — ${g.why}`}
                          </li>`,
                      )}
                    </ul>
                    <details class="plan__disclosure">
                      <summary class="plan__disclosure-summary">
                        ${`Show the ${kept.length === 1 ? "file" : `${kept.length} files`}`}
                      </summary>
                      <ul
                        class="plan__paths"
                        data-testid="uninstall-kept-paths"
                      >
                        ${kept.map(
                          (k) => html`
                            <li
                              key=${deployedKey(k.path, k.root)}
                              class="mono"
                              data-reason=${k.reason}
                            >
                              ${deployedPath(k.path, k.root)}
                            </li>
                          `,
                        )}
                      </ul>
                    </details>
                  </section>
                `
              }
              <${PlanHandOffs}
                handoffs=${plan.handoffs}
                testID="uninstall-handoffs"
              />
              <p class="plan__note" data-testid="uninstall-cache-note">
                ${
                  plan.keep_cache
                    ? "The cached download is kept."
                    : "The cached download is deleted too - reinstalling later re-downloads it."
                }
              </p>
              ${
                stranded.length > 0 &&
                html`<p
                  class="plan__note"
                  data-testid="uninstall-stranded-note"
                >
                  ${stranded.length} file${stranded.length === 1 ? "" : "s"}
                  deployed under an earlier mod path are left for a profile
                  purge:
                  <code>${purgeCommand}</code>.
                </p>`
              }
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

      <${PlanAdvanced}>
        ${
          !plan.external &&
          html`<${PlanOption}
            modal=${modal}
            actions=${actions}
            name="keep_cache"
            alsoApply
            label="Keep the cached download"
            hint="lmm uninstall --keep-cache. Reinstalling later needs no download."
          />`
        }
        <${PlanOption}
          modal=${modal}
          actions=${actions}
          name="skip_hooks"
          alsoApply
          label="Skip hooks"
          hint="lmm --no-hooks. The list above updates to match."
        />
        <${ApplyOption}
          modal=${modal}
          actions=${actions}
          name="force"
          label="Force"
          hint="lmm uninstall --force. Carry on past a failure that would otherwise stop the flow."
        />
      <//>
    </div>
  `;
}
