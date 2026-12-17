// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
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
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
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

// newDriftEnv starts the env with judge helpful on judge-1, or on a panel of the models given, each of
// them answering as judge-1 does.
func newDriftEnv(t *testing.T, panel ...string) *driftEnv {
	t.Helper()
	e := evaltest.Start(t, withoutDriftJobs(t))
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	judge, rules := helpfulJudge(), judgeRules()
	for _, m := range panel {
		if m == "judge-1" {
			continue
		}
		e.Model(t, m, 3, 6, core.Capabilities{JSONSchema: true})
		for _, r := range judgeRules() {
			r.Model = m
			rules = append(rules, r)
		}
	}
	if len(panel) > 0 {
		judge.Model, judge.Panel = "", panel
	}
	e.Rules(rules...)
	e.Put(t, core.KindSettings, "project", map[string]any{"change_webhook_url": e.Fake.URL + "/hook/changes"})
	e.Put(t, core.KindRubric, "helpful", calRubric(10))
	e.Put(t, core.KindJudge, "helpful", judge)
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

// exec runs a statement on the test database with the project as $1.
func (de *driftEnv) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := de.Srv.Store.Pool().Exec(context.Background(), sql, append([]any{de.Srv.Project}, args...)...); err != nil {
		t.Fatal(err)
	}
}

// stop stops a run as an admin and wants it to end stopped.
func (de *driftEnv) stop(t *testing.T, runID string) {
	t.Helper()
	p := core.Principal{Project: de.Srv.Project, Name: "admin", Kind: "key", Role: core.RoleAdmin}
	if err := de.svc.Stop(context.Background(), p, de.Srv.Project, runID); err != nil {
		t.Fatal(err)
	}
	if run := de.Wait(t, runID); run.Status != core.RunStopped {
		t.Fatalf("run %s: %s (%s), want stopped", run.ID, run.Status, run.StopReason)
	}
}

// slowJudge makes judge-1 answer yes after 10 seconds, so a drift run is still running for the next step.
func (de *driftEnv) slowJudge() {
	de.Rules(fakevendor.Rule{Model: "judge-1", Reply: fakevendor.Reply{Delay: 10 * time.Second,
		Text: `{"helpful": {"reason": "answers it", "choice": "yes"}}`}})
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

// putJudgeModel writes model name as the drift and calibration envs write it (evaltest.Env.Model with price 3 and 6
// and json_schema: chat, one entry at fake-a sending its name) after edit.
func putJudgeModel(t *testing.T, e *evaltest.Env, name string, edit func(*core.ModelSpec)) {
	t.Helper()
	spec := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Capabilities: core.Capabilities{JSONSchema: true},
		Price: core.Price{Input: 3, Output: 6}, Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: name}}}}}
	edit(&spec)
	e.Put(t, core.KindModel, name, spec)
}

// thinkHigh asks for thinking level high at the model's entry at fake-a: what a call there is sent changes, so a judge
// on the model answers differently. Its calls still name the same vendor model, so the fake vendor's rules match.
func thinkHigh(s *core.ModelSpec) { s.Route[0].Vendors[0].Reasoning = core.ThinkingHigh }

// thinkHighReason is the demotion's reason after thinkHigh on judge-1.
const thinkHighReason = "model judge-1 changed: the thinking level at fake-a is now high"

