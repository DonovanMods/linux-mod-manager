// setupunknowngames.js - Setup > Games' "Unknown games" (issue 687): lmm's
// records of game ids games.yaml does not list, such as the installed rows
// an adopt in earlier versions saved under a source's own game id, and the
// prune that removes them (`lmm game prune`).
//
// The list is GET /api/v1/unknown-games; it renders nothing when there is
// none. The removal is the "game_prune" plan kind: the confirm modal lists
// every record it deletes, and the games it keeps with the reason. It
// deletes records only, never a file. The list is read again when the
// job finishes.

import { html, useEffect, useState } from "../render.js";
import { getUnknownGames } from "../api.js";
import { describe } from "../describe.js";
import { InlineJob } from "./jobprogress.js";

const PRUNE_ORIGIN = "setup:game-prune";

/** finishedState is the state of the job an origin last started, or "". */
function finishedState(state, origin) {
  const id = state?.origins?.[origin];
  if (!id) return "";
  return (state.jobsIndex ?? []).find((row) => row.id === id)?.state ?? "";
}

/**
 * pruneOf says what a prune does with an unknown game's records: removes
 * them - with any held records of another program's files, whose files
 * stay (issue 688) - or keeps them, with core's reason, the words
 * `lmm game prune` prints.
 */
function pruneOf(g) {
  if (!g.removable) return `Keeps them: ${g.kept_reason}`;
  const held = g.held_records ?? 0;
  if (held === 0) return "Removes them";
  const records = held === 1 ? "1 held record" : `${held} held records`;
  return `Removes them, with ${records} of another program's files (the files stay)`;
}

/** modsOf names an unknown game's installed rows in a few words. */
function modsOf(g) {
  const mods = g.mods ?? [];
  const names = mods.map((m) => m.name || `${m.source_id}:${m.mod_id}`);
  const shown = names.slice(0, 3).join(", ");
  return names.length > 3 ? `${shown} and ${names.length - 3} more` : shown;
}

export function UnknownGames({ state, actions }) {
  const [games, setGames] = useState(null);
  const [error, setError] = useState("");
  const done = finishedState(state, PRUNE_ORIGIN);

  useEffect(() => {
    if (done === "running") return;
    let live = true;
    getUnknownGames()
      .then((g) => {
        if (!live) return;
        setGames(g ?? []);
        setError("");
      })
      .catch((e) => live && setError(e.message || String(e)));
    return () => {
      live = false;
    };
  }, [done]);

  if (error) return html`<p class="app-error">${error}</p>`;
  if (!games || games.length === 0) return null;
  const removable = games.some((g) => g.removable);

  function prune() {
    actions.openPlan({
      kind: "game_prune",
      origin: PRUNE_ORIGIN,
      title: "Remove the records of unknown games",
      confirmLabel: "Remove records",
      options: {},
    });
  }

  return html`
    <div
      class="form-section form-section--measure setup-section"
      data-testid="setup-unknown-games"
    >
      <h3 class="form-section__heading">Unknown games</h3>
      <p class="form-hint">
        lmm holds records of mods under game ids that games.yaml does not list.
        An adopt in earlier versions could save a mod under its source's own
        game id instead of the game's. Removing these records touches no file.
      </p>
      <table class="setup-table" data-testid="setup-unknown-games-table">
        <caption class="visually-hidden">
          Game ids lmm holds records for that games.yaml does not list
        </caption>
        <thead>
          <tr>
            <th scope="col">Game id</th>
            <th scope="col">Installed mods</th>
            <th scope="col">A prune</th>
          </tr>
        </thead>
        <tbody>
          ${games.map(
            (g) => html`
              <tr
                key=${g.game_id}
                data-testid="setup-unknown-game"
                data-game=${g.game_id}
              >
                <td class="mono">${g.game_id}</td>
                <td>${(g.mods ?? []).length}: ${modsOf(g)}</td>
                <td>${pruneOf(g)}</td>
              </tr>
            `,
          )}
        </tbody>
      </table>
      ${
        removable &&
        html`<div class="form-actions setup-section__actions">
          <${InlineJob}
            origin=${PRUNE_ORIGIN}
            state=${state}
            actions=${actions}
          >
            <button
              type="button"
              class="button"
              data-action="plan-game-prune"
              ...${describe("Previews every record of these game ids it deletes, and the ones it keeps, before anything changes. No file is touched (lmm game prune).")}
              onClick=${prune}
            >
              Remove records…
            </button>
          <//>
        </div>`
      }
    </div>
  `;
}
