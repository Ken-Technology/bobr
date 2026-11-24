// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// vendorError decodes a vendor spec and returns its error text, "" when it is valid.
func vendorError(t *testing.T, spec string) string {
	t.Helper()
	_, err := DecodeSpec(KindVendor, json.RawMessage(spec))
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestAdaptersVendorValidate(t *testing.T) {
	var known []string
	for _, info := range ListAdapters() {
		known = append(known, info.Name)
	}
	const base = `"base_url":"https://api.example.com/v1"`
	many := map[string]string{}
	for i := range 17 {
		many[fmt.Sprintf("p%d", i)] = "1"
	}
	manyJSON, _ := json.Marshal(many)

	for _, c := range []struct {
		name, spec string
		want       string // the problem; "" means valid
	}{
		// 1. The adapter must be registered.
		{"unknown adapter", `{"adapter":"nope",` + base + `}`,
			`adapter: unknown adapter "nope"; known: ` + strings.Join(known, ", ")},
		{"registered test adapter", `{"adapter":"testeval",` + base + `}`, ""},

		// 2. The default key header comes from AdapterInfo.KeyHeader.
		{"anthropic key in headers", `{"adapter":"anthropic",` + base + `,"headers":{"X-Api-Key":"k"}}`,
			"headers: must not set X-Api-Key, which carries the vendor key"},
		{"openai key in headers", `{"adapter":"openai",` + base + `,"headers":{"authorization":"Bearer k"}}`,
			"headers: must not set authorization, which carries the vendor key"},
		{"xi-api-key in headers", `{"adapter":"testxi",` + base + `,"headers":{"xi-api-key":"k"}}`,
			"headers: must not set xi-api-key, which carries the vendor key"},
		{"authorization is free when the key header is another", `{"adapter":"testxi",` + base + `,"headers":{"Authorization":"Basic x"}}`, ""},

		// 3. The auth mode.
		{"header auth", `{"adapter":"openai",` + base + `,"auth":"header","key_header":"api-key"}`, ""},
		{"unknown auth mode", `{"adapter":"openai",` + base + `,"auth":"kerberos"}`, `auth: unknown auth mode "kerberos"`},
		{"auth the adapter does not sign with", `{"adapter":"openai",` + base + `,"auth":"aws_sigv4","region":"us-east-1"}`,
			"auth: adapter openai does not sign with aws_sigv4"},
		{"sigv4", `{"adapter":"testcloud",` + base + `,"auth":"aws_sigv4","region":"us-east-1","service":"bedrock"}`, ""},
		{"key_header with sigv4", `{"adapter":"testcloud",` + base + `,"auth":"aws_sigv4","region":"us-east-1","key_header":"api-key"}`,
			"key_header: only the header auth mode sends a key header"},
		// A signing mode owns Authorization, whatever header the adapter's key goes in.
		{"Authorization with a service account", `{"adapter":"testgoogle",` + base + `,"auth":"google_service_account","headers":{"authorization":"Bearer t"}}`,
			"headers: must not set authorization: auth google_service_account signs the request with it"},
		{"Authorization with sigv4", `{"adapter":"testcloud",` + base + `,"auth":"aws_sigv4","region":"us-east-1","headers":{"Authorization":"x"}}`,
			"headers: must not set Authorization: auth aws_sigv4 signs the request with it"},
		{"Authorization is free in header mode when the key header is another", `{"adapter":"testgoogle",` + base + `,"headers":{"Authorization":"Basic x"}}`, ""},

		// 4. Region, service and project.
		{"bad region", `{"adapter":"testcloud",` + base + `,"auth":"aws_sigv4","region":"US-East-1"}`,
			`region: must be 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit, got "US-East-1"`},
		{"region starting with -", `{"adapter":"testcloud",` + base + `,"auth":"aws_sigv4","region":"-east"}`, `region: must be 1 to 64`},
		{"region of 65 characters", `{"adapter":"testcloud",` + base + `,"auth":"aws_sigv4","region":"` + strings.Repeat("a", 65) + `"}`, `region: must be 1 to 64`},
		{"bad service", `{"adapter":"testcloud",` + base + `,"auth":"aws_sigv4","region":"us-east-1","service":"bed rock"}`, `service: must be 1 to 64`},
		{"bad project", `{"adapter":"testcloud",` + base + `,"auth":"google_service_account","project":"_p"}`, `project: must be 1 to 64`},
		{"sigv4 needs a region", `{"adapter":"testcloud",` + base + `,"auth":"aws_sigv4"}`, "region: is required with auth aws_sigv4"},
		{"vertex needs a region", `{"adapter":"testcloud",` + base + `,"platform":"vertex"}`, "region: is required with platform vertex"},
		{"service without sigv4", `{"adapter":"testcloud",` + base + `,"service":"bedrock"}`, "service: is only for auth aws_sigv4"},
		{"project without vertex or a service account", `{"adapter":"testcloud",` + base + `,"project":"p1"}`,
			"project: is only for platform vertex or auth google_service_account"},
		{"project with vertex", `{"adapter":"testcloud",` + base + `,"platform":"vertex","region":"us-central1","project":"p1"}`, ""},
		{"project with a service account", `{"adapter":"testcloud",` + base + `,"auth":"google_service_account","project":"p1"}`, ""},

		// 5. The platform.
		{"bad platform", `{"adapter":"testcloud",` + base + `,"platform":"azure"}`, `platform: must be ai_studio or vertex, got "azure"`},
		{"ai_studio", `{"adapter":"testcloud",` + base + `,"platform":"ai_studio"}`, ""},

		// 6. Query parameters.
		{"query", `{"adapter":"openai",` + base + `,"query":{"api-version":"2024-10-21","Mode_1.x":""}}`, ""},
		{"17 query parameters", `{"adapter":"openai",` + base + `,"query":` + string(manyJSON) + `}`, "query: at most 16 parameters"},
		{"bad query name", `{"adapter":"openai",` + base + `,"query":{"a b":"1"}}`, `query: "a b" is not a parameter name`},
		{"query name of 65 characters", `{"adapter":"openai",` + base + `,"query":{"` + strings.Repeat("a", 65) + `":"1"}}`, "is not a parameter name"},
		{"long query value", `{"adapter":"openai",` + base + `,"query":{"v":"` + strings.Repeat("a", 257) + `"}}`,
			"query.v: must be at most 256 bytes with no control characters"},
		{"query value with a control character", `{"adapter":"openai",` + base + `,"query":{"v":"a\nb"}}`,
			"query.v: must be at most 256 bytes with no control characters"},

		// 7. The dialect.
		{"dialect on openai", `{"adapter":"openai",` + base + `,"dialect":{"thinking":"enable_thinking","stream_usage":"none"}}`, ""},
		{"dialect on anthropic", `{"adapter":"anthropic",` + base + `,"dialect":{"thinking":"reasoning"}}`, "dialect: adapter anthropic takes no dialect"},

		// 8. Mapping and samples only on mapped.
		{"mapping on openai", `{"adapter":"openai",` + base + `,"mapping":{"chat":{"path":"/x","request":"req","response":"resp"}}}`,
			"mapping: only the mapped adapter takes a mapping"},
		{"samples on openai", `{"adapter":"openai",` + base + `,"samples":[{"type":"chat","request":{},"response":{}}]}`,
			"samples: only the mapped adapter takes samples"},

		// 9. The adapter's own check, after the shared checks pass.
		{"check passes", `{"adapter":"testcheck","base_url":"https://api.example.com/v2"}`, ""},
		{"check fails", `{"adapter":"testcheck",` + base + `}`, "base_url: the testcheck host serves /v2 only; query.v: must be 2"},
		{"openai refuses platform", `{"adapter":"openai",` + base + `,"platform":"ai_studio"}`, "platform: the openai adapter takes no platform"},
		{"openai refuses region", `{"adapter":"openai",` + base + `,"region":"eu-west-1"}`, "region: the openai adapter takes no region"},
		{"anthropic refuses ai_studio", `{"adapter":"anthropic",` + base + `,"platform":"ai_studio"}`, "platform: the anthropic adapter takes no platform ai_studio"},
		{"anthropic on vertex", `{"adapter":"anthropic",` + base + `,"platform":"vertex","region":"us-east5"}`, ""},
	} {
		got := vendorError(t, c.spec)
		switch {
		case c.want == "" && got != "":
			t.Errorf("%s: %s", c.name, got)
		case c.want != "" && !strings.Contains(got, c.want):
			t.Errorf("%s: error %q, want one holding %q", c.name, got, c.want)
		}
	}

	// The check's text appears as it is, after the kind's prefix, as the only problem.
	if got := vendorError(t, `{"adapter":"testcheck",`+base+`}`); got != "invalid vendor spec: base_url: the testcheck host serves /v2 only; query.v: must be 2" {
		t.Errorf("check text = %q", got)
	}
	// The check does not run while a shared check fails.
	before := testCheckCalls.Load()
	got := vendorError(t, `{"adapter":"testcheck",`+base+`,"key_ref":"Bad Ref"}`)
	if testCheckCalls.Load() != before || strings.Contains(got, "testcheck host") || !strings.Contains(got, "key_ref") {
		t.Errorf("a spec that fails a shared check ran the adapter's check: %q", got)
	}
	// Nor does the openai check: an auth problem hides the platform one.
	if got := vendorError(t, `{"adapter":"openai",`+base+`,"platform":"ai_studio","auth":"kerberos"}`); strings.Contains(got, "takes no platform") {
		t.Errorf("openai's check ran after a shared problem: %q", got)
	}

	// The core adapters' checks, called directly.
	openai, _ := LookupAdapter("openai")
	err := openai.Check(VendorSpec{Platform: "vertex", Region: "r", Service: "s", Project: "p"})
	if err == nil || err.Error() != "platform: the openai adapter takes no platform; region: the openai adapter takes no region; "+
		"service: the openai adapter takes no service; project: the openai adapter takes no project" {
		t.Errorf("openai check = %v", err)
	}
	if err := openai.Check(VendorSpec{}); err != nil {
		t.Errorf("openai check of a plain spec = %v", err)
	}
	anthropic, _ := LookupAdapter("anthropic")
	if err := anthropic.Check(VendorSpec{Service: "bedrock"}); err == nil || err.Error() != "service: the anthropic adapter takes no service" {
		t.Errorf("anthropic check of a service = %v", err)
	}
}

func TestAdaptersCapabilitiesAndRoute(t *testing.T) {
	model := func(caps, rv string) string {
		return `{"types":["chat"],"capabilities":` + caps + `,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"` + rv + `}]}]}`
	}
	for _, c := range []struct {
		name, spec, want string
	}{
		{"budgets", model(`{"thinking_levels":["low","high"],"thinking_budgets":{"low":0,"high":1000000}}`, ""), ""},
		{"budgets need levels", model(`{"thinking_budgets":{"low":1024}}`, ""), "capabilities.thinking_budgets: needs thinking_levels"},
		{"a budget for a level not in the levels", model(`{"thinking_levels":["low"],"thinking_budgets":{"high":1024}}`, ""),
			"capabilities.thinking_budgets.high: level high is not in thinking_levels"},
		{"a negative budget", model(`{"thinking_levels":["low"],"thinking_budgets":{"low":-1}}`, ""),
			"capabilities.thinking_budgets.low: must be from 0 to 1000000"},
		{"a budget over the cap", model(`{"thinking_levels":["low"],"thinking_budgets":{"low":1000001}}`, ""),
			"capabilities.thinking_budgets.low: must be from 0 to 1000000"},
		{"a route vendor's budgets", model(`{}`, `,"capabilities":{"thinking_budgets":{"low":1}}`),
			"route[0].vendors[0].capabilities.thinking_budgets: needs thinking_levels"},
		{"via chat", model(`{}`, `,"via":"chat"`), ""},
		{"via ocr", model(`{}`, `,"via":"ocr"`), `route[0].vendors[0].via: must be chat, got "ocr"`},
	} {
		_, err := DecodeSpec(KindModel, json.RawMessage(c.spec))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v, want one holding %q", c.name, err, c.want)
		}
	}

	for days, ok := range map[int]bool{-1: false, 0: true, 30: true, 3650: true, 3651: false} {
		_, err := DecodeSpec(KindSettings, json.RawMessage(fmt.Sprintf(`{"verdict_days":%d}`, days)))
		if ok != (err == nil) || (!ok && !strings.Contains(err.Error(), "verdict_days: must be from 0 to 3650")) {
			t.Errorf("verdict_days %d: %v", days, err)
		}
	}
}

