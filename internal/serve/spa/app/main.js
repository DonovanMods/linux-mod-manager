// main.js - the SPA entry point the shell loads as a module.
//
// It wires the router, the store, the theme and the API client into one
// render loop, and mounts the root component over the shell's placeholder.

import { render } from "./render.js";
import { html } from "./render.js";
import { App } from "./components/app.js";
import { createStore, writeActivityAck } from "./store.js";
import { createSliceFence } from "./slicefence.js";
import {
  parseLocation,
  onRouteChange,
  navigate,
  contextPath,
  documentTitle,
  modPageKey,
} from "./router.js";
import { currentTheme, setTheme } from "./theme.js";
import { installTooltips } from "./tooltip.js";
import { coldIndexNotice } from "./indexnotice.js";
import {
  get,
  scoped,
  plan as planMutation,
  startJob,
  startToggle as startToggleJob,
  setModLock as apiSetModLock,
  skipModUpdate as apiSkipModUpdate,
  markConflictsKnown as apiMarkConflictsKnown,
  unmarkConflictsKnown as apiUnmarkConflictsKnown,
  unskipModUpdate as apiUnskipModUpdate,
  skipAllUpdates as apiSkipAllUpdates,
  unskipAllUpdates as apiUnskipAllUpdates,
  dismissUpdateNotices as apiDismissUpdateNotices,
  clearModLock as apiClearModLock,
  setModUpdatePolicy as apiSetModUpdatePolicy,
  setModConvert as apiSetModConvert,
  setModManagedElsewhere as apiSetModManagedElsewhere,
  clearModManagedElsewhere as apiClearModManagedElsewhere,
  setModCategory as apiSetModCategory,
  getModDetail,
  getModFiles,
  getModVersions,
  search as apiSearch,
  searchCollections as apiSearchCollections,
  uploadArchive,
  deleteUpload,
  maxUploadBytes,
  ApiError,
  NoAnswerError,
  launchGame as apiLaunchGame,
  jobStatus,
} from "./api.js";
import { fomodQuestionFor, mergeQuestions } from "./fomod.js";
import { failuresOf } from "./itemfailures.js";
import { conflictPairs } from "./conflicts.js";
import { DEPLOY_ORIGIN } from "./components/topbar.js";
import { PLAY_NOT_ACTIVE_REASON } from "./components/playbutton.js";
import { updateFromFileInputID } from "./components/updatefromfile.js";
import { copyReplaces } from "./components/plan_mod_copy.js";
import { openRestoreReplaced } from "./components/plan_mod_restore.js";
import { importSwitches } from "./components/plan_profile_import.js";
import {
  fetchJobResult,
  readoutHasNextStep,
  resultMayHoldNextStep,
} from "./jobresult.js";
import {
  deferredHealthRetryMillis,
  detachedProgressDelayMillis,
  succeededOriginReleaseMillis,
  holdSucceededReadouts,
  toastDismissMillis,
  unreadRereadDelayMillis,
} from "./timers.js";
import {
  collectionTallyLabel,
  isCollectionTally,
  jobTitle,
  outcomeLabel,
  resultTallyTone,
} from "./progress.js";
import { resolveGamePath } from "./navigation.js";
import { hydratedTodos, liveTodosKey } from "./livetodos.js";
import { RELEVANCE, effectiveSort, knownSort } from "./searchsort.js";
import { COLLECTIONS, MODS, knownSearchType } from "./searchtype.js";
import {
  connectActivity,
  isOriginMounted,
  mountedOriginsSnapshot,
  onOriginLeft,
  registerOrigin,
} from "./activity.js";
import {
  createToggleLedger,
  modToggleOrigin,
  toggleEntryInContext,
} from "./toggleack.js";

const store = createStore();
const root = document.getElementById("app");

// The shell's own placeholder (index.html's "Loading…" paragraph) is plain
// static markup Preact does not own. Preact's render() diffs its vnode tree
// against what IT previously rendered into a container - on the very first
// call there is nothing to diff against, so it simply inserts its output
// alongside whatever is already there rather than replacing it. Clearing
// the container once, before that first render, is what makes main.js the
// sole owner of #app from here on; every render after this one is a normal
// Preact-to-Preact diff and needs no further help.
root.replaceChildren();

function draw() {
  render(
    html`<${App}
      state=${store.get()}
      onThemeChange=${() => draw()}
      actions=${actions}
    />`,
    root,
  );
}

/** Unwraps a Promise.allSettled result, or null for a rejected one - a
 * failure in any ONE of Mission Control's four supplementary documents must
 * not blank the three that loaded fine. */
function settled(result) {
  return result.status === "fulfilled" ? result.value : null;
}

/** The message half of a settled() null - undefined for a fulfilled result,
 * so a component can tell "loaded, nothing to report" from "the fetch
 * failed" without inspecting the raw PromiseSettledResult itself. */
function failureMessage(result) {
  if (result.status === "fulfilled") return null;
  const err = result.reason;
  return err instanceof Error ? err.message : String(err);
}

/**
 * Redirects away from the chooser when it has nowhere real to choose from:
 * a single configured game, or one explicitly marked default among several
 * (docs/plans/2026-08-31-serve-spa-design.md §Information architecture: "/
 * -> game chooser (or redirect to the single/default game)"). The target
 * profile is resolved the same way the top bar's game picker resolves one
 * (resolveGamePath); a game with no active profile yet is left for the
 * chooser to render rather than routed into a context that can't resolve.
 */
async function maybeRedirectFromChooser(games) {
  const list = games ?? [];
  const target = list.length === 1 ? list[0] : list.find((g) => g.is_default);
  if (!target) return;

  const path = await resolveGamePath(target.id).catch(() => null);
  if (path) navigate(path, { replace: true });
}

// hydrateSeq is the fence every route-scoped write in this module passes
// before it lands (C-1, epic live review).
//
// hydrate() is not the only thing that starts one: onJobDone re-hydrates on
// every completed job, reading the route at THAT instant, while the profile
// picker's own navigate is deferred to a microtask - so a confirmed switch
// leaves two hydrations racing, one under the profile being left and one
// under the profile moved to, both writing the same four store slots. The
// store belonged to whichever settled last, which meant Mission Control
// could render the previous profile's mods, updates, health and conflicts
// under the new profile's URL: the wrong-context bug class path-based
// routing exists to prevent, re-entering through the store instead of the
// URL.
//
// A monotonic counter rather than a route-key comparison, for the case a
// route key cannot see: TWO hydrations of the SAME route (a job completing
// while a slice retry is in flight) are equally capable of landing out of
// order, and only the newest one's answer is current. Claiming a number
// invalidates every claim before it, whatever route it was made for.
let hydrateSeq = 0;

/** beginHydration claims the next fence number, invalidating every write
 * still in flight behind an older one. */
function beginHydration() {
  hydrateSeq += 1;
  return hydrateSeq;
}

/** isCurrentHydration reports whether seq is still the newest claim - the
 * check a slice reload (which claims no number of its own) makes so a route
 * change during its fetch drops its answer rather than writing another
 * context's document into the store. */
function isCurrentHydration(seq) {
  return seq === hydrateSeq;
}

// slices is the SECOND fence, and it answers what hydrateSeq structurally
// cannot (issue 370).
//
// hydrateSeq is about the ROUTE: it drops an answer fetched for a context
// nobody is looking at any more. It says nothing about two loads of the
// SAME slice for the SAME route, which is what a user clicking twice
// produces - a row's Enabled checkbox re-hydrates the route while another
// row's Lock reloads the library - and under the route fence alone both
// commit, so the OLDER answer could land last and put the pre-lock library
// back. slicefence.js makes each load claim its slices when it ISSUES its
// requests and commit only the ones it is still the newest claim on.
//
// The two are independent and both apply: a write passes the route fence
// first (is this context still on screen at all) and the per-key fence
// second (is this still the freshest answer for each slice).
const slices = createSliceFence(store);

// docStamps records the claim stamp of the newest library document written
// (issue 454 N1): the full mod page holds a second, independently read
// source of a mod's enabled flag (its files report), and a page that kept
// an older library document after a failed read has to be able to tell
// which of the two is fresher.
slices.onCommit((key, write) => {
  if (key !== "mods" || write.error) return;
  store.set({ docStamps: { ...store.get().docStamps, mods: write.stamp } });
});

/** commitSlices writes into the store under BOTH fences: `patch` names
 * top-level store slices and `errors` names fetchErrors entries, and each
 * lands only while the route fence still holds AND `claim` is still the
 * newest claim on its key. The return value is the ROUTE fence's answer -
 * "is this context still on screen", the question every caller branches on
 * (a caller with more work to do stops rather than keep fetching for a
 * route nobody is looking at) - so it is not lowered merely because one
 * slice was superseded by a fresher load of that slice. */
function commitSlices(seq, claim, patch, errors) {
  if (!isCurrentHydration(seq)) return false;
  slices.commit(claim, patch, errors);
  return true;
}

/**
 * Loads the documents the current route needs.
 *
 * A failed load is put in the store rather than thrown: the shell is
 * already on screen, and an unreachable endpoint should say so in place,
 * not blank the page. The chooser and home routes both need the full,
 * UNSCOPED game list (the chooser to render its cards, home for the top
 * bar's game picker) alongside whatever status the route itself is scoped
 * to - two cheap reads rather than one endpoint trying to answer both
 * questions.
 *
 * rehydrate is true for the re-reads a finished (or lost) job triggers on the
 * route already on screen, as opposed to arriving on it: the search page
 * then keeps the page, filters, tags and sort it is showing instead of going
 * back to an unfiltered page 0 (issues 503, 506).
 */
async function hydrate(route, { rehydrate = false } = {}) {
  const seq = beginHydration();
  // A pending re-read of deferred health belongs to the page it was armed
  // on; the reads below arm a fresh one if this route's answer is deferred.
  cancelDeferredHealthRetry();
  // A read that can settle this context's toggle requests begins here - the
  // status pair below is part of it (toggleack.js#rereading).
  toggles.rereading(route);

  if (route.view === "chooser") {
    const claim = slices.claim(["status", "games"]);
    try {
      const status = await get("/api/v1/status");
      if (
        !commitSlices(
          seq,
          claim,
          { status, games: status.games, error: null },
          {},
        )
      )
        return;
    } catch (err) {
      const message = err instanceof ApiError ? err.message : String(err);
      commitSlices(
        seq,
        claim,
        { status: null, games: null, error: message },
        {},
      );
      return;
    }
    await maybeRedirectFromChooser(store.get().games);
    return;
  }

  const context = { game: route.game, profile: route.profile };
  // The full mod page reads (and writes) the same slices for its own
  // context, so arriving on one drops another context's just the same.
  if ((route.view === "home" || route.view === "mod") && !rehydrate) {
    dropStaleHomeSlices(context);
  }
  const statusClaim = slices.claim(["status", "games"]);
  try {
    const [status, allStatus] = await Promise.all([
      get(scoped("/api/v1/status", context)),
      get("/api/v1/status"),
    ]);
    const committed = commitSlices(
      seq,
      statusClaim,
      { status, games: allStatus.games, error: null },
      { status: null },
    );
    if (!committed) return;
  } catch (err) {
    const message = err instanceof ApiError ? err.message : String(err);
    // A RE-hydrate (main.js's onJobDone runs this on every job completion,
    // not just a route change) that fails must not blank a page that
    // already has a status - that would take the inline outcome and the
    // tray down with it over a fetch that has nothing to do with either.
    // The fatal `error` slice is reserved for the FIRST load, where there
    // is nothing on screen yet to protect (the I3 rule, applied here).
    //
    // Issue 454 N2: and it must not skip the view's own reads either. The
    // library read below is what settles a toggle request (toggleack.js);
    // returning here left one waiting out its whole deadline and then
    // blaming a server that had answered at once.
    if (!store.get().status) {
      commitSlices(
        seq,
        statusClaim,
        { status: null, games: null, error: message },
        {},
      );
      return;
    }
    if (!commitSlices(seq, statusClaim, {}, { status: message })) return;
  }

  if (route.view === "mod") {
    await hydrateModPage(route, context, seq);
    return;
  }
  if (route.view === "search") {
    await runSearchPage(searchPageEntry(route, rehydrate));
    return;
  }
  if (route.view !== "home") return;

  // The jobs index is NOT fetched here: GET /api/v1/events opens with a
  // snapshot of every retained job and maintains it from there
  // (activity.js), so a per-route poll could only ever disagree with the
  // live stream about what the machine is doing.
  //
  // Issue 583: each document is committed the moment IT answers, not once
  // the slowest has. The update check and the verify behind the Health
  // card walk the profile's mods against their sources and took up to
  // twelve seconds on a real setup, while the library answered in three
  // milliseconds - and until the slowest answered, nothing changed on
  // screen at all. (A context change has already dropped the previous
  // context's documents: dropStaleHomeSlices, above.)
  const homeClaim = slices.claim([
    "mods",
    "updates",
    "health",
    "conflicts",
    "snapshots",
    "todos",
  ]);
  const load = (key, path, opts) =>
    loadSlice(seq, homeClaim, key, path, context, {
      ...opts,
      // A failure here is the slice's answer (a card's explicit error
      // state), so the document it replaces goes with it.
      dropOnFailure: true,
    });
  await Promise.all([
    load("mods", "/api/v1/mods"),
    load("updates", "/api/v1/updates", { progress: true }),
    load("health", "/api/v1/health", { progress: true }),
    load("conflicts", "/api/v1/conflicts"),
    // issue 350: the Snapshots card's own read. Fetched here rather than
    // lazily on card mount for the reason every other card's document
    // is - one hydrate, one set of fetchErrors, and a card that can
    // tell "no snapshots" from "couldn't list them".
    load("snapshots", "/api/v1/snapshots"),
    // issue 660: the route profile's collection items left to finish, for
    // the Profile card's "Finish collection" - not one of the loads the
    // page names while it waits (TRACKED_LOADS): the card shows it when
    // it has something to say.
    route.profile &&
      load(
        "todos",
        `/api/v1/profiles/${encodeURIComponent(route.profile)}/todos`,
      ),
  ]);
  // Only while this hydrate is the page's newest, and the page is still on
  // its game and profile: a newer one of another game, with a profile of
  // the same name, may have replaced the list meanwhile.
  const todos = isCurrentHydration(seq)
    ? hydratedTodos(route, store.get().route, store.get().todos)
    : null;
  if (todos) noteTodos(route.game, todos);
}

// homeContext is the "game:profile" whose documents the home slices hold
// (issue 583) - what tells hydrate() that it has arrived in a different
// context and must not show the last one's documents meanwhile. Mission
// Control and the full mod page both read those slices, so both claim it.
let homeContext;

/**
 * dropStaleHomeSlices empties the home documents when they belong to a
 * context other than `context` (issue 583). Left in place they rendered as
 * this context's - another profile's mods under this profile's name, with
 * the page marked settled - for as long as the slowest read took. Called
 * before hydrate's first await, so not even the status round trip shows
 * them.
 *
 * Their loading entries go too: the left context's reads are still out,
 * and their lines ("Checking 42 mods for updates (17/42)…") would
 * otherwise stay until this context's own loads replaced them - never, if
 * it does not reach them (its status read failing, a redirect) - and keep
 * taking that read's progress frames, which activity.js accepts only for a
 * token still held here. The left loads' own settleLoad then finds a
 * newer owner, or none, and leaves the entry alone.
 */
function dropStaleHomeSlices(context) {
  const gameProfile = `${context.game}:${context.profile}`;
  if (homeContext === gameProfile) return;
  homeContext = gameProfile;
  const { loading, readProgress } = store.get();
  const keptLoading = { ...loading };
  const keptProgress = { ...readProgress };
  for (const key of TRACKED_LOADS) {
    const token = keptLoading[key]?.token;
    if (token) delete keptProgress[token];
    delete keptLoading[key];
  }
  store.set({
    loading: keptLoading,
    readProgress: keptProgress,
    mods: null,
    updates: null,
    health: null,
    conflicts: null,
    snapshots: null,
    todos: null,
    fetchErrors: {
      ...store.get().fetchErrors,
      mods: null,
      updates: null,
      health: null,
      conflicts: null,
      snapshots: null,
      todos: null,
    },
  });
}

/** settleLoad drops a finished load's progress, and its loading entry while
 * it is still the slice's newest - a newer load owns it otherwise. */
function settleLoad(key, token) {
  const { loading, readProgress } = store.get();
  const patch = {};
  if (token in readProgress) {
    patch.readProgress = { ...readProgress };
    delete patch.readProgress[token];
  }
  if (loading[key]?.token === token) {
    patch.loading = { ...loading };
    delete patch.loading[key];
  }
  if (Object.keys(patch).length > 0) store.set(patch);
}

// TRACKED_LOADS is every slice loadSlice holds a loading entry for: the
// documents Mission Control's loading lines and settled marker read.
const TRACKED_LOADS = new Set([
  "mods",
  "updates",
  "health",
  "conflicts",
  "snapshots",
]);

// loadSeq numbers every slice load, so each has its own id (loading.js).
let loadSeq = 0;

/** withQueryParam is path with name=value added to its query string. */
function withQueryParam(path, name, value) {
  const url = new URL(path, window.location.origin);
  url.searchParams.set(name, value);
  return url.pathname + url.search;
}

