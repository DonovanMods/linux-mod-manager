// Package core: this file holds the BATCH update flow -
// PlanUpdateBatch/PlanUpdateBatchFrom and ApplyUpdateBatch, their options/
// plan/result types and the per-item outcome vocabulary (#324).
//
// Why it exists: `lmm update --all` and the web UI's per-item update
// selection (#74) were two hand-written loops over the single-mod pair, and
// the batch semantics that matter - which order the items are applied in,
// what a per-item failure does to the rest of the run, how a locked ref is
// refused, and where the ONE freshness window sits - lived in those two
// loops rather than in core. Two copies of a policy is one copy too many:
// serve's loop attempted a locked mod and reported the refusal as a
// failure, while the CLI filtered locked mods out before its loop and
// reported them together, so the same profile answered the same question
// two different ways depending on which frontend asked.
//
// The shape it keeps from those loops (both were right about this): the
// batch plan is the SELECTION, not N pre-computed single-mod plans. Ruling
// 5 makes a plan a contract about a world that has not moved, and the first
// item's apply moves it for every item after it - so each item is re-planned
// via PlanUpdateFrom immediately before its own apply, inside the apply,
// costing no second source query. The batch's own freshness window is
// checked exactly once, at the top of ApplyUpdateBatch: it proves the world
// has not moved since the user was shown the selection.
package core

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// UpdateBatchPlan is the pure, displayable result of PlanUpdateBatch: the
// selection of updates a batch would apply, in the order it would apply
// them, plus the selected keys the check found no update for.
//
// It is the frontends' shared confirm document - serve's
// POST /api/v1/plans/updates answers it verbatim.
type UpdateBatchPlan struct {
	// GameID/Profile identify what the selection was computed against -
	// ApplyUpdateBatch re-checks its freshness precondition against exactly
	// these two.
	GameID  string `json:"game_id"`
	Profile string `json:"profile"`
	// Updates are the selected rows the update check actually found, in the
	// order it reported them - which is the order ApplyUpdateBatch applies
	// them in (see its doc comment for the full ordering contract).
	Updates []domain.Update `json:"updates"`
	// NotFound are selected keys the check reported no update for - a mod
	// updated by someone else since the selection was made, or a stale
	// bookmark. They are named rather than silently dropped: a user who
	// ticked five boxes and sees four in the plan deserves to know which one
	// went missing. Sorted, so a re-plan of the same selection is stable.
	NotFound []string `json:"not_found,omitzero"`
	// CachePrune is what the prunes that follow the updates free (#678):
	// each updated mod's old cached versions beyond
	// cache.keep_previous_versions. A prediction; absent when they free
	// nothing.
	CachePrune *CachePruneSummary `json:"cache_prune,omitempty"`
	// ReplacedFiles is each selected mod whose deployed files were
	// replaced or changed outside lmm (#683): its update keeps them, so the
	// game will not get the new version of those files until they are
	// restored. Additive; absent when there are none.
	ReplacedFiles []ReplacedFiles `json:"replaced_files,omitempty"`
	// snapshot is the installed-mod set this plan was computed against
	// (Ruling 5): ApplyUpdateBatch re-derives it under beginOp and returns
	// ErrStalePlan when it no longer matches. Unexported and outside the
	// wire contract, mirroring UpdatePlan.snapshot exactly.
	snapshot installedSnapshot `json:"-"`
}

