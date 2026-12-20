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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/signin"
)

// helpfulScorer is the suite's judge scorer.
var helpfulScorer = core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"}

// helpfulRubric is rubric helpful: criterion helpful (yes 1, no 0) and code invented_fact.
func helpfulRubric(share float64) core.RubricSpec {
	return core.RubricSpec{
		Criteria: []core.Criterion{{Name: "helpful", Question: "Does the reply help?",
			Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}},
		Codes:       []core.Code{{Key: "invented_fact", Description: "states a fact the input does not hold"}},
		Calibration: core.CalibrationBar{DoubleLabelShare: share},
	}
}

// fakeJudge stands in for the judge scorer type, which another task builds: judge helpful answers
// yes when the output holds GOOD, else no.
type fakeJudge struct{ spec core.ScorerSpec }

func (j fakeJudge) Score(_ context.Context, x *eval.Exec, _ *eval.Item, out *core.Response) (eval.Scored, error) {
	rj := x.Run.Specs.Judges[j.spec.Judge]
	choice, v := "no", 0.0
	if out != nil && len(out.Content) > 0 && strings.Contains(out.Content[0].Text, "GOOD") {
		choice, v = "yes", 1
	}
	value := v
	return eval.Scored{State: core.StateScored, Value: v, Scores: []core.Score{{Name: j.spec.Name, Criterion: "helpful",
		Source: core.ScoreSourceJudge, Rubric: rj.Spec.Rubric, RubricVersion: rj.RubricVersion, Judge: j.spec.Judge,
		JudgeVersion: rj.Version, State: core.StateScored, Choice: choice, Value: &value, Reason: "fake judge"}}}, nil
}

// labelEnv is evaltest's env with rubric helpful, judge helpful on model judge-1, dataset gold, suite
// smoke judged by helpful, a change key, and a done run of smoke when gold has cases.
type labelEnv struct {
	*evaltest.Env
	change string
	run    *core.EvalRun
}

// newLabelEnv starts a labelEnv with n cases (c02 asks [q02], which small-1 answers BAD reply) and the
// rubric's double label share.
func newLabelEnv(t *testing.T, n int, share float64, tweaks ...func(*api.Parts)) *labelEnv {
	t.Helper()
	eval.SwapScorer(t, core.ScorerJudge, func(_ *eval.Exec, spec core.ScorerSpec) (eval.Scorer, error) { return fakeJudge{spec}, nil })
	e := evaltest.Start(t, tweaks...)
	e.Rules(smokeRules()...)
	e.Model(t, "judge-1", 1, 2, core.Capabilities{})
	e.Put(t, core.KindRubric, "helpful", helpfulRubric(share))
	e.Put(t, core.KindJudge, "helpful", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "judge-1"})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(n)...)
	e.Suite(t, "smoke", "gold", helpfulScorer)
	le := &labelEnv{Env: e, change: labelKey(t, e, "labels-change", core.RoleChange)}
	if n > 0 {
		le.run = le.smokeRun(t)
	}
	return le
}

// labelKey creates a key of role and answers it.
func labelKey(t *testing.T, e *evaltest.Env, name string, role core.Role4Key) string {
	t.Helper()
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(e.Srv.MustCLI(t, "key", "create", name, "--role", string(role), "--json")), &out); err != nil || out.Key == "" {
		t.Fatalf("create %s key %s: %v", role, name, err)
	}
	return out.Key
}

