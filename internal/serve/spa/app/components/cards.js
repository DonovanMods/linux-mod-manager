// cards.js - the attention cards: Updates, Health, Conflicts
// (docs/plans/2026-08-31-serve-spa-design.md §Mission Control: "Attention
// cards"). Each renders only when it has something to say - a card absent
// entirely is itself the "nothing needs you here" signal. Unit 3 landed the
// confirm-modal framework every mutation below submits through; this unit
// (issue 332) wires the per-row and batch actions themselves.

import { deployedKey, deployedPath } from "../deploypath.js";
import { html, useState } from "../render.js";
import { describe } from "../describe.js";
import {
  APPLY_DESCRIPTION,
  APPLY_LABEL,
  IMPORT_COLLECTION_DESCRIPTION,
  SYNC_DESCRIPTION,
  SYNC_LABEL,
} from "../descriptions.js";
import {
  findingLabel,
  findingSubject,
  isGameRootFinding,
  isPrefixFinding,
  isInformational,
  isListedNotInstalled,
  isRestorable,
  successorList,
} from "../verify.js";
import { InlineJob } from "./jobprogress.js";
import { openRestoreReplaced } from "./plan_mod_restore.js";
import { ListedOffList, listedOffRefs } from "./listedoff.js";
import {
  EXTERNAL_UPDATE_NOTE,
  countOf,
  isManualOnly,
  lockedNote,
  modKey,
} from "../modrows.js";
import { ModPageLink } from "./modpagelink.js";
import { AddAPIKeyButton } from "./addapikey.js";
import { useSourceName } from "../sourcenames.js";
import {
  ManualBadge,
  UpdateFromFileButton,
  updateFromFileOrigin,
} from "./updatefromfile.js";
import { displayVersion, displayUpdateTarget } from "../version.js";
import { relativeTime } from "../relativetime.js";
import { navigate, modPathEditPath, contextPath } from "../router.js";
import { codeSpans } from "../errortext.js";
import { conflictLabel } from "../conflicts.js";
import { PlayButton } from "./playbutton.js";
import { unchangedSummary } from "../unchanged.js";

// UPDATES_BATCH_ORIGIN is the Updates card's own "Update selected" control -
// distinct from a single-mod update's own "mod:{source}/{id}:update"
// (modpanel.js/fullmodpage.js), which this card's own checkboxes never use.
const UPDATES_BATCH_ORIGIN = "updates:batch";

// UPDATES_ALL_ORIGIN is the same card's "Update all" (issue 417): a
// different set from "Update selected", so a different origin - two
// controls sharing one would both morph into whichever job either started.
const UPDATES_ALL_ORIGIN = "updates:all";

// HEALTH_REPAIR_ALL_ORIGIN is the Health card's "Repair all" control.
const HEALTH_REPAIR_ALL_ORIGIN = "health:repair-all";

// PROFILE_APPLY_ORIGIN is the Profile card's "Apply to game…" control.
const PROFILE_APPLY_ORIGIN = "profile:apply";

// PROFILE_SYNC_ORIGIN is the Profile card's "Update from game…" control
// (C-3; "Sync…" until issue 686).
const PROFILE_SYNC_ORIGIN = "profile:sync";

/** rowReason is a Health row's tooltip: why the row offers no Repair, in
 * the engine's own words (core.VerifyFinding.FixableReason, issue 334) - or
 * nothing, for a row that does offer one.
 *
 * Issue 585 took this sentence out of the row's text. It explains what a
 * `lmm verify --fix` run would or would not attempt, which is the right
 * sentence for `lmm verify` and no use as body text to a person in a
 * browser, who cannot run it - and it took most of the row, cutting off
 * the finding's own remedy. It stays on the wire, and here, for whoever
 * hovers to ask why there is no button. */
function rowReason(f) {
  // An auth row's visible text already IS its fixable_reason (issue 582);
  // its detail carries the source's error chain as its own title instead.
  if (f.fixable || f.auth_source) return undefined;
  return f.fixable_reason || undefined;
}

/** repairOrigin is one finding's own per-mod "Repair" control - shared by
 * every finding ROW for the same mod (a mod can carry more than one
 * finding), which is deliberate: they name the same repair operation, so
 * clicking any of them and having every one of that mod's rows morph
 * together is the honest picture of what a mod_filter repair actually
 * does. */
function repairOrigin(modID) {
  return `health:${modID}:repair`;
}

/** listedOrigin is a listed-not-installed row's Install or Remove control
 * (issue 687). Install shares every other install control's origin for the
 * mod, so wherever it was started each shows the one job. */
function listedOrigin(f, direction) {
  return direction === "install"
    ? `install:${f.source_id}/${f.mod_id}`
    : `health:${f.source_id}:${f.mod_id}:remove-entry`;
}

/** ListedNotInstalledChoices is a listed-not-installed row's two
 * directions (issue 687), each for this one entry: Install opens the
 * install plan for the mod, at the version the profile lists (lmm
 * install); Remove from profile opens the plan that takes out this entry
 * alone (lmm profile remove-entry). Never the whole-profile apply or
 * sync, and never Repair: which way to go is the user's call. */
function ListedNotInstalledChoices({ finding, state, actions }) {
  const profile = state.route.profile;
  const key = `${finding.source_id}:${finding.mod_id}`;
  const name = finding.mod_name || key;
  function install() {
    actions.openPlan({
      kind: "install",
      origin: listedOrigin(finding, "install"),
      title: `Install ${name}`,
      confirmLabel: "Install",
      options: { source_id: finding.source_id, mod_id: finding.mod_id },
      // The version the profile lists is the one to install: the pick
      // travels as an apply option (kind_install.go), and the modal's
      // version picker starts on it.
      ...(finding.version
        ? { applyOptions: { version: finding.version } }
        : {}),
    });
  }
  function remove() {
    actions.openPlan({
      kind: "profile_remove_entry",
      origin: listedOrigin(finding, "remove"),
      title: `Remove ${name} from ${profile}`,
      confirmLabel: "Remove from profile",
      options: { source_id: finding.source_id, mod_id: finding.mod_id },
    });
  }
  return html`<div class="card__row-choices">
    <${InlineJob}
      origin=${listedOrigin(finding, "install")}
      state=${state}
      actions=${actions}
    >
      <button
        type="button"
        class="button button--small"
        data-action="install-listed"
        ...${describe("Shows a plan to install this mod into this profile, then installs it on Confirm (lmm install).")}
        onClick=${install}
      >
        Install…
      </button>
    <//>
    <${InlineJob}
      origin=${listedOrigin(finding, "remove")}
      state=${state}
      actions=${actions}
    >
      <button
        type="button"
        class="button button--small"
        data-action="remove-listed"
        ...${describe("Shows the plan to remove this one entry from the profile, then removes it on Confirm; every other entry stays (lmm profile remove-entry).")}
        onClick=${remove}
      >
        Remove from profile…
      </button>
    <//>
  </div>`;
}

/** restoreOrigin is a grouped replaced-files row's "Restore lmm's files…"
 * control (issue 683). */
function restoreOrigin(sourceID, modID) {
  return `health:${sourceID}:${modID}:restore`;
}

/** AttentionCards reads the three already-fetched report documents (core.
 * UpdateCheckReport, core.VerifyReport, core.ConflictReport) and renders
 * nothing at all - not even the section - when none has anything to show
 * AND none of the three fetches failed. A failed fetch is never swallowed
 * into that same "nothing needs you here" silence (design doc §Search:
 * "Source failures surface as a warning row, never swallowed") - its card
 * renders with an explicit error and a retry, even though the document
 * behind it is null. */
