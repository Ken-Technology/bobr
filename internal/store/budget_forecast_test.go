// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"math"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// forecastNow is the fixed now of the forecast tests: a Wednesday at 10:00 UTC.
var forecastNow = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

const forecastDay = 24 * time.Hour

// forecastStore opens a store with project demo holding vendors fake-a and fake-b, model small-1, group
// support, operations support.forecast and support.other, and the budgets given as JSON specs by name.
func forecastStore(t *testing.T, budgets map[string]string) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	forecastSetup(t, st, budgets)
	return st
}

// forecastSetup gives st what forecastStore's store holds.
func forecastSetup(t *testing.T, st *store.PG, budgets map[string]string) {
	t.Helper()
	ctx := context.Background()
	newProject(t, st, "demo")
	put := func(kind core.Kind, name, spec string) {
		in := core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", kind, name, err)
		}
	}
	put(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	put(core.KindVendor, "fake-b", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`)
	put(core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	put(core.KindGroup, "support", `{}`)
	put(core.KindOperation, "support.forecast", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	put(core.KindOperation, "support.other", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	for name, spec := range budgets {
		put(core.KindBudget, name, spec)
	}
}

// forecastRow is a trusted, operator-paid ok row of support.forecast on vendor at at, costing cost.
func forecastRow(vendor, tenant string, cost float64, at time.Time) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.forecast", Group: "support",
		Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: vendor, VendorModel: "small-1", Status: "ok",
		Tenant: tenant, CostUSD: cost, CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway}
}

// forecastDaily is one forecastRow at 12:00 on each of the seven days before forecastNow.
func forecastDaily(vendor, tenant string, cost float64) []core.CallRow {
	rows := make([]core.CallRow, 0, 7)
	for i := 1; i <= 7; i++ {
		rows = append(rows, forecastRow(vendor, tenant, cost, forecastNow.Add(time.Duration(-i)*forecastDay).Truncate(forecastDay).Add(12*time.Hour)))
	}
	return rows
}

// forecastOf decodes the budgets without their defaults, as the method must fill them, and forecasts
// them at forecastNow.
func forecastOf(t *testing.T, st *store.PG, budgets map[string]string) map[string][]core.BudgetForecast {
	t.Helper()
	specs := map[string]core.BudgetSpec{}
	for name, js := range budgets {
		var spec core.BudgetSpec
		if err := json.Unmarshal([]byte(js), &spec); err != nil {
			t.Fatal(err)
		}
		specs[name] = spec
	}
	got, err := st.BudgetForecast(context.Background(), "demo", specs, forecastNow)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// wantForecast checks one forecast field by field; floats within 1e-9.
func wantForecast(t *testing.T, budget string, got, want core.BudgetForecast) {
	t.Helper()
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	if got.Bucket != want.Bucket || !near(got.Spent, want.Spent) || !near(got.Remaining, want.Remaining) ||
		!near(got.RatePerDay, want.RatePerDay) || !got.Since.Equal(want.Since) || got.RunsOutInWindow != want.RunsOutInWindow ||
		(got.RunsOutAt == nil) != (want.RunsOutAt == nil) || (got.RunsOutAt != nil && got.RunsOutAt.Sub(*want.RunsOutAt).Abs() > time.Millisecond) {
		gj, _ := json.Marshal(got)
		wj, _ := json.Marshal(want)
		t.Errorf("budget %s forecast\n got %s\nwant %s", budget, gj, wj)
	}
}

func forecastAt(t time.Time) *time.Time { return &t }

func TestForecastTotal(t *testing.T) {
	const total = `"match":{"operation":["support.forecast"]},"window":"total","starts_at":"2026-11-10T10:00:00Z"`
	budgets := map[string]string{"b": `{` + total + `,"limit":100}`, "far": `{` + total + `,"limit":1000}`}
	st := forecastStore(t, budgets)
	insertRows(t, st, forecastDaily("fake-a", "", 10)...)

	got := forecastOf(t, st, budgets)
	if len(got) != 2 || len(got["b"]) != 1 || len(got["far"]) != 1 {
		t.Fatalf("forecasts %+v, want one for each budget", got)
	}
	// b runs out in 3 days: within the 7 days a total budget forecasts.
	wantForecast(t, "b", got["b"][0], core.BudgetForecast{Bucket: "", Spent: 70, Remaining: 30, RatePerDay: 10,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(3 * forecastDay)), RunsOutInWindow: true})
	// far runs out in 93 days: past those 7 days, so not in the window.
	wantForecast(t, "far", got["far"][0], core.BudgetForecast{Bucket: "", Spent: 70, Remaining: 930, RatePerDay: 10,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(93 * forecastDay))})
}

func TestForecastShortWindow(t *testing.T) {
	const scope = `"match":{"operation":["support.forecast"]},"limit":1000`
	budgets := map[string]string{
		"daily":   `{` + scope + `,"window":"day"}`,
		"weekly":  `{` + scope + `,"window":"week"}`,
		"monthly": `{` + scope + `,"window":"month"}`,
	}
	st := forecastStore(t, budgets)
	// 1 USD yesterday at 12:00, in the last 24 hours but not in today's window, and 1 USD today at 09:00.
	insertRows(t, st, forecastRow("fake-a", "", 1, forecastNow.Add(-22*time.Hour)), forecastRow("fake-a", "", 1, forecastNow.Add(-time.Hour)))
	got := forecastOf(t, st, budgets)

	// day: the window started 10 hours ago, so the period is the last 24 hours, holding both rows; today counted 1.
	wantForecast(t, "daily", got["daily"][0], core.BudgetForecast{Spent: 1, Remaining: 999, RatePerDay: 2,
		Since: forecastNow.Add(-forecastDay), RunsOutAt: forecastAt(forecastNow.Add(time.Duration(999.0 / 2 * float64(forecastDay))))})
	// week: Monday 00:00 is 58 hours ago.
	monday := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	rate := 2 / (58.0 / 24)
	wantForecast(t, "weekly", got["weekly"][0], core.BudgetForecast{Spent: 2, Remaining: 998, RatePerDay: rate,
		Since: monday, RunsOutAt: forecastAt(forecastNow.Add(time.Duration(998 / rate * float64(forecastDay))))})
	// month: the 1st is more than 7 days ago.
	wantForecast(t, "monthly", got["monthly"][0], core.BudgetForecast{Spent: 2, Remaining: 998, RatePerDay: 2.0 / 7,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(time.Duration(998 / (2.0 / 7) * float64(forecastDay))))})
}

// Budgets whose rates are measured over different periods are forecast from one read of the ledger, and each
// gets the numbers it gets alone. The costs are powers of two, so each sum names the rows in it.
func TestForecastOneRead(t *testing.T) {
	ctx := context.Background()
	const scope = `"match":{"operation":["support.forecast"]},"limit":1000`
	budgets := map[string]string{
		"daily":   `{` + scope + `,"window":"day"}`,                                      // the last 24 hours
		"total":   `{` + scope + `,"window":"total","starts_at":"2026-11-15T10:00:00Z"}`, // since it started, 3 days ago
		"monthly": `{` + scope + `,"window":"month"}`,                                    // the last 7 days
	}
	// One connection, so its own counts of what it read are in what it reads back.
	u, err := url.Parse(testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("pool_max_conns", "1")
	u.RawQuery = q.Encode()
	st, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	forecastSetup(t, st, budgets)
	// A row before each period, one at its first instant and one inside it.
	var rows []core.CallRow
	for i, ago := range []time.Duration{time.Hour, forecastDay, 2 * forecastDay, 3 * forecastDay, 5 * forecastDay, 7 * forecastDay, 8 * forecastDay} {
		rows = append(rows, forecastRow("fake-a", "", float64(int(1)<<i), forecastNow.Add(-ago)))
	}
	insertRows(t, st, rows...)

	// reads is how many times the database has read the ledger, by table scan or by index.
	reads := func() (n int64) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, `SELECT pg_stat_force_next_flush()`); err != nil {
			t.Fatal(err)
		}
		if err := st.Pool().QueryRow(ctx, `SELECT seq_scan + idx_scan FROM pg_stat_user_tables WHERE relname = 'calls'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := reads()
	got := forecastOf(t, st, budgets)
	if n := reads() - before; n != 1 {
		t.Errorf("the forecast of %d budgets read the ledger %d times, want once", len(budgets), n)
	}
	for name, rate := range map[string]float64{"daily": 1 + 2, "total": (1 + 2 + 4 + 8) / 3.0, "monthly": (1 + 2 + 4 + 8 + 16 + 32) / 7.0} {
		alone := forecastOf(t, st, map[string]string{name: budgets[name]})[name]
		if len(got[name]) != 1 || len(alone) != 1 {
			t.Fatalf("budget %s: forecasts %+v with the others and %+v alone, want one each", name, got[name], alone)
		}
		wantForecast(t, name, got[name][0], alone[0])
		if math.Abs(got[name][0].RatePerDay-rate) > 1e-9 {
			t.Errorf("budget %s: %v a day, want %v", name, got[name][0].RatePerDay, rate)
		}
	}
}

// More periods than one statement sums: each budget still gets the rows of its own period.
func TestForecastManyPeriods(t *testing.T) {
	st := forecastStore(t, nil)
	// 250 total budgets, started a minute apart from 2 days ago back: budget i's period starts i minutes before that.
	first := forecastNow.Add(-2 * forecastDay)
	budgets := map[string]string{}
	for i := range 250 {
		budgets[strconv.Itoa(i)] = `{"match":{"operation":["support.forecast"]},"limit":1000,"window":"total","starts_at":"` +
			first.Add(time.Duration(-i)*time.Minute).Format(time.RFC3339) + `"}`
	}
	// 2 USD in every period, and 1 USD only in those of budgets 126 and up.
	insertRows(t, st, forecastRow("fake-a", "", 2, forecastNow.Add(-time.Hour)), forecastRow("fake-a", "", 1, first.Add(-125*time.Minute-time.Second)))
	got := forecastOf(t, st, budgets)
	for i := range 250 {
		name, since, usd := strconv.Itoa(i), first.Add(time.Duration(-i)*time.Minute), 2.0
		if i >= 126 {
			usd = 3
		}
		if len(got[name]) != 1 {
			t.Fatalf("budget %s: forecasts %+v, want one", name, got[name])
		}
		rate := usd / (forecastNow.Sub(since).Hours() / 24)
		wantForecast(t, name, got[name][0], core.BudgetForecast{Remaining: 1000, RatePerDay: rate, Since: since,
			RunsOutAt: forecastAt(forecastNow.Add(time.Duration(1000 / rate * float64(forecastDay))))})
	}
}

func TestForecastRules(t *testing.T) {
	budgets := map[string]string{
		"a":    `{"match":{"vendor":["fake-a"],"operation":["support.forecast"]},"limit":1000}`,
		"byok": `{"match":{"payer":["tenant"]},"limit":1000}`,
	}
	st := forecastStore(t, budgets)
	when := forecastNow.Add(-22 * time.Hour)
	untrusted := forecastRow("fake-a", "", 50, when)
	untrusted.Trusted, untrusted.Source = false, core.SourceIngest
	tenantPaid := forecastRow("fake-a", "t1", 40, when)
	tenantPaid.Payer, tenantPaid.TenantKeyID = core.PayerTenant, "tk1"
	insertRows(t, st, forecastRow("fake-a", "", 7, when), untrusted, tenantPaid, forecastRow("fake-b", "", 30, when))
	got := forecastOf(t, st, budgets)

	// a: only the trusted, operator-paid fake-a row.
	wantForecast(t, "a", got["a"][0], core.BudgetForecast{Spent: 7, Remaining: 993, RatePerDay: 1,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(993 * forecastDay))})
	// byok names tenant in match.payer: only the tenant-paid row.
	wantForecast(t, "byok", got["byok"][0], core.BudgetForecast{Spent: 40, Remaining: 960, RatePerDay: 40.0 / 7,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(time.Duration(960 / (40.0 / 7) * float64(forecastDay))))})
}