func (le *labelEnv) smokeRun(t *testing.T) *core.EvalRun {
	t.Helper()
	run := le.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	if run.Status != core.RunDone {
		t.Fatalf("run %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	return run
}

// do sends a request with key ("" for the admin key) and answers the status and body.
func (le *labelEnv) do(t *testing.T, key, method, path, body string) (int, []byte) {
	t.Helper()
	var header []string
	if key != "" {
		header = []string{"Authorization", "Bearer " + key}
	}
	resp, out := le.Srv.Do(t, method, path, body, header...)
	return resp.StatusCode, out
}

// enqueue posts body to the enqueue route with the change key and answers its counts; want is the status.
func (le *labelEnv) enqueue(t *testing.T, body string, want int) (api.EnqueueLabelsResult, []byte) {
	t.Helper()
	status, out := le.do(t, le.change, "POST", "/admin/v1/eval/labels/enqueue", body)
	if status != want {
		t.Fatalf("enqueue %s: %d %s, want %d", body, status, out, want)
	}
	var res api.EnqueueLabelsResult
	if status == http.StatusOK {
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatal(err)
		}
	}
	return res, out
}

func (le *labelEnv) enqueueRun(t *testing.T, runID string) api.EnqueueLabelsResult {
	t.Helper()
	res, _ := le.enqueue(t, `{"rubric":"helpful","run":"`+runID+`"}`, http.StatusOK)
	return res
}

func (le *labelEnv) enqueueCalls(t *testing.T, op string, want int) (api.EnqueueLabelsResult, []byte) {
	t.Helper()
	since := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	return le.enqueue(t, `{"rubric":"helpful","calls":{"operation":"`+op+`","since":"`+since+`"}}`, want)
}

// next takes the next item of rubric helpful with key and answers it; nil for {"item": null}.
func (le *labelEnv) next(t *testing.T, key string) *core.LabelTask {
	t.Helper()
	status, out := le.do(t, key, "POST", "/admin/v1/eval/labels/next", `{"rubric":"helpful"}`)
	if status != http.StatusOK {
		t.Fatalf("next: %d %s", status, out)
	}
	var ans struct {
		Item *core.LabelTask `json:"item"`
	}
	if err := json.Unmarshal(out, &ans); err != nil {
		t.Fatal(err)
	}
	return ans.Item
}

// submit submits body on item with key and answers the judge's choice.
func (le *labelEnv) submit(t *testing.T, key, item, body string) *api.JudgeChoice {
	t.Helper()
	status, out := le.do(t, key, "POST", "/admin/v1/eval/labels/"+item+"/submit", body)
	if status != http.StatusOK {
		t.Fatalf("submit %s: %d %s", body, status, out)
	}
	var ans struct {
		Judge *api.JudgeChoice `json:"judge"`
	}
	if err := json.Unmarshal(out, &ans); err != nil {
		t.Fatal(err)
	}
	return ans.Judge
}

// queuedItem is one row of eval_label_items, in queue order.
type queuedItem struct{ id, reason, callID, resultID, status string }

func (le *labelEnv) items(t *testing.T) []queuedItem {
	t.Helper()
	rows, err := le.Srv.Store.Pool().Query(context.Background(), `SELECT id::text, reason, coalesce(call_id::text, ''),
		coalesce(result_id::text, ''), status FROM eval_label_items WHERE project = $1 ORDER BY priority DESC, created_at, id`, le.Srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []queuedItem
	for rows.Next() {
		var q queuedItem
		if err := rows.Scan(&q.id, &q.reason, &q.callID, &q.resultID, &q.status); err != nil {
			t.Fatal(err)
		}
		out = append(out, q)
	}
	return out
}

// calls makes n production calls of op through the native route and answers their call ids.
func (le *labelEnv) calls(t *testing.T, op string, n int) []string {
	t.Helper()
	var ids []string
	for i := range n {
		body := fmt.Sprintf(`{"operation":%q,"request":{"messages":[{"role":"user","content":[{"type":"text","text":"question %d"}]}]}}`, op, i)
		status, out := le.do(t, "", "POST", "/v1/calls", body)
		if status != http.StatusOK {
			t.Fatalf("call %s: %d %s", op, status, out)
		}
		var ans struct {
			CallID string `json:"call_id"`
		}
		if err := json.Unmarshal(out, &ans); err != nil || ans.CallID == "" {
			t.Fatalf("call %s: %v: %s", op, err, out)
		}
		ids = append(ids, ans.CallID)
	}
	le.Srv.Settle(t)
	return ids
}

func (le *labelEnv) examples(t *testing.T) []core.Case {
	t.Helper()
	cases, _, err := le.Srv.Store.ListCases(context.Background(), le.Keys(), le.Srv.Project, core.LabelsDataset("helpful"), core.CaseFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return cases
}

func caseLabels(t *testing.T, c core.Case) []core.CaseLabel {
	t.Helper()
	var labels []core.CaseLabel
	if err := json.Unmarshal(c.Expected, &labels); err != nil {
		t.Fatalf("case %s: expected %s: %v", c.ID, c.Expected, err)
	}
	return labels
}

func (le *labelEnv) principal() core.Principal {
	return core.Principal{Project: le.Srv.Project, Name: "admin", Kind: "key", Role: core.RoleAdmin}
}

func TestEnqueueFromRun(t *testing.T) {
	le := newLabelEnv(t, 6, 0)
	if res := le.enqueueRun(t, le.run.ID); res != (api.EnqueueLabelsResult{Added: 6}) {
		t.Fatalf("enqueue: %+v, want 6 added", res)
	}
	items := le.items(t)
	if len(items) != 6 {
		t.Fatalf("%d items, want 6", len(items))
	}
	for _, it := range items {
		if it.reason != "sample" || it.resultID == "" || it.status != core.LabelPending {
			t.Errorf("item %+v, want a pending sample of a result", it)
		}
	}
	if res := le.enqueueRun(t, le.run.ID); res != (api.EnqueueLabelsResult{Duplicates: 6}) {
		t.Fatalf("enqueue again: %+v, want 6 duplicates", res)
	}
	run2 := le.smokeRun(t)
	svc := le.Srv.Parts.Evals.(*eval.Service)
	if added, err := svc.EnqueueRunLabels(context.Background(), le.principal(), "helpful", run2.ID); err != nil || added != 0 {
		t.Fatalf("a second run of the same outputs: added %d, %v; want 0", added, err)
	}

	for _, c := range []struct {
		body string
		want int
	}{
		{`{"rubric":"helpful"}`, http.StatusBadRequest},
		{`{"rubric":"helpful","run":"` + le.run.ID + `","calls":{"operation":"support.reply","since":"2026-01-01T00:00:00Z"}}`, http.StatusBadRequest},
		{`{"rubric":"helpful","calls":{"operation":"support.reply"}}`, http.StatusBadRequest},
		{`{"rubric":"helpful","calls":{"operation":"support.reply","since":"2026-01-01T00:00:00Z","n":1001}}`, http.StatusBadRequest},
		{`{"rubric":"nope","run":"` + le.run.ID + `"}`, http.StatusNotFound},
		{`{"rubric":"helpful","run":"` + core.NewID() + `"}`, http.StatusNotFound},
	} {
		le.enqueue(t, c.body, c.want)
	}
}

// TestEnqueueRunCases: cases narrows a run's enqueue to the results of those case ids, and goes only with run.
func TestEnqueueRunCases(t *testing.T) {
	le := newLabelEnv(t, 6, 0)
	res, _ := le.enqueue(t, `{"rubric":"helpful","run":"`+le.run.ID+`","cases":["c02","c04"]}`, http.StatusOK)
	if res != (api.EnqueueLabelsResult{Added: 2}) {
		t.Fatalf("enqueue c02 and c04: %+v, want 2 added", res)
	}
	if items := le.items(t); len(items) != 2 {
		t.Fatalf("%d items, want 2", len(items))
	}
	if res := le.enqueueRun(t, le.run.ID); res != (api.EnqueueLabelsResult{Added: 4, Duplicates: 2}) {
		t.Fatalf("the whole run after: %+v, want 4 added and 2 duplicates", res)
	}
	// A case the run has no result for adds nothing and is not skipped.
	if res, _ := le.enqueue(t, `{"rubric":"helpful","run":"`+le.run.ID+`","cases":["c99"]}`, http.StatusOK); res != (api.EnqueueLabelsResult{}) {
		t.Fatalf("an unknown case: %+v, want nothing", res)
	}
	many := `["` + strings.TrimSuffix(strings.Repeat(`c01","`, 1001), `","`) + `"]`
	for _, c := range []struct{ body, want string }{
		{`{"rubric":"helpful","cases":["c01"],"calls":{"operation":"support.reply","since":"2026-01-01T00:00:00Z"}}`, "cases goes only with run"},
		{`{"rubric":"helpful","run":"` + le.run.ID + `","cases":[""]}`, "a case id in cases is empty"},
		{`{"rubric":"helpful","run":"` + le.run.ID + `","cases":` + many + `}`, "cases holds at most 1000 case ids"},
	} {
		if _, out := le.enqueue(t, c.body, http.StatusBadRequest); !strings.Contains(string(out), c.want) {
			t.Errorf("%.80s: %s, want %q", c.body, out, c.want)
		}
	}
}

// TestEnqueueRunCasesSkipped: with cases, a result with no output counts in skipped only when its case is asked
// for; an empty cases is the whole run, as with none; and 1000 case ids of 36 characters fit the request body.
func TestEnqueueRunCasesSkipped(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 0, 0)
	suite := core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Scorers: []core.ScorerSpec{helpfulScorer}}
	run := le.onlineRun(t, suite, "watch", "skip") // c01 to c04, each with an output
	failed := core.EvalResult{ID: core.ResultID(run.ID, "c05", "stable", 0), RunID: run.ID, Project: run.Project,
		CaseID: "c05", Candidate: "stable", Split: core.SplitDev, Status: core.ResultError, State: core.StateUnscored}
	if _, err := le.Srv.Store.PutResults(ctx, le.Keys(), []core.EvalResult{failed}); err != nil {
		t.Fatal(err)
	}
	body := func(cases string) string { return `{"rubric":"helpful","run":"` + run.ID + `"` + cases + `}` }
	if res, _ := le.enqueue(t, body(`,"cases":["c02"]`), http.StatusOK); res != (api.EnqueueLabelsResult{Added: 1}) {
		t.Fatalf("c02 alone: %+v, want 1 added and the errored c05 not skipped", res)
	}
	if res, _ := le.enqueue(t, body(`,"cases":["c01","c05","c01"]`), http.StatusOK); res != (api.EnqueueLabelsResult{Added: 1, Skipped: 1}) {
		t.Fatalf("c01 and c05: %+v, want 1 added and 1 skipped", res)
	}
	if res, _ := le.enqueue(t, body(`,"cases":[]`), http.StatusOK); res != (api.EnqueueLabelsResult{Added: 2, Duplicates: 2, Skipped: 1}) {
		t.Fatalf("an empty cases: %+v, want the whole run: 2 added, 2 duplicates, 1 skipped", res)
	}
	if res, _ := le.enqueue(t, body(``), http.StatusOK); res != (api.EnqueueLabelsResult{Duplicates: 4, Skipped: 1}) {
		t.Fatalf("no cases: %+v, want the whole run: 4 duplicates, 1 skipped", res)
	}
	long := make([]string, 1000)
	for i := range long {
		long[i] = fmt.Sprintf("%036d", i)
	}
	ids, err := json.Marshal(long)
	if err != nil {
		t.Fatal(err)
	}
	if res, _ := le.enqueue(t, body(`,"cases":`+string(ids)), http.StatusOK); res != (api.EnqueueLabelsResult{}) {
		t.Fatalf("1000 unknown case ids: %+v, want nothing", res)
	}
	traces := `{"rubric":"helpful","cases":["c01"],"traces":{"trace_ids":["t1"]}}`
	if _, out := le.enqueue(t, traces, http.StatusBadRequest); !strings.Contains(string(out), "cases goes only with run") {
		t.Fatalf("cases with traces: %s, want cases goes only with run", out)
	}
}

func TestEnqueuePanelSplitFirst(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 6, 0)
	var c04 core.EvalResult
	for _, r := range le.Results(t, le.run.ID) {
		if r.CaseID == "c04" {
			c04 = r
		}
	}
	one := 1.0
	split := core.Score{Project: le.Srv.Project, ResultID: c04.ID, RunID: le.run.ID, Name: "helpful", Criterion: "helpful",
		Source: core.ScoreSourceJudge, Rubric: "helpful", RubricVersion: 1, Judge: "helpful", JudgeVersion: 1,
		State: core.StateScored, Choice: "yes", Value: &one, Codes: []string{core.CodePanelSplit}}
	if err := le.Srv.Store.PutScores(ctx, le.Keys(), []core.Score{split}); err != nil {
		t.Fatal(err)
	}
	if res := le.enqueueRun(t, le.run.ID); res.Added != 6 {
		t.Fatalf("enqueue: %+v", res)
	}
	task := le.next(t, "")
	if task == nil || task.CaseID != "c04" || task.Reason != "panel_split" {
		t.Fatalf("next: %+v, want c04 for panel_split", task)
	}
}

