// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/prompts"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The promotion check (promote.go): through the prompt guard with the CLI, and called directly.

const (
	promoPrompt = "support/reply-system"
	promoSuite  = "reply-quality"
	promoBase   = "stable"
	promoCand   = "settings:pin-v2.json"
)

// promoSetup starts a server where the admin wrote prompt promoPrompt at v1 and v2 with production on v1, each of
// suites naming it in promotes, and, unless gate is "", the project defaults' eval_gate.
func promoSetup(t *testing.T, gate string, suites ...string) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	promoPrompts(t, srv, promoPrompt)
	for _, s := range suites {
		promoPutSuite(t, srv, s, promoPrompt)
	}
	if gate != "" {
		srv.MustCLI(t, "set", "settings", "project", "--patch", `{"defaults": {"eval_gate": "`+gate+`"}}`, "--reason", "gate")
	}
	return srv
}

// promoPut writes one object with the admin key.
func promoPut(t *testing.T, srv *servertest.Server, kind core.Kind, name, spec string) {
	t.Helper()
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+string(kind)+"/"+url.PathEscape(name), `{"spec":`+spec+`}`, core.HeaderReason, "setup")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put %s %s: %d %s", kind, name, resp.StatusCode, body)
	}
}

// promoPrompts writes each prompt at v1 and v2, with production on v1.
func promoPrompts(t *testing.T, srv *servertest.Server, names ...string) {
	t.Helper()
	for _, name := range names {
		promoPut(t, srv, core.KindPrompt, name, `{"type": "text", "text": "You answer support mail."}`)
		promoPut(t, srv, core.KindPrompt, name, `{"type": "text", "text": "You answer support mail in two lines."}`)
		promoPut(t, srv, core.KindPromptLabels, name, `{"labels": {"production": 1}}`)
	}
}

// promoSuiteSpec is the suite every test writes: support.reply on dataset support-gold, one regex scorer, gate min_n 6.
func promoSuiteSpec(promotes ...string) core.SuiteSpec {
	return core.SuiteSpec{Operation: "support.reply", Dataset: "support-gold",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"}},
		Gate:    core.GateSpec{MinN: 6}, Promotes: promotes}
}

func promoPutSuite(t *testing.T, srv *servertest.Server, name string, promotes ...string) {
	t.Helper()
	spec, err := json.Marshal(promoSuiteSpec(promotes...))
	if err != nil {
		t.Fatal(err)
	}
	promoPut(t, srv, core.KindSuite, name, string(spec))
}

// promoResult is one result of the candidate: generated on prompt version (written in its run's ledger), or, with
// version 0, carrying genCallID and reusedFrom as given. The zero value is a skipped result with no generation call.
type promoResult struct {
	version    int64
	genCallID  string
	reusedFrom string
}

// promoRun is the run promoSeed writes. Zero values: suite promoSuite, executor server, status done, kind run.
type promoRun struct {
	suite, executor, status, kind string
	pass                          bool // the summary passes; else it regresses
	results                       []promoResult
}

// promoOn is n results generated on version.
func promoOn(version int64, n int) []promoResult {
	out := make([]promoResult, n)
	for i := range out {
		out[i].version = version
	}
	return out
}

// promoSummary is a summary of 6 cases scored by both sides: the candidate equals the baseline, or falls far below it.
func promoSummary(pass bool) *core.RunSummary {
	f := func(v float64) *float64 { return &v }
	side := func(name string, score, lo, hi float64) core.CandidateSummary {
		return core.CandidateSummary{Candidate: name, N: 6, Scored: 6, CodeScored: 6, Generated: 6,
			Score: f(score), Low: f(lo), High: f(hi), CodeScore: f(score), CodeLow: f(lo), CodeHigh: f(hi)}
	}
	cand, diff := side(promoCand, 1, 0.610, 1), core.PairedDiff{Candidate: promoCand, Baseline: promoBase, N: 6, Diff: f(0), Low: f(0), High: f(0)}
	if !pass {
		cand = side(promoCand, 0.333, 0.097, 0.700)
		diff.Diff, diff.Low, diff.High = f(-0.667), f(-1), f(-0.333)
	}
	return &core.RunSummary{Candidates: []core.CandidateSummary{side(promoBase, 1, 0.610, 1), cand},
		Diffs: []core.PairedDiff{diff}, CodeDiffs: []core.PairedDiff{diff}}
}

