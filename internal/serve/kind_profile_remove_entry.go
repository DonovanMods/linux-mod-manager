// kind_profile_remove_entry.go registers the "profile_remove_entry" plan
// kind - `lmm profile remove-entry` as a Plan -> confirm -> job flow (#687
// review), the Health card's "Remove from profile…" on a row listed in the
// profile but not installed.
//
// core.PlanRemoveProfileEntry is the preview and
// core.ApplyRemoveProfileEntry re-plans under the mutation slot and
// refuses a stale plan. It removes that one entry and nothing else: unlike
// "profile_sync", which rewrites the whole profile.
package serve

import (
	"context"
	"errors"
	"fmt"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
)

func init() {
	registerPlanKind(planKind{
		Name:         "profile_remove_entry",
		PlanOptions:  decodeKindOptions[profileRemoveEntryPlanRequest],
		ApplyOptions: decodeKindOptions[profileRemoveEntryApplyRequest],
		Plan:         planProfileRemoveEntryKind,
		Apply:        applyProfileRemoveEntryKind,
	})
}

// profileRemoveEntryPlanRequest is POST
// /api/v1/plans/profile_remove_entry's body: the entry to remove. The
// profile is the selection's.
type profileRemoveEntryPlanRequest struct {
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
}

// validate implements validatingOptions.
func (r *profileRemoveEntryPlanRequest) validate() error {
	if r.SourceID == "" || r.ModID == "" {
		return errors.New(`"source_id" and "mod_id" are required`)
	}
	return nil
}

// profileRemoveEntryApplyRequest is the job's options: it has none.
type profileRemoveEntryApplyRequest struct{}

// planProfileRemoveEntryKind implements planKind.Plan for
// "profile_remove_entry".
func planProfileRemoveEntryKind(ctx context.Context, s *Server, sel selection, opts any) (any, any, error) {
	req, ok := opts.(profileRemoveEntryPlanRequest)
	if !ok {
		return nil, nil, fmt.Errorf("profile entry remove plan: unexpected options type %T", opts)
	}
	plan, err := s.svc.PlanRemoveProfileEntry(ctx, sel.Game, sel.Profile, req.SourceID, req.ModID)
	if err != nil {
		return nil, nil, err
	}
	return plan, plan, nil
}

// applyProfileRemoveEntryKind implements planKind.Apply for
// "profile_remove_entry": its result is the plan it carried out.
func applyProfileRemoveEntryKind(ctx context.Context, s *Server, pending, _ any, _ core.EventSink) (any, error) {
	plan, ok := pending.(*core.ProfileEntryRemovePlan)
	if !ok {
		return nil, fmt.Errorf("profile entry remove apply: unexpected pending type %T", pending)
	}
	if err := s.svc.ApplyRemoveProfileEntry(ctx, plan); err != nil {
		return nil, err
	}
	return plan, nil
}
