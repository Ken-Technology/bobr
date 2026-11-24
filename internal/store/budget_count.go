// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"sync/atomic"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Counting: the budget store methods task 02 of the budgets workstream builds. SetCountHook works now;
// BudgetState answers ErrNotBuilt until then. Task 02 adds its own fields to budgetCount here, so
// store.go keeps its one line.

var _ core.BudgetStore = (*PG)(nil)

// budgetCount is the count hook InsertCalls calls after each commit, and its order.
type budgetCount struct {
	hook atomic.Pointer[func([]core.CallRow)]
}

// SetCountHook sets the func InsertCalls calls after each commit with the rows it stored. A nil hook
// clears it.
func (s *PG) SetCountHook(hook func(counted []core.CallRow)) {
	if hook == nil {
		s.budgets.hook.Store(nil)
		return
	}
	s.budgets.hook.Store(&hook)
}

func (s *PG) BudgetState(ctx context.Context, project string, keys []core.BudgetKey) (counts []core.BudgetCount, seq uint64, err error) {
	return nil, 0, ErrNotBuilt
}
