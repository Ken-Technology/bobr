// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestAcceptanceEvals runs the evals workstream's acceptance steps 1 to 13, 15 to 19 and 21 in order against
// bobr in process and two fake vendors that answer by examples/evals/fake-rules.json. Step 14 (real
// subscription runners) and step 20 (the app) run only in scripts/acceptance/evals.sh. It stops at the
// first failed step.
func TestAcceptanceEvals(t *testing.T) {
	acc := startEvalsAcceptance(t)
	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"step 1 register", acc.step1},
		{"step 2 dataset", acc.step2},
		{"step 3 smoke run", acc.step3},
		{"step 4 judge run", acc.step4},
		{"step 5 reuse", acc.step5},
		{"step 6 explain and held-out hygiene", acc.step6},
		{"step 7 run cap", acc.step7},
		{"step 8 new judge version", acc.step8},
		{"step 9 labels", acc.step9},
		{"step 10 calibrate", acc.step10},
		{"step 11 gate", acc.step11},
		{"step 12 demotion", acc.step12},
		{"step 13 subscription runner, faked", acc.step13},
		{"step 15 from calls, backfill, sensitive", acc.step15},
		{"step 16 online", acc.step16},
		{"step 17 scores from an app", acc.step17},
		{"step 18 import", acc.step18},
		{"step 19 daily cap", acc.step19},
		{"step 21 export", acc.step21},
	}
	for _, s := range steps {
		if !t.Run(s.name, s.run) {
			return
		}
		if s.name == "step 13 subscription runner, faked" {
			t.Log("step 14 runs only in scripts/acceptance/evals.sh, on a machine signed in to claude, codex and opencode")
		}
	}
}

// evalsAcc is the state the acceptance steps share: bobr with one server value per key, the two fake
// vendors, the repo root, and what each step leaves for a later one.
type evalsAcc struct {
	srv    *servertest.Server // the admin key
	change *servertest.Server // the same bobr with a change key
	call   *servertest.Server // the same bobr with a call key
	a, b   *fakevendor.Vendor
	root   string

	judgeRun   string            // step 4's run
	rescoreRun string            // step 8's run
	labels     map[string]string // step 9's choice by case id, from labels.csv
	prodCalls  []string          // step 15's 30 calls
}

func startEvalsAcceptance(t *testing.T) *evalsAcc {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	rules, err := os.ReadFile(filepath.Join(root, "examples", "evals", "fake-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	for _, v := range []*fakevendor.Vendor{a, b} {
		req, err := http.NewRequest("PUT", v.URL+"/_fake/rules", strings.NewReader(string(rules)))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Rules int `json:"rules"`
		}
		err = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || err != nil || out.Rules != 17 {
			t.Fatalf("PUT /_fake/rules with fake-rules.json: %d %+v %v; want 200 and 17 rules", resp.StatusCode, out, err)
		}
	}

	// The eval loops run every second, so the online, demote and resume loops do not make the test wait.
	shorten := func(p *api.Parts) {
		for i := range p.Jobs {
			if strings.HasPrefix(p.Jobs[i].Name, "eval.") && p.Jobs[i].Every > time.Second {
				p.Jobs[i].Every = time.Second
			}
		}
	}
	srv := servertest.Start(t, shorten)
	srv.RegisterSlice(t, a, b)
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"change_webhook_url": "`+a.URL+`/hook/changes"}`, "--reason", "eval demo")

	acc := &evalsAcc{srv: srv, a: a, b: b, root: root}
	acc.change = acc.as(t, "change")
	acc.call = acc.as(t, "call")
	return acc
}

// as creates a key of role with bobr key create and answers a copy of the server that uses it.
func (acc *evalsAcc) as(t *testing.T, role string) *servertest.Server {
	t.Helper()
	var out struct {
		Key string `json:"key"`
	}
	mustJSON(t, acc.srv.MustCLI(t, "key", "create", "evals-"+role, "--role", role, "--reason", "eval demo", "--json"), &out)
	if out.Key == "" {
		t.Fatalf("key create %s printed no key", role)
	}
	s := *acc.srv
	s.Env = maps.Clone(acc.srv.Env)
	s.Env["BOBR_KEY"] = out.Key
	s.AdminKey = out.Key
	return &s
}

// file is a path under the repo root.
func (acc *evalsAcc) file(parts ...string) string {
	return filepath.Join(append([]string{acc.root}, parts...)...)
}

// evalsCLIJSON runs a command with --json that must exit 0, decodes what it prints into v and answers it.
func evalsCLIJSON(t *testing.T, s *servertest.Server, v any, args ...string) string {
	t.Helper()
	out := s.MustCLI(t, append(args, "--json")...)
	if v != nil {
		mustJSON(t, out, v)
	}
	return out
}

// evalsRunOut is what bobr eval run, show and rescore print, in the fields the steps check.
type evalsRunOut struct {
	ID         string        `json:"id"`
	Kind       string        `json:"kind"`
	Status     string        `json:"status"`
	StopReason string        `json:"stop_reason"`
	ResumeAt   *string       `json:"resume_at"`
	Executor   string        `json:"executor"`
	SpentUSD   float64       `json:"spent_usd"`
	Summary    *evalsSummary `json:"summary"`
}

type evalsSummary struct {
	Candidates []evalsCandSummary `json:"candidates"`
	Diffs      []struct {
		Candidate string   `json:"candidate"`
		Baseline  string   `json:"baseline"`
		N         int      `json:"n"`
		Diff      *float64 `json:"diff"`
	} `json:"diffs"`
	Pairwise []struct {
		Judge     string   `json:"judge"`
		Candidate string   `json:"candidate"`
		Pairs     int      `json:"pairs"`
		Wins      int      `json:"wins"`
		Losses    int      `json:"losses"`
		Ties      int      `json:"ties"`
		FlipRate  *float64 `json:"flip_rate"`
	} `json:"pairwise"`
	Funnel *struct {
		Sampled          int `json:"sampled"`
		SkippedSampling  int `json:"skipped_sampling"`
		SkippedNoCapture int `json:"skipped_no_capture"`
	} `json:"funnel"`
}

type evalsCandSummary struct {
	Candidate    string   `json:"candidate"`
	N            int      `json:"n"`
	Scored       int      `json:"scored"`
	GraderErrors int      `json:"grader_errors"`
	Errors       int      `json:"errors"`
	Skipped      int      `json:"skipped"`
	Reused       int      `json:"reused"`
	Score        *float64 `json:"score"`
	Low          *float64 `json:"low"`
	High         *float64 `json:"high"`
	Interval     string   `json:"interval"`
	CodeScore    *float64 `json:"code_score"`
	CostUSD      float64  `json:"cost_usd"`
}

// only answers the run's one candidate summary.
func (r evalsRunOut) only(t *testing.T) evalsCandSummary {
	t.Helper()
	if r.Summary == nil || len(r.Summary.Candidates) != 1 {
		t.Fatalf("run %s: want a summary of one candidate, got %+v", r.ID, r.Summary)
	}
	return r.Summary.Candidates[0]
}

// evalsCallRow is one ledger row, in the fields the steps check.
type evalsCallRow struct {
	CallID       string  `json:"call_id"`
	Operation    string  `json:"operation"`
	Vendor       string  `json:"vendor"`
	Model        string  `json:"model"`
	Status       string  `json:"status"`
	ErrorKind    string  `json:"error_kind"`
	CostUSD      float64 `json:"cost_usd"`
	CostSource   string  `json:"cost_source"`
	Trusted      bool    `json:"trusted"`
	Source       string  `json:"source"`
	HasCapture   bool    `json:"has_capture"`
	BudgetAction string  `json:"budget_action"`
	BudgetName   string  `json:"budget_name"`
	Run          string  `json:"run"`
}

// evalsCalls lists every ledger row of a run with bobr calls list --run, page by page.
func evalsCalls(t *testing.T, s *servertest.Server, run string) []evalsCallRow {
	t.Helper()
	var rows []evalsCallRow
	cursor := ""
	for {
		args := []string{"calls", "list", "--run", run, "--limit", "200"}
		if cursor != "" {
			args = append(args, "--cursor", cursor)
		}
		var page struct {
			Calls      []evalsCallRow `json:"calls"`
			NextCursor string         `json:"next_cursor"`
		}
		evalsCLIJSON(t, s, &page, args...)
		rows = append(rows, page.Calls...)
		if page.NextCursor == "" {
			return rows
		}
		cursor = page.NextCursor
	}
}

// evalsByOp splits rows by operation.
func evalsByOp(rows []evalsCallRow) map[string][]evalsCallRow {
	out := map[string][]evalsCallRow{}
	for _, r := range rows {
		out[r.Operation] = append(out[r.Operation], r)
	}
	return out
}

// evalsNear fails unless got is within tol of want.
func evalsNear(t *testing.T, desc string, want float64, got *float64, tol float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > tol {
		t.Errorf("%s: want %v within %v, got %v", desc, want, tol, evalsShowNum(got))
	}
}

// evalsShowNum writes a number that may be missing, for a failure message.
func evalsShowNum(f *float64) string {
	if f == nil {
		return "null"
	}
	return fmt.Sprint(*f)
}

// evalsWaitFor polls cond every second until it holds or the time is up; it answers what cond last said.
func evalsWaitFor(t *testing.T, limit time.Duration, desc string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		ok, got := cond()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %v; last: %s", desc, limit, got)
		}
		time.Sleep(time.Second)
	}
}

// evalsWaitRun polls bobr eval show until the run is not running, at most 60 seconds.
func evalsWaitRun(t *testing.T, s *servertest.Server, id string) evalsRunOut {
	t.Helper()
	var run evalsRunOut
	evalsWaitFor(t, 60*time.Second, "run "+id+" ends", func() (bool, string) {
		evalsCLIJSON(t, s, &run, "eval", "show", id)
		return run.Status != "running", run.Status
	})
	return run
}

func (acc *evalsAcc) step1(t *testing.T) {
	srv := acc.srv
	srv.MustCLI(t, "apply", acc.file("examples", "evals", "demo.yaml"), "--reason", "eval demo")

	var status struct {
		Status string `json:"status"`
	}
	evalsCLIJSON(t, srv, &status, "judge", "status", "helpful")
	if status.Status != "uncalibrated" {
		t.Errorf("judge status helpful: %q, want uncalibrated", status.Status)
	}
	if n := evalsAuditCount(t, srv, "judge"); n != 2 {
		t.Errorf("audit list --kind judge: %d rows, want 2", n)
	}
	var judges []struct {
		Name string `json:"name"`
	}
	out := evalsCLIJSON(t, srv, &judges, "list", "judge")
	var names []string
	for _, o := range judges {
		names = append(names, o.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"helpful", "helpful-pair"}) {
		t.Errorf("list judge: %v, want helpful and helpful-pair\n%s", names, out)
	}
	var suite struct {
		Spec struct {
			Scorers []struct {
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"scorers"`
		} `json:"spec"`
	}
	evalsCLIJSON(t, srv, &suite, "get", "suite", "support-quality")
	if len(suite.Spec.Scorers) != 2 || suite.Spec.Scorers[0].Type != "regex" || suite.Spec.Scorers[1].Type != "judge" {
		t.Errorf("get suite support-quality: scorers %+v, want regex then judge", suite.Spec.Scorers)
	}

	_, errOut, code := srv.CLI(t, "set", "judge", "stray", "--spec", `{"rubric": "missing", "kind": "classify", "model": "judge-1"}`, "--reason", "eval demo")
	if code != 5 || !strings.Contains(errOut, "judge stray names rubric missing, which does not exist") {
		t.Errorf("set judge stray: exit %d, stderr %q; want 5 naming the rubric missing", code, errOut)
	}
	if n := evalsAuditCount(t, srv, "judge"); n != 2 {
		t.Errorf("after set judge stray: audit list --kind judge has %d rows, want 2", n)
	}
	if _, _, code := srv.CLI(t, "get", "judge", "stray"); code != 5 {
		t.Errorf("get judge stray: exit %d, want 5 (it was not written)", code)
	}
}

