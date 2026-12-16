// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// The acceptance's calibration: 40 cases, small-1 answers BAD reply for [q12] and [q18] and GOOD reply
// otherwise; judge helpful on judge-1 answers yes for GOOD, no otherwise and not JSON for [q05]. People
// label the 34 dev outputs: no for c12, c14 and c18, yes for the rest.

// calHeldOut are the source cases of the labelled examples the label split holds out.
var calHeldOut = []string{"c04", "c06", "c07", "c08", "c10", "c12", "c13", "c17", "c18", "c19", "c21", "c22", "c24", "c26",
	"c29", "c30", "c35", "c36", "c38"}

// calRubric is rubric helpful with the calibration bar's min_labels.
func calRubric(minLabels int) core.RubricSpec {
	return core.RubricSpec{
		Criteria: []core.Criterion{{Name: "helpful", Question: "Does the reply answer what the customer asked?",
			Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}, Weight: 1}},
		Calibration: core.CalibrationBar{MinLabels: minLabels},
	}
}

// calPeople is the people's choice for the output of a source case.
func calPeople(source string) string {
	if source == "c12" || source == "c14" || source == "c18" {
		return "no"
	}
	return "yes"
}

// calReply is small-1's answer to a source case.
func calReply(source string) string {
	if source == "c12" || source == "c18" {
		return "BAD reply"
	}
	return "GOOD reply"
}

// calEnv is evaltest's env with the acceptance's rules, the change webhook on the fake vendor's
// /hook/changes, rubric helpful, judge helpful, dataset gold of 40 cases and suite judged.
type calEnv struct{ *evaltest.Env }

func newCalEnv(t *testing.T, minLabels int) *calEnv {
	t.Helper()
	e := evaltest.Start(t)
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(append(judgeRules(),
		fakevendor.Rule{Model: "small-1", Contains: "[q12]", Reply: fakevendor.Reply{Text: calReply("c12")}},
		fakevendor.Rule{Model: "small-1", Contains: "[q18]", Reply: fakevendor.Reply{Text: calReply("c18")}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)...)
	e.Put(t, core.KindSettings, "project", map[string]any{"change_webhook_url": e.Fake.URL + "/hook/changes"})
	e.Put(t, core.KindRubric, "helpful", calRubric(minLabels))
	e.Put(t, core.KindJudge, "helpful", helpfulJudge())
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(40)...)
	e.Suite(t, "judged", "gold", core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"})
	return &calEnv{e}
}

// devIDs answers the 34 dev cases of gold.
func calDevIDs(t *testing.T) []string {
	t.Helper()
	var ids []string
	for i := 1; i <= 40; i++ {
		if id := fmt.Sprintf("c%02d", i); core.CaseSplit(id) == core.SplitDev {
			ids = append(ids, id)
		}
	}
	if len(ids) != 34 {
		t.Fatalf("%d dev cases, want 34", len(ids))
	}
	return ids
}

// judgeRun runs suite judged on gold's dev side.
func (ce *calEnv) judgeRun(t *testing.T) *core.EvalRun {
	t.Helper()
	run := ce.Run(t, core.StartRun{Suite: "judged", Candidates: []string{"variant:default"}, Split: core.SplitDev})
	if run.Status != core.RunDone {
		t.Fatalf("judge run %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	return run
}

// do sends a request with the admin key and answers the status and body.
func (ce *calEnv) do(t *testing.T, method, path, body string) (int, []byte) {
	t.Helper()
	resp, out := ce.Srv.Do(t, method, path, body)
	return resp.StatusCode, out
}

// labelThroughQueue enqueues the run's outputs and labels each one through the label routes, as a person.
func (ce *calEnv) labelThroughQueue(t *testing.T, runID string) {
	t.Helper()
	status, out := ce.do(t, "POST", "/admin/v1/eval/labels/enqueue", `{"rubric":"helpful","run":"`+runID+`"}`)
	var res api.EnqueueLabelsResult
	if status != http.StatusOK || json.Unmarshal(out, &res) != nil || res.Added != 34 {
		t.Fatalf("enqueue: %d %s, want 34 added", status, out)
	}
	for n := 0; ; n++ {
		status, out := ce.do(t, "POST", "/admin/v1/eval/labels/next", `{"rubric":"helpful"}`)
		var next struct {
			Item *core.LabelTask `json:"item"`
		}
		if status != http.StatusOK || json.Unmarshal(out, &next) != nil {
			t.Fatalf("next: %d %s", status, out)
		}
		if next.Item == nil {
			if n != 34 {
				t.Fatalf("%d outputs labelled, want 34", n)
			}
			return
		}
		body := `{"choices":{"helpful":"` + calPeople(next.Item.CaseID) + `"}}`
		if status, out := ce.do(t, "POST", "/admin/v1/eval/labels/"+next.Item.ID+"/submit", body); status != http.StatusOK {
			t.Fatalf("submit %s: %d %s", next.Item.CaseID, status, out)
		}
	}
}

// putLabels writes the 34 labelled examples straight into labels.helpful, shaped as a submit shapes
// them: one person's label in Expected, the source case in Meta.SourceCase and the output as Recorded.
func (ce *calEnv) putLabels(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	st, project := ce.Srv.Store, ce.Srv.Project
	audit := core.Audit{Reason: "label helpful", Actor: "ana@example.com", ActorKind: "user"}
	if _, _, err := st.CreateDataset(ctx, project, core.Dataset{Name: core.LabelsDataset("helpful"), Kind: core.DatasetLabels,
		Rubric: "helpful"}, audit, false); err != nil {
		t.Fatal(err)
	}
	var examples []core.Case
	for _, id := range calDevIDs(t) {
		n := strings.TrimPrefix(id, "c")
		c := evaltest.Case("x-"+id, "[q"+n+"] question "+n)
		c.Recorded = &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: calReply(id)}}}
		c.Expected, _ = json.Marshal([]core.CaseLabel{{Labeler: "ana@example.com", Choices: map[string]string{"helpful": calPeople(id)},
			At: time.Now().UTC()}})
		c.Meta.SourceCase = id
		examples = append(examples, c)
	}
	if _, _, err := st.PutCases(ctx, ce.Keys(), project, core.LabelsDataset("helpful"), examples, audit, false); err != nil {
		t.Fatal(err)
	}
}

