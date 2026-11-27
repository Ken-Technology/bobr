// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// goneStreakRows are five unavailable attempts on vendor/vendorModel for operation support.pinned, one call each,
// 3 minutes apart, the last one an hour before now.
func goneStreakRows(vendor, vendorModel string) []core.CallRow {
	var rows []core.CallRow
	for i := range 5 {
		r := retireCall("swift-2", "support.pinned", time.Hour+time.Duration(4-i)*3*time.Minute, 0)
		r.Vendor, r.VendorModel, r.Status, r.ErrorKind, r.CostSource = vendor, vendorModel, "error", core.ErrUnavailable, core.CostNone
		rows = append(rows, r)
	}
	return rows
}

func goneRunPass(t *testing.T, e *dbEnv) {
	t.Helper()
	if err := gonePass(context.Background(), e.s, "demo", &RunResult{}, RunOptions{}); err != nil {
		t.Fatal(err)
	}
}

func goneNotices(t *testing.T, e *dbEnv) []core.Notice {
	t.Helper()
	ns, err := e.st.ListNotices(context.Background(), core.NoticeQuery{Project: "demo", Type: "model.gone"})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

func goneListing(t *testing.T, e *dbEnv, vendor, vendorModel string) core.Listing {
	t.Helper()
	ls, err := e.st.ListListings(context.Background(), "demo", vendor)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		if l.VendorModel == vendorModel {
			return l
		}
	}
	t.Fatalf("no listing %s/%s", vendor, vendorModel)
	return core.Listing{}
}

func TestGonePassMarksListingAndNotifies(t *testing.T) {
	e := retireEnv(t)
	retireInsert(t, e, goneStreakRows("fake-a", "swift-2")...)
	goneRunPass(t, e)

	l := goneListing(t, e, "fake-a", "swift-2")
	if l.GoneReason != "ledger" || !l.GoneSince.Equal(now) {
		t.Fatalf("listing %+v, want gone since now by ledger", l)
	}
	if other := goneListing(t, e, "fake-a", "swift-3"); !other.GoneSince.IsZero() {
		t.Errorf("swift-3 marked gone too: %+v", other)
	}
	ns := goneNotices(t, e)
	if len(ns) != 1 || ns[0].Subject != "listing:fake-a/swift-2" {
		t.Fatalf("notices %+v, want one model.gone about listing:fake-a/swift-2", ns)
	}
	var d goneData
	if err := json.Unmarshal(ns[0].Data, &d); err != nil {
		t.Fatal(err)
	}
	if d.Vendor != "fake-a" || d.VendorModel != "swift-2" || d.Attempts != 5 || d.Calls != 5 ||
		!d.FirstAt.Equal(now.Add(-time.Hour-12*time.Minute)) || !d.LastAt.Equal(now.Add(-time.Hour)) {
		t.Errorf("data %+v", d)
	}
	if len(d.Models) != 1 || d.Models[0].Model != "swift-2" || d.Models[0].Catalog != "acme/swift-2" ||
		len(d.Models[0].NamedBy) == 0 || d.Models[0].NamedBy[0] != (RetiringRef{Kind: "operation", Name: "support.pinned"}) {
		t.Errorf("models %+v, want swift-2 named by operation support.pinned first", d.Models)
	}
	if first, _, _ := strings.Cut(ns[0].Text, "\n"); !strings.HasPrefix(first, "fake-a no longer serves swift-2: 5 attempts in a row") {
		t.Errorf("title %q", first)
	}

	// The next run finds the same streak: the listing is gone already, so nothing more is sent.
	e.clock.Add(time.Hour)
	goneRunPass(t, e)
	if ns := goneNotices(t, e); len(ns) != 1 {
		t.Errorf("%d notices after a second pass, want 1", len(ns))
	}
	if l := goneListing(t, e, "fake-a", "swift-2"); !l.GoneSince.Equal(now) {
		t.Errorf("gone since moved to %v", l.GoneSince)
	}

	// Gone changes no route.
	snap, err := e.s.registry.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	if route := snap.Models["swift-2"].Route; len(route) != 2 || route[0].Vendors[0].Vendor != "fake-a" {
		t.Errorf("swift-2's route %+v changed", route)
	}
}

