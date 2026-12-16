// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/eval/testspend"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// The test spend tests run support.reply with max_tokens 512, so each call of a case reserves 4 input
// tokens and 512 output tokens of small-1 (0.001028 USD), and the fake vendor answers with 4 prompt
// and 500 completion tokens (0.001004 USD): a call never costs more than it reserved.

// spendEnv is evaltest's env with support.reply at max_tokens 512, the spend rule, n cases in dataset
// gold and suite smoke, and the project's tests settings (nil writes none).
func spendEnv(t *testing.T, n int, tests map[string]any) *evaltest.Env {
	t.Helper()
	awayFromMidnight(t)
	e := evaltest.Start(t)
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat",
		"settings": map[string]any{"model": "small-1", "max_tokens": 512}})
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply", Usage: &fakevendor.Usage{Prompt: 4, Completion: 500}}})
	if n > 0 {
		e.Dataset(t, "gold", "support.reply", evaltest.Cases(n)...)
		e.Suite(t, "smoke", "gold", goodRegex)
	}
	if tests != nil {
		e.Put(t, core.KindSettings, "project", map[string]any{"tests": tests})
	}
	return e
}

// awayFromMidnight skips the test in the 5 minutes before UTC midnight. The tests read today's date and the
// next midnight on their own clock and the server on its own, so a test that ran across midnight would see two
// days and fail.
func awayFromMidnight(t *testing.T) {
	t.Helper()
	if now := time.Now(); testspend.NextMidnight(now).Sub(now) < 5*time.Minute {
		t.Skip("the clock is within 5 minutes before UTC midnight")
	}
}

// today is the current UTC date.
func today() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// spendDay makes today's test spend usd, as an earlier call with tag run would have.
func spendDay(t *testing.T, e *evaltest.Env, run string, usd float64) {
	t.Helper()
	ctx := context.Background()
	refused, err := e.Srv.Store.Reserve(ctx, e.Srv.Project, run, today(), usd, 100, 100, 100)
	if err != nil || refused != "" {
		t.Fatalf("reserve %v for %s: refused by %q (%v)", usd, run, refused, err)
	}
	if err := e.Srv.Store.Settle(ctx, e.Srv.Project, run, today(), usd, usd); err != nil {
		t.Fatal(err)
	}
}

// nativeCall posts a native call of support.reply with run tag run ("" sends none).
func nativeCall(t *testing.T, e *evaltest.Env, run string, header ...string) (*http.Response, []byte) {
	t.Helper()
	body := `{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"[q01] question 01"}]}]}}`
	if run != "" {
		header = append(header, core.HeaderRun, run)
	}
	return e.Srv.Do(t, "POST", "/v1/calls", body, header...)
}

// wantBudgetRefusal checks a 429 budget_exceeded answer blocked by budget name.
func wantBudgetRefusal(t *testing.T, resp *http.Response, body []byte, name string) {
	t.Helper()
	var ans struct {
		Error struct{ Code, Kind string } `json:"error"`
	}
	_ = json.Unmarshal(body, &ans)
	if resp.StatusCode != http.StatusTooManyRequests || ans.Error.Code != "budget_exceeded" || ans.Error.Kind != "budget" {
		t.Fatalf("answered %d %s, want 429 budget_exceeded", resp.StatusCode, body)
	}
	h := resp.Header.Get(core.HeaderBudget)
	if !strings.Contains(h, `name="`+name+`"`) || !strings.Contains(h, "action=blocked") {
		t.Fatalf("%s is %q, want name %q and action blocked", core.HeaderBudget, h, name)
	}
}

