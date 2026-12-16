// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func sameCircuits(a, b []core.OpenCircuit) bool {
	return slices.EqualFunc(a, b, func(x, y core.OpenCircuit) bool {
		return x.Model == y.Model && x.Vendor == y.Vendor && x.Until.Equal(y.Until) && x.Trial == y.Trial
	})
}

// TestOpen: Open lists a project's open circuits on the operator's key, by vendor with the vendor's own first, says
// when a route circuit's wait is over, and drops a vendor circuit once its wait passes and a route circuit once a try
// closes it. A tenant key's circuits and another project's are left out.
func TestOpen(t *testing.T) {
	c := newClock()
	g := newGate(c)
	start := c.Now()
	if got := g.Open("demo"); got == nil || len(got) != 0 {
		t.Fatalf("nothing open: %#v, want an empty list", got)
	}

	open(t, g, target("fake-a"))
	tenant, other := target("fake-a"), target("fake-a")
	tenant.Route.Credential = "k1"
	other.Project = "other"
	open(t, g, tenant)
	open(t, g, other)
	if r := try(t, g, target("fake-b"), fail(core.ErrBilling)); r != nil {
		t.Fatal(r)
	}
	want := []core.OpenCircuit{
		{Model: "small-1", Vendor: "fake-a", Until: start.Add(30 * time.Second)},
		{Vendor: "fake-b", Until: start.Add(5 * time.Minute)},
	}
	if got := g.Open("demo"); !sameCircuits(got, want) {
		t.Fatalf("open: %+v, want %+v", got, want)
	}

	c.Add(30 * time.Second)
	want[0].Trial = true
	if got := g.Open("demo"); !sameCircuits(got, want) {
		t.Fatalf("after the cool-down: %+v, want %+v", got, want)
	}

	c.Add(5 * time.Minute)
	if got := g.Open("demo"); !sameCircuits(got, want[:1]) {
		t.Fatalf("after the vendor's wait: %+v, want only fake-a's trial", got)
	}
	if r := try(t, g, target("fake-a"), nil); r != nil {
		t.Fatal(r)
	}
	if got := g.Open("demo"); len(got) != 0 {
		t.Fatalf("after a good trial: %+v, want none", got)
	}
}

// TestOpenOrder: a vendor's own circuit comes before its models', and its models' come by name.
func TestOpenOrder(t *testing.T) {
	c := newClock()
	g := newGate(c)
	start := c.Now()
	small, large, embed := target("fake-a"), target("fake-a"), target("fake-a")
	large.Model, embed.Model = "large-1", "embed-1"
	open(t, g, small)
	open(t, g, large)
	if r := try(t, g, embed, fail(core.ErrAuth)); r != nil {
		t.Fatal(r)
	}
	want := []core.OpenCircuit{
		{Vendor: "fake-a", Until: start.Add(5 * time.Minute)},
		{Model: "large-1", Vendor: "fake-a", Until: start.Add(30 * time.Second)},
		{Model: "small-1", Vendor: "fake-a", Until: start.Add(30 * time.Second)},
	}
	if got := g.Open("demo"); !sameCircuits(got, want) {
		t.Fatalf("open: %+v, want %+v", got, want)
	}
}

// TestOpenFollowsTheTrial: a circuit whose trial is in flight still says Trial, a failed trial lists it again with
// its new wait, and a rate limit's own wait is the circuit's end from the moment it opens.
func TestOpenFollowsTheTrial(t *testing.T) {
	c := newClock()
	g := newGate(c)
	start := c.Now()
	a := target("fake-a")
	open(t, g, a)
	c.Add(30 * time.Second)
	done := allow(t, g, a) // the trial, in flight
	want := []core.OpenCircuit{{Model: "small-1", Vendor: "fake-a", Until: start.Add(30 * time.Second), Trial: true}}
	if got := g.Open("demo"); !sameCircuits(got, want) {
		t.Fatalf("trial in flight: %+v, want %+v", got, want)
	}
	c.Add(2 * time.Second)
	done(core.Usage{}, fail(core.ErrServer))
	want = []core.OpenCircuit{{Model: "small-1", Vendor: "fake-a", Until: start.Add(62 * time.Second)}}
	if got := g.Open("demo"); !sameCircuits(got, want) {
		t.Fatalf("after a failed trial: %+v, want %+v", got, want)
	}

	b := target("fake-b")
	if r := try(t, g, b, &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: 10 * time.Second}); r != nil {
		t.Fatal(r)
	}
	want = append(want, core.OpenCircuit{Model: "small-1", Vendor: "fake-b", Until: c.Now().Add(10 * time.Second)})
	if got := g.Open("demo"); !sameCircuits(got, want) {
		t.Fatalf("after a 429 with a wait: %+v, want %+v", got, want)
	}
}

// TestOpenChangesNothing: listing the circuits only reads them. The trial a cool-down earned is still the next
// call's after Open, and a vendor circuit CloseVendor ended is no longer listed.
func TestOpenChangesNothing(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	open(t, g, a)
	if r := try(t, g, target("fake-b"), fail(core.ErrBilling)); r != nil {
		t.Fatal(r)
	}
	c.Add(30 * time.Second)
	for range 3 {
		if got := g.Open("demo"); len(got) != 2 || !got[0].Trial {
			t.Fatalf("open: %+v, want fake-a's trial and fake-b's own", got)
		}
	}
	done := allow(t, g, a) // Open took no trial: this call is it
	wantRefused(t, try(t, g, a, nil), core.ErrCircuitOpen, time.Second)
	done(core.Usage{}, nil)

	g.CloseVendor("demo", "fake-b", "")
	if got := g.Open("demo"); len(got) != 0 {
		t.Fatalf("after a good trial and CloseVendor: %+v, want none", got)
	}
	if got := g.Open("nobody"); got == nil || len(got) != 0 {
		t.Fatalf("a project with no entries: %#v, want an empty list", got)
	}
}
