// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// JudgeOverview answers what a judge's page leads with: whether its scores count and why, what it judges, the
// suites that use it, and its calibration answer for the numbers. A missing judge wraps core.ErrNotFound.
func (s *Service) JudgeOverview(ctx context.Context, p core.Principal, judge string) (*api.JudgeOverview, error) {
	ans, err := s.CalibrationAnswer(ctx, p, judge)
	if err != nil {
		return nil, err
	}
	obj, err := s.store.GetObject(ctx, p.Project, core.KindJudge, judge)
	if err != nil {
		return nil, err
	}
	var spec core.JudgeSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return nil, fmt.Errorf("judge %s: its spec does not decode: %w", judge, err)
	}
	rubric, rubricVersion, err := s.labelRubric(ctx, p.Project, spec.Rubric)
	if err != nil {
		return nil, err
	}
	labelsNow := 0
	switch d, err := s.store.GetDataset(ctx, p.Project, core.LabelsDataset(spec.Rubric)); {
	case errors.Is(err, core.ErrNotFound):
	case err != nil:
		return nil, err
	default:
		labelsNow = d.Cases
	}
	usedBy, err := s.judgeUsedBy(ctx, p.Project, judge)
	if err != nil {
		return nil, err
	}
	criteria := rubric.Criteria
	if criteria == nil {
		criteria = []core.Criterion{}
	}
	return &api.JudgeOverview{Judge: judge, Version: ans.Version, Trust: judgeTrust(ans, labelsNow),
		What: api.JudgeWhat{Rubric: spec.Rubric, RubricVersion: rubricVersion, Criteria: criteria, Kind: spec.Kind,
			Model: spec.Model, Panel: spec.Panel, Runner: spec.Runner, Thinking: spec.Thinking, Reasoning: spec.Reasoning},
		UsedBy: usedBy, Calibration: *ans}, nil
}

// judgeTrust answers whether the judge's scores count and what is left to do, from its calibration answer and the
// labelled examples there are now. The numbers are the version's newest calibration's, read as calibrationStatus
// reads them: the criterion with the fewest held-out labels (the first on a tie) and the lowest kappa lower bound.
func judgeTrust(ans *api.CalibrationAnswer, labelsNow int) api.JudgeTrust {
	t := api.JudgeTrust{Counts: ans.Status == core.JudgeGate, Status: ans.Status, Reason: ans.Reason,
		MinLabels: ans.MinLabels, MinKappa: ans.MinKappa, LabelsNow: labelsNow}
	if c := ans.Calibration; c != nil {
		at := c.CreatedAt
		t.CalibratedAt, t.Run = &at, c.RunID
		kappaKnown := len(c.Metrics.Criteria) > 0
		for i, m := range c.Metrics.Criteria {
			if i == 0 || m.HeldOut < t.Labels {
				t.Labels, t.Agreed = m.HeldOut, agreements(m)
			}
			switch {
			case m.KappaLower == nil:
				kappaKnown = false
			case t.Kappa == nil || *m.KappaLower < *t.Kappa:
				k := *m.KappaLower
				t.Kappa = &k
			}
		}
		if !kappaKnown {
			t.Kappa = nil
		}
	}
	t.ToGo = max(t.MinLabels-t.Labels, 0)
	return t
}

// agreements answers how many held-out pairs of a criterion agree: the diagonal of its confusion matrix.
func agreements(m core.CriterionMetrics) int {
	n := 0
	for i, row := range m.Confusion {
		if i < len(row) {
			n += row[i]
		}
	}
	return n
}

// judgeUsedBy answers the names of the project's suites with a scorer that names judge, sorted. A suite whose spec
// does not decode names no judge this binary can show, so it is skipped.
func (s *Service) judgeUsedBy(ctx context.Context, project, judge string) ([]string, error) {
	suites, err := s.store.ListObjects(ctx, project, core.KindSuite)
	if err != nil {
		return nil, err
	}
	used := []string{}
	for _, o := range suites {
		var spec core.SuiteSpec
		if json.Unmarshal(o.Spec, &spec) != nil {
			continue
		}
		if slices.ContainsFunc(spec.Scorers, func(sc core.ScorerSpec) bool { return sc.Judge == judge }) {
			used = append(used, o.Name)
		}
	}
	return used, nil
}
