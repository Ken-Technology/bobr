// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// The ingest funnel's counts. Observability task 08 fills them.

// AddIngestStats adds counts to the project's funnel for the UTC day of day.
func (s *PG) AddIngestStats(ctx context.Context, project string, day time.Time, counts map[string]int64) error {
	return ErrNotBuilt
}

// IngestStats returns the project's funnel for the UTC day of day.
func (s *PG) IngestStats(ctx context.Context, project string, day time.Time) (map[string]int64, error) {
	return nil, ErrNotBuilt
}
