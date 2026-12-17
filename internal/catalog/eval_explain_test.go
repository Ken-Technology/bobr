// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"strings"
	"testing"
	"unicode"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// eeEnv: small-1 answers GOOD reply and BAD reply on [q12]; small-2 answers BAD reply on four held-out cases
// ([q09], [q25], [q27], [q28]) and GOOD reply on the rest; dataset gold of c01..c40, suite support-quality
// with the required regex scorer good, and a key of role change, answered.
func eeEnv(t *testing.T) (*evaltest.Env, string) {
	t.Helper()
	e := evaltest.Start(t)
	var rules []fakevendor.Rule
	for _, q := range []string{"[q09]", "[q25]", "[q27]", "[q28]"} {
		rules = append(rules, fakevendor.Rule{Model: "small-2", Contains: q, Reply: fakevendor.Reply{Text: "BAD reply"}})
	}
	e.Rules(append(rules,
		fakevendor.Rule{Model: "small-2", Reply: fakevendor.Reply{Text: "GOOD reply"}},
		fakevendor.Rule{Model: "small-1", Contains: "[q12]", Reply: fakevendor.Reply{Text: "BAD reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})...)
	e.Model(t, "small-2", 1, 2, core.Capabilities{})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(40)...)
	e.Suite(t, "support-quality", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD", Required: true})
	var key struct {
		Key string `json:"key"`
	}
	dsDecode(t, e.Srv.MustCLI(t, "key", "create", "ee-change", "--role", "change", "--json"), &key)
	return e, key.Key
}

func TestEvalExplainAndDiffCommands(t *testing.T) {
	e, change := eeEnv(t)
	srv := e.Srv
	admin := srv.Env["BOBR_KEY"]

	dev := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"variant:default"}, Split: core.SplitDev})
	out := srv.MustCLI(t, "eval", "explain", dev.ID, "c12")
	for _, want := range []string{"case c12 (dev)", "variant:default repeat 0", "status ok", "score 0.000", "decided_by good",
		"  good  scored  0.000  ", "  output: BAD reply"} {
		if !strings.Contains(out, want) {
			t.Fatalf("eval explain printed:\n%s\nwant it to hold %q", out, want)
		}
	}
	if !strings.HasSuffix(out, "next: bobr eval diff "+dev.ID+"\n") {
		t.Fatalf("eval explain printed:\n%s\nwant it to end with the next step", out)
	}
	var ex struct {
		Case    core.Case         `json:"case"`
		Results []core.EvalResult `json:"results"`
	}
	dsDecode(t, srv.MustCLI(t, "eval", "explain", dev.ID, "c12", "--json"), &ex)
	if ex.Case.ID != "c12" || len(ex.Results) != 1 || ex.Results[0].Output == nil {
		t.Fatalf("eval explain --json: %+v", ex)
	}

	held := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"model:small-2"}, Baseline: "variant:default",
		Split: core.SplitHoldout})
	srv.Env["BOBR_KEY"] = change
	out, errOut, code := srv.CLI(t, "eval", "diff", held.ID)
	if code != 0 {
		t.Fatalf("eval diff with a change key: exit %d: %s", code, errOut)
	}
	for _, want := range []string{"model:small-2 vs variant:default: diff -0.667 [", "] on 6 cases\n", "4 held-out flips not shown\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("eval diff with a change key printed:\n%s\nwant it to hold %q", out, want)
		}
	}
	// The run's id is random hex and can hold "c09" itself, so look for the case above the next step.
	next := "next: bobr eval show " + held.ID + "\n"
	if !strings.HasSuffix(out, next) || strings.Contains(strings.TrimSuffix(out, next), "c09") {
		t.Fatalf("eval diff with a change key printed:\n%s\nwant no held-out case and the next step eval show", out)
	}
	if !strings.Contains(out, "\n  code score: diff -0.667 [") || strings.Count(out, "4 held-out flips not shown\n") != 2 {
		t.Fatalf("eval diff with a change key printed:\n%s\nwant the code score's diff with its 4 held-out flips not shown", out)
	}
	out, errOut, code = srv.CLI(t, "eval", "explain", held.ID, "c09")
	if code != 5 || !strings.Contains(errOut, "forbidden") || !strings.Contains(errOut, "held-out case") || strings.Contains(out, "reply") {
		t.Fatalf("eval explain of a held-out case with a change key: exit %d\nstdout: %s\nstderr: %s\nwant exit 5, forbidden", code, out, errOut)
	}

	srv.Env["BOBR_KEY"] = admin
	out = srv.MustCLI(t, "eval", "diff", held.ID)
	for _, c := range []string{"c09", "c25", "c27", "c28"} {
		if !strings.Contains(out, "\n  "+c+" (holdout): variant:default passes\n") {
			t.Fatalf("eval diff with the admin key printed:\n%s\nwant flip %s", out, c)
		}
		if !strings.Contains(out, "\n    "+c+" (holdout): variant:default passes\n") {
			t.Fatalf("eval diff with the admin key printed:\n%s\nwant code score flip %s", out, c)
		}
	}
	if strings.Contains(out, "not shown") || !strings.HasSuffix(out, "next: bobr eval explain "+held.ID+" c09\n") {
		t.Fatalf("eval diff with the admin key printed:\n%s\nwant every flip and the next step on c09", out)
	}
}

