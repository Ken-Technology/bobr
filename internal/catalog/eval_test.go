// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestEvalCostsPrintSubCent: bobr eval results and eval show print a sub-cent cost with 6 places, as bobr calls list
// does, not as $0.0000.
func TestEvalCostsPrintSubCent(t *testing.T) {
	results, _, ok := catalog.Find([]string{"eval", "results"})
	if !ok {
		t.Fatal("no command eval results")
	}
	var out bytes.Buffer
	if err := results.Print(&out, []byte(`{"results":[{"case_id":"c01","candidate":"variant:default","repeat":0,"status":"ok",`+
		`"state":"pass","score":1,"cost_usd":0.000022}]}`)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[1], " $0.000022") {
		t.Errorf("eval results printed %q, want the item's cost as $0.000022", out.String())
	}

	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	out.Reset()
	if err := show.Print(&out, []byte(`{"id":"r1","kind":"run","suite":"s","status":"done","spent_usd":0.000748,"cap_usd":5,`+
		`"summary":{"candidates":[{"candidate":"variant:default","n":34,"scored":34,"cost_usd":0.000748}]}}`)); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "  $0.000748\n") || !strings.Contains(s, "spent $0.000748 of $5.000000\n") {
		t.Errorf("eval show printed %q, want the candidate's cost and the spend with 6 places", s)
	}
}

// TestEvalShowReadsDetail: bobr eval show reads an EvalRunDetail; with no tested and no verdicts it prints as before.
func TestEvalShowReadsDetail(t *testing.T) {
	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	var out bytes.Buffer
	if err := show.Print(&out, []byte(`{"id":"r1","kind":"run","suite":"s","status":"done","spent_usd":0,"cap_usd":1,`+
		`"candidates":[{"kind":"variant","raw":"variant:default","ran":{"source":"gateway","model":"small-1"}}]}`)); err != nil {
		t.Fatal(err)
	}
	if want := "run r1  kind run  suite s  status done\nspent $0.000000 of $1.000000\nnext: bobr eval results r1\n"; out.String() != want {
		t.Errorf("eval show printed %q, want %q", out.String(), want)
	}
}

