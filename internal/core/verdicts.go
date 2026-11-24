// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// The evaluation route (task 03) hands each successful call's verdicts to a VerdictSink, and the sink writes
// them to the tables call_verdicts and verdict_daily (task 06). A verdict row holds ids and values, never item
// text or reasons, and a sensitive call writes no verdicts.

// VerdictSink takes the verdicts of a call that succeeded. Add never blocks and never fails the call.
type VerdictSink interface {
	Add(b VerdictBatch)
	Close(ctx context.Context) error
}

// VerdictBatch is one call's verdicts, as the evaluation handler hands them over.
type VerdictBatch struct {
	CallID, Project, Operation, Vendor, VendorModel string
	At                                              time.Time
	Source                                          string // "vendor", or "stated" for the bridge
	Rows                                            []VerdictRow
}

// VerdictRow is one row of call_verdicts. The writer fills the call's fields and ExpiresAt.
type VerdictRow struct {
	CallID      string    `json:"call_id"`
	Project     string    `json:"project"`
	Operation   string    `json:"operation"`
	Vendor      string    `json:"vendor"`
	VendorModel string    `json:"vendor_model"`
	ItemID      string    `json:"item_id"`
	QuestionID  string    `json:"question_id"`
	Kind        string    `json:"kind"`                 // boolean, choice or score
	ValueText   string    `json:"value_text,omitempty"` // a choice or a level
	ValueNum    *float64  `json:"value_num,omitempty"`  // a boolean as 0 or 1, or a score
	Probability *float64  `json:"probability,omitempty"`
	Confidence  *float64  `json:"confidence,omitempty"`
	Abstained   bool      `json:"abstained"`
	Source      string    `json:"probability_source"` // vendor or stated
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// VerdictDaily is one verdict_daily row.
type VerdictDaily struct {
	Project, Operation, QuestionID, Kind, Vendor, VendorModel string
	Day                                                       time.Time // midnight UTC
	Choice                                                    string    // the chosen option of a choice answer; "" otherwise
	N                                                         int64
	Abstained                                                 int64
	SumNum                                                    float64
	SumNumSq                                                  float64
}

// VerdictFilter picks verdict_daily rows. Question "" means every question.
type VerdictFilter struct {
	Project, Operation, Question string
	FirstDay, LastDay            time.Time
}

// VerdictStore is the verdict tables. It is embedded in core.Store (task 02).
type VerdictStore interface {
	// InsertVerdicts writes the rows and adds them to verdict_daily, in one transaction.
	InsertVerdicts(ctx context.Context, rows []VerdictRow) error
	ListVerdicts(ctx context.Context, project, callID string) ([]VerdictRow, error)
	// SweepVerdicts deletes the rows whose ExpiresAt is before now and the rollup rows older than 400 days.
	SweepVerdicts(ctx context.Context, now time.Time) (int64, error)
	ListVerdictDaily(ctx context.Context, f VerdictFilter) ([]VerdictDaily, error)
}
