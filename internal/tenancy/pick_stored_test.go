// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// pickSnap is a hand-built snapshot for stored picks: vendors fake-a and fake-b; chat models small-1, alt-1, byok-1
// and m1 to m6 on fake-a and own-1 on fake-b, embedding model emb-1; operation support.pickable in group support on
// small-1 with the list [alt-1, {own-1, own_key}], and support.other in the same group with no list.
func pickSnap() *core.Snapshot {
	chat := []core.OperationType{core.TypeChat}
	on := func(vendor, model string) []core.Tier {
		return []core.Tier{{Vendors: []core.RouteVendor{{Vendor: vendor, VendorModel: model}}}}
	}
	snap := &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"},
			"fake-b": {Adapter: "anthropic", BaseURL: "http://127.0.0.1:9"},
		},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: chat, Route: on("fake-a", "a-small")},
			"alt-1":   {Types: chat, Route: on("fake-a", "a-alt")},
			"byok-1":  {Types: chat, Route: on("fake-a", "a-byok")},
			"own-1":   {Types: chat, Route: on("fake-b", "b-own")},
			"emb-1":   {Types: []core.OperationType{core.TypeEmbedding}, Route: on("fake-a", "a-emb")},
		},
		ModelVersion: map[string]int64{"small-1": 1, "alt-1": 2, "own-1": 3},
		Groups:       map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.pickable": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1",
				Picks: &core.PickPolicy{Models: []core.PickModel{{Model: "alt-1"}, {Model: "own-1", OwnKey: true}}}}},
			"support.other": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1"}},
		},
		TenantKeys:   map[string]core.TenantKey{},
		TenantKeyIDs: map[string]string{},
		Picks:        map[string]core.Pick{},
	}
	for i := 1; i <= 6; i++ {
		m := fmt.Sprintf("m%d", i)
		snap.Models[m] = core.ModelSpec{Types: chat, Route: on("fake-a", "a-"+m)}
	}
	return snap
}

// setPicks sets the allow-list of support.pickable.
func setPicks(snap *core.Snapshot, models ...core.PickModel) {
	op := snap.Operations["support.pickable"]
	op.Settings.Picks = &core.PickPolicy{Models: models}
	snap.Operations["support.pickable"] = op
}

// storePick stores a pick of model in snap.
func storePick(snap *core.Snapshot, operation, group, tenant, entity, model string) {
	snap.Picks[core.PickKey(operation, group, tenant, entity)] = core.Pick{Project: "demo", Operation: operation, Group: group,
		Tenant: tenant, Entity: entity, Model: model}
}

// pickCallTo is a call to support.pickable for tenant and entity.
func pickCallTo(tenant, entity string) core.ResolveInput {
	return core.ResolveInput{Project: "demo", Operation: "support.pickable", Type: core.TypeChat, Tenant: tenant, Entity: entity}
}

// pickState is the state the steps get for in: a copy of the registry's answer.
func pickState(t *testing.T, snap *core.Snapshot, in core.ResolveInput) *state {
	t.Helper()
	res, err := registry.ResolveFrom(snap, in)
	if err != nil {
		t.Fatal(err)
	}
	cp := *res
	cp.Model.Route = cloneRoute(res.Model.Route)
	return &state{in: in, snap: snap, res: &cp}
}

// runPickStored runs the step on a fresh state for in and answers the state.
func runPickStored(t *testing.T, snap *core.Snapshot, in core.ResolveInput) *state {
	t.Helper()
	st := pickState(t, snap, in)
	if err := st.pickStored(); err != nil {
		t.Fatalf("pickStored: %v", err)
	}
	return st
}

// wantUnpicked checks that st still runs the operation's own model, as the registry chose it, with picked.
func wantUnpicked(t *testing.T, snap *core.Snapshot, st *state, picked string) {
	t.Helper()
	want := pickState(t, snap, st.in).res
	want.Picked = picked
	if !reflect.DeepEqual(st.res, want) || st.ForceKey {
		t.Errorf("after the step:\n got  %s (force key %v)\n want %s", mustJSON(st.res), st.ForceKey, mustJSON(want))
	}
}

func TestPickStoredNarrowestWins(t *testing.T) {
	snap := pickSnap()
	var list []core.PickModel
	for i := 1; i <= 6; i++ {
		list = append(list, core.PickModel{Model: fmt.Sprintf("m%d", i)})
	}
	setPicks(snap, list...)
	// From the narrowest down, in the order of PickRank.
	order := []struct{ operation, group, tenant, entity string }{
		{"support.pickable", "", "t1", "e1"},
		{"", "support", "t1", "e1"},
		{"support.pickable", "", "", "e1"},
		{"", "support", "", "e1"},
		{"support.pickable", "", "t1", ""},
		{"", "support", "t1", ""},
	}
	prevRank := 1 << 30
	for i, k := range order {
		storePick(snap, k.operation, k.group, k.tenant, k.entity, fmt.Sprintf("m%d", i+1))
		rank := core.PickRank(snap.Picks[core.PickKey(k.operation, k.group, k.tenant, k.entity)])
		if rank >= prevRank {
			t.Fatalf("pick %d ranks %d, not below the one before it (%d)", i+1, rank, prevRank)
		}
		prevRank = rank
	}
	for i, k := range order {
		want := fmt.Sprintf("m%d", i+1)
		st := runPickStored(t, snap, pickCallTo("t1", "e1"))
		if st.res.ModelName != want || st.res.Picked != want || st.res.Settings.Model != want {
			t.Fatalf("with picks %d to 6 stored: model %s, picked %s, want %s", i+1, st.res.ModelName, st.res.Picked, want)
		}
		delete(snap.Picks, core.PickKey(k.operation, k.group, k.tenant, k.entity))
	}
	wantUnpicked(t, snap, runPickStored(t, snap, pickCallTo("t1", "e1")), "")
}

