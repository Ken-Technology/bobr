// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func TestListsVendor(t *testing.T) {
	for _, c := range []struct {
		name string
		spec core.VendorSpec
		want bool
	}{
		{"openai, no catalog block", core.VendorSpec{Adapter: "openai"}, true},
		{"openai, key in a header", core.VendorSpec{Adapter: "openai", Auth: core.AuthHeader}, true},
		{"openai, another auth mode", core.VendorSpec{Adapter: "openai", Auth: "aws_sigv4"}, false},
		{"openai, on a platform", core.VendorSpec{Adapter: "openai", Platform: "vertex"}, false},
		{"anthropic, no catalog block", core.VendorSpec{Adapter: "anthropic"}, false},
		{"openai, list off", core.VendorSpec{Adapter: "openai", Catalog: &core.VendorCatalog{List: "off"}}, false},
		{"anthropic, opted in", core.VendorSpec{Adapter: "anthropic", Catalog: &core.VendorCatalog{List: "openai"}}, true},
		{"bound", core.VendorSpec{Adapter: "anthropic", Catalog: &core.VendorCatalog{Provider: "acme"}}, true},
	} {
		if got := ListsVendor(c.spec); got != c.want {
			t.Errorf("%s: ListsVendor = %v, want %v", c.name, got, c.want)
		}
	}
	if got := VendorStateName("demo", "fake-a"); got != "vendors:demo/fake-a" {
		t.Errorf("VendorStateName = %q", got)
	}
}

// A vendor on the openai adapter with no catalog block is listed for its ids: they are stored matched to nothing
// and open no review item. Each vendor a run tried keeps its own state; an unbound one that fails fails no run.
func TestVendorListsUnbound(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	a.SetModels(fakevendor.Model{ID: "small-1"}, fakevendor.Model{ID: "large-1"})
	b.Key = "sk-fake-b" // fake-b's spec has no key, so its list is refused with 401
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"`+a.URL+`/v1"}`)
	factsPut(t, e, core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"`+b.URL+`/v1"}`)
	factsPut(t, e, core.KindVendor, "fake-c", `{"adapter":"openai","base_url":"https://fake-c.example.com/v1","catalog":{"list":"off"}}`)

	rr, err := e.s.Run(ctx, "vendors", "demo", RunOptions{})
	if err != nil || rr.Run.Status != "ok" || rr.Run.Counts["listings"] != 2 || rr.Run.Counts["matched"] != 0 ||
		rr.Run.Counts["unmatched"] != 0 || rr.Run.Counts["failed_vendors"] != 1 ||
		!strings.HasPrefix(rr.Run.Error, "fake-b: ") || !strings.Contains(rr.Run.Error, "HTTP 401") {
		t.Fatalf("vendors run %+v %v, want ok with fake-a's two ids and fake-b failed", rr.Run, err)
	}
	ls, err := e.st.ListListings(ctx, "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || ls[0].Vendor != "fake-a" || ls[0].VendorModel != "large-1" || ls[1].VendorModel != "small-1" ||
		ls[0].ModelID != "" || ls[0].MatchedBy != "" || ls[1].ModelID != "" || ls[1].MatchedBy != "" {
		t.Fatalf("listings %+v, want fake-a's large-1 and small-1 matched to nothing", ls)
	}
	if n := e.count(t, "review_items", "kind = 'unmatched'"); n != 0 {
		t.Errorf("%d unmatched review items, want none for a vendor with no catalog block", n)
	}

	state := func(vendor string) core.SourceState {
		t.Helper()
		st, err := e.st.GetSourceState(ctx, VendorStateName("demo", vendor))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := state("fake-a"); st.LastRun != rr.Run.ID || st.LastOKRun != rr.Run.ID || !st.LastOKAt.Equal(now) || st.Failures != 0 || st.LastError != "" {
		t.Errorf("fake-a state %+v, want a good list in run %d", st, rr.Run.ID)
	}
	if st := state("fake-b"); st.LastRun != rr.Run.ID || st.LastOKRun != 0 || st.Failures != 1 || !strings.Contains(st.LastError, "HTTP 401") {
		t.Errorf("fake-b state %+v, want one failure with HTTP 401", st)
	}
	if st := state("fake-c"); st.LastRun != 0 {
		t.Errorf("fake-c state %+v, want none: its list is off", st)
	}
	if st, err := e.st.GetSourceState(ctx, "vendors:demo"); err != nil || st.Failures != 0 || st.LastOKRun != rr.Run.ID {
		t.Errorf("vendors:demo state %+v %v, want the run ok", st, err)
	}

	got, err := e.s.VendorStates(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Vendor != "fake-a" || got[1].Vendor != "fake-b" {
		t.Fatalf("VendorStates %+v, want fake-a and fake-b", got)
	}
	if g := got[0]; !g.LastRun.Equal(now) || !g.LastOKAt.Equal(now) || g.Failures != 0 || g.LastError != "" || g.Listed != 2 {
		t.Errorf("fake-a %+v, want listed 2, good now", g)
	}
	if g := got[1]; !g.LastRun.Equal(now) || !g.LastOKAt.IsZero() || g.Failures != 1 || !strings.Contains(g.LastError, "HTTP 401") || g.Listed != 0 {
		t.Errorf("fake-b %+v, want one failure, never good", g)
	}

	// A dry run writes no vendor state.
	e.clock.Add(time.Hour)
	if dry, err := e.s.Run(ctx, "vendors", "demo", RunOptions{DryRun: true}); err != nil || dry.Run.Status != "dry_run" {
		t.Fatalf("dry run %+v %v", dry.Run, err)
	}
	if st := state("fake-b"); st.Failures != 1 || st.LastRun != rr.Run.ID {
		t.Errorf("after a dry run: fake-b state %+v, want it unchanged", st)
	}

	// Bound, fake-b fails the run as before, since no bound vendor listed; fake-a's list still counts for it.
	e.clock.Add(time.Hour)
	factsPut(t, e, core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"`+b.URL+`/v1","catalog":{"provider":"acme"}}`)
	rr2, err := e.s.Run(ctx, "vendors", "demo", RunOptions{})
	if err != nil || rr2.Run.Status != "failed" || !strings.HasPrefix(rr2.Run.Error, "fake-b: ") {
		t.Fatalf("with fake-b bound: %+v %v, want the run failed", rr2.Run, err)
	}
	if st := state("fake-b"); st.Failures != 2 || st.LastRun != rr2.Run.ID {
		t.Errorf("fake-b state %+v, want two failures in a row", st)
	}
	if st := state("fake-a"); st.LastOKRun != rr2.Run.ID || !st.LastOKAt.Equal(now.Add(2*time.Hour)) {
		t.Errorf("fake-a state %+v, want its list good in run %d", st, rr2.Run.ID)
	}
}
