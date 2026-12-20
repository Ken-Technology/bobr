// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// payerServer starts bobr with no vendor and writes five ledger rows to project demo, one minute apart on
// one UTC day: a acme operator 0.001, b acme tenant 0.002, c no tenant operator 0.004, d beta tenant 0.008,
// all on support.byok, and e beta operator 0.016 on support.other. Every row is on model small-1.
func payerServer(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	day := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	var rows []core.CallRow
	for i, r := range []struct {
		op, tenant, payer, key string
		cost                   float64
	}{
		{"support.byok", "acme", core.PayerOperator, "", 0.001},
		{"support.byok", "acme", core.PayerTenant, "tk1", 0.002},
		{"support.byok", "", core.PayerOperator, "", 0.004},
		{"support.byok", "beta", core.PayerTenant, "tk2", 0.008},
		{"support.other", "beta", core.PayerOperator, "", 0.016},
	} {
		id := core.NewID()
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: srv.Project,
			StartedAt: day.Add(time.Duration(i) * time.Minute), Operation: r.op, Group: "support", Variant: "default",
			Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Status: "ok",
			Usage: core.Usage{InputTokens: 10, OutputTokens: 2}, CostUSD: r.cost, CostSource: core.CostPriceTable,
			CacheStatus: core.CacheOff, Trusted: true, Source: core.SourceGateway,
			Tenant: r.tenant, Payer: r.payer, TenantKeyID: r.key})
	}
	if n, err := srv.Store.InsertCalls(context.Background(), rows); err != nil || n != 5 {
		t.Fatalf("insert: %d, %v", n, err)
	}
	return srv
}

// payerCalls reads GET /admin/v1/calls with query and wants 200.
func payerCalls(t *testing.T, srv *servertest.Server, query string) []core.CallRow {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/calls%s: %d %s", query, resp.StatusCode, body)
	}
	var ans struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatalf("GET /admin/v1/calls%s: %v, %s", query, err, body)
	}
	return ans.Calls
}

// payerKeys is the keys of rows, in order.
func payerKeys(rows []core.SpendRow) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Key)
	}
	return out
}

// Acceptance step 16 through the routes: spend by payer on one operation, the tenant row equal to the sum
// of the tenant-paid calls listed, and the two rows adding up to the operation's own row.
func TestSpendByPayerRoute(t *testing.T) {
	srv := payerServer(t)

	rows, total := spendAnswer(t, srv, "?by=payer")
	if !slices.Equal(payerKeys(rows), []string{"operator", "tenant"}) ||
		rows[0].Calls != 3 || !spendNear(rows[0].CostUSD, 0.021) ||
		rows[1].Calls != 2 || !spendNear(rows[1].CostUSD, 0.010) ||
		total.Calls != 5 || !spendNear(total.CostUSD, 0.031) {
		t.Fatalf("by payer: %+v, total %+v", rows, total)
	}

	byok := spendGet(t, srv, "?by=payer&operation=support.byok")
	if !slices.Equal(payerKeys(byok), []string{"operator", "tenant"}) ||
		!spendNear(byok[0].CostUSD, 0.005) || !spendNear(byok[1].CostUSD, 0.010) {
		t.Fatalf("by payer on support.byok: %+v", byok)
	}
	sum := 0.0
	calls := payerCalls(t, srv, "?operation=support.byok&payer=tenant&limit=500")
	for _, c := range calls {
		sum += c.CostUSD
	}
	if len(calls) != 2 || !spendNear(sum, byok[1].CostUSD) {
		t.Fatalf("tenant-paid calls on support.byok: %d rows summing %v, spend says %v", len(calls), sum, byok[1].CostUSD)
	}
	ops := spendGet(t, srv, "?by=operation")
	i := slices.IndexFunc(ops, func(r core.SpendRow) bool { return r.Key == "support.byok" })
	if i < 0 || !spendNear(ops[i].CostUSD, 0.015) || !spendNear(byok[0].CostUSD+byok[1].CostUSD, ops[i].CostUSD) {
		t.Fatalf("by operation: %+v, by payer on support.byok: %+v", ops, byok)
	}
}

