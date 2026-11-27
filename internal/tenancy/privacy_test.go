// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// privacySnap is a hand-built snapshot for privacy routing: vendors fake-a (no claims), fake-z (zdr and
// no-training on the account, eu-west-1), fake-r (zdr and no-training on request, us) on openai, and fake-x (zdr
// on request) on an adapter that never declared it sends request fields; models private-1 (fake-a, fake-z),
// mixed-1 (fake-a, fake-r), xonly-1 (fake-x), ronly-1 (fake-r); operations on each.
func privacySnap() *core.Snapshot {
	chat := []core.OperationType{core.TypeChat}
	tiers := func(vendors ...string) []core.Tier {
		var out []core.Tier
		for _, v := range vendors {
			out = append(out, core.Tier{Vendors: []core.RouteVendor{{Vendor: v, VendorModel: v + "-model"}}})
		}
		return out
	}
	op := func(model string) core.OperationSpec {
		return core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: model}}
	}
	request := &core.SendExtra{Body: map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}}
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9901/v1"},
			"fake-z": {Adapter: "openai", BaseURL: "http://127.0.0.1:9905/v1", Privacy: &core.VendorPrivacy{
				ZDR: core.PrivacyAccount, NoTraining: core.PrivacyAccount, Regions: []string{"eu-west-1"}, Evidence: "test DPA, section 4"}},
			"fake-r": {Adapter: "openai", BaseURL: "http://127.0.0.1:9906/v1", Privacy: &core.VendorPrivacy{
				ZDR: core.PrivacyRequest, NoTraining: core.PrivacyRequest, Regions: []string{"us"}, Request: request}},
			"fake-x": {Adapter: "x-undeclared", BaseURL: "http://127.0.0.1:9908/v1", Privacy: &core.VendorPrivacy{
				ZDR: core.PrivacyRequest, Request: request}},
		},
		Models: map[string]core.ModelSpec{
			"private-1": {Types: chat, Route: tiers("fake-a", "fake-z")},
			"mixed-1":   {Types: chat, Route: tiers("fake-a", "fake-r")},
			"xonly-1":   {Types: chat, Route: tiers("fake-x")},
			"ronly-1":   {Types: chat, Route: tiers("fake-r")},
		},
		ModelVersion: map[string]int64{"private-1": 1, "mixed-1": 1, "xonly-1": 1, "ronly-1": 1},
		Groups:       map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.private": op("private-1"), "support.mixed": op("mixed-1"), "support.x": op("xonly-1"), "support.r": op("ronly-1"),
		},
	}
}

// privacyCall is a call of operation with the call's own requirement need (nil for none).
func privacyCall(operation string, need *core.PrivacyNeed) core.ResolveInput {
	return core.ResolveInput{Project: "demo", Operation: operation, Type: core.TypeChat, Tenant: "t1", UnitKey: "u1", Privacy: need}
}

func routeVendors(route []core.Tier) [][]string {
	out := [][]string{}
	for _, tier := range route {
		var names []string
		for _, rv := range tier.Vendors {
			names = append(names, rv.Vendor)
		}
		out = append(out, names)
	}
	return out
}

