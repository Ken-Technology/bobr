// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestTokenTally: a letter, a white space byte or a byte beyond ASCII is a quarter token, other ASCII half a token, a
// digit a whole token, and so is each letter of a word that holds a digit. The count rounds up.
func TestTokenTally(t *testing.T) {
	for _, c := range []struct {
		text string
		want int
	}{
		{"", 0},
		{"a", 1},           // 1 quarter
		{"hello world", 3}, // 10 letters and a space: 11 quarters
		{"Hi, Jo.", 3},     // 4 letters, a space, 2 marks: 9 quarters
		{"id 7f3a", 5},     // 2 letters, a space, then a word with digits: 4 tokens; 19 quarters
		{"2026-12-15", 9},  // 8 digits and 2 dashes: 36 quarters
		{"café", 2},        // 3 letters and the 2 bytes of é: 5 quarters
		{`{"a":1}`, 4},     // 5 marks, a letter, a digit: 15 quarters
		{strings.Repeat("word ", 400), 500},
	} {
		var tt tokenTally
		tt.text(c.text)
		if got := tt.tokens(); got != c.want {
			t.Errorf("text %.40q = %d tokens, want %d", c.text, got, c.want)
		}
	}
}

// TestTokenTallyJSON: a JSON text counts as the text it holds. A string's escapes count as the characters they stand
// for, white space between values counts nothing, and a string that is a base64 data URL counts its quotes alone. A
// data URL inside a longer string is text, and a text that is not valid JSON still counts.
func TestTokenTallyJSON(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want int
	}{
		{`{"t":"a\u0026b"}`, 5},                       // & is one mark: 19 quarters, where the text as written is 42
		{`{ "a" : "x\ny" }`, 5},                       // the spaces between values count nothing; \n is one space: 18 quarters
		{`{"u":"data:image/png;base64,QUJDRA=="}`, 4}, // the data URL counts its quotes: 15 quarters
		{`"\u00e9"`, 2},                               // é, 2 bytes, between quotes: 6 quarters
		{`"\ud83d\ude00"`, 3},                         // a pair of surrogates, 3 quarters each: 10 quarters
		{`"a\"b"`, 2},                                 // the escaped quote is one mark: 8 quarters
		{`"abc`, 2},                                   // does not close: a quote and 3 letters
		{`{"t":"see \"data:image/png;base64,QUJD\""}`, 18}, // a data URL inside a text counts as text: 71 quarters
	} {
		var tt tokenTally
		tt.json([]byte(c.raw))
		if got := tt.tokens(); got != c.want {
			t.Errorf("json %s = %d tokens, want %d", c.raw, got, c.want)
		}
	}
	var asText, asJSON tokenTally
	asText.text(`{"t":"a\u0026b"}`)
	asJSON.json([]byte(`{"t":"a\u0026b"}`))
	if asText.tokens() != 11 || asJSON.tokens() != 5 {
		t.Fatalf("as written %d, as JSON %d: want 11 and 5", asText.tokens(), asJSON.tokens())
	}
}

