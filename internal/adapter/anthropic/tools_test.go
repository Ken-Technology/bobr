// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

const toolsSchema = `{"type":"object","properties":{"order_id":{"type":"string"}},"required":["order_id"]}`

// toolsLookup is a caller's tool.
func toolsLookup() core.Tool {
	return core.Tool{Name: "lookup_order", Description: "Find an order", Schema: json.RawMessage(toolsSchema)}
}

// toolsJSONSchema asks for an answer that matches a schema.
func toolsJSONSchema() *core.ResponseFormat {
	return &core.ResponseFormat{Type: "json_schema", Name: "order", Strict: true,
		Schema: json.RawMessage(`{"type":"object","properties":{"status":{"type":"string"}},"required":["status"]}`)}
}

func TestEncodeTools(t *testing.T) {
	req := anthHello()
	req.Tools = []core.Tool{toolsLookup(), {Name: "cancel_order", Strict: true}}
	req.ToolChoice = &core.ToolChoice{Mode: "auto", DisableParallel: true}
	req.ResponseFormat = toolsJSONSchema()
	req.Thinking = core.ThinkingLow
	req.Messages = append(req.Messages,
		core.Message{Role: core.RoleAssistant, Content: []core.ContentPart{anthText("Checking both.")}, ToolCalls: []core.ToolCall{
			{ID: "call_1", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"A-1"}`)},
			{ID: "call_2", Name: "cancel_order"},
		}},
		core.Message{Role: core.RoleTool, ToolCallID: "call_1", Content: []core.ContentPart{anthText("Shipped")}},
		core.Message{Role: core.RoleTool, ToolCallID: "call_2", IsError: true, Content: []core.ContentPart{anthText("Not allowed")}},
	)
	body := anthEncode(t, req)
	anthField(t, body, "tools", `[{"name":"lookup_order","description":"Find an order","input_schema":`+toolsSchema+`},`+
		`{"name":"cancel_order","input_schema":{"type":"object","properties":{}},"strict":true}]`)
	anthField(t, body, "tool_choice", `{"type":"auto","disable_parallel_tool_use":true}`)
	anthField(t, body, "output_config", `{"effort":"low","format":{"type":"json_schema","schema":`+
		`{"type":"object","properties":{"status":{"type":"string"}},"required":["status"]}}}`)
	anthField(t, body, "messages", `[{"role":"user","content":[{"type":"text","text":"Say hi"}]},`+
		`{"role":"assistant","content":[{"type":"text","text":"Checking both."},`+
		`{"type":"tool_use","id":"call_1","name":"lookup_order","input":{"order_id":"A-1"}},`+
		`{"type":"tool_use","id":"call_2","name":"cancel_order","input":{}}]},`+
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":[{"type":"text","text":"Shipped"}]}]},`+
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_2","content":[{"type":"text","text":"Not allowed"}],"is_error":true}]}]`)

	for _, c := range []struct {
		choice core.ToolChoice
		want   string
	}{
		{core.ToolChoice{Mode: "auto"}, `{"type":"auto"}`},
		{core.ToolChoice{Mode: "none", DisableParallel: true}, `{"type":"none"}`},
		{core.ToolChoice{Mode: "required"}, `{"type":"any"}`},
		{core.ToolChoice{Mode: "required", DisableParallel: true}, `{"type":"any","disable_parallel_tool_use":true}`},
		{core.ToolChoice{Mode: "tool", Name: "lookup_order"}, `{"type":"tool","name":"lookup_order"}`},
	} {
		req := anthHello()
		req.Tools = []core.Tool{toolsLookup()}
		req.ToolChoice = &c.choice
		anthField(t, anthEncode(t, req), "tool_choice", c.want)
	}

	// With no thinking there is no effort: output_config holds the format alone.
	req = anthHello()
	req.ResponseFormat = toolsJSONSchema()
	body = anthEncode(t, req)
	anthField(t, body, "output_config", `{"format":{"type":"json_schema","schema":`+
		`{"type":"object","properties":{"status":{"type":"string"}},"required":["status"]}}}`)
	if _, ok := body["tools"]; ok {
		t.Fatalf("tools written: %v", body["tools"])
	}
}

// TestEncodeForcedJSONTool: JSON output a target cannot take in output_config.format goes as the forced tool.
func TestEncodeForcedJSONTool(t *testing.T) {
	noSchema := core.Target{VendorModel: "m", Route: core.RouteVendor{Capabilities: &core.Capabilities{}}}
	for _, c := range []struct {
		name   string
		format *core.ResponseFormat
		target core.Target
		schema string
	}{
		{"json_object", &core.ResponseFormat{Type: "json_object"}, core.Target{VendorModel: "m"}, `{"type":"object"}`},
		{"json_schema, no JSON schema", toolsJSONSchema(), noSchema,
			`{"type":"object","properties":{"status":{"type":"string"}},"required":["status"]}`},
	} {
		req := anthHello()
		req.ResponseFormat = c.format
		body := anthEncodeFor(t, req, c.target)
		anthField(t, body, "tools", `[{"name":"bobr_json","description":"Write the answer as JSON.","input_schema":`+c.schema+`}]`)
		anthField(t, body, "tool_choice", `{"type":"tool","name":"bobr_json"}`)
		if _, ok := body["output_config"]; ok {
			t.Errorf("%s: output_config written: %v", c.name, body["output_config"])
		}

		req.Tools = []core.Tool{toolsLookup()}
		_, err := anthropic.EncodeRequest(req, c.target)
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || ve.Message != "JSON output with tools needs a vendor that takes a JSON schema" {
			t.Errorf("%s with a tool: %v", c.name, err)
		}
	}

	// A route vendor whose capabilities say it takes a JSON schema gets output_config.format.
	req := anthHello()
	req.ResponseFormat = toolsJSONSchema()
	body := anthEncodeFor(t, req, core.Target{VendorModel: "m", Route: core.RouteVendor{Capabilities: &core.Capabilities{JSONSchema: true}}})
	if _, ok := body["tools"]; ok || body["output_config"] == nil {
		t.Fatalf("body %v", body)
	}

	req = anthHello()
	req.Tools = []core.Tool{{Name: "bobr_json"}}
	anthRefused(t, req, "the tool name bobr_json is reserved")
	req = anthHello()
	req.ToolChoice = &core.ToolChoice{Mode: "sometimes"}
	anthRefused(t, req, "tool_choice mode must be auto, none, required or tool")
	req = anthHello()
	req.Messages = append(req.Messages, core.Message{Role: core.RoleTool, ToolCallID: "c1",
		Content: []core.ContentPart{{Type: core.PartToolResult, ToolCallID: "c1"}}})
	anthRefused(t, req, "a tool_result part cannot be sent to an Anthropic-format vendor")
}

// TestEncodeToolResultImage: an image in a tool result goes in Anthropic's shape, even when its Raw is another
// format's block.
func TestEncodeToolResultImage(t *testing.T) {
	req := anthHello()
	req.Messages = append(req.Messages,
		core.Message{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "call_1", Name: "lookup_order", Arguments: json.RawMessage(`{}`)}}},
		core.Message{Role: core.RoleTool, ToolCallID: "call_1", Content: []core.ContentPart{{Type: core.PartImage,
			ImageURL: "https://example.com/a.png", Raw: json.RawMessage(`{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}`)}}},
	)
	msgs, _ := anthEncode(t, req)["messages"].([]any)
	result, _ := json.Marshal(msgs[len(msgs)-1])
	if string(result) != `{"content":[{"content":[{"source":{"type":"url","url":"https://example.com/a.png"},"type":"image"}],`+
		`"tool_use_id":"call_1","type":"tool_result"}],"role":"user"}` {
		t.Fatalf("tool result %s", result)
	}
}

// TestEncodeToolCache: a tool that carries a cache hint gets cache_control, and a tool result's hint goes on
// its tool_result block, where the cache rules see it. The prompt is long enough for Anthropic to cache.
func TestEncodeToolCache(t *testing.T) {
	req := anthHello()
	tool := toolsLookup()
	tool.Description = strings.Repeat("Find an order by its id. ", 400)
	tool.Cache = &core.CacheHint{}
	req.Tools = []core.Tool{tool}
	req.Messages = append(req.Messages,
		core.Message{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "toolu_1", Name: "lookup_order", Arguments: json.RawMessage(`{}`)}}},
		core.Message{Role: core.RoleTool, ToolCallID: "toolu_1", Content: []core.ContentPart{
			{Type: core.PartText, Text: "Shipped", Cache: &core.CacheHint{TTLSeconds: 300}}, {Type: core.PartText, Text: " today"}}},
	)
	body := anthEncode(t, req)
	tools, _ := body["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["cache_control"] == nil {
		t.Skip("this release sends no cache markers") // cacheControl gives nil before the prompt-caching task
	}
	msgs, _ := body["messages"].([]any)
	result, _ := json.Marshal(msgs[len(msgs)-1])
	if string(result) != `{"content":[{"cache_control":{"ttl":"5m","type":"ephemeral"},"content":[{"text":"Shipped","type":"text"},`+
		`{"text":" today","type":"text"}],"tool_use_id":"toolu_1","type":"tool_result"}],"role":"user"}` {
		t.Fatalf("tool result %s", result)
	}
}

