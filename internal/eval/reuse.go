// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Reuse: a repeated run pays nothing for what an earlier run already paid for. Before an item is
// generated, the executor asks the reuser for an earlier output of the same case version, config hash
// and repeat; before a judge call, the judge scorer asks it for an earlier verdict on the same output.
// A fresh run reuses no output and no verdict. A rescore run scores its parent's kept outputs again:
// its items take their outputs from the parent through the recorded_run path (gen_recorded.go), so
// nothing is generated, in a fresh rescore too.
//
// The config hash of a gateway candidate is gatewayGenerator.ConfigHash (gen_gateway.go): the resolver's
// ConfigHash on the exact input the item's call would use, computed before the call, so this file does
// not compute it again.

func init() {
	SetReuser(storeReuser{})
	RegisterPlanner(core.RunKindRescore, rescorePlanner{})
	RegisterStartCheck(rescoreParent)
}

// storeReuser finds earlier outputs and verdicts in the store.
type storeReuser struct{}

// Output answers the earlier result an item takes its output from, with its ID set to the output's
// origin (the result that generated it), which the executor records as reused_from: so reused_from
// always names the origin, and a reader follows it once. A recorded_run item takes its source result,
// in a fresh run too: that output is the candidate, not a reuse. A gateway item takes the newest
// reusable result of its key. nil means none; a fresh run gets none.
func (storeReuser) Output(ctx context.Context, x *Exec, it *Item, configHash string) (*core.EvalResult, error) {
	var prev *core.EvalResult
	switch it.Candidate.Kind {
	case core.CandidateRecordedRun:
		src, err := recordedSource(ctx, x, it)
		if err != nil || src == nil {
			return nil, err
		}
		prev = src
	case core.CandidateFile, core.CandidateRunner, core.CandidateRecorded:
		return nil, nil // no gateway input: no output reuse
	default:
		if x.Run.Fresh || configHash == "" {
			return nil, nil
		}
		key := core.ReuseKey{CaseID: it.Case.ID, CaseValidFrom: it.Case.ValidFrom, ConfigHash: configHash, Repeat: it.Repeat}
		found, err := x.Svc.store.FindReusable(ctx, x.Svc.keys, x.Run.Project, key)
		switch {
		case errors.Is(err, core.ErrNotFound):
			return nil, nil
		case err != nil && ctx.Err() != nil:
			return nil, err
		case err != nil:
			// An earlier output that does not open (the error names its result) is not reused: the
			// item is generated again rather than failing this run and every later one of the config.
			x.Svc.log.Warn("eval: an earlier output could not be reused", "run", x.Run.ID, "case", it.Case.ID, "err", err)
			return nil, nil
		}
		prev = found
	}
	origin := *prev
	origin.ID = cmp.Or(prev.ReusedFrom, prev.ID)
	return &origin, nil
}

// Verdict answers copies of the scores the key's judge gave the same output on the newest matching
// result, grader errors included, so a reused run makes no judge call; nil means none, and a fresh run
// gets none. A copy keeps the judge versions, choices, values, states and reasons, and drops what ties
// it to its result, which the new result's write sets again.
func (storeReuser) Verdict(ctx context.Context, x *Exec, key core.VerdictKey) ([]core.Score, error) {
	if x.Run.Fresh {
		return nil, nil
	}
	found, err := x.Svc.store.FindVerdict(ctx, x.Svc.keys, x.Run.Project, key)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	out := make([]core.Score, len(found))
	for i, sc := range found {
		sc.ID, sc.ResultID, sc.RunID, sc.CallID, sc.ExternalID, sc.CreatedAt = "", "", "", "", "", time.Time{}
		sc.Codes = slices.Clone(sc.Codes)
		if sc.Value != nil {
			v := *sc.Value
			sc.Value = &v
		}
		out[i] = sc
	}
	return out, nil
}

