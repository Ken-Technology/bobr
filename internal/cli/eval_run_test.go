// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// evals runs: eval start and eval stop post without being Write commands.
func init() {
	contractNotAudited["eval start"] = "an eval run is not registry config: the run routes have no dry run and write no change row"
	contractNotAudited["eval stop"] = "stops an eval run; a run is not registry config and has no dry run"
	contractNotAudited["eval rescore"] = "starts a rescore run; a run is not registry config and has no dry run"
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
		{"model", "add", "small-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2"},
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
	for _, want := range []string{"run " + run.ID, "status done", "variant:default  score 1.000 [", "scored 34/34", "next: bobr eval results " + run.ID} {
		if !strings.Contains(human, want) {
			t.Errorf("eval show printed %q, want it to hold %q", human, want)
		}
	}
	if list := srv.MustCLI(t, "eval", "list"); !strings.Contains(list, run.ID) || !strings.Contains(list, "1.000") {
		t.Errorf("eval list printed %q", list)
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

// evalGoBin is the go binary of the toolchain running the tests: GOROOT's when it is known (a -trimpath
// build has none), else go on PATH.
func evalGoBin() string {
	if root := runtime.GOROOT(); root != "" {
		return filepath.Join(root, "bin", "go")
	}
	return "go"
}
