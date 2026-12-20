// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// evals runs: eval start and eval stop post without being Write commands.
func init() {
	contractNotAudited["eval start"] = "an eval run is not registry config: it writes no change row, takes no reason, and its own --dry-run previews the run"
	contractNotAudited["eval stop"] = "stops an eval run; a run is not registry config and has no dry run"
	contractNotAudited["eval rescore"] = "starts a rescore run; a run is not registry config: it writes no change row, takes no reason, and its own --dry-run previews the rescore"
}

// TestEvalRunCommand runs the evals demo on the foundation's acceptance setup: bobr eval run on the
// dev split of support-gold is done with 34 results and score 1, its 34 calls are tagged with the run
// and source eval, and production spend does not move.
func TestEvalRunCommand(t *testing.T) {
	fake := fakevendor.Start(t)
	srv := servertest.StartEmpty(t)
	srv.MustCLI(t, "init", "--project", "demo")
	for _, args := range [][]string{
		{"vendor", "add", "fake-a", "--adapter", "openai", "--base-url", fake.URL + "/v1"},
		{"vendor", "add", "fake-b", "--adapter", "anthropic", "--base-url", fake.URL},
		{"model", "add", "small-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2", "--thinking-levels", "low,medium,high"},
		{"group", "add", "support"},
		{"op", "add", "support.reply", "--group", "support", "--model", "small-1", "--thinking", "low", "--max-tokens", "512"},
		{"apply", filepath.Join("..", "..", "examples", "evals", "demo.yaml"), "--reason", "eval demo"},
		{"dataset", "create", "support-gold", "--op", "support.reply"},
		{"dataset", "add", "support-gold", "--file", filepath.Join("..", "..", "examples", "evals", "support-gold.jsonl")},
	} {
		srv.MustCLI(t, args...)
	}
	spend := []string{"spend", "--by", "operation", "--source", "gateway", "--tagged=false", "--json"}
	before := srv.MustCLI(t, spend...)

	out := srv.MustCLI(t, "eval", "run", "--suite", "support-smoke", "--candidate", "variant:default", "--split", "dev", "--json")
	if !strings.Contains(out, `"status": "done"`) {
		t.Fatalf("eval run printed %s, want status done", out)
	}
	var run core.EvalRun
	mustJSON(t, out, &run)
	if run.Summary == nil || len(run.Summary.Candidates) != 1 {
		t.Fatalf("eval run summary %+v", run.Summary)
	}
	if cs := run.Summary.Candidates[0]; cs.N != 34 || cs.Scored != 34 || cs.Score == nil || *cs.Score != 1 {
		t.Fatalf("summary %+v, want 34 scored with score 1", cs)
	}
	var results struct {
		Results []core.EvalResult `json:"results"`
	}
	mustJSON(t, srv.MustCLI(t, "eval", "results", run.ID, "--json"), &results)
	if len(results.Results) != 34 {
		t.Fatalf("%d results, want 34", len(results.Results))
	}

	var calls struct {
		Calls []core.CallRow `json:"calls"`
	}
	mustJSON(t, srv.MustCLI(t, "calls", "list", "--run", run.ID, "--json"), &calls)
	if len(calls.Calls) != 34 {
		t.Fatalf("calls list --run: %d rows, want 34", len(calls.Calls))
	}
	for _, c := range calls.Calls {
		if c.Operation != "support.reply" || c.Run != run.ID || c.Source != core.SourceEval {
			t.Fatalf("a call of the run: operation %q run %q source %q", c.Operation, c.Run, c.Source)
		}
	}
	if after := srv.MustCLI(t, spend...); after != before {
		t.Fatalf("production spend moved:\nbefore %s\nafter %s", before, after)
	}

	// The human form, and the next step.
	human := srv.MustCLI(t, "eval", "show", run.ID)
	// The summary line prints the code score beside the score: the gate reads it while a judge does not count.
	for _, want := range []string{"run " + run.ID, "status done", "variant:default  score 1.000 [", "]  code score 1.000 [", "scored 34/34",
		"next: bobr eval results " + run.ID} {
		if !strings.Contains(human, want) {
			t.Errorf("eval show printed %q, want it to hold %q", human, want)
		}
	}
	// The result leads: a lone candidate of a suite with no min has none, and the gate's lines say why.
	lines := strings.Split(human, "\n")
	result := []string{
		"result: variant:default has no result: the run has no other candidate to compare it with, and the suite sets no minimum score.",
		"  why: the run is on split dev; the gate reads holdout",
		"  why: the run has no other candidate to compare it with, and the suite sets no minimum score",
	}
	if len(lines) <= len(result)+1 || strings.Join(lines[1:len(result)+1], "\n") != strings.Join(result, "\n") ||
		!strings.HasPrefix(lines[len(result)+1], "tested: ") {
		t.Errorf("eval show printed\n%s\nwant its first line followed by\n%s\nthen the tested line", human, strings.Join(result, "\n"))
	}
	// The list: the run's operation, its result (one candidate and a suite with no min: undecided) and its cost. This
	// server filters by operation, so the CLI prints its answer to --operation.
	var shown core.EvalRun
	mustJSON(t, srv.MustCLI(t, "eval", "show", run.ID, "--json"), &shown)
	row := strings.Join([]string{run.ID, "run", "support-smoke", "support.reply", "done", "undecided",
		"$" + strconv.FormatFloat(shown.SpentUSD, 'f', 6, 64)}, " ")
	for _, args := range [][]string{{"eval", "list"}, {"eval", "list", "--operation", "support.reply"}} {
		if list := srv.MustCLI(t, args...); !strings.Contains(strings.Join(strings.Fields(list), " "), row) {
			t.Errorf("bobr %s printed %q, want a row %q", strings.Join(args, " "), list, row)
		}
	}
	if list := strings.TrimSpace(srv.MustCLI(t, "eval", "list", "--operation", "agents.plan")); strings.Contains(list, "\n") ||
		!strings.HasPrefix(list, "ID") {
		t.Errorf("eval list --operation agents.plan printed %q, want the header alone", list)
	}
}