/**
 * loadSlice fetches one of Mission Control's documents into `key`, under
 * both fences (commitSlices), and holds `loading[key]` while it is out so
 * the page can say what it is waiting for (issue 583).
 *
 * progress asks the read to report how far it has got (the update check
 * and the verify only: internal/serve/read_progress.go) - its token rides
 * on the request and on every read_progress frame for it. dropOnFailure
 * writes null over the slice when the read fails (hydrate's rule: the
 * failure IS the answer); without it a failure leaves the document that
 * was there (a retry's rule).
 */
async function loadSlice(
  seq,
  claim,
  key,
  path,
  context,
  { progress = false, dropOnFailure = false } = {},
) {
  loadSeq += 1;
  const token = `r${loadSeq}-${Date.now().toString(36)}`;
  // Only Mission Control's own documents name themselves while they load.
  // Any other slice (the profiles modal's listing) is left out on purpose:
  // its reload runs from a mount effect, where a synchronous store write
  // re-renders the modal mid-commit and re-fires that same effect.
  const tracked = TRACKED_LOADS.has(key);
  if (tracked) {
    store.set({ loading: { ...store.get().loading, [key]: { token } } });
  }
  try {
    const value = await get(
      scoped(
        progress ? withQueryParam(path, "progress", token) : path,
        context,
      ),
    );
    commitSlices(seq, claim, { [key]: value }, { [key]: null });
    if (key === "health") retryDeferredHealth(value);
  } catch (err) {
    const message = err instanceof ApiError ? err.message : String(err);
    commitSlices(seq, claim, dropOnFailure ? { [key]: null } : {}, {
      [key]: message,
    });
  } finally {
    if (tracked) settleLoad(key, token);
  }
}

// deferredHealthRetry is the pending re-read of a deferred health answer.
let deferredHealthRetry;

/**
 * retryDeferredHealth asks for health again, after a while, when the answer
 * just committed is deferred behind a running job (issue 588) - and cancels
 * a pending re-read when it is not. A job in this server ends with
 * onJobDone's re-hydrate anyway; the timer is for a change no job here
 * announces (another lmm process holding the operation lock), so the card
 * is never left waiting for an event that will not come. A re-read that
 * finds the answer replaced, or Mission Control left, does nothing.
 */
function retryDeferredHealth(value) {
  cancelDeferredHealthRetry();
  if (!value?.result?.deferred || store.get().health !== value) return;
  deferredHealthRetry = setTimeout(() => {
    deferredHealthRetry = undefined;
    const { route, health } = store.get();
    if (health !== value || !healthRetryViews.has(route.view)) return;
    reload("health", "/api/v1/health");
  }, deferredHealthRetryMillis);
}

// healthRetryViews are the routes that show health: Mission Control, and
// the full mod page's findings (issue 588 review), which loads health
// through hydrateModPage rather than loadSlice.
const healthRetryViews = new Set(["home", "mod"]);

/** cancelDeferredHealthRetry drops a pending re-read of deferred health -
 * on every navigation (hydrate), so it never outlives its page. */
function cancelDeferredHealthRetry() {
  clearTimeout(deferredHealthRetry);
  deferredHealthRetry = undefined;
}

/**
 * Loads the full mod page's documents.
 *
 * core.ModFilesReport is the PRIMARY, FATAL-on-failure read - not
 * ModDetail: ModFilesReport.Mod is the INSTALLED record (persisted at
 * install time), so identity/files render for a mod whose SOURCE has since
 * gone away (unregistered, offline, a local/adopted mod with nothing live
 * to ask), the same mod a still-installed row in the library keeps
 * showing. ModDetail is a LIVE source read - the only source of the full
 * description, the changelog, and (because ModDetail composes lock/policy
 * alongside its live GetMod call - internal/core/moddetail.go) this page's
 * own lock-aware version-table gating - so it is fetched alongside the
 * versions document, both I3-style: a source that cannot answer degrades
 * this page's EXTRAS, never blanks the identity/files a real install
 * record already answered for.
 *
 * modPage.key (router.js#modPageKey: game, profile, source and id) fences a
 * stale write the same way modalSeq does: a slow fetch for a mod the user
 * has already arrowed away from must not land on the page after the faster
 * one for the mod now on screen. The context is part of it because every
 * document here is profile-scoped: the same mod reached in another profile
 * (Back, or a link) is a navigation, not a re-hydrate.
 *
 * A RE-hydrate (onJobDone runs this on every job completion, not just a
 * route change) for the mod ALREADY on screen must not blank it - the same
 * rule hydrate()'s own status guard applies to Mission Control (I1). Only a
 * genuine navigation to a DIFFERENT mod resets to the loading state; the
 * existing filesReport otherwise survives until the new fetch resolves one
 * way or the other, which is what keeps this page's own InlineJob outcome
 * on screen through the re-hydrate a job's own completion triggers.
 */
async function hydrateModPage(route, context, seq = hydrateSeq) {
  const key = modPageKey(route);
  // The per-key fence (slices) covers what modPage.key cannot: two loads of
  // the SAME mod page - the pair refreshAfterModSetting and onJobDone
  // create - are equally capable of landing out of order, and this function
  // is reached directly (no beginHydration) from both.
  const pageClaim = slices.claim(["modPage"]);
  const reHydrating = store.get().modPage?.key === key;
  if (!reHydrating) {
    commitSlices(
      seq,
      pageClaim,
      { modPage: { key, filesReport: null, error: null } },
      {},
    );
  }
  // ...and hands it back on every path that gives up before writing under
  // it - a fetch that failed, a mod the user has arrowed away from, a route
  // that has moved on. The silent one (a failed RE-hydrate, which
  // deliberately leaves the page it could not refresh alone) is the one
  // that bites: without the release, an older but
  // SUCCESSFUL load that the abandoned one superseded is dropped for a
  // claim that never wrote anything, and the page keeps the document from
  // before both - issue 370's symptom, through its own fix. Only while
  // nothing has been written under the claim: past that point releasing
  // would put modPage back below this load's own write.
  let pageWritten = !reHydrating;
  const abandonPage = () => {
    if (!pageWritten) slices.release(pageClaim);
  };

  let filesReport;
  try {
    filesReport = await getModFiles(route.sourceID, route.modID, context);
  } catch (err) {
    if (store.get().modPage?.key !== key) {
      abandonPage();
      return;
    }
    if (reHydrating) {
      abandonPage();
      return;
    }
    const message = err instanceof ApiError ? err.message : String(err);
    commitSlices(
      seq,
      pageClaim,
      { modPage: { key, filesReport: null, error: message } },
      {},
    );
    return;
  }
  if (store.get().modPage?.key !== key) {
    abandonPage();
    return;
  }
  // Both writes above and below pass the SAME fence the final one does
  // (MIN-2 of the closing wave's gate review). They were guarded by
  // modPage.key alone, which cannot see the case the counter exists for:
  // TWO hydrations of the SAME mod page - a job completing while a cold
  // load is in flight, exactly the pair onJobDone creates - can land out of
  // order, and the older one's filesReport write resets detail, versions
  // and updates to null. The newer hydration has already written its
  // extras by then, so they stay blank until something hydrates again.
  // Narrow, but it is the class C-1 closed everywhere else.
  //
  // A RE-hydrate keeps the extras already on screen until its own answers
  // replace them below (issue 615 follow-up). Blanking them here took down
  // everything the live detail gates - the Reconfigure installer… button
  // among them - for the one render between this write and the next, so
  // the button a just-closed modal had returned focus to was unmounted and
  // a new one mounted in its place: focus fell to <body>. The extras are
  // this same mod's, in this same game and profile (key is checked just
  // above, and modPageKey carries the context), and the extras commit
  // below overwrites each field this load is current for, so nothing stale
  // outlives the re-read.
  const prior = reHydrating ? store.get().modPage : null;
  if (
    !commitSlices(
      seq,
      pageClaim,
      {
        modPage: {
          key,
          filesReport,
          // When this files report was asked for (issue 454 N1).
          filesStamp: pageClaim.get("modPage").stamp,
          error: null,
          detail: prior?.detail ?? null,
          detailError: prior?.detailError ?? null,
          versions: prior?.versions ?? null,
          versionsError: prior?.versionsError ?? null,
          updates: prior?.updates ?? null,
        },
      },
      {},
    )
  ) {
    abandonPage();
    return;
  }
  pageWritten = true;

  // updates joins the versions table against the ONE version
  // CheckGameUpdates would actually land this mod on (C1) - fetched
  // alongside detail/versions, both I3-style: a source that cannot answer
  // degrades this page's EXTRAS, never blanks the identity/files a real
  // install record already answered for.
  //
  // mods/health/conflicts join them since I-5 (epic live review): the full
  // mod page now carries this mod's lock and update policy, its Uninstall,
  // its findings and its conflicts, and all four are answered by those
  // three PROFILE-scoped documents rather than by anything mod-specific on
  // the wire. They land in the TOP-LEVEL store slots, not under modPage,
  // because they are the same documents Mission Control renders for the
  // same context - a second copy under another key is how two surfaces
  // come to disagree about one profile. That also means arriving here from
  // a cold deep link warms them for the "Back to library" that follows.
  const extrasClaim = slices.claim([
    "mods",
    "health",
    "conflicts",
    // ...and this page's two supplementary reads under keys of their OWN,
    // which is how a Retry of one of them (reloadModPageSlice) and this
    // load come to fence each other at all: both write the same sub-field
    // of modPage, and through the "modPage" slot alone neither can see the
    // other. Namespaced so a sub-field key can never collide with a
    // top-level slice name.
    "modPage.detail",
    "modPage.versions",
  ]);
  const [detail, versions, updates, mods, health, conflicts] =
    await Promise.allSettled([
      getModDetail(route.sourceID, route.modID, context),
      getModVersions(route.sourceID, route.modID, context),
      get(scoped("/api/v1/updates", context)),
      get(scoped("/api/v1/mods", context)),
      get(scoped("/api/v1/health", context)),
      get(scoped("/api/v1/conflicts", context)),
    ]);
  if (store.get().modPage?.key !== key) {
    // The three shared documents were fetched and are being thrown away:
    // hand their keys back rather than leaving Mission Control's own
    // in-flight reload of them fenced out by a claim with nothing to
    // write. pageClaim is NOT released - it has already written above.
    slices.release(extrasClaim);
    return;
  }
  // A Retry of detail/versions issued AFTER these requests went out owns
  // its sub-field: leave it out of the patch, which merges onto the
  // modPage already in the store, rather than writing an answer that was
  // asked for earlier over one asked for later.
  const fresh = (name, value, error) =>
    slices.isCurrent(extrasClaim, `modPage.${name}`)
      ? { [name]: value, [`${name}Error`]: error }
      : {};
  commitSlices(
    seq,
    // One commit, two claims: this page's own slot and the three shared
    // documents, each claimed when ITS requests went out.
    new Map([...pageClaim, ...extrasClaim]),
    {
      modPage: {
        ...store.get().modPage,
        ...fresh("detail", settled(detail), failureMessage(detail)),
        ...fresh("versions", settled(versions), failureMessage(versions)),
        updates: settled(updates),
      },
      mods: settled(mods) ?? store.get().mods,
      health: settled(health) ?? store.get().health,
      conflicts: settled(conflicts) ?? store.get().conflicts,
    },
    {
      mods: failureMessage(mods),
      health: failureMessage(health),
      conflicts: failureMessage(conflicts),
    },
  );
  // issue 588 review: the same bounded re-read Mission Control's loadSlice
  // arms, for a deferred answer this page committed.
  retryDeferredHealth(settled(health));
}

/**
 * Re-fetches one of Mission Control's four supplementary documents in
 * isolation - the retry affordance a failed card/library offers, and (for
 * health) the spec's "re-run" control on a card that loaded fine. Scoped to
 * the CURRENT route at call time, not the route hydrate() was originally
 * called for, so a retry clicked after a game/profile switch can't write a
 * stale document into the new context.
 */
async function reload(key, path) {
  // Reads the CURRENT fence number without claiming one (C-1): a slice
  // retry is not a hydration and must not invalidate one, but its own
  // answer is just as capable of landing after a route change as
  // hydrate()'s was - scoping the REQUEST to the route at call time only
  // decides which document is fetched, never which route is on screen when
  // it comes back.
  const seq = hydrateSeq;
  // ...and claims THIS slice, which is the other half (issue 370): the
  // route fence cannot tell one load of `key` from another, so without a
  // claim two overlapping reloads of the same slice both commit and the
  // older answer can land last.
  const claim = slices.claim([key]);
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  // issue 583: the update check and the verify report how far they have
  // got, the explicit "Check for updates" and "Re-verify" included.
  await loadSlice(seq, claim, key, path, context, {
    progress: key === "updates" || key === "health",
  });
}

/**
 * reloadStatus re-fetches the scoped and unscoped core.StatusReport
 * documents (issue 332) - the same pair hydrate() fetches on a route change,
 * exposed as its own action for the profiles modal: TopBar's game/profile
 * pickers read status.profiles/games (main.js#GamePicker, ProfilePicker),
 * a document the profiles modal never itself fetches, so a create/rename/
 * delete/set-default there would otherwise leave the top bar stale until
 * the next unrelated re-hydrate. Always treated as a RE-load (fetchErrors,
 * never the fatal `error` slice) - this action only ever runs from a modal
 * that could not be open unless Mission Control had already loaded once.
 */
async function reloadStatus() {
  const seq = hydrateSeq;
  const claim = slices.claim(["status", "games"]);
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  try {
    const [status, allStatus] = await Promise.all([
      get(scoped("/api/v1/status", context)),
      get("/api/v1/status"),
    ]);
    commitSlices(
      seq,
      claim,
      { status, games: allStatus.games },
      { status: null },
    );
  } catch (err) {
    const message = err instanceof ApiError ? err.message : String(err);
    commitSlices(seq, claim, {}, { status: message });
  }
}

// SEARCH_PAGE_SIZE is the dedicated search page's per-page request size -
// the issue 331 pagination the omnibar's own live filter never needs.
const SEARCH_PAGE_SIZE = 20;

// OMNIBAR_FANOUT_LIMIT caps how many rows the omnibar's inline fan-out ever
// appends (M8, unit 5 fix wave): the omnibar sets no page/pageSize at all
// (a live filter has no "next page"), so with no limit either, a real
// multi-source catalog (NexusMods' default page alone can run past a
// hundred hits) could append an unbounded list below the library. The
// dedicated search page is the escape hatch for "more than this" - it
// pages, this never does.
const OMNIBAR_FANOUT_LIMIT = 20;

// omnibarSeq fences the omnibar's fan-out the same way modalSeq fences a
// plan: a slow search whose query the user has since typed past (or
// re-searched) must not land after a newer one.
let omnibarSeq = 0;

/**
 * searchSources fans the omnibar's current text out to the game's sources
 * (design doc §Search: "Enter fans out ... appends 'From sources (n)' rows
 * in place"). A blank query clears whatever fan-out is showing rather than
 * searching for nothing.
 */
async function searchSources(query) {
  const q = (query ?? "").trim();
  omnibarSeq += 1;
  const seq = omnibarSeq;
  if (!q) {
    store.set({ omnibarSearch: null });
    return;
  }
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  store.set({
    omnibarSearch: { status: "loading", query: q, report: null, error: null },
  });
  noteColdIndexes(
    context.game,
    null,
    () => {
      const current = store.get().omnibarSearch;
      return omnibarSeq === seq && current?.status === "loading"
        ? current
        : null;
    },
    (next) => store.set({ omnibarSearch: next }),
  );
  try {
    const report = await apiSearch(q, { limit: OMNIBAR_FANOUT_LIMIT }, context);
    if (omnibarSeq !== seq) return;
    store.set({
      omnibarSearch: { status: "ready", query: q, report, error: null },
    });
  } catch (err) {
    if (omnibarSeq !== seq) return;
    store.set({
      omnibarSearch: {
        status: "error",
        query: q,
        report: null,
        error: err instanceof ApiError ? err.message : String(err),
      },
    });
  }
}

// searchPageSeq fences the dedicated search page's own fetches the same way
// omnibarSeq fences the inline fan-out - a slow page 1 must not land after a
// faster page 2 (or after the user has navigated to a different query).
let searchPageSeq = 0;

/** emptyFacets is searchPage.facets' shape before anything has loaded - the
 * category/source SELECTs render no options until a real report answers. */
const emptyFacets = { categories: [], sourceIDs: [] };

/** facetsFromReport derives the category/source filter SELECTs' own option
 * lists from a report's hits. Called only for an UNFILTERED report (no
 * category/source applied) - see runSearchPage's own comment on why. */
function facetsFromReport(report) {
  const hits = report.mods ?? [];
  return {
    categories: [
      ...new Set(hits.map((h) => h.category).filter(Boolean)),
    ].sort(),
    sourceIDs: [...new Set(hits.map((h) => h.source_id))].sort(),
  };
}

/**
 * runSearchPage loads one page of the dedicated /search route (design doc
 * §Search: "a dedicated search page ... pagination"). Called by hydrate()
 * on route entry/deep link and by the page's own Next/Prev/category/source
 * controls - none touch the URL's ?q=, which stays the query alone
 * (pagination and filtering are client-driven state, not part of the
 * route).
 *
 * category/source are Important 1b's own fix (unit 5 fix wave): moved
 * SERVER-SIDE from a client-side slice of one page's own hits, so the count
 * this renders answers the CATALOG for that filter, not one page of it. A
 * filter change always re-queries PAGE 0 (searchPageSetCategory/
 * searchPageSetSource below) - a filtered page 3 carried over from an
 * unfiltered browse would be a page number with nothing behind it.
 *
 * facets (the category/source SELECTs' own option lists) are derived ONLY
 * from an UNFILTERED report (no category/source of its own) and then
 * RETAINED across a filter change for the same query, rather than
 * recomputed from whatever the filtered report happens to hold: a report
 * already narrowed to "Armor" carries no "Weapons" hits at all, so
 * recomputing from it would make every OTHER category vanish from its own
 * picker the moment one was chosen. Reset only on a genuinely new query.
 *
 * type (issue 651) is what is searched: MODS, or COLLECTIONS - the game's
 * collections (GET /api/v1/search/collections), whose query may be empty
 * (it lists them) and which takes no category, source or tags; those stay
 * on the slice for a switch back to mods.
 */
