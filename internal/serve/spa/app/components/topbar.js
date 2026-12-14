// topbar.js - Mission Control's top bar: the game and profile pickers, the
// undeployed-changes indicator + Deploy, the omnibar (library live-filter
// only in this unit - source fan-out is Unit 5), the activity bell's
// read-only tray, and the theme toggle
// (docs/plans/2026-08-31-serve-spa-design.md §Mission Control: "Top bar").
//
// The activity bell and its tray live in tray.js: they are the top bar's
// biggest region by far, and the only one with two live streams behind it.
//
// Deploy is this unit's one WIRED mutation, and it is wired through the
// framework every later one uses: it opens the confirm-plan modal, and the
// button itself morphs into the job's progress once confirmed (InlineJob).
// "Manage profiles…" is still present and disabled - it is Unit 6's, and
// the pre-flight forbids forking the framework early to land it sooner.

import { html, useCallback, useEffect, useRef, useState } from "../render.js";
import { describe } from "../describe.js";
import { IMPORT_COLLECTION_DESCRIPTION } from "../descriptions.js";
import { navigate, contextPath, setupPath } from "../router.js";
import { currentTheme, cycleTheme } from "../theme.js";
import { resolveGamePath } from "../navigation.js";
import { countUndeployed } from "../modrows.js";
import { InlineJob } from "./jobprogress.js";
import { PlayButton } from "./playbutton.js";
import { ActivityBell } from "./tray.js";
import { useDismissOnOutsideOrEscape } from "../dismiss.js";
import { useMenuPlacement } from "../menuplacement.js";

// DEPLOY_ORIGIN is the key the top bar's Deploy control morphs on. Origins
// are stable strings, one per control (jobprogress.js) - a later unit's
// per-mod controls use "install:fake/123" and friends.
// Exported for the drift modal's Deploy & launch (main.js#deployAndLaunch),
// which runs this same control's deploy job.
export const DEPLOY_ORIGIN = "deploy";

// SWITCH_ORIGIN is the "Switch and deploy…" control's own origin. ONE
// origin rather than one per profile row: the menu closes the instant a
// switch is confirmed, so no per-row control survives to morph - and a
// switch is not a mutation you can have two of in flight anyway (core's
// beginOp would serialize them, and the second's plan would be stale
// before it started).
//
// It morphs a SLOT of its own in the bar, never the picker (I2, unit 8 gate
// review). The picker used to be wrapped whole in <InlineJob>, so a
// finished switch replaced the application's primary context control with a
// "Done ✕" that did not time out. A button that becomes its own job's
// progress is the design - Deploy does exactly that - but a NAVIGATION
// control that does is a control the user has lost.
const SWITCH_ORIGIN = "switch";

// OMNIBAR_PLACEHOLDER is the omnibar's only instruction, so it is shown
// whole or not at all (issue 521): the search box carries it twice, once as
// the placeholder and once in an invisible sizer that the box cannot shrink
// below, so a bar with too little room for it wraps instead of clipping it.
// Short, because the room is whatever the host's font and the game's name
// leave: a wide face or a long title turns a cut-off sentence into a
// two-row bar, not into "Filter your library — Ente".
const OMNIBAR_PLACEHOLDER = "Filter · Enter searches sources";

