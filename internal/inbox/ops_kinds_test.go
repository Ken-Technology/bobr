// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// opsNow is the operations kinds' test clock: 15:00 UTC on 1 December 2026.
var opsNow = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

// newOpsStore is project demo on a fresh database.
func newOpsStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(context.Background(), "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	return st
}

func opsPut(t *testing.T, st *store.PG, kind core.Kind, name, spec string) {
	t.Helper()
	if _, _, err := st.Put(context.Background(), core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
}

// opsCollect runs one kind's collector for demo at now and answers its items by id.
func opsCollect(t *testing.T, st *store.PG, build func(Deps) Collector, now time.Time) map[string]core.InboxItem {
	t.Helper()
	items, err := build(Deps{Store: st})(context.Background(), "demo", now)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]core.InboxItem{}
	for _, it := range items {
		out[it.ID] = it
	}
	if len(out) != len(items) {
		t.Fatalf("duplicate ids in %+v", items)
	}
	return out
}

func opsKeys(m map[string]core.InboxItem) []string {
	ids := []string{}
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func TestAlertKind(t *testing.T) {
	st := newOpsStore(t)
	ctx := context.Background()
	opsPut(t, st, core.KindAlert, "support-errors", `{"measure":"error_rate","by":"operation","window":"5m","condition":{"op":">","value":0.1}}`)
	opsPut(t, st, core.KindAlert, "spend-jump", `{"measure":"cost_usd","window":"1h","condition":{"op":">","value":20},"compare":"previous"}`)
	opsPut(t, st, core.KindAlert, "muted", `{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.1},"muted_until":"2026-12-02T00:00:00Z"}`)
	opsPut(t, st, core.KindAlert, "off", `{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.1},"disabled":true}`)
	at := time.Date(2026, 12, 1, 14, 5, 0, 0, time.UTC)
	yesterday := time.Date(2026, 11, 30, 22, 0, 0, 0, time.UTC)
	state := func(alert, series, s string, since time.Time, value float64) core.AlertState {
		return core.AlertState{Project: "demo", Alert: alert, Series: series, State: s, Since: since, Value: value, Calls: 40}
	}
	if err := st.PutAlertStates(ctx, []core.AlertState{
		state("support-errors", "support.reply", "firing", at, 0.18),
		state("support-errors", "support.classify", "pending", at, 0.15), // not firing yet
		state("spend-jump", "", "firing", yesterday, 45.2),
		state("spend-jump", "support.reply", "firing", at, 50), // written before by was removed: no longer belongs
		state("muted", "", "firing", at, 0.5),
		state("off", "", "firing", at, 0.5),
		state("deleted-alert", "", "firing", at, 0.5), // no alert object
	}, nil); err != nil {
		t.Fatal(err)
	}
	got := opsCollect(t, st, alertCollector, opsNow)
	errorsID := fmt.Sprintf("alert:support-errors:support.reply:%d", at.Unix())
	jumpID := fmt.Sprintf("alert:spend-jump::%d", yesterday.Unix())
	if ids := opsKeys(got); !slices.Equal(ids, []string{jumpID, errorsID}) {
		t.Fatalf("ids %v, want %s and %s", ids, jumpID, errorsID)
	}
	e := got[errorsID]
	if e.Kind != core.InboxAlert || e.Title != "The alert support-errors is firing since 14:05 UTC: error rate for operation support.reply is 18% over 5 minutes, above 10%." ||
		e.Subject != (core.InboxRef{Kind: "alert", Name: "support-errors"}) || !e.CreatedAt.Equal(at) ||
		!slices.Equal(e.Touches, []core.InboxRef{{Kind: "alert", Name: "support-errors"}, {Kind: "operation", Name: "support.reply"}}) ||
		!slices.Equal(e.Actions, []string{core.InboxActOpen, core.InboxActDismiss}) {
		t.Fatalf("support-errors %+v", e)
	}
	if j := got[jumpID]; j.Title != "The alert spend-jump is firing since 2026-11-30 22:00 UTC: cost changed +45.2% against the previous 1 hour, above 20%." ||
		!slices.Equal(j.Touches, []core.InboxRef{{Kind: "alert", Name: "spend-jump"}}) {
		t.Fatalf("spend-jump %+v", j)
	}

	// Muted until a time that passed: it shows again.
	if ids := opsKeys(opsCollect(t, st, alertCollector, time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC))); !slices.Contains(ids, fmt.Sprintf("alert:muted::%d", at.Unix())) {
		t.Fatalf("after the mute: %v", ids)
	}
}

