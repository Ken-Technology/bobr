// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// The errors a batch chunk carries while escalation handles it (BatchChunk.Error).
const (
	// ChunkCanceledAhead marks a vendor batch cancelled at its cancel point, so its rows can reach a faster lane
	// before the job's deadline.
	ChunkCanceledAhead = "cancel_ahead"
	// ChunkHeld marks a running vendor batch the job's cost cap keeps from escalating.
	ChunkHeld = "budget"
)

// How long a vendor batch cancelled ahead, held and cancelled, or abandoned is polled for late answers: until its
// submit plus its window plus BatchLateGrace, at most BatchLateHorizon after its submit (the longest window plus the
// grace). A billed answer may come until then, and recording it needs the row it names.
const (
	BatchLateGrace   = 6 * time.Hour
	BatchLateHorizon = maxBatchWindowHours*time.Hour + BatchLateGrace
)

// BatchLateStore holds what escalation and late answers read and write: cancelled and abandoned vendor batches
// polled until the vendor ends them, the chunks the cost cap holds, and billed answers that came after their
// row left the vendor batch. Methods: task 11 (escalation).
type BatchLateStore interface {
	// LateChunks takes up to limit batch chunks to poll late: state abandoned, or canceling with error
	// cancel_ahead or budget; a vendor batch id set; ended_at null; next_poll_at <= now; poll lease lapsed;
	// submitted after oldest (the caller checks each chunk's own window). It sets poll_lease_until = now + 5
	// minutes on the chunks it answers, in the same statement.
	LateChunks(ctx context.Context, now, oldest time.Time, limit int) ([]BatchChunk, error)
	// LateHoldChunk sets error = 'budget' on a running chunk whose error is empty; false when it was not one.
	LateHoldChunk(ctx context.Context, chunkID string) (bool, error)
	// LateRows answers the job's rows with the given seqs, in seq order, without Request and Result.
	LateRows(ctx context.Context, jobID string, seqs []int64) ([]BatchRow, error)
	// LateChunkRows answers the job's rows still running in the chunk, in seq order, without Request and Result.
	LateChunkRows(ctx context.Context, jobID, chunkID string) ([]BatchRow, error)
	// LateAddAttempts appends each attempt to its row's attempt_log with no state move and no change to
	// attempts, unless the row already holds an ok attempt of that number on that lane (so a repeated read
	// appends nothing), and adds its cost to the row's cost_usd. In the same transaction it adds what it
	// appended to the job's totals: cost_usd and superseded_usd, and by_lane.<lane>'s attempts, cost_usd and
	// superseded_usd. It answers the seqs appended, in seq order, and their cost.
	LateAddAttempts(ctx context.Context, jobID string, late []LateAttempt) ([]int64, float64, error)
}

// LateAttempt is one billed answer a vendor batch gave after its row left it: the attempt appended to the row.
type LateAttempt struct {
	Seq     int64
	Attempt BatchAttempt
}