// rescoreParent checks a rescore run's parent, a run of kind run or rescore of the project that still
// keeps an output, and gives the run the parent's dataset as of the parent's dataset time: Start pinned
// it at now. It keeps the parent on x, so describeCandidates records what the parent ran.
func rescoreParent(ctx context.Context, x *Exec, _ core.Principal) error {
	run := x.Run
	if run.Kind != core.RunKindRescore {
		return nil
	}
	if run.ParentRun == "" {
		return core.Errorf(core.ErrInvalid, "a rescore run needs a parent run")
	}
	parent, err := x.Svc.store.GetEvalRun(ctx, run.Project, run.ParentRun)
	if err != nil {
		return missing(err, "run %s does not exist", run.ParentRun)
	}
	if parent.Kind != core.RunKindRun && parent.Kind != core.RunKindRescore {
		return core.Errorf(core.ErrInvalid, "only runs of kind run or rescore can be re-scored")
	}
	kept, err := keepsOutput(ctx, x.Svc, parent)
	if err != nil {
		return err
	}
	if !kept {
		return core.Errorf(core.ErrInvalid, "run %s has no kept outputs to re-score", parent.ID)
	}
	run.Dataset, run.DatasetAsOf = parent.Dataset, parent.DatasetAsOf
	x.parent = parent
	return nil
}

// keepsOutput reports whether a run has a result that still holds an output. Only a result whose
// output has not expired is opened.
func keepsOutput(ctx context.Context, s *Service, run *core.EvalRun) (bool, error) {
	results, _, err := s.store.ListResults(ctx, run.Project, core.EvalResultFilter{RunID: run.ID})
	if err != nil {
		return false, err
	}
	now := s.clock.Now()
	for _, r := range results {
		if !mayKeep(&r, now) {
			continue
		}
		full, err := s.store.GetResult(ctx, s.keys, run.Project, r.ID)
		if err != nil {
			return false, err
		}
		if full.Output != nil {
			return true, nil
		}
	}
	return false, nil
}

// rescorePlanner plans a rescore run: the parent's items (its dataset as of its dataset time, split,
// sample, candidates and repeats, which the rescore copied) whose parent result still holds an output.
// Each item takes that output as candidate recorded:<parent>/<candidate>, keeping the candidate's name.
type rescorePlanner struct{}

func (rescorePlanner) Plan(ctx context.Context, x *Exec) ([]*Item, error) {
	run := x.Run
	items, err := datasetPlanner{}.Plan(ctx, x)
	if err != nil {
		return nil, err
	}
	// The parent's results without their outputs, so an item whose output is gone or expired is
	// dropped without opening anything.
	listed, _, err := x.Svc.store.ListResults(ctx, run.Project, core.EvalResultFilter{RunID: run.ParentRun})
	if err != nil {
		return nil, err
	}
	parent := make(map[string]*core.EvalResult, len(listed))
	for i := range listed {
		parent[listed[i].ID] = &listed[i]
	}
	now := x.Svc.clock.Now()
	kept := items[:0]
	for _, it := range items {
		it.Candidate = core.Candidate{Kind: core.CandidateRecordedRun, Raw: it.Candidate.Raw,
			RecordedRun: run.ParentRun, RecordedCandidate: it.Candidate.Raw}
		if r := parent[core.ResultID(run.ParentRun, it.Case.ID, it.Candidate.Raw, it.Repeat)]; !mayKeep(r, now) {
			continue
		}
		src, err := recordedSource(ctx, x, it)
		if err != nil {
			return nil, err
		}
		if src != nil {
			kept = append(kept, it)
		}
	}
	return kept, nil
}

// mayKeep reports whether a listed result may still hold an output, which only opening it tells:
// status ok or reused, and output_expires_at not passed.
func mayKeep(r *core.EvalResult, now time.Time) bool {
	return r != nil && (r.Status == core.ResultOK || r.Status == core.ResultReused) &&
		(r.OutputExpiresAt == nil || r.OutputExpiresAt.After(now))
}