export function AttentionCards({
  state,
  updates,
  health,
  conflicts,
  mods,
  errors = {},
  actions,
}) {
  const updateRows = updates?.updates ?? [];
  // issue 538: tracked Steam Workshop items Steam no longer lists - not
  // updates, but the updates card is where a person looks for them.
  const missingRows = updates?.external_missing ?? [];
  // issue 539: installed mods their source's catalog no longer has - the
  // same: not updates, and not a failed check.
  const goneRows = updates?.catalog_missing ?? [];
  // issue 542: updates the user skipped. Not on the card - a card of only
  // skipped updates is not shown at all - but kept findable on a quiet line.
  const skippedRows = updates?.skipped_updates ?? [];
  // issue 667: the mods the profile's collection locks were never checked;
  // they are counted, not listed - one line, never a row apiece.
  const skips = updates?.skipped ?? null;
  const collectionLocked = skips?.locked ?? 0;
  // issue 673: the collection itself, checked as the update unit - a newer
  // revision is an update, so it brings the Updates card on screen.
  const revision = updates?.collection_revision ?? null;
  const collectionLine = collectionLocked > 0 || Boolean(revision);
  // issue 672: the mods the check answered from their record.
  const unchanged = updates?.unchanged ?? 0;
  // issue 582: sources that refused the check for want of a key. The
  // report's error was never rendered, so a refusal left the card silent;
  // each now names its source and links to its key.
  const authRequired = updates?.auth_required ?? [];
  // issue 587: what the server is doing about the auto-policy updates -
  // applying them in a job, waiting for the game to close, or holding back
  // the ones that failed.
  const autoUpdate = updates?.auto_update ?? null;
  // issue 590: the moved mods the server is re-linking to their new IDs on
  // its own (a source whose IDs can change), and the ones it has.
  const autoRelink = updates?.auto_relink ?? null;
  const relinked = autoRelink?.relinked ?? [];
  // issue 627: manual-only mods whose source serves them again - the check
  // cleared the mark, and the card says so until the next explicit check.
  const restored = updates?.manual_only_cleared ?? [];
  const findings = (health?.result?.findings ?? []).filter(
    (f) => f.status !== "ok",
  );
  // issue 588: the check did not walk the game because a job was changing
  // it. The card says so, calmly, instead of reading as a clean bill.
  const healthDeferred = Boolean(health?.result?.deferred);
  // issue 668: a known conflict - marked as intended - needs nothing, so it
  // is not on the card and never keeps the section from its all-clear; it
  // sits on its own quiet line, like a skipped update.
  const conflictRows = (conflicts?.conflicts ?? []).filter((c) => !c.known);
  const knownConflictRows = (conflicts?.conflicts ?? []).filter((c) => c.known);
  const hasError = Boolean(errors.updates || errors.health || errors.conflicts);
  // The profile count comes from status, but the installed set arrives in
  // a separate mods request. Until it does, subtracting from an empty set
  // invents drift and can briefly offer the wrong repair.
  const listedOff = mods ? listedOffRefs(mods) : [];
  // Issue 641: for the active profile, core's drift summary is the exact
  // answer - the apply plan's own comparison - so its not-installed count
  // replaces the subtraction below, which stays for a profile being looked
  // at that is not the active one (core computes no drift for those).
  const active = isActiveProfile(state);
  const drift = active ? activeDrift(state) : null;
  // Issue 660: the profile's collection items left to finish.
  const finish = finishCounts(state, drift);
  const listedNotInstalled = active
    ? (drift?.not_installed ?? 0)
    : mods
      ? notInstalledCount(state, mods)
      : 0;
  // A to-do is a listed mod with no install behind it, so the counts above
  // include it - all of them for the subtraction, and for the active
  // profile the ones with no record, which core's drift counts as not
  // installed (its recorded ones it counts apart, as unresolved). Finish
  // collection resolves them, so they are said there, once, and never
  // offer Apply on their own.
  const todosCounted = active
    ? Math.max(0, finish.left - (drift?.unresolved ?? 0))
    : finish.left;
  const notInstalled = Math.max(0, listedNotInstalled - todosCounted);
  // Issue 686: for the active profile with drift, core's own count - the
  // one its unlisted_names are the first of - so the card's number and the
  // names beside it never disagree. The subtraction stays for any other.
  const notListed = drift
    ? (drift.unlisted ?? 0)
    : mods
      ? notListedCount(state, mods)
      : 0;
  const driftTotal = drift
    ? Math.max(0, driftCount(drift) - (listedNotInstalled - notInstalled))
    : 0;

  if (
    updateRows.length === 0 &&
    missingRows.length === 0 &&
    goneRows.length === 0 &&
    skippedRows.length === 0 &&
    !collectionLine &&
    authRequired.length === 0 &&
    !autoRelink &&
    restored.length === 0 &&
    findings.length === 0 &&
    !healthDeferred &&
    conflictRows.length === 0 &&
    knownConflictRows.length === 0 &&
    notInstalled === 0 &&
    notListed === 0 &&
    driftTotal === 0 &&
    listedOff.length === 0 &&
    finish.left === 0 &&
    !hasError
  ) {
    return null;
  }

  // Whether the Updates card is on screen - its one render condition. It
  // carries the collection line when it is; otherwise that line is a quiet
  // one under the cards, like the skipped updates.
  const updatesCardShown =
    updateRows.length > 0 ||
    missingRows.length > 0 ||
    goneRows.length > 0 ||
    authRequired.length > 0 ||
    Boolean(autoRelink) ||
    restored.length > 0 ||
    Boolean(revision?.available) ||
    Boolean(errors.updates);

  const healthCardShown =
    findings.length > 0 || Boolean(errors.health) || healthDeferred;
  const profileCardShown =
    notInstalled > 0 ||
    notListed > 0 ||
    driftTotal > 0 ||
    listedOff.length > 0 ||
    finish.left > 0;
  const conflictsCardShown =
    conflictRows.length > 0 || Boolean(errors.conflicts);
  const anyCard =
    updatesCardShown ||
    healthCardShown ||
    profileCardShown ||
    conflictsCardShown;
  // Issue 682: the quiet one-liners sit after the cards' grid, not in it. As
  // full-row grid items they kept every auto-fit track alive, so a lone card
  // beside one got a single track - a quarter of the width at 1080p.
  const quietCollection = !updatesCardShown && collectionLine;
  const quietUnchanged = !updatesCardShown && unchanged > 0;
  const anyQuiet =
    knownConflictRows.length > 0 ||
    quietCollection ||
    quietUnchanged ||
    skippedRows.length > 0;

  return html`
    <section class="attention-cards">
      ${
        anyCard &&
        html`<div class="attention-cards__grid">
          ${
            updatesCardShown &&
            html`<${UpdatesCard}
              state=${state}
              rows=${updateRows}
              missing=${missingRows}
              gone=${goneRows}
              authRequired=${authRequired}
              autoUpdate=${autoUpdate}
              autoRelink=${autoRelink}
              restored=${restored}
              skips=${skips}
              revision=${revision}
              unchanged=${unchanged}
              profile=${updates?.profile}
              error=${errors.updates}
              onRetry=${actions.reloadUpdates}
              onRefresh=${actions.refreshUpdates}
              actions=${actions}
            />`
          }
          ${
            healthCardShown &&
            html`<${HealthCard}
              state=${state}
              findings=${findings}
              result=${health?.result}
              relinked=${relinked}
              error=${errors.health}
              onReverify=${actions.reloadHealth}
              actions=${actions}
            />`
          }
          ${
            profileCardShown &&
            html`<${ProfileCard}
              state=${state}
              finish=${finish}
              driftTotal=${driftTotal}
              notInstalled=${notInstalled}
              notListed=${notListed}
              listedOff=${listedOff}
              drift=${drift}
              active=${active}
              actions=${actions}
            />`
          }
          ${
            conflictsCardShown &&
            html`<${ConflictsCard}
              state=${state}
              rows=${conflictRows}
              error=${errors.conflicts}
              onRetry=${actions.reloadConflicts}
              actions=${actions}
            />`
          }
        </div>`
      }
      ${
        anyQuiet &&
        html`<div class="attention-cards__quiet">
          ${
            knownConflictRows.length > 0 &&
            html`<${KnownConflicts}
              rows=${knownConflictRows}
              actions=${actions}
            />`
          }
          ${
            quietCollection &&
            html`<${CollectionLockNote}
              skips=${skips}
              revision=${revision}
              profile=${updates?.profile}
              state=${state}
              actions=${actions}
              quiet
            />`
          }
          ${
            quietUnchanged &&
            html`<p class="skipped-updates" data-testid="updates-unchanged">
              ${`${unchangedSummary(unchanged)}. Check for updates asks about every mod.`}
            </p>`
          }
          ${
            skippedRows.length > 0 &&
            html`<${SkippedUpdates} rows=${skippedRows} actions=${actions} />`
          }
        </div>`
      }
    </section>
  `;
}

/** runSkip is the Skip/Unskip controls' shared call (issue 542): a single
 * synchronous write, whose failure has no inline place to land once the row
 * is gone, so it becomes a toast - the library menu's Lock/Unlock shape. */
async function runSkip(actions, verb, mod, call) {
  try {
    await call();
  } catch (err) {
    actions.pushToast({
      tone: "failure",
      title: mod.all
        ? `Couldn't ${verb} all updates`
        : `Couldn't ${verb} the update for ${mod.name || mod.id}`,
      detail: err?.message ?? String(err),
    });
  }
}

/** skippedLabel names what a skipped update holds back: its version, or a
 * Workshop item's "newer revision" (version.js#displayUpdateTarget). */
function skippedLabel(u) {
  const target = displayUpdateTarget(u);
  return target === "newer" ? "newer revision skipped" : `${target} skipped`;
}

/** SkippedUpdates is issue 542's quiet line: "N skipped updates", each
 * named with the version it holds back and an Unskip. It is not a card -
 * nothing here needs attention - so it sits under them, after their grid
 * (issue 682), collapsed until opened. */
function SkippedUpdates({ rows, actions }) {
  return html`
    <details class="skipped-updates" data-testid="skipped-updates">
      <summary class="skipped-updates__summary">
        ${countOf(rows.length, "skipped update")}
      </summary>
      <div class="skipped-updates__row">
        <button
          type="button"
          class="button button--small"
          data-action="unskip-all"
          ...${describe("Offers every skipped update again (lmm update --unskip-all).")}
          onClick=${() =>
            // issue 667: issue 542's Unskip, for every row at once.
            runSkip(actions, "unskip", { all: true }, () =>
              actions.unskipAllUpdates(),
            )}
        >
          Unskip all
        </button>
      </div>
      <ul class="skipped-updates__list">
        ${rows.map((u) => {
          const mod = u.installed_mod;
          return html`
            <li key=${modKey(mod)} class="skipped-updates__row">
              <span class="skipped-updates__name">${mod.name}</span>
              <span class="mono">${skippedLabel(u)}</span>
              <button
                type="button"
                class="button button--small"
                data-action="unskip-update"
                ...${describe("Offers this mod's skipped update again (lmm mod unskip-update).")}
                aria-label=${`Unskip the update for ${mod.name}`}
                onClick=${() =>
                  runSkip(actions, "unskip", mod, () =>
                    actions.unskipModUpdate(mod.source_id, mod.id),
                  )}
              >
                Unskip
              </button>
            </li>
          `;
        })}
      </ul>
    </details>
  `;
}

/** collectionUpdateOrigin is the collection line's own "Update
 * collection…" origin: not the profiles modal's
 * (`profile:<name>:collection-update`), because two controls sharing an
 * origin both morph into whichever job either started - and while this
 * line is on Mission Control, a job started from the profiles modal would
 * finish inline here instead of as the toast its own control's closing
 * promises (issue 673: the line now shows for every collection profile). */
function collectionUpdateOrigin(profile) {
  return `updates:${profile}:collection-update`;
}

/** revisionSentence is issue 673's half of the collection line: the
 * collection checked as the update unit (core.CollectionRevisionStatus) -
 * a newer revision, up to date, or why it could not be asked - in the
 * words `lmm update` prints. Empty when the report carries none. */