// TestJudgeTrustSurvivesLimitsPriceAndUndo: writes of the judge's model that change neither what a call sends nor
// which models may answer (new limits, a new price) keep the judge at gate, and so does the undo of either. The
// status reads gate before the demote loop runs; the round then carries the calibration to the model's new version,
// with its run, status and metrics and no change row, so a run that copies the new version counts the judge, and the
// judge's page keeps the time its calibration run measured it.
func TestJudgeTrustSurvivesLimitsPriceAndUndo(t *testing.T) {
	ctx := context.Background()
	de := newDriftEnv(t)
	limits := func(s *core.ModelSpec) {
		s.Route[0].Vendors[0].Limits = core.Limits{Concurrency: 2, RPM: 60, TPM: 10000}
	}
	price := func(s *core.ModelSpec) {
		s.Price = core.Price{Input: 3, Output: 7, SourceURL: "https://example.com/judge-1", AsOf: "2026-12-01"}
	}
	undo := func(t *testing.T) {
		t.Helper()
		last, err := de.Srv.Store.ListChanges(ctx, de.Srv.Project, core.KindModel, "judge-1", 0, 1)
		if err != nil || len(last) != 1 {
			t.Fatalf("the model's last change: %v %v", last, err)
		}
		resp, out := de.Srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", last[0].ID), "", core.HeaderReason, "undo")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("undo change %d: %d %s", last[0].ID, resp.StatusCode, out)
		}
	}
	for _, step := range []struct {
		name  string
		write func(t *testing.T)
	}{
		{"new limits", func(t *testing.T) { putJudgeModel(t, de.Env, "judge-1", limits) }},
		{"undo of the limits", undo},
		{"new price", func(t *testing.T) { putJudgeModel(t, de.Env, "judge-1", price) }},
		{"undo of the price", undo},
	} {
		step.write(t)
		obj, err := de.Srv.Store.GetObject(ctx, de.Srv.Project, core.KindModel, "judge-1")
		if err != nil {
			t.Fatal(err)
		}
		if ans := de.answer(t); ans.Status != core.JudgeGate || ans.Reason != "" {
			t.Fatalf("after the %s, before a round: %s %q, want gate", step.name, ans.Status, ans.Reason)
		}
		de.demote(t)
		cal := de.answer(t).Calibration
		if cal.Status != core.JudgeGate || cal.JudgeModelVersion != obj.Version || cal.RunID != de.first.RunID ||
			!reflect.DeepEqual(cal.Metrics, de.first.Metrics) {
			t.Fatalf("after the %s: calibration %+v, want gate carried to model version %d with run %s", step.name, cal, obj.Version, de.first.RunID)
		}
		run := &core.EvalRun{Project: de.Srv.Project, Specs: core.RunSpecs{Judges: map[string]core.RunJudge{"helpful": {
			Version: cal.JudgeVersion, Spec: helpfulJudge(), RubricVersion: cal.RubricVersion,
			ModelVersions: map[string]int64{"judge-1": obj.Version}}}}}
		if status, why, err := evalgate.JudgeStatus(ctx, de.Srv.Store, run, "helpful"); err != nil || status != core.JudgeGate || why != "" {
			t.Fatalf("after the %s: a run on model version %d reads the judge %s %q %v, want gate", step.name, obj.Version, status, why, err)
		}
		de.demoteNothing(t)
	}
	if rows := de.statusRows(t); len(rows) != 1 {
		t.Fatalf("%d judge_status rows, want only the calibration's", len(rows))
	}
	tr := de.overview(t, "helpful").Trust
	if !tr.Counts || tr.CalibratedAt == nil || !tr.CalibratedAt.Equal(de.first.CreatedAt) || tr.Run != de.first.RunID {
		t.Fatalf("the overview: %+v, want it to count, measured at %s by run %s", tr, de.first.CreatedAt, de.first.RunID)
	}
}

// TestJudgeTrustSurvivesAVendorRename: renaming the vendor of the judge's model writes the model again under the
// vendor's new name. The same vendor answers, so the judge stays at gate.
func TestJudgeTrustSurvivesAVendorRename(t *testing.T) {
	de := newDriftEnv(t)
	resp, out := de.Srv.Do(t, "POST", "/admin/v1/objects/vendor/fake-a/rename", `{"to":"fake-c"}`, core.HeaderReason, "a clearer name")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rename fake-a: %d %s", resp.StatusCode, out)
	}
	obj, err := de.Srv.Store.GetObject(context.Background(), de.Srv.Project, core.KindModel, "judge-1")
	if err != nil || obj.Version != de.first.JudgeModelVersion+1 {
		t.Fatalf("judge-1 after the rename: %+v %v, want it written once more", obj, err)
	}
	if ans := de.answer(t); ans.Status != core.JudgeGate {
		t.Fatalf("after the vendor rename, before a round: %s %q, want gate", ans.Status, ans.Reason)
	}
	de.demote(t)
	if ans := de.answer(t); ans.Status != core.JudgeGate || ans.Calibration.JudgeModelVersion != obj.Version {
		t.Fatalf("after the vendor rename: %s %q on model version %d, want gate on %d", ans.Status, ans.Reason,
			ans.Calibration.JudgeModelVersion, obj.Version)
	}
}

