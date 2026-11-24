// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Recounts, explain and preview: the budget store methods task 07 of the budgets workstream builds. Each
// answers ErrNotBuilt until then.

func (s *PG) BudgetDefs(ctx context.Context, project string) ([]core.BudgetDef, error) {
	return nil, ErrNotBuilt
}

func (s *PG) Recount(ctx context.Context, project, name string, spec core.BudgetSpec, now time.Time) error {
	return ErrNotBuilt
}

func (s *PG) LedgerSum(ctx context.Context, project string, spec core.BudgetSpec, windowStart time.Time) (buckets map[string]float64, sql string, err error) {
	return nil, "", ErrNotBuilt
}

func (s *PG) PreviewBudget(ctx context.Context, project string, spec core.BudgetSpec, now time.Time) (core.BudgetPreview, error) {
	return core.BudgetPreview{}, ErrNotBuilt
}

func (s *PG) UntrustedSpend(ctx context.Context, project string, spec core.BudgetSpec, now time.Time) (float64, error) {
	return 0, ErrNotBuilt
}
