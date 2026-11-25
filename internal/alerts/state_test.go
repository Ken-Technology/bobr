// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package alerts

import (
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

var t0 = time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)

// rule is an alert over 0.5 with min_calls 5, firing at once, never repeating.
func rule() Rule {
	return Rule{Op: ">", Threshold: 0.5, MinCalls: 5}
}

func seen(value float64, calls int64) Observation {
	return Observation{Value: value, Calls: calls, OK: true}
}

func stored(state string, since time.Time) core.AlertState {
	return core.AlertState{Project: "demo", Alert: "support-errors", Series: "fake-a", State: state, Since: since, Value: 0.9, Calls: 9}
}

// none is a series with no stored state.
func none() core.AlertState {
	return core.AlertState{Project: "demo", Alert: "support-errors", Series: "fake-a"}
}

func wantEvent(t *testing.T, s Step, from, to string, value float64, at time.Time) {
	t.Helper()
	e := s.Event
	if e == nil {
		t.Fatalf("no event, want %s to %s", from, to)
	}
	if e.From != from || e.To != to || e.Value != value || e.Threshold != 0.5 || !e.At.Equal(at) ||
		e.Project != "demo" || e.Alert != "support-errors" || e.Series != "fake-a" {
		t.Fatalf("event %+v, want %s to %s at %v with value %v", *e, from, to, at, value)
	}
}

func TestOKToPendingThenFiring(t *testing.T) {
	r := rule()
	r.For = 2 * time.Minute
	s := Next(none(), r, seen(0.8, 10), t0)
	if !s.Decided || s.State.State != StatePending || !s.State.Since.Equal(t0) || s.Notify != "" || s.Muted {
		t.Fatalf("ok and holds with for 2m: %+v", s)
	}
	wantEvent(t, s, StateOK, StatePending, 0.8, t0)
	if s.State.Value != 0.8 || s.State.Calls != 10 || !s.State.LastNotifiedAt.IsZero() {
		t.Fatalf("pending state %+v", s.State)
	}

	// Still holding, but for has not passed: no change, no event.
	s = Next(s.State, r, seen(0.7, 12), t0.Add(time.Minute))
	if !s.Decided || s.State.State != StatePending || !s.State.Since.Equal(t0) || s.Event != nil || s.Notify != "" {
		t.Fatalf("pending after 1m: %+v", s)
	}
	if s.State.Value != 0.7 || s.State.Calls != 12 {
		t.Fatalf("pending after 1m keeps the new value and calls: %+v", s.State)
	}

	// for has passed: firing, with a notification.
	at := t0.Add(2 * time.Minute)
	s = Next(s.State, r, seen(0.9, 14), at)
	if s.State.State != StateFiring || !s.State.Since.Equal(at) || s.Notify != NotifyFiring || !s.State.LastNotifiedAt.Equal(at) {
		t.Fatalf("pending after for: %+v", s)
	}
	wantEvent(t, s, StatePending, StateFiring, 0.9, at)
}

func TestForZeroFiresAtOnce(t *testing.T) {
	s := Next(none(), rule(), seen(0.8, 10), t0)
	if s.State.State != StateFiring || s.Notify != NotifyFiring || !s.State.Since.Equal(t0) || !s.State.LastNotifiedAt.Equal(t0) {
		t.Fatalf("ok and holds with for 0: %+v", s)
	}
	wantEvent(t, s, StateOK, StateFiring, 0.8, t0)

	// A stored ok state fires the same way.
	s = Next(stored(StateOK, t0.Add(-time.Hour)), rule(), seen(0.8, 10), t0)
	if s.State.State != StateFiring || s.Notify != NotifyFiring {
		t.Fatalf("stored ok and holds: %+v", s)
	}
	wantEvent(t, s, StateOK, StateFiring, 0.8, t0)
}

