// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// TestJudgeOverview: a judge's overview leads with whether its scores count and why, then what it judges and
// the suites that use it, before and after a calibration short of labels.
func TestJudgeOverview(t *testing.T) {
	ce := newCalEnv(t, 30)
	get := func() api.JudgeOverview {
		t.Helper()
		status, out := ce.do(t, "GET", "/admin/v1/eval/judges/helpful", "")
		var ov api.JudgeOverview
		if status != http.StatusOK || json.Unmarshal(out, &ov) != nil {
			t.Fatalf("judge overview: %d %s", status, out)
		}
		return ov
	}

	ov := get()
	tr, w := ov.Trust, ov.What
	if ov.Judge != "helpful" || ov.Version == 0 || tr.Counts || tr.Status != core.JudgeUncalibrated || tr.Labels != 0 ||
		tr.Agreed != 0 || tr.MinLabels != 30 || tr.ToGo != 30 || tr.LabelsNow != 0 || tr.Kappa != nil || tr.Run != "" {
		t.Fatalf("before any label: %+v", ov)
	}
	if w.Rubric != "helpful" || w.RubricVersion == 0 || len(w.Criteria) != 1 ||
		w.Criteria[0].Question != "Does the reply answer what the customer asked?" || w.Kind != core.JudgeClassify ||
		w.Model != "judge-1" || w.Thinking != "low" || !w.Reasoning || len(w.Panel) != 0 || w.Runner != "" {
		t.Errorf("what it judges: %+v", w)
	}
	if !slices.Equal(ov.UsedBy, []string{"judged"}) {
		t.Errorf("used by %v, want [judged]", ov.UsedBy)
	}
	if ov.Calibration.Judge != "helpful" || ov.Calibration.Calibration != nil {
		t.Errorf("the calibration answer before any calibration: %+v", ov.Calibration)
	}

	ce.putLabels(t)
	cal := ce.calibrated(t).Calibration
	ov = get()
	tr = ov.Trust
	if tr.Counts || tr.Status != core.JudgeAdvisory || tr.Reason != "criterion helpful: 19 of 30 held-out labels" ||
		tr.Labels != 19 || tr.Agreed != 19 || tr.ToGo != 11 || tr.LabelsNow != 34 || tr.Kappa == nil || *tr.Kappa != 1 ||
		tr.MinKappa != 0.6 || tr.Run != cal.RunID || tr.CalibratedAt == nil || !tr.CalibratedAt.Equal(cal.CreatedAt) {
		t.Fatalf("after a calibration short of labels: %+v", tr)
	}
	if ov.Calibration.Calibration == nil || ov.Calibration.Calibration.ID != cal.ID || len(ov.Calibration.History) != 1 {
		t.Errorf("the calibration answer: %+v, want the calibration just made", ov.Calibration)
	}

	if status, out := ce.do(t, "GET", "/admin/v1/eval/judges/nobody", ""); status != http.StatusNotFound {
		t.Errorf("a missing judge: %d %s, want 404", status, out)
	}

	out := ce.Srv.MustCLI(t, "judge", "show", "helpful")
	for _, line := range []string{"does not count yet (advisory: criterion helpful: 19 of 30 held-out labels)",
		"labels: 19 of 30 held-out labels, 19 agreed, 11 to go (34 labelled in all)", "used by: judged"} {
		if !strings.Contains(out, line) {
			t.Errorf("bobr judge show printed\n%s\nwant a line holding %q", out, line)
		}
	}
}
