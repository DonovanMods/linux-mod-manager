// updatefromfile.js - "Update from file…" (issue 530): update an installed
// mod from an archive the user downloaded by hand, for a source that will
// not serve the file through its API (kind_update_from_archive.go).
//
// Offered wherever the mod is: the slide-over, the full mod page, the
// library row's menu - and beside "Open on <source>" on a failed download
// whose source refused it (errordetails.js's DownloadPage), which is the
// moment the user has just been told to fetch the file themselves.
//
// ONE file input serves every one of those buttons - and issue 535's
// "Install from file…" (installfromfile.js) too - mounted once by app.js
// rather than inside each button. A button in the row menu is gone the
// moment the menu closes - which it does as the file dialog takes focus -
// and an input unmounted with it would never deliver the file it was
// asked for. The button names the mod (main.js#updateFromFile, or
// #installFromFile) and opens the dialog; the input hands the chosen file to
// main.js (#fromFileChosen), which uploads it
// (POST /api/v1/uploads) and opens the plan in the confirm modal - the same
// Plan/Apply pipeline every mutation here travels.

import { html } from "../render.js";
import { refusal } from "../describe.js";

/** updateFromFileInputID is the one input's id, for main.js to open. */
export const updateFromFileInputID = "update-from-file-input";

/** updateFromFileLabel is the control's visible text, on every surface. */
export const updateFromFileLabel = "Update from file…";

/**
 * FromFileInput is the page's one hidden file input for "Update from file…"
 * and "Install from file…". It is never focusable: the visible buttons are
 * the controls, and this only carries the browser's file dialog. It is named
 * all the same, like every form control here
 * (TestE2E_EveryFormControlHasAnAccessibleName).
 */
export function FromFileInput({ actions }) {
  return html`<input
    id=${updateFromFileInputID}
    data-testid=${updateFromFileInputID}
    type="file"
    accept=".zip,.7z,.rar"
    hidden
    tabindex="-1"
    aria-hidden="true"
    aria-label="Archive to install or update the mod from"
    onChange=${(e) => {
      const file = e.currentTarget.files?.[0];
      // Cleared so choosing the same file again still fires a change.
      e.currentTarget.value = "";
      if (file) actions.fromFileChosen(file);
    }}
  />`;
}

/**
 * UpdateFromFileButton opens the file dialog for `mod` ({source_id, id,
 * name}); the job it ends up starting reports under `origin`, so an
 * InlineJob around the button shows its progress. `menu` renders it as a
 * row-menu item instead of a button. The button's accessible name carries
 * the mod ("Update from file…: Name", beginning with the visible text as
 * WCAG 2.5.3 requires): two of them side by side in a batch readout (issue
 * 533) are told apart by it, while the visible label stays short. A locked mod's control is refused
 * - aria-disabled, still focusable (issue 686) - with the reason as its
 * description, which a keyboard or screen-reader user reaches too.
 */
export function UpdateFromFileButton({
  mod,
  origin,
  actions,
  menu = false,
  locked = false,
  onOpen,
}) {
  const open = () => {
    onOpen?.();
    actions.updateFromFile(mod, origin);
  };
  const label = mod?.name ? `${updateFromFileLabel}: ${mod.name}` : undefined;
  return menu
    ? html`<button
        type="button"
        class="menu-item row-menu__item"
        data-action="update-from-file"
        ...${refusal(
          locked && "Unlock this mod to update it.",
          "Updates this mod from an archive you downloaded yourself, for a source that refuses lmm's downloads (lmm update --from-file).",
        )}
        onClick=${locked ? undefined : open}
      >
        ${updateFromFileLabel}
      </button>`
    : html`<button
        type="button"
        class="button"
        data-action="update-from-file"
        aria-label=${label}
        ...${refusal(
          locked && "Unlock this mod to update it.",
          "Updates this mod from an archive you downloaded yourself, for a source that refuses lmm's downloads (lmm update --from-file).",
        )}
        onClick=${locked ? undefined : open}
      >
        ${updateFromFileLabel}
      </button>`;
}

/** updateFromFileOrigin is the per-mod origin the job reports under
 * (modrows.js#modOriginPattern's "mod:{source}/{id}:{action}"). */
export function updateFromFileOrigin(sourceID, modID) {
  return `mod:${sourceID}/${modID}:update_from_file`;
}

/** MANUAL_DOWNLOAD_NOTE is what a manual-only mod (issue 543) means, said
 * once for the slide-over and the full mod page. */
export const MANUAL_DOWNLOAD_NOTE =
  "This mod's source will not serve its files to lmm, so lmm never " +
  "downloads its updates automatically. Download the file from the mod's " +
  `page, then hand it to lmm with "${updateFromFileLabel}".`;

/**
 * ManualBadge is issue 543's marker for a mod whose source will not serve
 * its files: the same short word on every surface, with the reason as its
 * accessible name (a role-less span exposes none - the library's other
 * badges follow the same rule).
 */
export function ManualBadge({ testid = "manual-badge" }) {
  return html`<span
    class="badge badge--warn"
    data-testid=${testid}
    role="img"
    aria-label="Manual download: the source will not serve this mod's files to lmm"
    title="Manual download: the source will not serve this mod's files to lmm"
    >Manual</span
  >`;
}

/**
 * ManualDownloadNote is the slide-over's and the full mod page's block for a
 * manual-only mod (issue 543): the badge and what it means. The page link
 * and "Update from file…" are already on both surfaces, beside it.
 */
export function ManualDownloadNote() {
  return html`<p class="slide-over__detail" data-testid="manual-download">
    <${ManualBadge} />${" "}${MANUAL_DOWNLOAD_NOTE}
  </p>`;
}
