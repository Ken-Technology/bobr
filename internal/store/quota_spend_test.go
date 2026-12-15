// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestQuotaSpend: a quota's spend so far is the trusted, operator-paid rows of its caller or tenant in the window.
func TestQuotaSpend(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	row := func(at time.Time, caller, payer string, trusted bool, cost float64) core.CallRow {
		id := core.NewID()
		return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply",
			Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a",
			VendorModel: "small-1", Status: "ok", CostUSD: cost, CostSource: core.CostPriceTable, CacheStatus: core.CacheOff,
			Trusted: trusted, Source: core.SourceGateway, Caller: caller, Payer: payer, Tenant: "t-acme"}
	}
	in := since.Add(time.Hour)
	elsewhere := row(in, "ci-bot", core.PayerOperator, true, 64) // another project's
	elsewhere.Project = "other"
	rows := []core.CallRow{
		row(in, "ci-bot", core.PayerOperator, true, 0.5),
		row(in, "ci-bot", "", true, 0.25),                                  // "" counts as operator
		row(in, "ci-bot", core.PayerTenant, true, 4),                       // paid with the tenant's key: not counted
		row(in, "ci-bot", core.PayerOperator, false, 8),                    // posted by an app: not counted
		row(since.Add(-time.Hour), "ci-bot", core.PayerOperator, true, 16), // before the window
		row(in, "nightly-job", core.PayerOperator, true, 0.125),
		row(in, "other", core.PayerOperator, true, 32), // not asked for
		elsewhere,
	}
	if n, err := st.InsertCalls(ctx, rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert: %d %v", n, err)
	}
	got, err := st.QuotaSpend(ctx, "demo", "caller", []string{"ci-bot", "nightly-job", "idle"}, since)
	if want := map[string]float64{"ci-bot": 0.75, "nightly-job": 0.125}; err != nil || !maps.Equal(got, want) {
		t.Fatalf("callers: %v %v, want %v", got, err, want)
	}
	got, err = st.QuotaSpend(ctx, "demo", "tenant", []string{"t-acme"}, since)
	if want := map[string]float64{"t-acme": 32.875}; err != nil || !maps.Equal(got, want) {
		t.Fatalf("tenant: %v %v, want %v", got, err, want)
	}
	if got, err := st.QuotaSpend(ctx, "demo", "caller", nil, since); err != nil || len(got) != 0 {
		t.Fatalf("no values: %v %v", got, err)
	}
	if _, err := st.QuotaSpend(ctx, "demo", "model", []string{"small-1"}, since); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("field model: want ErrInvalid, got %v", err)
	}
}
