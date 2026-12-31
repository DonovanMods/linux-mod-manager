// modpanel.js - the ?mod= slide-over, the default drill-in
// (docs/plans/2026-08-31-serve-spa-design.md §Slide-over): name, author,
// installed -> available version, editable lock + update-policy controls,
// summary prose, key actions (update/enable/disable/uninstall), this mod's
// own findings/conflicts, a changelog preview, and "More info ->" onto the
// full mod page. Esc / outside click closes; <-/-> step through the
// current (filtered/sorted) list Library is showing.
//
// Everything above the changelog preview renders from documents Mission
// Control ALREADY fetched (rows/health/conflicts - all passed down from
// missioncontrol.js) - zero extra requests, preserving Unit 2's own "opening
// the slide-over must not rehydrate" guarantee. The changelog is the one
// exception: it is not persisted anywhere (core.ModDetail's own doc
// comment - a live source.ChangelogProvider read every time), so this is
// the one section that fetches, lazily, once the panel is open.

import { deployedKey, deployedPath } from "../deploypath.js";
import { html, useEffect, useMemo, useRef, useState } from "../render.js";
import { describe } from "../describe.js";
import { trapFocus } from "../focustrap.js";
import { exitMillis } from "../motion.js";
import { navigate } from "../router.js";
import { getModDetail, getCategories, ApiError } from "../api.js";
import { takePanelFocus } from "../panelfocus.js";
import { useSourceName } from "../sourcenames.js";
import { findingLabel } from "../verify.js";
import { conflictRole } from "../conflicts.js";
import { healthLabel, managedLabel } from "../modrows.js";
import { pendingToggleLabel, toggleRequestFor } from "../toggleack.js";
import { displayVersion } from "../version.js";
import { authorTitle, displayAuthor } from "../author.js";
import { InlineJob } from "./jobprogress.js";
import { copyTargets, openCopyToProfile } from "./plan_mod_copy.js";
import { openReinstall } from "./plan_mod_reinstall.js";
import { openRestoreSetAside } from "./plan_mod_restore_set_aside.js";
import { managedAgainToast } from "./managedelsewheremodal.js";
import { ModPageLink } from "./modpagelink.js";
import {
  MANUAL_DOWNLOAD_NOTE,
  ManualDownloadNote,
  UpdateFromFileButton,
} from "./updatefromfile.js";
import { Arrow } from "./arrow.js";

/** modUrl builds the ?mod= URL for row, on the given base path - the same
 * annotation library.js#openRow writes, reused here for </-> stepping. */
function modUrl(basePath, row) {
  const url = new URL(basePath, window.location.origin);
  url.searchParams.set("mod", `${row.source_id}/${row.id}`);
  return url.pathname + url.search;
}

/** findingsFor returns modID's own VerifyFinding rows, excluding "ok".
 * Shared with the full mod page since I-5 (epic live review). */
export function findingsFor(health, modID) {
  return (health?.result?.findings ?? []).filter(
    (f) => f.mod_id === modID && f.status !== "ok",
  );
}

/** findingsHeading is the Findings section's heading for count findings:
 * while health is deferred behind a running job (issue 588) they are the
 * last check's, not this moment's, and the heading says so. Shared with the
 * full mod page. */
export function findingsHeading(health, count) {
  return health?.result?.deferred
    ? `Last check: findings (${count})`
    : `Findings (${count})`;
}

/** conflictsFor returns the ProfileConflict rows that name row's key, either
 * as the current owner or as one of the other providers. Shared with the
 * full mod page since I-5 (epic live review). */
export function conflictsFor(conflicts, key) {
  return (conflicts?.conflicts ?? []).filter(
    (c) => c.owner.key === key || c.also_in.some((m) => m.key === key),
  );
}