// TestDemoteOnVendorModel: a new vendor model id at a route entry changes which model answers. The judge reads
// uncalibrated at once, and the demote round demotes it, naming the change.
func TestDemoteOnVendorModel(t *testing.T) {
	de := newDriftEnv(t)
	putJudgeModel(t, de.Env, "judge-1", func(s *core.ModelSpec) { s.Route[0].Vendors[0].VendorModel = "judge-1-v2" })
	if ans := de.answer(t); ans.Status != core.JudgeUncalibrated || ans.Reason != "" {
		t.Fatalf("before a round: %s %q, want uncalibrated", ans.Status, ans.Reason)
	}
	de.demote(t)
	de.wantDemotion(t, "model judge-1 changed: the vendor model at fake-a is now judge-1-v2")
}

// TestDriftAgesFromTheMeasurement: a calibration carried to a new model version keeps the time its run measured the
// judge, so a write of the model's limits does not put the weekly drift check off.
func TestDriftAgesFromTheMeasurement(t *testing.T) {
	de := newDriftEnv(t)
	de.slowJudge()
	// The gate calibration and its run move 8 days back, as in TestDriftRetriesAStoppedCheckWeekly.
	de.exec(t, `UPDATE eval_calibrations SET created_at = created_at - interval '8 days' WHERE project = $1 AND judge = 'helpful'`)
	de.exec(t, `UPDATE eval_runs SET created_at = created_at - interval '8 days' WHERE project = $1 AND kind = 'calibration'`)
	putJudgeModel(t, de.Env, "judge-1", func(s *core.ModelSpec) { s.Route[0].Vendors[0].Limits = core.Limits{Concurrency: 2} })
	de.demote(t)
	if cals := de.calibrations(t); len(cals) != 2 || cals[0].RunID != de.first.RunID || time.Since(cals[0].CreatedAt) > time.Hour {
		t.Fatalf("calibrations %+v, want a copy carried now", cals)
	}
	run := de.drift(t, time.Now())
	if run == nil {
		t.Fatal("a round 8 days after the measurement started no run")
	}
	de.stop(t, run.ID)
}

