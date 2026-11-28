// api_notices.go answers the Updates card's Dismiss (#679): the
// informational notices the server remembers per game and profile -
// #627's "automatic downloads are available again" (manual_only_cleared.go)
// and #590's automatic re-links (auto_relink.go) - are shown until the
// user's explicit check, and Dismiss is the way to acknowledge one without
// it.
//
// POST /api/v1/updates/notices/dismiss is a sanctioned single-step write
// with nothing to preview, like Skip all beside it (api_mod_settings.go),
// but it writes nothing durable: it forgets the server's in-memory notice
// and the database is untouched (the notice reports something core has
// already recorded). There is no core call behind it because the state is
// serve's alone - `lmm update` prints these notices on the check that
// produced them and keeps nothing, so the CLI has nothing to dismiss.
package serve

import (
	"errors"
	"fmt"
	"net/http"
)

// The notice kinds the dismiss route takes, named after the report fields
// that carry them.
const (
	// noticeManualOnlyCleared is UpdateCheckReport.ManualOnlyCleared's
	// notice (#627), named by its mod.
	noticeManualOnlyCleared = "manual_only_cleared"
	// noticeRelinked is UpdateCheckReport.AutoRelink.Relinked's notice
	// (#590), named by the gone mod's identity (source_id, from_mod_id).
	noticeRelinked = "relinked"
)

// noticesDismissRequest is POST /api/v1/updates/notices/dismiss's body:
// either one notice - Kind, SourceID and ModID, all required - or All,
// every notice of the game and profile, never both.
type noticesDismissRequest struct {
	// Kind is "manual_only_cleared" or "relinked".
	Kind string `json:"kind,omitzero"`
	// SourceID is the notice's source.
	SourceID string `json:"source_id,omitzero"`
	// ModID is the notice's mod: a manual_only_cleared notice's mod_id, a
	// relinked notice's from_mod_id.
	ModID string `json:"mod_id,omitzero"`
	// All dismisses every notice of both kinds.
	All bool `json:"all,omitzero"`
}

// validate refuses a request that names neither one notice nor all.
func (r noticesDismissRequest) validate() error {
	if r.All {
		if r.Kind != "" || r.SourceID != "" || r.ModID != "" {
			return errors.New("all dismisses every notice: name no notice beside it")
		}
		return nil
	}
	switch r.Kind {
	case noticeManualOnlyCleared, noticeRelinked:
	case "":
		return errors.New("kind is required, or all")
	default:
		return fmt.Errorf("unknown notice kind %q (want %q or %q)", r.Kind, noticeManualOnlyCleared, noticeRelinked)
	}
	if r.SourceID == "" || r.ModID == "" {
		return errors.New("source_id and mod_id are required")
	}
	return nil
}

// noticesDismissResult is the dismiss route's answer: how many notices it
// forgot. 0 is not an error - another tab, or the explicit check, may have
// forgotten the notice first.
type noticesDismissResult struct {
	Dismissed int `json:"dismissed"`
}

// handleAPIUpdatesNoticesDismiss answers POST
// /api/v1/updates/notices/dismiss (#679) for the ?game/?profile selection.
func (s *Server) handleAPIUpdatesNoticesDismiss(w http.ResponseWriter, r *http.Request) {
	var req noticesDismissRequest
	if err := decodeAPIBody(w, r, &req); err != nil {
		s.writeAPIError(w, http.StatusBadRequest, err)
		return
	}
	if err := req.validate(); err != nil {
		s.writeAPIError(w, http.StatusBadRequest, err)
		return
	}
	sel, ok := s.resolveReadyAPISelection(w, r)
	if !ok {
		return
	}
	key := autoUpdateKey(sel.Game.ID, sel.Profile)
	var out noticesDismissResult
	switch {
	case req.All:
		out.Dismissed = s.manualOnlyCleared.dismissAll(key) + s.autoRelinks.dismissAll(key)
	case req.Kind == noticeManualOnlyCleared:
		out.Dismissed = s.manualOnlyCleared.dismiss(key, req.SourceID, req.ModID)
	default:
		out.Dismissed = s.autoRelinks.dismiss(key, req.SourceID, req.ModID)
	}
	s.writeJSON(w, http.StatusOK, out)
}