function revisionSentence(r) {
  if (!r) return "";
  const name = `Collection ${r.name}`;
  if (r.available) {
    return `${name}: revision ${r.latest} available (installed ${r.installed}).`;
  }
  if (r.checked && r.latest_unknown) {
    // issue 674 review: the collection the address serves has no version.
    return `${name}: checked, but its document carries no version, so lmm can't tell whether it's newer.`;
  }
  if (r.checked && r.installed_unknown) {
    // issue 673 review: no installed revision recorded - nothing to compare.
    return `${name}: latest revision ${r.latest} (the installed revision isn't recorded).`;
  }
  if (r.checked) return `${name}: up to date (revision ${r.latest}).`;
  if (r.held_until) {
    // issue 671's hold, said in the reader's clock - visible text, not a
    // tooltip, so a keyboard or screen-reader user reads it too.
    const until = new Date(r.held_until).toLocaleTimeString([], {
      hour: "2-digit",
      minute: "2-digit",
    });
    return `${name}: ${r.held_by || "its source"} is holding requests until ${until}; revision not checked.`;
  }
  if (r.reason === "url") {
    // issue 674: an address lmm does not fetch at all; error says why.
    return `${name}: lmm can't fetch its address (${r.error || "not an https address with a host"}), so it can't check it for a new version.`;
  }
  if (r.error)
    return `${name}: couldn't check for a new revision (${r.error}).`;
  if (r.reason === "file") {
    return `${name}: imported from a file, so lmm can't check for a new version.`;
  }
  return `${name}: its source can't be asked for a new revision.`;
}

/** revisionState names the line's state for data-state (and a test): the
 * same cases revisionSentence words. */
function revisionState(r) {
  if (!r) return "locked";
  if (r.available) return "available";
  if (r.checked) return "current";
  if (r.held_until) return "held";
  return r.error ? "error" : "unchecked";
}

/** CollectionLockNote is the collection line (issues 667, 673): the
 * collection checked as the update unit - "revision N available" or "up to
 * date (revision M)" - and the mods it locks, counted, not checked one by
 * one; when it records an origin, "Update collection…" opens the same plan
 * as `lmm profile sync --collection`. Inside the Updates card when the card
 * is on screen (a newer revision brings it), else a quiet line under the
 * cards. */
function CollectionLockNote({
  skips,
  revision = null,
  profile,
  state,
  actions,
  quiet,
}) {
  const n = skips?.locked ?? 0;
  const locked =
    n > 0
      ? `${countOf(n, "mod")} locked by collection ${skips.collection} (not checked).`
      : "";
  const sync = Boolean(revision ? revision.sync : skips?.collection_sync);
  const remedy =
    n > 0 && !sync
      ? ` The collection sets ${n === 1 ? "its version" : "their versions"}; unlock a mod to check it yourself.`
      : "";
  const text = [revisionSentence(revision), locked + remedy]
    .filter(Boolean)
    .join(" ");
  const origin = collectionUpdateOrigin(profile);
  // A <div>, not a <p>: the InlineJob below can morph into the job's
  // progress block, which is no phrasing content.
  return html`<div
    class=${quiet ? "skipped-updates" : "card__meta"}
    data-testid="updates-collection-locked"
    data-state=${revisionState(revision)}
  >
    ${text}${" "}
    ${
      sync &&
      profile &&
      html`<${InlineJob} origin=${origin} state=${state} actions=${actions}>
        <button
          type="button"
          class="button button--small"
          data-action="update-collection"
          ...${describe("Fetches the collection's newer revision and updates this profile to it (lmm profile sync --collection).")}
          onClick=${() =>
            actions.openPlan({
              kind: "collection_update",
              origin,
              title: `Update ${profile}'s collection`,
              confirmLabel: "Update",
              options: { profile },
            })}
        >
          Update collection…
        </button>
      <//>`
    }
  </div>`;
}

/** externalMissingNote is the updates card's one line for issue 538's
 * external_missing: the tracked Steam Workshop items Steam no longer lists,
 * named, with the way out - the same facts `lmm update` prints. */
function externalMissingNote(missing) {
  const names = missing.map((m) => m.name || m.mod_id).join(", ");
  return `${countOf(missing.length, "Steam Workshop item")} lmm tracks ${
    missing.length === 1 ? "is" : "are"
  } no longer installed by Steam: ${names}. Resubscribe in Steam, or uninstall to stop tracking.`;
}

/** catalogMissingNote is the updates card's line for issue 539's
 * catalog_missing: the installed mods their source's catalog no longer has,
 * named, with the two ways out `lmm update` prints - re-link a mod that was
 * republished under a new ID, or uninstall one that was removed. */
function catalogMissingNote(gone) {
  const names = gone
    .map((m) => `${m.name || m.mod_id} (${m.source_id})`)
    .join(", ");
  const one = gone.length === 1;
  return `${countOf(gone.length, "installed mod")} ${
    one ? "is" : "are"
  } no longer in ${one ? "its" : "their"} source's catalog: ${names}. If ${
    one ? "it" : "one"
  } moved to a new ID, use Re-link… on its mod page; otherwise uninstall it.`;
}

/** successorOrigin is a gone mod's own "Re-link to <new-id>" control
 * (issue 590) - shared by the Updates card's line and the mod's Health row,
 * which name the same re-link, so either control morphs into the one job. */
function successorOrigin(sourceID, modID) {
  return `catalog:${sourceID}/${modID}:relink`;
}

/** RelinkSuccessorButton opens the existing mod_relink plan (issue 326)
 * with the gone mod's likely new id already filled in (issue 590). The
 * confirm modal previews the move and Confirm runs the job - nothing here
 * re-links on its own. */
function RelinkSuccessorButton({
  sourceID,
  modID,
  name,
  successor,
  state,
  actions,
}) {
  const origin = successorOrigin(sourceID, modID);
  return html`<${InlineJob} origin=${origin} state=${state} actions=${actions}>
    <button
      type="button"
      class="button button--small"
      data-action="relink-successor"
      ...${describe(`Points this mod at ${successor.mod_id}, the page its source moved it to, keeping its files (lmm mod edit).`)}
      onClick=${() =>
        actions.openPlan({
          kind: "mod_relink",
          origin,
          title: `Re-link ${name}`,
          confirmLabel: "Re-link",
          options: {
            mod_id: modID,
            source_id: sourceID,
            new_mod_id: successor.mod_id,
          },
        })}
    >
      ${`Re-link to ${successor.mod_id}`}
    </button>
  <//>`;
}

/** CatalogSuccessorNote is the Updates card's line for one gone mod that
 * core found a likely successor for (issue 590): one is named with a
 * Re-link button; several are listed, and none is picked. */
function CatalogSuccessorNote({ gone, state, actions }) {
  const name = gone.name || gone.mod_id;
  const successors = gone.successors;
  if (successors.length === 1) {
    return html`<p
      class="card__meta"
      data-testid="catalog-successor"
      data-mod=${gone.mod_id}
    >
      ${`${name} looks like it moved to ${successors[0].mod_id} (same name and author).`}${" "}
      <${RelinkSuccessorButton}
        sourceID=${gone.source_id}
        modID=${gone.mod_id}
        name=${name}
        successor=${successors[0]}
        state=${state}
        actions=${actions}
      />
    </p>`;
  }
  return html`<p
    class="card__meta"
    data-testid="catalog-successor"
    data-mod=${gone.mod_id}
  >
    ${`${name} may have moved: ${successorList(successors)} have the same name and author. Use Re-link… on its mod page to pick one.`}
  </p>`;
}

/** AuthRequiredNote is one refusing source's line on the updates card
 * (issue 582), named the way the rest of the UI names it. */
function AuthRequiredNote({ sourceID }) {
  const name = useSourceName(sourceID);
  return `${name} needs an API key, so its mods were not checked.`;
}

/** autoUpdateNote is the updates card's line for issue 587's auto_update:
 * the auto-policy updates the server is applying now, or holding until the
 * game closes. Nothing for the user to do either way - it says why those
 * rows are still listed. */
/** autoUpdateFailedNote is one failed automatic update's line: which mod,
 * which version, why, and what to do. The failed update stays on the card
 * (the server holds it back rather than retrying it on every check), so
 * without this line it would sit there unexplained. */
function autoUpdateFailedNote(failure) {
  const name = failure.name || failure.mod;
  const target = failure.to_version ? ` ${failure.to_version}` : "";
  if (failure.fomod_reanswer) {
    // issue 615: automatic updates never ask an installer's questions.
    return `${name}${target} was not updated automatically: its installer (FOMOD) changed and needs your choices. Update it here to answer them.`;
  }
  const reason = failure.error ? ` - ${failure.error.replace(/\.$/, "")}` : "";
  return `Automatic update failed for ${name}${target}${reason}. Check for updates to retry.`;
}

function autoUpdateNote(auto) {
  const n = countOf(auto.mods.length, "automatic update");
  if (auto.state === "waiting_for_game") {
    return `${n} waiting for ${auto.game_name || "the game"} to close.`;
  }
  return `Applying ${n}…`;
}

/** RelinkedNotes says each automatic re-link (issue 590) in core's own
 * words: "<name> moved to a new ID in <source>; re-linked (<old> -> <new>)".
 * With actions, each carries its Dismiss (issue 679) - the Updates card's
 * copy; the Health card repeats the line without one, and loses it with
 * the Updates card's, since both read the one report. */
function RelinkedNotes({
  relinked,
  testID = "updates-auto-relinked",
  actions = null,
}) {
  return relinked.map(
    (r) =>
      html`<p
        key=${`${r.source_id}:${r.from_mod_id}`}
        class="card__meta"
        data-testid=${testID}
        data-mod=${r.from_mod_id}
      >
        ${r.message}${
          actions &&
          html`${" "}<${DismissNoticeButton}
              notice=${{
                kind: "relinked",
                source_id: r.source_id,
                mod_id: r.from_mod_id,
              }}
              name=${r.name || r.from_mod_id}
              actions=${actions}
            />`
        }
      </p>`,
  );
}

/** noticeID is a notice's identity on its Dismiss (data-notice), so focus
 * can find a neighbour's button again after the card re-renders. */
function noticeID(notice) {
  return `${notice.kind}:${notice.source_id}:${notice.mod_id}`;
}

/** neighbourNotice is the data-notice of the Dismiss focus moves to once
 * button's own notice is gone: the next notice's, else the one before. */
function neighbourNotice(button) {
  const card = button.closest(".card--updates");
  if (!card) return "";
  const all = [...card.querySelectorAll('[data-action="dismiss-notice"]')];
  const at = all.indexOf(button);
  return (all[at + 1] ?? all[at - 1])?.dataset.notice ?? "";
}

