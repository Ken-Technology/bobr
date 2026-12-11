// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestParsePrivacy proves a typo never turns a requirement off: every item is known or the header is refused.
func TestParsePrivacy(t *testing.T) {
	for in, want := range map[string]string{
		"zdr":                    "zdr",
		" no-training , zdr ":    "zdr, no-training",
		"region=eu, region=us":   "region=eu, region=us",
		"region=us,region=eu":    "region=eu, region=us",
		"zdr, zdr, region=eu-1":  "zdr, region=eu-1",
		"region=eu,region=eu":    "region=eu",
		"no-training":            "no-training",
		"region=eu-west-1, zdr ": "zdr, region=eu-west-1",
	} {
		n, err := ParsePrivacy(in)
		if err != nil {
			t.Errorf("ParsePrivacy(%q): %v", in, err)
			continue
		}
		if got := n.String(); got != want {
			t.Errorf("ParsePrivacy(%q).String() = %q, want %q", in, got, want)
		}
	}
	for _, in := range []string{"", "  "} {
		if n, err := ParsePrivacy(in); n != nil || err != nil {
			t.Errorf("ParsePrivacy(%q) = %v, %v; want nil, nil", in, n, err)
		}
	}

	seventeen := strings.TrimSuffix(strings.Repeat("zdr,", 17), ",")
	var regions []string
	for c := 'a'; c <= 'q'; c++ {
		regions = append(regions, "region="+string(c))
	}
	for in, names := range map[string]string{
		"zdr, bogus":                        `"bogus"`,
		"zdr,":                              "an empty item",
		"region=EU":                         `"region=EU"`,
		"region=":                           `"region="`,
		"region=-eu":                        `"region=-eu"`,
		"region=eu--west":                   `"region=eu--west"`,
		"ZDR":                               `"ZDR"`,
		"zdr\x00":                           "an item",
		strings.Repeat("x", 100):            "an item",
		seventeen:                           "17 items",
		strings.Join(regions, ", "):         "17 items",
		"region=" + strings.Repeat("a", 65): "an item",
	} {
		n, err := ParsePrivacy(in)
		if n != nil || !errors.Is(err, ErrInvalid) {
			t.Errorf("ParsePrivacy(%.40q) = %v, %v; want ErrInvalid", in, n, err)
			continue
		}
		if !strings.HasPrefix(err.Error(), HeaderPrivacy+": ") || !strings.Contains(err.Error(), names) {
			t.Errorf("ParsePrivacy(%.40q): message %q does not name %s", in, err, names)
		}
	}
	if _, err := ParsePrivacy("zdr, bogus"); err.Error() != `X-Bobr-Privacy: unknown item "bogus"; items are zdr, no-training and region=<label>` {
		t.Errorf("the unknown item message: %q", err)
	}
}

func TestPrivacyNeedString(t *testing.T) {
	var none *PrivacyNeed
	if none.String() != "" || !none.Empty() || (&PrivacyNeed{}).String() != "" || !(&PrivacyNeed{}).Empty() {
		t.Fatal("nil and {} must be empty with no header form")
	}
	n := &PrivacyNeed{NoTraining: true, ZDR: true, Regions: []string{"us", "eu", "us"}}
	if got := n.String(); got != "zdr, no-training, region=eu, region=us" {
		t.Errorf("String = %q", got)
	}
	if !reflect.DeepEqual(n.Regions, []string{"us", "eu", "us"}) {
		t.Errorf("String changed the regions: %v", n.Regions)
	}
	if n.Empty() || (&PrivacyNeed{Regions: []string{"eu"}}).Empty() {
		t.Error("a requirement is empty")
	}
}

