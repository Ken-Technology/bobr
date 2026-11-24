// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/hex"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestValidName(t *testing.T) {
	for _, s := range []string{"a", "0", "chat.summarize", "my_op-2", "a.b_c-d", strings.Repeat("a", 128)} {
		if !ValidName(s) {
			t.Errorf("ValidName(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "-a", ".a", "_a", "A", "aB", "a b", "a/b", "a:b", "é", strings.Repeat("a", 129)} {
		if ValidName(s) {
			t.Errorf("ValidName(%q) = true, want false", s)
		}
	}
}

func TestDecodeSpec(t *testing.T) {
	const (
		vendor   = `{"adapter":"openai","base_url":"https://api.example.com/v1"}`
		model    = `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"vm-1"}]}]}`
		op       = `{"group":"g1","type":"chat"}`
		override = `{"tenant":"t1","operation":"op1","settings":{"max_tokens":10}}`
	)
	tests := []struct {
		name    string
		kind    Kind
		spec    string
		wantErr string // "" means valid
	}{
		// Every kind decodes into its own struct.
		{"vendor ok", KindVendor, vendor, ""},
		{"vendor anthropic http", KindVendor, `{"adapter":"anthropic","base_url":"http://localhost:9000","key_ref":"k","headers":{"h":"v"}}`, ""},
		{"model ok", KindModel, model, ""},
		{"group ok", KindGroup, `{"settings":{"model":"m1","thinking":"low"},"owners":["a@example.com"]}`, ""},
		{"group empty", KindGroup, `{}`, ""},
		{"operation ok", KindOperation, op, ""},
		{"override ok", KindOverride, override, ""},
		{"settings ok", KindSettings, `{"defaults":{"model":"m1"},"change_webhook_url":"https://example.com/hook","capture_days":7}`, ""},

		// Decoding.
		{"unknown kind", Kind("prompt"), `{}`, "unknown kind"},
		{"unknown field", KindVendor, `{"adapter":"openai","base_url":"https://x.example","extra":1}`, "unknown field"},
		{"unknown nested field", KindGroup, `{"settings":{"modle":"m1"}}`, "unknown field"},
		{"not an object", KindGroup, `[]`, "JSON object"},
		{"null", KindGroup, `null`, "JSON object"},
		{"empty", KindGroup, ``, "JSON object"},
		{"trailing data", KindGroup, `{} {}`, "after the JSON object"},
		{"wrong type", KindOperation, `{"group":"g1","type":"chat","variants":"a"}`, "cannot unmarshal"},

		// Vendor: adapter in {openai, anthropic} and an http(s) base_url.
		{"vendor bad adapter", KindVendor, `{"adapter":"gemini","base_url":"https://x.example"}`, "adapter"},
		{"vendor no adapter", KindVendor, `{"base_url":"https://x.example"}`, "adapter"},
		{"vendor no base_url", KindVendor, `{"adapter":"openai"}`, "base_url"},
		{"vendor ftp base_url", KindVendor, `{"adapter":"openai","base_url":"ftp://x.example"}`, "base_url"},
		{"vendor relative base_url", KindVendor, `{"adapter":"openai","base_url":"/v1"}`, "base_url"},

		// Vendor: key_ref is a secret name, key_header a header name, headers never carry the key, max_tokens_field.
		{"vendor key_ref ok", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_ref":"openai.key-1"}`, ""},
		{"vendor bad key_ref", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_ref":"Open AI"}`, "key_ref"},
		{"vendor key_header ok", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_header":"api-key","headers":{"X-Region":"eu"}}`, ""},
		{"vendor bad key_header", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_header":"api key"}`, "key_header"},
		{"vendor bad header name", KindVendor, `{"adapter":"openai","base_url":"https://x.example","headers":{"a b":"v"}}`, "headers"},
		{"vendor key in headers", KindVendor, `{"adapter":"openai","base_url":"https://x.example","headers":{"authorization":"Bearer k"}}`, "carries the vendor key"},
		{"vendor key_header in headers", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_header":"api-key","headers":{"Api-Key":"k"}}`, "carries the vendor key"},
		{"vendor authorization header with key_header", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_header":"api-key","headers":{"Authorization":"Basic x"}}`, ""},
		// The anthropic adapter's default key header is x-api-key, not Authorization.
		{"vendor anthropic key in headers", KindVendor, `{"adapter":"anthropic","base_url":"https://x.example","headers":{"X-Api-Key":"k"}}`, "carries the vendor key"},
		{"vendor anthropic authorization header", KindVendor, `{"adapter":"anthropic","base_url":"https://x.example","headers":{"Authorization":"Basic x"}}`, ""},
		{"vendor anthropic key_header", KindVendor, `{"adapter":"anthropic","base_url":"https://x.example","key_header":"api-key","headers":{"x-api-key":"v"}}`, ""},
		{"vendor openai x-api-key header", KindVendor, `{"adapter":"openai","base_url":"https://x.example","headers":{"x-api-key":"v"}}`, ""},
		{"vendor max_completion_tokens", KindVendor, `{"adapter":"openai","base_url":"https://x.example","max_tokens_field":"max_completion_tokens"}`, ""},
		{"vendor max_tokens_field spelled out", KindVendor, `{"adapter":"openai","base_url":"https://x.example","max_tokens_field":"max_tokens"}`, "max_tokens_field"},
		{"vendor bad max_tokens_field", KindVendor, `{"adapter":"openai","base_url":"https://x.example","max_tokens_field":"max_output_tokens"}`, "max_tokens_field"},
		{"vendor anthropic max_completion_tokens", KindVendor, `{"adapter":"anthropic","base_url":"https://x.example","max_tokens_field":"max_completion_tokens"}`, "max_tokens_field"},

		// Model: at least one type, at least one tier with one vendor, weights >= 0.
		{"model no types", KindModel, `{"types":[],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "types"},
		{"model unknown type", KindModel, `{"types":["poem"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "unknown type"},
		{"model no route", KindModel, `{"types":["chat"]}`, "route"},
		{"model empty tier", KindModel, `{"types":["chat"],"route":[{"vendors":[]}]}`, "needs at least one vendor"},
		{"model negative weight", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","weight":-1}]}]}`, "weight"},
		{"model zero weight", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","weight":0}]}]}`, ""},
		{"model no vendor name", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor_model":"x"}]}]}`, "vendor"},
		{"model no vendor_model", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1"}]}]}`, "vendor_model"},
		{"model bad follow", KindModel, `{"follow":"newest","types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "follow"},
		{"model bad capability level", KindModel, `{"types":["chat"],"capabilities":{"thinking_levels":["huge"]},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "thinking_levels"},
		{"model negative price", KindModel, `{"types":["chat"],"price":{"input":-1},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "price"},
		{"model negative limits", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","limits":{"rpm":-1}}]}]}`, "limits"},
		{"model on ok", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"timeout":"retry"}}]}]}`, ""},
		{"model on unknown kind", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"oops":"retry"}}]}]}`, "unknown error kind"},
		{"model on unknown action", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"timeout":"panic"}}]}]}`, "unknown action"},

		// Operation: group and a known type; unique variant names, weights >= 0, sum > 0.
		{"operation no group", KindOperation, `{"type":"chat"}`, "group"},
		{"operation bad group name", KindOperation, `{"group":"G 1","type":"chat"}`, "group"},
		{"operation no type", KindOperation, `{"group":"g1"}`, "type"},
		{"operation unknown type", KindOperation, `{"group":"g1","type":"poem"}`, "unknown type"},
		{"operation variants ok", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":90},{"name":"b","weight":10}]}`, ""},
		{"operation variant zero weight", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":100},{"name":"b","weight":0}]}`, ""},
		{"operation duplicate variant", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":1},{"name":"a","weight":1}]}`, "duplicate"},
		{"operation unnamed variant", KindOperation, `{"group":"g1","type":"chat","variants":[{"weight":1}]}`, "name"},
		{"operation negative variant weight", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":2},{"name":"b","weight":-1}]}`, "weight"},
		{"operation variant weights sum 0", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":0}]}`, "more than 0"},

		// Override: exactly one of operation and group, at least one of tenant and entity.
		{"override group and entity", KindOverride, `{"entity":"e1","group":"g1","settings":{}}`, ""},
		{"override both targets", KindOverride, `{"tenant":"t1","operation":"op1","group":"g1","settings":{}}`, "exactly one"},
		{"override no target", KindOverride, `{"tenant":"t1","settings":{}}`, "exactly one"},
		{"override no tenant or entity", KindOverride, `{"operation":"op1","settings":{}}`, "tenant"},

		// Thinking must be on the ladder or empty, at every level.
		{"thinking empty", KindOperation, `{"group":"g1","type":"chat","settings":{"thinking":""}}`, ""},
		{"thinking max", KindOperation, `{"group":"g1","type":"chat","settings":{"thinking":"max"}}`, ""},
		{"thinking bad in operation", KindOperation, `{"group":"g1","type":"chat","settings":{"thinking":"extreme"}}`, "thinking"},
		{"thinking bad in variant", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":1,"settings":{"thinking":"High"}}]}`, "thinking"},
		{"thinking bad in group", KindGroup, `{"settings":{"thinking":"extreme"}}`, "thinking"},
		{"thinking bad in override", KindOverride, `{"tenant":"t1","group":"g1","settings":{"thinking":"extreme"}}`, "thinking"},
		{"thinking bad in settings", KindSettings, `{"defaults":{"thinking":"extreme"}}`, "thinking"},

		// Other settings checks.
		{"settings bad model name", KindGroup, `{"settings":{"model":"Not A Name"}}`, "model"},
		{"settings negative max_tokens", KindGroup, `{"settings":{"max_tokens":-1}}`, "max_tokens"},
		{"settings negative temperature", KindGroup, `{"settings":{"temperature":-0.1}}`, "temperature"},
		{"settings prompt without name", KindGroup, `{"settings":{"prompt":{"label":"prod"}}}`, "prompt.name"},
		{"settings negative cache ttl", KindGroup, `{"settings":{"cache":{"response":true,"ttl_seconds":-1}}}`, "ttl_seconds"},
		{"settings bad webhook", KindSettings, `{"change_webhook_url":"not a url"}`, "change_webhook_url"},
		{"settings webhook secret ok", KindSettings, `{"change_webhook_url":"https://example.com/hook","webhook_secret_ref":"hook.key"}`, ""},
		{"settings bad webhook secret", KindSettings, `{"webhook_secret_ref":"Hook Key"}`, "webhook_secret_ref"},
		{"settings negative capture_days", KindSettings, `{"capture_days":-1}`, "capture_days"},

		// Settings members: a lowercase email or @domain, and a role of read, change or admin.
		{"members ok", KindSettings, `{"members":{"ana@example.com":"admin","@example.com":"read","bo.b+x@mail.example.org":"change"}}`, ""},
		{"members uppercase email", KindSettings, `{"members":{"Ana@example.com":"read"}}`, "members"},
		{"members no at", KindSettings, `{"members":{"example.com":"read"}}`, "members"},
		{"members bad domain", KindSettings, `{"members":{"@localhost":"read"}}`, "members"},
		{"members two ats", KindSettings, `{"members":{"a@b@example.com":"read"}}`, "members"},
		{"members space", KindSettings, `{"members":{"a b@example.com":"read"}}`, "members"},
		{"members call role", KindSettings, `{"members":{"@example.com":"call"}}`, "role"},
		{"members unknown role", KindSettings, `{"members":{"@example.com":"owner"}}`, "role"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeSpec(tc.kind, json.RawMessage(tc.spec))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("DecodeSpec: %v", err)
				}
				if got == nil {
					t.Fatal("DecodeSpec returned nil with no error")
				}
				return
			}
			if err == nil {
				t.Fatalf("DecodeSpec = %#v, want an error containing %q", got, tc.wantErr)
			}
			if got != nil {
				t.Errorf("DecodeSpec returned %#v with an error", got)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestDecodeSpecTypes(t *testing.T) {
	cases := map[Kind]struct {
		spec string
		want any
	}{
		KindVendor:    {`{"adapter":"openai","base_url":"https://x.example"}`, &VendorSpec{Adapter: "openai", BaseURL: "https://x.example"}},
		KindModel:     {`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, &ModelSpec{Types: []OperationType{TypeChat}, Route: []Tier{{Vendors: []RouteVendor{{Vendor: "v1", VendorModel: "x"}}}}}},
		KindGroup:     {`{"owners":["o"]}`, &GroupSpec{Owners: []string{"o"}}},
		KindOperation: {`{"group":"g1","type":"embedding"}`, &OperationSpec{Group: "g1", Type: TypeEmbedding}},
		KindOverride:  {`{"tenant":"t","group":"g1","settings":{"max_tokens":5}}`, &OverrideSpec{Tenant: "t", Group: "g1", Settings: Settings{MaxTokens: 5}}},
		KindSettings:  {`{"capture_days":3}`, &SettingsSpec{CaptureDays: 3}},
	}
	for _, kind := range AllKinds {
		tc, ok := cases[kind]
		if !ok {
			t.Fatalf("no case for kind %s", kind)
		}
		got, err := DecodeSpec(kind, json.RawMessage(tc.spec))
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %#v, want %#v", kind, got, tc.want)
		}
	}
}

func TestDecodeSpecListsEveryProblem(t *testing.T) {
	_, err := DecodeSpec(KindVendor, json.RawMessage(`{"adapter":"x","base_url":"y"}`))
	if err == nil || !strings.Contains(err.Error(), "adapter") || !strings.Contains(err.Error(), "base_url") {
		t.Fatalf("error %v should name adapter and base_url", err)
	}
}

func TestAuditKindsAreNotObjectKinds(t *testing.T) {
	for _, k := range []Kind{KindKey, KindSecret} {
		if slices.Contains(AllKinds, k) {
			t.Errorf("AllKinds holds %s; export and apply must skip it", k)
		}
		if _, err := DecodeSpec(k, json.RawMessage(`{}`)); err == nil {
			t.Errorf("DecodeSpec(%s) succeeded; it is not an object kind", k)
		}
	}
}

func TestCaptureOn(t *testing.T) {
	no := false
	tests := []struct {
		sensitive bool
		capture   *bool
		want      bool
	}{
		{false, nil, true},
		{false, &yes, true},
		{false, &no, false},
		{true, nil, false},
		{true, &yes, false},
	}
	for _, tc := range tests {
		r := &Resolved{Sensitive: tc.sensitive, Settings: Settings{Capture: tc.capture}}
		if got := r.CaptureOn(); got != tc.want {
			t.Errorf("sensitive=%v capture=%v: CaptureOn() = %v, want %v", tc.sensitive, tc.capture, got, tc.want)
		}
	}
}

func TestDefaultActionsCoverEveryErrorKind(t *testing.T) {
	kinds := []ErrorKind{ErrRateLimit, ErrServer, ErrTimeout, ErrEmptyOutput, ErrBadOutput, ErrBilling,
		ErrRefused, ErrAuth, ErrBadRequest, ErrCanceled, ErrCircuitOpen, ErrLimited}
	if len(DefaultActions) != len(kinds) {
		t.Errorf("DefaultActions has %d kinds, want %d", len(DefaultActions), len(kinds))
	}
	for _, k := range kinds {
		if _, ok := DefaultActions[k]; !ok {
			t.Errorf("DefaultActions has no action for %s", k)
		}
	}
}

func TestVendorErrorMessage(t *testing.T) {
	var err error = &VendorError{Kind: ErrRateLimit, HTTPStatus: 429, Message: "slow down"}
	if got, want := err.Error(), "vendor error: rate_limit (HTTP 429): slow down"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	err = &VendorError{Kind: ErrTimeout}
	if got, want := err.Error(), "vendor error: timeout"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

var uuidV7 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	prev := ""
	for i := 0; i < 1000; i++ {
		id := NewID()
		if !uuidV7.MatchString(id) {
			t.Fatalf("NewID() = %q, not a UUIDv7", id)
		}
		if seen[id] {
			t.Fatalf("NewID() repeated %q", id)
		}
		seen[id] = true
		// The first 15 hex digits hold the time, down to 1/4096 ms.
		if prefix := strings.ReplaceAll(id, "-", "")[:16]; prefix[:12]+prefix[13:] < prev {
			t.Fatalf("NewID() went back in time: %q after %q", id, prev)
		} else {
			prev = prefix[:12] + prefix[13:]
		}
	}
}

func TestNewIDTime(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 7, 500_000_000, time.UTC)
	id := newID(at)
	ms := at.UnixMilli()
	want := []byte{byte(ms >> 40), byte(ms >> 32), byte(ms >> 24), byte(ms >> 16), byte(ms >> 8), byte(ms)}
	if got := strings.ReplaceAll(id, "-", "")[:12]; got != hex.EncodeToString(want) {
		t.Errorf("time bits = %s, want %x", got, want)
	}
	if newID(at) >= newID(at.Add(time.Microsecond)) {
		t.Error("an ID made 1µs later does not sort after")
	}
}
