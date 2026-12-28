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

// PutViewIfAbsent only creates: a view of that owner and name that is stored, whatever its kind, is not replaced.
// So a client that makes a new dashboard never empties one someone else stored under the name meanwhile.
func TestViewsStorePutIfAbsent(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)
	chart := core.DashboardChart{Title: "Calls", Type: "line", Span: 1, Query: core.QuerySpec{Measures: []string{"calls"}}}
	theirs := core.View{Project: "views-a1", Owner: "", Name: "team-board", Page: "dashboard",
		Charts: []core.DashboardChart{chart, chart}, UpdatedAt: at, UpdatedBy: "bo"}
	if err := st.PutViewIfAbsent(ctx, theirs); err != nil {
		t.Fatalf("create a view that is not stored: %v", err)
	}
	const exists = "view team-board exists already: a write with expected_absent only creates; read the view, or pick another name"
	mine := core.View{Project: "views-a1", Owner: "", Name: "team-board", Page: "dashboard", UpdatedAt: at.Add(time.Hour), UpdatedBy: "ana"}
	if err := st.PutViewIfAbsent(ctx, mine); !errors.Is(err, core.ErrConflict) || err.Error() != exists {
		t.Fatalf("create over a stored dashboard: %v, want a conflict: %s", err, exists)
	}
	// A view of one query under the name is refused in the same words: nothing of the stored one is replaced.
	plain := mine
	plain.Page, plain.Query = "analytics", core.QuerySpec{Measures: []string{"calls"}}
	if err := st.PutViewIfAbsent(ctx, plain); !errors.Is(err, core.ErrConflict) || err.Error() != exists {
		t.Fatalf("create a view of one query over a stored dashboard: %v, want a conflict: %s", err, exists)
	}
	stored, err := st.ListViews(ctx, "views-a1", "ana")
	if err != nil || len(stored) != 1 || !reflect.DeepEqual(stored[0], theirs) {
		t.Fatalf("after the refused creates: %+v %v, want only %+v", stored, err, theirs)
	}
	// Another owner's view of the name, and another project's, are not in the way.
	mine.Owner = "ana"
	if err := st.PutViewIfAbsent(ctx, mine); err != nil {
		t.Fatalf("ana's own team-board beside the project's: %v", err)
	}
	mine.Owner, mine.Project = "", "views-a2"
	if err := st.PutViewIfAbsent(ctx, mine); err != nil {
		t.Fatalf("another project's team-board: %v", err)
	}
}

// TakeView deletes a view and answers it as it was stored; with the updated_at that was read, only while the
// stored view still has it. So a client that puts a deleted dashboard back restores what was stored, and a delete
// never removes charts someone else added since the page read it.
func TestViewsStoreTakeView(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 30, 0, 123456000, time.UTC)
	chart := func(title string) core.DashboardChart {
		return core.DashboardChart{Title: title, Type: "line", Span: 2, Query: core.QuerySpec{Measures: []string{"calls"}, By: []string{"vendor"}}}
	}
	board := core.View{Project: "views-t1", Owner: "", Name: "team-board", Page: "dashboard",
		Charts: []core.DashboardChart{chart("One")}, UpdatedAt: at, UpdatedBy: "ana"}
	if err := st.PutView(ctx, board); err != nil {
		t.Fatal(err)
	}
	// Someone else adds a chart.
	moved := board
	moved.Charts, moved.UpdatedAt, moved.UpdatedBy = []core.DashboardChart{chart("One"), chart("X")}, at.Add(time.Minute), "bo"
	if err := st.PutViewIfUnchanged(ctx, moved, at); err != nil {
		t.Fatal(err)
	}
	const changed = "view team-board was changed by another write since it was read"
	if _, err := st.TakeView(ctx, "views-t1", "", "team-board", &at); !errors.Is(err, core.ErrConflict) || err.Error() != changed {
		t.Fatalf("delete with the updated_at read before the other write: %v, want a conflict: %s", err, changed)
	}
	if vs, err := st.ListViews(ctx, "views-t1", ""); err != nil || len(vs) != 1 || !reflect.DeepEqual(vs[0], moved) {
		t.Fatalf("after the refused delete: %+v %v, want %+v", vs, err, moved)
	}
	got, err := st.TakeView(ctx, "views-t1", "", "team-board", &moved.UpdatedAt)
	if err != nil || !reflect.DeepEqual(got, moved) {
		t.Fatalf("delete with the updated_at stored: %+v %v, want %+v", got, err, moved)
	}
	if vs, err := st.ListViews(ctx, "views-t1", ""); err != nil || len(vs) != 0 {
		t.Fatalf("after the delete: %+v %v", vs, err)
	}
	// A view that is not stored is not found, with or without the updated_at.
	for _, readAt := range []*time.Time{nil, &at} {
		if _, err := st.TakeView(ctx, "views-t1", "", "team-board", readAt); !errors.Is(err, core.ErrNotFound) || err.Error() != "view team-board not found" {
			t.Fatalf("delete a view that is gone: %v", err)
		}
	}
	// Without an updated_at the stored view goes whatever it holds, and is answered: a view of one query with no chart.
	plain := core.View{Project: "views-t1", Owner: "ana", Name: "errs", Page: "analytics",
		Query: core.QuerySpec{Measures: []string{"errors"}, Window: "24h"}, UpdatedAt: at, UpdatedBy: "ana"}
	if err := st.PutView(ctx, plain); err != nil {
		t.Fatal(err)
	}
	if got, err := st.TakeView(ctx, "views-t1", "ana", "errs", nil); err != nil || !reflect.DeepEqual(got, plain) {
		t.Fatalf("delete with no updated_at: %+v %v, want %+v", got, err, plain)
	}
}

