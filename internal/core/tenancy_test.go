// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestPickKeyAndRank(t *testing.T) {
	if got := PickKey("support.reply", "", "t1", ""); got != "support.reply\x00\x00t1\x00" {
		t.Errorf("PickKey = %q", got)
	}
	for _, c := range []struct {
		p    Pick
		want int
	}{
		{Pick{Group: "support", Tenant: "t1"}, 2},
		{Pick{Operation: "support.reply", Tenant: "t1"}, 3},
		{Pick{Group: "support", Entity: "e1"}, 4},
		{Pick{Operation: "support.reply", Entity: "e1"}, 5},
		{Pick{Group: "support", Tenant: "t1", Entity: "e1"}, 6},
		{Pick{Operation: "support.reply", Tenant: "t1", Entity: "e1"}, 7},
	} {
		if got := PickRank(c.p); got != c.want {
			t.Errorf("PickRank(%+v) = %d, want %d", c.p, got, c.want)
		}
	}
}

func TestAllowedPick(t *testing.T) {
	for _, policy := range []*PickPolicy{nil, {Models: []PickModel{}}} {
		if m, ok := AllowedPick(policy, "small-1", "small-1"); !ok || m != (PickModel{Model: "small-1"}) {
			t.Errorf("policy %+v, own model: %+v %v", policy, m, ok)
		}
		if _, ok := AllowedPick(policy, "small-1", "large-1"); ok {
			t.Errorf("policy %+v allows a model it does not list", policy)
		}
	}
	policy := &PickPolicy{Models: []PickModel{{Model: "large-1"}, {Model: "large-2", OwnKey: true}}}
	if m, ok := AllowedPick(policy, "small-1", "large-1"); !ok || m != (PickModel{Model: "large-1"}) {
		t.Errorf("large-1: %+v %v", m, ok)
	}
	if m, ok := AllowedPick(policy, "small-1", "large-2"); !ok || m != (PickModel{Model: "large-2", OwnKey: true}) {
		t.Errorf("large-2: %+v %v", m, ok)
	}
	if m, ok := AllowedPick(policy, "small-1", "small-1"); !ok || m != (PickModel{Model: "small-1"}) {
		t.Errorf("own model: %+v %v", m, ok)
	}
	if m, ok := AllowedPick(policy, "small-1", "large-3"); ok || m != (PickModel{}) {
		t.Errorf("unlisted model: %+v %v", m, ok)
	}
}

// TestValidTenant: a tenant or entity is valid only as a call can carry it, so a value with a space at either end,
// which a call's trimmed header can never match, is refused.
func TestValidTenant(t *testing.T) {
	for _, s := range []string{"", "acme", "acme corp/eu", "t-ü", strings.Repeat("t", 256)} {
		if !ValidTenant(s) {
			t.Errorf("ValidTenant(%q) = false, want true", s)
		}
	}
	for _, s := range []string{" acme", "acme ", "acme\t", "\tacme", "acme\n", "acme ", " acme", " ",
		"a\x00b", "a\x7fb", "a\nb", "\xff", strings.Repeat("t", 257)} {
		if ValidTenant(s) {
			t.Errorf("ValidTenant(%q) = true, want false", s)
		}
	}
}

func TestRefusalError(t *testing.T) {
	if got := (&Refusal{Message: "x"}).Error(); got != "x" {
		t.Errorf("Error() = %q", got)
	}
	var rf *Refusal
	err := fmt.Errorf("wrapped: %w", &Refusal{Status: 400, Code: CodePickNotAllowed, Kind: ErrBadRequest, Message: "m"})
	if !errors.As(err, &rf) || rf.Code != CodePickNotAllowed || rf.Status != 400 {
		t.Errorf("errors.As found %+v", rf)
	}
}

func TestHasGrant(t *testing.T) {
	if !HasGrant(Principal{Grants: []string{GrantTenantKeys}}, GrantTenantKeys) {
		t.Error("a key with the grant has it")
	}
	if HasGrant(Principal{}, GrantTenantKeys) || HasGrant(Principal{Grants: []string{"other"}}, GrantTenantKeys) {
		t.Error("a key without the grant has it")
	}
}

