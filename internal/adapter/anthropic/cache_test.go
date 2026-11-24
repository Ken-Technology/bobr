// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cacheLong is a text long enough that the minimum-size rule keeps every breakpoint after it.
var cacheLong = strings.Repeat("a", 5000)

// cacheText is a text block, with cache_control cc when it is not nil.
func cacheText(text string, cc any) wireBlock {
	b := wireBlock{"type": "text", "text": text}
	if cc != nil {
		b["cache_control"] = cc
	}
	return b
}

// cacheOf is the cache_control of b as JSON, or "" when it has none.
func cacheOf(t *testing.T, b wireBlock) string {
	t.Helper()
	cc, ok := b["cache_control"]
	if !ok {
		return ""
	}
	out, err := json.Marshal(cc)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func cacheUser(blocks ...wireBlock) wireMessage { return wireMessage{Role: "user", Content: blocks} }

const (
	cc5m  = `{"type":"ephemeral","ttl":"5m"}`
	cc1h  = `{"type":"ephemeral","ttl":"1h"}`
	ccDef = `{"type":"ephemeral"}`
)

func TestCacheControl(t *testing.T) {
	if cacheControl(nil) != nil {
		t.Fatal("nil hint gave a cache_control")
	}
	for _, c := range []struct {
		ttl  int
		want wireCache
	}{
		{0, wireCache{Type: "ephemeral"}},
		{1, wireCache{Type: "ephemeral", TTL: "5m"}},
		{300, wireCache{Type: "ephemeral", TTL: "5m"}},
		{301, wireCache{Type: "ephemeral", TTL: "1h"}},
		{3600, wireCache{Type: "ephemeral", TTL: "1h"}},
		{7200, wireCache{Type: "ephemeral", TTL: "1h"}},
	} {
		if got := cacheControl(&core.CacheHint{TTLSeconds: c.ttl}); got == nil || *got != c.want {
			t.Errorf("ttl %d: %+v, want %+v", c.ttl, got, c.want)
		}
	}
}

func TestEncodeCacheHints(t *testing.T) {
	req := &core.Request{
		System: []core.ContentPart{{Type: core.PartText, Text: cacheLong, Cache: &core.CacheHint{TTLSeconds: 3600}}},
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
			{Type: core.PartText, Text: "Where is my order?", Cache: &core.CacheHint{}},
		}}},
	}
	body := cacheEncode(t, req)
	var w struct {
		System   []map[string]json.RawMessage `json:"system"`
		Messages []struct {
			Content []map[string]json.RawMessage `json:"content"`
		} `json:"messages"`
		CacheControl json.RawMessage `json:"cache_control"`
	}
	if err := json.Unmarshal(body, &w); err != nil {
		t.Fatal(err)
	}
	if got := string(w.System[0]["cache_control"]); got != cc1h {
		t.Errorf("system cache_control = %s", got)
	}
	if got := string(w.Messages[0].Content[0]["cache_control"]); got != ccDef {
		t.Errorf("message cache_control = %s", got)
	}
	if w.CacheControl != nil {
		t.Errorf("top-level cache_control = %s", w.CacheControl)
	}
}

func cacheEncode(t *testing.T, req *core.Request) []byte {
	t.Helper()
	b, err := EncodeRequest(req, core.Target{VendorModel: "m-1"})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A request with no hint and no key is sent as the release before prompt caching sent it, byte for byte.
func TestEncodeNoCacheUnchanged(t *testing.T) {
	temp := 0.2
	req := &core.Request{
		System: []core.ContentPart{{Type: core.PartText, Text: "Be brief."}},
		Messages: []core.Message{
			{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Say hi"}}},
			{Role: core.RoleAssistant, Content: []core.ContentPart{
				{Type: core.PartThinking, Text: "Greet.", Signature: "sig-1"}, {Type: core.PartText, Text: "Hi."}}},
			{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartImage, ImageURL: "https://example.com/a.png"}}},
		},
		Temperature: &temp, Stop: []string{"END"}, Thinking: core.ThinkingLow, SessionID: "s-1", Format: "openai",
	}
	const want = `{"model":"m-1","max_tokens":4096,"system":[{"text":"Be brief.","type":"text"}],"messages":[` +
		`{"role":"user","content":[{"text":"Say hi","type":"text"}]},` +
		`{"role":"assistant","content":[{"signature":"sig-1","thinking":"Greet.","type":"thinking"},{"text":"Hi.","type":"text"}]},` +
		`{"role":"user","content":[{"source":{"type":"url","url":"https://example.com/a.png"},"type":"image"}]}],` +
		`"temperature":0.2,"stop_sequences":["END"],"thinking":{"type":"adaptive"},"output_config":{"effort":"low"}}`
	if got := string(cacheEncode(t, req)); got != want {
		t.Fatalf("body =\n%s\nwant\n%s", got, want)
	}
	// The same through the inbound Anthropic format, with a top-level field bobr does not model.
	req.Format, req.Extra = "anthropic", map[string]json.RawMessage{"metadata": json.RawMessage(`{"user_id":"u-1"}`)}
	const wantExtra = `{"max_tokens":4096,"messages":[` +
		`{"role":"user","content":[{"text":"Say hi","type":"text"}]},` +
		`{"role":"assistant","content":[{"signature":"sig-1","thinking":"Greet.","type":"thinking"},{"text":"Hi.","type":"text"}]},` +
		`{"role":"user","content":[{"source":{"type":"url","url":"https://example.com/a.png"},"type":"image"}]}],` +
		`"metadata":{"user_id":"u-1"},"model":"m-1","output_config":{"effort":"low"},"stop_sequences":["END"],` +
		`"system":[{"text":"Be brief.","type":"text"}],"temperature":0.2,"thinking":{"type":"adaptive"}}`
	if got := string(cacheEncode(t, req)); got != wantExtra {
		t.Fatalf("body =\n%s\nwant\n%s", got, wantExtra)
	}
}