func TestPrivacyStepDrops(t *testing.T) {
	res, err := New(&recorder{}).Resolve(context.Background(), privacySnap(), privacyCall("support.private", &core.PrivacyNeed{ZDR: true}))
	if err != nil {
		t.Fatal(err)
	}
	if got := routeVendors(res.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-z"}}) {
		t.Errorf("route = %v, want fake-z only", got)
	}
	if want := []core.RouteDrop{{Vendor: "fake-a", Reason: "zdr: not declared"}}; !reflect.DeepEqual(res.Dropped, want) {
		t.Errorf("dropped = %+v, want %+v", res.Dropped, want)
	}
	if res.Privacy.String() != "zdr" || !res.Sensitive || !res.NoDirectFallback {
		t.Errorf("privacy %q, sensitive %v, no direct fallback %v", res.Privacy.String(), res.Sensitive, res.NoDirectFallback)
	}
	if res.Model.Route[0].Vendors[0].Send != nil {
		t.Errorf("an account claim sends request fields: %+v", res.Model.Route[0].Vendors[0].Send)
	}
	if _, ok := res.Vendors["fake-a"]; ok || len(res.Vendors) != 1 || res.Vendors["fake-z"].BaseURL != "http://127.0.0.1:9905/v1" {
		t.Errorf("vendors = %+v, want fake-z only", res.Vendors)
	}

	// A requirement of no-training or a region alone is not sensitive, and still never goes to a vendor directly.
	res, err = New(&recorder{}).Resolve(context.Background(), privacySnap(), privacyCall("support.private", &core.PrivacyNeed{Regions: []string{"eu"}}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Sensitive || !res.NoDirectFallback || res.Privacy.String() != "region=eu" {
		t.Errorf("region=eu: sensitive %v, no direct fallback %v, privacy %q", res.Sensitive, res.NoDirectFallback, res.Privacy.String())
	}

	// The registry's requirement narrows with the call's own: the operation requires zdr, the call region=eu.
	snap := privacySnap()
	spec := snap.Operations["support.private"]
	spec.Settings.Privacy = &core.PrivacyNeed{ZDR: true}
	snap.Operations["support.private"] = spec
	res, err = New(&recorder{}).Resolve(context.Background(), snap, privacyCall("support.private", &core.PrivacyNeed{Regions: []string{"eu"}}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Privacy.String() != "zdr, region=eu" || !res.Sensitive {
		t.Errorf("the operation's zdr and the call's eu: %q, sensitive %v", res.Privacy.String(), res.Sensitive)
	}
}

func TestPrivacyStepRequestFields(t *testing.T) {
	snap := privacySnap()
	want := snap.Vendors["fake-r"].Privacy.Request
	r := New(&recorder{})
	res, err := r.Resolve(context.Background(), snap, privacyCall("support.mixed", &core.PrivacyNeed{ZDR: true}))
	if err != nil {
		t.Fatal(err)
	}
	if got := routeVendors(res.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-r"}}) {
		t.Fatalf("route = %v, want fake-r only", got)
	}
	if send := res.Model.Route[0].Vendors[0].Send; send != want {
		t.Errorf("send = %+v, want the vendor's request %+v", send, want)
	}

	// With no requirement nothing is checked and nothing is sent.
	res, err = r.Resolve(context.Background(), snap, privacyCall("support.mixed", nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := routeVendors(res.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-a"}, {"fake-r"}}) {
		t.Fatalf("route = %v, want both", got)
	}
	for _, tier := range res.Model.Route {
		if tier.Vendors[0].Send != nil {
			t.Errorf("%s sends request fields with no requirement", tier.Vendors[0].Vendor)
		}
	}
	if res.Privacy != nil || res.Dropped != nil || res.NoDirectFallback {
		t.Errorf("no requirement: privacy %+v, dropped %+v, no direct fallback %v", res.Privacy, res.Dropped, res.NoDirectFallback)
	}

	// A request claim on an adapter that does not send request fields counts as unmet.
	res, err = r.Resolve(context.Background(), snap, privacyCall("support.x", &core.PrivacyNeed{ZDR: true}))
	var pu *core.PrivacyUnmet
	if res != nil || !errors.As(err, &pu) ||
		err.(*core.PrivacyUnmet).Err.Message != "no vendor of model xonly-1 meets zdr: fake-x (zdr: on request, but adapter x-undeclared does not send request fields)" {
		t.Errorf("an undeclared adapter: %+v, %v", res, err)
	}
}

func TestPrivacyStepEntryClaimsWin(t *testing.T) {
	need := &core.PrivacyNeed{ZDR: true}
	// The vendor declares nothing; its route entry declares zdr on the account.
	snap := privacySnap()
	model := snap.Models["mixed-1"]
	model.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "a-zdr",
		Privacy: &core.VendorPrivacy{ZDR: core.PrivacyAccount, Evidence: "the endpoint's terms, checked 2026-01-10"}}}}}
	snap.Models["mixed-1"] = model
	res, err := New(&recorder{}).Resolve(context.Background(), snap, privacyCall("support.mixed", need))
	if err != nil {
		t.Fatalf("the entry's own claim: %v", err)
	}
	if got := routeVendors(res.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-a"}}) {
		t.Errorf("route = %v", got)
	}

	// The reverse: the vendor offers zdr on the account, but its entry's own claims, set and empty, replace them.
	snap = privacySnap()
	model = snap.Models["private-1"]
	model.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-z", VendorModel: "z-other", Privacy: &core.VendorPrivacy{}}}}}
	snap.Models["private-1"] = model
	_, err = New(&recorder{}).Resolve(context.Background(), snap, privacyCall("support.private", need))
	var pu *core.PrivacyUnmet
	if !errors.As(err, &pu) || pu.Err.Message != "no vendor of model private-1 meets zdr: fake-z (zdr: not declared)" {
		t.Errorf("an entry with empty claims: %v", err)
	}
}

func TestPrivacyFailsClosed(t *testing.T) {
	res, err := New(&recorder{}).Resolve(context.Background(), privacySnap(), privacyCall("support.mixed", &core.PrivacyNeed{Regions: []string{"eu"}}))
	if res != nil {
		t.Fatalf("an answer with a refusal: %+v", res)
	}
	var pu *core.PrivacyUnmet
	if !errors.As(err, &pu) || pu.Need != "region=eu" {
		t.Fatalf("Resolve error = %v, want a PrivacyUnmet with need region=eu", err)
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
		t.Fatalf("no vendor error of kind privacy in %v", err)
	}
	if want := "no vendor of model mixed-1 meets region=eu: fake-a (region: none declared), fake-r (region: us is not in eu)"; ve.Message != want {
		t.Errorf("message = %q, want %q", ve.Message, want)
	}
	if err.Error() != ve.Error() {
		t.Errorf("Error() = %q, want the vendor error's %q", err.Error(), ve.Error())
	}

	// Two requirements with no region in common fail closed, whatever the vendors declare.
	snap := privacySnap()
	spec := snap.Operations["support.private"]
	spec.Settings.Privacy = &core.PrivacyNeed{Regions: []string{"us"}}
	snap.Operations["support.private"] = spec
	_, err = New(&recorder{}).Resolve(context.Background(), snap, privacyCall("support.private", &core.PrivacyNeed{Regions: []string{"eu"}}))
	if !errors.As(err, &pu) || pu.Need != "region=none" {
		t.Errorf("us with eu: %v", err)
	}
}

// An override that does not decode keeps its requirement: the resolver narrows with what LoadSnapshot read from it,
// so a call of its tenant that no vendor meets is refused privacy_unmet. When even that read failed, every call the
// override reaches is refused unreadable, and the calls it does not reach run as before.
func TestPrivacySkippedOverride(t *testing.T) {
	ctx := context.Background()
	snap := privacySnap()
	snap.SkippedNames = map[core.Kind][]string{core.KindOverride: {"eu-tenant"}}
	snap.SkippedPrivacy = []core.SkippedPrivacy{{Kind: core.KindOverride, Name: "eu-tenant", Match: core.OverrideSpec{Tenant: "t-eu"},
		Need: &core.PrivacyNeed{Regions: []string{"eu"}}}}
	euCall := func(op string) core.ResolveInput {
		in := privacyCall(op, nil)
		in.Tenant = "t-eu"
		return in
	}

	_, err := New(&recorder{}).Resolve(ctx, snap, euCall("support.mixed"))
	var pu *core.PrivacyUnmet
	if !errors.As(err, &pu) || pu.Need != "region=eu" {
		t.Fatalf("t-eu on support.mixed with eu-tenant skipped: %v, want privacy_unmet for region=eu", err)
	}
	res, err := New(&recorder{}).Resolve(ctx, snap, euCall("support.private"))
	if err != nil || !reflect.DeepEqual(routeVendors(res.Model.Route), [][]string{{"fake-z"}}) || res.Privacy.String() != "region=eu" ||
		!res.NoDirectFallback {
		t.Fatalf("t-eu on support.private with eu-tenant skipped: %+v %v, want fake-z for region=eu", res, err)
	}
	if res, err = New(&recorder{}).Resolve(ctx, snap, privacyCall("support.mixed", nil)); err != nil ||
		!reflect.DeepEqual(routeVendors(res.Model.Route), [][]string{{"fake-a"}, {"fake-r"}}) || res.Privacy != nil {
		t.Fatalf("t1 on support.mixed: %+v %v, want the whole route", res, err)
	}

	snap.SkippedPrivacy[0].Need, snap.SkippedPrivacy[0].Unreadable = nil, true
	_, err = New(&recorder{}).Resolve(ctx, snap, euCall("support.private"))
	if want := "privacy cannot be checked: override eu-tenant is stored in a form this server cannot read"; !errors.Is(err, core.ErrUnreadable) ||
		err.Error() != want {
		t.Fatalf("t-eu with eu-tenant's requirement unreadable: %v, want unreadable %q", err, want)
	}
	if _, err = New(&recorder{}).Resolve(ctx, snap, privacyCall("support.private", nil)); err != nil {
		t.Fatalf("t1, which eu-tenant does not reach: %v", err)
	}
}

func TestFinishHash(t *testing.T) {
	realSteps := steps
	snap := privacySnap()
	before := mustJSON(snap)

	// Two answers whose entries differ only in Credential hash the same.
	withCredential := func(cred string) func(*state) error {
		return func(st *state) error {
			st.res.Model.Route[0].Vendors[0].Credential = cred
			return nil
		}
	}
	hashOf := func(s ...func(*state) error) *core.Resolved {
		t.Helper()
		setSteps(t, s...)
		res, err := New(&recorder{}).Resolve(context.Background(), snap, privacyCall("support.private", nil))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	k1 := hashOf(withCredential("tk_1"), (*state).finish)
	k2 := hashOf(withCredential("tk_2"), (*state).finish)
	none := hashOf((*state).finish)
	if k1.ConfigHash != k2.ConfigHash || k1.ConfigHash != none.ConfigHash {
		t.Errorf("credentials split the config: %s, %s, none %s", k1.ConfigHash, k2.ConfigHash, none.ConfigHash)
	}
	if k1.Model.Route[0].Vendors[0].Credential != "tk_1" {
		t.Error("the finish blanked the answer's own credential")
	}
	// Dropped is not in the hash either.
	dropped := hashOf(func(st *state) error {
		st.dropped = []core.RouteDrop{{Vendor: "fake-x", Reason: "zdr: not declared"}}
		return nil
	}, (*state).finish)
	if dropped.ConfigHash != none.ConfigHash || len(dropped.Dropped) != 1 {
		t.Errorf("dropped: hash %s (want %s), %+v", dropped.ConfigHash, none.ConfigHash, dropped.Dropped)
	}

	// Back to the real steps: a call with no requirement keeps the inner answer's hash and JSON exactly.
	setSteps(t, realSteps...)
	rec := &recorder{}
	plain, err := New(rec).Resolve(context.Background(), snap, privacyCall("support.private", nil))
	if err != nil {
		t.Fatal(err)
	}
	if plain.ConfigHash != rec.last.ConfigHash || !bytes.Equal(mustJSON(plain), rec.json) {
		t.Errorf("a plain call changed:\n got  %s\n want %s", mustJSON(plain), rec.json)
	}
	// A requirement every vendor meets still hashes differently from none.
	snap.Vendors["fake-a"] = core.VendorSpec{Adapter: "openai", BaseURL: "http://127.0.0.1:9901/v1",
		Privacy: &core.VendorPrivacy{ZDR: core.PrivacyAccount, Evidence: "assumed, not proven"}}
	before = mustJSON(snap)
	need, err := New(rec).Resolve(context.Background(), snap, privacyCall("support.private", &core.PrivacyNeed{ZDR: true}))
	if err != nil {
		t.Fatal(err)
	}
	if need.ConfigHash == plain.ConfigHash || need.ConfigHash != registry.ConfigHash(need) {
		t.Errorf("hash with a requirement %s, without %s, recomputed %s", need.ConfigHash, plain.ConfigHash, registry.ConfigHash(need))
	}
	// The inner answer and the snapshot are unchanged.
	if got := mustJSON(rec.last); !bytes.Equal(got, rec.json) {
		t.Errorf("the privacy step wrote into the inner answer:\n got  %s\n want %s", got, rec.json)
	}
	if got := mustJSON(snap); !bytes.Equal(got, before) {
		t.Errorf("the privacy step wrote into the snapshot:\n got  %s\n want %s", got, before)
	}

	// Vendors holds only the vendors left; the inner answer keeps its own.
	snap = privacySnap()
	before = mustJSON(snap)
	res, err := New(rec).Resolve(context.Background(), snap, privacyCall("support.mixed", &core.PrivacyNeed{NoTraining: true}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Vendors) != 1 || res.Vendors["fake-r"].Adapter != "openai" {
		t.Errorf("vendors = %+v, want fake-r only", res.Vendors)
	}
	if len(rec.last.Vendors) != 2 || rec.last.Model.Route[1].Vendors[0].Send != nil {
		t.Errorf("the inner answer changed: %+v", rec.last)
	}
	if got := mustJSON(snap); !bytes.Equal(got, before) {
		t.Errorf("the privacy step wrote into the snapshot:\n got  %s\n want %s", got, before)
	}
}

func TestFinishNoDirectFallbackForKeys(t *testing.T) {
	setSteps(t, func(st *state) error {
		st.res.Model.Route[0].Vendors[0].Credential = "tk_1"
		return nil
	}, (*state).privacy, (*state).failClosed, (*state).finish)
	res, err := New(&recorder{}).Resolve(context.Background(), privacySnap(), privacyCall("support.private", nil))
	if err != nil {
		t.Fatal(err)
	}
	if !res.NoDirectFallback || res.Privacy != nil || res.Sensitive {
		t.Errorf("an entry on a tenant key: no direct fallback %v, privacy %+v, sensitive %v", res.NoDirectFallback, res.Privacy, res.Sensitive)
	}

	// A drop of an entry on a tenant key keeps its credential, and the refusal names only the vendor.
	setSteps(t, func(st *state) error {
		st.res.Model.Route[0].Vendors[0].Credential = "tk_1"
		return nil
	}, (*state).privacy, (*state).failClosed, (*state).finish)
	res, err = New(&recorder{}).Resolve(context.Background(), privacySnap(), privacyCall("support.private", &core.PrivacyNeed{NoTraining: true}))
	if err != nil {
		t.Fatal(err)
	}
	if want := []core.RouteDrop{{Vendor: "fake-a", Credential: "tk_1", Reason: "no-training: not declared"}}; !reflect.DeepEqual(res.Dropped, want) {
		t.Errorf("dropped = %+v, want %+v", res.Dropped, want)
	}

	// The finish never clears flags another step or the operation set.
	setSteps(t, func(st *state) error {
		st.res.Sensitive, st.res.NoDirectFallback = true, true
		return nil
	}, (*state).finish)
	res, err = New(&recorder{}).Resolve(context.Background(), privacySnap(), privacyCall("support.private", nil))
	if err != nil || !res.Sensitive || !res.NoDirectFallback {
		t.Errorf("the finish cleared a flag: %+v, %v", res, err)
	}
}
