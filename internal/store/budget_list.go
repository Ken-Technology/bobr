// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Reads: the budget store methods task 08 of the budgets workstream builds. Each answers ErrNotBuilt until
// then.

func (s *PG) ListBudgets(ctx context.Context, project string, now time.Time) ([]core.BudgetStatus, error) {
	return nil, ErrNotBuilt
}

func (s *PG) BudgetBuckets(ctx context.Context, f core.BudgetBucketFilter) (buckets []core.BudgetBucket, nextCursor string, err error) {
	return nil, "", ErrNotBuilt
}
