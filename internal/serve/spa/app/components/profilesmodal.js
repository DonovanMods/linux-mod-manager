// profilesmodal.js - the profiles modal: list (default marked, mod counts),
// create, rename, duplicate, delete, set-default, export, import
// (docs/plans/2026-08-31-serve-spa-design.md §Modals: "profiles (list/
// create/rename/delete/export/import/set-default)"), issue 332.
//
// Every mutation here but Import is one of api_profiles.go's SANCTIONED
// single-step writes - a create/delete/rename/duplicate/set-default answers
// synchronously with the profile it produced, so this component calls
// api.js directly rather than through the confirm-plan framework. Delete,
// rename and duplicate confirm INLINE, in place on the row, rather than as a second
// modal: "modals stack at most one deep" (design doc §Modals) leaves no
// room for a nested confirm dialog.
//
// Import is the one profile mutation that IS a real Plan/Apply pair
// (kind_profile_import.go) - picking a file hands off to the confirm-plan
// framework via actions.openPlan, which REPLACES this modal in the shared
// modal slot (store.js's own doc comment: "another shape in this same
// slot, not another slot"). Nothing here waits for that job; the user is
// back at Mission Control once it starts, same as every other mutation.
//
// core.ProfileResult's own `mods` can be null (never `[]`) for the ONE
// document this file renders that isn't from the list read: DELETE's
// "as it stood immediately before" snapshot for a profile whose own file
// failed to parse (task-A review note). Every read of `.mods` below goes
// through `(x.mods ?? [])` for that reason, not just for the list.

import { html, useEffect, useState } from "../render.js";
import { describe } from "../describe.js";
import { SYNC_DESCRIPTION, SYNC_LABEL } from "../descriptions.js";
import { navigate, setupPath } from "../router.js";
import { isSourceMapped } from "../sourcemapping.js";
import { Modal } from "./modal.js";
import { codeSpans } from "../errortext.js";
import { FillDropZone } from "./filldropzone.js";
import { FilePicker } from "./filepicker.js";
import {
  createProfile,
  deleteProfile,
  duplicateProfile,
  renameProfile,
  setDefaultProfile,
  profileExportURL,
  recordProfileCollection,
  getProfileTodos,
  uploadArchive,
  getBundleCandidates,
} from "../api.js";

