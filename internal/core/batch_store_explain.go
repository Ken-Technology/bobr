// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// BatchExplainStore finds one row of a job for explain (task 23).
type BatchExplainStore interface {
	// BatchRowRef answers the row's id (its call id) and state for the job's custom_id. A row
	// that is not stored answers an error wrapping ErrNotFound; expired says the job's results
	// have expired (results_expire_at is at or before now), so its rows were deleted.
	BatchRowRef(ctx context.Context, project, jobID, customID string) (rowID, state string, expired bool, err error)
}
