// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func span(id, parent string, startMS int) core.SpanRecord {
	return core.SpanRecord{SpanID: id, ParentSpanID: parent, StartedAt: t0.Add(time.Duration(startMS) * time.Millisecond)}
}

func ids(spans []core.SpanRecord) []string {
	out := make([]string, len(spans))
	for i, s := range spans {
		out[i] = s.SpanID
	}
	return out
}

// Children by start time, depth first; an orphan and a second parentless span hang under the root.
func TestOrdered(t *testing.T) {
	in := []core.SpanRecord{
		span("orphan", "gone", 50),
		span("b-child", "b", 30),
		span("second", "", 60),
		span("b", "root", 20),
		span("a", "root", 10),
		span("root", "", 0),
	}
	ordered, depth := traces.Ordered(in)
	if got, want := ids(ordered), []string{"root", "a", "b", "b-child", "orphan", "second"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	if want := []int{0, 1, 1, 2, 1, 1}; !slices.Equal(depth, want) {
		t.Fatalf("depths %v, want %v", depth, want)
	}
	if root, ok := traces.Root(in); !ok || root.SpanID != "root" {
		t.Fatalf("root %q %v", root.SpanID, ok)
	}
	if _, ok := traces.Root(nil); ok {
		t.Fatal("a root of no spans")
	}
	if o, d := traces.Ordered(nil); len(o) != 0 || len(d) != 0 {
		t.Fatalf("no spans: %v %v", o, d)
	}
}

// Two spans that name each other as parent still appear, once each, under the root.
func TestOrderedCycle(t *testing.T) {
	in := []core.SpanRecord{span("x", "y", 10), span("y", "x", 20), span("root", "", 0), span("self", "self", 5)}
	ordered, depth := traces.Ordered(in)
	if got, want := ids(ordered), []string{"root", "self", "x", "y"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	if want := []int{0, 1, 1, 2}; !slices.Equal(depth, want) {
		t.Fatalf("depths %v, want %v", depth, want)
	}
	// Every span in a cycle: the first to start is the root, and each appears once.
	ordered, _ = traces.Ordered([]core.SpanRecord{span("x", "y", 10), span("y", "x", 20)})
	if got := ids(ordered); !slices.Equal(got, []string{"x", "y"}) {
		t.Fatalf("all in a cycle: %v", got)
	}
}

// A chain of 100,000 spans orders without recursion.
func TestOrderedDeepChain(t *testing.T) {
	const n = 100_000
	in := make([]core.SpanRecord, n)
	for i := range n {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf("%016x", i)
		}
		in[n-1-i] = span(fmt.Sprintf("%016x", i+1), parent, i)
	}
	ordered, depth := traces.Ordered(in)
	if len(ordered) != n || depth[n-1] != n-1 || ordered[n-1].SpanID != fmt.Sprintf("%016x", n) {
		t.Fatalf("%d spans, last depth %d", len(ordered), depth[n-1])
	}
}

func TestValidIDs(t *testing.T) {
	for _, c := range []struct {
		id    string
		trace bool
		ok    bool
	}{
		{"0af7651916cd43dd8448eb211c80319c", true, true},
		{"0AF7651916CD43DD8448EB211C80319C", true, false},
		{"0af7651916cd43dd8448eb211c80319", true, false},
		{"00000000000000000000000000000000", true, false},
		{"0af7651916cd43dd8448eb211c80319g", true, false},
		{"b7ad6b7169203331", false, true},
		{"B7AD6B7169203331", false, false},
		{"b7ad6b716920333", false, false},
		{"0000000000000000", false, false},
	} {
		got := traces.ValidSpanID(c.id)
		if c.trace {
			got = traces.ValidTraceID(c.id)
		}
		if got != c.ok {
			t.Errorf("%q: %v, want %v", c.id, got, c.ok)
		}
	}
}

// Each span's parent is its index in Ordered's order: TestOrdered's tree.
func TestParents(t *testing.T) {
	in := []core.SpanRecord{span("orphan", "gone", 50), span("b-child", "b", 30), span("second", "", 60), span("b", "root", 20),
		span("a", "root", 10), span("root", "", 0)}
	ordered, depth := traces.Ordered(in)
	if got, want := traces.Parents(ordered, depth), []int{-1, 0, 0, 2, 0, 0}; !slices.Equal(got, want) {
		t.Fatalf("parents %v, want %v", got, want)
	}
	if got := traces.Parents(nil, nil); len(got) != 0 {
		t.Fatalf("no spans: %v", got)
	}
}
