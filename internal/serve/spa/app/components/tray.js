// tray.js - the activity bell and the tray it opens
// (docs/plans/2026-08-31-serve-spa-design.md §Jobs: "a top-bar activity
// bell collects running/queued/recent/failed jobs").
//
// The tray is the design's "quick path inline, full path one click away"
// applied to progress: every job the registry still retains, at a glance,
// with each entry expanding to that job's own phase-by-phase event stream.
// Two streams back it, and they are different on purpose - the multiplexed
// session stream (activity.js) keeps the LIST live while the tray is shut,
// and a per-job stream is opened only for the entry someone opened.
//
// Sections are ordered by what needs a person: running, then queued, then
// failures (which carry a next step), then the merely-finished. The design
// enumerates the same four contents; putting failures above successes is
// this file's own call, on the grounds that a tray is opened to find out
// what went wrong far more often than to admire what went right.

import { FillDropZone } from "./filldropzone.js";
import { liveTodosKey, refreshLiveTodos } from "../livetodos.js";
import { html, useEffect, useRef, useState } from "../render.js";
import { describe } from "../describe.js";
import { useMenuPlacement } from "../menuplacement.js";
import { followJob } from "../sse.js";
import {
  appendCollapsed,
  frameFromEvent,
  jobStateLabel,
  jobTitle,
  mutationLabel,
  progressLines,
  progressText,
  progressFraction,
  collectionTallyLabel,
  outcomeLabel,
  resultTallyTone,
} from "../progress.js";
import {
  cachedJobCollection,
  fetchJobResult,
  useJobResultCollection,
  useJobResultFinish,
  useJobResultPurge,
  useJobResultVerify,
  useJobResultFailures,
} from "../jobresult.js";
import {
  DownloadHeadline,
  ErrorDetails,
  ItemFailureList,
  RawError,
} from "./errordetails.js";
import { BatchFailures } from "./batchfailures.js";
import { downloadFailureFor, nextStepFor } from "../failures.js";
import { failureSummary, failuresOf } from "../itemfailures.js";
import { PurgeResultDetails } from "./purgeresult.js";
import { VerifyFixResult } from "./verifyfixresult.js";

// maxStreamedEvents caps what one expanded entry keeps. core's downloader
// emits a DownloadEvent per read - thousands for a large mod - and the
// per-job stream deliberately does NOT coalesce them the way the activity
// stream does (activity.go's gate), because a viewer who opened a job asked
// for everything. Everything, in a browser, still has to be bounded: the
// newest are kept, which is the end a person reads first.
const maxStreamedEvents = 200;

/** needsAttention is a finished job the bell counts until the tray is
 * opened: one that failed, or an automatic job (issue 587) whose batch
 * failed an item - the job itself "succeeded", but no one clicked for it,
 * so nothing else would tell the user an update of theirs did not apply. */
function needsAttention(job, liveTodos) {
  // Issue 660: a collection job whose collection has since been finished
  // (its profile's live list is empty, state.liveTodos) needs nothing more.
  if (collectionFinished(job, liveTodos)) return false;
  if (job.state === "failed") return true;
  // Issue 660: a collection import, update or finish that left items to
  // finish needs the user, whoever started it.
  if (job.state === "succeeded" && (job.tally?.todos ?? 0) > 0) return true;
  return (
    job.origin === "auto" &&
    job.state === "succeeded" &&
    (job.tally?.failed ?? 0) > 0
  );
}

/** leftToFinish reports whether job is a collection job that left items
 * to finish (issue 660): a collection import, update or finish whose tally
 * counts them, or a finish that failed with an item left. */
function leftToFinish(job) {
  if (job.state === "succeeded") return (job.tally?.todos ?? 0) > 0;
  return job.state === "failed" && job.kind === "collection_finish";
}

/**
 * useCollectionsLeft keeps what the bell needs to stop counting a
 * collection job once its collection is finished (issue 660): each such
 * job's result read (which names the profile) and that profile's live
 * to-do list (state.liveTodos), re-read whenever a job ends. A page that
 * did not start the job - or was reloaded since - knows neither otherwise.
 */
