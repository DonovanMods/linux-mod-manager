// plan_adopt.js - the confirm modal's renderer for a core.AdoptPlan (issue
// 333, kind_adopt.go): "Import untracked mods already in the game folder",
// driven from the Setup page's Adopt section.
//
// It renders the same facts the CLI prints before its "Import these mods?"
// prompt: the scan totals, one row per untracked entry naming whatever
// source match was found (or the reason none was), and the duplicate
// preview. Read-only, like plan_uninstall.js's reference shape - there is
// nothing to choose here beyond --skip-match, which is a PLAN-time option
// the Setup page's own form collects before this modal opens - and, issue
// 684, which entries another program manages (`lmm import --managed`). That
// choice is plan-time too (the plan marks each entry), so ticking one
// re-plans through actions.replanWith, as the copy modal's select does.

import { html } from "../render.js";

/** AdoptPlanView renders core.AdoptPlan (internal/core/adopt.go). */
export function AdoptPlanView({ plan, modal, actions }) {
  const scan = plan.scan ?? {};
  const tracked = scan.tracked ?? [];
  const untracked = scan.untracked ?? [];
  const backfill = scan.backfill ?? [];
  const matches = plan.matches ?? [];
  const duplicates = plan.duplicates ?? [];
  // issue 684: the entries to adopt as managed by another program, and the
  // program - read back from the options this plan was computed with, so
  // the field keeps what was typed before any entry was ticked.
  const managed = modal?.options?.managed_elsewhere ?? [];
  const managedBy = modal?.options?.managed_by ?? "";
  const busy = modal?.status === "planning";

  function setManaged(fileName, on) {
    const next = on
      ? [...managed.filter((n) => n !== fileName), fileName]
      : managed.filter((n) => n !== fileName);
    actions?.replanWith({ managed_elsewhere: next, managed_by: managedBy });
  }

  if (untracked.length === 0) {
    return html`
      <div class="plan plan--adopt">
        <p class="plan__note">
          Nothing untracked was found in the mod directory - there is nothing to
          adopt.
        </p>
        ${
          backfill.length > 0 &&
          html`<p class="plan__note">
            ${backfill.length} already-installed
            mod${backfill.length === 1 ? "" : "s"} will still have its metadata
            refreshed.
          </p>`
        }
      </div>
    `;
  }

  return html`
    <div class="plan plan--adopt">
      <p class="plan__summary">
        ${untracked.length} untracked
        mod${untracked.length === 1 ? "" : "s"}${" "} found (${tracked.length}
        already tracked).
      </p>

      ${
        scan.extract_mode_warning &&
        html`<p class="plan__note plan__note--warn">
          This game is not in copy mode - adopted mods are tracked in place, not
          cached.
        </p>`
      }

      <section class="plan__section">
        <h3 class="plan__heading">To adopt (${matches.length})</h3>
        <ul class="plan__mods">
          ${matches.map(
            (m) => html`
              <li
                key=${m.untracked.file_name}
                data-entry=${m.untracked.file_name}
              >
                <span class="plan__mod-name">${m.untracked.file_name}</span
                >${" "}
                <span class="plan__mod-detail">${matchDetail(m, plan)}</span>
                <label class="form-check">
                  <input
                    type="checkbox"
                    data-action="adopt-managed"
                    checked=${Boolean(m.managed_elsewhere)}
                    disabled=${busy}
                    onChange=${(e) =>
                      setManaged(
                        m.untracked.file_name,
                        e.currentTarget.checked,
                      )}
                  />
                  Managed by another program
                </label>
              </li>
            `,
          )}
        </ul>
      </section>

      ${
        managed.length > 0 &&
        html`<label class="form-field">
            Program that manages the ticked mods (optional)
            <input
              type="text"
              name="adopt-managed-by"
              value=${managedBy}
              maxlength="120"
              placeholder="e.g. the addon's own updater"
              disabled=${busy}
              onChange=${(e) =>
                actions?.replanWith({
                  managed_elsewhere: managed,
                  managed_by: e.currentTarget.value.trim(),
                })}
            />
          </label>
          <p class="plan__note">
            lmm tracks a mod another program manages where it sits, and never
            deploys, updates or deep-verifies it.
          </p>`
      }
      ${
        duplicates.length > 0 &&
        html`
          <section class="plan__section">
            <h3 class="plan__heading plan__heading--warn">
              Likely duplicates (${duplicates.length})
            </h3>
            <ul class="plan__paths">
              ${duplicates.map((d) => html`<li key=${d} class="mono">${d}</li>`)}
            </ul>
            <p class="plan__note">
              These match an already-installed mod's name and will be skipped.
            </p>
          </section>
        `
      }
      ${
        backfill.length > 0 &&
        html`<p class="plan__note">
          ${backfill.length} already-installed
          mod${backfill.length === 1 ? "" : "s"} will also have its metadata
          refreshed.
        </p>`
      }
    </div>
  `;
}

/**
 * matchDetail is one AdoptMatch's own status line.
 *
 * The confidence band (#27) is rendered exactly as the CLI renders it
 * (cmd/lmm/import.go's scan readout): an EXACT name match stays
 * unannotated so the common case gains no noise, and anything less says
 * which band it is - this modal is the last thing between a probable match
 * and a mod tracked as the wrong one.
 */
function matchDetail(m, plan) {
  // issue 684: what an entry adopted as managed elsewhere will be.
  const managed = m.managed_elsewhere
    ? ` - managed by ${plan?.managed_by || "another program"}`
    : "";
  return matchText(m) + managed;
}

function matchText(m) {
  if (m.error) return `no source matched: ${m.error}`;
  if (!m.mod) return "no source match - will be adopted as a local mod";
  const band =
    m.score_class && m.score_class !== "exact"
      ? ` [${m.score_class} match]`
      : "";
  return m.file
    ? `matched ${m.mod.name} (${m.mod.source_id})${band}`
    : `matched ${m.mod.name} (${m.mod.source_id})${band} - no exact file to link`;
}