func TestDeclarePrivacyRequest(t *testing.T) {
	if SendsPrivacyRequest("x-test") {
		t.Fatal("x-test sends privacy requests before it was declared")
	}
	DeclarePrivacyRequest("x-test")
	if !SendsPrivacyRequest("x-test") {
		t.Fatal("x-test does not send privacy requests after it was declared")
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			DeclarePrivacyRequest(fmt.Sprintf("x-test-%d", i))
		}()
		go func() {
			defer wg.Done()
			_ = SendsPrivacyRequest(fmt.Sprintf("x-test-%d", i))
		}()
	}
	wg.Wait()
	for i := range 8 {
		if !SendsPrivacyRequest(fmt.Sprintf("x-test-%d", i)) {
			t.Errorf("x-test-%d was declared and is not known", i)
		}
	}
}

// TestRouteVendorOutputOnly proves the output-only fields of a route entry cannot be written.
// DecodeSpec answers a plain error naming the field; the store wraps it in ErrInvalid.
func TestRouteVendorOutputOnly(t *testing.T) {
	spec := func(entry string) json.RawMessage {
		return json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"` + entry + `}]}]}`)
	}
	for field, entry := range map[string]string{
		"route[0].vendors[0].credential": `,"credential":"tk_1"`,
		"route[0].vendors[0].send":       `,"send":{"headers":{"x-zdr":"1"}}`,
	} {
		if _, err := DecodeSpec(KindModel, spec(entry)); err == nil || !strings.Contains(err.Error(), field+": is set by bobr and cannot be written") {
			t.Errorf("%s: DecodeSpec error %v", field, err)
		}
	}
	got, err := DecodeSpec(KindModel, spec(`,"privacy":{"zdr":"account","evidence":"the vendor contract"}`))
	if err != nil {
		t.Fatalf("a route entry with privacy: %v", err)
	}
	if p := got.(*ModelSpec).Route[0].Vendors[0].Privacy; p == nil || p.ZDR != PrivacyAccount || p.Evidence != "the vendor contract" {
		t.Errorf("privacy = %+v", p)
	}
}

func TestSettingsTenantKeysValues(t *testing.T) {
	for _, v := range []TenantKeyUse{"", TenantKeysUse, TenantKeysRequired, TenantKeysOff} {
		if err := ValidateSettings(Settings{TenantKeys: v}); err != nil {
			t.Errorf("tenant_keys %q: %v", v, err)
		}
	}
	for _, v := range []TenantKeyUse{"fallback", "exclusive", "maybe"} {
		err := ValidateSettings(Settings{TenantKeys: v})
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "settings.tenant_keys: must be use, required or off") {
			t.Errorf("tenant_keys %q: %v", v, err)
		}
	}
}

func TestTenancyKinds(t *testing.T) {
	for _, k := range []Kind{KindPick, KindTenantKey} {
		if !slices.Contains(ChangeOnlyKinds, k) {
			t.Errorf("ChangeOnlyKinds does not hold %s", k)
		}
		if slices.Contains(AllKinds, k) {
			t.Errorf("AllKinds holds %s; picks and tenant keys are not registry objects", k)
		}
		if _, err := DecodeSpec(k, json.RawMessage(`{}`)); err == nil {
			t.Errorf("DecodeSpec(%s) succeeded; it is not an object kind", k)
		}
	}
}

// TestMergeTenancySettings: a privacy requirement reaches the merged settings, a level that sets none keeps the
// wider one's, and a level whose privacy asks for nothing ({}) never clears it, so an override cannot drop an
// operation's zdr. A narrower allow-list and tenant_keys setting replace the wider one whole.
func TestMergeTenancySettings(t *testing.T) {
	keeps := func(n *PrivacyNeed) bool {
		return n != nil && n.ZDR && n.NoTraining && slices.Equal(n.Regions, []string{"eu"})
	}
	need := func() *PrivacyNeed { return &PrivacyNeed{ZDR: true, NoTraining: true, Regions: []string{"eu"}} }
	if got := MergeSettings(Settings{}, Settings{Privacy: need()}); !keeps(got.Privacy) {
		t.Errorf("a requirement does not reach the merged settings: %+v", got.Privacy)
	}
	wide := Settings{Privacy: need(), Picks: &PickPolicy{Models: []PickModel{{Model: "a"}}}, TenantKeys: TenantKeysRequired}
	got := MergeSettings(wide, Settings{MaxTokens: 5})
	if !keeps(got.Privacy) || got.Picks != wide.Picks || got.TenantKeys != TenantKeysRequired {
		t.Errorf("a level that sets none of them: %+v", got)
	}
	if got := MergeSettings(wide, Settings{Privacy: &PrivacyNeed{}}); !keeps(got.Privacy) {
		t.Errorf("privacy {} cleared the wider requirement: %+v", got.Privacy)
	}
	narrow := Settings{Picks: &PickPolicy{}, TenantKeys: TenantKeysOff}
	got = MergeSettings(wide, narrow)
	if got.Picks != narrow.Picks || got.TenantKeys != TenantKeysOff {
		t.Errorf("a level that sets them: %+v", got)
	}
}

