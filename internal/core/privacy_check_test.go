// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

// checkSnap is the registry of acceptance step 5, by hand: vendors fake-a (no claims), fake-z (zdr and no-training
// on the account, eu-west-1) and fake-r (zdr and no-training on request, us); models private-1 (fake-a, fake-z),
// mixed-1 (fake-a, fake-r) and alt-1 (fake-a); operations support.private (private-1, zdr) and support.mixed
// (mixed-1) in group support, and billing.run (alt-1) in group billing.
func checkSnap() *Snapshot {
	route := func(vendors ...string) []Tier {
		var out []Tier
		for _, v := range vendors {
			out = append(out, Tier{Vendors: []RouteVendor{{Vendor: v, VendorModel: v + "-m"}}})
		}
		return out
	}
	chat := []OperationType{TypeChat}
	return &Snapshot{
		Project: "demo",
		Vendors: map[string]VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"},
			"fake-z": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1", Privacy: &VendorPrivacy{ZDR: PrivacyAccount,
				NoTraining: PrivacyAccount, Regions: []string{"eu-west-1"}, Evidence: "test DPA"}},
			"fake-r": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1", Privacy: &VendorPrivacy{ZDR: PrivacyRequest,
				NoTraining: PrivacyRequest, Regions: []string{"us"}, Request: &SendExtra{Body: map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}}}},
		},
		Models: map[string]ModelSpec{
			"private-1": {Types: chat, Route: route("fake-a", "fake-z")},
			"mixed-1":   {Types: chat, Route: route("fake-a", "fake-r")},
			"alt-1":     {Types: chat, Route: route("fake-a")},
		},
		Groups: map[string]GroupSpec{"support": {}, "billing": {}},
		Operations: map[string]OperationSpec{
			"support.private": {Group: "support", Type: TypeChat, Settings: Settings{Model: "private-1", Privacy: &PrivacyNeed{ZDR: true}}},
			"support.mixed":   {Group: "support", Type: TypeChat, Settings: Settings{Model: "mixed-1"}},
			"billing.run":     {Group: "billing", Type: TypeChat, Settings: Settings{Model: "alt-1"}},
		},
	}
}

var euTenant = map[string]OverrideSpec{"eu-tenant": {Tenant: "t-eu", Settings: Settings{Privacy: &PrivacyNeed{Regions: []string{"eu"}}}}}

func TestPrivacyCheckRequirements(t *testing.T) {
	snap := checkSnap()
	op := snap.Operations["support.private"]
	op.Variants = []Variant{{Name: "a", Weight: 1}, {Name: "b", Weight: 1, Settings: Settings{Privacy: &PrivacyNeed{Regions: []string{"eu"}}}}}
	snap.Operations["support.private"] = op

	rep := PrivacyCheck(snap, nil, PrivacyCheckFilter{})
	want := []PrivacyRequirement{
		{Scope: "operation support.private", Need: "zdr", MetBy: []string{"fake-z"}},
		{Scope: "variant support.private/a", Need: "zdr", MetBy: []string{"fake-z"}},
		{Scope: "variant support.private/b", Need: "zdr, region=eu", MetBy: []string{"fake-z"}},
	}
	if !reflect.DeepEqual(rep.Requirements, want) {
		t.Errorf("requirements:\n got %+v\nwant %+v", rep.Requirements, want)
	}
	if len(rep.Unmet) != 0 {
		t.Errorf("unmet = %+v, want none", rep.Unmet)
	}

	// An empty project: [] and [], never null.
	b, err := json.Marshal(PrivacyCheck(&Snapshot{}, nil, PrivacyCheckFilter{}))
	if err != nil || string(b) != `{"requirements":[],"unmet":[],"skipped":[]}` {
		t.Errorf("an empty project: %s %v", b, err)
	}
	// A met requirement with no unmet pair: met_by is [] only when nothing meets it.
	b, _ = json.Marshal(PrivacyCheck(checkSnap(), nil, PrivacyCheckFilter{}))
	if string(b) != `{"requirements":[{"scope":"operation support.private","need":"zdr","met_by":["fake-z"]}],"unmet":[],"skipped":[]}` {
		t.Errorf("the step 5 project: %s", b)
	}
}