func TestForecastSplit(t *testing.T) {
	budgets := map[string]string{"b": `{"match":{"operation":["support.forecast"]},"split_by":["tenant"],"limit":100,"bucket_limits":{"t2":80}}`}
	st := forecastStore(t, budgets)
	insertRows(t, st, append(forecastDaily("fake-a", "t1", 1), forecastDaily("fake-a", "t2", 10)...)...)
	got := forecastOf(t, st, budgets)["b"]
	if len(got) != 2 {
		t.Fatalf("forecasts %+v, want two", got)
	}
	// t2 runs out first: 80 - 70 left at 10 a day. t1 has 100 - 7 left at 1 a day.
	wantForecast(t, "b", got[0], core.BudgetForecast{Bucket: "tenant=t2", Spent: 70, Remaining: 10, RatePerDay: 10,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(forecastDay)), RunsOutInWindow: true})
	wantForecast(t, "b", got[1], core.BudgetForecast{Bucket: "tenant=t1", Spent: 7, Remaining: 93, RatePerDay: 1,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(93 * forecastDay))})
}

// Buckets that run out at the same time are listed in bucket order.
func TestForecastTieBreak(t *testing.T) {
	budgets := map[string]string{"b": `{"match":{"operation":["support.forecast"]},"split_by":["tenant"],"limit":100}`}
	st := forecastStore(t, budgets)
	var rows []core.CallRow
	for _, tenant := range []string{"t6", "t3", "t5", "t1", "t4", "t2"} {
		rows = append(rows, forecastDaily("fake-a", tenant, 1)...)
	}
	insertRows(t, st, rows...)
	got := forecastOf(t, st, budgets)["b"]
	var buckets []string
	for _, f := range got {
		buckets = append(buckets, f.Bucket)
		if f.RunsOutAt == nil || !f.RunsOutAt.Equal(*got[0].RunsOutAt) {
			t.Fatalf("forecasts %+v, want every bucket running out at the same time", got)
		}
	}
	if want := []string{"tenant=t1", "tenant=t2", "tenant=t3", "tenant=t4", "tenant=t5", "tenant=t6"}; !slices.Equal(buckets, want) {
		t.Errorf("buckets in the order %v, want %v", buckets, want)
	}
}