// A write that names an updated_at for a view the owner does not have, while the project has a shared view of the
// name, says so: GET at the personal address answers the shared view, so its updated_at is what such a writer read.
func TestViewsStoreSharedViewReadAsOwn(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)
	shared := core.View{Project: "views-s1", Owner: "", Name: "team-board", Page: "analytics",
		Query: core.QuerySpec{Measures: []string{"calls"}}, UpdatedAt: at, UpdatedBy: "bo"}
	if err := st.PutView(ctx, shared); err != nil {
		t.Fatal(err)
	}
	own := shared
	own.Owner, own.UpdatedAt, own.UpdatedBy = "ana", at.Add(time.Hour), "ana"
	const isShared = "view team-board is the project's shared view, not your own: send the write with shared=true"
	if err := st.PutViewIfUnchanged(ctx, own, at); !errors.Is(err, core.ErrConflict) || err.Error() != isShared {
		t.Fatalf("a write to ana's own with the shared view's updated_at: %v, want a conflict: %s", err, isShared)
	}
	if vs, err := st.ListViews(ctx, "views-s1", "ana"); err != nil || len(vs) != 1 || !reflect.DeepEqual(vs[0], shared) {
		t.Fatalf("after the refused write: %+v %v, want only the shared view", vs, err)
	}
	// With no shared view of the name, a view of one's own that is gone was deleted.
	own.Name = "mine"
	if err := st.PutViewIfUnchanged(ctx, own, at); !errors.Is(err, core.ErrConflict) || err.Error() != "view mine was deleted since it was read" {
		t.Fatalf("a write to a view of ana's own that is gone: %v", err)
	}
	// A delete of ana's own view of the name finds the shared one too: it is refused with the same words, with
	// or without the updated_at that was read, and the shared view stays.
	const deleteShared = "view team-board is the project's shared view, not your own: send the delete with shared=true"
	for _, readAt := range []*time.Time{nil, &at} {
		if _, err := st.TakeView(ctx, "views-s1", "ana", "team-board", readAt); !errors.Is(err, core.ErrConflict) || err.Error() != deleteShared {
			t.Fatalf("a delete of ana's own with readAt %v: %v, want a conflict: %s", readAt, err, deleteShared)
		}
	}
	if err := st.DeleteView(ctx, "views-s1", "ana", "team-board"); !errors.Is(err, core.ErrConflict) || err.Error() != deleteShared {
		t.Fatalf("DeleteView of ana's own: %v, want a conflict: %s", err, deleteShared)
	}
	if vs, err := st.ListViews(ctx, "views-s1", "ana"); err != nil || len(vs) != 1 || !reflect.DeepEqual(vs[0], shared) {
		t.Fatalf("after the refused deletes: %+v %v, want only the shared view", vs, err)
	}
	// A name neither has is still not found, and so is a shared view that is not there.
	if _, err := st.TakeView(ctx, "views-s1", "ana", "mine", nil); !errors.Is(err, core.ErrNotFound) || err.Error() != "view mine not found" {
		t.Fatalf("a delete of a view nobody has: %v, want not found", err)
	}
	if _, err := st.TakeView(ctx, "views-s1", "", "mine", nil); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a delete of a shared view that is not there: %v, want not found", err)
	}
	// The owner's own view of the name is the one deleted, and the shared one stays.
	mine := shared
	mine.Owner, mine.UpdatedBy = "ana", "ana"
	if err := st.PutView(ctx, mine); err != nil {
		t.Fatal(err)
	}
	if got, err := st.TakeView(ctx, "views-s1", "ana", "team-board", nil); err != nil || got.Owner != "ana" {
		t.Fatalf("a delete of ana's own view beside the shared one: %+v %v", got, err)
	}
	if vs, err := st.ListViews(ctx, "views-s1", "ana"); err != nil || len(vs) != 1 || !reflect.DeepEqual(vs[0], shared) {
		t.Fatalf("after ana's own is deleted: %+v %v, want only the shared view", vs, err)
	}
	// The shared view itself, gone, was deleted too.
	if err := st.DeleteView(ctx, "views-s1", "", "team-board"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutViewIfUnchanged(ctx, shared, at); !errors.Is(err, core.ErrConflict) || err.Error() != "view team-board was deleted since it was read" {
		t.Fatalf("a write to the shared view that is gone: %v", err)
	}
}