// evalsAuditCount counts the change rows of a kind.
func evalsAuditCount(t *testing.T, s *servertest.Server, kind string) int {
	t.Helper()
	var out struct {
		Changes []json.RawMessage `json:"changes"`
	}
	evalsCLIJSON(t, s, &out, "audit", "list", "--kind", kind, "--limit", "500")
	return len(out.Changes)
}

func (acc *evalsAcc) step2(t *testing.T) {
	srv := acc.srv
	gold := acc.file("examples", "evals", "support-gold.jsonl")
	srv.MustCLI(t, "dataset", "create", "support-gold", "--op", "support.reply")
	var counts struct {
		Added     int `json:"added"`
		Changed   int `json:"changed"`
		Unchanged int `json:"unchanged"`
	}
	evalsCLIJSON(t, srv, &counts, "dataset", "add", "support-gold", "--file", gold)
	if counts.Added != 40 || counts.Changed != 0 || counts.Unchanged != 0 {
		t.Errorf("dataset add: %+v, want 40 added", counts)
	}
	var ds struct {
		Cases   int `json:"cases"`
		Dev     int `json:"dev"`
		Holdout int `json:"holdout"`
	}
	evalsCLIJSON(t, srv, &ds, "dataset", "show", "support-gold")
	if ds.Cases != 40 || ds.Dev != 34 || ds.Holdout != 6 {
		t.Errorf("dataset show: %+v, want 40 cases, 34 dev, 6 held out", ds)
	}
	before := evalsAuditCount(t, srv, "dataset")
	evalsCLIJSON(t, srv, &counts, "dataset", "add", "support-gold", "--file", gold)
	if counts.Added != 0 || counts.Changed != 0 || counts.Unchanged != 40 {
		t.Errorf("dataset add again: %+v, want 40 unchanged", counts)
	}
	if after := evalsAuditCount(t, srv, "dataset"); after != before {
		t.Errorf("dataset add again wrote %d change rows, want none", after-before)
	}
}

// evalsSpendRows is bobr spend's rows, keyed, as JSON, to compare two readings.
func evalsSpendRows(t *testing.T, s *servertest.Server, args ...string) json.RawMessage {
	t.Helper()
	var out struct {
		Rows json.RawMessage `json:"rows"`
	}
	evalsCLIJSON(t, s, &out, append([]string{"spend"}, args...)...)
	return out.Rows
}