func TestPendingBackToOK(t *testing.T) {
	r := rule()
	r.For = 5 * time.Minute
	s := Next(stored(StatePending, t0.Add(-time.Minute)), r, seen(0.1, 10), t0)
	if s.State.State != StateOK || !s.State.Since.Equal(t0) || s.Notify != "" {
		t.Fatalf("pending and not holds: %+v", s)
	}
	wantEvent(t, s, StatePending, StateOK, 0.1, t0)
}

func TestFiringResolves(t *testing.T) {
	prev := stored(StateFiring, t0.Add(-time.Hour))
	prev.LastNotifiedAt = t0.Add(-time.Hour)
	s := Next(prev, rule(), seen(0.2, 30), t0)
	if s.State.State != StateOK || !s.State.Since.Equal(t0) || s.Notify != NotifyResolved || !s.State.LastNotifiedAt.Equal(t0) {
		t.Fatalf("firing and not holds: %+v", s)
	}
	wantEvent(t, s, StateFiring, EventResolved, 0.2, t0)
}

func TestRepeat(t *testing.T) {
	r := rule()
	r.Repeat = 4 * time.Hour
	since := t0.Add(-5 * time.Hour)
	prev := stored(StateFiring, since)
	prev.LastNotifiedAt = t0.Add(-4*time.Hour + time.Second)

	// One second before repeat: nothing to send, no event.
	s := Next(prev, r, seen(0.8, 10), t0)
	if !s.Decided || s.State.State != StateFiring || s.Notify != "" || s.Event != nil || !s.State.Since.Equal(since) ||
		!s.State.LastNotifiedAt.Equal(prev.LastNotifiedAt) {
		t.Fatalf("firing before repeat: %+v", s)
	}

	// At repeat: notify again, still no event, and the state keeps its since.
	at := t0.Add(time.Second)
	s = Next(prev, r, seen(0.8, 10), at)
	if s.State.State != StateFiring || s.Notify != NotifyFiring || s.Event != nil || !s.State.Since.Equal(since) ||
		!s.State.LastNotifiedAt.Equal(at) {
		t.Fatalf("firing at repeat: %+v", s)
	}

	// Without repeat, firing never notifies again.
	s = Next(prev, rule(), seen(0.8, 10), t0.Add(48*time.Hour))
	if s.Notify != "" || s.Event != nil {
		t.Fatalf("firing without repeat: %+v", s)
	}
}

func TestFewCallsChangeNothing(t *testing.T) {
	r := rule()
	r.Repeat = time.Minute
	for _, prev := range []core.AlertState{none(), stored(StateOK, t0.Add(-time.Hour)), stored(StatePending, t0.Add(-time.Hour)),
		stored(StateFiring, t0.Add(-time.Hour))} {
		for _, o := range []Observation{seen(0.9, 4), seen(0.1, 4), seen(0.1, 0)} {
			if s := Next(prev, r, o, t0); s.Decided || s.Event != nil || s.Notify != "" || s.Muted {
				t.Errorf("state %q with %d calls: %+v, want no decision", prev.State, o.Calls, s)
			}
		}
	}
	// Exactly min_calls decides.
	if s := Next(none(), r, seen(0.9, 5), t0); !s.Decided || s.State.State != StateFiring {
		t.Fatalf("five calls with min_calls 5: %+v", s)
	}
	// min_calls 0 decides on no calls at all.
	if s := Next(none(), Rule{Op: "<", Threshold: 1}, seen(0, 0), t0); !s.Decided || s.State.State != StateFiring {
		t.Fatalf("no calls with min_calls 0 and < 1: %+v", s)
	}
}