// TestNewFieldsKeepConfigHash proves a call that uses none of the tenancy features hashes as before: the new
// fields of Resolved, RouteVendor and Settings at their zero values add nothing to the JSON ConfigHash hashes.
func TestNewFieldsKeepConfigHash(t *testing.T) {
	temp := 0.5
	res := Resolved{Operation: "support.reply", Group: "support", Variant: "default", Type: TypeChat,
		Settings:  Settings{Model: "small-1", Vendors: []string{"v1"}, Thinking: ThinkingLow, MaxTokens: 512, Temperature: &temp},
		ModelName: "small-1", ModelVersion: 3,
		Model:   ModelSpec{Types: []OperationType{TypeChat}, Route: []Tier{{Vendors: []RouteVendor{{Vendor: "v1", VendorModel: "x", Weight: 2}}}}},
		Vendors: map[string]VendorEndpoint{"v1": {Adapter: "openai", BaseURL: "https://api.example.com/v1"}}}
	before, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	res.Privacy, res.Picked, res.Dropped = nil, "", nil
	res.Settings.Privacy, res.Settings.Picks, res.Settings.TenantKeys = nil, nil, ""
	rv := &res.Model.Route[0].Vendors[0]
	rv.Privacy, rv.Credential, rv.Send = nil, "", nil
	after, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("the JSON changed:\n before %s\n after  %s", before, after)
	}
	for _, key := range []string{`"privacy"`, `"picked"`, `"dropped"`, `"credential"`, `"send"`, `"picks"`, `"tenant_keys"`} {
		if bytes.Contains(after, []byte(key)) {
			t.Errorf("the JSON of a plain call holds %s: %s", key, after)
		}
	}
}

// TestTenantKeyChangeJSON: a tenant key's change, written by the store and answered by a dry run, names the key and
// never holds its sealed bytes.
func TestTenantKeyChangeJSON(t *testing.T) {
	k := TenantKey{ID: "tk_a", Project: "demo", Tenant: "acme", Vendor: "fake-a", Hint: "me-1", Verified: "ok",
		Mode: KeyModeExclusive, CreatedBy: "admin", Sealed: []byte("sealed-bytes")}
	if got := string(TenantKeyChangeJSON(k)); got != `{"id":"tk_a","tenant":"acme","vendor":"fake-a","hint":"me-1","verified":"ok","mode":"exclusive"}` {
		t.Errorf("TenantKeyChangeJSON = %s", got)
	}
	k.Privacy = &VendorPrivacy{Regions: []string{"eu"}}
	if got := string(TenantKeyChangeJSON(k)); !strings.HasSuffix(got, `"mode":"exclusive","privacy":{"regions":["eu"]}}`) {
		t.Errorf("TenantKeyChangeJSON with privacy = %s", got)
	}
}

// TestCheckKeyMode: fallback and exclusive pass, "" only where allowed; anything else is ErrInvalid, quoting at most
// 64 bytes of it.
func TestCheckKeyMode(t *testing.T) {
	for _, m := range []TenantKeyMode{KeyModeFallback, KeyModeExclusive} {
		if CheckKeyMode(m, false) != nil || CheckKeyMode(m, true) != nil {
			t.Errorf("%s refused", m)
		}
	}
	if CheckKeyMode("", true) != nil {
		t.Error(`"" refused where allowed`)
	}
	long := TenantKeyMode(strings.Repeat("x", 100))
	for _, c := range []struct {
		m     TenantKeyMode
		empty bool
		want  string
	}{
		{"", false, `mode must be fallback or exclusive, not ""`},
		{"Exclusive", true, `mode must be fallback or exclusive, not "Exclusive"`},
		{long, true, `mode must be fallback or exclusive, not "` + strings.Repeat("x", 64) + `"`},
	} {
		if err := CheckKeyMode(c.m, c.empty); !errors.Is(err, ErrInvalid) || err.Error() != c.want {
			t.Errorf("%.10q: %v, want %s", c.m, err, c.want)
		}
	}
}
