// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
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