func (acc *evalsAcc) step3(t *testing.T) {
	srv := acc.srv
	prod := evalsSpendRows(t, srv, "--by", "operation", "--source", "gateway", "--tagged=false")
	var run evalsRunOut
	evalsCLIJSON(t, srv, &run, "eval", "run", "--suite", "support-smoke", "--candidate", "variant:default", "--split", "dev")
	c := run.only(t)
	if run.Status != "done" || c.N != 34 {
		t.Errorf("eval run: status %s, %d results; want done and 34", run.Status, c.N)
	}
	evalsNear(t, "smoke score", 1, c.Score, 0)
	rows := evalsCalls(t, srv, run.ID)
	if len(rows) != 34 {
		t.Errorf("calls list --run: %d rows, want 34", len(rows))
	}
	for _, r := range rows {
		if r.Operation != "support.reply" || r.Run != run.ID || r.Source != "eval" {
			t.Errorf("a ledger row of the run: %+v; want support.reply, run %s, source eval", r, run.ID)
			break
		}
	}
	// The production spend is unchanged.
	assertSameJSON(t, evalsSpendRows(t, srv, "--by", "operation", "--source", "gateway", "--tagged=false"), string(prod))
	var byRun struct {
		Rows []struct {
			Key     string  `json:"key"`
			Calls   int     `json:"calls"`
			CostUSD float64 `json:"cost_usd"`
		} `json:"rows"`
	}
	out := evalsCLIJSON(t, srv, &byRun, "spend", "--by", "run", "--run", run.ID)
	if len(byRun.Rows) != 1 || byRun.Rows[0].Key != run.ID || byRun.Rows[0].Calls != 34 || byRun.Rows[0].CostUSD <= 0 {
		t.Errorf("spend --by run --run %s: %s; want one row of 34 calls with a cost", run.ID, out)
	}
}

// evalsCLIFail runs a command with --json that must exit with code, and answers the error it printed.
func evalsCLIFail(t *testing.T, s *servertest.Server, code int, args ...string) (errCode, message string) {
	t.Helper()
	out, errOut, got := s.CLI(t, append(args, "--json")...)
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(out), &e)
	if got != code {
		t.Errorf("bobr %s: exit %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), got, code, out, errOut)
	}
	return e.Error.Code, e.Error.Message
}

func (acc *evalsAcc) step4(t *testing.T) {
	srv := acc.srv
	var run evalsRunOut
	evalsCLIJSON(t, srv, &run, "eval", "run", "--suite", "support-quality", "--candidate", "variant:default", "--split", "dev")
	acc.judgeRun = run.ID
	c := run.only(t)
	if run.Status != "done" || c.N != 34 || c.Scored != 33 || c.GraderErrors != 1 {
		t.Errorf("eval run: status %s, %d results, %d scored, %d grader errors; want done, 34, 33, 1", run.Status, c.N, c.Scored, c.GraderErrors)
	}
	evalsNear(t, "score", 0.939, c.Score, 0.0005)
	evalsNear(t, "Wilson low", 0.804, c.Low, 0.0005)
	evalsNear(t, "Wilson high", 0.983, c.High, 0.0005)
	if c.Interval != "wilson" {
		t.Errorf("interval %q, want wilson", c.Interval)
	}
	if run.SpentUSD <= 0.05 {
		t.Errorf("spent_usd %v, want above 0.05", run.SpentUSD)
	}
	var e struct {
		Results []struct {
			State  string `json:"state"`
			Scores []struct {
				State string `json:"state"`
			} `json:"scores"`
		} `json:"results"`
	}
	evalsCLIJSON(t, srv, &e, "eval", "explain", run.ID, "c05")
	if len(e.Results) != 1 || e.Results[0].State != "grader_error" {
		t.Errorf("explain c05: %+v, want one result, a grader error", e.Results)
	}
	judge := evalsByOp(evalsCalls(t, srv, run.ID))["eval.judge.helpful"]
	if len(judge) != 34 {
		t.Errorf("judge rows of the run: %d, want 34", len(judge))
	}
	for _, r := range judge {
		if r.Run != run.ID || r.Source != "eval" || r.HasCapture {
			t.Errorf("a judge row: %+v; want run %s, source eval and no capture", r, run.ID)
			break
		}
	}
}

func (acc *evalsAcc) step5(t *testing.T) {
	srv := acc.srv
	var run evalsRunOut
	evalsCLIJSON(t, srv, &run, "eval", "run", "--suite", "support-quality", "--candidate", "variant:default", "--split", "dev")
	c := run.only(t)
	if c.Reused != 34 || run.SpentUSD != 0 {
		t.Errorf("eval run again: reused %d, spent_usd %v; want 34 and 0", c.Reused, run.SpentUSD)
	}
	evalsNear(t, "score", 0.939, c.Score, 0.0005)
	if rows := evalsCalls(t, srv, run.ID); len(rows) != 0 {
		t.Errorf("calls list --run %s: %d rows, want none", run.ID, len(rows))
	}
}

// evalsExplainOut is what bobr eval explain prints, in the fields the steps check.
type evalsExplainOut struct {
	Results []struct {
		Candidate string          `json:"candidate"`
		DecidedBy string          `json:"decided_by"`
		State     string          `json:"state"`
		Output    json.RawMessage `json:"output"`
		Scores    []struct {
			Name         string   `json:"name"`
			Source       string   `json:"source"`
			Judge        string   `json:"judge"`
			JudgeVersion int64    `json:"judge_version"`
			State        string   `json:"state"`
			Choice       string   `json:"choice"`
			Reason       string   `json:"reason"`
			Value        *float64 `json:"value"`
		} `json:"scores"`
	} `json:"results"`
}

func (acc *evalsAcc) step6(t *testing.T) {
	srv := acc.srv
	var e evalsExplainOut
	evalsCLIJSON(t, srv, &e, "eval", "explain", acc.judgeRun, "c12")
	if len(e.Results) != 1 {
		t.Fatalf("explain c12: %d results, want 1", len(e.Results))
	}
	r := e.Results[0]
	if !strings.Contains(string(r.Output), "BAD reply") || r.DecidedBy != "helpful" {
		t.Errorf("explain c12: output %s, decided_by %q; want BAD reply decided by helpful", r.Output, r.DecidedBy)
	}
	judged := false
	for _, sc := range r.Scores {
		if sc.Source == "judge" {
			judged = true
			if sc.Judge != "helpful" || sc.JudgeVersion != 1 || sc.Choice != "no" || sc.Reason == "" {
				t.Errorf("explain c12: judge score %+v, want helpful v1, choice no with a reason", sc)
			}
		}
	}
	if !judged {
		t.Errorf("explain c12: no judge score in %+v", r.Scores)
	}

	var hold evalsRunOut
	evalsCLIJSON(t, srv, &hold, "eval", "run", "--suite", "support-quality", "--candidate", "variant:default", "--split", "holdout")
	code, msg := evalsCLIFail(t, acc.change, 5, "eval", "explain", hold.ID, "c09")
	if code != "forbidden" || !strings.Contains(msg, "held-out case") {
		t.Errorf("explain c09 with a change key: %s %q, want forbidden, held-out case", code, msg)
	}
	var shown evalsRunOut
	evalsCLIJSON(t, acc.change, &shown, "eval", "show", hold.ID)
	if c := shown.only(t); c.Score == nil || c.N != 6 {
		t.Errorf("eval show %s with a change key: %+v, want the aggregate score of 6 results", hold.ID, c)
	}
	// The held-out run's generation calls keep no capture a change key can read: their requests are the cases.
	gen := evalsByOp(evalsCalls(t, acc.change, hold.ID))["support.reply"]
	if len(gen) != 6 {
		t.Errorf("calls list --run %s with a change key: %d support.reply rows, want 6", hold.ID, len(gen))
	}
	for _, r := range gen {
		resp, body := acc.change.Do(t, "GET", "/admin/v1/calls/"+r.CallID+"/capture", "")
		if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
			t.Errorf("the capture of held-out generation call %s with a change key: %d %s, want 404 or 403", r.CallID, resp.StatusCode, body)
		}
	}
}

