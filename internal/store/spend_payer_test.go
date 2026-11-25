// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// payerLedger writes five rows to project, one minute apart on one UTC day, and returns their ids
// a to e: a acme operator 0.001, b acme tenant 0.002, c no tenant operator 0.004, d beta tenant
// 0.008, all on support.byok, and e beta operator 0.016 on support.other.
func payerLedger(t *testing.T, st *store.PG, project string) map[string]string {
	t.Helper()
	day := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	u := core.Usage{InputTokens: 10, OutputTokens: 2}
	ids := map[string]string{}
	var rows []core.CallRow
	for i, r := range []struct {
		name, op, tenant, payer, key string
		cost                         float64
	}{
		{"a", "support.byok", "acme", core.PayerOperator, "", 0.001},
		{"b", "support.byok", "acme", core.PayerTenant, "tk1", 0.002},
		{"c", "support.byok", "", core.PayerOperator, "", 0.004},
		{"d", "support.byok", "beta", core.PayerTenant, "tk2", 0.008},
		{"e", "support.other", "beta", core.PayerOperator, "", 0.016},
	} {
		row := spendRow(project, core.NewID(), 1, day.Add(time.Duration(i)*time.Minute), r.op, "support", "fake-a", "ok", r.cost, u)
		row.Tenant, row.Payer, row.TenantKeyID = r.tenant, r.payer, r.key
		ids[r.name] = row.ID
		rows = append(rows, row)
	}
	if n, err := st.InsertCalls(context.Background(), rows); err != nil || n != 5 {
		t.Fatalf("insert: %d, %v", n, err)
	}
	return ids
}

// payerSpend runs Spend and splits off the total.
func payerSpend(t *testing.T, st *store.PG, project string, f core.SpendFilter) ([]core.SpendRow, core.SpendRow) {
	t.Helper()
	got, err := st.Spend(context.Background(), project, f)
	if err != nil {
		t.Fatalf("Spend(%+v): %v", f, err)
	}
	return spendSplit(t, got)
}