// TestInputEstimateSamples: on the samples in testdata, counted by six tokenizers, the estimate stays at or above
// what each of five common tokenizers counts (OpenAI's cl100k and o200k, Llama 3, Qwen 2.5, DeepSeek V3), for JSON
// and prose alike, and above bytes/4 on every JSON sample. It is at most 1.6 times their count on JSON and 1.2 times
// on English prose. Mistral 7B v0.1's small vocabulary counts more than the estimate on some JSON, at most 1.15 times
// it, which is why limits keep headroom.
func TestInputEstimateSamples(t *testing.T) {
	raw, err := os.ReadFile("testdata/input_estimate_samples.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples []struct {
		Name   string         `json:"name"`
		Kind   string         `json:"kind"`
		Text   string         `json:"text"`
		Tokens map[string]int `json:"tokens"`
	}
	if err := json.Unmarshal(raw, &samples); err != nil {
		t.Fatal(err)
	}
	common := []string{"cl100k", "o200k", "llama-3", "qwen2.5", "deepseek-v3"}
	for _, s := range samples {
		var tt tokenTally
		tt.text(s.Text)
		n := tt.tokens()
		most := 0
		for _, k := range common {
			c, ok := s.Tokens[k]
			if !ok {
				t.Fatalf("%s: no %s count", s.Name, k)
			}
			if n < c {
				t.Errorf("%s: estimate %d, under %s's %d", s.Name, n, k, c)
			}
			most = max(most, c)
		}
		limit := 1.2
		if s.Kind == "json" {
			limit = 1.6
			if bytes4 := (len(s.Text) + 3) / 4; n <= bytes4 {
				t.Errorf("%s: estimate %d, not above bytes/4 (%d)", s.Name, n, bytes4)
			}
		}
		if float64(n) > limit*float64(most) {
			t.Errorf("%s (%s): estimate %d, over %.1f times the largest common count %d", s.Name, s.Kind, n, limit, most)
		}
		if m := s.Tokens["mistral-7b-v0.1"]; float64(m) > 1.15*float64(n) {
			t.Errorf("%s: Mistral 7B counts %d, over 1.15 times the estimate %d", s.Name, m, n)
		}
	}
	if len(samples) < 8 {
		t.Fatalf("%d samples, want the whole file", len(samples))
	}
}

// TestInputEstimate: a chat request's estimate counts every text the vendor reads, where the budgets' inputTokens
// counts the text parts alone. Images and documents add nothing.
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
	// In quarter tokens: 40 + 40 text and 20 thinking; the tool call's name 6 and its arguments 49 (7 marks, 35
	// letters); the tool result 400; the tool's name 6, description 34 and schema 24 (8 marks, 10 letters); the
	// response format's schema 24. 643 quarters, 160.75 tokens, rounded up.
	if got := inputEstimate(req); got != 161 {
		t.Fatalf("inputEstimate = %d, want 161", got)
	}
	if got := inputTokens(req); got != 20 {
		t.Fatalf("inputTokens = %d, want 20: the budgets' estimate is unchanged", got)
	}
	if got := inputEstimate(&core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{text("a")}}}}); got != 1 {
		t.Fatalf("one letter = %d tokens, want 1", got)
	}
	if got := inputEstimate(&core.Request{}); got != 0 {
		t.Fatalf("empty request = %d tokens, want 0", got)
	}
}

