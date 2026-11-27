// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestMovesRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 23, 14, 5, 0, 0, time.UTC)
	delta := 0.5
	route := []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-2", Weight: 2}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2"}}},
	}
	add := func(family, to string, at time.Time) core.Move {
		t.Helper()
		m, err := st.AddMove(ctx, core.Move{Project: "demo", Family: family, ChangeID: 7, FromModel: "swift-2", ToModel: to,
			ToCatalog: "acme/" + to, Trigger: "catalog", TemplateRoute: route,
			Predicted: core.Estimate{From: "swift-2", To: to, DeltaMonthlyUSD: &delta, Basis: "20 calls over 1 day on 1 operation"},
			Status:    "moved", CreatedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		if m.ID == 0 {
			t.Fatal("AddMove returned no id")
		}
		return m
	}
	first := add("swift", "swift-3", t0)
	other := add("other", "quill-2", t0.Add(time.Minute))
	second := add("swift", "swift-4", t0.Add(2*time.Minute))

	got, err := st.ListMoves(ctx, "demo", "swift")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != second.ID || got[1].ID != first.ID {
		t.Fatalf("ListMoves(demo, swift) = %+v, want the two swift moves, newest first", got)
	}
	m := got[1]
	if !reflect.DeepEqual(m.TemplateRoute, route) || !m.CreatedAt.Equal(t0) || m.CreatedAt.Location() != time.UTC {
		t.Errorf("read back route %+v at %v", m.TemplateRoute, m.CreatedAt)
	}
	if m.Predicted.DeltaMonthlyUSD == nil || *m.Predicted.DeltaMonthlyUSD != 0.5 || m.Predicted.Basis != "20 calls over 1 day on 1 operation" {
		t.Errorf("read back predicted %+v", m.Predicted)
	}
	if m.Evals == nil || len(m.Evals) != 0 || m.Measured != nil || m.MeasuredAt != nil || m.Status != "moved" || m.Trigger != "catalog" ||
		m.ChangeID != 7 || m.ToCatalog != "acme/swift-3" {
		t.Errorf("read back %+v", m)
	}
	if b, _ := json.Marshal(m); !json.Valid(b) || !strings.Contains(string(b), `"evals":[]`) || !strings.Contains(string(b), `"measured":null`) {
		t.Errorf("JSON %s, want evals [] and measured null", b)
	}
	if all, err := st.ListMoves(ctx, "demo", ""); err != nil || len(all) != 3 || all[1].ID != other.ID {
		t.Errorf("ListMoves(demo, \"\") = %+v %v, want all three", all, err)
	}
	if none, err := st.ListMoves(ctx, "nobody", ""); err != nil || none == nil || len(none) != 0 {
		t.Errorf("ListMoves of another project = %#v %v, want []", none, err)
	}

	measuredAt := t0.Add(7 * 24 * time.Hour)
	first.Status, first.Measured, first.MeasuredAt = "reverted", json.RawMessage(`{"delta_monthly_usd":0.4}`), &measuredAt
	first.Evals = []core.CompareResult{{ID: "run-1", Operation: "support.reply", Cases: 12, Done: true}}
	if err := st.UpdateMove(ctx, first); err != nil {
		t.Fatal(err)
	}
	got, _ = st.ListMoves(ctx, "demo", "swift")
	m = got[1]
	if m.Status != "reverted" || len(m.Evals) != 1 || m.Evals[0].ID != "run-1" || m.Evals[0].Cases != 12 || !m.Evals[0].Done ||
		m.MeasuredAt == nil || !m.MeasuredAt.Equal(measuredAt) || string(m.Measured) != `{"delta_monthly_usd": 0.4}` {
		t.Errorf("after UpdateMove: %+v (measured %s)", m, m.Measured)
	}

	err = st.UpdateMove(ctx, core.Move{ID: 9999, Project: "demo", Status: "moved"})
	if !errors.Is(err, core.ErrNotFound) || errors.Is(err, store.ErrNotBuilt) || err.Error() != "move 9999 does not exist" {
		t.Errorf("UpdateMove of an unknown id: %v, want not found", err)
	}
	other.Project = "nobody"
	if err := st.UpdateMove(ctx, other); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("UpdateMove of another project's move: %v, want not found", err)
	}
}

