package serve_test

// #686 in the browser: a button says what it does (describe.js) - on
// keyboard focus as well as hover, to assistive technology through
// aria-describedby, dismissed by Escape, and inside the viewport at a phone's
// width - and the Profile card says in its own text what each of its two
// directions would do to the mods it names.

import (
	"context"
	"fmt"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// deployDescription is the top bar's Deploy description (topbar.js).
const deployDescription = "Shows a plan to put this profile's enabled mods into the game folder, then deploys them on Confirm (lmm deploy)."

// TestE2E_ButtonDescription_ShowsOnKeyboardFocusIsAnnouncedAndEscapeDismisses
// is the description's whole contract on one button, the top bar's Deploy,
// at a desktop and a phone width.
func TestE2E_ButtonDescription_ShowsOnKeyboardFocusIsAnnouncedAndEscapeDismisses(t *testing.T) {
	f := newE2EFixture(t)
	const deploy = `[data-action="deploy"]`

	for _, width := range []int64{1280, 360} {
		where := fmt.Sprintf("%dpx", width)
		var focus, esc tooltipState
		var ax e2eAXNode
		var focused, hostHidden bool
		f.runInBrowser(t,
			chromedp.EmulateViewport(width, 800),
			chromedp.Navigate(f.HomePath()),
			chromedp.WaitVisible(`.mission-control[data-hydrated="true"]`, chromedp.ByQuery),
			focusByKeyboard(deploy),
			pollUntil(`document.querySelector(".tooltip")?.dataset.visible === "true"`),
			settleEffects(),
			chromedp.Evaluate(tooltipStateJS, &focus),
			accessibleNodeOf(deploy, &ax),
			chromedp.Evaluate(`document.querySelector("[data-descriptions]")?.hidden === true`, &hostHidden),
			chromedp.KeyEvent(kb.Escape),
			pollUntil(`document.querySelector(".tooltip")?.dataset.visible !== "true"`),
			chromedp.Evaluate(tooltipStateJS, &esc),
			chromedp.Evaluate(fmt.Sprintf(`document.activeElement === document.querySelector(%q)`, deploy), &focused),
		)
		assertTooltipShows(t, where+": keyboard focus", deployDescription, focus)
		assert.Equal(t, "Deploy", ax.Name, "%s: the description is not the name", where)
		assert.Equal(t, deployDescription, ax.Description, "%s: assistive technology announces the description (aria-describedby)", where)
		assert.True(t, hostHidden, "%s: the described-by text is not drawn a second time on the page", where)
		assert.False(t, esc.Visible, "%s: Escape dismisses the description", where)
		assert.True(t, focused, "%s: and leaves focus on the button", where)
	}
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// TestE2E_ButtonDescription_ShowsOnHover: the same words on hover, for a
// mouse.
func TestE2E_ButtonDescription_ShowsOnHover(t *testing.T) {
	f := newE2EFixture(t)
	var hover tooltipState
	f.runInBrowser(t,
		chromedp.EmulateViewport(1280, 800),
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.mission-control[data-hydrated="true"]`, chromedp.ByQuery),
		pointerTo(`[data-action="deploy"]`),
		pollUntil(`document.querySelector(".tooltip")?.dataset.visible === "true"`),
		chromedp.Evaluate(tooltipStateJS, &hover),
		chromedp.ActionFunc(func(ctx context.Context) error {
			return input.DispatchMouseEvent(input.MouseMoved, 1, 790).Do(ctx)
		}),
	)
	assertTooltipShows(t, "hover", deployDescription, hover)
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// TestE2E_ProfileCard_NamesNotInstalledModsAndExplainsBothDirections: the
// owner's own case - two mods the active profile lists are not installed.
// The card names them (from the rows another profile keeps) and says what
// each button would do to them; the buttons' labels say which way each
// goes, and each is described.
func TestE2E_ProfileCard_NamesNotInstalledModsAndExplainsBothDirections(t *testing.T) {
	f := newE2EFixture(t)
	ctx := context.Background()
	pm := f.Svc.NewProfileManager()
	_, err := pm.Create(ctx, f.Game.ID, "other")
	require.NoError(t, err)
	for _, m := range []struct{ id, name string }{{"explore", "ExploreForever"}, {"tsm", "TradeSkillMaster"}} {
		require.NoError(t, f.Svc.SaveInstalledMod(ctx, &domain.InstalledMod{
			Mod:         domain.Mod{ID: m.id, SourceID: "fake", Name: m.name, Version: "1.0", GameID: f.Game.ID},
			ProfileName: "other", UpdatePolicy: domain.UpdateNotify, Enabled: true,
		}))
		require.NoError(t, pm.AddMod(ctx, f.Game.ID, f.Profile, domain.ModReference{SourceID: "fake", ModID: m.id, Version: "1.0"}))
	}

	var got struct {
		Sentence  string `json:"sentence"`
		Choices   string `json:"choices"`
		Apply     string `json:"apply"`
		Sync      string `json:"sync"`
		ApplyDesc string `json:"applyDesc"`
		SyncDesc  string `json:"syncDesc"`
	}
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.mission-control[data-hydrated="true"]`, chromedp.ByQuery),
		pollUntil(`document.querySelector('.card--profile [data-testid="profile-choices"]') !== null`),
		chromedp.Evaluate(`(() => {
			const q = (s) => document.querySelector(s);
			const described = (s) => q(s).getAttribute("aria-describedby").split(" ")
				.map((id) => document.getElementById(id)?.textContent ?? "").join(" ");
			return {
				sentence: q('.card--profile [data-testid="profile-sentence"]').textContent.trim(),
				choices: q('.card--profile [data-testid="profile-choices"]').textContent.trim(),
				apply: q('.card--profile [data-action="apply-profile"]').textContent.trim(),
				sync: q('.card--profile [data-action="sync-profile"]').textContent.trim(),
				applyDesc: described('.card--profile [data-action="apply-profile"]'),
				syncDesc: described('.card--profile [data-action="sync-profile"]'),
			};
		})()`, &got),
	)
	assert.Equal(t, "2 mods in this profile are not installed: ExploreForever and TradeSkillMaster", got.Sentence)
	assert.Equal(t, "Apply to game installs them; Update from game removes them from the profile instead.", got.Choices)
	assert.Equal(t, "Apply to game…", got.Apply)
	assert.Equal(t, "Update from game…", got.Sync)
	assert.Contains(t, got.ApplyDesc, "make the game match this profile")
	assert.Contains(t, got.ApplyDesc, "(lmm profile apply)")
	assert.Contains(t, got.SyncDesc, "make this profile match the game")
	assert.Contains(t, got.SyncDesc, "(lmm profile sync)")
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// TestE2E_ProfileCard_ExplainsEachDrift renders the card for the other two
// directional drifts - installed but not listed, and at another version -
// and pins nameList's wording, "and N more" included.
func TestE2E_ProfileCard_ExplainsEachDrift(t *testing.T) {
	f := newE2EFixture(t)
	var got struct {
		Unlisted []string `json:"unlisted"`
		Version  []string `json:"version"`
		Names    []string `json:"names"`
	}
	f.runInBrowser(t,
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.mission-control[data-hydrated="true"]`, chromedp.ByQuery),
		chromedp.Evaluate(`(async () => {
			const { AttentionCards, nameList } = await import("/static/app/components/cards.js");
			const { initialState } = await import("/static/app/store.js");
			const { h, render } = await import("/static/app/render.js");
			const card = (drift, mods, count) => {
				const mount = document.createElement("div");
				document.body.append(mount);
				const state = initialState();
				state.route = { game: "g1", profile: "default" };
				state.status = {
					active_profile: "default",
					profiles: [{ name: "default", mod_count: count }],
					profile_drift: { profile: "default", ...drift },
				};
				render(h(AttentionCards, { state, actions: { openPlan() {} }, mods: { mods } }), mount);
				const text = (id) => mount.querySelector('[data-testid="' + id + '"]')?.textContent.trim() ?? "";
				const out = [text("profile-sentence"), text("profile-versions"), text("profile-drift"), text("profile-choices")];
				mount.remove();
				return out;
			};
			return {
				unlisted: card({ unlisted: 1, unlisted_names: ["Extra Mod"] },
					[{ key: "fake:a", enabled: true }, { key: "fake:b", enabled: true }], 1),
				version: card({ version: 4, version_names: ["A", "B", "C"] },
					[{ key: "fake:a", enabled: true }], 1),
				names: [
					nameList(["A"], 1), nameList(["A", "B"], 2), nameList(["A", "B", "C"], 3),
					nameList(["A", "B", "C"], 5), nameList([], 2), nameList(["A", "B"], 1),
				],
			};
		})()`, &got, awaitPromise),
	)
	assert.Equal(t, []string{
		"1 installed mod is not in this profile's load order: Extra Mod",
		"",
		"",
		"Apply to game disables it; Update from game adds it to the profile instead.",
	}, got.Unlisted)
	// One sentence names the mods at another version - the drift row does
	// not count them a second time - and the choice says what Apply does.
	assert.Equal(t, []string{
		"",
		"4 mods are at another version than the profile names: A, B, C and 1 more",
		"",
		"Apply to game reinstalls them at the versions the profile names.",
	}, got.Version)
	assert.Equal(t, []string{"A", "A and B", "A, B and C", "A, B, C and 2 more", "", "A"}, got.Names)
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// TestE2E_ButtonDescription_EscapeInADialogDismissesOnlyTheDescription
// (#686 review): Escape on a focused Confirm's description takes down the
// description and leaves the plan open; the next Escape closes the plan.
func TestE2E_ButtonDescription_EscapeInADialogDismissesOnlyTheDescription(t *testing.T) {
	f := newE2EFixture(t)
	const confirm = `.modal [data-action="confirm"]`
	var shown tooltipState
	var openAfterFirst, focusedAfterFirst, openAfterSecond bool
	f.runInBrowser(t,
		chromedp.EmulateViewport(1280, 800),
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.mission-control[data-hydrated="true"]`, chromedp.ByQuery),
		clickWhenSettled(`[data-action="deploy"]`),
		chromedp.WaitVisible(`.modal[data-kind="deploy"] .plan`, chromedp.ByQuery),
		pollUntil(`!document.querySelector(`+"`"+confirm+"`"+`).disabled`),
		focusByKeyboard(confirm),
		pollUntil(`document.querySelector(".tooltip")?.dataset.visible === "true"`),
		chromedp.Evaluate(tooltipStateJS, &shown),
		chromedp.KeyEvent(kb.Escape),
		pollUntil(`document.querySelector(".tooltip")?.dataset.visible !== "true"`),
		settleEffects(),
		chromedp.Evaluate(`document.querySelector(".modal") !== null`, &openAfterFirst),
		chromedp.Evaluate(`document.activeElement === document.querySelector(`+"`"+confirm+"`"+`)`, &focusedAfterFirst),
		chromedp.KeyEvent(kb.Escape),
		waitGone(`.modal`),
		chromedp.Evaluate(`document.querySelector(".modal") !== null`, &openAfterSecond),
	)
	assertTooltipShows(t, "confirm", "Puts this profile's enabled mods into the game folder, as listed above (lmm deploy).", shown)
	assert.True(t, openAfterFirst, "the first Escape dismisses the description, not the plan")
	assert.True(t, focusedAfterFirst, "and focus stays on Confirm")
	assert.False(t, openAfterSecond, "the second Escape is the plan's")
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// TestE2E_ButtonDescription_StaysUpWhileThePointerIsOnIt (#686 review,
// WCAG 1.4.13 hoverable): the pointer can move from the button onto its
// description - across the gap between them - and the description stays.
func TestE2E_ButtonDescription_StaysUpWhileThePointerIsOnIt(t *testing.T) {
	f := newE2EFixture(t)
	var onTip, away tooltipState
	f.runInBrowser(t,
		chromedp.EmulateViewport(1280, 800),
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.mission-control[data-hydrated="true"]`, chromedp.ByQuery),
		pointerTo(`[data-action="deploy"]`),
		pollUntil(`document.querySelector(".tooltip")?.dataset.visible === "true"`),
		chromedp.ActionFunc(func(ctx context.Context) error {
			var p struct{ X, Gap, Mid float64 }
			if err := chromedp.Evaluate(`(() => {
				const b = document.querySelector('[data-action="deploy"]').getBoundingClientRect();
				const t = document.querySelector(".tooltip").getBoundingClientRect();
				const below = t.top >= b.bottom;
				return {
					X: t.left + t.width / 2,
					Gap: below ? (b.bottom + t.top) / 2 : (t.bottom + b.top) / 2,
					Mid: t.top + t.height / 2,
				};
			})()`, &p).Do(ctx); err != nil {
				return err
			}
			// Down through the gap, then onto the description.
			for _, y := range []float64{p.Gap, p.Mid} {
				if err := input.DispatchMouseEvent(input.MouseMoved, p.X, y).Do(ctx); err != nil {
					return err
				}
			}
			return nil
		}),
		settleEffects(),
		chromedp.Evaluate(tooltipStateJS, &onTip),
		chromedp.ActionFunc(func(ctx context.Context) error {
			return input.DispatchMouseEvent(input.MouseMoved, 1, 790).Do(ctx)
		}),
		pollUntil(`document.querySelector(".tooltip")?.dataset.visible !== "true"`),
		chromedp.Evaluate(tooltipStateJS, &away),
	)
	assertTooltipShows(t, "pointer on the description", deployDescription, onTip)
	assert.False(t, away.Visible, "leaving both takes it down")
	assertNoUncaughtErrors(t, f.BrowserErrors())
}

// TestE2E_RefusedButton_IsFocusableAndSaysWhy (#686 review): a button
// refused for a reason - Update all with nothing to update - is
// aria-disabled, not disabled, so the keyboard reaches it and its
// description says why; a click does nothing.
func TestE2E_RefusedButton_IsFocusableAndSaysWhy(t *testing.T) {
	f := newE2EFixtureWithDrillInMods(t)
	const updateAll = `.library__toolbar [data-action="update-all"]`
	var state struct {
		Aria     string `json:"aria"`
		Disabled bool   `json:"disabled"`
	}
	var shown tooltipState
	var ax e2eAXNode
	var focused, modal bool
	f.runInBrowser(t,
		chromedp.EmulateViewport(1280, 800),
		chromedp.Navigate(f.HomePath()),
		chromedp.WaitVisible(`.library__table`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const b = document.querySelector(`+"`"+updateAll+"`"+`); return { aria: b.getAttribute("aria-disabled") ?? "", disabled: b.disabled }; })()`, &state),
		focusByKeyboard(updateAll),
		pollUntil(`document.querySelector(".tooltip")?.dataset.visible === "true"`),
		chromedp.Evaluate(tooltipStateJS, &shown),
		chromedp.Evaluate(`document.activeElement === document.querySelector(`+"`"+updateAll+"`"+`)`, &focused),
		accessibleNodeOf(updateAll, &ax),
		chromedp.Evaluate(`document.querySelector(`+"`"+updateAll+"`"+`).click()`, nil),
		settleEffects(),
		chromedp.Evaluate(`document.querySelector(".modal") !== null`, &modal),
	)
	assert.Equal(t, "true", state.Aria)
	assert.False(t, state.Disabled, "refused, not disabled: the keyboard can reach it")
	assert.True(t, focused)
	assertTooltipShows(t, "refused", "No mod in this profile has an update lmm can apply.", shown)
	assert.Equal(t, "No mod in this profile has an update lmm can apply.", ax.Description)
	assert.False(t, modal, "a click on a refused button opens nothing")
	assertNoUncaughtErrors(t, f.BrowserErrors())
}