/** focusAfterDismiss gives focus a stable place once a dismissed notice
 * has taken its button - and often the whole card - away, rather than
 * leaving it on <body> (issue 679 review): the neighbouring notice's
 * Dismiss, else the card's Check again, else (the card gone) the library
 * toolbar's first control. A focus the user has moved meanwhile is left
 * alone, and so is a button still on screen (the dismiss failed). */
function focusAfterDismiss(button, neighbour) {
  if (button.isConnected) return;
  const active = document.activeElement;
  if (active && active !== document.body) return;
  const target = [
    neighbour &&
      document.querySelector(
        `.card--updates [data-notice="${CSS.escape(neighbour)}"]`,
      ),
    document.querySelector('.card--updates [data-action="check-updates"]'),
    document.querySelector(
      ".library__toolbar :is(button, input, select):not(:disabled)",
    ),
  ].find((el) => el instanceof HTMLElement);
  target?.focus();
}

/** runDismiss is issue 679's Dismiss call: like a skip, its failure has no
 * inline place to land once the notice is gone, so it becomes a toast. The
 * store holds the report on screen once the call returns, and the page
 * draws it synchronously, so focus can move straight away. */
async function runDismiss(actions, button, notice, name) {
  const neighbour = neighbourNotice(button);
  try {
    await actions.dismissUpdateNotices(notice, name);
  } catch (err) {
    actions.pushToast({
      tone: "failure",
      title: `Couldn't dismiss the notice about ${name}`,
      detail: err?.message ?? String(err),
    });
    return;
  }
  focusAfterDismiss(button, neighbour);
}

/** DismissNoticeButton acknowledges one informational notice on the
 * Updates card (issue 679): the server forgets it for this game and
 * profile, so it stays gone through every later re-read. Its name starts
 * with the visible "Dismiss" (WCAG 2.5.3) and says which notice. */
function DismissNoticeButton({ notice, name, actions }) {
  return html`<button
    type="button"
    class="button button--small"
    data-action="dismiss-notice"
    ...${describe("Stops showing this notice; nothing about the mod changes.")}
    data-notice=${noticeID(notice)}
    aria-label=${`Dismiss the notice about ${name}`}
    onClick=${(e) => runDismiss(actions, e.currentTarget, notice, name)}
  >
    Dismiss
  </button>`;
}

/** NoticeAnnouncer is the live region that says a notice was dismissed
 * (issue 679 review). It sits outside the Updates card, which a dismissal
 * often removes, and stays mounted with Mission Control, so the sentence
 * written into it is announced (a region rebuilt with its text announces
 * nothing). A sentence from another game or profile is not this page's. */
export function NoticeAnnouncer({ state }) {
  const said = state.noticeAnnouncement;
  const here =
    said &&
    said.game === state.route.game &&
    said.profile === state.route.profile;
  return html`<p
    class="visually-hidden"
    role="status"
    aria-live="polite"
    data-testid="notice-announcer"
  >
    ${here ? said.text : ""}
  </p>`;
}