func TestNarrow(t *testing.T) {
	need := func(zdr, noTraining bool, regions ...string) *PrivacyNeed {
		return &PrivacyNeed{ZDR: zdr, NoTraining: noTraining, Regions: regions}
	}
	if got := Narrow(nil, nil); got != nil {
		t.Errorf("nil with nil = %+v", got)
	}
	if got := Narrow(&PrivacyNeed{}, nil); got != nil {
		t.Errorf("{} with nil = %+v", got)
	}
	for _, c := range []struct {
		a, b *PrivacyNeed
		want string
	}{
		{need(true, false), need(false, true), "zdr, no-training"},
		{need(true, false), nil, "zdr"},
		{nil, need(false, false, "eu"), "region=eu"},
		{need(false, false, "eu"), need(false, false, "eu-west-1"), "region=eu-west-1"},
		{need(false, false, "eu-west-1"), need(false, false, "eu"), "region=eu-west-1"},
		{need(false, false, "eu"), need(false, false, "us"), "region=none"},
		{need(false, false, "eu", "us"), need(false, false, "us"), "region=us"},
		{need(true, false, "none"), need(false, false, "eu"), "zdr, region=none"},
		{need(false, false, "eu", "us-east-1"), need(false, false, "us", "eu"), "region=eu, region=us-east-1"},
	} {
		a, b := clonePrivacyNeed(c.a), clonePrivacyNeed(c.b)
		got := Narrow(c.a, c.b)
		if got.String() != c.want {
			t.Errorf("Narrow(%q, %q) = %q, want %q", c.a.String(), c.b.String(), got.String(), c.want)
		}
		if !reflect.DeepEqual(a, c.a) || !reflect.DeepEqual(b, c.b) {
			t.Errorf("Narrow(%q, %q) changed an input", c.a.String(), c.b.String())
		}
		if got == c.a || got == c.b {
			t.Errorf("Narrow(%q, %q) answered one of its inputs", c.a.String(), c.b.String())
		}
		// The answer shares no slice with its inputs: writing it leaves them as they were.
		for i := range got.Regions {
			got.Regions[i] = "x"
		}
		if !reflect.DeepEqual(a, c.a) || !reflect.DeepEqual(b, c.b) {
			t.Errorf("Narrow(%q, %q) shares a region slice with an input", a.String(), b.String())
		}
	}
}

func clonePrivacyNeed(n *PrivacyNeed) *PrivacyNeed {
	if n == nil {
		return nil
	}
	cp := *n
	cp.Regions = append([]string(nil), n.Regions...)
	return &cp
}

func TestRegionAllowed(t *testing.T) {
	for _, c := range []struct {
		region  string
		allowed []string
		want    bool
	}{
		{"eu-west-1", []string{"eu"}, true},
		{"eu", []string{"eu"}, true},
		{"europe", []string{"eu"}, false},
		{"eu", []string{"eu-west-1"}, false},
		{"us", []string{}, false},
		{"us", nil, false},
		{"us-east-1", []string{"eu", "us"}, true},
	} {
		if got := RegionAllowed(c.region, c.allowed); got != c.want {
			t.Errorf("RegionAllowed(%q, %v) = %v, want %v", c.region, c.allowed, got, c.want)
		}
	}
}

