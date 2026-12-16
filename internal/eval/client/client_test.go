// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package client_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/client"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/eval/subscription"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// These tests set environment variables the fake runner reads, so none runs in parallel.

// fakeRunner is the fake runner binary TestMain builds.
var fakeRunner string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "bobr-client-test-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fakeRunner = filepath.Join(dir, "fake-runner")
	out, err := exec.Command(goBin(), "build", "-o", fakeRunner, "../subscription/cmd/fake-runner").CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "build the fake runner: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

const runnerCand = "runner:claude/haiku"

// newEnv is evaltest's env with dataset gold of 20 cases and suite smoke {good, regex GOOD}: the fake
// runner answers BAD on c12 and c18, so they score 0. The options reach it with the admin key.
func newEnv(t *testing.T) (*evaltest.Env, client.Options) {
	t.Helper()
	e := evaltest.Start(t)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(20)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "GOOD"})
	env := map[string]string{"BOBR_RUNNER_CLAUDE_BIN": fakeRunner}
	return e, client.Options{URL: e.Srv.URL, Key: e.Srv.AdminKey, Getenv: func(k string) string { return env[k] }}
}

// rowsOf answers the ledger rows of a run, polled for up to 5 seconds until there are at least want.
func rowsOf(t *testing.T, e *evaltest.Env, runID string, want int) []core.CallRow {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		e.Srv.Settle(t)
		rows, _, err := e.Srv.Store.ListCalls(context.Background(), e.Srv.Project, core.CallFilter{Run: runID, Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) >= want || time.Now().After(deadline) {
			return rows
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// runnerRows keeps the rows of vendor runner.claude.
func runnerRows(rows []core.CallRow) []core.CallRow {
	var out []core.CallRow
	for _, r := range rows {
		if r.Vendor == "runner.claude" {
			out = append(out, r)
		}
	}
	return out
}

// checkRunnerRows checks the runner rows of a run: one per result with a gen_call_id, each as the server
// forces it.
func checkRunnerRows(t *testing.T, run *core.EvalRun, rows []core.CallRow, results []core.EvalResult) {
	t.Helper()
	byCall := map[string]core.CallRow{}
	for _, r := range rows {
		switch {
		case r.Model != "haiku" || r.VendorModel != "fake-haiku" || r.CostUSD != 0 || r.CostSource != core.CostSubscription:
			t.Errorf("runner row %s: model %q vendor model %q cost %v source %q", r.ID, r.Model, r.VendorModel, r.CostUSD, r.CostSource)
		case r.Source != core.SourceEval || r.Trusted || r.Run != run.ID || r.Operation != "support.reply" || r.Usage.InputTokens <= 0:
			t.Errorf("runner row %s: source %q trusted %v run %q operation %q input tokens %d", r.ID, r.Source, r.Trusted, r.Run, r.Operation, r.Usage.InputTokens)
		case r.ID != r.CallID || r.Attempt != 1 || r.Status != "ok":
			t.Errorf("runner row %s: call id %s attempt %d status %s", r.ID, r.CallID, r.Attempt, r.Status)
		}
		byCall[r.CallID] = r
	}
	n := 0
	for _, res := range results {
		if res.Candidate != runnerCand {
			continue
		}
		n++
		if _, ok := byCall[res.GenCallID]; !ok {
			t.Errorf("result %s: no runner row for its gen_call_id %q", res.CaseID, res.GenCallID)
		}
	}
	if len(rows) != n {
		t.Errorf("%d runner rows for %d runner results", len(rows), n)
	}
}

// checkScores checks a run's runner results: 18 score 1, and c12 and c18 score 0.
func checkScores(t *testing.T, results []core.EvalResult, status string) {
	t.Helper()
	ones := 0
	for _, r := range results {
		if r.Candidate != runnerCand {
			continue
		}
		if r.Status != status || r.Score == nil {
			t.Errorf("result %s: status %s score %v, want %s and scored", r.CaseID, r.Status, r.Score, status)
			continue
		}
		want := 1.0
		if r.CaseID == "c12" || r.CaseID == "c18" {
			want = 0
		}
		if *r.Score != want {
			t.Errorf("result %s scores %v, want %v", r.CaseID, *r.Score, want)
		}
		if want == 1 {
			ones++
		}
	}
	if ones != 18 {
		t.Errorf("%d runner results score 1, want 18", ones)
	}
}

// summaryScore answers the summary's score of a candidate.
func summaryScore(t *testing.T, run *core.EvalRun, cand string) core.CandidateSummary {
	t.Helper()
	if run.Summary == nil {
		t.Fatalf("run %s has no summary", run.ID)
	}
	for _, cs := range run.Summary.Candidates {
		if cs.Candidate == cand {
			return cs
		}
	}
	t.Fatalf("run %s has no summary of %s", run.ID, cand)
	return core.CandidateSummary{}
}

func near(v *float64, want float64) bool { return v != nil && math.Abs(*v-want) < 1e-9 }

func TestClientRun(t *testing.T) {
	e, o := newEnv(t)
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Split: core.SplitAll})
	if err != nil {
		t.Fatal(err)
	}
	if run.Executor != core.ExecutorClient || run.Status != core.RunDone {
		t.Fatalf("run: executor %s status %s (%s), want client and done", run.Executor, run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if len(results) != 20 {
		t.Fatalf("%d results, want 20", len(results))
	}
	checkScores(t, results, core.ResultOK)
	stored, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cs := summaryScore(t, stored, runnerCand); !near(cs.Score, 0.9) || cs.N != 20 || cs.Generated != 20 || stored.FinishedAt == nil {
		t.Fatalf("the server's summary %+v, want score 0.9 over 20 generated", cs)
	}
	checkRunnerRows(t, run, runnerRows(rowsOf(t, e, run.ID, 20)), results)
}

// TestClientRunStopsAtPrecision: the precision stop rule runs on the client over the results finished
// there, ends the run as done before every case ran, and the server keeps its reason.
func TestClientRunStopsAtPrecision(t *testing.T) {
	e, o := newEnv(t)
	e.Dataset(t, "wide", "support.reply", evaltest.Cases(60)...)
	e.Suite(t, "wide-smoke", "wide", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "GOOD"})
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "wide-smoke", Candidates: []string{runnerCand},
		Split: core.SplitAll, Precision: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != core.RunDone || run.StopReason != core.StopPrecision {
		t.Fatalf("run: status %s (%q), want done by precision", run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if len(results) < 20 || len(results) >= 60 {
		t.Fatalf("%d results, want at least 20 and fewer than 60", len(results))
	}
	for _, r := range results {
		if r.Status != core.ResultOK || r.State != core.StateScored {
			t.Errorf("result %s: status %s state %s, want ok and scored", r.CaseID, r.Status, r.State)
		}
	}
}

func TestClientRunWithGatewayBaseline(t *testing.T) {
	e, o := newEnv(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand},
		Baseline: "variant:default", Split: core.SplitAll})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != core.RunDone {
		t.Fatalf("run status %s (%s), want done", run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if len(results) != 40 {
		t.Fatalf("%d results, want 40", len(results))
	}
	rows := rowsOf(t, e, run.ID, 40)
	byCall := map[string]core.CallRow{}
	for _, r := range rows {
		byCall[r.CallID] = r
	}
	gateway := 0
	for _, r := range results {
		if r.Candidate != "variant:default" {
			continue
		}
		gateway++
		row, ok := byCall[r.GenCallID]
		if r.Status != core.ResultOK || !ok || row.Run != run.ID || row.Vendor != "fake-a" || r.Score == nil || *r.Score != 1 {
			t.Errorf("baseline result %s: status %s gen_call_id %q (row found %v, run %q)", r.CaseID, r.Status, r.GenCallID, ok, row.Run)
		}
	}
	if gateway != 20 {
		t.Fatalf("%d baseline results, want 20", gateway)
	}
	checkScores(t, results, core.ResultOK)
	checkRunnerRows(t, run, runnerRows(rows), results)
}

// TestClientRunWithJudge: the suite's judge scores on the client through the gateway, and its calls are
// the run's, at a cost.
func TestClientRunWithJudge(t *testing.T) {
	e, o := newEnv(t)
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(
		fakevendor.Rule{Model: "judge-1", Contains: "GOOD", Reply: fakevendor.Reply{Text: `{"helpful": {"reason": "answers it", "choice": "yes"}}`}},
		fakevendor.Rule{Model: "judge-1", Reply: fakevendor.Reply{Text: `{"helpful": {"reason": "does not answer", "choice": "no"}}`}},
	)
	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{Criteria: []core.Criterion{{Name: "helpful", Question: "Does the reply help?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}})
	e.Put(t, core.KindJudge, "helpful", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "judge-1", MaxTokens: 400})
	e.Put(t, core.KindSuite, "quality", core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Scorers: []core.ScorerSpec{
		{Name: "non-empty", Type: core.ScorerRegex, Pattern: `\S`, Required: true},
		{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"},
	}})
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "quality", Candidates: []string{runnerCand}, Split: core.SplitAll})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != core.RunDone {
		t.Fatalf("run status %s (%s), want done", run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	checkScores(t, results, core.ResultOK)
	for _, r := range results {
		if len(r.Scores) != 2 || r.Scores[1].Source != core.ScoreSourceJudge || r.CostUSD <= 0 {
			t.Errorf("result %s: scores %+v cost %v, want a code and a judge score at a cost", r.CaseID, r.Scores, r.CostUSD)
		}
	}
	rows := rowsOf(t, e, run.ID, 40)
	judged := 0
	for _, r := range rows {
		if r.Model == "judge-1" && r.CostUSD > 0 {
			judged++
		}
	}
	if judged != 20 {
		t.Fatalf("%d judge rows at a cost, want 20", judged)
	}
	checkRunnerRows(t, run, runnerRows(rows), results)
	if stored, _ := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, run.ID); stored == nil || stored.SpentUSD <= 0 {
		t.Fatalf("the run's spend is not the judges' cost: %+v", stored)
	}
}

// TestClientRunPairwise: the pair scorer runs on the client, and the server's summary counts the pairs it
// scored.
func TestClientRunPairwise(t *testing.T) {
	e, o := newEnv(t)
	e.Model(t, "judge-pair", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(
		fakevendor.Rule{Model: "judge-pair", Reply: fakevendor.Reply{Text: `{"helpful": {"reason": "both answer it", "choice": "tie"}}`}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{Criteria: []core.Criterion{{Name: "helpful", Question: "Does the reply help?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}, Weight: 1}}})
	zero := 0.0
	e.Put(t, core.KindJudge, "helpful-pair", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgePairwise, Model: "judge-pair",
		MaxTokens: 400, Temperature: &zero})
	e.Suite(t, "paired", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "GOOD"},
		core.ScorerSpec{Name: "pair", Type: core.ScorerPairwise, Judge: "helpful-pair"})
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "paired", Candidates: []string{runnerCand},
		Baseline: "variant:default", Split: core.SplitAll})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []*core.EvalRun{run, stored} {
		if r.Status != core.RunDone || r.Summary == nil || len(r.Summary.Pairwise) != 1 {
			t.Fatalf("run %s (%s) summary %+v, want done with one pairwise entry", r.Status, r.StopReason, r.Summary)
		}
		if ps := r.Summary.Pairwise[0]; ps.Candidate != runnerCand || ps.Pairs != 20 || ps.Ties != 20 || ps.GraderErrors != 0 {
			t.Fatalf("pairwise entry %+v, want 20 pairs of %s, all ties", ps, runnerCand)
		}
	}
}

// TestProofFailsMidRun: a runner proof that fails on a call fails the run with its reason, and the
// results not yet posted are dropped. A wrapper answers as an API key's runner once the fake runner has
// started 4 times: the proof and 3 calls.
func TestProofFailsMidRun(t *testing.T) {
	e, o := newEnv(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "runner.log")
	t.Setenv("FAKE_RUNNER_LOG", log)
	wrapper := filepath.Join(dir, "claude")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$(grep -c '^start ' '%s' 2>/dev/null)\" -ge 4 ]; then\n"+
		"  FAKE_RUNNER_API_KEY_SOURCE=ANTHROPIC_API_KEY\n  export FAKE_RUNNER_API_KEY_SOURCE\nfi\nexec '%s' \"$@\"\n", log, fakeRunner)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"BOBR_RUNNER_CLAUDE_BIN": wrapper}
	o.Getenv = func(k string) string { return env[k] }
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Split: core.SplitAll})
	if err != nil {
		t.Fatal(err)
	}
	const want = `runner proof failed: claude: apiKeySource is "ANTHROPIC_API_KEY", not "none"`
	stored, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, run.ID)
	if err != nil || run.Status != core.RunFailed || run.StopReason != want || stored.Status != core.RunFailed || stored.StopReason != want {
		t.Fatalf("run %s (%q), stored %+v (%v); want failed with %q", run.Status, run.StopReason, stored, err, want)
	}
	if n := len(e.Results(t, run.ID)); n != 0 {
		t.Fatalf("the failed run holds %d results, want none: they were not posted before the proof failed", n)
	}
}

func TestProofFailsBeforeRun(t *testing.T) {
	e, o := newEnv(t)
	t.Setenv("FAKE_RUNNER_API_KEY_SOURCE", "ANTHROPIC_API_KEY")
	_, err := client.Run(context.Background(), o, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}})
	var re *client.RunnerError
	if !errors.Is(err, subscription.ErrProof) || !errors.As(err, &re) || re.Runner != "claude" || !strings.Contains(err.Error(), "apiKeySource") {
		t.Fatalf("Run answered %v, want a failed claude proof naming apiKeySource", err)
	}
	runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{})
	if err != nil || len(runs) != 0 {
		t.Fatalf("%d runs (%v), want none", len(runs), err)
	}
	e.Srv.Settle(t)
	if rows, _, _ := e.Srv.Store.ListCalls(context.Background(), e.Srv.Project, core.CallFilter{}); len(rows) != 0 {
		t.Fatalf("%d ledger rows, want none", len(rows))
	}
}

