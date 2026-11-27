// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// The quality floor: whether a budget's cheaper model may serve an operation. The budgets workstream's
// budget.floor job asks it once a minute and caches the answers, so the check keeps no cache of its own. It
// reads runs that exist and starts none. Its errors name suites and runs only.

// floorRuns is the most runs of one suite and one kind the check reads, newest first.
const floorRuns = 200

// floorKinds are the kinds of run that count. The check reads each kind on its own, so the online and
// backfill runs of the same suite never fill the window.
var floorKinds = []string{core.RunKindRun, core.RunKindRescore}

// The gate's defaults, as core.GateSpec documents them and evalgate fills them in: min_n 0 means 20, and
// max_grader_errors and max_errors unset mean 0.1.
const (
	floorMinN            = 20
	floorMaxGraderErrors = 0.1
	floorMaxErrors       = 0.1
)

// QualityFloor answers the budgets workstream's question: may model serve operation's calls after a
// budget switch? An operation with no suite whose floor is above 0 has no floor and always clears.
// Otherwise every such suite's newest finished server run of model:<model> on the gate's split must
// show the score that counts with a lower bound at or above the floor.
func QualityFloor(st core.Store) core.QualityFloor { return floor{st: st} }

// floor is the check. It holds only the store.
type floor struct{ st core.Store }

var _ core.QualityFloor = floor{}

// Clears answers true when no live suite of the project on operation has a floor above 0, or when model
// clears the floor of every such suite; false as soon as one does not. A read that fails, or a suite that
// does not decode and may set a floor on operation, answers false with an error; a context that ends
// answers false with ctx.Err().
func (f floor) Clears(ctx context.Context, project, operation, model string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	objs, err := f.st.ListObjects(ctx, project, core.KindSuite)
	if err != nil {
		return false, ended(ctx, fmt.Errorf("the suites: %w", err))
	}
	for _, o := range objs {
		if o.Deleted {
			continue
		}
		v, err := core.DecodeSpec(core.KindSuite, o.Spec)
		if err != nil {
			// A suite that is plainly on another operation, or sets no floor, is left out. Any other may
			// set a floor on the operation: not cleared.
			var raw struct {
				Operation string  `json:"operation"`
				Floor     float64 `json:"floor"`
			}
			if json.Unmarshal(o.Spec, &raw) == nil && (raw.Operation != operation || raw.Floor <= 0) {
				continue
			}
			return false, fmt.Errorf("suite %s does not decode", o.Name)
		}
		s, ok := v.(*core.SuiteSpec)
		if !ok || s.Operation != operation || s.Floor <= 0 {
			continue
		}
		if cleared, err := f.clears(ctx, project, o.Name, s, model); !cleared || err != nil {
			return false, err
		}
	}
	return true, nil
}

// clears reports whether model clears the floor of suite name. The run that counts is the newest server
// run of the suite that is done, of kind run or rescore, on the gate's split, with a candidate written
// exactly model:<model>, among the suite's newest floorRuns done server runs of each of those kinds; with
// none, the suite is not cleared.
func (f floor) clears(ctx context.Context, project, name string, s *core.SuiteSpec, model string) (bool, error) {
	split, cand := cmp.Or(s.Gate.Split, core.SplitHoldout), "model:"+model
	var newest *core.EvalRun
	for _, kind := range floorKinds {
		runs, _, err := f.st.ListEvalRuns(ctx, project,
			core.RunFilter{Suite: name, Kind: kind, Status: core.RunDone, Executor: core.ExecutorServer, Limit: floorRuns})
		if err != nil {
			return false, ended(ctx, fmt.Errorf("suite %s: the runs: %w", name, err))
		}
		i := slices.IndexFunc(runs, func(r core.EvalRun) bool {
			return r.Kind == kind && r.Executor == core.ExecutorServer && r.Status == core.RunDone && r.Split == split &&
				slices.ContainsFunc(r.Candidates, func(c core.Candidate) bool { return c.Raw == cand })
		})
		if i >= 0 && (newest == nil || newer(&runs[i], newest)) {
			newest = &runs[i]
		}
	}
	if newest == nil {
		return false, nil
	}
	count, _, err := evalgate.JudgesCount(ctx, f.st, newest)
	if err != nil {
		return false, ended(ctx, fmt.Errorf("suite %s: run %s: the judges: %w", name, newest.ID, err))
	}
	return clearsFloor(s, newest, cand, count), nil
}

// newer reports whether run a is newer than run b, in the store's order: created_at, then id.
func newer(a, b *core.EvalRun) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ID > b.ID
}

// clearsFloor reports whether cand's numbers in run's summary clear the floor of suite s, on the full
// score when the judges count and on the code score when they do not: the lower bound is set and at or
// above the floor; the cases scored (the items scored over the run's repeats) are at least the gate's
// min_n; the generation errors over N are at most its max_errors; and, when the judges count, the grader
// errors over N are at most its max_grader_errors. N 0 does not clear.
func clearsFloor(s *core.SuiteSpec, run *core.EvalRun, cand string, count bool) bool {
	sum := run.Summary
	if sum == nil {
		return false
	}
	i := slices.IndexFunc(sum.Candidates, func(c core.CandidateSummary) bool { return c.Candidate == cand })
	if i < 0 || sum.Candidates[i].N == 0 {
		return false
	}
	cs := &sum.Candidates[i]
	low, scored := cs.Low, cs.Scored
	if !count {
		low, scored = cs.CodeLow, cs.CodeScored
	}
	minN, maxGraderErrors, maxErrors := s.Gate.MinN, floorMaxGraderErrors, floorMaxErrors
	if minN <= 0 {
		minN = floorMinN
	}
	if s.Gate.MaxGraderErrors != nil {
		maxGraderErrors = *s.Gate.MaxGraderErrors
	}
	if s.Gate.MaxErrors != nil {
		maxErrors = *s.Gate.MaxErrors
	}
	n := float64(cs.N)
	if count && float64(cs.GraderErrors)/n > maxGraderErrors {
		return false
	}
	return low != nil && *low >= s.Floor && scored/max(run.Repeats, 1) >= minN && float64(cs.Errors)/n <= maxErrors
}

// ended answers ctx.Err() when the context has ended, else err: a read the context cut short answers as
// the context ending.
func ended(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	return err
}
