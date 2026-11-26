// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// laneSnap is the demo's small-1: tier 0 vendor-a on sync, flex (service tier flex, half price) and batch;
// tier 1 vendor-b on sync and batch.
func laneSnap() *core.Snapshot {
	half := &core.Price{Input: 0.5, Output: 1}
	return &core.Snapshot{Project: "demo", Models: map[string]core.ModelSpec{"small-1": {
		Price: core.Price{Input: 1, Output: 2},
		Route: []core.Tier{
			{Vendors: []core.RouteVendor{
				{Vendor: "vendor-a", VendorModel: "small-1"},
				{Vendor: "vendor-a", VendorModel: "small-1", Lane: core.LaneFlex, ServiceTier: "flex", Price: half},
				{Vendor: "vendor-a", VendorModel: "small-1", Lane: core.LaneBatch, Price: half},
			}},
			{Vendors: []core.RouteVendor{
				{Vendor: "vendor-b", VendorModel: "small-1"},
				{Vendor: "vendor-b", VendorModel: "small-1", Lane: core.LaneBatch, Price: half},
			}},
		},
	}}}
}

// syncNext resolves as the registry does: the model's sync route, its vendors' endpoints and the hash. privacy,
// when set, is the requirement tenancy would put on the result; vendors, the operation's Settings.Vendors;
// credential, the tenant key id tenancy would put on the route's first entry.
type syncNext struct {
	privacy    *core.PrivacyNeed
	vendors    []string
	credential string
}

func (n syncNext) Resolve(_ context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	spec := snap.Models["small-1"]
	route, err := core.EffectiveRoute("small-1", spec.Route, nil)
	if err != nil {
		return nil, err
	}
	if n.credential != "" {
		route[0].Vendors[0].Credential = n.credential
	}
	spec.Route = route
	res := &core.Resolved{Operation: in.Operation, ModelName: "small-1", Model: spec, Privacy: n.privacy,
		Vendors: map[string]core.VendorEndpoint{"vendor-a": {Adapter: "openai"}, "vendor-b": {Adapter: "anthropic"}}}
	res.Settings.Vendors = n.vendors
	res.ConfigHash = registry.ConfigHash(res)
	return res, nil
}

func routeOf(tiers []core.Tier) string {
	var out []string
	for _, t := range tiers {
		var vs []string
		for _, rv := range t.Vendors {
			vs = append(vs, rv.Vendor+"@"+rv.LaneOf())
		}
		out = append(out, "["+strings.Join(vs, " ")+"]")
	}
	return strings.Join(out, " ")
}

// Lane flex gives small-1 its flex route, lane flex, a hash of its own that is ConfigHash of the result, and the
// sync endpoints only.
func TestLaneResolverFlexRoute(t *testing.T) {
	snap := laneSnap()
	l := LaneResolver{Next: syncNext{}}
	sync, err := l.Resolve(context.Background(), snap, core.ResolveInput{Operation: "op.reply"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := l.Resolve(context.Background(), snap, core.ResolveInput{Operation: "op.reply", Lane: core.LaneFlex})
	if err != nil {
		t.Fatal(err)
	}
	if got := routeOf(res.Model.Route); got != "[vendor-a@flex]" || res.Model.Route[0].Vendors[0].ServiceTier != "flex" {
		t.Fatalf("flex route %s", got)
	}
	if res.Lane != core.LaneFlex || res.ConfigHash == sync.ConfigHash || res.ConfigHash != registry.ConfigHash(res) {
		t.Fatalf("lane %q hash %s, sync hash %s", res.Lane, res.ConfigHash, sync.ConfigHash)
	}
	if len(res.Vendors) != 2 || res.Vendors["vendor-a"].Adapter != "openai" || res.Vendors["vendor-b"].Adapter != "anthropic" {
		t.Fatalf("vendors %+v", res.Vendors)
	}
	batch, err := l.Resolve(context.Background(), snap, core.ResolveInput{Operation: "op.reply", Lane: core.LaneBatch})
	if err != nil || routeOf(batch.Model.Route) != "[vendor-a@batch] [vendor-b@batch]" || batch.Lane != core.LaneBatch {
		t.Fatalf("batch route %v %+v", err, batch)
	}
}

// With the operation's Settings.Vendors set, a lane's route is each named vendor's entry in the lane, one per
// tier, in that order; a named vendor with no entry in the lane is left out.
func TestLaneResolverSettingsVendors(t *testing.T) {
	snap := laneSnap()
	l := LaneResolver{Next: syncNext{vendors: []string{"vendor-b", "vendor-a"}}}
	res, err := l.Resolve(context.Background(), snap, core.ResolveInput{Operation: "op.reply", Lane: core.LaneBatch})
	if err != nil || routeOf(res.Model.Route) != "[vendor-b@batch] [vendor-a@batch]" {
		t.Fatalf("batch route %v %+v", err, res)
	}
	if res, err = l.Resolve(context.Background(), snap, core.ResolveInput{Operation: "op.reply", Lane: core.LaneFlex}); err != nil ||
		routeOf(res.Model.Route) != "[vendor-a@flex]" {
		t.Fatalf("flex route %v %+v", err, res)
	}
	l = LaneResolver{Next: syncNext{vendors: []string{"vendor-b"}}}
	if _, err := l.Resolve(context.Background(), snap, core.ResolveInput{Operation: "op.reply", Lane: core.LaneFlex}); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), "model small-1 has no flex entry") {
		t.Fatalf("flex with vendor-b only: %v", err)
	}
}