async function runSearchPage({
  query,
  page,
  category = "",
  source = "",
  tags = "",
  sort = RELEVANCE,
  type = MODS,
}) {
  const q = (query ?? "").trim();
  const collections = type === COLLECTIONS;
  searchPageSeq += 1;
  const seq = searchPageSeq;
  if (!q && !collections) {
    store.set({ searchPage: null });
    return;
  }
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  const previous = store.get().searchPage;
  const facets =
    previous?.query === q && previous.status !== "error"
      ? previous.facets
      : emptyFacets;

  store.set({
    searchPage: {
      status: "loading",
      type,
      query: q,
      page,
      pageSize: SEARCH_PAGE_SIZE,
      category,
      source,
      tags,
      sort,
      report: null,
      error: null,
      facets,
    },
  });
  // A collection search builds no local index, so has none to announce.
  if (!collections)
    noteColdIndexes(
      context.game,
      source || null,
      () => {
        const current = store.get().searchPage;
        return searchPageSeq === seq && current?.status === "loading"
          ? current
          : null;
      },
      (next) => store.set({ searchPage: next }),
    );
  try {
    const report = collections
      ? await apiSearchCollections(
          q,
          { page, pageSize: SEARCH_PAGE_SIZE, sort },
          context,
        )
      : await apiSearch(
          q,
          {
            page,
            pageSize: SEARCH_PAGE_SIZE,
            category,
            source,
            tags: splitTags(tags),
            sort,
          },
          context,
        );
    if (searchPageSeq !== seq) return;
    const nextFacets =
      !collections && !category && !source ? facetsFromReport(report) : facets;
    // The sort the page carries from here on is the one this report can
    // actually honour: a sort no source that answered orders by is not
    // claimed by the select and not sent again (searchsort.js).
    const settledSort = effectiveSort(sort, report);
    store.set({
      searchPage: {
        status: "ready",
        type,
        query: q,
        page,
        pageSize: SEARCH_PAGE_SIZE,
        category,
        source,
        tags,
        sort: settledSort,
        report,
        error: null,
        facets: nextFacets,
      },
    });
    writeSortToURL(q, settledSort, type);
  } catch (err) {
    if (searchPageSeq !== seq) return;
    store.set({
      searchPage: {
        status: "error",
        type,
        query: q,
        page,
        pageSize: SEARCH_PAGE_SIZE,
        category,
        source,
        tags,
        sort,
        report: null,
        error: err instanceof ApiError ? err.message : String(err),
        // details carries a typed failure's structured facts (issue 436's
        // *core.IndexUnavailableError, e.g.) so the page can render them
        // through ErrorDetails the way confirmplan.js does, rather than
        // leaving them buried in the message string above.
        details: err instanceof ApiError ? err.details : null,
        facets,
      },
    });
  }
}

/**
 * noteColdIndexes looks up, in the background, whether the search just
 * started will have to build a local index first (indexnotice.js), and if
 * so puts the sentence on the still-loading slice. pending returns that
 * slice while it is still the same loading search (or null once it is not),
 * and update writes it back - so a notice can never land on a later search
 * or a finished one. Never awaited: the search does not wait for it.
 */
function noteColdIndexes(game, onlySource, pending, update) {
  coldIndexNotice(game, onlySource).then((notice) => {
    const current = pending();
    if (notice && current) update({ ...current, indexNotice: notice });
  });
}

/** splitTags turns the tag field's raw text into the repeated ?tag= values
 * the wire takes (C-3, `lmm search --tag`). Comma OR whitespace separated,
 * because a user typing a tag list will use whichever they are used to, and
 * empties are dropped rather than sent as a "" tag - absent means no
 * filter. */
function splitTags(raw) {
  return (raw ?? "")
    .split(/[,\s]+/)
    .map((t) => t.trim())
    .filter(Boolean);
}

/** searchPageEntry is runSearchPage's arguments for the search route as it
 * stands: a fresh search at page 0 with the route's own ?sort=, or - on a
 * re-read of the page already on screen (hydrate's rehydrate) - the same
 * search exactly as it is, so a finished install does not send the user back
 * to an unfiltered first page (issues 503, 506). */
function searchPageEntry(route, rehydrate) {
  const query = route.q ?? "";
  const type = knownSearchType(route.type);
  const current = store.get().searchPage;
  if (
    rehydrate &&
    current &&
    current.query === query.trim() &&
    current.type === type
  ) {
    return searchPageState(current);
  }
  return { query, page: 0, sort: knownSort(route.sort), type };
}

/** searchPageState is runSearchPage's arguments for a search page slice as
 * it stands. EVERY path that re-runs or pages the search is built from this
 * (rerunSearchPage, searchPageEntry, refreshSearchResults), so a new piece of
 * search state has exactly one place to be carried - issue 506 was the one
 * re-run path that spelled the list out by hand and left tags off it. */
function searchPageState(current) {
  return {
    query: current.query,
    page: current.page,
    category: current.category,
    source: current.source,
    tags: current.tags,
    sort: current.sort,
    type: current.type,
  };
}

/** rerunSearchPage re-runs the search page's current search with some of its
 * state replaced: the one body behind Next/Prev and every filter. */
function rerunSearchPage(overrides) {
  const current = store.get().searchPage;
  if (!current) return;
  runSearchPage({ ...searchPageState(current), ...overrides });
}

/** searchPageGoTo re-runs the search page at a different page, keeping the
 * current query/category/source/tags/sort - the Next/Prev controls' own
 * action. */
function searchPageGoTo(page) {
  rerunSearchPage({ page });
}

/** searchPageSetCategory/searchPageSetSource/searchPageSetSort apply a new
 * filter or ordering at page 0 - the selects' own onChange (Important 1b;
 * issue 503 for the sort, which is server-side like the other two: the
 * order of a CATALOG, not a reshuffle of one page). */
function searchPageSetCategory(category) {
  rerunSearchPage({ page: 0, category });
}

/** searchPageSetTags applies `lmm search --tag` at page 0 (C-3). Tags are
 * NOT a facet the report can offer options for - no source reports its own
 * tag vocabulary on the wire - so this is a free-text field rather than a
 * select, and the search page only offers it where a source actually
 * honours it. */
function searchPageSetTags(tags) {
  rerunSearchPage({ page: 0, tags });
}

function searchPageSetSource(source) {
  rerunSearchPage({ page: 0, source });
}

function searchPageSetSort(sort) {
  rerunSearchPage({ page: 0, sort: knownSort(sort) });
}

/** searchPageSetType switches the search page between mods and collections
 * (issue 651): it rewrites the route's ?type= (a replace, as a sort change
 * is - a tab is not a new place), and the route change runs the search at
 * page 0 with the query and sort the URL keeps. Through the URL, not the
 * slice, so it works from the empty page too, where no search has run. */
function searchPageSetType(type) {
  const route = store.get().route;
  if (route?.view !== "search") return;
  const url = new URL(window.location.href);
  if (knownSearchType(type) === COLLECTIONS)
    url.searchParams.set("type", COLLECTIONS);
  else url.searchParams.delete("type");
  url.searchParams.delete("mod");
  navigate(url.pathname + url.search, { replace: true });
}

/** writeSortToURL keeps the search route's ?sort= equal to the sort the page
 * is showing, so a reload, a copied link and the slide-over's return path
 * keep it (issue 503). A replace, not a push: choosing a sort is not a new
 * place, and Back should leave the page rather than step through orderings.
 * Nothing happens unless the search route for query q is still on screen
 * (the answer may have arrived after the user left), or the URL already says
 * the right thing. */
function writeSortToURL(q, sort, type = MODS) {
  const route = store.get().route;
  if (route?.view !== "search" || (route.q ?? "").trim() !== q) return;
  const url = new URL(window.location.href);
  if (sort === RELEVANCE) url.searchParams.delete("sort");
  else url.searchParams.set("sort", sort);
  // ?type= the same way (issue 651): what the page is showing.
  if (type === COLLECTIONS) url.searchParams.set("type", COLLECTIONS);
  else url.searchParams.delete("type");
  const next = url.pathname + url.search;
  if (next !== window.location.pathname + window.location.search) {
    navigate(next, { replace: true });
  }
}

// modalSeq fences a slow plan against a modal that is no longer open. Each
// openPlan takes the next number; the response only writes itself into the
// store if that number is still current, so a plan that arrives after the
// user pressed Cancel (or opened a different one) is dropped rather than
// re-opening a modal nobody asked for.
let modalSeq = 0;

/**
 * Opens the confirm-plan modal for one mutation: computes the plan
 * (POST /api/v1/plans/{kind}) and puts the document on screen.
 *
 * Nothing has mutated when this resolves - that is the whole point of the
 * Plan/Apply split (docs/plans/2026-08-30-serve-design.md). origin is the
 * key the initiating control morphs on once the job starts; title and
 * confirmLabel are that control's own words for what it is about to do.
 */
