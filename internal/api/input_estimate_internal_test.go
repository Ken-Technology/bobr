// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestTokenTally: each kind of character and word counts by its rule, and every word is at least a whole token, with
// the space before it. The count rounds up.
func TestTokenTally(t *testing.T) {
	for _, c := range []struct {
		text string
		want int
	}{
		{"", 0},
		{"a", 1},                   // a word: 4 quarters
		{"hello world", 3},         // 5 letters, a space, then 5 letters after the space: 11 quarters
		{"Hi, Jo.", 4},             // a word, a mark, a space, a word after it, a mark: 4+4+1+3+4 = 16 quarters
		{"id 7f3a", 6},             // a word, a space, then a word with digits, a token a character: 4+1+16 = 21 quarters
		{"2026-12-15", 10},         // 8 digits and 2 dashes, a token each: 40 quarters
		{`{"a":1}`, 5},             // the runs {" ": and }, a word, a digit: 4+4+4+4+4 = 20 quarters
		{"VAT", 2},                 // a letter, then 2 capitals at half a token: 5 quarters
		{"luchtvaartindustrie", 7}, // 10 letters at a quarter token, then 9 at half: 28 quarters
		{"automotive", 3},          // 10 letters, none past longWord: 10 quarters
		{"aXbY", 5},                // 4 letters, 2 capitals after a lower-case letter at 2 tokens each: 4+2+12 = 18 quarters
		{"a\n\nb", 4},              // a word, a line break, a second one as white space, a word: 4+4+1+4 = 13 quarters
		{"x||y", 3},                // a word, a run of 2 marks, a word: 12 quarters
		{"café", 3},                // 3 letters at half a token and an accented one at a whole: 10 quarters
		{"zespół", 4},              // 4 letters at half and 2 accented at a whole: 16 quarters
		{"Москва", 3},              // 6 Cyrillic letters at half a token: 12 quarters
		{"Αθήνα", 7},               // 5 Greek letters at 1.25 tokens: 25 quarters
		{"東京", 3},                  // 2 Han characters at 1.25 tokens: 10 quarters
		{"a — b", 4},               // a word, a space, a 3-byte dash at half a token a byte, a space, a word: 4+1+6+1+3 = 15 quarters
		{strings.Repeat("word ", 400), 500},
	} {
		var tt tokenTally
		tt.text(c.text)
		if got := tt.tokens(); got != c.want {
			t.Errorf("text %.40q = %d tokens, want %d", c.text, got, c.want)
		}
	}
}

// TestKindOf: the kind kindOf reads from a range's bounds is the kind Unicode's tables give, for every character
// beyond ASCII.
func TestKindOf(t *testing.T) {
	for r := rune(utf8.RuneSelf); r <= unicode.MaxRune; r++ {
		if got, want := kindOf(r), kindByTable(r); got != want {
			t.Errorf("kindOf(%U) = %d, want %d", r, got, want)
		}
	}
}

// TestTokenTallyJSON: a JSON text counts as the text it holds, whatever its layout. A string's escapes count as the
// characters they stand for, white space between values counts nothing and does not end a run of punctuation, and a
// string that is a base64 data URL counts its quotes alone. A data URL inside a longer string is text, and a text that
// is not valid JSON still counts.
func TestTokenTallyJSON(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want int
	}{
		// & is one mark: 4+4+6+4+4+4+4 = 30 quarters, where the text as written is 50
		{`{"t":"a\u0026b"}`, 8},
		// as {"a":"x\ny"}: the runs {" ":" and "} and 3 words, and \n a line break: 30 quarters
		{`{ "a" : "x\ny" }`, 8},
		{`{"u":"data:image/png;base64,QUJDRA=="}`, 5}, // the data URL counts its quotes, in the runs ":"" and }: 18 quarters
		{`"\u00e9"`, 3},                               // é, an accented word, between quotes: 12 quarters
		{`"\ud83d\ude00"`, 4},                         // a pair of surrogates, one 4-byte character: 16 quarters
		{`"a\"b"`, 5},                                 // the escaped quote is one mark: 20 quarters
		{`"abc`, 2},                                   // does not close: a quote and a word
		{`{"t":"see \"data:image/png;base64,QUJD\""}`, 23}, // a data URL inside a text counts as text: 89 quarters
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
	if asText.tokens() != 13 || asJSON.tokens() != 8 {
		t.Fatalf("as written %d, as JSON %d: want 13 and 8", asText.tokens(), asJSON.tokens())
	}
	compact := jsonEstimate([]byte(`{"a":[1,2],"b":{"c":"d"}}`))
	pretty := jsonEstimate([]byte("{\n  \"a\": [\n    1,\n    2\n  ],\n  \"b\": {\n    \"c\": \"d\"\n  }\n}"))
	if compact != pretty {
		t.Fatalf("compact %d, pretty %d: the layout counts nothing", compact, pretty)
	}
}

