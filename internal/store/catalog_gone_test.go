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

// goneAt is the time the gone tests start from.
var goneAt = time.Date(2026, 11, 23, 14, 5, 0, 0, time.UTC)

// goneRow is one attempt of a trusted gateway row of project demo on fake-a/swift-2, kind "" for ok.
func goneRow(callID string, at time.Time, kind core.ErrorKind) core.CallRow {
	status := "error"
	if kind == "" {
		status = "ok"
	}
	return core.CallRow{ID: core.NewID(), CallID: callID, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.pinned",
		Group: "support", Variant: "default", Type: core.TypeChat, Model: "swift-2", Vendor: "fake-a", VendorModel: "swift-2",
		Status: status, ErrorKind: kind, CostSource: core.CostNone, CacheStatus: "off", Trusted: true, Source: "gateway"}
}

// goneCalls makes n unavailable attempts, one call each, step apart from goneAt.
func goneCalls(n int, step time.Duration) []core.CallRow {
	var rows []core.CallRow
	for i := range n {
		rows = append(rows, goneRow(core.NewID(), goneAt.Add(time.Duration(i)*step), core.ErrUnavailable))
	}
	return rows
}

func goneInsert(t *testing.T, st *store.PG, rows ...core.CallRow) {
	t.Helper()
	if _, err := st.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
}

