// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// TestJudgeTrust: trust reads the criterion the status rule is shortest on, as calibrationStatus walks them. Its
// time and run are those of the calibration that has a run; with no calibration, the labels people already gave
// count toward to_go.
func TestJudgeTrust(t *testing.T) {
	one, half, low, point, toneKappa := 1.0, 0.5, 0.42, 0.7, 0.71
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	ans := &api.CalibrationAnswer{Status: core.JudgeAdvisory, Reason: "criterion tone: 12 of 30 held-out labels",
		MinLabels: 30, MinKappa: 0.6, Calibration: &core.Calibration{RunID: "r1", CreatedAt: at, Metrics: core.CalibrationMetrics{
			Criteria: []core.CriterionMetrics{
				{Criterion: "helpful", HeldOut: 31, Kappa: &point, KappaLower: &half, Confusion: [][]int{{20, 1}, {2, 8}}},
				{Criterion: "tone", HeldOut: 12, Kappa: &toneKappa, KappaLower: &low, Confusion: [][]int{{6, 2}, {1, 3}}},
			}}}}
	tr := judgeTrust(ans, 40, 0, ans.Calibration)
	if tr.Counts || tr.Status != core.JudgeAdvisory || tr.Labels != 12 || tr.Agreed != 9 || tr.ToGo != 18 ||
		tr.LabelsNow != 40 || tr.Kappa == nil || *tr.Kappa != low || tr.Run != "r1" || tr.CalibratedAt == nil || !tr.CalibratedAt.Equal(at) {
		t.Errorf("two criteria: %+v, want tone's 12 labels, 9 agreed, 18 to go and the lowest kappa lower bound 0.42", tr)
	}
	if tr.KappaEstimate == nil || *tr.KappaEstimate != toneKappa {
		t.Errorf("two criteria: kappa estimate %v, want 0.71, tone's: the criterion whose lower bound is the lowest", tr.KappaEstimate)
	}

	ans.Status, ans.Reason = core.JudgeGate, ""
	ans.Calibration.Metrics.Criteria = []core.CriterionMetrics{{Criterion: "helpful", HeldOut: 31, Kappa: &one, KappaLower: &one,
		Confusion: [][]int{{21, 0}, {0, 10}}}}
	if tr := judgeTrust(ans, 40, 0, ans.Calibration); !tr.Counts || tr.ToGo != 0 || tr.Labels != 31 || tr.Agreed != 31 ||
		tr.KappaEstimate == nil || *tr.KappaEstimate != 1 {
		t.Errorf("gate: %+v, want counts, 31 of 31 agreed, none to go", tr)
	}

	ans.Calibration.Metrics.Criteria[0].KappaLower = nil
	if tr := judgeTrust(ans, 40, 0, ans.Calibration); tr.Kappa != nil || tr.KappaEstimate != nil {
		t.Errorf("a criterion with no kappa lower bound: %v %v, want neither", tr.Kappa, tr.KappaEstimate)
	}

	copied := *ans.Calibration
	copied.RunID, copied.CreatedAt = "", at.Add(time.Hour)
	ans.Status, ans.Reason, ans.Calibration = core.JudgeAdvisory, "model judge-1 changed", &copied
	if tr := judgeTrust(ans, 40, 0, &core.Calibration{RunID: "r1", CreatedAt: at}); tr.Run != "r1" || tr.CalibratedAt == nil ||
		!tr.CalibratedAt.Equal(at) || tr.Labels != 31 || tr.ToGo != 0 {
		t.Errorf("a demotion's copy: %+v, want the time and run of the calibration it copied, and its numbers", tr)
	}

	bare := &api.CalibrationAnswer{Status: core.JudgeUncalibrated, MinLabels: 30, MinKappa: 0.6}
	none := judgeTrust(bare, 0, 0, nil)
	if none.Counts || none.Labels != 0 || none.ToGo != 30 || none.Kappa != nil || none.KappaEstimate != nil || none.CalibratedAt != nil ||
		none.Run != "" {
		t.Errorf("no calibration: %+v, want 30 to go and no numbers", none)
	}
	if tr := judgeTrust(bare, 25, 12, nil); tr.Labels != 12 || tr.Agreed != 0 || tr.ToGo != 18 || tr.LabelsNow != 25 || tr.CalibratedAt != nil {
		t.Errorf("labels, no calibration: %+v, want the 12 held-out labels there are, 18 to go", tr)
	}
	if tr := judgeTrust(bare, 64, 31, nil); tr.Labels != 31 || tr.ToGo != 0 || tr.CalibratedAt != nil {
		t.Errorf("enough labels, no calibration: %+v, want none to go: calibrate next", tr)
	}
}
