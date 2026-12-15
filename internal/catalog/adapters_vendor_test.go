// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The vendor add flags of the adapters workstream build the spec; a malformed --query or --dialect is refused.
func TestAdaptersVendorAddFlags(t *testing.T) {
	add := mustFind(t, "vendor", "add")
	v := Values{"name": "judge-a", "adapter": "openai", "base-url": "https://judge.example.com/v1",
		"auth": "aws_sigv4", "platform": "vertex", "region": "eu-west-1", "service": "bedrock", "project": "proj-1",
		"query":   []string{"api-version=2026-01-01", "tier=a=b"},
		"dialect": []string{"thinking=enable_thinking", "stream_usage=none", "cost_field=openrouter", "image_options=provider_options", "image_api=chat", "image_inputs=url"}}
	req, err := add.Prepare(v)
	if err != nil {
		t.Fatal(err)
	}
	body, ok := req.Body.(map[string]any)
	if !ok {
		t.Fatalf("body %T", req.Body)
	}
	want := core.VendorSpec{Adapter: "openai", BaseURL: "https://judge.example.com/v1", KeyRef: "judge-a",
		Auth: "aws_sigv4", Platform: "vertex", Region: "eu-west-1", Service: "bedrock", Project: "proj-1",
		Query:   map[string]string{"api-version": "2026-01-01", "tier": "a=b"},
		Dialect: &core.Dialect{Thinking: "enable_thinking", StreamUsage: "none", CostField: "openrouter", ImageOptions: "provider_options", ImageAPI: "chat", ImageInputs: "url"}}
	if got := body["spec"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("spec:\ngot  %+v\nwant %+v", got, want)
	}

	for _, tc := range []struct {
		flag, value, msg string
	}{
		{"query", "x", `--query "x": want name=value`},
		{"query", "=v", `--query "=v": want name=value`},
		{"dialect", "speed=fast", `--dialect "speed=fast": want thinking=, stream_usage=, cost_field=, image_options=, image_api= or image_inputs=`},
		{"dialect", "thinking", `--dialect "thinking": want thinking=, stream_usage=, cost_field=, image_options=, image_api= or image_inputs=`},
	} {
		v := Values{"name": "judge-a", "adapter": "openai", "base-url": "x", tc.flag: []string{tc.value}}
		if _, err := add.Prepare(v); err == nil || err.Error() != tc.msg {
			t.Errorf("--%s %s: %v, want %s", tc.flag, tc.value, err, tc.msg)
		}
	}
}