func TestPickStoredServes(t *testing.T) {
	snap := pickSnap()
	storePick(snap, "support.pickable", "", "t2", "", "alt-1")
	before := mustJSON(snap.Models)
	st := runPickStored(t, snap, pickCallTo("t2", ""))
	want := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "a-alt"}}}}
	if st.res.ModelName != "alt-1" || st.res.ModelVersion != 2 || st.res.Picked != "alt-1" || st.ForceKey ||
		!reflect.DeepEqual(st.res.Model.Route, want) {
		t.Fatalf("after the step: %s, force key %v", mustJSON(st.res), st.ForceKey)
	}
	st.res.Model.Route[0].Vendors[0].VendorModel = "changed" // the answer's route is its own
	if got := mustJSON(snap.Models); !bytes.Equal(got, before) {
		t.Fatalf("the snapshot's models changed:\n got  %s\n want %s", got, before)
	}

	// The whole chain: the wrapper serves the pick, and its hash is not the unpicked call's.
	r := New(&recorder{})
	res, err := r.Resolve(context.Background(), snap, pickCallTo("t2", ""))
	if err != nil || res.ModelName != "alt-1" || res.Picked != "alt-1" {
		t.Fatalf("resolve t2: %+v, %v", res, err)
	}
	plain, err := r.Resolve(context.Background(), snap, pickCallTo("t3", ""))
	if err != nil || plain.ModelName != "small-1" || plain.Picked != "" || plain.ConfigHash == res.ConfigHash {
		t.Fatalf("resolve t3: %+v, %v", plain, err)
	}
}

func TestPickStoredOwn(t *testing.T) {
	snap := pickSnap()
	storePick(snap, "support.pickable", "", "t2", "", "small-1")
	wantUnpicked(t, snap, runPickStored(t, snap, pickCallTo("t2", "")), "small-1")
	// The own model with no list at all.
	storePick(snap, "support.other", "", "t2", "", "small-1")
	in := pickCallTo("t2", "")
	in.Operation = "support.other"
	wantUnpicked(t, snap, runPickStored(t, snap, in), "small-1")
}

func TestPickStoredStale(t *testing.T) {
	for _, c := range []struct {
		name, model string
	}{
		{"a model the list does not hold", "byok-1"},
		{"a listed model that is not registered", "alt-9"},
		{"a listed model that does not serve chat", "emb-1"},
	} {
		snap := pickSnap()
		setPicks(snap, core.PickModel{Model: "alt-1"}, core.PickModel{Model: "alt-9"}, core.PickModel{Model: "emb-1"})
		storePick(snap, "support.pickable", "", "t2", "", c.model)
		st := runPickStored(t, snap, pickCallTo("t2", ""))
		if st.res.ModelName != "small-1" || st.res.Picked != c.model {
			t.Errorf("%s: model %s, picked %s", c.name, st.res.ModelName, st.res.Picked)
		}
		wantUnpicked(t, snap, st, c.model)
	}
	// A list that turns picks off makes every other model stale.
	snap := pickSnap()
	setPicks(snap)
	storePick(snap, "support.pickable", "", "t2", "", "alt-1")
	wantUnpicked(t, snap, runPickStored(t, snap, pickCallTo("t2", "")), "alt-1")
}

func TestPickStoredOwnKey(t *testing.T) {
	snap := pickSnap()
	storePick(snap, "support.pickable", "", "t1", "", "own-1")
	storePick(snap, "support.pickable", "", "acme", "", "own-1")
	snap.TenantKeyIDs["t1\x00fake-a"] = "tk_1" // a key for another vendor than own-1's
	snap.TenantKeyIDs["acme\x00fake-b"] = "tk_2"
	wantUnpicked(t, snap, runPickStored(t, snap, pickCallTo("t1", "")), "own-1")

	st := runPickStored(t, snap, pickCallTo("acme", ""))
	want := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "b-own"}}}}
	if st.res.ModelName != "own-1" || st.res.Picked != "own-1" || !st.ForceKey || !reflect.DeepEqual(st.res.Model.Route, want) {
		t.Fatalf("acme with a key: %s, force key %v", mustJSON(st.res), st.ForceKey)
	}
}

func TestPickStoredNoFallThrough(t *testing.T) {
	snap := pickSnap()
	storePick(snap, "support.pickable", "", "t2", "e9", "byok-1")
	storePick(snap, "support.pickable", "", "t2", "", "alt-1")
	wantUnpicked(t, snap, runPickStored(t, snap, pickCallTo("t2", "e9")), "byok-1")
	// Without the entity, the tenant pick applies.
	if st := runPickStored(t, snap, pickCallTo("t2", "")); st.res.ModelName != "alt-1" {
		t.Fatalf("t2 alone: model %s", st.res.ModelName)
	}
}

func TestPickStoredSkipped(t *testing.T) {
	snap := pickSnap()
	wantUnpicked(t, snap, runPickStored(t, snap, pickCallTo("t2", "")), "") // no picks stored at all
	storePick(snap, "support.pickable", "", "t2", "", "alt-1")
	storePick(snap, "support.other", "", "t3", "", "alt-1")
	storePick(snap, "", "billing", "t3", "", "alt-1")
	for _, in := range []core.ResolveInput{
		pickCallTo("", ""),   // no tenant and no entity
		pickCallTo("t9", ""), // another tenant
		pickCallTo("t3", ""), // t3's picks are for another operation and another group
		pickCallTo("", "t2"), // an entity is not a tenant
	} {
		wantUnpicked(t, snap, runPickStored(t, snap, in), "")
	}
}