// UpdateBatchOptions configures ApplyUpdateBatch. Force and SkipHooks are
// handed to every item's own UpdateOptions unchanged; StopOnError is the
// batch's own policy.
type UpdateBatchOptions struct {
	// Force: continue past a failing uninstall.before_each/install.before_each
	// hook (warn instead of fail) - see UpdateOptions.Force.
	Force bool
	// SkipHooks: run no hooks even when hooks are configured (the CLI's
	// --no-hooks) - see UpdateOptions.SkipHooks.
	SkipHooks bool
	// StopOnError abandons the rest of the batch after the first item that
	// FAILS (not one that is skipped), returning the item's own error
	// alongside the partial result.
	//
	// The default (false) is what both hand-written loops did and what a
	// batch should do: a locked mod refuses, a source hiccups, and the
	// remaining rows still get their update, with the failures named in the
	// result rather than thrown away. StopOnError exists for a caller that
	// would rather stop and be told than half-apply a set it thinks of as
	// one change; nothing in lmm passes it today.
	StopOnError bool
	// Fomod answers FOMOD installer questions, keyed by domain.ModKey, as
	// UpdateOptions.Fomod does (#615). The batch still never asks: an item
	// whose installer needs answers this map does not give is skipped
	// (ReasonFomodReanswer) with the question on its result, which a
	// frontend answers and sends back here for that item.
	Fomod map[string]domain.FomodChoices
}

// UpdateBatchFailure is one item the batch could not update, with the
// reason as text - a source failure, a stale row, a hook that would not
// run. A lock refusal is NOT a failure: it is a skip (see
// UpdateBatchResult.Skipped).
type UpdateBatchFailure struct {
	// Mod is the item's domain.ModKey ("<source-id>:<mod-id>").
	Mod string `json:"mod"`
	// Name is the mod's display name as the check reported it, empty only
	// when the check itself had none.
	Name string `json:"name,omitzero"`
	// FromVersion/ToVersion are the change the batch was attempting: the
	// version installed when the batch ran and the version the check
	// advertised (#533). A readout heads each failed item with them
	// ("Broken Mod, 1.2 -> 1.3"); either is omitted when the check
	// carried none.
	FromVersion string `json:"from_version,omitzero"`
	ToVersion   string `json:"to_version,omitzero"`
	// Error is the failure, rendered. It is the whole of what crosses the
	// wire: a JSON document cannot carry a typed error, so a caller that
	// needs to branch on the cause must be in-process and use Cause below.
	Error string `json:"error"`
	// ModURL is the mod's page on its source when the failure was a download
	// (#513) and the page is a plain http(s) address - the one fact of the
	// typed error a job result document needs to keep. Omitted otherwise.
	ModURL string `json:"mod_url,omitzero"`
	// ManualDownload reports that the source refuses to serve the file
	// through its API (DownloadError.ManualDownload): it has to be fetched by
	// hand from ModURL, and the web UI offers "Update from file..." for it
	// (#530). Omitted otherwise.
	ManualDownload bool `json:"manual_download,omitzero"`
	// AccountRestricted reports that the refusal behind ManualDownload is
	// the account's, not the mod's (DownloadError.AccountRestricted, #601:
	// a free NexusMods key). Omitted otherwise.
	AccountRestricted bool `json:"account_restricted,omitzero"`

	// cause is the original error, kept for an in-process caller. It is
	// deliberately unexported: it is not part of the wire contract, and a
	// document decoded from JSON has none.
	cause error
}

// Cause returns the original error behind this failure for an in-process
// caller (errors.Is/errors.As), or nil for a failure that came off the wire
// - the typed error does not survive JSON, only the Error text does.
func (f UpdateBatchFailure) Cause() error { return f.cause }