// TestEvalStartDryRunCommand: bobr eval start --dry-run against a server prints how much the run would run and what it
// would test, and starts nothing.
func TestEvalStartDryRunCommand(t *testing.T) {
	e := evaltest.Start(t)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(3)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	out := e.Srv.MustCLI(t, "eval", "start", "--suite", "smoke", "--candidate", "stable", "--dry-run")
	if !strings.HasPrefix(out, "would run 3 cases x 1 candidate x 1 repeat = 3 items, cap $") ||
		!strings.Contains(out, "small-1") || !strings.HasSuffix(out, "nothing was started\n") {
		t.Errorf("eval start --dry-run printed %q", out)
	}
	// c01 to c03 are all dev: with no split named, the run is on all, and the preview says what that means.
	for _, want := range []string{"\nnote: dataset gold has no case on the holdout split, so this run is on the all split\n",
		"\nnote: this run is on the all split, and the result reads the holdout split: the run will read undecided\n",
		"\nnote: this run scores 3 cases, fewer than the 20 its gate needs (min_n): the run will read undecided\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("eval start --dry-run printed %q, want %q", out, want)
		}
	}
	if list := e.Srv.MustCLI(t, "eval", "list", "--json"); strings.Contains(list, `"id"`) {
		t.Errorf("after a dry run, eval list printed %s, want no run", list)
	}
}