// promoSeed writes a run of the candidate against stable with its results and the ledger rows of their generation
// calls, and answers the run and the results. It first asserts with evalgate.Decide that the summary answers pass or
// regression as asked.
func promoSeed(t *testing.T, srv *servertest.Server, r promoRun) (*core.EvalRun, []core.EvalResult) {
	t.Helper()
	ctx := context.Background()
	cand, err := core.ParseCandidate(promoCand)
	if err != nil {
		t.Fatal(err)
	}
	suite := promoSuiteSpec(promoPrompt)
	now := time.Now().UTC()
	run := &core.EvalRun{ID: core.NewID(), Project: srv.Project, Kind: r.kind, Suite: r.suite, Specs: core.RunSpecs{Suite: &suite},
		Dataset: "support-gold", Split: core.SplitHoldout, Repeats: 1, Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: promoBase}, cand},
		Baseline: promoBase, Executor: r.executor, Status: r.status, CapUSD: 1, Summary: promoSummary(r.pass),
		// A running run keeps a fresh lease, so the server's lease loop never takes it.
		Owner: "promote-test", HeartbeatAt: &now, CreatedBy: "admin", CreatedByKind: "key"}
	run.Kind, run.Suite = promoOr(run.Kind, core.RunKindRun), promoOr(run.Suite, promoSuite)
	run.Executor, run.Status = promoOr(run.Executor, core.ExecutorServer), promoOr(run.Status, core.RunDone)

	want, probe := core.GateRegression, *run
	if r.pass {
		want = core.GatePass
	}
	probe.Status = core.RunDone
	if d, err := evalgate.Decide(ctx, srv.Store, &probe); err != nil || d.Answer != want {
		t.Fatalf("the seeded summary answers %+v %v, want %s", d, err, want)
	}
	if err := srv.Store.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}

	var results []core.EvalResult
	var rows []core.CallRow
	for i, res := range r.results {
		c := fmt.Sprintf("c%02d", i+1)
		one := 1.0
		er := core.EvalResult{ID: core.ResultID(run.ID, c, promoCand, 0), RunID: run.ID, Project: run.Project, CaseID: c,
			Candidate: promoCand, Split: core.SplitHoldout, Status: core.ResultOK, State: core.StateScored, Score: &one, CodeScore: &one,
			GenCallID: res.genCallID, ReusedFrom: res.reusedFrom}
		switch {
		case res.reusedFrom != "":
			er.Status = core.ResultReused
		case res.version == 0 && res.genCallID == "":
			er.Status, er.State, er.Score, er.CodeScore = core.ResultSkipped, core.StateUnscored, nil, nil
		}
		if res.version > 0 {
			er.GenCallID = core.NewID()
			rows = append(rows, core.CallRow{ID: er.GenCallID, CallID: er.GenCallID, Attempt: 1, Project: run.Project, StartedAt: time.Now(),
				Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Status: "ok",
				CostSource: core.CostPriceTable, Source: core.SourceEval, Lane: core.LaneSync, Run: run.ID,
				PromptName: promoPrompt, PromptVersion: res.version})
		}
		results = append(results, er)
	}
	if _, err := srv.Store.PutResults(ctx, srv.Parts.EvalKeys, results); err != nil {
		t.Fatal(err)
	}
	if len(rows) > 0 {
		if _, err := srv.Store.InsertCalls(ctx, rows); err != nil {
			t.Fatal(err)
		}
	}
	return run, results
}

// promoOr is v, else def.
func promoOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// promoChangeKey answers a copy of srv whose CLI runs act as a new key of role change.
func promoChangeKey(t *testing.T, srv *servertest.Server) *servertest.Server {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name": "agent", "role": "change"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	as := *srv
	as.Env = maps.Clone(srv.Env)
	as.Env["BOBR_KEY"] = out.Key
	return &as
}

// promoMove moves production of prompt to v2 through `bobr set` as as, and fails unless it exits code with every one
// of want in stderr.
func promoMove(t *testing.T, as *servertest.Server, prompt string, code int, want ...string) {
	t.Helper()
	out, errOut, got := as.CLI(t, "set", "prompt_labels", prompt, "--patch", `{"labels": {"production": 2}}`, "--reason", "promote", "--on-behalf-of", "OPS-1")
	if got != code {
		t.Fatalf("move %s: exit %d, want %d; stdout %q, stderr %q", prompt, got, code, out, errOut)
	}
	for _, w := range want {
		if !strings.Contains(errOut, w) {
			t.Fatalf("move %s: stderr %q does not hold %q", prompt, errOut, w)
		}
	}
}

