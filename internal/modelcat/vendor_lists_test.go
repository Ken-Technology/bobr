// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// unlistable is an adapter no lister serves, as a speech or a mapped adapter is.
const unlistable = "unlistable"

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: unlistable, Types: []core.OperationType{core.TypeChat}})
}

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
		{"no lister, prices only", core.VendorSpec{Adapter: unlistable, Catalog: &core.VendorCatalog{Prices: "manual"}}, false},
		{"no lister, bound", core.VendorSpec{Adapter: unlistable, Catalog: &core.VendorCatalog{Provider: "acme"}}, false},
		{"no lister, opted in", core.VendorSpec{Adapter: unlistable, Catalog: &core.VendorCatalog{List: "openai"}}, true},
		{"a list that names no lister", core.VendorSpec{Adapter: unlistable, Catalog: &core.VendorCatalog{List: "opnai"}}, true},
	} {
		if got := ListsVendor(c.spec); got != c.want {
			t.Errorf("%s: ListsVendor = %v, want %v", c.name, got, c.want)
		}
	}
	if got := VendorStateName("demo", "fake-a"); got != "vendors:demo/fake-a" {
		t.Errorf("VendorStateName = %q", got)
	}
}

// NotListedReason says why each vendor ListsVendor refuses is not listed, and nothing for one it lists.
func TestNotListedReason(t *testing.T) {
	const noLister = "this vendor's adapter cannot list models; set catalog.list to a lister it serves, such as openai, to list it"
	const noBlock = "it has no catalog block; add one to list it"
	for _, c := range []struct {
		name string
		spec core.VendorSpec
		want string
	}{
		{"listed", core.VendorSpec{Adapter: "openai"}, ""},
		{"opted in", core.VendorSpec{Adapter: unlistable, Catalog: &core.VendorCatalog{List: "openai"}}, ""},
		{"list off", core.VendorSpec{Adapter: "openai", Catalog: &core.VendorCatalog{List: "off"}}, "its catalog.list is off"},
		{"list off, no lister", core.VendorSpec{Adapter: unlistable, Catalog: &core.VendorCatalog{List: "off"}}, "its catalog.list is off"},
		{"no lister, a block that sets prices", core.VendorSpec{Adapter: unlistable, Catalog: &core.VendorCatalog{Prices: "manual"}}, noLister},
		{"no lister, no block", core.VendorSpec{Adapter: unlistable}, noLister},
		{"anthropic, no block", core.VendorSpec{Adapter: "anthropic"}, noBlock},
		{"openai on a platform, no block", core.VendorSpec{Adapter: "openai", Platform: "vertex"}, noBlock},
	} {
		if got := NotListedReason(c.spec); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if listed := ListsVendor(c.spec); listed != (c.want == "") {
			t.Errorf("%s: ListsVendor %v, but the reason is %q", c.name, listed, c.want)
		}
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

// A project whose only listed vendor has no catalog block never fails a vendors run, however often that list
// fails: the source's own state stays good, so it never goes stale and sends no catalog.stale, while the vendor's
// own state counts its failures in a row.
func TestVendorListsUnboundFailuresNeverFailTheRun(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	b := fakevendor.Start(t)
	b.Key = "sk-fake-b" // fake-b's spec has no key, so its list is refused with 401
	factsPut(t, e, core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"`+b.URL+`/v1"}`)
	for i := 1; i <= staleFailures; i++ {
		e.clock.Add(time.Hour)
		rr, err := e.s.Run(ctx, "vendors", "demo", RunOptions{})
		if err != nil || rr.Run.Status != "ok" || rr.Run.Counts["listings"] != 0 || rr.Run.Counts["failed_vendors"] != 1 ||
			!strings.HasPrefix(rr.Run.Error, "fake-b: ") {
			t.Fatalf("run %d: %+v %v, want ok with fake-b failed", i, rr.Run, err)
		}
	}
	st, err := e.st.GetSourceState(ctx, "vendors:demo")
	if err != nil {
		t.Fatal(err)
	}
	if st.Failures != 0 || st.LastError != "" || isStale(st, e.clock.Now(), time.Hour) {
		t.Errorf("vendors:demo state %+v, want good and not stale", st)
	}
	vs, err := e.st.GetSourceState(ctx, VendorStateName("demo", "fake-b"))
	if err != nil || vs.Failures != staleFailures || vs.LastOKRun != 0 || !strings.Contains(vs.LastError, "HTTP 401") {
		t.Errorf("fake-b state %+v %v, want %d failures in a row", vs, err, staleFailures)
	}
}

// A bound vendor is matched as before in a run that also lists an unbound one: only the bound vendor's id no rule
// matched counts as unmatched and opens a review item; the unbound vendor's id is matched to nothing even where a
// bound vendor's offer would match it; an anthropic vendor with no catalog block is never asked for its list.
func TestVendorListsBoundUnchanged(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	if rr, err := e.s.Run(ctx, "demo", "", RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("demo run %+v %v", rr.Run, err)
	}
	a, b, c := fakevendor.Start(t), fakevendor.Start(t), fakevendor.Start(t)
	a.SetModels(fakevendor.Model{ID: "swift-1"}, fakevendor.Model{ID: "small-1"})
	b.SetModels(fakevendor.Model{ID: "swift-2"})
	c.SetModels(fakevendor.Model{ID: "large-1"})
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"`+a.URL+`/v1","catalog":{"provider":"demo-a"}}`)
	factsPut(t, e, core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"`+b.URL+`/v1"}`)
	factsPut(t, e, core.KindVendor, "fake-c", `{"adapter":"anthropic","base_url":"`+c.URL+`"}`)

	rr, err := e.s.Run(ctx, "vendors", "demo", RunOptions{})
	if err != nil || rr.Run.Status != "ok" || rr.Run.Counts["listings"] != 3 || rr.Run.Counts["matched"] != 1 ||
		rr.Run.Counts["unmatched"] != 1 || rr.Run.Counts["failed_vendors"] != 0 {
		t.Fatalf("vendors run %+v %v, want 3 listings, 1 matched, 1 unmatched", rr.Run, err)
	}
	ls, err := e.st.ListListings(ctx, "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range ls {
		got = append(got, l.Vendor+"/"+l.VendorModel+"="+l.ModelID+":"+l.MatchedBy)
	}
	if want := []string{"fake-a/small-1=:", "fake-a/swift-1=acme/swift-1:offer", "fake-b/swift-2=:"}; !slices.Equal(got, want) {
		t.Errorf("listings %v, want %v", got, want)
	}
	if n := e.count(t, "review_items", "kind = 'unmatched' AND subject = 'fake-a/small-1'"); n != 1 {
		t.Errorf("%d unmatched items for fake-a/small-1, want 1", n)
	}
	if n := e.count(t, "review_items", "kind = 'unmatched'"); n != 1 {
		t.Errorf("%d unmatched items, want only fake-a's", n)
	}
	if reqs := c.Requests(); len(reqs) != 0 {
		t.Errorf("fake-c got %d requests, want none: it is on anthropic with no catalog block", len(reqs))
	}
	if st, err := e.st.GetSourceState(ctx, VendorStateName("demo", "fake-c")); err != nil || st.LastRun != 0 {
		t.Errorf("fake-c state %+v %v, want none", st, err)
	}

	// fake-a's catalog block taken away: its next list keeps its listings, matched to no identity, and opens no item.
	e.clock.Add(time.Hour)
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"`+a.URL+`/v1"}`)
	if rr, err := e.s.Run(ctx, "vendors", "demo", RunOptions{}); err != nil || rr.Run.Status != "ok" ||
		rr.Run.Counts["listings"] != 3 || rr.Run.Counts["matched"] != 0 || rr.Run.Counts["unmatched"] != 0 {
		t.Fatalf("vendors run with fake-a unbound %+v %v, want 3 listings matched to nothing", rr.Run, err)
	}
	if ls, err = e.st.ListListings(ctx, "demo", "fake-a"); err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || ls[0].ModelID != "" || ls[1].ModelID != "" || ls[1].VendorModel != "swift-1" || !ls[1].GoneSince.IsZero() {
		t.Errorf("fake-a listings %+v, want small-1 and swift-1 live and matched to nothing", ls)
	}
	if n := e.count(t, "review_items", "kind = 'unmatched'"); n != 1 {
		t.Errorf("%d unmatched items, want still only the first run's", n)
	}
}

