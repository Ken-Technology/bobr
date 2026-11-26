// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The recorded candidates make no call, so the ledger has no candidate rows:
//
//   - recorded answers the case's recorded output (for a case built from a captured call, the call's
//     answer) with status ok, cost 0, no config hash, and gen_call_id the case's meta.call_id.
//   - recorded:<run>/<candidate> answers the output of that run's result for the same case, candidate
//     and repeat, through the reuser, so the result has status reused, reused_from the source's origin
//     and the source's gen_call_id. Its config hash is recordedHash, which no resolver hash equals: the
//     executor asks the reuser only for an item with a config hash, and a later run never takes it as
//     the output of a config.
//
// An item with nothing recorded (no recorded output; no source result, or one whose output expired) is
// recorded as skipped with error kind no_recorded when its run is planned.

func init() {
	RegisterGenerator(core.CandidateRecorded, recordedGenerator{})
	RegisterGenerator(core.CandidateRecordedRun, recordedGenerator{})
	RegisterStartCheck(recordedRuns)
	// The planner of runs (executor.go) is wrapped, so its recorded items with nothing recorded are
	// skipped. executor.go's init runs first: a package's files initialize in file name order.
	inner, ok := plannerFor(core.RunKindRun)
	if !ok {
		panic("eval: the recorded candidates need the planner of runs registered first")
	}
	planners[core.RunKindRun] = recordedSkips{inner: inner}
}

// errNoRecorded is the error kind of a recorded item with nothing recorded.
const errNoRecorded = "no_recorded"

// recordedHash is the config hash of a recorded:<run>/<candidate> item.
const recordedHash = "recorded"

type recordedGenerator struct{}

func (recordedGenerator) ConfigHash(_ context.Context, _ *Exec, it *Item) (string, error) {
	if it.Candidate.Kind == core.CandidateRecordedRun {
		return recordedHash, nil
	}
	return "", nil
}

// Generate answers the recorded output. A recorded:<run>/<candidate> item gets here only when its
// source lost its output after the run was planned: the executor asks the reuser for it first, in a
// fresh run too.
func (recordedGenerator) Generate(ctx context.Context, x *Exec, it *Item) (Generation, error) {
	if it.Candidate.Kind == core.CandidateRecorded {
		if it.Case.Recorded == nil {
			return Generation{ErrorKind: errNoRecorded}, nil
		}
		g := Generation{Output: it.Case.Recorded}
		if core.ValidID(it.Case.Meta.CallID) {
			g.GenCallID = it.Case.Meta.CallID
		}
		return g, nil
	}
	src, err := recordedSource(ctx, x, it)
	if err != nil {
		return Generation{}, err
	}
	if src == nil {
		return Generation{ErrorKind: errNoRecorded}, nil
	}
	return Generation{Output: src.Output, GenCallID: src.GenCallID}, nil
}

// recordedSource answers the source result of a recorded:<run>/<candidate> item with its output, or nil
// when the source run has no result for the item or its output is not kept.
func recordedSource(ctx context.Context, x *Exec, it *Item) (*core.EvalResult, error) {
	c := it.Candidate
	id := core.ResultID(c.RecordedRun, it.Case.ID, c.RecordedCandidate, it.Repeat)
	r, err := x.Svc.store.GetResult(ctx, x.Svc.keys, x.Run.Project, id)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if r.Output == nil {
		return nil, nil
	}
	return r, nil
}

// recordedRuns refuses a recorded:<run>/<candidate> candidate whose run is not a run of the project.
func recordedRuns(ctx context.Context, x *Exec, _ core.Principal) error {
	for _, c := range x.Run.Candidates {
		if c.Kind != core.CandidateRecordedRun {
			continue
		}
		if _, err := x.Svc.store.GetEvalRun(ctx, x.Run.Project, c.RecordedRun); err != nil {
			return missing(err, "candidate %s: run %s does not exist", c.Raw, c.RecordedRun)
		}
	}
	return nil
}

// recordedSkips plans with inner, then writes a skipped result, error kind no_recorded, for each
// recorded item with nothing recorded. The executor reads a run's results after planning it, so those
// items count as finished and nothing runs for them; on a resume the write finds them and adds nothing.
type recordedSkips struct{ inner Planner }

func (p recordedSkips) Plan(ctx context.Context, x *Exec) ([]*Item, error) {
	items, err := p.inner.Plan(ctx, x)
	if err != nil {
		return nil, err
	}
	run := x.Run
	var skipped []core.EvalResult
	for _, it := range items {
		switch it.Candidate.Kind {
		case core.CandidateRecorded:
			if it.Case.Recorded != nil {
				continue
			}
		case core.CandidateRecordedRun:
			src, err := recordedSource(ctx, x, it)
			if err != nil {
				return nil, err
			}
			if src != nil {
				continue
			}
		default:
			continue
		}
		r := core.EvalResult{ID: it.ResultID, RunID: run.ID, Project: run.Project, CaseID: it.Case.ID, CallID: it.CallID,
			Candidate: it.Candidate.Raw, Repeat: it.Repeat, Split: it.Split, Status: core.ResultSkipped, ErrorKind: errNoRecorded}
		if !it.Case.ValidFrom.IsZero() {
			t := it.Case.ValidFrom
			r.CaseValidFrom = &t
		}
		skipped = append(skipped, r)
	}
	if len(skipped) > 0 {
		if _, err := x.Svc.store.PutResults(ctx, x.Svc.keys, skipped); err != nil {
			return nil, err
		}
	}
	return items, nil
}
