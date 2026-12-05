// plan_game_prune.js - the confirm modal's renderer for a
// core.GamePrunePlan (kind_game_prune.go, `lmm game prune`, issue 687):
// lmm's records of each game id games.yaml does not list - every installed
// mod, by profile, the deploy records of files no longer on disk, and the
// held records of another program's files (issue 688) - and each game the
// prune keeps, with core's reason. The prune deletes records only, never a
// file.

import { html } from "../render.js";

/** countOf is "1 noun" or "n nouns". */
function countOf(n, noun) {
  return n === 1 ? `1 ${noun}` : `${n} ${noun}s`;
}

/** modLabel names an unknown game's installed row. */
function modLabel(m) {
  const key = `${m.source_id}:${m.mod_id}`;
  return m.name ? `${m.name} (${key})` : key;
}

/** GamePrunePlanView renders core.GamePrunePlan. */
export function GamePrunePlanView({ plan }) {
  const games = plan.games ?? [];
  const removable = games.filter((g) => g.removable);
  const kept = games.filter((g) => !g.removable);
  const keptNotes = kept.map(
    (g) =>
      html`<p
        class="plan__note plan__note--warn"
        key=${g.game_id}
        data-testid="game-prune-kept"
      >
        lmm's records of ${g.game_id} are kept: ${g.kept_reason}
      </p>`,
  );
  if (removable.length === 0) {
    return html`
      <div class="plan plan--game-prune" data-testid="game-prune-plan">
        <p class="plan__note" data-testid="game-prune-nothing">
          Nothing to remove.
        </p>
        ${keptNotes}
      </div>
    `;
  }
  const mods =
    plan.mods === 1 ? "1 installed mod" : `${plan.mods} installed mods`;
  return html`
    <div class="plan plan--game-prune" data-testid="game-prune-plan">
      <p class="plan__summary" data-testid="game-prune-summary">
        This deletes lmm's records of ${mods} under game ids games.yaml does not
        list. No file is touched.
      </p>
      ${keptNotes}
      ${removable.map(
        (g) => html`
          <div
            key=${g.game_id}
            data-testid="game-prune-game"
            data-game=${g.game_id}
          >
            <p class="plan__note">Game id ${g.game_id}:</p>
            <ul class="plan__mods">
              ${(g.mods ?? []).map(
                (m) =>
                  html`<li
                    class="plan__mod"
                    key=${`${m.profile}/${m.source_id}:${m.mod_id}`}
                    data-testid="game-prune-mod"
                  >
                    <span class="plan__mod-name">${modLabel(m)}</span>${" "}
                    <span class="plan__mod-detail">in ${m.profile}</span>
                  </li>`,
              )}
              ${
                g.deploy_records > 0 &&
                html`<li
                  class="plan__mod"
                  data-testid="game-prune-deploy-records"
                >
                  <span class="plan__mod-detail"
                    >${countOf(g.deploy_records, "deploy record")} of files lmm
                    deployed that are no longer on disk, or that a configured
                    game records too</span
                  >
                </li>`
              }
              ${
                g.held_records > 0 &&
                html`<li
                  class="plan__mod"
                  data-testid="game-prune-held-records"
                >
                  <span class="plan__mod-detail"
                    >${countOf(g.held_records, "held record")} of another
                    program's files (they stay on disk)</span
                  >
                </li>`
              }
            </ul>
          </div>
        `,
      )}
    </div>
  `;
}