function useCollectionsLeft(jobs, actions) {
  const [, setReads] = useState(0);
  const pending = jobs.filter(leftToFinish);
  const key = jobs.map((j) => `${j.id}:${j.state}`).join(",");
  useEffect(() => {
    if (pending.length === 0) return undefined;
    let live = true;
    Promise.all(pending.map((job) => fetchJobResult(job.id))).then(() => {
      if (!live) return;
      const seen = new Set();
      for (const job of pending) {
        const collection = cachedJobCollection(job.id);
        const at = liveTodosKey(job.game, collection?.profile);
        if (!job.game || !collection?.profile || seen.has(at)) continue;
        seen.add(at);
        // One read per list, shared by every entry of that collection (the
        // tray's rows count from what it notes). A 404 - the profile was
        // deleted or renamed - is nothing left to finish.
        // Noted whether or not this effect has been cleaned up since: the
        // count is the page's (a store write), not this render's, and a
        // re-run that joins the same read must not lose it.
        refreshLiveTodos(job.game, collection.profile, (game, doc) =>
          actions?.noteTodos?.(game, doc),
        );
      }
      setReads((n) => n + 1);
    });
    return () => {
      live = false;
    };
  }, [key]);
}

/** liveTodoCount is how many items the collection a job left to finish
 * has left now, as last read (state.liveTodos), or undefined when that is
 * not known: the job's count of its collection (its result, read) names
 * the profile, and the job its game. */
function liveTodoCount(
  job,
  liveTodos,
  collection = cachedJobCollection(job.id),
) {
  if (!collection?.profile) return undefined;
  return liveTodos?.[liveTodosKey(job.game, collection.profile)];
}

/** collectionFinished reports whether job left a collection's items to
 * finish that are all finished now (issue 660). */
function collectionFinished(job, liveTodos) {
  const collection = cachedJobCollection(job.id);
  if (!collection || (collection.todos ?? 0) === 0) return false;
  return liveTodoCount(job, liveTodos, collection) === 0;
}

/** newestFailureEnd is the latest ended_at, in epoch milliseconds, among the
 * failed jobs - 0 when none has a readable one. Date.parse of a missing
 * ended_at is NaN, which Math.max would poison; it is skipped instead. */
function newestFailureEnd(jobs, liveTodos) {
  let newest = 0;
  for (const job of jobs) {
    if (!needsAttention(job, liveTodos)) continue;
    const ended = Date.parse(job.ended_at);
    if (ended > newest) newest = ended;
  }
  return newest;
}

/**
 * ActivityBell is the top bar's job surface: a badge that counts, and the
 * tray beneath it.
 *
 * The badge counts what is HAPPENING (running and queued jobs). When
 * nothing is happening it falls back to counting failures the user has not
 * opened the tray since (an automatic job with a failed item among them) - because a finished-but-failed deploy that leaves
 * a silent bell is exactly the outcome a bell exists to prevent.
 */