// opsBudget writes a counted budget of demo with spend by bucket in its window at opsNow, and answers its def hash.
func opsBudget(t *testing.T, st *store.PG, name, js string, spent map[string]float64) string {
	t.Helper()
	ctx := context.Background()
	opsPut(t, st, core.KindBudget, name, js)
	var spec core.BudgetSpec
	if err := json.Unmarshal([]byte(js), &spec); err != nil {
		t.Fatal(err)
	}
	spec = spec.Defaults()
	hash := spec.CountHash()
	if _, err := st.Pool().Exec(ctx, `INSERT INTO budget_defs (project, budget, def_hash, counted_at) VALUES ('demo', $1, $2, now())`, name, hash); err != nil {
		t.Fatal(err)
	}
	start, _ := spec.WindowAt(opsNow)
	for bucket, s := range spent {
		if _, err := st.Pool().Exec(ctx, `INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent)
			VALUES ('demo', $1, $2, $3, $4, $5)`, name, hash, start, bucket, s); err != nil {
			t.Fatal(err)
		}
	}
	return hash
}

func TestBudgetKind(t *testing.T) {
	st := newOpsStore(t)
	month := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix() // the month and the day of opsNow start together
	teamA := opsBudget(t, st, "team-a", `{"limit":500}`, map[string]float64{"": 460})
	daily := opsBudget(t, st, "daily-calls", `{"limit":100,"metric":"calls","window":"day"}`, map[string]float64{"": 100})
	teamB := opsBudget(t, st, "team-b", `{"limit":10}`, map[string]float64{"": 12})
	opsBudget(t, st, "quiet", `{"limit":10}`, map[string]float64{"": 1})
	split := opsBudget(t, st, "per-tenant", `{"limit":10,"split_by":["tenant"]}`,
		map[string]float64{"tenant=t-1": 9, "tenant=t-2": 11, "tenant=t-3": 1})
	got := opsCollect(t, st, budgetCollector, opsNow)
	want := map[string]string{
		fmt.Sprintf("budget:team-a:%s:%d", teamA, month):      "The budget team-a has used 92% of $500.00 this month.",
		fmt.Sprintf("budget:daily-calls:%s:%d", daily, month): "The budget daily-calls has reached its limit of 100 calls today.",
		fmt.Sprintf("budget:team-b:%s:%d", teamB, month):      "The budget team-b is over its limit: $12.00 of $10.00 this month.",
		fmt.Sprintf("budget:per-tenant:%s:%d", split, month):  "The budget per-tenant has 2 buckets at or past their alert level this month.",
	}
	if len(got) != len(want) {
		t.Fatalf("ids %v, want 4 (quiet is ok)", opsKeys(got))
	}
	for id, title := range want {
		it, ok := got[id]
		if !ok || it.Title != title || it.Kind != core.InboxBudget || it.Subject.Kind != "budget" || !it.CreatedAt.Equal(time.Unix(month, 0)) ||
			!slices.Equal(it.Actions, []string{core.InboxActOpen, core.InboxActDismiss}) {
			t.Errorf("%s: %+v, want title %q", id, it, title)
		}
	}
}

