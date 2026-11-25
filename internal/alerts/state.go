// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package alerts evaluates alert objects: a job reads each alert's measure over its window, moves each series
// through ok, pending and firing, notifies the alert's channels and keeps each series' state and history.
package alerts

import (
	"fmt"
	"math"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The states of a series, and the To of the event that ends a firing.
const (
	StateOK       = "ok"
	StatePending  = "pending"
	StateFiring   = "firing"
	EventResolved = "resolved"
)

// What a step notifies.
const (
	NotifyFiring   = "firing"
	NotifyResolved = "resolved"
)

// DefaultMinCalls is the min_calls of an alert that sets none.
const DefaultMinCalls = 20

// Rule is an alert spec as the state machine reads it.
type Rule struct {
	Op        string  // ">", ">=", "<" or "<="
	Threshold float64 // condition.value
	MinCalls  int64   // fewer calls in the window: no decision
	For       time.Duration
	Repeat    time.Duration // 0: never notify again while firing
	Muted     bool          // muted_until is after now
}

// RuleOf reads the rule of spec at now. for and repeat are duration text DecodeSpec checked; one that does not
// parse is an error.
func RuleOf(spec core.AlertSpec, now time.Time) (Rule, error) {
	r := Rule{Op: spec.Condition.Op, Threshold: spec.Condition.Value, MinCalls: DefaultMinCalls,
		Muted: spec.MutedUntil != nil && spec.MutedUntil.After(now)}
	if spec.MinCalls != nil {
		r.MinCalls = int64(*spec.MinCalls)
	}
	var err error
	if r.For, err = duration("for", spec.For); err != nil {
		return Rule{}, err
	}
	if r.Repeat, err = duration("repeat", spec.Repeat); err != nil {
		return Rule{}, err
	}
	return r, nil
}

// duration parses a duration field; "" is 0.
func duration(field, s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s must be a duration, got %q", field, s)
	}
	return d, nil
}

// Observation is one series' reading in one pass. OK false means no decision: the value was missing.
type Observation struct {
	Value float64
	Calls int64
	OK    bool
}

// Step is what one pass decides for one series.
type Step struct {
	Decided bool             // false: nothing changes, nothing is written, nothing is sent
	State   core.AlertState  // the state to store, when Decided
	Event   *core.AlertEvent // the state change, or nil; the caller fills its Channels
	Notify  string           // NotifyFiring or NotifyResolved when a notification goes out now
	Muted   bool             // a notification was due, but the alert is muted: none goes out
}

// Holds reports whether o meets the rule: at least MinCalls calls and the condition true of the value.
func Holds(r Rule, o Observation) bool {
	if o.Calls < r.MinCalls {
		return false
	}
	switch r.Op {
	case ">":
		return o.Value > r.Threshold
	case ">=":
		return o.Value >= r.Threshold
	case "<":
		return o.Value < r.Threshold
	case "<=":
		return o.Value <= r.Threshold
	}
	return false
}

// Next moves one series by one pass. prev is its stored state; State "" means none, which is ok. With no
// decision (a missing value, or fewer calls than MinCalls) nothing changes.
func Next(prev core.AlertState, r Rule, o Observation, now time.Time) Step {
	if !o.OK || math.IsNaN(o.Value) || math.IsInf(o.Value, 0) || o.Calls < r.MinCalls {
		return Step{}
	}
	from := prev.State
	if from == "" {
		from = StateOK
		prev.State, prev.Since = StateOK, now // a new row
	}
	s := Step{Decided: true, State: prev}
	s.State.Value, s.State.Calls = o.Value, o.Calls
	holds := Holds(r, o)
	to, eventTo, notify := from, "", ""
	switch {
	case from == StateOK && holds && r.For <= 0:
		to, eventTo, notify = StateFiring, StateFiring, NotifyFiring
	case from == StateOK && holds:
		to, eventTo = StatePending, StatePending
	case from == StatePending && holds && now.Sub(prev.Since) >= r.For:
		to, eventTo, notify = StateFiring, StateFiring, NotifyFiring
	case from == StatePending && !holds:
		to, eventTo = StateOK, StateOK
	case from == StateFiring && holds && r.Repeat > 0 && now.Sub(prev.LastNotifiedAt) >= r.Repeat:
		notify = NotifyFiring
	case from == StateFiring && !holds:
		to, eventTo, notify = StateOK, EventResolved, NotifyResolved
	}
	if to != from {
		s.State.State, s.State.Since = to, now
	}
	if eventTo != "" {
		s.Event = &core.AlertEvent{Project: prev.Project, Alert: prev.Alert, Series: prev.Series, From: from, To: eventTo,
			Value: o.Value, Threshold: r.Threshold, At: now, Channels: map[string]string{}}
	}
	switch {
	case notify != "" && r.Muted:
		s.Muted = true
	case notify != "":
		s.Notify = notify
		s.State.LastNotifiedAt = now
	}
	return s
}