// TestInputEstimateSamples: on the samples in testdata, each with its count by six tokenizers, the estimate stays at
// or above what each of five common tokenizers counts (OpenAI's cl100k and o200k, Llama 3, Qwen 2.5, DeepSeek V3):
// JSON, ids, code, a table, CSV, lists, and prose, emails, CRM records and evaluation bodies in English and 16 other
// languages, from Polish, Dutch and Finnish to Greek, Chinese, Hindi and Arabic. Finnish text outside JSON is the
// exception (underCount): its words of plain letters, short ones and names included, split into pieces of about three
// letters, and weighing every such word that finely would over-count English prose by more than about 1.3 times. On a
// JSON sample the evaluation body's estimate (jsonEstimate) holds too, and both are above bytes/4; a pretty-printed one
// is the case of a vendor that lays a compact body out again in its own prompt, whose white space jsonEstimate does not
// count (reindented). The estimate is at most 1.6 times the largest common count, and 1.35 times on the three English
// prose samples. Mistral 7B v0.1's small vocabulary counts at most 1.15 times the estimate on JSON and English.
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
	// The least share of the largest common count each exception keeps.
	underCount := map[string]float64{"finnish_email": 0.97, "finnish_crm_lines": 0.92, "finnish_short_email": 0.84}
	reindented := map[string]float64{
		"json_profile_pretty": 0.95, "english_eval_json_pretty": 1, "polish_eval_json_pretty": 0.95,
		"dutch_eval_text_json_pretty": 0.93, "finnish_eval_text_json_pretty": 0.87, "json_schema_pretty": 0.7,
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
			most = max(most, c)
		}
		if floor, ok := underCount[s.Name]; ok {
			if float64(n) < floor*float64(most) || n >= most {
				t.Errorf("%s: estimate %d, want from %.2f times the largest count %d and under it", s.Name, n, floor, most)
			}
		} else if n < most {
			t.Errorf("%s: estimate %d, under the largest common count %d", s.Name, n, most)
		}
		ceiling := 1.6
		if strings.HasPrefix(s.Name, "prose_") {
			ceiling = 1.35
		}
		if float64(n) > ceiling*float64(most) {
			t.Errorf("%s (%s): estimate %d, over %.2f times the largest common count %d", s.Name, s.Kind, n, ceiling, most)
		}
		j := -1
		if s.Kind == "json" {
			j = jsonEstimate([]byte(s.Text))
			bytes4 := (len(s.Text) + 3) / 4
			if n <= bytes4 || j <= bytes4 && !strings.HasSuffix(s.Name, "_pretty") {
				t.Errorf("%s: estimates %d as text and %d as JSON, not above bytes/4 (%d)", s.Name, n, j, bytes4)
			}
			if floor, ok := reindented[s.Name]; ok {
				if float64(j) < floor*float64(most) {
					t.Errorf("%s: JSON estimate %d, under %.2f times the largest count %d", s.Name, j, floor, most)
				}
			} else if j < most || float64(j) > ceiling*float64(most) {
				t.Errorf("%s: JSON estimate %d, outside 1 to %.1f times the largest common count %d", s.Name, j, ceiling, most)
			}
		}
		if m := s.Tokens["mistral-7b-v0.1"]; (s.Kind == "json" || s.Kind == "prose") && float64(m) > 1.15*float64(n) {
			t.Errorf("%s: Mistral 7B counts %d, over 1.15 times the estimate %d", s.Name, m, n)
		}
		t.Logf("sample %s %s %d %d", s.Name, s.Kind, n, j)
	}
	if len(samples) < 66 {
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
	// In quarter tokens, where a word's letters after its 10th count 2: 70 + 70 text and 30 thinking; the tool call's
	// name 6 and its arguments as written 76 (the runs {", ":" and "}, 14, the word q, 4, and a word of 34 letters,
	// 58); the tool result 790; the tool's name 6, description 58 and schema 24 (the runs {", ":" and "}, 14, and 10
	// letters); the response format's schema 24. 1,154 quarters, 288.5 tokens, rounded up.
	if got := inputEstimate(req); got != 289 {
		t.Fatalf("inputEstimate = %d, want 289", got)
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

// TestInputEstimateToolArguments: a tool call's arguments count as written, as the vendor reads them, not as the JSON
// they decode to: an escaped line break is a backslash and an n, and an escaped Chinese character six characters. On
// these arguments the five common tokenizers count 1,204 to 1,404 tokens; decoded, the estimate would be under 700.
func TestInputEstimateToolArguments(t *testing.T) {
	args := `{"note":"` + strings.Repeat(`line\n`, 200) + strings.Repeat(`\u4e2d\u6587`, 100) + `"}`
	req := &core.Request{Messages: []core.Message{{Role: core.RoleAssistant,
		ToolCalls: []core.ToolCall{{ID: "call_1", Name: "save", Arguments: json.RawMessage(args)}}}}}
	var written, decoded tokenTally
	written.text("save")
	written.text(args)
	decoded.json([]byte(args))
	got := inputEstimate(req)
	if got != written.tokens() || got < 1404 || decoded.tokens() >= 700 {
		t.Fatalf("inputEstimate = %d, want %d as written and at least 1,404 (decoded: %d)", got, written.tokens(), decoded.tokens())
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
	// The text document, the search result, the redacted thinking, 40 text letters, and the extra: their long runs of
	// one letter count half a token a letter after the 10th.
	var want tokenTally
	want.json(textDoc)
	want.json(search)
	want.json(redacted)
	want.text(strings.Repeat("u", 40))
	want.json(extra)
	if got, w := inputEstimate(req), want.tokens(); got != w || w < 2500 || w > 2700 {
		t.Fatalf("inputEstimate = %d, want %d (2,500 to 2,700): base64 media count nothing", got, w)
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
	if err, _ := f.left(&CallResult{}, out, true).(*core.VendorError); err == nil || err.Kind != core.ErrContextLength ||
		err.Message != "bobr: the input is about 200 to 300 tokens, over every route entry's max_input_tokens" {
		t.Fatalf("last: %v", err)
	}

	// A chat call: one estimate, from the request, at every entry; size is never asked.
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: strings.Repeat("word ", 400)}}}}}
	asked = nil
	f, _ = a.inputLimit(snap, rs, req, size)
	_, out = filterRoute(context.Background(), route, f.leaves)
	res = &CallResult{}
	if err, _ := f.left(res, out, true).(*core.VendorError); len(asked) != 0 || len(out) != 4 || err == nil ||
		err.Message != "bobr: the input is about 500 tokens, over every route entry's max_input_tokens" ||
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
	if fs := a.routeFilters(snap, plain, req, &CallInput{Type: core.TypeChat, Tenant: "acme", InputSize: size}); len(fs) != 0 {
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

// BenchmarkJSONEstimate: counting an evaluation body near bobr's 32 MiB body limit, 100 items of 285 KB.
func BenchmarkJSONEstimate(b *testing.B) {
	text := strings.Repeat("A company record with a name, a city and a description. ", 5000)
	items := make([]map[string]string, 100)
	for i := range items {
		items[i] = map[string]string{"id": "item", "text": text}
	}
	body, _ := json.Marshal(map[string]any{"items": items})
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		jsonEstimate(body)
	}
}