// TestBudgetKindSince: a budget's item is dated when bobr first alerted on it in its window, not at the window's
// start; an alert of another window or of an older definition does not count.
func TestBudgetKindSince(t *testing.T) {
	st := newOpsStore(t)
	ctx := context.Background()
	hash := opsBudget(t, st, "tiny", `{"limit":0.0001}`, map[string]float64{"": 0.000088})
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fired := opsNow.Add(-30 * time.Minute)
	for _, a := range []core.BudgetAlert{
		{Project: "demo", Budget: "tiny", DefHash: hash, WindowStart: start, Kind: core.BudgetAlertThreshold, Fraction: 0.8, FiredAt: fired},
		{Project: "demo", Budget: "tiny", DefHash: hash, WindowStart: start.AddDate(0, -1, 0), Kind: core.BudgetAlertThreshold, Fraction: 0.8,
			FiredAt: start.Add(-time.Hour)},
		{Project: "demo", Budget: "tiny", DefHash: "older", WindowStart: start, Kind: core.BudgetAlertThreshold, Fraction: 0.8, FiredAt: start.Add(time.Hour)},
	} {
		if _, _, err := st.ClaimAlert(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	got := opsCollect(t, st, budgetCollector, opsNow)
	it, ok := got[fmt.Sprintf("budget:tiny:%s:%d", hash, start.Unix())]
	if !ok || !it.CreatedAt.Equal(fired) || it.Title != "The budget tiny has used 88% of $0.00010 this month." {
		t.Fatalf("tiny: %+v, want it dated %s", it, fired)
	}
}

// TestBudgetKindSinceSkipsForecasts: only a threshold, exhausted or over alert dates a budget's item. A forecast says
// the budget may run out, not that it reached its level, so one fired earlier in the window does not count, and with
// only a forecast the item reads the window's start.
func TestBudgetKindSinceSkipsForecasts(t *testing.T) {
	st := newOpsStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	claim := func(a core.BudgetAlert) {
		t.Helper()
		if _, _, err := st.ClaimAlert(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	hash := opsBudget(t, st, "tiny", `{"limit":0.0001}`, map[string]float64{"": 0.000088})
	fired := opsNow.Add(-30 * time.Minute)
	claim(core.BudgetAlert{Project: "demo", Budget: "tiny", DefHash: hash, WindowStart: start, Kind: core.BudgetAlertForecast, FiredAt: start.Add(time.Hour)})
	claim(core.BudgetAlert{Project: "demo", Budget: "tiny", DefHash: hash, WindowStart: start, Kind: core.BudgetAlertThreshold, Fraction: 0.8, FiredAt: fired})
	only := opsBudget(t, st, "only-forecast", `{"limit":0.0001}`, map[string]float64{"": 0.000088})
	claim(core.BudgetAlert{Project: "demo", Budget: "only-forecast", DefHash: only, WindowStart: start, Kind: core.BudgetAlertForecast,
		FiredAt: start.Add(time.Hour)})
	got := opsCollect(t, st, budgetCollector, opsNow)
	if it := got[fmt.Sprintf("budget:tiny:%s:%d", hash, start.Unix())]; !it.CreatedAt.Equal(fired) {
		t.Errorf("tiny: dated %s, want %s, its threshold alert", it.CreatedAt, fired)
	}
	if it, ok := got[fmt.Sprintf("budget:only-forecast:%s:%d", only, start.Unix())]; !ok || !it.CreatedAt.Equal(start) {
		t.Errorf("only-forecast: %+v, want it dated at the window's start %s", it, start)
	}
}

// TestOpsAmountBelowACent: a dollar amount below a cent keeps two significant digits, so a small limit never reads $0.00.
func TestOpsAmountBelowACent(t *testing.T) {
	for x, want := range map[float64]string{0: "$0.00", 0.0001: "$0.00010", 0.000088: "$0.000088", 0.005: "$0.0050", 0.01: "$0.01", 12: "$12.00", 1500.5: "$1500.50"} {
		if got := opsAmount(core.BudgetUSD, x); got != want {
			t.Errorf("opsAmount(%v) = %q, want %q", x, got, want)
		}
	}
}

func TestVendorKeyKind(t *testing.T) {
	st := newOpsStore(t)
	ctx := context.Background()
	for _, v := range []string{"fake-a", "fake-b"} {
		opsPut(t, st, core.KindVendor, v, `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	}
	first := time.Date(2026, 12, 1, 9, 12, 0, 0, time.UTC)
	var rows []core.CallRow
	for i := range 14 {
		id := core.NewID()
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: first.Add(time.Duration(i) * 10 * time.Minute),
			Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a",
			VendorModel: "small-1", Status: "error", ErrorKind: core.ErrAuth, HTTPStatus: 401, CostSource: core.CostNone, Trusted: true,
			Source: core.SourceGateway, Payer: core.PayerOperator})
	}
	// fake-b's last refusal is two days old: no longer news.
	id := core.NewID()
	rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: opsNow.Add(-48 * time.Hour),
		Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-b",
		VendorModel: "small-1", Status: "error", ErrorKind: core.ErrAuth, HTTPStatus: 401, CostSource: core.CostNone, Trusted: true,
		Source: core.SourceGateway, Payer: core.PayerOperator})
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got := opsCollect(t, st, vendorKeyCollector, opsNow)
	want := fmt.Sprintf("vendor_key:fake-a:%d", first.Truncate(time.Hour).Unix())
	if ids := opsKeys(got); !slices.Equal(ids, []string{want}) {
		t.Fatalf("ids %v, want %s", ids, want)
	}
	it := got[want]
	if it.Kind != core.InboxVendorKey || it.Title != "fake-a has refused bobr's key since 09:12 UTC (HTTP 401, 14 calls)." || it.Vendor != "fake-a" ||
		it.Subject != (core.InboxRef{Kind: "vendor", Name: "fake-a"}) || !it.CreatedAt.Equal(first) ||
		!slices.Equal(it.Actions, []string{core.InboxActOpen, core.InboxActDismiss}) {
		t.Fatalf("item %+v", it)
	}
}

// Each operator, unit and window reads in words: a small cost keeps its digits, as the screens write it.
func TestOpsTitleWords(t *testing.T) {
	at := time.Date(2026, 12, 1, 14, 5, 0, 0, time.UTC)
	alert := func(spec string, series string, value float64) string {
		var s core.AlertSpec
		if err := json.Unmarshal([]byte(spec), &s); err != nil {
			t.Fatal(err)
		}
		return opsAlertTitle(core.AlertState{Alert: "a", Series: series, State: "firing", Since: at, Value: value}, s, opsNow)
	}
	for _, c := range []struct{ got, want string }{
		{alert(`{"measure":"cost_per_call_usd","by":"model","window":"1h","condition":{"op":">","value":0.002}}`, "small-1", 0.0031),
			"The alert a is firing since 14:05 UTC: cost per call for model small-1 is $0.0031 over 1 hour, above $0.0020."},
		{alert(`{"measure":"cost_usd","window":"1d","condition":{"op":">","value":10}}`, "", 12.4),
			"The alert a is firing since 14:05 UTC: cost is $12.40 over 1d, above $10.00."},
		{alert(`{"measure":"cost_usd","window":"1h","condition":{"op":">","value":0.5}}`, "", 0.000022),
			"The alert a is firing since 14:05 UTC: cost is $0.000022 over 1 hour, above $0.5000."},
		{alert(`{"measure":"latency_p95_ms","window":"5m","condition":{"op":">=","value":800}}`, "", 850.4),
			"The alert a is firing since 14:05 UTC: latency p95 is 850 ms over 5 minutes, at or above 800 ms."},
		{alert(`{"measure":"calls","by":"tenant","window":"1h","condition":{"op":"<","value":10}}`, "t-1", 3),
			"The alert a is firing since 14:05 UTC: calls for tenant t-1 is 3 over 1 hour, below 10."},
		{alert(`{"measure":"cache_share","window":"1h","condition":{"op":"<=","value":0.2}}`, "", 0.123456),
			"The alert a is firing since 14:05 UTC: cache share is 12.3% over 1 hour, at or below 20%."},
		{alert(`{"measure":"calls","window":"1h","condition":{"op":"<","value":-20},"compare":"week"}`, "", -30.04),
			"The alert a is firing since 14:05 UTC: calls changed -30% against the same 1 hour last week, below -20%."},
		{opsBudgetTitle(core.BudgetStatus{Name: "b", Spec: core.BudgetSpec{Window: core.BudgetWeek, SplitBy: []core.BudgetDim{"tenant"}},
			State: core.BudgetLevelAlert, BucketCounts: map[core.BudgetLevel]int{core.BudgetLevelAlert: 1, core.BudgetLevelOK: 4}}),
			"The budget b has 1 bucket at or past its alert level this week."},
		{opsBudgetTitle(core.BudgetStatus{Name: "b", Spec: core.BudgetSpec{Metric: core.BudgetTokens, Window: core.BudgetTotal},
			State: core.BudgetLevelOver, Spent: 1500, Limit: 1000}),
			"The budget b is over its limit: 1500 tokens of 1000 tokens in total."},
		{opsBudgetTitle(core.BudgetStatus{Name: "b", Spec: core.BudgetSpec{Metric: core.BudgetUSD, Window: core.BudgetDay},
			State: core.BudgetLevelAlert, Spent: 9.99, Limit: 10, Used: 0.999}),
			"The budget b has used 99% of $10.00 today."},
	} {
		if c.got != c.want {
			t.Errorf("got  %q\nwant %q", c.got, c.want)
		}
	}
}

// The words match the alerts page's measureWords and windowWords (web/src/screens/alerts/alerts.ts).
func TestOpsMeasureAndWindowWords(t *testing.T) {
	for in, want := range map[string]string{"error_rate": "error rate", "latency_p95_ms": "latency p95", "cost_per_call_usd": "cost per call", "calls": "calls"} {
		if got := opsMeasureWords(in); got != want {
			t.Errorf("opsMeasureWords(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"30s": "30 seconds", "1m": "1 minute", "90m": "90 minutes", "1h": "1 hour", "1h30m": "1h30m", "": ""} {
		if got := opsWindowWords(in); got != want {
			t.Errorf("opsWindowWords(%q) = %q, want %q", in, got, want)
		}
	}
}

// What stays out: a budget still being recounted, even past its limit, and a vendor that refuses only a tenant's
// key. A refusal with no answer from the vendor, once, the day before, reads so.
func TestOpsKindsLeaveOut(t *testing.T) {
	st := newOpsStore(t)
	ctx := context.Background()
	opsPut(t, st, core.KindBudget, "recounting", `{"limit":10}`)
	var spec core.BudgetSpec
	_ = json.Unmarshal([]byte(`{"limit":10}`), &spec)
	spec = spec.Defaults()
	start, _ := spec.WindowAt(opsNow)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO budget_defs (project, budget, def_hash, counted_at) VALUES ('demo', 'recounting', $1, NULL)`,
		spec.CountHash()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent)
		VALUES ('demo', 'recounting', $1, $2, '', 25)`, spec.CountHash(), start); err != nil {
		t.Fatal(err)
	}
	if got := opsCollect(t, st, budgetCollector, opsNow); len(got) != 0 {
		t.Fatalf("a budget being recounted: %v", opsKeys(got))
	}

	for _, v := range []string{"fake-a", "fake-b"} {
		opsPut(t, st, core.KindVendor, v, `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	}
	call := func(vendor string, at time.Time, code int, payer string) core.CallRow {
		id := core.NewID()
		return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply", Group: "support",
			Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: vendor, VendorModel: "small-1", Status: "error",
			ErrorKind: core.ErrAuth, HTTPStatus: code, CostSource: core.CostNone, Trusted: true, Source: core.SourceGateway, Payer: payer}
	}
	yesterday := time.Date(2026, 11, 30, 23, 30, 0, 0, time.UTC)
	if _, err := st.InsertCalls(ctx, []core.CallRow{
		call("fake-a", opsNow.Add(-time.Hour), 401, core.PayerTenant), call("fake-a", opsNow.Add(-2*time.Hour), 401, core.PayerTenant),
		call("fake-b", yesterday, 0, core.PayerOperator),
	}); err != nil {
		t.Fatal(err)
	}
	got := opsCollect(t, st, vendorKeyCollector, opsNow)
	want := fmt.Sprintf("vendor_key:fake-b:%d", yesterday.Truncate(time.Hour).Unix())
	if ids := opsKeys(got); !slices.Equal(ids, []string{want}) {
		t.Fatalf("ids %v, want only %s", ids, want)
	}
	if it := got[want]; it.Title != "fake-b has refused bobr's key since 2026-11-30 23:30 UTC (1 call)." {
		t.Fatalf("title %q", it.Title)
	}
}
