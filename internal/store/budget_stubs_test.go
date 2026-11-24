// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// TestBudgetStubs calls each budget store method that is not built yet, on a store with no database: each answers
// store.ErrNotBuilt. The task that builds a method deletes its row here.
func TestBudgetStubs(t *testing.T) {
	ctx := context.Background()
	st := new(store.PG)
	now := time.Now()
	spec := core.BudgetSpec{Limit: 1}
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	for _, c := range []struct {
		name string
		call func() error
	}{
		// budgets 02
		{"BudgetState", func() error { _, _, err := st.BudgetState(ctx, "demo", nil); return err }},
		// budgets 03
		{"Lease", func() error { _, err := st.Lease(ctx, core.LeaseRequest{}); return err }},
		{"DropLeases", func() error { return st.DropLeases(ctx, "n1") }},
		{"BudgetBounds", func() error { _, err := st.BudgetBounds(ctx, "demo", "b1", spec, now); return err }},
		// budgets 04
		{"RecentTryCosts", func() error { _, err := st.RecentTryCosts(ctx, now, 200); return err }},
		// budgets 05
		{"ClaimAlert", func() error { _, _, err := st.ClaimAlert(ctx, core.BudgetAlert{}); return err }},
		{"MarkAlertDelivered", func() error { return st.MarkAlertDelivered(ctx, 1, &now, "") }},
		{"ListBudgetAlerts", func() error { _, err := st.ListBudgetAlerts(ctx, core.BudgetAlertFilter{Project: "demo"}); return err }},
		// budgets 06
		{"BudgetForecast", func() error {
			_, err := st.BudgetForecast(ctx, "demo", map[string]core.BudgetSpec{"b1": spec}, now)
			return err
		}},
		// budgets 07
		{"BudgetDefs", func() error { _, err := st.BudgetDefs(ctx, "demo"); return err }},
		{"Recount", func() error { return st.Recount(ctx, "demo", "b1", spec, now) }},
		{"LedgerSum", func() error { _, _, err := st.LedgerSum(ctx, "demo", spec, now); return err }},
		{"PreviewBudget", func() error { _, err := st.PreviewBudget(ctx, "demo", spec, now); return err }},
		{"UntrustedSpend", func() error { _, err := st.UntrustedSpend(ctx, "demo", spec, now); return err }},
		// budgets 08
		{"ListBudgets", func() error { _, err := st.ListBudgets(ctx, "demo", now); return err }},
		{"BudgetBuckets", func() error { _, _, err := st.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: "demo"}); return err }},
		// budgets 10
		{"Heartbeat", func() error { return st.Heartbeat(ctx, core.NodeInfo{ID: "n1"}) }},
		{"LeaveNode", func() error { return st.LeaveNode(ctx, "n1") }},
		{"LiveNodes", func() error { _, err := st.LiveNodes(ctx); return err }},
		{"SaveCapacity", func() error { return st.SaveCapacity(ctx, "n1", nil) }},
		{"LoadCapacity", func() error { _, err := st.LoadCapacity(ctx); return err }},
		{"ResetCapacity", func() error {
			_, err := st.ResetCapacity(ctx, "demo", core.CapacityReset{Vendor: "fake-a"}, audit, true)
			return err
		}},
		{"ListCapacity", func() error { _, err := st.ListCapacity(ctx, "demo", "", ""); return err }},
		{"CapacityUsage", func() error { _, err := st.CapacityUsage(ctx, "demo", now); return err }},
		// budgets 12
		{"SetHold", func() error { return st.SetHold(ctx, core.VendorHold{}) }},
		{"Holds", func() error { _, err := st.Holds(ctx); return err }},
		{"ReleaseHold", func() error {
			_, err := st.ReleaseHold(ctx, "demo", core.HoldRelease{Vendor: "fake-a"}, audit, true)
			return err
		}},
		// budgets 13
		{"PutBills", func() error { _, err := st.PutBills(ctx, "demo", nil, audit, true); return err }},
		{"ReconcileBills", func() error { _, err := st.ReconcileBills(ctx, core.BillFilter{Project: "demo"}); return err }},
	} {
		if err := c.call(); !errors.Is(err, store.ErrNotBuilt) {
			t.Errorf("%s answered %v, want store.ErrNotBuilt", c.name, err)
		}
	}

	// SetCountHook is built: it keeps the hook, and a nil hook clears it.
	st.SetCountHook(func([]core.CallRow) {})
	st.SetCountHook(nil)
}