// TestEvalCasesPrint: bobr eval cases prints the counts, each case's question and expected answer, each side's
// result with the checks it failed and those that could not grade it, the judges' reasons under it, and the next
// page's command.
func TestEvalCasesPrint(t *testing.T) {
	cmd, _, ok := catalog.Find([]string{"eval", "cases"})
	if !ok || cmd.PrintArgs == nil {
		t.Fatal("no command eval cases with PrintArgs")
	}
	body := `{"counts":{"all":10,"changed":3,"failed":3,"errors":1,"hidden":1},"cases":[{"case":"c03","split":"dev",` +
		`"input":"[q03] question 03","expected":"intent: refund","changed":true,"answers":[` +
		`{"candidate":"variant:default","status":"ok","first_line":"GOOD reply","score":1,"passed":true},` +
		`{"candidate":"model:large-1","status":"ok","first_line":"BAD reply","score":0,"passed":false,"failed":["good"],"grader_errors":["tone"],` +
		`"reasons":[{"judge":"helpful","criterion":"helpful","choice":"no","reason":"does not answer"}]},` +
		`{"candidate":"variant:concise","status":"error","first_line":"","score":null,"passed":null,"error":"vendor_error"}]}],` +
		`"next_cursor":"Y2FzZXxjMDM"}`
	var out bytes.Buffer
	if err := cmd.PrintArgs(&out, catalog.Values{"run": "r1", "show": "changed"}, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "all 10  changed 3  failed 3  errors 1  hidden 1\n" +
		"c03  dev  [q03] question 03\n" +
		"  expected: intent: refund\n" +
		"  variant:default: pass 1.000  GOOD reply\n" +
		"  model:large-1: fail 0.000  BAD reply  (failed: good)  (could not grade: tone)\n" +
		"    judge helpful chose no: does not answer\n" +
		"  variant:concise: error vendor_error\n" +
		"next: bobr eval cases r1 --show changed --cursor Y2FzZXxjMDM\n"
	if out.String() != want {
		t.Errorf("eval cases printed:\n%s\nwant:\n%s", out.String(), want)
	}
}

// TestEvalCasesBuild: bobr eval cases is one GET of the run's cases with its filter, page size and cursor, and the
// read-only MCP tool eval_cases.
func TestEvalCasesBuild(t *testing.T) {
	c, rest, ok := catalog.Find([]string{"eval", "cases"})
	if !ok || len(rest) != 0 {
		t.Fatalf("Find(eval cases): %v %v", rest, ok)
	}
	req, err := c.Prepare(catalog.Values{"run": "r 1", "show": "failed", "limit": 2, "cursor": "Y2FzZXxjMDM"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/eval/runs/r%201/cases" || req.Body != nil ||
		req.Query.Encode() != "cursor=Y2FzZXxjMDM&limit=2&show=failed" {
		t.Fatalf("eval cases: %s %s?%s %v, %v", req.Method, req.Path, req.Query.Encode(), req.Body, err)
	}
	if req, err := c.Prepare(catalog.Values{"run": "r1"}); err != nil || len(req.Query) != 0 {
		t.Fatalf("eval cases with no flag: query %v, %v; want none", req.Query, err)
	}
	if catalog.ToolName(c) != "eval_cases" || c.Write || c.Mutates || c.Destructive || c.CLIOnly {
		t.Fatalf("eval cases: tool %q write %v mutates %v destructive %v CLI only %v", catalog.ToolName(c), c.Write, c.Mutates,
			c.Destructive, c.CLIOnly)
	}
}

// TestEvalStartDryRun: bobr eval start --dry-run asks for a preview and prints what the run would be; without it the
// request has no dry_run.
func TestEvalStartDryRun(t *testing.T) {
	start, _, ok := catalog.Find([]string{"eval", "start"})
	if !ok {
		t.Fatal("no command eval start")
	}
	v := catalog.Values{"suite": "smoke", "candidate": []string{"stable", "variant:default"}}
	req, err := start.Build(v)
	if err != nil || req.Query.Get("dry_run") != "" {
		t.Fatalf("eval start: %+v %v", req, err)
	}
	v["dry-run"] = true
	req, err = start.Build(v)
	if err != nil || req.Method != "POST" || req.Path != "/admin/v1/eval/runs" || req.Query.Get("dry_run") != "true" {
		t.Fatalf("eval start --dry-run: %+v %v", req, err)
	}
	body := `{"run":{"id":"","kind":"run","suite":"smoke","status":"paused","resume_at":"2026-01-02T00:00:00Z","repeats":1,` +
		`"cap_usd":5,"spent_usd":0,"candidates":[{"kind":"stable","raw":"stable"},{"kind":"variant","raw":"variant:default"}]},` +
		`"tested":{"split":"all","cases":3,"repeats":1,"item_pass":0.5,"checks":[],"sides":[]},"items":6}`
	var out bytes.Buffer
	if err := start.PrintArgs(&out, v, []byte(body)); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.HasPrefix(s, "would run 3 cases x 2 candidates x 1 repeat = 6 items, cap $5.000000\n"+
		"it would start paused until 2026-01-02T00:00:00Z: the day's test spend has reached the daily cap\n") ||
		!strings.HasSuffix(s, "nothing was started\n") {
		t.Errorf("eval start --dry-run printed %q", s)
	}

	// Without --dry-run the command prints the started run, as before.
	delete(v, "dry-run")
	out.Reset()
	if err := start.PrintArgs(&out, v, []byte(`{"id":"r1","status":"running"}`)); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "next: bobr eval show r1") || strings.Contains(s, "nothing was started") {
		t.Errorf("eval start printed %q", s)
	}

	for _, a := range catalog.EvalStartArgs {
		if a.Name == "dry-run" {
			t.Error("EvalStartArgs has dry-run: bobr eval run would take it too")
		}
	}
}

// TestEvalStartDataset: --dataset sends the run's dataset, the server runs on it, and bobr eval run takes it too.
func TestEvalStartDataset(t *testing.T) {
	start, _, ok := catalog.Find([]string{"eval", "start"})
	if !ok {
		t.Fatal("no command eval start")
	}
	req, err := start.Build(catalog.Values{"suite": "smoke", "candidate": []string{"stable"}, "dataset": "gold-2"})
	if err != nil {
		t.Fatal(err)
	}
	if in, ok := req.Body.(core.StartRun); !ok || in.Dataset != "gold-2" {
		t.Fatalf("eval start --dataset sent %+v", req.Body)
	}
	if !slices.ContainsFunc(catalog.EvalStartArgs, func(a catalog.Arg) bool { return a.Name == "dataset" && a.Kind == catalog.ArgString }) {
		t.Error("EvalStartArgs has no dataset: bobr eval run would not take it")
	}

	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(2)...)
	e.Dataset(t, "gold-2", "support.reply", evaltest.Cases(5)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "starts-good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	out := e.Srv.MustCLI(t, "eval", "start", "--suite", "smoke", "--candidate", "variant:default", "--split", "all", "--dataset", "gold-2", "--dry-run")
	if !strings.HasPrefix(out, "would run 5 cases x 1 candidate x 1 repeat = 5 items") {
		t.Fatalf("eval start --dataset gold-2 --dry-run printed %q, want gold-2's 5 cases", out)
	}
}

// TestEvalStartDatasetChecks: without --dataset the body names none and the run reads the suite's own; a
// dataset of another operation, or one that does not exist, is refused in the server's words.
func TestEvalStartDatasetChecks(t *testing.T) {
	start, _, ok := catalog.Find([]string{"eval", "start"})
	if !ok {
		t.Fatal("no command eval start")
	}
	req, err := start.Build(catalog.Values{"suite": "smoke", "candidate": []string{"stable"}})
	if err != nil {
		t.Fatal(err)
	}
	if body, err := json.Marshal(req.Body); err != nil || strings.Contains(string(body), `"dataset"`) {
		t.Fatalf("eval start without --dataset sent %s (%v), want no dataset", body, err)
	}

	e := evaltest.Start(t)
	e.Put(t, core.KindOperation, "support.classify", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(2)...)
	e.Dataset(t, "labels-gold", "support.classify", evaltest.Cases(4)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "starts-good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	dry := []string{"eval", "start", "--suite", "smoke", "--candidate", "variant:default", "--split", "all", "--dry-run"}
	if out := e.Srv.MustCLI(t, dry...); !strings.HasPrefix(out, "would run 2 cases x 1 candidate x 1 repeat = 2 items") {
		t.Errorf("eval start --dry-run printed %q, want the suite's 2 cases", out)
	}
	for name, want := range map[string]string{
		"labels-gold": "dataset labels-gold is for operation support.classify; suite smoke runs on support.reply",
		"nope":        "dataset nope does not exist",
	} {
		out, errOut, code := e.Srv.CLI(t, append(dry, "--dataset", name)...)
		if code == 0 || !strings.Contains(errOut, want) {
			t.Errorf("eval start --dataset %s: exit %d, stdout %q, stderr %q; want a refusal saying %q", name, code, out, errOut, want)
		}
	}
}
