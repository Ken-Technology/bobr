// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// familyOf turns snap's operations that run model into operations that run family fam, whose current model is
// model, so each resolves to the same model through the family.
func familyOf(snap *core.Snapshot, fam, model string) *core.Snapshot {
	snap.Families = map[string]core.FamilySpec{fam: {CatalogFamily: "acme/" + fam, Current: model, Follow: "latest"}}
	snap.FamilyVersion = map[string]int64{fam: 1}
	for name, op := range snap.Operations {
		if op.Settings.Model == model {
			op.Settings.Model = fam
			snap.Operations[name] = op
		}
	}
	return snap
}

// An operation that names a family gets cache plans: the planner resolves it to the family's current model.
func TestPlannerFamily(t *testing.T) {
	f := planSetup(t)
	f.reg.snap = familyOf(planSnapshot(), "small", "small-1")
	f.search.answer("support.reply/a", planPassing(planSig))
	f.search.answer("support.long/default", planPassing(planSig))
	f.round(t, &planTestNotifier{name: "server"})
	for _, key := range [][2]string{{"support.reply", "a"}, {"support.long", "default"}} {
		if rows := f.history(t, key[0], key[1]); len(rows) != 1 || !rows[0].Active {
			t.Errorf("%s/%s: plans %+v, want one active", key[0], key[1], rows)
		}
	}
	if w := f.warns(t); len(w) != 0 {
		t.Errorf("warnings %v, want none", w)
	}
}

// The levers simulate a family operation as they simulate the same operation on the family's current model.
func TestLeversFamily(t *testing.T) {
	in := core.CacheSimulateInput{Project: "demo", Operation: "support.reply", Plans: []core.CachePlan{{Affinity: "signature"}}}
	l, st, _ := leversNew()
	st.calls = leversCalls(200, 20, 30*time.Millisecond, "fake-a")
	want, err := l.Simulate(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	l, st, reg := leversNew()
	st.calls = leversCalls(200, 20, 30*time.Millisecond, "fake-a")
	reg.snap = familyOf(leversSnapshot(), "small", "small-1")
	got, err := l.Simulate(context.Background(), in)
	if err != nil {
		t.Fatalf("simulate on a family: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("on a family %+v\nwant %+v", got, want)
	}
}

// The lane prediction of a family operation is that of the same operation on the family's current model.
func TestLanesFamily(t *testing.T) {
	f := laneNewFixture(t)
	want := lanePredict(t, f.lanes(), 20, core.LaneSync, core.LaneFlex)
	f.snap = familyOf(laneSnapshot(), "small", "small-1")
	if got := lanePredict(t, f.lanes(), 20, core.LaneSync, core.LaneFlex); !reflect.DeepEqual(got, want) {
		t.Errorf("on a family %+v\nwant %+v", got, want)
	}
}

// A call of a family operation is explained with the rules of the family's current model's route, not the
// adapter's defaults: here the route's rules keep no cache.
func TestExplainFamily(t *testing.T) {
	st := testdb.Store(t)
	p, c := explainBase(explainT0.Add(-1500*time.Millisecond), 1), explainBase(explainT0, 2)
	explainSeed(t, st, p, c)
	none := core.PromptCacheRules{Mode: core.PromptCacheNone}
	want := explainOf(t, st, explainSnapshot(none, true, core.CacheScopeTenant), c.id)
	if want.PromptCache == nil || want.PromptCache.Cause != core.CauseNoCache {
		t.Fatalf("on the model: %+v, want cause no_cache", want.PromptCache)
	}
	got := explainOf(t, st, familyOf(explainSnapshot(none, true, core.CacheScopeTenant), "small", "small-1"), c.id)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("on a family %+v\nwant %+v", got, want)
	}
}

// The predictions and the calibration read a family operation's route as the family's current model's.
func TestPredictCalibrateFamily(t *testing.T) {
	calls := leversCalls(10, 2, time.Second, "fake-a")
	model, fam := leversSnapshot(), familyOf(leversSnapshot(), "small", "small-1")

	wantV, wantIDs, wantHold, err := predictVendors(model, "support.reply", core.DefaultVariant, calls, nil)
	if err != nil {
		t.Fatal(err)
	}
	gotV, gotIDs, gotHold, err := predictVendors(fam, "support.reply", core.DefaultVariant, calls, nil)
	if err != nil || !reflect.DeepEqual(gotV, wantV) || !reflect.DeepEqual(gotIDs, wantIDs) || gotHold != wantHold {
		t.Errorf("predictVendors on a family: %+v %v %v %v, want %+v %v %v", gotV, gotIDs, gotHold, err, wantV, wantIDs, wantHold)
	}

	want := calibrateRules(model, "openai", "fake-a", "small-1", calls)
	if want != *leversRulesA() {
		t.Fatalf("calibrateRules on the model = %+v, want the route's %+v", want, *leversRulesA())
	}
	if got := calibrateRules(fam, "openai", "fake-a", "small-1", calls); got != want {
		t.Errorf("calibrateRules on a family = %+v, want %+v", got, want)
	}

	// New snapshots: a resolver keeps the view of a snapshot it saw, as snapshots never change.
	model, fam = leversSnapshot(), familyOf(leversSnapshot(), "small", "small-1")
	for _, snap := range []*core.Snapshot{model, fam} {
		spec := snap.Models["small-1"]
		spec.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1",
			PromptCacheRules: &core.PromptCacheRules{Mode: core.PromptCacheNone}}}}}
		snap.Models["small-1"] = spec
	}
	if !predictRouteNone(model, "support.reply") || !predictRouteNone(fam, "support.reply") {
		t.Errorf("predictRouteNone: %v on the model, %v on a family; want true for both",
			predictRouteNone(model, "support.reply"), predictRouteNone(fam, "support.reply"))
	}
}