// UpdateBatchResult reports the outcome of ApplyUpdateBatch: one entry per
// item, sorted into what happened to it. The per-item entries are the
// frozen UpdateApplyResult verbatim - a batch is a sequence of single
// updates, and its report should read as one.
//
// Applied + Failed + Skipped account for every item in the plan the batch
// reached; a run that stopped early (cancellation, or StopOnError) simply
// has fewer than len(plan.Updates) of them, which is what makes the result
// worth returning alongside the error.
type UpdateBatchResult struct {
	// GameID/Profile identify what was applied, so a stored result document
	// is self-describing.
	GameID  string `json:"game_id"`
	Profile string `json:"profile"`
	// Applied are the items that completed, in application order.
	Applied []UpdateApplyResult `json:"applied"`
	// Failed are the items that could not be applied, in application order.
	Failed []UpdateBatchFailure `json:"failed,omitzero"`
	// Skipped are the items the batch declined to attempt, in application
	// order - the locked refs (#97) and the external ones (#269): Status is
	// UpdateSkipped and Reason is the engine's own refusal sentence, so a
	// frontend renders the refusal without re-wording it. Kept apart from
	// Failed because "we did not try, and here is why" is a different fact
	// from "we tried and it broke". Mod.Locked tells the two kinds apart.
	Skipped []UpdateApplyResult `json:"skipped,omitzero"`
	// ErrorMessage carries a partial update-CHECK failure (the source query
	// that produced plan.Updates, not the apply below) - ApplyUpdateBatch
	// itself never sets this; it is a caller-populated field for a frontend
	// that ran its own check before planning (`lmm update --all --json`'s
	// CheckGameUpdates call, mirroring UpdateCheckReport.ErrorMessage) to
	// carry that failure onto the SAME document the apply produced, rather
	// than losing it once the run moves past the check-only report.
	ErrorMessage string `json:"error,omitempty"`
	// ManualOnlyCleared is, like ErrorMessage, caller-populated: the
	// manual-only mods the frontend's own check cleared (#627,
	// UpdateCheckReport.ManualOnlyCleared), carried onto the document the
	// apply produced - `lmm update --all --json` emits this one instead of
	// the check's whenever an update remains, and the record the check
	// cleared is gone, so nothing would say it otherwise. omitempty.
	ManualOnlyCleared []ManualOnlyCleared `json:"manual_only_cleared,omitempty"`
	// CachePruned is what the prune after the batch removed (#678): old
	// cached versions of the mods it updated, pruned once at its end.
	// Absent when it removed nothing.
	CachePruned *CachePruneSummary `json:"cache_pruned,omitempty"`
	// Warnings are the batch's own warnings, beside each item's: today,
	// what that prune could not do.
	Warnings []string `json:"warnings,omitempty"`
}

// PlanUpdateBatch computes the batch plan for selection in profileName: it
// runs the same CheckGameUpdates every update surface runs, then keeps the
// selected rows.
//
// selection names installed mods by domain.ModKey ("<source-id>:<mod-id>").
// A nil selection means "every update the check found" except those whose
// version the user skipped (#542); a non-nil one filters - a skipped update
// it names is planned, since naming it is an explicit request - and every
// selected key with no update behind it is reported in the plan's NotFound
// rather than dropped.
//
// Network reads (CheckGameUpdates, which delegates to each registered
// source's CheckUpdates) are expected; no DB write, filesystem write, hook
// execution, or download ever happens here. A caller that ALREADY has the
// check's updates in hand should call PlanUpdateBatchFrom instead, for the
// same reason PlanUpdateFrom exists: re-checking would cost a second live
// source query per source and could disagree with what the user was shown.
func (s *Service) PlanUpdateBatch(ctx context.Context, game *domain.Game, profileName string, selection []string) (*UpdateBatchPlan, error) {
	// #462: an update writes into the game directory, which holds the active
	// profile's mods, so it acts for that profile alone.
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbUpdateMany); err != nil {
		return nil, err
	}
	installed, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, err
	}
	res, err := s.checkGameUpdates(ctx, game, profileName, installed, nil, UpdateCheckOptions{}, false)
	if err != nil {
		return nil, fmt.Errorf("failed to check updates: %w", err)
	}
	// #542: a key the caller names is an explicit request - the full mod
	// page's "Update to vX" is a one-key selection - so a skipped update is
	// in the pool for it; "every update" (nil) leaves skipped ones out.
	updates := res.updates
	if selection != nil {
		updates = slices.Concat(res.updates, res.skipped)
	}
	return s.PlanUpdateBatchFrom(ctx, game, profileName, updates, selection)
}

