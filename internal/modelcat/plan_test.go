// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// onlyGates keeps the registered gates whose order keep accepts for one test, so a gate a later file adds does
// not change what a test of the basic gates sees.
func onlyGates(t *testing.T, keep func(order int) bool) {
	t.Helper()
	saved := gates
	gates = slices.DeleteFunc(slices.Clone(gates), func(g gate) bool { return !keep(g.order) })
	t.Cleanup(func() { gates = saved })
}

func basicGates(order int) bool { return order <= 30 }

// swiftPlan is family swift's plan on newCatStore, members acme/swift-1 to acme/swift-3 and the listings given.
func swiftPlan(t *testing.T, listings ...core.Listing) (*Service, *catStore, *famPlan) {
	t.Helper()
	st := newCatStore()
	st.models = []core.CatalogModel{
		{ID: "acme/swift-1", Lab: "acme", Name: "swift-1", Family: "acme/swift", ReleaseDate: "2026-01-15", Status: "ga"},
		{ID: "acme/swift-2", Lab: "acme", Name: "swift-2", Family: "acme/swift", ReleaseDate: "2026-06-01", Status: "ga"},
		swift3(),
	}
	st.listings = listings
	s := newCatService(t, st)
	p, err := s.loadPlan(context.Background(), "demo", "swift", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return s, st, p
}

func TestLoadPlan(t *testing.T) {
	gone := listing("fake-a", "swift-1", "acme/swift-1")
	gone.GoneSince = now
	_, _, p := swiftPlan(t, listing("fake-a", "swift-2", "acme/swift-2"), listing("fake-a", "odd", ""), gone)
	if p.Name != "swift" || p.From != "swift-2" || p.Version != 3 || p.Anchor.ID != "acme/swift-2" || len(p.Members) != 3 ||
		p.Actor != "catalog" || p.ActorKind != "system" || p.Trigger != "catalog" || p.Snap == nil {
		t.Fatalf("plan %+v", p)
	}
	if len(p.Listed) != 1 || len(p.Listed["acme/swift-2"]) != 1 {
		t.Errorf("listed %+v, want only the matched listing that is not gone", p.Listed)
	}

	st := newCatStore()
	s := newCatService(t, st)
	if _, err := s.loadPlan(context.Background(), "demo", "quill", RunOptions{}); err == nil || err.Error() != "family quill does not exist" {
		t.Errorf("unknown family: %v", err)
	}
	if _, err := s.loadPlan(context.Background(), "demo", "swift", RunOptions{}); err != errNoAnchor {
		t.Errorf("current model's identity not in the catalog: %v, want errNoAnchor", err)
	}
}

func TestFamilyUsers(t *testing.T) {
	small := core.ModelSpec{Catalog: "acme/small-1", Types: []core.OperationType{core.TypeChat}}
	snap := &core.Snapshot{
		Settings: core.SettingsSpec{Defaults: core.Settings{Model: "small-1"}},
		Models:   map[string]core.ModelSpec{"swift-2": swift2(), "small-1": small},
		Families: map[string]core.FamilySpec{"swift": {CatalogFamily: "acme/swift", Current: "swift-2"}},
		Groups: map[string]core.GroupSpec{
			"fam":  {Settings: core.Settings{Model: "swift"}},
			"none": {},
		},
		Operations: map[string]core.OperationSpec{
			"a.own":     {Group: "none", Settings: core.Settings{Model: "swift"}},
			"b.group":   {Group: "fam"},
			"c.variant": {Group: "none", Variants: []core.Variant{{Name: "stable", Weight: 90}, {Name: "trial", Weight: 10, Settings: core.Settings{Model: "swift"}}}},
			"d.pinned":  {Group: "fam", Settings: core.Settings{Model: "swift-2"}},
			"e.small":   {Group: "none", Settings: core.Settings{Model: "small-1"}},
			"f.default": {Group: "none"},
		},
		Overrides: []core.OverrideSpec{{Tenant: "t1", Operation: "e.small", Settings: core.Settings{Model: "swift"}}},
	}
	members := map[string]bool{"acme/swift-1": true, "acme/swift-2": true, "acme/swift-3": true}
	moved, pinned := familyUsers(snap, "swift", members)
	if want := []string{"a.own", "b.group", "c.variant"}; !slices.Equal(moved, want) {
		t.Errorf("moved %v, want %v", moved, want)
	}
	if want := map[string]string{"d.pinned": "swift-2"}; !reflect.DeepEqual(pinned, want) {
		t.Errorf("pinned %v, want %v", pinned, want)
	}

	moved, pinned = familyUsers(&core.Snapshot{}, "swift", members)
	if moved == nil || len(moved) != 0 || len(pinned) != 0 {
		t.Errorf("no operations: moved %#v, pinned %v", moved, pinned)
	}
}

// basicVerdict runs the basic gates on m.
func basicVerdict(t *testing.T, s *Service, p *famPlan, m core.CatalogModel) verdict {
	t.Helper()
	onlyGates(t, basicGates)
	return s.selectMember(context.Background(), p, m)
}

func TestBasicGates(t *testing.T) {
	s, _, p := swiftPlan(t, listing("fake-c", "swift-3", "acme/swift-3"))
	preview := swift3()
	preview.Status = "preview"
	if v := basicVerdict(t, s, p, preview); v.Kind != "skip" || v.Reason != "acme/swift-3 is preview, not ga" {
		t.Errorf("preview: %+v", v)
	}
	same := core.CatalogModel{ID: "acme/swift-2b", Name: "swift-2b", Family: "acme/swift", ReleaseDate: "2026-06-01", Status: "ga"}
	if v := basicVerdict(t, s, p, same); v.Kind != "tie" || v.Reason != "acme/swift-2b has the same release date as swift-2 (acme/swift-2), 2026-06-01" {
		t.Errorf("same day: %+v", v)
	}
	if v := basicVerdict(t, s, p, p.Members[0]); v.Kind != "skip" {
		t.Errorf("older: %+v", v)
	}
	if v := basicVerdict(t, s, p, p.Anchor); v.Kind != "skip" {
		t.Errorf("the anchor: %+v", v)
	}
	undated := swift3()
	undated.ReleaseDate = ""
	if v := basicVerdict(t, s, p, undated); v.Kind != "skip" {
		t.Errorf("no release date: %+v", v)
	}
	if v := basicVerdict(t, s, p, swift3()); v.Kind != "wait" || v.Reason != "no vendor in swift-2's route serves it" {
		t.Errorf("listed outside the route: %+v", v)
	}
	if p.Served != nil || p.NotYet != nil {
		t.Errorf("a wait set Served %v and NotYet %v", p.Served, p.NotYet)
	}

	since := now.Add(-time.Hour)
	onB := listing("fake-b", "swift-3", "acme/swift-3")
	onB.FirstSeen = since
	s, _, p = swiftPlan(t, onB)
	if v := basicVerdict(t, s, p, swift3()); v.Kind != "pass" {
		t.Fatalf("listed on fake-b: %+v", v)
	}
	if want := []core.VendorSince{{Vendor: "fake-b", Since: since}}; !reflect.DeepEqual(p.Served, want) || !slices.Equal(p.NotYet, []string{"fake-a"}) {
		t.Errorf("served %+v, not yet %v", p.Served, p.NotYet)
	}

	s, _, p = swiftPlan(t, listing("fake-b", "swift-3", "acme/swift-3"), listing("fake-a", "swift-3", "acme/swift-3"))
	basicVerdict(t, s, p, swift3())
	if len(p.Served) != 2 || p.Served[0].Vendor != "fake-a" || p.Served[1].Vendor != "fake-b" || len(p.NotYet) != 0 {
		t.Errorf("served %+v, not yet %v: want fake-a then fake-b, in route order", p.Served, p.NotYet)
	}
}

func TestManualSkipsGates(t *testing.T) {
	s, _, p := swiftPlan(t)
	p.Manual = true
	if v := s.selectMember(context.Background(), p, swift3()); v.Kind != "pass" {
		t.Fatalf("manual: %+v, want pass", v)
	}
	if !slices.Contains(p.WouldHold, "no vendor in swift-2's route serves it") {
		t.Errorf("would hold %v", p.WouldHold)
	}
	preview := swift3()
	preview.Status = "preview"
	if v := s.selectMember(context.Background(), p, preview); v.Kind != "skip" {
		t.Errorf("manual preview: %+v, want skip", v)
	}
}

func TestFollowReason(t *testing.T) {
	at := time.Date(2026, 11, 23, 14, 5, 59, 0, time.UTC)
	if got, want := followReason("acme/swift-3", []core.VendorSince{{Vendor: "fake-a", Since: at}}),
		"follow latest: acme/swift-3 served by fake-a since 2026-11-23 14:05 UTC"; got != want {
		t.Errorf("one vendor: %q, want %q", got, want)
	}
	other := at.Add(26 * time.Hour).In(time.FixedZone("x", 3600))
	if got, want := followReason("acme/swift-3", []core.VendorSince{{Vendor: "fake-a", Since: at}, {Vendor: "fake-b", Since: other}}),
		"follow latest: acme/swift-3 served by fake-a since 2026-11-23 14:05 UTC, fake-b since 2026-11-24 16:05 UTC"; got != want {
		t.Errorf("two vendors: %q, want %q", got, want)
	}
}

// Two newer members with one release date that both pass are a tie: one tie item, and the family moves to neither.
func TestPlanTieOnCandidate(t *testing.T) {
	onlyGates(t, func(order int) bool { return order <= 30 || order == 60 })
	b := swift3()
	b.ID, b.Name = "acme/swift-3b", "swift-3b"
	s, st, p := swiftPlan(t, listing("fake-a", "swift-3", "acme/swift-3"), listing("fake-a", "swift-3b", "acme/swift-3b"))
	p.Members = append(p.Members, b)
	rr := &RunResult{}
	if err := s.planFamily(context.Background(), p, rr); err != nil {
		t.Fatal(err)
	}
	if len(st.reviews) != 1 || st.reviews[0].Kind != "tie" || st.reviews[0].Subject != "family:swift:acme/swift-3b" {
		t.Fatalf("review items %+v, want one tie for acme/swift-3b", st.reviews)
	}
	if d := string(st.reviews[0].Details); !strings.Contains(d, `"release_date":"2026-11-20"`) || !strings.Contains(d, "acme/swift-3 ") {
		t.Errorf("tie details %s", d)
	}
	if len(rr.Moves) != 0 || len(st.notices) != 0 || p.To != "" {
		t.Errorf("a tie moved %+v, sent %+v", rr.Moves, st.notices)
	}
}

// A newer member that waits sends one family.waiting notice, and a second plan sends none.
func TestPlanWaitsOnce(t *testing.T) {
	onlyGates(t, basicGates)
	s, st, p := swiftPlan(t)
	rr := &RunResult{}
	if err := s.planFamily(context.Background(), p, rr); err != nil {
		t.Fatal(err)
	}
	if len(st.notices) != 1 || len(rr.Notices) != 1 {
		t.Fatalf("notices %+v, want one", st.notices)
	}
	n := st.notices[0]
	if n.Type != "family.waiting" || n.Subject != "family:swift:acme/swift-3" ||
		string(n.Data) != `{"current":"swift-2","family":"swift","model":"acme/swift-3","reason":"no vendor in swift-2's route serves it"}` {
		t.Errorf("notice %+v (data %s)", n, n.Data)
	}
	if err := s.planFamily(context.Background(), p, nil); err != nil || len(st.notices) != 1 {
		t.Errorf("a second plan: %v, %d notices", err, len(st.notices))
	}
}

func TestRegisterGateTwicePanics(t *testing.T) {
	onlyGates(t, func(int) bool { return true })
	noop := func(context.Context, *Service, *famPlan, core.CatalogModel) verdict { return passVerdict }
	for _, c := range []struct {
		order int
		name  string
	}{{10, "another"}, {11, "status"}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("registerGate(%d, %s) did not panic", c.order, c.name)
				}
			}()
			registerGate(c.order, c.name, noop)
		}()
	}
}
