// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

const toolsSchema = `{"type":"object","properties":{"order_id":{"type":"string"}},"required":["order_id"]}`

// toolsBody is an OpenAI request with every tool field this release carries.
const toolsBody = `{"model":"small-1",` +
	`"messages":[{"role":"user","content":"Where is A-1?"},` +
	`{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup_order","arguments":"{\"order_id\":\"A-1\"}"}}]},` +
	`{"role":"tool","tool_call_id":"call_1","content":"Shipped"}],` +
	`"tools":[{"type":"function","function":{"name":"lookup_order","description":"Find an order","parameters":` + toolsSchema + `,"strict":true}}],` +
	`"tool_choice":{"type":"function","function":{"name":"lookup_order"}},"parallel_tool_calls":false,` +
	`"response_format":{"type":"json_schema","json_schema":{"name":"order","schema":{"type":"object"},"strict":true}}}`

// toolsFunction is lookup_order as a function tool.
const toolsFunction = `{"type":"function","function":{"name":"lookup_order","parameters":` + toolsSchema + `}}`

// toolsJSONEqual asserts that two JSON texts hold the same value.
func toolsJSONEqual(t *testing.T, got, want []byte) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("%v: %s", err, want)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestToolsDecodeEncodeRequest(t *testing.T) {
	req, model, err := openai.DecodeRequest([]byte(toolsBody))
	if err != nil || model != "small-1" {
		t.Fatalf("model %q err %v", model, err)
	}
	want := &core.Request{
		Format: "openai",
		Messages: []core.Message{
			{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Where is A-1?"}}},
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "call_1", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"A-1"}`)}}},
			{Role: core.RoleTool, ToolCallID: "call_1", Content: []core.ContentPart{{Type: core.PartText, Text: "Shipped"}}},
		},
		Tools:          []core.Tool{{Name: "lookup_order", Description: "Find an order", Schema: json.RawMessage(toolsSchema), Strict: true}},
		ToolChoice:     &core.ToolChoice{Mode: "tool", Name: "lookup_order", DisableParallel: true},
		ResponseFormat: &core.ResponseFormat{Type: "json_schema", Name: "order", Schema: json.RawMessage(`{"type":"object"}`), Strict: true},
	}
	if !reflect.DeepEqual(req, want) {
		g, _ := json.Marshal(req)
		w, _ := json.Marshal(want)
		t.Fatalf("decoded\n%s\nwant\n%s", g, w)
	}
	body, err := openai.EncodeRequest(req, core.Target{VendorModel: "small-1"})
	if err != nil {
		t.Fatal(err)
	}
	toolsJSONEqual(t, body, []byte(toolsBody))
}

func TestToolsChoiceModes(t *testing.T) {
	user := `"messages":[{"role":"user","content":"hi"}]`
	for body, want := range map[string]*core.ToolChoice{
		`{` + user + `,"tool_choice":"auto"}`:                                        {Mode: "auto"},
		`{` + user + `,"tool_choice":"none"}`:                                        {Mode: "none"},
		`{` + user + `,"tool_choice":"required"}`:                                    {Mode: "required"},
		`{` + user + `,"tools":[` + toolsFunction + `],"parallel_tool_calls":false}`: {Mode: "auto", DisableParallel: true},
		`{` + user + `,"tool_choice":"none","parallel_tool_calls":false}`:            {Mode: "none", DisableParallel: true},
		`{` + user + `,"tool_choice":"required","parallel_tool_calls":true}`:         {Mode: "required"},
	} {
		req, _, err := openai.DecodeRequest([]byte(body))
		if err != nil || !reflect.DeepEqual(req.ToolChoice, want) {
			t.Fatalf("%s: choice %+v err %v", body, req.ToolChoice, err)
		}
		out, err := openai.EncodeRequest(req, core.Target{VendorModel: "m"})
		if err != nil {
			t.Fatal(err)
		}
		var top map[string]json.RawMessage
		_ = json.Unmarshal(out, &top)
		if _, ok := top["parallel_tool_calls"]; ok != want.DisableParallel {
			t.Fatalf("%s: encoded %s", body, out)
		}
	}
	// With no tools and no tool_choice, parallel_tool_calls makes no choice the vendor would get.
	req, _, err := openai.DecodeRequest([]byte(`{` + user + `,"parallel_tool_calls":false}`))
	if err != nil || req.ToolChoice != nil {
		t.Fatalf("no tools: choice %+v err %v", req.ToolChoice, err)
	}
	if out, err := openai.EncodeRequest(req, core.Target{VendorModel: "m"}); err != nil ||
		strings.Contains(string(out), "tool_choice") || strings.Contains(string(out), "parallel_tool_calls") {
		t.Fatalf("no tools: encoded %s (%v)", out, err)
	}
	req, _, err = openai.DecodeRequest([]byte(`{` + user + `,"response_format":{"type":"json_object"}}`))
	if err != nil || !reflect.DeepEqual(req.ResponseFormat, &core.ResponseFormat{Type: "json_object"}) {
		t.Fatalf("json_object: %+v %v", req.ResponseFormat, err)
	}
	out, err := openai.EncodeRequest(&core.Request{Messages: req.Messages,
		ResponseFormat: &core.ResponseFormat{Type: "json_schema", Schema: json.RawMessage(`{"type":"object"}`)}}, core.Target{VendorModel: "m"})
	if err != nil || !strings.Contains(string(out), `"response_format":{"json_schema":{"name":"response","schema":{"type":"object"},"strict":false},"type":"json_schema"}`) {
		t.Fatalf("json_schema with no name: %s %v", out, err)
	}
}

func TestToolsRefused(t *testing.T) {
	user := `{"role":"user","content":"hi"}`
	for body, want := range map[string]string{
		`{"messages":[{"role":"assistant","content":null,"tool_calls":[{"id":"call_9","type":"function","function":{"name":"f","arguments":"{not json"}}]}]}`:  "tool call call_9 has arguments that are not JSON",
		`{"messages":[` + user + `],"tools":[{"type":"custom","custom":{"name":"f"}}]}`:                                                                        "custom tools are not supported yet",
		`{"messages":[` + user + `],"tools":[{"type":"function","function":{"description":"no name"}}]}`:                                                       "each function tool needs a function with a name",
		`{"messages":[` + user + `],"tool_choice":"sometimes"}`:                                                                                                `tool_choice must be "auto", "none", "required" or a function with a name`,
		`{"messages":[` + user + `],"functions":[{"name":"f"}]}`:                                                                                               "use tools instead of functions",
		`{"messages":[` + user + `,{"role":"tool","content":"42"}]}`:                                                                                           "message 1: a tool message needs a tool_call_id",
		`{"messages":[{"role":"user","content":"hi","tool_calls":[{"id":"c","type":"function","function":{"name":"f","arguments":"{}"}}]}]}`:                   "message 0: only an assistant message has tool_calls",
		`{"messages":[{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"f","arguments":"{}"}}]}]}`:                       "each tool call needs an id and a function name",
		`{"messages":[{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"arguments":"{}"}}]}]}`:                    "each tool call needs an id and a function name",
		`{"messages":[` + user + `,{"role":"tool","tool_call_id":"call_1","content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`: "message 1: a tool message's content must be text",
	} {
		if _, _, err := openai.DecodeRequest([]byte(body)); err == nil || err.Error() != want {
			t.Errorf("%s: error %v, want %q", body, err, want)
		}
	}

	// A tool result can carry only text to an OpenAI-format vendor; IsError has no field there and is dropped.
	msgs := []core.Message{{Role: core.RoleTool, ToolCallID: "toolu_1", IsError: true,
		Content: []core.ContentPart{{Type: core.PartText, Text: "Not "}, {Type: core.PartText, Text: "found"}}}}
	out, err := openai.EncodeRequest(&core.Request{Format: "anthropic", Messages: msgs}, core.Target{VendorModel: "m"})
	if err != nil {
		t.Fatal(err)
	}
	toolsJSONEqual(t, out, []byte(`{"model":"m","messages":[{"role":"tool","tool_call_id":"toolu_1","content":"Not found"}]}`))
	msgs[0].Content = append(msgs[0].Content, core.ContentPart{Type: core.PartImage, ImageURL: "https://example.com/a.png"})
	if _, err := openai.EncodeRequest(&core.Request{Messages: msgs}, core.Target{VendorModel: "m"}); err == nil ||
		err.Error() != "a tool result with a image part cannot be sent to an OpenAI-format vendor" {
		t.Fatalf("image in a tool result: %v", err)
	}
}

const toolsAnswer = `{"id":"chatcmpl-t1","object":"chat.completion","created":1,"model":"small-1",` +
	`"choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function",` +
	`"function":{"name":"lookup_order","arguments":"ARGS"}}]},"finish_reason":"tool_calls"}],` +
	`"usage":{"prompt_tokens":20,"completion_tokens":7,"total_tokens":27}}`

func TestToolsResponse(t *testing.T) {
	resp, err := openai.DecodeResponse([]byte(strings.Replace(toolsAnswer, "ARGS", `{\"order_id\":\"A-1\"}`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	want := []core.ToolCall{{ID: "call_1", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"A-1"}`)}}
	if !reflect.DeepEqual(resp.ToolCalls, want) || resp.FinishReason != "tool_calls" || len(resp.Content) != 0 {
		t.Fatalf("response %+v", resp)
	}

	resp, err = openai.DecodeResponse([]byte(strings.Replace(toolsAnswer, "ARGS", "", 1)))
	if err != nil || string(resp.ToolCalls[0].Arguments) != "{}" {
		t.Fatalf("empty arguments: %+v %v", resp, err)
	}

	resp, err = openai.DecodeResponse([]byte(strings.Replace(toolsAnswer, "ARGS", "{", 1)))
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput || strings.Contains(ve.Message, "{") || resp == nil || resp.Usage.InputTokens != 20 {
		t.Fatalf("arguments that are not JSON: %+v %v", resp, err)
	}

	out, err := openai.EncodeResponse(&core.Response{ID: "r1", FinishReason: "tool_calls",
		ToolCalls: []core.ToolCall{{ID: "toolu_1", Name: "lookup_order", Arguments: json.RawMessage(`{ "order_id" : "A-1" }`)}}}, "small-1", 7)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Choices []struct {
			Message      map[string]json.RawMessage `json:"message"`
			FinishReason string                     `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(out, &got); err != nil || len(got.Choices) != 1 {
		t.Fatalf("%s: %v", out, err)
	}
	m := got.Choices[0].Message
	if string(m["content"]) != "null" || got.Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("answer %s", out)
	}
	toolsJSONEqual(t, m["tool_calls"], []byte(`[{"id":"toolu_1","type":"function","function":{"name":"lookup_order","arguments":"{\"order_id\":\"A-1\"}"}}]`))

	// With text as well, content is the text.
	out, err = openai.EncodeResponse(&core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "Checking."}},
		ToolCalls: want, FinishReason: "tool_calls"}, "small-1", 7)
	if err != nil || !strings.Contains(string(out), `"content":"Checking."`) || !strings.Contains(string(out), `"tool_calls":[`) {
		t.Fatalf("answer with text %s %v", out, err)
	}
}

// sentResponseFormat returns the type of the response_format in an OpenAI request body, "" when it has
// none, and whether the key is there at all.
func sentResponseFormat(t *testing.T, body []byte) (string, bool) {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	raw, ok := top["response_format"]
	if !ok {
		return "", false
	}
	var rf struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &rf); err != nil {
		t.Fatalf("response_format %s: %v", raw, err)
	}
	return rf.Type, true
}

