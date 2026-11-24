// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestDecodeRequestTools(t *testing.T) {
	req, _, err := anthropic.DecodeRequest([]byte(`{"model":"small-1","max_tokens":100,` +
		`"tools":[{"name":"lookup_order","description":"Find an order","input_schema":` + toolsSchema + `,"strict":true},` +
		`{"type":"custom","name":"cancel_order","cache_control":{"type":"ephemeral"}}],` +
		`"tool_choice":{"type":"any","disable_parallel_tool_use":true},` +
		`"output_config":{"effort":"low","format":{"type":"json_schema","schema":{"type":"object"}}},` +
		`"messages":[{"role":"user","content":"Where are A-1 and B-2?"},` +
		`{"role":"assistant","content":[{"type":"text","text":"Checking."},` +
		`{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{"order_id":"A-1"}},` +
		`{"type":"tool_use","id":"toolu_2","name":"lookup_order","input":{"order_id":"B-2"}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Shipped"},` +
		`{"type":"tool_result","tool_use_id":"toolu_2","is_error":true,"cache_control":{"type":"ephemeral","ttl":"1h"},` +
		`"content":[{"type":"text","text":"Not "},{"type":"text","text":"found"}]},` +
		`{"type":"text","text":"Thanks."}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	text := func(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }
	wantMessages := []core.Message{
		{Role: core.RoleUser, Content: []core.ContentPart{text("Where are A-1 and B-2?")}},
		{Role: core.RoleAssistant, Content: []core.ContentPart{text("Checking.")}, ToolCalls: []core.ToolCall{
			{ID: "toolu_1", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"A-1"}`)},
			{ID: "toolu_2", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"B-2"}`)},
		}},
		{Role: core.RoleTool, ToolCallID: "toolu_1", Content: []core.ContentPart{text("Shipped")}},
		{Role: core.RoleTool, ToolCallID: "toolu_2", IsError: true, Content: []core.ContentPart{text("Not "),
			{Type: core.PartText, Text: "found", Cache: &core.CacheHint{TTLSeconds: 3600}}}},
		{Role: core.RoleUser, Content: []core.ContentPart{text("Thanks.")}},
	}
	if !reflect.DeepEqual(req.Messages, wantMessages) {
		g, _ := json.Marshal(req.Messages)
		t.Fatalf("messages %s", g)
	}
	wantTools := []core.Tool{
		{Name: "lookup_order", Description: "Find an order", Schema: json.RawMessage(toolsSchema), Strict: true},
		{Name: "cancel_order", Cache: &core.CacheHint{}},
	}
	if !reflect.DeepEqual(req.Tools, wantTools) {
		t.Fatalf("tools %+v", req.Tools)
	}
	if !reflect.DeepEqual(req.ToolChoice, &core.ToolChoice{Mode: "required", DisableParallel: true}) {
		t.Fatalf("tool choice %+v", req.ToolChoice)
	}
	if !reflect.DeepEqual(req.ResponseFormat, &core.ResponseFormat{Type: "json_schema", Schema: json.RawMessage(`{"type":"object"}`), Strict: true}) ||
		req.Thinking != core.ThinkingLow || len(req.Extra) != 0 {
		t.Fatalf("format %+v thinking %q extra %v", req.ResponseFormat, req.Thinking, req.Extra)
	}

	// Only tool results: no user message after them.
	req, _, err = anthropic.DecodeRequest([]byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"tool_result","tool_use_id":"toolu_1"}]}]}`))
	if err != nil || !reflect.DeepEqual(req.Messages, []core.Message{{Role: core.RoleTool, ToolCallID: "toolu_1"}}) {
		t.Fatalf("messages %+v (%v)", req.Messages, err)
	}

	for body, want := range map[string]*core.ToolChoice{
		`{"type":"auto"}`:                                   {Mode: "auto"},
		`{"type":"none"}`:                                   {Mode: "none"},
		`{"type":"tool","name":"lookup_order"}`:             {Mode: "tool", Name: "lookup_order"},
		`{"type":"auto","disable_parallel_tool_use":false}`: {Mode: "auto"},
	} {
		req, _, err := anthropic.DecodeRequest([]byte(`{"tool_choice":` + body + `,"messages":[{"role":"user","content":"x"}]}`))
		if err != nil || !reflect.DeepEqual(req.ToolChoice, want) {
			t.Fatalf("%s: %+v (%v)", body, req.ToolChoice, err)
		}
	}
}

