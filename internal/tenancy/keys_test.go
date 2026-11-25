// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The keyRoute tests use the route [[fake-k (weight 3, vendor model vk-1, a price)], [fake-a]]. Tenant acme has
// key tk_1 for fake-k; t1 has none. Each tenant-key entry's claims are the marker claims(id).

func kRoute() []core.Tier {
	return []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-k", VendorModel: "vk-1", Weight: 3, Price: &core.Price{Input: 1, Output: 2}}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "va-1"}}},
	}
}

// markClaims are the claims keyRoute's claims function answers for key id: a marker a test can see.
func markClaims(_ core.RouteVendor, id string) *core.VendorPrivacy {
	return &core.VendorPrivacy{Evidence: "claims of " + id}
}

// keyOfTable answers keyRoute's keyOf from a table of vendor to key.
func keyOfTable(keys map[string]core.TenantKey) func(string) (string, core.TenantKeyMode, bool) {
	return func(vendor string) (string, core.TenantKeyMode, bool) {
		k, ok := keys[vendor]
		return k.ID, k.Mode, ok
	}
}

// onKey is rv as a tenant-key entry on id, with the marker claims.
func onKey(rv core.RouteVendor, id string) core.RouteVendor {
	rv.Credential, rv.Privacy = id, markClaims(rv, id)
	return rv
}

func tiers(entries ...[]core.RouteVendor) []core.Tier {
	out := []core.Tier{}
	for _, e := range entries {
		out = append(out, core.Tier{Vendors: e})
	}
	return out
}

func ownKeyDrops(vendors ...string) []core.RouteDrop {
	var out []core.RouteDrop
	for _, v := range vendors {
		out = append(out, core.RouteDrop{Vendor: v, Reason: "operator key not used: tenant has its own key"})
	}
	return out
}

// routeResult is what keyRoute answers.
type routeResult struct {
	route   []core.Tier
	drops   []core.RouteDrop
	keyed   bool
	refusal *core.Refusal
}

func runKeyRoute(route []core.Tier, use core.TenantKeyUse, force bool, keys map[string]core.TenantKey, model string) routeResult {
	r, d, k, rf := keyRoute(route, use, force, keyOfTable(keys), markClaims, "support.byok", model)
	return routeResult{r, d, k, rf}
}

func wantRoute(t *testing.T, name string, got routeResult, route []core.Tier, drops []core.RouteDrop, keyed bool) {
	t.Helper()
	if got.refusal != nil {
		t.Fatalf("%s: refused: %v", name, got.refusal)
	}
	if !reflect.DeepEqual(got.route, route) {
		t.Errorf("%s: route\n got  %s\n want %s", name, mustJSON(got.route), mustJSON(route))
	}
	if !reflect.DeepEqual(got.drops, drops) {
		t.Errorf("%s: drops %+v, want %+v", name, got.drops, drops)
	}
	if got.keyed != keyed {
		t.Errorf("%s: keyed %v, want %v", name, got.keyed, keyed)
	}
}

func wantKeyRequired(t *testing.T, name string, got routeResult, msg string) {
	t.Helper()
	rf := got.refusal
	if rf == nil || got.route != nil || got.drops != nil || got.keyed {
		t.Fatalf("%s: %+v, want a refusal and no route", name, got)
	}
	if rf.Status != http.StatusBadRequest || rf.Code != "tenant_key_required" || rf.Kind != core.ErrBadRequest || rf.Message != msg {
		t.Errorf("%s: refusal %+v, want 400 tenant_key_required bad_request %q", name, rf, msg)
	}
	if rf.Error() != msg {
		t.Errorf("%s: Error() = %q", name, rf.Error())
	}
}

var (
	acmeFallback  = map[string]core.TenantKey{"fake-k": {ID: "tk_1", Mode: core.KeyModeFallback}}
	acmeExclusive = map[string]core.TenantKey{"fake-k": {ID: "tk_1", Mode: core.KeyModeExclusive}}
	acmeEmptyMode = map[string]core.TenantKey{"fake-k": {ID: "tk_1"}}
	noKeys        = map[string]core.TenantKey{}
)

