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
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var noticeNow = time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)

// noticeAdd stores a notice of project with that delivery and next attempt, and one pending channel ops when the
// delivery is pending.
func noticeAdd(t *testing.T, st *store.PG, project, delivery string, next time.Time) core.Notice {
	t.Helper()
	n := core.Notice{Project: project, Type: "family.moved", Subject: "family:swift", Text: "swift moved",
		CreatedAt: noticeNow.Add(-time.Hour), Delivery: delivery, NextAttemptAt: next}
	if delivery == "pending" {
		n.Deliveries = map[string]core.NoticeDelivery{"ops": {State: "pending"}}
	}
	got, err := st.AddNotice(context.Background(), n)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func noticeIDs(notices []core.Notice) []int64 {
	ids := []int64{}
	for _, n := range notices {
		ids = append(ids, n.ID)
	}
	return ids
}

func TestNextNoticesTakesDuePendingOnly(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	due := noticeAdd(t, st, "other", "pending", noticeNow.Add(-time.Minute))
	unset := noticeAdd(t, st, "demo", "pending", time.Time{})
	noticeAdd(t, st, "demo", "pending", noticeNow.Add(time.Minute))
	noticeAdd(t, st, "demo", "off", time.Time{})
	noticeAdd(t, st, "demo", "sent", time.Time{})
	noticeAdd(t, st, "demo", "failed", time.Time{})

	got, err := st.NextNotices(ctx, noticeNow, 100)
	if err != nil {
		t.Fatal(err)
	}
	if ids := noticeIDs(got); !reflect.DeepEqual(ids, []int64{due.ID, unset.ID}) {
		t.Fatalf("NextNotices took %v, want %v by id", ids, []int64{due.ID, unset.ID})
	}
	if got[0].Project != "other" || got[1].Project != "demo" || got[1].Text != "swift moved" ||
		got[1].Deliveries["ops"].State != "pending" {
		t.Errorf("NextNotices answered %+v", got)
	}

	// Free both again: limit 1 takes the one with no next attempt first.
	if _, err := st.Pool().Exec(ctx, `UPDATE notices SET next_attempt_at = CASE WHEN id = $1 THEN $2::timestamptz END
		WHERE id IN ($1, $3)`, due.ID, noticeNow.Add(-time.Minute), unset.ID); err != nil {
		t.Fatal(err)
	}
	got, err = st.NextNotices(ctx, noticeNow, 1)
	if err != nil {
		t.Fatal(err)
	}
	if ids := noticeIDs(got); !reflect.DeepEqual(ids, []int64{unset.ID}) {
		t.Fatalf("NextNotices with limit 1 took %v, want %v", ids, []int64{unset.ID})
	}
}

func TestNextNoticesLeases(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	n := noticeAdd(t, st, "demo", "pending", noticeNow)

	got, err := st.NextNotices(ctx, noticeNow, 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("first take: %v, %v", noticeIDs(got), err)
	}
	if want := noticeNow.Add(5 * time.Minute); !got[0].NextAttemptAt.Equal(want) {
		t.Errorf("the taken notice's next attempt is %v, want the lease end %v", got[0].NextAttemptAt, want)
	}
	for _, at := range []time.Duration{0, 4 * time.Minute} {
		got, err := st.NextNotices(ctx, noticeNow.Add(at), 10)
		if err != nil || len(got) != 0 {
			t.Fatalf("take at now+%v: %v, %v; want none while the lease runs", at, noticeIDs(got), err)
		}
	}
	got, err = st.NextNotices(ctx, noticeNow.Add(5*time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	if ids := noticeIDs(got); !reflect.DeepEqual(ids, []int64{n.ID}) {
		t.Fatalf("take at the lease end: %v, want %v", ids, []int64{n.ID})
	}
}

func TestNextNoticesSkipsLockedRows(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	locked := noticeAdd(t, st, "demo", "pending", noticeNow)
	free := noticeAdd(t, st, "demo", "pending", noticeNow)

	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM notices WHERE id = $1 FOR UPDATE`, locked.ID); err != nil {
		t.Fatal(err)
	}

	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	got, err := st.NextNotices(tctx, noticeNow, 10)
	if err != nil {
		t.Fatalf("NextNotices with a locked row: %v (it waited for the lock)", err)
	}
	if ids := noticeIDs(got); !reflect.DeepEqual(ids, []int64{free.ID}) {
		t.Fatalf("NextNotices took %v, want only the free notice %d", ids, free.ID)
	}
}

func TestNextNoticesRejectsBadLimit(t *testing.T) {
	st := testdb.Store(t)
	for _, limit := range []int{-1, 0, 101} {
		if _, err := st.NextNotices(context.Background(), noticeNow, limit); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("limit %d: %v, want ErrInvalid", limit, err)
		}
	}
}

func TestMarkNoticeWritesDelivery(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	n := noticeAdd(t, st, "demo", "pending", noticeNow)

	marked := n
	marked.Text, marked.Type, marked.Subject = "changed", "price.changed", "model:other" // not written
	marked.Delivery = "pending"
	marked.Deliveries = map[string]core.NoticeDelivery{
		"ops":   {State: "sent", Attempts: 1, SentAt: noticeNow},
		"pager": {State: "pending", Attempts: 2, LastError: "the channel answered 503"},
		"mail":  {State: "failed", Attempts: 1, LastError: "channel mail does not exist"},
	}
	marked.NextAttemptAt = noticeNow.Add(2 * time.Minute)
	if err := st.MarkNotice(ctx, marked); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetNotice(ctx, "demo", n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != n.Text || got.Type != n.Type || got.Subject != n.Subject || !got.CreatedAt.Equal(n.CreatedAt) {
		t.Errorf("MarkNotice changed more than the delivery: %+v", got)
	}
	if got.Delivery != "pending" || !got.NextAttemptAt.Equal(marked.NextAttemptAt) {
		t.Errorf("delivery %q, next attempt %v; want pending at %v", got.Delivery, got.NextAttemptAt, marked.NextAttemptAt)
	}
	if !reflect.DeepEqual(got.Deliveries, marked.Deliveries) {
		t.Errorf("deliveries read back %+v, want %+v", got.Deliveries, marked.Deliveries)
	}

	marked.Delivery, marked.NextAttemptAt = "failed", time.Time{}
	if err := st.MarkNotice(ctx, marked); err != nil {
		t.Fatal(err)
	}
	if got, err = st.GetNotice(ctx, "demo", n.ID); err != nil {
		t.Fatal(err)
	}
	if got.Delivery != "failed" || !got.NextAttemptAt.IsZero() {
		t.Errorf("delivery %q, next attempt %v; want failed with none", got.Delivery, got.NextAttemptAt)
	}

	for _, missing := range []core.Notice{{ID: n.ID + 100, Project: "demo", Delivery: "sent"}, {ID: n.ID, Project: "other", Delivery: "sent"}} {
		if err := st.MarkNotice(ctx, missing); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("MarkNotice of notice %d in %s: %v, want ErrNotFound", missing.ID, missing.Project, err)
		}
	}
}