func TestEnqueueFeedbackDisagrees(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 0, 0)
	calls := le.calls(t, "support.reply", 3)
	one, zero := 1.0, 0.0
	scores := []core.Score{
		{Project: le.Srv.Project, CallID: calls[1], Name: "helpful", Criterion: "helpful", Source: core.ScoreSourceJudge,
			Rubric: "helpful", RubricVersion: 1, Judge: "helpful", JudgeVersion: 1, State: core.StateScored, Choice: "yes", Value: &one},
		{Project: le.Srv.Project, CallID: calls[1], Name: "thumbs", Source: core.ScoreSourceFeedback, State: core.StateScored, Value: &zero},
	}
	if err := le.Srv.Store.PutScores(ctx, le.Keys(), scores); err != nil {
		t.Fatal(err)
	}
	if res, _ := le.enqueueCalls(t, "support.reply", http.StatusOK); res != (api.EnqueueLabelsResult{Added: 3}) {
		t.Fatalf("enqueue: %+v, want 3 added", res)
	}
	items := le.items(t)
	if len(items) != 3 || items[0].callID != calls[1] || items[0].reason != "feedback_disagrees" {
		t.Fatalf("items %+v, want call %s first for feedback_disagrees", items, calls[1])
	}
	for _, it := range items[1:] {
		if it.reason != "sample" {
			t.Errorf("item %+v, want a sample", it)
		}
	}
}