// TestEvalRunSendsSettingsFile: a settings:<file> candidate's file reaches the run as its Override, and
// a file that cannot be read exits 1 naming it.
func TestEvalRunSendsSettingsFile(t *testing.T) {
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(2)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	path := filepath.Join(t.TempDir(), "short.json")
	if err := os.WriteFile(path, []byte(`{"max_tokens": 99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out := e.Srv.MustCLI(t, "eval", "run", "--suite", "smoke", "--candidate", "settings:"+path, "--json")
	var run core.EvalRun
	mustJSON(t, out, &run)
	if run.Status != core.RunDone || len(run.Candidates) != 1 || run.Candidates[0].Override == nil || run.Candidates[0].Override.MaxTokens != 99 {
		t.Fatalf("the run %+v, want done with the file's max_tokens 99 as its override", run)
	}
	reqs := e.Fake.Requests()
	if len(reqs) != 2 {
		t.Fatalf("the vendor saw %d requests, want 2", len(reqs))
	}
	for i, req := range reqs {
		if !strings.Contains(string(req.Body), `"max_tokens":99`) {
			t.Errorf("vendor request %d does not carry max_tokens 99", i)
		}
	}

	missing := filepath.Join(t.TempDir(), "missing.json")
	_, errOut, code := e.Srv.CLI(t, "eval", "run", "--suite", "smoke", "--candidate", "settings:"+missing)
	if code != 1 || !strings.Contains(errOut, missing) {
		t.Fatalf("a missing file: exit %d, stderr %q; want 1 naming the file", code, errOut)
	}
	_, _, code = e.Srv.CLI(t, "eval", "run", "--candidate", "stable")
	if code != 2 {
		t.Fatalf("no --suite: exit %d, want 2", code)
	}
}

// TestEvalRunClient: a runner: candidate runs on this machine as a client run; a failed runner proof exits
// 1 naming it, with the runner check as help; --resume of a server run exits 2. It sets an environment
// variable the fake runner reads, so it does not run in parallel.
func TestEvalRunClient(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "fake-runner")
	if out, err := exec.Command(evalGoBin(), "build", "-o", fake, "../eval/subscription/cmd/fake-runner").CombinedOutput(); err != nil {
		t.Fatalf("build the fake runner: %v\n%s", err, out)
	}
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(4)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "GOOD"})
	e.Srv.Env["BOBR_RUNNER_CLAUDE_BIN"] = fake

	out := e.Srv.MustCLI(t, "eval", "run", "--suite", "smoke", "--candidate", "runner:claude/haiku", "--json")
	var run core.EvalRun
	mustJSON(t, out, &run)
	if !strings.Contains(out, `"executor": "client"`) || run.Status != core.RunDone || run.Summary == nil || run.Summary.Candidates[0].N != 4 {
		t.Fatalf("eval run printed %s, want a done client run of 4 results", out)
	}

	server := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	_, errOut, code := e.Srv.CLI(t, "eval", "run", "--resume", server.ID)
	if code != 2 || !strings.Contains(errOut, "run "+server.ID+" is not a client run") {
		t.Fatalf("--resume of a server run: exit %d, stderr %q; want 2", code, errOut)
	}

	t.Setenv("FAKE_RUNNER_API_KEY_SOURCE", "ANTHROPIC_API_KEY")
	_, errOut, code = e.Srv.CLI(t, "eval", "run", "--suite", "smoke", "--candidate", "runner:claude/haiku")
	if code != 1 || !strings.Contains(errOut, "apiKeySource") || !strings.Contains(errOut, "help: bobr runner check claude") {
		t.Fatalf("a failed proof: exit %d, stderr %q; want 1 naming apiKeySource and the runner check", code, errOut)
	}
}

// TestEvalRunClientLines: what bobr eval run prints at the end of a client run. A done run names its
// results; an interrupted one stays running and names its resume, which finishes it; a run the daily cap
// paused, and one that met an error once it existed, name the resume too.
func TestEvalRunClientLines(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "fake-runner")
	if out, err := exec.Command(evalGoBin(), "build", "-o", fake, "../eval/subscription/cmd/fake-runner").CombinedOutput(); err != nil {
		t.Fatalf("build the fake runner: %v\n%s", err, out)
	}
	e := evaltest.Start(t)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(4)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "GOOD"})
	e.Srv.Env["BOBR_RUNNER_CLAUDE_BIN"] = fake
	args := []string{"eval", "run", "--suite", "smoke", "--candidate", "runner:claude/haiku", "--fresh"}
	ctx := context.Background()
	runs := func(status string) []core.EvalRun {
		list, _, err := e.Srv.Store.ListEvalRuns(ctx, e.Srv.Project, core.RunFilter{Status: status})
		if err != nil {
			t.Fatal(err)
		}
		return list
	}

	out := e.Srv.MustCLI(t, args...)
	if done := runs(core.RunDone); len(done) != 1 || !strings.Contains(out, "next: bobr eval results "+done[0].ID+"\n") {
		t.Fatalf("a done run printed %q, want its results line", out)
	}

	// Interrupted 300 ms after the run exists: each call takes a second, so none has finished.
	t.Setenv("FAKE_RUNNER_SLEEP", "1s")
	ictx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for ictx.Err() == nil {
			if list, _, err := e.Srv.Store.ListEvalRuns(ctx, e.Srv.Project, core.RunFilter{Status: core.RunRunning}); err == nil && len(list) > 0 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	var stdout, stderr bytes.Buffer
	code := cli.Main(ictx, cli.Env{Args: args, Getenv: func(k string) string { return e.Srv.Env[k] }, Stdin: strings.NewReader(""),
		Stdout: &stdout, Stderr: &stderr, Version: "test"})
	running := runs(core.RunRunning)
	if len(running) != 1 || code != 1 || !strings.Contains(stderr.String(), "the run stays running for 10 minutes: bobr eval run --resume "+running[0].ID) {
		t.Fatalf("an interrupted run: exit %d, stderr %q, %d running; want 1 and the stays running line", code, stderr.String(), len(running))
	}
	t.Setenv("FAKE_RUNNER_SLEEP", "")
	if out := e.Srv.MustCLI(t, "eval", "run", "--resume", running[0].ID); !strings.Contains(out, "next: bobr eval results "+running[0].ID+"\n") {
		t.Fatalf("the resume printed %q, want its results line", out)
	}

	// Created paused: today's test spend is at the daily cap.
	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"daily_cap_usd": 0.01}})
	day := time.Now().UTC()
	if refused, err := e.Srv.Store.Reserve(ctx, e.Srv.Project, "earlier", day, 0.01, 100, 100, 100); err != nil || refused != "" {
		t.Fatalf("reserve: %q %v", refused, err)
	}
	if err := e.Srv.Store.Settle(ctx, e.Srv.Project, "earlier", day, 0.01, 0.01); err != nil {
		t.Fatal(err)
	}
	out = e.Srv.MustCLI(t, args...)
	if paused := runs(core.RunPaused); len(paused) != 1 || !strings.Contains(out, "next: bobr eval run --resume "+paused[0].ID+"\n") {
		t.Fatalf("a paused run printed %q, want its resume line", out)
	}
	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"daily_cap_usd": 1}})

	// A post refused once the run exists: the run is named for a resume.
	target, err := url.Parse(e.Srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/results") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid","message":"refused by the test"}}`)
			return
		}
		httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r)
	}))
	defer refusing.Close()
	was := e.Srv.Env["BOBR_URL"]
	e.Srv.Env["BOBR_URL"] = refusing.URL
	_, errOut, code := e.Srv.CLI(t, args...)
	e.Srv.Env["BOBR_URL"] = was
	running = runs(core.RunRunning)
	if len(running) != 1 || code == 0 || !strings.Contains(errOut, "refused by the test") || !strings.Contains(errOut, "next: bobr eval run --resume "+running[0].ID+"\n") {
		t.Fatalf("a refused post: exit %d, stderr %q; want an error naming the resume", code, errOut)
	}
}

