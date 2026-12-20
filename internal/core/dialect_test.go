// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAdaptersDialect(t *testing.T) {
	vendor := &Dialect{Thinking: DialectReasoning, StreamUsage: DialectAlways, ImageOptions: DialectTopLevel}
	route := &Dialect{Thinking: DialectNone, CostField: DialectOpenRouter, ImageOptions: DialectProviderOptions, ImageAPI: DialectChat}
	for _, c := range []struct {
		name          string
		vendor, route *Dialect
		want          Dialect
	}{
		{"both nil", nil, nil, Dialect{}},
		{"vendor only", vendor, nil, *vendor},
		{"route only", nil, route, *route},
		{"route fields win, vendor fills the rest", vendor, route,
			Dialect{Thinking: DialectNone, StreamUsage: DialectAlways, CostField: DialectOpenRouter, ImageOptions: DialectProviderOptions, ImageAPI: DialectChat}},
		{"a route vendor's image_api over the vendor's", &Dialect{ImageAPI: DialectImages}, &Dialect{ImageAPI: DialectChat}, Dialect{ImageAPI: DialectChat}},
		{"a vendor's image_api when the route vendor sets none", &Dialect{ImageAPI: DialectChat}, &Dialect{Thinking: DialectNone},
			Dialect{Thinking: DialectNone, ImageAPI: DialectChat}},
		{"an empty route dialect keeps the vendor's", vendor, &Dialect{}, *vendor},
		{"a route vendor's image_inputs over the vendor's", &Dialect{ImageInputs: DialectImageURL}, &Dialect{ImageInputs: DialectURL},
			Dialect{ImageInputs: DialectURL}},
		{"a vendor's image_inputs when the route vendor sets none", &Dialect{ImageInputs: DialectURL}, &Dialect{Thinking: DialectNone},
			Dialect{Thinking: DialectNone, ImageInputs: DialectURL}},
		{"a route vendor's speed over a vendor with none", &Dialect{Thinking: DialectReasoning}, &Dialect{Speed: DialectProviderOptions},
			Dialect{Thinking: DialectReasoning, Speed: DialectProviderOptions}},
		{"a vendor's speed when the route vendor sets none", &Dialect{Speed: DialectProviderOptions}, &Dialect{Thinking: DialectNone},
			Dialect{Thinking: DialectNone, Speed: DialectProviderOptions}},
		{"a vendor's upstream when the route vendor sets none", &Dialect{Upstream: DialectStream}, &Dialect{Thinking: DialectNone},
			Dialect{Thinking: DialectNone, Upstream: DialectStream}},
		{"a route vendor's as_asked over a vendor's stream", &Dialect{Upstream: DialectStream}, &Dialect{Upstream: DialectAsAsked},
			Dialect{Upstream: DialectAsAsked}},
	} {
		if got := MergeDialect(c.vendor, c.route); got != c.want {
			t.Errorf("%s: MergeDialect = %+v, want %+v", c.name, got, c.want)
		}
	}
	if *vendor != (Dialect{Thinking: DialectReasoning, StreamUsage: DialectAlways, ImageOptions: DialectTopLevel}) {
		t.Errorf("MergeDialect changed its input: %+v", *vendor)
	}

	for thinking, toggle := range map[string]bool{
		"": false, DialectReasoningEffort: false, DialectReasoning: false, DialectNone: false,
		DialectThinkingType: true, DialectEnableThinking: true, DialectChatTemplateKwargs: true,
	} {
		if got := (Dialect{Thinking: thinking}).ThinkingToggle(); got != toggle {
			t.Errorf("ThinkingToggle(%q) = %v, want %v", thinking, got, toggle)
		}
	}

	valid := []string{
		`{"thinking":"reasoning_effort","stream_usage":"include_usage","cost_field":"openrouter"}`,
		`{"thinking":"reasoning","stream_usage":"always"}`,
		`{"thinking":"thinking_type","stream_usage":"none"}`,
		`{"thinking":"enable_thinking"}`,
		`{"thinking":"chat_template_kwargs"}`,
		`{"thinking":"none"}`,
		`{"image_options":"top_level"}`,
		`{"image_options":"provider_options"}`,
		`{"image_options":""}`,
		`{"image_api":""}`,
		`{"image_api":"images"}`,
		`{"image_api":"chat","image_options":"provider_options"}`,
		`{"image_inputs":""}`,
		`{"image_inputs":"image_url"}`,
		`{"image_inputs":"url"}`,
		`{"speed":"provider_options"}`,
		`{"speed":""}`,
		`{"upstream":"stream"}`,
		`{"upstream":"as_asked"}`,
		`{"upstream":""}`,
		`{}`,
	}
	invalid := map[string]string{
		`{"thinking":"budget"}`:            `.thinking: must be reasoning_effort, reasoning, thinking_type, enable_thinking, chat_template_kwargs or none, got "budget"`,
		`{"stream_usage":"sometimes"}`:     `.stream_usage: must be include_usage, always or none, got "sometimes"`,
		`{"cost_field":"litellm"}`:         `.cost_field: must be openrouter, got "litellm"`,
		`{"image_options":"nested"}`:       `.image_options: must be top_level or provider_options, got "nested"`,
		`{"image_api":"chat_completions"}`: `.image_api: must be images or chat, got "chat_completions"`,
		`{"image_inputs":"file_id"}`:       `.image_inputs: must be image_url or url, got "file_id"`,
		`{"speed":"top_level"}`:            `.speed: must be provider_options, got "top_level"`,
		`{"upstream":"batch"}`:             `.upstream: must be as_asked or stream, got "batch"`,
	}
	vendorSpec := func(d string) string {
		return `{"adapter":"openai","base_url":"https://api.example.com/v1","dialect":` + d + `}`
	}
	modelSpec := func(d string) string {
		return `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","dialect":` + d + `}]}]}`
	}
	for _, d := range valid {
		if _, err := DecodeSpec(KindVendor, json.RawMessage(vendorSpec(d))); err != nil {
			t.Errorf("vendor dialect %s: %v", d, err)
		}
		if _, err := DecodeSpec(KindModel, json.RawMessage(modelSpec(d))); err != nil {
			t.Errorf("route vendor dialect %s: %v", d, err)
		}
	}
	for d, want := range invalid {
		if _, err := DecodeSpec(KindVendor, json.RawMessage(vendorSpec(d))); err == nil || !strings.Contains(err.Error(), "dialect"+want) {
			t.Errorf("vendor dialect %s: error %v, want one holding %q", d, err, "dialect"+want)
		}
		field := "route[0].vendors[0].dialect"
		if _, err := DecodeSpec(KindModel, json.RawMessage(modelSpec(d))); err == nil || !strings.Contains(err.Error(), field+want) {
			t.Errorf("route vendor dialect %s: error %v, want one holding %q", d, err, field+want)
		}
	}

	// A dialect on an adapter that reads none is refused; a route vendor's is checked with the vendor, by the store.
	anthropic := `{"adapter":"anthropic","base_url":"https://api.example.com","dialect":{"thinking":"reasoning"}}`
	if _, err := DecodeSpec(KindVendor, json.RawMessage(anthropic)); err == nil || !strings.Contains(err.Error(), "dialect: adapter anthropic takes no dialect") {
		t.Errorf("a dialect on anthropic: %v", err)
	}
}