func TestForecastNotInWindow(t *testing.T) {
	budgets := map[string]string{"b": `{"match":{"operation":["support.forecast"]},"limit":1000}`}
	st := forecastStore(t, budgets)
	insertRows(t, st, forecastDaily("fake-a", "", 1)...)
	got := forecastOf(t, st, budgets)
	wantForecast(t, "b", got["b"][0], core.BudgetForecast{Spent: 7, Remaining: 993, RatePerDay: 1,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(993 * forecastDay))})
}

func TestForecastExhausted(t *testing.T) {
	budgets := map[string]string{"b": `{"match":{"operation":["support.forecast"]},"limit":70}`}
	st := forecastStore(t, budgets)
	insertRows(t, st, forecastDaily("fake-a", "", 10)...)
	got := forecastOf(t, st, budgets)
	wantForecast(t, "b", got["b"][0], core.BudgetForecast{Spent: 70, Remaining: 0, RatePerDay: 10,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow)})
}

func TestForecastCallsMetric(t *testing.T) {
	budgets := map[string]string{"b": `{"match":{"operation":["support.forecast"]},"metric":"calls","limit":100}`}
	st := forecastStore(t, budgets)
	when := forecastNow.Add(-22 * time.Hour)
	var rows []core.CallRow
	for i := range 9 {
		r := forecastRow("fake-a", "", 0.5, when)
		switch {
		case i < 3: // ok: counts
		case i < 5:
			r.Status, r.ErrorKind, r.CostUSD = "error", core.ErrServer, 0 // counts
		default:
			r.Status, r.ErrorKind, r.CostUSD = "error", core.ErrBudget, 0 // refused by a budget: does not count
		}
		rows = append(rows, r)
	}
	insertRows(t, st, rows...)
	got := forecastOf(t, st, budgets)
	wantForecast(t, "b", got["b"][0], core.BudgetForecast{Spent: 5, Remaining: 95, RatePerDay: 5.0 / 7,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(time.Duration(95 / (5.0 / 7) * float64(forecastDay))))})
}