/** ProfilesModal renders only when the shared modal slot holds this shape. */
export function ProfilesModal({ modal, state, actions }) {
  const open = modal?.type === "profiles";

  // The list is fetched into the store (actions.reloadProfiles), not local
  // state: the same document a re-open should show fresh, and the store is
  // already the one place a slow/failed fetch's error lives (fetchErrors).
  useEffect(() => {
    if (open) actions.reloadProfiles();
    // Intentionally re-fires only on open/close, not on every store change -
    // reloadProfiles is also called explicitly after every mutation below.
  }, [open]);

  if (!open) return null;

  const context = { game: state.route.game, profile: state.route.profile };
  const profiles = state.profiles?.profiles ?? [];
  const error = state.fetchErrors?.profiles;

  function close() {
    actions.closeModal();
  }

  /** afterMutation re-reads both the modal's own list AND the app-wide
   * status document: TopBar's game/profile pickers read status.profiles
   * (core.GameStatus), a document this modal never itself fetches, so a
   * create/rename/delete/set-default here would otherwise leave the top bar
   * showing a profile that no longer exists (or missing one that now does)
   * until the next unrelated re-hydrate. */
  async function afterMutation() {
    await Promise.all([actions.reloadProfiles(), actions.reloadStatus()]);
  }

  return html`
    <${Modal}
      kind="profiles"
      title="Manage profiles"
      onClose=${close}
      openerSelector=".profile-picker__trigger"
    >
      ${error && html`<p class="modal__error">Couldn't load profiles: ${error}</p>`}
      ${
        /* Issue 463 (core issues 446 and 441): the listing's own warnings - a game whose
        profile files mark no active profile or several, a file whose
        name: disagrees with its file name. */ ""
      }
      ${
        (state.profiles?.warnings ?? []).length > 0 &&
        html`<ul class="plan__warnings" data-testid="profiles-warnings">
          ${state.profiles.warnings.map(
            (w, i) =>
              html`<li key=${i} class="plan__note plan__note--warn">
                ${codeSpans(w)}
              </li>`,
          )}
        </ul>`
      }

      <ul class="profiles-list" data-testid="profiles-list">
        ${profiles.map(
          (p) => html`
            <${ProfileRow}
              key=${p.name}
              profile=${p}
              context=${context}
              actions=${actions}
              afterMutation=${afterMutation}
            />
          `,
        )}
      </ul>

      <${CreateProfileForm} context=${context} afterMutation=${afterMutation} />
      <${ImportProfileForm} state=${state} actions=${actions} close=${close} />
    <//>
  `;
}

/** ProfileRow is one profile: its name/count/default marker, and its own
 * rename/delete/set-default/export affordances. Rename and delete each own
 * a small local "are you sure" / "editing" state, INLINE on this row -
 * exactly the substitute for a nested confirm modal this file's header
 * comment explains. */
function ProfileRow({ profile, context, actions, afterMutation }) {
  // "view" | "renaming" | "duplicating" | "deleting" | "bundling"; filling
  // is the fill drop zone, open under the row (issue 608).
  const [mode, setMode] = useState("view");
  const [nameInput, setNameInput] = useState(profile.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const [filling, setFilling] = useState(false);
  // Issue 660: how many collection items the profile has left to finish -
  // its own read, since the listing does not say (an empty list for a
  // profile with no collection).
  const [todoCount, setTodoCount] = useState(0);
  useEffect(() => {
    let live = true;
    getProfileTodos(profile.name, context)
      .then((doc) => {
        if (live) setTodoCount(doc?.todos?.length ?? 0);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [profile, context.game]);

  function reset() {
    setMode("view");
    setNameInput(profile.name);
    setError(null);
  }

  async function submitRename(e) {
    e.preventDefault();
    if (nameInput === profile.name) {
      reset();
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await renameProfile(profile.name, nameInput, context);
      await afterMutation();
      reset();
    } catch (err) {
      setError(err?.message ?? String(err));
    } finally {
      setBusy(false);
    }
  }

  /** startDuplicate opens the row's inline duplicate form on a suggested
   * name (issue 438) - one the user edits, never one submitted unseen. */
  function startDuplicate() {
    setNameInput(`${profile.name}-copy`);
    setError(null);
    setMode("duplicating");
  }

  async function submitDuplicate(e) {
    e.preventDefault();
    const name = nameInput.trim();
    if (!name) return;
    setBusy(true);
    setError(null);
    try {
      await duplicateProfile(profile.name, name, context);
      await afterMutation();
      reset();
    } catch (err) {
      setError(err?.message ?? String(err));
    } finally {
      setBusy(false);
    }
  }

  async function confirmDelete() {
    setBusy(true);
    setError(null);
    try {
      await deleteProfile(profile.name, context);
      await afterMutation();
    } catch (err) {
      setError(err?.message ?? String(err));
      setBusy(false);
    }
  }

  /** exportCollection records the profile's collection identity with a
   * POST (issue 621: the GET that downloads the .lmmc never writes), then
   * lets the browser download the link's own URL. */
  async function exportCollection(e) {
    e.preventDefault();
    const href = e.currentTarget.getAttribute("href");
    setBusy(true);
    setError(null);
    try {
      await recordProfileCollection(profile.name, context);
      window.location.assign(href);
    } catch (err) {
      setError(err?.message ?? String(err));
    } finally {
      setBusy(false);
    }
  }

  async function makeDefault() {
    setBusy(true);
    setError(null);
    try {
      await setDefaultProfile(profile.name, context);
      await afterMutation();
    } catch (err) {
      setError(err?.message ?? String(err));
    } finally {
      setBusy(false);
    }
  }

  // Purge and Sync are the C-3 pair, and the only two mutations in this
  // modal that go through the confirm-plan framework other than Import.
  // Both name THIS ROW's profile as the plan's own context rather than
  // relying on the selected one: kind_purge.go reads ?profile= and the plan
  // handle binds the profile at plan time, so a row for a profile you are
  // not currently in has to say so BEFORE the plan is computed. Opening a
  // plan replaces this modal in the shared slot ("modals stack at most one
  // deep"), exactly as Import already does.
  const rowContext = { game: context.game, profile: profile.name };

  // Issue 463 (core issue 445): purging a profile that is not the active one is a
  // recorded-only clean-up - the plan lists what it removes and what it
  // keeps - so the control says "Clean up…" there, and "Purge…" only on
  // the active profile, whose purge undeploys the game directory.
  const active = profile.is_default;

  function purgeProfile() {
    actions.openPlan({
      kind: "purge",
      origin: `profile:${profile.name}:purge`,
      title: active
        ? `Purge ${profile.name}`
        : `Clean up ${profile.name}'s deployed files`,
      confirmLabel: active ? "Purge" : "Clean up",
      options: {},
      context: rowContext,
      openerSelector: `[data-action="purge-profile"][data-profile="${profile.name}"]`,
    });
  }

  // Issue 613: a profile imported from a collection address or a NexusMods
  // collection updates from it (`lmm profile sync --collection`).
  function updateCollection() {
    actions.openPlan({
      kind: "collection_update",
      origin: `profile:${profile.name}:collection-update`,
      title: `Update ${profile.name}'s collection`,
      confirmLabel: "Update",
      options: { profile: profile.name },
      context: rowContext,
      openerSelector: `[data-action="update-collection"][data-profile="${profile.name}"]`,
    });
  }

  function syncProfile() {
    actions.openPlan({
      kind: "profile_sync",
      origin: `profile:${profile.name}:sync`,
      title: `Update ${profile.name} from the game`,
      confirmLabel: "Update profile",
      options: { profile: profile.name },
      context: rowContext,
      openerSelector: `[data-action="sync-profile"][data-profile="${profile.name}"]`,
    });
  }

  if (mode === "bundling") {
    return html`<${BundleExportRow}
      profile=${profile}
      context=${context}
      close=${reset}
    />`;
  }

  if (mode === "deleting") {
    return html`
      <li class="profiles-row profiles-row--confirm">
        <span
          >Delete
          <span class="mono">${profile.name}</span> (${profile.mod_count}
          mod${profile.mod_count === 1 ? "" : "s"})? This cannot be
          undone.</span
        >
        ${error && html`<p class="modal__error">${error}</p>`}
        <span class="profiles-row__actions">
          <button
            ...${describe("Deletes this profile's file; installed mods other profiles use stay (lmm profile delete).")}
            type="button"
            class="button button--danger button--small"
            disabled=${busy}
            onClick=${confirmDelete}
          >
            ${busy ? "Deleting…" : "Yes, delete"}
          </button>
          <button
            type="button"
            class="button button--small"
            disabled=${busy}
            onClick=${reset}
          >
            Cancel
          </button>
        </span>
      </li>
    `;
  }

  if (mode === "duplicating") {
    // Issue 438: the copy keeps every mod, in order, with its version, lock
    // and off markers, and is installed from the moment it exists - but
    // none of it is deployed, because the game directory is the active
    // profile's. The note says so before the click.
    return html`
      <li class="profiles-row" data-testid="profile-duplicate-row">
        <form
          class="form-row profiles-row__rename-form"
          onSubmit=${submitDuplicate}
        >
          <input
            type="text"
            name="duplicate-name"
            value=${nameInput}
            aria-label=${`Duplicate ${profile.name} as`}
            disabled=${busy}
            onInput=${(e) => setNameInput(e.currentTarget.value)}
          />
          <button
            ...${describe("Creates the copy under the name typed here (lmm profile duplicate).")}
            type="submit"
            class="button button--primary"
            data-action="confirm-duplicate"
            disabled=${busy || !nameInput.trim()}
          >
            ${busy ? "Duplicating…" : "Duplicate"}
          </button>
          <button
            type="button"
            class="button"
            disabled=${busy}
            onClick=${reset}
          >
            Cancel
          </button>
        </form>
        <p class="profiles-row__note form-hint">
          A copy of <span class="mono">${profile.name}</span>'s mods, load order
          and settings. Nothing is deployed until you switch to it.
        </p>
        ${error && html`<p class="modal__error">${error}</p>`}
      </li>
    `;
  }

  if (mode === "renaming") {
    return html`
      <li class="profiles-row">
        <form
          class="form-row profiles-row__rename-form"
          onSubmit=${submitRename}
        >
          <input
            type="text"
            value=${nameInput}
            aria-label=${`Rename ${profile.name} to`}
            disabled=${busy}
            onInput=${(e) => setNameInput(e.currentTarget.value)}
          />
          <button
            ...${describe("Renames the profile to the name typed here (lmm profile rename).")}
            type="submit"
            class="button button--primary"
            disabled=${busy || !nameInput.trim()}
          >
            ${busy ? "Saving…" : "Save"}
          </button>
          <button
            type="button"
            class="button"
            disabled=${busy}
            onClick=${reset}
          >
            Cancel
          </button>
        </form>
        ${error && html`<p class="modal__error">${error}</p>`}
      </li>
    `;
  }

  return html`
    <li class="profiles-row">
      <span class="profiles-row__name">
        ${profile.name}
        ${profile.is_default && html`<span class="badge">default</span>`}
      </span>
      <span class="profiles-row__count mono"
        >${profile.mod_count} mod${profile.mod_count === 1 ? "" : "s"}</span
      >
      <span class="profiles-row__actions">
        ${
          !profile.is_default &&
          html`<button
            ...${describe("Makes this the game's default profile, the one lmm acts on when none is named (lmm profile switch).")}
            type="button"
            class="button button--small"
            disabled=${busy}
            onClick=${makeDefault}
          >
            Set default
          </button>`
        }
        <a
          class="button button--small"
          href=${profileExportURL(profile.name, context)}
          download=${`${profile.name}.lmmc`}
          onClick=${exportCollection}
        >
          Export
        </a>
        <button
          ...${describe("Exports this profile as a collection with your own mod files bundled in (lmm profile export --bundle).")}
          type="button"
          class="button button--small"
          data-action="export-bundle"
          data-profile=${profile.name}
          disabled=${busy}
          onClick=${() => setMode("bundling")}
        >
          Export with my files…
        </button>
        <button
          ...${describe("Gives this profile a new name (lmm profile rename).")}
          type="button"
          class="button button--small"
          disabled=${busy}
          onClick=${() => setMode("renaming")}
        >
          Rename
        </button>
        <button
          ...${describe("Copies this profile, its mods and their settings, under a new name (lmm profile duplicate).")}
          type="button"
          class="button button--small"
          data-action="duplicate-profile"
          data-profile=${profile.name}
          disabled=${busy}
          onClick=${startDuplicate}
        >
          Duplicate
        </button>
        ${
          profile.collection_origin &&
          html`<button
            type="button"
            class="button button--small"
            data-action="update-collection"
            data-profile=${profile.name}
            ...${describe("Fetches the collection's newer revision and updates this profile to it (lmm profile sync --collection).")}
            disabled=${busy}
            onClick=${updateCollection}
          >
            Update collection…
          </button>`
        }
        ${
          // Issue 660: a collection profile with items left to finish.
          todoCount > 0 &&
          html`<button
            ...${describe("Lists the collection's items lmm could not install on its own, and lets you resolve each one (lmm profile finish).")}
            type="button"
            class="button button--small"
            data-action="finish-collection"
            data-profile=${profile.name}
            disabled=${busy}
            onClick=${() =>
              actions.openFinishCollection({
                game: context.game,
                profile: profile.name,
              })}
          >
            ${`Finish collection (${todoCount})…`}
          </button>`
        }
        ${
          // Issue 608: a profile imported from a source's collection can
          // have mods pending a manual download; the files install here.
          profile.collection &&
          html`<button
            ...${describe("Installs this collection profile's pending mods from archives you downloaded yourself (lmm profile fill).")}
            type="button"
            class="button button--small"
            data-action="fill-profile"
            data-profile=${profile.name}
            aria-expanded=${filling ? "true" : "false"}
            disabled=${busy}
            onClick=${() => setFilling(!filling)}
          >
            Fill from downloads…
          </button>`
        }
        <button
          type="button"
          class="button button--small"
          data-action="sync-profile"
          data-profile=${profile.name}
          ...${describe(SYNC_DESCRIPTION)}
          disabled=${busy}
          onClick=${syncProfile}
        >
          ${`${SYNC_LABEL}…`}
        </button>
        <button
          type="button"
          class="button button--small button--danger"
          data-action="purge-profile"
          data-profile=${profile.name}
          ...${describe(
            active
              ? "Takes this profile's mods out of the game folder; they stay installed (lmm purge)."
              : "Removes only the files this profile deployed that nothing else uses (lmm purge).",
          )}
          disabled=${busy}
          onClick=${purgeProfile}
        >
          ${active ? "Purge…" : "Clean up…"}
        </button>
        ${
          !active &&
          html`<button
            ...${describe("Asks before deleting this profile (lmm profile delete).")}
            type="button"
            class="button button--small button--danger"
            data-action="delete-profile"
            data-profile=${profile.name}
            disabled=${busy}
            onClick=${() => setMode("deleting")}
          >
            Delete
          </button>`
        }
      </span>
      ${
        filling &&
        html`<${FillDropZone}
          profile=${profile.name}
          game=${context.game}
          actions=${actions}
        />`
      }
      ${
        active &&
        html`<p
          class="profiles-row__note empty-state__hint"
          data-testid="active-profile-note"
        >
          The active profile can't be deleted: its mods are the ones in the game
          directory. Switch to another profile first.
        </p>`
      }
      ${error && html`<p class="modal__error">${error}</p>`}
    </li>
  `;
}