// promoLabel fails unless `bobr get prompt_labels prompt --json` gives production at version.
func promoLabel(t *testing.T, srv *servertest.Server, prompt string, version int64) {
	t.Helper()
	var obj core.Object
	var spec core.PromptLabelsSpec
	out := srv.MustCLI(t, "get", "prompt_labels", prompt, "--json")
	if json.Unmarshal([]byte(out), &obj) != nil || json.Unmarshal(obj.Spec, &spec) != nil || spec.Labels["production"] != version {
		t.Fatalf("prompt_labels %s: %s, want production %d", prompt, out, version)
	}
}

// promoCheck calls the check directly on moving production of promoPrompt from v1 to v2 in project.
func promoCheck(t *testing.T, project string, st core.Store, operations ...string) core.CheckResult {
	t.Helper()
	return eval.PromotionCheck(st)(context.Background(), prompts.MoveInput{Project: project, Name: promoPrompt, Label: "production",
		From: 1, To: 2, Operations: operations})
}

const promoNoRun = "suite reply-quality has no finished server run on support/reply-system v2"

func TestPromotionNoSuiteFails(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired)
	promoPutSuite(t, srv, promoSuite, "support/reply") // another prompt: promotes holds the name exactly
	promoMove(t, promoChangeKey(t, srv), promoPrompt, cli.ExitAPI, "check_failed", "eval_gate",
		"no suite covers support/reply-system: add support/reply-system to a suite's promotes, or an admin moves the label with --force --note \"<why>\"")
	promoLabel(t, srv, promoPrompt, 1)
}

func TestPromotionNoRunFails(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	promoMove(t, promoChangeKey(t, srv), promoPrompt, cli.ExitAPI, "check_failed", "eval_gate", promoNoRun)
	promoLabel(t, srv, promoPrompt, 1)
}

func TestPromotionPassingRunPasses(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	// A skipped result has no generation call and is left out.
	promoSeed(t, srv, promoRun{pass: true, results: append([]promoResult{{}}, promoOn(2, 6)...)})
	promoMove(t, promoChangeKey(t, srv), promoPrompt, cli.ExitOK)
	promoLabel(t, srv, promoPrompt, 2)
}

func TestPromotionClientRunDoesNotCount(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	promoSeed(t, srv, promoRun{executor: core.ExecutorClient, pass: true, results: promoOn(2, 6)})
	promoMove(t, promoChangeKey(t, srv), promoPrompt, cli.ExitAPI, "check_failed", "eval_gate", promoNoRun)
	promoLabel(t, srv, promoPrompt, 1)
}

func TestPromotionOtherVersionDoesNotCount(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	promoSeed(t, srv, promoRun{pass: true, results: promoOn(1, 6)})
	promoMove(t, promoChangeKey(t, srv), promoPrompt, cli.ExitAPI, "check_failed", "eval_gate", promoNoRun)
	promoLabel(t, srv, promoPrompt, 1)
}

func TestPromotionRegressionFails(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	run, _ := promoSeed(t, srv, promoRun{results: promoOn(2, 6)})
	promoMove(t, promoChangeKey(t, srv), promoPrompt, cli.ExitAPI, "check_failed", "eval_gate",
		"suite reply-quality: the gate answered regression on run "+run.ID+": diff -0.667")
	promoLabel(t, srv, promoPrompt, 1)
}

func TestPromotionAdminMovesByHand(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	promoMove(t, srv, promoPrompt, cli.ExitOK)
	promoLabel(t, srv, promoPrompt, 2)
}

func TestPromotionGateOffByDefault(t *testing.T) {
	srv := promoSetup(t, "", promoSuite)
	promoMove(t, promoChangeKey(t, srv), promoPrompt, cli.ExitOK)
	promoLabel(t, srv, promoPrompt, 2)
}

func TestPromotionAdvisoryLetsTheMoveThrough(t *testing.T) {
	srv := promoSetup(t, core.EvalGateAdvisory, promoSuite)
	promoPrompts(t, srv, "support/greeting") // no suite names it
	change := promoChangeKey(t, srv)
	promoMove(t, change, promoPrompt, cli.ExitOK)
	promoLabel(t, srv, promoPrompt, 2)
	promoMove(t, change, "support/greeting", cli.ExitOK)
	promoLabel(t, srv, "support/greeting", 2)

	// The failure is still shown: advisory, not OK.
	if r := promoCheck(t, srv.Project, srv.Store); r.OK || !r.Advisory || r.Name != "eval_gate" || r.Message != promoNoRun {
		t.Fatalf("advisory check: %+v", r)
	}
}