// An owner's view that shadowed the project's shared one of the name and was deleted since it was read: a delete or
// a write with the updated_at read of it finds no view of the owner's and a shared one with another updated_at.
// That is also what a reader of the shared view at the owner's address finds once the shared view was written
// again, and the store cannot tell the two apart, so both get one conflict whose sentence covers both and sends
// the caller to read again. Only the updated_at the shared view has now, which a read at the owner's address
// answers once the owner has none, gets the sentence that names shared=true. So a page that still shows the deleted
// view is never told to delete the project's.
func TestViewsStoreOwnViewDeletedBesideShared(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)
	shared := core.View{Project: "views-o1", Owner: "", Name: "board", Page: "analytics",
		Query: core.QuerySpec{Measures: []string{"calls"}}, UpdatedAt: at, UpdatedBy: "bo"}
	own := shared
	own.Owner, own.UpdatedAt, own.UpdatedBy = "ana", at.Add(time.Hour), "ana"
	for _, v := range []core.View{shared, own} {
		if err := st.PutView(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	// Ana deletes her own in one tab.
	if got, err := st.TakeView(ctx, "views-o1", "ana", "board", &own.UpdatedAt); err != nil || !reflect.DeepEqual(got, own) {
		t.Fatalf("the delete of ana's own: %+v %v, want %+v", got, err, own)
	}
	onlyShared := func(after string) {
		t.Helper()
		if vs, err := st.ListViews(ctx, "views-o1", "ana"); err != nil || len(vs) != 1 || !reflect.DeepEqual(vs[0], shared) {
			t.Fatalf("after %s: %+v %v, want only the shared view as stored", after, vs, err)
		}
	}
	// Her other tab still holds it, and sends the updated_at it read.
	const either = "Your own view board was deleted, or the project's view board changed since it was read. Read it again."
	if _, err := st.TakeView(ctx, "views-o1", "ana", "board", &own.UpdatedAt); !errors.Is(err, core.ErrConflict) || err.Error() != either {
		t.Fatalf("a second delete of ana's own with the updated_at read of it: %v, want a conflict: %s", err, either)
	}
	next := own
	next.UpdatedAt = at.Add(2 * time.Hour)
	if err := st.PutViewIfUnchanged(ctx, next, own.UpdatedAt); !errors.Is(err, core.ErrConflict) || err.Error() != either {
		t.Fatalf("a write to ana's own with the updated_at read of it: %v, want a conflict: %s", err, either)
	}
	onlyShared("the refused delete and write")
	// The shared view's updated_at is what a read at ana's address answers now: that one is the project's.
	if _, err := st.TakeView(ctx, "views-o1", "ana", "board", &at); !errors.Is(err, core.ErrConflict) ||
		err.Error() != "view board is the project's shared view, not your own: send the delete with shared=true" {
		t.Fatalf("a delete of ana's own with the shared view's updated_at: %v, want a conflict that names shared=true", err)
	}
	if err := st.PutViewIfUnchanged(ctx, next, at); !errors.Is(err, core.ErrConflict) ||
		err.Error() != "view board is the project's shared view, not your own: send the write with shared=true" {
		t.Fatalf("a write to ana's own with the shared view's updated_at: %v, want a conflict that names shared=true", err)
	}
	// A delete that names no updated_at read nothing: it is told the name is the project's, as before.
	if _, err := st.TakeView(ctx, "views-o1", "ana", "board", nil); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("a delete of ana's own with no updated_at: %v, want a conflict", err)
	}
	onlyShared("every refused delete and write")
}