/** CreateProfileForm is the modal's own "new profile" row. */
function CreateProfileForm({ context, afterMutation }) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  async function submit(e) {
    e.preventDefault();
    if (!name.trim()) return;
    setBusy(true);
    setError(null);
    try {
      await createProfile(name.trim(), context);
      await afterMutation();
      setName("");
    } catch (err) {
      setError(err?.message ?? String(err));
    } finally {
      setBusy(false);
    }
  }

  return html`
    <form class="form-section profiles-create" onSubmit=${submit}>
      <h3 class="form-section__heading">Create a profile</h3>
      <div class="form-row">
        <input
          type="text"
          placeholder="Profile name"
          aria-label="New profile name"
          value=${name}
          disabled=${busy}
          onInput=${(e) => setName(e.currentTarget.value)}
        />
        <button
          ...${describe("Creates an empty profile under the name typed here (lmm profile create).")}
          type="submit"
          class="button button--primary"
          disabled=${busy || !name.trim()}
        >
          ${busy ? "Creating…" : "Create"}
        </button>
      </div>
      ${error && html`<p class="modal__error">${error}</p>`}
    </form>
  `;
}

/** BundleExportRow is the row's "Export with my files…" form (issue 623):
 * `lmm profile export -o <file>.lmmc --bundle <mod>`. It lists the profile's
 * mods whose files the container can carry as the author's own - each mod
 * imported from a file, with a box - and those a collection already
 * bundled, which every export carries. The server refuses anything else (a
 * mod from a source), and the same limits as the CLI's hold; the export is
 * checked (with the identity record, without building it) before the
 * browser downloads it, so a refusal shows here. */