// TestKeyRouteUseFallback: the default. The tenant-key tiers first, then the whole operator route, no drop.
func TestKeyRouteUseFallback(t *testing.T) {
	r := kRoute()
	k, a := r[0].Vendors[0], r[1].Vendors[0]
	wantRoute(t, "acme", runKeyRoute(kRoute(), core.TenantKeysUse, false, acmeFallback, "byok-1"),
		tiers([]core.RouteVendor{onKey(k, "tk_1")}, []core.RouteVendor{k}, []core.RouteVendor{a}), nil, true)
	got := runKeyRoute(kRoute(), core.TenantKeysUse, false, acmeFallback, "byok-1")
	if e := got.route[0].Vendors[0]; e.Weight != 3 || e.VendorModel != "vk-1" || e.Price == nil || e.Price.Input != 1 || e.Credential != "tk_1" {
		t.Errorf("the key entry lost a field: %+v", e)
	}
	wantRoute(t, "t1", runKeyRoute(kRoute(), core.TenantKeysUse, false, noKeys, "byok-1"), kRoute(), nil, false)
}

// TestKeyRouteEmptyIsUseAndFallback: the setting "" is use, and the key mode "" is fallback.
func TestKeyRouteEmptyIsUseAndFallback(t *testing.T) {
	want := runKeyRoute(kRoute(), core.TenantKeysUse, false, acmeFallback, "byok-1")
	for _, c := range []struct {
		use  core.TenantKeyUse
		keys map[string]core.TenantKey
	}{{"", acmeFallback}, {core.TenantKeysUse, acmeEmptyMode}, {"", acmeEmptyMode}} {
		got := runKeyRoute(kRoute(), c.use, false, c.keys, "byok-1")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("setting %q, mode %q: %+v, want %+v", c.use, c.keys["fake-k"].Mode, got, want)
		}
	}
	wantRoute(t, "t1, setting \"\"", runKeyRoute(kRoute(), "", false, noKeys, "byok-1"), kRoute(), nil, false)
}

// TestKeyRouteUseExclusive: an exclusive key keeps the call off the operator's keys (constraint 13).
func TestKeyRouteUseExclusive(t *testing.T) {
	k := kRoute()[0].Vendors[0]
	wantRoute(t, "acme", runKeyRoute(kRoute(), core.TenantKeysUse, false, acmeExclusive, "byok-1"),
		tiers([]core.RouteVendor{onKey(k, "tk_1")}), ownKeyDrops("fake-k", "fake-a"), true)
	wantRoute(t, "t1", runKeyRoute(kRoute(), core.TenantKeysUse, false, noKeys, "byok-1"), kRoute(), nil, false)
}

// TestKeyRouteMixedModes: one exclusive key keeps the whole call off the operator's keys, a fallback key's vendor
// included.
func TestKeyRouteMixedModes(t *testing.T) {
	route := tiers([]core.RouteVendor{{Vendor: "fake-k"}}, []core.RouteVendor{{Vendor: "fake-b"}}, []core.RouteVendor{{Vendor: "fake-a"}})
	keys := map[string]core.TenantKey{"fake-k": {ID: "tk_1", Mode: core.KeyModeFallback}, "fake-b": {ID: "tk_2", Mode: core.KeyModeExclusive}}
	wantRoute(t, "acme", runKeyRoute(route, core.TenantKeysUse, false, keys, "byok-1"),
		tiers([]core.RouteVendor{onKey(core.RouteVendor{Vendor: "fake-k"}, "tk_1")}, []core.RouteVendor{onKey(core.RouteVendor{Vendor: "fake-b"}, "tk_2")}),
		ownKeyDrops("fake-k", "fake-b", "fake-a"), true)

	// A mode bobr does not know counts as exclusive: only fallback lets a call move to the operator's key.
	keys = map[string]core.TenantKey{"fake-k": {ID: "tk_1", Mode: "sometimes"}}
	wantRoute(t, "an unknown mode", runKeyRoute(route, core.TenantKeysUse, false, keys, "byok-1"),
		tiers([]core.RouteVendor{onKey(core.RouteVendor{Vendor: "fake-k"}, "tk_1")}), ownKeyDrops("fake-k", "fake-b", "fake-a"), true)
}

