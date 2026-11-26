// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// The backfill tests score with nonEmpty (score_pairwise_test.go): 1 for an output with any text.

// backfillEnv is evaltest's env with the smoke rules, dataset gold of 2 cases and suite live on
// support.reply with the scorers.
func backfillEnv(t *testing.T, scorers ...core.ScorerSpec) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Rules(smokeRules()...)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(2)...)
	e.Suite(t, "live", "gold", scorers...)
	return e
}

// backfill runs a backfill of suite live over calls and answers it ended.
func backfill(t *testing.T, e *evaltest.Env, calls core.RunCalls) *core.EvalRun {
	t.Helper()
	return e.Run(t, core.StartRun{Kind: core.RunKindBackfill, Suite: "live", Candidates: []string{core.CandidateRecorded}, Calls: &calls})
}

// funnelOf answers a run's funnel, or fails the test when its summary has none.
func funnelOf(t *testing.T, run *core.EvalRun) core.Funnel {
	t.Helper()
	if run.Summary == nil || run.Summary.Funnel == nil {
		t.Fatalf("run %s (%s) has no funnel in its summary", run.ID, run.Kind)
	}
	return *run.Summary.Funnel
}

// runRows answers the ledger rows tagged with the run.
func runRows(t *testing.T, e *evaltest.Env, runID string) []core.CallRow {
	t.Helper()
	e.Srv.Settle(t)
	rows, _, err := e.Srv.Store.ListCalls(context.Background(), e.Srv.Project, core.CallFilter{Run: runID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// resultCalls answers the call ids of results, sorted, after checking each is a recorded result over a
// call: case id and call id equal.
func resultCalls(t *testing.T, results []core.EvalResult) []string {
	t.Helper()
	var ids []string
	for _, r := range results {
		if r.Candidate != core.CandidateRecorded || r.CallID == "" || r.CaseID != r.CallID || r.Repeat != 0 || r.Split != core.SplitDev {
			t.Errorf("result %s: candidate %q, case %q, call %q, repeat %d, split %q; want recorded over a call, repeat 0, split dev",
				r.ID, r.Candidate, r.CaseID, r.CallID, r.Repeat, r.Split)
		}
		ids = append(ids, r.CallID)
	}
	slices.Sort(ids)
	return ids
}

func sorted(ids []string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

func TestBackfillScoresProductionCalls(t *testing.T) {
	e := backfillEnv(t, nonEmpty)
	e.Put(t, core.KindOperation, "support.other", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	since := time.Now().Add(-time.Hour)
	prod := e.Calls(t, 6, "support.reply")
	e.Calls(t, 2, "support.reply", core.HeaderRun, "try-1")
	e.Call(t, "support.other", "Where is my parcel?")
	// A row an app posted and one bobr ledger import wrote, both ok with a capture flag: never read.
	var posted []core.CallRow
	for _, source := range []string{core.SourceIngest, core.SourceImport} {
		id := core.NewID()
		posted = append(posted, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: e.Srv.Project, StartedAt: time.Now(),
			Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1",
			Status: "ok", HasCapture: true, CostSource: core.CostPriceTable, Source: source, Lane: core.LaneSync})
	}
	if _, err := e.Srv.Store.InsertCalls(context.Background(), posted); err != nil {
		t.Fatal(err)
	}

	run := backfill(t, e, core.RunCalls{Since: since})
	if run.Status != core.RunDone {
		t.Fatalf("backfill %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if got := resultCalls(t, results); !slices.Equal(got, sorted(prod)) {
		t.Fatalf("backfill results are over calls %v, want the 6 production calls %v", got, sorted(prod))
	}
	for _, r := range results {
		if r.Status != core.ResultOK || r.Score == nil || *r.Score != 1 || outputOf(r) != "GOOD reply" {
			t.Errorf("result %s: status %s, score %v, output %q; want ok, 1 and the call's answer", r.ID, r.Status, r.Score, outputOf(r))
		}
	}
	if rows := runRows(t, e, run.ID); len(rows) != 0 {
		t.Errorf("the backfill made %d calls, want none: the recorded answers are scored as they are", len(rows))
	}
	if f := funnelOf(t, run); f != (core.Funnel{Sampled: 6}) {
		t.Errorf("funnel %+v, want sampled 6 and nothing skipped", f)
	}
	if len(run.Summary.Candidates) != 1 || run.Summary.Candidates[0].Candidate != core.CandidateRecorded || run.Summary.Candidates[0].N != 6 {
		t.Errorf("summary candidates %+v, want recorded with 6 results", run.Summary.Candidates)
	}

	// A run over the dataset has no funnel.
	plain := e.Run(t, core.StartRun{Suite: "live", Candidates: []string{"variant:default"}})
	if plain.Status != core.RunDone || plain.Summary == nil || plain.Summary.Funnel != nil {
		t.Fatalf("run %s: %s, summary %+v; want done with no funnel", plain.ID, plain.Status, plain.Summary)
	}
}

func TestBackfillScoresCarryTheCall(t *testing.T) {
	// The judge scorer helpful on judge-1, which grades the call's answer GOOD reply yes.
	e := evaltest.Start(t)
	e.Rules(smokeRules(judgeRules()...)...)
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Put(t, core.KindRubric, "helpful", judgeRubric)
	e.Put(t, core.KindJudge, "helpful", helpfulJudge())
	e.Dataset(t, "gold", "support.reply")
	e.Suite(t, "live", "gold", nonEmpty, helpfulScorer)
	prod := e.Calls(t, 3, "support.reply")

	run := backfill(t, e, core.RunCalls{Since: time.Now().Add(-time.Hour)})
	if run.Status != core.RunDone {
		t.Fatalf("backfill %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if got := resultCalls(t, results); !slices.Equal(got, sorted(prod)) {
		t.Fatalf("backfill results are over calls %v, want %v", got, sorted(prod))
	}
	callOf := map[string]string{}
	for _, r := range results {
		callOf[r.ID] = r.CallID
		if r.Score == nil || *r.Score != 1 {
			t.Errorf("result %s scored %v, want 1", r.ID, r.Score)
		}
	}
	scores, err := e.Srv.Store.ListScores(context.Background(), e.Keys(), e.Srv.Project, core.ScoreFilter{RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 6 {
		t.Fatalf("the run has %d scores, want 2 per call", len(scores))
	}
	for _, sc := range scores {
		if sc.CallID == "" || sc.CallID != callOf[sc.ResultID] {
			t.Errorf("score %s (%s) is on call %q, want its result's call %q", sc.ID, sc.Name, sc.CallID, callOf[sc.ResultID])
		}
	}

	// The run's ledger rows are its judge's only.
	rows := runRows(t, e, run.ID)
	if len(rows) != 3 {
		t.Errorf("the run has %d ledger rows, want one judge call per call", len(rows))
	}
	for _, r := range rows {
		if r.Operation != "eval.judge.helpful" {
			t.Errorf("the run made a call on %s, want only eval.judge.helpful", r.Operation)
		}
	}

	// bobr score list --call shows the judge's score on the call.
	var listed struct {
		Scores []core.Score `json:"scores"`
	}
	if err := json.Unmarshal([]byte(e.Srv.MustCLI(t, "score", "list", "--call", prod[0], "--json")), &listed); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sc := range listed.Scores {
		found = found || (sc.Name == "helpful" && sc.Source == core.ScoreSourceJudge)
	}
	if !found {
		t.Errorf("score list --call %s answered %+v, want the score helpful with source judge", prod[0], listed.Scores)
	}
}

func TestBackfillSkipsSensitive(t *testing.T) {
	e := backfillEnv(t, nonEmpty)
	e.Calls(t, 2, "support.reply")
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "sensitive": true,
		"settings": map[string]any{"model": "small-1"}})
	mark := time.Now()
	e.Calls(t, 3, "support.reply")

	run := backfill(t, e, core.RunCalls{Since: mark})
	if run.Status != core.RunDone {
		t.Fatalf("backfill %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	if results := e.Results(t, run.ID); len(results) != 0 {
		t.Errorf("the backfill of a sensitive operation's calls has %d results, want 0", len(results))
	}
	if f := funnelOf(t, run); f != (core.Funnel{SkippedNoCapture: 3}) {
		t.Errorf("funnel %+v, want skipped_no_capture 3 and nothing else", f)
	}
}

// backfillShare is a call's share as requirement 5 writes it, computed here on its own.
func backfillShare(id string) float64 {
	sum := sha256.Sum256([]byte("bobr:backfill-sample:v1\x00" + id))
	return float64(binary.BigEndian.Uint64(sum[:8])) / math.Exp2(64)
}

func TestBackfillShareKeepsTheSameCalls(t *testing.T) {
	e := backfillEnv(t, nonEmpty)
	since := time.Now().Add(-time.Hour)
	prod := e.Calls(t, 40, "support.reply")
	until := time.Now().Add(time.Second)
	var want []string
	for _, id := range prod {
		if backfillShare(id) < 0.5 {
			want = append(want, id)
		}
	}
	slices.Sort(want)

	var kept [][]string
	for range 2 {
		run := backfill(t, e, core.RunCalls{Since: since, Until: until, Share: 0.5})
		if run.Status != core.RunDone {
			t.Fatalf("backfill %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
		}
		got := resultCalls(t, e.Results(t, run.ID))
		f := funnelOf(t, run)
		if f.Sampled+f.SkippedSampling != 40 || f.SkippedNoCapture != 0 || f.Sampled != len(got) {
			t.Errorf("funnel %+v with %d results, want sampled + skipped_sampling 40, sampled the results", f, len(got))
		}
		kept = append(kept, got)
	}
	if !slices.Equal(kept[0], kept[1]) {
		t.Errorf("two backfills of the same window and share kept %v and %v, want the same calls", kept[0], kept[1])
	}
	if !slices.Equal(kept[0], want) {
		t.Errorf("share 0.5 kept %v, want the calls whose share is below 0.5 %v", kept[0], want)
	}
}

func TestBackfillResumeKeepsTheWindow(t *testing.T) {
	e := backfillEnv(t, nonEmpty)
	ctx := context.Background()
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	until := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	run := e.StartRun(t, core.StartRun{Kind: core.RunKindBackfill, Suite: "live", Candidates: []string{core.CandidateRecorded},
		Calls: &core.RunCalls{Since: since, Until: until, Share: 0.5}})
	e.Wait(t, run.ID)
	got, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cf := got.CallFilter; cf == nil || !cf.Since.Equal(since) || !cf.Until.Equal(until) || cf.Share != 0.5 {
		t.Fatalf("call_filter %+v, want since %s, until %s and share 0.5", cf, since, until)
	}

	// An empty until is the time the run started, which the run keeps.
	before := time.Now()
	run = e.StartRun(t, core.StartRun{Kind: core.RunKindBackfill, Suite: "live", Candidates: []string{core.CandidateRecorded},
		Calls: &core.RunCalls{Since: since}})
	after := time.Now()
	e.Wait(t, run.ID)
	if got, err = e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	if cf := got.CallFilter; cf == nil || cf.Until.Before(before) || cf.Until.After(after) || cf.Share != 0 {
		t.Fatalf("call_filter %+v, want until between %s and %s and share 0 (meaning 1)", cf, before, after)
	}

	// A start that is not a backfill's answers 400.
	for name, body := range map[string]string{
		"no calls":        `{"kind":"backfill","suite":"live","candidates":["recorded"]}`,
		"share above 1":   `{"kind":"backfill","suite":"live","candidates":["recorded"],"calls":{"since":"2026-11-01T00:00:00Z","share":1.5}}`,
		"until first":     `{"kind":"backfill","suite":"live","candidates":["recorded"],"calls":{"since":"2026-11-01T00:00:00Z","until":"2026-10-01T00:00:00Z"}}`,
		"a model":         `{"kind":"backfill","suite":"live","candidates":["variant:default"],"calls":{"since":"2026-11-01T00:00:00Z"}}`,
		"a missing suite": `{"kind":"backfill","suite":"gone","candidates":["recorded"],"calls":{"since":"2026-11-01T00:00:00Z"}}`,
	} {
		if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, resp.StatusCode, out)
		}
	}
}

// A backfill up to now reads the ledger only once rows written late for its window are in: a row
// recorded just before the run started and written just after it still counts.
func TestBackfillWaitsForLateRows(t *testing.T) {
	e := backfillEnv(t, nonEmpty)
	run := e.StartRun(t, core.StartRun{Kind: core.RunKindBackfill, Suite: "live", Candidates: []string{core.CandidateRecorded},
		Calls: &core.RunCalls{Since: time.Now().Add(-time.Hour)}})
	if run.CallFilter == nil || run.CallFilter.Until.IsZero() {
		t.Fatalf("the started run has call_filter %+v, want an until", run.CallFilter)
	}
	// Without the wait the planner reads the ledger at once, before this row is written.
	time.Sleep(250 * time.Millisecond)
	id := core.NewID()
	if _, err := e.Srv.Store.InsertCalls(context.Background(), []core.CallRow{{ID: id, CallID: id, Attempt: 1, Project: e.Srv.Project,
		StartedAt: run.CallFilter.Until.Add(-time.Millisecond), Operation: "support.reply", Type: core.TypeChat, Model: "small-1",
		Vendor: "fake-a", VendorModel: "small-1", Status: "ok", CostSource: core.CostPriceTable, Source: core.SourceGateway,
		Lane: core.LaneSync}}); err != nil {
		t.Fatal(err)
	}
	ended := e.Wait(t, run.ID)
	if f := funnelOf(t, ended); f != (core.Funnel{SkippedNoCapture: 1}) {
		t.Errorf("funnel %+v, want the late row's call counted: skipped_no_capture 1", f)
	}
}

// A run scores at most maxCallItems calls, those with the smallest share, and its planner reads at most
// callsScanLimit ledger rows, newest first: with 4 and 7, a backfill of 10 calls scores 4 of the newest 7.
func TestBackfillCapsTheCalls(t *testing.T) {
	eval.SwapCallsLimits(t, 4, 7)
	e := backfillEnv(t, nonEmpty)
	since := time.Now().Add(-time.Hour)
	prod := e.Calls(t, 10, "support.reply")
	read := slices.Clone(prod[3:])
	slices.SortFunc(read, func(a, b string) int { return cmp.Compare(backfillShare(a), backfillShare(b)) })
	want := sorted(read[:4])

	run := backfill(t, e, core.RunCalls{Since: since})
	if run.Status != core.RunDone {
		t.Fatalf("backfill %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	if f := funnelOf(t, run); f != (core.Funnel{Sampled: 4, SkippedSampling: 3}) {
		t.Errorf("funnel %+v, want sampled 4 and skipped_sampling 3: 7 calls read, 4 kept", f)
	}
	if got := resultCalls(t, e.Results(t, run.ID)); !slices.Equal(got, want) {
		t.Errorf("the capped backfill scored %v, want the 4 of the newest 7 calls with the smallest share %v", got, want)
	}
}

// caseScorer scores 1 and keeps the case of every item it scores, by call id.
type caseScorer struct {
	spec  core.ScorerSpec
	mu    *sync.Mutex
	cases map[string]core.Case
}

func (c caseScorer) Score(_ context.Context, _ *eval.Exec, it *eval.Item, _ *core.Response) (eval.Scored, error) {
	c.mu.Lock()
	c.cases[it.CallID] = it.Case
	c.mu.Unlock()
	v := 1.0
	return eval.Scored{State: core.StateScored, Value: v, Scores: []core.Score{{Name: c.spec.Name, Source: core.ScoreSourceCode,
		State: core.StateScored, Value: &v}}}, nil
}

// An item's case is the call: its id, the request sent, the answer it got, and the call's tenant, entity
// and unit.
func TestBackfillCaseFromTheCall(t *testing.T) {
	var mu sync.Mutex
	cases := map[string]core.Case{}
	eval.SwapScorer(t, core.ScorerRegex, func(_ *eval.Exec, spec core.ScorerSpec) (eval.Scorer, error) {
		return caseScorer{spec, &mu, cases}, nil
	})
	e := backfillEnv(t, nonEmpty)
	since := time.Now().Add(-time.Hour)
	id := e.Call(t, "support.reply", "Where is my order? [meta]", core.HeaderTenant, "t1", core.HeaderEntity, "e1", core.HeaderUnit, "u1")

	run := backfill(t, e, core.RunCalls{Since: since})
	if run.Status != core.RunDone {
		t.Fatalf("backfill %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}
	mu.Lock()
	defer mu.Unlock()
	c, ok := cases[id]
	if !ok {
		t.Fatalf("no item over call %s was scored; scored %d", id, len(cases))
	}
	if want := (core.CaseMeta{Tenant: "t1", Entity: "e1", Unit: "u1", CallID: id}); c.ID != id || c.Meta != want {
		t.Errorf("case %q with meta %+v, want case %s with meta %+v", c.ID, c.Meta, id, want)
	}
	if len(c.Input.Messages) != 1 || len(c.Input.Messages[0].Content) != 1 || c.Input.Messages[0].Content[0].Text != "Where is my order? [meta]" {
		t.Errorf("case input %+v, want the call's one message", c.Input.Messages)
	}
	if c.Recorded == nil || len(c.Recorded.Content) == 0 || c.Recorded.Content[0].Text != "GOOD reply" {
		t.Errorf("case recorded %+v, want the call's answer GOOD reply", c.Recorded)
	}
}

func TestBackfillStartChecks(t *testing.T) {
	e := backfillEnv(t, nonEmpty)
	since := time.Now().Add(-time.Hour)

	// An until after now becomes now, so a resumed run plans the same calls.
	before := time.Now()
	run := e.StartRun(t, core.StartRun{Kind: core.RunKindBackfill, Suite: "live", Candidates: []string{core.CandidateRecorded},
		Calls: &core.RunCalls{Since: since, Until: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)}})
	after := time.Now()
	if cf := run.CallFilter; cf == nil || cf.Until.Before(before) || cf.Until.After(after) {
		t.Errorf("a backfill until 2099 has call_filter %+v, want until between %s and %s", cf, before, after)
	}
	e.Wait(t, run.ID)

	// The run plans repeat 0 only: a suite of 3 repeats still makes a run of 1.
	e.Put(t, core.KindSuite, "thrice", core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Scorers: []core.ScorerSpec{nonEmpty}, Repeats: 3})
	run = e.StartRun(t, core.StartRun{Kind: core.RunKindBackfill, Suite: "thrice", Candidates: []string{core.CandidateRecorded},
		Calls: &core.RunCalls{Since: since}})
	if run.Repeats != 1 {
		t.Errorf("a backfill of a suite of 3 repeats has repeats %d, want 1", run.Repeats)
	}
	e.Wait(t, run.ID)

	// Only the server starts online runs: a person's would move the loop's watermark.
	body := `{"kind":"online","suite":"live","candidates":["recorded"],"calls":{"since":"2026-11-01T00:00:00Z","until":"2099-01-01T00:00:00Z"}}`
	if resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", body); resp.StatusCode != http.StatusForbidden {
		t.Errorf("an online run started by the admin key: %d %s, want 403", resp.StatusCode, out)
	}
}