export function ActivityBell({
  state,
  deepLinkJob,
  open,
  onOpen,
  onClose,
  actions,
}) {
  const jobs = state.jobsIndex ?? [];
  // The watermark is app-level (store.js: activityAckedAt), shared by every
  // bell that is ever mounted - see issue 537.
  const acknowledgedAt = state.activityAckedAt ?? 0;
  useCollectionsLeft(jobs, actions);

  const active = jobs.filter((job) => job.state === "running");
  const unseenFailures = jobs.filter(
    // Date.parse(undefined) is NaN, and NaN > acknowledgedAt is false - the
    // honest default for a job whose ended_at cannot be read. An "|| 0"
    // fallback here would parse as "0", which V8 reads as 2000-01-01, a
    // large positive timestamp that always reads as "unseen".
    (job) =>
      needsAttention(job, state.liveTodos) &&
      Date.parse(job.ended_at) > acknowledgedAt,
  );
  const count = active.length || unseenFailures.length;
  const tone = active.length > 0 ? "active" : "failed";

  function toggle() {
    if (open) {
      onClose();
      return;
    }
    // Acknowledge by the SERVER's finish time of the newest failure on
    // show, not by the client's clock: a skewed browser clock would
    // otherwise swallow (ahead) or resurrect (behind) failures.
    const newest = newestFailureEnd(jobs, state.liveTodos);
    if (newest > acknowledgedAt) actions?.acknowledgeActivity?.(newest);
    onOpen();
  }

  return html`
    <div class="picker activity-bell">
      <button
        type="button"
        class="button button--quiet picker__trigger activity-bell__trigger"
        data-picker="activity"
        aria-label=${`Activity (${count})`}
        aria-haspopup="true"
        aria-expanded=${open ? "true" : "false"}
        onClick=${toggle}
      >
        🔔${
          count > 0 &&
          html`<span class="activity-bell__count activity-bell__count--${tone}"
            >${count}</span
          >`
        }
      </button>
      ${
        open &&
        html`<${ActivityTray}
          state=${state}
          jobs=${jobs}
          deepLinkJob=${deepLinkJob}
          actions=${actions}
        />`
      }
    </div>
  `;
}

/** ActivityTray renders the retained jobs, grouped by what they need. */
function ActivityTray({ state, jobs, deepLinkJob, actions }) {
  // The expanded entry starts at whatever ?job= named (the deleted
  // /jobs/{id} page's 301 target, spa.go), and follows it if the URL
  // changes underneath an open tray.
  const [expanded, setExpanded] = useState(deepLinkJob || "");
  const menuRef = useMenuPlacement();
  useEffect(() => {
    if (deepLinkJob) setExpanded(deepLinkJob);
  }, [deepLinkJob]);

  // A job's label needs its latest frame as well as its summary: a summary
  // is only refreshed at the job's start and end, so the frame is what says
  // a running job has actually started working (progress.js).
  const labelOf = (job) => jobStateLabel(job, state.jobProgress?.[job.id]);
  const running = jobs.filter((j) => labelOf(j) === "running");
  const queued = jobs.filter((j) => labelOf(j) === "queued");
  const failed = jobs.filter((j) => j.state === "failed");
  const done = jobs.filter((j) => j.state === "succeeded");
  const missingDeepLink =
    deepLinkJob && !jobs.some((job) => job.id === deepLinkJob);

  const section = (title, rows) =>
    rows.length > 0 &&
    html`
      <li class="tray__section">
        <p class="tray__section-title">${title} (${rows.length})</p>
        <ul class="tray__rows">
          ${rows.map(
            (job) => html`
              <${TrayRow}
                key=${job.id}
                job=${job}
                frame=${state.jobProgress?.[job.id]}
                position=${state.jobPositions?.[job.id]}
                expanded=${expanded === job.id}
                onToggle=${() => setExpanded(expanded === job.id ? "" : job.id)}
                actions=${actions}
                liveTodos=${state.liveTodos}
              />
            `,
          )}
        </ul>
      </li>
    `;

  return html`
    <ul class="picker__menu tray" ref=${menuRef}>
      ${
        state.activityError &&
        html`<li class="tray__error">
          ${state.activityError} — reload to reconnect.
        </li>`
      }
      ${
        missingDeepLink &&
        html`<li class="tray__error">
          That job is no longer retained; the tray keeps the most recent ones
          only.
        </li>`
      }
      ${
        jobs.length === 0 && !state.activityError
          ? html`<li class="tray__empty">No activity yet.</li>`
          : html`
              ${section("Running", running)} ${section("Queued", queued)}
              ${section("Failed", failed)} ${section("Recent", done)}
            `
      }
    </ul>
  `;
}

/** TrayRow is one job: what it is, how it is going, and - once expanded -
 * everything it has said. */
