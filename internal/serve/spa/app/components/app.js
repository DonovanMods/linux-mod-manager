// components/app.js - the root component: routes to the game chooser or
// Mission Control, and carries the three things every route needs before
// any of them has anything to say - the theme toggle, the one modal, and
// the toasts.
//
// The modal and the toasts are mounted HERE rather than inside Mission
// Control on purpose. A job outlives the screen that started it: navigate
// to a mod page mid-deploy and the completion still has to find you, which
// it cannot do from a component that just unmounted.

import { html, useEffect } from "../render.js";
import { currentTheme, cycleTheme } from "../theme.js";
import { routeName } from "../router.js";
import { GameChooser } from "./gamechooser.js";
import { MissionControl } from "./missioncontrol.js";
import { FullModPage } from "./fullmodpage.js";
import { SearchPage } from "./searchpage.js";
import { SetupPage } from "./setup.js";
import { ConfirmPlanModal } from "./confirmplan.js";
import { ReorderModal } from "./reordermodal.js";
import { ProfilesModal } from "./profilesmodal.js";
import { ImportCollectionModal } from "./importcollectionmodal.js";
import { UninstallBatchModal } from "./uninstallbatchmodal.js";
import { ShortcutsModal } from "./shortcutsmodal.js";
import { LaunchDriftModal } from "./launchmodal.js";
import { FomodWizardModal } from "./fomodwizard.js";
import { FinishCollectionModal } from "./finishcollection.js";
import { ManagedElsewhereModal } from "./managedelsewheremodal.js";
import { Toasts } from "./toasts.js";
import { ReleaseBanner } from "./releasebanner.js";
import { SchemaBanner } from "./schemabanner.js";
import { FromFileInput } from "./updatefromfile.js";

/** The application root: reads the route and dispatches to its screen. The
 * chooser owns its own minimal header (no game/profile context exists yet);
 * Mission Control's top bar carries the theme toggle for every other route. */
