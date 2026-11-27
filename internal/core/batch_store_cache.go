// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// BatchCacheStore holds what the plan's cache estimate reads: a sample of a job's request text. Methods:
// task 31 (cache reads per lane).
type BatchCacheStore interface {
	// SampleRequests answers up to limit rows of the project's job whose request is still stored, in seq
	// order, each with its JobID, Seq, ID and sealed Request set and nothing else. It stops before the row
	// that would take the rows' bytes (BatchRow.Bytes) together past maxBytes. A job of another project, or
	// none, answers no rows.
	SampleRequests(ctx context.Context, project, jobID string, limit int, maxBytes int64) ([]BatchRow, error)
}
