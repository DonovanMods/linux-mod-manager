// store.js - the application's single small store.
//
// No external state library (docs/plans/2026-08-31-serve-spa-design.md
// §Architecture). This is a plain observable object: components read
// state, actions replace slices of it, and every subscriber is told. It is
// deliberately not a general-purpose reducer framework - what this UI needs
// is one place the /api/v1 documents live so two views can never disagree
// about which game they are looking at.

/**
 * ACTIVITY_ACK_KEY is where the activity bell's acknowledgement watermark is
 * remembered, per browser (issue 537).
 */
export const ACTIVITY_ACK_KEY = "lmm.activity.acknowledgedAt";

/**
 * readActivityAck is the persisted watermark, or 0 ("never acknowledged")
 * when there is none, it is not a number, or storage cannot be read at all
 * (a private window, storage disabled) - an unreadable watermark just means
 * nothing has been acknowledged yet, never an error.
 */
export function readActivityAck() {
  try {
    const stored = Number(localStorage.getItem(ACTIVITY_ACK_KEY));
    return Number.isFinite(stored) && stored > 0 ? stored : 0;
  } catch {
    return 0;
  }
}

/**
 * writeActivityAck persists the watermark. Storage that cannot be written
 * to is not an error: the in-memory state (activityAckedAt) still holds the
 * value for this page view, which is all the degraded mode promises.
 */
export function writeActivityAck(ms) {
  try {
    localStorage.setItem(ACTIVITY_ACK_KEY, String(ms));
  } catch {
    // Nothing to persist to.
  }
}

/**
 * The initial state. Every slice that holds a server document starts null
 * rather than empty, so "not fetched yet" and "fetched and empty" stay
 * distinguishable - the difference between a spinner and an empty state.
 */
