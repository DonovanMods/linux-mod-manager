// plan_deploy.js - the confirm modal's renderer for a core.DeployPlan.
//
// It is the reference implementation for every later kind's renderer
// (planrenderers.js registers them): read the frozen core plan document,
// render the facts THAT plan carries, and add nothing. A deploy plan
// already answers "which mods, which files, what gets purged first, which
// hooks run, what the merge would produce" - the renderer's whole job is to
// put those on screen in the order a user decides by.

import { deployedPath } from "../deploypath.js";
import { html } from "../render.js";
import {
  PlanAdvanced,
  PlanOption,
  PlanSelect,
  ApplyOption,
} from "./planoptions.js";
import { PlanOverrides } from "./planoverrides.js";
import { ReplacedFilesNotes, UnresolvedWarning } from "./planwarnings.js";

/** DeployPlanView renders core.DeployPlan (internal/core/deploy.go). */
export function DeployPlanView({ plan, modal, state, actions }) {
  const mods = plan.mods ?? [];
  const purge = plan.purge ?? [];
  const hooks = plan.hooks ?? [];

  // M-9 of the epic live review: this list showed both contenders' copies
  // of a contested path with nothing to say which one wins, so a deploy
  // preview over a real conflict read as if both would land. The fact
  // exists - it is the Conflicts card's own document, already fetched for
  // this route - so the paths carry it rather than the user having to
  // cross-reference two surfaces. Keyed by path to the winner's own key,
  // exactly as core.ProfileConflict reports it.
  const winnerByPath = new Map(
    (state?.conflicts?.conflicts ?? []).map((c) => [
      // The plan's link list spells a game-root file "<game root>/..."
      // (issue 629), so the join does too.
      deployedPath(c.path, c.root),
      c.load_order_winner,
    ]),
  );

  if (plan.no_changes) {
    return html`
      <div class="plan plan--deploy">
        <p class="plan__note">
          Nothing to deploy: no mod is selected and there is nothing to purge.
        </p>
        <${UnresolvedWarning} unresolved=${plan.unresolved} />
      </div>
    `;
  }

  return html`
    <div class="plan plan--deploy">
      <p class="plan__summary">
        Deploying into profile <span class="mono">${plan.profile}</span>.
      </p>
      <${UnresolvedWarning} unresolved=${plan.unresolved} />
      <${ReplacedFilesNotes} groups=${plan.replaced_files} />

      ${
        purge.length > 0 &&
        html`
          <section class="plan__section">
            <h3 class="plan__heading">Purge first (${purge.length})</h3>
            <ul class="plan__paths">
              ${purge.map((p) => html`<li key=${p} class="mono">${p}</li>`)}
            </ul>
          </section>
        `
      }

      <section class="plan__section">
        <h3 class="plan__heading">Mods (${mods.length})</h3>
        <ul class="plan__mods">
          ${mods.map(
            (mod) => html`
              <li
                key=${`${mod.ref.source_id}/${mod.ref.mod_id}`}
                class="plan__mod ${mod.skipped || isUntouched(mod) ? "plan__mod--skipped" : ""}"
              >
                <span class="plan__mod-name">${mod.name}</span>${" "}
                ${
                  // Conditional rather than unconditional: issue 330 carry-4
                  // taught planDeploy to stamp Ref.Version from the
                  // resolved installed mod (internal/core/deploy.go), but
                  // the "mod not found" skip branch still has no mod to
                  // read a version from, so this stays empty for that one
                  // row shape. Rendering the span anyway would leave a gap
                  // that reads as a missing value rather than an absent
                  // field.
                  //
                  // issue 269: an external row's version IS Steam's 19-digit
                  // content id, and the approval note's version DISPLAY rule
                  // says no human-facing surface prints one as a version.
                  // DeployPlanMod carries no timestamp to show a date
                  // instead, and the row's detail line already says what it
                  // is, so the span is simply omitted for it.
                  mod.ref.version &&
                  mod.class !== "external" &&
                  // issue 684: a managed row's version is real, but it
                  // is the version lmm recorded, not the program's.
                  mod.class !== "managed_elsewhere" &&
                  html`<span class="mono plan__mod-version"
                    >${mod.ref.version}</span
                  >`
                }${" "}
                <span class="plan__mod-detail">${modDetail(mod)}</span>
                ${
                  // htm-ws-ok: a block-level <ul> follows - no inline text
                  // join is needed at this boundary.
                  (mod.link ?? []).length > 0 &&
                  html`
                    <ul class="plan__paths">
                      ${mod.link.map((p) => {
                        const winner = winnerByPath.get(p);
                        const key = `${mod.ref.source_id}:${mod.ref.mod_id}`;
                        return html`<li key=${p} class="mono">
                          ${p}${" "}
                          ${
                            winner &&
                            (winner.key === key
                              ? html`<span class="plan__winner">(wins)</span>`
                              : html`<span
                                  class="plan__winner plan__winner--loses"
                                  >(loses to ${winner.name})</span
                                >`)
                          }
                        </li>`;
                      })}
                    </ul>
                  `
                }
                ${
                  (mod.remove ?? []).length > 0 &&
                  html`
                    <p class="plan__removes">
                      Removes ${mod.remove.length} stale
                      path${mod.remove.length === 1 ? "" : "s"}
                    </p>
                  `
                }
              </li>
            `,
          )}
        </ul>
      </section>

      ${
        plan.merged &&
        html`
          <section class="plan__section">
            <h3 class="plan__heading">Merged artifact</h3>
            <p>
              <span class="mono">${plan.merged.artifact}</span> carrying
              ${mergedSummary(plan.merged)}
            </p>
          </section>
        `
      }
      <${PlanOverrides} changes=${plan.overrides} testID="deploy-overrides" />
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
        <${PlanSelect}
          modal=${modal}
          actions=${actions}
          name="deploy-mod"
          label="Only this mod"
          hint="lmm deploy <mod-id>. The whole profile, unless you narrow it."
          value=${modal?.options?.mod_id ?? ""}
          options=${{
            entries: [
              { value: "", label: "The whole profile" },
              // issue 269: `lmm deploy --mod <external>` is refused with
              // ErrExternalMod, so an external row is not offered here -
              // present-and-refused is what this frontend avoids everywhere
              // else it touches a Steam-owned item.
              ...mods
                .filter((m) => !isUntouched(m))
                .map((m) => ({
                  value: `${m.ref.source_id}/${m.ref.mod_id}`,
                  label: m.name,
                })),
            ],
            // mod_id and source_id are two fields of one choice, so they
            // are always written together - clearing the select has to
            // clear BOTH, or the next plan would carry half an answer.
            patch: (v) => {
              const [sourceID, modID] = v.split("/");
              return { source_id: sourceID ?? "", mod_id: modID ?? "" };
            },
          }}
        />
        <${PlanSelect}
          modal=${modal}
          actions=${actions}
          name="link_method"
          label="Link method"
          hint="lmm deploy --method. The game's own setting, unless you override it."
          value=${modal?.options?.link_method ?? ""}
          options=${{
            entries: [
              { value: "", label: "The game's setting" },
              { value: "symlink", label: "symlink" },
              { value: "hardlink", label: "hardlink" },
              { value: "copy", label: "copy" },
            ],
            patch: (v) => ({ link_method: v }),
          }}
        />
        <${PlanOption}
          modal=${modal}
          actions=${actions}
          name="purge"
          label="Purge the game directory first"
          hint="lmm deploy --purge. The list above updates to match."
        />
        <${PlanOption}
          modal=${modal}
          actions=${actions}
          name="all"
          label="Include disabled mods"
          hint="lmm deploy --all. PLAN-time: the mod list above grows to match."
        />
        <${ApplyOption}
          modal=${modal}
          actions=${actions}
          name="skip_hooks"
          label="Skip hooks"
          hint="lmm --no-hooks. Apply-time only, so the list above still shows what would otherwise run."
        />
        <${ApplyOption}
          modal=${modal}
          actions=${actions}
          name="force"
          label="Force"
          hint="lmm deploy --force. Carry on past a failure that would otherwise stop the flow."
        />
      <//>
    </div>
  `;
}