// scoreReadStore counts the score reads of calls, and with failJudge fails every read of judge scores.
type scoreReadStore struct {
	core.Store
	failJudge bool
	mu        sync.Mutex
	callReads int
}

func (s *scoreReadStore) ListScores(ctx context.Context, k core.EvalKeys, project string, f core.ScoreFilter) ([]core.Score, error) {
	s.mu.Lock()
	if f.CallID != "" || len(f.CallIDs) > 0 {
		s.callReads++
	}
	s.mu.Unlock()
	if s.failJudge && f.Source == core.ScoreSourceJudge {
		return nil, errors.New("the score store cannot be reached")
	}
	return s.Store.ListScores(ctx, k, project, f)
}

// An enqueue from calls reads the scores of the window's calls in one read per page of calls, not one per
// call, and still puts a call whose feedback disagrees with its judge first.
func TestEnqueueCallsReadsScoresInPages(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 0, 0)
	calls := le.calls(t, "support.reply", 5)
	one, zero := 1.0, 0.0
	if err := le.Srv.Store.PutScores(ctx, le.Keys(), []core.Score{
		{Project: le.Srv.Project, CallID: calls[3], Name: "helpful", Criterion: "helpful", Source: core.ScoreSourceJudge,
			Rubric: "helpful", RubricVersion: 1, Judge: "helpful", JudgeVersion: 1, State: core.StateScored, Choice: "yes", Value: &one},
		{Project: le.Srv.Project, CallID: calls[3], Name: "thumbs", Source: core.ScoreSourceFeedback, State: core.StateScored, Value: &zero},
	}); err != nil {
		t.Fatal(err)
	}
	st := &scoreReadStore{Store: le.Srv.Store}
	svc := eval.WithStoreForTest(le.Srv.Parts.Evals.(*eval.Service), st)
	res, err := svc.EnqueueLabels(ctx, le.principal(), api.EnqueueLabelsRequest{Rubric: "helpful",
		Calls: &api.EnqueueCalls{Operation: "support.reply", Since: time.Now().Add(-time.Hour)}})
	if err != nil || res != (api.EnqueueLabelsResult{Added: 5}) {
		t.Fatalf("enqueue: %+v %v, want 5 added", res, err)
	}
	if st.callReads != 1 {
		t.Fatalf("%d score reads for 5 calls, want 1", st.callReads)
	}
	if items := le.items(t); len(items) != 5 || items[0].callID != calls[3] || items[0].reason != "feedback_disagrees" {
		t.Fatalf("items %+v, want call %s first for feedback_disagrees", items, calls[3])
	}
}

