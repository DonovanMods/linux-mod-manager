// managedelsewheremodal.js - issue 684's "Managed by another program…".
//
// Hands one installed mod to another program that keeps it up to date (an
// addon's own updater, a launcher): lmm keeps tracking and showing it and
// leaves its files alone - no deploys, updates or content checks - until
// "Manage with lmm again" in the same row menu turns that off. The modal
// asks only which program, as free text, and says what changes before the
// click, the way `lmm mod set-managed --help` does.

import { html, useRef, useState } from "../render.js";
import { Modal } from "./modal.js";
import { ApiError } from "../api.js";

/** MAX_MANAGED_BY is core.MaxManagedByLength: the server refuses a longer
 * name, so the field stops there. */
export const MAX_MANAGED_BY = 120;

/** managedAgainToast is the toast for "Manage with lmm again" (issue 684)
 * from any surface, given the clear's core.ManagedElsewhereResult. When
 * the other program replaced some of the mod's files, it says so in core's
 * words and OFFERS issue 683's restore - a toast action that opens the
 * restore plan, never a restore by itself: the restore overwrites files lmm
 * now judges the user's, so it has its own confirmation. The toast stays
 * until dismissed then, so the offer does not vanish before it is read. */
export function managedAgainToast(name, result) {
  const replaced = result?.replaced_files;
  if (replaced) {
    return {
      tone: "success",
      sticky: true,
      title: `${name} is managed by lmm again`,
      detail: replaced.note,
      action: "restoreReplacedFiles",
      actionLabel: "Restore lmm's files…",
      actionArg: {
        source_id: replaced.source_id,
        mod_id: replaced.mod_id,
        mod_name: replaced.mod_name,
      },
    };
  }
  return {
    tone: "success",
    title: `${name} is managed by lmm again`,
    detail:
      result?.files_returned > 0
        ? "lmm claims its deployed files again. A file the other program replaced is kept as yours, never overwritten."
        : "Deploy to place its files; any already there are kept as yours.",
  };
}

/** ManagedElsewhereModal renders the shared modal slot when it holds a
 * "managed-elsewhere" modal. Self-guarded on the slot's shape, like every
 * modal. */
export function ManagedElsewhereModal({ modal, actions }) {
  const [by, setBy] = useState("");
  const [busy, setBusy] = useState(false);
  // The field is read at submit, not `by`: a click that lands before the
  // last keystroke's re-render would otherwise submit a closure's older
  // value.
  const fieldRef = useRef(null);
  const [error, setError] = useState("");
  if (modal?.type !== "managed-elsewhere") return null;
  const { mod } = modal;

  async function submit(e) {
    e?.preventDefault();
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const result = await actions.setModManagedElsewhere(
        mod.source_id,
        mod.id,
        (fieldRef.current?.value ?? by).trim(),
      );
      actions.closeModal();
      const label = result?.mod?.managed_by || "another program";
      actions.pushToast({
        tone: "success",
        title: `${mod.name} is managed by ${label}`,
        detail:
          "lmm keeps tracking it and leaves its files alone. Manage with lmm again (in its ⋯ menu) turns this off.",
      });
    } catch (err) {
      setBusy(false);
      setError(err instanceof ApiError ? err.message : String(err));
    }
  }

  return html`
    <${Modal}
      kind="managed-elsewhere"
      title=${`Hand ${mod.name} to another program`}
      onClose=${busy ? () => {} : actions.closeModal}
      openerSelector=${modal.openerSelector}
      footer=${html`
        <button
          type="button"
          class="button"
          data-action="cancel-managed-elsewhere"
          disabled=${busy}
          onClick=${actions.closeModal}
        >
          Cancel
        </button>
        <button
          type="submit"
          form="managed-elsewhere-form"
          class="button button--primary"
          data-action="confirm-managed-elsewhere"
          disabled=${busy}
        >
          ${busy ? "Handing over…" : "Hand over"}
        </button>
      `}
    >
      <p>
        For a mod another program keeps up to date - an addon's own updater, a
        launcher. lmm keeps tracking and showing it, and leaves its files alone:
        deploys, profile switches and purges never write or remove them, update
        checks skip it, and verify only checks that its files are there.
        Conflict detection still knows its paths. It applies to every profile of
        this game, since they all share the game folder.
      </p>
      <form id="managed-elsewhere-form" class="form-section" onSubmit=${submit}>
        <label class="form-field">
          Program (optional)
          <input
            type="text"
            name="managed-by"
            ref=${fieldRef}
            value=${by}
            maxlength=${MAX_MANAGED_BY}
            placeholder="e.g. the addon's own updater"
            disabled=${busy}
            onInput=${(e) => setBy(e.currentTarget.value)}
          />
        </label>
      </form>
      ${
        error &&
        html`<p
          class="modal__error"
          role="alert"
          data-testid="managed-elsewhere-error"
        >
          ${error}
        </p>`
      }
    <//>
  `;
}
