package serve

// #679: the Updates card's informational notices - #627's "automatic
// downloads are available again" and #590's re-links - are dismissed one
// at a time or all at once through POST /api/v1/updates/notices/dismiss,
// which forgets the server's in-memory notice and nothing else. A dismissed
// notice stays gone through the SPA's later re-reads; the explicit check
// (?refresh=1) still forgets them as before.

import (
	"encoding/json/v2"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// newNoticesFixtureServer is the #627 fixture with u1's notice on the
// report: u1 was recorded manual-only, then its source served it again.
func newNoticesFixtureServer(t *testing.T) (*Server, *domain.Game, string) {
	t.Helper()
	s, svc, game := newUpdatesFixtureServer(t)
	manual := &manualUpdatesSource{updatesSource: newUpdatesSource(t), manual: map[string]bool{"u1": true}}
	src := &classifyingUpdatesSource{manualUpdatesSource: manual, distributable: map[string]bool{}}
	svc.RegisterSource(src)
	j := runFlow(t, s, game, "updates", `{"mods":["`+fixtureSourceID+`:u1"]}`, "")
	require.Equal(t, jobSucceeded, j.status().State, "job failed: %+v", j.status().Error)
	src.distributable["u1"] = true
	manual.manual = map[string]bool{}
	updatesPath := scoped("/api/v1/updates", game)
	require.Len(t, getUpdates(t, s, updatesPath).ManualOnlyCleared, 1, "precondition: the notice is on the report")
	return s, game, updatesPath
}

// seedRelinked puts re-link notices on key's memory, as a finished
// automatic re-link job leaves them.
func seedRelinked(s *Server, game *domain.Game, relinked ...core.CatalogRelinked) {
	s.autoRelinks.recordOutcome(autoUpdateKey(game.ID, "default"), nil, &core.AutoRelinkResult{Relinked: relinked}, nil)
}

// dismissNotices posts body to the dismiss route and decodes the answer.
func dismissNotices(t *testing.T, s *Server, game *domain.Game, body string) noticesDismissResult {
	t.Helper()
	rec := doAPI(s, http.MethodPost, scoped("/api/v1/updates/notices/dismiss", game), body)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out noticesDismissResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out
}

func relinkedMods(report core.UpdateCheckReport) []string {
	if report.AutoRelink == nil {
		return nil
	}
	var out []string
	for _, r := range report.AutoRelink.Relinked {
		out = append(out, r.FromModID)
	}
	return out
}

func TestAPINoticesDismiss_OneManualOnlyNotice(t *testing.T) {
	s, game, updatesPath := newNoticesFixtureServer(t)

	got := dismissNotices(t, s, game, `{"kind":"manual_only_cleared","source_id":"`+fixtureSourceID+`","mod_id":"u1"}`)
	assert.Equal(t, 1, got.Dismissed)

	assert.Empty(t, getUpdates(t, s, updatesPath).ManualOnlyCleared, "the SPA's next re-read does not bring it back")
	assert.Empty(t, getUpdates(t, s, updatesPath).ManualOnlyCleared, "nor does the one after")

	again := dismissNotices(t, s, game, `{"kind":"manual_only_cleared","source_id":"`+fixtureSourceID+`","mod_id":"u1"}`)
	assert.Zero(t, again.Dismissed, "dismissing a notice already gone is not an error: another tab may have done it")
}

func TestAPINoticesDismiss_OneRelinkedNotice(t *testing.T) {
	s, game, updatesPath := newNoticesFixtureServer(t)
	seedRelinked(s, game,
		core.CatalogRelinked{SourceID: "gonecat", FromModID: "old1", ToModID: "new1", Message: "One moved"},
		core.CatalogRelinked{SourceID: "gonecat", FromModID: "old2", ToModID: "new2", Message: "Two moved"},
	)
	require.Equal(t, []string{"old1", "old2"}, relinkedMods(getUpdates(t, s, updatesPath)), "precondition")

	got := dismissNotices(t, s, game, `{"kind":"relinked","source_id":"gonecat","mod_id":"old1"}`)
	assert.Equal(t, 1, got.Dismissed)

	report := getUpdates(t, s, updatesPath)
	assert.Equal(t, []string{"old2"}, relinkedMods(report), "only the one dismissed is forgotten")
	assert.Len(t, report.ManualOnlyCleared, 1, "and the other kind is untouched")

	dismissNotices(t, s, game, `{"kind":"relinked","source_id":"gonecat","mod_id":"old2"}`)
	assert.Nil(t, getUpdates(t, s, updatesPath).AutoRelink, "with nothing left, the report carries no auto_relink at all")
}

func TestAPINoticesDismiss_All(t *testing.T) {
	s, game, updatesPath := newNoticesFixtureServer(t)
	seedRelinked(s, game, core.CatalogRelinked{SourceID: "gonecat", FromModID: "old1", ToModID: "new1", Message: "One moved"})

	got := dismissNotices(t, s, game, `{"all":true}`)
	assert.Equal(t, 2, got.Dismissed)

	report := getUpdates(t, s, updatesPath)
	assert.Empty(t, report.ManualOnlyCleared)
	assert.Nil(t, report.AutoRelink)
}

func TestAPINoticesDismiss_RefusedWithoutCSRF(t *testing.T) {
	s, game, updatesPath := newNoticesFixtureServer(t)

	rec := doAPIWithoutCSRF(s, http.MethodPost, scoped("/api/v1/updates/notices/dismiss", game), `{"all":true}`)
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	assert.Len(t, getUpdates(t, s, updatesPath).ManualOnlyCleared, 1, "a refused dismiss forgets nothing")
}

func TestAPINoticesDismiss_RefusesABadBody(t *testing.T) {
	s, game, updatesPath := newNoticesFixtureServer(t)
	for name, body := range map[string]string{
		"unknown kind":      `{"kind":"manual_only","source_id":"fake","mod_id":"u1"}`,
		"no kind":           `{"source_id":"fake","mod_id":"u1"}`,
		"no mod":            `{"kind":"manual_only_cleared","source_id":"fake"}`,
		"no source":         `{"kind":"manual_only_cleared","mod_id":"u1"}`,
		"all with a notice": `{"all":true,"kind":"manual_only_cleared","source_id":"fake","mod_id":"u1"}`,
		"all false":         `{"all":false}`,
		"empty":             ``,
		"unknown member":    `{"all":true,"every":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := doAPI(s, http.MethodPost, scoped("/api/v1/updates/notices/dismiss", game), body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
	assert.Len(t, getUpdates(t, s, updatesPath).ManualOnlyCleared, 1, "no refused body forgot anything")
}

// The remember logic itself: a dismissed notice is not put back by the
// reports after it, which carry no fresh one for it (the record is gone),
// while one cleared afresh later is news again.
func TestManualOnlyNotices_DismissedStaysGone(t *testing.T) {
	var n manualOnlyNotices
	const key = "g\x00default"
	installed := []domain.InstalledMod{
		{Mod: domain.Mod{ID: "a", SourceID: "s"}},
		{Mod: domain.Mod{ID: "b", SourceID: "s"}},
	}
	a := core.ManualOnlyCleared{SourceID: "s", ModID: "a", Message: "a"}
	b := core.ManualOnlyCleared{SourceID: "s", ModID: "b", Message: "b"}
	require.Len(t, n.remember(key, []core.ManualOnlyCleared{a, b}, installed, false), 2)

	assert.Equal(t, 1, n.dismiss(key, "s", "a"))
	assert.Equal(t, []core.ManualOnlyCleared{b}, n.remember(key, nil, installed, false), "a later report does not bring it back")
	assert.Equal(t, []core.ManualOnlyCleared{b}, n.remember(key, nil, installed, false))
	assert.Zero(t, n.dismiss(key, "s", "a"))
	assert.Zero(t, n.dismiss("other\x00default", "s", "b"), "another game and profile's notices are its own")

	assert.Equal(t, 1, n.dismissAll(key))
	assert.Nil(t, n.remember(key, nil, installed, false))

	assert.Equal(t, []core.ManualOnlyCleared{a}, n.remember(key, []core.ManualOnlyCleared{a}, installed, false),
		"cleared afresh - recorded manual-only again in between - is news again")
}

func TestAutoRelinker_DismissedStaysGone(t *testing.T) {
	var a autoRelinker
	const key = "g\x00default"
	one := core.CatalogRelinked{SourceID: "s", FromModID: "old1", ToModID: "new1"}
	two := core.CatalogRelinked{SourceID: "s", FromModID: "old2", ToModID: "new2"}
	a.recordOutcome(key, nil, &core.AutoRelinkResult{Relinked: []core.CatalogRelinked{one, two}}, nil)

	assert.Zero(t, a.dismiss(key, "s", "new1"), "a re-link is named by the gone mod's ID, the one the card keys it by")
	assert.Equal(t, 1, a.dismiss(key, "s", "old1"))
	a.mu.Lock()
	status := a.status(key)
	a.mu.Unlock()
	require.NotNil(t, status)
	assert.Equal(t, []core.CatalogRelinked{two}, status.Relinked)

	assert.Equal(t, 1, a.dismissAll(key))
	a.mu.Lock()
	defer a.mu.Unlock()
	assert.Nil(t, a.status(key))
}

// An unknown game or profile is the selection's 404 - the scoped routes'
// own refusal - and forgets nothing, not even a notice of the same mod in
// the selection that does exist.
func TestAPINoticesDismiss_RefusesAnUnknownSelection(t *testing.T) {
	s, game, updatesPath := newNoticesFixtureServer(t)
	for name, target := range map[string]string{
		"unknown game":    "/api/v1/updates/notices/dismiss?" + gameParam + "=nosuchgame&" + profileParam + "=default",
		"unknown profile": "/api/v1/updates/notices/dismiss?" + gameParam + "=" + game.ID + "&" + profileParam + "=nosuchprofile",
	} {
		t.Run(name, func(t *testing.T) {
			rec := doAPI(s, http.MethodPost, target, `{"all":true}`)
			assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
		})
	}
	assert.Len(t, getUpdates(t, s, updatesPath).ManualOnlyCleared, 1, "the real selection's notice is untouched")
}