func (acc *evalsAcc) step7(t *testing.T) {
	srv := acc.srv
	var run evalsRunOut
	evalsCLIJSON(t, srv, &run, "eval", "run", "--suite", "support-quality", "--candidate", "variant:default", "--split", "dev", "--fresh", "--cap", "0.05")
	c := run.only(t)
	if run.Status != "stopped" || run.StopReason != "budget" || run.SpentUSD > 0.05 {
		t.Errorf("eval run --cap 0.05: status %s, stop_reason %s, spent_usd %v; want stopped, budget, at most 0.05", run.Status, run.StopReason, run.SpentUSD)
	}
	if c.N != 34 || c.Scored >= 34 || c.Skipped == 0 {
		t.Errorf("eval run --cap 0.05: %d results, %d scored, %d skipped; want 34, fewer than 34 scored, some skipped", c.N, c.Scored, c.Skipped)
	}
	var results struct {
		Results []struct {
			Status string `json:"status"`
		} `json:"results"`
	}
	evalsCLIJSON(t, srv, &results, "eval", "results", run.ID)
	skipped := 0
	for _, r := range results.Results {
		if r.Status == "skipped" {
			skipped++
		}
	}
	if len(results.Results) != 34 || skipped == 0 {
		t.Errorf("eval results %s: %d results, %d skipped; want 34 with the unrun ones skipped", run.ID, len(results.Results), skipped)
	}
	blocked := false
	for _, r := range evalsCalls(t, srv, run.ID) {
		if r.ErrorKind == "budget" && r.BudgetAction == "blocked" && r.BudgetName == "run:"+run.ID {
			blocked = true
		}
	}
	if !blocked {
		t.Errorf("no ledger row of run %s with error kind budget, budget action blocked and budget name run:%s", run.ID, run.ID)
	}
	if code, _ := evalsCLIFail(t, acc.change, 5, "eval", "run", "--suite", "support-quality", "--candidate", "variant:default", "--split", "dev", "--cap", "6"); code != "forbidden" {
		t.Errorf("eval run --cap 6 with a change key: error code %q, want forbidden (403)", code)
	}
}

// evalsResultScore is one score of bobr eval results, in the fields the steps check.
type evalsResultScore struct {
	Source       string `json:"source"`
	JudgeVersion int64  `json:"judge_version"`
	State        string `json:"state"`
	Choice       string `json:"choice"`
}

// evalsJudgeScores answers the judge scores of a run's results, by case id, from bobr eval export, whose results
// carry their scores (bobr eval results lists results without them).
func evalsJudgeScores(t *testing.T, s *servertest.Server, run string) map[string][]evalsResultScore {
	t.Helper()
	var lines []struct {
		Type   string `json:"type"`
		Result *struct {
			CaseID string             `json:"case_id"`
			Scores []evalsResultScore `json:"scores"`
		} `json:"result"`
	}
	evalsCLIJSON(t, s, &lines, "eval", "export", run)
	byCase := map[string][]evalsResultScore{}
	for _, l := range lines {
		if l.Type != "result" || l.Result == nil {
			continue
		}
		for _, sc := range l.Result.Scores {
			if sc.Source == "judge" {
				byCase[l.Result.CaseID] = append(byCase[l.Result.CaseID], sc)
			}
		}
	}
	return byCase
}

// evalsJudgeStatus answers bobr judge status's status and reason.
func evalsJudgeStatus(t *testing.T, s *servertest.Server, name string) (status, reason string) {
	t.Helper()
	var out struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	evalsCLIJSON(t, s, &out, "judge", "status", name)
	return out.Status, out.Reason
}

// evalsGateOut is what bobr eval gate --json prints.
type evalsGateOut struct {
	RunID   string   `json:"run_id"`
	Answer  string   `json:"answer"`
	Reasons []string `json:"reasons"`
	N       int      `json:"n"`
	Diff    struct {
		Value *float64 `json:"value"`
	} `json:"diff"`
}