// TestChatSchemaMode: Chat reports how it sent the response format, and the vendor got it that way.
func TestChatSchemaMode(t *testing.T) {
	for _, c := range []struct {
		name   string
		format *core.ResponseFormat
		mode   string
	}{
		{"json_schema", &core.ResponseFormat{Type: "json_schema", Name: "r", Schema: json.RawMessage(`{"type":"object"}`)}, "json_schema"},
		{"json_object", &core.ResponseFormat{Type: "json_object"}, "json_object"},
		{"text", &core.ResponseFormat{Type: "text"}, ""},
		{"none", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			req := hello()
			req.ResponseFormat = c.format
			resp, err := openai.New(http.DefaultClient).Chat(context.Background(), target(fv), req)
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
			if sent, _ := sentResponseFormat(t, got[0].Body); sent != c.mode {
				t.Errorf("the vendor got response_format.type %q, want %q", sent, c.mode)
			}
		})
	}
}

// TestBilledRefusalKeepsSchemaMode: an answer the vendor billed and bobr refuses still says how the response
// format was sent, since its row is written from that response.
func TestBilledRefusalKeepsSchemaMode(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Body: `{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,` +
		`"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":0}}`})
	req := hello()
	req.ResponseFormat = &core.ResponseFormat{Type: "json_object"}
	resp, err := openai.New(http.DefaultClient).Chat(context.Background(), target(fv), req)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrEmptyOutput || resp == nil || resp.Usage.InputTokens != 3 || resp.SchemaMode != "json_object" {
		t.Fatalf("response %+v, err %v; want empty_output with usage and SchemaMode json_object", resp, err)
	}
}