// encodeCounter is an adapter that builds an evaluation's body, noting each build by vendor and vendor model.
type encodeCounter struct {
	stubAdapter
	built []string
}

func (e *encodeCounter) EncodeEval(_ context.Context, t core.Target, _ *core.EvalRequest) ([]byte, error) {
	e.built = append(e.built, t.Vendor+":"+t.VendorModel)
	return []byte(`{"model":"` + t.VendorModel + `","items":["` + strings.Repeat("word ", 100) + `"]}`), nil
}

// TestEvalInputSizeOncePerTarget: an evaluation's body is built and counted once a call per vendor and vendor model,
// however many entries share them (on another tier, with a tenant key's own key), since on a large request each build
// costs time and memory (BenchmarkEncodeEvalLarge, BenchmarkJSONEstimate). Another vendor model or vendor is built
// again, and a via chat entry is estimated from the chat request, building no body.
func TestEvalInputSizeOncePerTarget(t *testing.T) {
	ad := &encodeCounter{stubAdapter: stubAdapter{name: "wire"}}
	req := &core.EvalRequest{Items: []core.EvalItem{{ID: "a", Text: "hello"}},
		Questions: []core.EvalQuestion{{ID: "q", Kind: core.EvalBoolean, Instructions: "Is it a greeting?"}}}
	size := evalInputSize(req)
	var ns []int
	for _, tg := range []core.Target{
		{Vendor: "w", VendorModel: "m1"},
		{Vendor: "w", VendorModel: "m1", Tier: 1, APIKey: "tenant-key"},
		{Vendor: "w", VendorModel: "m2"},
		{Vendor: "x", VendorModel: "m1"},
		{Vendor: "w", VendorModel: "m1", Tier: 2},
		{Vendor: "c", VendorModel: "m1", Via: core.TypeChat},
	} {
		n, ok := size(context.Background(), ad, tg)
		if !ok || n == 0 {
			t.Fatalf("%+v: %d %v", tg, n, ok)
		}
		ns = append(ns, n)
	}
	if got := strings.Join(ad.built, ","); got != "w:m1,w:m2,x:m1" {
		t.Fatalf("built %s, want one body per vendor and vendor model", got)
	}
	if ns[1] != ns[0] || ns[4] != ns[0] {
		t.Fatalf("estimates %v: the entries of w m1 differ", ns)
	}
}

