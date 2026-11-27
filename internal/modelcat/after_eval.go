// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The move evals. After a move, hook 20 asks the evals workstream (Service.Evaluator) to compare the old and the
// new model on the test set of each operation that follows the family, and says what it did in one line per
// operation of the family.moved text. The move never waits for a compare, and a compare that cannot start never
// stops it. PollEvals reads the running compares and sends one family.eval_reported for each that ended. A report
// never moves or reverts a family, and holds scores, costs and latencies, never a case's text.
//
// The compares run under the evals workstream's test spend caps, and under one cap of the catalog's own: the
// project's move evals spend at most catalog.eval_monthly_cap_usd in one UTC calendar month. A move starts at most
// evalMaxRuns compares. A known limit: two moves of one project at the same moment (a planner run and a person's
// bobr family move) each read the month before the other's compares are stored, so together they can start up to
// twice the room left; the evals workstream's per-run and daily caps still hold.
//
// Each compare is one element of the move's evals, a core.CompareResult; evalStatus reads its status from it.

const (
	evalMaxRuns           = 20                  // the most compares one move starts
	evalMonthlyCapDefault = 100.0               // the monthly cap when catalog.eval_monthly_cap_usd is 0
	evalCallTimeout       = 10 * time.Second    // each HasTestSet and Compare
	evalResultTimeout     = 30 * time.Second    // each Result
	evalPollWindow        = 30 * 24 * time.Hour // PollEvals reads the moves made in this window
	evalMinRoom           = 0.01                // room under this is no room: a run with a smaller cap stops at once
	evalErrorMax          = 200                 // bytes of an evaluator's error a line of the family.moved text keeps
)

// evalReport is the data of a family.eval_reported notice.
type evalReport struct {
	MoveID    int64              `json:"move_id"`
	Family    string             `json:"family"`
	Operation string             `json:"operation"`
	FromModel string             `json:"from_model"`
	ToModel   string             `json:"to_model"`
	Run       string             `json:"run"`
	Result    core.CompareResult `json:"result"`
}

func init() {
	registerAfterMove(20, "eval", func(ctx context.Context, s *Service, ms *moveState) error {
		s.evalStart(ctx, ms)
		return nil
	})
}

// evalStatus is a compare's status: running while it is not done and has no error, done once its run ended (its
// result's fields are set; Error is the run's stop reason when it stopped), lost when its run is gone (not done,
// with the error).
func evalStatus(e core.CompareResult) string {
	switch {
	case e.Done:
		return "done"
	case e.Error != "":
		return "lost"
	default:
		return "running"
	}
}

// evalHeld is what compares hold of the monthly cap: a run that ended its spend, a running or lost one its cap.
func evalHeld(evals []core.CompareResult) float64 {
	var held float64
	for _, e := range evals {
		if e.Done {
			held += e.SpendUSD
		} else {
			held += e.CapUSD
		}
	}
	return held
}