// An object that does not decode may set a requirement the check cannot see: each settings, group, operation and
// override object the snapshot skipped is named in skipped, whatever the filters, and no other kind is.
func TestPrivacyCheckSkipped(t *testing.T) {
	snap := checkSnap()
	snap.SkippedNames = map[Kind][]string{
		KindOverride: {"eu-tenant", "pin"}, KindOperation: {"billing.old"}, KindGroup: {"legal"}, KindSettings: {"project"},
		KindVendor: {"fake-old"}, KindModel: {"old-1"},
	}
	want := []string{"settings project", "group legal", "operation billing.old", "override eu-tenant", "override pin"}
	for _, f := range []PrivacyCheckFilter{{}, {Operation: "support.private"}, {Tenant: "t-us"}} {
		if got := PrivacyCheck(snap, nil, f).Skipped; !slices.Equal(got, want) {
			t.Errorf("filter %+v: skipped = %q, want %q", f, got, want)
		}
	}
}

func TestPrivacyCheckUnmetOverride(t *testing.T) {
	snap := checkSnap()
	rep := PrivacyCheck(snap, euTenant, PrivacyCheckFilter{})
	want := []PrivacyUnmetPair{{Override: "eu-tenant", Operation: "billing.run", Need: "region=eu",
		Reasons: []string{"fake-a (region: none declared)"}, Model: "alt-1"},
		{Override: "eu-tenant", Operation: "support.mixed", Need: "region=eu",
			Reasons: []string{"fake-a (region: none declared)", "fake-r (region: us is not in eu)"}, Model: "mixed-1"}}
	if !reflect.DeepEqual(rep.Unmet, want) {
		t.Errorf("unmet:\n got %+v\nwant %+v", rep.Unmet, want)
	}
	b, _ := json.Marshal(rep.Unmet[1])
	if string(b) != `{"override":"eu-tenant","operation":"support.mixed","need":"region=eu","reasons":["fake-a (region: none declared)","fake-r (region: us is not in eu)"]}` {
		t.Errorf("a pair as JSON: %s", b)
	}

	// A group override reaches only that group's operations; an operation override only its operation.
	group := map[string]OverrideSpec{"eu-support": {Tenant: "t-eu", Group: "support", Settings: Settings{Privacy: &PrivacyNeed{Regions: []string{"eu"}}}}}
	if got := pairs(PrivacyCheck(snap, group, PrivacyCheckFilter{})); !slices.Equal(got, []string{"eu-support support.mixed"}) {
		t.Errorf("a group override: %q", got)
	}
	op := map[string]OverrideSpec{"eu-billing": {Entity: "e1", Operation: "billing.run", Settings: Settings{Privacy: &PrivacyNeed{ZDR: true}}}}
	if got := pairs(PrivacyCheck(snap, op, PrivacyCheckFilter{})); !slices.Equal(got, []string{"eu-billing billing.run"}) {
		t.Errorf("an operation override: %q", got)
	}
	// An override that moves an operation to a model no vendor of which meets its requirement is a pair too.
	move := map[string]OverrideSpec{"cheap": {Tenant: "t1", Operation: "support.private", Settings: Settings{Model: "alt-1"}}}
	rep = PrivacyCheck(snap, move, PrivacyCheckFilter{})
	if len(rep.Unmet) != 1 || rep.Unmet[0].Need != "zdr" || !slices.Equal(rep.Unmet[0].Reasons, []string{"fake-a (zdr: not declared)"}) {
		t.Errorf("an override to alt-1: %+v", rep.Unmet)
	}
	// An override that sets nothing about privacy routing adds no pair.
	plain := map[string]OverrideSpec{"short": {Tenant: "t1", Settings: Settings{MaxTokens: 5}}}
	if rep = PrivacyCheck(snap, plain, PrivacyCheckFilter{}); len(rep.Unmet) != 0 {
		t.Errorf("an override of max_tokens: %+v", rep.Unmet)
	}
	// Nor does one with an empty privacy block: it does not repeat an operation's own unmet pair under its name.
	own := checkSnap()
	run := own.Operations["billing.run"]
	run.Settings.Privacy = &PrivacyNeed{ZDR: true}
	own.Operations["billing.run"] = run
	empty := map[string]OverrideSpec{"blank": {Tenant: "t1", Settings: Settings{Privacy: &PrivacyNeed{}}}}
	if got := pairs(PrivacyCheck(own, empty, PrivacyCheckFilter{})); !slices.Equal(got, []string{" billing.run"}) {
		t.Errorf("an override with privacy {}: %q", got)
	}
}

