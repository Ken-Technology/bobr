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
