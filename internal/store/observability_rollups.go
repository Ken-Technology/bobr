// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// The hourly rollups, calls_hourly. Observability task 13 fills them.

// MarkRollupsDirty marks every hour of the project from since to until for recomputing.
func (s *PG) MarkRollupsDirty(ctx context.Context, project string, since, until time.Time) error {
	return ErrNotBuilt
}

// RefreshRollups recomputes up to limit dirty hours, the oldest first, and returns how many it did.
func (s *PG) RefreshRollups(ctx context.Context, limit int) (hours int, err error) {
	return 0, ErrNotBuilt
}
