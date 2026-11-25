// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// alertStore opens a store on a fresh database with project demo.
func alertStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	return st
}

var alertWindow = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

// thresholdAlert is a threshold alert of budget b, bucket tenant=t1, in the March window.
func thresholdAlert(fraction float64) core.BudgetAlert {
	return core.BudgetAlert{Project: "demo", Budget: "b", DefHash: "h1", Bucket: "tenant=t1", WindowStart: alertWindow,
		Kind: core.BudgetAlertThreshold, Fraction: fraction, Spent: 8, Limit: 10, Metric: core.BudgetUSD, Mode: core.BudgetEnforce,
		FiredAt: time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)}
}

func mustClaim(t *testing.T, st *store.PG, a core.BudgetAlert) int64 {
	t.Helper()
	id, claimed, err := st.ClaimAlert(context.Background(), a)
	if err != nil || !claimed || id <= 0 {
		t.Fatalf("claim %+v: id %d, claimed %v, err %v; want a new claim", a, id, claimed, err)
	}
	return id
}

func TestClaimAlertOnce(t *testing.T) {
	ctx := context.Background()
	st := alertStore(t)
	first := mustClaim(t, st, thresholdAlert(0.8))

	if id, claimed, err := st.ClaimAlert(ctx, thresholdAlert(0.8)); err != nil || claimed || id != 0 {
		t.Fatalf("the same alert again: id %d, claimed %v, err %v; want 0, false, nil", id, claimed, err)
	}
	if id := mustClaim(t, st, thresholdAlert(0.5)); id == first {
		t.Fatalf("fraction 0.5 answered the 0.8 claim's id %d", id)
	}
	next := thresholdAlert(0.8)
	next.WindowStart = time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	mustClaim(t, st, next)

	// The same key with other numbers is still the same crossing.
	same := thresholdAlert(0.8)
	same.Spent, same.FiredAt = 9, same.FiredAt.Add(time.Hour)
	if _, claimed, err := st.ClaimAlert(ctx, same); err != nil || claimed {
		t.Fatalf("the same key with other numbers: claimed %v, err %v; want false", claimed, err)
	}
}

func TestClaimAlertConcurrent(t *testing.T) {
	st := alertStore(t)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		claims  int
		failure error
	)
	start := make(chan struct{})
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, claimed, err := st.ClaimAlert(context.Background(), thresholdAlert(0.8))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failure = err
			}
			if claimed {
				claims++
			}
		}()
	}
	close(start)
	wg.Wait()
	if failure != nil || claims != 1 {
		t.Fatalf("10 claims at once: %d claimed, err %v; want exactly 1", claims, failure)
	}
}

func TestMarkAlertDelivered(t *testing.T) {
	ctx := context.Background()
	st := alertStore(t)
	sent := mustClaim(t, st, thresholdAlert(0.8))
	failed := mustClaim(t, st, thresholdAlert(0.5))
	at := time.Date(2026, 3, 11, 12, 0, 5, 0, time.UTC)
	if err := st.MarkAlertDelivered(ctx, sent, &at, "b: timeout"); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkAlertDelivered(ctx, failed, nil, "ops: channel ops does not exist"); err != nil {
		t.Fatal(err)
	}
	alerts, err := st.ListBudgetAlerts(ctx, core.BudgetAlertFilter{Project: "demo"})
	if err != nil || len(alerts) != 2 {
		t.Fatalf("list: %+v %v", alerts, err)
	}
	if a := alerts[1]; a.ID != sent || a.DeliveredAt == nil || !a.DeliveredAt.Equal(at) || a.DeliveryError != "b: timeout" {
		t.Errorf("the sent alert reads %+v, want delivered at %v with error b: timeout", a, at)
	}
	if a := alerts[0]; a.ID != failed || a.DeliveredAt != nil || a.DeliveryError != "ops: channel ops does not exist" {
		t.Errorf("the failed alert reads %+v, want no delivered_at and the error", a)
	}
	if err := st.MarkAlertDelivered(ctx, failed+100, &at, ""); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a missing id answered %v, want ErrNotFound", err)
	}
}

func TestListBudgetAlerts(t *testing.T) {
	ctx := context.Background()
	st := alertStore(t)
	newProject(t, st, "other")
	a1 := mustClaim(t, st, thresholdAlert(0.5))
	exhausted := thresholdAlert(0)
	exhausted.Kind, exhausted.Spent = core.BudgetAlertExhausted, 10
	a2 := mustClaim(t, st, exhausted)
	switched := core.BudgetAlert{Project: "demo", Budget: "c", DefHash: "h2", Bucket: "", WindowStart: alertWindow,
		Kind: core.BudgetAlertSwitched, Spent: 3, Limit: 3, Metric: core.BudgetUSD, Mode: core.BudgetEnforce, Model: "small-2",
		FiredAt: time.Date(2026, 3, 11, 13, 0, 0, 0, time.UTC)}
	a3 := mustClaim(t, st, switched)
	foreign := thresholdAlert(0.5)
	foreign.Project = "other"
	mustClaim(t, st, foreign)

	ids := func(f core.BudgetAlertFilter) []int64 {
		t.Helper()
		f.Project = "demo"
		alerts, err := st.ListBudgetAlerts(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		out := []int64{}
		for _, a := range alerts {
			out = append(out, a.ID)
		}
		return out
	}
	for _, c := range []struct {
		name string
		f    core.BudgetAlertFilter
		want []int64
	}{
		{"all, newest first", core.BudgetAlertFilter{}, []int64{a3, a2, a1}},
		{"budget b", core.BudgetAlertFilter{Budget: "b"}, []int64{a2, a1}},
		{"kind threshold", core.BudgetAlertFilter{Kind: core.BudgetAlertThreshold}, []int64{a1}},
		{"before a3", core.BudgetAlertFilter{Before: a3}, []int64{a2, a1}},
		{"limit 2", core.BudgetAlertFilter{Limit: 2}, []int64{a3, a2}},
		{"no match", core.BudgetAlertFilter{Budget: "none"}, []int64{}},
	} {
		if got := ids(c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: ids %v, want %v", c.name, got, c.want)
		}
	}

	alerts, err := st.ListBudgetAlerts(ctx, core.BudgetAlertFilter{Project: "demo", Kind: core.BudgetAlertSwitched})
	if err != nil || len(alerts) != 1 {
		t.Fatalf("list switched: %+v %v", alerts, err)
	}
	want := switched
	want.ID = a3
	if got := alerts[0]; got.ID != want.ID || got.Project != want.Project || got.Budget != want.Budget || got.DefHash != want.DefHash ||
		got.Bucket != want.Bucket || !got.WindowStart.Equal(want.WindowStart) || got.Kind != want.Kind || got.Fraction != want.Fraction ||
		got.Spent != want.Spent || got.Limit != want.Limit || got.Metric != want.Metric || got.Mode != want.Mode || got.Model != want.Model ||
		!got.FiredAt.Equal(want.FiredAt) || got.DeliveredAt != nil || got.DeliveryError != "" {
		t.Errorf("the switched alert reads\n%+v\nwant\n%+v", got, want)
	}
}
