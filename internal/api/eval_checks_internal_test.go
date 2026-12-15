// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestRunCheckRows lays totals out: the suite's checks in suite order (a judge's criteria in rubric order, listed
// even with no score), then the rest by name, criterion and source; one side per candidate in run order.
func TestRunCheckRows(t *testing.T) {
	ptr := func(v float64) *float64 { return &v }
	run := &core.EvalRun{ID: "11111111-1111-4111-8111-111111111111",
		Specs: core.RunSpecs{
			Suite: &core.SuiteSpec{Scorers: []core.ScorerSpec{
				{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"},
				{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"},
			}},
			Judges: map[string]core.RunJudge{"helpful": {Version: 2, Rubric: core.RubricSpec{Criteria: []core.Criterion{
				{Name: "answers"}, {Name: "tone"}}}}},
		},
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}, {Kind: core.CandidateVariant, Raw: "variant:concise"}},
	}
	totals := []core.RunCheckTotal{
		{Candidate: "stable", Name: "good", Source: core.ScoreSourceCode, Cases: 3, Passed: 3, Mean: ptr(1)},
		{Candidate: "stable", Name: "helpful", Criterion: "answers", Source: core.ScoreSourceHuman, Cases: 2, Passed: 1, Mean: ptr(0.5)},
		{Candidate: "stable", Name: "helpful", Criterion: "answers", Source: core.ScoreSourceJudge, Cases: 3, Passed: 2, Errors: 1, Mean: ptr(0.667)},
		{Candidate: "variant:concise", Name: "good", Source: core.ScoreSourceCode, Cases: 3, Passed: 2, Mean: ptr(0.667)},
		{Candidate: "variant:concise", Name: "thumbs", Source: core.ScoreSourceFeedback, Cases: 1, Passed: 1, Mean: ptr(1)},
		{Candidate: "recorded", Name: "good", Source: core.ScoreSourceCode, Cases: 1, Passed: 1, Mean: ptr(1)},
	}
	got := runCheckRows(run, 0.5, totals)
	want := `{"run":"11111111-1111-4111-8111-111111111111","item_pass":0.5,"checks":[` +
		`{"name":"good","kind":"code","sides":[{"candidate":"stable","cases":3,"passed":3,"errors":0,"mean":1},{"candidate":"variant:concise","cases":3,"passed":2,"errors":0,"mean":0.667}]},` +
		`{"name":"helpful","criterion":"answers","kind":"judge","sides":[{"candidate":"stable","cases":3,"passed":2,"errors":1,"mean":0.667},{"candidate":"variant:concise","cases":0,"passed":0,"errors":0,"mean":null}]},` +
		`{"name":"helpful","criterion":"tone","kind":"judge","sides":[{"candidate":"stable","cases":0,"passed":0,"errors":0,"mean":null},{"candidate":"variant:concise","cases":0,"passed":0,"errors":0,"mean":null}]},` +
		`{"name":"helpful","criterion":"answers","kind":"people","sides":[{"candidate":"stable","cases":2,"passed":1,"errors":0,"mean":0.5},{"candidate":"variant:concise","cases":0,"passed":0,"errors":0,"mean":null}]},` +
		`{"name":"thumbs","kind":"feedback","sides":[{"candidate":"stable","cases":0,"passed":0,"errors":0,"mean":null},{"candidate":"variant:concise","cases":1,"passed":1,"errors":0,"mean":1}]}]}`
	if b, _ := json.Marshal(got); string(b) != want {
		t.Errorf("runCheckRows =\n%s\nwant\n%s", b, want)
	}

	// A run with no suite (an import) lists what its results carry, sorted.
	run.Specs = core.RunSpecs{}
	got = runCheckRows(run, 0.5, totals)
	var names []string
	for _, c := range got.Checks {
		names = append(names, c.Name+"/"+c.Criterion+"/"+c.Kind)
	}
	if b, _ := json.Marshal(names); string(b) != `["good//code","helpful/answers/people","helpful/answers/judge","thumbs//feedback"]` {
		t.Errorf("no suite: %s", b)
	}
}