func TestFinishCacheLifetimes(t *testing.T) {
	// A one-hour tool before a five-minute system block: both kept.
	w := &wireRequest{
		Tools:    []wireBlock{{"name": "find", "description": cacheLong, "cache_control": &wireCache{Type: "ephemeral", TTL: "1h"}}},
		System:   []wireBlock{cacheText("Rules.", &wireCache{Type: "ephemeral", TTL: "5m"})},
		Messages: []wireMessage{cacheUser(cacheText("hi", nil))},
	}
	finishCache(&core.Request{}, w)
	if cacheOf(t, w.Tools[0]) != cc1h || cacheOf(t, w.System[0]) != cc5m {
		t.Fatalf("tool %s, system %s", cacheOf(t, w.Tools[0]), cacheOf(t, w.System[0]))
	}

	// A five-minute system block before a one-hour message block: the second becomes five minutes.
	w = &wireRequest{
		System:   []wireBlock{cacheText(cacheLong, &wireCache{Type: "ephemeral", TTL: "5m"})},
		Messages: []wireMessage{cacheUser(cacheText("hi", &wireCache{Type: "ephemeral", TTL: "1h"}))},
	}
	finishCache(&core.Request{}, w)
	if got := cacheOf(t, w.Messages[0].Content[0]); got != cc5m {
		t.Fatalf("message cache_control = %s", got)
	}

	// The vendor's default lifetime counts as five minutes, and a block from Raw holds a map.
	w = &wireRequest{
		System: []wireBlock{cacheText(cacheLong, &wireCache{Type: "ephemeral"})},
		Messages: []wireMessage{cacheUser(
			cacheText("hi", map[string]any{"type": "ephemeral", "ttl": "1h"}),
		)},
	}
	finishCache(&core.Request{}, w)
	if got := cacheOf(t, w.Messages[0].Content[0]); got != cc5m {
		t.Fatalf("raw message cache_control = %s", got)
	}
	if got := cacheOf(t, w.System[0]); got != ccDef {
		t.Fatalf("system cache_control = %s", got)
	}

	// Raw one-hour blocks before a five-minute one stay as they are.
	raw1h := map[string]any{"type": "ephemeral", "ttl": "1h"}
	w = &wireRequest{
		System:   []wireBlock{cacheText(cacheLong, raw1h)},
		Messages: []wireMessage{cacheUser(cacheText("hi", &wireCache{Type: "ephemeral", TTL: "5m"}))},
	}
	finishCache(&core.Request{}, w)
	if ttl, ok := cacheTTL(w.System[0]["cache_control"]); !ok || ttl != "1h" {
		t.Fatalf("raw system cache_control = %s", cacheOf(t, w.System[0]))
	}
}

func TestCacheTTL(t *testing.T) {
	for _, c := range []struct {
		v    any
		ttl  string
		okay bool
	}{
		{&wireCache{Type: "ephemeral"}, "", true},
		{&wireCache{Type: "ephemeral", TTL: "1h"}, "1h", true},
		{map[string]any{"type": "ephemeral", "ttl": "1h"}, "1h", true},
		{map[string]any{"type": "ephemeral"}, "", true},
		{"ephemeral", "", false},
		{nil, "", false},
		{(*wireCache)(nil), "", false},
	} {
		if ttl, ok := cacheTTL(c.v); ttl != c.ttl || ok != c.okay {
			t.Errorf("cacheTTL(%#v) = %q %v", c.v, ttl, ok)
		}
	}
}