function TrayRow({
  job,
  frame,
  position,
  expanded,
  onToggle,
  actions,
  liveTodos,
}) {
  const label = jobStateLabel(job, frame);
  // Issue 664: an update's step is placed within its batch position.
  const fraction = progressFraction(frame, position);
  // I3, unit 6 fix wave: see jobprogress.js's identical use for why
  // "succeeded" alone can lie about a batch that applied nothing. The tally
  // is the summary's own (issue 364).
  const tally = job.tally ?? null;
  const purgeResult = useJobResultPurge(job.id, job.state);
  const repairResult = useJobResultVerify(job.id, job.state);
  const batchFailures = useJobResultFailures(job.id, job.state);
  // Issue 660: the profile a collection job left items to finish in, and
  // its count of its collection ("Recorded 1 of 3 mods; 2 need you").
  const finish = useJobResultFinish(job.id, job.state);
  const collection = useJobResultCollection(job.id, job.state);
  // Its collection's live list - read by the bell (useCollectionsLeft)
  // whenever a job ends: the entry offers Finish collection, with the
  // count left now, only while one is.
  const leftNow = finish ? liveTodoCount(job, liveTodos, finish) : undefined;
  const finishLeft = leftNow ?? finish?.todos ?? 0;
  const fillTarget =
    job.kind === "profile_import" &&
    job.state === "succeeded" &&
    (job.tally?.skipped ?? 0) > 0
      ? (actions.fillTargetFor?.(job.id) ?? null)
      : null;
  const finished = finish && leftNow === 0;
  const tone =
    job.state === "succeeded" && tally
      ? finished
        ? "succeeded"
        : resultTallyTone(tally)
      : job.state;
  // A finished collection's entry reads as a clean one ("Recorded 40
  // mods"): what it left to finish is done.
  const outcome =
    job.state !== "succeeded"
      ? ""
      : finished
        ? collectionTallyLabel({ ...collection, todos: 0 })
        : outcomeLabel(tally, collection);
  const stateText = outcome || label;

  return html`
    <li class="tray__row" data-job=${job.id} data-state=${label}>
      <button
        type="button"
        class="menu-item tray__summary"
        aria-expanded=${expanded ? "true" : "false"}
        onClick=${onToggle}
      >
        <span class="tray__kind" data-origin=${job.origin || null}
          >${
            job.origin === "auto"
              ? mutationLabel(job.kind, job.origin)
              : jobTitle(job.kind, {
                  collection: actions?.jobIsCollection?.(job.id) ?? false,
                })
          }</span
        >
        <span class="tray__state tray__state--${tone}">${stateText}</span>
        <span class="tray__caret">${expanded ? "▾" : "▸"}</span>
      </button>

      ${
        // Gated on the COMPUTED label, not the raw registry state: a queued
        // job is also in state "running" (jobStateLabel's heuristic - core
        // has no "queued" state of its own), and a queued row rendering an
        // indeterminate bar captioned "Working…" under the "Queued" heading
        // would be lying about what is actually happening.
        label === "running" &&
        html`
          <div class="tray__progress">
            <div
              class="job-progress__bar ${fraction === null ? "job-progress__bar--indeterminate" : ""}"
            >
              <div
                class="job-progress__fill"
                style=${fraction === null ? "" : `width: ${Math.round(fraction * 100)}%`}
              ></div>
            </div>
            <${TrayDetail} frame=${frame} />
          </div>
        `
      }
      ${job.state === "failed" && html`<${FailureNextStep} job=${job} actions=${actions} />`}
      ${
        finishLeft > 0 &&
        html`<div class="form-actions tray__finish">
          <button
            type="button"
            class="button button--small"
            data-action="finish-collection"
            data-job=${job.id}
            onClick=${() =>
              actions.openFinishCollection?.({
                game: job.game,
                profile: finish.profile,
                at: job.profile,
              })}
          >
            ${`Finish collection (${finishLeft})…`}
          </button>
        </div>`
      }
      <${PurgeResultDetails} result=${purgeResult} />
      <${VerifyFixResult} outcome=${repairResult} />
      <${BatchFailures} failures=${batchFailures} actions=${actions} />
      ${
        // Issue 608: a collection import that saved mods pending (the
        // account is not served downloads) offers the drop zone for the
        // files the user downloads by hand, on its own result.
        fillTarget &&
        html`<${FillDropZone}
          profile=${fillTarget.profile}
          game=${fillTarget.game}
          actions=${actions}
        />`
      }
      ${
        // I1, unit 8 gate review: a count alone ("1 skipped") leaves the
        // reader to guess, and a lock refusal is not a guessable outcome.
        // The engine's own refusal sentence is rendered here, unexpanded,
        // beside the tally that counts it - the CLI prints the same fact as
        // "1 locked mod(s) not applied: Mod A - unlock to update", and the
        // web UI said nothing at all before this.
        (tally?.skipped_notes ?? []).length > 0 &&
        html`
          <ul class="tray__skips" data-job=${job.id}>
            ${tally.skipped_notes.map(
              (note) => html`<li key=${note} class="tray__skip">${note}</li>`,
            )}
          </ul>
        `
      }
      ${
        // issue 590: an automatic re-link says what moved, as the Updates
        // card does - the tally alone ("1 re-linked") names no mod.
        (tally?.notes ?? []).length > 0 &&
        html`
          <ul class="tray__notes" data-job=${job.id}>
            ${tally.notes.map(
              (note) => html`<li key=${note} class="tray__note">${note}</li>`,
            )}
          </ul>
        `
      }
      ${expanded && html`<${JobEventStream} jobID=${job.id} />`}
    </li>
  `;
}