// TestKeyRouteRequired: only the tenant-key entries, whatever their mode; no key is tenant_key_required.
func TestKeyRouteRequired(t *testing.T) {
	k := kRoute()[0].Vendors[0]
	for _, keys := range []map[string]core.TenantKey{acmeFallback, acmeEmptyMode, acmeExclusive} {
		wantRoute(t, "acme, mode "+string(keys["fake-k"].Mode), runKeyRoute(kRoute(), core.TenantKeysRequired, false, keys, "byok-1"),
			tiers([]core.RouteVendor{onKey(k, "tk_1")}), ownKeyDrops("fake-k", "fake-a"), true)
	}
	got := runKeyRoute(kRoute(), core.TenantKeysRequired, false, noKeys, "byok-1")
	wantKeyRequired(t, "t1", got, "operation support.byok requires the tenant's own key, and the tenant has none for fake-k, fake-a")
	if strings.Contains(got.refusal.Message, "t1") {
		t.Errorf("the refusal names the tenant: %q", got.refusal.Message)
	}
	// A vendor named twice in the route is named once.
	twice := append(kRoute(), core.Tier{Vendors: []core.RouteVendor{{Vendor: "fake-k", VendorModel: "vk-2"}}})
	wantKeyRequired(t, "a vendor twice", runKeyRoute(twice, core.TenantKeysRequired, false, noKeys, "byok-1"),
		"operation support.byok requires the tenant's own key, and the tenant has none for fake-k, fake-a")
	// A call with no operation is named by its model.
	_, _, _, rf := keyRoute(kRoute(), core.TenantKeysRequired, false, keyOfTable(noKeys), markClaims, "", "byok-1")
	if rf == nil || rf.Message != "model byok-1 requires the tenant's own key, and the tenant has none for fake-k, fake-a" {
		t.Errorf("no operation: %+v", rf)
	}
}

// TestKeyRouteOff: tenant keys are ignored.
func TestKeyRouteOff(t *testing.T) {
	for _, keys := range []map[string]core.TenantKey{acmeFallback, acmeExclusive, noKeys} {
		wantRoute(t, "off, mode "+string(keys["fake-k"].Mode), runKeyRoute(kRoute(), core.TenantKeysOff, false, keys, "byok-1"), kRoute(), nil, false)
	}
}

// TestKeyRouteForceKey: an own_key pick behaves as required, whatever the setting and the key's mode.
func TestKeyRouteForceKey(t *testing.T) {
	k := kRoute()[0].Vendors[0]
	for _, use := range []core.TenantKeyUse{core.TenantKeysOff, core.TenantKeysUse, ""} {
		for _, keys := range []map[string]core.TenantKey{acmeFallback, acmeEmptyMode} {
			wantRoute(t, "force, setting "+string(use), runKeyRoute(kRoute(), use, true, keys, "own-1"),
				tiers([]core.RouteVendor{onKey(k, "tk_1")}), ownKeyDrops("fake-k", "fake-a"), true)
		}
		wantKeyRequired(t, "force, t1, setting "+string(use), runKeyRoute(kRoute(), use, true, noKeys, "own-1"),
			"model own-1 runs only on the tenant's own key, and the tenant has none for fake-k, fake-a")
	}
	wantKeyRequired(t, "force, own-1 on fake-k", runKeyRoute(kRoute()[:1], core.TenantKeysUse, true, noKeys, "own-1"),
		"model own-1 runs only on the tenant's own key, and the tenant has none for fake-k")
}