// A judge read that fails after the label is saved answers no judge, not an error: the label is kept, and
// an error would send the person back to an item that now answers 409.
func TestSubmitWhenTheJudgeCannotBeRead(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 2, 0)
	le.enqueueRun(t, le.run.ID)
	task := le.next(t, "")
	if task == nil {
		t.Fatal("next answered nothing")
	}
	_, out := le.do(t, "", "GET", "/admin/v1/me", "")
	var me core.Principal
	if err := json.Unmarshal(out, &me); err != nil || me.Name == "" {
		t.Fatalf("me: %v %s", err, out)
	}
	me.Project = le.Srv.Project
	svc := eval.WithStoreForTest(le.Srv.Parts.Evals.(*eval.Service), &scoreReadStore{Store: le.Srv.Store, failJudge: true})
	jc, err := svc.SubmitLabel(ctx, me, task.ID, api.SubmitLabelRequest{Choices: map[string]string{"helpful": "yes"}})
	if err != nil || jc != nil {
		t.Fatalf("submit: %+v %v, want no judge and no error", jc, err)
	}
	if ex := le.examples(t); len(ex) != 1 || len(caseLabels(t, ex[0])) != 1 {
		t.Fatalf("examples %+v, want the one label kept", ex)
	}
	if it, err := le.Srv.Store.GetLabelItem(ctx, le.Srv.Project, task.ID); err != nil || it.Status != core.LabelDone {
		t.Fatalf("the item: %+v %v, want done", it, err)
	}
}

func TestEnqueueNeverSensitive(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 0, 0)
	le.Put(t, core.KindOperation, "support.secret", map[string]any{"group": "support", "type": "chat", "sensitive": true,
		"settings": map[string]any{"model": "small-1"}})
	le.calls(t, "support.secret", 1)
	_, out := le.enqueueCalls(t, "support.secret", http.StatusBadRequest)
	if !strings.Contains(string(out), "operation support.secret is sensitive: its calls are never labelled") {
		t.Fatalf("enqueue from a sensitive operation: %s", out)
	}

	le.Put(t, core.KindOperation, "support.private", map[string]any{"group": "support", "type": "chat",
		"settings": map[string]any{"model": "small-1"}})
	le.calls(t, "support.private", 2)
	if _, err := le.Srv.Store.Pool().Exec(ctx, `UPDATE calls SET privacy = 'zdr' WHERE project = $1 AND operation = 'support.private'`,
		le.Srv.Project); err != nil {
		t.Fatal(err)
	}
	if res, _ := le.enqueueCalls(t, "support.private", http.StatusOK); res != (api.EnqueueLabelsResult{Skipped: 2}) {
		t.Fatalf("enqueue from zero-retention calls: %+v, want 2 skipped", res)
	}
}

func TestLabelPeopleOnly(t *testing.T) {
	le := newLabelEnv(t, 2, 0)
	le.enqueueRun(t, le.run.ID)
	item := le.items(t)[0].id
	for _, r := range []struct{ path, body string }{
		{"/admin/v1/eval/labels/next", `{"rubric":"helpful"}`},
		{"/admin/v1/eval/labels/" + item + "/submit", `{"choices":{"helpful":"yes"}}`},
		{"/admin/v1/eval/labels/" + item + "/skip", ""},
	} {
		status, out := le.do(t, le.change, "POST", r.path, r.body)
		if status != http.StatusForbidden || !strings.Contains(string(out), `"forbidden"`) ||
			!strings.Contains(string(out), "labels come only from signed-in people") {
			t.Errorf("%s with a change key: %d %s, want 403 forbidden", r.path, status, out)
		}
	}
	task := le.next(t, "")
	if task == nil || task.ID != item {
		t.Fatalf("next with the admin key: %+v", task)
	}
	le.submit(t, "", item, `{"choices":{"helpful":"yes"}}`)
	second := le.next(t, "")
	if second == nil {
		t.Fatal("next with the admin key: nothing")
	}
	if status, out := le.do(t, "", "POST", "/admin/v1/eval/labels/"+second.ID+"/skip", ""); status != http.StatusNoContent {
		t.Fatalf("skip with the admin key: %d %s", status, out)
	}

	// With a sign-in provider, an admin key is no person.
	withSignIn := newLabelEnv(t, 1, 0, func(p *api.Parts) { p.OIDC = new(signin.OIDC) })
	withSignIn.enqueueRun(t, withSignIn.run.ID)
	item = withSignIn.items(t)[0].id
	for _, r := range []struct{ path, body string }{
		{"/admin/v1/eval/labels/next", `{"rubric":"helpful"}`},
		{"/admin/v1/eval/labels/" + item + "/submit", `{"choices":{"helpful":"yes"}}`},
		{"/admin/v1/eval/labels/" + item + "/skip", ""},
	} {
		if status, out := withSignIn.do(t, "", "POST", r.path, r.body); status != http.StatusForbidden {
			t.Errorf("%s with the admin key and a sign-in provider: %d %s, want 403", r.path, status, out)
		}
	}
}

