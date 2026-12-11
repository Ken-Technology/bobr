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
	e.counted([]core.CallRow{{CallID: "c1", Vendor: "fake-a", Project: "demo", Trusted: true}}, func(string) map[string]core.BudgetSpec { return nil })
	if _, in := e.amount("demo", testBucket, now); in != 2 {
		t.Fatalf("in flight after one row %g, want 2: the older flight goes first", in)
	}
	if fs := e.flights[k]; len(fs) != 1 || fs[0] != newer {
		t.Fatalf("flights %v, want the newer one", fs)
	}
	// A row of another vendor or call ends nothing.
	e.counted([]core.CallRow{{CallID: "c1", Vendor: "fake-b", Project: "demo", Trusted: true}, {CallID: "c2", Vendor: "fake-a", Project: "demo", Trusted: true}},
		func(string) map[string]core.BudgetSpec { return nil })
	if _, in := e.amount("demo", testBucket, now); in != 2 {
		t.Fatalf("in flight %g, want 2", in)
	}
	e.counted([]core.CallRow{{CallID: "c1", Vendor: "fake-a", Project: "demo", Trusted: true}}, func(string) map[string]core.BudgetSpec { return nil })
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

// TestHoldForASocket: an attempt the realtime route admits holds its money in flight for the socket's life and
// the close wait (AdmitInput.HoldFor), so the budget still counts a socket that is open past the 10 minutes a
// call gets, and drops it only when that hold ends.
func TestHoldForASocket(t *testing.T) {
	e := newEnv(t, map[string]string{"sockets": `{"limit":1,"metric":"calls"}`})
	snap := e.snap(t)
	r := &core.Resolved{Operation: "support.reply", ModelName: "small-1", Model: snap.Models["small-1"]}
	tgt := core.Target{Vendor: "fake-a", Route: core.RouteVendor{Vendor: "fake-a"}}
	hold := time.Hour + 5*time.Second // a socket's default life, and the close wait
	e.s.Admitter().Admit(context.Background(), core.AdmitInput{CallID: "socket", Project: "demo", Resolved: r, Target: tgt, HoldFor: hold})
	inFlight := func() float64 {
		_, in := e.s.exp.amount("demo", bucketKey{budget: "sockets", hash: snap.Budgets["sockets"].CountHash(),
			window: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}, e.clock.Now())
		return in
	}
	e.clock.add(11 * time.Minute)
	if got := inFlight(); got != 1 {
		t.Fatalf("an open socket after 11 minutes: %g in flight, want 1", got)
	}
	e.clock.add(hold - 11*time.Minute - time.Second)
	if got := inFlight(); got != 1 {
		t.Fatalf("just before the hold ends: %g in flight, want 1", got)
	}
	e.clock.add(time.Second)
	if got := inFlight(); got != 0 {
		t.Fatalf("when the hold ends: %g in flight, want 0", got)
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

func TestUntrustedRowKeepsFlight(t *testing.T) {
	// Soft or hard, an enforced budget holds the same money in flight; calls holds 1 with no price data.
	e := newEnv(t, map[string]string{"cap": `{"metric":"calls","limit":10}`})
	snap := e.snap(t)
	e.spend(t, "cap", map[string]float64{})
	r := &core.Resolved{Operation: "support.reply", Group: "support", ModelName: "small-1", Model: snap.Models["small-1"]}
	tgt := core.Target{Project: "demo", Vendor: "fake-a", Route: core.RouteVendor{Vendor: "fake-a"}}
	adm := e.s.Admitter().Admit(context.Background(), core.AdmitInput{CallID: "c1", Project: "demo", Resolved: r, Target: tgt})
	if adm.Refused != nil {
		t.Fatalf("admission refused: %v", adm.Refused)
	}
	now := e.clock.Now()
	k := bucketKey{budget: "cap", hash: snap.Budgets["cap"].CountHash(), window: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}
	_, held := e.s.exp.amount("demo", k, now)
	if held != 1 {
		t.Fatalf("in flight %g after Admit, want the hold of 1", held)
	}
	// Any call key may post a row with a live call's id: an untrusted row ends no flight.
	row := core.CallRow{ID: "r1", CallID: "c1", Project: "demo", Vendor: "fake-a", Operation: "support.reply", Model: "small-1",
		Status: "ok", CostUSD: 0.01, StartedAt: now, Source: core.SourceIngest}
	e.s.counted([]core.CallRow{row})
	if own, in := e.s.exp.amount("demo", k, now); in != held || own != 0 {
		t.Fatalf("after an untrusted row: own %g, in flight %g; want 0 and the hold %g", own, in, held)
	}
	// The gateway's trusted row ends it.
	row.ID, row.Trusted, row.Source = "r2", true, core.SourceGateway
	e.s.counted([]core.CallRow{row})
	if own, in := e.s.exp.amount("demo", k, now); in != 0 || own != 1 {
		t.Fatalf("after the trusted row: own %g, in flight %g; want 1 and 0", own, in)
	}
}

func TestSeqAfterHookPanic(t *testing.T) {
	e := newExposure()
	at := time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)
	spec := core.BudgetSpec{Limit: 10}.Defaults()
	k := bucketKey{budget: "b", hash: spec.CountHash(), window: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}
	row := core.CallRow{CallID: "c1", Project: "demo", Vendor: "fake-a", Status: "ok", Trusted: true, CostUSD: 1, StartedAt: at}
	// Hook call 1 panics in the budget lookup. The store recovers it and has counted the call in its seq.
	func() {
		defer func() { _ = recover() }()
		e.counted([]core.CallRow{row}, func(string) map[string]core.BudgetSpec { panic("registry") })
	}()
	row.CallID = "c2"
	e.counted([]core.CallRow{row}, func(string) map[string]core.BudgetSpec { return map[string]core.BudgetSpec{"b": spec} })
	// A refresh that read at seq 1 does not hold call 2's row.
	e.refreshed("demo", 1)
	if own, _ := e.amount("demo", k, at); own != 1 || len(e.own) != 1 || e.own[0].seq != 2 {
		t.Fatalf("own after refreshed(1) %g, entries %+v; want call 2's 1 at seq 2", own, e.own)
	}
	e.refreshed("demo", 2)
	if own, _ := e.amount("demo", k, at); own != 0 {
		t.Fatalf("own after refreshed(2) %g, want 0", own)
	}
}

// unlisted is a stateStore whose ListProjects answers no project.
type unlisted struct{ *stateStore }

func (unlisted) ListProjects(ctx context.Context) ([]string, error) { return nil, nil }

func TestForgetOwnEntries(t *testing.T) {
	e := newEnv(t, map[string]string{"b": `{"limit":10}`})
	e.spend(t, "b", map[string]float64{})
	count := func() {
		t.Helper()
		id := core.NewID()
		e.s.counted([]core.CallRow{{ID: id, CallID: id, Project: "demo", Vendor: "fake-a", Operation: "support.reply", Model: "small-1",
			Status: "ok", Trusted: true, CostUSD: 1, StartedAt: e.clock.Now()}})
		if len(e.s.exp.own) != 1 {
			t.Fatalf("own entries %+v, want one", e.s.exp.own)
		}
	}

	// A project the refresh no longer lists.
	count()
	e.s.store = unlisted{e.st}
	if err := e.s.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.s.exp.own) != 0 || len(e.s.exp.sums) != 0 {
		t.Fatalf("project not listed: own %+v, sums %v; want none", e.s.exp.own, e.s.exp.sums)
	}

	// A project with no budget left.
	e.s.store = e.st
	e.spend(t, "b", map[string]float64{})
	count()
	e.setBudgets(t, map[string]string{})
	if err := e.s.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.s.exp.own) != 0 || len(e.s.exp.sums) != 0 {
		t.Fatalf("no budget left: own %+v, sums %v; want none", e.s.exp.own, e.s.exp.sums)
	}
}
