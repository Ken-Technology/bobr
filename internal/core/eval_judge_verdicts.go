// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// JudgeVerdictReader reads a judge's newest verdicts.
type JudgeVerdictReader interface {
	// RecentJudgeScores answers the scores judge gave at version in project (source judge), newest first:
	// created_at, then id, both descending. It answers at most limit (1 or more), each with its result's candidate,
	// case, split and opened output when it is on a result. cursor is the id of the last score of the page before, ""
	// for the first page; one that is not a UUID wraps ErrInvalid. The next cursor is "" on the last page. Each row
	// carries its result's output expiry, so a reader can drop an expired answer and reason before the expire loop.
	RecentJudgeScores(ctx context.Context, k EvalKeys, project, judge string, version int64, cursor string, limit int) ([]JudgeScoreRow, string, error)
}

// JudgeScoreRow is one judge score with what its result says about the answer it judged.
type JudgeScoreRow struct {
	Score     Score
	Candidate string // "" for a score on no result (a call, trace or session)
	CaseID    string
	Split     string
	Output    *Response // the judged answer; nil on no result or once the expire loop deleted it
	// OutputExpiresAt is when the result's output and its judges' reasons expire; nil on no result or when they
	// never do. Until the hourly expire loop deletes them, a reader past it drops both itself.
	OutputExpiresAt *time.Time
}

// JudgeVerdicts is a page of one judge version's verdicts, newest first.
type JudgeVerdicts struct {
	Judge      string         `json:"judge"`
	Version    int64          `json:"version"` // the judge version read
	Verdicts   []JudgeVerdict `json:"verdicts"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

// JudgeVerdict is one score a judge gave.
type JudgeVerdict struct {
	At        time.Time `json:"at"`
	Version   int64     `json:"version"` // the judge version that gave it
	Run       string    `json:"run,omitempty"`
	Case      string    `json:"case,omitempty"`
	Candidate string    `json:"candidate,omitempty"`
	Call      string    `json:"call,omitempty"`
	Criterion string    `json:"criterion,omitempty"`
	Choice    string    `json:"choice,omitempty"`
	Value     *float64  `json:"value,omitempty"`
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	Answer    string    `json:"answer,omitempty"` // the first line of the answer it judged
	HeldOut   bool      `json:"held_out,omitempty"`
}