// apiAnswer is an error answer of the admin API.
type apiAnswer struct {
	Error struct{ Code, Message string } `json:"error"`
}

func startAnswer(t *testing.T, e *evaltest.Env, in core.StartRun) (int, apiAnswer) {
	t.Helper()
	body, _ := json.Marshal(in)
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", string(body))
	var ans apiAnswer
	_ = json.Unmarshal(out, &ans)
	return resp.StatusCode, ans
}

func TestServerRefusesRunners(t *testing.T) {
	e, o := newEnv(t)
	code, ans := startAnswer(t, e, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}})
	if want := "candidate runner:claude/haiku runs on a subscription runner: run it with bobr eval run, which starts it on your machine"; code != http.StatusBadRequest || ans.Error.Message != want {
		t.Errorf("a server run with a runner candidate: %d %q, want 400 %q", code, ans.Error.Message, want)
	}

	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{Criteria: []core.Criterion{{Name: "helpful", Question: "Does the reply help?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}})
	e.Put(t, core.KindJudge, "on-sub", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Runner: "claude/sonnet"})
	e.Put(t, core.KindSuite, "sub-judged", core.SuiteSpec{Operation: "support.reply", Dataset: "gold",
		Scorers: []core.ScorerSpec{{Name: "helpful", Type: core.ScorerJudge, Judge: "on-sub"}}})
	const judgeRefusal = "judge on-sub runs on a subscription runner, which this version does not run"
	code, ans = startAnswer(t, e, core.StartRun{Suite: "sub-judged", Candidates: []string{"variant:default"}})
	if code != http.StatusBadRequest || ans.Error.Message != judgeRefusal {
		t.Errorf("a server run with a runner judge: %d %q", code, ans.Error.Message)
	}
	_, err := client.Run(context.Background(), o, core.StartRun{Suite: "sub-judged", Candidates: []string{runnerCand}})
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest || ae.Message != judgeRefusal {
		t.Errorf("a client run with a runner judge: %v", err)
	}

	code, ans = startAnswer(t, e, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Executor: core.ExecutorClient})
	if code != http.StatusBadRequest || ans.Error.Message != "a client run needs a runner candidate" {
		t.Errorf("a client run with no runner candidate: %d %q", code, ans.Error.Message)
	}
	code, ans = startAnswer(t, e, core.StartRun{Kind: core.RunKindRescore, Suite: "smoke", Candidates: []string{runnerCand}, Executor: core.ExecutorClient})
	if code != http.StatusBadRequest || ans.Error.Message != "a client run is of kind run" {
		t.Errorf("a client run of kind rescore: %d %q", code, ans.Error.Message)
	}

	// A key of role change does not see held-out cases, and a client run reads its cases on this machine.
	changer := o
	changer.Key = newKey(t, e, "changer")
	_, err = client.Run(context.Background(), changer, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}})
	if want := "a client run sends its cases to this machine: without held-out access, run it with --split dev"; !errors.As(err, &ae) ||
		ae.Status != http.StatusBadRequest || ae.Message != want {
		t.Errorf("a change key's client run on split all: %v, want 400 %q", err, want)
	}
	if runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{}); err != nil || len(runs) != 0 {
		t.Fatalf("%d runs written (%v), want none", len(runs), err)
	}
	if run, err := client.Run(context.Background(), changer, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Split: core.SplitDev}); err != nil || run.Status != core.RunDone {
		t.Fatalf("a change key's client run on split dev: %v %+v, want done", err, run)
	}
}