// TestKeyRouteMixedTier: a tier keeps its order and weights; a tier left empty is removed.
func TestKeyRouteMixedTier(t *testing.T) {
	k3, a1 := core.RouteVendor{Vendor: "fake-k", VendorModel: "vk-1", Weight: 3}, core.RouteVendor{Vendor: "fake-a", VendorModel: "va-1", Weight: 1}
	route := tiers([]core.RouteVendor{k3, a1})
	wantRoute(t, "exclusive", runKeyRoute(route, core.TenantKeysUse, false, acmeExclusive, "byok-1"),
		tiers([]core.RouteVendor{onKey(k3, "tk_1")}), ownKeyDrops("fake-k", "fake-a"), true)
	wantRoute(t, "fallback", runKeyRoute(route, core.TenantKeysUse, false, acmeFallback, "byok-1"),
		tiers([]core.RouteVendor{onKey(k3, "tk_1")}, []core.RouteVendor{k3, a1}), nil, true)

	// The first tier has no keyed vendor: it is removed from the key tiers.
	route = tiers([]core.RouteVendor{a1}, []core.RouteVendor{a1, k3})
	wantRoute(t, "an empty key tier", runKeyRoute(route, core.TenantKeysUse, false, acmeExclusive, "byok-1"),
		tiers([]core.RouteVendor{onKey(k3, "tk_1")}), ownKeyDrops("fake-a", "fake-a", "fake-k"), true)
	wantRoute(t, "an empty key tier, fallback", runKeyRoute(route, core.TenantKeysUse, false, acmeFallback, "byok-1"),
		tiers([]core.RouteVendor{onKey(k3, "tk_1")}, []core.RouteVendor{a1}, []core.RouteVendor{a1, k3}), nil, true)

	// A tier's pool carries over on both its copies.
	pool := &core.PoolSpec{Initial: 4}
	route = []core.Tier{{Vendors: []core.RouteVendor{k3, a1}, Pool: pool}}
	got := runKeyRoute(route, core.TenantKeysUse, false, acmeFallback, "byok-1")
	if len(got.route) != 2 || got.route[0].Pool != pool || got.route[1].Pool != pool {
		t.Errorf("the pool: %s", mustJSON(got.route))
	}
}

// TestKeyRouteDoesNotTouchInput: keyRoute never writes into the route it is given, and the route it answers shares
// no entry slice with it.
func TestKeyRouteDoesNotTouchInput(t *testing.T) {
	keyTables := []map[string]core.TenantKey{acmeFallback, acmeExclusive, acmeEmptyMode, noKeys,
		{"fake-k": {ID: "tk_1", Mode: core.KeyModeFallback}, "fake-a": {ID: "tk_2", Mode: core.KeyModeFallback}}}
	for _, use := range []core.TenantKeyUse{"", core.TenantKeysUse, core.TenantKeysRequired, core.TenantKeysOff} {
		for _, force := range []bool{false, true} {
			for _, keys := range keyTables {
				route := append(kRoute(), core.Tier{Vendors: []core.RouteVendor{{Vendor: "fake-k", VendorModel: "vk-2"}, {Vendor: "fake-a", VendorModel: "va-2"}}})
				before := mustJSON(route)
				got := runKeyRoute(route, use, force, keys, "byok-1")
				if after := mustJSON(route); !bytes.Equal(after, before) {
					t.Fatalf("setting %q, force %v: the route changed:\n got  %s\n want %s", use, force, after, before)
				}
				if !got.keyed {
					continue // the route as it is, which the step does not set
				}
				for _, tier := range got.route {
					for i := range tier.Vendors {
						tier.Vendors[i].Weight, tier.Vendors[i].Credential = 99, "tk_x"
					}
				}
				if after := mustJSON(route); !bytes.Equal(after, before) {
					t.Fatalf("setting %q, force %v: the answer shares entries with the route:\n got  %s\n want %s", use, force, after, before)
				}
			}
		}
	}
}