/**
 * TrayDetail is a running row's progress text, on two lines that keep one
 * size for the whole job (issue 670, issue 665's cause in the tray): what is
 * happening and where ("Downloading · <mod> · 12 of 40"), then what moves
 * within it ("42% of 118 MB", or the event's own words). The text changes
 * with every frame and the tray hangs from the top bar, so a line that grew
 * the tray, or wrapped, moved everything under it several times a second.
 * Each line ends in an ellipsis when it is too long, with its whole text in
 * its title; the second is kept, empty and hidden from assistive technology,
 * when there is nothing to put on it.
 */
function TrayDetail({ frame }) {
  const [where, doing] = progressLines(frame);
  const first = where || "Working…";
  return html`
    <div class="tray__lines">
      <span class="tray__detail" title=${first}>${first}</span>
      <span
        class="tray__detail"
        title=${doing || null}
        aria-hidden=${doing ? null : "true"}
      >
        ${doing}
      </span>
    </div>
  `;
}

/**
 * OverwriteButton renders nextStepFor's affordance alone (I3/I4, unit 5 fix
 * wave) - the busy-toggling button without the failure message/details
 * FailureNextStep always pairs it with in the tray. jobprogress.js's own
 * inline chip (I4: the search page has no tray to fall back on) needs just
 * the button beside the row's own "Failed: ..." text, which would otherwise
 * say the same thing twice.
 *
 * Disabled, with a title explaining why, when actions.canRetryInstallOverwrite
 * says the request behind this job can no longer be reconstructed (I3: a
 * page reload outlives installRequests, main.js's only record of what to
 * re-plan) - never a button that silently does nothing when clicked.
 */
export function OverwriteButton({ job, actions }) {
  const step = nextStepFor(job);
  const [busy, setBusy] = useState(false);
  if (!step) return null;

  const fomod = step.action === "fomod";
  const retryable = fomod
    ? actions.canAnswerFomod(job.id)
    : actions.canRetryInstallOverwrite(job.id);

  async function fire() {
    if (fomod) {
      // issue 615: the wizard opens; its Finish re-posts the job.
      actions.answerFomod(job);
      return;
    }
    setBusy(true);
    try {
      await actions.retryInstallOverwrite(job.id);
    } finally {
      setBusy(false);
    }
  }

  return html`
    <button
      type="button"
      class="button button--small"
      data-action=${step.action}
      disabled=${busy || !retryable}
      ...${describe(
        retryable
          ? step.description
          : "This retry must be started from a fresh install attempt.",
      )}
      onClick=${fire}
    >
      ${busy ? "Overwriting…" : step.label}
    </button>
  `;
}

