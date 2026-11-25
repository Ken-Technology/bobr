// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestApplyLegacy(t *testing.T) {
	end := okEnd()
	failed := okRow("0195f0a8-7c3e-7000-8000-000000000002", 1)
	failed.Status, failed.Usage = "error", core.Usage{}
	end.Rows[0].Attempt, end.Rows[0].FellBack = 2, true
	end.Rows = append([]core.CallRow{failed}, end.Rows...)
	spans := BuildSpans(end, SpanInput{Vendors: testVendors})
	callBefore := len(spans[0].Attributes)
	applyLegacy(spans)

	withUsage := attrsOf(spans[2])
	wantAttrs(t, "attempt with usage", withUsage, map[string]any{
		"gen_ai.system":                  "example_ai",
		"gen_ai.usage.prompt_tokens":     withUsage["gen_ai.usage.input_tokens"],
		"gen_ai.usage.completion_tokens": withUsage["gen_ai.usage.output_tokens"],
	})
	if withUsage["gen_ai.usage.prompt_tokens"] != int64(50) || withUsage["gen_ai.usage.completion_tokens"] != int64(10) {
		t.Errorf("older usage: %v, %v", withUsage["gen_ai.usage.prompt_tokens"], withUsage["gen_ai.usage.completion_tokens"])
	}
	wantAttrs(t, "attempt without usage", attrsOf(spans[1]), map[string]any{
		"gen_ai.system":                  "example_ai",
		"gen_ai.usage.prompt_tokens":     nil,
		"gen_ai.usage.completion_tokens": nil,
	})
	call := attrsOf(spans[0])
	if len(spans[0].Attributes) != callBefore || call["gen_ai.system"] != nil {
		t.Errorf("the call span got %d attributes", len(spans[0].Attributes)-callBefore)
	}
	noUsage(t, "call span", call)

	// The new value is its own copy: changing the current one leaves the older one as it was.
	for _, kv := range spans[2].Attributes {
		if kv.Key == "gen_ai.provider.name" {
			kv.Value.Value = nil
		}
	}
	if attrsOf(spans[2])["gen_ai.system"] != "example_ai" {
		t.Error("gen_ai.system shares its value with gen_ai.provider.name")
	}
	applyLegacy(spans[:1]) // a call span alone: nothing to do, no panic
}