function BundleExportRow({ profile, context, close }) {
  const [candidates, setCandidates] = useState(null);
  const [chosen, setChosen] = useState([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  useEffect(() => {
    let live = true;
    getBundleCandidates(profile.name, context)
      .then((rows) => live && setCandidates(rows ?? []))
      .catch((err) => live && setError(err?.message ?? String(err)));
    return () => {
      live = false;
    };
  }, [profile.name, context?.game]);

  const own = (candidates ?? []).filter((c) => !c.always);
  const carried = (candidates ?? []).filter((c) => c.always);
  const href = profileExportURL(profile.name, context, chosen);

  function toggle(id, on) {
    setChosen((prev) =>
      on ? [...prev, id].sort() : prev.filter((x) => x !== id),
    );
  }

  async function download(e) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      // Records the identity and checks the bundle in one request; the
      // download itself is then the export's only build.
      await recordProfileCollection(profile.name, context, chosen);
      window.location.assign(href);
    } catch (err) {
      setError(err?.message ?? String(err));
    } finally {
      setBusy(false);
    }
  }

  return html`
    <li class="profiles-row" data-testid="profile-bundle-row">
      <div class="form-section profiles-row__bundle">
        <p class="profiles-row__note">
          Export <span class="mono">${profile.name}</span> as a .lmmc that
          carries the files of the mods you tick as your own. Share only files
          you made or may share; a mod from a source is always a reference.
        </p>
        ${candidates === null && !error && html`<p class="plan__note">Loading…</p>`}
        ${
          candidates !== null &&
          own.length === 0 &&
          html`<p class="plan__note" data-testid="bundle-none">
            This profile has no mods of your own to bundle: import your files as
            a mod first (<span class="mono">lmm import</span>, or Import an
            archive).
          </p>`
        }
        ${own.map((c) => {
          const id = `${c.source_id}:${c.mod_id}`;
          return html`<label class="form-check" key=${id}>
            <input
              type="checkbox"
              data-testid="bundle-candidate"
              data-mod=${id}
              checked=${chosen.includes(id)}
              disabled=${busy}
              onChange=${(e) => toggle(id, e.currentTarget.checked)}
            />
            ${c.name || id}
          </label>`;
        })}
        ${
          carried.length > 0 &&
          html`<p class="plan__note" data-testid="bundle-carried">
            Always carried (bundled by a collection):
            ${" "}${carried.map((c) => c.name || c.mod_id).join(", ")}
          </p>`
        }
        <span class="form-actions">
          <a
            class="button button--primary button--small"
            data-action="export-bundle-download"
            href=${href}
            download=${`${profile.name}.lmmc`}
            onClick=${download}
          >
            ${busy ? "Exporting…" : "Export"}
          </a>
          <button
            type="button"
            class="button button--small"
            disabled=${busy}
            onClick=${close}
          >
            Cancel
          </button>
        </span>
        ${error && html`<p class="modal__error">${error}</p>`}
      </div>
    </li>
  `;
}