// Writers of a move read the row, then write all of it: a write from an older read never undoes a newer one.
func TestUpdateMoveOnlyGoesForward(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 23, 14, 5, 0, 0, time.UTC)
	running := []core.CompareResult{{ID: "run-1", Operation: "support.reply", Cases: 12}, {ID: "run-2", Operation: "triage", Cases: 5}}
	stale, err := st.AddMove(ctx, core.Move{Project: "demo", Family: "swift", FromModel: "swift-2", ToModel: "swift-3",
		ToCatalog: "acme/swift-3", Trigger: "catalog", Status: "moved", Evals: running, CreatedAt: t0})
	if err != nil {
		t.Fatal(err)
	}
	read := func() core.Move {
		t.Helper()
		moves, err := st.ListMoves(ctx, "demo", "swift")
		if err != nil || len(moves) != 1 {
			t.Fatalf("ListMoves = %+v %v", moves, err)
		}
		return moves[0]
	}
	write := func(m core.Move) {
		t.Helper()
		if err := st.UpdateMove(ctx, m); err != nil {
			t.Fatal(err)
		}
	}

	// A poll ends run-1, a revert lands, then the measure writes.
	polled := read()
	polled.Evals = []core.CompareResult{{ID: "run-1", Operation: "support.reply", Cases: 12, Done: true}, running[1]}
	write(polled)
	reverted := read()
	reverted.Status = "reverted"
	write(reverted)
	at := t0.Add(7 * 24 * time.Hour)
	measured := read()
	measured.Measured, measured.MeasuredAt = json.RawMessage(`{"delta_monthly_usd": 0.4}`), &at
	write(measured)

	// Every writer that read before them writes again.
	write(stale)
	polled.Evals = polled.Evals[1:] // a writer that lacks run-1
	write(polled)

	got := read()
	if got.Status != "reverted" {
		t.Errorf("status %q, want reverted: a revert is never undone", got.Status)
	}
	if string(got.Measured) != `{"delta_monthly_usd": 0.4}` || got.MeasuredAt == nil || !got.MeasuredAt.Equal(at) {
		t.Errorf("measured %s at %v, want the measure kept", got.Measured, got.MeasuredAt)
	}
	want := []core.CompareResult{{ID: "run-2", Operation: "triage", Cases: 5}, {ID: "run-1", Operation: "support.reply", Cases: 12, Done: true}}
	if !reflect.DeepEqual(got.Evals, want) {
		t.Errorf("evals %+v, want %+v: an ended compare is never set back to running or dropped", got.Evals, want)
	}

	// A compare still running moves on to its end.
	got.Evals[0].Error = "run run-2 does not exist"
	write(got)
	if again := read(); again.Evals[0].Error == "" {
		t.Errorf("evals %+v, want run-2 lost", again.Evals)
	}
}

func TestNoticeAddAndHas(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 23, 14, 5, 0, 0, time.UTC)
	n, err := st.AddNotice(ctx, core.Notice{Project: "demo", Type: "family.waiting", Subject: "family:swift:acme/swift-3",
		Text: "swift waits", Data: json.RawMessage(`{"family":"swift"}`), CreatedAt: t0, Delivery: "off"})
	if err != nil {
		t.Fatal(err)
	}
	if n.ID == 0 || n.Project != "demo" || n.Type != "family.waiting" || n.Text != "swift waits" || !n.CreatedAt.Equal(t0) ||
		n.Delivery != "off" || n.Deliveries != nil || !n.NextAttemptAt.IsZero() {
		t.Fatalf("AddNotice = %+v", n)
	}
	pending, err := st.AddNotice(ctx, core.Notice{Project: "demo", Type: "family.moved", Subject: "family:swift", Text: "moved",
		CreatedAt: t0, Delivery: "pending", Deliveries: map[string]core.NoticeDelivery{"ops": {State: "pending"}}, NextAttemptAt: t0})
	if err != nil {
		t.Fatal(err)
	}
	if pending.ID <= n.ID || pending.Deliveries["ops"].State != "pending" || !pending.NextAttemptAt.Equal(t0) {
		t.Fatalf("AddNotice pending = %+v", pending)
	}
	if got, err := st.GetNotice(ctx, "demo", n.ID); err != nil || got.ID != n.ID || got.Subject != n.Subject {
		t.Fatalf("GetNotice = %+v %v", got, err)
	}

	for _, c := range []struct {
		project, typ, subject string
		want                  bool
	}{
		{"demo", "family.waiting", "family:swift:acme/swift-3", true},
		{"demo", "family.waiting", "family:swift:acme/swift-4", false},
		{"demo", "family.held", "family:swift:acme/swift-3", false},
		{"other", "family.waiting", "family:swift:acme/swift-3", false},
	} {
		got, err := st.HasNotice(ctx, c.project, c.typ, c.subject)
		if err != nil || got != c.want {
			t.Errorf("HasNotice(%s, %s, %s) = %v %v, want %v", c.project, c.typ, c.subject, got, err, c.want)
		}
	}
}