// evalGoBin is the go binary of the toolchain running the tests: GOROOT's when it is known (a -trimpath
// build has none), else go on PATH.
func evalGoBin() string {
	if root := runtime.GOROOT(); root != "" {
		return filepath.Join(root, "bin", "go")
	}
	return "go"
}

// TestEvalRunTakesNoDryRun: only bobr eval start previews; bobr eval run always runs, so it refuses --dry-run and starts
// nothing.
func TestEvalRunTakesNoDryRun(t *testing.T) {
	e := evaltest.Start(t)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(1)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	out, errOut, code := e.Srv.CLI(t, "eval", "run", "--suite", "smoke", "--candidate", "stable", "--dry-run")
	if code == 0 || !strings.Contains(errOut, "dry-run") {
		t.Errorf("eval run --dry-run: exit %d, stdout %q, stderr %q; want a refusal naming dry-run", code, out, errOut)
	}
	if list := e.Srv.MustCLI(t, "eval", "list", "--json"); strings.Contains(list, `"id"`) {
		t.Errorf("after eval run --dry-run, eval list printed %s, want no run", list)
	}
}

// TestEvalRunDataset: bobr eval run --dataset runs on that dataset's cases, the run names it, and the usage
// line lists the flag.
func TestEvalRunDataset(t *testing.T) {
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(2)...)
	e.Dataset(t, "gold-2", "support.reply", evaltest.Cases(5)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "starts-good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	out := e.Srv.MustCLI(t, "eval", "run", "--suite", "smoke", "--candidate", "variant:default", "--split", "all", "--dataset", "gold-2", "--json")
	var run core.EvalRun
	mustJSON(t, out, &run)
	if run.Status != "done" || run.Dataset != "gold-2" || run.Summary == nil || len(run.Summary.Candidates) != 1 || run.Summary.Candidates[0].N != 5 {
		t.Fatalf("eval run --dataset gold-2 printed %s, want a done run on gold-2 with its 5 cases", out)
	}
	if help := e.Srv.MustCLI(t, "eval", "run", "--help"); !strings.Contains(strings.SplitN(help, "\n", 2)[0], "[--dataset D]") {
		t.Errorf("eval run --help's usage line %q does not list --dataset", strings.SplitN(help, "\n", 2)[0])
	}
}
