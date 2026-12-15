// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A vendor lists a newer id, and the inbox shows a new version within one check, Review switch first.
func TestUpstreamNewVersionWithinOneCheck(t *testing.T) {
	srv, v := vendorSlice(t)
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-1017"}]},
		{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`, "--reason", "send the dated id")
	setList(v, "small-1-1017")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("first check %+v", res.Runs)
	}
	items := func() []core.InboxItem {
		t.Helper()
		got, err := srv.Store.ListInboxItems(context.Background(), core.InboxQuery{Project: srv.Project, Kinds: []string{core.InboxNewVersion}})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := items(); len(got) != 0 {
		t.Fatalf("before the newer id: %+v", got)
	}

	srv.clock.Add(time.Minute)
	setList(v, "small-1-1017", "small-1-1214")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("second check %+v", res.Runs)
	}
	got := items()
	if len(got) != 1 {
		t.Fatalf("after one check: %+v", got)
	}
	it := got[0]
	if it.ID != "new_version:fake-a/small-1-1214:small-1" || it.State != core.InboxOpen || !it.Guess || len(it.Actions) == 0 ||
		it.Actions[0] != core.InboxActReviewSwitch || it.VendorModel != "small-1-1214" || it.Model != "small-1" ||
		it.Title != "fake-a lists small-1-1214, which looks like a newer version of small-1 (a guess from its name)." {
		t.Errorf("item %+v", it)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/small-1-1214", ""); resp.StatusCode != 404 {
		t.Errorf("ask added the model: %d", resp.StatusCode)
	}
}