func TestKeyClaims(t *testing.T) {
	zdrBody := func() *core.SendExtra {
		return &core.SendExtra{Headers: map[string]string{"X-Zdr": "1"}, Body: map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}}
	}
	cases := []struct {
		name      string
		base, key *core.VendorPrivacy
		want      *core.VendorPrivacy
	}{
		{"nothing", nil, nil, &core.VendorPrivacy{}},
		{"the vendor's account claims never carry over",
			&core.VendorPrivacy{ZDR: core.PrivacyAccount, NoTraining: core.PrivacyAccount, Regions: []string{"us"}, Evidence: "operator DPA"}, nil,
			&core.VendorPrivacy{}},
		{"the vendor's request claim does",
			&core.VendorPrivacy{ZDR: core.PrivacyRequest, Request: zdrBody()}, nil,
			&core.VendorPrivacy{ZDR: core.PrivacyRequest, Request: zdrBody()}},
		{"the key's own claims, and no request fields when no claim is on request",
			&core.VendorPrivacy{ZDR: core.PrivacyRequest, Regions: []string{"us"}, Request: zdrBody()},
			&core.VendorPrivacy{ZDR: core.PrivacyAccount, Regions: []string{"eu-west-1"}, Evidence: "e"},
			&core.VendorPrivacy{ZDR: core.PrivacyAccount, Regions: []string{"eu-west-1"}, Evidence: "e"}},
		{"the key's zdr with the vendor's no-training on request",
			&core.VendorPrivacy{NoTraining: core.PrivacyRequest, Request: zdrBody()},
			&core.VendorPrivacy{ZDR: core.PrivacyAccount, Evidence: "tenant DPA"},
			&core.VendorPrivacy{ZDR: core.PrivacyAccount, NoTraining: core.PrivacyRequest, Evidence: "tenant DPA", Request: zdrBody()}},
		{"a key claim other than account is none",
			nil, &core.VendorPrivacy{ZDR: core.PrivacyRequest, NoTraining: "always"},
			&core.VendorPrivacy{}},
		{"a request claim with no fields sends none",
			&core.VendorPrivacy{ZDR: core.PrivacyRequest}, nil,
			&core.VendorPrivacy{ZDR: core.PrivacyRequest}},
	}
	for _, c := range cases {
		var baseJSON, keyJSON []byte
		baseJSON, keyJSON = mustJSON(c.base), mustJSON(c.key)
		got := keyClaims(c.base, c.key)
		if got == nil {
			t.Fatalf("%s: nil", c.name)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %s\n want %s", c.name, mustJSON(got), mustJSON(c.want))
		}
		// The answer shares no slice or map with its inputs: writing into it leaves them as they were.
		if len(got.Regions) > 0 {
			got.Regions[0] = "changed"
		}
		if got.Request != nil {
			if c.base.Request == got.Request {
				t.Errorf("%s: the request fields are the base's own", c.name)
			}
			got.Request.Headers["X-Zdr"] = "changed"
			got.Request.Body["zdr"][0] = 'X'
			got.Request.Body["added"] = json.RawMessage(`1`)
		}
		if !bytes.Equal(mustJSON(c.base), baseJSON) || !bytes.Equal(mustJSON(c.key), keyJSON) {
			t.Errorf("%s: the answer shares a slice or map with its inputs", c.name)
		}
	}
}

// The wrapper tests: vendor fake-k declares {zdr: account, evidence: DPA}, fake-z {zdr: request, body {"zdr":
// true}}, fake-a nothing; models byok-1 (fake-k, then fake-a), konly-1 (fake-k), zonly-1 (fake-z); operations
// support.byok, support.k and support.z on them. Tenant acme has key tk_1 for fake-k and tk_3 for fake-z.

func keysSnap(mode core.TenantKeyMode, claims *core.VendorPrivacy) *core.Snapshot {
	chat := []core.OperationType{core.TypeChat}
	route := func(vendors ...string) []core.Tier {
		var out []core.Tier
		for _, v := range vendors {
			out = append(out, core.Tier{Vendors: []core.RouteVendor{{Vendor: v, VendorModel: v + "-model"}}})
		}
		return out
	}
	op := func(model string) core.OperationSpec {
		return core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: model}}
	}
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9901/v1"},
			"fake-k": {Adapter: "openai", BaseURL: "http://127.0.0.1:9907/v1", Privacy: &core.VendorPrivacy{ZDR: core.PrivacyAccount, Evidence: "DPA"}},
			"fake-z": {Adapter: "openai", BaseURL: "http://127.0.0.1:9905/v1", Privacy: &core.VendorPrivacy{ZDR: core.PrivacyRequest,
				Request: &core.SendExtra{Body: map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}}}},
		},
		Models: map[string]core.ModelSpec{
			"byok-1":  {Types: chat, Route: route("fake-k", "fake-a")},
			"konly-1": {Types: chat, Route: route("fake-k")},
			"zonly-1": {Types: chat, Route: route("fake-z")},
		},
		ModelVersion: map[string]int64{"byok-1": 1, "konly-1": 1, "zonly-1": 1},
		Groups:       map[string]core.GroupSpec{"support": {}},
		Operations:   map[string]core.OperationSpec{"support.byok": op("byok-1"), "support.k": op("konly-1"), "support.z": op("zonly-1")},
		TenantKeys: map[string]core.TenantKey{
			"tk_1": {ID: "tk_1", Project: "demo", Tenant: "acme", Vendor: "fake-k", Mode: mode, Privacy: claims, Sealed: []byte{1}},
			"tk_3": {ID: "tk_3", Project: "demo", Tenant: "acme", Vendor: "fake-z", Mode: mode, Privacy: claims, Sealed: []byte{3}},
		},
		TenantKeyIDs: map[string]string{"acme\x00fake-k": "tk_1", "acme\x00fake-z": "tk_3"},
		Picks:        map[string]core.Pick{},
	}
}

