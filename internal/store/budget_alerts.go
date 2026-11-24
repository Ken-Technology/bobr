// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Alerts: the budget store methods task 05 of the budgets workstream builds. Each answers ErrNotBuilt until
// then.

func (s *PG) ClaimAlert(ctx context.Context, a core.BudgetAlert) (id int64, claimed bool, err error) {
	return 0, false, ErrNotBuilt
}

func (s *PG) MarkAlertDelivered(ctx context.Context, id int64, deliveredAt *time.Time, deliveryError string) error {
	return ErrNotBuilt
}

func (s *PG) ListBudgetAlerts(ctx context.Context, f core.BudgetAlertFilter) ([]core.BudgetAlert, error) {
	return nil, ErrNotBuilt
}
