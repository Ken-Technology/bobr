// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
	"github.com/Ken-Technology/bobr/internal/prompts"
)

// The promotion check: a protected label of a prompt that a suite names in promotes moves to a new version only
// when that suite's gate passed on the new version. The eval_gate of the operations that use the prompt decides
// what a failure does. The prompt guard runs it (wire.go); its messages hold names, versions and run ids only.

const (
	promotionCheck = "eval_gate"
	promotionRuns  = 200 // the newest server runs of one suite and one kind read
	promotionPages = 20  // pages of a run's ledger rows read; a call past them is read alone
)

// promotionKinds are the kinds of run that can count: an online or backfill run's only candidate is recorded, its
// baseline, so it never ran on a version. The check reads each kind on its own, so the online and backfill runs of
// the same suite never fill the window.
var promotionKinds = []string{core.RunKindRun, core.RunKindRescore}

// finishedRun reports whether status is one a run ends with.
func finishedRun(status string) bool {
	return status == core.RunDone || status == core.RunStopped || status == core.RunFailed
}

// PromotionCheck is the prompt guard's check for suites that name a prompt in promotes: unless the eval
// gate is off, a move of a protected label of prompt P to version V passes only when at least one suite
// names P and, for every such suite, the newest finished server-executed run of the suite on V, of kind run or
// rescore, got pass from the gate. Client-executed runs never count. st is the store under the prompt guard.
func PromotionCheck(st core.Store) prompts.Check {
	return func(ctx context.Context, in prompts.MoveInput) core.CheckResult {
		res := core.CheckResult{Name: promotionCheck}
		snap, err := st.LoadSnapshot(ctx, in.Project)
		if err != nil {
			res.Message = "cannot read the eval gate setting: " + err.Error()
			return res
		}
		// The strictest gate of the operations that use the prompt; with none, the project defaults'.
		gates := []string{core.EvalGateOf(snap, "")}
		if len(in.Operations) > 0 {
			gates = gates[:0]
			for _, op := range in.Operations {
				gates = append(gates, core.EvalGateOf(snap, op))
			}
		}
		switch core.EvalGateStrictest(gates...) {
		case core.EvalGateOff:
			res.OK, res.Message = true, "the eval gate is off for "+in.Name
			return res
		case core.EvalGateAdvisory:
			res.Advisory = true
		}
		p := &promotion{st: st, in: in, calls: map[string]*core.CallRow{}, read: map[string]bool{}}
		res.OK, res.Message = p.check(ctx)
		return res
	}
}

// promotion is one run of the check: the move, and the ledger rows read so far.
type promotion struct {
	st    core.Store
	in    prompts.MoveInput
	calls map[string]*core.CallRow // by call id; nil: the call has no row
	read  map[string]bool          // the runs whose ledger rows are in calls
}

// check answers whether every suite that names the prompt passed on the new version, with the message: each
// suite's in suite name order, only the failing ones' when any fails.
func (p *promotion) check(ctx context.Context) (bool, string) {
	suites, err := p.suites(ctx)
	if err != nil {
		return false, "cannot read the suites: " + err.Error()
	}
	if len(suites) == 0 {
		return false, fmt.Sprintf("no suite covers %s: add %s to a suite's promotes, or an admin moves the label with --force --note \"<why>\"",
			p.in.Name, p.in.Name)
	}
	var passed, failed []string
	for _, s := range suites {
		if ok, msg := p.suite(ctx, s); ok {
			passed = append(passed, msg)
		} else {
			failed = append(failed, msg)
		}
	}
	if len(failed) > 0 {
		return false, strings.Join(failed, "; ")
	}
	return true, strings.Join(passed, "; ")
}

// suites answers the names of the project's live suites whose promotes holds the prompt, sorted. A suite that
// does not decode is an error: it may name the prompt.
func (p *promotion) suites(ctx context.Context) ([]string, error) {
	objs, err := p.st.ListObjects(ctx, p.in.Project, core.KindSuite)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, o := range objs {
		if o.Deleted {
			continue
		}
		v, err := core.DecodeSpec(core.KindSuite, o.Spec)
		if err != nil {
			return nil, fmt.Errorf("suite %s does not decode", o.Name)
		}
		if s, ok := v.(*core.SuiteSpec); ok && slices.Contains(s.Promotes, p.in.Name) {
			out = append(out, o.Name)
		}
	}
	slices.Sort(out)
	return out, nil
}

// suite answers whether suite passed on the new version, with its message.
func (p *promotion) suite(ctx context.Context, suite string) (bool, string) {
	run, cand, err := p.counting(ctx, suite)
	if err != nil {
		return false, fmt.Sprintf("suite %s: cannot read its runs: %s", suite, err)
	}
	if run == nil {
		return false, fmt.Sprintf("suite %s has no finished server run on %s v%d", suite, p.in.Name, p.in.To)
	}
	// As gateRun answers it: evalgate reads the judge statuses with LatestCalibration and decides.
	d, err := evalgate.DecideCandidate(ctx, p.st, run, cand)
	if err != nil {
		return false, fmt.Sprintf("suite %s: cannot read its runs: %s", suite, err)
	}
	if d.Answer == core.GatePass {
		return true, fmt.Sprintf("suite %s passed on run %s", suite, run.ID)
	}
	return false, fmt.Sprintf("suite %s: the gate answered %s on run %s: %s", suite, d.Answer, run.ID, strings.Join(d.Reasons, "; "))
}

