// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// extRead reads b with the importer registered as format and fails the test on an error.
func extRead(t *testing.T, format string, b []byte) *Batch {
	t.Helper()
	im, ok := Get(format)
	if !ok {
		t.Fatalf("format %q is not registered", format)
	}
	batch, err := im.Read(context.Background(), Input{File: b})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return batch
}

// extOneRun answers the only run of batch.
func extOneRun(t *testing.T, batch *Batch) Run {
	t.Helper()
	if len(batch.Runs) != 1 || len(batch.Labels) != 0 {
		t.Fatalf("got %d runs and %d labels, want 1 run", len(batch.Runs), len(batch.Labels))
	}
	return batch.Runs[0]
}

// extResult answers the result of (case, candidate, repeat).
func extResult(t *testing.T, run Run, caseID, candidate string, repeat int) core.EvalResult {
	t.Helper()
	for _, r := range run.Results {
		if r.CaseID == caseID && r.Candidate == candidate && r.Repeat == repeat {
			return r
		}
	}
	t.Fatalf("no result for %s %s %d", caseID, candidate, repeat)
	return core.EvalResult{}
}

func extOutputText(r core.EvalResult) string {
	if r.Output == nil || len(r.Output.Content) != 1 || r.Output.Content[0].Type != core.PartText {
		return "<none>"
	}
	return r.Output.Content[0].Text
}

func extValue(s *float64) float64 {
	if s == nil {
		return -1
	}
	return *s
}

func TestPromptfooExample(t *testing.T) {
	b, err := os.ReadFile("../../../examples/evals/promptfoo-results.json")
	if err != nil {
		t.Fatal(err)
	}
	run := extOneRun(t, extRead(t, "promptfoo", b))
	if run.Name != "eval-demo-0001" {
		t.Errorf("name %q", run.Name)
	}
	if strings.Join(run.Candidates, ",") != "bobr:small-1,bobr:small-2" {
		t.Errorf("candidates %v", run.Candidates)
	}
	if len(run.Results) != 10 || len(run.Cases) != 5 {
		t.Fatalf("got %d results and %d cases, want 10 and 5", len(run.Results), len(run.Cases))
	}
	for i, c := range run.Cases {
		if want := "test-" + string(rune('0'+i)); c.ID != want || len(c.Input.Messages) != 0 {
			t.Errorf("case %d: %+v, want only the id %s", i, c, want)
		}
	}
	failed := extResult(t, run, "test-3", "bobr:small-2", 0)
	if failed.Status != core.ResultOK || extValue(failed.Score) != 0 || failed.State != core.StateScored {
		t.Errorf("failed result: %+v", failed)
	}
	if s := failed.Scores[0]; s.Name != "contains" || s.Choice != "fail" || extValue(s.Value) != 0 {
		t.Errorf("failed contains score: %+v", s)
	}
	errored := extResult(t, run, "test-4", "bobr:small-1", 0)
	if errored.Status != core.ResultError || errored.ErrorKind != "imported_error" || errored.Score != nil ||
		errored.State != "" || errored.Output != nil || len(errored.Scores) != 0 {
		t.Errorf("error result: %+v", errored)
	}
	ok := extResult(t, run, "test-0", "bobr:small-1", 0)
	if extOutputText(ok) != "GOOD: here is the answer to [q01]." || ok.CostUSD != 0.00021 || ok.LatencyMS != 412 || extValue(ok.Score) != 1 {
		t.Errorf("ok result: %+v", ok)
	}
	for _, r := range run.Results {
		if r.Status != core.ResultOK {
			continue
		}
		if len(r.Scores) != 2 || r.Scores[0].Judge != "imported:promptfoo:contains" || r.Scores[1].Judge != "imported:promptfoo:llm-rubric" {
			t.Fatalf("%s %s: scores %+v", r.CaseID, r.Candidate, r.Scores)
		}
		for _, s := range r.Scores {
			if s.Source != core.ScoreSourceImported || s.State != core.StateScored || s.Reason == "" || s.Value == nil {
				t.Errorf("%s %s: score %+v", r.CaseID, r.Candidate, s)
			}
		}
	}
}