func payerNear(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

// Spend by payer splits each operation's cost into what the operator paid and what tenants' keys paid,
// and the two add up to the operation's total: acceptance step 16's sums.
func TestSpendByPayer(t *testing.T) {
	st := testdb.Store(t)
	payerLedger(t, st, "spend-payer")

	rows, total := payerSpend(t, st, "spend-payer", core.SpendFilter{By: "payer"})
	if !slices.Equal(spendKeys(rows), []string{"|operator", "|tenant"}) ||
		rows[0].Calls != 3 || !payerNear(rows[0].CostUSD, 0.021) ||
		rows[1].Calls != 2 || !payerNear(rows[1].CostUSD, 0.010) ||
		total.Calls != 5 || !payerNear(total.CostUSD, 0.031) {
		t.Fatalf("by payer: %+v, total %+v", rows, total)
	}

	byok, _ := payerSpend(t, st, "spend-payer", core.SpendFilter{By: "payer", Operation: "support.byok"})
	if !slices.Equal(spendKeys(byok), []string{"|operator", "|tenant"}) ||
		!payerNear(byok[0].CostUSD, 0.005) || !payerNear(byok[1].CostUSD, 0.010) {
		t.Fatalf("by payer on support.byok: %+v", byok)
	}
	ops, _ := payerSpend(t, st, "spend-payer", core.SpendFilter{By: "operation"})
	i := slices.IndexFunc(ops, func(r core.SpendRow) bool { return r.Key == "support.byok" })
	if i < 0 || !payerNear(ops[i].CostUSD, 0.015) || !payerNear(byok[0].CostUSD+byok[1].CostUSD, ops[i].CostUSD) {
		t.Fatalf("by operation: %+v, by payer on support.byok: %+v", ops, byok)
	}
}

// Spend by tenant gives calls with no tenant their own row under the empty key, never mixed up with the
// Others row, which also has the empty key.
func TestSpendByTenant(t *testing.T) {
	st := testdb.Store(t)
	payerLedger(t, st, "spend-tenant")

	rows, _ := payerSpend(t, st, "spend-tenant", core.SpendFilter{By: "tenant"})
	if !slices.Equal(spendKeys(rows), []string{"|", "|acme", "|beta"}) ||
		!payerNear(rows[0].CostUSD, 0.004) || !payerNear(rows[1].CostUSD, 0.003) || !payerNear(rows[2].CostUSD, 0.024) {
		t.Fatalf("by tenant: %+v", rows)
	}
	for _, r := range rows {
		if r.Others {
			t.Fatalf("by tenant: an Others row with no limit reached: %+v", rows)
		}
	}

	paid, _ := payerSpend(t, st, "spend-tenant", core.SpendFilter{By: "tenant", Payer: core.PayerTenant})
	if !slices.Equal(spendKeys(paid), []string{"|acme", "|beta"}) ||
		!payerNear(paid[0].CostUSD, 0.002) || !payerNear(paid[1].CostUSD, 0.008) {
		t.Fatalf("by tenant, paid by tenant: %+v", paid)
	}

	top, _ := payerSpend(t, st, "spend-tenant", core.SpendFilter{By: "tenant", Limit: 1})
	if len(top) != 2 || top[0].Key != "beta" || top[0].Others ||
		top[1].Key != "" || !top[1].Others || top[1].Calls != 3 || !payerNear(top[1].CostUSD, 0.007) {
		t.Fatalf("by tenant, limit 1: %+v", top)
	}
	for _, r := range top {
		if r.Key == "" && !r.Others {
			t.Fatalf("by tenant, limit 1: the empty tenant kept its own row: %+v", top)
		}
	}
}

// The tenant filter narrows spend to one tenant's rows, and a tenant with no rows gives no rows and a
// zero total.
func TestSpendTenantFilter(t *testing.T) {
	st := testdb.Store(t)
	payerLedger(t, st, "spend-one-tenant")

	rows, total := payerSpend(t, st, "spend-one-tenant", core.SpendFilter{By: "payer", Tenant: "acme"})
	if !slices.Equal(spendKeys(rows), []string{"|operator", "|tenant"}) ||
		!payerNear(rows[0].CostUSD, 0.001) || !payerNear(rows[1].CostUSD, 0.002) ||
		total.Calls != 2 || !payerNear(total.CostUSD, 0.003) {
		t.Fatalf("acme by payer: %+v, total %+v", rows, total)
	}

	none, total := payerSpend(t, st, "spend-one-tenant", core.SpendFilter{By: "payer", Tenant: "nobody"})
	if len(none) != 0 || total.Calls != 0 || total.CostUSD != 0 {
		t.Fatalf("nobody by payer: %+v, total %+v", none, total)
	}
}

// The payer filter on the call list keeps only the rows of that payer, newest first, and goes with the
// tenant filter.
func TestListCallsPayer(t *testing.T) {
	st := testdb.Store(t)
	ids := payerLedger(t, st, "calls-payer")
	list := func(f core.CallFilter) []string {
		t.Helper()
		rows, _, err := st.ListCalls(context.Background(), "calls-payer", f)
		if err != nil {
			t.Fatalf("ListCalls(%+v): %v", f, err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	if got := list(core.CallFilter{Payer: core.PayerTenant}); !slices.Equal(got, []string{ids["d"], ids["b"]}) {
		t.Fatalf("payer tenant: %v, want d %s, b %s", got, ids["d"], ids["b"])
	}
	if got := list(core.CallFilter{Payer: core.PayerOperator}); !slices.Equal(got, []string{ids["e"], ids["c"], ids["a"]}) {
		t.Fatalf("payer operator: %v, want e %s, c %s, a %s", got, ids["e"], ids["c"], ids["a"])
	}
	if got := list(core.CallFilter{Tenant: "acme", Payer: core.PayerTenant}); !slices.Equal(got, []string{ids["b"]}) {
		t.Fatalf("acme, payer tenant: %v, want b %s", got, ids["b"])
	}
}