// TestInputEstimateRaw: a block bobr carries only as it came (Raw, with no text, image or document URL) counts as the
// JSON it is: a document with a text source, a search result, redacted thinking. So does each request field bobr
// passes through (Extra). Media sent as base64 count nothing, as an image does: an input_audio or file part, a
// document with a base64 source, an image block bobr does not read. A part with text counts its text alone.
func TestInputEstimateRaw(t *testing.T) {
	b64 := strings.Repeat("QUJD", 25000) // 100,000 bytes of base64
	textDoc := json.RawMessage(`{"type":"document","source":{"type":"text","media_type":"text/plain","data":"` + strings.Repeat("d", 4000) + `"}}`)
	search := json.RawMessage(`{"type":"search_result","source":"https://example.com","title":"t","content":[{"type":"text","text":"` + strings.Repeat("s", 400) + `"}]}`)
	redacted := json.RawMessage(`{"type":"redacted_thinking","data":"` + strings.Repeat("r", 200) + `"}`)
	extra := json.RawMessage(`["` + strings.Repeat("e", 398) + `"]`)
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
		Extra: map[string]json.RawMessage{"documents": extra},
	}
	// The text document, the search result, the redacted thinking, 40 text letters, and the extra.
	var want tokenTally
	want.json(textDoc)
	want.json(search)
	want.json(redacted)
	want.text(strings.Repeat("u", 40))
	want.json(extra)
	if got, w := inputEstimate(req), want.tokens(); got != w || w < 1250 || w > 1500 {
		t.Fatalf("inputEstimate = %d, want %d (1,250 to 1,500): base64 media count nothing", got, w)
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
	var want tokenTally
	want.json([]byte(quoted))
	want.text(strings.Repeat("u", 40))
	if got, w := inputEstimate(req), want.tokens(); got != w || w > 100 {
		t.Fatalf("inputEstimate = %d, want %d (at most 100): the media count nothing, the quoted data URL counts as text", got, w)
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

// TestFilterRoute: a route goes without each entry a filter leaves out, keeping its tiers (an emptied one with no
// pool), a pool on a tier that keeps an entry, and the route's own slices unwritten. With no entry left out it is the
// route itself. The filter sees each entry with its tier.
func TestFilterRoute(t *testing.T) {
	pool := &core.PoolSpec{Initial: 2}
	route := []core.Tier{
		{Pool: pool, Vendors: []core.RouteVendor{{Vendor: "a"}, {Vendor: "b"}}},
		{Pool: pool, Vendors: []core.RouteVendor{{Vendor: "c"}}},
		{Vendors: []core.RouteVendor{{Vendor: "d"}}},
	}
	var seen []string
	kept, out := filterRoute(context.Background(), route, func(_ context.Context, tier int, rv core.RouteVendor) bool {
		seen = append(seen, rv.Vendor+string(rune('0'+tier)))
		return rv.Vendor == "a" || rv.Vendor == "c"
	})
	if strings.Join(seen, ",") != "a0,b0,c1,d2" || len(out) != 2 || out[0].Vendor != "a" || out[1].Vendor != "c" {
		t.Fatalf("seen %v, left out %+v", seen, out)
	}
	if len(kept) != 3 || len(kept[0].Vendors) != 1 || kept[0].Vendors[0].Vendor != "b" || kept[0].Pool != pool ||
		len(kept[1].Vendors) != 0 || kept[1].Pool != nil || len(kept[2].Vendors) != 1 || kept[2].Vendors[0].Vendor != "d" {
		t.Fatalf("kept = %+v", kept)
	}
	if len(route[0].Vendors) != 2 || route[0].Vendors[0].Vendor != "a" || len(route[1].Vendors) != 1 {
		t.Fatalf("the route was written: %+v", route)
	}
	none := func(context.Context, int, core.RouteVendor) bool { return false }
	if kept, out := filterRoute(context.Background(), route, none); out != nil || &kept[0] != &route[0] {
		t.Fatalf("nothing left out: kept %+v, left out %+v", kept, out)
	}
}

// stubAdapter is an adapter that only names itself, for the input limit's targets.
type stubAdapter struct {
	core.Adapter
	name string
}

func (s stubAdapter) Name() string { return s.name }

// TestInputLimit: the max_input_tokens filter. A chat call is estimated once, from its request, at every entry. A
// call Do makes is estimated at each entry that sets the field, with that entry's target and adapter, so entries
// that send different bodies get their own estimates; an entry it cannot estimate, or whose vendor has no adapter
// built, stays. With no entry that sets the field, or no way to estimate, there is no filter and nothing is
// estimated. The note groups entries by estimate, and the refusal names the range.
func TestInputLimit(t *testing.T) {
	limit := func(n int) *int { return &n }
	a := &API{p: Parts{Adapters: map[string]core.Adapter{"wire": stubAdapter{name: "wire"}, "mapped": stubAdapter{name: "mapped"}}}}
	snap := &core.Snapshot{Project: "p", Vendors: map[string]core.VendorSpec{
		"w": {Adapter: "wire"}, "m": {Adapter: "mapped"}, "c": {Adapter: "mapped"}, "x": {Adapter: "unbuilt"}}}
	route := []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "w", VendorModel: "w1", MaxInputTokens: limit(100)}, {Vendor: "m", VendorModel: "m1", MaxInputTokens: limit(100)}}},
		{Vendors: []core.RouteVendor{{Vendor: "c", VendorModel: "c1", Via: core.TypeChat, MaxInputTokens: limit(100)}, {Vendor: "x", VendorModel: "x1", MaxInputTokens: limit(1)}}},
		{Vendors: []core.RouteVendor{{Vendor: "w", VendorModel: "w2", MaxInputTokens: limit(500)}, {Vendor: "m", VendorModel: "plain"}}},
	}
	rs := &core.Resolved{ModelName: "judge", Model: core.ModelSpec{Route: route}}
	var asked []string
	size := func(_ context.Context, ad core.Adapter, tg core.Target) (int, bool) {
		asked = append(asked, ad.Name()+":"+tg.VendorModel)
		switch {
		case tg.Via == core.TypeChat:
			return 300, true
		case ad.Name() == "wire":
			return 200, true
		}
		return 0, false // the mapped vendor cannot say
	}
	f, ok := a.inputLimit(snap, rs, nil, size)
	if !ok {
		t.Fatal("no filter for a route with limits")
	}
	kept, out := filterRoute(context.Background(), route, f.leaves)
	if strings.Join(asked, ",") != "wire:w1,mapped:m1,mapped:c1,wire:w2" {
		t.Fatalf("estimated at %v; want each entry that sets the field and has an adapter, with its target", asked)
	}
	if len(out) != 2 || out[0].VendorModel != "w1" || out[1].VendorModel != "c1" || len(kept[0].Vendors) != 1 || len(kept[1].Vendors) != 1 {
		t.Fatalf("left out %+v, kept %+v", out, kept)
	}
	res := &CallResult{}
	if err := f.left(res, out, false); err != nil || res.overInput || len(res.LeftOut) != 2 ||
		res.leftOut != "left out for an input of about 200 tokens: w w1 (max_input_tokens 100); about 300 tokens: c c1 (max_input_tokens 100)" {
		t.Fatalf("left: err %v, over %v, LeftOut %+v, note %q", err, res.overInput, res.LeftOut, res.leftOut)
	}
	if err := f.left(&CallResult{}, out, true); err == nil || err.Kind != core.ErrContextLength ||
		err.Message != "bobr: the input is about 200 to 300 tokens, over every route entry's max_input_tokens" {
		t.Fatalf("last: %v", err)
	}

	// A chat call: one estimate, from the request, at every entry; size is never asked.
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: strings.Repeat("word ", 400)}}}}}
	asked = nil
	f, _ = a.inputLimit(snap, rs, req, size)
	_, out = filterRoute(context.Background(), route, f.leaves)
	res = &CallResult{}
	if err := f.left(res, out, true); len(asked) != 0 || len(out) != 4 || err.Message != "bobr: the input is about 500 tokens, over every route entry's max_input_tokens" ||
		!strings.HasPrefix(res.leftOut, "left out for an input of about 500 tokens: w w1 (max_input_tokens 100), m m1 (max_input_tokens 100), ") ||
		strings.Contains(res.leftOut, ";") || !res.overInput {
		t.Fatalf("chat: asked %v, left out %d, err %v, note %q", asked, len(out), err, res.leftOut)
	}

	// No limit anywhere, or no request and no size: no filter, nothing estimated.
	plain := &core.Resolved{ModelName: "judge", Model: core.ModelSpec{Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "w"}}}}}}
	if _, ok := a.inputLimit(snap, plain, req, size); ok || len(asked) != 0 {
		t.Fatal("a filter for a route with no limit")
	}
	if _, ok := a.inputLimit(snap, rs, nil, nil); ok {
		t.Fatal("a filter for a call it cannot estimate")
	}
	if fs := a.routeFilters(snap, plain, req, size); len(fs) != 0 {
		t.Fatalf("%d filters for a route with no rule they read", len(fs))
	}
}

// TestChatInputSize: a call Do makes that sends one chat request everywhere is estimated once, whatever the entry.
func TestChatInputSize(t *testing.T) {
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: strings.Repeat("word ", 40)}}}}}
	size := ChatInputSize(req)
	for _, tg := range []core.Target{{Vendor: "a"}, {Vendor: "b", Via: core.TypeChat}} {
		if n, ok := size(context.Background(), nil, tg); n != 50 || !ok {
			t.Fatalf("%s: %d %v, want 50", tg.Vendor, n, ok)
		}
	}
}
