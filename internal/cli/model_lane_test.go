// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// laneSpec is a model with tier 0 fake-a sync (s1) and tier 1 fake-b sync (s2), priced at input 1 and output 2.
func laneSpec() core.ModelSpec {
	return core.ModelSpec{
		Types: []core.OperationType{core.TypeChat},
		Price: core.Price{Input: 1, Output: 2},
		Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "s1"}}},
			{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "s2"}}},
		},
	}
}

// laneJSON is v as JSON, to compare a spec before and after a helper ran.
func laneJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// laneWantRefusal checks err is a laneError whose message for model m1 is want.
func laneWantRefusal(t *testing.T, err error, want string) {
	t.Helper()
	var le laneError
	if !errors.As(err, &le) || le.named("m1") != want {
		t.Fatalf("error %v, want the refusal %q", err, want)
	}
}

func TestLaneAddDefaultsVendorModel(t *testing.T) {
	in := laneSpec()
	before := laneJSON(t, in)
	out, err := laneAdd(in, 0, core.RouteVendor{Vendor: "fake-a", Lane: core.LaneFlex})
	if err != nil {
		t.Fatal(err)
	}
	want := []core.RouteVendor{{Vendor: "fake-a", VendorModel: "s1"}, {Vendor: "fake-a", VendorModel: "s1", Lane: core.LaneFlex}}
	if !reflect.DeepEqual(out.Route[0].Vendors, want) {
		t.Fatalf("tier 0: %+v, want %+v", out.Route[0].Vendors, want)
	}
	if got := laneJSON(t, in); got != before {
		t.Fatalf("laneAdd changed its input:\n%s\nwas\n%s", got, before)
	}
	// The copy shares no vendor list with the input: a change to one never shows in the other.
	out.Route[0].Vendors[0].VendorModel = "changed"
	if in.Route[0].Vendors[0].VendorModel != "s1" {
		t.Fatal("the result shares tier 0's vendor list with the input")
	}

	// A vendor model given is kept, and a batch entry is added the same way.
	out, err = laneAdd(laneSpec(), 1, core.RouteVendor{Vendor: "fake-b", VendorModel: "s2-batch", Lane: core.LaneBatch})
	if err != nil || len(out.Route[1].Vendors) != 2 || out.Route[1].Vendors[1].VendorModel != "s2-batch" || out.Route[1].Vendors[1].Lane != core.LaneBatch {
		t.Fatalf("batch entry with a vendor model: %+v, %v", out.Route, err)
	}
}

func TestLaneAddRefusesTierPastLast(t *testing.T) {
	in := laneSpec()
	_, err := laneAdd(in, 2, core.RouteVendor{Vendor: "fake-a", Lane: core.LaneFlex})
	laneWantRefusal(t, err, "model m1 has 2 tiers: --tier counts from 0")
	_, err = laneAdd(in, -1, core.RouteVendor{Vendor: "fake-a", Lane: core.LaneFlex})
	laneWantRefusal(t, err, "model m1 has 2 tiers: --tier counts from 0")

	in.Route = in.Route[:1]
	_, err = laneAdd(in, 1, core.RouteVendor{Vendor: "fake-a", Lane: core.LaneFlex})
	laneWantRefusal(t, err, "model m1 has 1 tier: --tier counts from 0")
}

func TestLaneAddNeedsSyncEntryForDefault(t *testing.T) {
	// fake-b has a sync entry, but in tier 1, not tier 0.
	_, err := laneAdd(laneSpec(), 0, core.RouteVendor{Vendor: "fake-b", Lane: core.LaneBatch})
	laneWantRefusal(t, err, "tier 0 of model m1 has no sync entry for vendor fake-b; give --vendor-model")

	// A flex entry is no sync entry to copy from.
	in, err := laneAdd(laneSpec(), 0, core.RouteVendor{Vendor: "fake-c", VendorModel: "c1", Lane: core.LaneFlex})
	if err != nil {
		t.Fatal(err)
	}
	_, err = laneAdd(in, 0, core.RouteVendor{Vendor: "fake-c", Lane: core.LaneBatch})
	laneWantRefusal(t, err, "tier 0 of model m1 has no sync entry for vendor fake-c; give --vendor-model")

	// Only a flex or batch entry is added.
	for _, lane := range []string{"", core.LaneSync, "slow"} {
		if _, err := laneAdd(laneSpec(), 0, core.RouteVendor{Vendor: "fake-a", Lane: lane}); err == nil {
			t.Errorf("laneAdd with lane %q: no error", lane)
		}
	}
}

