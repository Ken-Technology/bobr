// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// A vendor that answers 404 model not found gives a trusted ledger row of kind unavailable on that vendor and
// vendor model, the call goes on to the next vendor, and the gone pass's ledger read counts the row.
func TestMissingModelGivesUnavailableRows(t *testing.T) {
	srv := servertest.Start(t)
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, b)
	a.SetMissing("small-1")

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"Say hi"}],"model":"small-1"}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s, want fake-b to serve it", resp.StatusCode, body)
	}
	srv.Settle(t)

	ctx := context.Background()
	type row struct {
		vendor, vendorModel, status, kind, source string
		trusted                                   bool
		at                                        time.Time
	}
	rows, err := srv.Store.Pool().Query(ctx, `SELECT vendor, vendor_model, status, error_kind, source, trusted, started_at
		FROM calls WHERE project = 'demo' ORDER BY attempt`)
	if err != nil {
		t.Fatal(err)
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.vendor, &r.vendorModel, &r.status, &r.kind, &r.source, &r.trusted, &r.at); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("rows %+v, want one per attempt: fake-a, then fake-b", got)
	}
	missing := got[0]
	if missing.vendor != "fake-a" || missing.vendorModel != "small-1" || missing.status != "error" ||
		missing.kind != string(core.ErrUnavailable) || !missing.trusted {
		t.Errorf("fake-a row %+v, want a trusted error of kind unavailable on small-1", missing)
	}
	if got[1].vendor != "fake-b" || got[1].status != "ok" {
		t.Errorf("fake-b row %+v, want ok", got[1])
	}

	since := missing.at.Add(-time.Hour)
	if streaks, err := srv.Store.UnavailableStreaks(ctx, "demo", since); err != nil || len(streaks) != 0 {
		t.Fatalf("streaks %+v %v after one attempt, want none yet", streaks, err)
	}

	// Four earlier calls, 3 minutes apart, that fake-a answered the same way: with the real row they make a streak.
	var earlier []core.CallRow
	for i := 1; i <= 4; i++ {
		id := core.NewID()
		earlier = append(earlier, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo",
			StartedAt: missing.at.Add(-time.Duration(i) * 3 * time.Minute), Operation: "support.reply", Group: "support",
			Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Status: "error",
			ErrorKind: core.ErrUnavailable, CostSource: core.CostNone, CacheStatus: "off", Trusted: true, Source: core.SourceGateway})
	}
	if _, err := srv.Store.InsertCalls(ctx, earlier); err != nil {
		t.Fatal(err)
	}
	streaks, err := srv.Store.UnavailableStreaks(ctx, "demo", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(streaks) != 1 {
		t.Fatalf("streaks %+v, want one", streaks)
	}
	s := streaks[0]
	if s.Vendor != "fake-a" || s.VendorModel != "small-1" || s.Attempts != 5 || s.Calls != 5 || !s.Last.Equal(missing.at.UTC()) ||
		!s.First.Equal(missing.at.Add(-12*time.Minute).UTC()) {
		t.Errorf("streak %+v, want 5 attempts on fake-a/small-1 ending with the real row", s)
	}
}