// walkKeys calls f with every object key of v, leaving out the values of the keys in skip.
func walkKeys(v any, skip map[string]bool, f func(string)) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			f(k)
			if !skip[k] {
				walkKeys(val, skip, f)
			}
		}
	case []any:
		for _, val := range x {
			walkKeys(val, skip, f)
		}
	}
}

func TestNextIsBlind(t *testing.T) {
	le := newLabelEnv(t, 6, 0)
	le.enqueueRun(t, le.run.ID)
	status, out := le.do(t, "", "POST", "/admin/v1/eval/labels/next", `{"rubric":"helpful"}`)
	if status != http.StatusOK {
		t.Fatalf("next: %d %s", status, out)
	}
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	item, _ := v["item"].(map[string]any)
	if item["output"] != "GOOD reply" || item["input"] == nil || item["reason"] != "sample" || item["locked_until"] == "" ||
		item["case_id"] != "c01" || item["run_id"] != le.run.ID || item["operation"] != "support.reply" ||
		item["variant"] != "default" || item["model"] != "small-1" {
		t.Fatalf("next answered %s", out)
	}
	if !strings.HasPrefix(string(out), `{"item":{"id":"`) {
		t.Fatalf("next answered %s, want the item's id first", out)
	}
	walkKeys(v, map[string]bool{"input": true}, func(k string) {
		switch k {
		case "judge", "choice", "choices", "score", "scores", "value":
			t.Errorf("next answered the key %q: %s", k, out)
		}
	})
}

func TestSubmitKeepsTheExample(t *testing.T) {
	le := newLabelEnv(t, 6, 0)
	le.enqueueRun(t, le.run.ID)
	task := le.next(t, "")
	if task == nil || task.CaseID != "c01" {
		t.Fatalf("next: %+v", task)
	}
	jc := le.submit(t, "", task.ID, `{"choices": {"helpful": "no"}, "codes": ["invented_fact"]}`)
	want := &api.JudgeChoice{Judge: "helpful", Version: 1, Choices: map[string]string{"helpful": "yes"}}
	if !reflect.DeepEqual(jc, want) {
		t.Fatalf("judge %+v, want %+v", jc, want)
	}
	_, out := le.do(t, "", "GET", "/admin/v1/me", "")
	var me core.Principal
	if err := json.Unmarshal(out, &me); err != nil || me.Name == "" {
		t.Fatalf("me: %v %s", err, out)
	}

	var human []core.Score
	for _, r := range le.Results(t, le.run.ID) {
		for _, sc := range r.Scores {
			if sc.Source == core.ScoreSourceHuman {
				if r.CaseID != "c01" {
					t.Errorf("a human score on %s", r.CaseID)
				}
				human = append(human, sc)
			}
		}
	}
	if len(human) != 1 || human[0].Choice != "no" || human[0].Value == nil || *human[0].Value != 0 || human[0].Labeler != me.Name ||
		human[0].Rubric != "helpful" || human[0].RubricVersion != 1 || human[0].Criterion != "helpful" || human[0].RunID != le.run.ID ||
		!reflect.DeepEqual(human[0].Codes, []string{"invented_fact"}) || human[0].OutputMAC == "" {
		t.Fatalf("human scores %+v", human)
	}

	ex := le.examples(t)
	if len(ex) != 1 || ex[0].Meta.SourceCase != "c01" || ex[0].Meta.CallID != "" || ex[0].Recorded == nil ||
		outputOf(core.EvalResult{Output: ex[0].Recorded}) != "GOOD reply" || len(ex[0].Input.Messages) != 1 {
		t.Fatalf("examples %+v", ex)
	}
	labels := caseLabels(t, ex[0])
	if len(labels) != 1 || labels[0].Labeler != me.Name || labels[0].Choices["helpful"] != "no" ||
		!reflect.DeepEqual(labels[0].Codes, []string{"invented_fact"}) || labels[0].At.IsZero() {
		t.Fatalf("labels %+v", labels)
	}
}

