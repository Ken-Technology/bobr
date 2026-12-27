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

func TestViewsStore(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)
	view := func(owner, name string, q core.QuerySpec) core.View {
		return core.View{Project: "views-p1", Owner: owner, Name: name, Page: "analytics", Query: q, UpdatedAt: at, UpdatedBy: "ana"}
	}
	calls := core.QuerySpec{Measures: []string{"calls"}, By: []string{"vendor"}}
	for _, v := range []core.View{
		view("ana", "zeta", calls),
		view("", "team", calls),
		view("bob", "bobs", calls),
		view("ana", "alpha", core.QuerySpec{Measures: []string{"cost_usd"}, Window: "24h"}),
	} {
		if err := st.PutView(ctx, v); err != nil {
			t.Fatalf("put %s/%s: %v", v.Owner, v.Name, err)
		}
	}
	names := func(owner string) []string {
		t.Helper()
		vs, err := st.ListViews(ctx, "views-p1", owner)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, v := range vs {
			out = append(out, v.Owner+"/"+v.Name)
		}
		return out
	}
	if got, want := names("ana"), []string{"/team", "ana/alpha", "ana/zeta"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ana's list %q, want %q", got, want)
	}
	if got, want := names(""), []string{"/team"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the shared list %q, want %q", got, want)
	}

	// Names sort by byte ('-' < '.' < '0' < '_' < 'l'), whatever the database's collation: a locale collation that
	// skips punctuation would put a0 first.
	for _, name := range []string{"a_b", "a0", "a.b", "a-b"} {
		if err := st.PutView(ctx, core.View{Project: "views-p3", Owner: "ana", Name: name, Page: "analytics", Query: calls,
			UpdatedAt: at, UpdatedBy: "ana"}); err != nil {
			t.Fatal(err)
		}
	}
	sorted, err := st.ListViews(ctx, "views-p3", "ana")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range sorted {
		got = append(got, v.Name)
	}
	if want := []string{"a-b", "a.b", "a0", "a_b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the names sort %q, want %q", got, want)
	}

	// Putting an existing key replaces its page and query; the query comes back as written.
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	q := core.QuerySpec{Measures: []string{"errors", "calls"}, By: []string{"operation", "model"}, Where: "vendor:fake-a",
		Since: since, Interval: "day", Limit: 5}
	v := view("ana", "zeta", q)
	v.Page, v.UpdatedAt, v.UpdatedBy = "calls", at.Add(time.Hour), "bob"
	if err := st.PutView(ctx, v); err != nil {
		t.Fatal(err)
	}
	vs, err := st.ListViews(ctx, "views-p1", "ana")
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 3 || !reflect.DeepEqual(vs[2], v) {
		t.Fatalf("after the replace: %+v, want the last to be %+v", vs, v)
	}
	if vs[1].Query.Window != "24h" {
		t.Fatalf("alpha's window %q, want 24h", vs[1].Query.Window)
	}

	if err := st.DeleteView(ctx, "views-p1", "ana", "zeta"); err != nil {
		t.Fatal(err)
	}
	if got, want := names("ana"), []string{"/team", "ana/alpha"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after the delete %q, want %q", got, want)
	}
	err = st.DeleteView(ctx, "views-p1", "ana", "zeta")
	if !errors.Is(err, core.ErrNotFound) || err.Error() != "view zeta not found" {
		t.Fatalf("a second delete: %v, want not found", err)
	}
	// The shared team is not bob's own: deleting it as bob's deletes nothing, and says whose it is.
	if err := st.DeleteView(ctx, "views-p1", "bob", "team"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("delete team as bob's own: %v, want a conflict", err)
	}
	if got, want := names("bob"), []string{"/team", "bob/bobs"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after the refused delete %q, want %q", got, want)
	}

	other, err := st.ListViews(ctx, "views-p2", "ana")
	if err != nil || other == nil || len(other) != 0 {
		t.Fatalf("another project: %v %v, want an empty list", other, err)
	}
}