/** mergedSummary renders core.MergePlan's two lists as one sentence: the
 * mods whose content the artifact carries (Sources) and the ones deploying
 * raw because conversion is unavailable to them (RawFallbacks). */
function mergedSummary(merged) {
  const sources = (merged.sources ?? []).length;
  const raw = (merged.raw_fallbacks ?? []).length;
  const carried = `${sources} mod${sources === 1 ? "" : "s"}`;
  return raw > 0 ? `${carried}, ${raw} deployed raw.` : `${carried}.`;
}

/** isUntouched is a row lmm never deploys because something else owns its
 * files: a Steam Workshop item (issue 269) or a mod another program manages
 * (issue 684). */
function isUntouched(mod) {
  return mod.class === "external" || mod.class === "managed_elsewhere";
}

/** modDetail is one plan row's own status line: why it will not deploy, or
 * how it will. The states are mutually exclusive in the document
 * (DeployPlanMod: class "external", Skipped, Redownload, or a plain link
 * list).
 *
 * issue 269: an external row is checked FIRST and by class, not by an empty link
 * list - "no files to link" is true of it but says nothing, and the preview
 * must not read as though lmm merely found nothing to do. */
function modDetail(mod) {
  if (mod.class === "external") return "tracked from Steam — not deployed";
  // issue 684: a mod another program manages, named by its note.
  if (mod.class === "managed_elsewhere")
    return `managed by ${mod.managed_by || "another program"} — not deployed`;
  if (mod.skipped) return `skipped — ${mod.skipped}`;
  if (mod.redownload) return "cache missing — will re-download first";
  const count = (mod.link ?? []).length;
  if (count === 0) {
    return mod.class === "merged"
      ? "rides the merged artifact"
      : "no files to link";
  }
  return `${count} file${count === 1 ? "" : "s"}`;
}