// runCallRows answers the ledger rows of a run tag.
func runCallRows(t *testing.T, e *evaltest.Env, run string) []core.CallRow {
	t.Helper()
	e.Srv.Settle(t)
	rows, _, err := e.Srv.Store.ListCalls(context.Background(), e.Srv.Project, core.CallFilter{Run: run, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestTestSpendGatewayRunCap(t *testing.T) {
	e := spendEnv(t, 0, map[string]any{"run_cap_usd": 0.0005})
	resp, body := nativeCall(t, e, "playground-1")
	wantBudgetRefusal(t, resp, body, "run:playground-1")
	if n := len(e.Fake.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests, want none", n)
	}
	rows := runCallRows(t, e, "playground-1")
	if len(rows) == 0 {
		t.Fatal("no ledger row for the refused call")
	}
	for _, r := range rows {
		if r.ErrorKind != core.ErrBudget || r.BudgetAction != core.BudgetBlocked || r.BudgetName != "run:playground-1" {
			t.Errorf("row: error kind %q, budget %q %q; want budget, blocked, run:playground-1", r.ErrorKind, r.BudgetAction, r.BudgetName)
		}
	}
	// The same call with no run tag is not a test call.
	if resp, body := nativeCall(t, e, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("with no run tag: %d %s, want 200", resp.StatusCode, body)
	}
}

func TestTestSpendGatewayDailyCap(t *testing.T) {
	e := spendEnv(t, 0, map[string]any{"daily_cap_usd": 0.01})
	spendDay(t, e, "earlier", 0.01)
	resp, body := nativeCall(t, e, "try-1")
	wantBudgetRefusal(t, resp, body, core.TestDailyBudget)
	if resp.Header.Get("Retry-After") == "" || !strings.Contains(resp.Header.Get(core.HeaderBudget), "resets=") {
		t.Fatalf("no Retry-After (%q) or reset time (%q): the daily cap resets at midnight", resp.Header.Get("Retry-After"), resp.Header.Get(core.HeaderBudget))
	}
	if n := len(e.Fake.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests, want none", n)
	}
	if resp, body := nativeCall(t, e, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("with no run tag: %d %s, want 200", resp.StatusCode, body)
	}
}

func TestTestSpendGatewayPlaygroundCap(t *testing.T) {
	e := spendEnv(t, 0, map[string]any{"playground_daily_cap_usd": 0.000001})
	spendDay(t, e, "playground-1", 0.001) // one playground call already spent today
	resp, body := nativeCall(t, e, "playground-2")
	wantBudgetRefusal(t, resp, body, core.TestPlaygroundBudget)
	if resp, body := nativeCall(t, e, "try-1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("try-1: %d %s, want 200: the playground's cap counts only playground tags", resp.StatusCode, body)
	}
}

func TestTestSpendStartPausedAtDailyCap(t *testing.T) {
	e := spendEnv(t, 2, map[string]any{"daily_cap_usd": 0.01})
	spendDay(t, e, "earlier", 0.01)
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	midnight := testspend.NextMidnight(time.Now())
	if run.Status != core.RunPaused || run.StopReason != core.StopDailyCap || run.ResumeAt == nil || !run.ResumeAt.Equal(midnight) {
		t.Fatalf("run %s (%s) resuming at %v, want paused by daily_cap until %s", run.Status, run.StopReason, run.ResumeAt, midnight)
	}
	stored, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, run.ID)
	if err != nil || stored.Status != core.RunPaused {
		t.Fatalf("the stored run: %+v (%v), want paused", stored, err)
	}
	if got := e.Results(t, run.ID); len(got) != 0 {
		t.Fatalf("%d results, want none", len(got))
	}
	if n := len(e.Fake.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests, want none", n)
	}
}

func TestTestSpendDailyCapPausesRun(t *testing.T) {
	// The daily cap holds about 4 of the 10 calls: the run pauses when the cap refuses one.
	e := spendEnv(t, 10, map[string]any{"daily_cap_usd": 0.005})
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	midnight := testspend.NextMidnight(time.Now())
	if run.Status != core.RunPaused || run.StopReason != core.StopDailyCap || run.ResumeAt == nil || !run.ResumeAt.Equal(midnight) || run.FinishedAt != nil {
		t.Fatalf("run %s (%s) resuming at %v, want paused by daily_cap until %s", run.Status, run.StopReason, run.ResumeAt, midnight)
	}
	if ok := countBy(e.Results(t, run.ID), func(r core.EvalResult) string { return r.Status })[core.ResultOK]; ok == 0 || ok >= 10 {
		t.Fatalf("%d results ok, want some and fewer than 10", ok)
	}
}

func TestTestSpendRunCapStops(t *testing.T) {
	e := spendEnv(t, 10, nil)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll, CapUSD: 0.01})
	if run.Status != core.RunStopped || run.StopReason != core.StopBudget || run.CapUSD != 0.01 {
		t.Fatalf("run %s (%s) with cap %v, want stopped by budget with cap 0.01", run.Status, run.StopReason, run.CapUSD)
	}
	results := e.Results(t, run.ID)
	byStatus := countBy(results, func(r core.EvalResult) string { return r.Status })
	if byStatus[core.ResultOK] == 0 || byStatus[core.ResultOK] >= 10 || len(results) != 10 {
		t.Fatalf("results by status %v, want 10 with some and fewer than 10 ok", byStatus)
	}
	for _, r := range results {
		if r.Status == core.ResultError && r.ErrorKind != string(core.ErrBudget) {
			t.Errorf("result %s: error %q, want budget", r.CaseID, r.ErrorKind)
		}
	}

	// The run's spend is its ledger's, within its cap.
	rows := runCallRows(t, e, run.ID)
	var ledger float64
	blocked := 0
	for _, r := range rows {
		ledger += r.CostUSD
		if r.ErrorKind == core.ErrBudget && r.BudgetAction == core.BudgetBlocked && r.BudgetName == "run:"+run.ID {
			blocked++
		}
	}
	if run.SpentUSD <= 0 || run.SpentUSD > 0.01 || math.Abs(run.SpentUSD-ledger) > 1e-8 {
		t.Fatalf("spent %v, ledger %v; want the ledger's, above 0 and at most 0.01", run.SpentUSD, ledger)
	}
	if blocked == 0 {
		t.Fatalf("no ledger row of the run blocked by run:%s among %d", run.ID, len(rows))
	}

	// The run's counter is closed: a later call with its tag is refused.
	resp, body := nativeCall(t, e, run.ID)
	wantBudgetRefusal(t, resp, body, "run:"+run.ID)

	// A run that ends done also takes its spend from the ledger and closes its counter. It is fresh,
	// so it makes its calls instead of reusing the first run's results.
	done := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Sample: 2, Fresh: true})
	if done.Status != core.RunDone {
		t.Fatalf("the second run is %s (%s), want done", done.Status, done.StopReason)
	}
	ledger = 0
	for _, r := range runCallRows(t, e, done.ID) {
		ledger += r.CostUSD
	}
	if done.SpentUSD <= 0 || math.Abs(done.SpentUSD-ledger) > 1e-8 {
		t.Fatalf("the done run spent %v, its ledger %v", done.SpentUSD, ledger)
	}
	resp, body = nativeCall(t, e, done.ID)
	wantBudgetRefusal(t, resp, body, "run:"+done.ID)
}