async function openPlan({
  kind,
  origin,
  title,
  confirmLabel,
  options,
  applyOptions,
  onConfirmed,
  openerSelector,
  context: contextOverride,
  extra,
  returnTo,
}) {
  modalSeq += 1;
  const seq = modalSeq;
  // The selected context, unless the caller names another (C-3). Every
  // mutation started from a control that is ABOUT the current profile uses
  // the default; the profiles modal's own per-row Purge…/Update from game… are the
  // exception, because the row names a profile that may not be the selected
  // one and the plan handle binds the profile at PLAN time - so the scope
  // has to be right before the plan is computed, not after.
  const context = contextOverride ?? {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  // options (the PLAN-time request) is retained on the modal, not just sent:
  // install's conflict round trip (retryInstallOverwrite) needs it to
  // re-plan the identical mutation once a job it started fails with
  // *core.ConflictError, and nothing else remembers what was asked for
  // after planMutation's request has already gone out.
  // type: "plan" marks this modal's shape in the shared modal slot
  // (store.js's own doc comment): confirmplan.js, reordermodal.js and
  // profilesmodal.js each self-guard on it, so app.js can mount all three
  // as siblings without a switch statement of its own.
  //
  // onConfirmed (m4/I2, unit 6 fix wave) is an optional callback run once
  // this plan's job has actually STARTED (confirmPlan, below) - the
  // library batch bar's own way of clearing its multi-select only once the
  // mutation is truly underway, never at open time, which used to tear the
  // very control the user just clicked out of the DOM before the modal
  // even finished mounting (the same removal that broke focus-return, I2).
  //
  // openerSelector (issue 334) is modal.js's own focus-return escape hatch,
  // carried on the modal rather than passed at the Modal call site: a plan
  // opened from a DROPDOWN (the profile picker's "Switch and deploy…") has
  // no opener left to focus by the time the modal unmounts, because the
  // menu closed to let the modal open. Every other caller omits it and gets
  // the captured activeElement, which is still on screen for them.
  const base = {
    type: "plan",
    kind,
    origin,
    title,
    confirmLabel,
    seq,
    options,
    context: contextOverride,
    // applyOptions is normally undefined at open time and filled in by the
    // renderer's own controls (setPlanOptions). It is carried HERE for
    // replanWith (below), which re-opens the same plan with a changed
    // plan-time option and must not throw away an apply-time choice the
    // user already made in the same modal. Issue 666: an import's "Switch
    // to this profile when the import finishes" starts checked.
    applyOptions:
      kind === "profile_import"
        ? { switch: true, ...(applyOptions ?? {}) }
        : applyOptions,
    onConfirmed,
    openerSelector,
    // extra is what the opener knows that the plan document cannot (issue
    // 608: the dropped files the fill drop zone never uploaded), for the
    // kind's renderer to show beside the plan.
    extra,
    // returnTo (issue 660) is the modal this plan was opened from and goes
    // back to - once confirmed (confirmPlan) or cancelled (closeModal) -
    // rather than leaving the slot empty: Finish collection, whose list
    // the user works through one item at a time.
    returnTo,
  };

  store.set({ modal: { ...base, status: "planning" } });
  try {
    const response = await planMutation(kind, options, context);
    if (modalSeq !== seq) return;
    store.set({
      modal: {
        ...base,
        status: "ready",
        planID: response.plan_id,
        plan: response.plan,
      },
    });
  } catch (err) {
    if (modalSeq !== seq) return;
    store.set({ modal: { ...base, status: "error", ...describe(err) } });
  }
}

// fromFileTarget is what the last "Update from file…" or "Install from
// file…" click asked for ({kind, title, confirmLabel, origin, options}: the
// plan to open over the archive, its upload_id still to come), waiting for
// the one file input (updatefromfile.js) to deliver a file. A dialog the
// user cancels delivers nothing, and the next click replaces it.
let fromFileTarget = null;

/** openFromFileDialog records target and opens the file dialog. */
function openFromFileDialog(target) {
  fromFileTarget = target;
  document.getElementById(updateFromFileInputID)?.click();
}

/** updateFromFile opens the file dialog for "Update from file…" on mod
 * ({source_id, id, name}), whose job reports under origin (issue 530). */
function updateFromFile(mod, origin) {
  openFromFileDialog({
    kind: "update_from_archive",
    title: `Update ${mod.name ?? mod.id} from file`,
    confirmLabel: "Update",
    origin,
    options: { source_id: mod.source_id, mod_id: mod.id },
  });
}

/** installFromFile opens the file dialog for "Install from file…" on the
 * failed install `failure` describes (failures.js#downloadFailureFor's
 * shape: the mod, and the file the install tried), whose job reports under
 * origin (issue 535). The archive is installed through the archive import
 * with that identity (kind_import_archive.go's install_from_file). */
function installFromFile(failure, origin) {
  openFromFileDialog({
    kind: "import_archive",
    title: `Install ${failure.modName || failure.modID} from file`,
    confirmLabel: "Install",
    origin,
    options: {
      source_id: failure.sourceID,
      mod_id: failure.modID,
      install_from_file: true,
      ...(failure.fileID ? { expected_file_id: failure.fileID } : {}),
    },
  });
}

/**
 * fromFileChosen uploads the file the dialog delivered, with its progress
 * shown in the confirm modal, then plans the update or install over the
 * staged upload - from there it is the ordinary plan/confirm/job pipeline.
 *
 * Closing the modal while the upload runs stops it: the modal's sequence
 * number moves on (closeModal), and the next progress tick aborts the
 * request; an upload that finished just after that is deleted again rather
 * than left staged for nothing.
 */
async function fromFileChosen(file) {
  const target = fromFileTarget;
  fromFileTarget = null;
  if (!target) return;
  const { kind, title, confirmLabel, origin } = target;
  modalSeq += 1;
  const seq = modalSeq;
  const base = {
    type: "plan",
    kind,
    origin,
    title,
    confirmLabel,
    seq,
  };
  if (file.size > maxUploadBytes) {
    store.set({
      modal: {
        ...base,
        status: "error",
        error: `${file.name} is larger than the ${Math.round(maxUploadBytes / 1024 ** 3)} GB upload limit.`,
        details: null,
      },
    });
    return;
  }
  const controller = new AbortController();
  const showProgress = (loaded, total) => {
    if (modalSeq !== seq) {
      controller.abort();
      return;
    }
    store.set({
      modal: {
        ...base,
        status: "planning",
        upload: { name: file.name, loaded, total: total || file.size },
      },
    });
  };
  showProgress(0, file.size);
  let staged;
  try {
    staged = await uploadArchive(file, {
      onProgress: showProgress,
      signal: controller.signal,
    });
  } catch (err) {
    if (modalSeq !== seq || err?.name === "AbortError") return;
    store.set({ modal: { ...base, status: "error", ...describe(err) } });
    return;
  }
  if (modalSeq !== seq) {
    deleteUpload(staged.upload_id).catch(() => {});
    return;
  }
  await openPlan({
    kind,
    origin,
    title,
    confirmLabel,
    options: { ...target.options, upload_id: staged.upload_id },
  });
}

/**
 * replanWith re-computes the OPEN plan with one plan-time option changed
 * (C-3, epic live review).
 *
 * A plan-time option is one that changes what the plan SAYS - install's
 * show_archived and no_deps, uninstall's keep_cache, deploy's link method.
 * Patching it locally would leave the preview on screen describing a
 * mutation other than the one Confirm submits, which is the exact dishonesty
 * the Plan/Apply split exists to prevent. So the modal re-plans: same kind,
 * same origin, same words, a new plan.
 *
 * applyPatch moves an apply-time twin along with it, for the fields that
 * live in both halves of a kind's request (kind_uninstall.go/kind_purge.go
 * each take keep_cache/uninstall/skip_hooks twice - plan-time so the preview
 * is honest, apply-time because the flow reads its own options).
 */
async function replanWith(planPatch, applyPatch) {
  const modal = store.get().modal;
  if (!modal || modal.type !== "plan") return;
  await openPlan({
    kind: modal.kind,
    origin: modal.origin,
    title: modal.title,
    confirmLabel: modal.confirmLabel,
    options: { ...(modal.options ?? {}), ...planPatch },
    applyOptions: { ...(modal.applyOptions ?? {}), ...(applyPatch ?? {}) },
    onConfirmed: modal.onConfirmed,
    openerSelector: modal.openerSelector,
    context: modal.context,
    extra: modal.extra,
    returnTo: modal.returnTo,
  });
}

/** closeModal closes whatever the shared modal slot currently holds -
 * generic over every shape it can carry (store.js's own doc comment), not
 * just the confirm-plan kind openPlan/confirmPlan manage. modalSeq still
 * advances even for a non-plan modal: it costs nothing, and it means a
 * plan that happened to be mid-flight when a DIFFERENT modal type closed
 * (there is at most one open at a time, so this can only be this same
 * modal) is fenced the same way Cancel has always fenced it. */
function closeModal() {
  modalSeq += 1;
  // Issue 660: a modal opened over another (a plan or the installer wizard
  // over Finish collection) goes back to it.
  store.set({ modal: reopened(store.get().modal?.returnTo) });
}

/** reopened is the modal a closing one returns to (its returnTo), as a
 * fresh open of it, or null for none. */
function reopened(returnTo) {
  if (!returnTo) return null;
  modalSeq += 1;
  return { ...returnTo, seq: modalSeq };
}

/** openReorderModal opens the reorder modal over profileName - reachable
 * from the library's own "Reorder…" control and every Conflicts-card row's
 * "Choose winner…" (design doc §Modals, issue 332). Not a Plan/Apply mutation
 * (reordermodal.js's own header comment), so there is no plan to compute
 * here - the modal fetches its own live preview once mounted. */
function openReorderModal({ profileName, focusKey }) {
  store.set({ modal: { type: "reorder", profileName, focusKey } });
}

/** openProfilesModal opens the profiles modal - the top bar's own "Manage
 * profiles…" (design doc §Modals, issue 332). profilesmodal.js reloads its own
 * listing (actions.reloadProfiles) once mounted; nothing to precompute
 * here either. */
function openProfilesModal() {
  store.set({ modal: { type: "profiles" } });
}

/** openImportCollectionModal opens "Import collection…" (issue 650): the
 * profile picker menu's entry and the Profile card's. openerSelector names
 * the control focus returns to when the opener was a menu item that closed
 * with its menu (modal.js); the card's button passes none, since it stays
 * on screen. */
function openImportCollectionModal({ openerSelector, prefill } = {}) {
  store.set({ modal: { type: "import-collection", openerSelector, prefill } });
}

/** noteTodos records how many items a collection profile has left to
 * finish, as last read (issue 660: state.liveTodos, "game:profile" ->
 * count) - what lets a finished import's tray entry stop asking for
 * attention once its collection is finished, wherever it was finished. */
function noteTodos(game, report) {
  if (!game || !report?.profile) return;
  const key = liveTodosKey(game, report.profile);
  const count = report.todos?.length ?? 0;
  const live = store.get().liveTodos ?? {};
  if (live[key] === count) return;
  store.set({ liveTodos: { ...live, [key]: count } });
}

/** openFinishCollection opens Finish collection (issue 660) over a
 * collection profile's items left to finish: the Profile card's, the
 * profiles modal row's and a collection job's toast and tray entry. A job
 * of another game goes back to that game first (`at` is the profile its
 * page was on). openerSelector names the control focus returns to; a
 * toast's is gone by then, so the profile picker's trigger is the
 * default. */
function openFinishCollection({ game, profile, at, openerSelector } = {}) {
  const route = store.get().route;
  if (route.view === "chooser" || !profile) return;
  const target = game || route.game;
  if (target !== route.game && at) navigate(contextPath(target, at));
  modalSeq += 1;
  store.set({
    modal: {
      type: "finish-collection",
      seq: modalSeq,
      game: target,
      profile,
      openerSelector: openerSelector ?? ".profile-picker__trigger",
    },
  });
}

/** openShortcutsModal opens the keyboard-shortcuts help (design doc §Modals,
 * issue 334's gate review Important 3) - reachable from the top bar's own
 * "?" control and from the `?` key on any screen. Read-only: it renders
 * shortcuts.js's rows and has nothing to fetch or precompute.
 *
 * openerSelector names the top-bar control rather than trusting the captured
 * activeElement, because the `?` key can open this from anywhere - including
 * with focus on an element the modal's own confirm may have removed. */
function openShortcutsModal() {
  store.set({
    modal: { type: "shortcuts", openerSelector: '[data-action="shortcuts"]' },
  });
}

/** openUninstallBatchModal opens the library batch bar's "Uninstall
 * selected" (issue 332): ONE confirm modal over N selected mods' own uninstall
 * plans, never a second modal per mod ("modals stack at most one deep",
 * design doc §Modals). uninstallbatchmodal.js plans every mod itself once
 * mounted; this only records WHICH mods. onConfirmed mirrors openPlan's own
 * (m4/I2, unit 6 fix wave) - run once the batch has actually started, not
 * at open time, so the caller's own selection/opener survives a Cancel. */
function openUninstallBatchModal(mods, onConfirmed) {
  store.set({ modal: { type: "uninstall-batch", mods, onConfirmed } });
}

// bindingJobs is every in-flight POST /api/v1/jobs (or plan-free toggle
// start), keyed by the origin that started it. Each entry resolves only
// AFTER that origin's binding has been written to the store, which is what
// onJobDone waits on: a job can finish before the response that names it
// has even been read (a deploy whose before_all hook exits immediately does
// exactly that), and a completion looked up before its binding lands finds
// no origin and toasts a control that is right there on screen. Observed,
// not hypothetical - it is what the failing-deploy scenario asserts against.
//
// A Map keyed by origin rather than one shared slot (issue 331 carry-in, Unit 3
// review M6): Unit 3 could only ever have one control confirming at a time
// (one modal open), but Unit 5's inline per-row install means two DIFFERENT
// origins ("install:fake/1", "install:fake/2") can each start a job while
// the other's own start is still in flight - a single module-level slot
// would let the second start silently clobber the first's entry, so
// onJobDone's wait for THAT job's own binding would resolve immediately
// instead of actually waiting, exactly the race the single slot existed to
// close. Keying by origin also means two starts from the SAME origin can
// never overlap in the first place - InlineJob unmounts the button the
// instant state.origins[origin] is set, so there is nothing left on screen
// to click a second time.
const bindingJobs = new Map();

// Exposed for the E2E overlap test's own introspection only (Important 2,
// unit 5 fix wave review): TestE2E_OverlappingInstallAndToggleBothTrack
// Correctly's END-STATE assertions (which mod ends up enabled, which job's
// failure lands on which row) pass identically whether bindingJobs is this
// Map or Unit 3's single module-level slot - a scenario timed so the
// install's start is slow and the toggle's is fast never puts a check in
// the window where the two implementations actually disagree (the review's
// own finding, reverting this Map and re-running got 6/6 green). The one
// thing that DOES discriminate them is how many starts are tracked at once
// while both are genuinely still in flight, which no rendered DOM state
// exposes on its own.
if (typeof window !== "undefined") {
  window.__lmmBindingJobsSize = () => bindingJobs.size;

  // Exposed for the GenericPlanView scenario only (issue 334, the m8
  // carry): the fallback renderer's whole contract is about a kind wired
  // BEFORE its renderer exists, so by construction no control in this
  // application ever opens one - every registered kind has a renderer
  // (planrenderers.js). Handing a test the same entry point every control
  // uses is the only way to drive the fallback through the real modal, the
  // real Confirm and a real job rather than asserting about a component in
  // isolation. It adds no capability: openPlan only computes a plan, which
  // is exactly what a POST from the console could already do.
  window.__lmmOpenPlan = (spec) => actions.openPlan(spec);
}

/** startBinding runs work as origin's binding: recorded in bindingJobs
 * until it settles, keyed so a concurrent binding for a DIFFERENT origin is
 * never disturbed. Shared by confirmPlan, retryInstallOverwrite and
 * startToggle - the entry points that write into state.origins. */
async function startBinding(origin, work) {
  const promise = work();
  bindingJobs.set(origin, promise);
  try {
    await promise;
  } finally {
    if (bindingJobs.get(origin) === promise) bindingJobs.delete(origin);
  }
}

/** awaitBindings snapshots every currently in-flight binding and waits for
 * all of them - onJobDone's own use, since a job that just finished could be
 * the one behind ANY of them, not necessarily the most recent. Snapshotting
 * before awaiting (rather than awaiting bindingJobs.values() live) matches
 * the original single-bindingJob fencing: a binding that STARTS after this
 * call began is a different job's concern, not this completion's. */
function awaitBindings() {
  return Promise.allSettled([...bindingJobs.values()]);
}

// jobDoneWaiters lets one caller await a SPECIFIC job id's terminal summary
// (issue 332's sequenced batches - the library batch bar's enable/disable/
// uninstall, and every per-mod job kind_toggle.go and kind_uninstall.go's
// docs name: "sequence per-mod batch jobs... start the next only after the
// previous job's job_done frame", the wire's own caveat against the 8-job
// running cap AND core's own beginOp serialisation). bindingJobs above
// answers a different question ("is ANY start still in flight") for the
// single global onJobDone toast decision; this answers "has THIS ONE job
// finished" for code that needs to run its own next step only after it has.
const jobDoneWaiters = new Map();

// jobEndings is every job this page has seen end, by id: {summary, after,
// lost}. It is what makes an ending happen ONCE per job, however many ways
// it arrives (a live job_done frame, a reconnect's snapshot, a direct
// lookup - activity.js#connectActivity), and what a late binding consults:
// a job's end can be applied before the start that names it has been read,
// so waitForJobDone and toggleack.js#bind both look here first. `after` is
// the slice fence's mark at that end: a read claimed above it was asked for
// AFTER the job ended, which is what a toggle request's success waits for.
// One small record per job this tab saw end; the page never forgets one
// mid-session.
const jobEndings = new Map();

// toggles is the enable/disable request ledger (toggleack.js) - the only
// writer of state.toggleRequests.
const toggles = createToggleLedger(store, {
  endingOf: knownEnding,
  fence: slices,
  onUnread: toggleUnread,
});

/** knownEnding is jobID's ending if this page knows one, or undefined.
 *
 * A job this page just learned the id of can have ended already in two
 * ways: its job_done frame was applied first (jobEndings has it), or it
 * started AND ended while the activity stream was down, so the only record
 * is its terminal row in the reconnect's snapshot - which reconciled only
 * the jobs the page knew of at the time, and this one it did not. The
 * second is ended here, through onJobDone like any other, the moment the
 * page learns it is its own. */
function knownEnding(jobID) {
  if (!jobEndings.has(jobID)) {
    const row = (store.get().jobsIndex ?? []).find((j) => j.id === jobID);
    if (row && row.state !== "running") onJobDone(row);
  }
  return jobEndings.get(jobID);
}

/** waitForJobDone resolves with jobID's own terminal summary. Checks
 * knownEnding FIRST, synchronously, before ever registering a waiter: the
 * activity stream can deliver a job's job_started AND job_done frames
 * before the POST /api/v1/jobs response that names it has even been read
 * (bindingJobs' own doc comment - "observed, not hypothetical"), so a naive
 * "subscribe, then wait" would miss a job that was already finished by the
 * time this is called. */
function waitForJobDone(jobID) {
  const ended = knownEnding(jobID);
  if (ended) return Promise.resolve(ended.summary);
  return new Promise((resolve) => jobDoneWaiters.set(jobID, resolve));
}

/** watchedJobs is every job something on this page is waiting on - a
 * sequenced batch's current row, or a toggle request's own job. A
 * reconnecting activity stream reconciles each (activity.js). */
function watchedJobs() {
  return [...jobDoneWaiters.keys(), ...toggles.runningJobIDs()];
}

/** resolveWaiter hands a job's terminal summary to whatever
 * startSequencedBatch step is waiting on it, once. */
function resolveWaiter(summary) {
  const waiter = jobDoneWaiters.get(summary.id);
  if (!waiter) return;
  jobDoneWaiters.delete(summary.id);
  waiter(summary);
}

/**
 * startSequencedBatch runs one job per item in `items`, strictly one at a
 * time - the wire's own sequencing caveat - registering every item's origin
 * as "on screen" for the WHOLE batch (activity.js#registerOrigin) so no
 * individual job's completion produces its own toast; a single END-OF-BATCH
 * toast is pushed once every item has settled (design doc's "a single
 * end-of-batch toast" applied to this unit's batch bar). Each item's own
 * origin is left in state.origins afterwards (not cleared), so a row still
 * on screen keeps showing that job's own inline Done/Failed outcome - the
 * "per-row inline progress" half of the same sentence - until the row's own
 * InlineJob is dismissed.
 *
 * `run(item)` starts one item's job and returns its job id; `labelOf(item)`
 * names it for the failure list; `verb` is the toast's own past-tense word
 * ("Enabled", "Disabled", "Uninstalled"). The optional `onBound(item,
 * jobID)` hears each item's binding the moment it is made - or `null` when
 * that item's start failed - which is how a batch toggle's per-row
 * acknowledgment learns which job is its own (issue 432).
 *
 * A job this page lost sight of (onJobLost) ends its wait like any other
 * ending, so the batch carries on - but it is tallied as an unknown
 * outcome, not a failure: the server may well have done it. So is a start
 * the server never answered (api.js#NoAnswerError), which `onBound` hears
 * as `(item, null, err)`.
 */
async function startSequencedBatch(
  items,
  { run, originOf: itemOrigin, labelOf, verb, onBound },
) {
  const unregisters = items.map((item) => registerOrigin(itemOrigin(item)));
  const failed = [];
  const unknown = [];
  try {
    for (const item of items) {
      const origin = itemOrigin(item);
      let jobID;
      try {
        jobID = await run(item);
      } catch (err) {
        onBound?.(item, null, err);
        const tally = err instanceof NoAnswerError ? unknown : failed;
        tally.push(labelOf(item));
        continue;
      }
      store.set({ origins: { ...store.get().origins, [origin]: jobID } });
      onBound?.(item, jobID);
      const summary = await waitForJobDone(jobID);
      if (summary.lost) unknown.push(labelOf(item));
      else if (summary.state === "failed") failed.push(labelOf(item));
    }
  } finally {
    unregisters.forEach((unregister) => unregister());
  }
  const ok = items.length - failed.length - unknown.length;
  pushToast({
    tone: failed.length + unknown.length > 0 ? "failure" : "success",
    title: `${verb} ${ok}/${items.length} mod${items.length === 1 ? "" : "s"}`,
    detail: [
      failed.length > 0 && `Failed: ${failed.join(", ")}`,
      unknown.length > 0 && `Outcome unknown: ${unknown.join(", ")}`,
    ]
      .filter(Boolean)
      .join(" · "),
  });
}

/** startBatchToggle sequences an enable/disable job per mod (the library
 * batch bar's Enable/Disable, issue 332) - the same per-mod origin
 * ("mod:{source}/{id}:toggle") the row's own toggle and the slide-over's
 * Enable/Disable button already use (modrows.js#modOriginPattern), so a
 * visible row shows the SAME inline progress whichever control started it.
 *
 * `mods` are {key, source_id, id, name}. Every one is entered in the toggle
 * ledger on the click (issue 432) - pending from that frame until its OWN
 * job, started when the batch reaches it, has ended. A mod that already has
 * a request in flight is left out: the ledger holds one per mod. */
async function startBatchToggle(action, mods) {
  const context = routeContext();
  const opened = toggles.open(context, mods, action === "enable");
  const entryOf = new Map(opened.map((entry) => [entry.modKey, entry]));
  const items = mods.filter((mod) => entryOf.has(mod.key));
  if (items.length === 0) return;
  await startSequencedBatch(items, {
    run: (mod) =>
      startToggleJob(action, mod.source_id, mod.id, context).then((r) => r.id),
    originOf: (mod) => modToggleOrigin(mod.source_id, mod.id),
    labelOf: (mod) => mod.name ?? mod.key,
    verb: action === "enable" ? "Enabled" : "Disabled",
    onBound: (mod, jobID, err) => {
      const entry = entryOf.get(mod.key);
      if (jobID) toggles.bind(entry, jobID);
      else if (err instanceof NoAnswerError) toggleUnanswered(entry, err);
      else toggles.drop(entry);
    },
  });
}

/**
 * toggleUnanswered ends a toggle request whose start the server never
 * answered (api.js#jobStartDeadlineMillis). Nothing says whether the change
 * happened - the start may never have left the browser, or the server may
 * have acted on it and never said so - so nothing is reverted on the
 * deadline alone: the library is re-read, the request holds its value until
 * that read lands (toggleack.js's "unanswered"), and the control then shows
 * the read. Toasted here, because no control has anything to show for a
 * start that never produced a job.
 */
function toggleUnanswered(entry, err) {
  toggles.unanswered(entry, slices.mark());
  hydrate(store.get().route, { rehydrate: true });
  const seconds = Math.round(err.deadlineMillis / 1000);
  pushToast({
    tone: "failure",
    title: "lmm serve did not answer",
    detail: `${entry.want ? "Enable" : "Disable"} ${entry.name ?? entry.modKey}: the server did not answer within ${seconds} seconds, so the change may or may not have been applied. The row will show what the server reports once it answers.`,
  });
}

/**
 * toggleUnread tells the user a toggle request ended without a read of what
 * its mod is now (toggleack.js's "unread"): the library read after it
 * failed, or did not land before its deadline. The row is showing the last
 * library document the server sent, which may be from before the change,
 * and nothing on screen says so except this.
 */
function toggleUnread(entry, reason) {
  const name = entry.name ?? entry.modKey;
  scheduleUnreadReread(entry);
  pushToast({
    tone: "failure",
    title: `The current state of ${name} could not be read`,
    detail: `After the request to ${entry.want ? "enable" : "disable"} it, the library could not be read (${reason}). The row shows the last state lmm serve reported, and updates once a read succeeds.`,
  });
}

// unreadRereadEntries are the requests waiting on the one re-read already
// scheduled - a batch whose reads all failed schedules one read, not one
// per mod.
let unreadRereadEntries = null;

/** scheduleUnreadReread re-reads the route once, a little later, when a
 * request that settled unread belongs to the context still on screen by
 * then. Once only: the request has already settled, so a read that fails
 * again settles nothing and schedules nothing. */
function scheduleUnreadReread(entry) {
  if (unreadRereadEntries) {
    unreadRereadEntries.push(entry);
    return;
  }
  unreadRereadEntries = [entry];
  setTimeout(() => {
    const entries = unreadRereadEntries;
    unreadRereadEntries = null;
    const route = store.get().route ?? {};
    if (route.view !== "home" && route.view !== "mod") return;
    if (!entries.some((e) => toggleEntryInContext(e, route))) return;
    hydrate(route);
  }, unreadRereadDelayMillis);
}

/** routeContext is the game/profile the route on screen is scoped to. */
function routeContext() {
  return {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
}

/**
 * startUninstallBatch sequences an uninstall job per mod - never a
 * server-side loop over them (the wire's own "deliberately NOT a new batch
 * endpoint" ruling, task-A report §8).
 *
 * Each mod is RE-PLANNED immediately before its own apply, exactly the same
 * rule kind_updates.go's own Apply loop follows (Ruling 5: a plan is a
 * contract about a world that has not moved). uninstallbatchmodal.js's own
 * preview plans every selected mod UP FRONT so the confirm screen has
 * something to show - but a plan computed before the batch even started is
 * STALE by the time the SECOND mod's turn comes, because the FIRST mod's
 * own uninstall already changed "installed mods" (observed: core's
 * installedSnapshot check refused exactly this with "plan is stale" the
 * first time this was wired straight to the preview's own plan ids).
 * Redeeming the preview's plan_id would only ever work for the batch's
 * first item; re-planning here is what makes every item after it safe.
 */
async function startUninstallBatch(mods) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await startSequencedBatch(mods, {
    run: async (mod) => {
      const response = await planMutation(
        "uninstall",
        { mod_id: mod.id, source_id: mod.source_id },
        context,
      );
      const { id: jobID } = await startJob(response.plan_id, {});
      return jobID;
    },
    originOf: (mod) => `mod:${mod.source_id}/${mod.id}:uninstall`,
    labelOf: (mod) => mod.name ?? `${mod.source_id}:${mod.id}`,
    verb: "Uninstalled",
  });
}

/** Redeems the open modal's plan handle, starting its Apply as a job
 * (POST /api/v1/jobs) and binding it to the control that opened the modal.
 *
 * The store learns about the job from TWO directions: the job id lands here
 * immediately, so the control can morph on the very next render, while the
 * job's own summary and progress arrive on the activity stream. That is why
 * origins is written here and jobsIndex is not - one writer each. */
async function confirmPlan() {
  const modal = store.get().modal;
  if (!modal || modal.status !== "ready") return;

  store.set({ modal: { ...modal, status: "starting" } });
  // Issue 666 review: where the user was when they confirmed, so an
  // import's switch is followed only if they are still there.
  const { game: atGame, profile: atProfile, view: atView } = store.get().route;
  // Issue 530: confirming a mismatched update-from-file plan IS the answer
  // to its one question - confirmplan.js labels that click "Update anyway";
  // issue 535's install from a file (an import_archive plan) the same, as
  // "Install anyway".
  //
  // Issue 437: confirming a copy into a profile that already lists the mod
  // is the replace - confirmplan.js labels that click "Replace".
  //
  // Issue 666: an import switches to its profile only when the plan's
  // checkbox says so AND the import installs what it records
  // (importSwitches) - never for an import into the active profile.
  const applyOptions =
    fromFileKinds.has(modal.kind) && modal.plan?.match === "mismatch"
      ? { ...(modal.applyOptions ?? {}), accept_mismatch: true }
      : modal.kind === "mod_copy" && copyReplaces(modal.plan)
        ? { ...(modal.applyOptions ?? {}), replace: true }
        : modal.kind === "profile_import"
          ? {
              ...(modal.applyOptions ?? {}),
              switch: importSwitches(modal.plan, modal.applyOptions),
            }
          : modal.applyOptions;
  await startBinding(modal.origin, async () => {
    try {
      const { id: jobID } = await startJob(modal.planID, applyOptions);
      if (store.get().modal?.seq !== modal.seq) return;
      if (overwriteRetryKinds.has(modal.kind)) {
        rememberInstallRequest(
          modal.origin,
          modal.kind,
          modal.options,
          modal.applyOptions,
        );
      }
      if (
        modal.kind === "profile_import" &&
        modal.plan?.collection?.source?.manual_download
      ) {
        rememberFillTarget(jobID, {
          game: (modal.context ?? routeContext()).game,
          profile: modal.plan?.profile?.name,
        });
      }
      if (fomodKinds.has(modal.kind)) {
        rememberFomodRequest(modal.origin, {
          kind: modal.kind,
          planOptions: modal.options,
          applyOptions,
          context: modal.context,
          title: modal.title,
          openerSelector: modal.openerSelector,
        });
      }
      rememberJobFacts(jobID, {
        startedOn: { game: atGame, profile: atProfile, view: atView },
        collection:
          modal.kind === "profile_import" &&
          Boolean(modal.plan?.collection || modal.plan?.workshop_collection),
        options: modal.options,
        fileName: uploadFiles.get(modal.options?.upload_id)?.name,
      });
      store.set({
        modal: reopened(modal.returnTo),
        origins: { ...store.get().origins, [modal.origin]: jobID },
      });
      showDetachedProgress(modal.origin, jobID, modal.kind);
      modal.onConfirmed?.();
    } catch (err) {
      if (store.get().modal?.seq !== modal.seq) return;
      store.set({ modal: { ...modal, status: "error", ...describe(err) } });
    }
  });
}

// fromFileKinds is every plan kind whose plan can say its archive is not the
// file expected of it (match "mismatch") - answered by accept_mismatch.
const fromFileKinds = new Set(["update_from_archive", "import_archive"]);

// overwriteRetryKinds is every plan kind whose *core.ConflictError
// failures.js's nextStepFor implies an Overwrite affordance for - see that
// file's own conflictKinds. install and import_archive (issue 333) both
// take the identical "accept_conflicts" apply-time field, so one retry path
// serves both.
const overwriteRetryKinds = new Set([
  "install",
  "import_archive",
  // Issue 689: a reinstall deploys as an install does.
  "mod_reinstall",
]);

// installRequests remembers the exact (kind, plan-time, apply-time) request
// behind each ORIGIN that has successfully STARTED a job whose kind is in
// overwriteRetryKinds - the conflict round trip's (failures.js/tray.js) only
// source for what to re-plan once that job fails with *core.ConflictError:
// the failed job's own summary carries the typed envelope, never the
// request that produced it (activity.go's jobSummary has no such field - it
// is the tray's job to offer the next step, not the registry's to remember
// why). Overwritten on every (re-)start of the same origin, so a
// retry-after-retry always answers from the MOST RECENT attempt.
const installRequests = new Map();

function rememberInstallRequest(origin, kind, planOptions, applyOptions) {
  installRequests.set(origin, { kind, planOptions, applyOptions });
}

/**
 * canRetryInstallOverwrite reports whether retryInstallOverwrite has
 * anything to re-plan for jobID (I3, unit 5 fix wave): installRequests is a
 * page-lifetime Map, so a failed install's tray entry - itself server-side
 * and reload-durable via GET /api/v1/jobs - can outlive the ONLY record of
 * what to re-plan. The failed job's own summary carries no source_id/mod_id/
 * options of its own to rebuild it from (activity.go's jobSummary; a failed
 * job's Result is never populated either) - only its typed conflict details,
 * which name the file's CURRENT owner, not the mod that failed to install -
 * so after a reload this is honestly false rather than a guess. The tray
 * button reads this to disable itself instead of silently doing nothing.
 */
function canRetryInstallOverwrite(jobID) {
  const origin = originOf(jobID);
  return Boolean(origin && installRequests.get(origin));
}

/**
 * retryInstallOverwrite answers a failed install's conflict the way v2 Phase
 * 3 Ruling 1 answers every mid-flight decision: not a callback into Apply,
 * but a fresh Plan/Apply re-run with the matching option set - here,
 * accept_conflicts. The re-plan's own Apply finds the cache the refused
 * attempt already warmed (kind_install.go's own doc comment), so it
 * downloads nothing the second time.
 *
 * Routed through startBinding under the SAME origin the original install
 * used: the map-keyed bindingJobs fix (issue 331 carry-in) is what makes this
 * safe to fire while a DIFFERENT row's install is independently in flight -
 * two origins' bindings never see each other.
 */
async function retryInstallOverwrite(jobID) {
  const origin = originOf(jobID);
  const req = origin && installRequests.get(origin);
  if (!req) {
    // Reachable only if something fires this despite canRetryInstallOverwrite
    // saying no (the tray button is disabled in that case) - a toast rather
    // than the silent no-op this used to be (I3): a failure whose next step
    // does nothing at all is worse than one with no next step offered.
    pushToast({
      tone: "failure",
      title: "Can't retry",
      detail:
        "This install must be retried from a fresh attempt - the page was reloaded since it started.",
    });
    return;
  }

  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await startBinding(origin, async () => {
    try {
      const response = await planMutation(req.kind, req.planOptions, context);
      const { id: newJobID } = await startJob(response.plan_id, {
        ...req.applyOptions,
        accept_conflicts: true,
      });
      const fomodReq = fomodRequests.get(origin);
      if (fomodReq) {
        fomodRequests.set(origin, {
          ...fomodReq,
          applyOptions: { ...fomodReq.applyOptions, accept_conflicts: true },
        });
      }
      rememberInstallRequest(
        origin,
        req.kind,
        req.planOptions,
        req.applyOptions,
      );
      store.set({ origins: { ...store.get().origins, [origin]: newJobID } });
    } catch (err) {
      pushToast({
        tone: "failure",
        title: "Overwrite failed",
        detail: err instanceof ApiError ? err.message : String(err),
      });
    }
  });
}

// fomodKinds is every plan kind whose job can come back with a FOMOD
// installer's question (issue 615): as its failure (a single install, an
// archive import, an update from a file, a reconfigure) or on its result (a
// batch install, a profile import, an update batch's skips). Each takes
// the answers as the identical "fomod" apply-time option.
const fomodKinds = new Set([
  "install",
  "collection_finish",
  "collection_update",
  "import_archive",
  "profile_import",
  "update_from_archive",
  "mod_fomod",
  "mod_reinstall",
  "updates",
  "profile_fill",
]);

// fomodRequests remembers, per origin, the request behind the last job of a
// fomodKinds kind it started - {kind, planOptions, applyOptions, context,
// title} - so a question that job raises can be answered by re-posting the
// same plan and job with the answers (installRequests' reason, for the
// conflict round trip). fomodWalks remembers where each mod's walk stopped
// last round (fomod.js#wizardPages). Both are page-lifetime: after a
// reload the question is still shown, but answering starts afresh.
const fomodRequests = new Map();
const fomodWalks = new Map();

// uploadFiles maps a profile-import upload's id to the File it was made
// from (issue 615). The profile_import plan reads its upload and removes it
// (kind_profile_import.go), so re-posting that request for a FOMOD answer
// uploads the same file again under a new id.
const uploadFiles = new Map();

// fillTargets maps a collection import's job to the profile it saved with
// mods pending (issue 608): the account is not served downloads, so the
// finished import's tray row offers the fill drop zone for that profile.
// Page-lifetime, like fomodRequests: after a reload the profiles modal's
// "Fill from downloads…" is the way in.
const fillTargets = new Map();

function rememberFillTarget(jobID, target) {
  if (jobID && target?.profile) fillTargets.set(jobID, target);
}

/** fillTargetFor is the {game, profile} jobID's import left pending, or
 * null. */
function fillTargetFor(jobID) {
  return fillTargets.get(jobID) ?? null;
}

/** rememberUploadFile records which file an upload was made from. */
function rememberUploadFile(uploadID, file) {
  if (uploadID && file) uploadFiles.set(uploadID, file);
}

/** freshUpload re-uploads the file behind planOptions.upload_id, when
 * there is one, answering the options to plan with. */
async function freshUpload(planOptions) {
  const id = planOptions?.upload_id;
  if (!id) return planOptions;
  const file = uploadFiles.get(id);
  if (!file) {
    throw new Error(
      "The imported file is no longer available to this page; import it again to answer its installer.",
    );
  }
  const staged = await uploadArchive(file);
  uploadFiles.delete(id);
  uploadFiles.set(staged.upload_id, file);
  return { ...planOptions, upload_id: staged.upload_id };
}

function rememberFomodRequest(origin, req) {
  fomodRequests.set(origin, req);
  fomodWalks.delete(origin);
}

/** canAnswerFomod reports whether answerFomod can re-post jobID's request. */
function canAnswerFomod(jobID) {
  const origin = originOf(jobID);
  return Boolean(origin && fomodRequests.get(origin));
}

/** openFomodWizard opens the installer wizard over question for origin.
 * Opened over Finish collection (issue 660), it goes back there once
 * answered or cancelled. */
function openFomodWizard(question, origin) {
  const current = store.get().modal;
  modalSeq += 1;
  const req = fomodRequests.get(origin);
  store.set({
    modal: {
      returnTo:
        current?.type === "finish-collection"
          ? { ...current, seq: undefined }
          : undefined,
      type: "fomod",
      seq: modalSeq,
      question,
      origin,
      start: fomodWalks.get(origin) ?? {},
      title: req?.title
        ? `${req.title}: installer options`
        : "Installer options",
      // The wizard opens when a job ends, long after the control that
      // started the flow was focused: a flow that names a stable opener gets
      // focus back there on Escape or Cancel (modal.js).
      openerSelector: req?.openerSelector,
    },
  });
}

/** answerFomod opens the wizard for a failed job's question (the tray's
 * "Answer installer…"). */
function answerFomod(job) {
  const question = fomodQuestionFor(job?.error?.details);
  const origin = originOf(job?.id);
  if (!question || !origin || !fomodRequests.get(origin)) {
    pushToast({
      tone: "failure",
      title: "Can't answer",
      detail:
        "This installer must be answered from a fresh attempt - the page was reloaded since it started.",
    });
    return;
  }
  openFomodWizard(question, origin);
}

/**
 * submitFomod answers a question the way every mid-flight decision is
 * answered (v2 Phase 3 Ruling 1): a fresh Plan/Apply of the same request
 * with the answers in "fomod", merged over the answers earlier rounds
 * gave. The server kept the downloads, so the re-run fetches nothing again;
 * a question it raises again (a step the answers made visible) opens the
 * wizard once more, where this round stopped.
 */
async function submitFomod(origin, answers, walked, mods = []) {
  const req = fomodRequests.get(origin);
  closeModal();
  if (!req) return;
  const fomod = { ...(req.applyOptions?.fomod ?? {}), ...answers };
  const applyOptions = { ...(req.applyOptions ?? {}), fomod };
  // An update batch re-posts only the mods that asked; the rest are done.
  // The answers' keys are not always mods (issue 634: one file's installer
  // is answered under its file), so the mods are counted apart.
  const fomodMods = [...new Set([...(req.fomodMods ?? []), ...mods])];
  const basePlanOptions =
    req.kind === "updates"
      ? { ...(req.planOptions ?? {}), mods: fomodMods }
      : req.planOptions;
  const context = req.context ?? routeContext();
  await startBinding(origin, async () => {
    try {
      // Only profile_import's plan consumes its upload; import_archive and
      // update_from_archive keep theirs until an Apply succeeds
      // (kind_import_archive.go), so their re-post plans the same one.
      const planOptions =
        req.kind === "profile_import"
          ? await freshUpload(basePlanOptions)
          : basePlanOptions;
      const response = await planMutation(req.kind, planOptions, context);
      const { id: jobID } = await startJob(response.plan_id, applyOptions);
      fomodRequests.set(origin, {
        ...req,
        planOptions,
        applyOptions,
        fomodMods,
      });
      fomodWalks.set(origin, { ...(fomodWalks.get(origin) ?? {}), ...walked });
      if (overwriteRetryKinds.has(req.kind))
        rememberInstallRequest(origin, req.kind, planOptions, applyOptions);
      store.set({ origins: { ...store.get().origins, [origin]: jobID } });
    } catch (err) {
      pushToast({
        tone: "failure",
        title: "Installer answers not applied",
        detail: err instanceof ApiError ? err.message : String(err),
      });
    }
  });
}

/**
 * fomodQuestionOf finds the FOMOD question a finished job raised: its
 * failure's details, or - for a batch that reports it on its result - the
 * result's fomod_choices_required (an install batch, a profile import) or
 * its skipped updates' questions. Null when there is none.
 */
// resultQuestionKinds are the kinds that report a question on their RESULT
// (the job succeeds, having refused with nothing written, or skipped).
const resultQuestionKinds = new Set(["install", "updates", "profile_import"]);

async function fomodQuestionOf(summary) {
  if (summary.state === "failed")
    return fomodQuestionFor(summary.error?.details);
  if (!resultQuestionKinds.has(summary.kind)) return null;
  let status;
  try {
    status = await jobStatus(summary.id);
  } catch {
    return null;
  }
  const result = status?.result;
  const asked = fomodQuestionFor(result?.fomod_choices_required);
  if (asked) return asked;
  const skipped = Array.isArray(result?.skipped) ? result.skipped : [];
  return fomodQuestionFor(
    mergeQuestions(skipped.map((s) => s?.fomod_choices_required)),
  );
}

/**
 * Starts an enable/disable job directly - the one sanctioned plan-free
 * mutation path (kind_toggle.go) - and binds it to the control that started
 * it, mirroring confirmPlan's own bindingJob fencing so onJobDone's
 * toast-vs-inline decision can never race a job that finishes before its
 * own start response has even been read.
 *
 * A failure to START (a 409 over the queue-depth cap, a network error) has
 * no modal to render in the way a plan's error state does - unlike every
 * other mutation in this application, a toggle has no Plan step at all - so
 * it becomes a toast instead, the same "the origin isn't on screen to say
 * so" surface every other unseen outcome already uses.
 *
 * `mod` is {key, source_id, id, enabled, name} - the library row, the
 * slide-over's row and the full mod page's own installed mod all carry
 * them - and the request is the opposite of `enabled`. It is entered in the
 * toggle ledger (issue 432) before the POST goes out, which is what every
 * control renders from in the same frame; a mod that already has a request
 * in flight is left alone. The entry is bound to the job the start answers
 * with, dropped when the start made none, and ended as unanswered when the
 * start's deadline passes with no answer at all (toggleUnanswered).
 */
async function startToggle(mod) {
  const context = routeContext();
  const want = !mod.enabled;
  const [entry] = toggles.open(context, [mod], want);
  if (!entry) return;
  const action = want ? "enable" : "disable";
  const origin = modToggleOrigin(mod.source_id, mod.id);
  await startBinding(origin, async () => {
    try {
      const { id: jobID } = await startToggleJob(
        action,
        mod.source_id,
        mod.id,
        context,
      );
      store.set({ origins: { ...store.get().origins, [origin]: jobID } });
      toggles.bind(entry, jobID);
    } catch (err) {
      if (err instanceof NoAnswerError) {
        toggleUnanswered(entry, err);
        return;
      }
      toggles.drop(entry);
      pushToast({
        tone: "failure",
        title: `${action} failed`,
        detail: err instanceof ApiError ? err.message : String(err),
      });
    }
  });
}

/**
 * refreshAfterModSetting re-reads whatever is on screen after a
 * lock/unlock/update-policy write - a THIN, synchronous mutation
 * (api_mod_settings.go), not a job, so there is no onJobDone re-hydrate to
 * do this automatically the way every job-backed mutation gets for free.
 * Refreshes the library's own mods document when the slide-over (or the
 * plain library table) is what is on screen, and re-runs the full mod
 * page's own hydrate when the edit came from THAT mod's own full page -
 * both are cheap enough to always re-run rather than trying to patch the
 * single field that changed into two different documents by hand.
 */
async function refreshAfterModSetting(sourceID, modID) {
  const route = store.get().route;
  if (
    route.view === "mod" &&
    route.sourceID === sourceID &&
    route.modID === modID
  ) {
    await hydrateModPage(route, { game: route.game, profile: route.profile });
    return;
  }
  await reload("mods", "/api/v1/mods");
}

/** setModLock/clearModLock/setModUpdatePolicy are the slide-over's and the
 * full mod page's editable lock/policy controls - direct API calls (no
 * plan, no job), refreshing whatever is on screen on success and otherwise
 * rejecting with the ApiError the caller renders inline (there is no modal
 * or toast for these - the control that submitted the edit is right there
 * on screen to say what went wrong). */
async function setModLock(sourceID, modID, version) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await apiSetModLock(sourceID, modID, version, context);
  await refreshAfterModSetting(sourceID, modID);
}