function UpdatesCard({
  state,
  rows,
  missing = [],
  gone = [],
  authRequired = [],
  autoUpdate = null,
  autoRelink = null,
  restored = [],
  skips = null,
  revision = null,
  unchanged = 0,
  profile = "",
  error,
  onRetry,
  onRefresh,
  actions,
}) {
  // issue 590: a gone mod being re-linked on its own is offered no button.
  const relinking = new Set(autoRelink?.job_id ? autoRelink.mods : []);
  const [selected, setSelected] = useState(() => new Set());

  function toggle(key) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  // issue 434: the rows this card's select-all can take. An EXTERNAL row is
  // excluded for the same reason it is given no checkbox of its own
  // (issue 269 - ApplyUpdateBatch declines it outright and nothing in this UI
  // changes that), which is also what makes the two consistent: select-all
  // can only ever tick boxes that exist.
  // issue 543: a MANUAL-ONLY row is excluded on the same terms - the batch
  // declines it (core.ReasonManualDownload) - and offers its own way out on
  // the row instead.
  const applicable = rows.filter(
    (u) => !u.installed_mod.external && !isManualOnly(u),
  );
  const applicableKeys = applicable.map((u) => modKey(u.installed_mod));
  // `taken` is the selection as it stands against the rows on screen NOW,
  // and it is the only thing any count or plan below reads. `selected` holds
  // raw keys and outlives the rows it was made from: an update applied from
  // anywhere (this card, the library, another client) takes its row off the
  // card at the next refresh, and a key left behind would otherwise keep
  // counting on the button and be planned as a mod with nothing to update.
  const taken = applicableKeys.filter((key) => selected.has(key));
  const allTaken = applicable.length > 0 && taken.length === applicable.length;

  function toggleSelectAll() {
    setSelected(() => (allTaken ? new Set() : new Set(applicableKeys)));
  }

  function updateSelected() {
    if (taken.length === 0) return;
    actions.openPlan({
      kind: "updates",
      origin: UPDATES_BATCH_ORIGIN,
      title: `Update ${countOf(taken.length, "mod")}`,
      confirmLabel: "Update",
      options: { mods: taken },
      // Cleared once the batch is confirmed, as the library's batch bar is:
      // a Cancel keeps the selection, a confirmed batch has used it.
      onConfirmed: () => setSelected(new Set()),
    });
  }

  // issue 417: "Update all" on the card that is already reporting the
  // updates. Everything this card could do before needed a selection first,
  // so the commonest intent - update what you just told me about - was the
  // one thing it had no button for.
  // issue 667: Skip all is issue 542's Skip for every row with a version
  // to skip - a recompile row offers none. Nothing is selected for it: it
  // skips what the card shows, and core skips what the check offers.
  const skippable = rows.filter((u) => !u.recompile_needed);
  const [skipping, setSkipping] = useState(false);
  async function skipAll() {
    if (skippable.length === 0 || skipping) return;
    setSkipping(true);
    try {
      // The rows on the card, each with the version on screen (as the
      // per-mod Skip sends its row's): a check that half failed - a source
      // wanting a key beside one that answered - still skips what is shown.
      await runSkip(actions, "skip", { all: true }, () =>
        actions.skipAllUpdates(
          skippable.map((u) => ({
            source_id: u.installed_mod.source_id,
            mod_id: u.installed_mod.id,
            new_version: u.new_version,
          })),
        ),
      );
    } finally {
      setSkipping(false);
    }
  }

  function updateAll() {
    if (applicable.length === 0) return;
    actions.openPlan({
      kind: "updates",
      origin: UPDATES_ALL_ORIGIN,
      title: `Update ${countOf(applicable.length, "mod")}`,
      confirmLabel: "Update",
      options: { mods: applicableKeys },
    });
  }

  // issue 673 review: a newer collection revision is an update too, so a
  // card brought up by it alone never reads "Updates (0)".
  const updateCount = rows.length + (revision?.available ? 1 : 0);
  const hasRows = rows.length > 0;
  // issue 679: a card with no update on it - only notices, a gone mod, a
  // source wanting a key - names no count, so it never reads "Updates (0)"
  // as if there were a list to work through.
  const title = updateCount > 0 ? `⬆ Updates (${updateCount})` : "⬆ Updates";

  return html`
    <div class="card card--updates">
      <h2 class="card__title">${title}</h2>
      ${
        ((skips?.locked ?? 0) > 0 || revision) &&
        html`<${CollectionLockNote}
          skips=${skips}
          revision=${revision}
          profile=${profile}
          state=${state}
          actions=${actions}
        />`
      }
      ${
        unchanged > 0 &&
        html`<p class="card__meta" data-testid="updates-unchanged">
          ${`${unchangedSummary(unchanged)}.`}
        </p>`
      }
      ${
        autoUpdate &&
        autoUpdate.state !== "failed" &&
        html`<p
          class="card__meta"
          data-testid="updates-auto"
          data-state=${autoUpdate.state}
        >
          ${autoUpdateNote(autoUpdate)}
        </p>`
      }
      ${(autoUpdate?.failed ?? []).map(
        (failure) =>
          html`<p
            key=${failure.mod}
            class="card__meta"
            data-testid="updates-auto-failed"
            data-mod=${failure.mod}
          >
            ${autoUpdateFailedNote(failure)}${" "}
            ${
              failure.job_id &&
              html`<button
                type="button"
                class="button button--link"
                ...${describe("Opens the automatic update's job, with each step and what went wrong.")}
                onClick=${() =>
                  navigate(
                    `${contextPath(state.route.game, state.route.profile)}?job=${encodeURIComponent(failure.job_id)}`,
                  )}
              >
                Show the job
              </button>`
            }
          </p>`,
      )}
      ${
        autoRelink?.job_id &&
        html`<p
          class="card__meta"
          data-testid="updates-auto-relink"
          data-state="relinking"
        >
          ${`Re-linking ${countOf(autoRelink.mods.length, "moved mod")} to ${autoRelink.mods.length === 1 ? "its" : "their"} new ID…`}
        </p>`
      }
      <${RelinkedNotes}
        relinked=${autoRelink?.relinked ?? []}
        actions=${actions}
      />
      ${restored.map(
        (r) =>
          html`<p
            key=${`${r.source_id}:${r.mod_id}`}
            class="card__meta"
            data-testid="updates-downloads-available"
            data-mod=${`${r.source_id}:${r.mod_id}`}
          >
            ${r.message}${" "}
            <${DismissNoticeButton}
              notice=${{
                kind: "manual_only_cleared",
                source_id: r.source_id,
                mod_id: r.mod_id,
              }}
              name=${r.name || r.mod_id}
              actions=${actions}
            />
          </p>`,
      )}
      ${
        missing.length > 0 &&
        html`<p class="card__meta" data-testid="updates-external-missing">
          ${externalMissingNote(missing)}
        </p>`
      }
      ${
        gone.length > 0 &&
        html`<p class="card__meta" data-testid="updates-catalog-missing">
          ${catalogMissingNote(gone)}
        </p>`
      }
      ${gone
        .filter(
          (m) =>
            (m.successors ?? []).length > 0 &&
            !relinking.has(`${m.source_id}:${m.mod_id}`),
        )
        .map(
          (m) =>
            html`<${CatalogSuccessorNote}
              key=${modKey({ source_id: m.source_id, id: m.mod_id })}
              gone=${m}
              state=${state}
              actions=${actions}
            />`,
        )}
      ${authRequired.map(
        (id) =>
          html`<p
            key=${id}
            class="card__meta"
            data-testid="updates-auth-required"
            data-source=${id}
          >
            <${AuthRequiredNote} sourceID=${id} />${" "}
            <${AddAPIKeyButton} state=${state} sourceID=${id} />
          </p>`,
      )}
      ${
        error
          ? html`<${CardError}
              message="Couldn't check for updates"
              detail=${error}
              onRetry=${onRetry}
            />`
          : html`
              ${
                // issue 679: no update rows, so nothing to select - the
                // card keeps only its explicit check below.
                hasRows &&
                html`
                  <div class="card__toolbar">
                    <label class="form-check card__select-all">
                      <input
                        type="checkbox"
                        data-testid="select-all"
                        checked=${allTaken}
                        indeterminate=${taken.length > 0 && !allTaken}
                        disabled=${applicable.length === 0}
                        aria-label=${
                          // Both names START with the visible "Select all"
                          // (WCAG 2.5.3, label in name): someone who says what
                          // they see must be able to reach the box. The checked
                          // state already says the selection is full; the rest
                          // says what a press does from here.
                          allTaken
                            ? `Select all: all ${countOf(applicable.length, "mod")} selected, press to clear`
                            : `Select all ${countOf(applicable.length, "mod")} with an update lmm can apply`
                        }
                        onChange=${toggleSelectAll}
                      />
                      Select all
                    </label>
                  </div>
                  <ul class="card__list">
                    ${rows.map((u) => {
                      const key = modKey(u.installed_mod);
                      // issue 269: an EXTERNAL row is one ApplyUpdateBatch declines
                      // outright, and no choice available in this UI can change
                      // that - so it is rendered, marked, and given no checkbox.
                      // It therefore never enters `selected`, never reaches the
                      // count on the button, and never reaches the batch. (A
                      // LOCKED row keeps its checkbox: a lock is the user's own
                      // reversible choice, so ticking it is a coherent thing to
                      // do once the lock is lifted.)
                      const external = Boolean(u.installed_mod.external);
                      const manual = isManualOnly(u);
                      const im = u.installed_mod;
                      // ONE string, not adjacent interpolations: htm collapses
                      // the whitespace between those, and at this indent Prettier
                      // is free to break the line in the middle of the arrow -
                      // which puts a real newline into the rendered text (the trap
                      // conflictLabel below documents). Both halves go through
                      // version.js, so an external row reads as its revision date
                      // and an honest "newer" rather than two 19-digit Steam
                      // content ids (issue 269's version DISPLAY rule).
                      const detail = `${displayVersion(u.installed_mod)} → ${displayUpdateTarget(u)}`;
                      return html`
                        <li key=${key} class="card__row">
                          ${
                            external || manual
                              ? html`<span
                                  class="card__row-spacer"
                                  aria-hidden="true"
                                ></span>`
                              : html`<input
                                  type="checkbox"
                                  aria-label=${`Select ${u.installed_mod.name} for update`}
                                  checked=${selected.has(key)}
                                  onChange=${() => toggle(key)}
                                />`
                          }
                          <span
                            class="card__row-name"
                            title=${u.installed_mod.name}
                            >${u.installed_mod.name}</span
                          >
                          <span class="mono card__row-detail" title=${detail}
                            >${detail}</span
                          >
                          ${
                            // Owner item 3, unit 8 gate review: a locked row was
                            // rendered as a plain checkbox like any other, so
                            // ticking it promised an update the engine will
                            // refuse. The mark is here, on the control the user
                            // actually ticks, and again on the confirm modal.
                            u.locked &&
                            html`<span
                              class="card__row-lock"
                              data-testid="update-lock"
                              title=${`This update will be skipped: ${lockedNote(u)}`}
                              >${`🔒 ${lockedNote(u)}`}</span
                            >`
                          }
                          ${
                            external &&
                            html`<span
                              class="card__row-lock"
                              data-testid="update-external"
                              title=${`This update will be skipped: ${EXTERNAL_UPDATE_NOTE}`}
                              >${`will be skipped — ${EXTERNAL_UPDATE_NOTE}`}</span
                            >`
                          }
                          ${
                            // issue 543: no batch downloads this one, so the row
                            // carries the two things that do update it - the
                            // mod's page to fetch the file from, and the control
                            // that takes the file.
                            manual &&
                            html`<${ManualBadge} testid="update-manual" />
                              <${ModPageLink}
                                url=${im.source_url}
                                sourceID=${im.source_id}
                                modName=${im.name}
                              />
                              <${InlineJob}
                                origin=${updateFromFileOrigin(im.source_id, im.id)}
                                state=${state}
                                actions=${actions}
                              >
                                <${UpdateFromFileButton}
                                  mod=${{ source_id: im.source_id, id: im.id, name: im.name }}
                                  origin=${updateFromFileOrigin(im.source_id, im.id)}
                                  actions=${actions}
                                  locked=${u.locked}
                                />
                              <//>`
                          }
                          <button
                            type="button"
                            class="button button--small"
                            data-action="skip-update"
                            ...${describe("Hides this update until a newer version appears, without pinning the mod (lmm mod skip-update).")}
                            aria-label=${`Skip this update for ${u.installed_mod.name}`}
                            onClick=${() =>
                              // issue 542: the row's own new_version, so the
                              // skip names exactly the update on screen.
                              runSkip(actions, "skip", u.installed_mod, () =>
                                actions.skipModUpdate(
                                  u.installed_mod.source_id,
                                  u.installed_mod.id,
                                  u.new_version,
                                ),
                              )}
                          >
                            Skip
                          </button>
                        </li>
                      `;
                    })}
                  </ul>
                `
              }
              <div class="card__actions">
                <button
                  type="button"
                  class="button"
                  data-action="check-updates"
                  ...${describe("Asks every source again whether a newer version of each mod exists (lmm update).")}
                  onClick=${onRefresh}
                >
                  Check again
                </button>
                ${
                  // issue 679: and nothing to skip or update.
                  hasRows &&
                  html`
                    <button
                      type="button"
                      class="button"
                      data-action="skip-all"
                      ...${describe("Hides every update listed here until a newer version appears (lmm update --skip-all).")}
                      disabled=${skippable.length === 0 || skipping}
                      onClick=${skipAll}
                    >
                      Skip all
                    </button>
                    <${InlineJob}
                      origin=${UPDATES_ALL_ORIGIN}
                      state=${state}
                      actions=${actions}
                      keepControl
                    >
                      <button
                        type="button"
                        class="button button--primary"
                        data-action="update-all"
                        ...${describe("Shows a plan to update every mod listed here, then updates them on Confirm (lmm update --all).")}
                        disabled=${applicable.length === 0}
                        onClick=${updateAll}
                      >
                        ${`Update all (${applicable.length})`}
                      </button>
                    <//>
                    <${InlineJob}
                      origin=${UPDATES_BATCH_ORIGIN}
                      state=${state}
                      actions=${actions}
                      keepControl
                    >
                      <button
                        type="button"
                        class="button"
                        data-action="update-selected"
                        ...${describe("Shows a plan to update the ticked mods, then updates them on Confirm (lmm update <mod>).")}
                        disabled=${taken.length === 0}
                        onClick=${updateSelected}
                      >
                        ${
                          // issue 434: the count, so the size of the batch is
                          // known before the confirm modal states it.
                          taken.length === 0
                            ? "Update selected"
                            : `Update ${countOf(taken.length, "mod")}`
                        }
                      </button>
                    <//>
                  `
                }
              </div>
            `
      }
    </div>
  `;
}