// The two commands are reads, each one GET with its path segments escaped, and MCP tools eval_explain and eval_diff.
func TestEvalExplainAndDiffBuild(t *testing.T) {
	for _, tc := range []struct {
		words []string
		v     catalog.Values
		path  string
		tool  string
	}{
		{[]string{"eval", "explain"}, catalog.Values{"run": "r1", "case": "a/b c"}, "/admin/v1/eval/runs/r1/results/a%2Fb%20c", "eval_explain"},
		{[]string{"eval", "diff"}, catalog.Values{"run": "r 1"}, "/admin/v1/eval/runs/r%201/diff", "eval_diff"},
	} {
		c, rest, ok := catalog.Find(tc.words)
		if !ok || len(rest) != 0 {
			t.Fatalf("Find(%v): %v %v", tc.words, rest, ok)
		}
		req, err := c.Prepare(tc.v)
		if err != nil || req.Method != "GET" || req.Path != tc.path || req.Body != nil {
			t.Fatalf("%v: %s %s %v, %v; want GET %s", tc.words, req.Method, req.Path, req.Body, err, tc.path)
		}
		if catalog.ToolName(c) != tc.tool || c.Write || c.Mutates || c.CLIOnly {
			t.Fatalf("%v: tool %q write %v mutates %v CLI only %v", tc.words, catalog.ToolName(c), c.Write, c.Mutates, c.CLIOnly)
		}
	}
}