/** ImportProfileForm is the whole import section: one form per source -
 * a file, a URL, a Steam Workshop collection and a NexusMods collection -
 * each laid out alike (issue 652): its heading, its own full-width fields
 * (a profile name of its own among them), its button, then its hint. The
 * "Import collection…" modal (importcollectionmodal.js, issue 650) renders
 * this same component, so the two doors cannot drift apart.
 *
 * A collection source is offered only when the game maps it
 * (state.status.source_ids, the selected game's own document): a Workshop
 * collection is no use for a game the Workshop does not serve, and the plan
 * would only refuse it. The file and the URL are always offered. A game
 * that maps neither gets one line saying where to map them. heading is the
 * section's own heading, or nothing where the modal's title already says
 * what it is for. */
export function ImportProfileForm({
  state,
  actions,
  close,
  heading = "Import a profile",
  prefill,
}) {
  const status = state?.status;
  const workshop = isSourceMapped(status?.source_ids, "steamworkshop");
  const nexus = isSourceMapped(status?.source_ids, "nexusmods");
  const { game, profile } = state?.route ?? {};
  const setupHref = game && profile ? setupPath(game, profile, "games") : "";

  return html`
    <div class="form-section profiles-import">
      ${heading && html`<h3 class="form-section__heading">${heading}</h3>`}
      <${ImportFileForm}
        actions=${actions}
        close=${close}
        prefill=${prefillFor(prefill, "upload_id")}
      />
      <${ImportURLForm}
        actions=${actions}
        close=${close}
        prefill=${prefillFor(prefill, "url")}
      />
      ${
        workshop &&
        html`<${ImportCollectionForm}
          actions=${actions}
          close=${close}
          prefill=${prefillFor(prefill, "workshop_collection")}
        />`
      }
      ${
        nexus &&
        html`<${ImportNexusCollectionForm}
          actions=${actions}
          close=${close}
          prefill=${prefillFor(prefill, "nexus_collection")}
        />`
      }
      ${
        status &&
        !workshop &&
        !nexus &&
        html`<p class="form-hint" data-testid="import-map-sources">
          To import a Steam Workshop or NexusMods collection, map that source to
          this game in${" "}
          ${
            setupHref
              ? html`<a
                  href=${setupHref}
                  onClick=${(e) => {
                    e.preventDefault();
                    close();
                    navigate(setupHref);
                  }}
                  >Setup › Games</a
                >`
              : "Setup › Games"
          }.
        </p>`
      }
    </div>
  `;
}