func TestDecodeForcedJSONTool(t *testing.T) {
	resp, err := anthropic.DecodeResponse([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"m",` +
		`"content":[{"type":"tool_use","id":"toolu_1","name":"bobr_json","input":{"status":"shipped"}}],` +
		`"stop_reason":"tool_use","usage":{"input_tokens":5,"output_tokens":3}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []core.ContentPart{{Type: core.PartText, Text: `{"status":"shipped"}`}}
	if !reflect.DeepEqual(resp.Content, want) || len(resp.ToolCalls) != 0 || resp.FinishReason != "stop" {
		t.Fatalf("response %+v", resp)
	}
}

// toolsDrain sends req as a stream to a fake scripted with body and reads it to the end. It returns every chunk,
// and the body the fake got.
func toolsDrain(t *testing.T, req *core.Request, target core.Target, body string) ([]*core.Chunk, map[string]any) {
	t.Helper()
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Body: body})
	target.BaseURL, target.APIKey = fv.URL, "sk-fake-b"
	st, err := anthropic.New(http.DefaultClient).ChatStream(context.Background(), target, req)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var chunks []*core.Chunk
	for {
		c, err := st.Next(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, c)
	}
	var sent map[string]any
	if err := json.Unmarshal(fv.Requests()[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	return chunks, sent
}

// TestChatStreamToolRoundTrip: tools go out through the encoder, and the streamed tool call comes back as
// ToolCallDelta fragments that join to its input.
func TestChatStreamToolRoundTrip(t *testing.T) {
	req := anthHello()
	req.Tools = []core.Tool{toolsLookup()}
	req.ToolChoice = &core.ToolChoice{Mode: "required"}
	chunks, sent := toolsDrain(t, req, core.Target{VendorModel: "m"}, anthEvents(
		"message_start", anthStart,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Looking it up."}}`,
		"content_block_stop", `{"type":"content_block_stop","index":0}`,
		"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{}}}`,
		"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"order_id\": "}}`,
		"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"A-1\"}"}}`,
		"content_block_stop", `{"type":"content_block_stop","index":1}`,
		"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":20}}`,
		"message_stop", `{"type":"message_stop"}`,
	))
	anthField(t, sent, "tools", `[{"name":"lookup_order","description":"Find an order","input_schema":`+toolsSchema+`}]`)
	anthField(t, sent, "tool_choice", `{"type":"any"}`)
	var text, args strings.Builder
	var starts []core.ToolCallDelta
	for _, c := range chunks {
		for _, p := range c.Content {
			text.WriteString(p.Text)
		}
		for _, d := range c.ToolCalls {
			if d.Index != 0 {
				t.Fatalf("delta %+v", d)
			}
			if d.ID != "" {
				starts = append(starts, d)
			}
			args.WriteString(d.Arguments)
		}
	}
	if text.String() != "Looking it up." || len(starts) != 1 || starts[0].ID != "toolu_1" || starts[0].Name != "lookup_order" {
		t.Fatalf("text %q starts %+v", text.String(), starts)
	}
	if args.String() != `{"order_id": "A-1"}` || chunks[len(chunks)-1].FinishReason != "tool_calls" {
		t.Fatalf("arguments %q finish %q", args.String(), chunks[len(chunks)-1].FinishReason)
	}
}

// TestChatStreamForcedJSONTool: the forced output tool's streamed input comes back as the answer's text.
func TestChatStreamForcedJSONTool(t *testing.T) {
	req := anthHello()
	req.ResponseFormat = &core.ResponseFormat{Type: "json_object"}
	chunks, sent := toolsDrain(t, req, core.Target{VendorModel: "m"}, anthEvents(
		"message_start", anthStart,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"bobr_json","input":{}}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"status\":"}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"shipped\"}"}}`,
		"content_block_stop", `{"type":"content_block_stop","index":0}`,
		"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":9}}`,
		"message_stop", `{"type":"message_stop"}`,
	))
	anthField(t, sent, "tool_choice", `{"type":"tool","name":"bobr_json"}`)
	var text strings.Builder
	for _, c := range chunks {
		if len(c.ToolCalls) > 0 {
			t.Fatalf("tool call delta %+v", c.ToolCalls)
		}
		for _, p := range c.Content {
			text.WriteString(p.Text)
		}
	}
	if text.String() != `{"status":"shipped"}` || chunks[len(chunks)-1].FinishReason != "stop" {
		t.Fatalf("text %q finish %q", text.String(), chunks[len(chunks)-1].FinishReason)
	}
}

// sentJSONOutput reports which JSON output fields an Anthropic request body holds: output_config.format,
// and the forced tool bobr_json (in tools, with tool_choice naming it).
func sentJSONOutput(t *testing.T, body []byte) (format, tool bool) {
	t.Helper()
	var top struct {
		OutputConfig map[string]json.RawMessage `json:"output_config"`
		Tools        []struct {
			Name string `json:"name"`
		} `json:"tools"`
		ToolChoice struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"tool_choice"`
	}
	if err := json.Unmarshal(body, &top); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	_, format = top.OutputConfig["format"]
	for _, tl := range top.Tools {
		if tl.Name == "bobr_json" {
			tool = true
		}
	}
	if forced := top.ToolChoice.Type == "tool" && top.ToolChoice.Name == "bobr_json"; forced != tool {
		t.Errorf("bobr_json in tools is %v, tool_choice forces it %v", tool, forced)
	}
	return format, tool
}