// newKey creates a key of role change and answers it.
func newKey(t *testing.T, e *evaltest.Env, name string) string {
	t.Helper()
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/keys", `{"name":"`+name+`","role":"change"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key %s: %d %s", name, resp.StatusCode, body)
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Key
}

// postAs posts a body to a run's route with a key ("" for the admin key) and answers the status and body.
func postAs(t *testing.T, e *evaltest.Env, key, path string, body any) (int, string) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var header []string
	if key != "" {
		header = []string{"Authorization", "Bearer " + key}
	}
	resp, out := e.Srv.Do(t, "POST", path, string(raw), header...)
	return resp.StatusCode, string(out)
}

// result is a good result of a run's case for a candidate, at repeat 0.
func result(run *core.EvalRun, caseID, cand, genCallID string) core.EvalResult {
	one := 1.0
	return core.EvalResult{ID: core.ResultID(run.ID, caseID, cand, 0), RunID: run.ID, CaseID: caseID, Candidate: cand,
		Split: core.SplitDev, Status: core.ResultOK, State: core.StateScored, Score: &one, GenCallID: genCallID,
		Output: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "GOOD reply"}}, FinishReason: "stop"}}
}

// runnerCall is a runner call row of the fake runner.
func runnerCall(id string) core.CallRow {
	return core.CallRow{ID: id, CallID: id, StartedAt: time.Now().UTC(), Vendor: "runner.claude", Model: "haiku", VendorModel: "fake-haiku",
		Status: "ok", Usage: core.Usage{InputTokens: 12, OutputTokens: 3}, LatencyMS: 40, FinishReason: "stop"}
}