// HealthCard carries both halves of the design doc's "last-verify
// timestamp + re-run" (§Mission Control): onReverify is a plain re-fetch of
// /api/v1/health (it also doubles as the I3 CardError retry above), and the
// timestamp is core.VerifyResult.checked_at, the field issue 334 added for
// exactly this line after issue 332 had to carry it.
//
// It renders as an AGE, not a clock time: what a reader needs from it is
// whether the findings below are minutes or days old. checked_at is stamped
// at the START of a verify run (internal/core/verify.go), which is the
// honest anchor - a run that stopped halfway still checked what it checked,
// at that moment.
//
// omitzero on the wire means a hand-built VerifyResult carries no such key
// at all, so the line is omitted rather than rendered as an invalid date.
function HealthCard({
  state,
  findings,
  result,
  relinked = [],
  error,
  onReverify,
  actions,
}) {
  function repair(modID, name) {
    actions.openPlan({
      kind: "verify_fix",
      origin: repairOrigin(modID),
      title: `Repair ${name || modID}`,
      confirmLabel: "Repair",
      options: { mod_filter: modID },
    });
  }

  function repairAll() {
    actions.openPlan({
      kind: "verify_fix",
      origin: HEALTH_REPAIR_ALL_ORIGIN,
      title: "Repair all findings",
      confirmLabel: "Repair all",
      options: {},
    });
  }

  // ONE string, not adjacent interpolations - htm's whitespace collapsing
  // (see conflictLabel below) would fuse "verified" to the age.
  //
  // core.VerifyResult.cached (issue 336) says this answer came from core's
  // memo rather than from a run just now: nothing it fingerprints has moved
  // since checked_at, so the previous verdict still stands. The line says
  // which it is, because "last verified 3 minutes ago" over a memo hit and
  // over a fresh run mean different things to a reader deciding whether to
  // press Re-verify.
  const checked = relativeTime(result?.checked_at);
  const lastVerified = checked
    ? result?.cached
      ? `Unchanged since ${checked}`
      : `Last verified ${checked}`
    : "";

  const coverage = verifyCoverage(result);

  // issue 588: core.VerifyResult.deferred says the check did not walk the
  // game, because a job was changing it - a walk then reads lmm's own
  // half-placed files as someone else's. With the last check's findings to
  // show, they are shown as that, without the controls that act on them
  // (the job may be changing exactly those files); with none, the card is
  // one calm line. Either way the page asks again: main.js re-reads health
  // when a job ends, and on a timer while it stays deferred.
  const deferred = Boolean(result?.deferred);
  if (deferred && findings.length === 0 && !error) {
    return html`
      <div class="card card--health" data-deferred="true">
        <h2 class="card__title">Health</h2>
        <p class="card__meta" data-testid="health-deferred">
          Checking after the current job finishes…
        </p>
      </div>
    `;
  }

  return html`
    <div
      class="card card--health"
      data-deferred=${deferred ? "true" : undefined}
    >
      <h2 class="card__title">
        ${
          // issue 630: findings that are only facts (an overridden mod
          // file) are no warning, and the heading says nothing is wrong.
          !error && findings.length > 0 && findings.every(isInformational)
            ? "Health"
            : `⚠ Health${result ? ` (${result.issues + result.warnings})` : ""}`
        }
      </h2>
      ${
        deferred &&
        !error &&
        html`<p class="card__meta" data-testid="health-deferred">
          ${
            checked
              ? `Showing the last check (${checked}) — a job is changing this game`
              : "Showing the last check — a job is changing this game"
          }
        </p>`
      }
      ${
        !deferred &&
        lastVerified &&
        html`<p class="card__meta" data-testid="health-last-verified">
          ${lastVerified}
        </p>`
      }
      ${
        coverage &&
        html`<p class="card__meta" data-testid="health-coverage">
          ${coverage}
        </p>`
      }
      ${
        // issue 590: what the update check re-linked on its own, said here
        // too - Health is where a moved mod used to read as missing.
        html`<${RelinkedNotes}
          relinked=${relinked}
          testID="health-auto-relinked"
        />`
      }
      ${
        error
          ? html`<${CardError}
              message="Couldn't check health"
              detail=${error}
              onRetry=${onReverify}
            />`
          : html`
              <ul class="card__list">
                ${findings.map(
                  (f, i) => html`
                    <li
                      key=${(f.mod_id || f.status) + "/" + (f.file_id || i)}
                      class="card__row card__row--finding"
                      data-status=${f.status}
                      data-mod=${f.source_id ? `${f.source_id}:${f.mod_id}` : f.mod_id}
                      title=${rowReason(f)}
                    >
                      <span class="card__row-name"
                        >${findingSubject(f)}${
                          f.external &&
                          (f.managed_elsewhere
                            ? html` <span
                                class="badge"
                                data-testid="finding-managed"
                                title=${`Managed by ${f.managed_by || "another program"}`}
                                >Managed</span
                              >`
                            : html` <span
                                class="badge"
                                data-testid="finding-external"
                                >Steam</span
                              >`)
                        }${
                          isInformational(f) &&
                          html` <span
                            class="badge"
                            data-testid="finding-overridden"
                            >Overridden</span
                          >`
                        }${
                          // issue 629: a file in the game folder itself,
                          // beside the executable - not the mod folder.
                          isGameRootFinding(f) &&
                          html` <span
                            class="badge"
                            data-testid="finding-game-root"
                            title="In the game folder, beside the game's executable - not in the mod folder"
                            >Game root</span
                          >`
                        }${
                          // issue 636: a file in the game's Wine/Proton
                          // prefix (Baldur's Gate 3's Mods folder).
                          isPrefixFinding(f) &&
                          html` <span
                            class="badge"
                            data-testid="finding-prefix"
                            title="In the game's Wine/Proton prefix (its AppData folder) - not in the mod folder"
                            >Prefix</span
                          >`
                        }</span
                      >
                      <span
                        class="card__row-detail"
                        title=${f.auth_source ? findingLabel(f) : undefined}
                        >${
                          // issue 582: a refused-for-want-of-a-key row
                          // says only that - the source's error chain is
                          // the title, for whoever wants it.
                          f.auth_source
                            ? f.fixable_reason
                            : codeSpans(findingLabel(f))
                        }</span
                      >
                      ${
                        deferred
                          ? ""
                          : isRestorable(f)
                            ? // issue 683: the mod's files replaced outside
                              // lmm, grouped - Repair never overwrites them,
                              // so the row offers the one flow that does,
                              // after listing every file.
                              html`<${InlineJob}
                                origin=${restoreOrigin(f.source_id, f.mod_id)}
                                state=${state}
                                actions=${actions}
                              >
                                <button
                                  type="button"
                                  class="button button--small"
                                  data-action="restore-replaced"
                                  ...${describe("Puts this mod's own files back where something other than lmm replaced them (lmm mod restore).")}
                                  onClick=${() =>
                                    openRestoreReplaced({
                                      actions,
                                      finding: f,
                                      origin: restoreOrigin(
                                        f.source_id,
                                        f.mod_id,
                                      ),
                                    })}
                                >
                                  Restore lmm's files…
                                </button>
                              <//>`
                            : f.fixable
                              ? html`<${InlineJob}
                                  origin=${repairOrigin(f.mod_id)}
                                  state=${state}
                                  actions=${actions}
                                >
                                  <button
                                    type="button"
                                    class="button button--small"
                                    data-action="repair"
                                    ...${describe("Re-downloads or re-records this mod's damaged files (lmm verify --fix).")}
                                    onClick=${() => repair(f.mod_id, f.mod_name)}
                                  >
                                    Repair
                                  </button>
                                <//>`
                              : isListedNotInstalled(f)
                                ? // issue 687: an entry with no install and
                                  // nothing it waits for - both directions,
                                  // never Repair.
                                  html`<${ListedNotInstalledChoices}
                                    finding=${f}
                                    state=${state}
                                    actions=${actions}
                                  />`
                                : f.status === "mod_path_missing"
                                  ? html`<button
                                      type="button"
                                      class="button button--small"
                                      data-action="set-mod-path"
                                      ...${describe("Opens the game's settings to point lmm at the folder the game loads mods from (lmm game edit).")}
                                      onClick=${() =>
                                        navigate(
                                          modPathEditPath(
                                            state.route.game,
                                            state.route.profile,
                                            state.route.game,
                                          ),
                                        )}
                                    >
                                      Set mod path…
                                    </button>`
                                  : f.status === "catalog_missing" &&
                                      f.successors?.length === 1
                                    ? // issue 590: the one likely new id -
                                      // the same re-link the Updates card offers.
                                      html`<${RelinkSuccessorButton}
                                        sourceID=${f.source_id}
                                        modID=${f.mod_id}
                                        name=${f.mod_name || f.mod_id}
                                        successor=${f.successors[0]}
                                        state=${state}
                                        actions=${actions}
                                      />`
                                    : f.auth_source
                                      ? // issue 582: the source refused for want
                                        // of a key. Go to it - "Not fixable" was
                                        // true of --fix and no help to a person.
                                        html`<${AddAPIKeyButton}
                                          state=${state}
                                          sourceID=${f.auth_source}
                                        />`
                                      : f.status === "loader_stale_log"
                                        ? // issue 501: the finding asks for the
                                          // game to be launched once - so offer it.
                                          html`<${PlayButton}
                                            state=${state}
                                            status=${state.status}
                                            actions=${actions}
                                            action="play-loader"
                                            small
                                          />`
                                        : // issue 585: nothing. "Not fixable: ..."
                                          // said what `lmm verify --fix` would not
                                          // do, which a person here cannot run - the
                                          // finding's own words are what to act on.
                                          ""
                      }
                    </li>
                  `,
                )}
              </ul>
              ${
                !deferred &&
                html`<div class="card__actions">
                  <button
                    type="button"
                    class="button"
                    ...${describe("Checks every installed mod's files again, against the cache and the game folder (lmm verify).")}
                    onClick=${onReverify}
                  >
                    Re-verify
                  </button>
                  <${InlineJob}
                    origin=${HEALTH_REPAIR_ALL_ORIGIN}
                    state=${state}
                    actions=${actions}
                    keepControl
                  >
                    <button
                      type="button"
                      class="button"
                      data-action="repair-all"
                      ...${describe("Shows a plan to repair every finding lmm can fix, then repairs them on Confirm (lmm verify --fix).")}
                      disabled=${!findings.some((f) => f.fixable)}
                      onClick=${repairAll}
                    >
                      Repair all
                    </button>
                  <//>
                </div>`
              }
            `
      }
    </div>
  `;
}

/** verifyCoverage is the Health card's "what was checked" line (issues 460
 * and 429): core.VerifyResult's mods/external/unverified counts, said the way
 * a reader needs them - N Steam Workshop items checked only for presence
 * (lmm never deployed their files), M mods with no recorded file to
 * compare, K mods the profile's collection locks, whose source the full
 * tier does not ask (issue 671). Empty when none applies. One string, for
 * htm's whitespace rule (conflictLabel). */
export function verifyCoverage(result) {
  const external = result?.external ?? 0;
  const unverified = result?.unverified ?? 0;
  const parts = [];
  if (external > 0) {
    parts.push(`${external} tracked from Steam, checked for presence`);
  }
  // issue 684: the mods another program manages - checked the same way.
  const managed = result?.managed_elsewhere ?? 0;
  if (managed > 0) {
    parts.push(`${managed} managed by another program, checked for presence`);
  }
  if (unverified > 0) {
    parts.push(`${unverified} with nothing to compare`);
  }
  // issue 671: the collection's own mods are not asked about - it pins
  // their files and moves them itself.
  const locked = result?.collection_locked ?? 0;
  if (locked > 0) {
    parts.push(
      `${locked} left to the collection, not checked against their source`,
    );
  }
  // issue 672: the mods whose version verify had already confirmed and
  // whose source says they have not changed since.
  const unchanged = unchangedSummary(result?.version_unchanged ?? 0);
  if (unchanged) parts.push(unchanged);
  if (parts.length === 0) return "";
  const mods = result?.mods ?? 0;
  return `${mods} mod${mods === 1 ? "" : "s"} checked: ${parts.join("; ")}`;
}

/** notInstalledCount is how many of the current profile's listed mods have
 * no install behind them - the number `lmm profile apply` exists to bring
 * to zero. Since issue 641 it is read only for a profile that is NOT the
 * active one: the active profile's comes, exactly, from core's drift
 * summary (activeDrift).
 *
 * It is a SUBTRACTION of two documents this route already has, not a third
 * fetch: core.ProfileSummary.mod_count is the profile YAML's own load order
 * (GET /api/v1/status, scoped), and core.ModList carries one row per
 * INSTALLED mod (GET /api/v1/mods). Planning the mutation would answer it
 * exactly, but a plan is a mutation-shaped round trip with a server-side
 * handle and a TTL, and Mission Control renders on every hydrate - so the
 * card is derived, and the PLAN behind "Apply to game…" is what tells the
 * precise truth.
 *
 * The one case the subtraction understates: core.ListMods also lists a mod
 * that is installed but ABSENT from the load order (never silently
 * dropped - internal/core/queries.go), so a profile with one such row AND
 * one uninstalled entry cancels to zero and the card stays away. That is a
 * missing prompt, never a false one, which is the right direction for a
 * surface whose whole contract is "renders only when it has something to
 * say".
 */
function notInstalledCount(state, mods) {
  const profileName = state?.route?.profile;
  const summary = (state?.status?.profiles ?? []).find(
    (p) => p.name === profileName,
  );
  if (!summary) return 0;
  // Issue 440: a ref the document marks off with nothing installed is not
  // something `lmm profile apply` installs - lmm never fetches a disabled
  // mod - so it is not counted here; the card lists it on its own.
  return Math.max(
    0,
    summary.mod_count - (mods?.mods?.length ?? 0) - listedOffRefs(mods).length,
  );
}

/** finishCounts is the route profile's collection items left to finish
 * (issue 660): {left, total} - left from its to-do list (state.todos),
 * else the active profile's drift summary (core.ProfileDrift.unresolved);
 * total the items the collection lists, or the profile's mod count. */
export function finishCounts(state, drift) {
  const profile = state?.route?.profile;
  const todos = state?.todos?.profile === profile ? state.todos : null;
  const summary = (state?.status?.profiles ?? []).find(
    (p) => p.name === profile,
  );
  const left = todos ? (todos.todos?.length ?? 0) : (drift?.unresolved ?? 0);
  const total = todos?.total || summary?.mod_count || left;
  return { left, total };
}

/** isActiveProfile reports whether the profile this route shows is the
 * game's active one - the only profile `lmm profile apply` acts on, and the
 * one GET /api/v1/status reports drift for (issue 641). */
function isActiveProfile(state) {
  const profile = state?.route?.profile;
  return Boolean(profile) && state?.status?.active_profile === profile;
}

/** activeDrift is core.GameStatus.profile_drift for the active profile, or
 * null when it has none (issue 641). */
function activeDrift(state) {
  const drift = state?.status?.profile_drift;
  return drift && drift.profile === state?.route?.profile ? drift : null;
}

/** DRIFT_HEADER leads the card's drift row, as it leads `lmm status
 * --game`'s drift line (cmd/lmm/status.go, driftHeader). */
export const DRIFT_HEADER = "Differs from what is installed: ";

/** DRIFT_REASONS names each core.ProfileDrift count, in the struct's own
 * order, worded as `lmm status --game` words it (cmd/lmm/status.go,
 * driftSummary): [field, one, many]. Both are held to
 * internal/core/testdata/drift_summary.json. */
const DRIFT_REASONS = [
  ["not_installed", "mod not installed", "mods not installed"],
  ["version", "mod at another version", "mods at another version"],
  ["mod_type", "mod of another mod type", "mods of another mod type"],
  ["files", "mod with other files", "mods with other files"],
  [
    "fomod",
    "mod with other installer choices",
    "mods with other installer choices",
  ],
  ["not_enabled", "mod not enabled", "mods not enabled"],
  [
    "unlisted",
    "mod enabled but not in the profile",
    "mods enabled but not in the profile",
  ],
  [
    "switched_off",
    "mod enabled that the profile switches off",
    "mods enabled that the profile switches off",
  ],
  ["overrides", "override changed", "overrides changed"],
];

/** driftCount is every change a drift summary counts. */
function driftCount(drift) {
  return DRIFT_REASONS.reduce((n, [field]) => n + (drift?.[field] ?? 0), 0);
}

/** driftSummary names a drift's reasons with their counts - "2 mods at
 * another version, 1 override changed" - leaving out the fields in skip
 * (the ones the card already says in a sentence of their own). Exported
 * for the browser unit test that pins its wording against the CLI's. */
export function driftSummary(drift, skip = []) {
  return DRIFT_REASONS.filter(
    ([field]) => !skip.includes(field) && (drift?.[field] ?? 0) > 0,
  )
    .map(([field, one, many]) =>
      drift[field] === 1 ? `1 ${one}` : `${drift[field]} ${many}`,
    )
    .join(", ");
}

/** notListedCount is the OTHER direction of the same subtraction (C-3):
 * how many installed rows this profile's load order does not list. It is
 * what `lmm profile sync` brings to zero, where notInstalledCount is what
 * `lmm profile apply` does - the two commands are mirror images, and so are
 * the two numbers. Under-counts for exactly the reason its twin does, and
 * in the same safe direction: a missing prompt, never a false one.
 *
 * DISABLED rows are excluded (issue 378). /api/v1/mods lists every
 * installed row; the profile YAML's load order carries only enabled ones,
 * and core's own PlanProfileSync builds its "to add" bucket from mods
 * "enabled in the DB but absent from the profile". Subtracting the two
 * unfiltered made one disabled mod into one phantom entry, and broke the
 * invariant the paragraph above states in the WRONG direction: the card
 * claimed drift, offered a Sync, and the Sync's own plan came back
 * no_changes - the same "already in sync" the CLI reported at that moment.
 *
 * Exported for the browser unit test that pins exactly that
 * (TestE2E_NotListedCount_IgnoresDisabledRows); nothing else imports it. */
export function notListedCount(state, mods) {
  const summary = (state?.status?.profiles ?? []).find(
    (p) => p.name === state?.route?.profile,
  );
  if (!summary) return 0;
  const enabled = (mods?.mods ?? []).filter((m) => m.enabled).length;
  return Math.max(0, enabled - summary.mod_count);
}

/** nameList names count mods from names (core's first few, in load
 * order): "A", "A and B", "A, B and C", "A, B, C and 2 more" - or "" when
 * there are none to name. Exported for the browser unit test that pins
 * it. */
export function nameList(names, count) {
  const shown = (names ?? []).slice(0, count);
  if (shown.length === 0) return "";
  const more = count - shown.length;
  if (more > 0) return `${shown.join(", ")} and ${more} more`;
  if (shown.length === 1) return shown[0];
  return `${shown.slice(0, -1).join(", ")} and ${shown[shown.length - 1]}`;
}

/** ProfileChoices says, in the card's own text, what each of its buttons
 * would do to the mods the card names (issue 686): the two directions part
 * ways exactly here, and a button's description is only seen once it is
 * hovered or focused. One sentence per drift the card shows, with the
 * direction of each command spelled out. */
function ProfileChoices({
  notInstalled,
  notListed,
  versionCount,
  versions,
  offerApply,
}) {
  const apply = html`<strong>${APPLY_LABEL}</strong>`;
  const sync = html`<strong>${SYNC_LABEL}</strong>`;
  const them = (n) => (n === 1 ? "it" : "them");
  const lines = [];
  if (notInstalled > 0) {
    lines.push(
      offerApply
        ? html`${apply}${` installs ${them(notInstalled)}; `}${sync}${` removes ${them(notInstalled)} from the profile instead.`}`
        : html`${sync}${` removes ${them(notInstalled)} from the profile.`}`,
    );
  } else if (notListed > 0) {
    lines.push(
      offerApply
        ? html`${apply}${` disables ${them(notListed)}; `}${sync}${` adds ${them(notListed)} to the profile instead.`}`
        : html`${sync}${` adds ${them(notListed)} to the profile.`}`,
    );
  }
  if (versions && offerApply) {
    // The mods are named in their own row above; this says what Apply
    // does about them - "also" when the line above already spoke of
    // other mods as "them".
    lines.push(
      lines.length > 0
        ? html`${apply}${` also reinstalls the ${versionCount === 1 ? "mod" : "mods"} at another version, at the ${versionCount === 1 ? "version" : "versions"} the profile names.`}`
        : html`${apply}${` reinstalls ${them(versionCount)} at the ${versionCount === 1 ? "version" : "versions"} the profile names.`}`,
    );
  }
  if (lines.length === 0 && offerApply) {
    lines.push(html`${apply}${" makes what is installed match the profile."}`);
  }
  if (lines.length === 0) return null;
  return html`<div class="profile-choices" data-testid="profile-choices">
    ${lines.map((line) => html`<p class="profile-choices__line">${line}</p>`)}
  </div>`;
}

/** ProfileCard is the design's third attention state (issue 334): the
 * profile and the installed set have drifted apart, and there are exactly
 * two commands that close the gap - `lmm profile apply` pulls the INSTALLS
 * onto what the profile lists, `lmm profile sync` pulls the PROFILE onto
 * what is installed. Which of the two is offered depends on which way the
 * drift runs; Sync is offered either way, because it is the one that can
 * answer both buckets at once. For the active profile, Apply is offered on
 * core's drift summary (issue 641): a hand-edited version, other files,
 * FOMOD choices, a mod type or an override, not only a mod not installed. */
function ProfileCard({
  state,
  finish,
  driftTotal,
  notInstalled,
  notListed,
  listedOff,
  drift,
  active,
  actions,
}) {
  // ONE string rather than three adjacent interpolations: htm collapses
  // JSX-style whitespace between them, which silently fuses "profile" and
  // "is" into "profileis" (the same trap conflictLabel below documents).
  const sentence =
    notInstalled > 0
      ? `${notInstalled} mod${notInstalled === 1 ? "" : "s"} in this profile ${notInstalled === 1 ? "is" : "are"} not installed`
      : notListed > 0
        ? `${notListed} installed mod${notListed === 1 ? "" : "s"} ${notListed === 1 ? "is" : "are"} not in this profile's load order`
        : "";
  // Issue 686: which mods, by name - core names the active profile's
  // (ProfileDrift's *_names); another profile's are only counted.
  const named =
    notInstalled > 0
      ? nameList(drift?.not_installed_names, notInstalled)
      : notListed > 0
        ? nameList(drift?.unlisted_names, notListed)
        : "";
  const offSentence = `${listedOff.length} mod${listedOff.length === 1 ? "" : "s"} in this profile ${listedOff.length === 1 ? "is" : "are"} switched off and not downloaded`;
  // Issue 641: the rest of what an apply would change, named by reason. A
  // reason the sentence above already says is left out of it: the
  // not-installed count always, and the unlisted one when the sentence is
  // the not-listed one. Mods the profile switches off are named either way.
  const driftSkip = ["not_installed"];
  if (notInstalled === 0 && notListed > 0) driftSkip.push("unlisted");
  // Issue 686: mods at another version get a sentence of their own, with
  // their names, rather than a count in the drift row as well.
  const versionCount = drift?.version ?? 0;
  const versions = nameList(drift?.version_names, versionCount);
  if (versions) driftSkip.push("version");
  const versionSentence = versions
    ? `${versionCount} mod${versionCount === 1 ? "" : "s"} ${versionCount === 1 ? "is" : "are"} at another version than the profile names: ${versions}`
    : "";
  const driftLine = drift ? driftSummary(drift, driftSkip) : "";
  // Apply is offered on what the apply plan would do: for the active
  // profile, its drift; for another, the listed mods it lacks (whose plan
  // then says the profile must be switched to first). Issue 660: both
  // without the items left to finish (AttentionCards), which Finish
  // collection resolves - never Apply.
  const offerApply = active ? driftTotal > 0 : notInstalled > 0;
  // Issue 660: the items left to finish count once, on their own.
  const left = finish?.left ?? 0;
  const count =
    (active ? Math.max(driftTotal, notListed) : notInstalled || notListed) +
    listedOff.length +
    left;

  function apply() {
    actions.openPlan({
      kind: "profile_apply",
      origin: PROFILE_APPLY_ORIGIN,
      title: `Apply ${state.route.profile} to the game`,
      confirmLabel: "Apply to game",
      options: { profile: state.route.profile },
    });
  }

  function sync() {
    actions.openPlan({
      kind: "profile_sync",
      origin: PROFILE_SYNC_ORIGIN,
      title: `Update ${state.route.profile} from the game`,
      confirmLabel: "Update profile",
      options: { profile: state.route.profile },
    });
  }

  return html`
    <div class="card card--profile">
      <h2 class="card__title">${`◎ Profile (${count})`}</h2>
      <ul class="card__list">
        ${
          sentence &&
          html`<li class="card__row" data-testid="profile-sentence">
            <span class="card__row-name"
              >${named ? `${sentence}: ${named}` : sentence}</span
            >
          </li>`
        }
        ${
          versionSentence &&
          html`<li class="card__row" data-testid="profile-versions">
            <span class="card__row-name">${versionSentence}</span>
          </li>`
        }
        ${
          driftLine &&
          html`<li class="card__row" data-testid="profile-drift">
            <span class="card__row-name">${DRIFT_HEADER + driftLine}</span>
          </li>`
        }
        ${
          left > 0 &&
          html`<li class="card__row" data-testid="profile-unresolved">
            <span class="card__row-name"
              >${`Collection incomplete: ${left} item${left === 1 ? "" : "s"} left to finish`}</span
            >
          </li>`
        }
        ${
          listedOff.length > 0 &&
          html`<li class="card__row" data-testid="profile-listed-off">
            <span class="card__row-name">${offSentence}</span>
          </li>`
        }
      </ul>
      <${ListedOffList} refs=${listedOff} state=${state} actions=${actions} />
      <${ProfileChoices}
        notInstalled=${notInstalled}
        notListed=${notListed}
        versionCount=${versionCount}
        versions=${versions}
        offerApply=${offerApply}
      />
      <div class="card__actions">
        ${
          (finish?.left ?? 0) > 0 &&
          html`<button
            type="button"
            class="button button--primary"
            data-action="finish-collection"
            ...${describe("Lists the collection's items lmm could not install on its own, and lets you resolve each one (lmm profile finish).")}
            onClick=${() =>
              actions.openFinishCollection({
                game: state.route.game,
                profile: state.route.profile,
                openerSelector: '[data-action="finish-collection"]',
              })}
          >
            ${`Finish collection: ${finish.left} of ${finish.total} need you`}
          </button>`
        }
        ${
          offerApply &&
          html`<${InlineJob}
            origin=${PROFILE_APPLY_ORIGIN}
            state=${state}
            actions=${actions}
          >
            <button
              type="button"
              class="button"
              data-action="apply-profile"
              ...${describe(APPLY_DESCRIPTION)}
              onClick=${apply}
            >
              ${`${APPLY_LABEL}…`}
            </button>
          <//>`
        }
        <${InlineJob}
          origin=${PROFILE_SYNC_ORIGIN}
          state=${state}
          actions=${actions}
        >
          <button
            type="button"
            class="button"
            data-action="sync-profile"
            ...${describe(SYNC_DESCRIPTION)}
            onClick=${sync}
          >
            ${`${SYNC_LABEL}…`}
          </button>
        <//>
        ${
          /* issue 650: a collection imports as a new profile - the other
          way to get a profile into the shape you want. */ ""
        }
        <button
          type="button"
          class="button"
          data-action="import-collection"
          ...${describe(IMPORT_COLLECTION_DESCRIPTION)}
          onClick=${() => actions.openImportCollectionModal()}
        >
          Import collection…
        </button>
      </div>
    </div>
  `;
}

/** The per-card explicit error state: what failed, and a retry that
 * re-fetches just this card's document (main.js's reload actions) - never
 * the whole-page hydrate, so a retry after a slow health check doesn't cost
 * the mods/updates/conflicts reads that already succeeded. */
function CardError({ message, detail, onRetry }) {
  return html`
    <div>
      <p class="card__error">${message}: ${detail}</p>
      <button type="button" class="button button--small" onClick=${onRetry}>
        Retry
      </button>
    </div>
  `;
}

function ConflictsCard({ state, rows, error, onRetry, actions }) {
  // Demo item 9 (unit 6 gate review): "Choose winner…" ("Resolve…" until
  // issue 686) used to always land the reorder modal at the top of the
  // list, same as the library's own plain "Reorder…" - on a long profile the owner had to hunt for the two mods
  // they just clicked about. c.owner is the file's CURRENT deployed
  // provider (this row's own label lists it first, "owner ↔ also_in"),
  // which is what "Reorder here" already scrolls to for a single mod's own
  // row menu (library.js) - the same focusKey here.
  function resolve(c) {
    actions.openReorderModal({
      profileName: state.route.profile,
      focusKey: c.owner.key,
    });
  }

  return html`
    <div class="card card--conflicts">
      <h2 class="card__title">⇄ Conflicts (${rows.length})</h2>
      ${
        error
          ? html`<${CardError}
              message="Couldn't check for conflicts"
              detail=${error}
              onRetry=${onRetry}
            />`
          : html`
              <ul class="card__list">
                ${rows.map(
                  (c) => html`
                    <li key=${deployedKey(c.path, c.root)} class="card__row">
                      <span class="card__row-name" title=${conflictLabel(c)}
                        >${conflictLabel(c)}</span
                      >
                      <span
                        class="mono card__row-detail"
                        title=${deployedPath(c.path, c.root)}
                        >${deployedPath(c.path, c.root)}</span
                      >
                      <button
                        type="button"
                        class="button button--small"
                        data-action="mark-known"
                        ...${describe("Says the winning mod is meant to override the others here, so this conflict is no longer reported (lmm conflicts ack).")}
                        aria-label=${`Mark the conflict on ${deployedPath(c.path, c.root)} as intended`}
                        onClick=${() =>
                          runConflictMark(
                            actions,
                            "mark the conflict as intended",
                            () => actions.markConflictKnown(c),
                          )}
                      >
                        Mark as intended
                      </button>
                      <button
                        type="button"
                        class="button button--small"
                        data-action="resolve"
                        ...${describe("Opens the load order at this file, to choose which mod wins it (lmm profile reorder).")}
                        onClick=${() => resolve(c)}
                      >
                        Choose winner…
                      </button>
                    </li>
                  `,
                )}
              </ul>
              <div class="card__actions">
                <button
                  type="button"
                  class="button"
                  data-action="mark-all-known"
                  ...${describe("Accepts every conflict as it stands: each file's winner is meant to override the others (lmm conflicts ack --all-current).")}
                  onClick=${() =>
                    runConflictMark(
                      actions,
                      "mark the conflicts as intended",
                      () => actions.markAllConflictsKnown(),
                    )}
                >
                  Mark all as intended
                </button>
              </div>
            `
      }
    </div>
  `;
}

/** runConflictMark is the known-conflict controls' shared call (issue 668):
 * a single synchronous write whose row moves once it lands, so a failure
 * becomes a toast - runSkip's shape. */
async function runConflictMark(actions, what, call) {
  try {
    await call();
  } catch (err) {
    actions.pushToast({
      tone: "failure",
      title: `Couldn't ${what}`,
      detail: err?.message ?? String(err),
    });
  }
}

