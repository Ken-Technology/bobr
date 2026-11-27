// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// TextWords splits on anything but letters and digits, lowercases, keeps scripts whole, skips media tokens and
// reads only the first TextMaxSide bytes.
func TestTextWords(t *testing.T) {
	for in, want := range map[string]string{
		"Order_ID 1234, Ships!": "order id 1234 ships",
		"Größe":                 "größe",
		"注文番号":                  "注文番号",
		"see @@@bobrMedia:type=image/png|id=abc123|source=base64_data_uri@@@ here": "see here",
		"a @@@langfuseMedia:type=image/jpeg|id=x9|source=bytes@@@ b":               "a b",
		"":        "",
		"!!! ...": "",
	} {
		if got := strings.Join(traces.TextWords(in), " "); got != want {
			t.Errorf("TextWords(%q) = %q, want %q", in, got, want)
		}
	}

	// 300 KiB: the first 256 KiB are words "aaaa", then a marker word that must not be read.
	head := strings.Repeat("aaa ", core.TextMaxSide/4)
	words := traces.TextWords(head + strings.Repeat("zzz ", 11<<10))
	if len(words) != core.TextMaxSide/4 || slices.Contains(words, "zzz") {
		t.Fatalf("%d words, zzz read %v; want %d words of the first 256 KiB", len(words), slices.Contains(words, "zzz"), core.TextMaxSide/4)
	}
	// A cut inside a character ends at the character before it.
	cut := strings.Repeat("a", core.TextMaxSide-1) + "é" + " tail"
	if w := traces.TextWords(cut); len(w) != 1 || len(w[0]) != core.TextMaxSide-1 {
		t.Fatalf("cut inside é: %d words, the first %d bytes", len(w), len(w[0]))
	}
}

// SpanSideText reads a side in the shape task 44 stores (a text attribute that is valid JSON is kept as JSON):
// its strings and numbers, and the keys nested in its values, never the attribute names, booleans or nulls.
func TestSpanSideText(t *testing.T) {
	got := traces.SpanSideText([]byte(`{"gen_ai.tool.call.arguments":{"order_id":98765,"carrier":"wallaroo","rush":true},` +
		`"bobr.output":4242,"x":null}`))
	if got != "order_id\n98765\ncarrier\nwallaroo\nrush\n4242\n" {
		t.Errorf("tool side: %q", got)
	}
	nested := traces.SpanSideText([]byte(`{"a":{"b":["first",{"c":"second"}],"d":true},"e":[1.5,"third"],"f":null}`))
	if nested != "b\nfirst\nc\nsecond\nd\n1.5\nthird\n" {
		t.Errorf("nested: %q", nested)
	}
	out := traces.SpanSideText([]byte(`{"status_message":"refund not allowed","exceptions":[{"type":"PermissionDenied",` +
		`"message":"refund not allowed for order 1234","time":"2026-01-01T00:00:00Z"}],"truncated":true}`))
	if !strings.Contains(out, "refund not allowed for order 1234") || !strings.Contains(out, "PermissionDenied") ||
		strings.Contains(out, "exceptions") || strings.Contains(out, "message\n") || strings.Contains(out, "type") ||
		strings.Contains(out, "status_message") || strings.Contains(out, "true") {
		t.Errorf("output side: %q", out)
	}
	if got := traces.SpanSideText([]byte(`not json`)); got != "" {
		t.Errorf("not JSON: %q", got)
	}
}

// CallSidesText answers every text of a model call on its side.
func TestCallSidesText(t *testing.T) {
	req, _ := json.Marshal(core.Request{
		System: []core.ContentPart{{Type: core.PartText, Text: "You are kind"}},
		Messages: []core.Message{
			{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Where is parcel quokka?"},
				{Type: core.PartImage, ImageURL: "https://img.example/never"}}},
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "c1", Name: "track", Arguments: json.RawMessage(`"{\"parcel\":\"wombat\"}"`)}}},
			{Role: core.RoleTool, ToolCallID: "c1", Content: []core.ContentPart{{Type: core.PartToolResult, Text: "in transit numbat"}}},
		},
	})
	resp, _ := json.Marshal(core.Response{
		Content:   []core.ContentPart{{Type: core.PartText, Text: "It ships today"}},
		ToolCalls: []core.ToolCall{{ID: "c2", Name: "notify_user", Arguments: json.RawMessage(`{"channel":"email"}`)}},
	})
	in, out := traces.CallSidesText(req, resp)
	for _, w := range []string{"You are kind", "Where is parcel quokka?", "wombat", "in transit numbat"} {
		if !strings.Contains(in, w) {
			t.Errorf("input %q lacks %q", in, w)
		}
	}
	for _, w := range []string{"It ships today", "notify_user", "email"} {
		if !strings.Contains(out, w) {
			t.Errorf("output %q lacks %q", out, w)
		}
	}
	if strings.Contains(in, "img.example") || strings.Contains(in, "ships") || strings.Contains(out, "quokka") {
		t.Errorf("a text on the wrong side: %q / %q", in, out)
	}
	if in, out := traces.CallSidesText([]byte("nope"), []byte("{")); in != "" || out != "" {
		t.Errorf("not JSON: %q %q", in, out)
	}
}
