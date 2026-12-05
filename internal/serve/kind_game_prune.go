// kind_game_prune.go registers the "game_prune" plan kind - `lmm game
// prune` as a Plan -> confirm -> job flow (#687), Setup > Games' "Unknown
// games" section - and GET /api/v1/unknown-games, the section's read.
//
// core.PlanGamePrune is the preview (every installed row of each game id
// games.yaml does not list, and why a game is kept) and
// core.ApplyGamePrune re-plans under the mutation slot and refuses a stale
// plan. The prune removes database records only, never a file: the game's
// snapshots and any cache folder for its id are left in place.
//
// The plan is not about the selected game: it names the unknown game ids
// itself, every one when the body names none.
package serve

import (
	"context"
	"fmt"
	"net/http"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
)

func init() {
	registerPlanKind(planKind{
		Name:         "game_prune",
		PlanOptions:  decodeKindOptions[gamePrunePlanRequest],
		ApplyOptions: decodeKindOptions[gamePruneApplyRequest],
		Plan:         planGamePruneKind,
		Apply:        applyGamePruneKind,
	})
}

// gamePrunePlanRequest is POST /api/v1/plans/game_prune's body. An empty
// body covers every unknown game, as `lmm game prune` without arguments.
type gamePrunePlanRequest struct {
	// GameIDs names the unknown game ids to cover, as `lmm game prune
	// <game-id>...` does.
	GameIDs []string `json:"game_ids,omitzero"`
}

// gamePruneApplyRequest is the job's options: a game prune has none.
type gamePruneApplyRequest struct{}

// planGamePruneKind implements planKind.Plan for "game_prune".
func planGamePruneKind(ctx context.Context, s *Server, _ selection, opts any) (any, any, error) {
	req, ok := opts.(gamePrunePlanRequest)
	if !ok {
		return nil, nil, fmt.Errorf("game prune plan: unexpected options type %T", opts)
	}
	plan, err := s.svc.PlanGamePrune(ctx, req.GameIDs)
	if err != nil {
		return nil, nil, err
	}
	return plan, plan, nil
}

// applyGamePruneKind implements planKind.Apply for "game_prune".
func applyGamePruneKind(ctx context.Context, s *Server, pending, _ any, _ core.EventSink) (any, error) {
	plan, ok := pending.(*core.GamePrunePlan)
	if !ok {
		return nil, fmt.Errorf("game prune apply: unexpected pending type %T", pending)
	}
	return s.svc.ApplyGamePrune(ctx, plan)
}

// handleAPIUnknownGames answers GET /api/v1/unknown-games:
// core.UnknownGames, lmm's records of every game id games.yaml does not
// list, and whether a prune removes them. It reads only.
func (s *Server) handleAPIUnknownGames(w http.ResponseWriter, r *http.Request) {
	games, err := s.svc.UnknownGames(r.Context())
	if err != nil {
		s.writeAPIError(w, http.StatusInternalServerError, err)
		return
	}
	s.writeJSON(w, http.StatusOK, games)
}