func TestSubmitChecksTheRubric(t *testing.T) {
	le := newLabelEnv(t, 2, 0)
	le.enqueueRun(t, le.run.ID)
	task := le.next(t, "")
	for _, c := range []struct{ body, names string }{
		{`{"choices":{"helpful":"yes","tone":"warm"}}`, "tone"},
		{`{"choices":{"helpful":"maybe"}}`, "maybe"},
		{`{"choices":{}}`, "helpful"},
		{`{"choices":{"helpful":"yes"},"codes":["made_up"]}`, "made_up"},
	} {
		status, out := le.do(t, "", "POST", "/admin/v1/eval/labels/"+task.ID+"/submit", c.body)
		if status != http.StatusBadRequest || !strings.Contains(string(out), `"invalid"`) || !strings.Contains(string(out), c.names) {
			t.Errorf("submit %s: %d %s, want 400 naming %s", c.body, status, out, c.names)
		}
	}
	if status, out := le.do(t, "", "POST", "/admin/v1/eval/labels/"+core.NewID()+"/submit", `{"choices":{"helpful":"yes"}}`); status != http.StatusNotFound {
		t.Fatalf("submit on another item: %d %s, want 404", status, out)
	}
	le.submit(t, "", task.ID, `{"choices":{"helpful":"yes"}}`)
	if status, out := le.do(t, "", "POST", "/admin/v1/eval/labels/"+task.ID+"/submit", `{"choices":{"helpful":"yes"}}`); status != http.StatusConflict {
		t.Fatalf("submit on a done item: %d %s, want 409", status, out)
	}
}

func TestDoubleLabel(t *testing.T) {
	le := newLabelEnv(t, 1, 1)
	le.enqueueRun(t, le.run.ID)
	a, b := labelKey(t, le.Env, "admin-a", core.RoleAdmin), labelKey(t, le.Env, "admin-b", core.RoleAdmin)
	task := le.next(t, a)
	if task == nil {
		t.Fatal("admin-a got nothing")
	}
	le.submit(t, a, task.ID, `{"choices":{"helpful":"yes"}}`)
	if again := le.next(t, a); again != nil {
		t.Fatalf("admin-a got %+v after labelling it, want nothing", again)
	}
	if got := le.next(t, b); got == nil || got.ID != task.ID {
		t.Fatalf("admin-b got %+v, want the item", got)
	}
	le.submit(t, b, task.ID, `{"choices":{"helpful":"no"}}`)
	ex := le.examples(t)
	if len(ex) != 1 {
		t.Fatalf("%d examples, want 1", len(ex))
	}
	labels := caseLabels(t, ex[0])
	if len(labels) != 2 || labels[0].Labeler != "admin-a" || labels[1].Labeler != "admin-b" || labels[1].Choices["helpful"] != "no" {
		t.Fatalf("labels %+v, want admin-a's then admin-b's", labels)
	}
	it, err := le.Srv.Store.GetLabelItem(context.Background(), le.Srv.Project, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if it.Status != core.LabelDone || it.LabelsNeeded != 2 || it.LabelsDone != 2 {
		t.Fatalf("item %+v, want done with 2 labels", it)
	}
}

// labelRaceStore runs write just before the store's SubmitLabel: a label written while a submit is prepared.
type labelRaceStore struct {
	core.Store
	write func()
}

func (s *labelRaceStore) SubmitLabel(ctx context.Context, k core.EvalKeys, project, itemID string, scores []core.Score,
	example *core.Case, a core.Audit) (*core.LabelItem, error) {
	s.write()
	return s.Store.SubmitLabel(ctx, k, project, itemID, scores, example, a)
}

// A label written to the example between a submit's start and its transaction, here by a label import, is kept:
// the submit merges its label into the example's live labels inside the transaction.
func TestSubmitKeepsALabelWrittenMeanwhile(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 1, 1)
	le.enqueueRun(t, le.run.ID)
	a, b := labelKey(t, le.Env, "admin-a", core.RoleAdmin), labelKey(t, le.Env, "admin-b", core.RoleAdmin)
	task := le.next(t, a)
	if task == nil {
		t.Fatal("admin-a got nothing")
	}
	le.submit(t, a, task.ID, `{"choices":{"helpful":"yes"}}`)
	if got := le.next(t, b); got == nil || got.ID != task.ID {
		t.Fatalf("admin-b got %+v, want the item", got)
	}
	_, out := le.do(t, b, "GET", "/admin/v1/me", "")
	var me core.Principal
	if err := json.Unmarshal(out, &me); err != nil || me.Name != "admin-b" {
		t.Fatalf("me: %v %s", err, out)
	}
	me.Project = le.Srv.Project

	st := &labelRaceStore{Store: le.Srv.Store, write: func() {
		ex := le.examples(t)
		if len(ex) != 1 {
			t.Fatalf("%d examples before the import, want 1", len(ex))
		}
		c := ex[0]
		var err error
		if c.Expected, err = json.Marshal([]core.CaseLabel{{Labeler: "importer", Choices: map[string]string{"helpful": "no"}, At: time.Now().UTC()}}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := le.Srv.Store.PutCases(ctx, le.Keys(), le.Srv.Project, core.LabelsDataset("helpful"), []core.Case{c},
			core.Audit{Reason: "label import", Actor: "importer", ActorKind: "key"}, false); err != nil {
			t.Fatal(err)
		}
	}}
	svc := eval.WithStoreForTest(le.Srv.Parts.Evals.(*eval.Service), st)
	if _, err := svc.SubmitLabel(ctx, me, task.ID, api.SubmitLabelRequest{Choices: map[string]string{"helpful": "no"}}); err != nil {
		t.Fatalf("submit: %v", err)
	}
	ex := le.examples(t)
	if len(ex) != 1 {
		t.Fatalf("%d examples, want 1", len(ex))
	}
	var labelers []string
	for _, l := range caseLabels(t, ex[0]) {
		labelers = append(labelers, l.Labeler)
	}
	if want := []string{"admin-a", "importer", "admin-b"}; !reflect.DeepEqual(labelers, want) {
		t.Fatalf("labels by %v, want %v", labelers, want)
	}
}

func TestExpiredTextIsSkipped(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 0, 0)
	le.calls(t, "support.reply", 2)
	if res, _ := le.enqueueCalls(t, "support.reply", http.StatusOK); res.Added != 2 {
		t.Fatalf("enqueue: %+v", res)
	}
	items := le.items(t)
	if _, err := le.Srv.Store.Pool().Exec(ctx, `DELETE FROM captures WHERE call_id = $1`, items[0].callID); err != nil {
		t.Fatal(err)
	}
	task := le.next(t, "")
	if task == nil || task.ID != items[1].id || task.CallID != items[1].callID || task.Output != "GOOD reply" || task.Model != "small-1" {
		t.Fatalf("next: %+v, want the second item", task)
	}
	if it, err := le.Srv.Store.GetLabelItem(ctx, le.Srv.Project, items[0].id); err != nil || it.Status != core.LabelExpired {
		t.Fatalf("the first item: %+v, %v; want expired", it, err)
	}
	le.submit(t, "", task.ID, `{"choices":{"helpful":"yes"}}`)
	if ex := le.examples(t); len(ex) != 1 || ex[0].Meta.CallID != task.CallID || ex[0].Meta.SourceCase != task.CallID {
		t.Fatalf("examples %+v, want one from call %s", ex, task.CallID)
	}
}

