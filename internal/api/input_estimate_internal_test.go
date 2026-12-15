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

// TestInputEstimateRaw: a block bobr carries only as it came (Raw, with no text, image or document URL) counts all its
// JSON bytes: a document with a text source, a search result, redacted thinking. So does each request field bobr
// passes through (Extra). Media sent as base64 count nothing, as an image does: an input_audio or file part, a
// document with a base64 source, an image block bobr does not read. A part with text counts its text alone.
func TestInputEstimateRaw(t *testing.T) {
	b64 := strings.Repeat("QUJD", 25000) // 100,000 bytes of base64
	textDoc := json.RawMessage(`{"type":"document","source":{"type":"text","media_type":"text/plain","data":"` + strings.Repeat("d", 4000) + `"}}`)
	search := json.RawMessage(`{"type":"search_result","source":"https://example.com","title":"t","content":[{"type":"text","text":"` + strings.Repeat("s", 400) + `"}]}`)
	redacted := json.RawMessage(`{"type":"redacted_thinking","data":"` + strings.Repeat("r", 200) + `"}`)
	part := func(typ core.PartType, raw string) core.ContentPart {
		return core.ContentPart{Type: typ, Raw: json.RawMessage(raw)}
	}
	req := &core.Request{
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
			{Type: core.PartDocument, Raw: textDoc},
			{Type: "search_result", Raw: search},
			{Type: core.PartThinking, Raw: redacted},
			{Type: core.PartText, Text: strings.Repeat("u", 40), Raw: json.RawMessage(`{"type":"text","text":"` + strings.Repeat("u", 40) + `","x":1}`)},
			part("input_audio", `{"type":"input_audio","input_audio":{"data":"`+b64+`","format":"wav"}}`),
			part("file", `{"type":"file","file":{"file_data":"data:application/pdf;base64,`+b64+`","filename":"a.pdf"}}`),
			part(core.PartDocument, `{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"`+b64+`"}}`),
			part(core.PartImage, `{"type":"image","source":{"type":"file","file_id":"f_1","data":"`+b64+`"}}`),
			{Type: core.PartImage, ImageURL: "data:image/png;base64," + b64},
			{Type: core.PartDocument, DocumentURL: "https://example.com/a.pdf", Raw: json.RawMessage(`{"type":"file"}`)},
		}}},
		Extra: map[string]json.RawMessage{"documents": json.RawMessage(`["` + strings.Repeat("e", 398) + `"]`)},
	}
	// The text document, the search result, the redacted thinking, 40 text bytes, and the 402-byte extra.
	want := (len(textDoc) + len(search) + len(redacted) + 40 + 402 + 3) / 4
	if got := inputEstimate(req); got != want {
		t.Fatalf("inputEstimate = %d, want %d: base64 media count nothing", got, want)
	}
}

// TestInputEstimateVideoAndDataURLs: the video and audio parts of OpenAI-compatible vendors that take them
// (video_url, audio_url, input_video), which bobr carries only as they came, count nothing, as other media do. So does
// a part of any other type that holds a base64 data URL. A data URL written inside a text, with its quote escaped,
// is text and counts.
func TestInputEstimateVideoAndDataURLs(t *testing.T) {
	b64 := strings.Repeat("QUJD", 500000) // 2,000,000 bytes of base64
	part := func(typ core.PartType, raw string) core.ContentPart {
		return core.ContentPart{Type: typ, Raw: json.RawMessage(raw)}
	}
	quoted := `{"type":"document","source":{"type":"text","media_type":"text/plain","data":"an image as \"data:image/png;base64,QUJD\" in a page"}}`
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
		part("video_url", `{"type":"video_url","video_url":{"url":"data:video/mp4;base64,`+b64+`"}}`),
		part("audio_url", `{"type":"audio_url","audio_url":{"url":"https://example.com/a.wav"}}`),
		part("input_video", `{"type":"input_video","input_video":{"data":"`+b64+`","format":"mp4"}}`),
		part("x_media", `{"type":"x_media","x_media":{"url":"data:application/octet-stream;codec=x;base64,`+b64+`"}}`),
		part(core.PartDocument, quoted),
		{Type: core.PartText, Text: strings.Repeat("u", 40)},
	}}}}
	if got, want := inputEstimate(req), (len(quoted)+40+3)/4; got != want {
		t.Fatalf("inputEstimate = %d, want %d: the media count nothing, the quoted data URL counts as text", got, want)
	}
	for raw, want := range map[string]bool{
		`{"url":"data:image/png;base64,QUJD"}`:                        true,
		`"data:audio/wav;rate=16000;base64,QUJD"`:                     true,
		`{"text":"data:image/png;base64,QUJD"}`:                       true,  // a string that is one, whatever its key
		`{"text":"see \"data:image/png;base64,QUJD\""}`:               false, // inside a text
		`{"text":"see data:image/png;base64,QUJD"}`:                   false, // inside a text, unquoted
		`{"url":"data:text/plain,hello"}`:                             false, // not base64
		`{"url":"data:` + strings.Repeat("x", 300) + `;base64,QUJD"}`: false, // a media type past dataURLHead
	} {
		if got := hasBase64DataURL([]byte(raw)); got != want {
			t.Errorf("hasBase64DataURL(%.60s) = %v, want %v", raw, got, want)
		}
	}
}