async function clearModLock(sourceID, modID) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await apiClearModLock(sourceID, modID, context);
  await refreshAfterModSetting(sourceID, modID);
}

async function setModUpdatePolicy(sourceID, modID, policy) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await apiSetModUpdatePolicy(sourceID, modID, policy, context);
  await refreshAfterModSetting(sourceID, modID);
}

/** setModConvert is `lmm mod convert` (C-3) - the fourth mod setting, and
 * the same shape as the other three: one gated write, nothing to preview,
 * refreshing whatever is on screen on success. It is only ever offered for
 * a mod whose ModListing carries a non-null convert_paks, which is the wire
 * saying pak conversion applies to this mod at all. */
async function setModConvert(sourceID, modID, enabled) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await apiSetModConvert(sourceID, modID, enabled, context);
  await refreshAfterModSetting(sourceID, modID);
}

/** openManagedElsewhereModal opens issue 684's "Managed by another program…"
 * for one installed mod: the modal asks which program (optional) and
 * confirms. The row menu that opens it has closed by then, so the profile
 * picker's trigger is not a fit; openerSelector names the row's own ⋯
 * button, which stays mounted. */
function openManagedElsewhereModal(mod, openerSelector) {
  store.set({
    modal: {
      type: "managed-elsewhere",
      mod: { source_id: mod.source_id, id: mod.id, name: mod.name },
      openerSelector:
        openerSelector ??
        `[data-mod="${CSS.escape(`${mod.source_id}:${mod.id}`)}"] [data-action="row-menu"]`,
    },
  });
}

