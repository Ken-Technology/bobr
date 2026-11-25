// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// callPickSnap is a hand-built snapshot for the pick step: chat models small-1 and alt-1 on fake-a, byok-1 on fake-b,
// own-1 on fake-k; embedding model emb-1 on fake-a. Tenant acme has a live key for fake-k.
func callPickSnap() *core.Snapshot {
	chat := []core.OperationType{core.TypeChat}
	route := func(vendor, model string) []core.Tier {
		return []core.Tier{{Vendors: []core.RouteVendor{{Vendor: vendor, VendorModel: model}}}}
	}
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"},
			"fake-b": {Adapter: "anthropic", BaseURL: "http://127.0.0.1:9"},
			"fake-k": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"},
		},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: chat, Route: route("fake-a", "a-1")},
			"alt-1":   {Types: chat, Route: route("fake-a", "a-2")},
			"byok-1":  {Types: chat, Route: route("fake-b", "b-1")},
			"own-1":   {Types: chat, Route: route("fake-k", "k-1")},
			"emb-1":   {Types: []core.OperationType{core.TypeEmbedding}, Route: route("fake-a", "e-1")},
		},
		ModelVersion: map[string]int64{"small-1": 3, "alt-1": 5, "byok-1": 1, "own-1": 2, "emb-1": 1},
		TenantKeys:   map[string]core.TenantKey{"tk_1": {ID: "tk_1", Project: "demo", Tenant: "acme", Vendor: "fake-k", Sealed: []byte{1}}},
		TenantKeyIDs: map[string]string{"acme\x00fake-k": "tk_1"},
		Picks:        map[string]core.Pick{},
	}
}

// pickList is the allow-list of support.pickable: alt-1, and own-1 on the tenant's own key.
func pickList() *core.PickPolicy {
	return &core.PickPolicy{Models: []core.PickModel{{Model: "alt-1"}, {Model: "own-1", OwnKey: true}}}
}

// callPickState is the state of a chat call to op on small-1, as the inner resolve left it, with this allow-list,
// pick and tenant. The resolved settings carry a vendor order, which a pick drops.
func callPickState(snap *core.Snapshot, op string, policy *core.PickPolicy, pick, tenant string) *state {
	spec := snap.Models["small-1"]
	spec.Route = cloneRoute(spec.Route)
	return &state{
		in:   core.ResolveInput{Project: "demo", Operation: op, Type: core.TypeChat, Tenant: tenant, Pick: pick},
		snap: snap,
		res: &core.Resolved{Operation: op, Group: "support", Variant: "default", Type: core.TypeChat, ModelName: "small-1",
			ModelVersion: 3, Model: spec, Settings: core.Settings{Model: "small-1", Vendors: []string{"fake-a"}, Picks: policy}},
	}
}

// wantCallPickRefusal checks that err is a *core.Refusal 400 of kind bad_request with this code and message.
func wantCallPickRefusal(t *testing.T, what string, err error, code, msg string) {
	t.Helper()
	var r *core.Refusal
	if !errors.As(err, &r) {
		t.Errorf("%s: %v (%T), want a *core.Refusal", what, err, err)
		return
	}
	if r.Status != http.StatusBadRequest || r.Code != code || r.Kind != core.ErrBadRequest || r.Message != msg {
		t.Errorf("%s: %+v, want 400 %s bad_request %q", what, *r, code, msg)
	}
}

func TestPickCallAllowed(t *testing.T) {
	snap := callPickSnap()
	before := mustJSON(snap)
	st := callPickState(snap, "support.pickable", pickList(), "alt-1", "t1")
	if err := st.pickCall(); err != nil {
		t.Fatal(err)
	}
	res := st.res
	if res.ModelName != "alt-1" || res.Picked != "alt-1" || res.ModelVersion != 5 || res.Settings.Model != "alt-1" ||
		res.Settings.Vendors != nil || st.ForceKey {
		t.Fatalf("after the pick: model %s picked %s version %d settings %s vendors %v force key %v",
			res.ModelName, res.Picked, res.ModelVersion, res.Settings.Model, res.Settings.Vendors, st.ForceKey)
	}
	if got := mustJSON(res.Model.Route); !bytes.Equal(got, mustJSON(snap.Models["alt-1"].Route)) {
		t.Errorf("route %s, want alt-1's", got)
	}
	// The route is the answer's own: a later step writes into it, never into the snapshot.
	res.Model.Route[0].Vendors[0].Weight = 99
	res.Model.Route[0].Vendors = append(res.Model.Route[0].Vendors[:0], core.RouteVendor{Vendor: "fake-b"})
	if got := mustJSON(snap); !bytes.Equal(got, before) {
		t.Errorf("the pick step shares the snapshot's route:\n got  %s\n want %s", got, before)
	}
}

func TestPickCallOwn(t *testing.T) {
	st := callPickState(callPickSnap(), "support.pickable", pickList(), "small-1", "t1")
	if err := st.pickCall(); err != nil {
		t.Fatal(err)
	}
	if st.res.Picked != "small-1" || st.res.ModelName != "small-1" || st.res.ModelVersion != 3 ||
		len(st.res.Settings.Vendors) != 1 || st.ForceKey {
		t.Errorf("a pick of the own model: %+v, force key %v", st.res, st.ForceKey)
	}
	// The own model is allowed with no list at all.
	st = callPickState(callPickSnap(), "support.private", nil, "small-1", "t1")
	if err := st.pickCall(); err != nil || st.res.Picked != "small-1" {
		t.Errorf("the own model with no list: %v, picked %q", err, st.res.Picked)
	}
}

