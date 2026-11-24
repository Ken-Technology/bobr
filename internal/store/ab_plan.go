// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's planner baseline. The method answers ErrNotBuilt until task 12 merges.
// Task 12 replaces each body; keep the exported signatures.

// PlanBaseline answers the baseline sums and the days with data (task 12).
func (s *PG) PlanBaseline(ctx context.Context, project string, in core.ABPlanInput, m core.MetricPair) (core.MetricSums, int, error) {
	return core.MetricSums{}, 0, ErrNotBuilt
}
