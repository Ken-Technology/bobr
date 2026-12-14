// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestInputEstimate: max_input_tokens counts every text the vendor reads, at 4 bytes a token rounded up, where the
// budgets' inputTokens counts the text parts alone. Images and documents add nothing.
func TestInputEstimate(t *testing.T) {
	text := func(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }
	req := &core.Request{
		System: []core.ContentPart{text(strings.Repeat("s", 40))},
		Messages: []core.Message{
			{Role: core.RoleUser, Content: []core.ContentPart{text(strings.Repeat("u", 40)),
				{Type: core.PartImage, ImageURL: "data:image/png;base64," + strings.Repeat("A", 4000)},
				{Type: core.PartDocument, DocumentURL: "https://example.com/a.pdf", Filename: "a.pdf"}}},
			{Role: core.RoleAssistant, Content: []core.ContentPart{{Type: core.PartThinking, Text: strings.Repeat("t", 20), Signature: strings.Repeat("x", 400)}},
				ToolCalls: []core.ToolCall{{ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{"q":"` + strings.Repeat("a", 34) + `"}`)}}},
			{Role: core.RoleTool, ToolCallID: "call_1", Content: []core.ContentPart{{Type: core.PartToolResult, ToolCallID: "call_1", Text: strings.Repeat("r", 400)}}},
		},
		Tools:          []core.Tool{{Name: "lookup", Description: strings.Repeat("d", 34), Schema: json.RawMessage(`{"type":"object"}`)}},
		ResponseFormat: &core.ResponseFormat{Type: "json_schema", Name: "out", Schema: json.RawMessage(`{"type":"string"}`)},
	}
	// 40 + 40 text, 20 thinking, 6 + 42 for the tool call, 400 tool result, 6 + 34 + 17 for the tool, 17 for the
	// schema: 622 bytes, 155.5 tokens, rounded up.
	if got := inputEstimate(req); got != 156 {
		t.Fatalf("inputEstimate = %d, want 156", got)
	}
	if got := inputTokens(req); got != 20 {
		t.Fatalf("inputTokens = %d, want 20: the budgets' estimate is unchanged", got)
	}
	if got := inputEstimate(&core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{text("a")}}}}); got != 1 {
		t.Fatalf("one byte = %d tokens, want 1", got)
	}
	if got := inputEstimate(&core.Request{}); got != 0 {
		t.Fatalf("empty request = %d tokens, want 0", got)
	}
}