export function ModPanel({
  modKey,
  contextPath,
  rows,
  visible,
  catalogRows,
  route,
  state,
  actions,
}) {
  const [sourceID, modID] = (modKey ?? "").split("/", 2);
  const row = useMemo(
    () => (rows ?? []).find((r) => r.source_id === sourceID && r.id === modID),
    [rows, sourceID, modID],
  );
  // catalogMod (issue 331) is the omnibar fan-out's own answer for the SAME
  // key, checked only when the mod isn't installed (row is undefined): a
  // search result opens this same slide-over (design doc §Search: "slide-
  // over on click for source results too"), just with nothing installed to
  // show - name/version/author/summary plus Install, not the full
  // lock/policy/findings/changelog surface an installed row gets.
  const catalogMod = useMemo(
    () =>
      row
        ? null
        : (catalogRows ?? []).find(
            (m) => m.source_id === sourceID && m.id === modID,
          ),
    [row, catalogRows, sourceID, modID],
  );

  const index = useMemo(
    () =>
      (visible ?? []).findIndex(
        (r) => r.source_id === sourceID && r.id === modID,
      ),
    [visible, sourceID, modID],
  );
  const prevRow = index > 0 ? visible[index - 1] : null;
  const nextRow =
    index >= 0 && index < (visible?.length ?? 0) - 1
      ? visible[index + 1]
      : null;

  // The exit animation (issue 334, owner demo 1: "mild UI animations for the
  // slide-over"). Preact would unmount this whole subtree the instant the
  // route lost its ?mod=, so there would be nothing left on screen to
  // animate - the panel would simply vanish. Holding the ROUTE CHANGE back
  // for one --motion-base, with a class on the scrim that plays the closing
  // keyframes, is what gives the exit somewhere to happen.
  //
  // Every one of this panel's four exits (Escape, the scrim, the ✕, the
  // ←/→ that leave it) runs through close(), so one deferral covers them
  // all. `closing` also latches: a second Escape during the animation must
  // not queue a second navigate.
  const [closing, setClosing] = useState(false);

  function close() {
    if (closing) return;
    if (exitMillis() === 0) {
      navigate(contextPath);
      return;
    }
    setClosing(true);
    setTimeout(() => navigate(contextPath), exitMillis());
  }

  const panelRef = useRef(null);
  const closeRef = useRef(close);
  closeRef.current = close;
  const stepRef = useRef({ prevRow, nextRow });
  stepRef.current = { prevRow, nextRow };

  // Esc closes, </-> step through `visible` - a single document-level
  // keydown listener (refs, not the raw values, so this effect never has
  // to re-attach on every render). Outside click is handled separately,
  // below, as a plain onClick on the scrim: matching Modal's own pattern
  // (components/modal.js) exactly, which is also what makes it reliable
  // under chromedp - a document-level "pointerdown" listener (this file's
  // first cut) never observed chromedp's synthetic
  // Input.dispatchMouseEvent clicks at all, which in headless Chrome does
  // not synthesize a pointerdown the way a real click does.
  useEffect(() => {
    function handleKeyDown(e) {
      if (e.key === "Escape") {
        closeRef.current();
        return;
      }
      // Arrow keys are ignored while the focus is inside a form control
      // (the lock/policy selects below) - otherwise pressing Left/Right to
      // move a cursor in a text field, or to open a <select>, would
      // instead navigate the whole panel away from under the user.
      const tag = document.activeElement?.tagName;
      if (tag === "SELECT" || tag === "INPUT" || tag === "TEXTAREA") return;
      if (e.key === "ArrowLeft" && stepRef.current.prevRow) {
        navigate(modUrl(contextPath, stepRef.current.prevRow));
      } else if (e.key === "ArrowRight" && stepRef.current.nextRow) {
        navigate(modUrl(contextPath, stepRef.current.nextRow));
      }
    }
    document.addEventListener("keydown", handleKeyDown);
    // Focus the panel on open, matching Modal's own reasoning: without it,
    // keyboard focus stays on the row button that opened this panel - now
    // behind (or beside) it - and Tab starts walking the page underneath.
    // Also confirmed to matter for chromedp's own synthetic key dispatch:
    // Input.dispatchKeyEvent with nothing in the page focused does not
    // reliably reach a bare document-level listener the way a real
    // keypress does once something holds focus.
    //
    // issue 592: unless the row menu's "Set category…" opened it, which asks
    // for the category field instead (panelfocus.js) - the panel is still
    // the fallback when the row has not arrived to draw one.
    const target =
      takePanelFocus(modKey) === "category"
        ? panelRef.current?.querySelector('[data-testid="category-input"]')
        : null;
    (target ?? panelRef.current)?.focus();
    // Keyboard containment, matching the modal's (issue 334's a11y pass):
    // this panel has a scrim over the page too, and nothing but this told
    // the Tab key so.
    const releaseTrap = trapFocus(() => panelRef.current);
    return () => {
      releaseTrap();
      document.removeEventListener("keydown", handleKeyDown);
    };
  }, [contextPath]);

  /** closeOnScrim closes only when the click landed on the scrim ITSELF,
   * not a bubbled click from inside the panel - Modal's own
   * e.target === e.currentTarget check. */
  function closeOnScrim(e) {
    if (e.target === e.currentTarget) close();
  }

  // The changelog preview's own lazy fetch - see this file's header
  // comment for why it, alone, cannot render from what Mission Control
  // already has on hand.
  const [changelog, setChangelog] = useState({
    status: "loading",
    text: "",
    error: "",
  });
  // issue 689: the same detail says whether a reset installation's set-aside
  // files are kept for this mod - installed or not, so a search result
  // can offer them back.
  const [hasSetAside, setHasSetAside] = useState(false);
  useEffect(() => {
    if (!sourceID || !modID) return;
    let cancelled = false;
    setChangelog({ status: "loading", text: "", error: "" });
    setHasSetAside(false);
    getModDetail(sourceID, modID, { game: route.game, profile: route.profile })
      .then((detail) => {
        if (cancelled) return;
        setChangelog({
          status: "ready",
          text: detail.changelog ?? "",
          error: "",
        });
        setHasSetAside(Boolean(detail.has_set_aside));
      })
      .catch((err) => {
        if (cancelled) return;
        setChangelog({
          status: "error",
          text: "",
          error: err instanceof ApiError ? err.message : String(err),
        });
      });
    return () => {
      cancelled = true;
    };
  }, [sourceID, modID, route.game, route.profile]);

  if (!row && catalogMod) {
    const origin = `install:${catalogMod.source_id}/${catalogMod.id}`;
    return html`
      <div
        class="slide-over ${closing ? "slide-over--closing" : ""}"
        role="dialog"
        aria-modal="true"
        aria-label="${catalogMod.name} details"
        onClick=${closeOnScrim}
      >
        <div class="slide-over__panel" ref=${panelRef} tabindex="-1">
          <button
            type="button"
            class="button button--quiet button--icon slide-over__close"
            onClick=${close}
            aria-label="Close"
          >
            ×
          </button>
          <h2 class="section-header">${catalogMod.name}</h2>
          <p class="slide-over__meta">
            ${
              displayAuthor(catalogMod)
                ? html`by${" "}<span title=${authorTitle(catalogMod)}
                      >${displayAuthor(catalogMod)}</span
                    >${" "}·${" "}`
                : ""
            }
            <span class="mono">${catalogMod.version}</span> ·
            <span class="badge">${catalogMod.source_id}</span>
          </p>
          <p class="slide-over__page">
            <${ModPageLink}
              url=${catalogMod.source_url}
              sourceID=${catalogMod.source_id}
              modName=${catalogMod.name}
            />
          </p>
          ${
            catalogMod.summary &&
            html`<p class="slide-over__summary">${catalogMod.summary}</p>`
          }
          <div class="slide-over__actions">
            ${
              catalogMod.installed
                ? html`<span class="badge badge--good">Installed</span>`
                : html`<${InlineJob}
                    origin=${origin}
                    state=${state}
                    actions=${actions}
                  >
                    <button
                      ...${describe("Shows a plan to download and install this mod into this profile, then installs it on Confirm (lmm install).")}
                      type="button"
                      class="button button--primary"
                      onClick=${() =>
                        actions.openPlan({
                          kind: "install",
                          origin,
                          title: `Install ${catalogMod.name}`,
                          confirmLabel: "Install",
                          options: {
                            source_id: catalogMod.source_id,
                            mod_id: catalogMod.id,
                          },
                        })}
                    >
                      Install
                    </button>
                  <//>`
            }
            ${
              // issue 689: a reset installation's set-aside outlives the mod.
              hasSetAside &&
              html`<button
                type="button"
                class="button"
                data-action="restore-set-aside"
                ...${describe("Shows the files lmm set aside for this mod - when its installation was reset, or when lmm deleted a cached copy you had edited - then moves them back on Confirm; nothing is ever overwritten (lmm mod restore-set-aside).")}
                onClick=${() =>
                  openRestoreSetAside({
                    actions,
                    mod: {
                      source_id: catalogMod.source_id,
                      id: catalogMod.id,
                      name: catalogMod.name || catalogMod.id,
                    },
                    origin: `restore_set_aside:${catalogMod.source_id}/${catalogMod.id}`,
                    openerSelector:
                      '.slide-over [data-action="restore-set-aside"]',
                  })}
              >
                Restore set-aside files…
              </button>`
            }
          </div>
          <section
            class="slide-over__section"
            data-changelog-status=${changelog.status}
          >
            <h3 class="plan__heading">Changelog</h3>
            ${
              changelog.status === "loading"
                ? html`<p class="empty-state__hint">Loading changelog…</p>`
                : changelog.status === "error"
                  ? html`<p class="empty-state__hint">
                      Couldn't load the changelog: ${changelog.error}
                    </p>`
                  : changelog.text
                    ? html`<p class="slide-over__changelog">
                        ${changelogPreview(changelog.text)}
                      </p>`
                    : html`<p class="empty-state__hint">
                        No changelog available.
                      </p>`
            }
          </section>
        </div>
      </div>
    `;
  }

  if (!row) {
    return html`
      <div
        class="slide-over ${closing ? "slide-over--closing" : ""}"
        role="dialog"
        aria-modal="true"
        aria-label="Mod details"
        onClick=${closeOnScrim}
      >
        <div class="slide-over__panel" ref=${panelRef} tabindex="-1">
          <button
            type="button"
            class="button button--quiet button--icon slide-over__close"
            onClick=${close}
            aria-label="Close"
          >
            ×
          </button>
          <h2 class="section-header">Mod details</h2>
          <p class="empty-state__hint">
            <span class="mono">${sourceID} / ${modID}</span> is not in this
            profile's library.
          </p>
        </div>
      </div>
    `;
  }

  const findings = findingsFor(state.health, row.id);
  const conflicts = conflictsFor(state.conflicts, row.key);
  const origin = (action) => `mod:${row.source_id}/${row.id}:${action}`;
  // issue 432: what this mod's toggle was asked for and has not got yet -
  // the same ledger entry the library row reads (toggleack.js), so this
  // panel acknowledges a click in the frame it was made in, and shows a
  // request the batch bar made too. Looked up by the mod on screen: the
  // ledger, not this panel, remembers a request across ←/→.
  const toggleRequested = toggleRequestFor(state, row.key);

  return html`
    <div
      class="slide-over ${closing ? "slide-over--closing" : ""}"
      role="dialog"
      aria-modal="true"
      aria-label="${row.name} details"
      onClick=${closeOnScrim}
    >
      <div class="slide-over__panel" ref=${panelRef} tabindex="-1">
        <div class="slide-over__nav">
          <button
            type="button"
            class="button button--quiet button--icon slide-over__step"
            disabled=${!prevRow}
            aria-label="Previous mod"
            onClick=${() => prevRow && navigate(modUrl(contextPath, prevRow))}
          >
            <${Arrow} dir="left" />
          </button>
          <button
            type="button"
            class="button button--quiet button--icon slide-over__step"
            disabled=${!nextRow}
            aria-label="Next mod"
            onClick=${() => nextRow && navigate(modUrl(contextPath, nextRow))}
          >
            <${Arrow} dir="right" />
          </button>
          <button
            type="button"
            class="button button--quiet button--icon slide-over__close"
            onClick=${close}
            aria-label="Close"
          >
            ×
          </button>
        </div>

        <h2 class="section-header">${row.name}</h2>
        <p class="slide-over__meta">
          ${
            displayAuthor(row)
              ? html`by${" "}<span title=${authorTitle(row)}
                    >${displayAuthor(row)}</span
                  >${" "}·${" "}`
              : ""
          }
          <span class="mono"
            >${
              // version.js#displayVersion, issue 269's version DISPLAY rule:
              // an external row's `version` IS Steam's 19-digit content id,
              // so this shows the item's revision date instead. The manifest
              // still appears on this screen exactly once, labelled, in
              // ManagedBySteam's "Steam content id" line below.
              displayVersion(row)
            }${row.hasUpdate && html` → ${row.updateTarget}`}</span
          >
        </p>

        <p class="slide-over__page">
          <${ModPageLink}
            url=${row.source_url}
            sourceID=${row.source_id}
            modName=${row.name}
          />
        </p>

        ${
          row.external &&
          (row.managed_elsewhere
            ? html`<${ManagedByProgram} row=${row} actions=${actions} />`
            : html`<${ManagedBySteam} row=${row} />`)
        }
        ${row.isManual && html`<${ManualDownloadNote} />`}
        ${
          // issue 418: this mod's health, in every state rather than only
          // the bad one. The Findings section below renders when there ARE
          // findings; until this line there was no way to tell a mod that
          // had been checked and was fine from one nothing had looked at -
          // both rendered as the absence of a section. Built as ONE string,
          // since htm collapses the whitespace between adjacent
          // interpolations (modrows.js#lockedNote documents the trap).
          html`<p
            class="slide-over__health"
            data-testid="mod-health"
            data-health=${row.healthState}
          >
            ${`Health: ${healthLabel(row)}`}
          </p>`
        }

        <${ModSettingsControls}
          row=${row}
          actions=${actions}
          panelRef=${panelRef}
        />
        <${CategoryControl} row=${row} route=${route} actions=${actions} />

        ${
          row.summary && html`<p class="slide-over__summary">${row.summary}</p>`
        }

        <div class="slide-over__actions">
          ${
            row.hasUpdate &&
            !row.external &&
            html`<${InlineJob}
              origin=${origin("update")}
              state=${state}
              actions=${actions}
            >
              <button
                type="button"
                class="button button--primary"
                disabled=${row.isManual}
                ...${describe(
                  // Issue 543: a MANUAL-ONLY mod's update is "Update from
                  // file…" below - this one would only be skipped. Disabled,
                  // not removed: the readout of the update that just learned
                  // it (the failed download's way out) lives in this slot.
                  row.isManual
                    ? MANUAL_DOWNLOAD_NOTE
                    : "Shows a plan to update this mod to its newest version, then updates it on Confirm (lmm update <mod>).",
                )}
                onClick=${() =>
                  actions.openPlan({
                    kind: "updates",
                    origin: origin("update"),
                    title: `Update ${row.name}`,
                    confirmLabel: "Update",
                    options: { mods: [`${row.source_id}:${row.id}`] },
                  })}
              >
                Update
              </button>
            <//>`
          }
          ${
            !row.external &&
            html`<${InlineJob}
              origin=${origin("toggle")}
              state=${state}
              actions=${actions}
            >
              <button
                ...${describe(row.enabled ? "Disables this mod and takes its files out of the game, keeping it installed (lmm mod disable)." : "Enables this mod and deploys its files (lmm mod enable).")}
                type="button"
                class="button"
                data-action="toggle"
                disabled=${toggleRequested !== undefined}
                aria-busy=${toggleRequested !== undefined ? "true" : null}
                onClick=${() => actions.startToggle(row)}
              >
                ${
                  toggleRequested === undefined
                    ? row.enabled
                      ? "Disable"
                      : "Enable"
                    : pendingToggleLabel(toggleRequested.want)
                }
              </button>
            <//>`
          }
          ${
            // issue 530: the update a source would not download, from the
            // archive the user fetched by hand.
            !row.external &&
            html`<${InlineJob}
              origin=${origin("update_from_file")}
              state=${state}
              actions=${actions}
            >
              <${UpdateFromFileButton}
                mod=${{ source_id: row.source_id, id: row.id, name: row.name }}
                origin=${origin("update_from_file")}
                actions=${actions}
                locked=${row.locked}
              />
            <//>`
          }
          ${
            // issue 689: the library row menu's "Reinstall…" and "Reset
            // installation…", here too - the same plans, the same origin, the
            // same rows refused.
            !row.external &&
            !row.managed_elsewhere &&
            row.enabled &&
            html`<${InlineJob}
              origin=${origin("reinstall")}
              state=${state}
              actions=${actions}
            >
              <button
                ...${describe("Shows a plan to install this mod's version again from lmm's cache, then does it on Confirm (lmm mod reinstall).")}
                type="button"
                class="button"
                data-action="reinstall"
                onClick=${() =>
                  openReinstall({
                    actions,
                    mod: row,
                    origin: origin("reinstall"),
                  })}
              >
                Reinstall…
              </button>
              <button
                ...${describe("Shows a plan to reset this mod's installation (what mod authors call a fresh install): its old files removed, the files it made set aside, its installer asked again - then does it on Confirm (lmm mod reinstall --reset).")}
                type="button"
                class="button"
                data-action="reset-install"
                onClick=${() =>
                  openReinstall({
                    actions,
                    mod: row,
                    reset: true,
                    origin: origin("reinstall"),
                  })}
              >
                Reset installation…
              </button>
            <//>`
          }
          ${
            // issue 437: the library row menu's "Copy to profile…", here
            // too - the same plan, the same origin, so either surface shows
            // the job.
            !row.external &&
            copyTargets(state.status, route.profile).length > 0 &&
            html`<${InlineJob}
              origin=${origin("copy")}
              state=${state}
              actions=${actions}
            >
              <button
                ...${describe("Shows a plan to add this mod, at its installed version, to another profile of this game (lmm mod copy).")}
                type="button"
                class="button"
                data-action="copy-to-profile"
                onClick=${() =>
                  openCopyToProfile({
                    actions,
                    status: state.status,
                    from: route.profile,
                    mod: row,
                    origin: origin("copy"),
                  })}
              >
                Copy to profile…
              </button>
            <//>`
          }
          <${InlineJob}
            origin=${origin("uninstall")}
            state=${state}
            actions=${actions}
          >
            <button
              ...${describe(row.external ? "Shows a plan to stop tracking this item - its files stay where Steam or the other program keeps them - then does it on Confirm (lmm uninstall)." : "Shows a plan to remove this mod's files from the game and this profile, then does it on Confirm (lmm uninstall).")}
              type="button"
              class="button button--danger"
              onClick=${() =>
                actions.openPlan({
                  kind: "uninstall",
                  origin: origin("uninstall"),
                  title: row.external
                    ? `Stop tracking ${row.name}`
                    : `Uninstall ${row.name}`,
                  confirmLabel: row.external ? "Stop tracking" : "Uninstall",
                  options: { source_id: row.source_id, mod_id: row.id },
                })}
            >
              ${row.external ? "Stop tracking" : "Uninstall"}
            </button>
          <//>
        </div>

        ${
          findings.length > 0 &&
          html`
            <section
              class="slide-over__section"
              data-testid="mod-findings"
              data-deferred=${state.health?.result?.deferred ? "true" : undefined}
            >
              <h3 class="plan__heading">
                ${findingsHeading(state.health, findings.length)}
              </h3>
              <ul class="plan__paths">
                ${
                  // M1, unit 8 gate review: this printed the raw status slug
                  // ("version_mismatch", "no_checksum") while the Health card
                  // two inches to its left rendered the same finding as
                  // prose. findingLabel is the shared answer verify.js's own
                  // doc comment says exists "so the two surfaces can never
                  // drift" - the slide-over is the third surface that never
                  // adopted it.
                  findings.map(
                    (f) =>
                      html`<li key=${f.file_id ?? f.status}>
                        ${findingLabel(f)}
                      </li>`,
                  )
                }
              </ul>
            </section>
          `
        }
        ${
          conflicts.length > 0 &&
          html`
            <section class="slide-over__section">
              <h3 class="plan__heading">Conflicts (${conflicts.length})</h3>
              <ul class="plan__paths">
                ${conflicts.map(
                  (c) =>
                    html`<li key=${deployedKey(c.path, c.root)} class="mono">
                      ${deployedPath(c.path, c.root)}
                      ${conflictRole(c, row.key)}
                    </li>`,
                )}
              </ul>
            </section>
          `
        }

        <section
          class="slide-over__section"
          data-changelog-status=${changelog.status}
        >
          <h3 class="plan__heading">Changelog</h3>
          ${
            changelog.status === "loading"
              ? html`<p class="empty-state__hint">Loading changelog…</p>`
              : changelog.status === "error"
                ? html`<p class="empty-state__hint">
                    Couldn't load the changelog: ${changelog.error}
                  </p>`
                : changelog.text
                  ? html`<p class="slide-over__changelog">
                      ${changelogPreview(changelog.text)}
                    </p>`
                  : html`<p class="empty-state__hint">
                      No changelog available.
                    </p>`
          }
        </section>

        <a
          class="slide-over__more"
          href="${contextPath}/mod/${encodeURIComponent(row.source_id)}/${encodeURIComponent(row.id)}"
          onClick=${(e) => {
            e.preventDefault();
            navigate(
              `${contextPath}/mod/${encodeURIComponent(row.source_id)}/${encodeURIComponent(row.id)}`,
            );
          }}
        >
          More info <${Arrow} dir="right" />
        </a>
      </div>
    </div>
  `;
}

/** changelogPreview keeps the slide-over's own copy short - the FULL text
 * is the full mod page's job (design doc: "complete changelog"), this is
 * only a preview. */
function changelogPreview(text) {
  const trimmed = text.trim();
  const limit = 400;
  return trimmed.length > limit ? `${trimmed.slice(0, limit)}…` : trimmed;
}

/** ModSettingsControls is the editable lock + update-policy pair, over the
 * thin api_mod_settings.go routes (no plan, no job - a single DB write with
 * nothing to preview). Local status/error state only: a successful write
 * lets refreshAfterModSetting (main.js) bring fresh data back down through
 * `row` on the next render, so this component never has to hold its own
 * copy of what changed.
 *
 * Shared with the full mod page since I-5 (epic live review): "More info →"
 * used to lead to a surface with FEWER actions than the panel it came from,
 * on a page whose own design section opens with "Everything, unlimited
 * room". panelRef is optional - it exists for the slide-over's focus rule
 * (below), and the full mod page has no panel to return focus TO. */
export function ModSettingsControls({ row, actions, panelRef }) {
  const [state, setState] = useState({ busy: false, error: "" });

  // M4: the checkbox/select's own `disabled` attribute (set below, for the
  // whole write) blurs it the instant the browser applies it - a disabled
  // control cannot hold focus - and focus never returns to the panel on
  // its own once the write settles and re-enables it. Restoring it here,
  // once either write settles, is what keeps waitForPanelFocus() (and Esc/
  // the arrow steps, which rely on the panel - not some stray control -
  // holding focus) usable after a settings interaction.
  function restorePanelFocus() {
    // panelRef?, not panelRef.current? - the full mod page (I-5) renders
    // these controls with no panel at all, and reading .current off an
    // absent ref is a TypeError, not a no-op.
    panelRef?.current?.focus();
  }

  async function toggleLock() {
    setState({ busy: true, error: "" });
    try {
      if (row.locked) {
        await actions.clearModLock(row.source_id, row.id);
      } else {
        await actions.setModLock(row.source_id, row.id, "");
      }
      setState({ busy: false, error: "" });
    } catch (err) {
      setState({
        busy: false,
        error: err instanceof ApiError ? err.message : String(err),
      });
    } finally {
      restorePanelFocus();
    }
  }

  // convert_paks is a TRI-STATE on the wire (core.ModListing): null means
  // pak conversion does not apply to this mod at all - not a merge-compile
  // game, or no pak merge source - which is distinct from a non-null false
  // meaning "applies, and is off". So the control renders only when the
  // wire says the question is even askable (C-3).
  const convertApplies =
    row.convert_paks !== null && row.convert_paks !== undefined;

  async function toggleConvert() {
    setState({ busy: true, error: "" });
    try {
      await actions.setModConvert(row.source_id, row.id, !row.convert_paks);
      setState({ busy: false, error: "" });
    } catch (err) {
      setState({
        busy: false,
        error: err instanceof ApiError ? err.message : String(err),
      });
    } finally {
      restorePanelFocus();
    }
  }

  async function changePolicy(policy) {
    setState({ busy: true, error: "" });
    try {
      await actions.setModUpdatePolicy(row.source_id, row.id, policy);
      setState({ busy: false, error: "" });
    } catch (err) {
      setState({
        busy: false,
        error: err instanceof ApiError ? err.message : String(err),
      });
    } finally {
      restorePanelFocus();
    }
  }

  return html`
    <div class="form-actions slide-over__settings">
      <label class="form-check">
        <input
          type="checkbox"
          checked=${row.locked}
          disabled=${state.busy}
          onChange=${toggleLock}
        />
        Locked${row.locked && row.locked_version ? html` at <span class="mono">${row.locked_version}</span>` : ""}
      </label>
      ${
        // issue 667: the collection's own lock. Said before the click, since
        // the click cannot be taken back: an unlocked mod is the user's, and
        // a later collection update no longer moves it.
        row.locked &&
        row.locked_by_collection &&
        html`<p class="form-hint" data-testid="unlock-collection-note">
          Locked by the profile's collection. Unlocking makes this mod yours:
          the collection will no longer manage its version, and update checks
          include it again.
        </p>`
      }
      <label class="form-field form-field--inline">
        Update policy
        <select
          value=${row.update_policy}
          disabled=${state.busy}
          onChange=${(e) => changePolicy(e.currentTarget.value)}
        >
          <option value="notify">Notify</option>
          ${
            // issue 269: SetModUpdatePolicy refuses "auto" for an external mod
            // (lmm cannot apply a Workshop update, so the policy would never
            // do anything), and this panel's own ManagedBySteam rule is "not
            // shown at all rather than shown-and-refused".
            !row.external && html`<option value="auto">Auto</option>`
          }
          <option value="pinned">Pinned</option>
        </select>
      </label>
      ${
        convertApplies &&
        html`<label class="form-check">
          <input
            type="checkbox"
            name="convert-paks"
            checked=${row.convert_paks}
            disabled=${state.busy}
            onChange=${toggleConvert}
          />
          Convert paks
        </label>`
      }
      ${state.error && html`<p class="empty-state__hint">${state.error}</p>`}
    </div>
  `;
}

/** categoryOrigin is the line under the category field saying where the
 * mod's category comes from (issue 592): the user's own, the source's, or
 * none. */
function categoryOrigin(row, sourceName) {
  switch (row.category_source) {
    case "user":
      return "Custom category";
    case "source":
      return `From ${sourceName}`;
    default:
      return "No category";
  }
}

/** CategoryControl is the slide-over's category editor (issue 592): a text
 * field suggesting the profile's existing categories (GET /api/v1/categories,
 * in a <datalist>), Save, and Clear - which drops the user's own category so
 * the source's applies again, and so is offered only while there is one. A
 * write is a single step like lock/policy (api_mod_category.go); the mods
 * list is then re-read (main.js#setModCategory), so a grouped library moves the row.
 *
 * The field starts on the EFFECTIVE category, whichever of the two it came
 * from - the name the library groups the mod under - and resets whenever
 * that changes or the panel steps to another mod. */
export function CategoryControl({ row, route, actions }) {
  const effective = row.effective_category ?? "";
  // The field edits the USER'S OWN category. A site's category is shown as
  // the placeholder, not prefilled: prefilled, the Enter that "Set
  // category…" leaves under the user's finger would pin the site's name as
  // their own, and the mod would stop following the site's recategorising.
  const own = row.category_source === "user" ? effective : "";
  const [value, setValue] = useState(own);
  const [state, setState] = useState({ busy: false, error: "" });
  const [suggestions, setSuggestions] = useState([]);
  const inputRef = useRef(null);
  const sourceName = useSourceName(
    row.source_id,
    row.category_source === "source",
  );

  useEffect(() => {
    setValue(own);
    setState({ busy: false, error: "" });
  }, [row.key, own]);

  useEffect(() => {
    let cancelled = false;
    getCategories({ game: route.game, profile: route.profile })
      .then((doc) => {
        if (!cancelled) setSuggestions(doc?.categories ?? []);
      })
      // Suggestions are a convenience: without them the field still works.
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [route.game, route.profile, effective]);

  async function save(category) {
    setState({ busy: true, error: "" });
    try {
      await actions.setModCategory(row.source_id, row.id, category);
      setState({ busy: false, error: "" });
    } catch (err) {
      setState({
        busy: false,
        error: err instanceof ApiError ? err.message : String(err),
      });
    } finally {
      inputRef.current?.focus();
    }
  }

  function submit(e) {
    e.preventDefault();
    // Enter submits even while Save is disabled: refuse the no-op here too.
    if (unchanged || state.busy) return;
    save(value);
  }

  // Nothing to save: the user's own category, unchanged (an empty field
  // when they have none). Typing the SITE's name and saving is a real
  // change (it pins that name as the user's own), so it stays allowed.
  const unchanged = value.trim() === own;
  const listID = `category-suggestions-${row.key}`;
  return html`
    <form class="form-row slide-over__category" onSubmit=${submit}>
      <label class="form-field form-field--inline">
        Category
        <input
          ref=${inputRef}
          type="text"
          name="category"
          data-testid="category-input"
          list=${listID}
          maxlength="64"
          autocomplete="off"
          placeholder=${row.category_source === "source" ? effective : ""}
          value=${value}
          onInput=${(e) => {
            setValue(e.currentTarget.value);
            if (state.error) setState({ busy: false, error: "" });
          }}
        />
      </label>
      <datalist id=${listID}>
        ${suggestions.map((name) => html`<option value=${name}></option>`)}
      </datalist>
      <button
        ...${describe("Files this mod under the category typed here, in this profile (lmm mod set-category).")}
        type="submit"
        class="button"
        data-action="save-category"
        disabled=${state.busy || unchanged}
      >
        Save
      </button>
      ${
        row.category_source === "user" &&
        html`<button
          type="button"
          class="button"
          data-action="clear-category"
          disabled=${state.busy}
          ...${describe("Drops your own category - the source's applies again, if it has one (lmm mod set-category --clear).")}
          onClick=${() => save("")}
        >
          Clear
        </button>`
      }
      <p class="slide-over__category-origin" data-testid="category-origin">
        ${categoryOrigin(row, sourceName)}
      </p>
      ${
        state.error &&
        html`<p class="empty-state__hint" role="alert">${state.error}</p>`
      }
    </form>
  `;
}

/**
 * ManagedBySteam is the "this mod is not lmm's to manage" block (issue 269).
 *
 * It states the fact once, in one place, for both the slide-over and the
 * full mod page: Steam owns the item's files where they sit, lmm tracks it
 * and reports its updates, and the actions that would imply otherwise
 * (deploy, enable/disable, update, rollback, relink) are not shown at all
 * rather than shown-and-refused. Uninstall stays, reworded, because
 * removing lmm's tracking IS something the user can do here.
 */
const STEAM_OWNERSHIP_NOTE =
  "lmm tracks this Steam Workshop item and checks it for updates. " +
  "Steam owns its files and applies its updates the next time you launch " +
  "the game. Uninstalling it here removes lmm's tracking only - unsubscribe " +
  "in the Steam client to remove the item itself.";

/**
 * ManagedByProgram is issue 684's block for a mod another program manages:
 * which program, what lmm still does with it, and the undo. The undo is a
 * single-step write (no plan), so its outcome is shown here, inline.
 */
export function ManagedByProgram({ row, actions }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function manageWithLmm() {
    setBusy(true);
    setError("");
    try {
      const result = await actions.clearModManagedElsewhere(
        row.source_id,
        row.id,
      );
      // The block goes away with the state, so the outcome - and issue
      // 683's restore, when the other program replaced files - is a toast.
      actions.pushToast(managedAgainToast(row.name, result));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }
  return html`
    <section class="slide-over__section" data-testid="managed-by-program">
      <h3 class="slide-over__heading">${`Managed by ${managedLabel(row)}`}</h3>
      <p class="slide-over__detail">
        lmm keeps tracking this mod and leaves its files to that program: no
        deploys, updates or content checks, and uninstalling it here only stops
        tracking it. Managing it with lmm again changes nothing on disk - a file
        the other program replaced is kept as yours.
      </p>
      <p class="slide-over__detail">
        <button
          ...${describe("lmm manages this mod's files again; files the other program replaced are kept as yours (lmm mod set-managed --unset).")}
          type="button"
          class="button"
          data-action="manage-with-lmm"
          disabled=${busy}
          onClick=${manageWithLmm}
        >
          Manage with lmm again
        </button>
      </p>
      ${error && html`<p class="modal__error" role="alert">${error}</p>`}
    </section>
  `;
}

export function ManagedBySteam({ row }) {
  return html`
    <section class="slide-over__section" data-testid="managed-by-steam">
      <h3 class="slide-over__heading">Managed by Steam</h3>
      <p class="slide-over__detail mono">${row.external_path}</p>
      <p class="slide-over__detail">${STEAM_OWNERSHIP_NOTE}</p>
      ${
        row.version &&
        html`<p class="slide-over__detail mono">
          Steam content id: ${row.version}
        </p>`
      }
    </section>
  `;
}