// evalsGate runs bobr eval gate --json, checks its exit code and answers what it printed, stdout and stderr.
func evalsGate(t *testing.T, s *servertest.Server, code int, args ...string) (evalsGateOut, string) {
	t.Helper()
	args = append(append([]string{"eval", "gate"}, args...), "--json")
	out, errOut, got := s.CLI(t, args...)
	if got != code {
		t.Errorf("bobr %s: exit %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), got, code, out, errOut)
	}
	var g evalsGateOut
	_ = json.Unmarshal([]byte(out), &g)
	return g, out + errOut
}

func (acc *evalsAcc) step8(t *testing.T) {
	srv := acc.srv
	srv.MustCLI(t, "apply", acc.file("examples", "evals", "judge-helpful-v2.yaml"), "--reason", "judge v2")
	var j struct {
		Version int64 `json:"version"`
	}
	evalsCLIJSON(t, srv, &j, "get", "judge", "helpful")
	if j.Version != 2 {
		t.Errorf("get judge helpful: version %d, want 2", j.Version)
	}
	if st, _ := evalsJudgeStatus(t, srv, "helpful"); st != "uncalibrated" {
		t.Errorf("judge status helpful: %s, want uncalibrated", st)
	}

	var run evalsRunOut
	evalsCLIJSON(t, srv, &run, "eval", "rescore", acc.judgeRun)
	if run.ID == "" || run.ID == acc.judgeRun {
		t.Fatalf("eval rescore %s: printed run %q, want a new run", acc.judgeRun, run.ID)
	}
	run = evalsWaitRun(t, srv, run.ID)
	acc.rescoreRun = run.ID
	if run.Status != "done" {
		t.Errorf("rescore run %s: status %s, want done", run.ID, run.Status)
	}
	ops := evalsByOp(evalsCalls(t, srv, run.ID))
	if len(ops["support.reply"]) != 0 || len(ops["eval.judge.helpful"]) != 34 {
		t.Errorf("rescore run's ledger: %d candidate rows and %d judge rows, want 0 and 34", len(ops["support.reply"]), len(ops["eval.judge.helpful"]))
	}
	judged := evalsJudgeScores(t, srv, run.ID)
	if len(judged) != 34 {
		t.Errorf("rescore run: judge scores on %d cases, want 34", len(judged))
	}
	for id, scores := range judged {
		for _, sc := range scores {
			if sc.JudgeVersion != 2 {
				t.Errorf("rescore run, case %s: judge score of version %d, want 2", id, sc.JudgeVersion)
			}
		}
	}

	g, out := evalsGate(t, srv, 0, "--suite", "support-quality", "--candidate", "variant:concise")
	if g.Answer != "pass" || !slices.Contains(g.Reasons, "decided on the code checks") ||
		!strings.Contains(out, "judge helpful v2 is uncalibrated: its scores are shown, not counted") {
		t.Errorf("eval gate variant:concise: %s; want pass, decided on the code checks, and the uncalibrated reason", out)
	}
}

func (acc *evalsAcc) step9(t *testing.T) {
	srv := acc.srv
	var enq struct {
		Added int `json:"added"`
	}
	evalsCLIJSON(t, srv, &enq, "label", "enqueue", "--rubric", "helpful", "--from-run", acc.rescoreRun)
	if enq.Added != 34 {
		t.Errorf("label enqueue: %d items, want 34", enq.Added)
	}
	if resp, body := acc.change.Do(t, "POST", "/admin/v1/eval/labels/next", `{"rubric":"helpful"}`); resp.StatusCode != http.StatusForbidden {
		t.Errorf("labels/next with a change key: %d %s, want 403", resp.StatusCode, body)
	}

	// The label session, as scripts/acceptance/label-session.sh runs it with the admin key.
	csv, err := os.ReadFile(acc.file("examples", "evals", "labels.csv"))
	if err != nil {
		t.Fatal(err)
	}
	choice := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(csv)), "\n")[1:] {
		id, c, _ := strings.Cut(strings.TrimSpace(line), ",")
		choice[id] = c
	}
	acc.labels = choice
	labelled := 0
	for range 100 {
		resp, body := srv.Do(t, "POST", "/admin/v1/eval/labels/next", `{"rubric":"helpful"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("labels/next: %d %s", resp.StatusCode, body)
		}
		var next struct {
			Item *struct {
				ID     string `json:"id"`
				CaseID string `json:"case_id"`
			} `json:"item"`
		}
		mustJSON(t, string(body), &next)
		if next.Item == nil {
			break
		}
		c, ok := choice[next.Item.CaseID]
		if !ok {
			t.Fatalf("labels/next: item %s of case %q has no row in labels.csv", next.Item.ID, next.Item.CaseID)
		}
		resp, body = srv.Do(t, "POST", "/admin/v1/eval/labels/"+next.Item.ID+"/submit", `{"choices":{"helpful":"`+c+`"}}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("labels/%s/submit: %d %s", next.Item.ID, resp.StatusCode, body)
		}
		labelled++
	}
	if labelled != 34 {
		t.Errorf("the label session labelled %d items, want 34", labelled)
	}
	var queues struct {
		Queues []struct {
			Rubric  string `json:"rubric"`
			Pending int    `json:"pending"`
			Done    int    `json:"done"`
		} `json:"queues"`
	}
	out := evalsCLIJSON(t, srv, &queues, "label", "queues")
	if len(queues.Queues) != 1 || queues.Queues[0].Rubric != "helpful" || queues.Queues[0].Pending != 0 || queues.Queues[0].Done != 34 {
		t.Errorf("label queues: %s; want helpful: 0 pending, 34 done", out)
	}
	var ds struct {
		Cases int `json:"cases"`
	}
	evalsCLIJSON(t, srv, &ds, "dataset", "show", "labels.helpful")
	if ds.Cases != 34 {
		t.Errorf("dataset show labels.helpful: %d cases, want 34", ds.Cases)
	}
}

// evalsCalibration is what bobr judge calibrate and judge status print, in the fields the steps check.
type evalsCalibration struct {
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	Calibration *struct {
		Metrics struct {
			Criteria []struct {
				Criterion  string   `json:"criterion"`
				HeldOut    int      `json:"held_out"`
				Kappa      *float64 `json:"kappa"`
				KappaLower *float64 `json:"kappa_lower"`
				KappaUpper *float64 `json:"kappa_upper"`
			} `json:"criteria"`
			PeopleItems int `json:"people_items"`
			Dev         struct {
				Pairs         int `json:"pairs"`
				Disagreements int `json:"disagreements"`
				GraderErrors  int `json:"grader_errors"`
			} `json:"dev"`
		} `json:"metrics"`
	} `json:"calibration"`
}

// heldOut answers the held-out pairs of the calibration's one criterion.
func (c evalsCalibration) heldOut(t *testing.T) int {
	t.Helper()
	if c.Calibration == nil || len(c.Calibration.Metrics.Criteria) != 1 {
		t.Fatalf("calibration: %+v, want one criterion", c.Calibration)
	}
	return c.Calibration.Metrics.Criteria[0].HeldOut
}

// examples answers the labelled examples the calibration counted: held-out pairs, dev pairs and dev grader errors.
func (c evalsCalibration) examples(t *testing.T) int {
	t.Helper()
	d := c.Calibration.Metrics.Dev
	return c.heldOut(t) + d.Pairs + d.GraderErrors
}

// peopleItems answers the examples labelled by two or more people.
func (c evalsCalibration) peopleItems() int {
	if c.Calibration == nil {
		return 0
	}
	return c.Calibration.Metrics.PeopleItems
}

