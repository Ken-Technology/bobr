// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

var testBucket = bucketKey{budget: "b", hash: "h", bucket: "", window: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}

func testFlight(until time.Time, amount float64) *flight {
	return &flight{until: until, parts: []flightPart{{key: testBucket, metric: core.BudgetUSD, amount: amount}}}
}

func TestFlightFIFO(t *testing.T) {
	e := newExposure()
	now := time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)
	older, newer := testFlight(now.Add(time.Hour), 1), testFlight(now.Add(time.Hour), 2)
	k := flightKey{callID: "c1", vendor: "fake-a"}
	e.add("demo", k, older)
	e.add("demo", k, newer)
	if _, in := e.amount("demo", testBucket, now); in != 3 {
		t.Fatalf("in flight %g, want 3", in)
	}
	e.counted([]core.CallRow{{CallID: "c1", Vendor: "fake-a", Project: "demo"}}, func(string) map[string]core.BudgetSpec { return nil })
	if _, in := e.amount("demo", testBucket, now); in != 2 {
		t.Fatalf("in flight after one row %g, want 2: the older flight goes first", in)
	}
	if fs := e.flights[k]; len(fs) != 1 || fs[0] != newer {
		t.Fatalf("flights %v, want the newer one", fs)
	}
	// A row of another vendor or call ends nothing.
	e.counted([]core.CallRow{{CallID: "c1", Vendor: "fake-b", Project: "demo"}, {CallID: "c2", Vendor: "fake-a", Project: "demo"}}, func(string) map[string]core.BudgetSpec { return nil })
	if _, in := e.amount("demo", testBucket, now); in != 2 {
		t.Fatalf("in flight %g, want 2", in)
	}
	e.counted([]core.CallRow{{CallID: "c1", Vendor: "fake-a", Project: "demo"}}, func(string) map[string]core.BudgetSpec { return nil })
	if _, in := e.amount("demo", testBucket, now); in != 0 || len(e.flights) != 0 || len(e.sums) != 0 {
		t.Fatalf("in flight %g, flights %v, sums %v: want none left", in, e.flights, e.sums)
	}
}