// evalStart is hook 20. With no evaluator it does nothing, and the family.moved text says each moved operation has
// no test set. Otherwise each operation of ms.Msg.Moved, in order, gets one line in ms.Msg.Evals, and each compare
// started one running element in ms.Move.Evals. Each call to the evaluator gets evalCallTimeout; an error is logged
// at warning and said in the operation's line, and the move goes on.
func (s *Service) evalStart(ctx context.Context, ms *moveState) {
	if s.Evaluator == nil {
		return
	}
	p, mv := ms.Plan, ms.Move
	capUSD := evalMonthlyCapDefault
	if p.Snap != nil && p.Snap.Settings.Catalog.EvalMonthlyCapUSD > 0 {
		capUSD = p.Snap.Settings.Catalog.EvalMonthlyCapUSD
	}
	add := func(line string) { ms.Msg.Evals = append(ms.Msg.Evals, line) }
	warn := func(msg, op string, err error) {
		s.log.Warn(msg, "project", p.Project, "family", p.Name, "move", mv.ID, "operation", op, "err", err)
	}
	var (
		started int
		read    bool    // the month's moves are read, once per call
		held    float64 // what the month's other moves hold
		heldErr error
	)
	for _, op := range ms.Msg.Moved {
		cctx, cancel := context.WithTimeout(ctx, evalCallTimeout)
		has, err := s.Evaluator.HasTestSet(cctx, p.Project, op)
		cancel()
		switch {
		case err != nil:
			warn("move eval: the test set was not checked", op, err)
			add(op + " could not be checked: " + evalErrorText(err))
			continue
		case !has:
			add(op + " has no test set")
			continue
		case started >= evalMaxRuns:
			add(op + " not run: a move starts at most " + strconv.Itoa(evalMaxRuns) + " evals")
			continue
		}
		if !read {
			read = true
			if held, heldErr = s.evalMonthHeld(ctx, ms); heldErr != nil {
				warn("move evals not started: this month's move eval spend was not read", op, heldErr)
			}
		}
		if heldErr != nil {
			add(op + " not run: this month's move eval spend could not be read")
			continue
		}
		// This move is stored, but its evals are written after the hooks: what it holds is in ms.Move.Evals.
		room := round9(capUSD - held - evalHeld(mv.Evals))
		if room < evalMinRoom {
			add(op + " not run: move evals reached this month's cap of " + formatUSD(capUSD))
			continue
		}
		cctx, cancel = context.WithTimeout(ctx, evalCallTimeout)
		res, err := s.Evaluator.Compare(cctx, core.CompareRequest{Project: p.Project, Operation: op, From: mv.FromModel,
			To: mv.ToModel, Family: p.Name, MoveID: mv.ID, MaxCapUSD: room})
		cancel()
		if err == nil && res.ID == "" {
			err = errors.New("the evaluator named no run")
		}
		if err != nil {
			warn("move eval did not start", op, err)
			add(op + " did not start: " + evalErrorText(err))
			continue
		}
		// Recorded with the cap the evaluator gave, so the next check counts it; one that gave none holds the room.
		res.Operation, res.Done, res.Error = op, false, ""
		if res.CapUSD <= 0 {
			res.CapUSD = room
		}
		mv.Evals = append(mv.Evals, res)
		started++
		add("running on " + op + " (" + pluralCount(int64(res.Cases), "case") + ", cap " + formatUSD(res.CapUSD) + ")")
	}
}