// calibrate posts the calibrate route of judge and answers the status and body.
func (ce *calEnv) calibrate(t *testing.T, judge string) (int, []byte) {
	t.Helper()
	return ce.do(t, "POST", "/admin/v1/eval/judges/"+judge+"/calibrate", "")
}

// calibrated posts the calibrate route of judge helpful, wants 201 and answers the calibration answer.
func (ce *calEnv) calibrated(t *testing.T) api.CalibrationAnswer {
	t.Helper()
	status, out := ce.calibrate(t, "helpful")
	var ans api.CalibrationAnswer
	if status != http.StatusCreated || json.Unmarshal(out, &ans) != nil || ans.Calibration == nil {
		t.Fatalf("calibrate: %d %s, want 201 with a calibration", status, out)
	}
	return ans
}

// statusRows answers the judge_status change rows of judge helpful, newest first.
func (ce *calEnv) statusRows(t *testing.T) []core.Change {
	t.Helper()
	rows, err := ce.Srv.Store.ListChanges(context.Background(), ce.Srv.Project, core.KindJudgeStatus, "helpful", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// sources answers the source case of each labelled example, by its id.
func (ce *calEnv) sources(t *testing.T) map[string]string {
	t.Helper()
	cases, _, err := ce.Srv.Store.ListCases(context.Background(), ce.Keys(), ce.Srv.Project, core.LabelsDataset("helpful"), core.CaseFilter{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, c := range cases {
		out[c.ID] = c.Meta.SourceCase
	}
	return out
}

func wantOne(t *testing.T, what string, p *float64) {
	t.Helper()
	if p == nil || *p != 1 {
		t.Errorf("%s %v, want 1", what, p)
	}
}

func TestCalibrateAcceptanceNumbers(t *testing.T) {
	ce := newCalEnv(t, 10)

	// Step 1: a judge with no calibration is uncalibrated.
	var before api.CalibrationAnswer
	if err := json.Unmarshal([]byte(ce.Srv.MustCLI(t, "judge", "status", "helpful", "--json")), &before); err != nil ||
		before.Status != core.JudgeUncalibrated || before.Calibration != nil {
		t.Fatalf("judge status before: %+v %v, want uncalibrated", before, err)
	}

	ce.labelThroughQueue(t, ce.judgeRun(t).ID)
	ans := ce.calibrated(t)
	cal := ans.Calibration
	if ans.Status != core.JudgeGate || cal.Status != core.JudgeGate || ans.Reason != "" || ans.Version != before.Version ||
		ans.MinLabels != 10 || ans.MinKappa != 0.6 || len(ans.History) != 1 || ans.History[0].ID != cal.ID {
		t.Fatalf("answer %+v, want gate", ans)
	}
	m := cal.Metrics
	if len(m.Criteria) != 1 || m.Criteria[0].Criterion != "helpful" || m.Criteria[0].HeldOut != 19 {
		t.Fatalf("criteria %+v, want helpful with 19 held out", m.Criteria)
	}
	c := m.Criteria[0]
	wantOne(t, "kappa", c.Kappa)
	wantOne(t, "kappa lower", c.KappaLower)
	wantOne(t, "kappa upper", c.KappaUpper)
	wantOne(t, "accuracy", c.Accuracy)
	if fmt.Sprint(c.Confusion) != "[[17 0] [0 2]]" {
		t.Errorf("confusion %v, want [[17 0] [0 2]]", c.Confusion)
	}
	if m.Dev != (core.CalibrationDev{Pairs: 14, Disagreements: 1, GraderErrors: 1}) {
		t.Errorf("dev %+v, want 14 pairs, 1 disagreement, 1 grader error", m.Dev)
	}
	if m.PeopleAlpha != nil || m.PeopleItems != 0 || m.Bias.SameFamily != nil || m.Bias.FlipRate != nil ||
		!slices.Equal(m.ChoiceKeys["helpful"], []string{"yes", "no"}) {
		t.Errorf("people alpha %v over %d, same family %v, flip rate %v, choice keys %v", m.PeopleAlpha, m.PeopleItems,
			m.Bias.SameFamily, m.Bias.FlipRate, m.ChoiceKeys)
	}
	if m.Bias.LengthCorrDiff == nil || *m.Bias.LengthCorrDiff != 0 {
		t.Errorf("length correlation difference %v, want 0: the judge agrees with people", m.Bias.LengthCorrDiff)
	}
	if cal.Judge != "helpful" || cal.JudgeVersion != ans.Version || cal.RubricVersion == 0 || cal.JudgeModelVersion == 0 || cal.RunID == "" {
		t.Errorf("calibration %+v", cal)
	}

	// The calibration run planned the 34 examples by the label split: the 19 held out, and on dev the
	// disagreement is c14's and the grader error c05's.
	src := ce.sources(t)
	var held []string
	for _, r := range ce.Results(t, cal.RunID) {
		source := src[r.CaseID]
		if r.Split == core.SplitHoldout {
			held = append(held, source)
		}
		if r.Candidate != core.CandidateRecorded || len(r.Scores) != 1 {
			t.Fatalf("result of %s: candidate %s, scores %+v", source, r.Candidate, r.Scores)
		}
		sc := r.Scores[0]
		switch {
		case source == "c05":
			if r.Split != core.SplitDev || sc.State != core.StateGraderError {
				t.Errorf("c05: split %s, score %+v; want a dev grader error", r.Split, sc)
			}
		case sc.Choice != calPeople(source) && source != "c14", source == "c14" && (sc.Choice != "yes" || r.Split != core.SplitDev):
			t.Errorf("%s: the judge chose %q on %s", source, sc.Choice, r.Split)
		}
	}
	slices.Sort(held)
	if !slices.Equal(held, calHeldOut) {
		t.Errorf("held out %v, want %v", held, calHeldOut)
	}

	// One judge_status row, from uncalibrated to gate, by the system.
	rows := ce.statusRows(t)
	if len(rows) != 1 {
		t.Fatalf("%d judge_status rows, want 1", len(rows))
	}
	row := rows[0]
	var b, a map[string]string
	if json.Unmarshal(row.Before, &b) != nil || json.Unmarshal(row.After, &a) != nil {
		t.Fatalf("row %s -> %s does not decode", row.Before, row.After)
	}
	if b["status"] != core.JudgeUncalibrated || a["status"] != core.JudgeGate || a["calibration"] != cal.ID ||
		row.Actor != "evals" || row.ActorKind != "system" || row.Version != ans.Version || row.Reason != "calibration "+cal.ID {
		t.Fatalf("row %+v: %s -> %s", row, row.Before, row.After)
	}
	var audit struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(ce.Srv.MustCLI(t, "audit", "list", "--kind", "judge_status", "--json")), &audit); err != nil ||
		len(audit.Changes) != 1 || audit.Changes[0].ID != row.ID || audit.Changes[0].ActorKind != "system" {
		t.Fatalf("audit list --kind judge_status: %+v %v", audit.Changes, err)
	}

	// The change webhook received it.
	hook, ok := ce.Srv.Parts.Store.(*changehook.Store)
	if !ok {
		t.Fatalf("Parts.Store is %T, want the change webhook's store", ce.Srv.Parts.Store)
	}
	hook.Wait()
	resp, err := http.Get(ce.Fake.URL + "/_fake/requests?path=/hook/changes")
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
	if !slices.ContainsFunc(got.Requests, func(r struct {
		Body core.Change `json:"body"`
	}) bool {
		return r.Body.ID == row.ID && r.Body.Kind == core.KindJudgeStatus && r.Body.ActorKind == "system"
	}) {
		t.Fatalf("the webhook got %d changes, none the judge_status row %d", len(got.Requests), row.ID)
	}

	// The calibration answer reads the same through the status route.
	var after api.CalibrationAnswer
	if err := json.Unmarshal([]byte(ce.Srv.MustCLI(t, "judge", "status", "helpful", "--json")), &after); err != nil ||
		after.Status != core.JudgeGate || after.Calibration == nil || after.Calibration.ID != cal.ID {
		t.Fatalf("judge status after: %+v %v", after, err)
	}
}

func TestCalibrateRefusals(t *testing.T) {
	ce := newCalEnv(t, 10)
	ce.Put(t, core.KindJudge, "versus", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgePairwise, Model: "judge-1"})
	noLabels := "no labels for rubric helpful yet: label outputs in the app first"
	for _, c := range []struct {
		name, judge string
		status      int
		want        string
	}{
		{"a missing judge", "nobody", http.StatusNotFound, "nobody"},
		{"a pairwise judge", "versus", http.StatusBadRequest, "pairwise judges stay advisory: they are not calibrated yet"},
		{"no labels dataset", "helpful", http.StatusBadRequest, noLabels},
	} {
		status, out := ce.calibrate(t, c.judge)
		if status != c.status || !strings.Contains(string(out), c.want) {
			t.Errorf("%s: %d %s, want %d naming %q", c.name, status, out, c.status, c.want)
		}
	}
	// A labels dataset with no case is refused too.
	if _, _, err := ce.Srv.Store.CreateDataset(context.Background(), ce.Srv.Project, core.Dataset{Name: core.LabelsDataset("helpful"),
		Kind: core.DatasetLabels, Rubric: "helpful"}, core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}, false); err != nil {
		t.Fatal(err)
	}
	if status, out := ce.calibrate(t, "helpful"); status != http.StatusBadRequest || !strings.Contains(string(out), noLabels) {
		t.Errorf("an empty labels dataset: %d %s", status, out)
	}
	// Start refuses a calibration run with no judge.
	p := core.Principal{Project: ce.Srv.Project, Name: "admin", Kind: "key", Role: core.RoleAdmin}
	if _, err := ce.Srv.Parts.Evals.Start(context.Background(), p, core.StartRun{Kind: core.RunKindCalibration}); err == nil ||
		!strings.Contains(err.Error(), "judge is required") {
		t.Errorf("a calibration with no judge: %v", err)
	}
	runs, _, err := ce.Srv.Store.ListEvalRuns(context.Background(), ce.Srv.Project, core.RunFilter{Kind: core.RunKindCalibration})
	if err != nil || len(runs) != 0 {
		t.Errorf("%d calibration runs after refusals (%v), want none", len(runs), err)
	}
}

func TestCalibrateHoldoutOnly(t *testing.T) {
	ctx := context.Background()
	ce := newCalEnv(t, 10)
	ce.putLabels(t)
	p := core.Principal{Project: ce.Srv.Project, Name: "admin", Kind: "key", Role: core.RoleAdmin}
	started, err := ce.Srv.Parts.Evals.Start(ctx, p, core.StartRun{Kind: core.RunKindCalibration, Judge: "helpful", Split: core.SplitHoldout, Fresh: true})
	if err != nil {
		t.Fatal(err)
	}
	if started.Dataset != core.LabelsDataset("helpful") || started.Split != core.SplitHoldout || !started.Fresh ||
		len(started.Candidates) != 1 || started.Candidates[0].Raw != core.CandidateRecorded || started.Specs.Suite == nil ||
		started.Specs.Suite.ItemPass != 0.5 || started.Specs.Suite.Operation != "" || len(started.Specs.Suite.Scorers) != 1 ||
		!reflect.DeepEqual(started.Specs.Suite.Scorers[0], core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"}) {
		t.Fatalf("started %+v, suite %+v", started, started.Specs.Suite)
	}
	if rj, ok := started.Specs.Judges["helpful"]; !ok || rj.Version == 0 || rj.ModelVersions["judge-1"] == 0 || len(rj.Rubric.Criteria) != 1 {
		t.Fatalf("the run's judge %+v", started.Specs.Judges)
	}
	run := ce.Wait(t, started.ID)
	if run.Status != core.RunDone {
		t.Fatalf("run %s (%s), want done", run.Status, run.StopReason)
	}
	results := ce.Results(t, run.ID)
	src := ce.sources(t)
	var held []string
	for _, r := range results {
		if r.Split != core.SplitHoldout {
			t.Errorf("result of %s is %s, want holdout only", src[r.CaseID], r.Split)
		}
		held = append(held, src[r.CaseID])
	}
	slices.Sort(held)
	if !slices.Equal(held, calHeldOut) {
		t.Fatalf("planned %v, want %v", held, calHeldOut)
	}
	cals, err := ce.Srv.Store.ListCalibrations(ctx, ce.Srv.Project, "helpful", 0)
	if err != nil || len(cals) != 1 || cals[0].RunID != run.ID {
		t.Fatalf("calibrations %+v %v, want the run's", cals, err)
	}
	if m := cals[0].Metrics; m.Criteria[0].HeldOut != 19 || m.Dev != (core.CalibrationDev{}) || cals[0].Status != core.JudgeGate {
		t.Fatalf("held out %d, dev %+v, status %s", m.Criteria[0].HeldOut, m.Dev, cals[0].Status)
	}
}

// judgeCalls counts the requests the fake vendor received for judge-1.
func judgeCalls(t *testing.T, e *evaltest.Env) int {
	t.Helper()
	texts, _ := judgeRequests(t, e)
	return len(texts)
}

func TestCalibrateSameStatusNoChange(t *testing.T) {
	ce := newCalEnv(t, 10)
	ce.putLabels(t)
	first := ce.calibrated(t)
	calls := judgeCalls(t, ce.Env)
	if calls != 34 {
		t.Fatalf("the first calibration made %d judge calls, want 34", calls)
	}
	second := ce.calibrated(t)
	if first.Status != core.JudgeGate || second.Status != core.JudgeGate || second.Calibration.ID == first.Calibration.ID ||
		len(second.History) != 2 || second.History[0].ID != second.Calibration.ID || second.History[1].ID != first.Calibration.ID {
		t.Fatalf("first %+v, second %+v", first, second)
	}
	if rows := ce.statusRows(t); len(rows) != 1 {
		t.Fatalf("%d judge_status rows after two gate calibrations, want 1", len(rows))
	}
	// The second run is not fresh: it reuses the first's verdicts on the same outputs.
	if n := judgeCalls(t, ce.Env); n != calls {
		t.Fatalf("the second calibration made %d judge calls, want none", n-calls)
	}
}

func TestCalibrateEnqueuesWhenShort(t *testing.T) {
	ce := newCalEnv(t, 30)
	ce.putLabels(t)
	ce.judgeRun(t)
	ans := ce.calibrated(t)
	if ans.Status != core.JudgeAdvisory || ans.Reason != "criterion helpful: 19 of 30 held-out labels" || ans.MinLabels != 30 {
		t.Fatalf("answer %s %q (min labels %d), want advisory for 19 of 30", ans.Status, ans.Reason, ans.MinLabels)
	}
	status, out := ce.do(t, "GET", "/admin/v1/eval/labels", "")
	var queues struct {
		Queues []core.LabelQueue `json:"queues"`
	}
	if status != http.StatusOK || json.Unmarshal(out, &queues) != nil {
		t.Fatalf("label queues: %d %s", status, out)
	}
	if i := slices.IndexFunc(queues.Queues, func(q core.LabelQueue) bool { return q.Rubric == "helpful" }); i < 0 || queues.Queues[i].Pending != 34 {
		t.Fatalf("label queues %+v, want the judge run's 34 outputs pending on helpful", queues.Queues)
	}
	rows := ce.statusRows(t)
	if len(rows) != 1 || !strings.Contains(string(rows[0].After), `"advisory"`) {
		t.Fatalf("judge_status rows %+v, want one to advisory", rows)
	}
}

func TestGetCalibration(t *testing.T) {
	ce := newCalEnv(t, 10)
	get := func(judge string) (int, []byte, api.CalibrationAnswer) {
		t.Helper()
		status, out := ce.do(t, "GET", "/admin/v1/eval/judges/"+judge+"/calibration", "")
		var ans api.CalibrationAnswer
		if status == http.StatusOK {
			if err := json.Unmarshal(out, &ans); err != nil {
				t.Fatal(err)
			}
		}
		return status, out, ans
	}

	status, out, ans := get("helpful")
	if status != http.StatusOK || ans.Status != core.JudgeUncalibrated || ans.Judge != "helpful" || ans.Version == 0 ||
		!strings.Contains(string(out), `"calibration":null`) || !strings.Contains(string(out), `"history":[]`) ||
		strings.Contains(string(out), `"reason"`) || ans.MinLabels != 10 || ans.MinKappa != 0.6 {
		t.Fatalf("before: %d %s", status, out)
	}

	ce.putLabels(t)
	made := ce.calibrated(t)
	status, out, ans = get("helpful")
	if status != http.StatusOK || ans.Status != core.JudgeGate || ans.Calibration == nil || ans.Calibration.ID != made.Calibration.ID ||
		len(ans.History) != 1 || ans.History[0].ID != made.Calibration.ID {
		t.Fatalf("after: %d %s", status, out)
	}

	// A new version of the judge's model makes the calibration stale: the judge reads uncalibrated.
	ce.Model(t, "judge-1", 4, 8, core.Capabilities{JSONSchema: true})
	status, out, ans = get("helpful")
	if status != http.StatusOK || ans.Status != core.JudgeUncalibrated || ans.Calibration == nil || ans.Calibration.ID != made.Calibration.ID {
		t.Fatalf("after a model change: %d %s", status, out)
	}

	if status, out, _ := get("nobody"); status != http.StatusNotFound {
		t.Fatalf("a missing judge: %d %s, want 404", status, out)
	}
}

func TestCalibrateAnswersTheRunWithoutACalibration(t *testing.T) {
	ce := newCalEnv(t, 10)
	// A run cap below one judge call's estimate: the run stops on its first call, with no calibration.
	ce.Put(t, core.KindSettings, "project", map[string]any{"change_webhook_url": ce.Fake.URL + "/hook/changes",
		"tests": map[string]any{"run_cap_usd": 0.00001}})
	ce.putLabels(t)
	status, out := ce.calibrate(t, "helpful")
	var run core.EvalRun
	if status != http.StatusAccepted || json.Unmarshal(out, &run) != nil || run.Kind != core.RunKindCalibration ||
		run.Status != core.RunStopped || run.StopReason != core.StopBudget {
		t.Fatalf("calibrate: %d %s, want 202 with the run stopped by its budget", status, out)
	}
	if cals, err := ce.Srv.Store.ListCalibrations(context.Background(), ce.Srv.Project, "helpful", 0); err != nil || len(cals) != 0 {
		t.Fatalf("calibrations %+v %v, want none", cals, err)
	}
	if rows := ce.statusRows(t); len(rows) != 0 {
		t.Fatalf("%d judge_status rows, want none", len(rows))
	}
	printed := ce.Srv.MustCLI(t, "judge", "calibrate", "helpful")
	if !strings.HasPrefix(printed, "calibration run ") || !strings.HasSuffix(printed, " is stopped\n  stop reason: budget\nnext: bobr judge status helpful\n") {
		t.Fatalf("judge calibrate printed %q", printed)
	}
}

// TestCalibrateFollowsACalibrationGoing: while a calibration of judge helpful is running or paused, Calibrate answers
// 202 with that run and starts no second one, so the judge's calls are not paid for twice.
func TestCalibrateFollowsACalibrationGoing(t *testing.T) {
	ce := newCalEnv(t, 10)
	ce.putLabels(t)
	ctx, st := context.Background(), ce.Srv.Store
	// A client run: the server's executor never picks it up, so it stays as written.
	going := &core.EvalRun{ID: core.NewID(), Project: ce.Srv.Project, Kind: core.RunKindCalibration, Split: core.SplitDev, Repeats: 1,
		Executor: core.ExecutorClient, Status: core.RunRunning, CapUSD: 1, CreatedBy: "admin", CreatedByKind: "key",
		Specs: core.RunSpecs{Judges: map[string]core.RunJudge{"helpful": {Version: 1}}}}
	if err := st.CreateRun(ctx, going); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{core.RunRunning, core.RunPaused} {
		if status != going.Status {
			from := going.Status
			going.Status = status
			if err := st.UpdateRun(ctx, going, from); err != nil {
				t.Fatal(err)
			}
		}
		code, out := ce.calibrate(t, "helpful")
		var run core.EvalRun
		if code != http.StatusAccepted || json.Unmarshal(out, &run) != nil || run.ID != going.ID || run.Status != status {
			t.Fatalf("calibrate while a calibration is %s: %d %s, want 202 with run %s", status, code, out, going.ID)
		}
		runs, _, err := st.ListEvalRuns(ctx, ce.Srv.Project, core.RunFilter{Kind: core.RunKindCalibration})
		if err != nil || len(runs) != 1 {
			t.Fatalf("calibration runs while one is %s: %d %v, want 1", status, len(runs), err)
		}
	}
}

// TestCalibrateStartsPastAnotherVersionsCalibration: a calibration paused on an older version of judge helpful, or
// running on another judge, does not stop Calibrate: it measures the judge as it is now, and the new version gets
// its own calibration.
func TestCalibrateStartsPastAnotherVersionsCalibration(t *testing.T) {
	ce := newCalEnv(t, 10)
	ce.putLabels(t)
	ctx, st := context.Background(), ce.Srv.Store
	// Client runs: the server's executor never picks them up, so they stay as written.
	client := func(judge string, version int64, status string) *core.EvalRun {
		t.Helper()
		r := &core.EvalRun{ID: core.NewID(), Project: ce.Srv.Project, Kind: core.RunKindCalibration, Split: core.SplitDev, Repeats: 1,
			Executor: core.ExecutorClient, Status: core.RunRunning, CapUSD: 1, CreatedBy: "admin", CreatedByKind: "key",
			Specs: core.RunSpecs{Judges: map[string]core.RunJudge{judge: {Version: version}}}}
		if err := st.CreateRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		if status != r.Status {
			r.Status = status
			if err := st.UpdateRun(ctx, r, core.RunRunning); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	old := client("helpful", 1, core.RunPaused)
	other := client("tone", 2, core.RunRunning)
	j := helpfulJudge()
	j.MaxTokens = 500
	ce.Put(t, core.KindJudge, "helpful", j)

	ans := ce.calibrated(t)
	if ans.Version != 2 || ans.Calibration.JudgeVersion != 2 || ans.Calibration.RunID == old.ID || ans.Calibration.RunID == other.ID {
		t.Errorf("calibrate helpful v2 past a paused v1 calibration and another judge's: %+v, want a calibration of v2 from a new run",
			ans.Calibration)
	}
}

// TestFinishedRunKeepsItsJudgeAcrossARename: a finished run of suite judged that read judge helpful at gate still
// reads it at gate, and counts its score, after helpful is renamed to kind-judge and after it is renamed back. The
// same run read as one still going reads the renamed judge as uncalibrated, as before.
func TestFinishedRunKeepsItsJudgeAcrossARename(t *testing.T) {
	ce := newCalEnv(t, 10)
	ce.putLabels(t)
	if ans := ce.calibrated(t); ans.Status != core.JudgeGate {
		t.Fatalf("calibrated helpful: %s %q, want gate", ans.Status, ans.Reason)
	}
	run := ce.judgeRun(t)
	if run.FinishedAt == nil {
		t.Fatalf("judge run %s has no finish time", run.ID)
	}
	going := *run
	going.FinishedAt = nil
	ctx, st, project := context.Background(), ce.Srv.Store, ce.Srv.Project
	read := func(when string, r *core.EvalRun, want string) {
		t.Helper()
		status, _, err := evalgate.JudgeStatus(ctx, st, r, "helpful")
		count, _, cerr := evalgate.JudgesCount(ctx, st, r)
		if err != nil || cerr != nil || status != want || count != (want == core.JudgeGate) {
			t.Errorf("%s: judge %s, its score counts %v (%v %v), want %s", when, status, count, err, cerr, want)
		}
	}
	rename := func(from, to string) {
		t.Helper()
		judge, err := st.GetObject(ctx, project, core.KindJudge, from)
		if err != nil {
			t.Fatal(err)
		}
		suite, err := st.GetObject(ctx, project, core.KindSuite, "judged")
		if err != nil {
			t.Fatal(err)
		}
		spec := json.RawMessage(strings.Replace(string(suite.Spec), `"judge":"`+from+`"`, `"judge":"`+to+`"`, 1))
		if string(spec) == string(suite.Spec) {
			t.Fatalf("suite judged names no judge %s: %s", from, suite.Spec)
		}
		audit := func(kind core.Kind, name, renameFrom string, spec json.RawMessage) core.PutObject {
			return core.PutObject{Project: project, Kind: kind, Name: name, RenameFrom: renameFrom, Spec: spec, Reason: "test",
				Actor: "admin", ActorKind: "key"}
		}
		if _, _, err := st.PutMany(ctx, []core.PutObject{audit(core.KindJudge, to, from, judge.Spec),
			audit(core.KindSuite, "judged", "", spec)}); err != nil {
			t.Fatalf("rename judge %s to %s: %v", from, to, err)
		}
	}

	read("before the rename", run, core.JudgeGate)
	read("before the rename, still going", &going, core.JudgeGate)
	rename("helpful", "kind-judge")
	read("after the rename", run, core.JudgeGate)
	read("after the rename, still going", &going, core.JudgeUncalibrated)
	rename("kind-judge", "helpful")
	read("after renaming back", run, core.JudgeGate)
}

// raceStore writes the calibration other, with its change row, right before the first calibration written
// through it: another calibrate of the judge that ended between this one's status read and its write.
type raceStore struct {
	core.Store
	other       core.Calibration
	otherChange *core.Change
	raced       bool
}

func (s *raceStore) PutCalibration(ctx context.Context, c core.Calibration, prev string, change *core.Change) error {
	if !s.raced {
		s.raced = true
		if err := s.Store.PutCalibration(ctx, s.other, prev, s.otherChange); err != nil {
			return err
		}
	}
	return s.Store.PutCalibration(ctx, c, prev, change)
}

// Two calibrations of one judge end together and read the same status, gate: the one that writes second
// reads again, so its change row starts from the status the first left (advisory), and the audit trail
// ends at the status the judge has.
func TestCalibrationReadsTheStatusAgainAfterARace(t *testing.T) {
	ctx := context.Background()
	ce := newCalEnv(t, 10)
	ce.putLabels(t)
	first := ce.calibrated(t)
	if first.Status != core.JudgeGate {
		t.Fatalf("the first calibration: %s, want gate", first.Status)
	}
	stored, err := ce.Srv.Store.LatestCalibration(ctx, ce.Srv.Project, "helpful", first.Version)
	if err != nil {
		t.Fatal(err)
	}
	run, err := ce.Srv.Store.GetEvalRun(ctx, ce.Srv.Project, stored.RunID)
	if err != nil {
		t.Fatal(err)
	}
	other, ours := *stored, *stored
	other.ID, other.Status, other.Reason = core.NewID(), core.JudgeAdvisory, "criterion helpful: kappa lower bound 0.40 is below 0.60"
	ours.ID = core.NewID()
	b, _ := json.Marshal(map[string]string{"status": core.JudgeGate})
	a, _ := json.Marshal(map[string]string{"status": other.Status, "reason": other.Reason, "calibration": other.ID})
	st := &raceStore{Store: ce.Srv.Store, other: other, otherChange: &core.Change{Project: ce.Srv.Project, Kind: core.KindJudgeStatus,
		Name: "helpful", Version: other.JudgeVersion, Before: b, After: a, Reason: "calibration " + other.ID, Actor: "evals", ActorKind: "system"}}
	svc := eval.WithStoreForTest(ce.Srv.Parts.Evals.(*eval.Service), st)
	if err := eval.WriteCalibrationForTest(ctx, svc, run, ours); err != nil {
		t.Fatal(err)
	}
	if latest, err := ce.Srv.Store.LatestCalibration(ctx, ce.Srv.Project, "helpful", first.Version); err != nil || latest.ID != ours.ID {
		t.Fatalf("latest: %+v %v, want ours %s", latest, err, ours.ID)
	}
	var moves []string
	for _, row := range ce.statusRows(t) {
		var before, after struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(row.Before, &before) != nil || json.Unmarshal(row.After, &after) != nil {
			t.Fatalf("row %d: %s %s", row.ID, row.Before, row.After)
		}
		moves = append(moves, before.Status+" -> "+after.Status)
	}
	want := []string{"advisory -> gate", "gate -> advisory", "uncalibrated -> gate"}
	if !slices.Equal(moves, want) {
		t.Fatalf("judge_status rows, newest first: %v, want %v", moves, want)
	}
}

// callReadStore counts the ledger reads of single rows and pages, and with fail fails them.
type callReadStore struct {
	core.Store
	fail  bool
	reads int
}

func (s *callReadStore) GetCall(ctx context.Context, project, id string) (*core.CallRow, error) {
	s.reads++
	if s.fail {
		return nil, errors.New("the ledger cannot be reached")
	}
	return s.Store.GetCall(ctx, project, id)
}

func (s *callReadStore) ListCalls(ctx context.Context, project string, f core.CallFilter) ([]core.CallRow, string, error) {
	s.reads++
	if s.fail {
		return nil, "", errors.New("the ledger cannot be reached")
	}
	return s.Store.ListCalls(ctx, project, f)
}

// The same-family check reads the ledger twice at most, however many examples name a call: true when a
// call's family is the judge model's, false when the ledger holds the calls but none is, null when it holds
// none of them or cannot be read, which never fails the calibration.
func TestSameFamilyReadsTheLedgerInOneGo(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 0, 0)
	family := func(name, fam string) {
		le.Put(t, core.KindModel, name, core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Family: fam,
			Price: core.Price{Input: 1, Output: 2}, Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: name}}}}})
	}
	family("small-1", "fam-a")
	family("judge-1", "fam-a")
	family("judge-2", "fam-b")
	ids := le.calls(t, "support.reply", 3)
	for range 197 {
		ids = append(ids, core.NewID()) // examples whose calls the ledger no longer holds
	}
	svc := le.Srv.Parts.Evals.(*eval.Service)
	for _, c := range []struct {
		name  string
		judge core.JudgeSpec
		ids   []string
		fail  bool
		want  string
	}{
		{"the candidate's family", core.JudgeSpec{Model: "judge-1"}, ids, false, "true"},
		{"a panel with the candidate's family", core.JudgeSpec{Panel: []string{"judge-2", "judge-1"}}, ids, false, "true"},
		{"another family", core.JudgeSpec{Model: "judge-2"}, ids, false, "false"},
		{"calls the ledger does not hold", core.JudgeSpec{Model: "judge-1"}, ids[3:], false, "null"},
		{"a ledger that cannot be read", core.JudgeSpec{Model: "judge-1"}, ids, true, "null"},
	} {
		st := &callReadStore{Store: le.Srv.Store, fail: c.fail}
		got := eval.SameFamilyForTest(ctx, eval.WithStoreForTest(svc, st), le.Srv.Project, c.judge, c.ids)
		answer := "null"
		if got != nil {
			answer = fmt.Sprint(*got)
		}
		if answer != c.want || st.reads > 2 {
			t.Errorf("%s: same family %s after %d ledger reads, want %s after 2 at most", c.name, answer, st.reads, c.want)
		}
	}
}