// A vendor whose adapter no lister serves is not listed, even with a catalog block: it never enters a run's Failed
// and gets no state of its own, however many runs pass, so it never opens a source_failing item. A vendor beside it
// on the openai adapter is listed as before.
func TestVendorListsSkipVendorsNoListerServes(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	a.SetModels(fakevendor.Model{ID: "small-1"})
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"`+a.URL+`/v1","catalog":{"prices":"manual"}}`)
	factsPut(t, e, core.KindVendor, "fake-b", `{"adapter":"`+unlistable+`","base_url":"`+b.URL+`/v1","catalog":{"prices":"manual"}}`)
	for i := 1; i <= staleFailures; i++ {
		e.clock.Add(time.Hour)
		rr, err := e.s.Run(ctx, "vendors", "demo", RunOptions{})
		if err != nil || rr.Run.Status != "ok" || rr.Run.Counts["listings"] != 1 || rr.Run.Counts["failed_vendors"] != 0 || rr.Run.Error != "" {
			t.Fatalf("run %d: %+v %v, want ok with fake-a's id and nothing failed", i, rr.Run, err)
		}
	}
	if reqs := b.Requests(); len(reqs) != 0 {
		t.Errorf("fake-b got %d requests, want none: no lister serves its adapter", len(reqs))
	}
	if st, err := e.st.GetSourceState(ctx, VendorStateName("demo", "fake-b")); err != nil || st.LastRun != 0 || st.Failures != 0 {
		t.Errorf("fake-b state %+v %v, want none", st, err)
	}
	if st, err := e.st.GetSourceState(ctx, VendorStateName("demo", "fake-a")); err != nil || st.Failures != 0 || !st.LastOKAt.Equal(e.clock.Now()) {
		t.Errorf("fake-a state %+v %v, want a good list now", st, err)
	}
	got, err := e.s.VendorStates(ctx, "demo")
	if err != nil || len(got) != 1 || got[0].Vendor != "fake-a" {
		t.Fatalf("VendorStates %+v %v, want only fake-a", got, err)
	}
	list, err := e.s.VendorListedModels(ctx, "demo", "fake-b")
	if err != nil || list.Vendor != "fake-b" || list.ListedAt != nil || len(list.Models) != 0 ||
		list.NotListed != "this vendor's adapter cannot list models; set catalog.list to a lister it serves, such as openai, to list it" {
		t.Errorf("fake-b's listed models %+v %v, want none, never listed, and why", list, err)
	}
	if list, err := e.s.VendorListedModels(ctx, "demo", "fake-a"); err != nil || list.ListedAt == nil || list.NotListed != "" {
		t.Errorf("fake-a's listed models %+v %v, want listed and no reason", list, err)
	}
}

// A listed vendor's answer carries no not_listed key, as before the field existed. Once its catalog.list is off, the
// answer says why and keeps the ids and the time of its last list.
func TestVendorListedModelsAfterListOff(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	a := fakevendor.Start(t)
	a.SetModels(fakevendor.Model{ID: "small-1"})
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"`+a.URL+`/v1","catalog":{"prices":"manual"}}`)
	e.clock.Add(time.Hour)
	if rr, err := e.s.Run(ctx, "vendors", "demo", RunOptions{}); err != nil || rr.Run.Status != "ok" || rr.Run.Counts["listings"] != 1 {
		t.Fatalf("run: %+v %v, want fake-a's id listed", rr.Run, err)
	}
	list, err := e.s.VendorListedModels(ctx, "demo", "fake-a")
	if err != nil || list.ListedAt == nil || len(list.Models) != 1 || list.NotListed != "" {
		t.Fatalf("listed: %+v %v, want small-1 and no reason", list, err)
	}
	if raw, err := json.Marshal(list); err != nil || strings.Contains(string(raw), "not_listed") {
		t.Errorf("listed answer %s %v, want no not_listed key", raw, err)
	}

	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"`+a.URL+`/v1","catalog":{"list":"off","prices":"manual"}}`)
	if err := e.s.registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	list, err = e.s.VendorListedModels(ctx, "demo", "fake-a")
	if err != nil || list.ListedAt == nil || len(list.Models) != 1 || list.Models[0].ID != "small-1" || list.NotListed != "its catalog.list is off" {
		t.Errorf("list off: %+v %v, want small-1 kept, the last list's time, and why", list, err)
	}
}

// A vendor write that sets catalog.list to a name no lister has is refused, with the listers' names. A vendor stored
// with one before keeps it through a write of another field, and its list fails each run with the same words.
func TestVendorCatalogListNamesNoLister(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	const want = "catalog.list names opnai, which is not a lister; the listers are anthropic, openai, or off"
	put := func(spec string) error {
		_, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: "fake-b", Spec: json.RawMessage(spec),
			Reason: "test", Actor: "admin", ActorKind: "key"})
		return err
	}
	if err := put(`{"adapter":"` + unlistable + `","base_url":"http://127.0.0.1:9/v1","catalog":{"list":"opnai"}}`); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), want) {
		t.Fatalf("a list that names no lister: %v, want ErrInvalid %q", err, want)
	}
	for _, list := range []string{"openai", "anthropic", "off", ""} {
		if err := put(`{"adapter":"` + unlistable + `","base_url":"http://127.0.0.1:9/v1","catalog":{"list":"` + list + `"}}`); err != nil {
			t.Fatalf("list %q: %v", list, err)
		}
	}

	// Stored before writes refused it: the run fails fake-b with the words a write gives.
	if _, err := e.st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{catalog,list}', '"opnai"')
		WHERE project = 'demo' AND kind = 'vendor' AND name = 'fake-b'`); err != nil {
		t.Fatal(err)
	}
	if err := put(`{"adapter":"` + unlistable + `","base_url":"http://127.0.0.1:8/v1","catalog":{"list":"opnai"}}`); err != nil {
		t.Fatalf("a write that keeps the stored list: %v, want it taken", err)
	}
	rr, err := e.s.Run(ctx, "vendors", "demo", RunOptions{})
	if err != nil || rr.Run.Counts["failed_vendors"] != 1 || rr.Run.Error != "fake-b: "+want {
		t.Fatalf("vendors run %+v %v, want fake-b failed with %q", rr.Run, err, want)
	}
}