// TestPrivacyCheckUnsorted: an operation in group unsorted that sets no model runs the model each call names, so
// the check cannot know its route and skips it, even when the project defaults name a model no vendor of which
// meets the requirement. One that sets a model is checked.
func TestPrivacyCheckUnsorted(t *testing.T) {
	snap := checkSnap()
	snap.Settings.Defaults = Settings{Model: "alt-1", Privacy: &PrivacyNeed{ZDR: true}}
	snap.Operations = map[string]OperationSpec{"brand.new": {Group: UnsortedGroup, Type: TypeChat}}
	rep := PrivacyCheck(snap, euTenant, PrivacyCheckFilter{})
	if len(rep.Requirements) != 0 || len(rep.Unmet) != 0 {
		t.Errorf("an unsorted operation with no model: %+v", rep)
	}
	snap.Operations["brand.set"] = OperationSpec{Group: UnsortedGroup, Type: TypeChat, Settings: Settings{Model: "alt-1"}}
	if got := pairs(PrivacyCheck(snap, nil, PrivacyCheckFilter{})); !slices.Equal(got, []string{" brand.set"}) {
		t.Errorf("an unsorted operation on alt-1: %q", got)
	}
	// An override that sets the model makes the route known.
	pin := map[string]OverrideSpec{"pin": {Tenant: "t1", Settings: Settings{Model: "alt-1"}}}
	if got := pairs(PrivacyCheck(snap, pin, PrivacyCheckFilter{})); !slices.Equal(got, []string{" brand.set", "pin brand.new", "pin brand.set"}) {
		t.Errorf("an override pins alt-1: %q", got)
	}
}

func TestPrivacyCheckFilters(t *testing.T) {
	snap := checkSnap()
	overrides := map[string]OverrideSpec{
		"eu-tenant": euTenant["eu-tenant"],
		"us-zdr":    {Tenant: "t-us", Settings: Settings{Privacy: &PrivacyNeed{ZDR: true}}},
	}
	all := PrivacyCheck(snap, overrides, PrivacyCheckFilter{})
	if got := pairs(all); !slices.Equal(got, []string{"eu-tenant billing.run", "eu-tenant support.mixed", "us-zdr billing.run"}) {
		t.Fatalf("all pairs: %q", got)
	}

	rep := PrivacyCheck(snap, overrides, PrivacyCheckFilter{Operation: "support.mixed"})
	if len(rep.Requirements) != 0 || !slices.Equal(pairs(rep), []string{"eu-tenant support.mixed"}) {
		t.Errorf("operation support.mixed: %+v", rep)
	}
	rep = PrivacyCheck(snap, overrides, PrivacyCheckFilter{Operation: "support.private"})
	if len(rep.Requirements) != 1 || rep.Requirements[0].Scope != "operation support.private" || len(rep.Unmet) != 0 {
		t.Errorf("operation support.private: %+v", rep)
	}
	rep = PrivacyCheck(snap, overrides, PrivacyCheckFilter{Tenant: "t-us"})
	if len(rep.Requirements) != 1 || !slices.Equal(pairs(rep), []string{"us-zdr billing.run"}) {
		t.Errorf("tenant t-us: %+v", rep)
	}
	rep = PrivacyCheck(snap, overrides, PrivacyCheckFilter{Operation: "nope", Tenant: "t-eu"})
	if len(rep.Requirements) != 0 || len(rep.Unmet) != 0 || rep.Requirements == nil || rep.Unmet == nil {
		t.Errorf("an unknown operation: %+v", rep)
	}
}