type posted struct {
	Results []core.EvalResult `json:"results"`
	Calls   []core.CallRow    `json:"calls,omitempty"`
}

func TestPostChecks(t *testing.T) {
	e, _ := newEnv(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Baseline: "variant:default", Executor: core.ExecutorClient})
	server := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	serverRows := rowsOf(t, e, server.ID, 20)
	if len(serverRows) == 0 {
		t.Fatal("the server run made no call")
	}
	path := "/admin/v1/eval/runs/" + run.ID + "/results"
	id := core.NewID()
	good := posted{Results: []core.EvalResult{result(run, "c01", runnerCand, id)}, Calls: []core.CallRow{runnerCall(id)}}

	if code, out := postAs(t, e, newKey(t, e, "other"), path, good); code != http.StatusForbidden || !strings.Contains(out, "only the run's creator posts its results") {
		t.Errorf("another key: %d %s, want 403", code, out)
	}
	foreign := serverRows[0].CallID
	code, out := postAs(t, e, "", path, posted{Results: []core.EvalResult{result(run, "c02", "variant:default", foreign)}})
	if code != http.StatusBadRequest || !strings.Contains(out, "call "+foreign+" is not a call of run "+run.ID) {
		t.Errorf("a gateway result with another run's call: %d %s, want 400", code, out)
	}
	if code, out := postAs(t, e, "", path, posted{Results: good.Results}); code != http.StatusBadRequest || !strings.Contains(out, id) {
		t.Errorf("a runner result without its call row: %d %s, want 400 naming %s", code, out, id)
	}
	if code, out := postAs(t, e, "", path, posted{Results: []core.EvalResult{}, Calls: good.Calls}); code != http.StatusBadRequest || !strings.Contains(out, id) {
		t.Errorf("a call row no result names: %d %s, want 400 naming %s", code, out, id)
	}
	for i, want := range []int{1, 0} {
		code, out := postAs(t, e, "", path, good)
		var ans struct {
			Inserted int               `json:"inserted"`
			Reused   []core.EvalResult `json:"reused"`
		}
		if err := json.Unmarshal([]byte(out), &ans); code != http.StatusOK || err != nil || ans.Inserted != want {
			t.Fatalf("post %d of the good batch: %d %s, want inserted %d", i+1, code, out, want)
		}
	}
	time.Sleep(200 * time.Millisecond) // a second row, were one recorded, would be written by now
	if rows := runnerRows(rowsOf(t, e, run.ID, 1)); len(rows) != 1 || rows[0].ID != id || rows[0].CostUSD != 0 ||
		rows[0].CostSource != core.CostSubscription || rows[0].Source != core.SourceEval || rows[0].Trusted {
		t.Fatalf("runner rows %+v, want the one posted, at cost 0 from a subscription", rows)
	}
	if code, out := postAs(t, e, "", "/admin/v1/eval/runs/"+server.ID+"/results", posted{Results: []core.EvalResult{}}); code != http.StatusConflict {
		t.Errorf("a post to a server run: %d %s, want 409", code, out)
	}

	// One bad result or call row refuses the whole post with 400 naming it.
	badID := core.NewID()
	badResult := func(mod func(r *core.EvalResult)) posted {
		r := result(run, "c05", runnerCand, badID)
		mod(&r)
		p := posted{Results: []core.EvalResult{r}}
		if r.GenCallID != "" {
			p.Calls = []core.CallRow{runnerCall(r.GenCallID)}
		}
		return p
	}
	badCall := func(mod func(c *core.CallRow)) posted {
		c := runnerCall(badID)
		mod(&c)
		return posted{Results: []core.EvalResult{result(run, "c05", runnerCand, badID)}, Calls: []core.CallRow{c}}
	}
	two := 2.0
	for _, c := range []struct {
		name string
		body posted
		want string
	}{
		{"a repeat past the run's", badResult(func(r *core.EvalResult) { r.Repeat, r.ID = 1, core.ResultID(run.ID, "c05", runnerCand, 1) }), "repeat 1 is not within"},
		{"a score above 1", badResult(func(r *core.EvalResult) { r.Score = &two }), "a score must be from 0 to 1"},
		{"split all", badResult(func(r *core.EvalResult) { r.Split = core.SplitAll }), "split must be dev or holdout"},
		{"status done", badResult(func(r *core.EvalResult) { r.Status = core.RunDone }), "status must be ok, error, reused or skipped"},
		{"a label's score", badResult(func(r *core.EvalResult) {
			r.Scores = []core.Score{{Name: "good", Source: "label", State: core.StateScored, Value: r.Score}}
		}), "a score's source must be code or judge"},
		{"reused from no result", badResult(func(r *core.EvalResult) {
			r.Status, r.GenCallID, r.ConfigHash, r.ReusedFrom = core.ResultReused, "", "h", core.NewID()
		}), "is not a result of this project"},
		{"reused from another case", badResult(func(r *core.EvalResult) {
			r.Status, r.GenCallID, r.ConfigHash, r.ReusedFrom = core.ResultReused, "", "h", good.Results[0].ID
		}), "has another case or config hash"},
		{"a finish reason of its own", badCall(func(c *core.CallRow) { c.FinishReason = "whatever" }), "finish_reason must be"},
		{"an error kind of its own", badCall(func(c *core.CallRow) { c.Status, c.ErrorKind = "error", "made_up" }), "error_kind is not an error kind"},
		{"a long vendor model", badCall(func(c *core.CallRow) { c.VendorModel = strings.Repeat("m", 257) }), "vendor_model is longer than 256 bytes"},
	} {
		named := c.body.Results[0].ID
		if strings.HasPrefix(c.want, "finish_reason") || strings.HasPrefix(c.want, "error_kind") || strings.HasPrefix(c.want, "vendor_model") {
			named = badID
		}
		if code, out := postAs(t, e, "", path, c.body); code != http.StatusBadRequest || !strings.Contains(out, c.want) || !strings.Contains(out, named) {
			t.Errorf("%s: %d %s, want 400 %q naming %s", c.name, code, out, c.want, named)
		}
	}
	many := posted{}
	for range 201 {
		many.Results = append(many.Results, good.Results[0])
		many.Calls = append(many.Calls, good.Calls[0])
	}
	if code, out := postAs(t, e, "", path, posted{Results: many.Results}); code != http.StatusBadRequest || !strings.Contains(out, "at most 200 results") {
		t.Errorf("201 results: %d %s, want 400", code, out)
	}
	if code, out := postAs(t, e, "", path, posted{Results: many.Results[:1], Calls: many.Calls}); code != http.StatusBadRequest || !strings.Contains(out, "at most 200 calls") {
		t.Errorf("201 calls: %d %s, want 400", code, out)
	}

	// The server keeps a posted row's start between the run's creation and now, its latency from 0 to
	// 300000 ms, and of its usage the token counts only.
	early, late := core.NewID(), core.NewID()
	vendorCost := 12.5
	earlyCall, lateCall := runnerCall(early), runnerCall(late)
	earlyCall.StartedAt, earlyCall.LatencyMS = run.CreatedAt.Add(-time.Hour), 10_000_000
	earlyCall.Usage.Units, earlyCall.Usage.UnitKind, earlyCall.Usage.VendorCostUSD = 3, "bogus", &vendorCost
	lateCall.StartedAt, lateCall.LatencyMS = time.Now().Add(time.Hour), -5
	code, out = postAs(t, e, "", path, posted{Results: []core.EvalResult{result(run, "c06", runnerCand, early), result(run, "c07", runnerCand, late)},
		Calls: []core.CallRow{earlyCall, lateCall}})
	if code != http.StatusOK {
		t.Fatalf("a post of rows to clamp: %d %s", code, out)
	}
	rows := map[string]core.CallRow{}
	for _, r := range runnerRows(rowsOf(t, e, run.ID, 3)) {
		rows[r.ID] = r
	}
	er, lr := rows[early], rows[late]
	if d := er.StartedAt.Sub(run.CreatedAt); d < -time.Millisecond || d > time.Millisecond || er.LatencyMS != 300000 {
		t.Errorf("the early row starts %s after the run's creation with latency %d, want 0 and 300000", d, er.LatencyMS)
	}
	if lr.StartedAt.After(time.Now()) || lr.StartedAt.Before(run.CreatedAt) || lr.LatencyMS != 0 {
		t.Errorf("the late row starts at %s with latency %d, want by now and 0", lr.StartedAt, lr.LatencyMS)
	}
	if u := er.Usage; u.InputTokens != 12 || u.OutputTokens != 3 || u.Units != 0 || u.UnitKind != "" || u.VendorCostUSD != nil {
		t.Errorf("the early row's usage %+v, want its token counts only", u)
	}
}

