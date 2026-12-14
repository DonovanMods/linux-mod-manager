package serve_test

// Issue 682: the quiet one-liners under the attention cards (skipped
// updates, known conflicts, the unchanged line, the quiet collection note)
// were grid items spanning `1 / -1` in the cards' auto-fit grid. A spanning
// item keeps every track alive, so a lone card next to one got a single
// track - a quarter of Mission Control at 1920px - and its row's mod name
// truncated. The lines live after the grid now, and a lone card fills the
// attention area at every width.

import (
	"fmt"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loneCardModName is long enough that a quarter-width card truncates it,
// short enough that a full-width card at 1280px does not.
const loneCardModName = "Alpha Mod With A Reasonably Long Name For The Card Row"

// newE2EFixtureWithLoneUpdateAndSkippedUpdate has two installed mods with
// an update each, one of them skipped: the Updates card holds one row and
// the quiet "1 skipped update" line sits beside it - the owner's repro.
func newE2EFixtureWithLoneUpdateAndSkippedUpdate(t *testing.T) e2eFixture {
	t.Helper()
	src := newFakeSource("fake")
	src.addMod(fakeSourceMod{Mod: domain.Mod{ID: "a", SourceID: "fake", Name: loneCardModName, Version: "2.0"}})
	src.addMod(fakeSourceMod{Mod: domain.Mod{ID: "b", SourceID: "fake", Name: "Beta Mod", Version: "2.0"}})
	f := newE2EFixtureFromSource(t, src)

	pm := f.Svc.NewProfileManager()
	for _, m := range []struct{ id, name, file string }{
		{"a", loneCardModName, "alpha.esp"},
		{"b", "Beta Mod", "beta.esp"},
	} {
		seedInstalledMod(t, f.Svc, f.Game,
			domain.Mod{ID: m.id, SourceID: "fake", Name: m.name, Version: "1.0", GameID: f.Game.ID},
			true, map[string][]byte{m.file: []byte(m.id)})
		require.NoError(t, pm.AddMod(t.Context(), f.Game.ID, "default",
			domain.ModReference{SourceID: "fake", ModID: m.id, Version: "1.0"}))
	}
	_, err := f.Svc.SkipModUpdate(t.Context(), f.Game, "fake", "b", f.Profile, "")
	require.NoError(t, err)
	return f
}

// newE2EFixtureWithLoneUpdateAndKnownConflict has two mods sharing a file,
// the conflict marked as intended, and an update for one of them: the
// Updates card is the only card and "1 known conflict" sits beside it.
func newE2EFixtureWithLoneUpdateAndKnownConflict(t *testing.T) e2eFixture {
	t.Helper()
	src := newFakeSource("fake")
	src.addMod(fakeSourceMod{Mod: domain.Mod{ID: "x", SourceID: "fake", Name: loneCardModName, Version: "2.0"}})
	src.addMod(fakeSourceMod{Mod: domain.Mod{ID: "y", SourceID: "fake", Name: "Mod Y", Version: "1.0"}})
	f := newE2EFixtureFromSource(t, src)

	pm := f.Svc.NewProfileManager()
	for _, m := range []struct{ id, name string }{{"x", loneCardModName}, {"y", "Mod Y"}} {
		seedInstalledMod(t, f.Svc, f.Game,
			domain.Mod{ID: m.id, SourceID: "fake", Name: m.name, Version: "1.0", GameID: f.Game.ID},
			true, map[string][]byte{"shared.esp": []byte(m.id + "-content")})
		require.NoError(t, pm.AddMod(t.Context(), f.Game.ID, "default",
			domain.ModReference{SourceID: "fake", ModID: m.id, Version: "1.0"}))
	}
	_, err := f.Svc.DeployProfile(t.Context(), f.Game, "default", core.DeployOptions{}, nil)
	require.NoError(t, err)
	_, err = f.Svc.MarkCurrentConflictsKnown(t.Context(), f.Game, "default")
	require.NoError(t, err)
	return f
}

func TestE2E_LoneCardFillsTheAttentionAreaBesideAQuietLine(t *testing.T) {
	cases := []struct {
		name    string
		fixture func(*testing.T) e2eFixture
		line    string
	}{
		{"skipped updates", newE2EFixtureWithLoneUpdateAndSkippedUpdate, `[data-testid="skipped-updates"]`},
		{"known conflicts", newE2EFixtureWithLoneUpdateAndKnownConflict, `[data-testid="known-conflicts"]`},
	}
	widths := []struct{ w, h int64 }{{1920, 1080}, {1280, 900}}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.fixture(t)
			for _, vp := range widths {
				var got struct {
					Cards     int     `json:"cards"`
					Area      float64 `json:"area"`
					Card      float64 `json:"card"`
					Name      string  `json:"name"`
					Truncated bool    `json:"truncated"`
					LineBelow bool    `json:"lineBelow"`
				}
				f.runInBrowser(t,
					chromedp.EmulateViewport(vp.w, vp.h),
					chromedp.Navigate(f.HomePath()),
					chromedp.WaitVisible(`.card--updates .card__row-name`, chromedp.ByQuery),
					chromedp.WaitVisible(tc.line, chromedp.ByQuery),
					chromedp.Evaluate(fmt.Sprintf(`(() => {
						const area = document.querySelector(".attention-cards");
						const card = document.querySelector(".card--updates");
						const name = card.querySelector(".card__row-name");
						const line = document.querySelector(%q);
						return {
							cards: area.querySelectorAll(".card").length,
							area: area.getBoundingClientRect().width,
							card: card.getBoundingClientRect().width,
							name: name.textContent.trim(),
							truncated: name.scrollWidth > name.clientWidth,
							lineBelow: line.getBoundingClientRect().top >= card.getBoundingClientRect().bottom,
						};
					})()`, tc.line), &got),
				)
				label := fmt.Sprintf("%dpx", vp.w)
				require.Equal(t, 1, got.Cards, "%s: the fixture shows exactly one card", label)
				assert.Equal(t, loneCardModName, got.Name, label)
				assert.InDelta(t, got.Area, got.Card, 2,
					"%s: a lone card fills the attention area beside %s (area %.0fpx, card %.0fpx)",
					label, tc.name, got.Area, got.Card)
				assert.False(t, got.Truncated, "%s: the update row's mod name is truncated", label)
				assert.True(t, got.LineBelow, "%s: the quiet line sits under the card", label)
			}
			assert.Empty(t, f.BrowserErrors())
		})
	}
}
