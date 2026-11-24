// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Forecasts: the budget store method task 06 of the budgets workstream builds. It answers ErrNotBuilt until
// then.

func (s *PG) BudgetForecast(ctx context.Context, project string, budgets map[string]core.BudgetSpec, now time.Time) (map[string][]core.BudgetForecast, error) {
	return nil, ErrNotBuilt
}