// BenchmarkTokenTally: counting 30 MB of text, as text and as JSON, by the kind of what it holds: English and Chinese,
// the alphabets the rule reads by range (Greek, Polish, Russian), Unicode's combining marks, bytes that are not UTF-8,
// random bytes, and characters drawn from all of Unicode, which miss every range and are the slowest.
func BenchmarkTokenTally(b *testing.B) {
	const size = 30 << 20
	fill := func(unit string) []byte { return []byte(strings.Repeat(unit, size/len(unit)+1)[:size]) }
	rnd := rand.New(rand.NewPCG(1, 2))
	random := make([]byte, size)
	for i := range random {
		random[i] = byte(rnd.Uint32())
	}
	var all []byte
	for len(all) < size {
		if r := rune(0x80 + rnd.IntN(0x10FFFF-0x80)); utf8.ValidRune(r) {
			all = utf8.AppendRune(all, r)
		}
	}
	for _, in := range []struct {
		name string
		text []byte
	}{
		{"english", fill("The board plans further investment in automating the production lines. ")},
		{"chinese", fill("董事会计划进一步投资生产线自动化，并扩大在欧洲的销售。")},
		{"greek", fill("Το διοικητικό συμβούλιο σχεδιάζει περαιτέρω επενδύσεις στην αυτοματοποίηση. ")},
		{"polish", fill("Zarząd planuje dalszą ekspansję i inwestycje w automatyzację linii produkcyjnych. ")},
		{"russian", fill("Совет директоров планирует дальнейшие инвестиции в автоматизацию. ")},
		{"marks", fill("á̶̧̂̃̈͒ͯ")},
		{"invalid", fill("\xe2\x82\x28\xff\x80\xbf\xc3")},
		{"random", random},
		{"all_unicode", all[:size]},
	} {
		b.Run(in.name+"/text", func(b *testing.B) {
			s := string(in.text)
			b.SetBytes(size)
			for b.Loop() {
				var t tokenTally
				t.text(s)
			}
		})
		b.Run(in.name+"/json", func(b *testing.B) {
			b.SetBytes(size)
			for b.Loop() {
				jsonEstimate(in.text)
			}
		})
	}
}
