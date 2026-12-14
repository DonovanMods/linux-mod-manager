// api_managed_elsewhere.go answers the library row menu's "Managed by
// another program…" and its undo, "Manage with lmm again" (#684): core's
// SetModManagedElsewhere/ClearModManagedElsewhere verbatim, each a single
// beginOp-gated write with nothing to preview - the same synchronous,
// job-free shape as api_mod_settings.go's lock/policy routes, for the
// reason that file's doc comment gives. Each answers with the
// core.ManagedElsewhereResult `lmm mod set-managed --json` emits.
package serve

import (
	"errors"
	"net/http"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// modManagedElsewhereRequest is POST
// /api/v1/mods/{source}/{id}/managed-elsewhere's request body: By names
// the program (free text, may be empty - the mod then reads "managed by
// another program").
type modManagedElsewhereRequest struct {
	By string `json:"by,omitzero"`
}

// handleAPIModManagedElsewhere answers POST
// /api/v1/mods/{source}/{id}/managed-elsewhere.
func (s *Server) handleAPIModManagedElsewhere(w http.ResponseWriter, r *http.Request) {
	var req modManagedElsewhereRequest
	if err := decodeAPIBody(w, r, &req); err != nil {
		s.writeAPIError(w, http.StatusBadRequest, err)
		return
	}
	sourceID, modID := r.PathValue("source"), r.PathValue("id")
	sel, ok := s.resolveReadyAPISelection(w, r)
	if !ok {
		return
	}
	result, err := s.svc.SetModManagedElsewhere(r.Context(), sourceID, modID, sel.Game.ID, sel.Profile, req.By)
	if err != nil {
		s.writeAPIError(w, s.managedElsewhereErrorStatus(r, sourceID, modID, sel, err), err)
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleAPIModManagedElsewhereClear answers POST
// /api/v1/mods/{source}/{id}/managed-elsewhere/clear. It takes no body.
func (s *Server) handleAPIModManagedElsewhereClear(w http.ResponseWriter, r *http.Request) {
	if err := decodeAPIBody(w, r, &struct{}{}); err != nil {
		s.writeAPIError(w, http.StatusBadRequest, err)
		return
	}
	sourceID, modID := r.PathValue("source"), r.PathValue("id")
	sel, ok := s.resolveReadyAPISelection(w, r)
	if !ok {
		return
	}
	result, err := s.svc.ClearModManagedElsewhere(r.Context(), sourceID, modID, sel.Game.ID, sel.Profile)
	if err != nil {
		s.writeAPIError(w, s.managedElsewhereErrorStatus(r, sourceID, modID, sel, err), err)
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// managedElsewhereErrorStatus classifies a set/clear failure: a note that
// is too long is 400; a mod that cannot take the state (a Steam Workshop
// item, lmm's merged artifact) or is not in it (a clear) is 409; otherwise
// modSettingErrorStatus's 404-or-500.
func (s *Server) managedElsewhereErrorStatus(r *http.Request, sourceID, modID string, sel selection, err error) int {
	switch {
	case errors.Is(err, core.ErrManagedByTooLong):
		return http.StatusBadRequest
	case errors.Is(err, domain.ErrExternalMod),
		errors.Is(err, core.ErrMergedArtifactNotHandable),
		errors.Is(err, core.ErrNotManagedElsewhere):
		return http.StatusConflict
	}
	return s.modSettingErrorStatus(r.Context(), sourceID, modID, sel, err)
}