// The tokens metric adds the six token counts of each row, as counting does: audio and image input are part of
// the input tokens, never added again.
func TestForecastTokensMetric(t *testing.T) {
	const js = `{"match":{"operation":["support.forecast"]},"metric":"tokens","limit":1000}`
	budgets := map[string]string{"b": js}
	st := forecastStore(t, budgets)
	row := forecastRow("fake-a", "", 0.5, forecastNow.Add(-22*time.Hour))
	row.Usage = core.Usage{InputTokens: 1, CacheReadTokens: 2, CacheWriteTokens: 4, CacheWriteLongTokens: 8, ReasoningTokens: 16,
		OutputTokens: 32, AudioInputTokens: 64, ImageInputTokens: 128}
	insertRows(t, st, row)
	var spec core.BudgetSpec
	if err := json.Unmarshal([]byte(js), &spec); err != nil {
		t.Fatal(err)
	}
	if amount := spec.RowAmount(row); amount != 63 {
		t.Fatalf("the row's amount is %v, want 63", amount)
	}
	got := forecastOf(t, st, budgets)
	if len(got["b"]) != 1 {
		t.Fatalf("forecasts %+v, want one for budget b", got)
	}
	wantForecast(t, "b", got["b"][0], core.BudgetForecast{Spent: 63, Remaining: 937, RatePerDay: 9,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(time.Duration(937.0 / 9 * float64(forecastDay))))})
}