// counting answers the run of suite that counts, with its candidate on the new version: the newest, among the
// suite's newest promotionRuns server runs of each of promotionKinds, that has finished and has a candidate besides
// its baseline that ran on the new version (the first such in the run's order). A run still going is passed over.
// nil: no run counts.
func (p *promotion) counting(ctx context.Context, suite string) (*core.EvalRun, string, error) {
	var runs []core.EvalRun
	for _, kind := range promotionKinds {
		page, _, err := p.st.ListEvalRuns(ctx, p.in.Project,
			core.RunFilter{Suite: suite, Kind: kind, Executor: core.ExecutorServer, Limit: promotionRuns})
		if err != nil {
			return nil, "", err
		}
		runs = append(runs, page...)
	}
	// Newest first across the kinds, in the store's order.
	slices.SortStableFunc(runs, func(a, b core.EvalRun) int {
		switch {
		case newer(&a, &b):
			return -1
		case newer(&b, &a):
			return 1
		}
		return 0
	})
	for i := range runs {
		run := &runs[i]
		if !slices.Contains(promotionKinds, run.Kind) || run.Executor != core.ExecutorServer || !finishedRun(run.Status) ||
			len(run.Candidates) == 0 {
			continue
		}
		base := cmp.Or(run.Baseline, run.Candidates[0].Raw) // the baseline evalgate compares against
		for _, c := range run.Candidates {
			if c.Raw == base {
				continue
			}
			on, err := p.onVersion(ctx, run, c.Raw)
			if err != nil {
				return nil, "", err
			}
			if on {
				return run, c.Raw, nil
			}
		}
	}
	return nil, "", nil
}

// onVersion reports whether candidate of run ran on the new version: at least one of its results has a generation
// call, and the ledger row of every such call carries the prompt at the new version. A result with no generation
// call is left out. A reused result is proven by its own gen_call_id, which the executor copies from its origin;
// one with none is not proven, so the candidate does not count: following reused_from needs GetResult, which opens
// the result's sealed output and so needs the eval keys, which the check does not hold.
func (p *promotion) onVersion(ctx context.Context, run *core.EvalRun, candidate string) (bool, error) {
	// No limit: proving every result needs all of them. The run's size bounds them, and no output is read.
	results, _, err := p.st.ListResults(ctx, p.in.Project, core.EvalResultFilter{RunID: run.ID, Candidate: candidate})
	if err != nil {
		return false, err
	}
	generated := false
	for _, r := range results {
		switch {
		case r.GenCallID == "" && r.ReusedFrom != "":
			return false, nil
		case r.GenCallID == "":
			continue
		}
		// The first call is read alone, so a run on another version is passed over without paging its ledger.
		var row *core.CallRow
		if generated {
			row, err = p.call(ctx, run.ID, r.GenCallID)
		} else {
			row, err = p.one(ctx, r.GenCallID)
		}
		if err != nil {
			return false, err
		}
		if row == nil || row.PromptName != p.in.Name || row.PromptVersion != p.in.To {
			return false, nil
		}
		generated = true
	}
	return generated, nil
}

// call answers the ledger row of call id, a generation call of run: from the run's rows, read once, else read
// alone (a reused result's call belongs to an earlier run). nil: the call has no row.
func (p *promotion) call(ctx context.Context, runID, id string) (*core.CallRow, error) {
	if !p.read[runID] {
		p.read[runID] = true
		f := core.CallFilter{Run: runID, Limit: 500}
		for range promotionPages {
			rows, next, err := p.st.ListCalls(ctx, p.in.Project, f)
			if err != nil {
				return nil, err
			}
			for i := range rows {
				if _, ok := p.calls[rows[i].CallID]; !ok {
					p.calls[rows[i].CallID] = &rows[i]
				}
			}
			if next == "" || len(rows) == 0 {
				break
			}
			f.Cursor = next
		}
	}
	return p.one(ctx, id)
}

// one answers the ledger row of call id from the rows read so far, else reads it alone: a call's first attempt has
// the call id as its row id, and every attempt carries the same prompt. nil: the call has no row.
func (p *promotion) one(ctx context.Context, id string) (*core.CallRow, error) {
	if row, ok := p.calls[id]; ok {
		return row, nil
	}
	row, err := p.st.GetCall(ctx, p.in.Project, id)
	switch {
	case errors.Is(err, core.ErrNotFound):
		row = nil
	case err != nil:
		return nil, err
	}
	p.calls[id] = row
	return row, nil
}