// startCount counts the calls the fake runner started, proofs included.
func startCount(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "start ") {
			n++
		}
	}
	return n
}

func TestReuse(t *testing.T) {
	e, o := newEnv(t)
	log := filepath.Join(t.TempDir(), "runner.log")
	t.Setenv("FAKE_RUNNER_LOG", log)
	in := core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Split: core.SplitAll}
	first, err := client.Run(context.Background(), o, in)
	if err != nil || first.Status != core.RunDone {
		t.Fatalf("first run: %v %+v", err, first)
	}
	before := startCount(t, log)

	second, err := client.Run(context.Background(), o, in)
	if err != nil || second.Status != core.RunDone {
		t.Fatalf("second run: %v %+v", err, second)
	}
	if after := startCount(t, log); after != before+1 {
		t.Fatalf("the runner started %d times for the second run, want 1 (its proof)", after-before)
	}
	results := e.Results(t, second.ID)
	if len(results) != 20 {
		t.Fatalf("%d results, want 20", len(results))
	}
	checkScores(t, results, core.ResultReused)
	for _, r := range results {
		if want := core.ResultID(first.ID, r.CaseID, runnerCand, 0); r.ReusedFrom != want || r.GenCallID != "" || r.CostUSD != 0 || r.Output == nil {
			t.Errorf("result %s: reused_from %s gen_call_id %q cost %v, want %s, none and 0 with the output", r.CaseID, r.ReusedFrom, r.GenCallID, r.CostUSD, want)
		}
	}
	if cs := summaryScore(t, second, runnerCand); cs.Reused != 20 || !near(cs.Score, 0.9) {
		t.Errorf("second run's summary %+v, want 20 reused at 0.9", cs)
	}
	if rows := rowsOf(t, e, second.ID, 0); len(rows) != 0 {
		t.Fatalf("the second run recorded %d rows, want none", len(rows))
	}

	in.Fresh = true
	third, err := client.Run(context.Background(), o, in)
	if err != nil || third.Status != core.RunDone {
		t.Fatalf("fresh run: %v %+v", err, third)
	}
	if after := startCount(t, log); after != before+1+21 {
		t.Fatalf("the runner started %d times for the fresh run, want 21", after-before-1)
	}
	checkScores(t, e.Results(t, third.ID), core.ResultOK)
	checkRunnerRows(t, third, runnerRows(rowsOf(t, e, third.ID, 20)), e.Results(t, third.ID))
}