// TestToolResultCacheWithNoContent: a tool_result with cache_control and no content keeps its breakpoint, on
// an empty text part, and it reaches an Anthropic-format vendor on the tool_result block. The prompt is long
// enough for Anthropic to cache.
func TestToolResultCacheWithNoContent(t *testing.T) {
	req, _, err := anthropic.DecodeRequest([]byte(`{"model":"small-1","max_tokens":100,"messages":[` +
		`{"role":"user","content":"` + strings.Repeat("Where is my order A-1? ", 400) + `"},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","cache_control":{"type":"ephemeral"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := core.Message{Role: core.RoleTool, ToolCallID: "toolu_1", Content: []core.ContentPart{{Type: core.PartText, Cache: &core.CacheHint{}}}}
	if last := req.Messages[len(req.Messages)-1]; !reflect.DeepEqual(last, want) {
		t.Fatalf("tool message %+v", last)
	}
	out, err := anthropic.EncodeRequest(req, core.Target{VendorModel: "m"})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(out, &body); err != nil {
		t.Fatal(err)
	}
	if got := string(body.Messages[len(body.Messages)-1]); got != `{"role":"user","content":[{"cache_control":{"type":"ephemeral"},`+
		`"tool_use_id":"toolu_1","type":"tool_result"}]}` {
		t.Fatalf("tool result %s", got)
	}
}

func TestDecodeRequestToolRefusals(t *testing.T) {
	user := `"messages":[{"role":"user","content":"x"}]`
	for body, want := range map[string]string{
		`{"tools":[{"type":"web_search_20260209","name":"web_search"}],` + user + `}`:                                            "web_search_20260209 tools are not supported yet",
		`{"tools":[{"type":"Bad Type!","name":"x"}],` + user + `}`:                                                               "tools of that type are not supported yet",
		`{"tools":[{"description":"no name"}],` + user + `}`:                                                                     "each tool needs a name",
		`{"tool_choice":{"type":"sometimes"},` + user + `}`:                                                                      "tool_choice type must be auto, any, tool or none",
		`{"tool_choice":{"type":"tool"},` + user + `}`:                                                                           "tool_choice of type tool needs a name",
		`{"output_config":{"format":{"type":"json_schema"}},` + user + `}`:                                                       "output_config.format needs a schema",
		`{"messages":[{"role":"assistant","content":[{"type":"tool_use","name":"f"}]}]}`:                                         "a tool_use block needs an id and a name",
		`{"messages":[{"role":"user","content":[{"type":"tool_result","content":"x"}]}]}`:                                        "a tool_result block needs a tool_use_id",
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":7}]}]}`:                        "content must be a string or an array of blocks",
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","cache_control":{"type":"x"}}]}]}`:       "cache_control must be ephemeral",
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"tool_result"}]}]}]}`: "a tool_result block cannot be here",
	} {
		if _, _, err := anthropic.DecodeRequest([]byte(body)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err %v, want %q", body, err, want)
		}
	}
}

func TestEncodeResponseToolUse(t *testing.T) {
	out, err := anthropic.EncodeResponse(&core.Response{ID: "msg_1", Format: "openai", FinishReason: "tool_calls",
		Content: []core.ContentPart{{Type: core.PartText, Text: "Checking."}},
		ToolCalls: []core.ToolCall{{ID: "call_1", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"A-1"}`)},
			{ID: "call_2", Name: "list_orders"}}}, "small-1")
	if err != nil {
		t.Fatal(err)
	}
	var msg map[string]any
	if err := json.Unmarshal(out, &msg); err != nil {
		t.Fatal(err)
	}
	anthField(t, msg, "content", `[{"type":"text","text":"Checking."},`+
		`{"type":"tool_use","id":"call_1","name":"lookup_order","input":{"order_id":"A-1"}},`+
		`{"type":"tool_use","id":"call_2","name":"list_orders","input":{}}]`)
	anthField(t, msg, "stop_reason", `"tool_use"`)
}

