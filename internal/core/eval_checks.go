// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// RunCheckReader sums a run's scores by check. It is embedded in EvalStore, so every Store has it.
type RunCheckReader interface {
	// RunCheckTotals answers, for each candidate, name, criterion and source of the scores on the run's results, the
	// cases with a scored value, those whose value (the mean over the case's scored repeats) is at least itemPass,
	// those with a grader error on any repeat, and the mean of the case values; ordered by candidate, name,
	// criterion and source. An id that is not a UUID answers none.
	RunCheckTotals(ctx context.Context, project, runID string, itemPass float64) ([]RunCheckTotal, error)
}

// RunCheckTotal is one check's numbers on one candidate of a run, as the store sums them.
type RunCheckTotal struct {
	Candidate string
	Name      string
	Criterion string
	Source    string
	Cases     int
	Passed    int
	Errors    int
	Mean      *float64
}

// RunCheckResults is a run's results by check: the answer of GET /admin/v1/eval/runs/{id}/checks.
type RunCheckResults struct {
	Run      string        `json:"run"`
	ItemPass float64       `json:"item_pass"`
	Checks   []RunCheckRow `json:"checks"`
}

// RunCheckRow is one check - a scorer, one criterion of a judge, people's labels or an app's scores - with one
// side per candidate in the run's order.
type RunCheckRow struct {
	Name      string         `json:"name"`
	Criterion string         `json:"criterion,omitempty"`
	Kind      string         `json:"kind"` // CheckKindCode, CheckKindJudge, CheckKindPeople, CheckKindFeedback or CheckKindImported
	Sides     []RunCheckSide `json:"sides"`
}

// RunCheckSide is one candidate's numbers on one check.
type RunCheckSide struct {
	Candidate string   `json:"candidate"`
	Cases     int      `json:"cases"`  // cases with a scored value
	Passed    int      `json:"passed"` // cases whose value, the mean over their scored repeats, is at least item_pass
	Errors    int      `json:"errors"` // cases with a grader error on any repeat
	Mean      *float64 `json:"mean"`   // the mean of the case values; nil when no case scored
}