// PlanUpdateBatchFrom builds the batch plan from updates the caller already
// found - the same UpdateBatchPlan PlanUpdateBatch would return for the
// same check, computed WITHOUT re-invoking CheckGameUpdates. It is
// PlanUpdateFrom's batch-level twin and exists for the same reason (#289
// review, Important 1): `lmm update` prints its table from one check, and
// re-running that check to plan the apply would both double the live source
// queries and let the plan disagree with the table the user is reading.
//
// Only a local read happens here: the Ruling-5 installed-mod snapshot.
func (s *Service) PlanUpdateBatchFrom(ctx context.Context, game *domain.Game, profileName string, updates []domain.Update, selection []string) (*UpdateBatchPlan, error) {
	// #462: an update writes into the game directory, which holds the active
	// profile's mods, so it acts for that profile alone.
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbUpdateMany); err != nil {
		return nil, err
	}
	snapshot, err := s.currentInstalledSnapshot(ctx, game.ID, profileName)
	if err != nil {
		return nil, err
	}

	plan := &UpdateBatchPlan{
		GameID:   game.ID,
		Profile:  profileName,
		Updates:  make([]domain.Update, 0, len(updates)),
		snapshot: snapshot,
	}

	if selection == nil {
		// #542: "every update" never includes one whose version the user
		// skipped, even when the caller hands over the whole check. A
		// selection that names the mod is an explicit request, and keeps it.
		for _, upd := range updates {
			if !updateSkippedByUser(upd) {
				plan.Updates = append(plan.Updates, upd)
			}
		}
		plan.CachePrune = s.predictBatchPrune(ctx, game, profileName, plan.Updates)
		if plan.ReplacedFiles, err = s.updatesReplaced(ctx, game, profileName, plan.Updates); err != nil {
			return nil, err
		}
		return plan, nil
	}

	wanted := make(map[string]bool, len(selection))
	for _, key := range selection {
		wanted[key] = true
	}
	for _, upd := range updates {
		key := domain.ModKey(upd.InstalledMod.SourceID, upd.InstalledMod.ID)
		if wanted[key] {
			plan.Updates = append(plan.Updates, upd)
			delete(wanted, key)
		}
	}
	// Reported in the SELECTION's own order rather than map order, so a
	// re-plan of the same selection produces the same document.
	for _, key := range selection {
		if wanted[key] {
			plan.NotFound = append(plan.NotFound, key)
			delete(wanted, key)
		}
	}
	plan.CachePrune = s.predictBatchPrune(ctx, game, profileName, plan.Updates)
	if plan.ReplacedFiles, err = s.updatesReplaced(ctx, game, profileName, plan.Updates); err != nil {
		return nil, err
	}
	return plan, nil
}

// updatesReplaced is ReplacedFiles for the mods updates move (#683): each
// one's replaced files, worded with the version the game will not get. A
// locked or external update is left out - its apply refuses it.
func (s *Service) updatesReplaced(ctx context.Context, game *domain.Game, profileName string, updates []domain.Update) ([]ReplacedFiles, error) {
	var mods []domain.InstalledMod
	to := map[string]string{}
	for _, upd := range updates {
		if upd.Locked || upd.InstalledMod.External {
			continue
		}
		mods = append(mods, upd.InstalledMod)
		to[domain.ModKey(upd.InstalledMod.SourceID, upd.InstalledMod.ID)] = upd.NewVersion
	}
	return s.replacedFilesLeaving(ctx, game, profileName, mods, func(m *domain.InstalledMod) bool {
		return to[domain.ModKey(m.SourceID, m.ID)] != m.Version
	}, func(r ReplacedFiles) string {
		return r.planNote(to[domain.ModKey(r.SourceID, r.ModID)])
	})
}