/** prefillFor is prefill (a failed import's plan options, issue 655) when
 * it was made through the form whose request names key, else nothing - so
 * only the form the import came from is filled back in. */
function prefillFor(prefill, key) {
  return prefill?.[key] ? prefill : undefined;
}

/** ImportFileForm uploads the picked file - an lmm collection (.lmmc, or
 * its YAML) or an older profile export - through POST /api/v1/uploads and
 * hands the upload to the confirm-plan framework as the profile-import
 * kind's request (kind_profile_import.go). Uploading, rather than posting
 * the file inside the plan request, is what lets the web UI import the
 * sizes the CLI does (issue 621: the plan body is capped at 1 MiB).
 *
 * The optional name is `lmm profile import --as`: a collection is
 * imported under it. An older profile export names its own profile, and
 * the plan refuses a name for one, saying so. The game is the one selected
 * here, as `--game` does; the plan warns when the collection names another
 * game.
 *
 * "Choose file…" is the shared FilePicker (filepicker.js): a real button
 * that opens a hidden file input (issues 652, 653). */
function ImportFileForm({ actions, close, prefill }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const [name, setName] = useState(prefill?.profile_name ?? "");

  async function onPick([file]) {
    setBusy(true);
    setError(null);
    try {
      const upload = await uploadArchive(file);
      // The plan consumes the upload; a FOMOD question the import raises
      // re-posts it, which uploads the same file again (issue 615).
      actions.rememberUploadFile(upload.upload_id, file);
      const options = { upload_id: upload.upload_id };
      if (name.trim()) options.profile_name = name.trim();
      close();
      await actions.openPlan({
        kind: "profile_import",
        origin: "profile-import",
        title: `Import ${file.name}`,
        confirmLabel: "Import",
        options,
      });
    } catch (err) {
      setError(err?.message ?? String(err));
    } finally {
      setBusy(false);
    }
  }

  return html`
    <form
      class="form-section profiles-import__section profiles-import__file"
      data-source="file"
      onSubmit=${(e) => e.preventDefault()}
    >
      <h4 class="form-section__heading">From a file</h4>
      <input
        type="text"
        aria-label="Name for the imported collection's profile"
        placeholder="Profile name (optional)"
        data-testid="import-profile-name"
        value=${name}
        onInput=${(e) => setName(e.currentTarget.value)}
      />
      <${FilePicker}
        label=${busy ? "Uploading…" : "Choose file…"}
        inputLabel="Collection or profile export to import"
        accept=".lmmc,.json,.yaml,.yml,application/json"
        variant="primary"
        testid="import-file-choose"
        disabled=${busy}
        onFiles=${onPick}
      />
      ${error && html`<p class="modal__error">${error}</p>`}
      ${
        prefill?.file_name &&
        html`<p class="form-hint" data-testid="import-file-last">
          The failed import was ${prefill.file_name}: choose it again to retry.
        </p>`
      }
      <p class="form-hint">
        An lmm collection (.lmmc), or a profile export (.yaml or .json), which
        keeps its own name.
      </p>
    </form>
  `;
}