func TestDemoteOnModelVersion(t *testing.T) {
	de := newDriftEnv(t)
	putJudgeModel(t, de.Env, "judge-1", thinkHigh) // what a call is sent: version 2
	de.demote(t)
	cal := de.wantDemotion(t, thinkHighReason)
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
	putJudgeModel(t, de.Env, "judge-1", thinkHigh)
	r := calRubric(10)
	r.Criteria[0].Choices = append(r.Criteria[0].Choices, core.Choice{Key: "partly", Score: 0.5})
	de.Put(t, core.KindRubric, "helpful", r)
	de.demote(t)
	cal := de.wantDemotion(t, thinkHighReason)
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
	putJudgeModel(t, de.Env, "judge-1", thinkHigh)
	de.demote(t)
	de.wantDemotion(t, thinkHighReason)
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

func TestDemotePanelNamesItsChangedModels(t *testing.T) {
	de := newDriftEnv(t, "judge-1", "judge-2")
	// New limits on judge-2 keep the panel at gate: the calibration moves to the new versions, with its run.
	putJudgeModel(t, de.Env, "judge-2", func(s *core.ModelSpec) { s.Route[0].Vendors[0].Limits = core.Limits{Concurrency: 2} })
	de.demote(t)
	if ans := de.answer(t); ans.Status != core.JudgeGate || ans.Calibration.RunID != de.first.RunID ||
		ans.Calibration.JudgeModelVersion != de.first.JudgeModelVersion+1 {
		t.Fatalf("after new limits on judge-2: %s %q, calibration %+v; want gate carried to the new versions", ans.Status, ans.Reason, ans.Calibration)
	}
	// Then what judge-2 is sent changes: it is compared with the version the calibration run copied.
	putJudgeModel(t, de.Env, "judge-2", thinkHigh)
	de.demote(t)
	de.wantDemotion(t, "model judge-2 changed: the thinking level at fake-a is now high")

	// Calibrated again, then its run cannot be read: the panel cannot be compared, and the judge is demoted.
	ans := de.calibrated(t)
	if ans.Status != core.JudgeGate {
		t.Fatalf("recalibrate: %s %q, want gate", ans.Status, ans.Reason)
	}
	de.exec(t, `UPDATE eval_runs SET specs = '"unreadable"' WHERE project = $1 AND id = $2`, ans.Calibration.RunID)
	putJudgeModel(t, de.Env, "judge-1", thinkHigh)
	de.demote(t)
	if ans := de.answer(t); ans.Status != core.JudgeAdvisory || ans.Reason != "panel models changed" {
		t.Fatalf("with its run unreadable: %s %q, want advisory %q", ans.Status, ans.Reason, "panel models changed")
	}
}

// TestDemoteRoundGoesOn: one judge's error is a Warn naming the project and the judge, and the round goes
// on to the next judges; a pairwise judge is left alone.
func TestDemoteRoundGoesOn(t *testing.T) {
	ctx := context.Background()
	de := newDriftEnv(t)
	pairwise := helpfulJudge()
	pairwise.Kind = core.JudgePairwise
	de.Put(t, core.KindJudge, "broken", helpfulJudge()) // sorts before helpful
	de.Put(t, core.KindJudge, "versus", pairwise)
	held := map[string]string{} // judge to the id of the gate calibration written for it
	for _, name := range []string{"broken", "versus"} {
		obj, err := de.Srv.Store.GetObject(ctx, de.Srv.Project, core.KindJudge, name)
		if err != nil {
			t.Fatal(err)
		}
		c := *de.first
		c.ID, c.Project, c.Judge, c.JudgeVersion, c.RunID = core.NewID(), de.Srv.Project, name, obj.Version, ""
		if err := de.Srv.Store.PutCalibration(ctx, c, "", nil); err != nil {
			t.Fatal(err)
		}
		held[name] = c.ID
	}
	de.exec(t, `UPDATE eval_calibrations SET metrics = '"unreadable"' WHERE project = $1 AND judge = 'broken'`)
	putJudgeModel(t, de.Env, "judge-1", thinkHigh)

	var logs bytes.Buffer
	if err := eval.DemoteRoundLogged(ctx, de.svc, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("demote round: %v", err)
	}
	warned := false
	for line := range strings.Lines(logs.String()) {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["level"] == "WARN" && rec["project"] == de.Srv.Project &&
			rec["judge"] == "broken" && strings.Contains(fmt.Sprint(rec["err"]), held["broken"]) {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("no Warn names the project, judge broken and its error:\n%s", logs.String())
	}
	de.wantDemotion(t, thinkHighReason)
	obj, err := de.Srv.Store.GetObject(ctx, de.Srv.Project, core.KindJudge, "versus")
	if err != nil {
		t.Fatal(err)
	}
	if cal, err := de.Srv.Store.LatestCalibration(ctx, de.Srv.Project, "versus", obj.Version); err != nil ||
		cal.ID != held["versus"] || cal.Status != core.JudgeGate {
		t.Fatalf("pairwise judge versus: %+v %v, want its calibration untouched", cal, err)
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

// TestDriftRetriesAStoppedCheckWeekly: a drift check that ends with no calibration, here stopped by a
// person, is not started again the next hour, only a week later.
func TestDriftRetriesAStoppedCheckWeekly(t *testing.T) {
	de := newDriftEnv(t)
	de.slowJudge()
	// The gate calibration and its run move 8 days back, so the rounds run on the clock the runs they start
	// are stamped with.
	de.exec(t, `UPDATE eval_calibrations SET created_at = created_at - interval '8 days' WHERE project = $1 AND judge = 'helpful'`)
	de.exec(t, `UPDATE eval_runs SET created_at = created_at - interval '8 days' WHERE project = $1 AND kind = 'calibration'`)

	now := time.Now()
	run := de.drift(t, now)
	if run == nil {
		t.Fatal("a round 8 days after the calibration started no run")
	}
	de.stop(t, run.ID)
	if again := de.drift(t, now.Add(time.Hour)); again != nil {
		t.Fatalf("a round an hour after a stopped drift check started run %s", again.ID)
	}
	again := de.drift(t, now.Add(8*24*time.Hour))
	if again == nil {
		t.Fatal("a round a week after a stopped drift check started no run")
	}
	de.stop(t, again.ID)
}

// TestDriftWaitsOnAPausedRun: a paused calibration run of the judge holds the drift check back, however
// old the run is.
func TestDriftWaitsOnAPausedRun(t *testing.T) {
	de := newDriftEnv(t)
	at := de.first.CreatedAt.Add(8 * 24 * time.Hour)
	de.exec(t, `UPDATE eval_runs SET status = 'paused' WHERE project = $1 AND id = $2`, de.first.RunID)
	if run := de.drift(t, at); run != nil {
		t.Fatalf("a round while the calibration run is paused started run %s", run.ID)
	}
	de.exec(t, `UPDATE eval_runs SET status = 'done' WHERE project = $1 AND id = $2`, de.first.RunID)
	de.driftDone(t, at)
}