func TestCheckPrivacy(t *testing.T) {
	zdr := &PrivacyNeed{ZDR: true}
	req := &SendExtra{Body: map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}}
	check := func(need *PrivacyNeed, claims *VendorPrivacy, adapter string, wantSend *SendExtra, wantReason string) {
		t.Helper()
		send, reason, ok := CheckPrivacy(need, claims, adapter)
		if send != wantSend || reason != wantReason || ok != (wantReason == "") {
			t.Errorf("CheckPrivacy(%q, %+v, %s) = %v, %q, %v; want %v, %q", need.String(), claims, adapter, send, reason, ok, wantSend, wantReason)
		}
	}
	check(nil, nil, "openai", nil, "")
	check(&PrivacyNeed{}, nil, "openai", nil, "")
	check(zdr, &VendorPrivacy{ZDR: PrivacyAccount, Evidence: "e", Request: req}, "openai", nil, "")
	check(zdr, &VendorPrivacy{ZDR: PrivacyRequest, Request: req}, "openai", req, "")
	check(zdr, &VendorPrivacy{ZDR: PrivacyRequest, Request: req}, "x-undeclared", nil,
		"zdr: on request, but adapter x-undeclared does not send request fields")
	check(zdr, &VendorPrivacy{ZDR: PrivacyRequest}, "openai", nil, "zdr: on request, but no request fields are declared")
	check(zdr, nil, "openai", nil, "zdr: not declared")
	check(zdr, &VendorPrivacy{NoTraining: PrivacyAccount, Evidence: "e"}, "openai", nil, "zdr: not declared")
	check(&PrivacyNeed{NoTraining: true}, &VendorPrivacy{ZDR: PrivacyAccount, Evidence: "e"}, "openai", nil, "no-training: not declared")
	// zdr met on the account and no-training on request: the request fields go.
	check(&PrivacyNeed{ZDR: true, NoTraining: true}, &VendorPrivacy{ZDR: PrivacyAccount, NoTraining: PrivacyRequest, Evidence: "e", Request: req},
		"anthropic", req, "")

	eu := &PrivacyNeed{Regions: []string{"eu"}}
	check(eu, &VendorPrivacy{Regions: []string{"eu-west-1"}}, "openai", nil, "")
	check(eu, &VendorPrivacy{Regions: []string{"eu-west-1", "us-east-1"}}, "openai", nil, "region: us-east-1 is not in eu")
	check(eu, &VendorPrivacy{}, "openai", nil, "region: none declared")
	check(eu, nil, "openai", nil, "region: none declared")
	check(&PrivacyNeed{Regions: []string{"eu", "uk"}}, &VendorPrivacy{Regions: []string{"us"}}, "openai", nil, "region: us is not in eu or uk")
}