func TestPromptfooShapes(t *testing.T) {
	t.Run("a root results array reads like the usual shape", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "promptfoo", []byte(`{"version": 2, "results": [
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "p1", "label": "small"}, "response": {"output": "hi"},
			 "success": true, "score": 0.5, "latencyMs": 10, "cost": 0.1, "failureReason": 0}]}`)))
		r := run.Results[0]
		if run.Name != "promptfoo" || r.Candidate != "small" || r.CaseID != "test-0" || extValue(r.Score) != 0.5 || extOutputText(r) != "hi" || r.CostUSD != 0.1 {
			t.Errorf("run %+v", run)
		}
	})
	t.Run("a provider given as a string", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "promptfoo", []byte(`{"results": {"version": 2, "results": [
			{"promptIdx": 0, "testIdx": 2, "provider": "openai:small", "response": {"output": "x", "cost": 0.25}, "score": 1}]}}`)))
		if r := run.Results[0]; r.Candidate != "openai:small" || r.CaseID != "test-2" || r.CostUSD != 0.25 {
			t.Errorf("result %+v", r)
		}
	})
	t.Run("two prompts give a candidate each", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "promptfoo", []byte(`{"results": {"results": [
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "p"}, "response": {"output": "a"}, "score": 1},
			{"promptIdx": 1, "testIdx": 0, "provider": {"id": "p"}, "response": {"output": "b"}, "score": 0}]}}`)))
		if strings.Join(run.Candidates, ",") != "p#0,p#1" || run.Results[1].Candidate != "p#1" || run.Results[1].Repeat != 0 {
			t.Errorf("run %+v", run)
		}
	})
	t.Run("a grading result without components gives a grade score", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "promptfoo", []byte(`{"results": {"results": [
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "p"}, "response": {"output": "a"},
			 "gradingResult": {"pass": false, "score": 0.25, "reason": "too short"}}]}}`)))
		r := run.Results[0]
		if extValue(r.Score) != 0.25 || len(r.Scores) != 1 {
			t.Fatalf("result %+v", r)
		}
		if s := r.Scores[0]; s.Name != "grade" || s.Choice != "fail" || s.Reason != "too short" || extValue(s.Value) != 0.25 || s.Judge != "imported:promptfoo:grade" {
			t.Errorf("score %+v", s)
		}
	})
	t.Run("a non-string output becomes its JSON text", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "promptfoo", []byte(`{"results": {"results": [
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "p"}, "response": {"output": {"answer": 42}}, "score": 1}]}}`)))
		if got := extOutputText(run.Results[0]); got != `{"answer":42}` {
			t.Errorf("output %q", got)
		}
	})
	t.Run("a metric names a score and a repeated name is numbered", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "promptfoo", []byte(`{"results": {"results": [
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "p"}, "response": {"output": "a"}, "score": 1,
			 "gradingResult": {"pass": true, "score": 1, "reason": "", "componentResults": [
				{"pass": true, "score": 1, "reason": "", "assertion": {"type": "equals", "metric": "exact"}},
				{"pass": true, "score": 1, "reason": "", "assertion": {"type": "icontains"}},
				{"pass": false, "score": 0, "reason": "", "assertion": {"type": "icontains"}},
				{"pass": true, "score": 1, "reason": "", "assertion": {"type": "icontains"}}]}}]}}`)))
		var names []string
		for _, s := range run.Results[0].Scores {
			names = append(names, s.Name+"="+s.Judge)
		}
		want := "exact=imported:promptfoo:equals,icontains=imported:promptfoo:icontains,icontains#2=imported:promptfoo:icontains,icontains#3=imported:promptfoo:icontains"
		if strings.Join(names, ",") != want {
			t.Errorf("scores %v", names)
		}
	})
	t.Run("an error set without output is an error", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "promptfoo", []byte(`{"results": {"results": [
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "p"}, "error": "boom", "score": 0, "failureReason": 1}]}}`)))
		if r := run.Results[0]; r.Status != core.ResultError || r.ErrorKind != "imported_error" || r.Score != nil {
			t.Errorf("result %+v", r)
		}
	})
}