// predictBatchPrune is predictCachePrune over a batch's updates: each
// moves its row to the new version, rolling back to the old one. A locked
// or external one is left out: its apply refuses it.
func (s *Service) predictBatchPrune(ctx context.Context, game *domain.Game, profileName string, updates []domain.Update) *CachePruneSummary {
	var changes []pruneChange
	for _, upd := range updates {
		if upd.Locked || upd.InstalledMod.External {
			continue
		}
		changes = append(changes, pruneChange{
			GameID: game.ID, Profile: profileName, SourceID: upd.InstalledMod.SourceID, ModID: upd.InstalledMod.ID,
			Version: upd.NewVersion, Previous: upd.InstalledMod.Version,
		})
	}
	return s.predictCachePrune(ctx, game, changes)
}

// ApplyUpdateBatch applies plan's selection.
//
// Ordering: items are applied strictly in plan.Updates order - the order
// CheckGameUpdates reported them, which is the order the plan document
// showed the user. Nothing here reorders, groups by source, or parallelises;
// an update writes the DB, the profile and the game directory, and the
// mutation slot beginOp holds is service-wide anyway.
//
// The mutation slot is held for the WHOLE batch, not released between items
// (#324 review, Minor 6) - a deliberate choice, not an oversight. The one
// freshness window above only proves the world hasn't moved between the
// selection and the FIRST item; releasing the slot between items would let
// an interleaved mutation (a toggle, a deploy, another update) move the
// world again before the next item's PlanUpdateFrom re-plans it, silently
// widening "one freshness window" into "N of them, whichever survive the
// gaps". The retired per-mod loops released the slot between iterations,
// which is real: a caller that used to be able to slip a toggle or deploy
// in between two updates of a long batch now waits for the entire batch to
// finish first. Releasing and re-checking staleness per item would preserve
// that concurrency, but it is a different design (effectively N freshness
// windows) - not this one.
//
// One freshness window: checkPlanFresh runs ONCE, as the first statement
// inside the op, against the whole batch's snapshot. A world that moved
// between the selection and the confirm refuses the batch as stale having
// changed nothing. Inside the loop each item is then re-planned with
// PlanUpdateFrom immediately before its own apply - because the previous
// item's apply legitimately moved the world, so a per-item plan computed up
// front would be stale by construction (kind_updates.go and the CLI's --all
// loop both do this, for this reason).
//
// Per-item outcomes:
//
//   - A LOCKED ref is skipped, never attempted (#97): ApplyUpdate refuses on
//     the lock alone, so trying it would only turn a policy decision into an
//     error. The skip carries UpdateSkipped and the plan's own Refusal
//     sentence as its Reason.
//   - An EXTERNAL row is skipped the same way (#269): Steam applies a
//     Workshop update itself, so reporting one as a failed update would
//     invert the design's whole point for Tier 1.
//   - A RecompileNeeded row (#196/#197 merged-pak staleness) is routed to
//     the merged-pak regen instead of the version-bump path, exactly as
//     `lmm update <mod>` routes it - such a row carries no version change,
//     so applying it as one would fail the no-op guard.
//   - Any other error is recorded as an UpdateBatchFailure and the batch
//     continues, unless StopOnError is set.
//
// Cancellation (Ruling 16): ctx is checked BETWEEN items, never mid-item -
// the in-flight item's own paired DB/profile writes complete through core's
// completeProfileWrite/completeDBWrite helpers, and the run then stops and
// returns ctx.Err() alongside the partial result. A cancelled batch
// therefore leaves every item it reached either fully applied or fully
// untouched.
//
// sink may be nil; every item's own ApplyUpdate events flow through it
// unchanged, bracketed by this flow's own UpdateBatchItem* events so a
// renderer can tell whose progress it is watching.
func (s *Service) ApplyUpdateBatch(ctx context.Context, game *domain.Game, plan *UpdateBatchPlan, opts UpdateBatchOptions, sink EventSink) (*UpdateBatchResult, error) {
	release, err := s.beginOp(ctx)
	if err != nil {
		return &UpdateBatchResult{GameID: plan.GameID, Profile: plan.Profile}, err
	}
	defer release()
	return s.applyUpdateBatch(ctx, game, plan, opts, sink)
}