// TestValidateVendorPrivacy checks claims through DecodeSpec, which answers a plain error naming the field; the
// store wraps it in ErrInvalid.
func TestValidateVendorPrivacy(t *testing.T) {
	vendor := func(privacy string) json.RawMessage {
		return json.RawMessage(`{"adapter":"openai","base_url":"https://api.example.com/v1","privacy":` + privacy + `}`)
	}
	sixteen := `"r1","r2","r3","r4","r5","r6","r7","r8","r9","r10","r11","r12","r13","r14","r15","r16"`
	for privacy, names := range map[string]string{
		`{"zdr":"account"}`:                                                "privacy.evidence: is required when a claim is account",
		`{"no_training":"account","evidence":"  "}`:                        "privacy.evidence: is required",
		`{"zdr":"request"}`:                                                "privacy.request: needs at least one header or body field",
		`{"zdr":"request","request":{"headers":{},"body":{}}}`:             "privacy.request: needs at least one header or body field",
		`{"zdr":"maybe"}`:                                                  `privacy.zdr: must be empty, account or request, got "maybe"`,
		`{"no_training":"yes"}`:                                            "privacy.no_training: must be empty, account or request",
		`{"regions":[` + sixteen + `,"r17"]}`:                              "privacy.regions: at most 16 regions, got 17",
		`{"regions":["none"]}`:                                             "privacy.regions: none is not a region",
		`{"regions":["none-1"]}`:                                           "privacy.regions: none-1 is not a region",
		`{"regions":["EU"]}`:                                               `privacy.regions: "EU" is not a region`,
		`{"zdr":"request","request":{"headers":{"Authorization":"x"}}}`:    "must not set Authorization",
		`{"zdr":"request","request":{"headers":{"X-API-KEY":"x"}}}`:        "must not set X-API-KEY",
		`{"zdr":"request","request":{"headers":{"content-type":"x"}}}`:     "must not set content-type",
		`{"zdr":"request","request":{"headers":{"Content-Length":"1"}}}`:   "must not set Content-Length",
		`{"zdr":"request","request":{"headers":{"host":"x"}}}`:             "must not set host",
		`{"zdr":"request","request":{"headers":{"X-Bobr-Hop":"1"}}}`:       "must not set X-Bobr-Hop",
		`{"zdr":"request","request":{"headers":{"bad name":"1"}}}`:         `"bad name" is not an HTTP header name`,
		`{"zdr":"request","request":{"headers":{"X-Zdr":"a\nb"}}}`:         "the value of X-Zdr must be at most 1000 bytes of plain text",
		`{"zdr":"request","request":{"body":{"":true}}}`:                   "privacy.request.body: a field name must not be empty",
		`{"zdr":"account","evidence":"line one\nline two"}`:                "privacy.evidence: must be at most 1000 bytes",
		`{"zdr":"account","evidence":"` + strings.Repeat("e", 1001) + `"}`: "privacy.evidence: must be at most 1000 bytes",
	} {
		_, err := DecodeSpec(KindVendor, vendor(privacy))
		if err == nil || !strings.Contains(err.Error(), names) {
			t.Errorf("privacy %.60s: error %v, want one naming %q", privacy, err, names)
		}
	}
	for _, privacy := range []string{
		`{}`,
		`{"zdr":"account","evidence":"test DPA, section 4"}`,
		`{"zdr":"account","no_training":"account","regions":["eu-west-1"],"evidence":"the contract\tsection 4"}`,
		`{"zdr":"request","no_training":"request","regions":["us"],"request":{"body":{"zdr":true,"data_collection":"deny"}}}`,
		`{"zdr":"request","request":{"headers":{"X-Privacy-Mode":"zdr"}}}`,
		`{"regions":[` + sixteen + `]}`,
		`{"request":{"body":{"zdr":true}}}`,
	} {
		if _, err := DecodeSpec(KindVendor, vendor(privacy)); err != nil {
			t.Errorf("privacy %s: %v", privacy, err)
		}
	}
	got, err := DecodeSpec(KindVendor, vendor(`{"zdr":"account","evidence":"test DPA, section 4"}`))
	if err != nil {
		t.Fatal(err)
	}
	if p := got.(*VendorSpec).Privacy; p == nil || p.ZDR != PrivacyAccount || p.Evidence != "test DPA, section 4" {
		t.Errorf("privacy = %+v", p)
	}

	// A route entry's claims are checked the same way, under the entry's field.
	model := func(privacy string) json.RawMessage {
		return json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","privacy":` + privacy + `}]}]}`)
	}
	if _, err := DecodeSpec(KindModel, model(`{"zdr":"account"}`)); err == nil ||
		!strings.Contains(err.Error(), "route[0].vendors[0].privacy.evidence: is required") {
		t.Errorf("a route entry's account claim with no evidence: %v", err)
	}
	if _, err := DecodeSpec(KindModel, model(`{"zdr":"request","request":{"headers":{"x-api-key":"k"}}}`)); err == nil ||
		!strings.Contains(err.Error(), "route[0].vendors[0].privacy.request.headers: must not set x-api-key") {
		t.Errorf("a route entry's request header naming the key: %v", err)
	}
	if _, err := DecodeSpec(KindModel, model(`{"zdr":"account","evidence":"the vendor contract"}`)); err != nil {
		t.Errorf("a route entry's account claim with evidence: %v", err)
	}
}