// An exempt entry keeps its model's rows out of the rate only while it is live, now: rows on the model of an
// entry that expired count, and rows on the model of a live one do not.
func TestForecastExemptEntries(t *testing.T) {
	const scope = `"match":{"operation":["support.forecast"]},"limit":1000`
	st := forecastStore(t, map[string]string{"b": `{` + scope + `}`})
	when := forecastNow.Add(-22 * time.Hour)
	live := forecastRow("fake-a", "", 5, when)
	live.Model = "small-2"
	insertRows(t, st, forecastRow("fake-a", "", 7, when), live)
	got := forecastOf(t, st, map[string]string{"b": `{` + scope + `,"exempt":[` +
		`{"models":["small-1"],"until":"` + forecastNow.Add(-2*forecastDay).Format(time.RFC3339) + `"},` +
		`{"models":["small-2"],"until":"` + forecastNow.Add(forecastDay).Format(time.RFC3339) + `"}]}`})
	if len(got["b"]) != 1 {
		t.Fatalf("forecasts %+v, want one for budget b", got)
	}
	// The small-1 row only. The entries change the count hash, so nothing is counted under it yet.
	wantForecast(t, "b", got["b"][0], core.BudgetForecast{Spent: 0, Remaining: 1000, RatePerDay: 1,
		Since: forecastNow.Add(-7 * forecastDay), RunsOutAt: forecastAt(forecastNow.Add(1000 * forecastDay))})
}

func TestForecastNoSpend(t *testing.T) {
	budgets := map[string]string{
		// counted 10 days ago, nothing since
		"old": `{"match":{"operation":["support.forecast"]},"limit":100,"window":"total","starts_at":"2026-10-19T10:00:00Z"}`,
		// has spend in the last day, but starts after now
		"later": `{"match":{"operation":["support.other"]},"limit":100,"window":"total","starts_at":"2026-11-20T00:00:00Z"}`,
	}
	st := forecastStore(t, budgets)
	other := forecastRow("fake-a", "", 5, forecastNow.Add(-22*time.Hour))
	other.Operation = "support.other"
	insertRows(t, st, forecastRow("fake-a", "", 5, forecastNow.Add(-10*forecastDay)), other)
	if got := forecastOf(t, st, budgets); len(got) != 0 {
		t.Errorf("forecasts %+v, want none", got)
	}
}
