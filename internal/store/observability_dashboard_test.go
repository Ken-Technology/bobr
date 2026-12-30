// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// A dashboard's charts come back as written and in their order, a replace rewrites the list, and a view with no
// chart reads back with none.
func TestViewsStoreCharts(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)
	cost := core.DashboardChart{Title: "Cost by model", Type: "line", Span: 2,
		Query: core.QuerySpec{Measures: []string{"cost_usd"}, By: []string{"model"}, Where: "operation:support.*", Window: "7d"}}
	errs := core.DashboardChart{Title: "Error rate", Type: "number", Span: 1, Query: core.QuerySpec{Measures: []string{"error_rate"}}}
	board := core.View{Project: "views-d1", Owner: "ana", Name: "board", Page: "dashboard", Charts: []core.DashboardChart{cost, errs},
		UpdatedAt: at, UpdatedBy: "ana"}
	plain := core.View{Project: "views-d1", Owner: "ana", Name: "plain", Page: "analytics",
		Query: core.QuerySpec{Measures: []string{"calls"}}, UpdatedAt: at, UpdatedBy: "ana"}
	empty := core.View{Project: "views-d1", Owner: "", Name: "empty", Page: "dashboard", UpdatedAt: at, UpdatedBy: "ana"}
	list := func() []core.View {
		t.Helper()
		vs, err := st.ListViews(ctx, "views-d1", "ana")
		if err != nil {
			t.Fatal(err)
		}
		return vs
	}
	for _, v := range []core.View{board, plain, empty} {
		if err := st.PutView(ctx, v); err != nil {
			t.Fatalf("put %s: %v", v.Name, err)
		}
	}
	// The shared one first, then ana's by name.
	if got, want := list(), []core.View{empty, board, plain}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the list:\n got  %+v\n want %+v", got, want)
	}
	// A view with no chart stores an empty list, not null.
	var stored string
	if err := st.Pool().QueryRow(ctx, `SELECT charts::text FROM views WHERE project = 'views-d1' AND name = 'plain'`).Scan(&stored); err != nil || stored != "[]" {
		t.Fatalf("plain's charts column %q %v, want []", stored, err)
	}

	board.Charts = []core.DashboardChart{errs, cost}
	if err := st.PutView(ctx, board); err != nil {
		t.Fatal(err)
	}
	if got := list()[1]; !reflect.DeepEqual(got, board) {
		t.Fatalf("after the reorder %+v, want %+v", got, board)
	}
	board.Charts = nil
	if err := st.PutView(ctx, board); err != nil {
		t.Fatal(err)
	}
	if got := list()[1]; got.Charts != nil {
		t.Fatalf("after the charts were removed: %+v", got.Charts)
	}
}

// A dashboard and a view of one query do not replace each other, and PutViewIfUnchanged writes only over the view
// that was read.
func TestViewsStoreChecksWhatItReplaces(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 30, 0, 123456000, time.UTC)
	errs := core.DashboardChart{Title: "Error rate", Type: "number", Span: 1, Query: core.QuerySpec{Measures: []string{"error_rate"}}}
	board := core.View{Project: "views-d2", Owner: "", Name: "board", Page: "dashboard", Charts: []core.DashboardChart{errs},
		UpdatedAt: at, UpdatedBy: "ana"}
	plain := core.View{Project: "views-d2", Owner: "", Name: "plain", Page: "analytics",
		Query: core.QuerySpec{Measures: []string{"calls"}}, UpdatedAt: at, UpdatedBy: "ana"}
	for _, v := range []core.View{board, plain} {
		if err := st.PutView(ctx, v); err != nil {
			t.Fatalf("put %s: %v", v.Name, err)
		}
	}
	stored := func(name string) core.View {
		t.Helper()
		vs, err := st.ListViews(ctx, "views-d2", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range vs {
			if v.Name == name {
				return v
			}
		}
		t.Fatalf("no view %s in %+v", name, vs)
		return core.View{}
	}
	conflict := func(err error, want string) {
		t.Helper()
		if !errors.Is(err, core.ErrConflict) || err.Error() != want {
			t.Fatalf("got %v, want a conflict: %s", err, want)
		}
	}

	// Neither kind replaces the other, with or without a precondition; the stored view stays as it was.
	over := plain
	over.Name, over.UpdatedAt = "board", at.Add(time.Hour)
	const isBoard = "view board is a dashboard: a view of one query does not replace it; pick another name, or delete the dashboard first"
	conflict(st.PutView(ctx, over), isBoard)
	conflict(st.PutViewIfUnchanged(ctx, over, at), isBoard)
	under := board
	under.Name, under.UpdatedAt = "plain", at.Add(time.Hour)
	const isView = "view plain is a view of the analytics page, not a dashboard: a dashboard does not replace it; pick another name, or delete the view first"
	conflict(st.PutView(ctx, under), isView)
	conflict(st.PutViewIfUnchanged(ctx, under, at), isView)
	if got := stored("board"); !reflect.DeepEqual(got, board) {
		t.Fatalf("the dashboard after the refused writes: %+v", got)
	}
	if got := stored("plain"); !reflect.DeepEqual(got, plain) {
		t.Fatalf("the view after the refused writes: %+v", got)
	}
	// Another owner's view of the name is another view.
	over.Owner = "ana"
	if err := st.PutView(ctx, over); err != nil {
		t.Fatalf("ana's own view named board: %v", err)
	}

	// The precondition is the stored updated_at, to the microsecond.
	next := board
	next.Charts, next.UpdatedAt, next.UpdatedBy = []core.DashboardChart{errs, errs}, at.Add(time.Minute), "bo"
	conflict(st.PutViewIfUnchanged(ctx, next, at.Add(-time.Microsecond)), "view board was changed by another write since it was read")
	if err := st.PutViewIfUnchanged(ctx, next, at); err != nil {
		t.Fatal(err)
	}
	if got := stored("board"); !reflect.DeepEqual(got, next) {
		t.Fatalf("after the write over what was read: %+v, want %+v", got, next)
	}
	// What was read is stale now.
	conflict(st.PutViewIfUnchanged(ctx, board, at), "view board was changed by another write since it was read")
	// It creates no view: one that is gone was deleted since it was read.
	missing := board
	missing.Name = "missing"
	conflict(st.PutViewIfUnchanged(ctx, missing, at), "view missing was deleted since it was read")
	if vs, err := st.ListViews(ctx, "views-d2", ""); err != nil || len(vs) != 2 {
		t.Fatalf("the shared views: %+v %v, want board and plain", vs, err)
	}
}