func keysCall(operation, tenant string, need *core.PrivacyNeed) core.ResolveInput {
	return core.ResolveInput{Project: "demo", Operation: operation, Type: core.TypeChat, Tenant: tenant, UnitKey: "u1", Privacy: need}
}

// opensKeys makes callPathOpensKeys answer open until the test ends.
func opensKeys(t *testing.T, open bool) {
	t.Helper()
	old := callPathOpensKeys
	t.Cleanup(func() { callPathOpensKeys = old })
	callPathOpensKeys = func() bool { return open }
}

// credentials is each tier's entries as vendor/credential.
func credentials(route []core.Tier) [][]string {
	out := [][]string{}
	for _, tier := range route {
		var names []string
		for _, rv := range tier.Vendors {
			names = append(names, rv.Vendor+"/"+rv.Credential)
		}
		out = append(out, names)
	}
	return out
}

func TestTenantKeyNeverInheritsAccountClaims(t *testing.T) {
	opensKeys(t, true)
	zdr := &core.PrivacyNeed{ZDR: true}

	// Exclusive: the key entry does not meet zdr, and the operator's entry was dropped, so nothing falls back to it.
	snap := keysSnap(core.KeyModeExclusive, nil)
	before := mustJSON(snap)
	res, err := New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.k", "acme", zdr))
	var pu *core.PrivacyUnmet
	if res != nil || !errors.As(err, &pu) || pu.Need != "zdr" {
		t.Fatalf("exclusive: %+v, %v; want privacy_unmet", res, err)
	}
	if want := "no vendor of model konly-1 meets zdr: fake-k (zdr: not declared)"; pu.Err.Message != want {
		t.Errorf("exclusive: %q, want %q", pu.Err.Message, want)
	}

	// Fallback: the operator's fake-k serves, and the key entry is dropped by the privacy step.
	res, err = New(&recorder{}).Resolve(context.Background(), keysSnap(core.KeyModeFallback, nil), keysCall("support.k", "acme", zdr))
	if err != nil {
		t.Fatal(err)
	}
	if got := credentials(res.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-k/"}}) {
		t.Errorf("fallback: route %v, want the operator's fake-k only", got)
	}
	if want := []core.RouteDrop{{Vendor: "fake-k", Credential: "tk_1", Reason: "zdr: not declared"}}; !reflect.DeepEqual(res.Dropped, want) {
		t.Errorf("fallback: dropped %+v, want %+v", res.Dropped, want)
	}
	if got := mustJSON(snap); !bytes.Equal(got, before) {
		t.Errorf("the key step wrote into the snapshot:\n got  %s\n want %s", got, before)
	}
}

func TestTenantKeyOwnClaimsMeetRequirement(t *testing.T) {
	opensKeys(t, true)
	own := &core.VendorPrivacy{ZDR: core.PrivacyAccount, Evidence: "tenant DPA"}
	for _, c := range []struct {
		mode core.TenantKeyMode
		want [][]string
	}{
		{core.KeyModeExclusive, [][]string{{"fake-k/tk_1"}}},
		{core.KeyModeFallback, [][]string{{"fake-k/tk_1"}, {"fake-k/"}}},
	} {
		res, err := New(&recorder{}).Resolve(context.Background(), keysSnap(c.mode, own), keysCall("support.k", "acme", &core.PrivacyNeed{ZDR: true}))
		if err != nil {
			t.Fatalf("mode %s: %v", c.mode, err)
		}
		if got := credentials(res.Model.Route); !reflect.DeepEqual(got, c.want) {
			t.Errorf("mode %s: route %v, want %v", c.mode, got, c.want)
		}
		if p := res.Model.Route[0].Vendors[0].Privacy; !reflect.DeepEqual(p, own) || p == own {
			t.Errorf("mode %s: the key entry's claims %+v, want a copy of the key's own", c.mode, p)
		}
		if !res.Sensitive || !res.NoDirectFallback || res.Model.Route[0].Vendors[0].Send != nil {
			t.Errorf("mode %s: sensitive %v, no direct fallback %v, send %+v", c.mode, res.Sensitive, res.NoDirectFallback, res.Model.Route[0].Vendors[0].Send)
		}
	}
}