/** KnownConflicts is issue 668's quiet line: "N known conflicts", each named
 * with its contenders and path and an Unmark. Not a card - a conflict marked
 * as intended needs nothing - so it sits under them, after their grid
 * (issue 682), collapsed until opened. */
function KnownConflicts({ rows, actions }) {
  return html`
    <details class="known-conflicts" data-testid="known-conflicts">
      <summary class="known-conflicts__summary">
        ${countOf(rows.length, "known conflict")}
      </summary>
      <ul class="known-conflicts__list">
        ${rows.map(
          (c) => html`
            <li key=${deployedKey(c.path, c.root)} class="known-conflicts__row">
              <span class="known-conflicts__name" title=${conflictLabel(c)}
                >${conflictLabel(c)}</span
              >
              <span
                class="mono known-conflicts__path"
                title=${deployedPath(c.path, c.root)}
                >${deployedPath(c.path, c.root)}</span
              >
              <button
                type="button"
                class="button button--small"
                data-action="unmark-known"
                ...${describe("Reports this conflict again (lmm conflicts unack).")}
                aria-label=${`Unmark the conflict on ${deployedPath(c.path, c.root)}`}
                onClick=${() =>
                  runConflictMark(actions, "unmark the conflict", () =>
                    actions.unmarkConflictKnown(c),
                  )}
              >
                Unmark
              </button>
            </li>
          `,
        )}
      </ul>
    </details>
  `;
}