// sixMarks is a request whose six blocks each carry a breakpoint: tool, system, then four message blocks.
func sixMarks() *wireRequest {
	mark := func() *wireCache { return &wireCache{Type: "ephemeral"} }
	return &wireRequest{
		Tools:  []wireBlock{{"name": "find", "description": cacheLong, "cache_control": mark()}},
		System: []wireBlock{cacheText("Rules.", mark())},
		Messages: []wireMessage{
			cacheUser(cacheText("one", mark()), cacheText("two", mark())),
			{Role: "assistant", Content: []wireBlock{cacheText("three", mark())}},
			cacheUser(cacheText("four", mark())),
		},
	}
}

func cacheMarks(t *testing.T, w *wireRequest) []bool {
	t.Helper()
	var out []bool
	for _, b := range cacheBlocks(w) {
		out = append(out, cacheOf(t, b) != "")
	}
	return out
}

func TestFinishCacheSlots(t *testing.T) {
	w := sixMarks()
	if n := len(cacheBlocks(w)); n != 6 {
		t.Fatalf("cacheBlocks has %d blocks", n)
	}
	finishCache(&core.Request{}, w)
	if got, want := cacheMarks(t, w), []bool{true, false, false, true, true, true}; !equalBools(got, want) {
		t.Fatalf("marks = %v, want %v", got, want)
	}

	// The caller's own automatic caching takes a slot.
	w = sixMarks()
	req := &core.Request{Format: "anthropic", Extra: map[string]json.RawMessage{"cache_control": json.RawMessage(`{"type":"ephemeral"}`)}}
	finishCache(req, w)
	if got, want := cacheMarks(t, w), []bool{true, false, false, false, true, true}; !equalBools(got, want) {
		t.Fatalf("marks = %v, want %v", got, want)
	}
	if w.CacheControl != nil {
		t.Fatal("bobr set automatic caching beside the caller's own")
	}

	// Another inbound format's Extra is not sent, so it takes no slot.
	w = sixMarks()
	req.Format = "openai"
	finishCache(req, w)
	if got, want := cacheMarks(t, w), []bool{true, false, false, true, true, true}; !equalBools(got, want) {
		t.Fatalf("marks = %v, want %v", got, want)
	}

	// Four marks fit.
	w = sixMarks()
	delete(w.System[0], "cache_control")
	delete(w.Messages[0].Content[0], "cache_control")
	finishCache(&core.Request{}, w)
	if got, want := cacheMarks(t, w), []bool{true, false, false, true, true, true}; !equalBools(got, want) {
		t.Fatalf("marks = %v, want %v", got, want)
	}
}

func equalBools(a, b []bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFinishCacheThinking(t *testing.T) {
	w := &wireRequest{
		System: []wireBlock{cacheText(cacheLong, nil)},
		Messages: []wireMessage{
			cacheUser(cacheText("hi", nil)),
			{Role: "assistant", Content: []wireBlock{
				{"type": "thinking", "thinking": "Greet.", "signature": "sig-1", "cache_control": &wireCache{Type: "ephemeral"}},
				{"type": "redacted_thinking", "data": "xyz", "cache_control": map[string]any{"type": "ephemeral"}},
				cacheText("Hi.", &wireCache{Type: "ephemeral"}),
			}},
		},
	}
	finishCache(&core.Request{}, w)
	got := w.Messages[1].Content
	if cacheOf(t, got[0]) != "" || cacheOf(t, got[1]) != "" || cacheOf(t, got[2]) != ccDef {
		t.Fatalf("thinking %s, redacted %s, text %s", cacheOf(t, got[0]), cacheOf(t, got[1]), cacheOf(t, got[2]))
	}

	// Through the encoder: a hint on a thinking part sends no cache_control, and the request then counts as
	// unmarked, so a prompt-cache key turns on automatic caching.
	req := &core.Request{
		Messages: []core.Message{
			{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: cacheLong}}},
			{Role: core.RoleAssistant, Content: []core.ContentPart{
				{Type: core.PartThinking, Text: "Greet.", Signature: "sig-1", Cache: &core.CacheHint{}},
				{Type: core.PartText, Text: "Hi."},
			}},
			{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "More."}}},
		},
		PromptCacheKey: "bobr-k",
	}
	body := string(cacheEncode(t, req))
	if strings.Count(body, "cache_control") != 1 || !strings.HasSuffix(body, `"cache_control":{"type":"ephemeral"}}`) {
		t.Fatalf("body = %s", body)
	}
}

