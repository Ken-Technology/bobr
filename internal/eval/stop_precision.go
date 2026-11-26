// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The precision stop rule: a run started with --precision h (stop_precision above 0) ends done, with
// stop_reason precision, once every candidate has at least 20 scored items and a 95% interval whose
// half-width is at most h; the items not yet run are not run. It checks after every 10th finished item
// and reads what it needs from the store, so a restart loses nothing but the count, which starts again.
// The idea follows TensorZero's stopping.rs (Apache-2.0).

const (
	precisionEvery    = 10               // the rule checks after every this many finished items
	precisionMinItems = 20               // the scored items each candidate needs
	precisionReadWait = 30 * time.Second // bounds the read of a run's results
)

// precisionRuns holds a *precisionState by run id, for the runs this process executes.
var precisionRuns sync.Map

// precisionState is the rule's state for one run. Only the run's executor goroutine touches it.
type precisionState struct {
	seen    int  // the finished items seen in this process
	reached bool // the rule ended the run
}

func init() {
	RegisterStopRule(precisionRule)
	RegisterEndHook(precisionEnd)
}

// precisionRule counts a run's finished items and, at every 10th, ends the run when it is precise enough.
// A run without a stop precision is not touched.
func precisionRule(x *Exec, _ *Outcome) *Stop {
	run := x.Run
	if run.StopPrecision <= 0 {
		return nil
	}
	v, _ := precisionRuns.LoadOrStore(run.ID, &precisionState{})
	st := v.(*precisionState)
	st.seen++
	if st.seen%precisionEvery != 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), precisionReadWait)
	defer cancel()
	ok, err := x.Svc.precise(ctx, run)
	if err != nil {
		x.Svc.log.Warn("eval: the precision rule could not read the results of a run", "run", run.ID, "err", err)
		return nil
	}
	if !ok {
		return nil
	}
	st.reached = true
	// Status done: the executor ends the run as done and runs nothing more; precisionEnd names the reason.
	return &Stop{Status: core.RunDone, Reason: core.StopPrecision}
}

// precise reads the run's results and answers whether every candidate has at least 20 scored items and
// an interval (as the summary computes it) of half-width at most the run's stop precision.
func (s *Service) precise(ctx context.Context, run *core.EvalRun) (bool, error) {
	results, _, err := s.store.ListResults(ctx, run.Project, core.EvalResultFilter{RunID: run.ID})
	if err != nil {
		return false, err
	}
	tables := map[string]caseTable{}
	scored := map[string]int{}
	for _, r := range results {
		if r.State != core.StateScored || r.Score == nil {
			continue
		}
		if tables[r.Candidate] == nil {
			tables[r.Candidate] = caseTable{}
		}
		tables[r.Candidate].add(r, *r.Score)
		scored[r.Candidate]++
	}
	seed := runSeed(run.ID)
	for _, c := range run.Candidates {
		if scored[c.Raw] < precisionMinItems {
			return false, nil
		}
		lo, hi, ok := candidateInterval(tables[c.Raw].caseScores(), seed)
		if !ok || (hi-lo)/2 > run.StopPrecision {
			return false, nil
		}
	}
	return len(run.Candidates) > 0, nil
}

// precisionEnd forgets an ended run's state, and gives a run the rule ended its stop reason.
func precisionEnd(_ context.Context, x *Exec) error {
	v, ok := precisionRuns.LoadAndDelete(x.Run.ID)
	if ok && v.(*precisionState).reached && x.Run.Status == core.RunDone {
		x.Run.StopReason = core.StopPrecision
	}
	return nil
}
