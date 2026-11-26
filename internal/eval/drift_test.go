// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/changehook"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// driftEnv is judge helpful on judge-1 calibrated to gate on the 34 labelled examples, the change
// webhook on the fake vendor's /hook/changes, and no demote or drift job: the tests run their rounds.
type driftEnv struct {
	*calEnv
	svc   *eval.Service
	first *core.Calibration // the gate calibration
}

// withoutDriftJobs checks that the server wires the demote and drift loops, one process at a time, and
// takes them out, so only the test runs their rounds.
func withoutDriftJobs(t *testing.T) func(*api.Parts) {
	return func(p *api.Parts) {
		want := map[string]time.Duration{"eval.demote": 15 * time.Second, "eval.drift": time.Hour}
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool {
			every, ok := want[j.Name]
			if ok && (j.Every != every || j.PerProcess) {
				t.Errorf("job %s: every %s, per process %v; want every %s, one process at a time", j.Name, j.Every, j.PerProcess, every)
			}
			delete(want, j.Name)
			return ok
		})
		if len(want) != 0 {
			t.Errorf("jobs %v are not wired", want)
		}
	}
}

func newDriftEnv(t *testing.T) *driftEnv {
	t.Helper()
	e := evaltest.Start(t, withoutDriftJobs(t))
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(judgeRules()...)
	e.Put(t, core.KindSettings, "project", map[string]any{"change_webhook_url": e.Fake.URL + "/hook/changes"})
	e.Put(t, core.KindRubric, "helpful", calRubric(10))
	e.Put(t, core.KindJudge, "helpful", helpfulJudge())
	de := &driftEnv{calEnv: &calEnv{e}, svc: e.Srv.Parts.Evals.(*eval.Service)}
	de.putLabels(t)
	if ans := de.calibrated(t); ans.Status != core.JudgeGate {
		t.Fatalf("calibrate: %s %q, want gate", ans.Status, ans.Reason)
	} else {
		de.first = ans.Calibration
	}
	return de
}

// answer reads judge helpful's calibration answer through GET .../judges/helpful/calibration.
func (de *driftEnv) answer(t *testing.T) api.CalibrationAnswer {
	t.Helper()
	status, out := de.do(t, "GET", "/admin/v1/eval/judges/helpful/calibration", "")
	var ans api.CalibrationAnswer
	if status != http.StatusOK || json.Unmarshal(out, &ans) != nil || ans.Calibration == nil {
		t.Fatalf("calibration: %d %s", status, out)
	}
	return ans
}

// calibrations answers judge helpful's calibrations, newest first.
func (de *driftEnv) calibrations(t *testing.T) []core.Calibration {
	t.Helper()
	cals, err := de.Srv.Store.ListCalibrations(context.Background(), de.Srv.Project, "helpful", 200)
	if err != nil {
		t.Fatal(err)
	}
	return cals
}

// demote runs one demote round.
func (de *driftEnv) demote(t *testing.T) {
	t.Helper()
	if err := eval.DemoteRound(context.Background(), de.svc); err != nil {
		t.Fatalf("demote round: %v", err)
	}
}

// demoteNothing runs a demote round and wants it to write no calibration and no change row.
func (de *driftEnv) demoteNothing(t *testing.T) {
	t.Helper()
	cals, rows := len(de.calibrations(t)), len(de.statusRows(t))
	de.demote(t)
	if n, m := len(de.calibrations(t)), len(de.statusRows(t)); n != cals || m != rows {
		t.Fatalf("a round with nothing to do wrote %d calibrations and %d change rows", n-cals, m-rows)
	}
}

