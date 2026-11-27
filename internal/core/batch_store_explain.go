// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// BatchExplainStore reads what explain needs of a job: its oldest events and chunks, at most a limit of each, and
// one row by its custom_id (task 23).
type BatchExplainStore interface {
	// FirstBatchEvents answers the job's oldest events in id order, at most limit (every one when limit is 0);
	// a job of another project has none.
	FirstBatchEvents(ctx context.Context, project, jobID string, limit int) ([]BatchEvent, error)
	// FirstChunks answers the job's oldest chunks in the order ListChunks gives, at most limit (every one when
	// limit is 0); a job of another project has none.
	FirstChunks(ctx context.Context, project, jobID string, limit int) ([]BatchChunk, error)
	// BatchRowRef answers the row's id (its call id) and state for the job's custom_id. A row
	// that is not stored answers an error wrapping ErrNotFound; expired says the job's results
	// have expired (results_expire_at is at or before now), so its rows were deleted.
	BatchRowRef(ctx context.Context, project, jobID, customID string) (rowID, state string, expired bool, err error)
}