// The three reads the Tenants screen makes: every tenant, what each one's own keys paid, and one tenant
// by model.
func TestSpendByTenantRoute(t *testing.T) {
	srv := payerServer(t)

	if all := spendGet(t, srv, "?by=tenant&limit=1000"); !slices.Equal(payerKeys(all), []string{"", "acme", "beta"}) || all[0].Others {
		t.Fatalf("by tenant: %+v", all)
	}
	paid := spendGet(t, srv, "?by=tenant&payer=tenant")
	if !slices.Equal(payerKeys(paid), []string{"acme", "beta"}) ||
		!spendNear(paid[0].CostUSD, 0.002) || !spendNear(paid[1].CostUSD, 0.008) {
		t.Fatalf("by tenant, paid by tenant: %+v", paid)
	}
	acme := spendGet(t, srv, "?tenant=acme&by=model")
	if len(acme) != 1 || acme[0].Key != "small-1" || acme[0].Calls != 2 || !spendNear(acme[0].CostUSD, 0.003) {
		t.Fatalf("acme by model: %+v", acme)
	}
}

// A bad payer or tenant is 400 invalid naming the query, and the by refusal names the new values.
func TestPayerAndTenantChecks(t *testing.T) {
	srv := servertest.Start(t)
	const (
		payer  = "payer must be operator or tenant"
		tenant = "tenant must be at most 256 bytes of plain text"
	)
	for _, c := range []struct{ path, message string }{
		{"/admin/v1/calls?payer=customer", payer},
		{"/admin/v1/spend?payer=customer", payer},
		{"/admin/v1/spend?tenant=" + strings.Repeat("x", 257), tenant},
		{"/admin/v1/spend?tenant=a%0Ab", tenant},
		{"/admin/v1/spend?by=key", "by must be group, operation, model, vendor, tier, status, day, run, lane, experiment, source, payer, tenant, variant or caller"},
	} {
		t.Run(c.path, func(t *testing.T) {
			resp, body := srv.Do(t, "GET", c.path, "")
			wantError(t, resp, body, http.StatusBadRequest, "invalid", c.message)
		})
	}
}

// The commands send the new flags, and the server's 400 on a bad payer is the CLI's exit 5.
func TestPayerCLI(t *testing.T) {
	srv := payerServer(t)

	var spend struct {
		Rows []core.SpendRow `json:"rows"`
	}
	out := srv.MustCLI(t, "spend", "--by", "payer", "--op", "support.byok", "--json")
	if err := json.Unmarshal([]byte(out), &spend); err != nil || !slices.Equal(payerKeys(spend.Rows), []string{"operator", "tenant"}) {
		t.Fatalf("bobr spend --by payer --op support.byok --json: %v\n%s", err, out)
	}

	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	out = srv.MustCLI(t, "calls", "list", "--payer", "tenant", "--json")
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list.Calls) != 2 {
		t.Fatalf("bobr calls list --payer tenant --json: %v\n%s", err, out)
	}
	for _, c := range list.Calls {
		if c.Payer != core.PayerTenant {
			t.Fatalf("bobr calls list --payer tenant: a row paid by %q\n%s", c.Payer, out)
		}
	}

	out = srv.MustCLI(t, "spend", "--tenant", "acme", "--by", "payer")
	var keys []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
		if f := strings.Fields(line); len(f) > 0 {
			keys = append(keys, f[0])
		}
	}
	if !slices.Equal(keys, []string{"operator", "tenant", "TOTAL"}) {
		t.Fatalf("bobr spend --tenant acme --by payer: keys %v\n%s", keys, out)
	}

	if _, stderr, code := srv.CLI(t, "calls", "list", "--payer", "customer"); code != 5 || !strings.HasPrefix(stderr, "error: invalid") {
		t.Fatalf("bobr calls list --payer customer: exit %d, %s", code, stderr)
	}
}