func TestMinCallsDefault(t *testing.T) {
	spec := core.AlertSpec{Measure: "errors", Window: "5m", Condition: core.Condition{Op: ">", Value: 0.5}}
	r, err := RuleOf(spec, t0)
	if err != nil {
		t.Fatal(err)
	}
	if r.MinCalls != 20 {
		t.Fatalf("absent min_calls: %d, want 20", r.MinCalls)
	}
	if s := Next(none(), r, seen(0.9, 19), t0); s.Decided {
		t.Fatalf("19 calls with the default min_calls: %+v", s)
	}
	if s := Next(none(), r, seen(0.9, 20), t0); s.State.State != StateFiring {
		t.Fatalf("20 calls with the default min_calls: %+v", s)
	}
	zero := 0
	spec.MinCalls = &zero
	spec.For, spec.Repeat = "2m", "4h"
	if r, err = RuleOf(spec, t0); err != nil || r.MinCalls != 0 || r.For != 2*time.Minute || r.Repeat != 4*time.Hour {
		t.Fatalf("RuleOf: %+v %v", r, err)
	}
	spec.For = "soon"
	if _, err := RuleOf(spec, t0); err == nil {
		t.Fatal("for soon: no error")
	}
}

func TestNoDecision(t *testing.T) {
	prev := stored(StateFiring, t0.Add(-time.Hour))
	for _, o := range []Observation{{Calls: 50}, {Value: math.NaN(), Calls: 50, OK: true}, {Value: math.Inf(1), Calls: 50, OK: true}} {
		if s := Next(prev, rule(), o, t0); s.Decided || s.Event != nil || s.Notify != "" {
			t.Errorf("observation %+v: %+v, want no decision", o, s)
		}
	}
}

func TestConditionOps(t *testing.T) {
	for _, c := range []struct {
		op    string
		value float64
		want  bool
	}{
		{">", 0.6, true}, {">", 0.5, false}, {">=", 0.5, true}, {">=", 0.4, false},
		{"<", 0.4, true}, {"<", 0.5, false}, {"<=", 0.5, true}, {"<=", 0.6, false}, {"!=", 0.1, false},
	} {
		if got := Holds(Rule{Op: c.op, Threshold: 0.5}, seen(c.value, 1)); got != c.want {
			t.Errorf("%v %s 0.5: %v, want %v", c.value, c.op, got, c.want)
		}
	}
}

func TestMuted(t *testing.T) {
	r := rule()
	r.Muted = true
	s := Next(none(), r, seen(0.8, 10), t0)
	if s.State.State != StateFiring || s.Notify != "" || !s.Muted || !s.State.LastNotifiedAt.IsZero() {
		t.Fatalf("muted, ok and holds: %+v", s)
	}
	wantEvent(t, s, StateOK, StateFiring, 0.8, t0)

	prev := stored(StateFiring, t0.Add(-time.Hour))
	prev.LastNotifiedAt = t0.Add(-time.Hour)
	s = Next(prev, r, seen(0.1, 10), t0)
	if s.State.State != StateOK || s.Notify != "" || !s.Muted || !s.State.LastNotifiedAt.Equal(prev.LastNotifiedAt) {
		t.Fatalf("muted, firing and not holds: %+v", s)
	}
	wantEvent(t, s, StateFiring, EventResolved, 0.1, t0)

	// A repeat that falls due while muted is not sent and leaves no event.
	r.Repeat = time.Minute
	s = Next(prev, r, seen(0.9, 10), t0)
	if s.State.State != StateFiring || s.Notify != "" || s.Event != nil || !s.State.LastNotifiedAt.Equal(prev.LastNotifiedAt) {
		t.Fatalf("muted repeat: %+v", s)
	}

	// RuleOf mutes only while muted_until is after now.
	until := t0.Add(time.Hour)
	spec := core.AlertSpec{Measure: "errors", Window: "5m", Condition: core.Condition{Op: ">", Value: 0.5}, MutedUntil: &until}
	if r, _ := RuleOf(spec, t0); !r.Muted {
		t.Fatal("muted_until an hour ahead: not muted")
	}
	if r, _ := RuleOf(spec, until); r.Muted {
		t.Fatal("muted_until now: still muted")
	}
}