func TestPromotionNewestRunDecides(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	promoSeed(t, srv, promoRun{pass: true, results: promoOn(2, 6)})
	newer, _ := promoSeed(t, srv, promoRun{results: promoOn(2, 6)})
	r := promoCheck(t, srv.Project, srv.Store)
	if r.OK || r.Advisory || !strings.HasPrefix(r.Message, "suite reply-quality: the gate answered regression on run "+newer.ID+": ") {
		t.Fatalf("check: %+v, want the regression of run %s", r, newer.ID)
	}
}

func TestPromotionSkipsUnfinishedRuns(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	done, _ := promoSeed(t, srv, promoRun{pass: true, results: promoOn(2, 6)})
	promoSeed(t, srv, promoRun{status: core.RunRunning, results: promoOn(2, 6)})
	promoSeed(t, srv, promoRun{status: core.RunPaused, results: promoOn(2, 6)})
	if r := promoCheck(t, srv.Project, srv.Store); !r.OK || r.Message != "suite reply-quality passed on run "+done.ID {
		t.Fatalf("check: %+v, want a pass on run %s", r, done.ID)
	}
}

// TestPromotionOnlineRunsDoNotHideTheGateRun: an online suite writes a run per window. More of them than the check
// reads of one kind still leave the gate run, of kind run, in its window.
func TestPromotionOnlineRunsDoNotHideTheGateRun(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	gate, _ := promoSeed(t, srv, promoRun{pass: true, results: promoOn(2, 6)})
	ctx := context.Background()
	for range 201 {
		now := time.Now().UTC()
		online := &core.EvalRun{ID: core.NewID(), Project: srv.Project, Kind: core.RunKindOnline, Suite: promoSuite,
			Split: core.SplitAll, Repeats: 1, Candidates: []core.Candidate{{Kind: core.CandidateRecorded, Raw: core.CandidateRecorded}},
			Executor: core.ExecutorServer, Status: core.RunDone, CapUSD: 1, CreatedBy: "bobr", CreatedByKind: "server", FinishedAt: &now}
		if err := srv.Store.CreateRun(ctx, online); err != nil {
			t.Fatal(err)
		}
	}
	if r := promoCheck(t, srv.Project, srv.Store); !r.OK || r.Message != "suite reply-quality passed on run "+gate.ID {
		t.Fatalf("check after 201 online runs: %+v, want a pass on run %s", r, gate.ID)
	}
}

// TestPromotionFollowsReusedFrom: a rescore run's reused results count through the gen_call_id the executor copies
// from their origin, a call of an earlier run. A reused result with no gen_call_id is not proven on the version:
// GetResult, the one store method that reads a result by id, needs the eval keys, which the check does not hold.
func TestPromotionFollowsReusedFrom(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	_, origin := promoSeed(t, srv, promoRun{results: promoOn(2, 6)})
	reused := make([]promoResult, len(origin))
	for i, o := range origin {
		reused[i] = promoResult{genCallID: o.GenCallID, reusedFrom: o.ID}
	}
	rescore, _ := promoSeed(t, srv, promoRun{kind: core.RunKindRescore, pass: true, results: reused})
	if r := promoCheck(t, srv.Project, srv.Store); !r.OK || r.Message != "suite reply-quality passed on run "+rescore.ID {
		t.Fatalf("check: %+v, want a pass on rescore run %s", r, rescore.ID)
	}

	// A newer regressing rescore with one result of its own on v2 and one reused result with no gen_call_id: not
	// proven, so it is passed over and the rescore before it still decides.
	promoSeed(t, srv, promoRun{kind: core.RunKindRescore, results: []promoResult{{version: 2}, {reusedFrom: origin[1].ID}}})
	if r := promoCheck(t, srv.Project, srv.Store); !r.OK || r.Message != "suite reply-quality passed on run "+rescore.ID {
		t.Fatalf("check after an unproven rescore: %+v, want a pass on run %s", r, rescore.ID)
	}
}