export function TopBar({
  state,
  status,
  games,
  route,
  mods,
  modsKnown,
  query,
  onQueryChange,
  onThemeChange,
  actions,
}) {
  const undeployed = countUndeployed(mods);

  // omnibarRef is the clear control's own way back into the field (issue
  // 340, owner Demo 3): "search sources ↵" clearing has always left the way
  // OUT unattended - once fanned out, the only way back to the plain
  // library was to erase the text by hand. ✕ and Escape both clear the
  // query AND the fan-out (actions.searchSources("") is main.js's own
  // "a blank query clears whatever fan-out is showing" rule) and then hand
  // the keyboard straight back here, so a person is never dropped out of
  // the field they were just typing in.
  const omnibarRef = useRef(null);
  function clearOmnibar() {
    onQueryChange("");
    actions.searchSources("");
    omnibarRef.current?.focus();
  }

  // Which of the three dropdowns (game/profile/activity) is open, lifted
  // here rather than left as each picker's own useState (M5): opening one
  // must close whatever else was open, and a single outside-click/Escape
  // listener needs one source of truth to close instead of three.
  const [openPicker, setOpenPicker] = useState(null);
  const barRef = useRef(null);

  // The profile a "Switch and deploy…" is currently moving to, remembered
  // from the click that started it (I2, unit 8 gate review). core.
  // SwitchResult reports counts, not the target's name, and the switch job
  // outlives the dropdown that named it - so the one place that still knows
  // is the control that asked. A ref rather than state: nothing renders
  // from it, and a re-render mid-job must not be able to lose it.
  const pendingSwitch = useRef(null);
  const switchJobID = state.origins?.[SWITCH_ORIGIN];
  const switchState = (state.jobsIndex ?? []).find(
    (row) => row.id === switchJobID,
  )?.state;

  // When the switch lands, the screen follows the machine. Without this the
  // route, the library and the deploy indicator all went on describing the
  // profile the user had just switched away from - the indicator reading
  // "1 change undeployed" for a profile whose Deploy plan says there is
  // nothing to deploy, two statements about the same profile contradicting
  // each other on the same screen.
  //
  // Navigating remounts Mission Control (app.js keys it on game:profile),
  // so this effect's own ref starts empty on the other side and cannot
  // navigate twice for one job.
  //
  // navigate() itself is deferred to a microtask (unit-8 gate re-review,
  // R1) rather than called here directly. This effect runs synchronously
  // during Preact's commit - the SSE frame that flips switchState lands
  // inside a store.set that is still being rendered when this effect body
  // runs. router.js#navigate pushes history state and dispatches
  // "popstate" IN THE SAME TICK, and main.js answers that synchronously
  // with its own store.set -> draw() -> render() on the SAME container:
  // a second, RE-ENTRANT render nested inside the commit the first one
  // hasn't finished. Preact's own tree only ever tracks the outer commit,
  // so the inner render's DOM becomes an orphan sibling it never diffs
  // against again - two Mission Controls, the stale one on top, surviving
  // every later navigation because nothing ever revisits it.
  // queueMicrotask runs this after the current commit has finished (still
  // before the browser paints), so the resulting render is an ordinary,
  // top-level one Preact's diff actually owns.
  useEffect(() => {
    if (switchState !== "succeeded") return;
    const to = pendingSwitch.current;
    pendingSwitch.current = null;
    if (!to || to === route.profile) return;
    queueMicrotask(() => navigate(contextPath(route.game, to)));
  }, [switchJobID, switchState, route.game, route.profile]);

  // ?job={id} opens the tray on that entry - the annotation the deleted
  // /jobs/{id} page's 301 now points at (spa.go). It is an effect rather
  // than an initial state so that arriving at such a URL from INSIDE the
  // application (a toast's "Show in activity") opens the tray too, not just
  // a cold load.
  const deepLinkJob = route.job ?? "";
  useEffect(() => {
    if (deepLinkJob) setOpenPicker("activity");
  }, [deepLinkJob]);

  // The outside-click/Escape rule is dismiss.js's, shared with the
  // away-from-home routes' own bar (awaybar.js) since they gained the same
  // activity bell.
  useDismissOnOutsideOrEscape(
    barRef,
    openPicker,
    useCallback(() => setOpenPicker(null), []),
  );

  return html`
    <header class="app-bar" ref=${barRef}>
      <span class="app-bar__brand">LMM</span>
      <nav class="app-bar__nav" aria-label="Game and profile">
        <${GamePicker}
          status=${status}
          games=${games}
          open=${openPicker === "game"}
          onOpen=${() => setOpenPicker("game")}
          onClose=${() => setOpenPicker(null)}
        />
        <${ProfilePicker}
          status=${status}
          route=${route}
          open=${openPicker === "profile"}
          onOpen=${() => setOpenPicker("profile")}
          onClose=${() => setOpenPicker(null)}
          onSwitchRequested=${(name) => {
            pendingSwitch.current = name;
          }}
          actions=${actions}
        />
      </nav>
      <span class="app-bar__switch">
        <${InlineJob}
          origin=${SWITCH_ORIGIN}
          state=${state}
          actions=${actions}
        ><//>
      </span>
      ${
        // issue 498: no verdict until the mod list has been answered (or has
        // failed - the page then still does not know, so still says
        // nothing). countUndeployed(null) is 0, so rendering it here
        // claimed "Deployed" for as long as /api/v1/mods was in flight, and
        // the text that replaced it moved the Deploy button under a click
        // already on its way.
        modsKnown &&
        html`<span
          class="deploy-indicator ${undeployed > 0 ? "deploy-indicator--pending" : ""}"
        >
          ${
            undeployed > 0
              ? `${undeployed} change${undeployed === 1 ? "" : "s"} undeployed`
              : "Deployed"
          }
        </span>`
      }
      <${InlineJob} origin=${DEPLOY_ORIGIN} state=${state} actions=${actions}>
        <button
          type="button"
          class="button button--primary"
          data-action="deploy"
          ...${describe("Shows a plan to put this profile's enabled mods into the game folder, then deploys them on Confirm (lmm deploy).")}
          onClick=${() =>
            actions.openPlan({
              kind: "deploy",
              origin: DEPLOY_ORIGIN,
              title: "Deploy this profile",
              confirmLabel: "Deploy",
              options: {},
            })}
        >
          Deploy
        </button>
      <//>
      <${PlayButton} state=${state} status=${status} actions=${actions} />
      <div class="app-bar__search" role="search">
        <span class="omnibar__sizer" aria-hidden="true"
          >${OMNIBAR_PLACEHOLDER}</span
        >
        <div class="app-bar__search-row">
          <input
            ref=${omnibarRef}
            type="search"
            class="omnibar"
            name="q"
            aria-label="Filter your library or search sources"
            placeholder=${OMNIBAR_PLACEHOLDER}
            value=${query}
            onInput=${(e) => onQueryChange(e.currentTarget.value)}
            onKeyDown=${(e) => {
              if (e.key === "Enter") actions.searchSources(query);
              else if (e.key === "Escape") {
                // Without preventDefault, a WebKit-family browser's own
                // built-in "clear a search field on Escape" behaviour fires
                // alongside this handler - it empties the DOM value but
                // never touches state.omnibarSearch, leaving the "From
                // sources" rows on screen under a blank field.
                e.preventDefault();
                clearOmnibar();
              }
            }}
          />
          ${
            query.trim() &&
            html`
              <button
                type="button"
                class="button button--quiet button--icon omnibar__clear"
                aria-label="Clear search"
                onClick=${clearOmnibar}
              >
                ✕
              </button>
              <button
                type="button"
                class="button omnibar__fanout"
                ...${describe("Searches every source of this game for these words, not only the mods you have (lmm search).")}
                onClick=${() => actions.searchSources(query)}
              >
                search sources ↵
              </button>
            `
          }
        </div>
      </div>
      <${ActivityBell}
        state=${state}
        deepLinkJob=${deepLinkJob}
        open=${openPicker === "activity"}
        onOpen=${() => setOpenPicker("activity")}
        onClose=${() => setOpenPicker(null)}
        actions=${actions}
      />
      <button
        type="button"
        class="button button--quiet button--icon"
        data-action="shortcuts"
        ...${describe("Lists every keyboard shortcut this page answers to.")}
        aria-label="Keyboard shortcuts"
        onClick=${() => actions.openShortcutsModal()}
      >
        ?
      </button>
      <button
        type="button"
        class="button"
        data-action="setup"
        ...${describe("Opens setup: games, sign-ins, sources, storage and lmm's own updates (lmm init).")}
        aria-label="Setup"
        onClick=${() => navigate(setupPath(route.game, route.profile))}
      >
        ⚙ Setup
      </button>
      <button
        type="button"
        class="button theme-toggle"
        ...${describe("Switches the page between the system's theme, light and dark.")}
        onClick=${() => onThemeChange(cycleTheme())}
      >
        Theme: ${currentTheme()}
      </button>
    </header>
  `;
}