// calRuns answers the project's calibration runs, newest first.
func (de *driftEnv) calRuns(t *testing.T) []core.EvalRun {
	t.Helper()
	runs, _, err := de.Srv.Store.ListEvalRuns(context.Background(), de.Srv.Project, core.RunFilter{Kind: core.RunKindCalibration, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// drift runs one drift round at now and answers the calibration run it started, or nil.
func (de *driftEnv) drift(t *testing.T, now time.Time) *core.EvalRun {
	t.Helper()
	before := len(de.calRuns(t))
	if err := eval.DriftRound(context.Background(), de.svc, now); err != nil {
		t.Fatalf("drift round: %v", err)
	}
	runs := de.calRuns(t)
	switch len(runs) - before {
	case 0:
		return nil
	case 1:
		return &runs[0]
	}
	t.Fatalf("a drift round started %d runs, want at most 1", len(runs)-before)
	return nil
}

// driftDone runs a drift round at now, wants it to start a run and answers the run once it ended done.
func (de *driftEnv) driftDone(t *testing.T, now time.Time) *core.EvalRun {
	t.Helper()
	started := de.drift(t, now)
	if started == nil {
		t.Fatal("the drift round started no run")
	}
	run := de.Wait(t, started.ID)
	if run.Status != core.RunDone {
		t.Fatalf("drift run %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	return run
}

// statusMove decodes a judge_status row's before and after.
func statusMove(t *testing.T, row core.Change) (before, after map[string]string) {
	t.Helper()
	if json.Unmarshal(row.Before, &before) != nil || json.Unmarshal(row.After, &after) != nil {
		t.Fatalf("row %d: %s -> %s does not decode", row.ID, row.Before, row.After)
	}
	return before, after
}

// hookGot reports whether the change webhook received the change row.
func hookGot(t *testing.T, e *evaltest.Env, row core.Change) bool {
	t.Helper()
	hook, ok := e.Srv.Parts.Store.(*changehook.Store)
	if !ok {
		t.Fatalf("Parts.Store is %T, want the change webhook's store", e.Srv.Parts.Store)
	}
	hook.Wait()
	resp, err := http.Get(e.Fake.URL + "/_fake/requests?path=/hook/changes")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got struct {
		Requests []struct {
			Body core.Change `json:"body"`
		} `json:"requests"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	for _, r := range got.Requests {
		if r.Body.ID == row.ID && r.Body.Kind == core.KindJudgeStatus && r.Body.ActorKind == "system" {
			return true
		}
	}
	return false
}

// wantDemotion wants judge helpful to read advisory with reason, on a demotion of the gate calibration
// with one change row from gate, which the webhook received, and a second round to do nothing.
func (de *driftEnv) wantDemotion(t *testing.T, reason string) *core.Calibration {
	t.Helper()
	ans := de.answer(t)
	cal := ans.Calibration
	if ans.Status != core.JudgeAdvisory || ans.Reason != reason || cal.Status != core.JudgeAdvisory || cal.Reason != reason {
		t.Fatalf("answer %s %q, calibration %s %q; want advisory %q", ans.Status, ans.Reason, cal.Status, cal.Reason, reason)
	}
	if cal.ID == de.first.ID || cal.RunID != "" || cal.JudgeVersion != de.first.JudgeVersion ||
		!reflect.DeepEqual(cal.Metrics.Criteria, de.first.Metrics.Criteria) || cal.Metrics.Dev != de.first.Metrics.Dev {
		t.Fatalf("demotion %+v, want the gate calibration's metrics with no run", cal)
	}
	rows := de.statusRows(t)
	if len(rows) != 2 {
		t.Fatalf("%d judge_status rows, want the calibration's and the demotion's", len(rows))
	}
	row := rows[0]
	b, a := statusMove(t, row)
	if b["status"] != core.JudgeGate || a["status"] != core.JudgeAdvisory || a["reason"] != reason || a["calibration"] != cal.ID ||
		row.Reason != "demotion "+cal.ID || row.Actor != "evals" || row.ActorKind != "system" || row.Name != "helpful" ||
		row.Version != cal.JudgeVersion {
		t.Fatalf("row %+v: %s -> %s", row, row.Before, row.After)
	}
	if !hookGot(t, de.Env, row) {
		t.Fatalf("the change webhook did not get the demotion row %d", row.ID)
	}
	de.demoteNothing(t)
	return cal
}

func TestDemoteOnModelVersion(t *testing.T) {
	de := newDriftEnv(t)
	de.Model(t, "judge-1", 3, 7, core.Capabilities{JSONSchema: true}) // a price change: version 2
	de.demote(t)
	cal := de.wantDemotion(t, "model judge-1 changed")
	if cal.JudgeModelVersion != de.first.JudgeModelVersion+1 || cal.RubricVersion != de.first.RubricVersion ||
		!reflect.DeepEqual(cal.Metrics.ChoiceKeys, de.first.Metrics.ChoiceKeys) {
		t.Fatalf("demotion on model version %d, rubric version %d, keys %v; want the new model version",
			cal.JudgeModelVersion, cal.RubricVersion, cal.Metrics.ChoiceKeys)
	}
}

func TestDemoteOnChoiceKeys(t *testing.T) {
	de := newDriftEnv(t)
	r := calRubric(10)
	r.Criteria[0].Choices = append(r.Criteria[0].Choices, core.Choice{Key: "partly", Score: 0.5})
	de.Put(t, core.KindRubric, "helpful", r)
	de.demote(t)
	cal := de.wantDemotion(t, "rubric helpful choices changed")
	if cal.RubricVersion != de.first.RubricVersion+1 || cal.JudgeModelVersion != de.first.JudgeModelVersion ||
		!slices.Equal(cal.Metrics.ChoiceKeys["helpful"], []string{"yes", "no", "partly"}) {
		t.Fatalf("demotion on rubric version %d, model version %d, keys %v; want the new rubric and its keys",
			cal.RubricVersion, cal.JudgeModelVersion, cal.Metrics.ChoiceKeys)
	}
}

func TestDemoteModelChangeWinsOverChoices(t *testing.T) {
	de := newDriftEnv(t)
	de.Model(t, "judge-1", 3, 7, core.Capabilities{JSONSchema: true})
	r := calRubric(10)
	r.Criteria[0].Choices = append(r.Criteria[0].Choices, core.Choice{Key: "partly", Score: 0.5})
	de.Put(t, core.KindRubric, "helpful", r)
	de.demote(t)
	cal := de.wantDemotion(t, "model judge-1 changed")
	if len(cal.Metrics.ChoiceKeys["helpful"]) != 3 {
		t.Fatalf("demotion keys %v, want the rubric's keys now", cal.Metrics.ChoiceKeys)
	}
}

func TestRubricTextEditKeepsGate(t *testing.T) {
	de := newDriftEnv(t)
	r := calRubric(10)
	r.Criteria[0].Question = "Does the reply settle what the customer asked about?"
	de.Put(t, core.KindRubric, "helpful", r)
	obj, err := de.Srv.Store.GetObject(context.Background(), de.Srv.Project, core.KindRubric, "helpful")
	if err != nil {
		t.Fatal(err)
	}
	de.demote(t)
	ans := de.answer(t)
	cal := ans.Calibration
	if ans.Status != core.JudgeGate || ans.Reason != "" || cal.ID == de.first.ID || cal.RubricVersion != obj.Version ||
		obj.Version != de.first.RubricVersion+1 {
		t.Fatalf("answer %s %q, calibration on rubric version %d; want gate on version %d", ans.Status, ans.Reason, cal.RubricVersion, obj.Version)
	}
	if cal.Status != core.JudgeGate || cal.RunID != de.first.RunID || cal.JudgeModelVersion != de.first.JudgeModelVersion ||
		!reflect.DeepEqual(cal.Metrics, de.first.Metrics) {
		t.Fatalf("carried %+v, want a copy of %+v", cal, de.first)
	}
	if rows := de.statusRows(t); len(rows) != 1 {
		t.Fatalf("%d judge_status rows, want only the calibration's", len(rows))
	}
	de.demoteNothing(t)
}

func TestRecalibrateAfterDemotion(t *testing.T) {
	de := newDriftEnv(t)
	de.Model(t, "judge-1", 3, 7, core.Capabilities{JSONSchema: true})
	de.demote(t)
	de.wantDemotion(t, "model judge-1 changed")
	ans := de.calibrated(t)
	if ans.Status != core.JudgeGate || ans.Calibration.JudgeModelVersion != de.first.JudgeModelVersion+1 {
		t.Fatalf("recalibrate: %s %q on model version %d, want gate on the new version", ans.Status, ans.Reason, ans.Calibration.JudgeModelVersion)
	}
	rows := de.statusRows(t)
	if len(rows) != 3 {
		t.Fatalf("%d judge_status rows, want 3", len(rows))
	}
	b, a := statusMove(t, rows[0])
	if b["status"] != core.JudgeAdvisory || a["status"] != core.JudgeGate || a["calibration"] != ans.Calibration.ID ||
		rows[0].Reason != "calibration "+ans.Calibration.ID {
		t.Fatalf("row %+v: %s -> %s, want advisory to gate", rows[0], rows[0].Before, rows[0].After)
	}
	de.demoteNothing(t)
}

func TestDemotionReasons(t *testing.T) {
	panel := core.JudgeSpec{Kind: core.JudgeClassify, Panel: []string{"judge-3", "judge-1", "judge-2"}}
	now := map[string]int64{"judge-1": 2, "judge-2": 1, "judge-3": 5}
	for _, c := range []struct {
		name   string
		spec   core.JudgeSpec
		copied map[string]int64
		want   string
	}{
		{"a model judge", core.JudgeSpec{Kind: core.JudgeClassify, Model: "judge-1"}, nil, "model judge-1 changed"},
		{"a panel, in panel order", panel, map[string]int64{"judge-1": 1, "judge-2": 1, "judge-3": 4}, "models judge-3, judge-1 changed"},
		{"a panel with one change", panel, map[string]int64{"judge-1": 2, "judge-2": 1, "judge-3": 4}, "models judge-3 changed"},
		{"a panel whose run is gone", panel, nil, "panel models changed"},
	} {
		if got := eval.ModelReason(c.spec, c.copied, now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDriftStartsWeekly(t *testing.T) {
	ctx := context.Background()
	de := newDriftEnv(t)
	// The judge answers slowly, so the drift run is still running for the second round.
	de.Rules(fakevendor.Rule{Model: "judge-1", Reply: fakevendor.Reply{Delay: 10 * time.Second,
		Text: `{"helpful": {"reason": "answers it", "choice": "yes"}}`}})

	if run := de.drift(t, de.first.CreatedAt.Add(24*time.Hour)); run != nil {
		t.Fatalf("a round 1 day after the calibration started run %s", run.ID)
	}
	at := de.first.CreatedAt.Add(8 * 24 * time.Hour)
	run := de.drift(t, at)
	if run == nil {
		t.Fatal("a round 8 days after the calibration started no run")
	}
	if _, ok := run.Specs.Judges["helpful"]; !ok || len(run.Specs.Judges) != 1 || !run.Fresh || run.Split != core.SplitHoldout ||
		run.Status != core.RunRunning || run.CreatedBy != "evals" || run.CreatedByKind != "key" {
		t.Fatalf("drift run %+v, want a fresh holdout calibration of helpful by evals, running", run)
	}
	if again := de.drift(t, at); again != nil {
		t.Fatalf("a second round while the drift run runs started run %s", again.ID)
	}
	p := core.Principal{Project: de.Srv.Project, Name: "admin", Kind: "key", Role: core.RoleAdmin}
	if err := de.svc.Stop(ctx, p, de.Srv.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	de.Wait(t, run.ID)
}

func TestDriftDemotesWhenTheJudgeDrifts(t *testing.T) {
	de := newDriftEnv(t)

	// With the rules unchanged, the drift check re-scores the held-out labels and keeps the gate.
	run := de.driftDone(t, de.first.CreatedAt.Add(8*24*time.Hour))
	ans := de.answer(t)
	if ans.Status != core.JudgeGate || ans.Calibration.RunID != run.ID {
		t.Fatalf("after a passing drift check: %s %q from run %s, want gate from %s", ans.Status, ans.Reason, ans.Calibration.RunID, run.ID)
	}
	if m := ans.Calibration.Metrics; m.Criteria[0].HeldOut != 19 || m.Dev != (core.CalibrationDev{}) {
		t.Fatalf("the drift check measured %d held out and dev %+v, want the 19 held-out labels only", m.Criteria[0].HeldOut, m.Dev)
	}
	if rows := de.statusRows(t); len(rows) != 1 {
		t.Fatalf("%d judge_status rows after a passing drift check, want 1", len(rows))
	}

	// The judge drifts: it answers yes to everything, so it misses the two held-out noes.
	de.Rules(fakevendor.Rule{Model: "judge-1", Reply: fakevendor.Reply{Text: `{"helpful": {"reason": "answers it", "choice": "yes"}}`}})
	if again := de.drift(t, ans.Calibration.CreatedAt.Add(24*time.Hour)); again != nil {
		t.Fatalf("a round 1 day after the drift check started run %s", again.ID)
	}
	run = de.driftDone(t, ans.Calibration.CreatedAt.Add(8*24*time.Hour))
	ans = de.answer(t)
	if ans.Status != core.JudgeAdvisory || !strings.HasPrefix(ans.Reason, "criterion helpful: kappa lower bound") ||
		ans.Calibration.RunID != run.ID {
		t.Fatalf("after the judge drifted: %s %q, want advisory on the kappa lower bound", ans.Status, ans.Reason)
	}
	rows := de.statusRows(t)
	if len(rows) != 2 {
		t.Fatalf("%d judge_status rows, want 2", len(rows))
	}
	b, a := statusMove(t, rows[0])
	if b["status"] != core.JudgeGate || a["status"] != core.JudgeAdvisory || a["calibration"] != ans.Calibration.ID || rows[0].ActorKind != "system" {
		t.Fatalf("row %+v: %s -> %s, want gate to advisory", rows[0], rows[0].Before, rows[0].After)
	}
	if !hookGot(t, de.Env, rows[0]) {
		t.Fatalf("the change webhook did not get the drift row %d", rows[0].ID)
	}
	// An advisory judge has no drift check.
	if again := de.drift(t, ans.Calibration.CreatedAt.Add(30*24*time.Hour)); again != nil {
		t.Fatalf("a round on an advisory judge started run %s", again.ID)
	}
}
