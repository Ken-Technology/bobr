// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestRunChecks: GET /admin/v1/eval/runs/{id}/checks answers each check's cases, passes, errors and mean per
// candidate, and 404 for a run that does not exist.
func TestRunChecks(t *testing.T) {
	e := rtEnv(t, 3)
	e.Model(t, "large-1", 1, 2, core.Capabilities{})
	e.Rules(
		fakevendor.Rule{Model: "large-1", Contains: "[q01]", Reply: fakevendor.Reply{Text: "bad reply"}},
		fakevendor.Rule{Model: "large-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable", "model:large-1"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/checks", "")
	dsWant(t, "checks", resp, body, http.StatusOK, `"item_pass":0.5`, `"kind":"code"`)
	got := dsDecode[core.RunCheckResults](t, body)
	if got.Run != run.ID || len(got.Checks) != 1 {
		t.Fatalf("checks %+v, want one check of run %s", got, run.ID)
	}
	c := got.Checks[0]
	if c.Name != "good" || c.Criterion != "" || c.Kind != core.CheckKindCode || len(c.Sides) != 2 {
		t.Fatalf("check %+v", c)
	}
	for i, w := range []struct {
		cand   string
		passed int
		mean   float64
	}{{"stable", 3, 1}, {"model:large-1", 2, 2.0 / 3}} {
		s := c.Sides[i]
		if s.Candidate != w.cand || s.Cases != 3 || s.Passed != w.passed || s.Errors != 0 || s.Mean == nil || math.Abs(*s.Mean-w.mean) > 1e-9 {
			t.Errorf("side %d %+v, want %s with %d of 3 passed, mean %.3f", i, s, w.cand, w.passed, w.mean)
		}
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+core.NewID()+"/checks", "")
	dsWant(t, "checks of a missing run", resp, body, http.StatusNotFound)
}

// TestRunChecksJudge: a judge's rows come one per criterion in the order of its rubric, right after the suite's code
// check, with no row of their own besides; a grader error counts on each criterion it left without an answer, and a
// case passes at the suite's item_pass, not the default.
func TestRunChecksJudge(t *testing.T) {
	e := rtEnv(t, 3)
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(
		fakevendor.Rule{Model: "judge-1", Contains: "[q02]", Reply: fakevendor.Reply{Text: "not json"}},
		fakevendor.Rule{Model: "judge-1", Reply: fakevendor.Reply{
			Text: `{"tone": {"reason": "plain", "choice": "plain"}, "answers": {"reason": "answers it", "choice": "yes"}}`}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
	// tone comes before answers in the rubric, so its row does too, though answers sorts first.
	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{Criteria: []core.Criterion{
		{Name: "tone", Question: "Is the tone right?",
			Choices: []core.Choice{{Key: "warm", Score: 1}, {Key: "plain", Score: 0.6}, {Key: "cold", Score: 0}}, Weight: 1},
		{Name: "answers", Question: "Does the reply answer what the customer asked?",
			Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}, Weight: 1},
	}})
	zero := 0.0
	e.Put(t, core.KindJudge, "helpful", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "judge-1",
		Thinking: core.ThinkingLevel("low"), MaxTokens: 400, Temperature: &zero, Reasoning: true})
	e.Put(t, core.KindSuite, "judged", core.SuiteSpec{Operation: "support.reply", Dataset: "gold", ItemPass: 0.8,
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}, {Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"}}})
	run := e.Run(t, core.StartRun{Suite: "judged", Candidates: []string{"stable"}})
	if run.Status != core.RunDone {
		t.Fatalf("run %s: %s (%s), want done", run.ID, run.Status, run.StopReason)
	}

	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/checks", "")
	dsWant(t, "checks", resp, body, http.StatusOK, `"item_pass":0.8`)
	got := dsDecode[core.RunCheckResults](t, body)
	type row struct {
		check, kind           string
		cases, passed, errors int
		mean                  float64
	}
	want := []row{
		{"good", core.CheckKindCode, 3, 3, 0, 1},
		// c02's judge answer is not JSON: a grader error on both criteria. tone's plain is 0.6, under 0.8.
		{"helpful/tone", core.CheckKindJudge, 2, 0, 1, 0.6},
		{"helpful/answers", core.CheckKindJudge, 2, 2, 1, 1},
	}
	if len(got.Checks) != len(want) {
		t.Fatalf("checks %+v, want %d rows", got.Checks, len(want))
	}
	for i, w := range want {
		c := got.Checks[i]
		name := c.Name
		if c.Criterion != "" {
			name += "/" + c.Criterion
		}
		if name != w.check || c.Kind != w.kind || len(c.Sides) != 1 {
			t.Fatalf("row %d %+v, want %s (%s) with one side", i, c, w.check, w.kind)
		}
		s := c.Sides[0]
		if s.Candidate != "stable" || s.Cases != w.cases || s.Passed != w.passed || s.Errors != w.errors ||
			s.Mean == nil || math.Abs(*s.Mean-w.mean) > 1e-9 {
			t.Errorf("%s: %+v (mean %v), want %d/%d with %d errors, mean %v", w.check, s, s.Mean, w.passed, w.cases, w.errors, w.mean)
		}
	}
}

// TestRunChecksHoldout: a read key gets a run's results by check with the held-out cases counted like the others,
// and the answer names no case and holds none of their text.
func TestRunChecksHoldout(t *testing.T) {
	e := rtEnv(t, 20)
	holdout := 0
	ids := map[string]bool{}
	for _, c := range evaltest.Cases(20) {
		ids[c.ID] = true
		if core.CaseSplit(c.ID) == core.SplitHoldout {
			holdout++
		}
	}
	if holdout == 0 {
		t.Fatal("no held-out case among c01..c20")
	}
	var created struct {
		Key string `json:"key"`
	}
	out := e.Srv.MustCLI(t, "key", "create", "rt-read", "--role", "read", "--json")
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.Key == "" {
		t.Fatalf("key create: %v: %s", err, out)
	}
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/checks", "", "Authorization", "Bearer "+created.Key)
	dsWant(t, "a read key's checks", resp, body, http.StatusOK)
	got := dsDecode[core.RunCheckResults](t, body)
	if len(got.Checks) != 1 || len(got.Checks[0].Sides) != 1 || got.Checks[0].Sides[0].Cases != 20 || got.Checks[0].Sides[0].Passed != 20 {
		t.Fatalf("a read key's checks %+v, want 20 of 20 cases, the %d held-out ones included", got, holdout)
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			if ids[v] || strings.Contains(v, "question") {
				t.Errorf("the answer holds %q, a case id or its text", v)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			for k, x := range v {
				walk(k)
				walk(x)
			}
		}
	}
	walk(dsDecode[any](t, body))
}