func TestPrivacyCheckOwnRequirementUnmet(t *testing.T) {
	snap := checkSnap()
	op := snap.Operations["support.mixed"]
	op.Settings.Privacy = &PrivacyNeed{Regions: []string{"eu"}}
	snap.Operations["support.mixed"] = op
	// A group's requirement reaches its operations; a variant's own pair names the variant.
	snap.Groups["billing"] = GroupSpec{Settings: Settings{Privacy: &PrivacyNeed{NoTraining: true}}}
	run := snap.Operations["billing.run"]
	run.Variants = []Variant{{Name: "a", Weight: 1}}
	snap.Operations["billing.run"] = run

	rep := PrivacyCheck(snap, nil, PrivacyCheckFilter{})
	want := []PrivacyUnmetPair{
		{Operation: "billing.run", Need: "no-training", Reasons: []string{"fake-a (no-training: not declared)"}, Model: "alt-1"},
		{Operation: "billing.run/a", Need: "no-training", Reasons: []string{"fake-a (no-training: not declared)"}, Model: "alt-1"},
		{Operation: "support.mixed", Need: "region=eu", Reasons: []string{"fake-a (region: none declared)", "fake-r (region: us is not in eu)"}, Model: "mixed-1"},
	}
	if !reflect.DeepEqual(rep.Unmet, want) {
		t.Errorf("unmet:\n got %+v\nwant %+v", rep.Unmet, want)
	}
	var scopes []string
	for _, r := range rep.Requirements {
		scopes = append(scopes, r.Scope)
		if len(r.MetBy) != 0 && r.Scope != "operation support.private" || r.MetBy == nil {
			t.Errorf("%s met by %v", r.Scope, r.MetBy)
		}
	}
	if !slices.Equal(scopes, []string{"operation billing.run", "variant billing.run/a", "operation support.mixed", "operation support.private"}) {
		t.Errorf("scopes: %q", scopes)
	}
	// The project defaults reach every operation.
	snap = checkSnap()
	snap.Settings.Defaults.Privacy = &PrivacyNeed{ZDR: true}
	// fake-r meets zdr on request, since openai sends request fields.
	if got := pairs(PrivacyCheck(snap, nil, PrivacyCheckFilter{})); !slices.Equal(got, []string{" billing.run"}) {
		t.Errorf("a project requirement: %q", got)
	}
	// A route entry's own claims replace its vendor's; an operation on an unknown model is skipped.
	snap = checkSnap()
	m := snap.Models["private-1"]
	m.Route = []Tier{{Vendors: []RouteVendor{{Vendor: "fake-z", VendorModel: "z", Privacy: &VendorPrivacy{NoTraining: PrivacyAccount, Evidence: "x"}}}}}
	snap.Models["private-1"] = m
	snap.Operations["support.lost"] = OperationSpec{Group: "support", Type: TypeChat, Settings: Settings{Model: "nope-1", Privacy: &PrivacyNeed{ZDR: true}}}
	rep = PrivacyCheck(snap, nil, PrivacyCheckFilter{})
	if len(rep.Unmet) != 1 || rep.Unmet[0].Operation != "support.private" || !slices.Equal(rep.Unmet[0].Reasons, []string{"fake-z (zdr: not declared)"}) {
		t.Errorf("a route entry's claims: %+v", rep.Unmet)
	}
	// A family stands for its current model.
	snap = checkSnap()
	snap.Families = map[string]FamilySpec{"swift": {Current: "alt-1"}}
	op = snap.Operations["support.private"]
	op.Settings.Model = "swift"
	snap.Operations["support.private"] = op
	if rep = PrivacyCheck(snap, nil, PrivacyCheckFilter{}); len(rep.Unmet) != 1 || rep.Unmet[0].Model != "swift" {
		t.Errorf("an operation on a family: %+v", rep.Unmet)
	}
}

func TestRequestClaimProblems(t *testing.T) {
	snap := checkSnap()
	if got := RequestClaimProblems(snap); len(got) != 0 {
		t.Fatalf("fake-r on openai: %q", got)
	}
	// Decoded by hand: the store refuses such a vendor. No test declares this adapter: tenancy_test.go declares
	// x-test for the rest of the run.
	r := snap.Vendors["fake-r"]
	r.Adapter = "x-privacy-check-test"
	snap.Vendors["fake-x"] = r
	m := snap.Models["alt-1"]
	m.Route = append(m.Route, Tier{Vendors: []RouteVendor{{Vendor: "fake-x", VendorModel: "x",
		Privacy: &VendorPrivacy{NoTraining: PrivacyRequest, Request: &SendExtra{Headers: map[string]string{"X-Mode": "off"}}}}}})
	m.Route = append(m.Route, Tier{Vendors: []RouteVendor{{Vendor: "gone", VendorModel: "x", Privacy: &VendorPrivacy{ZDR: PrivacyRequest}}}})
	snap.Models["alt-1"] = m
	got := RequestClaimProblems(snap)
	want := []string{
		"model alt-1, vendor fake-x: a request claim needs adapter x-privacy-check-test to send request fields, and it does not declare that",
		"vendor fake-x: a request claim needs adapter x-privacy-check-test to send request fields, and it does not declare that",
	}
	if !slices.Equal(got, want) {
		t.Errorf("RequestClaimProblems:\n got %q\nwant %q", got, want)
	}
	// An account claim on any adapter is fine.
	snap = checkSnap()
	z := snap.Vendors["fake-z"]
	z.Adapter = "x-privacy-check-test"
	snap.Vendors["fake-z"] = z
	if got := RequestClaimProblems(snap); len(got) != 0 {
		t.Errorf("an account claim on x-privacy-check-test: %q", got)
	}
}

// pairs is each unmet pair as "<override> <operation>".
func pairs(rep PrivacyReport) []string {
	var out []string
	for _, p := range rep.Unmet {
		out = append(out, p.Override+" "+p.Operation)
	}
	return out
}