/** GamePicker switches games via resolveGamePath - the same active-profile
 * resolution the chooser's auto-redirect uses, so a pick always lands on a
 * real Mission Control route rather than a context that can't resolve. */
function GamePicker({ status, games, open, onOpen, onClose }) {
  const list = games ?? [];
  const menuRef = useMenuPlacement(open);

  async function pick(id) {
    onClose();
    if (id === status.id) return;
    const path = await resolveGamePath(id).catch(() => null);
    if (path) navigate(path);
  }

  return html`
    <div class="picker game-picker">
      <button
        type="button"
        class="button button--quiet picker__trigger game-picker__trigger"
        data-picker="game"
        ...${describe("Shows another game's mods: choose a game.")}
        aria-haspopup="true"
        aria-expanded=${open ? "true" : "false"}
        onClick=${() => (open ? onClose() : onOpen())}
      >
        ${status.name} ▾
      </button>
      ${
        open &&
        html`
          <ul class="picker__menu game-picker__menu" ref=${menuRef}>
            ${list.map(
              (g) => html`
                <li key=${g.id}>
                  <button
                    type="button"
                    class="menu-item picker__item"
                    onClick=${() => pick(g.id)}
                  >
                    ${g.name}
                  </button>
                </li>
              `,
            )}
          </ul>
        `
      }
    </div>
  `;
}

