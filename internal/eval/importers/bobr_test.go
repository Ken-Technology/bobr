// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/importers"
)

// exportLines is an export of one run: its run line, two case lines and three result lines with scores.
// Every text in it holds "SECRET", so a test can check that no error repeats a value from the file.
func exportLines(t *testing.T) []string {
	t.Helper()
	one, half := 1.0, 0.5
	run := core.EvalRun{ID: "0193f1a0-0000-8000-8000-000000000001", Kind: core.RunKindRun, Status: core.RunDone,
		Split: core.SplitAll, Repeats: 1, Executor: core.ExecutorServer,
		Candidates: []core.Candidate{{Kind: core.CandidateVariant, Raw: "variant:default", Variant: "default"}, {Kind: core.CandidateStable, Raw: "stable"}}}
	out := func(text string) *core.Response {
		return &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: text}}}
	}
	results := []core.EvalResult{
		{ID: core.NewID(), CaseID: "c01", Candidate: "variant:default", Status: core.ResultOK, Score: &one, State: core.StateScored,
			DecidedBy: "good", CostUSD: 0.002, LatencyMS: 120, GenCallID: core.NewID(), Output: out("SECRET good"),
			Scores: []core.Score{{Name: "good", Source: core.ScoreSourceCode, State: core.StateScored, Value: &one, Reason: "SECRET why"}}},
		{ID: core.NewID(), CaseID: "c01", Candidate: "stable", Status: core.ResultReused, Score: &half, State: core.StateScored,
			ReusedFrom: core.NewID(), Output: out("SECRET reused"),
			Scores: []core.Score{{Name: "helpful", Criterion: "helpful", Source: core.ScoreSourceJudge, Judge: "judge-1", State: core.StateScored, Choice: "partly", Value: &half}}},
		{ID: core.NewID(), CaseID: "c02", Candidate: "variant:default", Status: core.ResultError, ErrorKind: "timeout"},
	}
	line := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	lines := []string{line(map[string]any{"type": "run", "run": run})}
	for _, id := range []string{"c01", "c02"} {
		c := core.Case{ID: id, Input: core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "SECRET question"}}}}}}
		lines = append(lines, line(map[string]any{"type": "case", "case": c}))
	}
	for _, r := range results {
		lines = append(lines, line(map[string]any{"type": "result", "result": r}))
	}
	return lines
}

func readBobr(t *testing.T, file string) (*importers.Batch, error) {
	t.Helper()
	im, ok := importers.Get("bobr")
	if !ok {
		t.Fatal("format bobr is not registered")
	}
	return im.Read(context.Background(), importers.Input{File: []byte(file)})
}

// checkExportRun checks the one Run read from exportLines.
func checkExportRun(t *testing.T, b *importers.Batch) {
	t.Helper()
	if len(b.Runs) != 1 || len(b.Labels) != 0 {
		t.Fatalf("read %d runs and %d labels, want 1 run", len(b.Runs), len(b.Labels))
	}
	r := b.Runs[0]
	if r.Name != "0193f1a0-0000-8000-8000-000000000001" || strings.Join(r.Candidates, ",") != "variant:default,stable" {
		t.Fatalf("run %q with candidates %v", r.Name, r.Candidates)
	}
	if len(r.Cases) != 2 || r.Cases[1].ID != "c02" {
		t.Fatalf("cases %+v, want c01 and c02", r.Cases)
	}
	if len(r.Results) != 3 {
		t.Fatalf("%d results, want 3", len(r.Results))
	}
	first, second, third := r.Results[0], r.Results[1], r.Results[2]
	if first.CaseID != "c01" || first.Candidate != "variant:default" || first.Status != core.ResultOK || *first.Score != 1 ||
		first.State != core.StateScored || first.DecidedBy != "good" || first.CostUSD != 0.002 || first.LatencyMS != 120 ||
		first.Output == nil || first.Output.Content[0].Text != "SECRET good" {
		t.Fatalf("first result %+v", first)
	}
	if first.ID != "" || first.GenCallID != "" || second.ReusedFrom != "" || second.Status != core.ResultReused {
		t.Fatalf("results keep ids of the other instance: %+v, %+v", first, second)
	}
	if third.Status != core.ResultError || third.ErrorKind != "timeout" || third.Score != nil {
		t.Fatalf("third result %+v", third)
	}
	if len(first.Scores) != 1 || first.Scores[0].Judge != "imported:bobr:good" || first.Scores[0].Source != core.ScoreSourceImported ||
		*first.Scores[0].Value != 1 || first.Scores[0].Reason != "SECRET why" {
		t.Fatalf("first result's scores %+v", first.Scores)
	}
	if sc := second.Scores[0]; sc.Judge != "imported:bobr:judge-1" || sc.Choice != "partly" || sc.Criterion != "helpful" || *sc.Value != 0.5 {
		t.Fatalf("second result's score %+v", sc)
	}
}

func TestBobrReadsExport(t *testing.T) {
	b, err := readBobr(t, strings.Join(exportLines(t), "\n")+"\n")
	if err != nil {
		t.Fatal(err)
	}
	checkExportRun(t, b)
}

func TestBobrReadsJSONArray(t *testing.T) {
	b, err := readBobr(t, "  [\n"+strings.Join(exportLines(t), ",\n")+"\n]\n")
	if err != nil {
		t.Fatal(err)
	}
	checkExportRun(t, b)
}

func TestBobrErrors(t *testing.T) {
	lines := exportLines(t)
	for _, c := range []struct {
		name, file, want string
	}{
		{"a result before the run line", lines[3] + "\n" + lines[0], "line 1"},
		{"two run lines", strings.Join(lines[:3], "\n") + "\n" + lines[0], "line 4"},
		{"an unknown type", lines[0] + "\n" + `{"type":"SECRET","case":{}}`, "line 2"},
		{"a broken line", lines[0] + "\n" + lines[1] + "\n{SECRET", "line 3"},
		{"a field of the wrong type", lines[0] + "\n" + `{"type":"result","result":{"case_id":"c01","repeat":"SECRET"}}`, "line 2: field result.repeat"},
		{"a map key in a field path", lines[0] + "\n" + `{"type":"case","case":{"id":"c01","input":{"variables":{"secretword":5}}}}`,
			"line 2: field case.input.variables has the wrong type"},
		{"a result with no case id", lines[0] + "\n" + `{"type":"result","result":{"candidate":"stable"}}`, "line 2: field result.case_id"},
		{"an array element that is not an object", "[" + lines[0] + `,"SECRET"]`, "line 2"},
		{"no run line", "", "no run line"},
	} {
		_, err := readBobr(t, c.file)
		if err == nil {
			t.Fatalf("%s: read with no error", c.name)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v, want it to name %q", c.name, err, c.want)
		}
		if strings.Contains(strings.ToLower(err.Error()), "secret") {
			t.Fatalf("%s: the error %q holds a value from the file", c.name, err)
		}
	}
}
