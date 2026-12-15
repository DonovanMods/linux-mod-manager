// kind_mod_reinstall.go registers the "mod_reinstall" plan kind - `lmm mod
// reinstall [--reset]` and `lmm update <mod-id> --reset` as a Plan ->
// confirm -> job flow (#689): the library row menu's and the mod panel's
// "Reinstall…" and "Reset installation…", and the update confirmation's
// "Reset installation" option.
//
// The flow is core's PlanReinstall/ApplyReinstall. The plan lists every
// file a reset installation sets aside (core.ReinstallPlan.SetAside). A FOMOD
// installer asked again fails the first job with the question
// (fomod_choices_required), writing nothing; the SPA's installer wizard
// asks it and re-posts the plan and the job with the answers in "fomod",
// as for every install-shaped kind.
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
		Name:         "mod_reinstall",
		PlanOptions:  decodeKindOptions[modReinstallPlanRequest],
		ApplyOptions: decodeKindOptions[modReinstallApplyRequest],
		Plan:         planModReinstallKind,
		Apply:        applyModReinstallKind,
	})
}

// modReinstallPlanRequest is POST /api/v1/plans/mod_reinstall's request
// body: the installed mod, and which reinstall.
type modReinstallPlanRequest struct {
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
	// Reset resets the mod's installation; Update installs the mod's
	// update and resets its installation (only with Reset).
	Reset  bool `json:"reset,omitzero"`
	Update bool `json:"update,omitzero"`
}

// validate implements validatingOptions.
func (r *modReinstallPlanRequest) validate() error {
	if r.SourceID == "" || r.ModID == "" {
		return errors.New(`"source_id" and "mod_id" are both required`)
	}
	if r.Update && !r.Reset {
		return errors.New(`"update" is only a reset installation's: set "reset" too`)
	}
	return nil
}

// modReinstallApplyRequest is the "options" member POST /api/v1/jobs
// accepts for a mod_reinstall plan: the installer's answers, and install's
// conflict and hook switches.
type modReinstallApplyRequest struct {
	// Fomod answers the installer asked again, keyed by
	// "<source-id>:<mod-id>" (or per file, "<source-id>:<mod-id>#<file-id>").
	Fomod           map[string]domain.FomodChoices `json:"fomod,omitzero"`
	AcceptConflicts bool                           `json:"accept_conflicts,omitzero"`
	Force           bool                           `json:"force,omitzero"`
	SkipHooks       bool                           `json:"skip_hooks,omitzero"`
	SkipVerify      bool                           `json:"skip_verify,omitzero"`
}

// pendingModReinstall is what the plan store holds between Plan and Apply.
type pendingModReinstall struct {
	Game *domain.Game
	Plan *core.ReinstallPlan
}

// planModReinstallKind implements planKind.Plan for "mod_reinstall".
func planModReinstallKind(ctx context.Context, s *Server, sel selection, opts any) (any, any, error) {
	req, ok := opts.(modReinstallPlanRequest)
	if !ok {
		return nil, nil, fmt.Errorf("mod reinstall plan: unexpected options type %T", opts)
	}
	plan, err := s.svc.PlanReinstall(ctx, sel.Game, sel.Profile, req.SourceID, req.ModID, core.ReinstallPlanOptions{Reset: req.Reset, Update: req.Update})
	if err != nil {
		return nil, nil, err
	}
	return plan, &pendingModReinstall{Game: sel.Game, Plan: plan}, nil
}

// applyModReinstallKind implements planKind.Apply for "mod_reinstall".
func applyModReinstallKind(ctx context.Context, s *Server, pending, opts any, sink core.EventSink) (any, error) {
	p, ok := pending.(*pendingModReinstall)
	if !ok {
		return nil, fmt.Errorf("mod reinstall apply: unexpected pending type %T", pending)
	}
	req, ok := opts.(modReinstallApplyRequest)
	if !ok {
		return nil, fmt.Errorf("mod reinstall apply: unexpected options type %T", opts)
	}
	return s.svc.ApplyReinstall(ctx, p.Game, p.Plan, core.ReinstallOptions{
		Fomod:           req.Fomod,
		AcceptConflicts: req.AcceptConflicts,
		Force:           req.Force,
		SkipHooks:       req.SkipHooks,
		SkipVerify:      req.SkipVerify,
	}, sink)
}