/** ProfilePicker switches profiles within the CURRENT game - a plain route
 * change, since the profile's own name (unlike a game switch) is already
 * known without another round trip.
 *
 * That plain navigation is only ever a VIEW change: it moves what this
 * browser is looking at and touches nothing on disk. The real `lmm profile
 * switch` - undeploy what the old profile deployed, deploy what the new one
 * lists, and move the game's active profile - is the row's own "Switch and
 * deploy…" (issue 334), which goes through the confirm-plan framework like
 * every other mutation. Keeping both is deliberate: the design's own
 * "quick path inline, full path one click away" reads here as "looking is
 * free, changing the machine is confirmed".
 *
 * The affordance is offered for every profile that is not ALREADY the
 * active one (ProfileSummary.is_default, core.GameStatus's own answer to
 * "which profile does this game deploy"): switching to the active profile
 * is the plan's own AlreadyActive case, with nothing to move.
 */
function ProfilePicker({
  status,
  route,
  open,
  onOpen,
  onClose,
  onSwitchRequested,
  actions,
}) {
  const profiles = status.profiles ?? [];
  const menuRef = useMenuPlacement(open);

  function pick(name) {
    onClose();
    if (name === route.profile) return;
    navigate(contextPath(route.game, name));
  }

  function switchTo(name) {
    onClose();
    // Told BEFORE the plan opens rather than on Confirm: the modal can be
    // cancelled, and a target remembered for a switch that never started is
    // harmless (nothing reads it until a switch job actually succeeds),
    // while a target recorded only on Confirm would have to be threaded
    // through the modal's own callbacks to get there.
    onSwitchRequested?.(name);
    actions.openPlan({
      kind: "switch",
      origin: SWITCH_ORIGIN,
      title: `Switch to ${name}`,
      confirmLabel: "Switch and deploy",
      options: { profile: name },
      // The control that opened this modal is a menu item inside a
      // dropdown that has just closed, so there is nothing left to return
      // focus to - the picker's own trigger is the stable survivor
      // (modal.js's openerSelector, the I2 pattern the profiles modal
      // already uses).
      openerSelector: ".profile-picker__trigger",
    });
  }

  return html`
    <div class="picker profile-picker">
      <button
        type="button"
        class="button button--quiet picker__trigger profile-picker__trigger"
        data-picker="profile"
        ...${describe("Shows another profile of this game. Picking one only views it; Switch and deploy makes it the active one.")}
        data-profile=${route.profile}
        aria-haspopup="true"
        aria-expanded=${open ? "true" : "false"}
        onClick=${() => (open ? onClose() : onOpen())}
      >
        ${route.profile} ▾
      </button>
      ${
        open &&
        html`
          <ul class="picker__menu profile-picker__menu" ref=${menuRef}>
            ${profiles.map(
              (p) => html`
                <li key=${p.name} class="picker__row" data-profile=${p.name}>
                  <button
                    type="button"
                    class="menu-item picker__item"
                    onClick=${() => pick(p.name)}
                  >
                    ${p.name}
                  </button>
                  ${
                    !p.is_default &&
                    html`<button
                      type="button"
                      class="button button--small picker__action"
                      data-action="switch"
                      ...${describe("Shows a plan to make this profile the active one and deploy its mods, then does it on Confirm (lmm profile switch).")}
                      data-profile=${p.name}
                      onClick=${() => switchTo(p.name)}
                    >
                      Switch and deploy…
                    </button>`
                  }
                </li>
              `,
            )}
            <li class="picker__divider" role="separator"></li>
            <li>
              <button
                type="button"
                class="menu-item picker__item"
                ...${describe("Opens the profiles list: create, rename, duplicate, export, import, update and delete profiles (lmm profile).")}
                onClick=${() => {
                  onClose();
                  actions.openProfilesModal();
                }}
              >
                Manage profiles…
              </button>
            </li>
            <li>
              <button
                type="button"
                class="menu-item picker__item"
                data-action="import-collection"
                ...${describe(IMPORT_COLLECTION_DESCRIPTION)}
                onClick=${() => {
                  onClose();
                  // issue 650: the visible door to importing a collection.
                  // The menu item closes with the menu, so focus returns to
                  // the picker's trigger (modal.js's openerSelector).
                  actions.openImportCollectionModal({
                    openerSelector: ".profile-picker__trigger",
                  });
                }}
              >
                Import collection…
              </button>
            </li>
          </ul>
        `
      }
    </div>
  `;
}
