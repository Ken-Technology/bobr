// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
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

// basicAndBuild is the basic gates and gate 60, which builds the model.
func basicAndBuild(order int) bool { return order <= 30 || order == gateFrom }

// onlySteps keeps no registered pass or after-move hook for one test, but those it registers itself.
func onlySteps(t *testing.T) {
	t.Helper()
	savedPasses, savedHooks := passes, afterMoves
	passes, afterMoves = nil, nil
	t.Cleanup(func() { passes, afterMoves = savedPasses, savedHooks })
}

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
	onlyGates(t, basicGates)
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

// A member released the same day as the current one is one tie review item, and the family does not move.
func TestPlanTieOnAnchorDate(t *testing.T) {
	onlyGates(t, basicAndBuild)
	same := core.CatalogModel{ID: "acme/swift-2b", Lab: "acme", Name: "swift-2b", Family: "acme/swift", ReleaseDate: "2026-06-01", Status: "ga"}
	s, st, p := swiftPlan(t, listing("fake-a", "swift-2b", "acme/swift-2b"))
	p.Members = slices.Insert(p.Members, 2, same)
	if err := s.planFamily(context.Background(), p, &RunResult{}); err != nil {
		t.Fatal(err)
	}
	if len(st.reviews) != 1 || st.reviews[0].Kind != "tie" || st.reviews[0].Subject != "family:swift:acme/swift-2b" {
		t.Fatalf("review items %+v, want one tie for acme/swift-2b", st.reviews)
	}
	var details map[string]string
	if err := json.Unmarshal(st.reviews[0].Details, &details); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"family": "swift", "current": "swift-2", "model": "acme/swift-2b", "release_date": "2026-06-01",
		"reason": "acme/swift-2b has the same release date as swift-2 (acme/swift-2), 2026-06-01"}
	if !reflect.DeepEqual(details, want) {
		t.Errorf("tie details %v, want %v", details, want)
	}
	if len(st.puts) != 0 || p.To != "" {
		t.Errorf("a tie wrote %+v", st.puts)
	}
}

// The passes run by order before the families are planned, and one that fails does not stop the rest.
func TestPlanPasses(t *testing.T) {
	onlyGates(t, basicAndBuild)
	onlySteps(t)
	s, st, _ := swiftPlan(t)
	s.Estimator = unknownEstimator{}
	var ran []string
	registerPass(20, "list", func(_ context.Context, _ *Service, project string, _ *RunResult, _ RunOptions) error {
		ran = append(ran, "list:"+project)
		st.listings = append(st.listings, listing("fake-a", "swift-3", "acme/swift-3"))
		return nil
	})
	registerPass(10, "broken", func(context.Context, *Service, string, *RunResult, RunOptions) error {
		ran = append(ran, "broken")
		return errors.New("the pass failed")
	})
	rr := &RunResult{}
	if err := s.plan(context.Background(), "demo", rr, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ran, []string{"broken", "list:demo"}) {
		t.Errorf("passes ran %v, want broken then list, by order", ran)
	}
	// The planner saw the listing the pass added: the family moved.
	if len(rr.Moves) != 1 || rr.Moves[0].ToCatalog != "acme/swift-3" || st.snap.Families["swift"].Current != "swift-3" {
		t.Errorf("moves %+v, family %+v", rr.Moves, st.snap.Families["swift"])
	}
}

// The after-move hooks run by order once the move row is stored. Evals a hook adds are stored with UpdateMove and
// go out in the notice; a hook that fails does not stop the rest.
func TestAfterMoveHooks(t *testing.T) {
	onlyGates(t, basicAndBuild)
	onlySteps(t)
	s, st, p := swiftPlan(t, listing("fake-a", "swift-3", "acme/swift-3"))
	s.Estimator = unknownEstimator{}
	var ran []string
	registerAfterMove(20, "evals", func(_ context.Context, _ *Service, ms *moveState) error {
		ran = append(ran, "evals")
		if ms.Move.ID == 0 || ms.Plan != p || ms.Msg.MoveID != ms.Move.ID {
			t.Errorf("hook got move %+v, message %+v", ms.Move, ms.Msg)
		}
		ms.Move.Evals = append(ms.Move.Evals, core.CompareResult{ID: "cmp-1", Operation: "support.reply", Done: true})
		ms.Msg.Evals = append(ms.Msg.Evals, "support.reply: no change")
		return nil
	})
	registerAfterMove(10, "broken", func(context.Context, *Service, *moveState) error {
		ran = append(ran, "broken")
		return errors.New("the hook failed")
	})
	rr := &RunResult{}
	if err := s.planFamily(context.Background(), p, rr); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ran, []string{"broken", "evals"}) {
		t.Errorf("hooks ran %v, want broken then evals, by order", ran)
	}
	if len(st.updates) != 1 || len(st.moves) != 1 || len(st.moves[0].Evals) != 1 || st.moves[0].Evals[0].ID != "cmp-1" {
		t.Errorf("stored moves %+v after updates %+v, want one with the eval", st.moves, st.updates)
	}
	if len(rr.Moves) != 1 || len(rr.Moves[0].Evals) != 1 {
		t.Errorf("run moves %+v", rr.Moves)
	}
	var msg core.MoveMessage
	if len(st.notices) != 1 || json.Unmarshal(st.notices[0].Data, &msg) != nil || !slices.Equal(msg.Evals, []string{"support.reply: no change"}) {
		t.Errorf("notices %+v, want one family.moved with the eval line", st.notices)
	}
}