func (s *Service) applyUpdateBatch(ctx context.Context, game *domain.Game, plan *UpdateBatchPlan, opts UpdateBatchOptions, sink EventSink) (*UpdateBatchResult, error) {
	result := &UpdateBatchResult{GameID: plan.GameID, Profile: plan.Profile}
	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}

	// Ruling 5, once for the whole batch: first statement inside the op,
	// before any lock check, hook or side effect.
	if err := s.requireActiveProfile(ctx, game.ID, plan.Profile, VerbUpdateMany); err != nil {
		return result, err
	}
	if err := s.checkPlanFresh(ctx, plan.GameID, plan.Profile, plan.snapshot); err != nil {
		return result, err
	}

	// #602: the batch runs on the acquire/decide/commit engine, and is the
	// one flow that declares INTERLEAVED: each item is re-planned
	// (PlanUpdateFrom, its acquire half) against the state the previous
	// item's apply left, so acquiring every item first would plan item N
	// against the world before the batch. See acquire_engine.go.
	total := len(plan.Updates)
	run := acquireRun[*updateBatchStaged]{
		policy: acquirePolicy{mode: acquireInterleaved},
		n:      total,
		acquire: func(ctx context.Context, i int) (*updateBatchStaged, *acquireFailure) {
			return s.acquireUpdateBatchItem(ctx, game, plan, opts, i, result, emit)
		},
		commit: func(ctx context.Context, _ int, st *updateBatchStaged) error {
			return s.commitUpdateBatchItem(ctx, game, plan, opts, st, result, emit, sink)
		},
		release: func(*updateBatchStaged, bool) {},
	}
	err := runAcquire(ctx, run)
	// #678: one prune for every mod the batch updated, after the last of
	// them - whatever stopped the batch, the ones applied are applied. A
	// cancelled batch prunes nothing.
	if ctx.Err() == nil {
		var updated []domain.ModReference
		for _, a := range result.Applied {
			updated = append(updated, domain.ModReference{SourceID: a.Mod.SourceID, ModID: a.Mod.ModID})
		}
		pruned, warnings := s.pruneAfterFlow(ctx, game, updated, Scope{Op: OpUpdate}, sink)
		result.CachePruned = pruned
		result.Warnings = append(result.Warnings, warnings...)
	}
	return result, err
}

// updateBatchStaged is one batch item between its re-plan and its apply.
type updateBatchStaged struct {
	upd   domain.Update
	scope Scope
	fail  func(error)
	// regen routes the item to the merged-pak rebuild (#589's synthetic
	// row, or a RecompileNeeded row), itemPlan to applyUpdate.
	regen    bool
	itemPlan *UpdatePlan
	// skip, when set, is the item's not-attempted outcome.
	skip *UpdateApplyResult
}

