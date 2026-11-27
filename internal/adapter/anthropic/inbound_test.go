// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestDecodeRequest(t *testing.T) {
	req, model, err := anthropic.DecodeRequest([]byte(`{
		"model": "small-1", "max_tokens": 300, "temperature": 0.5, "stop_sequences": ["END"], "stream": true,
		"system": [{"type": "text", "text": "Be brief.", "cache_control": {"type": "ephemeral", "ttl": "1h"}}],
		"messages": [
			{"role": "user", "content": [
				{"type": "text", "text": "Look:"},
				{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "AAAA"}},
				{"type": "document", "source": {"type": "text", "media_type": "text/plain", "data": "notes"}}]},
			{"role": "assistant", "content": [{"type": "thinking", "thinking": "hmm", "signature": "sig-1"}, {"type": "text", "text": "Seen."}]},
			{"role": "user", "content": "Again"}],
		"thinking": {"type": "adaptive"}, "output_config": {"effort": "xhigh"},
		"top_k": 5, "metadata": {"user_id": "u-1"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if model != "small-1" || req.Format != "anthropic" || req.MaxTokens != 300 || *req.Temperature != 0.5 ||
		!req.Stream || req.Thinking != core.ThinkingMax || len(req.Stop) != 1 || req.Stop[0] != "END" {
		t.Fatalf("req = %+v", req)
	}
	if len(req.System) != 1 || req.System[0].Text != "Be brief." || req.System[0].Cache == nil || req.System[0].Cache.TTLSeconds != 3600 {
		t.Fatalf("system = %+v", req.System)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("messages = %+v", req.Messages)
	}
	first := req.Messages[0].Content
	if len(first) != 3 || first[0].Text != "Look:" || first[1].ImageURL != "data:image/png;base64,AAAA" || first[1].Raw != nil ||
		first[2].Type != "document" || !strings.Contains(string(first[2].Raw), `"notes"`) {
		t.Fatalf("first message = %+v", first)
	}
	if th := req.Messages[1].Content[0]; th.Type != core.PartThinking || th.Text != "hmm" || th.Signature != "sig-1" {
		t.Fatalf("thinking = %+v", th)
	}
	if last := req.Messages[2]; last.Role != core.RoleUser || len(last.Content) != 1 || last.Content[0].Text != "Again" {
		t.Fatalf("last = %+v", last)
	}
	if string(req.Extra["top_k"]) != "5" || !json.Valid(req.Extra["metadata"]) || len(req.Extra) != 2 {
		t.Fatalf("extra = %v", req.Extra)
	}
	if req.PromptCacheKey != "" || req.SessionID != "" || req.TopP != nil {
		t.Fatalf("req = %+v", req)
	}
}

// TestDecodeBlocks checks each content block type and cache_control on its own.
func TestDecodeBlocks(t *testing.T) {
	req, _, err := anthropic.DecodeRequest([]byte(`{"messages": [{"role": "user", "content": [
		{"type": "text", "text": "a", "citations": [{"type": "char_location"}], "cache_control": {"type": "ephemeral"}},
		{"type": "image", "source": {"type": "url", "url": "https://img.example/cat.png"}, "cache_control": {"type": "ephemeral", "ttl": "5m"}},
		{"type": "image", "source": {"type": "file", "file_id": "file_1"}},
		{"type": "redacted_thinking", "data": "xyz"},
		{"type": "search_result", "source": "https://docs.example", "title": "t", "content": []}]}],
		"system": "Plain.", "top_p": 0.9}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(req.System) != 1 || req.System[0].Type != core.PartText || req.System[0].Text != "Plain." || req.System[0].Cache != nil {
		t.Fatalf("system = %+v", req.System)
	}
	if req.TopP == nil || *req.TopP != 0.9 || req.MaxTokens != 0 || req.Thinking != core.ThinkingUnset || req.Extra != nil {
		t.Fatalf("req = %+v", req)
	}
	p := req.Messages[0].Content
	if len(p) != 5 {
		t.Fatalf("parts = %+v", p)
	}
	if p[0].Type != core.PartText || p[0].Text != "a" || p[0].Raw != nil || p[0].Cache == nil || p[0].Cache.TTLSeconds != 0 {
		t.Fatalf("text = %+v", p[0])
	}
	if p[1].Type != core.PartImage || p[1].ImageURL != "https://img.example/cat.png" || p[1].Raw != nil || p[1].Cache == nil || p[1].Cache.TTLSeconds != 300 {
		t.Fatalf("url image = %+v", p[1])
	}
	if p[2].Type != core.PartImage || p[2].ImageURL != "" || !strings.Contains(string(p[2].Raw), `"file_1"`) || p[2].Cache != nil {
		t.Fatalf("file image = %+v", p[2])
	}
	if p[3].Type != core.PartThinking || p[3].Text != "" || !strings.Contains(string(p[3].Raw), `"redacted_thinking"`) {
		t.Fatalf("redacted thinking = %+v", p[3])
	}
	if p[4].Type != "search_result" || !strings.Contains(string(p[4].Raw), `"https://docs.example"`) {
		t.Fatalf("search result = %+v", p[4])
	}

	// An empty system string is no part at all.
	req, _, err = anthropic.DecodeRequest([]byte(`{"system": "", "messages": [{"role": "user", "content": "hi"}]}`))
	if err != nil || req.System != nil {
		t.Fatalf("system = %+v (%v)", req, err)
	}
}

func TestDecodeRequestRefusals(t *testing.T) {
	for _, c := range []struct {
		body, words string
	}{
		{`[1, 2]`, "JSON object"},
		{`{"model": "small-1"}`, "messages is required"},
		{`{"messages": []}`, "must not be empty"},
		{`{"messages": [{"role": "system", "content": "x"}]}`, "messages[0].role must be user or assistant"},
		{`{"messages": [{"role": "user"}]}`, "messages[0].content"},
		{`{"messages": [{"role": "user", "content": [{"type": "tool_use", "id": "t1", "name": "f", "input": {}}]}]}`, "a tool_use block belongs in an assistant message"},
		{`{"messages": [{"role": "assistant", "content": [{"type": "tool_result", "tool_use_id": "t1", "content": "x"}]}]}`, "a tool_result block belongs in a user message"},
		{`{"messages": [{"role": "user", "content": "x"}], "output_config": {"format": {"type": "json_object"}}}`, "output_config.format must have type json_schema"},
		{`{"messages": [{"role": "user", "content": "x"}], "output_config": {"task_budget": 5}}`, "output_config.task_budget is not supported"},
		{`{"messages": [{"role": "user", "content": "x"}], "output_config": {"effort": "extreme"}}`, "effort"},
		{`{"messages": [{"role": "user", "content": [{"type": "text", "text": "x", "cache_control": {"type": "ephemeral", "ttl": "2h"}}]}]}`, "cache_control must be ephemeral"},
		{`{"system": [{"type": "text", "text": "x", "cache_control": {"type": "persistent"}}], "messages": [{"role": "user", "content": "x"}]}`, "cache_control must be ephemeral"},
		{`{"system": [{"type": "image", "source": {"type": "url", "url": "https://img.example/a.png"}}], "messages": [{"role": "user", "content": "x"}]}`, "system takes only text blocks"},
		{`{"max_tokens": 0, "messages": [{"role": "user", "content": "x"}]}`, "max_tokens"},
		{`{"max_tokens": 1.5, "messages": [{"role": "user", "content": "x"}]}`, "max_tokens"},
		{`{"model": 5, "messages": [{"role": "user", "content": "x"}]}`, "model"},
		{`{"thinking": {"type": "enabled"}, "messages": [{"role": "user", "content": "x"}]}`, "budget_tokens"},
		{`{"messages": [{"role": "user", "content": [{"type": "x y\u0001"}]}]}`, "a content block's type must be at most 64 characters of a-z, 0-9 and _"},
		{`{"messages": [{"role": "user", "content": [{"type": "image", "source": {"type": "base64"}}]}]}`, "a base64 image source needs media_type and data"},
		{`{"messages": [{"role": "user", "content": [{"type": "image", "source": {"type": "url"}}]}]}`, "a url image source needs a url"},
		{`{"tools": {"name": "lookup_order"}, "messages": [{"role": "user", "content": "x"}]}`, "tools must be an array of tool objects"},
		{`{"messages": [{"role": "user", "content": "x"}], "output_config": {"Task Budget!": 5}}`, "output_config has a key that is not supported yet"},
	} {
		_, _, err := anthropic.DecodeRequest([]byte(c.body))
		if err == nil || !strings.Contains(err.Error(), c.words) {
			t.Errorf("%s: err = %v, want %q", c.body, err, c.words)
		}
	}
}

func TestDecodeThinking(t *testing.T) {
	for _, c := range []struct {
		fields string
		want   core.ThinkingLevel
		extra  bool
	}{
		{`"thinking": {"type": "disabled"}`, core.ThinkingNone, false},
		{`"thinking": {"type": "disabled"}, "output_config": {"effort": "high"}`, core.ThinkingNone, false},
		{`"thinking": {"type": "enabled", "budget_tokens": 2000}`, core.ThinkingLow, false},
		{`"thinking": {"type": "enabled", "budget_tokens": 4096}`, core.ThinkingLow, false},
		{`"thinking": {"type": "enabled", "budget_tokens": 10000}`, core.ThinkingMedium, false},
		{`"thinking": {"type": "enabled", "budget_tokens": 30000}`, core.ThinkingHigh, false},
		{`"thinking": {"type": "enabled", "budget_tokens": 64000}`, core.ThinkingMax, false},
		{`"thinking": {"type": "adaptive"}`, core.ThinkingUnset, false},
		{`"thinking": {"type": "adaptive"}, "output_config": {"effort": "medium"}`, core.ThinkingMedium, false},
		{`"thinking": {"type": "adaptive"}, "output_config": {"effort": "max"}`, core.ThinkingMax, false},
		{`"thinking": {"type": "between_tools"}, "output_config": {"effort": "low"}`, core.ThinkingLow, true},
		{`"thinking": {"type": "between_tools"}`, core.ThinkingUnset, true},
		{`"output_config": {"effort": "medium"}`, core.ThinkingMedium, false},
		{`"output_config": {"effort": null}`, core.ThinkingUnset, false},
	} {
		req, _, err := anthropic.DecodeRequest([]byte(`{"messages": [{"role": "user", "content": "x"}], ` + c.fields + `}`))
		if err != nil {
			t.Errorf("%s: %v", c.fields, err)
			continue
		}
		if req.Thinking != c.want || (req.Extra["thinking"] != nil) != c.extra {
			t.Errorf("%s: thinking %q, extra %v; want %q, extra %v", c.fields, req.Thinking, req.Extra, c.want, c.extra)
		}
		if c.extra && !strings.Contains(string(req.Extra["thinking"]), `"between_tools"`) {
			t.Errorf("%s: extra thinking = %s", c.fields, req.Extra["thinking"])
		}
		if _, ok := req.Extra["output_config"]; ok {
			t.Errorf("%s: output_config went to Extra", c.fields)
		}
	}
}

func TestEncodeResponse(t *testing.T) {
	resp := &core.Response{
		ID: "msg_1", VendorModel: "vendor-small", Format: "anthropic",
		Content: []core.ContentPart{
			{Type: core.PartText, Text: "Hi."},
			{Type: core.PartThinking, Text: "hmm", Signature: "sig-1"},
			{Type: core.PartThinking, Text: "from another vendor"},
			{Type: "web_search_tool_result", Raw: json.RawMessage(`{"type":"web_search_tool_result","tool_use_id":"x","content":[]}`)},
		},
		FinishReason: "length",
		Usage:        core.Usage{InputTokens: 10, CacheReadTokens: 4, CacheWriteTokens: 2, CacheWriteLongTokens: 1, ReasoningTokens: 3, OutputTokens: 7},
		Extra:        map[string]json.RawMessage{"system_fingerprint": json.RawMessage(`"fp_1"`)},
	}
	out, err := anthropic.EncodeResponse(resp, "small-1")
	if err != nil {
		t.Fatal(err)
	}
	var msg struct {
		ID           string            `json:"id"`
		Type         string            `json:"type"`
		Role         string            `json:"role"`
		Model        string            `json:"model"`
		Content      []json.RawMessage `json:"content"`
		StopReason   string            `json:"stop_reason"`
		StopSequence json.RawMessage   `json:"stop_sequence"`
		Usage        map[string]any    `json:"usage"`
	}
	if err := json.Unmarshal(out, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.ID != "msg_1" || msg.Type != "message" || msg.Role != "assistant" || msg.Model != "small-1" ||
		msg.StopReason != "max_tokens" || string(msg.StopSequence) != "null" {
		t.Fatalf("message = %s", out)
	}
	if len(msg.Content) != 3 || string(msg.Content[0]) != `{"type":"text","text":"Hi."}` ||
		string(msg.Content[1]) != `{"type":"thinking","thinking":"hmm","signature":"sig-1"}` ||
		string(msg.Content[2]) != `{"type":"web_search_tool_result","tool_use_id":"x","content":[]}` {
		t.Fatalf("content = %s", out)
	}
	u, _ := json.Marshal(msg.Usage)
	if string(u) != `{"cache_creation":{"ephemeral_1h_input_tokens":1,"ephemeral_5m_input_tokens":2},`+
		`"cache_creation_input_tokens":3,"cache_read_input_tokens":4,"input_tokens":10,"output_tokens":10}` {
		t.Fatalf("usage = %s", u)
	}
	if strings.Contains(string(out), "fp_1") {
		t.Fatalf("Extra was written: %s", out)
	}

	// Nothing left gives an empty array, never null; "" and stop are end_turn.
	for finish, want := range map[string]string{"": "end_turn", "stop": "end_turn", "tool_calls": "tool_use", "content_filter": "refusal"} {
		out, err = anthropic.EncodeResponse(&core.Response{ID: "msg_2", FinishReason: finish}, "small-1")
		if err != nil || !strings.Contains(string(out), `"content":[]`) || !strings.Contains(string(out), `"stop_reason":"`+want+`"`) {
			t.Fatalf("%q: %s (%v)", finish, out, err)
		}
	}

	// A Raw from a vendor of another format, or of none named, is not Anthropic's: it is left out.
	for _, format := range []string{"openai", ""} {
		out, err = anthropic.EncodeResponse(&core.Response{ID: "msg_3", Format: format, Content: []core.ContentPart{
			{Type: "annotation", Raw: json.RawMessage(`{"type":"url_citation"}`)}, {Type: core.PartText, Text: "ok"}}}, "small-1")
		if err != nil || !strings.Contains(string(out), `"content":[{"type":"text","text":"ok"}]`) {
			t.Fatalf("format %q raw: %s (%v)", format, out, err)
		}
	}
}