func TestGonePassWithoutListing(t *testing.T) {
	e := retireEnv(t)
	retireInsert(t, e, goneStreakRows("fake-b", "swift-2")...)
	goneRunPass(t, e)
	if ns := goneNotices(t, e); len(ns) != 0 {
		t.Errorf("notices %+v, want none", ns)
	}
	ls, err := e.st.ListListings(context.Background(), "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		if !l.GoneSince.IsZero() {
			t.Errorf("listing %+v marked gone", l)
		}
	}
}

func TestGonePassReadsTheLastDay(t *testing.T) {
	e := retireEnv(t)
	retireInsert(t, e, goneStreakRows("fake-a", "swift-2")...)
	e.clock.Add(goneWindow) // the first attempts are now more than 24 hours old
	goneRunPass(t, e)
	if ns := goneNotices(t, e); len(ns) != 0 {
		t.Errorf("notices %+v from a streak older than a day, want none", ns)
	}
}

// TestLedgerGoneClearsAfterAGoodCall: a call that ends ok on the vendor after the mark clears it at the next pass,
// and a later streak marks the listing again. A cache hit and a row an app posted do not clear it.
func TestLedgerGoneClearsAfterAGoodCall(t *testing.T) {
	e := retireEnv(t)
	retireInsert(t, e, goneStreakRows("fake-a", "swift-2")...)
	goneRunPass(t, e) // marks the listing gone at now
	if l := goneListing(t, e, "fake-a", "swift-2"); l.GoneReason != "ledger" {
		t.Fatalf("listing %+v, want gone by ledger", l)
	}

	hit := retireCall("swift-2", "support.pinned", -10*time.Minute, 0)
	hit.CacheStatus = core.CacheHit
	posted := retireCall("swift-2", "support.pinned", -20*time.Minute, 0)
	posted.Trusted, posted.Source = false, core.SourceIngest
	retireInsert(t, e, hit, posted)
	e.clock.Add(time.Hour)
	goneRunPass(t, e)
	if l := goneListing(t, e, "fake-a", "swift-2"); l.GoneReason != "ledger" {
		t.Fatalf("listing %+v after a cache hit and a posted row, want still gone", l)
	}

	retireInsert(t, e, retireCall("swift-2", "support.pinned", -30*time.Minute, 0.00008))
	goneRunPass(t, e)
	if l := goneListing(t, e, "fake-a", "swift-2"); !l.GoneSince.IsZero() || l.GoneReason != "" {
		t.Fatalf("listing %+v after an ok call, want back", l)
	}
	if ns := goneNotices(t, e); len(ns) != 1 {
		t.Errorf("%d model.gone notices, want still 1", len(ns))
	}

	// Five unavailable attempts after the ok call: gone again, with a second notice.
	var rows []core.CallRow
	for i := range 5 {
		r := retireCall("swift-2", "support.pinned", -40*time.Minute-time.Duration(i)*3*time.Minute, 0)
		r.Status, r.ErrorKind, r.CostSource = "error", core.ErrUnavailable, core.CostNone
		rows = append(rows, r)
	}
	retireInsert(t, e, rows...)
	e.clock.Add(time.Hour)
	goneRunPass(t, e)
	if l := goneListing(t, e, "fake-a", "swift-2"); l.GoneReason != "ledger" || !l.GoneSince.Equal(e.clock.Now()) {
		t.Fatalf("listing %+v, want gone again since %v", l, e.clock.Now())
	}
	if ns := goneNotices(t, e); len(ns) != 2 {
		t.Errorf("%d model.gone notices, want 2", len(ns))
	}
}
