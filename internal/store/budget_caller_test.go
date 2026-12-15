// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"maps"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestBudgetQueryCaller: the ledger SQL and the forecast read the row's caller as MatchesRow does, for match.caller
// and exclude.caller.
func TestBudgetQueryCaller(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	var rows []core.CallRow
	for i, r := range []struct {
		caller string
		cost   float64
	}{{"ci-bot", 0.5}, {"nightly-job", 0.25}} {
		id := core.NewID()
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at.Add(time.Duration(i) * time.Second),
			Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a",
			VendorModel: "small-1", Status: "ok", CostUSD: r.cost, CostSource: core.CostPriceTable, CacheStatus: core.CacheOff,
			Trusted: true, Source: core.SourceGateway, Caller: r.caller})
	}
	if n, err := st.InsertCalls(ctx, rows); err != nil || n != 2 {
		t.Fatalf("insert: %d, %v", n, err)
	}

	for _, c := range []struct {
		spec string
		want map[string]float64
		bot  bool // the budget counts ci-bot's row
	}{
		{`{"limit":5,"match":{"caller":["ci-bot"]}}`, map[string]float64{"": 0.5}, true},
		{`{"limit":5,"exclude":{"caller":["ci-bot"]}}`, map[string]float64{"": 0.25}, false},
		{`{"limit":5,"match":{"caller":["ci-bot","nightly-job"]}}`, map[string]float64{"": 0.75}, true},
	} {
		var spec core.BudgetSpec
		if err := json.Unmarshal([]byte(c.spec), &spec); err != nil {
			t.Fatal(err)
		}
		start, _ := spec.Defaults().WindowAt(at)
		got, _, err := st.LedgerSum(ctx, "demo", spec, start)
		if err != nil || !maps.Equal(got, c.want) {
			t.Errorf("%s: ledger %v (%v), want %v", c.spec, got, err, c.want)
		}
		if spec.MatchesRow(rows[0]) != c.bot {
			t.Errorf("%s: MatchesRow disagrees with the ledger SQL on ci-bot's row", c.spec)
		}

		// The forecast measures the rate with the same rule: a budget on a caller with spend has a forecast.
		fc, err := st.BudgetForecast(ctx, "demo", map[string]core.BudgetSpec{"cap": spec}, time.Now())
		if err != nil || len(fc["cap"]) != 1 || fc["cap"][0].RatePerDay <= 0 {
			t.Errorf("%s: forecast %+v (%v), want one bucket with a rate", c.spec, fc, err)
		}
	}
}
