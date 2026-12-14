// kind_mod_restore_set_aside.go registers the "mod_restore_set_aside" plan
// kind - `lmm mod restore-set-aside` as a Plan -> confirm -> job flow
// (#689): the mod panel's "Restore set-aside files…".
//
// The plan names every file it puts back and every file in the way; core
// refuses the whole restore while any is in the way, so nothing is ever
// overwritten. The mod travels at PLAN time and nothing at APPLY time.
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
		Name:         "mod_restore_set_aside",
		PlanOptions:  decodeKindOptions[modRestoreSetAsidePlanRequest],
		ApplyOptions: decodeKindOptions[modRestoreSetAsideApplyRequest],
		Plan:         planModRestoreSetAsideKind,
		Apply:        applyModRestoreSetAsideKind,
	})
}

// modRestoreSetAsidePlanRequest is POST /api/v1/plans/mod_restore_set_aside's
// request body: the mod whose newest set-aside is put back.
type modRestoreSetAsidePlanRequest struct {
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
}

// validate implements validatingOptions.
func (r *modRestoreSetAsidePlanRequest) validate() error {
	if r.SourceID == "" || r.ModID == "" {
		return errors.New(`"source_id" and "mod_id" are both required`)
	}
	return nil
}

// modRestoreSetAsideApplyRequest is the "options" member POST /api/v1/jobs
// accepts for a mod_restore_set_aside plan: none.
type modRestoreSetAsideApplyRequest struct{}

// pendingModRestoreSetAside is what the plan store holds between Plan and
// Apply.
type pendingModRestoreSetAside struct {
	Game *domain.Game
	Plan *core.RestoreSetAsidePlan
}

// planModRestoreSetAsideKind implements planKind.Plan for
// "mod_restore_set_aside".
func planModRestoreSetAsideKind(ctx context.Context, s *Server, sel selection, opts any) (any, any, error) {
	req, ok := opts.(modRestoreSetAsidePlanRequest)
	if !ok {
		return nil, nil, fmt.Errorf("restore set-aside plan: unexpected options type %T", opts)
	}
	plan, err := s.svc.PlanRestoreSetAside(ctx, sel.Game, req.SourceID, req.ModID)
	if err != nil {
		return nil, nil, err
	}
	return plan, &pendingModRestoreSetAside{Game: sel.Game, Plan: plan}, nil
}

// applyModRestoreSetAsideKind implements planKind.Apply for
// "mod_restore_set_aside".
func applyModRestoreSetAsideKind(ctx context.Context, s *Server, pending, _ any, sink core.EventSink) (any, error) {
	p, ok := pending.(*pendingModRestoreSetAside)
	if !ok {
		return nil, fmt.Errorf("restore set-aside apply: unexpected pending type %T", pending)
	}
	return s.svc.ApplyRestoreSetAside(ctx, p.Game, p.Plan, sink)
}