/** setModManagedElsewhere/clearModManagedElsewhere are issue 684's hand-over
 * and its undo - the same single-step shape as the settings above. The
 * library is re-read on success (the row's mark, its hidden actions); the
 * health and conflicts reads follow, since what verify checks and which
 * paths lmm claims both changed. A failure rejects with the ApiError for
 * the caller to show. */
async function setModManagedElsewhere(sourceID, modID, by) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  const result = await apiSetModManagedElsewhere(sourceID, modID, by, context);
  await refreshAfterModSetting(sourceID, modID);
  return result;
}

async function clearModManagedElsewhere(sourceID, modID) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  const result = await apiClearModManagedElsewhere(sourceID, modID, context);
  await refreshAfterModSetting(sourceID, modID);
  return result;
}

/** restoreReplacedFiles opens issue 683's restore plan for a mod whose files
 * another program replaced: the offer "Manage with lmm again" makes (issue
 * 684, managedAgainToast), whose toast passes {source_id, mod_id, mod_name}.
 * It only plans; the restore runs when the user confirms that plan. */
function restoreReplacedFiles(mod) {
  if (!mod?.source_id || !mod?.mod_id) return;
  openRestoreReplaced({
    actions: { openPlan },
    finding: mod,
    origin: `managed:${mod.source_id}:${mod.mod_id}:restore`,
  });
}

/** setModCategory is issue 592's user category - the same single-step shape as
 * the settings above. The mods list is re-read on success, so a grouped
 * library moves the row to its new group. */
async function setModCategory(sourceID, modID, category) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await apiSetModCategory(sourceID, modID, category, context);
  await refreshAfterModSetting(sourceID, modID);
}

/** skipModUpdate/unskipModUpdate are issue 542's "skip this version" and its
 * undo - the same single-step shape as the settings above. A skip moves a
 * row between the updates report's "updates" and "skipped_updates", which
 * only the server decides (core compares versions), so the report is
 * re-read rather than patched here: the Updates card, the library's markers
 * and "Update all" all read it. On the full mod page, its own hydrate re-reads
 * the report along with the mod. */
async function skipModUpdate(sourceID, modID, version) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await apiSkipModUpdate(sourceID, modID, version, context);
  await refreshAfterUpdateSkip(sourceID, modID);
}

async function unskipModUpdate(sourceID, modID) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await apiUnskipModUpdate(sourceID, modID, context);
  await refreshAfterUpdateSkip(sourceID, modID);
}

/** setConflictsKnown runs one mark/unmark (issue 668) and re-reads the
 * conflicts report every surface derives its known state from: the
 * Conflicts card, the library badge, the mod panel and the reorder
 * preview. A failure is the caller's to show. */
async function setConflictsKnown(call, body) {
  const context = {
    game: store.get().route.game,
    profile: store.get().route.profile,
  };
  await call(body, context);
  await reload("conflicts", "/api/v1/conflicts");
}

/** skipAllUpdates/unskipAllUpdates are issue 667's Skip all and Unskip
 * all: issue 542's skip for every update the card shows at once (the rows
 * themselves, {source_id, mod_id, new_version}), and its undo. The report
 * is re-read, as for one skip, since only the server decides which rows
 * move. */
async function skipAllUpdates(updates) {
  const { game, profile } = store.get().route;
  const result = await apiSkipAllUpdates(updates, { game, profile });
  await Promise.all([
    reload("updates", "/api/v1/updates"),
    reload("mods", "/api/v1/mods"),
  ]);
  return result;
}

async function unskipAllUpdates() {
  const { game, profile } = store.get().route;
  const result = await apiUnskipAllUpdates({ game, profile });
  await Promise.all([
    reload("updates", "/api/v1/updates"),
    reload("mods", "/api/v1/mods"),
  ]);
  return result;
}

/** withoutNotices is the updates report with notice - one
 * {kind, source_id, mod_id}, or {all: true} - taken off (issue 679): what
 * the server's next report says once it has forgotten it. An auto_relink
 * left with no job and no re-link is dropped, as the server drops it. */
function withoutNotices(updates, notice) {
  if (!updates) return updates;
  const named = (kind, sourceID, modID) =>
    notice.all ||
    (notice.kind === kind &&
      notice.source_id === sourceID &&
      notice.mod_id === modID);
  const cleared = (updates.manual_only_cleared ?? []).filter(
    (c) => !named("manual_only_cleared", c.source_id, c.mod_id),
  );
  let autoRelink = updates.auto_relink ?? null;
  if (autoRelink) {
    const relinked = (autoRelink.relinked ?? []).filter(
      (r) => !named("relinked", r.source_id, r.from_mod_id),
    );
    autoRelink = { ...autoRelink, relinked };
    if (!autoRelink.job_id && relinked.length === 0) autoRelink = null;
  }
  return {
    ...updates,
    manual_only_cleared: cleared,
    auto_relink: autoRelink,
  };
}

/** dismissUpdateNotices is issue 679's Dismiss on the Updates card's
 * informational notices. The server only forgets its in-memory notice, so
 * the report on screen is patched to match rather than re-read - a re-read
 * is a whole update check. The patch lands only while the route it was
 * made on is still on screen; there it claims the slice, so a read already
 * in flight, which may still carry the notice, cannot land after it - and
 * since that read may also carry news, it is asked again. name is the
 * notice's mod, for the sentence the live region says. A failure is the
 * caller's to show. */
async function dismissUpdateNotices(notice, name = "") {
  const seq = hydrateSeq;
  const { game, profile } = store.get().route;
  const result = await apiDismissUpdateNotices(notice, { game, profile });
  // A route change while the request ran: its own hydrate reads the
  // report afresh, and a claim here would fence that read out.
  if (!isCurrentHydration(seq)) return result;
  const inFlight = Boolean(store.get().loading?.updates);
  const claim = slices.claim(["updates"]);
  slices.commit(
    claim,
    { updates: withoutNotices(store.get().updates, notice) },
    {},
  );
  // issue 679 review: said in Mission Control's live region, since the
  // button - and often the card - that was pressed is gone.
  store.set({
    noticeAnnouncement: {
      text: notice.all
        ? "Dismissed the notices."
        : `Dismissed the notice about ${name || notice.mod_id}.`,
      game,
      profile,
    },
  });
  if (inFlight) reload("updates", "/api/v1/updates");
  return result;
}

async function refreshAfterUpdateSkip(sourceID, modID) {
  const route = store.get().route;
  if (route.view === "mod") {
    await refreshAfterModSetting(sourceID, modID);
    return;
  }
  await Promise.all([
    reload("updates", "/api/v1/updates"),
    reload("mods", "/api/v1/mods"),
  ]);
}

/** reloadModPageSlice re-fetches one of the full mod page's two
 * supplementary reads (detail/versions) in isolation - the I3 retry
 * affordance the four Mission Control reads already offer, applied to this
 * page's own pair. The primary read (ModFiles) has no slice retry of its
 * own; a failure there is the whole page's fatal state, retried by
 * revisiting the route (actions.reloadModPage).
 *
 * Under BOTH fences, like every other document writer in this module
 * (issue 370). It checked `route.view` at entry and nothing at all at the
 * commit, so an answer that resolved after the user had moved on was
 * written into whatever page was on screen by then, and two Retry clicks
 * committed in arrival order - this issue's own shape on a sub-field. The
 * per-key claim is on the sub-field rather than on `modPage`, so a retry
 * of one supplementary read fences the other retries of it AND the full
 * page load that writes it (hydrateModPage claims the same two keys with
 * its extras), without a retry of one read retiring a whole page load that
 * is fetching the files as well. */
async function reloadModPageSlice(key, fetcher) {
  const route = store.get().route;
  if (route.view !== "mod") return;
  const seq = hydrateSeq;
  const pageKey = store.get().modPage?.key;
  const fenceKey = `modPage.${key}`;
  const claim = slices.claim([fenceKey]);
  const context = { game: route.game, profile: route.profile };
  // Both fences in the order commitSlices applies them - the route first
  // (is this context still on screen), the key second (is this still the
  // freshest answer for this sub-field) - written out here rather than
  // through commitSlices, because this is a merge INTO modPage and a
  // top-level slice write is the only shape commit() can express.
  const write = (patch) => {
    if (!isCurrentHydration(seq) || store.get().modPage?.key !== pageKey) {
      slices.release(claim);
      return;
    }
    if (!slices.isCurrent(claim, fenceKey)) return;
    store.set({ modPage: { ...store.get().modPage, ...patch } });
  };
  try {
    const value = await fetcher(route.sourceID, route.modID, context);
    write({ [key]: value, [`${key}Error`]: null });
  } catch (err) {
    const message = err instanceof ApiError ? err.message : String(err);
    write({ [`${key}Error`]: message });
  }
}

/** describe unwraps a rejection into the modal's error/details pair. An
 * ApiError carries the /api/v1 envelope's typed details, which are rendered
 * rather than dropped - they are often the whole answer (which file
 * conflicts, which plan went stale). */
function describe(err) {
  if (err instanceof ApiError)
    return { error: err.message, details: err.details };
  return { error: String(err), details: null };
}

/**
 * Merges patch into the open modal's apply-time options - the "options"
 * member confirmPlan sends POST /api/v1/jobs (issue 331: install's version/file
 * picker is the first renderer that needs to change what Confirm actually
 * submits). A no-op when no modal is open, which happens only if a renderer
 * fires this after the user has already cancelled - nothing left to patch.
 */
/**
 * setPlanConfirmationText records what the user has typed into a
 * destructive plan's own type-the-name gate (C-3: purge).
 *
 * Store state rather than the renderer's own useState, because the thing
 * that READS it is the modal's Confirm button (confirmplan.js), which is a
 * sibling of the renderer and not its child. Written from onInput - an
 * event handler, outside Preact's render/effect cycle - for the same reason
 * setPlanOptions is (plan_install.js's header comment).
 */
function setPlanConfirmationText(text) {
  const modal = store.get().modal;
  if (!modal) return;
  store.set({ modal: { ...modal, confirmationText: text } });
}

function setPlanOptions(patch) {
  const modal = store.get().modal;
  if (!modal) return;
  store.set({
    modal: {
      ...modal,
      applyOptions: { ...(modal.applyOptions ?? {}), ...patch },
    },
  });
}

/** Detaches a finished job from its control, returning it to its idle
 * state. Only ever called for a job that has ENDED - a running job's
 * progress is not dismissible, because hiding a mutation in flight is how a
 * user comes to believe it never happened. */
function clearOrigin(origin) {
  const origins = { ...store.get().origins };
  delete origins[origin];
  store.set({ origins });
}

// succeededOriginReleaseMillis is how long a SUCCEEDED job keeps the control
// it was started from before that control returns to being itself (I-2,
// epic live review).
//
// "The control you clicked morphs into its progress" reads correctly on a
// row or a card, where the outcome simply stays where you left it. On the
// top bar's Deploy it meant the application's primary action was
// unavailable until the user closed a success message: install something
// else, and the way to deploy it was to first dismiss the last deploy's
// "Done". A success has nothing left to say a few seconds later - the tray
// keeps the whole session's record either way - so it hands the control
// back on its own.
//
// FAILURES are deliberately exempt. A failure carries the next step (the
// envelope's own message, and often the affordance that answers it - the
// conflict round trip's Overwrite button lives inside this readout), so it
// waits for the user. Same reason toasts only auto-dismiss on success.
//
// So is every "succeeded" job whose readout carries a next step all the same
// (issue 531): an update batch's job is "succeeded" even when every item
// failed, and its readout then holds the failed item's way out - "Open on
// <source>", "Update from file…" - which a timer took away a few seconds
// after the user had been told to use it, mid-way through choosing the file.
// jobresult.js#readoutHasNextStep says which readouts those are. The delay
// is timers.js#succeededOriginReleaseMillis.