func TestTestSpendCapNeedsAdmin(t *testing.T) {
	e := spendEnv(t, 1, nil)
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/keys", `{"name":"ci","role":"change"}`, core.HeaderReason, "test")
	var key struct{ Key string }
	if err := json.Unmarshal(out, &key); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create a change key: %d %s", resp.StatusCode, out)
	}
	body := `{"suite":"smoke","candidates":["variant:default"],"cap_usd":6}`
	resp, out = e.Srv.Do(t, "POST", "/admin/v1/eval/runs", body, "Authorization", "Bearer "+key.Key)
	var ans struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	_ = json.Unmarshal(out, &ans)
	if resp.StatusCode != http.StatusForbidden || ans.Error.Code != "forbidden" ||
		ans.Error.Message != "a cap above tests.run_cap_usd (5) needs the admin role" {
		t.Fatalf("a change key asking for cap 6: %d %s, want 403 forbidden", resp.StatusCode, out)
	}
	// A cap at the run cap needs no admin.
	resp, out = e.Srv.Do(t, "POST", "/admin/v1/eval/runs", `{"suite":"smoke","candidates":["variant:default"],"cap_usd":5}`, "Authorization", "Bearer "+key.Key)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("a change key asking for cap 5: %d %s, want 201", resp.StatusCode, out)
	}
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, CapUSD: 6})
	if run.CapUSD != 6 {
		t.Fatalf("the admin's run has cap %v, want 6", run.CapUSD)
	}
	e.Wait(t, run.ID)
}

