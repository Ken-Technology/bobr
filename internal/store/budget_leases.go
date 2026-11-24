// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Leases for hard budgets: the budget store methods task 03 of the budgets workstream builds. Each answers
// ErrNotBuilt until then.

func (s *PG) Lease(ctx context.Context, req core.LeaseRequest) (core.LeaseGrant, error) {
	return core.LeaseGrant{}, ErrNotBuilt
}

func (s *PG) DropLeases(ctx context.Context, node string) error {
	return ErrNotBuilt
}

func (s *PG) BudgetBounds(ctx context.Context, project, name string, spec core.BudgetSpec, now time.Time) (core.BudgetBounds, error) {
	return core.BudgetBounds{}, ErrNotBuilt
}
