// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// BatchSweepStore deletes what batch retention says is old (task 19). The sweep never moves a job, chunk or
// row to another state and never touches calls.
type BatchSweepStore interface {
	// SetBatchResultsExpiry sets results_expire_at = ended_at + days on the project's jobs that have ended
	// and have no results_expire_at yet, and returns how many it set.
	SetBatchResultsExpiry(ctx context.Context, project string, days int) (int64, error)
	// DeleteExpiredBatchRows deletes up to limit rows of jobs whose results_expire_at is at or before now,
	// and returns how many it deleted. An ended job with no results_expire_at counts as expiring 30 days
	// after it ended, the most results_days allows. In the same statement it sets bytes to 0 on the jobs it
	// deleted rows of, so the project's stored bytes (BatchUsage) drop with them.
	DeleteExpiredBatchRows(ctx context.Context, now time.Time, limit int) (int64, error)
	// DeleteOldBatchJobs deletes up to limit jobs that ended before cutoff, with their events, chunks and
	// any rows left, in one transaction, and returns how many jobs it deleted.
	DeleteOldBatchJobs(ctx context.Context, cutoff time.Time, limit int) (int64, error)
	// SweepableBatchChunks lists up to limit chunks of the project and vendor in state ended, failed or
	// abandoned whose vendor_files is not empty and whose submitted_at (created_at when never submitted)
	// is before cutoff, oldest first.
	SweepableBatchChunks(ctx context.Context, project, vendor string, cutoff time.Time, limit int) ([]BatchChunk, error)
	// ClearBatchChunkFiles empties the chunk's vendor_files when they still equal files, and reports
	// whether it did.
	ClearBatchChunkFiles(ctx context.Context, chunkID string, files []string) (bool, error)
}
