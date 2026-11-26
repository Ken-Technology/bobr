// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// retentionTarget is an openai target with the given rules on its route vendor (nil: the adapter's defaults).
func retentionTarget(rules *core.PromptCacheRules) core.Target {
	return core.Target{Vendor: "fake-a", Adapter: "openai", VendorModel: "small-1",
		Route: core.RouteVendor{Vendor: "fake-a", PromptCacheRules: rules}}
}

// retentionLongRules are OpenAI's rules with a long lifetime of 24 hours.
func retentionLongRules() *core.PromptCacheRules {
	r := core.DefaultPromptCacheRules("openai")
	r.LongTTLSeconds = 86400
	return r
}

// retentionReq is a request whose system part carries a cache hint of ttl seconds.
func retentionReq(ttl int) *core.Request {
	return &core.Request{
		System:   []core.ContentPart{{Type: core.PartText, Text: "be brief", Cache: &core.CacheHint{TTLSeconds: ttl}}},
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}},
	}
}

// retentionField returns the body's prompt_cache_retention, and whether it is there.
func retentionField(t *testing.T, req *core.Request, tg core.Target) (any, bool) {
	t.Helper()
	b, err := EncodeRequest(req, tg)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(b, &body); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	v, ok := body["prompt_cache_retention"]
	return v, ok
}

func TestRetentionLongHint(t *testing.T) {
	if v, ok := retentionField(t, retentionReq(3600), retentionTarget(retentionLongRules())); !ok || v != "24h" {
		t.Fatalf("prompt_cache_retention %v (present %v), want 24h", v, ok)
	}

	// A long hint on a tool or a message part asks the same.
	tool := retentionReq(0)
	tool.System[0].Cache = nil
	tool.Tools = []core.Tool{{Name: "lookup", Cache: &core.CacheHint{TTLSeconds: 3600}}}
	if v, ok := retentionField(t, tool, retentionTarget(retentionLongRules())); !ok || v != "24h" {
		t.Fatalf("a tool hint: prompt_cache_retention %v (present %v), want 24h", v, ok)
	}
	msg := retentionReq(0)
	msg.System[0].Cache = nil
	msg.Messages[0].Content[0].Cache = &core.CacheHint{TTLSeconds: 301}
	if v, ok := retentionField(t, msg, retentionTarget(retentionLongRules())); !ok || v != "24h" {
		t.Fatalf("a message hint: prompt_cache_retention %v (present %v), want 24h", v, ok)
	}
}

func TestRetentionShortHint(t *testing.T) {
	if v, ok := retentionField(t, retentionReq(300), retentionTarget(retentionLongRules())); ok {
		t.Fatalf("a 300 s hint sent prompt_cache_retention %v", v)
	}
	plain := retentionReq(0)
	plain.System[0].Cache = nil
	if v, ok := retentionField(t, plain, retentionTarget(retentionLongRules())); ok {
		t.Fatalf("no hint sent prompt_cache_retention %v", v)
	}
}

func TestRetentionNoLongRules(t *testing.T) {
	if v, ok := retentionField(t, retentionReq(3600), retentionTarget(nil)); ok {
		t.Fatalf("the openai defaults sent prompt_cache_retention %v", v)
	}
}

func TestRetentionCallerWins(t *testing.T) {
	req := retentionReq(3600)
	req.Format = "openai"
	req.Extra = map[string]json.RawMessage{"prompt_cache_retention": json.RawMessage(`"in_memory"`)}
	if v, ok := retentionField(t, req, retentionTarget(retentionLongRules())); !ok || v != "in_memory" {
		t.Fatalf("prompt_cache_retention %v (present %v), want the caller's in_memory", v, ok)
	}

	// Extra of another format is not OpenAI's and is never written, so bobr's value goes out.
	req.Format = "anthropic"
	if v, ok := retentionField(t, req, retentionTarget(retentionLongRules())); !ok || v != "24h" {
		t.Fatalf("another format: prompt_cache_retention %v (present %v), want 24h", v, ok)
	}
}

// A privacy claim's own prompt_cache_retention (Target.ExtraBody) is never replaced by the long lifetime.
func TestRetentionPrivacyClaimWins(t *testing.T) {
	tg := retentionTarget(retentionLongRules())
	tg.ExtraBody = map[string]json.RawMessage{"prompt_cache_retention": json.RawMessage(`"in_memory"`)}
	if v, ok := retentionField(t, retentionReq(3600), tg); !ok || v != "in_memory" {
		t.Fatalf("prompt_cache_retention %v (present %v), want the privacy claim's in_memory", v, ok)
	}
}
