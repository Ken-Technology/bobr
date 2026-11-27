// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// BatchRecoveryStore holds what recovery after a crash reads and moves: vendor batches submitted but not marked
// running, sync and flex rows a dead process left running, and abandoned chunks polled again. Every move is a
// compare-and-set. Methods: task 18 (recovery).
type BatchRecoveryStore interface {
	// StaleSubmitting lists the job's chunks in state submitting whose submit began before before: its
	// submitted_at when set, else its created_at. Oldest first.
	StaleSubmitting(ctx context.Context, jobID string, before time.Time) ([]BatchChunk, error)
	// AdoptChunk moves a submitting chunk to running with ref's id and files, submitted_at kept or set to now,
	// and next_poll_at now (compare-and-set on submitting). false when it was no longer submitting, or when
	// another chunk, of any job or project, holds ref's id: Anthropic's Find matches by request count alone, so it
	// can answer another chunk's batch, and adopting it would join that chunk's answers to these rows.
	AdoptChunk(ctx context.Context, chunkID string, ref VendorBatchRef, now time.Time) (bool, error)
	// ResetChunk moves a submitting chunk back to planned (compare-and-set). Its rows stay in it. Its
	// created_at becomes now, so a later lookup's 5 minutes count from the submit that follows.
	ResetChunk(ctx context.Context, chunkID string) (bool, error)
	// RequeueStaleRows moves the job's sync and flex rows left running since before to queued, with no chunk
	// and attempts = GREATEST(attempts, the highest calls.attempt of the project for call_id = the row id),
	// in one UPDATE ... WHERE state = 'running' ... RETURNING. answered counts those with an ok ledger row.
	// A row whose attempts reach BatchMaxAttempts fails with kind timeout instead, and is not counted. A sync or
	// flex chunk left running with none of its rows running any more is ended in the same transaction, when
	// this pass moved its rows or it was sent before before.
	RequeueStaleRows(ctx context.Context, project, jobID string, before time.Time) (requeued, answered int, err error)
	// RepollChunk moves an abandoned or canceling chunk of project that has a vendor batch id to canceling,
	// next_poll_at now, poll_lease_until and ended_at cleared, and its job's next_tick_at to now when the job
	// is running or canceling, in one transaction (compare-and-set on the chunk's state). ErrNotFound for no
	// such chunk, ErrConflict (naming the state) for another state. dryRun makes the checks and writes
	// nothing. It returns the chunk as it is after.
	RepollChunk(ctx context.Context, project, chunkID string, now time.Time, dryRun bool) (BatchChunk, error)
}