func TestFinishCacheMinimumSize(t *testing.T) {
	hinted := func(text string) *core.Request {
		return &core.Request{
			System: []core.ContentPart{{Type: core.PartText, Text: text, Cache: &core.CacheHint{}}},
			Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
				{Type: core.PartText, Text: "Where is my order?"},
			}}},
			PromptCacheKey: "bobr-k",
		}
	}
	// About 500 tokens: too short to cache, and the request had a hint of its own, so no automatic caching either.
	if body := string(cacheEncode(t, hinted(strings.Repeat("b", 2000)))); strings.Contains(body, "cache_control") {
		t.Fatalf("a 500-token prefix kept its breakpoint: %s", body)
	}
	if body := string(cacheEncode(t, hinted(cacheLong))); strings.Count(body, "cache_control") != 1 ||
		!strings.Contains(body, `"cache_control":{"type":"ephemeral"},"text":"aaa`) {
		t.Fatalf("a long prefix lost its breakpoint: %.200s", body)
	}

	// The running total counts every block before the breakpoint, tools and system included.
	w := &wireRequest{
		Tools:    []wireBlock{{"name": "find", "description": strings.Repeat("c", 2950)}},
		System:   []wireBlock{cacheText(strings.Repeat("d", 1000), nil)},
		Messages: []wireMessage{cacheUser(cacheText("short", &wireCache{Type: "ephemeral"}), cacheText("x", &wireCache{Type: "ephemeral"}))},
	}
	tw := &wireRequest{Tools: []wireBlock{{"name": "find", "description": strings.Repeat("c", 2950)}},
		System: []wireBlock{cacheText(strings.Repeat("d", 1000), nil)}}
	finishCache(&core.Request{}, w)
	n := 0
	for _, b := range cacheBlocks(tw) {
		raw, _ := json.Marshal(b)
		n += len(raw)
	}
	first, _ := json.Marshal(cacheText("short", &wireCache{Type: "ephemeral"}))
	second, _ := json.Marshal(cacheText("x", &wireCache{Type: "ephemeral"}))
	// The test is only meaningful when the first mark falls under the floor and the second reaches it.
	if n+len(first) >= 4*cacheMinTokens || n+len(first)+len(second) < 4*cacheMinTokens {
		t.Fatalf("test sizes are off: %d, %d", n+len(first), n+len(first)+len(second))
	}
	if cacheOf(t, w.Messages[0].Content[0]) != "" || cacheOf(t, w.Messages[0].Content[1]) != ccDef {
		t.Fatalf("marks: %s %s", cacheOf(t, w.Messages[0].Content[0]), cacheOf(t, w.Messages[0].Content[1]))
	}
}

func TestFinishCacheAutomatic(t *testing.T) {
	plain := func() *wireRequest {
		return &wireRequest{System: []wireBlock{cacheText(cacheLong, nil)}, Messages: []wireMessage{cacheUser(cacheText("hi", nil))}}
	}
	w := plain()
	finishCache(&core.Request{PromptCacheKey: "bobr-k"}, w)
	if w.CacheControl == nil || *w.CacheControl != (wireCache{Type: "ephemeral"}) {
		t.Fatalf("automatic caching = %+v", w.CacheControl)
	}

	// No key: none.
	w = plain()
	finishCache(&core.Request{}, w)
	if w.CacheControl != nil {
		t.Fatal("automatic caching with no key")
	}

	// A hint of the request's own: none.
	w = plain()
	w.Messages[0].Content[0]["cache_control"] = &wireCache{Type: "ephemeral"}
	finishCache(&core.Request{PromptCacheKey: "bobr-k"}, w)
	if w.CacheControl != nil {
		t.Fatal("automatic caching beside a breakpoint")
	}

	// The caller's own automatic caching: bobr adds none, and the caller's reaches the vendor.
	w = plain()
	own := &core.Request{PromptCacheKey: "bobr-k", Format: "anthropic",
		Extra: map[string]json.RawMessage{"cache_control": json.RawMessage(`{"type":"ephemeral","ttl":"1h"}`)}}
	finishCache(own, w)
	if w.CacheControl != nil {
		t.Fatal("automatic caching beside the caller's own")
	}
	own.Messages = []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}
	if body := string(cacheEncode(t, own)); !strings.Contains(body, `"cache_control":{"type":"ephemeral","ttl":"1h"}`) {
		t.Fatalf("body = %s", body)
	}

	// Through the encoder, for a request from the OpenAI format.
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}},
		PromptCacheKey: "bobr-k", Format: "openai"}
	if body := string(cacheEncode(t, req)); !strings.HasSuffix(body, `,"cache_control":{"type":"ephemeral"}}`) || strings.Contains(body, "bobr-k") {
		t.Fatalf("body = %s", body)
	}
}