func TestSettleUSDOnly(t *testing.T) {
	e := newEnv(t, map[string]string{"dollars": `{"limit":10}`, "count": `{"metric":"calls","limit":10}`, "watch": `{"mode":"observe","limit":10}`})
	snap := e.snap(t)
	r := &core.Resolved{Operation: "support.reply", Group: "support", ModelName: "small-1", Model: snap.Models["small-1"]}
	tgt := core.Target{Project: "demo", Vendor: "fake-a", Route: core.RouteVendor{Vendor: "fake-a"}}
	adm := e.s.Admitter().Admit(context.Background(), core.AdmitInput{CallID: "c1", Project: "demo", Resolved: r, Target: tgt})
	if adm.Settle == nil || adm.Refused != nil || adm.Budget != nil {
		t.Fatalf("admission %+v, want a Settle and nothing else", adm)
	}
	now := e.clock.Now()
	view := func(name string) bucketView {
		t.Helper()
		v, err := e.s.view("demo", name, snap.Budgets[name], "", now)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if d, c, w := view("dollars"), view("count"), view("watch"); d.InFlight != 0 || c.InFlight != 1 || w.InFlight != 0 {
		t.Fatalf("held: usd %g, calls %g, observe %g; want 0, 1 (the flat estimate) and 0", d.InFlight, c.InFlight, w.InFlight)
	}
	adm.Settle(0.75)
	if d, c := view("dollars"), view("count"); d.InFlight != 0.75 || c.InFlight != 1 {
		t.Fatalf("settled: usd %g, calls %g; want 0.75 and 1", d.InFlight, c.InFlight)
	}
	// The row ends the flight and counts in its place.
	e.s.counted([]core.CallRow{{ID: "r1", CallID: "c1", Project: "demo", Vendor: "fake-a", Operation: "support.reply", Model: "small-1",
		Status: "ok", Trusted: true, CostUSD: 0.75, StartedAt: now}})
	if d, c := view("dollars"), view("count"); d.InFlight != 0 || d.Counted != 0.75 || c.InFlight != 0 || c.Counted != 1 {
		t.Fatalf("counted: usd %+v, calls %+v", d, c)
	}
}

func TestHoldFor(t *testing.T) {
	for _, c := range []struct{ in, want time.Duration }{
		{0, 10 * time.Minute}, {-time.Second, 10 * time.Minute}, {time.Minute, time.Minute},
		{25 * time.Hour, 25 * time.Hour}, {30 * time.Hour, 25 * time.Hour},
	} {
		if got := holdFor(c.in); got != c.want {
			t.Errorf("holdFor(%v) = %v, want %v", c.in, got, c.want)
		}
	}

	e := newEnv(t, map[string]string{"dollars": `{"limit":10,"metric":"calls"}`})
	snap := e.snap(t)
	r := &core.Resolved{Operation: "support.reply", ModelName: "small-1", Model: snap.Models["small-1"]}
	tgt := core.Target{Vendor: "fake-a", Route: core.RouteVendor{Vendor: "fake-a"}}
	e.s.Admitter().Admit(context.Background(), core.AdmitInput{CallID: "c1", Project: "demo", Resolved: r, Target: tgt})
	e.s.Admitter().Admit(context.Background(), core.AdmitInput{CallID: "c2", Project: "demo", Resolved: r, Target: tgt, HoldFor: 30 * time.Hour})
	start := e.clock.Now()
	inFlight := func(at time.Time) float64 {
		t.Helper()
		_, in := e.s.exp.amount("demo", bucketKey{budget: "dollars", hash: snap.Budgets["dollars"].CountHash(), window: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}, at)
		return in
	}
	if got := inFlight(start.Add(10*time.Minute - time.Second)); got != 2 {
		t.Fatalf("just under 10 minutes: %g in flight, want 2", got)
	}
	if got := inFlight(start.Add(10 * time.Minute)); got != 1 {
		t.Fatalf("at 10 minutes: %g in flight, want 1: the flight held for 0 is gone", got)
	}
	if got := inFlight(start.Add(25*time.Hour - time.Second)); got != 1 {
		t.Fatalf("just under 25 hours: %g in flight, want 1", got)
	}
	if got := inFlight(start.Add(25 * time.Hour)); got != 0 || len(e.s.exp.flights) != 0 {
		t.Fatalf("at 25 hours: %g in flight, flights %v; want none: 30 hours counts as 25", got, e.s.exp.flights)
	}
}

func TestRefreshedDropsBySeq(t *testing.T) {
	e := newExposure()
	at := time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)
	spec := core.BudgetSpec{Limit: 10}.Defaults()
	budgets := func(string) map[string]core.BudgetSpec { return map[string]core.BudgetSpec{"b": spec} }
	k := bucketKey{budget: "b", hash: spec.CountHash(), window: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}
	for i, cost := range []float64{1, 2, 4} { // hook calls 1, 2 and 3
		e.counted([]core.CallRow{{CallID: "c" + string(rune('1'+i)), Project: "demo", Vendor: "fake-a", Status: "ok", Trusted: true, CostUSD: cost, StartedAt: at}}, budgets)
	}
	if own, _ := e.amount("demo", k, at); own != 7 {
		t.Fatalf("own %g, want 7", own)
	}
	e.refreshed("other", 3) // another project's refresh drops none of demo's entries
	if own, _ := e.amount("demo", k, at); own != 7 {
		t.Fatalf("own after another project's refresh %g, want 7", own)
	}
	e.refreshed("demo", 2)
	if own, _ := e.amount("demo", k, at); own != 4 || len(e.own) != 1 || e.own[0].seq != 3 {
		t.Fatalf("own after refreshed(2) %g, entries %+v; want call 3's 4", own, e.own)
	}
	e.refreshed("demo", 3)
	if own, _ := e.amount("demo", k, at); own != 0 || len(e.sums) != 0 {
		t.Fatalf("own after refreshed(3) %g, sums %v; want none", own, e.sums)
	}
}