/** releaseSucceededOrigin hands origin's control back once the job it is
 * showing has had its few seconds on screen - unless that readout is
 * carrying something the user still has to act on or read, which waits for
 * them to dismiss it. Guarded on the origin still naming THAT job: a control
 * the user has already started something else from must not be cleared out
 * from under the new job. */
async function releaseSucceededOrigin(origin, summary) {
  // issue 595: the E2E harness holds every succeeded readout (timers.js).
  if (holdSucceededReadouts) return;
  const read = await fetchJobResult(summary.id);
  if (readoutHasNextStep(summary, read)) return;
  setTimeout(() => {
    if (store.get().origins[origin] !== summary.id) return;
    clearOrigin(origin);
  }, succeededOriginReleaseMillis);
}

/** toastDetail is a held job's toast text: its batch tally, then its
 * result's warnings (issue 633), or undefined for neither. */
function toastDetail(tally, read, counted) {
  const parts = [];
  // Issue 660: a collection's job counts its collection - from the result,
  // since a recorded-only import has no tally.
  const label = outcomeLabel(tally, counted);
  if (label) parts.push(label);
  if (read?.warnings?.length > 0) parts.push(read.warnings.join(" "));
  return parts.join(" · ") || undefined;
}

let toastSeq = 0;

/** Pushes a toast. Successes clear themselves after a while; failures do
 * not - a failure nobody saw is the case toasts exist for. A `sticky` toast
 * does not either: a success that still carries something to read (issue
 * 531). Nor does a running job's progress (issue 655): it is replaced by
 * the job's outcome when the job ends. */
function pushToast(toast) {
  const id = `t${++toastSeq}`;
  store.set({ toasts: [...store.get().toasts, { ...toast, id }] });
  if (toast.tone === "success" && !toast.sticky) {
    setTimeout(() => dismissToast(id), toastDismissMillis);
  }
}

function dismissToast(id) {
  const toast = store.get().toasts.find((t) => t.id === id);
  // A running job's progress the user put away stays away; the job's
  // outcome still toasts when it ends.
  if (toast?.tone === "running") dismissedProgress.add(toast.jobID);
  store.set({ toasts: store.get().toasts.filter((t) => t.id !== id) });
}

// jobFacts is what this page knows about a job it started that its summary
// does not say (issue 655): the plan's own request (options), and the name
// of the file an import uploaded - what "Back to import" fills the import
// dialog back in with. Page-lifetime: after a reload a failed import's
// dialog opens with the failure but empty fields. Whether a job imports a
// collection, and where it ran, the summary itself says (jobs.go's
// Collection, Game and Profile), so those survive a reload.
const jobFacts = new Map();

/** rememberJobFacts records facts about jobID (see jobFacts). */
function rememberJobFacts(jobID, facts) {
  jobFacts.set(jobID, facts);
}

/** jobSummaryOf is jobID's row in the jobs index, if the page has it. */
function jobSummaryOf(jobID) {
  return (store.get().jobsIndex ?? []).find((row) => row.id === jobID);
}

/** jobIsCollection reports whether jobID imports a collection: its
 * summary's collection (issue 655), or what this page recorded when it
 * started the job, for the moment before the summary has arrived. */
function jobIsCollection(jobID) {
  if (jobSummaryOf(jobID)?.collection) return true;
  return Boolean(jobFacts.get(jobID)?.collection);
}

/** summaryTitle is a job's name in a sentence ("Collection import"). */
function summaryTitle(summary) {
  return jobTitle(summary.kind, {
    collection: Boolean(summary.collection) || jobIsCollection(summary.id),
    origin: summary.origin,
  });
}

// dismissedProgress holds the jobs whose running toast the user dismissed.
const dismissedProgress = new Set();

/**
 * showDetachedProgress puts a running job's progress in a toast when the
 * control that started it is not on screen (issue 655): a collection import
 * is confirmed in a modal that closes, and a job started from a row the
 * user then navigated away from has left its control behind - either way
 * the page otherwise showed nothing but the bell's count until the job
 * ended. Checked after detachedProgressDelayMillis, so a control that is
 * only re-mounting comes back first; the toast hides itself while the
 * control is back on screen (toasts.js), and is replaced by the outcome
 * when the job ends (onJobDone).
 */
function showDetachedProgress(origin, jobID, kind) {
  setTimeout(() => {
    if (store.get().origins[origin] !== jobID) return;
    if (jobEndings.has(jobID) || dismissedProgress.has(jobID)) return;
    if (isOriginMounted(origin)) return;
    if (store.get().toasts.some((t) => t.jobID === jobID)) return;
    pushToast({
      tone: "running",
      jobID,
      origin,
      kind:
        kind ??
        (store.get().jobsIndex ?? []).find((row) => row.id === jobID)?.kind ??
        "",
      collection: jobIsCollection(jobID),
    });
  }, detachedProgressDelayMillis);
}

// A control showing a running job that leaves the screen hands the job's
// progress to a toast.
onOriginLeft((origin) => {
  const jobID = store.get().origins[origin];
  if (jobID) showDetachedProgress(origin, jobID);
});

/**
 * showRunningJobs is the page's first activity snapshot (issue 655 review
 * S3): a page loaded - or reloaded - while a job runs has no origin for it,
 * so nothing would show that job's progress but the bell's count. Every
 * running job gets its progress toast, named from its summary (a
 * collection import says so, jobs.go's Collection). Later snapshots (a
 * reconnect) leave the toasts as they are.
 */
function showRunningJobs(jobs) {
  for (const job of jobs) {
    if (job.state !== "running") continue;
    if (originOf(job.id) || dismissedProgress.has(job.id)) continue;
    if (store.get().toasts.some((t) => t.jobID === job.id)) continue;
    pushToast({
      tone: "running",
      jobID: job.id,
      kind: job.kind,
      collection: Boolean(job.collection),
      auto: job.origin === "auto",
    });
  }
}

/** dropProgressToast removes jobID's running toast, if it has one. */
function dropProgressToast(jobID) {
  const toasts = store.get().toasts;
  if (!toasts.some((t) => t.tone === "running" && t.jobID === jobID)) return;
  store.set({
    toasts: toasts.filter((t) => !(t.tone === "running" && t.jobID === jobID)),
  });
}

/**
 * refreshSearchResults re-runs whatever search state is currently cached
 * (M5, unit 5 fix wave): a hit's own `installed` flag is only as fresh as
 * the report that produced it, and this application's search reports are
 * NOT part of hydrate()'s own route-scoped refresh (they can be showing on
 * the home route while hydrate() only re-fetches Mission Control's four
 * documents) - without this, a row that had just been installed through it
 * kept offering "Install" until the next explicit search. Both slices are
 * independent, so either, both, or neither may be populated at call time.
 */
function refreshSearchResults() {
  const { omnibarSearch, searchPage } = store.get();
  if (omnibarSearch) searchSources(omnibarSearch.query);
  if (searchPage) runSearchPage(searchPageState(searchPage));
}

/**
 * Handles a job reaching a terminal state, wherever it was started from.
 *
 * Two things follow from any completed mutation. The documents on screen
 * are now stale - a deploy just changed every mod's deployed flag - so the
 * route re-hydrates. And if the control that started it is NOT on screen,
 * the outcome would otherwise be invisible, so it becomes a toast; if it IS
 * on screen it resurfaces there and toasting it too would be telling the
 * user something they are already looking at (design doc §Jobs).
 */
async function onJobDone(summary) {
  // Once per job (jobEndings). The one exception is a job this page had
  // given up on (onJobLost) that turns out to have ended after all: its
  // real outcome is still worth telling, and nothing is waiting on it any
  // more to be told twice.
  const prior = jobEndings.get(summary.id);
  if (prior && !prior.lost) return;

  // Resolve any startSequencedBatch step waiting on THIS job specifically,
  // before anything else - a batch's next item must be able to start the
  // instant this one is known done, not after the (slower) whole-route
  // re-hydrate below.
  resolveWaiter(summary);

  // The toast rule is a question about the screen AS THE JOB LANDED, and
  // the next two lines change that screen: refreshSearchResults puts the
  // omnibar's (and the search page's) result list into its loading state,
  // which unmounts the very row this job's outcome is being rendered on.
  // Asking isOriginMounted afterwards therefore got "no" for every install
  // started from a search row, and every one of them toasted on top of the
  // inline outcome the user was already looking at (C-2). The set is
  // snapshotted here, BEFORE anything can unmount, and consulted below once
  // the origin is actually known.
  const mountedAtCompletion = mountedOriginsSnapshot();

  // The ending is recorded, with the fence's mark at it, and applied to the
  // toggle ledger straight away: a request bound to this job settles now
  // (failed) or once a read issued from here on has been written
  // (succeeded) - the hydrate below is one - and one bound LATER finds the
  // ending here (toggleack.js#bind). All of this runs before this
  // function's first await, which knownEnding relies on.
  const ending = { summary, after: slices.mark(), lost: false };
  jobEndings.set(summary.id, ending);
  // Its progress toast, if it had one, gives way to its outcome below.
  dropProgressToast(summary.id);
  toggles.ended(summary.id, ending);
  hydrate(store.get().route, { rehydrate: true });
  refreshSearchResults();

  // Wait for every currently in-flight start to bind its origin before
  // deciding: see bindingJobs. The job that just finished could be behind
  // ANY of them, not just the most recently started one.
  await awaitBindings();

  const origin = originOf(summary.id);
  if (origin && summary.state === "succeeded")
    releaseSucceededOrigin(origin, summary);

  // Issue 615: a job this page started that came back with a FOMOD
  // installer's question opens the wizard straight away - the user just
  // asked for this install - unless another modal holds the screen, in
  // which case the tray's "Answer installer…" stays the way in.
  if (origin && fomodRequests.has(origin)) {
    const question = await fomodQuestionOf(summary);
    // Issue 660: Finish collection's own "Answer installer…" asks over it.
    const over = store.get().modal;
    if (question && (!over || over.type === "finish-collection")) {
      openFomodWizard(question, origin);
      // A failed job's failure IS the question, which the wizard now asks.
      // A batch that succeeded still says what else happened to it - its
      // failed items, its tally - so its toast is not swallowed.
      if (summary.state === "failed") return;
    }
  }

  // Issue 666: an import this page started that switched to the profile it
  // imported takes the page there, so the library lists that profile's
  // mods - whatever else the page shows of the job.
  if (summary.kind === "profile_import" && jobFacts.has(summary.id)) {
    await followImportSwitch(summary);
  }

  // Either tense counts as "in view": the snapshot answers for a control
  // this function's own refresh took off screen, and the live check for a
  // control that only MOUNTED once the binding landed (a row rendered by
  // the very refresh above).
  if (origin && (mountedAtCompletion.has(origin) || isOriginMounted(origin)))
    return;

  if (summary.state === "failed") {
    // Issue 655: a failure naming several mods (a collection import's)
    // says one line per mod; the engine's joined text stays in the job's
    // details in the tray.
    const items = failuresOf(summary);
    pushToast({
      tone: "failure",
      title: `${summaryTitle(summary)} failed`,
      detail: items.length > 0 ? "" : (summary.error?.error ?? ""),
      items,
      jobID: summary.id,
      ...toastAffordance(summary),
    });
    return;
  }

  // A job that succeeded can still have failed items (issue 531), and then
  // its toast is the failure's only trace once the page has moved on: it
  // reads as one - the tally in its detail, and no timer taking it away.
  //
  // Issue 583: the result document is read only for a kind whose RESULT can
  // hold a next step the summary cannot show (resultMayHoldNextStep). A
  // batch's failed items are already in its tally (issue 364), so every
  // other toast goes up the moment the job ends instead of after a second
  // round trip.
  //
  // Issue 660: a collection's import, update or finish is read too - its
  // result names the profile its items left to finish are in.
  const tally = summary.tally;
  const collection =
    isCollectionTally(tally) ||
    COLLECTION_KINDS.has(summary.kind) ||
    (summary.kind === "profile_import" && jobIsCollection(summary.id));
  const read =
    resultMayHoldNextStep(summary) || collection
      ? await fetchJobResult(summary.id)
      : null;
  const held = readoutHasNextStep(summary, read);
  const counted = collection ? (read?.collection ?? null) : null;
  const finish = counted?.todos > 0 ? counted : null;
  pushToast({
    tone: held && tally ? toastTone(resultTallyTone(tally)) : "success",
    sticky: held,
    title:
      summary.kind === "collection_finish"
        ? "Finish collection done"
        : `${summaryTitle(summary)} finished`,
    // Issue 633: a job held by its warnings (a shared path handed to the
    // next mod in load order) says them here, where the page moved on - a
    // batch's after its tally. Issue 660: a collection's says how many of
    // its mods it installed, and how many need the user ("Imported 38 of
    // 40 mods; 2 need you") - the list itself is Finish collection's.
    detail: finish
      ? collectionTallyLabel(finish)
      : held || counted
        ? toastDetail(tally, read, counted)
        : undefined,
    jobID: summary.id,
    ...(finish ? finishAffordance(summary, finish) : toastAffordance(summary)),
  });
}

/** followImportSwitch follows the profile a finished import switched to
 * (issue 666) - also when the import itself failed some mods, as its
 * switch still ran. The page goes there only while the user is where they
 * confirmed the import: the same game, profile and page, with no dialog
 * open. Otherwise a toast offers "Go to <profile>", so a user who moved on
 * is not pulled away from what they are doing. A switch that did not
 * happen leaves the page where it is; the job's readout says why. */
async function followImportSwitch(summary) {
  if (!summary.game) return;
  const sw = (await fetchJobResult(summary.id))?.importSwitch;
  if (!sw?.switched) return;
  const route = store.get().route;
  if (route.game === summary.game && route.profile === sw.to) return;
  const at = jobFacts.get(summary.id)?.startedOn;
  const stayed =
    at &&
    at.game === summary.game &&
    route.game === at.game &&
    route.profile === at.profile &&
    route.view === at.view &&
    !store.get().modal;
  if (stayed) {
    navigate(contextPath(summary.game, sw.to));
    return;
  }
  pushToast({
    tone: "success",
    sticky: true,
    title: `Switched to ${sw.to}`,
    detail: `${sw.to} is now the active profile of this game.`,
    action: "goToProfile",
    actionLabel: `Go to ${sw.to}`,
    actionArg: { game: summary.game, profile: sw.to },
  });
}

/** goToProfile opens a game's profile ({game, profile}): the "Go to
 * <profile>" of an import that switched while the user was elsewhere
 * (issue 666). */
function goToProfile({ game, profile }) {
  navigate(contextPath(game, profile));
}

// COLLECTION_KINDS are the job kinds that always act on a collection
// (issue 660); a profile_import does when its summary says so.
const COLLECTION_KINDS = new Set(["collection_update", "collection_finish"]);

/** toastTone is the toast tone for a tally's tone: a success, a collection
 * that needs the user (issue 660: "attention", never a green success), or
 * a failure. */
function toastTone(tone) {
  if (tone === "succeeded") return "success";
  if (tone === "attention") return "attention";
  return "failure";
}

/** finishAffordance is a toast's offer of Finish collection for the
 * profile a collection job left items to finish in (issue 660), leading
 * the toast's actions. */
function finishAffordance(summary, finish) {
  return {
    action: "openFinishCollection",
    actionLabel: "Finish collection",
    actionArg: {
      game: summary.game,
      profile: finish.profile,
      at: summary.profile,
    },
  };
}

/**
 * onJobLost ends a job this page can no longer account for: a reconnected
 * activity stream did not carry it and GET /api/v1/jobs/{id} could not
 * either - a 404 (the server restarted, or has aged the job out) or no
 * answer at all (activity.js#connectActivity).
 *
 * Nothing else could ever end it, so everything waiting on it is ended
 * here: a batch's wait resolves with an ending marked `lost`, which the
 * batch tallies as an unknown outcome; a toggle request bound to it is held
 * until a fresh read lands, since the job may well have happened; and a
 * control morphed into its progress is handed back, since
 * that readout would otherwise say "Working…" for good. The route is
 * re-read, so what is on screen afterwards is the server's current state,
 * whatever the lost job did. It always toasts: no control can show an
 * ending that has no summary behind it.
 */
function onJobLost(jobID, err) {
  if (jobEndings.has(jobID)) return;
  const unknown = err instanceof ApiError && err.status === 404;
  const reason = unknown
    ? "the server no longer knows about it (it may have restarted)"
    : `the server could not be asked about it (${err instanceof Error ? err.message : String(err)})`;
  const summary = {
    id: jobID,
    kind: "",
    state: "failed",
    lost: true,
    error: { error: reason },
  };
  resolveWaiter(summary);

  const ending = { summary, after: slices.mark(), lost: true };
  jobEndings.set(jobID, ending);
  dropProgressToast(jobID);
  const requests = toggles.ended(jobID, ending);
  hydrate(store.get().route, { rehydrate: true });

  const origin = originOf(jobID);
  if (origin) clearOrigin(origin);

  const what = requests
    .map(
      (entry) =>
        `${entry.want ? "enable" : "disable"} ${entry.name ?? entry.modKey}`,
    )
    .join(", ");
  pushToast({
    tone: "failure",
    title: "Lost track of a job",
    detail: `Job ${jobID}${what ? ` (${what})` : ""}: ${reason}. What is on screen now is the server's current state.`,
  });
}