// A carried price on any entry of a vendor makes its price line unknown, not only one on the vendor's first entry.
func TestMovePriceLineCarried(t *testing.T) {
	onlyGates(t, basicAndBuild)
	onlySteps(t)
	s, st, p := swiftPlan(t, listing("fake-a", "swift-3", "acme/swift-3"))
	s.Estimator = unknownEstimator{}
	st.offers = []core.Offer{{Provider: "demo-a", ProviderModel: "swift-3", ModelID: "acme/swift-3", Price: core.Price{Input: 3, Output: 12}}}
	p.FromSpec.Route = []core.Tier{{Vendors: []core.RouteVendor{
		{Vendor: "fake-a", VendorModel: "swift-2"},
		{Vendor: "fake-a", VendorModel: "swift-2", Lane: core.LaneBatch, Price: &core.Price{Input: 1, Output: 4}},
	}}}
	if err := s.planFamily(context.Background(), p, &RunResult{}); err != nil {
		t.Fatal(err)
	}
	var msg core.MoveMessage
	if len(st.notices) != 1 || json.Unmarshal(st.notices[0].Data, &msg) != nil {
		t.Fatalf("notices %+v, want one family.moved", st.notices)
	}
	want := []core.PriceLine{{Vendor: "fake-a", Old: core.Price{Input: 2, Output: 8}, New: core.Price{Input: 3, Output: 12, Source: "catalog"},
		Unknown: true}}
	if !reflect.DeepEqual(msg.Prices, want) {
		t.Errorf("price lines %+v, want %+v", msg.Prices, want)
	}
}

// A caller that goes away once the family is written still gets the whole move: the move row and the notice.
func TestMoveFinishesWhenCallerGone(t *testing.T) {
	onlyGates(t, basicAndBuild)
	onlySteps(t)
	s, st, p := swiftPlan(t, listing("fake-a", "swift-3", "acme/swift-3"))
	s.Estimator = unknownEstimator{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st.afterPut = func(in core.PutObject) {
		if in.Kind == core.KindFamily {
			cancel()
		}
	}
	rr := &RunResult{}
	if err := s.planFamily(ctx, p, rr); err != nil {
		t.Fatalf("caller gone after the family write: %v", err)
	}
	if st.snap.Families["swift"].Current != "swift-3" || len(st.moves) != 1 || len(rr.Moves) != 1 || len(st.updates) != 0 {
		t.Errorf("family %+v, stored moves %+v, run moves %+v", st.snap.Families["swift"], st.moves, rr.Moves)
	}
	if len(st.notices) != 1 || st.notices[0].Type != "family.moved" || len(rr.Notices) != 1 {
		t.Errorf("notices %+v, want one family.moved", st.notices)
	}
}

// A planner that holds a notice's lock is sending it: another sends nothing, and sends it once the lock is free.
func TestNoticeOnceLocked(t *testing.T) {
	onlyGates(t, basicGates)
	s, st, p := swiftPlan(t)
	lock := "catalog.notice:demo:family.waiting:family:swift:acme/swift-3"
	st.locked = map[string]bool{lock: true}
	if err := s.planFamily(context.Background(), p, nil); err != nil || len(st.notices) != 0 {
		t.Fatalf("lock held elsewhere: %v, notices %+v", err, st.notices)
	}
	delete(st.locked, lock)
	if err := s.planFamily(context.Background(), p, nil); err != nil || len(st.notices) != 1 || len(st.locked) != 0 {
		t.Errorf("lock free: %v, notices %+v, locks held %v", err, st.notices, st.locked)
	}
}