// An object that sets none of the new fields marshals as it did before this workstream, so config hashes and
// exports do not change.
func TestAdaptersUnsetFieldsKeepJSON(t *testing.T) {
	for _, c := range []struct {
		name  string
		value any
		want  string
	}{
		{"VendorSpec", VendorSpec{Adapter: "openai", BaseURL: "https://api.example.com/v1", KeyRef: "k", KeyHeader: "api-key",
			Headers: map[string]string{"h": "v"}, MaxTokensField: "max_completion_tokens"},
			`{"adapter":"openai","base_url":"https://api.example.com/v1","key_ref":"k","key_header":"api-key","headers":{"h":"v"},"max_tokens_field":"max_completion_tokens"}`},
		{"empty VendorSpec", VendorSpec{}, `{"adapter":"","base_url":""}`},
		{"ModelSpec", ModelSpec{Types: []OperationType{TypeChat},
			Capabilities: Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingLow}, MaxOutputTokens: 100},
			Price:        Price{Input: 1, Output: 2, PerUnit: 0.5, UnitKind: UnitSecond, AsOf: "2026-11-01"},
			Route: []Tier{{Vendors: []RouteVendor{{Vendor: "v1", VendorModel: "x", Price: &Price{Input: 1},
				Capabilities: &Capabilities{Tools: true}, TimeoutMS: 100}}}}},
			`{"types":["chat"],"capabilities":{"thinking_levels":["low"],"max_output_tokens":100},` +
				`"price":{"input":1,"output":2,"per_unit":0.5,"unit_kind":"second","as_of":"2026-11-01"},` +
				`"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","price":{"input":1},"capabilities":{"tools":true},"timeout_ms":100}]}]}`},
		{"ModelSpec with no price or capabilities", ModelSpec{Types: []OperationType{TypeChat},
			Route: []Tier{{Vendors: []RouteVendor{{Vendor: "v1", VendorModel: "x"}}}}},
			`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`},
		{"SettingsSpec", SettingsSpec{CaptureDays: 7, Members: map[string]Role4Key{"@example.com": RoleRead}},
			`{"capture_days":7,"members":{"@example.com":"read"}}`},
		{"empty SettingsSpec", SettingsSpec{}, `{}`},
		{"ContentPart", ContentPart{Type: PartImage, ImageURL: "https://example.com/a.png"}, `{"type":"image","image_url":"https://example.com/a.png"}`},
		{"Usage", Usage{InputTokens: 1, OutputTokens: 2, Units: 3, UnitKind: UnitSecond},
			`{"input_tokens":1,"cache_read_tokens":0,"cache_write_tokens":0,"cache_write_long_tokens":0,"reasoning_tokens":0,"output_tokens":2,"units":3,"unit_kind":"second"}`},
	} {
		got, err := json.Marshal(c.value)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}
}
