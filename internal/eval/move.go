// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// The move evaluator: after the catalog moves a model family, it compares the old and the new model on
// the operation's default suite. It reports and never blocks, whatever the operation's eval_gate. The
// catalog checks its own monthly cap for these runs before it calls Compare.

var _ core.MoveEvaluator = (*Service)(nil)

// HasTestSet reports whether the operation has a suite with default: true.
func (s *Service) HasTestSet(ctx context.Context, project, operation string) (bool, error) {
	_, _, err := s.defaultSuite(ctx, project, operation)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Compare starts a run of the operation's default suite as the server's own run (the key evals, role
// change): baseline model:<From> and candidate model:<To>, both applied to the stable variant's settings,
// on the suite's gate split, sample and seed. Its cap is the smallest of tests.run_cap_usd, the suite's
// cap_usd and req.MaxCapUSD, the last two counted when above 0.
func (s *Service) Compare(ctx context.Context, req core.CompareRequest) (core.CompareResult, error) {
	name, suite, err := s.defaultSuite(ctx, req.Project, req.Operation)
	if err != nil {
		return core.CompareResult{}, err
	}
	tests, err := s.TestSettings(ctx, req.Project)
	if err != nil {
		return core.CompareResult{}, err
	}
	capUSD := tests.RunCapOrDefault()
	for _, c := range []float64{suite.CapUSD, req.MaxCapUSD} {
		if c > 0 {
			capUSD = min(capUSD, c)
		}
	}
	g := suite.Gate
	split := cmp.Or(g.Split, core.SplitHoldout)
	// Read before the start: a run started and then not answered would spend with no id to read it by.
	cases, err := s.caseCount(ctx, req.Project, suite.Dataset, split, g.Sample)
	if err != nil {
		return core.CompareResult{}, err
	}
	p := core.Principal{Project: req.Project, Name: "evals", Kind: "key", Role: core.RoleChange}
	run, err := s.Start(ctx, p, core.StartRun{Suite: name, Baseline: "model:" + req.From, Candidates: []string{"model:" + req.To},
		Split: split, Sample: g.Sample, Seed: g.Seed, CapUSD: capUSD})
	if err != nil {
		return core.CompareResult{}, err
	}
	return core.CompareResult{ID: run.ID, Operation: req.Operation, Cases: cases, CapUSD: run.CapUSD,
		From: core.CompareSide{Model: req.From}, To: core.CompareSide{Model: req.To}}, nil
}

// Result reads a comparison's run. While it runs or is paused, Done is false. Once it has ended, each side
// has the score the gate read (the code score when the judges do not count) with its interval, its cost
// per generated call and its p50 latency; Gate is the gate's answer. Error is the stop reason of a run that
// stopped, and "the run failed" for one that failed: a failure's own text can name a held-out case.
func (s *Service) Result(ctx context.Context, project, id string) (core.CompareResult, error) {
	run, err := s.store.GetEvalRun(ctx, project, id)
	if err != nil {
		return core.CompareResult{}, err
	}
	res := core.CompareResult{ID: run.ID, CapUSD: run.CapUSD, SpendUSD: run.SpentUSD}
	if run.Specs.Suite != nil {
		res.Operation = run.Specs.Suite.Operation
	}
	if res.Cases, err = s.caseCount(ctx, project, run.Dataset, run.Split, run.SampleN); errors.Is(err, core.ErrNotFound) {
		res.Cases = 0 // the dataset is gone; the run keeps its results
	} else if err != nil {
		return core.CompareResult{}, err
	}
	var from, to core.Candidate
	if len(run.Candidates) > 0 {
		base := cmp.Or(run.Baseline, run.Candidates[0].Raw)
		for _, c := range run.Candidates {
			switch {
			case c.Raw == base:
				from = c
			case to.Raw == "":
				to = c
			}
		}
	}
	res.From.Model, res.To.Model = compareModel(from), compareModel(to)
	if run.Status == core.RunRunning || run.Status == core.RunPaused {
		return res, nil
	}

	res.Done = true
	switch run.Status {
	case core.RunStopped:
		res.Error = run.StopReason
	case core.RunFailed:
		res.Error = "the run failed"
	}
	count, _, err := evalgate.JudgesCount(ctx, s.store, run)
	if err != nil {
		return core.CompareResult{}, err
	}
	if run.Summary != nil {
		for _, cs := range run.Summary.Candidates {
			side := &res.To
			switch cs.Candidate {
			case from.Raw:
				side = &res.From
			case to.Raw:
			default:
				continue
			}
			score, low, high := cs.Score, cs.Low, cs.High
			if !count {
				score, low, high = cs.CodeScore, cs.CodeLow, cs.CodeHigh
			}
			side.Score, side.ScoreLow, side.ScoreHigh = deref(score), deref(low), deref(high)
			side.CostPerCallUSD, side.P50LatencyMS = cs.GenCostPerItemUSD, cs.LatencyP50MS
		}
	}
	d, err := evalgate.Decide(ctx, s.store, run)
	if err != nil {
		return core.CompareResult{}, err
	}
	res.Gate = d.Answer
	return res, nil
}

// defaultSuite answers the operation's suite with default: true, the first by name when there are several;
// an error wrapping core.ErrNotFound when it has none.
func (s *Service) defaultSuite(ctx context.Context, project, operation string) (string, *core.SuiteSpec, error) {
	objs, err := s.store.ListObjects(ctx, project, core.KindSuite)
	if err != nil {
		return "", nil, err
	}
	slices.SortFunc(objs, func(a, b core.Object) int { return cmp.Compare(a.Name, b.Name) })
	for _, o := range objs {
		var spec core.SuiteSpec
		if o.Deleted || json.Unmarshal(o.Spec, &spec) != nil {
			continue
		}
		if spec.Default && spec.Operation == operation {
			return o.Name, &spec, nil
		}
	}
	return "", nil, core.Errorf(core.ErrNotFound, "operation %s has no default suite", operation)
}

// caseCount answers how many cases a run of the dataset scores: the split's count, or sample when it is
// above 0 and smaller.
func (s *Service) caseCount(ctx context.Context, project, dataset, split string, sample int) (int, error) {
	ds, err := s.store.GetDataset(ctx, project, dataset)
	if err != nil {
		return 0, err
	}
	n := ds.Cases
	switch split {
	case core.SplitDev:
		n = ds.Dev
	case core.SplitHoldout:
		n = ds.Holdout
	}
	if sample > 0 && sample < n {
		n = sample
	}
	return n, nil
}

// compareModel answers the model a comparison's candidate runs: a model: candidate's model, else its string.
func compareModel(c core.Candidate) string {
	if c.Override != nil && c.Override.Model != "" {
		return c.Override.Model
	}
	return c.Raw
}

// deref answers *v, or 0 for nil.
func deref(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}
