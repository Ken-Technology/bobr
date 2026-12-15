// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"testing"
)

// A spec that sets no upstream rule decodes and encodes as it did before the rules existed, an empty upstream block
// on the settings is not stored, and an upstream block does not bind a vendor to the catalog.
func TestUpstreamLeavesOtherSpecsAlone(t *testing.T) {
	for _, c := range []struct {
		kind       Kind
		spec, want string
	}{
		{KindVendor, `{"adapter":"openai","base_url":"https://api.example.com/v1","catalog":{"provider":"demo-a","prices":"manual"}}`, ""},
		{KindSettings, `{"catalog":{"probe":false,"notify":["ops"],"eval_monthly_cap_usd":250}}`, ""},
		{KindSettings, `{"catalog":{"upstream":{}}}`, `{}`},
		{KindSettings, `{"catalog":{"probe":false,"upstream":{}}}`, `{"catalog":{"probe":false}}`},
	} {
		out, err := json.Marshal(decodes(t, c.kind, c.spec))
		if err != nil {
			t.Fatal(err)
		}
		want := c.want
		if want == "" {
			want = c.spec
		}
		if string(out) != want {
			t.Errorf("%s %s encodes as %s, want %s", c.kind, c.spec, out, want)
		}
	}
	v := decodes(t, KindVendor, `{"adapter":"openai","base_url":"https://api.example.com/v1","upstream":{"new_model":"ignore"}}`).(*VendorSpec)
	if v.Catalog != nil {
		t.Errorf("an upstream block bound the vendor to the catalog: %+v", v.Catalog)
	}
}

// The rule for a change is the vendor's own, else the project's, else ask; a kind outside the four is ask.
func TestUpstreamRule(t *testing.T) {
	snap := &Snapshot{
		Settings: SettingsSpec{Catalog: CatalogSettings{Upstream: UpstreamRules{PriceChange: UpstreamAsk, NewModel: UpstreamIgnore}}},
		Vendors: map[string]VendorSpec{
			"fake-a": {Adapter: "openai", Upstream: &UpstreamRules{PriceChange: UpstreamAuto}},
			"fake-b": {Adapter: "openai"},
			"fake-c": {Adapter: "openai", Upstream: &UpstreamRules{}},
		},
	}
	for _, c := range []struct{ name, kind, vendor, want string }{
		{"the vendor's auto wins over the project's ask", "price_change", "fake-a", UpstreamAuto},
		{"a vendor with no rules takes the project's", "price_change", "fake-b", UpstreamAsk},
		{"a vendor's empty block takes the project's", "new_model", "fake-c", UpstreamIgnore},
		{"a kind the vendor leaves unset takes the project's", "new_model", "fake-a", UpstreamIgnore},
		{"a kind neither sets is ask", "new_version", "fake-a", UpstreamAsk},
		{"a vendor the snapshot does not have takes the project's", "new_model", "fake-z", UpstreamIgnore},
		{"a kind bobr does not know is ask", "retiring", "fake-a", UpstreamAsk},
	} {
		if got := UpstreamRule(snap, c.kind, c.vendor); got != c.want {
			t.Errorf("%s: UpstreamRule(%s, %s) = %q, want %q", c.name, c.kind, c.vendor, got, c.want)
		}
	}
	if got := UpstreamRule(&Snapshot{}, "price_change", "fake-a"); got != UpstreamAsk {
		t.Errorf("nothing set: %q, want ask", got)
	}
	if got := UpstreamRule(nil, "limits_change", "fake-a"); got != UpstreamAsk {
		t.Errorf("no snapshot: %q, want ask", got)
	}
	r := UpstreamRules{PriceChange: "a", NewVersion: "b", NewModel: "c", LimitsChange: "d"}
	for kind, want := range map[string]string{"price_change": "a", "new_version": "b", "new_model": "c", "limits_change": "d", "gone": ""} {
		if got := r.For(kind); got != want {
			t.Errorf("For(%s) = %q, want %q", kind, got, want)
		}
	}
}

// Each rule is absent, ask, auto or ignore, on the project's settings and on a vendor; a vendor's empty block is not
// stored, and retirements have no field.
func TestUpstreamRulesValidation(t *testing.T) {
	got := decodes(t, KindSettings, `{"catalog":{"upstream":{"price_change":"auto","new_version":"ask","new_model":"ignore","limits_change":"auto"}}}`).(*SettingsSpec)
	if u := got.Catalog.Upstream; u != (UpstreamRules{PriceChange: "auto", NewVersion: "ask", NewModel: "ignore", LimitsChange: "auto"}) {
		t.Errorf("settings upstream %+v", u)
	}
	vendor := func(upstream string) string {
		return `{"adapter":"openai","base_url":"https://api.example.com/v1","upstream":` + upstream + `}`
	}
	if v := decodes(t, KindVendor, vendor(`{"price_change":"auto"}`)).(*VendorSpec); v.Upstream == nil || *v.Upstream != (UpstreamRules{PriceChange: "auto"}) {
		t.Errorf("vendor upstream %+v", v.Upstream)
	}
	if v := decodes(t, KindVendor, vendor(`{}`)).(*VendorSpec); v.Upstream != nil {
		t.Errorf("an empty upstream block is kept: %+v", v.Upstream)
	}
	for _, c := range []struct {
		kind       Kind
		spec, want string
	}{
		{KindSettings, `{"catalog":{"upstream":{"price_change":"always"}}}`, `catalog.upstream.price_change: must be ask, auto or ignore, got "always"`},
		{KindSettings, `{"catalog":{"upstream":{"limits_change":"Auto"}}}`, `catalog.upstream.limits_change: must be ask, auto or ignore, got "Auto"`},
		{KindVendor, vendor(`{"new_version":"never"}`), `upstream.new_version: must be ask, auto or ignore, got "never"`},
		{KindVendor, vendor(`{"new_model":"yes"}`), `upstream.new_model: must be ask, auto or ignore, got "yes"`},
		{KindVendor, vendor(`{"retiring":"ignore"}`), `unknown field "retiring"`},
	} {
		refused(t, c.kind, c.spec, c.want)
	}
}