// afterPost runs after once the first post of results returns.
type afterPost struct {
	once  sync.Once
	after func()
}

func (a *afterPost) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/results") {
		a.once.Do(a.after)
	}
	return resp, err
}

func TestInterruptAndResume(t *testing.T) {
	e, o := newEnv(t)
	t.Setenv("FAKE_RUNNER_SLEEP", "200ms")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	interrupted := o
	interrupted.HTTP = &http.Client{Transport: &afterPost{after: func() { time.AfterFunc(700*time.Millisecond, cancel) }}}
	run, err := client.Run(ctx, interrupted, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Split: core.SplitAll})
	if !errors.Is(err, context.Canceled) || run == nil {
		t.Fatalf("Run answered %v and %v, want the context's error and the run", run, err)
	}
	stored, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, run.ID)
	if err != nil || stored.Status != core.RunRunning {
		t.Fatalf("the interrupted run: %+v %v, want running", stored, err)
	}
	if n := len(e.Results(t, run.ID)); n >= 20 {
		t.Fatalf("the interrupted run holds %d results, want fewer than 20", n)
	}

	done, err := client.Resume(context.Background(), o, run.ID)
	if err != nil || done.Status != core.RunDone {
		t.Fatalf("Resume: %v %+v", err, done)
	}
	results := e.Results(t, run.ID)
	if len(results) != 20 {
		t.Fatalf("%d results, want 20", len(results))
	}
	checkScores(t, results, core.ResultOK)
	time.Sleep(200 * time.Millisecond)
	checkRunnerRows(t, run, runnerRows(rowsOf(t, e, run.ID, 20)), results)
}

