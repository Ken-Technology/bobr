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