func TestPickCallNotAllowed(t *testing.T) {
	st := callPickState(callPickSnap(), "support.pickable", pickList(), "byok-1", "t1")
	wantCallPickRefusal(t, "byok-1", st.pickCall(), core.CodePickNotAllowed,
		"model byok-1 is not allowed for operation support.pickable; allowed: small-1, alt-1, own-1")
	if st.res.ModelName != "small-1" || st.res.Picked != "" {
		t.Errorf("a refused pick changed the answer: %+v", st.res)
	}
	// The own model is named once, first, when the list holds it too.
	list := &core.PickPolicy{Models: []core.PickModel{{Model: "alt-1"}, {Model: "small-1"}}}
	wantCallPickRefusal(t, "own model listed", callPickState(callPickSnap(), "support.pickable", list, "byok-1", "t1").pickCall(),
		core.CodePickNotAllowed, "model byok-1 is not allowed for operation support.pickable; allowed: small-1, alt-1")
	// A call with no operation.
	wantCallPickRefusal(t, "no operation", callPickState(callPickSnap(), "", list, "byok-1", "t1").pickCall(),
		core.CodePickNotAllowed, "model byok-1 is not allowed for the call; allowed: small-1, alt-1")
	// A pick that is not a model name is never echoed.
	wantCallPickRefusal(t, "not a name", callPickState(callPickSnap(), "support.pickable", pickList(), "Some Text", "t1").pickCall(),
		core.CodePickNotAllowed, "the pick is not a model name")
}

func TestPickCallNoList(t *testing.T) {
	for _, policy := range []*core.PickPolicy{nil, {Models: []core.PickModel{}}} {
		st := callPickState(callPickSnap(), "support.private", policy, "alt-1", "t1")
		wantCallPickRefusal(t, "no list", st.pickCall(), core.CodePickNotAllowed, "operation support.private allows no picks")
	}
	wantCallPickRefusal(t, "no operation", callPickState(callPickSnap(), "", nil, "alt-1", "t1").pickCall(),
		core.CodePickNotAllowed, "the call allows no picks")
}

func TestPickCallUnservable(t *testing.T) {
	list := &core.PickPolicy{Models: []core.PickModel{{Model: "alt-9"}, {Model: "emb-1"}}}
	wantCallPickRefusal(t, "not in the snapshot", callPickState(callPickSnap(), "support.pickable", list, "alt-9", "t1").pickCall(),
		core.CodePickNotAllowed, "model alt-9 is not registered")
	st := callPickState(callPickSnap(), "support.pickable", list, "emb-1", "t1")
	wantCallPickRefusal(t, "another type", st.pickCall(), core.CodePickNotAllowed, "model emb-1 does not serve chat calls")
	if st.res.ModelName != "small-1" || st.res.Picked != "" {
		t.Errorf("a refused pick changed the answer: %+v", st.res)
	}
}

func TestPickCallOwnKey(t *testing.T) {
	const noKey = "model own-1 runs only on the tenant's own key, and the tenant has none for fake-k"
	st := callPickState(callPickSnap(), "support.pickable", pickList(), "own-1", "t1")
	err := st.pickCall()
	wantCallPickRefusal(t, "a tenant with no key", err, core.CodeTenantKeyRequired, noKey)
	if err != nil && strings.Contains(err.Error(), "t1") {
		t.Errorf("the refusal names the tenant: %v", err)
	}
	wantCallPickRefusal(t, "no tenant", callPickState(callPickSnap(), "support.pickable", pickList(), "own-1", "").pickCall(),
		core.CodeTenantKeyRequired, "model own-1 runs only on the tenant's own key, and the call names no tenant")

	// A key for a vendor of another route does not count.
	snap := callPickSnap()
	snap.TenantKeyIDs = map[string]string{"t1\x00fake-a": "tk_2"}
	wantCallPickRefusal(t, "a key for another vendor", callPickState(snap, "support.pickable", pickList(), "own-1", "t1").pickCall(),
		core.CodeTenantKeyRequired, noKey)

	st = callPickState(callPickSnap(), "support.pickable", pickList(), "own-1", "acme")
	if err := st.pickCall(); err != nil {
		t.Fatal(err)
	}
	if st.res.ModelName != "own-1" || st.res.Picked != "own-1" || !st.ForceKey || st.res.Model.Route[0].Vendors[0].Vendor != "fake-k" {
		t.Errorf("an own-key pick with a key: model %s picked %s force key %v route %+v",
			st.res.ModelName, st.res.Picked, st.ForceKey, st.res.Model.Route)
	}
	// alt-1 is not an own-key model: no key is forced.
	st = callPickState(callPickSnap(), "support.pickable", pickList(), "alt-1", "acme")
	if err := st.pickCall(); err != nil || st.ForceKey {
		t.Errorf("alt-1 for acme: %v, force key %v", err, st.ForceKey)
	}
}