func TestFinishChecks(t *testing.T) {
	e, _ := newEnv(t)
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Executor: core.ExecutorClient})
	path := "/admin/v1/eval/runs/" + run.ID + "/finish"
	if code, out := postAs(t, e, newKey(t, e, "other"), path, map[string]string{"status": "done"}); code != http.StatusForbidden {
		t.Errorf("another key: %d %s, want 403", code, out)
	}
	if code, out := postAs(t, e, "", path, map[string]string{"status": "running"}); code != http.StatusBadRequest {
		t.Errorf("status running: %d %s, want 400", code, out)
	}
	if code, out := postAs(t, e, "", path, map[string]string{"status": "paused", "stop_reason": "daily_cap"}); code != http.StatusBadRequest {
		t.Errorf("paused without resume_at: %d %s, want 400", code, out)
	}
	code, out := postAs(t, e, "", path, map[string]string{"status": "done"})
	var ended core.EvalRun
	if err := json.Unmarshal([]byte(out), &ended); code != http.StatusOK || err != nil || ended.Status != core.RunDone || ended.Summary == nil {
		t.Fatalf("finish done: %d %s", code, out)
	}
	if code, out := postAs(t, e, "", path, map[string]string{"status": "done"}); code != http.StatusConflict {
		t.Errorf("a second finish: %d %s, want 409", code, out)
	}

	// A stop reason holds no NUL, and the server keeps its first 500 characters.
	run = e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Executor: core.ExecutorClient})
	path = "/admin/v1/eval/runs/" + run.ID + "/finish"
	if code, out := postAs(t, e, "", path, map[string]string{"status": "failed", "stop_reason": "no\x00pe"}); code != http.StatusBadRequest {
		t.Errorf("a stop reason with a NUL: %d %s, want 400", code, out)
	}
	code, out = postAs(t, e, "", path, map[string]string{"status": "failed", "stop_reason": strings.Repeat("é", 600)})
	if err := json.Unmarshal([]byte(out), &ended); code != http.StatusOK || err != nil || ended.StopReason != strings.Repeat("é", 500) {
		t.Fatalf("finish failed with a long reason: %d, reason of %d characters", code, len([]rune(ended.StopReason)))
	}
}

// lossy answers the first post of reuse keys 503 without sending it, and loses the answer to the first
// post of results and to the first finish after the server took them. It counts each kind.
type lossy struct {
	mu   sync.Mutex
	seen map[string]int
}

func (l *lossy) RoundTrip(req *http.Request) (*http.Response, error) {
	kind := ""
	if req.Method == http.MethodPost && req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		raw, _ := io.ReadAll(body)
		switch {
		case strings.HasSuffix(req.URL.Path, "/finish"):
			kind = "finish"
		case strings.Contains(string(raw), `"reuse":`):
			kind = "reuse"
		case strings.Contains(string(raw), `"results":[{`):
			kind = "results"
		}
	}
	l.mu.Lock()
	l.seen[kind]++
	n := l.seen[kind]
	l.mu.Unlock()
	switch {
	case kind == "reuse" && n == 1:
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{}, Request: req,
			Body: io.NopCloser(strings.NewReader(`{"error":{"code":"unavailable","message":"try again"}}`))}, nil
	case (kind == "results" || kind == "finish") && n == 1:
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return nil, errors.New("the answer was lost")
	}
	return http.DefaultTransport.RoundTrip(req)
}

// TestRetries: a post or a finish that meets a 5xx or a network error is sent again, a repeated post
// writes nothing twice, and a repeated finish the server already made answers the run.
func TestRetries(t *testing.T) {
	e, o := newEnv(t)
	l := &lossy{seen: map[string]int{}}
	o.HTTP = &http.Client{Transport: l}
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Split: core.SplitAll})
	if err != nil || run.Status != core.RunDone {
		t.Fatalf("Run: %v %+v, want done", err, run)
	}
	if l.seen["reuse"] != 2 || l.seen["results"] < 2 || l.seen["finish"] != 2 {
		t.Fatalf("posts by kind %v, want the reuse post, a post of results and the finish each sent again", l.seen)
	}
	results := e.Results(t, run.ID)
	if len(results) != 20 {
		t.Fatalf("%d results, want 20", len(results))
	}
	time.Sleep(200 * time.Millisecond) // a second row, were one recorded, would be written by now
	checkRunnerRows(t, run, runnerRows(rowsOf(t, e, run.ID, 20)), results)
}