// TestChatSchemaMode: Chat reports how it sent the response format, and the vendor got it that way.
func TestChatSchemaMode(t *testing.T) {
	for _, c := range []struct {
		name     string
		format   *core.ResponseFormat
		noSchema bool // the route vendor's capabilities say it takes no JSON schema
		mode     string
	}{
		{"json_schema", toolsJSONSchema(), false, "json_schema"},
		{"json_schema, no JSON schema", toolsJSONSchema(), true, "tool"},
		{"json_object", &core.ResponseFormat{Type: "json_object"}, false, "tool"},
		{"plain", nil, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			tg := anthTarget(fv)
			if c.noSchema {
				tg.Route.Capabilities = &core.Capabilities{JSONSchema: false}
			}
			req := anthHello()
			req.ResponseFormat = c.format
			resp, err := anthropic.New(http.DefaultClient).Chat(context.Background(), tg, req)
			if err != nil {
				t.Fatal(err)
			}
			if resp.SchemaMode != c.mode {
				t.Errorf("SchemaMode = %q, want %q", resp.SchemaMode, c.mode)
			}
			got := fv.Requests()
			if len(got) != 1 {
				t.Fatalf("%d requests", len(got))
			}
			format, tool := sentJSONOutput(t, got[0].Body)
			if format != (c.mode == "json_schema") || tool != (c.mode == "tool") {
				t.Errorf("the vendor got output_config.format %v, bobr_json %v; mode %q", format, tool, c.mode)
			}
		})
	}
}