func TestTestSpendServerRunTakesSmallerCap(t *testing.T) {
	ctx := context.Background()
	e := spendEnv(t, 1, nil)
	e.Put(t, core.KindSuite, "big", core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Scorers: []core.ScorerSpec{goodRegex}, CapUSD: 8})
	server := core.Principal{Project: e.Srv.Project, Name: "evals", Kind: "key", Role: core.RoleChange}
	run, err := e.Srv.Parts.Evals.Start(ctx, server, core.StartRun{Suite: "big", Candidates: []string{"variant:default"}})
	if err != nil {
		t.Fatal(err)
	}
	if run.CapUSD != 5 {
		t.Fatalf("the server's run has cap %v, want 5 (the smaller of the suite's 8 and tests.run_cap_usd)", run.CapUSD)
	}
	var capUSD float64
	if err := e.Srv.Store.Pool().QueryRow(ctx, `SELECT cap_usd::float8 FROM test_spend_runs WHERE project = $1 AND run = $2`,
		e.Srv.Project, run.ID).Scan(&capUSD); err != nil || capUSD != 5 {
		t.Fatalf("the run's counter has cap %v (%v), want 5", capUSD, err)
	}
	e.Wait(t, run.ID)
}

func TestResumePausedLoop(t *testing.T) {
	ctx := context.Background()
	e := spendEnv(t, 2, map[string]any{"daily_cap_usd": 0.01})
	spendDay(t, e, "earlier", 0.01)
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	if run.Status != core.RunPaused {
		t.Fatalf("run %s, want paused", run.Status)
	}
	// The next UTC day has come: today's row is gone, and the run's resume time has passed.
	pool := e.Srv.Store.Pool()
	if _, err := pool.Exec(ctx, `DELETE FROM test_spend_days WHERE project = $1`, e.Srv.Project); err != nil {
		t.Fatal(err)
	}
	stored, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().UTC().Add(-time.Second)
	stored.ResumeAt = &past
	if err := e.Srv.Store.UpdateRun(ctx, stored, core.RunPaused); err != nil {
		t.Fatal(err)
	}
	// A counter whose process died 20 minutes ago with a reservation.
	if refused, err := e.Srv.Store.Reserve(ctx, e.Srv.Project, "gone-1", today(), 0.003, 5, 50, 5); err != nil || refused != "" {
		t.Fatalf("reserve: %q %v", refused, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE test_spend_runs SET updated_at = now() - interval '20 minutes' WHERE project = $1 AND run = 'gone-1'`,
		e.Srv.Project); err != nil {
		t.Fatal(err)
	}

	svc := e.Srv.Parts.Evals.(*eval.Service)
	ran := false
	for _, j := range svc.Jobs() {
		if j.Name != "eval.resume_paused" {
			continue
		}
		if j.Every != time.Minute || j.PerProcess {
			t.Fatalf("job %s: every %s, per process %t; want a minute, under the job lock", j.Name, j.Every, j.PerProcess)
		}
		if err := j.Run(ctx, nil); err != nil {
			t.Fatal(err)
		}
		ran = true
	}
	if !ran {
		t.Fatal("no job eval.resume_paused")
	}
	var reserved float64
	if err := pool.QueryRow(ctx, `SELECT reserved_usd::float8 FROM test_spend_runs WHERE project = $1 AND run = 'gone-1'`,
		e.Srv.Project).Scan(&reserved); err != nil || reserved != 0 {
		t.Fatalf("the stale counter holds %v (%v), want 0", reserved, err)
	}
	got := e.Wait(t, run.ID)
	if got.Status != core.RunDone || len(e.Results(t, run.ID)) != 2 {
		t.Fatalf("after the loop: %s (%s); want done with 2 results", got.Status, got.StopReason)
	}
}