// acquireUpdateBatchItem is the batch item's acquire half: its header event
// and its re-plan against the current state. A re-plan failure settles as
// the item's failure, and stops the batch under StopOnError.
func (s *Service) acquireUpdateBatchItem(ctx context.Context, game *domain.Game, plan *UpdateBatchPlan, opts UpdateBatchOptions, i int, result *UpdateBatchResult, emit func(Event)) (*updateBatchStaged, *acquireFailure) {
	upd := plan.Updates[i]
	mod := upd.InstalledMod
	key := domain.ModKey(mod.SourceID, mod.ID)
	st := &updateBatchStaged{upd: upd, scope: Scope{
		Op:      OpUpdate,
		Mod:     &domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version},
		ModName: mod.Name,
		Index:   i + 1,
		Total:   len(plan.Updates),
	}}
	st.fail = func(err error) {
		failure := UpdateBatchFailure{Mod: key, Name: mod.Name, FromVersion: mod.Version, ToVersion: upd.NewVersion, Error: err.Error(), cause: err}
		var dl *DownloadError
		if errors.As(err, &dl) {
			failure.ModURL, failure.ManualDownload = dl.ModURL, dl.ManualDownload
			failure.AccountRestricted = dl.AccountRestricted
		}
		result.Failed = append(result.Failed, failure)
		emit(ModEvent{Scope: st.scope, Phase: UpdateBatchItemFailed, Detail: err.Error()})
	}

	emit(ModEvent{Scope: st.scope, Phase: UpdateBatchItem, Version: upd.NewVersion})

	// #589: the merged-pak row is synthetic - no installed row stands
	// behind it, so PlanUpdateFrom's lookup would fail it as a bare "mod
	// not found". It carries no lock, policy or version of its own to
	// plan; the regen is the whole of applying it.
	if isMergedPakRow(upd) {
		st.regen = true
		return st, nil
	}

	itemPlan, err := s.PlanUpdateFrom(ctx, game, plan.Profile, upd)
	if err != nil {
		failure := &acquireFailure{
			refusal: AcquireRefusal{SourceID: mod.SourceID, ModID: mod.ID, Name: mod.Name, Err: err},
			settle:  func() { st.fail(err) },
		}
		if opts.StopOnError {
			failure.abort = err
		}
		return nil, failure
	}

	// #269: an EXTERNAL item's update is a normal, expected, reportable
	// state - Steam applies it itself - so the batch declines to attempt
	// it exactly as it declines a locked one, rather than letting
	// applyUpdate's refusal land in Failed and paint the run red. The two
	// share one branch because they share one outcome. Note that the ||
	// order buys nothing about WORDING: when a row is both external and
	// locked, planUpdateBase gives the LOCKED reason precedence (update.go),
	// deliberately - a lock is the user's own choice and lifting it is the
	// action available to them.
	if itemPlan.External || itemPlan.Locked {
		skip := planUpdateSkip(itemPlan, upd.NewVersion)
		st.skip = &skip
		return st, nil
	}
	// #543: a mod its source will not serve through the API is never
	// downloaded automatically - the update is reported, and installed from
	// a hand-downloaded file. The row's own flag is read here, at apply
	// time, so a refusal recorded after the check still counts.
	if !itemPlan.RecompileNeeded && (itemPlan.Mod.ManualOnly || upd.InstalledMod.ManualOnly) {
		skip := manualOnlySkip(itemPlan, upd)
		st.skip = &skip
		return st, nil
	}
	// #196/#197: no version change to apply, only the compiled artifact to
	// rebuild - the same routing applyUpdate (cmd/lmm) does for a single
	// row.
	st.regen = itemPlan.RecompileNeeded
	st.itemPlan = itemPlan
	return st, nil
}

