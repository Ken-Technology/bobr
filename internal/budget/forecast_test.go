// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// forecastNow is the fixed now of the forecast tests: a Wednesday at 10:00 UTC.
var forecastNow = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

// forecastEnv is a Service on a real store and a registry over it, at forecastNow, with project demo holding
// vendors fake-a and fake-b, model small-1, group support, operation support.forecast and the budgets given
// as JSON specs by name, and one trusted row of support.forecast on fake-a costing cost at 12:00 on each of
// the seven days before now.
func forecastEnv(t *testing.T, budgets map[string]string, cost float64) (*Service, *recAlerter, *fakeClock) {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	type obj struct {
		kind       core.Kind
		name, spec string
	}
	objs := []obj{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindVendor, "fake-b", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`},
		{core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`},
		{core.KindGroup, "support", `{}`},
		{core.KindOperation, "support.forecast", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
	}
	for name, spec := range budgets {
		objs = append(objs, obj{core.KindBudget, name, spec})
	}
	for _, o := range objs {
		in := core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}

	clock, alerts := &fakeClock{t: forecastNow}, &recAlerter{}
	reg := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	s := New(Options{Store: st, Registry: reg, Clock: clock, Alerter: alerts, Node: "n1"})

	rows := make([]core.CallRow, 0, 7)
	for i := 1; i <= 7; i++ {
		id := core.NewID()
		at := time.Date(2026, 11, 18-i, 12, 0, 0, 0, time.UTC)
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.forecast",
			Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1",
			Status: "ok", CostUSD: cost, CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway})
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	return s, alerts, clock
}

func TestForecastAlertOnce(t *testing.T) {
	const spec = `{"match":{"operation":["support.forecast"]},"limit":100,"window":"total","starts_at":"2026-11-10T10:00:00Z"}`
	s, alerts, clock := forecastEnv(t, map[string]string{"b": spec}, 10)
	if err := s.forecastRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := alerts.Take()
	if len(got) != 1 {
		t.Fatalf("alerts %+v, want one", got)
	}
	var b core.BudgetSpec
	if err := json.Unmarshal([]byte(spec), &b); err != nil {
		t.Fatal(err)
	}
	a, start := got[0], time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	if a.Kind != core.BudgetAlertForecast || a.Project != "demo" || a.Budget != "b" || a.DefHash != b.CountHash() || a.Bucket != "" ||
		!a.WindowStart.Equal(start) || a.Spent != 70 || a.Limit != 100 || a.Metric != core.BudgetUSD || a.Mode != core.BudgetEnforce ||
		a.RunsOutAt == nil || !a.RunsOutAt.Equal(forecastNow.Add(72*time.Hour)) || !a.FiredAt.Equal(forecastNow) {
		t.Errorf("alert %+v, want a forecast alert for b at window %v running out 3 days from now", a, start)
	}

	// The next rounds, a minute apart, fire nothing: the bucket and window already alerted.
	for range 2 {
		clock.add(time.Minute)
		if err := s.forecastRound(context.Background()); err != nil {
			t.Fatal(err)
		}
		if again := alerts.Take(); len(again) != 0 {
			t.Fatalf("a later round fired %+v, want nothing", again)
		}
	}
}

func TestForecastObserveMode(t *testing.T) {
	s, alerts, _ := forecastEnv(t, map[string]string{
		"watch": `{"match":{"operation":["support.forecast"]},"limit":100,"window":"total","starts_at":"2026-11-10T10:00:00Z","mode":"observe"}`,
	}, 10)
	if err := s.forecastRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := alerts.Take(); len(got) != 1 || got[0].Budget != "watch" || got[0].Mode != core.BudgetObserve {
		t.Errorf("alerts %+v, want one forecast alert for watch with mode observe", got)
	}
}

func TestForecastSkipsNotInWindow(t *testing.T) {
	// 7 USD over 7 days leaves 993 of 1000: it runs out long after the month ends.
	s, alerts, _ := forecastEnv(t, map[string]string{"b": `{"match":{"operation":["support.forecast"]},"limit":1000}`}, 1)
	if err := s.forecastRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := alerts.Take(); len(got) != 0 {
		t.Errorf("alerts %+v, want none", got)
	}
}

func TestForecastJobOneProcess(t *testing.T) {
	for _, j := range New(Options{Store: &fakeStore{}}).Jobs() {
		if j.Name == "budget.forecast" {
			if j.Every != 10*time.Minute || j.PerProcess {
				t.Errorf("budget.forecast: every %v, per process %v; want 10m, false", j.Every, j.PerProcess)
			}
			return
		}
	}
	t.Error("no job budget.forecast")
}