/** ImportURLForm imports an lmm collection (or an older profile export)
 * from an https address (issue 622): `lmm profile import https://…`. The
 * server fetches it - https only, size-capped - and plans it as a file's
 * import, into the game selected here, except that its hooks are never
 * imported (the plan says so and offers no checkbox) and the address is
 * recorded as the profile's origin. Its own optional name is `--as`, as it
 * is for a file. */
export function ImportURLForm({ actions, close, prefill }) {
  const [url, setURL] = useState(prefill?.url ?? "");
  const [name, setName] = useState(prefill?.profile_name ?? "");
  const trimmed = url.trim();
  const plain = /^http:\/\//i.test(trimmed);

  async function submit(e) {
    e.preventDefault();
    if (!trimmed || plain) return;
    close();
    await actions.openPlan({
      kind: "profile_import",
      origin: "profile-import-url",
      title: "Import a collection from a URL",
      confirmLabel: "Import",
      options: {
        url: trimmed,
        ...(name.trim() ? { profile_name: name.trim() } : {}),
      },
    });
  }

  return html`
    <form
      class="form-section profiles-import__section profiles-import__url"
      data-source="url"
      onSubmit=${submit}
    >
      <h4 class="form-section__heading">From a URL</h4>
      <input
        type="url"
        aria-label="Collection URL (https)"
        placeholder="https://… (.lmmc or .yaml)"
        data-testid="import-url"
        aria-invalid=${plain ? "true" : undefined}
        aria-describedby=${plain ? "import-url-error" : undefined}
        value=${url}
        onInput=${(e) => setURL(e.currentTarget.value)}
      />
      <input
        type="text"
        aria-label="Name for the profile imported from the URL"
        placeholder="Profile name (optional)"
        data-testid="import-url-profile-name"
        value=${name}
        onInput=${(e) => setName(e.currentTarget.value)}
      />
      <button
        ...${describe("Imports the collection or profile at this https address as a new profile (lmm profile import <url>).")}
        type="submit"
        class="button button--primary"
        data-testid="import-url-submit"
        disabled=${!trimmed || plain}
      >
        Import from URL
      </button>
      ${
        plain &&
        html`<p
          class="form-error"
          id="import-url-error"
          data-testid="import-url-error"
        >
          lmm fetches a collection over https only.
        </p>`
      }
      <p class="form-hint">
        A link to the file itself: a .lmmc, or its YAML. Hooks are never
        imported from a URL.
      </p>
    </form>
  `;
}

/** ImportCollectionForm is the profiles modal's SECOND import input (issue
 * 269 W2): a Steam Workshop collection, by id or by the URL of its page.
 *
 * It is an import rather than a search facet because a collection IS a mod
 * list, which is what a profile is - surfacing it among search hits would
 * produce a row nobody can install as a unit. The reference is forwarded to
 * the server verbatim: the SOURCE decides what it recognises, and a second
 * parser here could only disagree with it.
 *
 * It needs no API key. Resolving a collection is one of Valve's keyless
 * endpoints, so this works for a user who has never run `lmm auth login
 * steamworkshop` - which the hint says, because the field sitting under a
 * Setup page full of key prompts otherwise implies the opposite. */