// TestLeaveOut: a route goes without each entry the input estimate is over, keeping its tiers (an emptied one with no
// pool), a pool on a tier that keeps an entry, and the route's own slices unwritten. A route where no entry sets
// max_input_tokens, or none is over, is the route itself, and the former never makes the estimate.
func TestLeaveOut(t *testing.T) {
	limit := func(n int) *int { return &n }
	pool := &core.PoolSpec{Initial: 2}
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: strings.Repeat("w", 2000)}}}}}
	route := []core.Tier{
		{Pool: pool, Vendors: []core.RouteVendor{{Vendor: "a", MaxInputTokens: limit(100)}, {Vendor: "b", MaxInputTokens: limit(500)}}},
		{Pool: pool, Vendors: []core.RouteVendor{{Vendor: "c", MaxInputTokens: limit(499)}}},
		{Vendors: []core.RouteVendor{{Vendor: "d"}}},
	}
	kept, out, n := leaveOut(route, req, false)
	if n != 500 || len(out) != 2 || out[0].Vendor != "a" || out[1].Vendor != "c" {
		t.Fatalf("estimate %d, left out %+v", n, out)
	}
	if len(kept) != 3 || len(kept[0].Vendors) != 1 || kept[0].Vendors[0].Vendor != "b" || kept[0].Pool != pool ||
		len(kept[1].Vendors) != 0 || kept[1].Pool != nil || len(kept[2].Vendors) != 1 || kept[2].Vendors[0].Vendor != "d" {
		t.Fatalf("kept = %+v", kept)
	}
	if len(route[0].Vendors) != 2 || route[0].Vendors[0].Vendor != "a" || len(route[1].Vendors) != 1 {
		t.Fatalf("the route was written: %+v", route)
	}

	if kept, out, _ := leaveOut(route[:1], &core.Request{}, false); out != nil || &kept[0] != &route[0] {
		t.Fatalf("nothing over: kept %+v, left out %+v", kept, out)
	}
	plain := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "a"}}}, {Vendors: []core.RouteVendor{{Vendor: "b"}}}}
	if kept, out, n := leaveOut(plain, req, false); out != nil || n != 0 || &kept[0] != &plain[0] {
		t.Fatalf("no limit: kept %+v, left out %+v, estimate %d; want the route itself and no estimate made", kept, out, n)
	}

	// A call of another type, sized by the chat request it sends through chat: only a via chat entry is checked. An
	// entry that serves the type itself does not read that request, and a route whose only limit is on one is not
	// limited, so no estimate is made.
	mixed := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "a", MaxInputTokens: limit(100)},
		{Vendor: "b", Via: core.TypeChat, MaxInputTokens: limit(100)}, {Vendor: "c", Via: core.TypeChat}}}}
	kept, out, n = leaveOut(mixed, req, true)
	if n != 500 || len(out) != 1 || out[0].Vendor != "b" || len(kept[0].Vendors) != 2 || kept[0].Vendors[0].Vendor != "a" || kept[0].Vendors[1].Vendor != "c" {
		t.Fatalf("via chat: kept %+v, left out %+v, estimate %d; want b left out", kept, out, n)
	}
	if kept, out, n := leaveOut(mixed, req, false); len(out) != 2 || n != 500 || len(kept[0].Vendors) != 1 {
		t.Fatalf("a chat call: kept %+v, left out %+v; want a and b left out", kept, out)
	}
	native := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "a", MaxInputTokens: limit(100)}}}}
	if kept, out, n := leaveOut(native, req, true); out != nil || n != 0 || &kept[0] != &native[0] || inputLimited(native, true) {
		t.Fatalf("no via chat limit: kept %+v, left out %+v, estimate %d; want the route itself and no estimate made", kept, out, n)
	}
}