// The human forms: a generation error, a choice score and an output never stored; a diff with no flip.
func TestEvalExplainAndDiffPrint(t *testing.T) {
	explain, _, _ := catalog.Find([]string{"eval", "explain"})
	body := `{"case":{"id":"c03","split":"dev","input":{"messages":[]}},"results":[
		{"id":"x1","run_id":"r1","case_id":"c03","candidate":"stable","repeat":1,"split":"dev","status":"error","error_kind":"timeout",
		 "score":null,"code_score":null,"state":"","cost_usd":0,"gen_cost_usd":0,"latency_ms":0,"created_at":"2026-11-01T10:00:00Z"},
		{"id":"x2","run_id":"r1","case_id":"c03","candidate":"stable","repeat":2,"split":"dev","status":"ok","score":1,"code_score":null,
		 "state":"scored","decided_by":"tone","cost_usd":0,"gen_cost_usd":0,"latency_ms":3,"created_at":"2026-11-01T10:00:00Z",
		 "scores":[{"id":"s1","name":"tone","source":"judge","judge":"tone-judge","judge_version":2,"state":"scored","choice":"polite","created_at":"2026-11-01T10:00:00Z"}]}]}`
	var out bytes.Buffer
	if err := explain.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"stable repeat 1  status error (timeout)  score -  decided_by -\n  output: none stored\n",
		"stable repeat 2  status ok  score 1.000  decided_by tone\n  tone  scored  polite  -\n  output: none stored\n",
		"next: bobr eval diff r1\n"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("explain printed:\n%s\nwant it to hold %q", out.String(), want)
		}
	}

	// Model and judge text reaches the terminal with its control and format characters replaced: no escape
	// code, carriage return or bidi override gets through, and the output keeps its line breaks.
	body = `{"case":{"id":"c04","split":"dev","input":{"messages":[]}},"results":[
		{"id":"x3","run_id":"r1","case_id":"c04","candidate":"stable","repeat":0,"split":"dev","status":"ok","score":0,"code_score":null,
		 "state":"scored","decided_by":"tone","cost_usd":0,"gen_cost_usd":0,"latency_ms":3,"created_at":"2026-11-01T10:00:00Z",
		 "output":{"content":[{"type":"text","text":"GOOD \u001b]0;title-set\u0007 \u001b[2Jreply\r\nsecond\u202eline\u009b"}]},
		 "scores":[{"id":"s2","name":"tone","source":"judge","state":"scored","choice":"pol\u001b[2Jite",
		            "reason":"no\r\u001b]52;c;aGk=\u0007 match","created_at":"2026-11-01T10:00:00Z"}]}]}`
	out.Reset()
	if err := explain.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"  tone  scored  pol\uFFFD[2Jite  no \uFFFD]52;c;aGk=\uFFFD match\n",
		"  output: GOOD \uFFFD]0;title-set\uFFFD \uFFFD[2Jreply\uFFFD\n    second\uFFFDline\uFFFD\n"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("explain printed:\n%q\nwant it to hold %q", out.String(), want)
		}
	}
	for i, r := range out.String() {
		if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)) {
			t.Fatalf("explain printed %U at byte %d:\n%q", r, i, out.String())
		}
	}

	diff, _, _ := catalog.Find([]string{"eval", "diff"})
	out.Reset()
	if err := diff.Print(&out, []byte(`{"run_id":"r1","diffs":[{"candidate":"stable","baseline":"variant:default","n":0,"diff":null,"low":null,"high":null}],"pairwise":[]}`)); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "stable vs variant:default: diff - on 0 cases\n\nnext: bobr eval show r1\n" {
		t.Fatalf("diff printed %q", got)
	}
	out.Reset()
	if err := diff.Print(&out, []byte(`{"run_id":"r1","diffs":[],"pairwise":[]}`)); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "no diff: the run has one candidate or no summary yet\nnext: bobr eval show r1\n" {
		t.Fatalf("an empty diff printed %q", got)
	}

	// The code diff, which the gate reads while a judge is below gate, prints under its pair with its own flips.
	out.Reset()
	if err := diff.Print(&out, []byte(`{"run_id":"r1","diffs":[{"candidate":"model:small-2","baseline":"variant:default","n":6,`+
		`"diff":-0.25,"low":-0.5,"high":0,"holdout_flips":1}],"code_diffs":[{"candidate":"model:small-2","baseline":"variant:default",`+
		`"n":6,"diff":-0.5,"low":-0.75,"high":-0.25,"flips":[{"case_id":"c02","split":"dev","passes":"variant:default"}],`+
		`"holdout_flips":2}],"pairwise":[]}`)); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "model:small-2 vs variant:default: diff -0.250 [-0.500, 0.000] on 6 cases\n"+
		"  1 held-out flip not shown\n"+
		"  code score: diff -0.500 [-0.750, -0.250] on 6 cases\n"+
		"    c02 (dev): variant:default passes\n"+
		"    2 held-out flips not shown\n"+
		"\nnext: bobr eval explain r1 c02\n"; got != want {
		t.Fatalf("a diff with a code diff printed\n%s\nwant\n%s", got, want)
	}
}