export function ImportCollectionForm({ actions, close, prefill }) {
  const [ref, setRef] = useState(prefill?.workshop_collection ?? "");
  const [name, setName] = useState(prefill?.profile_name ?? "");

  async function submit(e) {
    e.preventDefault();
    const collection = ref.trim();
    if (!collection) return;
    close();
    await actions.openPlan({
      kind: "profile_import",
      origin: "profile-import-collection",
      title: "Import Steam Workshop collection",
      confirmLabel: "Import",
      options: {
        workshop_collection: collection,
        ...(name.trim() ? { profile_name: name.trim() } : {}),
      },
    });
  }

  return html`
    <form
      class="form-section profiles-import__section profiles-import__collection"
      data-source="steamworkshop"
      onSubmit=${submit}
    >
      <h4 class="form-section__heading">Steam Workshop collection</h4>
      <input
        type="text"
        aria-label="Steam Workshop collection id or URL"
        placeholder="Collection id or URL"
        data-testid="collection-ref"
        value=${ref}
        onInput=${(e) => setRef(e.currentTarget.value)}
      />
      <input
        type="text"
        aria-label="Name for the imported Steam Workshop collection's profile"
        placeholder="Profile name (optional)"
        data-testid="collection-profile-name"
        value=${name}
        onInput=${(e) => setName(e.currentTarget.value)}
      />
      <button
        ...${describe("Imports this Steam Workshop collection as a new profile (lmm profile import --workshop-collection).")}
        type="submit"
        class="button button--primary"
        data-testid="collection-import"
        disabled=${!ref.trim()}
      >
        Import collection
      </button>
      <p class="form-hint">
        No API key needed. The profile records the collection's list: items you
        are already subscribed to are marked as such, and the rest are listed
        with what to do about them.
      </p>
    </form>
  `;
}

/** ImportNexusCollectionForm is the profiles modal's NexusMods collection
 * input (issue 607): `lmm profile import --nexus-collection <ref>`. The
 * reference - a slug, slug@revision, or the collection page's URL - is
 * forwarded verbatim; the source decides what it recognises. The plan it
 * opens lists every item, with a toggle on each optional one (they are left
 * out by default, as `--with-optional` leaves them out). */
export function ImportNexusCollectionForm({ actions, close, prefill }) {
  const [ref, setRef] = useState(prefill?.nexus_collection ?? "");
  const [name, setName] = useState(prefill?.profile_name ?? "");

  async function submit(e) {
    e.preventDefault();
    const collection = ref.trim();
    if (!collection) return;
    close();
    await actions.openPlan({
      kind: "profile_import",
      origin: "profile-import-nexus-collection",
      title: "Import NexusMods collection",
      confirmLabel: "Import",
      options: {
        nexus_collection: collection,
        ...(name.trim() ? { profile_name: name.trim() } : {}),
      },
    });
  }

  return html`
    <form
      class="form-section profiles-import__section profiles-import__nexus"
      data-source="nexusmods"
      onSubmit=${submit}
    >
      <h4 class="form-section__heading">NexusMods collection</h4>
      <input
        type="text"
        aria-label="NexusMods collection slug or URL"
        placeholder="Collection slug, slug@revision, or URL"
        data-testid="nexus-collection-ref"
        value=${ref}
        onInput=${(e) => setRef(e.currentTarget.value)}
      />
      <input
        type="text"
        aria-label="Name for the imported NexusMods collection's profile"
        placeholder="Profile name (optional)"
        data-testid="nexus-collection-profile-name"
        value=${name}
        onInput=${(e) => setName(e.currentTarget.value)}
      />
      <button
        ...${describe("Imports this NexusMods collection as a new profile (lmm profile import --nexus-collection).")}
        type="submit"
        class="button button--primary"
        data-testid="nexus-collection-import"
        disabled=${!ref.trim()}
      >
        Import collection
      </button>
      <p class="form-hint">
        Needs a NexusMods API key; a free account can read any collection.
        NexusMods serves downloads to Premium accounts only, so on a free
        account every mod is listed with its page, for you to download by hand.
      </p>
    </form>
  `;
}