// commitUpdateBatchItem is the batch item's commit half: its skip, or its
// apply. A failure is recorded and the batch continues, unless the run was
// cancelled (Ruling 16: the item's own paired writes are complete; stop
// here rather than carry a dead context into the next item) or
// StopOnError is set.
func (s *Service) commitUpdateBatchItem(ctx context.Context, game *domain.Game, plan *UpdateBatchPlan, opts UpdateBatchOptions, st *updateBatchStaged, result *UpdateBatchResult, emit func(Event), sink EventSink) error {
	if st.skip != nil {
		result.Skipped = append(result.Skipped, *st.skip)
		emit(ModEvent{Scope: st.scope, Phase: UpdateBatchItemSkipped, Detail: st.skip.Reason})
		return nil
	}

	var applied *UpdateApplyResult
	var err error
	if st.regen {
		applied, err = s.applyMergedPakRegen(ctx, game, plan.Profile, sink)
	} else {
		applied, err = s.applyUpdate(ctx, game, st.itemPlan,
			UpdateOptions{Force: opts.Force, SkipHooks: opts.SkipHooks, Fomod: opts.Fomod, deferPrune: true}, sink)
	}
	var question *FomodChoicesRequiredError
	if err != nil && st.itemPlan != nil && ctx.Err() == nil && errors.As(err, &question) {
		// #614: a batch never asks. The mod's recorded choices no longer
		// fit its new installer, so it is skipped - its download kept -
		// for the user to answer on its own.
		skip := fomodReanswerSkip(st.itemPlan, st.upd, question)
		skip.FomodChoicesRequired = question
		result.Skipped = append(result.Skipped, skip)
		emit(ModEvent{Scope: st.scope, Phase: UpdateBatchItemSkipped, Detail: skip.Reason})
		return nil
	}
	if err != nil {
		st.fail(err)
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if opts.StopOnError {
			return err
		}
		return nil
	}
	if st.itemPlan == nil {
		// The synthetic merged-pak row names itself: no plan stands
		// behind it.
		mod := st.upd.InstalledMod
		applied.Mod = domain.ModReference{SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version}
		applied.Name, applied.FromVersion, applied.ToVersion = mod.Name, mod.Version, st.upd.NewVersion
	}
	result.Applied = append(result.Applied, *applied)
	emit(ModEvent{Scope: st.scope, Phase: UpdateBatchItemApplied, Version: applied.ToVersion})
	return nil
}

// isMergedPakRow reports whether upd is the synthetic merged-pak recompile
// row CheckMergedPakStaleness offers (#197), rather than a real mod's.
func isMergedPakRow(upd domain.Update) bool {
	return upd.RecompileNeeded && upd.InstalledMod.SourceID == domain.SourceMerged
}

// planUpdateSkip renders a locked item's refusal as the UpdateApplyResult a
// batch records for it: the same document an applied item produces, with
// UpdateSkipped and the plan's own precomputed Refusal sentence, so a
// renderer needs no second vocabulary for "not attempted".
//
// Mod carries the ref as it STANDS - the lock's target version, flagged
// locked - matching cmd/lmm's own planUpdateResult for the identical case:
// nothing was written, so the ref the document names must be the one still
// in the profile. An EXTERNAL row that is not locked has no lock version to
// name and is not locked, so it carries the installed version unflagged -
// which is what lets a renderer tell the two refusals apart (#269).
func planUpdateSkip(plan *UpdatePlan, toVersion string) UpdateApplyResult {
	ref := domain.ModReference{
		SourceID: plan.Mod.SourceID, ModID: plan.Mod.ID,
		Version: plan.LockedVersion, Locked: true,
	}
	if !plan.Locked {
		ref.Version, ref.Locked = plan.Mod.Version, false
	}
	return UpdateApplyResult{
		Mod:         ref,
		Name:        plan.Mod.Name,
		FromVersion: plan.Mod.Version,
		ToVersion:   toVersion,
		Status:      UpdateSkipped,
		Reason:      plan.Refusal,
	}
}

// fomodReanswerSkip renders a batch item whose FOMOD installer needs
// answers (#614) as the UpdateApplyResult a batch records for it: the
// manual-only skip's shape, with ReasonFomodReanswer when recorded choices
// no longer fit, or ReasonFomodChoicesNeeded when the new version is an
// installer with none recorded. Nothing was written.
func fomodReanswerSkip(plan *UpdatePlan, upd domain.Update, q *FomodChoicesRequiredError) UpdateApplyResult {
	reason := ReasonFomodChoicesNeeded
	for _, m := range q.Mods {
		if m.Reason == FomodReasonStale {
			reason = ReasonFomodReanswer
		}
	}
	return UpdateApplyResult{
		Mod:           domain.ModReference{SourceID: plan.Mod.SourceID, ModID: plan.Mod.ID, Version: plan.Mod.Version},
		Name:          plan.Mod.Name,
		FromVersion:   plan.Mod.Version,
		ToVersion:     upd.NewVersion,
		Status:        UpdateSkipped,
		Reason:        reason,
		FomodReanswer: true,
	}
}
