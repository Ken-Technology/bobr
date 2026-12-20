// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// The cases GET /admin/v1/eval/runs/{id}/cases lists.
const (
	RunCasesAll     = "all"
	RunCasesChanged = "changed" // a candidate's pass or fail differs from the baseline's
	RunCasesFailed  = "failed"  // a candidate failed the case
	RunCasesErrors  = "errors"  // a candidate's generation failed or a check was a grader error
)

// RunCaseCounts counts the run's cases a caller sees, whatever the page shows. Hidden counts the held-out
// cases a caller that may not see held-out detail does not see; they are in no other count.
type RunCaseCounts struct {
	All     int `json:"all"`
	Changed int `json:"changed"`
	Failed  int `json:"failed"`
	Errors  int `json:"errors"`
	Hidden  int `json:"hidden"`
}

// JudgeReason is why a judge scored an answer as it did, labelled with the judge and its choice.
type JudgeReason struct {
	Judge     string `json:"judge"`
	Criterion string `json:"criterion,omitempty"`
	Choice    string `json:"choice,omitempty"`
	Reason    string `json:"reason"`
}

// CaseAnswer is one candidate's answer to one case of a run.
type CaseAnswer struct {
	Candidate    string        `json:"candidate"`
	Result       string        `json:"result,omitempty"`        // repeat 0's result id
	Status       string        `json:"status"`                  // error when a repeat errored, else repeat 0's status
	FirstLine    string        `json:"first_line"`              // repeat 0's answer; "" when it has none or it expired
	Score        *float64      `json:"score"`                   // the mean of its scored repeats
	Passed       *bool         `json:"passed"`                  // score at least item_pass; nil when no repeat scored
	Failed       []string      `json:"failed,omitempty"`        // repeat 0's counted checks scored below item_pass: name, or name/criterion
	GraderErrors []string      `json:"grader_errors,omitempty"` // repeat 0's counted checks that could not grade it
	Error        string        `json:"error,omitempty"`         // repeat 0's error kind
	Reasons      []JudgeReason `json:"reasons,omitempty"`       // repeat 0's judge reasons
}

// RunCaseRow is one case of a run: its question, its expected answer and each candidate's answer.
type RunCaseRow struct {
	Case     string       `json:"case"`
	Split    string       `json:"split"`
	Input    string       `json:"input"`              // the first line of its last user message; "" with no dataset
	Expected string       `json:"expected,omitempty"` // its expected value on one line
	Changed  bool         `json:"changed"`
	Answers  []CaseAnswer `json:"answers"` // one per candidate with a result of the case, in the run's order
}

// RunCasePage is one page of a run's cases, by case id.
type RunCasePage struct {
	Measure    string        `json:"measure"` // the score pass and fail read: MeasureScore, or MeasureCodeScore while a judge does not count
	Counts     RunCaseCounts `json:"counts"`
	Cases      []RunCaseRow  `json:"cases"`
	NextCursor string        `json:"next_cursor,omitempty"`
}

// RunCaseQuery picks a page of a run's cases for RunCaseStates.
type RunCaseQuery struct {
	ItemPass float64 // a side passes a case when the mean of its scored repeats is at least this
	Measure  string  // the score read: MeasureCodeScore reads the code score, anything else the full score
	Baseline string  // the side Changed compares the others with; "" compares none
	Show     string  // RunCasesAll or "", RunCasesChanged, RunCasesFailed or RunCasesErrors
	Holdout  bool    // the caller sees held-out cases; false leaves them out and counts them in Hidden
	Cursor   string  // a NextCursor RunCaseStates answered; "" for the first page
	Limit    int     // at most this many cases; 0 means every case
}

// RunCaseSide is one candidate's repeats of one case.
type RunCaseSide struct {
	Candidate   string   `json:"candidate"`
	Score       *float64 `json:"score"`        // the mean of its scored repeats; nil when none scored
	Errored     bool     `json:"errored"`      // a repeat's generation failed
	GraderError bool     `json:"grader_error"` // a repeat's scoring was a grader error
	Status      string   `json:"status"`       // repeat 0's status
}

// RunCaseState is one case of a run as RunCaseStates reads it.
type RunCaseState struct {
	CaseID                  string
	Split                   string
	Changed, Failed, Errors bool
	Sides                   []RunCaseSide // one per candidate with a result of the case, by candidate (COLLATE "C")
}

// RunCaseStatePage is one page of RunCaseStates.
type RunCaseStatePage struct {
	Counts     RunCaseCounts
	Cases      []RunCaseState
	NextCursor string
}

// RunCaseReader reads a run's results case by case. It is embedded in EvalStore.
type RunCaseReader interface {
	// RunCaseStates answers the page of the run's cases q picks, by case id, and the counts over every case the
	// caller sees. A cursor it did not answer is ErrInvalid.
	RunCaseStates(ctx context.Context, project, runID string, q RunCaseQuery) (RunCaseStatePage, error)
	// RunCaseResults answers repeat 0's result of every candidate on caseIDs, by case id then candidate, each with
	// its output opened (nil when none is stored) and its scores, their reasons opened.
	RunCaseResults(ctx context.Context, k EvalKeys, project, runID string, caseIDs []string) ([]EvalResult, error)
}