func TestLaneAddKeepsOtherTiers(t *testing.T) {
	in := laneSpec()
	price := &core.Price{Input: 0.5, Output: 1}
	out, err := laneAdd(in, 0, core.RouteVendor{Vendor: "fake-a", Lane: core.LaneFlex, ServiceTier: "flex", Price: price})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Route[1], in.Route[1]) || !reflect.DeepEqual(out.Price, in.Price) || !reflect.DeepEqual(out.Types, in.Types) {
		t.Fatalf("laneAdd changed more than tier 0: %+v", out)
	}
	if out.Route[0].Vendors[0].Price != nil {
		t.Fatalf("the sync entry got a price: %+v", out.Route[0].Vendors[0].Price)
	}
	if got := out.Route[0].Vendors[1]; got.Price != price || got.ServiceTier != "flex" {
		t.Fatalf("the new entry: %+v, want the price and service tier given", got)
	}

	// A duplicate is bobr's model check's to refuse, not laneAdd's: it adds the entry.
	again, err := laneAdd(out, 0, core.RouteVendor{Vendor: "fake-a", Lane: core.LaneFlex})
	if err != nil || len(again.Route[0].Vendors) != 3 {
		t.Fatalf("a second flex entry: %+v, %v", again.Route[0].Vendors, err)
	}
}

func TestLaneRemove(t *testing.T) {
	// fake-a flex in tier 0 next to its sync entry, fake-b batch alone in a tier 2.
	in := laneSpec()
	in.Route[0].Vendors = append(in.Route[0].Vendors, core.RouteVendor{Vendor: "fake-a", VendorModel: "s1", Lane: core.LaneFlex})
	in.Route = append(in.Route, core.Tier{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "s2", Lane: core.LaneBatch}}})
	before := laneJSON(t, in)

	out, err := laneRemove(in, "fake-a", core.LaneFlex)
	if err != nil {
		t.Fatal(err)
	}
	if want := []core.RouteVendor{{Vendor: "fake-a", VendorModel: "s1"}}; !reflect.DeepEqual(out.Route[0].Vendors, want) || len(out.Route) != 3 {
		t.Fatalf("after removing fake-a flex: %+v", out.Route)
	}
	if got := laneJSON(t, in); got != before {
		t.Fatalf("laneRemove changed its input:\n%s\nwas\n%s", got, before)
	}

	// A tier left with no entry is dropped.
	out, err = laneRemove(out, "fake-b", core.LaneBatch)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := laneJSON(t, out), laneJSON(t, laneSpec()); got != want {
		t.Fatalf("after removing both entries:\n%s\nwant\n%s", got, want)
	}

	// An entry the route does not hold is a refusal, and so is the wrong lane.
	_, err = laneRemove(out, "fake-a", core.LaneFlex)
	laneWantRefusal(t, err, "model m1 has no flex entry for vendor fake-a")
	_, err = laneRemove(in, "fake-a", core.LaneBatch)
	laneWantRefusal(t, err, "model m1 has no batch entry for vendor fake-a")

	// A sync entry is never removed, whichever way its lane is spelled.
	for _, lane := range []string{core.LaneSync, ""} {
		got, err := laneRemove(in, "fake-a", lane)
		if err == nil || laneJSON(t, got) != before {
			t.Errorf("laneRemove of lane %q: error %v, route %+v", lane, err, got.Route)
		}
	}
}