export function App({ state, onThemeChange, actions }) {
  const { route, error } = state;

  // `?` opens the keyboard-shortcuts help from any screen (issue 334's gate
  // review, Important 3). Bound here rather than on a screen, because the
  // help is about the whole application and every screen is meant to be
  // keyboard-driven.
  //
  // Ignored while a text field has focus - "?" is a character someone is
  // entitled to type into the omnibar or a rename box - and while any modal
  // is already open, since modals stack at most one deep (design doc
  // §Modals) and replacing whatever is open with help nobody asked for is
  // worse than doing nothing.
  const modalOpen = Boolean(state.modal);
  useEffect(() => {
    function onKeyDown(e) {
      if (e.key !== "?" || e.ctrlKey || e.metaKey || e.altKey) return;
      if (modalOpen) return;
      const target = e.target;
      if (
        target instanceof HTMLElement &&
        (target.isContentEditable ||
          ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName))
      ) {
        return;
      }
      e.preventDefault();
      actions.openShortcutsModal();
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [modalOpen, actions]);

  // The overlays every route carries. Rendered as a Fragment beside the
  // screen rather than inside it, so switching screens cannot take a
  // running job's modal or a pending toast down with it.
  //
  // Each modal is mounted ONLY when the shared slot actually holds its own
  // shape (C1, unit 6 fix wave) - never as a permanent sibling that renders
  // `null` for every other shape. Preact does not discard a component's own
  // hook list on a null render: mounted permanently, ReorderModal and
  // UninstallBatchModal's hooks (called AFTER their own internal
  // `modal?.type !== "..."` guard) kept the PREVIOUS open's state - a stale
  // `entries`/`order` that the next open's fresh `modal` prop never
  // recomputed, which is what let "Cancel" on the reorder modal commit an
  // abandoned edit and let the uninstall batch modal uninstall a mod that
  // was never (re-)selected. Conditionally mounting here means Preact tears
  // the WHOLE component - hook list included - down on close and builds a
  // genuinely fresh one on the next open, no matter what shape it is next
  // time. Each component's own internal guard stays in place as
  // belt-and-braces, not as the only line of defense.
  // issue 399: a pushState navigation moves nothing a screen reader
  // watches - no document load, no focus change - so without this the only
  // announcement on a route change was silence.
  //
  // It is the FIRST child of every branch below (P2 review Minor 1), so the
  // NODE survives a switch between screens and only its text changes: a
  // live region that is torn down and rebuilt announces nothing at all. It
  // used to ride inside the overlays fragment, which the four scoped
  // branches render at child index 1 but the chooser branch renders at
  // index 2, behind a <header> and a <main>. That still worked - Preact's
  // unkeyed child diffing matches a vnode to an old one of the same type
  // near the index rather than by index alone, so the fragment was found
  // and the region was reused - but it worked by a heuristic of the
  // renderer rather than by anything this file says. Index 0 in all five
  // branches makes the invariant the comment claims a structural fact.
  //
  // polite, not assertive - arriving somewhere is never an interruption -
  // and its text is the route's own name, the same one the tab carries.
  const routeAnnouncer = html`<p
    class="visually-hidden"
    role="status"
    aria-live="polite"
    data-testid="route-announcer"
  >
    ${routeName(route)}
  </p>`;

  // issue 568: page-wide, right under the live region and above every screen's
  // own top bar, so it is the same node on every route.
  // issue 648: and the database-upgraded notice, first of the two - while
  // it shows, nothing else on the page can work.
  const banners = html`<${SchemaBanner} /><${ReleaseBanner} />`;

  const modalType = state.modal?.type;
  const overlays = html`
    ${
      modalType === "plan" &&
      html`<${ConfirmPlanModal}
        modal=${state.modal}
        state=${state}
        actions=${actions}
      />`
    }
    ${
      modalType === "reorder" &&
      html`<${ReorderModal}
        modal=${state.modal}
        state=${state}
        actions=${actions}
      />`
    }
    ${
      modalType === "profiles" &&
      html`<${ProfilesModal}
        modal=${state.modal}
        state=${state}
        actions=${actions}
      />`
    }
    ${
      modalType === "import-collection" &&
      html`<${ImportCollectionModal}
        modal=${state.modal}
        state=${state}
        actions=${actions}
      />`
    }
    ${
      modalType === "shortcuts" &&
      html`<${ShortcutsModal} modal=${state.modal} actions=${actions} />`
    }
    ${
      modalType === "launch-drift" &&
      html`<${LaunchDriftModal} modal=${state.modal} actions=${actions} />`
    }
    ${
      modalType === "fomod" &&
      html`<${FomodWizardModal}
        key=${state.modal.seq}
        modal=${state.modal}
        actions=${actions}
      />`
    }
    ${
      modalType === "finish-collection" &&
      html`<${FinishCollectionModal}
        key=${state.modal.seq}
        modal=${state.modal}
        state=${state}
        actions=${actions}
      />`
    }
    ${
      modalType === "managed-elsewhere" &&
      html`<${ManagedElsewhereModal}
        key=${`${state.modal.mod.source_id}:${state.modal.mod.id}`}
        modal=${state.modal}
        actions=${actions}
      />`
    }
    ${
      modalType === "uninstall-batch" &&
      html`<${UninstallBatchModal}
        modal=${state.modal}
        state=${state}
        actions=${actions}
      />`
    }
    <${FromFileInput} actions=${actions} />
    <${Toasts}
      toasts=${state.toasts}
      progress=${state.jobProgress}
      positions=${state.jobPositions}
      route=${route}
      onDismiss=${actions.dismissToast}
      actions=${actions}
    />
  `;

  if (route.view === "home") {
    // key forces a fresh MissionControl (and its own local omnibar-text
    // state) on every game/profile switch (I5, unit 5 fix wave): the
    // pickers navigate() rather than reload, which would otherwise keep the
    // SAME instance mounted across the switch, along with a previous
    // profile's omnibar text long after its own fan-out had been cleared by
    // main.js#go.
    return html`
      ${routeAnnouncer} ${banners}
      <${MissionControl}
        key=${`${route.game}:${route.profile}`}
        state=${state}
        onThemeChange=${onThemeChange}
        actions=${actions}
      />
      ${overlays}
    `;
  }

  if (route.view === "mod") {
    return html`
      ${routeAnnouncer} ${banners}
      <${FullModPage}
        state=${state}
        route=${route}
        onThemeChange=${onThemeChange}
        actions=${actions}
      />
      ${overlays}
    `;
  }

  if (route.view === "search") {
    return html`
      ${routeAnnouncer} ${banners}
      <${SearchPage}
        state=${state}
        route=${route}
        onThemeChange=${onThemeChange}
        actions=${actions}
      />
      ${overlays}
    `;
  }

  if (route.view === "setup") {
    return html`
      ${routeAnnouncer} ${banners}
      <${SetupPage}
        state=${state}
        route=${route}
        onThemeChange=${onThemeChange}
        actions=${actions}
      />
      ${overlays}
    `;
  }

  return html`
    ${routeAnnouncer} ${banners}
    <header class="app-bar app-bar--minimal">
      <span class="app-bar__brand">LMM</span>
      <button
        type="button"
        class="button theme-toggle"
        onClick=${() => onThemeChange(cycleTheme())}
      >
        Theme: ${currentTheme()}
      </button>
    </header>
    <main id="main" class="app-main">
      ${error && html`<p class="app-error">${error}</p>`}
      <${GameChooser} games=${state.games} actions=${actions} />
    </main>
    ${overlays}
  `;
}
