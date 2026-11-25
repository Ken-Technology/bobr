// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestAlertStatesStore(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)

	// Nothing stored yet: empty lists, never nil.
	if states, err := st.AlertStates(ctx, "demo", ""); err != nil || states == nil || len(states) != 0 {
		t.Fatalf("no states: %v %v", states, err)
	}
	if events, err := st.ListAlertEvents(ctx, "demo", "support-errors", 0, 50); err != nil || events == nil || len(events) != 0 {
		t.Fatalf("no events: %v %v", events, err)
	}

	firing := core.AlertState{Project: "demo", Alert: "support-errors", Series: "fake-a", State: "firing", Since: at, Value: 0.8,
		Calls: 10, LastNotifiedAt: at}
	pending := core.AlertState{Project: "demo", Alert: "cost", Series: "", State: "pending", Since: at.Add(-time.Minute), Value: 12.5, Calls: 40}
	first := core.AlertEvent{Project: "demo", Alert: "support-errors", Series: "fake-a", From: "ok", To: "firing", Value: 0.8, Threshold: 0.5,
		At: at, Channels: map[string]string{"hook": "ok", "slack": "channel slack does not exist"}}
	second := core.AlertEvent{Project: "demo", Alert: "cost", Series: "", From: "ok", To: "pending", Value: 12.5, Threshold: 10,
		At: at, Channels: map[string]string{}}
	if err := st.PutAlertStates(ctx, []core.AlertState{firing, pending}, []core.AlertEvent{first, second}); err != nil {
		t.Fatal(err)
	}

	sameState := func(got, want core.AlertState) bool {
		return got.Project == want.Project && got.Alert == want.Alert && got.Series == want.Series && got.State == want.State &&
			got.Since.Equal(want.Since) && got.Value == want.Value && got.Calls == want.Calls && got.LastNotifiedAt.Equal(want.LastNotifiedAt)
	}
	states, err := st.AlertStates(ctx, "demo", "support-errors")
	if err != nil || len(states) != 1 || !sameState(states[0], firing) {
		t.Fatalf("support-errors states: %+v %v", states, err)
	}
	states, err = st.AlertStates(ctx, "demo", "")
	if err != nil || len(states) != 2 || !sameState(states[0], pending) || !sameState(states[1], firing) {
		t.Fatalf("every state, by alert then series: %+v %v", states, err)
	}
	if !states[0].LastNotifiedAt.IsZero() {
		t.Fatalf("a state never notified reads a last_notified_at: %+v", states[0])
	}

	// A second put upserts on (project, alert, series) and keeps the earlier events.
	resolved := firing
	resolved.State, resolved.Since, resolved.Value, resolved.Calls, resolved.LastNotifiedAt = "ok", at.Add(time.Minute), 0.1, 30, at.Add(time.Minute)
	third := core.AlertEvent{Project: "demo", Alert: "support-errors", Series: "fake-a", From: "firing", To: "resolved", Value: 0.1,
		Threshold: 0.5, At: at.Add(time.Minute), Channels: map[string]string{"hook": "ok"}}
	other := core.AlertState{Project: "other", Alert: "support-errors", Series: "fake-a", State: "firing", Since: at}
	if err := st.PutAlertStates(ctx, []core.AlertState{resolved, other}, []core.AlertEvent{third}); err != nil {
		t.Fatal(err)
	}
	states, err = st.AlertStates(ctx, "demo", "support-errors")
	if err != nil || len(states) != 1 || !sameState(states[0], resolved) {
		t.Fatalf("after the upsert: %+v %v", states, err)
	}

	// Events: newest first, with their ids and channels; before pages; limit caps.
	events, err := st.ListAlertEvents(ctx, "demo", "support-errors", 0, 50)
	if err != nil || len(events) != 2 {
		t.Fatalf("support-errors events: %+v %v", events, err)
	}
	newest, oldest := events[0], events[1]
	if newest.ID <= oldest.ID || oldest.ID <= 0 || newest.To != "resolved" || oldest.To != "firing" || oldest.From != "ok" ||
		oldest.Value != 0.8 || oldest.Threshold != 0.5 || !oldest.At.Equal(at) || oldest.Series != "fake-a" || oldest.Project != "demo" ||
		oldest.Alert != "support-errors" || !maps.Equal(oldest.Channels, first.Channels) {
		t.Fatalf("events %+v", events)
	}
	if page, err := st.ListAlertEvents(ctx, "demo", "support-errors", newest.ID, 50); err != nil || len(page) != 1 || page[0].ID != oldest.ID {
		t.Fatalf("before the newest: %+v %v", page, err)
	}
	if page, err := st.ListAlertEvents(ctx, "demo", "support-errors", 0, 1); err != nil || len(page) != 1 || page[0].ID != newest.ID {
		t.Fatalf("limit 1: %+v %v", page, err)
	}
	if costs, err := st.ListAlertEvents(ctx, "demo", "cost", 0, 50); err != nil || len(costs) != 1 || costs[0].Channels == nil ||
		len(costs[0].Channels) != 0 {
		t.Fatalf("cost events: %+v %v", costs, err)
	}

	// Another project reads none of demo's.
	if states, err := st.AlertStates(ctx, "nope", ""); err != nil || len(states) != 0 {
		t.Fatalf("project nope states: %+v %v", states, err)
	}
	if events, err := st.ListAlertEvents(ctx, "other", "support-errors", 0, 50); err != nil || len(events) != 0 {
		t.Fatalf("project other events: %+v %v", events, err)
	}
	if states, err := st.AlertStates(ctx, "other", ""); err != nil || len(states) != 1 || !sameState(states[0], other) {
		t.Fatalf("project other states: %+v %v", states, err)
	}
}

// PutAlertStates is one transaction: when an event cannot be written, the states of the same put are not either, so
// a pass never keeps a new state without the event that records its change.
func TestPutAlertStatesOneTransaction(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	firing := core.AlertState{Project: "demo", Alert: "support-errors", Series: "", State: "firing", Since: at, Value: 0.8, Calls: 10}
	// Postgres refuses a NUL byte in jsonb, so this event's insert fails after the state's upsert ran.
	bad := core.AlertEvent{Project: "demo", Alert: "support-errors", From: "ok", To: "firing", Value: 0.8, Threshold: 0.5, At: at,
		Channels: map[string]string{"hook": "bad\x00answer"}}
	if err := st.PutAlertStates(ctx, []core.AlertState{firing}, []core.AlertEvent{bad}); err == nil {
		t.Fatal("an event Postgres refuses was written")
	}
	if states, err := st.AlertStates(ctx, "demo", ""); err != nil || len(states) != 0 {
		t.Fatalf("states after the failed put: %+v %v; want none", states, err)
	}
	if events, err := st.ListAlertEvents(ctx, "demo", "support-errors", 0, 50); err != nil || len(events) != 0 {
		t.Fatalf("events after the failed put: %+v %v; want none", events, err)
	}
}