// onlineRun writes a done online run of suite with 4 results, each with its own output and a judge score.
func (le *labelEnv) onlineRun(t *testing.T, suite core.SuiteSpec, name, tag string) *core.EvalRun {
	t.Helper()
	ctx := context.Background()
	run := &core.EvalRun{ID: core.NewID(), Project: le.Srv.Project, Kind: core.RunKindOnline, Suite: name,
		Specs: core.RunSpecs{Suite: &suite, Judges: map[string]core.RunJudge{"helpful": {Version: 1,
			Spec:   core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "judge-1"},
			Rubric: helpfulRubric(0), RubricVersion: 1}}},
		Split: core.SplitAll, Repeats: 1, Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}},
		Executor: core.ExecutorServer, Status: core.RunDone, CapUSD: 1, CreatedBy: "admin", CreatedByKind: "key"}
	if err := le.Srv.Store.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	var results []core.EvalResult
	for i := range 4 {
		c := fmt.Sprintf("c%02d", i+1)
		one := 1.0
		results = append(results, core.EvalResult{ID: core.ResultID(run.ID, c, "stable", 0), RunID: run.ID, Project: run.Project,
			CaseID: c, Candidate: "stable", Split: core.SplitDev, Status: core.ResultOK, State: core.StateScored,
			Output: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: fmt.Sprintf("GOOD %s %d", tag, i)}}},
			Scores: []core.Score{{Name: "helpful", Criterion: "helpful", Source: core.ScoreSourceJudge, Rubric: "helpful", RubricVersion: 1,
				Judge: "helpful", JudgeVersion: 1, State: core.StateScored, Choice: "yes", Value: &one}}})
	}
	if _, err := le.Srv.Store.PutResults(ctx, le.Keys(), results); err != nil {
		t.Fatal(err)
	}
	return run
}

func TestFeedLabelsPerDay(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 0, 0)
	suite := core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Scorers: []core.ScorerSpec{helpfulScorer},
		Online: &core.OnlineSpec{Share: 1, Every: "1h", LabelPerDay: 2}}
	le.Put(t, core.KindSuite, "watch", suite)
	svc := le.Srv.Parts.Evals.(*eval.Service)
	queues := func() []core.LabelQueue {
		status, out := le.do(t, le.change, "GET", "/admin/v1/eval/labels", "")
		if status != http.StatusOK {
			t.Fatalf("queues: %d %s", status, out)
		}
		var ans struct {
			Queues []core.LabelQueue `json:"queues"`
		}
		if err := json.Unmarshal(out, &ans); err != nil {
			t.Fatal(err)
		}
		return ans.Queues
	}
	if err := eval.FeedLabels(ctx, svc, le.onlineRun(t, suite, "watch", "first")); err != nil {
		t.Fatal(err)
	}
	want := []core.LabelQueue{{Rubric: "helpful", Pending: 2, Judges: []core.LabelQueueJudge{{Judge: "helpful", ToGo: 30}}}}
	if got := queues(); !reflect.DeepEqual(got, want) {
		t.Fatalf("queues %+v, want %+v", got, want)
	}
	if err := eval.FeedLabels(ctx, svc, le.onlineRun(t, suite, "watch", "second")); err != nil {
		t.Fatal(err)
	}
	if got := queues(); !reflect.DeepEqual(got, want) {
		t.Fatalf("queues after a second online run the same day: %+v, want %+v", got, want)
	}
}