func TestPromotionMixedVersionsDoNotCount(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	promoSeed(t, srv, promoRun{pass: true, results: append(promoOn(2, 5), promoResult{version: 1})})
	if r := promoCheck(t, srv.Project, srv.Store); r.OK || r.Message != promoNoRun {
		t.Fatalf("check: %+v, want %q", r, promoNoRun)
	}
}

func TestPromotionEverySuiteMustPass(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, "a-suite", "b-suite")
	run, _ := promoSeed(t, srv, promoRun{suite: "a-suite", pass: true, results: promoOn(2, 6)})
	if r := promoCheck(t, srv.Project, srv.Store); r.OK || r.Message != "suite b-suite has no finished server run on support/reply-system v2" ||
		strings.Contains(r.Message, "a-suite") {
		t.Fatalf("check: %+v, want only b-suite named", r)
	}
	promoSeed(t, srv, promoRun{suite: "b-suite", pass: true, results: promoOn(2, 6)})
	r := promoCheck(t, srv.Project, srv.Store)
	if !r.OK || !strings.HasPrefix(r.Message, "suite a-suite passed on run "+run.ID+"; suite b-suite passed on run ") {
		t.Fatalf("check with both suites passing: %+v", r)
	}
}

func TestPromotionModeFromOperations(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings": {"eval_gate": "advisory"}}`, "--reason", "gate")

	if r := promoCheck(t, srv.Project, srv.Store, "support.reply"); r.OK || !r.Advisory || r.Message != promoNoRun {
		t.Fatalf("support.reply under its group's advisory: %+v", r)
	}
	if r := promoCheck(t, srv.Project, srv.Store, "support.reply", "other.op"); r.OK || r.Advisory || r.Message != promoNoRun {
		t.Fatalf("support.reply and other.op, which reads the defaults' required: %+v", r)
	}
	srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings": {"eval_gate": "off"}}`, "--reason", "gate")
	if r := promoCheck(t, srv.Project, srv.Store, "support.reply"); !r.OK || r.Advisory || r.Message != "the eval gate is off for support/reply-system" {
		t.Fatalf("support.reply under its group's off: %+v", r)
	}
}

// promoBrokenRuns is a store whose ListEvalRuns fails.
type promoBrokenRuns struct{ core.Store }

func (promoBrokenRuns) ListEvalRuns(context.Context, string, core.RunFilter) ([]core.EvalRun, string, error) {
	return nil, "", errors.New("connection reset")
}

// promoBrokenSnapshot is a store whose LoadSnapshot fails.
type promoBrokenSnapshot struct{ core.Store }

func (promoBrokenSnapshot) LoadSnapshot(context.Context, string) (*core.Snapshot, error) {
	return nil, errors.New("connection reset")
}

// promoCountedCalls is a store that counts its ListCalls reads.
type promoCountedCalls struct {
	core.Store
	pages int
}

func (s *promoCountedCalls) ListCalls(ctx context.Context, project string, f core.CallFilter) ([]core.CallRow, string, error) {
	s.pages++
	return s.Store.ListCalls(ctx, project, f)
}

// TestPromotionOtherVersionReadsNoLedger: a run on another version is passed over on its first call, read alone,
// without paging the run's ledger rows.
func TestPromotionOtherVersionReadsNoLedger(t *testing.T) {
	srv := promoSetup(t, core.EvalGateRequired, promoSuite)
	promoSeed(t, srv, promoRun{pass: true, results: promoOn(1, 6)})
	st := &promoCountedCalls{Store: srv.Store}
	if r := promoCheck(t, srv.Project, st); r.OK || r.Message != promoNoRun || st.pages != 0 {
		t.Fatalf("check: %+v after %d ListCalls reads, want %q after none", r, st.pages, promoNoRun)
	}
}

func TestPromotionReadErrorFailsClosed(t *testing.T) {
	srv := promoSetup(t, core.EvalGateAdvisory, promoSuite)
	promoSeed(t, srv, promoRun{pass: true, results: promoOn(2, 6)})
	if r := promoCheck(t, srv.Project, promoBrokenRuns{srv.Store}); r.OK || !r.Advisory || r.Message != "suite reply-quality: cannot read its runs: connection reset" {
		t.Fatalf("check with runs that fail to read: %+v", r)
	}
	// The mode is unknown: the result counts.
	if r := promoCheck(t, srv.Project, promoBrokenSnapshot{srv.Store}); r.OK || r.Advisory || r.Message != "cannot read the eval gate setting: connection reset" {
		t.Fatalf("check with a snapshot that fails to read: %+v", r)
	}
}
