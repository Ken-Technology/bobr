// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var reviewAt = time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)

// addReview opens one item and returns it.
func addReview(t *testing.T, st *store.PG, project, kind, subject string) core.ReviewItem {
	t.Helper()
	it, ok, err := st.AddReview(context.Background(), core.ReviewItem{Project: project, Kind: kind, Subject: subject,
		Details: []byte(`{"reason":"no rule matched"}`), OpenedAt: reviewAt})
	if err != nil || !ok {
		t.Fatalf("AddReview(%s %s %s) = %+v %v %v", project, kind, subject, it, ok, err)
	}
	return it
}

func reviewIDs(items []core.ReviewItem) []int64 {
	ids := []int64{}
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	return ids
}

// A list holds the newest 500 items, as the review queue's page lists them; All lists every one, oldest included.
func TestListReviewCap(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	oldest := addReview(t, st, "demo", "unmatched", "fake-a/gw-oldest")
	for i := range 500 {
		addReview(t, st, "demo", "unmatched", fmt.Sprintf("fake-a/gw-%d", i))
	}
	got, err := st.ListReview(ctx, core.ReviewQuery{Project: "demo"})
	if err != nil || len(got) != 500 || slices.Contains(reviewIDs(got), oldest.ID) {
		t.Fatalf("a list: %d items %v, want the newest 500", len(got), err)
	}
	got, err = st.ListReview(ctx, core.ReviewQuery{Project: "demo", All: true})
	if err != nil || len(got) != 501 || got[500].ID != oldest.ID {
		t.Fatalf("All: %d items %v, want all 501, the oldest last", len(got), err)
	}
}