export function initialState() {
  return {
    route: { view: "chooser", game: "", profile: "" },
    status: null,
    // games is every configured game (core.StatusReport's own "games"),
    // refetched unscoped alongside every route - the game chooser's cards
    // and the top bar's game picker both need the full list, not just the
    // one status is currently scoped to.
    games: null,
    mods: null,
    updates: null,
    // noticeAnnouncement is the sentence Mission Control's live region says
    // after a Dismiss on the Updates card (issue 679): {text, game,
    // profile}, the route it was said on, or null.
    noticeAnnouncement: null,
    health: null,
    conflicts: null,
    profiles: null,
    // snapshots is the game's core.SnapshotListing (issue 350) - the Snapshots
    // card's rows, newest first. Game-scoped, not profile-scoped: a
    // snapshot belongs to a game, and hiding the ones taken under another
    // profile would hide exactly the one a user switched away from.
    snapshots: null,
    // todos is the route profile's core.CollectionTodoReport (issue 660):
    // its collection items left to finish - what the Profile card's
    // "Finish collection" counts. An empty list for a profile with none.
    todos: null,
    // liveTodos is how many items each collection profile has left to
    // finish, as last read - "game:profile" -> count (issue 660,
    // main.js#noteTodos): a finished import's tray entry stops asking for
    // attention once its collection is finished.
    liveTodos: {},
    // omnibarSearch is the omnibar's fan-out (issue 331, design doc §Search:
    // "Enter fans out to the game's sources and appends 'From sources (n)'
    // rows in place"): {status: "loading"|"ready"|"error", query, report,
    // error}. query is what was actually searched, so a component renders
    // this only while it still matches the LIVE omnibar text - typing past
    // a stale fan-out hides it without anyone having to clear it. null
    // until Enter is pressed at least once.
    omnibarSearch: null,
    // searchPage is the dedicated /search?q= route's own state
    // (route.view === "search"): {status, query, page, pageSize, report,
    // error}. Independent of omnibarSearch - the escape-hatch page supports
    // pagination the inline fan-out never does (design doc §Search).
    searchPage: null,
    // modPage is the full mod page's own state (route.view === "mod"):
    // {key, filesReport, error, detail, detailError, versions,
    // versionsError}. filesReport (core.ModFilesReport) is the PRIMARY
    // read - error is fatal, and only ever set from IT, never from detail/
    // versions, which are optional (main.js's hydrateModPage doc comment
    // explains why). key is router.js#modPageKey (game, profile, source,
    // id) - the same fencing modalSeq gives a slow plan, applied to a fetch
    // that resolves after the user has already arrowed or linked away to a
    // different mod, or to the same mod in another profile. null until that
    // route is visited at least once.
    modPage: null,
    // jobsIndex is the activity tray's rows: every job the registry still
    // retains, newest first. It is seeded by GET /api/v1/events's snapshot
    // frame and maintained by that stream's job_started/job_done frames
    // (activity.js) - the ONE place it is written, so a poll and a live
    // frame can never disagree about what the machine is doing.
    jobsIndex: null,
    // activityAckedAt is the activity bell's acknowledgement watermark
    // (issue 537): the newest failed job's SERVER finish time (ended_at, in
    // epoch milliseconds) the user had seen when they last opened the tray.
    // It lives here, not in a bell, because every route mounts its own bell
    // - the top bar's and the away bar's - and a navigation or reload
    // would otherwise resurrect every old failure as unread. Seeded from
    // localStorage; main.js's acknowledgeActivity is the only writer.
    activityAckedAt: readActivityAck(),
    // jobProgress is the latest jobProgressFrame per job id - what a
    // morphing control, a tray row and the library's live count all read to
    // say how far along a job is. Only the newest frame is kept: it is a
    // POSITION, not a log (the log is the per-job stream, one click away).
    jobProgress: {},
    // jobPositions is the newest frame per job id that carries an item
    // count (frame.total > 0) - "12 of 40" - which jobProgress loses to
    // each download tick (issue 655). activity.js is its only writer.
    jobPositions: {},
    // origins maps a control's origin key ("deploy", later
    // "install:fake/123") to the job id it started, which is what lets the
    // control that was clicked morph into that job's progress and no other.
    origins: {},
    // loading names every Mission Control read still in flight (issue 583),
    // keyed by its slice ("mods", "updates", "health", "conflicts",
    // "snapshots"): {token}, where token is that load's own id - and, for
    // the update check and the verify, the ?progress= token its
    // read_progress frames carry. Only the newest load of a slice holds its
    // entry, so an older one settling never clears a newer one's.
    loading: {},
    // readProgress is the newest read_progress frame per token
    // (internal/serve/read_progress.go): how far an in-flight read has got.
    // Written only for a token `loading` holds, and dropped with it.
    readProgress: {},
    // toggleRequests is toggleack.js's ledger: every enable/disable a user
    // has asked for and not yet seen settled, keyed by context and mod. The
    // controls render the requested value from here while an entry exists.
    toggleRequests: {},
    // docStamps is the slice fence's stamp for the newest document written
    // under a key (slicefence.js) - today only `mods`, which the full mod
    // page weighs against its own files report (issue 454 N1).
    docStamps: {},
    // toasts are the completions whose origin was NOT on screen when they
    // landed (design doc §Jobs: "never for things in view").
    toasts: [],
    // activityError is the multiplexed stream's own failure, kept apart
    // from `error` (which blanks the page): losing the live stream must
    // leave every already-loaded document on screen and say so in the tray,
    // not tear Mission Control down.
    activityError: null,
    // modal is the ONE modal this application ever has open (design doc
    // §Modals: "Modals stack at most one deep"), null when none is. Today
    // that is always the confirm-plan modal; a later unit's reorder or
    // profiles modal is another shape in this same slot, not another slot.
    modal: null,
    // launching is the Play button's launch while it is under way
    // ({game, name, phase}), null otherwise (issue 501). phase is "launch"
    // while the POST is out - not a job: the server answers once the
    // game's unit has started - or "deploy" while Deploy & launch's deploy
    // job runs ahead of it.
    launching: null,
    error: null,
    // fetchErrors carries the rejection message for each of Mission
    // Control's four supplementary reads (mods/updates/health/conflicts),
    // independently of the null the failed slice itself gets set to - so a
    // component can tell "nothing to report" from "couldn't check" and
    // render an explicit error state instead of the all-clear empty one.
    // `status` is the same idea applied to a RE-hydrate (main.js's
    // onJobDone): the first load's failure is still fatal (there is nothing
    // on screen yet), but a later one must not blank a page that already
    // loaded - it reports here instead, same as the four supplementary
    // reads (I3).
    fetchErrors: {
      mods: null,
      updates: null,
      health: null,
      conflicts: null,
      snapshots: null,
      todos: null,
      status: null,
    },
  };
}

/** Creates a store over an initial state. */
export function createStore(state = initialState()) {
  let current = state;
  const subscribers = new Set();

  const notify = () => {
    for (const subscriber of subscribers) subscriber(current);
  };

  return {
    /** The current state. Treat it as immutable. */
    get() {
      return current;
    },

    /**
     * Merges a patch into the state and notifies subscribers. A patch is a
     * shallow set of slices, which is all this store's shape ever needs.
     */
    set(patch) {
      current = { ...current, ...patch };
      notify();
    },

    /** Subscribes to every change; returns an unsubscribe function. */
    subscribe(subscriber) {
      subscribers.add(subscriber);
      return () => subscribers.delete(subscriber);
    },
  };
}
