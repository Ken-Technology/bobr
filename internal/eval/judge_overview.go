// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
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
	ran := ans.Calibration
	if ran != nil {
		// The judge was last measured by the run of the version's newest calibration that has one, when that run
		// wrote it: a demotion's advisory copy has no run, and a copy carried forward keeps the run but is newer.
		if ran, err = runCalibration(ctx, s, p.Project, judge, ans.Version); err != nil {
			return nil, err
		}
		if ran != nil && ran.JudgeVersion != ans.Version {
			ran = nil
		}
	}
	heldNow := 0
	if ans.Calibration == nil && labelsNow > 0 {
		if heldNow, err = heldOutLabels(ctx, s, p.Project, spec.Rubric, rubric); err != nil {
			return nil, err
		}
	}
	usedBy, err := s.judgeUsedBy(ctx, p.Project, judge)
	if err != nil {
		return nil, err
	}
	criteria := rubric.Criteria
	if criteria == nil {
		criteria = []core.Criterion{}
	}
	return &api.JudgeOverview{Judge: judge, Version: ans.Version, Trust: judgeTrust(ans, labelsNow, heldNow, ran),
		What: api.JudgeWhat{Rubric: spec.Rubric, RubricVersion: rubricVersion, Criteria: criteria, Kind: spec.Kind,
			Model: spec.Model, Panel: spec.Panel, Runner: spec.Runner, Thinking: spec.Thinking, Reasoning: spec.Reasoning},
		UsedBy: usedBy, Calibration: *ans}, nil
}

// judgeTrust answers whether the judge's scores count and what is left to do, from its calibration answer, the
// labelled examples there are now (labelsNow) and the held-out labels among them a calibration would count
// (heldNow). The numbers are the version's newest calibration's, read as calibrationStatus reads them: the criterion
// with the fewest held-out labels (the first on a tie) and the lowest kappa lower bound. With no calibration of the
// version, Labels is heldNow, so ToGo counts the labels people already gave and reaches 0 when calibrating is the
// next step. CalibratedAt and Run are those of ran, the version's newest calibration that has a run, at the time its
// run measured the judge (runCalibration): a demotion's advisory copy has none, and the judge was last measured when
// the calibration it copied was. KappaEstimate is the
// kappa of the criterion Kappa came from. ToGo is core.LabelsToGo.
func judgeTrust(ans *api.CalibrationAnswer, labelsNow, heldNow int, ran *core.Calibration) api.JudgeTrust {
	t := api.JudgeTrust{Counts: ans.Status == core.JudgeGate, Status: ans.Status, Reason: ans.Reason,
		MinLabels: ans.MinLabels, MinKappa: ans.MinKappa, LabelsNow: labelsNow}
	if ran != nil {
		at := ran.CreatedAt
		t.CalibratedAt, t.Run = &at, ran.RunID
	}
	if c := ans.Calibration; c == nil {
		t.Labels = heldNow
	} else {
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
				t.Kappa, t.KappaEstimate = &k, nil
				if m.Kappa != nil {
					e := *m.Kappa
					t.KappaEstimate = &e
				}
			}
		}
		if !kappaKnown {
			t.Kappa, t.KappaEstimate = nil, nil
		}
	}
	t.ToGo = core.LabelsToGo(t.MinLabels, ans.Calibration, heldNow)
	return t
}

// heldOutLabels answers the held-out labels of the rubric there are now, as a calibration would count them: of the
// criterion with the fewest, the live labelled examples on the held-out side of the label split with a recorded
// answer and people's consensus on one of its choices (calibrationPlanner, answerPair). A grader error of the judge
// can still leave one out, so a calibration may count fewer, never more. No labels dataset answers 0.
func heldOutLabels(ctx context.Context, s *Service, project, rubricName string, rubric core.RubricSpec) (int, error) {
	if len(rubric.Criteria) == 0 {
		return 0, nil
	}
	cases, _, err := s.store.ListCases(ctx, s.keys, project, core.LabelsDataset(rubricName), core.CaseFilter{})
	if errors.Is(err, core.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	counts := make([]int, len(rubric.Criteria))
	for _, c := range cases {
		if c.Recorded == nil || core.LabelSplit(cmp.Or(c.Meta.SourceCase, c.ID)) != core.SplitHoldout {
			continue
		}
		var labels []core.CaseLabel
		if len(c.Expected) == 0 || json.Unmarshal(c.Expected, &labels) != nil {
			continue
		}
		for i, cr := range rubric.Criteria {
			if key, ok := consensus(labels, cr.Name); ok && choiceIndex(cr, key) >= 0 {
				counts[i]++
			}
		}
	}
	return slices.Min(counts), nil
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
