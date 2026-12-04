// plan_adopt.js - the confirm modal's renderer for a core.AdoptPlan (issue
// 333, kind_adopt.go): "Import untracked mods already in the game folder",
// driven from the Setup page's Adopt section.
//
// It renders the same facts the CLI prints before its "Import these mods?"
// prompt: the scan totals, one row per untracked entry naming whatever
// source match was found (or the reason none was), and the duplicate
// preview. Two choices live on each row, both PLAN-time (the plan lists
// exactly what Confirm adopts, issue 685), so each one re-plans through
// actions.replanWith, as the copy modal's select does:
//
//   - "Adopt" (`lmm import --only`, issue 685): which entries to adopt.
//     Every untracked entry starts ticked, as the CLI adopts them all; Select
//     none then a tick adopts just that one.
//   - "Managed by another program" (`lmm import --managed`, issue 684):
//     ticking it ticks Adopt too - a managed entry is one the user picked -
//     and unticking Adopt unticks it.
//
// The entries lmm already tracks are listed under a disclosure with the mod
// each belongs to, so an entry the user looks for and does not find in the
// list above says why (issue 685).

import { html } from "../render.js";

/** AdoptPlanView renders core.AdoptPlan (internal/core/adopt.go). */
export function AdoptPlanView({ plan, modal, actions }) {
  const scan = plan.scan ?? {};
  const tracked = scan.tracked ?? [];
  const backfill = scan.backfill ?? [];
  const matches = plan.matches ?? [];
  const unselected = plan.unselected ?? [];
  const duplicates = plan.duplicates ?? [];
  // issue 684: the entries to adopt as managed by another program, and the
  // program - read back from the options this plan was computed with, so
  // the field keeps what was typed before any entry was ticked.
  const managed = modal?.options?.managed_elsewhere ?? [];
  const managedBy = modal?.options?.managed_by ?? "";
  const busy = modal?.status === "planning";

  // Every untracked entry, picked or not, in the scan's own order (a byte
  // order of names, which code-unit comparison keeps for these).
  const rows = [
    ...matches.map((m) => ({ name: m.untracked.file_name, match: m })),
    ...unselected.map((r) => ({ name: r.file_name, match: null })),
  ].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  const selected = new Set(matches.map((m) => m.untracked.file_name));
  const untrackedCount = rows.length;

  // replan re-computes the plan for this selection: `only` is always sent,
  // so an empty selection stays "none" rather than falling back to "all".
  function replan(nextSelected, nextManaged) {
    const only = rows
      .map((r) => r.name)
      .filter((n) => nextSelected.has(n) && !nextManaged.has(n));
    actions?.replanWith({
      only,
      managed_elsewhere: rows
        .map((r) => r.name)
        .filter((n) => nextManaged.has(n)),
      managed_by: managedBy,
    });
  }
  function setAdopt(name, on) {
    const nextSelected = new Set(selected);
    const nextManaged = new Set(managed);
    if (on) {
      nextSelected.add(name);
    } else {
      nextSelected.delete(name);
      nextManaged.delete(name);
    }
    replan(nextSelected, nextManaged);
  }
  function setManaged(name, on) {
    const nextSelected = new Set(selected);
    const nextManaged = new Set(managed);
    if (on) {
      nextManaged.add(name);
      nextSelected.add(name);
    } else {
      nextManaged.delete(name);
    }
    replan(nextSelected, nextManaged);
  }
  function selectAll() {
    replan(new Set(rows.map((r) => r.name)), new Set(managed));
  }
  function selectNone() {
    replan(new Set(), new Set());
  }

  const trackedSection =
    tracked.length > 0 &&
    html`<details class="plan__disclosure" data-testid="adopt-tracked">
      <summary class="plan__disclosure-summary">
        Already tracked (${tracked.length}) - not offered again
      </summary>
      <ul class="plan__paths">
        ${tracked.map(
          (r) =>
            html`<li key=${r.file_name}>
              <span class="mono">${r.file_name}</span>${
                r.tracked_by ? ` - ${r.tracked_by}` : ""
              }
            </li>`,
        )}
      </ul>
    </details>`;

  if (untrackedCount === 0) {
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
        ${trackedSection}
      </div>
    `;
  }

  return html`
    <div class="plan plan--adopt">
      <p class="plan__summary" data-testid="adopt-summary">
        ${untrackedCount} untracked mod${untrackedCount === 1 ? "" : "s"}${" "}
        found (${tracked.length} already tracked); adopting ${matches.length}.
      </p>

      ${
        scan.extract_mode_warning &&
        html`<p class="plan__note plan__note--warn">
          This game is not in copy mode - adopted mods are tracked in place, not
          cached.
        </p>`
      }

      <section class="plan__section">
        <h3 class="plan__heading">Untracked (${untrackedCount})</h3>
        <div class="form-actions">
          <button
            type="button"
            class="button button--small"
            data-action="adopt-select-all"
            disabled=${busy || matches.length === untrackedCount}
            onClick=${selectAll}
          >
            Select all
          </button>
          <button
            type="button"
            class="button button--small"
            data-action="adopt-select-none"
            disabled=${busy || matches.length === 0}
            onClick=${selectNone}
          >
            Select none
          </button>
        </div>
        <ul class="plan__mods">
          ${rows.map(
            ({ name, match }) => html`
              <li
                key=${name}
                class="plan__mod plan__mod--choice ${match ? "" : "plan__mod--skipped"}"
                data-entry=${name}
                data-selected=${match ? "true" : "false"}
              >
                <label class="form-check">
                  <input
                    type="checkbox"
                    data-action="adopt-select"
                    checked=${Boolean(match)}
                    disabled=${busy}
                    onChange=${(e) => setAdopt(name, e.currentTarget.checked)}
                  />
                  <span class="plan__mod-name">${name}</span>
                </label>
                <div class="plan__choice-detail">
                  <p
                    class="plan__note ${match?.duplicate_of ? "plan__note--warn" : ""}"
                  >
                    ${match ? matchDetail(match, plan) : "Not adopted"}
                  </p>
                  <label class="form-check">
                    <input
                      type="checkbox"
                      data-action="adopt-managed"
                      checked=${Boolean(match?.managed_elsewhere)}
                      disabled=${busy}
                      onChange=${(e) =>
                        setManaged(name, e.currentTarget.checked)}
                    />
                    Managed by another program
                  </label>
                </div>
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
      ${trackedSection}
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
  // issue 685: an entry the adopt will skip says so, and why.
  if (m.duplicate_of) {
    return `will be skipped: duplicate of the installed mod ${m.duplicate_of}`;
  }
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