// TestStopReasonWithToolCalls: an answer with tool calls whose finish reason is stop (or none) says tool_use, as
// Anthropic always does with tool_use blocks. OpenAI says stop when tool_choice names one function.
func TestStopReasonWithToolCalls(t *testing.T) {
	call := []core.ToolCall{{ID: "call_1", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"A-1"}`)}}
	for _, c := range []struct {
		finish string
		calls  []core.ToolCall
		want   string
	}{
		{"stop", call, "tool_use"},
		{"", call, "tool_use"},
		{"length", call, "max_tokens"},
		{"stop", nil, "end_turn"},
	} {
		out, err := anthropic.EncodeResponse(&core.Response{ID: "msg_1", Format: "openai", FinishReason: c.finish, ToolCalls: c.calls}, "small-1")
		if err != nil {
			t.Fatal(err)
		}
		var msg map[string]any
		if err := json.Unmarshal(out, &msg); err != nil {
			t.Fatal(err)
		}
		if msg["stop_reason"] != c.want {
			t.Errorf("finish %q with %d calls: stop_reason %v, want %s", c.finish, len(c.calls), msg["stop_reason"], c.want)
		}

		rec := httptest.NewRecorder()
		s := anthropic.NewStreamWriter(rec, "msg_1", "small-1")
		chunk := &core.Chunk{FinishReason: c.finish, Content: []core.ContentPart{{Type: core.PartText, Text: "Checking."}}}
		for _, tc := range c.calls {
			chunk.ToolCalls = append(chunk.ToolCalls, core.ToolCallDelta{ID: tc.ID, Name: tc.Name, Arguments: string(tc.Arguments)})
		}
		if err := s.Write(chunk); err != nil {
			t.Fatal(err)
		}
		if err := s.End(nil); err != nil {
			t.Fatal(err)
		}
		if body := rec.Body.String(); !strings.Contains(body, `"stop_reason":"`+c.want+`"`) {
			t.Errorf("stream, finish %q with %d calls: %s", c.finish, len(c.calls), body)
		}
	}
}

// TestStreamWriterToolCalls: the fragments of two calls arrive interleaved, and each call goes out whole in
// its own tool_use block after the text.
func TestStreamWriterToolCalls(t *testing.T) {
	rec := httptest.NewRecorder()
	s := anthropic.NewStreamWriter(rec, "msg_1", "small-1")
	for _, c := range []*core.Chunk{
		{ID: "chatcmpl-1", Content: []core.ContentPart{{Type: core.PartText, Text: "Checking."}}},
		{ToolCalls: []core.ToolCallDelta{{Index: 0, ID: "call_1", Name: "lookup_order"}}},
		{ToolCalls: []core.ToolCallDelta{{Index: 1, ID: "call_2", Name: "lookup_order"}}},
		{ToolCalls: []core.ToolCallDelta{{Index: 0, Arguments: `{"order_id":"A-1"}`}}},
		{ToolCalls: []core.ToolCallDelta{{Index: 1, Arguments: `{"order_id":"B-2"}`}}},
		{FinishReason: "tool_calls", Usage: &core.Usage{InputTokens: 9, OutputTokens: 4}},
	} {
		if err := s.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.End(nil); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range inEvents(t, rec.Body.String()) {
		data, _ := json.Marshal(ev.data)
		got = append(got, string(data))
	}
	want := []string{
		`{"message":{"content":[],"id":"chatcmpl-1","model":"small-1","role":"assistant","stop_reason":null,"stop_sequence":null,"type":"message","usage":{"input_tokens":0,"output_tokens":0}},"type":"message_start"}`,
		`{"content_block":{"text":"","type":"text"},"index":0,"type":"content_block_start"}`,
		`{"delta":{"text":"Checking.","type":"text_delta"},"index":0,"type":"content_block_delta"}`,
		`{"index":0,"type":"content_block_stop"}`,
		`{"content_block":{"id":"call_1","input":{},"name":"lookup_order","type":"tool_use"},"index":1,"type":"content_block_start"}`,
		`{"delta":{"partial_json":"{\"order_id\":\"A-1\"}","type":"input_json_delta"},"index":1,"type":"content_block_delta"}`,
		`{"index":1,"type":"content_block_stop"}`,
		`{"content_block":{"id":"call_2","input":{},"name":"lookup_order","type":"tool_use"},"index":2,"type":"content_block_start"}`,
		`{"delta":{"partial_json":"{\"order_id\":\"B-2\"}","type":"input_json_delta"},"index":2,"type":"content_block_delta"}`,
		`{"index":2,"type":"content_block_stop"}`,
	}
	if len(got) != len(want)+2 || !reflect.DeepEqual(got[:len(want)], want) {
		t.Fatalf("events\n%s", strings.Join(got, "\n"))
	}
	if d := got[len(want)]; !strings.Contains(d, `"stop_reason":"tool_use"`) || !strings.Contains(d, `"type":"message_delta"`) {
		t.Fatalf("message_delta %s", d)
	}

	// A stream that ends in an error writes none of its kept tool calls.
	rec = httptest.NewRecorder()
	s = anthropic.NewStreamWriter(rec, "msg_2", "small-1")
	if err := s.Write(&core.Chunk{ToolCalls: []core.ToolCallDelta{{Index: 0, ID: "call_1", Name: "lookup_order", Arguments: "{"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.End(&core.VendorError{Kind: core.ErrServer, Message: "the answer ended early"}); err != nil {
		t.Fatal(err)
	}
	if body := rec.Body.String(); strings.Contains(body, "tool_use") || !strings.Contains(body, "event: error") {
		t.Fatalf("stream %s", body)
	}
}