func TestPromptfooRepeats(t *testing.T) {
	t.Run("the same test twice is numbered in file order", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "promptfoo", []byte(`{"results": {"results": [
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "p"}, "response": {"output": "a"}, "score": 1},
			{"promptIdx": 0, "testIdx": 1, "provider": {"id": "p"}, "response": {"output": "b"}, "score": 1},
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "p"}, "response": {"output": "c"}, "score": 0}]}}`)))
		if got := extResult(t, run, "test-0", "p", 1); extOutputText(got) != "c" {
			t.Errorf("repeat 1: %+v", got)
		}
		if got := extResult(t, run, "test-1", "p", 0); extOutputText(got) != "b" {
			t.Errorf("test-1: %+v", got)
		}
		if len(run.Cases) != 2 {
			t.Errorf("cases %+v", run.Cases)
		}
	})
	// promptfoo eval --repeat gives every repeat its own testIdx and marks the repeats of one test with
	// the same repeatGroupId. Here the first test runs twice and the second once (its own repeat: 1).
	t.Run("the rows of promptfoo's --repeat", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "promptfoo", []byte(`{"results": {"results": [
			{"promptIdx": 0, "testIdx": 2, "provider": {"id": "p"}, "response": {"output": "t1"}, "score": 1, "repeatIndex": 0},
			{"promptIdx": 0, "testIdx": 1, "provider": {"id": "p"}, "response": {"output": "t0r1"}, "score": 1,
			 "repeatIndex": 1, "repeatGroupId": "test-0-vars-0"},
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "p"}, "response": {"output": "t0r0"}, "score": 1,
			 "repeatIndex": 0, "repeatGroupId": "test-0-vars-0"},
			{"promptIdx": 0, "testIdx": 0, "provider": {"id": "q"}, "response": {"output": "q0"}, "score": 1,
			 "repeatIndex": 0, "repeatGroupId": "test-0-vars-0"}]}}`)))
		for _, want := range []struct {
			caseID, candidate string
			repeat            int
			output            string
		}{{"test-0", "p", 0, "t0r0"}, {"test-0", "p", 1, "t0r1"}, {"test-0", "q", 0, "q0"}, {"test-1", "p", 0, "t1"}} {
			if got := extResult(t, run, want.caseID, want.candidate, want.repeat); extOutputText(got) != want.output {
				t.Errorf("%+v: got %+v", want, got)
			}
		}
		if len(run.Cases) != 2 || len(run.Results) != 4 {
			t.Errorf("cases %+v", run.Cases)
		}
	})
}

func TestPromptfooErrors(t *testing.T) {
	for _, tc := range []struct{ file, want string }{
		{`[]`, "not a promptfoo results file"},
		{`not json at all`, "not a promptfoo results file"},
		{`{"results": 3}`, "results: not a list or an object"},
		{`{"evalId": "secret-name"}`, "results: missing"},
		{`{"results": {"results": "secret text"}}`, "results.results: not a list"},
		{`{"results": ["secret text"]}`, "result 0: not a promptfoo result"},
		{`{"results": [{"testIdx": 0, "provider": {"id": "p"}, "response": "secret text"}]}`, "result 0: response: wrong type"},
		{`{"results": [{"testIdx": 0, "provider": {"id": "p"}, "latencyMs": "secret text"}]}`, "result 0: latencyMs: wrong type"},
		{`{"results": [{"provider": {"id": "p"}}]}`, "result 0: testIdx: missing"},
		{`{"results": [{"testIdx": -77, "provider": {"id": "p"}}]}`, "result 0: testIdx: out of range"},
		{`{"results": [{"testIdx": 0, "provider": {"id": "p"}, "latencyMs": 1e300}]}`, "result 0: latencyMs: out of range"},
		{`{"results": [{"testIdx": 0, "provider": {"id": "p"}, "latencyMs": -77}]}`, "result 0: latencyMs: out of range"},
		{`{"results": [{"testIdx": 0, "provider": 77}]}`, "result 0: provider: missing"},
	} {
		im, _ := Get("promptfoo")
		_, err := im.Read(context.Background(), Input{File: []byte(tc.file)})
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: got %v, want %q", tc.file, err, tc.want)
			continue
		}
		for _, value := range []string{"secret", "77", "json at"} {
			if strings.Contains(err.Error(), value) {
				t.Errorf("%s: the error %q holds a value of the file", tc.file, err)
			}
		}
	}
	im, _ := Get("promptfoo")
	if _, err := im.Read(context.Background(), Input{File: []byte(`{"results": []}`), Map: []byte("x: y")}); err == nil {
		t.Error("a map was taken")
	}
}
