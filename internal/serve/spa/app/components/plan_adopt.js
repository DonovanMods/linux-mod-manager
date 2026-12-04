// plan_adopt.js - the confirm modal's renderer for a core.AdoptPlan (issue
// 333, kind_adopt.go): "Import untracked mods already in the game folder",
// driven from the Setup page's Adopt section.
//
// It renders the same facts the CLI prints before its "Import these mods?"
// prompt: the scan totals, one row per untracked entry naming whatever
// source match was found (or the reason none was), and the duplicate
// preview. Two choices live on each row. Both are made HERE, in the
// browser, and travel with Confirm as the job's options
// (actions.setPlanOptions -> kind_adopt.go's adoptApplyRequest ->
// core.AdoptPlan.WithSelection): a tick never re-plans, because a re-plan
// searches the source again for every entry (issue 685 review).
//
//   - "Adopt" (`lmm import --only`, issue 685): which entries to adopt.
//     Every untracked entry starts ticked, as the CLI adopts them all; Select
//     none then a tick adopts just that one.
//   - "Managed by another program" (`lmm import --managed`, issue 684):
//     ticking it ticks Adopt too - a managed entry is one the user picked -
//     and unticking Adopt unticks it. An entry the game itself marks as
//     managed elsewhere stays ticked.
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
  const unchecked = scan.unchecked_for_links ?? [];
  // The plan-time --managed names (none from the Setup page; kept for a
  // plan opened with them) and the user's picks so far, if any.
  const planManaged = modal?.options?.managed_elsewhere ?? [];
  const picks = modal?.applyOptions ?? {};
  const picked =
    picks.only !== undefined || picks.managed_elsewhere !== undefined;
  const managed = new Set(
    picked ? (picks.managed_elsewhere ?? []) : planManaged,
  );
  const selected = new Set(
    picked
      ? [...(picks.only ?? []), ...managed]
      : matches.map((m) => m.untracked.file_name),
  );
  const managedBy = picks.managed_by ?? modal?.options?.managed_by ?? "";
  // gameManaged: an entry the game's own setting marks as managed
  // elsewhere, which no tick here undoes.
  const gameManaged = (m) =>
    Boolean(m?.managed_elsewhere) &&
    !planManaged.includes(m.untracked.file_name);

  // Every untracked entry in the scan's own order (a byte order of names,
  // which code-unit comparison keeps for these). An entry the plan left
  // unselected (a plan made with `only`) was never looked up, so it cannot
  // be picked here.
  const rows = [
    ...matches.map((m) => ({ name: m.untracked.file_name, match: m })),
    ...unselected.map((r) => ({ name: r.file_name, match: null })),
  ].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  const pickable = rows.filter((r) => r.match).map((r) => r.name);
  const untrackedCount = rows.length;
  const adopting = pickable.filter((n) => selected.has(n)).length;
  const anyManaged =
    managed.size > 0 ||
    matches.some((m) => selected.has(m.untracked.file_name) && gameManaged(m));

  // pick records the selection as the job's options: `only` is always
  // sent, so an empty selection stays "none" rather than "all".
  function pick(nextSelected, nextManaged, nextBy = managedBy) {
    actions?.setPlanOptions({
      only: pickable.filter((n) => nextSelected.has(n) && !nextManaged.has(n)),
      managed_elsewhere: pickable.filter((n) => nextManaged.has(n)),
      managed_by: nextBy,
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
    pick(nextSelected, nextManaged);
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
    pick(nextSelected, nextManaged);
  }

  // detail is a row's status line, judged against the current picks: a
  // duplicate of another entry only while that entry is picked too.
  function detail(m) {
    if (!selected.has(m.untracked.file_name)) return "Not adopted";
    if (m.duplicate_of && !m.duplicate_of_entry) {
      return `will be skipped: duplicate of the installed mod ${m.duplicate_of}`;
    }
    if (m.duplicate_of_entry && selected.has(m.duplicate_of_entry)) {
      return `will be skipped: same mod as ${m.duplicate_of_entry} (${m.duplicate_of})`;
    }
    const by =
      gameManaged(m) && !managed.has(m.untracked.file_name)
        ? plan.managed_by
        : managedBy;
    const managedNote =
      managed.has(m.untracked.file_name) || gameManaged(m)
        ? ` - managed by ${by || "another program"}`
        : "";
    return matchText(m) + managedNote;
  }
  const skipped = (m) =>
    selected.has(m.untracked.file_name) &&
    ((m.duplicate_of && !m.duplicate_of_entry) ||
      (m.duplicate_of_entry && selected.has(m.duplicate_of_entry)));
  const duplicates = matches
    .filter(
      (m) =>
        m.duplicate_of &&
        !m.duplicate_of_entry &&
        selected.has(m.untracked.file_name),
    )
    .map((m) => m.untracked.file_name);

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
        found (${tracked.length} already tracked); adopting ${adopting}.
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
            disabled=${adopting === pickable.length}
            onClick=${() => pick(new Set(pickable), managed)}
          >
            Select all
          </button>
          <button
            type="button"
            class="button button--small"
            data-action="adopt-select-none"
            disabled=${adopting === 0}
            onClick=${() => pick(new Set(), new Set())}
          >
            Select none
          </button>
        </div>
        <ul class="plan__mods">
          ${rows.map(({ name, match }) => {
            const on = Boolean(match) && selected.has(name);
            const forced = gameManaged(match);
            return html`
              <li
                key=${name}
                class="plan__mod plan__mod--choice ${on ? "" : "plan__mod--skipped"}"
                data-entry=${name}
                data-selected=${on ? "true" : "false"}
              >
                <label class="form-check">
                  <input
                    type="checkbox"
                    data-action="adopt-select"
                    aria-label=${`Adopt ${name}`}
                    checked=${on}
                    disabled=${!match}
                    onChange=${(e) => setAdopt(name, e.currentTarget.checked)}
                  />
                  <span class="plan__mod-name">${name}</span>
                </label>
                <div class="plan__choice-detail">
                  <p
                    class="plan__note ${match && skipped(match) ? "plan__note--warn" : ""}"
                  >
                    ${
                      match
                        ? detail(match)
                        : "Not looked up in this plan - not adopted"
                    }
                  </p>
                  <label class="form-check">
                    <input
                      type="checkbox"
                      data-action="adopt-managed"
                      aria-label=${`${name}: managed by another program`}
                      checked=${on && (managed.has(name) || forced)}
                      disabled=${!match || forced}
                      onChange=${(e) =>
                        setManaged(name, e.currentTarget.checked)}
                    />
                    Managed by another program
                  </label>
                </div>
              </li>
            `;
          })}
        </ul>
      </section>

      ${
        anyManaged &&
        html`<label class="form-field">
            Program that manages the ticked mods (optional)
            <input
              type="text"
              name="adopt-managed-by"
              value=${managedBy}
              maxlength="120"
              placeholder="e.g. the addon's own updater"
              onChange=${(e) =>
                pick(selected, managed, e.currentTarget.value.trim())}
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
      <p class="plan__note" data-testid="adopt-same-mod-note">
        Two picked entries that turn out to be the same source mod adopt it
        once: the later one is skipped, and the result says so.
      </p>
      ${
        unchecked.length > 0 &&
        html`<p
          class="plan__note plan__note--warn"
          data-testid="adopt-unchecked"
        >
          ${unchecked.length}
          ${unchecked.length === 1 ? " entry was" : " entries were"} not fully
          checked for files lmm deployed (the scan's limit ran out), so they may
          be lmm's: ${unchecked.join(", ")}
        </p>`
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
 * matchText is one AdoptMatch's source status.
 *
 * The confidence band (#27) is rendered exactly as the CLI renders it
 * (cmd/lmm/import.go's scan readout): an EXACT name match stays
 * unannotated so the common case gains no noise, and anything less says
 * which band it is - this modal is the last thing between a probable match
 * and a mod tracked as the wrong one.
 */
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
