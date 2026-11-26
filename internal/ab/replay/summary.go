// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package replay reads and starts the replays of an experiment's phase.
package replay

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// RunMissing is the status a replay's summary shows when its run no longer exists.
const RunMissing = "missing"

// runSummary is what a replay's Summary holds: the run's status, and for a done run the paired diff of each
// treatment arm against the control, as the run stored it.
type runSummary struct {
	Status string        `json:"status"`
	Diffs  []variantDiff `json:"diffs,omitempty"`
}

// variantDiff is one treatment arm's paired diff against the control: the diff over the cases both scored, its
// 95% interval as the run stored it, and how many cases both scored.
type variantDiff struct {
	Variant string   `json:"variant"`
	Diff    *float64 `json:"diff"`
	Low     *float64 `json:"low"`
	High    *float64 `json:"high"`
	N       int      `json:"n"`
}

// Latest is the newest replay of a phase with its run's status, and for a done run its paired diffs and the gate's
// answer; nil when the phase has none. Changed lists the arms whose settings changed between the phase and the
// replay's start. Any error but a missing replay or run is returned.
func Latest(ctx context.Context, st core.Store, project, experiment string, phase int) (*core.ReplaySummary, error) {
	r, err := st.LatestReplay(ctx, project, experiment, phase)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	case r == nil:
		return nil, nil
	}

	sum := runSummary{Status: RunMissing}
	run, err := st.GetEvalRun(ctx, project, r.RunID)
	switch {
	case errors.Is(err, core.ErrNotFound):
	case err != nil:
		return nil, err
	case run.Status != core.RunDone:
		sum.Status = run.Status
	default:
		sum.Status = run.Status
		if sum.Diffs, err = diffsOf(ctx, st, run); err != nil {
			return nil, err
		}
		gate, err := evalgate.Decide(ctx, st, run)
		if err != nil {
			return nil, err
		}
		if r.Gate, err = json.Marshal(gate); err != nil {
			return nil, err
		}
	}
	if r.Summary, err = json.Marshal(sum); err != nil {
		return nil, err
	}

	if r.Changed, err = changedSince(ctx, st, project, experiment, phase, r.StartedAt); err != nil {
		return nil, err
	}
	return r, nil
}

// diffsOf answers the paired diff of each treatment candidate (a variant other than the baseline) against the run's
// baseline, in the run's candidate order, from the run's stored summary: the diffs the gate reads, which are the
// code score's when the judges do not count and the suite has a code scorer. A candidate with no diff of that pair
// shows no diff on 0 cases.
func diffsOf(ctx context.Context, st core.Store, run *core.EvalRun) ([]variantDiff, error) {
	var stored []core.PairedDiff
	if run.Summary != nil {
		stored = run.Summary.Diffs
		count, _, err := evalgate.JudgesCount(ctx, st, run)
		if err != nil {
			return nil, err
		}
		if !count && run.Specs.Suite != nil && hasCodeScorer(*run.Specs.Suite) {
			stored = run.Summary.CodeDiffs
		}
	}
	out := []variantDiff{}
	for _, c := range run.Candidates {
		if c.Kind != core.CandidateVariant || c.Raw == run.Baseline {
			continue
		}
		d := variantDiff{Variant: c.Variant}
		for _, p := range stored {
			if p.Candidate == c.Raw && p.Baseline == run.Baseline {
				d.Diff, d.Low, d.High, d.N = p.Diff, p.Low, p.High, p.N
				break
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// hasCodeScorer reports whether a suite has a scorer whose score is a code score: any but judge and pairwise.
func hasCodeScorer(suite core.SuiteSpec) bool {
	for _, sc := range suite.Scorers {
		if sc.Type != core.ScorerJudge && sc.Type != core.ScorerPairwise {
			return true
		}
	}
	return false
}

// changedSince lists the arms of the experiment's phase whose settings changed between the phase and at, as
// changedArms decides. An experiment or a phase that no longer exists answers none.
func changedSince(ctx context.Context, st core.Store, project, experiment string, n int, at time.Time) ([]string, error) {
	spec, err := readExperiment(ctx, st, project, experiment)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	phases, err := phase.New(st).Phases(ctx, project, experiment, spec)
	if err != nil {
		return nil, err
	}
	if n < 1 || n > len(phases) {
		return nil, nil
	}
	ph := phases[n-1]
	return changedArms(ctx, st, project, spec.Operation, ph, armsOf(spec.Control, ph), at)
}