// TestJSONOutputModeMatchesTheBody: for every response format, with and without a caller's tool, the body
// EncodeRequest writes holds response_format of the type the mode names, and nothing else for JSON output:
// no response_format at all when the mode is "", and never a tool bobr added.
func TestJSONOutputModeMatchesTheBody(t *testing.T) {
	fv := fakevendor.Start(t)
	tg := target(fv)
	formats := []*core.ResponseFormat{
		nil,
		{Type: ""},
		{Type: "text"},
		{Type: "json_object"},
		{Type: "json_schema", Name: "r", Schema: json.RawMessage(`{"type":"object"}`)},
		{Type: "json_schema", Strict: true, Schema: json.RawMessage(toolsSchema)},
		{Type: "json_schema"},
	}
	for _, rf := range formats {
		for _, tools := range [][]core.Tool{nil, {{Name: "lookup_order", Schema: json.RawMessage(toolsSchema)}}} {
			req := hello()
			req.ResponseFormat, req.Tools = rf, tools
			resp, err := openai.New(http.DefaultClient).Chat(context.Background(), tg, req)
			if err != nil {
				t.Fatalf("%+v: %v", rf, err)
			}
			mode := resp.SchemaMode
			if mode != "" && mode != "json_object" && mode != "json_schema" {
				t.Fatalf("%+v: SchemaMode %q", rf, mode)
			}
			body, err := openai.EncodeRequest(req, tg)
			if err != nil {
				t.Fatalf("%+v: %v", rf, err)
			}
			sent, present := sentResponseFormat(t, body)
			if sent != mode || present != (mode != "") {
				t.Errorf("%+v with %d tools: mode %q, body response_format %q (present %v)", rf, len(tools), mode, sent, present)
			}
			var top struct {
				Tools []json.RawMessage `json:"tools"`
			}
			if err := json.Unmarshal(body, &top); err != nil {
				t.Fatal(err)
			}
			if len(top.Tools) != len(tools) {
				t.Errorf("%+v: %d tools sent, the caller gave %d", rf, len(top.Tools), len(tools))
			}
		}
	}
}