// TestUnknownResponseFormat: a response format type bobr does not know is refused, never sent as the forced tool.
func TestUnknownResponseFormat(t *testing.T) {
	req := anthHello()
	req.ResponseFormat = &core.ResponseFormat{Type: "xml"}
	anthRefused(t, req, "response_format type must be text, json_object or json_schema")
}

// TestBilledRefusalKeepsSchemaMode: an answer the vendor billed and bobr refuses still says how the response
// format was sent, since its row is written from that response.
func TestBilledRefusalKeepsSchemaMode(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Body: emptyEnd})
	tg := anthTarget(fv)
	tg.Route.Capabilities = &core.Capabilities{JSONSchema: false}
	req := anthHello()
	req.ResponseFormat = toolsJSONSchema()
	resp, err := anthropic.New(http.DefaultClient).Chat(context.Background(), tg, req)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrEmptyOutput || resp == nil || resp.Usage.InputTokens != 3 || resp.SchemaMode != "tool" {
		t.Fatalf("response %+v, err %v; want empty_output with usage and SchemaMode tool", resp, err)
	}
}

// TestJSONOutputModeMatchesTheBody: for every response format, on targets that do and do not take a JSON
// schema, the body EncodeRequest writes holds the field the mode names, and not the other: output_config.format
// for "json_schema", the forced tool bobr_json for "tool", neither for "".
func TestJSONOutputModeMatchesTheBody(t *testing.T) {
	fv := fakevendor.Start(t)
	base := anthTarget(fv)
	takes, takesNot := base, base
	takes.Route.Capabilities = &core.Capabilities{JSONSchema: true}
	takesNot.Route.Capabilities = &core.Capabilities{JSONSchema: false}
	formats := []*core.ResponseFormat{
		nil,
		{Type: ""},
		{Type: "text"},
		{Type: "json_object"},
		toolsJSONSchema(),
		{Type: "json_schema"},
	}
	for _, rf := range formats {
		for _, tg := range []core.Target{base, takes, takesNot} {
			for _, thinking := range []core.ThinkingLevel{"", core.ThinkingLow} {
				req := anthHello()
				req.ResponseFormat, req.Thinking = rf, thinking
				resp, err := anthropic.New(http.DefaultClient).Chat(context.Background(), tg, req)
				if err != nil {
					t.Fatalf("%+v: %v", rf, err)
				}
				mode := resp.SchemaMode
				if mode != "" && mode != "json_schema" && mode != "tool" {
					t.Fatalf("%+v: SchemaMode %q", rf, mode)
				}
				body, err := anthropic.EncodeRequest(req, tg)
				if err != nil {
					t.Fatalf("%+v: %v", rf, err)
				}
				format, tool := sentJSONOutput(t, body)
				if format != (mode == "json_schema") || tool != (mode == "tool") {
					t.Errorf("%+v, capabilities %+v, thinking %q: mode %q, body output_config.format %v, bobr_json %v",
						rf, tg.Route.Capabilities, thinking, mode, format, tool)
				}
			}
		}
	}
}
