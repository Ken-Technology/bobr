// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A vendor's first list is its baseline; the next check after it lists one more id opens one new_model item.
func TestUpstreamNewModelAtVendor(t *testing.T) {
	srv, v := vendorSlice(t)
	items := func() []core.InboxItem {
		t.Helper()
		got, err := srv.Store.ListInboxItems(context.Background(), core.InboxQuery{Project: srv.Project, Kinds: []string{core.InboxNewModel}})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	setList(v, "small-1")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("first check %+v", res.Runs)
	}
	if got := items(); len(got) != 0 {
		t.Fatalf("the first list stored %+v", got)
	}

	srv.clock.Add(time.Minute)
	setList(v, "small-1", "swift-1")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("second check %+v", res.Runs)
	}
	got := items()
	if len(got) != 1 {
		t.Fatalf("after one more id: %+v", got)
	}
	if it := got[0]; it.ID != "new_model:fake-a/swift-1" || it.State != core.InboxOpen || it.Actions[0] != core.InboxActAddModel ||
		it.Title != "fake-a lists swift-1, a model this project does not use yet." || it.PriceConfirmed == nil || !*it.PriceConfirmed {
		t.Errorf("item %+v", it)
	}
}