// A config with a privacy requirement is refused on flex and on batch with kind privacy, and passes on sync.
func TestLaneResolverPrivacy(t *testing.T) {
	l := LaneResolver{Next: syncNext{privacy: &core.PrivacyNeed{NoTraining: true}}}
	for _, lane := range []string{core.LaneFlex, core.LaneBatch} {
		_, err := l.Resolve(context.Background(), laneSnap(), core.ResolveInput{Lane: lane})
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy ||
			ve.Message != "lane "+lane+" cannot meet a privacy requirement: the call runs on sync only" {
			t.Fatalf("lane %s: %v", lane, err)
		}
	}
	if res, err := l.Resolve(context.Background(), laneSnap(), core.ResolveInput{Lane: core.LaneSync}); err != nil || res.Lane != "" {
		t.Fatalf("sync: %v %+v", err, res)
	}
}

// A config with an entry on a tenant's own key is refused on flex with kind privacy, since the flex entries run
// on the operator's key, and passes on sync with the key kept.
func TestLaneResolverTenantKey(t *testing.T) {
	l := LaneResolver{Next: syncNext{credential: "tk_1"}}
	_, err := l.Resolve(context.Background(), laneSnap(), core.ResolveInput{Lane: core.LaneFlex})
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy ||
		ve.Message != "lane flex runs on the operator's key: a call on a tenant's own key runs on sync only" {
		t.Fatalf("flex: %v", err)
	}
	res, err := l.Resolve(context.Background(), laneSnap(), core.ResolveInput{Lane: core.LaneSync})
	if err != nil || res.Model.Route[0].Vendors[0].Credential != "tk_1" {
		t.Fatalf("sync: %v %+v", err, res)
	}
}

// A model with no flex entry: an error wrapping ErrInvalid that names the model and the lane.
func TestLaneResolverNoEntry(t *testing.T) {
	snap := laneSnap()
	spec := snap.Models["small-1"]
	spec.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "vendor-a", VendorModel: "small-1"}}}}
	snap.Models["small-1"] = spec
	_, err := LaneResolver{Next: syncNext{}}.Resolve(context.Background(), snap, core.ResolveInput{Lane: core.LaneFlex})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "model small-1 has no flex entry") {
		t.Fatalf("%v", err)
	}
}

// With no hint, a sync resolve is Next's result as it is: the same route, no lane, the same hash.
func TestLaneResolverSyncUntouched(t *testing.T) {
	snap := laneSnap()
	want, _ := syncNext{}.Resolve(context.Background(), snap, core.ResolveInput{})
	for _, lane := range []string{"", core.LaneSync} {
		got, err := LaneResolver{Next: syncNext{}}.Resolve(context.Background(), snap, core.ResolveInput{Lane: lane})
		if err != nil || !reflect.DeepEqual(got, want) || got.Lane != "" {
			t.Fatalf("lane %q: %v\n got %+v\nwant %+v", lane, err, got, want)
		}
	}
}

// A route hint puts its vendor first in a tier of its own and drops the excluded targets, on sync (the route Next
// returned) and on flex; excluding every entry is an ErrInvalid error; the snapshot is never written.
func TestRouteHint(t *testing.T) {
	snap := laneSnap()
	before, _ := json.Marshal(snap)
	l := LaneResolver{Next: syncNext{}}
	resolve := func(lane, first string, excluded ...string) (*core.Resolved, error) {
		return l.Resolve(WithRouteHint(context.Background(), first, excluded), snap, core.ResolveInput{Lane: lane})
	}

	res, err := resolve("", "vendor-b")
	if err != nil || routeOf(res.Model.Route) != "[vendor-b@sync] [vendor-a@sync]" || res.Lane != core.LaneSync ||
		res.ConfigHash != registry.ConfigHash(res) {
		t.Fatalf("first vendor-b: %v %+v", err, res)
	}
	if res, err = resolve(core.LaneSync, "vendor-a", "vendor-a@sync"); err != nil || routeOf(res.Model.Route) != "[vendor-b@sync]" {
		t.Fatalf("vendor-a@sync excluded: %v %+v", err, res)
	}
	if res, err = resolve(core.LaneSync, "vendor-a", "vendor-a@flex", "vendor-a@batch"); err != nil ||
		routeOf(res.Model.Route) != "[vendor-a@sync] [vendor-b@sync]" {
		t.Fatalf("other lanes excluded: %v %+v", err, res)
	}
	if _, err = resolve(core.LaneSync, "vendor-a", "vendor-a@sync", "vendor-b@sync"); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), "no target left for this row") {
		t.Fatalf("every sync entry excluded: %v", err)
	}
	if res, err = resolve(core.LaneBatch, "vendor-b"); err != nil || routeOf(res.Model.Route) != "[vendor-b@batch] [vendor-a@batch]" {
		t.Fatalf("batch, first vendor-b: %v %+v", err, res)
	}
	if _, err = resolve(core.LaneFlex, "vendor-a", "vendor-a@flex"); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("flex target excluded: %v", err)
	}
	if after, _ := json.Marshal(snap); string(after) != string(before) {
		t.Fatal("the hint wrote into the snapshot")
	}
}
