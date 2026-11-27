// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// exampleRoute is tier 0: vendor-a on sync, flex and batch; tier 1: vendor-b on sync and batch.
func exampleRoute() []core.Tier {
	return []core.Tier{
		{Vendors: []core.RouteVendor{
			{Vendor: "vendor-a", VendorModel: "m-a"},
			{Vendor: "vendor-a", VendorModel: "m-a", Lane: core.LaneFlex},
			{Vendor: "vendor-a", VendorModel: "m-a", Lane: core.LaneBatch},
		}},
		{Vendors: []core.RouteVendor{
			{Vendor: "vendor-b", VendorModel: "m-b", Lane: core.LaneSync},
			{Vendor: "vendor-b", VendorModel: "m-b", Lane: core.LaneBatch},
		}},
	}
}

// laneVendorsOf is each tier's vendors.
func laneVendorsOf(route []core.Tier) [][]string {
	var out [][]string
	for _, tier := range route {
		var names []string
		for _, rv := range tier.Vendors {
			names = append(names, rv.Vendor+"@"+rv.LaneOf())
		}
		out = append(out, names)
	}
	return out
}

// A lane's route keeps that lane's entries in tier order, drops empty tiers, and with a vendor order is each
// named vendor's entry in the lane, one per tier, leaving out a vendor with none.
func TestLaneRoute(t *testing.T) {
	route := exampleRoute()
	for _, c := range []struct {
		name    string
		vendors []string
		lane    string
		want    [][]string
	}{
		{"batch", nil, core.LaneBatch, [][]string{{"vendor-a@batch"}, {"vendor-b@batch"}}},
		{"flex drops the empty tier", nil, core.LaneFlex, [][]string{{"vendor-a@flex"}}},
		{"sync with the empty lane", nil, core.LaneSync, [][]string{{"vendor-a@sync"}, {"vendor-b@sync"}}},
		{"vendor order", []string{"vendor-b", "vendor-a"}, core.LaneBatch, [][]string{{"vendor-b@batch"}, {"vendor-a@batch"}}},
		{"a vendor with no entry in the lane", []string{"vendor-b", "vendor-a"}, core.LaneFlex, [][]string{{"vendor-a@flex"}}},
		{"no entry at all", []string{"vendor-c"}, core.LaneBatch, nil},
	} {
		if got := laneVendorsOf(LaneRoute(route, c.vendors, c.lane)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if !reflect.DeepEqual(route, exampleRoute()) {
		t.Error("LaneRoute changed the route it was given")
	}
}

// A privacy requirement refuses the flex and batch lanes with privacy_unmet's message, never sync. A security rule.
func TestLaneAllowed(t *testing.T) {
	private := &core.Resolved{Privacy: &core.PrivacyNeed{NoTraining: true}}
	for _, lane := range []string{core.LaneFlex, core.LaneBatch} {
		err := LaneAllowed(private, lane)
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy ||
			ve.Message != "lane "+lane+" cannot meet a privacy requirement: the call runs on sync only" {
			t.Errorf("%s with a requirement: %v", lane, err)
		}
	}
	if err := LaneAllowed(private, core.LaneSync); err != nil {
		t.Errorf("sync with a requirement: %v", err)
	}
	for _, res := range []*core.Resolved{{}, {Privacy: &core.PrivacyNeed{}}, nil} {
		for _, lane := range []string{core.LaneSync, core.LaneFlex, core.LaneBatch} {
			if err := LaneAllowed(res, lane); err != nil {
				t.Errorf("%s with no requirement (%+v): %v", lane, res, err)
			}
		}
	}
}

// keyedRoute is exampleRoute's sync entries, each on a tenant key when every is set (an exclusive key, or
// tenant_keys required), else only the first (a fallback key's route: the key's tier, then the operator's route).
func keyedRoute(every bool) []core.Tier {
	a, b := core.RouteVendor{Vendor: "vendor-a", VendorModel: "m-a"}, core.RouteVendor{Vendor: "vendor-b", VendorModel: "m-b", Lane: core.LaneSync}
	ka, kb := a, b
	ka.Credential, kb.Credential = "tk_a", "tk_b"
	if every {
		return []core.Tier{{Vendors: []core.RouteVendor{ka}}, {Vendors: []core.RouteVendor{kb}}}
	}
	return []core.Tier{{Vendors: []core.RouteVendor{ka}}, {Vendors: []core.RouteVendor{a}}, {Vendors: []core.RouteVendor{b}}}
}

// A route whose every entry runs on a tenant's own key is refused the batch lane with kind privacy, since a vendor
// batch runs on the operator's key; a fallback key's route, which keeps the operator's entries, is not. A
// security rule.
func TestLaneAllowedTenantKeysOnly(t *testing.T) {
	only := &core.Resolved{Model: core.ModelSpec{Route: keyedRoute(true)}}
	err := LaneAllowed(only, core.LaneBatch)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy ||
		ve.Message != "lane batch runs on the operator's key: this call runs on the tenant's own key only" {
		t.Errorf("batch on tenant keys only: %v", err)
	}
	if err := LaneAllowed(only, core.LaneSync); err != nil {
		t.Errorf("sync on tenant keys only: %v", err)
	}
	for _, res := range []*core.Resolved{{Model: core.ModelSpec{Route: keyedRoute(false)}}, {Model: core.ModelSpec{Route: []core.Tier{}}}} {
		if err := LaneAllowed(res, core.LaneBatch); err != nil {
			t.Errorf("batch on %v: %v", res.Model.Route, err)
		}
	}
}

// typesAdapter is a batch adapter of the chat type with no limits of its own; offers reads nothing else of it.
type typesAdapter struct{ core.BatchAdapter }

func (typesAdapter) Types() []core.OperationType { return []core.OperationType{core.TypeChat} }
func (typesAdapter) Defaults() core.VendorBatch  { return core.VendorBatch{} }

// A group resolved to a route on tenant keys only gets no batch offer, only its sync entries, and is noted kept
// off a lane; a fallback key's group still gets the operator's batch entries.
func TestOffersTenantKeysOnly(t *testing.T) {
	e := &Env{adapters: map[string]core.BatchAdapter{"openai": typesAdapter{}}}
	snap := &core.Snapshot{
		Vendors: map[string]core.VendorSpec{"vendor-a": {Adapter: "openai", Batch: &core.VendorBatch{}},
			"vendor-b": {Adapter: "openai", Batch: &core.VendorBatch{}}},
		Models:     map[string]core.ModelSpec{"m": {Route: exampleRoute()}},
		Operations: map[string]core.OperationSpec{"op.reply": {Type: core.TypeChat}},
	}
	job := &core.BatchJob{Operation: "op.reply"}
	lanes := []string{core.LaneBatch, core.LaneSync}
	offered := func(every bool) ([]string, bool) {
		res := &core.Resolved{ModelName: "m", Model: core.ModelSpec{Route: keyedRoute(every)}}
		out, privacy := offers(e, job, snap, res, lanes)
		var got []string
		for _, o := range out {
			got = append(got, o.rv.Vendor+"@"+o.lane+"/"+o.rv.Credential)
		}
		return got, privacy
	}
	if got, privacy := offered(true); !privacy || !reflect.DeepEqual(got, []string{"vendor-a@sync/tk_a", "vendor-b@sync/tk_b"}) {
		t.Errorf("tenant keys only: %v, kept off a lane %v; want the sync entries only", got, privacy)
	}
	if got, privacy := offered(false); privacy || !reflect.DeepEqual(got, []string{"vendor-a@batch/", "vendor-b@batch/",
		"vendor-a@sync/tk_a", "vendor-a@sync/", "vendor-b@sync/"}) {
		t.Errorf("a fallback key: %v, kept off a lane %v; want the batch entries too", got, privacy)
	}
}

// The priors: batch turnaround at the expected minutes and cancel time at the default 10 minutes; sync and flex
// latencies.
func TestPriorStats(t *testing.T) {
	if got := priorStats(core.LaneBatch, core.VendorBatch{ExpectedMinutes: 60}); got != (core.TargetStats{Source: "prior",
		TurnaroundS: 3600, TurnaroundP50S: 3600, TurnaroundP95S: 3600, CancelS: 600}) {
		t.Errorf("batch: %+v", got)
	}
	if got := priorStats(core.LaneBatch, core.VendorBatch{WindowHours: 2, CancelMinutes: 3}); got.TurnaroundS != 7200 || got.CancelS != 180 {
		t.Errorf("batch at its window: %+v", got)
	}
	if got := priorStats(core.LaneSync, core.VendorBatch{}); got != (core.TargetStats{Source: "prior", LatencyP50MS: 5000, LatencyP95MS: 20000}) {
		t.Errorf("sync: %+v", got)
	}
	if got := priorStats(core.LaneFlex, core.VendorBatch{}); got != (core.TargetStats{Source: "prior", LatencyP50MS: 10000, LatencyP95MS: 40000}) {
		t.Errorf("flex: %+v", got)
	}
}

// bobr's custom ids read back, and nothing else reads as one.
func TestCustomID(t *testing.T) {
	for _, c := range []struct {
		seq     int64
		attempt int
		want    string
	}{{99, 1, "r2r-1"}, {0, 4, "r0-4"}, {36, 2, "r10-2"}} {
		got := customID(c.seq, c.attempt)
		if got != c.want {
			t.Errorf("customID(%d, %d) = %q, want %q", c.seq, c.attempt, got, c.want)
		}
		if seq, attempt, ok := parseCustomID(got); !ok || seq != c.seq || attempt != c.attempt {
			t.Errorf("parseCustomID(%q) = %d, %d, %v", got, seq, attempt, ok)
		}
	}
	for _, bad := range []string{"x1-1", "r-1", "r1", "r1-0", "", "r", "R1-1", "r01-1", "r1-01", "r1--1", "r-1-1", "rz!-1", "r1-1-1"} {
		if _, _, ok := parseCustomID(bad); ok {
			t.Errorf("parseCustomID(%q) read it", bad)
		}
	}
}
