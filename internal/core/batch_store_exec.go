// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// BatchExecStore holds what the sync and flex executor reads and moves: one row of a chunk at a time, by
// compare-and-set on its state and its chunk. Methods: task 12 (the executor).
type BatchExecStore interface {
	// ExecRowRunning reports whether row seq of a job is running in chunk chunkID while the job runs: false for a
	// row answered meanwhile, and for every row of a job being canceled, so nothing more is sent. When it is, the
	// row's updated_at is stamped, so BatchRecoveryStore.RequeueStaleRows never takes a row whose call is starting.
	ExecRowRunning(ctx context.Context, jobID string, seq int64, chunkID string) (bool, error)
	// ExecMoveRow applies moves to row seq of a job, in order, in one transaction, while the row is running in
	// chunk chunkID; it answers false, and moves nothing, when it is not. Each move is applied as AppendAttempts
	// applies one (its Seq is set to seq), so a call's attempts are appended in the same write as the row's state
	// move, and the job's counts and totals change with them.
	ExecMoveRow(ctx context.Context, jobID, chunkID string, seq int64, moves []RowMove) (bool, error)
}