// jobToastAffordances maps a job KIND to the one place its outcome
// actually lives, for the kinds whose own surface is gone by the time they
// finish (issue 334, the N7 carry).
//
// profile_import is the case: it is started from inside the profiles modal,
// and the confirm-plan modal REPLACES that modal in the shared slot ("modals
// stack at most one deep", design doc §Modals). So the import's own result -
// a profile that now exists, or does not - lands with nothing on screen that
// shows profiles, and the user has to know to go and re-open "Manage
// profiles…" to find out what they just did. Re-opening the modal FOR them
// was the other option the carry named and is the wrong one: it would seize
// the screen from whatever they moved on to, minutes later, for a job they
// may already have forgotten. An offer they can decline is the honest shape.
//
// Keyed by action NAME rather than by function because a toast is store
// state, and the store holds plain data.
const jobToastAffordances = {
  profile_import: { action: "openProfilesModal", actionLabel: "Open profiles" },
  // Issue 608: a fill is started from the profiles modal or the tray, and
  // the profile's pending mods are listed in the modal.
  profile_fill: { action: "openProfilesModal", actionLabel: "Open profiles" },
};

/** toastAffordance is summary's own extra offer, or nothing.
 *
 * A FAILED import wrote nothing (a collection import is all-or-nothing), so
 * the profiles modal has nothing of it to show - it read as a blank form
 * (issue 655). The failure offers the import dialog again instead, with the
 * failure shown above its forms. */
function toastAffordance(summary) {
  const failed = summary.state === "failed";
  // Issue 660: a finish in which an item failed again leaves the list
  // where it was: the failure offers it again.
  if (failed && summary.kind === "collection_finish") {
    const profile = summary.error?.details?.profile || summary.profile;
    if (profile) return finishAffordance(summary, { profile });
  }
  if (failed && summary.kind === "profile_import") {
    return {
      action: "reopenImport",
      actionLabel: "Back to import",
      actionArg: summary.id,
    };
  }
  return jobToastAffordances[summary.kind] ?? {};
}

/** reopenImport opens the "Import collection…" dialog with the failed
 * import jobID's failure shown above its forms (issue 655), its inputs
 * filled back in from the failed import's own request when this page
 * started it. The import goes into the game the failed one ran for, so a
 * page that has moved to another game goes back to it first. Focus returns
 * to the profile picker's trigger on close: the toast that opened the
 * dialog is gone by then. */
function reopenImport(jobID) {
  const route = store.get().route;
  if (route.view === "chooser") return;
  const summary = jobSummaryOf(jobID);
  const facts = jobFacts.get(jobID);
  const game = summary?.game || route.game;
  const profile = summary?.profile || route.profile;
  if (game && profile && game !== route.game) {
    navigate(contextPath(game, profile));
  }
  const prefill = facts?.options
    ? { ...facts.options, file_name: facts.fileName }
    : undefined;
  store.set({
    modal: {
      type: "import-collection",
      failedJob: jobID,
      prefill,
      openerSelector: ".profile-picker__trigger",
    },
  });
}

/** originOf finds which control (if any) started jobID. */
function originOf(jobID) {
  return Object.keys(store.get().origins).find(
    (origin) => store.get().origins[origin] === jobID,
  );
}

/** launchMethodLabel is how a launch toast names the way the game was
 * started (core.LaunchResult.method). */
function launchMethodLabel(method) {
  switch (method) {
    case "steam":
      return "Steam";
    case "command":
      return "its launch command";
    default:
      return method;
  }
}

/**
 * launchGame is the Play button (issue 501): POST the launch for the
 * selected game and profile, or for `target` ({game, profile, name}) when a
 * caller - Deploy & launch - must launch what it deployed even if the page
 * has moved on since.
 *
 * It is not a job: the server answers once the game's systemd unit has
 * started, so state.launching is the whole of its in-flight state, and the
 * Play button names it ("Starting Valheim…"). A launch already in flight -
 * or a Deploy & launch still deploying - swallows a second click.
 */
async function launchGame({ force = false, target } = {}) {
  if (store.get().launching) return;
  const { route, status } = store.get();
  const game = target?.game ?? route.game;
  const resolved = {
    game,
    profile: target?.profile ?? route.profile,
    name:
      target?.name ?? (status?.id === game && status.name ? status.name : game),
  };
  store.set({ launching: { game, name: resolved.name, phase: "launch" } });
  try {
    await requestLaunch(resolved, force);
  } finally {
    store.set({ launching: null });
  }
}

/** unresolvedItems is how many collection items profile has left to
 * finish (issue 660), as far as this page knows: the route profile's
 * to-do list, else the active profile's drift summary. */
function unresolvedItems(game, profile) {
  const { todos, status, route } = store.get();
  if (route.game === game && todos?.profile === profile)
    return todos.todos?.length ?? 0;
  const drift = status?.id === game ? status?.profile_drift : null;
  return drift?.profile === profile ? (drift.unresolved ?? 0) : 0;
}

/** incompleteSentence is an incomplete collection's warning in words. */
function incompleteSentence(n) {
  return `Collection incomplete: ${n} item${n === 1 ? "" : "s"} left to finish, so the game may not behave as the curator intended.`;
}

/**
 * requestLaunch is the launch POST itself, for a caller already holding
 * state.launching. Undeployed changes (409 with core.LaunchDriftError's
 * details) open the drift modal, which offers Deploy & launch and Launch
 * anyway (`force`); a profile that is not the active one
 * (core.ErrProfileNotActive's 409 - the page's status was out of date) says
 * what the disabled Play button would; every other refusal is a toast, in
 * the server's words - each names its own fix.
 */
async function requestLaunch({ game, profile, name }, force) {
  try {
    const result = await apiLaunchGame(game, {
      profile,
      ...(force ? { force: true } : {}),
    });
    // Issue 660: a collection profile with items left to finish launches,
    // and says the game may not behave as the curator intended - as `lmm
    // launch --deploy` does - with Finish collection to resolve them.
    const unresolved = unresolvedItems(game, profile);
    const warnings = [...(result.warnings ?? [])];
    if (unresolved > 0) warnings.push(incompleteSentence(unresolved));
    pushToast({
      tone: unresolved > 0 ? "attention" : "success",
      sticky: unresolved > 0,
      title: result.requested
        ? `Launch requested: ${name} (via ${launchMethodLabel(result.method)})`
        : `Started ${name}`,
      detail: warnings.join(" ") || undefined,
      ...(unresolved > 0
        ? {
            action: "openFinishCollection",
            actionLabel: "Finish collection",
            actionArg: { game, profile },
          }
        : {}),
    });
  } catch (err) {
    if (
      err instanceof ApiError &&
      err.status === 409 &&
      typeof err.details?.deploy_clears === "boolean"
    ) {
      store.set({
        modal: {
          type: "launch-drift",
          drift: err.details,
          target: { game, profile, name },
        },
      });
      return;
    }
    const notActive =
      err instanceof ApiError &&
      err.status === 409 &&
      err.message.startsWith("profile is not active");
    pushToast({
      tone: "failure",
      title: `Couldn't launch ${name}`,
      detail: notActive
        ? PLAY_NOT_ACTIVE_REASON
        : err instanceof Error
          ? err.message
          : String(err),
    });
  }
}

/**
 * deployAndLaunch is the drift modal's "Deploy & launch": the top bar's own
 * deploy job, bound to the Deploy control's origin so that control shows
 * its progress, and - once it has succeeded - the launch again. A deploy
 * that fails reports as any deploy does (its origin is on screen), and
 * nothing is launched.
 *
 * state.launching is held from the first step to the last - phase "deploy"
 * while the job runs, then "launch" - so Play stays disabled throughout,
 * and is released however the sequence ends.
 */
async function deployAndLaunch() {
  const modal = store.get().modal;
  if (modal?.type !== "launch-drift" || store.get().launching) return;
  const { target } = modal;
  closeModal();
  store.set({
    launching: { game: target.game, name: target.name, phase: "deploy" },
  });
  try {
    let jobID = null;
    await startBinding(DEPLOY_ORIGIN, async () => {
      try {
        const response = await planMutation(
          "deploy",
          {},
          {
            game: target.game,
            profile: target.profile,
          },
        );
        ({ id: jobID } = await startJob(response.plan_id));
        store.set({
          origins: { ...store.get().origins, [DEPLOY_ORIGIN]: jobID },
        });
      } catch (err) {
        pushToast({
          tone: "failure",
          title: `Couldn't deploy ${target.name}`,
          detail: err instanceof Error ? err.message : String(err),
        });
      }
    });
    if (!jobID) return;
    const summary = await waitForJobDone(jobID);
    if (summary.state !== "succeeded") return;
    store.set({
      launching: { game: target.game, name: target.name, phase: "launch" },
    });
    await requestLaunch(target, false);
  } finally {
    store.set({ launching: null });
  }
}

/** launchAnyway is the drift modal's "Launch anyway": the same launch,
 * with force. */
async function launchAnyway() {
  const modal = store.get().modal;
  if (modal?.type !== "launch-drift") return;
  closeModal();
  await launchGame({ force: true, target: modal.target });
}

/** The actions threaded down to the components: the four supplementary
 * documents' retry/re-run, and the mutation pipeline every mutation in this
 * application goes through (openPlan -> confirmPlan -> a job). */
const actions = {
  // acknowledgeActivity raises the activity bell's watermark (issue 537) -
  // never lowers it, so a bell that opens on an older view cannot un-see
  // what another already has - and persists it for the next page view.
  acknowledgeActivity: (ms) => {
    if (!(ms > store.get().activityAckedAt)) return;
    store.set({ activityAckedAt: ms });
    writeActivityAck(ms);
  },
  reloadMods: () => reload("mods", "/api/v1/mods"),
  reloadUpdates: () => reload("updates", "/api/v1/updates"),
  // refreshUpdates is the EXPLICIT "check for updates" (issue 417), as
  // opposed to the hydrate's own passive read: ?refresh=1 bypasses a
  // source's metadata cache, which is what that parameter was added for
  // (api.go#handleAPIUpdates - the Steam Workshop source caches Valve's
  // keyless answers for hours, so a user asking again has to be able to
  // mean it). The card's error-retry keeps the plain reload: a failed fetch
  // has nothing cached to get past.
  refreshUpdates: () => reload("updates", "/api/v1/updates?refresh=1"),
  // Re-verify is the ONE health read that opts out of core's
  // unchanged-installation memo (issue 336): a user pressing it is asking
  // for a fresh look, while the hydrate that runs on every route change and
  // job completion is exactly the repeated caller the memo exists for.
  // issue 672: Re-verify (and the library's Verify) is the explicit check,
  // so it also asks every mod's source again (?refresh=1).
  reloadHealth: () => reload("health", "/api/v1/health?force=1&refresh=1"),
  reloadConflicts: () => reload("conflicts", "/api/v1/conflicts"),
  // issue 668: "Mark as intended" / "Unmark" on a conflict, and "Mark all
  // as intended" - single-step writes; the report is re-read after, since
  // core decides which paths a pair makes known.
  markConflictKnown: (c) =>
    setConflictsKnown(apiMarkConflictsKnown, { pairs: conflictPairs(c) }),
  markAllConflictsKnown: () =>
    setConflictsKnown(apiMarkConflictsKnown, { all_current: true }),
  unmarkConflictKnown: (c) =>
    setConflictsKnown(apiUnmarkConflictsKnown, { pairs: conflictPairs(c) }),
  reloadSnapshots: () => reload("snapshots", "/api/v1/snapshots"),
  reloadModPage: () => {
    const route = store.get().route;
    if (route.view === "mod")
      hydrateModPage(route, { game: route.game, profile: route.profile });
  },
  reloadModDetail: () => reloadModPageSlice("detail", getModDetail),
  reloadModVersions: () => reloadModPageSlice("versions", getModVersions),
  reloadProfiles: () => reload("profiles", "/api/v1/profiles"),
  reloadStatus,
  openPlan,
  // closeModal is generic over every shape the shared modal slot can hold
  // (store.js: "another shape in this same slot, not another slot") -
  // reorder/profiles/uninstall-batch close through it directly; closePlan
  // is the same function under the name confirmplan.js already calls it by.
  closeModal,
  closePlan: closeModal,
  confirmPlan,
  updateFromFile,
  installFromFile,
  fromFileChosen,
  // isModInstalled answers from the library document on screen whether a
  // mod is installed in the current profile - what decides if a failed
  // download offers "Update from file…" (issue 530) or "Install from file…"
  // (issue 535) (errordetails.js).
  isModInstalled: (sourceID, modID) =>
    (store.get().mods?.mods ?? []).some(
      (m) => m.source_id === sourceID && m.id === modID,
    ),
  setPlanOptions,
  setPlanConfirmationText,
  replanWith,
  searchSources,
  searchPageGoTo,
  searchPageSetCategory,
  searchPageSetSource,
  searchPageSetTags,
  searchPageSetSort,
  searchPageSetType,
  startToggle,
  setModLock,
  clearModLock,
  setModUpdatePolicy,
  setModConvert,
  setModCategory,
  openManagedElsewhereModal,
  setModManagedElsewhere,
  clearModManagedElsewhere,
  restoreReplacedFiles,
  skipModUpdate,
  unskipModUpdate,
  skipAllUpdates,
  unskipAllUpdates,
  dismissUpdateNotices,
  clearOrigin,
  dismissToast,
  // pushToast is exposed directly (I1, unit 6 fix wave): the row menu's own
  // Lock/Unlock has no control left on screen to show its own error once it
  // closes (unlike modpanel.js's ModSettingsControls, which stays open and
  // renders one inline) - a toast is the only honest place left to put it.
  pushToast,
  retryInstallOverwrite,
  canRetryInstallOverwrite,
  answerFomod,
  canAnswerFomod,
  submitFomod,
  rememberUploadFile,
  fillTargetFor,
  openReorderModal,
  openProfilesModal,
  openImportCollectionModal,
  openFinishCollection,
  noteTodos,
  reopenImport,
  goToProfile,
  jobIsCollection,
  openShortcutsModal,
  openUninstallBatchModal,
  startBatchToggle,
  startUninstallBatch,
  launchGame: () => launchGame(),
  deployAndLaunch,
  launchAnyway,
};

// contextKey identifies the data a route needs, not the route itself: the
// ?mod= slide-over annotation (route.mod) is carried on the route object but
// never changes what Mission Control has to fetch (router.js's own doc
// comment: "?mod= annotates the current URL" instead of routing).
// sourceID/modID are one exception - issue 330: the FULL MOD PAGE's view IS
// "which mod", so a direct transition between two mods' full pages (a
// dependency cross-link, say) must re-hydrate even though view/game/profile
// all stayed the same. A search's own ?q= (route.q) is the other (issue 331): the
// SEARCH PAGE's view IS "which query", so navigating from one deep link to
// another (`/search?q=a` -> `/search?q=b`) must re-run the search even
// though view/game/profile stayed the same too - every other route ignores
// q entirely, matching router.js's own doc comment for it.
function contextKey(route) {
  // The search page's query and what it searches (issue 651: a switch to
  // the Collections tab is a new search of the same query).
  const q =
    route.view === "search"
      ? `:${route.q ?? ""}:${knownSearchType(route.type)}`
      : "";
  return `${route.view}:${route.game}:${route.profile}:${route.sourceID ?? ""}:${route.modID ?? ""}${q}`;
}

// lastHydratedContext starts undefined, which never equals a real
// contextKey - so the very first go() call always hydrates, including the
// chooser (whose route is otherwise identical to store.js's initial state).
let lastHydratedContext;

// lastGameProfile is contextKey's own game/profile half, tracked separately
// (I5, unit 5 fix wave): omnibarSearch/searchPage/installRequests answer a
// SPECIFIC game+profile, not a route, so they must clear on a switch between
// two HOME routes just as much as on a switch away from one - a case
// contextKey's own comparison (which also folds in view/mod/query, and so
// changes on plenty of same-context navigations that must NOT clear these)
// cannot answer by itself. undefined never equals a real "game:profile"
// pair, so the very first go() call never clears anything there is nothing
// in yet.
let lastGameProfile;

function go(route) {
  const gameProfile = `${route.game}:${route.profile}`;
  if (lastGameProfile !== undefined && gameProfile !== lastGameProfile) {
    // Neither slice is scoped to game/profile on the wire - they are
    // client-only caches of a report that answered a DIFFERENT context's
    // question (which sources, which installed set). Left alone, a stale
    // omnibarSearch/searchPage kept rendering the previous profile's "From
    // sources" rows, with a live Install button, over the new one.
    store.set({ omnibarSearch: null, searchPage: null });
    installRequests.clear();
  }
  lastGameProfile = gameProfile;

  // issue 399: every route was "lmm" in the tab, in history and in the
  // window switcher. Assigned here rather than from a component, because a
  // route has a name before any of its documents have loaded - and because
  // this is the one function every navigation goes through.
  document.title = documentTitle(route);

  store.set({ route });
  const key = contextKey(route);
  if (key !== lastHydratedContext) {
    lastHydratedContext = key;
    hydrate(route);
  }
}

// The shell's inline script already stamped any persisted override before
// the first paint; re-applying it here is what keeps this module the owner
// of every change after that one (theme.js).
setTheme(currentTheme());
installTooltips();

store.subscribe(draw);
onRouteChange(go);
go(parseLocation());

// One session-long connection, opened after the first route is on screen:
// every job this process runs - started here, in another tab, or before
// this page loaded - arrives on it (activity.js).
connectActivity(store, {
  onJobDone,
  onJobLost,
  watchedJobs,
  onFirstSnapshot: showRunningJobs,
});