func TestListReviewScope(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	demo := addReview(t, st, "demo", "unmatched", "fake-a/Swift-2")
	other := addReview(t, st, "other", "unmatched", "fake-a/Swift-2")
	server := addReview(t, st, "", "guard", "demo:source:demo")

	got, err := st.ListReview(ctx, core.ReviewQuery{Project: "demo", Status: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if ids := reviewIDs(got); !slices.Equal(ids, []int64{server.ID, demo.ID}) {
		t.Fatalf("demo sees %v, want %v (the server's and its own, never other's %d)", ids, []int64{server.ID, demo.ID}, other.ID)
	}
	if got[1].Project != "demo" || got[1].Kind != "unmatched" || got[1].Subject != "fake-a/Swift-2" || got[1].Status != "open" ||
		!got[1].OpenedAt.Equal(reviewAt) || !strings.Contains(string(got[1].Details), `"no rule matched"`) {
		t.Errorf("demo's item %+v (details %s)", got[1], got[1].Details)
	}
	got, err = st.ListReview(ctx, core.ReviewQuery{Project: "other", Status: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if ids := reviewIDs(got); !slices.Equal(ids, []int64{server.ID, other.ID}) {
		t.Fatalf("other sees %v", ids)
	}
	none, err := st.ListReview(ctx, core.ReviewQuery{Project: "nobody", Kind: "unmatched"})
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("a project with no items: %v %v, want an empty list", none, err)
	}
}

func TestListReviewFilters(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	open := addReview(t, st, "demo", "unmatched", "fake-a/a")
	rejected := addReview(t, st, "demo", "unmatched", "fake-a/b")
	guard := addReview(t, st, "", "guard", "demo:source:demo")
	if _, err := st.ResolveReview(ctx, "demo", rejected.ID, "rejected", "admin", "not ours", reviewAt); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		q    core.ReviewQuery
		want []int64
	}{
		{"status empty means open", core.ReviewQuery{Project: "demo"}, []int64{guard.ID, open.ID}},
		{"open", core.ReviewQuery{Project: "demo", Status: "open"}, []int64{guard.ID, open.ID}},
		{"all", core.ReviewQuery{Project: "demo", Status: "all"}, []int64{guard.ID, rejected.ID, open.ID}},
		{"rejected", core.ReviewQuery{Project: "demo", Status: "rejected"}, []int64{rejected.ID}},
		{"accepted", core.ReviewQuery{Project: "demo", Status: "accepted"}, []int64{}},
		{"kind", core.ReviewQuery{Project: "demo", Status: "all", Kind: "unmatched"}, []int64{rejected.ID, open.ID}},
		{"id", core.ReviewQuery{Project: "demo", Status: "all", ID: rejected.ID}, []int64{rejected.ID}},
		{"id with another status", core.ReviewQuery{Project: "demo", ID: rejected.ID}, []int64{}},
	} {
		got, err := st.ListReview(ctx, c.q)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if ids := reviewIDs(got); !slices.Equal(ids, c.want) {
			t.Errorf("%s: %v, want %v", c.name, ids, c.want)
		}
	}

	for i := range 501 {
		addReview(t, st, "many", "unmatched", fmt.Sprintf("fake-a/m-%d", i))
	}
	got, err := st.ListReview(ctx, core.ReviewQuery{Project: "many", Kind: "unmatched"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 500 || got[0].Subject != "fake-a/m-500" || !slices.IsSortedFunc(got, func(a, b core.ReviewItem) int { return int(b.ID - a.ID) }) {
		t.Fatalf("501 items: %d listed, first %s, want 500 newest first", len(got), got[0].Subject)
	}
}

func TestResolveReview(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	it := addReview(t, st, "demo", "unmatched", "fake-a/Swift-2")
	at := reviewAt.Add(time.Hour)
	got, err := st.ResolveReview(ctx, "demo", it.ID, "accepted", "admin", "maps to swift-2", at)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != it.ID || got.Status != "accepted" || !got.ResolvedAt.Equal(at) || got.ResolvedBy != "admin" || got.Reason != "maps to swift-2" ||
		!got.OpenedAt.Equal(reviewAt) || got.Subject != it.Subject {
		t.Fatalf("resolved %+v", got)
	}
	_, err = st.ResolveReview(ctx, "demo", it.ID, "rejected", "admin", "again", at)
	if !errors.Is(err, core.ErrConflict) || err.Error() != fmt.Sprintf("review item %d is already accepted", it.ID) {
		t.Fatalf("resolving it again: %v", err)
	}
	_, err = st.ResolveReview(ctx, "other", it.ID, "rejected", "admin", "r", at)
	if !errors.Is(err, core.ErrNotFound) || err.Error() != fmt.Sprintf("review item %d does not exist", it.ID) {
		t.Fatalf("another project's item: %v", err)
	}
	if _, err = st.ResolveReview(ctx, "demo", 999999, "rejected", "admin", "r", at); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("no such item: %v", err)
	}
	fresh := addReview(t, st, "demo", "unmatched", "fake-a/swift-latest")
	if _, err = st.ResolveReview(ctx, "demo", fresh.ID, "done", "admin", "r", at); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("status done: %v, want ErrInvalid", err)
	}

	// closed is bobr's: an item that no longer applies, such as a hold on a model the family moved to.
	held := addReview(t, st, "demo", "hold", "family:swift:acme/swift-4")
	got, err = st.ResolveReview(ctx, "demo", held.ID, "closed", "catalog", "family swift moved to acme/swift-4", at)
	if err != nil || got.Status != "closed" || got.ResolvedBy != "catalog" || got.Reason != "family swift moved to acme/swift-4" ||
		!got.ResolvedAt.Equal(at) {
		t.Fatalf("closing a hold: %+v %v", got, err)
	}
	if _, err = st.ResolveReview(ctx, "demo", held.ID, "closed", "catalog", "again", at); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("closing it again: %v, want ErrConflict", err)
	}

	// A server item resolves from any project's call; the caller checks the role.
	guard := addReview(t, st, "", "guard", "demo:source:demo")
	if got, err := st.ResolveReview(ctx, "demo", guard.ID, "rejected", "admin", "r", at); err != nil || got.Status != "rejected" {
		t.Fatalf("server item: %+v %v", got, err)
	}

	// open undoes a rejection of an unmatched item: opened_at stays, the rest is emptied.
	if _, err := st.ResolveReview(ctx, "demo", fresh.ID, "rejected", "admin", "moving alias", at); err != nil {
		t.Fatal(err)
	}
	got, err = st.ResolveReview(ctx, "demo", fresh.ID, "open", "admin", "undo", at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "open" || !got.ResolvedAt.IsZero() || got.ResolvedBy != "" || got.Reason != "" || !got.OpenedAt.Equal(reviewAt) {
		t.Fatalf("reopened %+v", got)
	}
	notReopenable := fmt.Sprintf("review item %d is not a rejected unmatched item, so it cannot be reopened", fresh.ID)
	if _, err := st.ResolveReview(ctx, "demo", fresh.ID, "open", "admin", "undo", at); !errors.Is(err, core.ErrConflict) || err.Error() != notReopenable {
		t.Fatalf("reopening an open item: %v", err)
	}
	if _, err := st.ResolveReview(ctx, "demo", it.ID, "open", "admin", "undo", at); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("reopening an accepted item: %v", err)
	}
	if _, err := st.ResolveReview(ctx, "demo", guard.ID, "open", "admin", "undo", at); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("reopening a rejected guard: %v", err)
	}
	if _, err := st.ResolveReview(ctx, "other", fresh.ID, "open", "admin", "undo", at); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("reopening another project's item: %v", err)
	}
}