// evalErrorText is an evaluator's error as a line of the family.moved text, which goes to the project's channels:
// the reason of an error bobr names a kind for (not found, invalid, conflict, forbidden, unreadable), cut to
// evalErrorMax bytes, and for any other, such as a database error that can name a host and a user, only that it
// was internal. The log has the whole error.
func evalErrorText(err error) string {
	for _, kind := range []error{core.ErrNotFound, core.ErrInvalid, core.ErrConflict, core.ErrForbidden, core.ErrUnreadable} {
		if errors.Is(err, kind) {
			return noticeCut(dbText(err.Error()), evalErrorMax)
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "the evals service did not answer in time"
	}
	return "an internal error; the server log has the details"
}

// evalMonthHeld is what the project's other moves made this UTC calendar month hold of the monthly cap: for each
// family of the plan's snapshot, each of its moves made at or after 00:00 UTC on the first day of the clock's
// month, other than ms.Move.
func (s *Service) evalMonthHeld(ctx context.Context, ms *moveState) (float64, error) {
	now := s.clock.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	families := map[string]bool{ms.Plan.Name: true}
	if ms.Plan.Snap != nil {
		for name := range ms.Plan.Snap.Families {
			families[name] = true
		}
	}
	var held float64
	for _, family := range slices.Sorted(maps.Keys(families)) {
		moves, err := s.store.ListMoves(ctx, ms.Plan.Project, family)
		if err != nil {
			return 0, err
		}
		for _, m := range moves {
			if m.ID != ms.Move.ID && !m.CreatedAt.Before(start) {
				held += evalHeld(m.Evals)
			}
		}
	}
	return held, nil
}

// PollEvals reads every running compare of the moves made in the last 30 days once, with one read of each
// project's newest moves. A compare whose run ended is set done with its result, and one whose run is gone (an
// error that wraps core.ErrNotFound) lost; any other error is logged at warning and the compare is read again next
// round. A move's changes are written at once, then a family.eval_reported is sent for each compare that ended:
// a crash between the two loses one report and never sends two. A store that is not built yet is a quiet round.
func (s *Service) PollEvals(ctx context.Context) error {
	if s.Evaluator == nil {
		return nil
	}
	err := s.evalPoll(ctx)
	if errors.Is(err, store.ErrNotBuilt) {
		s.log.Debug("move evals not polled: a store method is not built yet", "err", err)
		return nil
	}
	return err
}

func (s *Service) evalPoll(ctx context.Context) error {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	since := s.clock.Now().Add(-evalPollWindow)
	for _, project := range projects {
		if err := ctx.Err(); err != nil {
			return err
		}
		moves, err := s.store.ListMoves(ctx, project, "") // every family's, newest first
		if err != nil {
			if errors.Is(err, store.ErrNotBuilt) {
				return err
			}
			s.log.Warn("move evals not polled: the moves were not read", "project", project, "err", err)
			continue
		}
		for _, m := range moves {
			if m.CreatedAt.Before(since) || !slices.ContainsFunc(m.Evals, func(e core.CompareResult) bool { return evalStatus(e) == "running" }) {
				continue
			}
			if err := s.evalPollMove(ctx, m); err != nil {
				if errors.Is(err, store.ErrNotBuilt) {
					return err
				}
				s.log.Warn("move evals not stored", "project", project, "family", m.Family, "move", m.ID, "err", err)
			}
		}
	}
	return nil
}

// evalPollMove reads each running compare of m, then writes those that ended on the move as it stands now and
// reports each that is done. The measure writes measured on the same rows, and UpdateMove writes every column it
// sets: so the move is read again right before the write, and only the compares still running on it change.
func (s *Service) evalPollMove(ctx context.Context, m core.Move) error {
	ended := map[string]core.CompareResult{} // by run: the compare as it ends
	for _, e := range m.Evals {
		if evalStatus(e) != "running" {
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, evalResultTimeout)
		res, err := s.Evaluator.Result(rctx, m.Project, e.ID)
		cancel()
		switch {
		case errors.Is(err, store.ErrNotBuilt):
			return err
		case errors.Is(err, core.ErrNotFound):
			e.Error = err.Error()
			ended[e.ID] = e
		case err != nil:
			s.log.Warn("move eval not read; next round", "project", m.Project, "family", m.Family, "move", m.ID, "run", e.ID, "err", err)
		case res.Done:
			ended[e.ID] = evalEnded(e, res)
		}
	}
	if len(ended) == 0 {
		return nil
	}

	moves, err := s.store.ListMoves(ctx, m.Project, m.Family)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(moves, func(mm core.Move) bool { return mm.ID == m.ID })
	if i < 0 {
		return core.Errorf(core.ErrNotFound, "move %d is not among the family's moves", m.ID)
	}
	cur := moves[i]
	cur.Evals = slices.Clone(cur.Evals)
	var done []core.CompareResult
	changed := false
	for j, e := range cur.Evals {
		next, ok := ended[e.ID]
		if !ok || evalStatus(e) != "running" {
			continue // another round wrote it since the read
		}
		cur.Evals[j], changed = next, true
		if next.Done {
			done = append(done, next)
		}
	}
	if !changed {
		return nil
	}
	if err := s.store.UpdateMove(ctx, cur); err != nil {
		return err
	}

	// Written: the reports go out even when the caller has gone.
	ctx = context.WithoutCancel(ctx)
	for _, r := range done {
		s.evalNotify(ctx, cur, r)
	}
	return nil
}

// evalEnded is the compare e once its run answered res, done: res, with e's run and operation, and e's cases and
// cap where res has none.
func evalEnded(e, res core.CompareResult) core.CompareResult {
	res.ID, res.Operation, res.Done = e.ID, e.Operation, true
	if res.Cases == 0 {
		res.Cases = e.Cases
	}
	if res.CapUSD == 0 {
		res.CapUSD = e.CapUSD
	}
	return res
}

// evalNotify sends the family.eval_reported notice of one compare of m that ended, with the family's subject.
func (s *Service) evalNotify(ctx context.Context, m core.Move, r core.CompareResult) {
	data, err := json.Marshal(evalReport{MoveID: m.ID, Family: m.Family, Operation: r.Operation, FromModel: m.FromModel,
		ToModel: m.ToModel, Run: r.ID, Result: r})
	if err == nil {
		_, err = s.Notify(ctx, core.Notice{Project: m.Project, Type: "family.eval_reported", Subject: "family:" + m.Family, Data: data})
	}
	switch {
	case errors.Is(err, store.ErrNotBuilt):
		s.log.Debug("family.eval_reported not stored: notices are not built yet", "project", m.Project, "family", m.Family, "move", m.ID)
	case err != nil:
		s.log.Warn("family.eval_reported not sent", "project", m.Project, "family", m.Family, "move", m.ID, "run", r.ID, "err", err)
	}
}