/**
 * FailureNextStep renders a failed job's envelope and the next step it
 * implies (design doc §Jobs: "failures with their next step inline - a
 * conflict shows Overwrite? right in the tray").
 *
 * WHICH step is failures.js's decision, taken from the envelope's typed
 * details; this component only renders it. The details themselves are shown
 * in full whether or not they imply an action, because a failure whose
 * reason is hidden is the one thing worse than a failure with no next step.
 */
function FailureNextStep({ job, actions }) {
  const envelope = job.error ?? {};
  // Issue 535: a download its source refuses leads with what that means,
  // and the engine's own text moves into a collapsed "Details" - the inline
  // readout's rule (jobprogress.js), here too.
  const download = downloadFailureFor(envelope.details);
  // Issue 655: a failure naming several mods leads with how many, then one
  // line per mod; the engine's joined text moves into "Details", as a
  // download's does. Everything else a failure offers stays: the next step
  // (OverwriteButton - "Answer installer…" for a FOMOD question), and the
  // details' own shape (a loader's setup steps, the question's summary, a
  // download's page) - only the generic document view of a result whose
  // failures are already listed is left out.
  const items = failuresOf(job);
  const listed = items.length > 0;
  const headed = Boolean(download?.manual);

  return html`
    <div class="tray__failure">
      <p class="tray__failure-message">
        ${
          headed
            ? html`<${DownloadHeadline}
                failure=${download}
                actions=${actions}
              />`
            : listed
              ? failureSummary(items)
              : (envelope.error ?? "failed")
        }
      </p>
      <${ItemFailureList} items=${items} />
      <${OverwriteButton} job=${job} actions=${actions} />
      <${ErrorDetails}
        details=${envelope.details}
        actions=${actions}
        headed=${headed}
        noDocument=${listed}
      />
      ${(headed || listed) && html`<${RawError} text=${envelope.error} />`}
    </div>
  `;
}

/**
 * JobEventStream is the "full path one click away": one job's own events,
 * from GET /api/v1/jobs/{id}/events.
 *
 * Opened only while the entry is expanded, and closed on collapse - the
 * effect's cleanup is what guarantees that, and without it a tray opened
 * and closed a few times would leave a stream per expansion attached to the
 * server for the life of the tab. A finished job replays its retained ring
 * and terminates immediately, which is why this works for history as well
 * as for live progress.
 */
function JobEventStream({ jobID }) {
  const [events, setEvents] = useState([]);
  const [ended, setEnded] = useState(false);
  // seq gives every arriving event a stable key: two identical download
  // ticks are genuinely equal as data, so nothing in the payload can key
  // them apart.
  const seq = useRef(0);

  useEffect(() => {
    setEvents([]);
    setEnded(false);
    return followJob(jobID, {
      onEvent: (event) => {
        // A verify event that is only a healthy file's tick has nothing to
        // say (frameFromEvent): it would bury the repairs under thousands
        // of "ok" lines.
        const frame = frameFromEvent(event);
        if (!frame) return;
        // Issue 660: one line per item, its latest (appendCollapsed).
        setEvents((previous) =>
          appendCollapsed(previous, { key: ++seq.current, frame }).slice(
            -maxStreamedEvents,
          ),
        );
      },
      onDone: () => setEnded(true),
    });
  }, [jobID]);

  return html`
    <ol class="tray__events" data-job=${jobID}>
      ${events.map(
        (entry) => html`
          <li key=${entry.key} class="tray__event">
            ${progressText(entry.frame)}
          </li>
        `,
      )}
      ${
        events.length === 0 &&
        html`<li class="tray__event tray__event--empty">
          ${ended ? "This job reported no events." : "Waiting for events…"}
        </li>`
      }
    </ol>
  `;
}