// stopAfterFirstPost stops the run on the server once the client's first post returns.
type stopAfterFirstPost struct {
	t    *testing.T
	e    *evaltest.Env
	once sync.Once
}

func (s *stopAfterFirstPost) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/results") {
		s.once.Do(func() {
			path := strings.TrimSuffix(req.URL.Path, "/results") + "/stop"
			if r, out := s.e.Srv.Do(s.t, "POST", path, ""); r.StatusCode != http.StatusOK {
				s.t.Errorf("stop: %d %s", r.StatusCode, out)
			}
		})
	}
	return resp, err
}

// TestConflictEndsClient: a post the server refuses with 409, the run stopped elsewhere, ends the client
// with the run's status there.
func TestConflictEndsClient(t *testing.T) {
	e, o := newEnv(t)
	o.HTTP = &http.Client{Transport: &stopAfterFirstPost{t: t, e: e}}
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Split: core.SplitAll})
	if run == nil {
		t.Fatalf("Run answered no run and %v", err)
	}
	if want := "run " + run.ID + " is stopped on the server"; !errors.Is(err, core.ErrConflict) || err.Error() != want {
		t.Fatalf("Run answered %v, want %q", err, want)
	}
}

// TestStopRuleStops: a stop rule's stop gives each item that did not run a skipped result, posted, and
// the run ends stopped. The run's cap is below one gateway call: the baseline's first call is refused.
func TestStopRuleStops(t *testing.T) {
	e, o := newEnv(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	run, err := client.Run(context.Background(), o, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand},
		Baseline: "variant:default", Split: core.SplitAll, CapUSD: 1e-9})
	if err != nil || run.Status != core.RunStopped || run.StopReason != core.StopBudget {
		t.Fatalf("Run: %v %+v, want stopped by budget", err, run)
	}
	results := e.Results(t, run.ID)
	skipped := 0
	for _, r := range results {
		if r.Status == core.ResultSkipped {
			skipped++
		}
	}
	if len(results) != 40 || skipped == 0 {
		t.Fatalf("%d results, %d skipped; want 40 with some skipped", len(results), skipped)
	}
}

// TestPausedRuns: a run the daily cap creates paused is answered at once, and a resume runs it; a run its
// client finished paused is resumed, and a resume post with a bad result changes nothing.
func TestPausedRuns(t *testing.T) {
	e, o := newEnv(t)
	ctx := context.Background()
	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"daily_cap_usd": 0.01}})
	day := time.Now().UTC()
	if refused, err := e.Srv.Store.Reserve(ctx, e.Srv.Project, "earlier", day, 0.01, 100, 100, 100); err != nil || refused != "" {
		t.Fatalf("reserve: %q %v", refused, err)
	}
	if err := e.Srv.Store.Settle(ctx, e.Srv.Project, "earlier", day, 0.01, 0.01); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "runner.log")
	t.Setenv("FAKE_RUNNER_LOG", log)
	paused, err := client.Run(ctx, o, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Split: core.SplitAll})
	if err != nil || paused.Status != core.RunPaused || paused.StopReason != core.StopDailyCap {
		t.Fatalf("Run at the daily cap: %v %+v, want paused by daily_cap", err, paused)
	}
	if n := startCount(t, log); n != 1 {
		t.Fatalf("the runner started %d times, want 1 (its proof)", n)
	}
	if done, err := client.Resume(ctx, o, paused.ID); err != nil || done.Status != core.RunDone || len(e.Results(t, paused.ID)) != 20 {
		t.Fatalf("Resume: %v %+v, want done with 20 results", err, done)
	}

	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"daily_cap_usd": 1}})
	run := e.StartRun(t, core.StartRun{Suite: "smoke", Candidates: []string{runnerCand}, Executor: core.ExecutorClient, Split: core.SplitAll})
	code, out := postAs(t, e, "", "/admin/v1/eval/runs/"+run.ID+"/finish",
		map[string]any{"status": "paused", "stop_reason": "daily_cap", "resume_at": time.Now().Add(time.Hour)})
	var ended core.EvalRun
	if err := json.Unmarshal([]byte(out), &ended); code != http.StatusOK || err != nil || ended.Status != core.RunPaused || ended.FinishedAt != nil {
		t.Fatalf("finish paused: %d %s", code, out)
	}
	bad := result(run, "c01", runnerCand, "") // status ok with no gen_call_id
	code, out = postAs(t, e, "", "/admin/v1/eval/runs/"+run.ID+"/results", map[string]any{"results": []core.EvalResult{bad}, "resume": true})
	if stored, _ := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, run.ID); code != http.StatusBadRequest || stored == nil || stored.Status != core.RunPaused {
		t.Fatalf("a resume post with a bad result: %d %s, run %+v; want 400 and the run still paused", code, out, stored)
	}
	if done, err := client.Resume(ctx, o, run.ID); err != nil || done.Status != core.RunDone || len(e.Results(t, run.ID)) != 20 {
		t.Fatalf("Resume of the paused run: %v %+v, want done with 20 results", err, done)
	}
}

// goBin is the go binary of the toolchain running the tests: GOROOT's when it is known (a -trimpath
// build has none), else go on PATH.
func goBin() string {
	if root := runtime.GOROOT(); root != "" {
		return filepath.Join(root, "bin", "go")
	}
	return "go"
}