// evalsChangeRow is one row of bobr audit list.
type evalsChangeRow struct {
	ID        int64           `json:"id"`
	Kind      string          `json:"kind"`
	Name      string          `json:"name"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	ActorKind string          `json:"actor_kind"`
}

func (acc *evalsAcc) step10(t *testing.T) {
	srv := acc.srv
	var cal evalsCalibration
	evalsCLIJSON(t, srv, &cal, "judge", "calibrate", "helpful")
	if cal.Status != "gate" {
		t.Errorf("judge calibrate helpful: status %s (%s), want gate", cal.Status, cal.Reason)
	}
	if n := cal.heldOut(t); n != 19 {
		t.Errorf("held-out pairs: %d, want 19", n)
	}
	k := cal.Calibration.Metrics.Criteria[0]
	two := func(f *float64) string {
		if f == nil {
			return "null"
		}
		return fmt.Sprintf("%.2f", *f)
	}
	if two(k.Kappa) != "1.00" || two(k.KappaLower) != "1.00" || two(k.KappaUpper) != "1.00" {
		t.Errorf("kappa %s [%s, %s], want 1.00 [1.00, 1.00]", two(k.Kappa), two(k.KappaLower), two(k.KappaUpper))
	}
	if d := cal.Calibration.Metrics.Dev; d.Disagreements != 1 || d.GraderErrors != 1 {
		t.Errorf("dev labels: %+v, want 1 disagreement (c14) and 1 grader error (c05)", d)
	}
	// The calibration counts its disagreements without naming them: the labelled verdicts are step 8's, so the
	// one case where its judge chose otherwise than labels.csv is the disagreement.
	var differ []string
	for id, scores := range evalsJudgeScores(t, srv, acc.rescoreRun) {
		for _, sc := range scores {
			if sc.Choice != "" && sc.Choice != acc.labels[id] {
				differ = append(differ, id)
			}
		}
	}
	slices.Sort(differ)
	if !slices.Equal(differ, []string{"c14"}) {
		t.Errorf("the cases where the judge and labels.csv differ: %v, want c14 only", differ)
	}

	var changes struct {
		Changes []evalsChangeRow `json:"changes"`
	}
	evalsCLIJSON(t, srv, &changes, "audit", "list", "--kind", "judge_status")
	if len(changes.Changes) != 1 {
		t.Fatalf("audit list --kind judge_status: %d rows, want 1", len(changes.Changes))
	}
	ch := changes.Changes[0]
	if !strings.Contains(string(ch.Before), "uncalibrated") || !strings.Contains(string(ch.After), "gate") || ch.ActorKind != "system" {
		t.Errorf("the judge_status row: before %s, after %s, actor kind %s; want uncalibrated to gate by system", ch.Before, ch.After, ch.ActorKind)
	}
	evalsWaitFor(t, 60*time.Second, "the change webhook gets the judge_status row", func() (bool, string) {
		var bodies []string
		for _, r := range acc.a.Requests() {
			if r.Path != "/hook/changes" {
				continue
			}
			bodies = append(bodies, string(r.Body))
			var d struct {
				ID   int64  `json:"id"`
				Kind string `json:"kind"`
			}
			if json.Unmarshal(r.Body, &d) == nil && d.ID == ch.ID && d.Kind == "judge_status" {
				return true, ""
			}
		}
		return false, fmt.Sprintf("no delivery of change %d among %d: %s", ch.ID, len(bodies), strings.Join(bodies, "\n"))
	})
}

// evalsHeldOutID matches a held-out case id of support-gold as a word.
var evalsHeldOutID = regexp.MustCompile(`\bc(09|25|27|28|32|40)\b`)

func (acc *evalsAcc) step11(t *testing.T) {
	srv := acc.srv
	g, out := evalsGate(t, srv, 7, "--suite", "support-quality", "--candidate", "model:small-2", "--baseline", "variant:default")
	if g.Answer != "regression" || g.N != 6 {
		t.Errorf("gate model:small-2: answer %s on %d cases, want regression on 6", g.Answer, g.N)
	}
	evalsNear(t, "gate model:small-2: diff", -0.667, g.Diff.Value, 0.01)
	if id := evalsHeldOutID.FindString(out); id != "" {
		t.Errorf("gate model:small-2 printed the held-out case id %s:\n%s", id, out)
	}
	if g, _ := evalsGate(t, srv, 0, "--suite", "support-quality", "--candidate", "variant:concise", "--baseline", "variant:default"); g.Answer != "pass" {
		t.Errorf("gate variant:concise: %s, want pass", g.Answer)
	}

	var run evalsRunOut
	evalsCLIJSON(t, srv, &run, "eval", "run", "--suite", "support-pairwise", "--candidate", "model:small-2", "--baseline", "variant:default", "--split", "dev")
	if run.Summary == nil || len(run.Summary.Pairwise) != 1 {
		t.Fatalf("pairwise run %s: summary %+v, want one pairwise comparison", run.ID, run.Summary)
	}
	p := run.Summary.Pairwise[0]
	evalsNear(t, "flip_rate", 1, p.FlipRate, 0)
	if p.Pairs == 0 || p.Ties != p.Pairs {
		t.Errorf("pairwise: %d pairs, %d ties; want every pair a tie", p.Pairs, p.Ties)
	}
}

func (acc *evalsAcc) step12(t *testing.T) {
	srv := acc.srv
	srv.MustCLI(t, "apply", acc.file("examples", "evals", "judge-model-v2.yaml"))
	evalsWaitFor(t, 60*time.Second, "judge helpful demoted to advisory", func() (bool, string) {
		st, reason := evalsJudgeStatus(t, srv, "helpful")
		return st == "advisory" && reason == "model judge-1 changed: the vendor model at fake-a is now judge-1-v2", st + " " + reason
	})
	g, out := evalsGate(t, srv, 0, "--suite", "support-quality", "--candidate", "model:small-2", "--baseline", "variant:default")
	if g.Answer != "pass" || !slices.Contains(g.Reasons, "decided on the code checks") ||
		!strings.Contains(out, "judge helpful v2 is advisory (model judge-1 changed: the vendor model at fake-a is now judge-1-v2): its scores are shown, not counted") {
		t.Errorf("gate model:small-2 with the judge advisory: %s; want pass on the code checks with the advisory reason", out)
	}
	var cal evalsCalibration
	evalsCLIJSON(t, srv, &cal, "judge", "calibrate", "helpful")
	if cal.Status != "gate" {
		t.Errorf("judge calibrate helpful: status %s (%s), want gate", cal.Status, cal.Reason)
	}
	if g, _ := evalsGate(t, srv, 7, "--suite", "support-quality", "--candidate", "model:small-2", "--baseline", "variant:default"); g.Answer != "regression" {
		t.Errorf("gate model:small-2 after calibrate: %s, want regression", g.Answer)
	}
}

func (acc *evalsAcc) step13(t *testing.T) {
	srv := acc.srv
	fake := filepath.Join(t.TempDir(), "fake-runner")
	build := exec.Command(evalGoBin(), "build", "-o", fake, "./internal/eval/subscription/cmd/fake-runner")
	build.Dir = acc.root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the fake runner: %v\n%s", err, out)
	}
	srv.Env["BOBR_RUNNER_CLAUDE_BIN"] = fake
	defer delete(srv.Env, "BOBR_RUNNER_CLAUDE_BIN")
	args := []string{"eval", "run", "--suite", "support-quality", "--candidate", "runner:claude/haiku", "--split", "dev"}

	var run evalsRunOut
	evalsCLIJSON(t, srv, &run, args...)
	if c := run.only(t); run.Executor != "client" || c.N != 34 {
		t.Errorf("runner run: executor %s, %d results; want client and 34", run.Executor, c.N)
	}
	runner, judge := 0, 0
	for _, r := range evalsCalls(t, srv, run.ID) {
		switch {
		case r.Vendor == "runner.claude":
			runner++
			if r.Model != "haiku" || r.CostUSD != 0 || r.CostSource != "subscription" || r.Source != "eval" || r.Trusted {
				t.Errorf("a runner row: %+v; want model haiku, cost 0, cost source subscription, source eval, not trusted", r)
			}
		case r.Operation == "eval.judge.helpful":
			judge++
			if r.CostUSD <= 0 {
				t.Errorf("a judge row: %+v; want a cost above 0", r)
			}
		}
	}
	if runner != 34 || judge == 0 {
		t.Errorf("runner run's ledger: %d runner rows and %d judge rows; want 34 and some", runner, judge)
	}

	before := evalsRunIDs(t, srv)
	t.Setenv("FAKE_RUNNER_API_KEY_SOURCE", "ANTHROPIC_API_KEY")
	out, errOut, code := srv.CLI(t, append(args, "--json")...)
	if code != 1 || !strings.Contains(out+errOut, "apiKeySource") {
		t.Errorf("runner run with an API key: exit %d\nstdout: %s\nstderr: %s; want 1 naming the failed proof", code, out, errOut)
	}
	for _, id := range evalsRunIDs(t, srv) {
		if slices.Contains(before, id) {
			continue
		}
		var r evalsRunOut
		evalsCLIJSON(t, srv, &r, "eval", "show", id)
		if r.Summary != nil && len(r.Summary.Candidates) > 0 && r.Summary.Candidates[0].N > 0 {
			t.Errorf("the failed runner run %s has %d results, want none", id, r.Summary.Candidates[0].N)
		}
		if rows := evalsCalls(t, srv, id); len(rows) != 0 {
			t.Errorf("the failed runner run %s has %d ledger rows, want none", id, len(rows))
		}
	}
	t.Setenv("FAKE_RUNNER_API_KEY_SOURCE", "")
	if code, _ := evalsCLIFail(t, srv, 5, "eval", "start", "--suite", "support-quality", "--candidate", "runner:claude/haiku"); code != "invalid" {
		t.Errorf("eval start with a runner candidate: error code %q, want invalid (400)", code)
	}
}

// evalsRunIDs lists the ids of the project's eval runs.
func evalsRunIDs(t *testing.T, s *servertest.Server) []string {
	t.Helper()
	var out struct {
		Runs []struct {
			ID string `json:"id"`
		} `json:"runs"`
	}
	evalsCLIJSON(t, s, &out, "eval", "list")
	ids := make([]string, len(out.Runs))
	for i, r := range out.Runs {
		ids[i] = r.ID
	}
	return ids
}

// nativeCall makes one native call on support.reply with the call key, as scripts/acceptance/make-calls.sh
// does, and answers the response and its call id. header is extra name, value pairs.
func (acc *evalsAcc) nativeCall(t *testing.T, i int, header ...string) (*http.Response, []byte, string) {
	t.Helper()
	body := fmt.Sprintf(`{"operation": "support.reply", "request": {"messages": [{"role": "user", "content": [{"type": "text", "text": "Where is my order? [live-%d-%d]"}]}]}}`,
		i, time.Now().UnixNano())
	resp, out := acc.call.Do(t, "POST", "/v1/calls", body, header...)
	return resp, out, resp.Header.Get("X-Bobr-Call-Id")
}

// makeCalls makes n native calls that must answer 200 and answers their call ids.
func (acc *evalsAcc) makeCalls(t *testing.T, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range n {
		resp, body, id := acc.nativeCall(t, i+1)
		if resp.StatusCode != http.StatusOK || id == "" {
			t.Fatalf("native call %d: %d, call id %q: %s", i+1, resp.StatusCode, id, body)
		}
		ids[i] = id
	}
	return ids
}

// evalsBackfill runs bobr eval backfill and waits for its run to end.
func evalsBackfill(t *testing.T, s *servertest.Server, since string) evalsRunOut {
	t.Helper()
	var run evalsRunOut
	evalsCLIJSON(t, s, &run, "eval", "backfill", "--suite", "support-quality", "--since", since, "--sample", "1")
	if run.ID == "" {
		t.Fatalf("eval backfill printed no run")
	}
	return evalsWaitRun(t, s, run.ID)
}

// results answers a run's result count from its summary: the sum over its candidates.
func (r evalsRunOut) results() int {
	n := 0
	if r.Summary != nil {
		for _, c := range r.Summary.Candidates {
			n += c.N
		}
	}
	return n
}

// evalsScoreRow is one row of bobr score list.
type evalsScoreRow struct {
	Name       string   `json:"name"`
	Source     string   `json:"source"`
	Value      *float64 `json:"value"`
	ExternalID string   `json:"external_id"`
}

func evalsScoresOf(t *testing.T, s *servertest.Server, call string) []evalsScoreRow {
	t.Helper()
	var out struct {
		Scores []evalsScoreRow `json:"scores"`
	}
	evalsCLIJSON(t, s, &out, "score", "list", "--call", call)
	return out.Scores
}

func (acc *evalsAcc) step15(t *testing.T) {
	srv := acc.srv
	acc.prodCalls = acc.makeCalls(t, 30)

	srv.MustCLI(t, "dataset", "create", "from-prod", "--op", "support.reply")
	var counts struct {
		Added int `json:"added"`
	}
	evalsCLIJSON(t, srv, &counts, "dataset", "add", "from-prod", "--from-calls", "--op", "support.reply", "--since", "1h", "--sample", "10")
	if counts.Added != 10 {
		t.Errorf("dataset add --from-calls: %d added, want 10", counts.Added)
	}
	lines := strings.Split(strings.TrimSpace(srv.MustCLI(t, "dataset", "export", "from-prod", "--include-holdout")), "\n")
	recorded := 0
	for _, line := range lines {
		var c struct {
			Recorded json.RawMessage `json:"recorded"`
		}
		mustJSON(t, line, &c)
		if strings.Contains(string(c.Recorded), "GOOD reply") {
			recorded++
		}
	}
	if len(lines) != 10 || recorded != 10 {
		t.Errorf("dataset export from-prod: %d cases, %d with a recorded output; want 10 and 10", len(lines), recorded)
	}

	run := evalsBackfill(t, srv, "1h")
	c := run.only(t)
	if run.Status != "done" || c.N != 30 || c.Candidate != "recorded" {
		t.Errorf("backfill: status %s, %d results of candidate %s; want done, 30, recorded", run.Status, c.N, c.Candidate)
	}
	ops := evalsByOp(evalsCalls(t, srv, run.ID))
	if len(ops) != 1 || len(ops["eval.judge.helpful"]) != 30 {
		t.Errorf("backfill's ledger rows by operation: %v; want 30 judge rows and nothing else", evalsOpCounts(ops))
	}
	judged := false
	for _, sc := range evalsScoresOf(t, srv, acc.prodCalls[0]) {
		if sc.Name == "helpful" && sc.Source == "judge" {
			judged = true
		}
	}
	if !judged {
		t.Errorf("score list --call %s: no score helpful from the judge", acc.prodCalls[0])
	}

	// The calls of a sensitive operation have no capture: a backfill skips them.
	time.Sleep(time.Second)
	mark := time.Now().UTC().Format(time.RFC3339)
	srv.MustCLI(t, "op", "set", "support.reply", "--sensitive", "--reason", "eval demo")
	acc.makeCalls(t, 5)
	run = evalsBackfill(t, srv, mark)
	if n := run.results(); n != 0 || run.Summary == nil || run.Summary.Funnel == nil || run.Summary.Funnel.SkippedNoCapture != 5 {
		t.Errorf("backfill of the sensitive calls: %d results, summary %+v; want 0 and skipped_no_capture 5", n, run.Summary)
	}
	srv.MustCLI(t, "op", "set", "support.reply", "--sensitive=false", "--reason", "eval demo")
}

func evalsOpCounts(ops map[string][]evalsCallRow) map[string]int {
	out := map[string]int{}
	for op, rows := range ops {
		out[op] = len(rows)
	}
	return out
}

func (acc *evalsAcc) step16(t *testing.T) {
	srv := acc.srv
	srv.MustCLI(t, "apply", acc.file("examples", "evals", "suite-online.yaml"), "--reason", "online")
	acc.makeCalls(t, 5)
	evalsWaitFor(t, 150*time.Second, "an online run of 5 results, sampled 5, skipped_sampling 0", func() (bool, string) {
		resp, body := srv.Do(t, "GET", "/admin/v1/eval/runs?kind=online&suite=support-quality", "")
		if resp.StatusCode != http.StatusOK {
			return false, fmt.Sprintf("%d %s", resp.StatusCode, body)
		}
		var list struct {
			Runs []evalsRunOut `json:"runs"`
		}
		mustJSON(t, string(body), &list)
		for _, r := range list.Runs {
			if r.Kind == "online" && r.Status == "done" && r.results() == 5 && r.Summary.Funnel != nil &&
				r.Summary.Funnel.Sampled == 5 && r.Summary.Funnel.SkippedSampling == 0 {
				return true, ""
			}
		}
		return false, string(body)
	})
}

func (acc *evalsAcc) step17(t *testing.T) {
	_, _, ids := acc.nativeCall(t, 1)
	if ids == "" {
		t.Fatal("the native call answered no X-Bobr-Call-Id")
	}
	for _, v := range []int{1, 0} {
		// The body the TypeScript SDK's score() sends.
		body := fmt.Sprintf(`{"scores": [{"call_id": %q, "name": "user_rating", "value": %d, "external_id": "fb-1"}]}`, ids, v)
		if resp, out := acc.call.Do(t, "POST", "/v1/scores", body); resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /v1/scores value %d: %d %s", v, resp.StatusCode, out)
		}
	}
	var ratings []evalsScoreRow
	for _, sc := range evalsScoresOf(t, acc.srv, ids) {
		if sc.Name == "user_rating" {
			ratings = append(ratings, sc)
		}
	}
	if len(ratings) != 1 || ratings[0].Value == nil || *ratings[0].Value != 0 || ratings[0].Source != "feedback" {
		t.Errorf("score list --call %s: user_rating scores %+v; want one, value 0, source feedback", ids, ratings)
	}
}

func (acc *evalsAcc) step18(t *testing.T) {
	srv := acc.srv
	type importOut struct {
		Runs    []evalsRunOut `json:"runs"`
		Results int           `json:"results"`
		Scores  int           `json:"scores"`
		Labels  int           `json:"labels"`
	}
	var kitRun string
	for _, imp := range []struct {
		args    []string
		results int
	}{
		{[]string{"--format", "promptfoo", "--file", acc.file("examples", "evals", "promptfoo-results.json")}, 10},
		{[]string{"--format", "inspect", "--file", acc.file("examples", "evals", "inspect-log.json")}, 6},
		{[]string{"--format", "json", "--file", acc.file("examples", "evals", "kit-results.json"), "--map", acc.file("examples", "evals", "kit-map.yaml")}, 8},
	} {
		var out importOut
		evalsCLIJSON(t, srv, &out, append([]string{"eval", "import"}, imp.args...)...)
		if len(out.Runs) != 1 || out.Runs[0].Kind != "import" || out.Results != imp.results {
			t.Errorf("eval import %s: %d runs, %d results; want one run of kind import and %d results", imp.args[1], len(out.Runs), out.Results, imp.results)
			continue
		}
		run := out.Runs[0].ID
		// bobr eval export's results carry their scores; bobr eval results lists results without them.
		var lines []struct {
			Type   string `json:"type"`
			Result *struct {
				Scores []evalsResultScore `json:"scores"`
			} `json:"result"`
		}
		evalsCLIJSON(t, srv, &lines, "eval", "export", run)
		results, scores, other := 0, 0, 0
		for _, l := range lines {
			if l.Type != "result" || l.Result == nil {
				continue
			}
			results++
			for _, sc := range l.Result.Scores {
				scores++
				if sc.Source != "imported" {
					other++
				}
			}
		}
		if results != imp.results || out.Scores == 0 || scores != out.Scores || other != 0 {
			t.Errorf("eval export %s: %d results with %d scores, %d not of source imported; want %d results with the %d scores the import counted, all imported",
				run, results, scores, other, imp.results, out.Scores)
		}
		if imp.args[1] == "json" {
			kitRun = run
		}
	}
	if kitRun != "" {
		if g, _ := evalsGate(t, srv, 8, "--suite", "support-quality", "--candidate", "variant:default", "--baseline", "recorded:"+kitRun+"/small-1"); g.Answer != "undecided" {
			t.Errorf("gate against an imported baseline: %s, want undecided", g.Answer)
		}
	}

	var before evalsCalibration
	evalsCLIJSON(t, srv, &before, "judge", "status", "helpful")
	var out importOut
	evalsCLIJSON(t, srv, &out, "label", "import", "--file", acc.file("examples", "evals", "labels-old.csv"))
	if out.Labels != 12 {
		t.Errorf("label import: %d labels, want 12", out.Labels)
	}
	// An imported label on an example people labelled in step 9 is a second label on it (people_items); one on
	// an output nobody labelled is a new example (held-out or dev pairs).
	var after evalsCalibration
	evalsCLIJSON(t, srv, &after, "judge", "calibrate", "helpful")
	if after.peopleItems() <= before.peopleItems() || after.examples(t) <= before.examples(t) {
		t.Errorf("judge calibrate after the label import: %d examples and %d labelled by two people, before %d and %d; want more of both",
			after.examples(t), after.peopleItems(), before.examples(t), before.peopleItems())
	}
}

func (acc *evalsAcc) step19(t *testing.T) {
	srv := acc.srv
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"tests": {"daily_cap_usd": 0.01}}`, "--reason", "eval demo")
	var run evalsRunOut
	evalsCLIJSON(t, srv, &run, "eval", "start", "--suite", "support-quality", "--candidate", "variant:default", "--split", "dev", "--fresh")
	evalsWaitFor(t, 60*time.Second, "run "+run.ID+" paused by the daily cap", func() (bool, string) {
		evalsCLIJSON(t, srv, &run, "eval", "show", run.ID)
		return run.Status == "paused", run.Status
	})
	midnight := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	var resumeAt time.Time
	if run.ResumeAt != nil {
		resumeAt, _ = time.Parse(time.RFC3339Nano, *run.ResumeAt)
	}
	if run.StopReason != "daily_cap" || !resumeAt.Equal(midnight) || run.results() != 0 {
		t.Errorf("the paused run: stop_reason %s, resume_at %v, %d results; want daily_cap, %s, 0", run.StopReason, evalsShowStr(run.ResumeAt), run.results(), midnight.Format(time.RFC3339))
	}
	resp, body, _ := acc.nativeCall(t, 1, "X-Bobr-Run", "try-1")
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), "budget_exceeded") ||
		!strings.Contains(resp.Header.Get("X-Bobr-Budget"), `name="tests:daily"`) {
		t.Errorf("a call with X-Bobr-Run try-1: %d, X-Bobr-Budget %q, %s; want 429 budget_exceeded naming tests:daily", resp.StatusCode, resp.Header.Get("X-Bobr-Budget"), body)
	}
	if resp, body, _ := acc.nativeCall(t, 2); resp.StatusCode != http.StatusOK {
		t.Errorf("a call with no run tag: %d %s, want 200", resp.StatusCode, body)
	}
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"tests": {"daily_cap_usd": 0}}`, "--reason", "eval demo")
	srv.MustCLI(t, "eval", "stop", run.ID)
}

// evalsShowStr writes a string that may be missing, for a failure message.
func evalsShowStr(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

func (acc *evalsAcc) step21(t *testing.T) {
	srv := acc.srv
	var docs []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}
	evalsCLIJSON(t, srv, &docs, "export")
	have := map[string]bool{}
	for _, d := range docs {
		have[d.Kind+" "+d.Name] = true
	}
	for _, want := range []string{"rubric helpful", "judge helpful", "judge helpful-pair", "suite support-smoke", "suite support-quality", "suite support-pairwise"} {
		if !have[want] {
			t.Errorf("export: no %s", want)
		}
	}
	count := func(s *servertest.Server, args ...string) int {
		out := strings.TrimSpace(s.MustCLI(t, append([]string{"dataset", "export", "support-gold"}, args...)...))
		if out == "" {
			return 0
		}
		return len(strings.Split(out, "\n"))
	}
	if n := count(acc.change); n != 34 {
		t.Errorf("dataset export support-gold with a change key: %d lines, want 34", n)
	}
	if n := count(srv, "--include-holdout"); n != 40 {
		t.Errorf("dataset export support-gold --include-holdout with the admin key: %d lines, want 40", n)
	}
}
