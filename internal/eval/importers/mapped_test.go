// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/importers"
)

func readMapped(t *testing.T, file, mapping string) (*importers.Batch, error) {
	t.Helper()
	im, ok := importers.Get("json")
	if !ok {
		t.Fatal("format json is not registered")
	}
	var m []byte
	if mapping != "" {
		m = []byte(mapping)
	}
	return im.Read(context.Background(), importers.Input{File: []byte(file), Map: m})
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMappedKitExample(t *testing.T) {
	b, err := readMapped(t, readFile(t, "../../../examples/evals/kit-results.json"), readFile(t, "../../../examples/evals/kit-map.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Runs) != 1 || len(b.Labels) != 0 {
		t.Fatalf("read %d runs and %d labels, want 1 run", len(b.Runs), len(b.Labels))
	}
	r := b.Runs[0]
	if r.Name != "reply-check" || len(r.Candidates) != 1 || r.Candidates[0] != "small-1" || len(r.Cases) != 8 {
		t.Fatalf("run %q, candidates %v, %d cases", r.Name, r.Candidates, len(r.Cases))
	}
	if len(r.Results) != 8 {
		t.Fatalf("%d results, want 8", len(r.Results))
	}
	ones := 0
	for i, res := range r.Results {
		if res.CaseID != r.Cases[i].ID || res.Candidate != "small-1" || res.Status != core.ResultOK || res.State != core.StateScored ||
			res.Score == nil || res.CostUSD <= 0 || res.LatencyMS <= 0 || res.Output == nil {
			t.Fatalf("result %d: %+v", i, res)
		}
		if *res.Score == 1 {
			ones++
			if res.Output.Content[0].Text != "GOOD reply" {
				t.Fatalf("result %d passes with output %+v", i, res.Output)
			}
		}
		if len(res.Scores) != 2 || res.Scores[0].Name != "score" || res.Scores[1].Name != "passed" ||
			res.Scores[0].Judge != "imported:json:score" || res.Scores[1].Judge != "imported:json:passed" ||
			*res.Scores[0].Value != *res.Score || *res.Scores[1].Value != *res.Score || res.Scores[0].Source != core.ScoreSourceImported {
			t.Fatalf("result %d's scores %+v", i, res.Scores)
		}
	}
	if ones != 6 || r.Results[0].CaseID != "k01" || r.Results[7].CaseID != "k08" {
		t.Fatalf("%d results with score 1, want 6", ones)
	}
}

func TestMappedPaths(t *testing.T) {
	// a.0.b reads into an array; a number case id becomes its text; a non-string output becomes its JSON
	// text; the item's score is the mean of its scores when the mapping names no score path.
	file := `{"a": [{"b": [{"id": 7, "out": {"x": 1}, "s": 1, "p": false, "who": "m-1", "n": 2}]}]}`
	mapping := `
items: a.0.b
case_id: id
candidate: who
output: out
repeat: n
scores:
  - {name: s, value: s}
  - {name: p, pass: p}
`
	b, err := readMapped(t, file, mapping)
	if err != nil {
		t.Fatal(err)
	}
	r := b.Runs[0]
	res := r.Results[0]
	if r.Name != "json" || r.Candidates[0] != "m-1" || res.CaseID != "7" || res.Repeat != 2 || res.Output.Content[0].Text != `{"x":1}` ||
		res.Score == nil || *res.Score != 0.5 || res.State != core.StateScored {
		t.Fatalf("run %q %v, result %+v", r.Name, r.Candidates, res)
	}

	// items: "" reads a list at the root; an item whose scores do not convert is unscored; candidate_value
	// is absent, so the candidate is "imported".
	b, err = readMapped(t, `[{"id": "x1", "out": "hi", "s": "n/a"}, {"id": "x2", "out": "yo", "s": 0.25, "grade": {"g": 0.75}}]`, `
items: ""
case_id: id
output: out
score: grade.g
scores: [{name: s, value: s}]
`)
	if err != nil {
		t.Fatal(err)
	}
	r = b.Runs[0]
	if len(r.Results) != 2 || r.Candidates[0] != "imported" {
		t.Fatalf("run %+v", r)
	}
	if x1 := r.Results[0]; x1.State != core.StateUnscored || x1.Score != nil || len(x1.Scores) != 0 || x1.Output.Content[0].Text != "hi" {
		t.Fatalf("x1 %+v", x1)
	}
	if x2 := r.Results[1]; x2.State != core.StateScored || *x2.Score != 0.75 || len(x2.Scores) != 1 || *x2.Scores[0].Value != 0.25 {
		t.Fatalf("x2 %+v", x2)
	}
}

func TestMappedErrors(t *testing.T) {
	const items = `{"items": [{"id": "k01", "out": "SECRET"}, {"out": "SECRET"}]}`
	for _, c := range []struct {
		name, file, mapping, want string
	}{
		{"a missing case_id path", items, "items: items\ncase_id: id\noutput: out\n", "item 1: case_id path id"},
		{"a missing items path", items, "items: rows\ncase_id: id\noutput: out\n", "items path rows"},
		{"an unknown key", items, "items: items\ncase_id: id\noutput: out\nscore_path: s\n", "the mapping"},
		{"a score with value and pass", items, "case_id: id\noutput: out\nscores: [{name: s, value: a, pass: b}]\n", "exactly one of value and pass"},
		{"candidate and candidate_value", items, "case_id: id\noutput: out\ncandidate: m\ncandidate_value: small-1\n", "candidate"},
		{"no case_id in the mapping", items, "items: items\noutput: out\n", "case_id"},
		{"no mapping", items, "", "mapping"},
		{"a file that is not JSON", "SECRET", "case_id: id\noutput: out\n", "not JSON"},
	} {
		_, err := readMapped(t, c.file, c.mapping)
		if err == nil {
			t.Fatalf("%s: read with no error", c.name)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v, want it to hold %q", c.name, err, c.want)
		}
		if strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("%s: the error %q holds a value from the file", c.name, err)
		}
	}
}
