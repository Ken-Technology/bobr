// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// TestJudgeTrust: trust reads the criterion the status rule is shortest on, as calibrationStatus walks them.
func TestJudgeTrust(t *testing.T) {
	one, half, low := 1.0, 0.5, 0.42
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	ans := &api.CalibrationAnswer{Status: core.JudgeAdvisory, Reason: "criterion tone: 12 of 30 held-out labels",
		MinLabels: 30, MinKappa: 0.6, Calibration: &core.Calibration{RunID: "r1", CreatedAt: at, Metrics: core.CalibrationMetrics{
			Criteria: []core.CriterionMetrics{
				{Criterion: "helpful", HeldOut: 31, KappaLower: &half, Confusion: [][]int{{20, 1}, {2, 8}}},
				{Criterion: "tone", HeldOut: 12, KappaLower: &low, Confusion: [][]int{{6, 2}, {1, 3}}},
			}}}}
	tr := judgeTrust(ans, 40)
	if tr.Counts || tr.Status != core.JudgeAdvisory || tr.Labels != 12 || tr.Agreed != 9 || tr.ToGo != 18 ||
		tr.LabelsNow != 40 || tr.Kappa == nil || *tr.Kappa != low || tr.Run != "r1" || tr.CalibratedAt == nil || !tr.CalibratedAt.Equal(at) {
		t.Errorf("two criteria: %+v, want tone's 12 labels, 9 agreed, 18 to go and the lowest kappa lower bound 0.42", tr)
	}

	ans.Status, ans.Reason = core.JudgeGate, ""
	ans.Calibration.Metrics.Criteria = []core.CriterionMetrics{{Criterion: "helpful", HeldOut: 31, KappaLower: &one,
		Confusion: [][]int{{21, 0}, {0, 10}}}}
	if tr := judgeTrust(ans, 40); !tr.Counts || tr.ToGo != 0 || tr.Labels != 31 || tr.Agreed != 31 {
		t.Errorf("gate: %+v, want counts, 31 of 31 agreed, none to go", tr)
	}

	ans.Calibration.Metrics.Criteria[0].KappaLower = nil
	if tr := judgeTrust(ans, 40); tr.Kappa != nil {
		t.Errorf("a criterion with no kappa: %v, want none", *tr.Kappa)
	}

	none := judgeTrust(&api.CalibrationAnswer{Status: core.JudgeUncalibrated, MinLabels: 30, MinKappa: 0.6}, 0)
	if none.Counts || none.Labels != 0 || none.ToGo != 30 || none.Kappa != nil || none.CalibratedAt != nil || none.Run != "" {
		t.Errorf("no calibration: %+v, want 30 to go and no numbers", none)
	}
}