// The project's shared view, read at an owner's address who has none of the name, and written again by someone
// else since: the owner's write and delete with the updated_at they read are conflicts, and neither says the view
// was deleted or is not found, which it is not: a read at that address still answers it. The sentence covers this
// reading and the other one the store cannot tell from it, a view of the owner's own deleted since.
func TestViewsStoreSharedViewChangedSinceReadAsOwn(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)
	shared := core.View{Project: "views-c1", Owner: "", Name: "board", Page: "analytics",
		Query: core.QuerySpec{Measures: []string{"calls"}}, UpdatedAt: at, UpdatedBy: "bo"}
	if err := st.PutView(ctx, shared); err != nil {
		t.Fatal(err)
	}
	// Ana reads it at her address (updated_at at); then a teammate saves the shared view.
	saved := shared
	saved.Query, saved.UpdatedAt = core.QuerySpec{Measures: []string{"errors"}}, at.Add(time.Hour)
	if err := st.PutViewIfUnchanged(ctx, saved, at); err != nil {
		t.Fatal(err)
	}
	const either = "Your own view board was deleted, or the project's view board changed since it was read. Read it again."
	own := shared
	own.Owner, own.UpdatedAt, own.UpdatedBy = "ana", at.Add(2*time.Hour), "ana"
	if err := st.PutViewIfUnchanged(ctx, own, at); !errors.Is(err, core.ErrConflict) || err.Error() != either {
		t.Fatalf("a write at ana's address with the updated_at the shared view had: %v, want a conflict: %s", err, either)
	}
	if _, err := st.TakeView(ctx, "views-c1", "ana", "board", &at); !errors.Is(err, core.ErrConflict) || err.Error() != either {
		t.Fatalf("a delete at ana's address with the updated_at the shared view had: %v, want a conflict: %s", err, either)
	}
	if vs, err := st.ListViews(ctx, "views-c1", "ana"); err != nil || len(vs) != 1 || !reflect.DeepEqual(vs[0], saved) {
		t.Fatalf("after the refused write and delete: %+v %v, want only the shared view as saved", vs, err)
	}
	// At the shared address the same updated_at is a view written since, in the words that always said so.
	const changed = "view board was changed by another write since it was read"
	if err := st.PutViewIfUnchanged(ctx, shared, at); !errors.Is(err, core.ErrConflict) || err.Error() != changed {
		t.Fatalf("a write at the shared address with the old updated_at: %v, want a conflict: %s", err, changed)
	}
	if _, err := st.TakeView(ctx, "views-c1", "", "board", &at); !errors.Is(err, core.ErrConflict) || err.Error() != changed {
		t.Fatalf("a delete at the shared address with the old updated_at: %v, want a conflict: %s", err, changed)
	}
	// With no shared view of the name the owner's view that is gone was deleted, and a delete finds nothing.
	if err := st.DeleteView(ctx, "views-c1", "", "board"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutViewIfUnchanged(ctx, own, at); !errors.Is(err, core.ErrConflict) || err.Error() != "view board was deleted since it was read" {
		t.Fatalf("a write to a view of ana's own that is gone, no shared one: %v", err)
	}
	if _, err := st.TakeView(ctx, "views-c1", "ana", "board", &at); !errors.Is(err, core.ErrNotFound) || err.Error() != "view board not found" {
		t.Fatalf("a delete of a view of ana's own that is gone, no shared one: %v, want not found", err)
	}
}