func TestValidatePrivacyNeed(t *testing.T) {
	for _, regions := range []string{`["EU"]`, `["none"]`, `["none-1"]`, `["eu",""]`} {
		err := ValidateSettings(Settings{Privacy: &PrivacyNeed{}})
		if err != nil {
			t.Fatalf("privacy {}: %v", err)
		}
		var n PrivacyNeed
		if err := json.Unmarshal([]byte(`{"regions":`+regions+`}`), &n); err != nil {
			t.Fatal(err)
		}
		err = ValidateSettings(Settings{Privacy: &n})
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "settings.privacy.regions: ") {
			t.Errorf("regions %s: %v", regions, err)
		}
	}
	many := make([]string, 17)
	for i := range many {
		many[i] = fmt.Sprintf("r%d", i)
	}
	if err := ValidateSettings(Settings{Privacy: &PrivacyNeed{Regions: many}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("17 regions: %v", err)
	}
	if err := ValidateSettings(Settings{Privacy: &PrivacyNeed{ZDR: true, Regions: []string{"eu"}}}); err != nil {
		t.Errorf("regions [eu]: %v", err)
	}
	// ValidatePrivacyNeed checks a requirement outside settings, such as the native body's, under "privacy": a
	// label holding a comma would turn into more items in the header form.
	for _, n := range []*PrivacyNeed{{Regions: []string{"eu,region=us"}}, {Regions: []string{"eu,zdr"}}, {Regions: []string{"none-1"}}} {
		if err := ValidatePrivacyNeed(n); !errors.Is(err, ErrInvalid) || !strings.HasPrefix(err.Error(), "privacy.regions: ") {
			t.Errorf("ValidatePrivacyNeed(%v): %v", n.Regions, err)
		}
	}
	for _, n := range []*PrivacyNeed{nil, {}, {ZDR: true, Regions: []string{"eu", "us-east-1"}}, {ZDR: true, Regions: many[:15]}} {
		if err := ValidatePrivacyNeed(n); err != nil {
			t.Errorf("ValidatePrivacyNeed(%+v): %v", n, err)
		}
	}
	// The header form it travels in holds 16 items: 16 regions with zdr and no-training would not read back.
	if err := ValidatePrivacyNeed(&PrivacyNeed{ZDR: true, NoTraining: true, Regions: many[:16]}); !errors.Is(err, ErrInvalid) ||
		err.Error() != "privacy: at most 16 items in all, counting zdr, no_training and each region" {
		t.Errorf("18 items: %v", err)
	}
	// The same check runs on an operation's settings, through DecodeSpec.
	if _, err := DecodeSpec(KindOperation, json.RawMessage(`{"group":"g","settings":{"privacy":{"regions":["EU"]}}}`)); err == nil ||
		!strings.Contains(err.Error(), "privacy.regions") {
		t.Errorf("an operation with region EU: %v", err)
	}
}

func TestAdaptersDeclared(t *testing.T) {
	for _, a := range []string{"openai", "anthropic", AdapterMapped, "wire", "deepgram"} {
		if !SendsPrivacyRequest(a) {
			t.Errorf("adapter %s is not declared", a)
		}
	}
}

// A request claim on a mapped or wire vendor is met, and the store's write check reports nothing for it.
func TestRequestClaimMappedAndWire(t *testing.T) {
	claim := &VendorPrivacy{ZDR: PrivacyRequest, Request: &SendExtra{
		Headers: map[string]string{"X-Zero-Retention": "on"}, Body: map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}}}
	for _, a := range []string{AdapterMapped, "wire"} {
		send, reason, ok := CheckPrivacy(&PrivacyNeed{ZDR: true}, claim, a)
		if !ok || reason != "" || send == nil || string(send.Body["zdr"]) != "true" {
			t.Errorf("%s: ok %v, reason %q, send %+v", a, ok, reason, send)
		}
	}
	snap := &Snapshot{Vendors: map[string]VendorSpec{"m1": {Adapter: AdapterMapped, Privacy: claim}, "w1": {Adapter: "wire", Privacy: claim}}}
	if p := RequestClaimProblems(snap); len(p) != 0 {
		t.Errorf("problems %v, want none", p)
	}
}

func TestPrivacyUnmet(t *testing.T) {
	ve := &VendorError{Kind: ErrPrivacy, Message: "no vendor of model m meets zdr: v (zdr: not declared)"}
	var err error = &PrivacyUnmet{Need: "zdr", Err: ve}
	var got *VendorError
	if !errors.As(err, &got) || got != ve || err.Error() != ve.Error() {
		t.Fatalf("PrivacyUnmet: %v, as %v", err, got)
	}
}
