// kind_mod_restore.go registers the "mod_restore" plan kind - `lmm mod
// restore` as a Plan -> confirm -> job flow (#683): a mod's own deployed
// files put back where they were replaced or changed outside lmm.
//
// It is the one flow that writes over files lmm judges the user's, so the
// web UI never runs it without the confirm modal: the plan names every path
// it will overwrite (core.RestoreReplacedPlan.Restore), the modal shows
// them, and only the modal's Confirm starts the job. The mod travels at
// PLAN time and nothing at APPLY time - core's Apply takes no options. The
// profile is the selection's, which core refuses unless it is the game's
// active one: the game directory holds that profile's files.
package serve

import (
	"context"
	"errors"
	"fmt"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

func init() {
	registerPlanKind(planKind{
		Name:         "mod_restore",
		PlanOptions:  decodeKindOptions[modRestorePlanRequest],
		ApplyOptions: decodeKindOptions[modRestoreApplyRequest],
		Plan:         planModRestoreKind,
		Apply:        applyModRestoreKind,
	})
}

// modRestorePlanRequest is POST /api/v1/plans/mod_restore's request body:
// the mod whose files are restored.
type modRestorePlanRequest struct {
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
}

// validate implements validatingOptions: both halves of the mod are
// required.
func (r *modRestorePlanRequest) validate() error {
	if r.SourceID == "" || r.ModID == "" {
		return errors.New(`"source_id" and "mod_id" are both required`)
	}
	return nil
}

// modRestoreApplyRequest is the "options" member POST /api/v1/jobs accepts
// for a mod_restore plan: none - the plan is the whole decision.
type modRestoreApplyRequest struct{}

// pendingModRestore is what the plan store holds between Plan and Apply:
// the plan itself (its unexported per-path state is what Apply re-checks)
// and the game it was computed for.
type pendingModRestore struct {
	Game *domain.Game
	Plan *core.RestoreReplacedPlan
}

// planModRestoreKind implements planKind.Plan for "mod_restore".
func planModRestoreKind(ctx context.Context, s *Server, sel selection, opts any) (any, any, error) {
	req, ok := opts.(modRestorePlanRequest)
	if !ok {
		return nil, nil, fmt.Errorf("mod restore plan: unexpected options type %T", opts)
	}
	plan, err := s.svc.PlanRestoreReplaced(ctx, sel.Game, sel.Profile, req.SourceID, req.ModID)
	if err != nil {
		return nil, nil, err
	}
	return plan, &pendingModRestore{Game: sel.Game, Plan: plan}, nil
}

// applyModRestoreKind implements planKind.Apply for "mod_restore".
func applyModRestoreKind(ctx context.Context, s *Server, pending, _ any, sink core.EventSink) (any, error) {
	p, ok := pending.(*pendingModRestore)
	if !ok {
		return nil, fmt.Errorf("mod restore apply: unexpected pending type %T", pending)
	}
	return s.svc.ApplyRestoreReplaced(ctx, p.Game, p.Plan, sink)
}