func TestTenantKeyRequestClaimFromVendor(t *testing.T) {
	opensKeys(t, true)
	snap := keysSnap(core.KeyModeExclusive, nil)
	res, err := New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.z", "acme", &core.PrivacyNeed{ZDR: true}))
	if err != nil {
		t.Fatal(err)
	}
	if got := credentials(res.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-z/tk_3"}}) {
		t.Fatalf("route %v, want fake-z on tk_3", got)
	}
	send := res.Model.Route[0].Vendors[0].Send
	if send == nil || string(send.Body["zdr"]) != "true" {
		t.Fatalf("send = %+v, want the body field zdr", send)
	}
	if send == snap.Vendors["fake-z"].Privacy.Request {
		t.Error("send is the snapshot's own request fields")
	}
}

func TestKeyStepGuardUntilCallPath(t *testing.T) {
	// The default guard lifts exactly when PayerOf answers tenant for an entry with a credential.
	payer, _ := core.PayerOf(core.RouteVendor{Credential: "tk_probe"})
	if callPathOpensKeys() != (payer == core.PayerTenant) {
		t.Fatalf("callPathOpensKeys() = %v, PayerOf answers %q", callPathOpensKeys(), payer)
	}

	snap := keysSnap(core.KeyModeFallback, nil)
	opensKeys(t, false)
	res, err := New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.byok", "acme", nil))
	if res != nil || !errors.Is(err, core.ErrInvalid) || err.Error() != "tenant keys are not built yet" {
		t.Fatalf("acme before the call path opens keys: %+v, %v", res, err)
	}
	rec := &recorder{}
	res, err = New(rec).Resolve(context.Background(), snap, keysCall("support.byok", "t1", nil))
	if err != nil || !bytes.Equal(mustJSON(res), rec.json) {
		t.Fatalf("t1 before the call path opens keys: %v\n got  %s\n want %s", err, mustJSON(res), rec.json)
	}
	// A setting off uses no key, so the guard has nothing to hold.
	snap.Operations["support.byok"] = core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "byok-1", TenantKeys: core.TenantKeysOff}}
	if res, err = New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.byok", "acme", nil)); err != nil ||
		!reflect.DeepEqual(credentials(res.Model.Route), [][]string{{"fake-k/"}, {"fake-a/"}}) {
		t.Fatalf("acme with tenant_keys off: %+v, %v", res, err)
	}

	opensKeys(t, true)
	res, err = New(&recorder{}).Resolve(context.Background(), keysSnap(core.KeyModeFallback, nil), keysCall("support.byok", "acme", nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := credentials(res.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-k/tk_1"}, {"fake-k/"}, {"fake-a/"}}) {
		t.Errorf("acme once the call path opens keys: %v", got)
	}
	if res.Dropped != nil || !res.NoDirectFallback {
		t.Errorf("acme: dropped %+v, no direct fallback %v", res.Dropped, res.NoDirectFallback)
	}
	if len(res.Vendors) != 2 {
		t.Errorf("vendors = %+v, want fake-k and fake-a", res.Vendors)
	}
}

func TestKeyStepNoTenant(t *testing.T) {
	opensKeys(t, true)
	snap := keysSnap(core.KeyModeFallback, nil)
	rec := &recorder{}
	res, err := New(rec).Resolve(context.Background(), snap, keysCall("support.byok", "", nil))
	if err != nil || !bytes.Equal(mustJSON(res), rec.json) {
		t.Fatalf("no tenant, setting use: %v\n got  %s\n want %s", err, mustJSON(res), rec.json)
	}

	snap.Operations["support.byok"] = core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "byok-1", TenantKeys: core.TenantKeysRequired}}
	res, err = New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.byok", "", nil))
	var rf *core.Refusal
	if res != nil || !errors.As(err, &rf) || rf.Status != http.StatusBadRequest || rf.Code != core.CodeTenantKeyRequired || rf.Kind != core.ErrBadRequest ||
		rf.Message != "operation support.byok requires the tenant's own key, and the call names no tenant" {
		t.Fatalf("no tenant, setting required: %+v, %v", res, err)
	}
	// A tenant with no key: the route's vendors.
	_, err = New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.byok", "t1", nil))
	if !errors.As(err, &rf) || rf.Message != "operation support.byok requires the tenant's own key, and the tenant has none for fake-k, fake-a" {
		t.Fatalf("t1, setting required: %v", err)
	}

	// ForceKey with no tenant names the model.
	inner, err := (&recorder{}).Resolve(context.Background(), keysSnap(core.KeyModeFallback, nil), keysCall("support.byok", "", nil))
	if err != nil {
		t.Fatal(err)
	}
	st := &state{in: keysCall("support.byok", "", nil), snap: keysSnap(core.KeyModeFallback, nil), res: inner, ForceKey: true}
	if err := st.keys(); !errors.As(err, &rf) || rf.Code != core.CodeTenantKeyRequired ||
		rf.Message != "model byok-1 runs only on the tenant's own key, and the call names no tenant" {
		t.Fatalf("ForceKey with no tenant: %v", err)
	}
}