func goneStreaks(t *testing.T, st *store.PG, project string) []core.UnavailableStreak {
	t.Helper()
	got, err := st.UnavailableStreaks(context.Background(), project, goneAt.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestUnavailableStreaksFindsFiveInARow(t *testing.T) {
	st := testdb.Store(t)
	goneInsert(t, st, goneCalls(5, 3*time.Minute)...) // 12 minutes from the first to the last
	got := goneStreaks(t, st, "demo")
	want := []core.UnavailableStreak{{Vendor: "fake-a", VendorModel: "swift-2", Attempts: 5, Calls: 5, First: goneAt,
		Last: goneAt.Add(12 * time.Minute)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("streaks %+v, want %+v", got, want)
	}
	if got, err := st.UnavailableStreaks(context.Background(), "demo", goneAt.Add(time.Minute)); err != nil || len(got) != 0 {
		t.Errorf("since after the first attempt: %+v %v, want none (four attempts left)", got, err)
	}
}

func TestUnavailableStreaksNeedsEveryCondition(t *testing.T) {
	for _, c := range []struct {
		name string
		rows func() []core.CallRow
	}{
		{"four attempts", func() []core.CallRow { return goneCalls(4, 5*time.Minute) }},
		{"five attempts of one call", func() []core.CallRow {
			call := core.NewID()
			var rows []core.CallRow
			for i := range 5 {
				r := goneRow(call, goneAt.Add(time.Duration(i)*3*time.Minute), core.ErrUnavailable)
				r.Attempt = i + 1
				rows = append(rows, r)
			}
			return rows
		}},
		{"five attempts of three calls in 9 minutes", func() []core.CallRow {
			a, b, c := core.NewID(), core.NewID(), core.NewID()
			var rows []core.CallRow
			for i, call := range []string{a, a, b, b, c} {
				rows = append(rows, goneRow(call, goneAt.Add(time.Duration(i)*135*time.Second), core.ErrUnavailable))
			}
			return rows
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := testdb.Store(t)
			goneInsert(t, st, c.rows()...)
			if got := goneStreaks(t, st, "demo"); len(got) != 0 {
				t.Errorf("streaks %+v, want none", got)
			}
		})
	}
}

func TestUnavailableStreaksBrokenBySuccess(t *testing.T) {
	t.Run("an ok attempt after them", func(t *testing.T) {
		st := testdb.Store(t)
		goneInsert(t, st, goneCalls(5, 3*time.Minute)...)
		goneInsert(t, st, goneRow(core.NewID(), goneAt.Add(13*time.Minute), ""))
		if got := goneStreaks(t, st, "demo"); len(got) != 0 {
			t.Errorf("streaks %+v, want none", got)
		}
	})
	t.Run("an ok attempt before them", func(t *testing.T) {
		st := testdb.Store(t)
		goneInsert(t, st, goneRow(core.NewID(), goneAt.Add(-time.Minute), ""))
		goneInsert(t, st, goneCalls(5, 3*time.Minute)...)
		if got := goneStreaks(t, st, "demo"); len(got) != 1 || got[0].Attempts != 5 || !got[0].First.Equal(goneAt) {
			t.Errorf("streaks %+v, want the five after the ok one", got)
		}
	})
	t.Run("a server error between them", func(t *testing.T) {
		st := testdb.Store(t)
		rows := goneCalls(5, 3*time.Minute)
		goneInsert(t, st, rows...)
		goneInsert(t, st, goneRow(core.NewID(), goneAt.Add(4*time.Minute), core.ErrServer))
		if got := goneStreaks(t, st, "demo"); len(got) != 0 {
			t.Errorf("streaks %+v, want none: the run in a row is the three after the server error", got)
		}
	})
}

// goneNotSent is one row of each kind that never reached the vendor, at minute 4 to 10 after goneAt. The last is
// an adapter's refusal made before sending (VendorError.NotSent): status refused, kind unavailable.
func goneNotSent() []core.CallRow {
	var rows []core.CallRow
	for i, k := range []core.ErrorKind{core.ErrCircuitOpen, core.ErrLimited, core.ErrBudget, core.ErrPrivacy, core.ErrCanceled} {
		rows = append(rows, goneRow(core.NewID(), goneAt.Add(time.Duration(4+i)*time.Minute), k))
	}
	refused := goneRow(core.NewID(), goneAt.Add(9*time.Minute), "")
	refused.Status, refused.ErrorKind, refused.Vendor, refused.VendorModel = "refused", core.ErrRefused, "fake-a", "swift-2"
	notSent := goneRow(core.NewID(), goneAt.Add(10*time.Minute), core.ErrUnavailable)
	notSent.Status = "refused"
	return append(rows, refused, notSent)
}

func TestUnavailableStreaksIgnoresRowsNotSent(t *testing.T) {
	t.Run("they do not count", func(t *testing.T) {
		st := testdb.Store(t)
		goneInsert(t, st, goneCalls(4, 4*time.Minute)...)
		goneInsert(t, st, goneNotSent()...)
		if got := goneStreaks(t, st, "demo"); len(got) != 0 {
			t.Errorf("streaks %+v, want none: four unavailable attempts", got)
		}
	})
	t.Run("they do not break", func(t *testing.T) {
		st := testdb.Store(t)
		goneInsert(t, st, goneCalls(5, 3*time.Minute)...)
		goneInsert(t, st, goneNotSent()...)
		got := goneStreaks(t, st, "demo")
		if len(got) != 1 || got[0].Attempts != 5 || got[0].Calls != 5 || !got[0].Last.Equal(goneAt.Add(12*time.Minute)) {
			t.Errorf("streaks %+v, want the five unavailable attempts", got)
		}
	})
}

// A vendor's 400 that says it does not take a field the caller set is sent and unavailable, but its row carries the
// fact declined: the caller's request chose it, so it neither counts in a run nor breaks one.
func TestUnavailableStreaksIgnoresDeclinedFields(t *testing.T) {
	declined := func(n int) []core.CallRow {
		rows := goneCalls(n, 3*time.Minute)
		for i := range rows {
			rows[i].HTTPStatus, rows[i].Usage.Facts = 400, map[string]string{core.FactDeclined: "aspect_ratio"}
		}
		return rows
	}
	t.Run("they do not count", func(t *testing.T) {
		st := testdb.Store(t)
		goneInsert(t, st, declined(6)...)
		if got := goneStreaks(t, st, "demo"); len(got) != 0 {
			t.Errorf("streaks %+v, want none: every attempt was a declined field", got)
		}
	})
	t.Run("they do not break", func(t *testing.T) {
		st := testdb.Store(t)
		goneInsert(t, st, goneCalls(5, 3*time.Minute)...)
		later := declined(2)
		for i := range later {
			later[i].StartedAt = goneAt.Add(time.Duration(13+i) * time.Minute)
		}
		goneInsert(t, st, later...)
		if got := goneStreaks(t, st, "demo"); len(got) != 1 || got[0].Attempts != 5 || !got[0].Last.Equal(goneAt.Add(12*time.Minute)) {
			t.Errorf("streaks %+v, want the five unavailable attempts", got)
		}
	})
}

func TestUnavailableStreaksReadsTrustedRowsOnly(t *testing.T) {
	st := testdb.Store(t)
	posted := goneCalls(5, 3*time.Minute)
	for i := range posted {
		posted[i].Trusted, posted[i].Source = false, core.SourceIngest
	}
	goneInsert(t, st, posted...)
	if got := goneStreaks(t, st, "demo"); len(got) != 0 {
		t.Fatalf("streaks %+v from rows an app posted, want none", got)
	}

	// Another project and another vendor model are kept apart: four here and one there make no streak.
	rows := goneCalls(5, 3*time.Minute)
	rows[0].Project = "other"
	rows[1].VendorModel = "swift-1"
	goneInsert(t, st, rows...)
	if got := goneStreaks(t, st, "demo"); len(got) != 0 {
		t.Fatalf("streaks %+v, want none", got)
	}
	more := goneCalls(5, 3*time.Minute)
	for i := range more {
		more[i].Project = "other"
	}
	goneInsert(t, st, more...)
	if got := goneStreaks(t, st, "other"); len(got) != 1 || got[0].Attempts != 6 {
		t.Errorf("project other: streaks %+v, want one of 6 attempts", got)
	}
	if got := goneStreaks(t, st, "demo"); len(got) != 0 {
		t.Errorf("project demo: streaks %+v, want none", got)
	}
}

func TestMarkGoneOnce(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	if _, err := st.PutListings(ctx, "demo", "fake-a", []core.Listing{{VendorModel: "swift-2", ModelID: "acme/swift-2", MatchedBy: "offer"},
		{VendorModel: "swift-1", ModelID: "acme/swift-1", MatchedBy: "offer"}}, goneAt); err != nil {
		t.Fatal(err)
	}
	get := func(id string) core.Listing {
		t.Helper()
		all, err := st.ListListings(ctx, "demo", "fake-a")
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range all {
			if l.VendorModel == id {
				return l
			}
		}
		t.Fatalf("no listing %s", id)
		return core.Listing{}
	}

	at := goneAt.Add(20 * time.Minute)
	if ok, err := st.MarkGone(ctx, "demo", "fake-a", "swift-2", "ledger", at); err != nil || !ok {
		t.Fatalf("first mark: %v %v, want true", ok, err)
	}
	if l := get("swift-2"); !l.GoneSince.Equal(at) || l.GoneReason != "ledger" {
		t.Fatalf("listing %+v, want gone since %v by ledger", l, at)
	}
	if ok, err := st.MarkGone(ctx, "demo", "fake-a", "swift-2", "ledger", at.Add(time.Hour)); err != nil || ok {
		t.Errorf("second mark: %v %v, want false", ok, err)
	}
	if l := get("swift-2"); !l.GoneSince.Equal(at) {
		t.Errorf("gone since moved to %v", l.GoneSince)
	}

	// swift-1 left out of two lists in a row: gone by the listing rule, which the ledger does not overwrite.
	for i := 1; i <= 2; i++ {
		if _, err := st.PutListings(ctx, "demo", "fake-a", []core.Listing{{VendorModel: "swift-2", ModelID: "acme/swift-2",
			MatchedBy: "offer"}}, goneAt.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	before := get("swift-1")
	if before.GoneReason != "listing" {
		t.Fatalf("swift-1 %+v, want gone by listing", before)
	}
	if ok, err := st.MarkGone(ctx, "demo", "fake-a", "swift-1", "ledger", at.Add(3*time.Hour)); err != nil || ok {
		t.Errorf("mark of a listing gone by listing: %v %v, want false", ok, err)
	}
	if l := get("swift-1"); l.GoneReason != "listing" || !l.GoneSince.Equal(before.GoneSince) {
		t.Errorf("swift-1 %+v, want its reason and time kept", l)
	}

	if ok, err := st.MarkGone(ctx, "demo", "fake-a", "swift-9", "ledger", at); err != nil || ok {
		t.Errorf("a missing listing: %v %v, want false", ok, err)
	}
	if ok, err := st.MarkGone(ctx, "other", "fake-a", "swift-2", "ledger", at); err != nil || ok {
		t.Errorf("another project's listing: %v %v, want false", ok, err)
	}
	for _, bad := range []string{"", "Ledger", "a-very-long-reason-that-is-over-32-bytes"} {
		if _, err := st.MarkGone(ctx, "demo", "fake-a", "swift-1", bad, at); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("reason %q: %v, want invalid", bad, err)
		}
	}
}

// TestClearLedgerGone: only a trusted ok row on the listing's vendor and vendor model after the mark, which no
// cache answered, clears a ledger mark; a listing mark stays.
func TestClearLedgerGone(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	if _, err := st.PutListings(ctx, "demo", "fake-a", []core.Listing{{VendorModel: "swift-2", ModelID: "acme/swift-2", MatchedBy: "offer"},
		{VendorModel: "swift-1", ModelID: "acme/swift-1", MatchedBy: "offer"}}, goneAt); err != nil {
		t.Fatal(err)
	}
	at := goneAt.Add(20 * time.Minute)
	for id, reason := range map[string]string{"swift-2": "ledger", "swift-1": "listing"} {
		if ok, err := st.MarkGone(ctx, "demo", "fake-a", id, reason, at); err != nil || !ok {
			t.Fatalf("mark %s: %v %v", id, ok, err)
		}
	}
	clear := func() []core.Listing {
		t.Helper()
		got, err := st.ClearLedgerGone(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	before := goneRow(core.NewID(), at.Add(-time.Minute), "")
	untrusted := goneRow(core.NewID(), at.Add(time.Minute), "")
	untrusted.Trusted, untrusted.Source = false, core.SourceIngest
	hit := goneRow(core.NewID(), at.Add(2*time.Minute), "")
	hit.CacheStatus = core.CacheHit
	failed := goneRow(core.NewID(), at.Add(3*time.Minute), core.ErrUnavailable)
	otherModel := goneRow(core.NewID(), at.Add(4*time.Minute), "")
	otherModel.VendorModel = "swift-3"
	otherProject := goneRow(core.NewID(), at.Add(5*time.Minute), "")
	otherProject.Project = "other"
	listingGone := goneRow(core.NewID(), at.Add(6*time.Minute), "")
	listingGone.VendorModel = "swift-1"
	goneInsert(t, st, before, untrusted, hit, failed, otherModel, otherProject, listingGone)
	if got := clear(); len(got) != 0 {
		t.Fatalf("cleared %+v, want none", got)
	}

	goneInsert(t, st, goneRow(core.NewID(), at.Add(10*time.Minute), ""))
	got := clear()
	if len(got) != 1 || got[0].VendorModel != "swift-2" || !got[0].GoneSince.IsZero() || got[0].GoneReason != "" {
		t.Fatalf("cleared %+v, want swift-2 back", got)
	}
	all, err := st.ListListings(ctx, "demo", "fake-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range all {
		if l.VendorModel == "swift-1" && l.GoneReason != "listing" {
			t.Errorf("swift-1 %+v, want still gone by listing", l)
		}
	}
	if got := clear(); len(got) != 0 {
		t.Errorf("a second clear: %+v, want none", got)
	}
}

// TestListingGoneReplacesLedger: a vendor that leaves a ledger-gone id out of two lists in a row marks it gone by
// listing, keeping the mark's time, and a list that has it again brings it back.
func TestListingGoneReplacesLedger(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	swift2 := []core.Listing{{VendorModel: "swift-2", ModelID: "acme/swift-2", MatchedBy: "offer"}}
	if _, err := st.PutListings(ctx, "demo", "fake-a", swift2, goneAt); err != nil {
		t.Fatal(err)
	}
	at := goneAt.Add(20 * time.Minute)
	if ok, err := st.MarkGone(ctx, "demo", "fake-a", "swift-2", "ledger", at); err != nil || !ok {
		t.Fatalf("mark: %v %v", ok, err)
	}
	var gone []core.Listing
	for i := 1; i <= 2; i++ {
		var err error
		if gone, err = st.PutListings(ctx, "demo", "fake-a", []core.Listing{}, goneAt.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if len(gone) != 1 || gone[0].VendorModel != "swift-2" || gone[0].GoneReason != "listing" || !gone[0].GoneSince.Equal(at) {
		t.Fatalf("gone %+v, want swift-2 gone by listing since %v", gone, at)
	}
	if _, err := st.PutListings(ctx, "demo", "fake-a", swift2, goneAt.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	all, err := st.ListListings(ctx, "demo", "fake-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || !all[0].GoneSince.IsZero() || all[0].GoneReason != "" {
		t.Fatalf("listings %+v, want swift-2 back", all)
	}
}
