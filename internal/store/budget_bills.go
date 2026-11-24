// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Vendor bills: the budget store methods task 13 of the budgets workstream builds. Each answers
// ErrNotBuilt until then.

func (s *PG) PutBills(ctx context.Context, project string, bills []core.VendorBill, a core.Audit, dryRun bool) (*core.Change, error) {
	return nil, ErrNotBuilt
}

func (s *PG) ReconcileBills(ctx context.Context, f core.BillFilter) ([]core.BillReconcileRow, error) {
	return nil, ErrNotBuilt
}
