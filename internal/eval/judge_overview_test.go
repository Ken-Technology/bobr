// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"encoding/json"
	"net/http"
	"reflect"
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
		tr.Agreed != 0 || tr.MinLabels != 30 || tr.ToGo != 30 || tr.LabelsNow != 0 || tr.Kappa != nil || tr.KappaEstimate != nil ||
		tr.Run != "" {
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
	if tr.KappaEstimate == nil || *tr.KappaEstimate != 1 {
		t.Errorf("kappa estimate %v, want 1: every held-out answer agreed", tr.KappaEstimate)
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

// overview gets judge's overview with the admin key and wants 200.
func (ce *calEnv) overview(t *testing.T, judge string) api.JudgeOverview {
	t.Helper()
	status, out := ce.do(t, "GET", "/admin/v1/eval/judges/"+judge, "")
	var ov api.JudgeOverview
	if status != http.StatusOK || json.Unmarshal(out, &ov) != nil {
		t.Fatalf("judge overview of %s: %d %s", judge, status, out)
	}
	return ov
}

// TestJudgeOverviewAfterAModelChange: a new version of the judge's model makes it uncalibrated, so its scores
// stop counting, but the overview still shows the version's last measurement.
func TestJudgeOverviewAfterAModelChange(t *testing.T) {
	ce := newCalEnv(t, 10)
	ce.putLabels(t)
	cal := ce.calibrated(t).Calibration
	if tr := ce.overview(t, "helpful").Trust; !tr.Counts || tr.Status != core.JudgeGate || tr.Reason != "" || tr.Labels != 19 ||
		tr.Agreed != 19 || tr.ToGo != 0 {
		t.Fatalf("at gate: %+v", tr)
	}

	ce.Model(t, "judge-1", 4, 8, core.Capabilities{JSONSchema: true})
	tr := ce.overview(t, "helpful").Trust
	if tr.Counts || tr.Status != core.JudgeUncalibrated || tr.Reason != "" || tr.Labels != 19 || tr.Agreed != 19 ||
		tr.ToGo != 0 || tr.LabelsNow != 34 || tr.Kappa == nil || *tr.Kappa != 1 || tr.Run != cal.RunID {
		t.Fatalf("after a model change: %+v, want uncalibrated with the last calibration's numbers", tr)
	}
	out := ce.Srv.MustCLI(t, "judge", "show", "helpful")
	if !strings.Contains(out, ": does not count yet (uncalibrated)\n") || !strings.Contains(out, "labels: 19 held-out labels (10 needed), 19 agreed, 0 to go") {
		t.Errorf("bobr judge show after a model change printed\n%s", out)
	}
}

// TestJudgeOverviewUsedBy: used_by names, sorted, only the suites with a scorer that names this judge.
func TestJudgeOverviewUsedBy(t *testing.T) {
	ce := newCalEnv(t, 30)
	ce.Put(t, core.KindJudge, "strict", helpfulJudge())
	contains := core.ScorerSpec{Name: "has-good", Type: core.ScorerContains, Value: "GOOD"}
	ce.Suite(t, "z-mixed", "gold", contains, core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"})
	ce.Suite(t, "a-first", "gold", core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"})
	ce.Suite(t, "code-only", "gold", contains)
	ce.Suite(t, "other-judge", "gold", core.ScorerSpec{Name: "strict", Type: core.ScorerJudge, Judge: "strict"})

	if got := ce.overview(t, "helpful").UsedBy; !slices.Equal(got, []string{"a-first", "judged", "z-mixed"}) {
		t.Errorf("helpful used by %v, want [a-first judged z-mixed]", got)
	}
	if got := ce.overview(t, "strict").UsedBy; !slices.Equal(got, []string{"other-judge"}) {
		t.Errorf("strict used by %v, want [other-judge]", got)
	}
}

// TestJudgeOverviewLeavesTheCalibrationRoute: the calibration route still answers the calibration answer, and
// the overview carries exactly that answer; a missing judge's 404 names it on both routes.
func TestJudgeOverviewLeavesTheCalibrationRoute(t *testing.T) {
	ce := newCalEnv(t, 30)
	ce.putLabels(t)
	ce.calibrated(t)

	status, calOut := ce.do(t, "GET", "/admin/v1/eval/judges/helpful/calibration", "")
	var fromRoute any
	if status != http.StatusOK || json.Unmarshal(calOut, &fromRoute) != nil {
		t.Fatalf("calibration: %d %s", status, calOut)
	}
	if m, _ := fromRoute.(map[string]any); m == nil || m["trust"] != nil || m["history"] == nil {
		t.Errorf("the calibration route answered %s, want the calibration answer", calOut)
	}
	status, ovOut := ce.do(t, "GET", "/admin/v1/eval/judges/helpful", "")
	var ov struct {
		Calibration any `json:"calibration"`
	}
	if status != http.StatusOK || json.Unmarshal(ovOut, &ov) != nil {
		t.Fatalf("overview: %d %s", status, ovOut)
	}
	if !reflect.DeepEqual(ov.Calibration, fromRoute) {
		t.Errorf("the overview's calibration\n%v\nwant the calibration route's\n%v", ov.Calibration, fromRoute)
	}

	for _, path := range []string{"/admin/v1/eval/judges/nobody", "/admin/v1/eval/judges/nobody/calibration"} {
		if status, out := ce.do(t, "GET", path, ""); status != http.StatusNotFound || !strings.Contains(string(out), "judge nobody does not exist") {
			t.Errorf("GET %s: %d %s, want 404 naming judge nobody", path, status, out)
		}
	}
}

// TestJudgeOverviewBeforeTheFirstCalibration: before a judge version's first calibration, the held-out labels people
// already gave count toward to_go, as the calibration then counts them: short of the bar, the overview says how many
// are left; at the bar, to_go is 0 with no calibrated_at, and bobr judge show says calibrating is the next step.
func TestJudgeOverviewBeforeTheFirstCalibration(t *testing.T) {
	short := newCalEnv(t, 30)
	short.putLabels(t)
	if tr := short.overview(t, "helpful").Trust; tr.Status != core.JudgeUncalibrated || tr.Labels != 19 || tr.Agreed != 0 ||
		tr.ToGo != 11 || tr.LabelsNow != 34 || tr.CalibratedAt != nil || tr.Run != "" {
		t.Errorf("34 labels, a bar of 30, no calibration: %+v, want 19 held-out labels and 11 to go", tr)
	}
	out := short.Srv.MustCLI(t, "judge", "show", "helpful")
	if !strings.Contains(out, "labels: 19 of 30 held-out labels, 11 to go (34 labelled in all)\n") || strings.Contains(out, "next:") {
		t.Errorf("bobr judge show short of labels printed\n%s", out)
	}

	enough := newCalEnv(t, 10)
	enough.putLabels(t)
	if tr := enough.overview(t, "helpful").Trust; tr.Labels != 19 || tr.ToGo != 0 || tr.CalibratedAt != nil {
		t.Errorf("34 labels, a bar of 10, no calibration: %+v, want 19 held-out labels and none to go", tr)
	}
	out = enough.Srv.MustCLI(t, "judge", "show", "helpful")
	if !strings.Contains(out, "labels: 19 held-out labels (10 needed), 0 to go (34 labelled in all)\nnext: it has enough labels to calibrate: bobr judge calibrate helpful\n") {
		t.Errorf("bobr judge show with enough labels printed\n%s\nwant the next step to calibrate", out)
	}
	cal := enough.calibrated(t).Calibration
	if tr := enough.overview(t, "helpful").Trust; tr.Labels != cal.Metrics.Criteria[0].HeldOut || tr.Labels != 19 || tr.CalibratedAt == nil ||
		!tr.CalibratedAt.Equal(cal.CreatedAt) || tr.Run != cal.RunID {
		t.Errorf("after calibrating: %+v, want the 19 held-out labels counted before, at the calibration's time", tr)
	}
	if out = enough.Srv.MustCLI(t, "judge", "show", "helpful"); strings.Contains(out, "next:") {
		t.Errorf("bobr judge show after calibrating printed\n%s\nwant no next step", out)
	}
}

// TestLabelQueuesSayWhatTheJudgeNeeds: a label queue names each classify judge of its rubric that still needs
// held-out labels, with the to_go of the judge's own overview, by name; a judge at its bar is not named.
func TestLabelQueuesSayWhatTheJudgeNeeds(t *testing.T) {
	ce := newCalEnv(t, 30)
	ce.Put(t, core.KindJudge, "strict", helpfulJudge())
	run := ce.judgeRun(t)
	if status, out := ce.do(t, "POST", "/admin/v1/eval/labels/enqueue", `{"rubric":"helpful","run":"`+run.ID+`"}`); status != http.StatusOK {
		t.Fatalf("enqueue: %d %s", status, out)
	}
	judges := func() []core.LabelQueueJudge {
		t.Helper()
		status, out := ce.do(t, "GET", "/admin/v1/eval/labels", "")
		var ans struct {
			Queues []core.LabelQueue `json:"queues"`
		}
		if status != http.StatusOK || json.Unmarshal(out, &ans) != nil || len(ans.Queues) != 1 || ans.Queues[0].Rubric != "helpful" {
			t.Fatalf("queues: %d %s, want the one queue of helpful", status, out)
		}
		return ans.Queues[0].Judges
	}
	want := func(step string, j ...core.LabelQueueJudge) {
		t.Helper()
		if j == nil {
			j = []core.LabelQueueJudge{}
		}
		if got := judges(); !reflect.DeepEqual(got, j) {
			t.Errorf("%s: judges %+v, want %+v", step, got, j)
		}
	}
	want("no labels yet", core.LabelQueueJudge{Judge: "helpful", ToGo: 30}, core.LabelQueueJudge{Judge: "strict", ToGo: 30})

	ce.putLabels(t)
	want("19 held-out labels, never calibrated", core.LabelQueueJudge{Judge: "helpful", ToGo: 11}, core.LabelQueueJudge{Judge: "strict", ToGo: 11})

	ce.calibrated(t)
	toGo := ce.overview(t, "helpful").Trust.ToGo
	if toGo != 11 {
		t.Fatalf("helpful's overview after a calibration short of labels: %d to go, want 11", toGo)
	}
	want("calibrated short of labels", core.LabelQueueJudge{Judge: "helpful", ToGo: toGo}, core.LabelQueueJudge{Judge: "strict", ToGo: 11})

	out := ce.Srv.MustCLI(t, "label", "queues")
	if !strings.Contains(out, "\n  judge helpful needs 11 more held-out labels\n  judge strict needs 11 more held-out labels\n") {
		t.Errorf("bobr label queues short of labels printed\n%s\nwant a line for each judge", out)
	}

	ce.Put(t, core.KindRubric, "helpful", calRubric(10))
	want("a bar of 10, met by both")

	out = ce.Srv.MustCLI(t, "label", "queues")
	if strings.Contains(out, "judge ") {
		t.Errorf("bobr label queues at the bar printed\n%s\nwant no judge line", out)
	}
}

// TestLabelQueuesNameOnlyTheRubricsClassifyJudges: under a label queue, a pairwise judge of its rubric, a judge run by
// a runner and a classify judge of another rubric are never named, however many labels they lack.
func TestLabelQueuesNameOnlyTheRubricsClassifyJudges(t *testing.T) {
	ce := newCalEnv(t, 30)
	ce.Put(t, core.KindJudge, "versus", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgePairwise, Model: "judge-1"})
	ce.Put(t, core.KindJudge, "by-runner", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Runner: "claude/sonnet"})
	ce.Put(t, core.KindRubric, "other", calRubric(30))
	elsewhere := helpfulJudge()
	elsewhere.Rubric = "other"
	ce.Put(t, core.KindJudge, "elsewhere", elsewhere)
	run := ce.judgeRun(t)
	if status, out := ce.do(t, "POST", "/admin/v1/eval/labels/enqueue", `{"rubric":"helpful","run":"`+run.ID+`"}`); status != http.StatusOK {
		t.Fatalf("enqueue: %d %s", status, out)
	}
	status, out := ce.do(t, "GET", "/admin/v1/eval/labels", "")
	var ans struct {
		Queues []core.LabelQueue `json:"queues"`
	}
	if status != http.StatusOK || json.Unmarshal(out, &ans) != nil || len(ans.Queues) != 1 {
		t.Fatalf("queues: %d %s, want the one queue of helpful", status, out)
	}
	if got, want := ans.Queues[0].Judges, []core.LabelQueueJudge{{Judge: "helpful", ToGo: 30}}; !reflect.DeepEqual(got, want) {
		t.Errorf("judges %+v, want only %+v", got, want)
	}
}