func TestKeyStepForceKey(t *testing.T) {
	opensKeys(t, true)
	snap := keysSnap(core.KeyModeFallback, nil)
	snap.Operations["support.byok"] = core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "byok-1", TenantKeys: core.TenantKeysOff}}
	force := func(st *state) error { st.ForceKey = true; return nil }
	setSteps(t, force, (*state).keys, (*state).privacy, (*state).failClosed, (*state).finish)
	res, err := New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.byok", "acme", nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := credentials(res.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-k/tk_1"}}) {
		t.Errorf("ForceKey with setting off and a fallback key: %v", got)
	}
	if want := ownKeyDrops("fake-k", "fake-a"); !reflect.DeepEqual(res.Dropped, want) {
		t.Errorf("dropped %+v, want %+v", res.Dropped, want)
	}
	_, err = New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.byok", "t1", nil))
	var rf *core.Refusal
	if !errors.As(err, &rf) || rf.Message != "model byok-1 runs only on the tenant's own key, and the tenant has none for fake-k, fake-a" {
		t.Errorf("ForceKey for t1: %v", err)
	}
}

func TestKeyStepMissingKeyIsExclusive(t *testing.T) {
	opensKeys(t, true)
	snap := keysSnap(core.KeyModeFallback, nil)
	snap.TenantKeyIDs["acme\x00fake-k"] = "tk_9" // a snapshot loaded mid-change: the id has no key
	res, err := New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.byok", "acme", nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := credentials(res.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-k/tk_9"}}) {
		t.Errorf("route %v, want fake-k on tk_9 only", got)
	}
	if want := ownKeyDrops("fake-k", "fake-a"); !reflect.DeepEqual(res.Dropped, want) {
		t.Errorf("dropped %+v, want %+v", res.Dropped, want)
	}
	// No claims of its own, and none of the vendor's account claims.
	if p := res.Model.Route[0].Vendors[0].Privacy; p == nil || !reflect.DeepEqual(p, &core.VendorPrivacy{}) {
		t.Errorf("claims %+v, want none", p)
	}
}

func TestKeyStepRehashIgnoresCredential(t *testing.T) {
	opensKeys(t, true)
	snap := keysSnap(core.KeyModeFallback, nil)
	first, err := New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.byok", "acme", nil))
	if err != nil {
		t.Fatal(err)
	}
	// The key is rotated: a new id for the same tenant and vendor.
	k := snap.TenantKeys["tk_1"]
	delete(snap.TenantKeys, "tk_1")
	k.ID = "tk_2"
	snap.TenantKeys["tk_2"], snap.TenantKeyIDs["acme\x00fake-k"] = k, "tk_2"
	second, err := New(&recorder{}).Resolve(context.Background(), snap, keysCall("support.byok", "acme", nil))
	if err != nil {
		t.Fatal(err)
	}
	if first.Model.Route[0].Vendors[0].Credential != "tk_1" || second.Model.Route[0].Vendors[0].Credential != "tk_2" {
		t.Fatalf("credentials %v then %v", credentials(first.Model.Route), credentials(second.Model.Route))
	}
	if first.ConfigHash == "" || first.ConfigHash != second.ConfigHash {
		t.Errorf("the rotation split the config: %s, %s", first.ConfigHash, second.ConfigHash)
	}
	if !first.NoDirectFallback || !second.NoDirectFallback {
		t.Error("a call on a tenant key may fall back to the vendor directly")
	}
}
