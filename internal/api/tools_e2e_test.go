// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const toolsLookup = `{"name":"lookup_order","description":"Find an order",` +
	`"input_schema":{"type":"object","properties":{"order_id":{"type":"string"}},"required":["order_id"]}}`

// toolsOpenAICall is what an OpenAI-format vendor answers when the model calls lookup_order.
const toolsOpenAICall = `{"id":"chatcmpl-t1","object":"chat.completion","created":1,"model":"small-1",` +
	`"choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function",` +
	`"function":{"name":"lookup_order","arguments":"{\"order_id\":\"A-1\"}"}}]},"finish_reason":"tool_calls"}],` +
	`"usage":{"prompt_tokens":20,"completion_tokens":7,"total_tokens":27}}`

func toolsMessages(t *testing.T, srv *servertest.Server, body string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/messages", body, "Authorization", "", "x-api-key", srv.AdminKey,
		core.HeaderOperation, "support.reply")
}

func toolsJSON(t *testing.T, raw []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return v
}

func TestToolCallAnthropicToOpenAIEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeA.Script(fakevendor.Reply{Body: toolsOpenAICall})

	// Turn 1: the model calls the tool.
	resp, body := toolsMessages(t, srv, `{"model":"small-1","max_tokens":100,"tools":[`+toolsLookup+`],`+
		`"tool_choice":{"type":"any","disable_parallel_tool_use":true},"messages":[{"role":"user","content":"Where is A-1?"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	got := toolsJSON(t, body).(map[string]any)
	wantContent := toolsJSON(t, []byte(`[{"type":"tool_use","id":"call_1","name":"lookup_order","input":{"order_id":"A-1"}}]`))
	if got["stop_reason"] != "tool_use" || !reflect.DeepEqual(got["content"], wantContent) {
		t.Fatalf("answer %s", body)
	}
	sent := toolsJSON(t, fakeA.Requests()[0].Body).(map[string]any)
	wantTools := toolsJSON(t, []byte(`[{"type":"function","function":{"name":"lookup_order","description":"Find an order",`+
		`"parameters":{"type":"object","properties":{"order_id":{"type":"string"}},"required":["order_id"]}}}]`))
	if !reflect.DeepEqual(sent["tools"], wantTools) || sent["tool_choice"] != "required" || sent["parallel_tool_calls"] != false {
		t.Fatalf("fake-a got %s", fakeA.Requests()[0].Body)
	}

	// Turn 2: the caller sends the result back.
	resp, body = toolsMessages(t, srv, `{"model":"small-1","max_tokens":100,"tools":[`+toolsLookup+`],"messages":[`+
		`{"role":"user","content":"Where is A-1?"},`+
		`{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"lookup_order","input":{"order_id":"A-1"}}]},`+
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"Shipped"}]}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("turn 2 status %d: %s", resp.StatusCode, body)
	}
	sent = toolsJSON(t, fakeA.Requests()[1].Body).(map[string]any)
	wantMessages := toolsJSON(t, []byte(`[{"role":"user","content":"Where is A-1?"},`+
		`{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup_order","arguments":"{\"order_id\":\"A-1\"}"}}]},`+
		`{"role":"tool","tool_call_id":"call_1","content":"Shipped"}]`))
	if !reflect.DeepEqual(sent["messages"], wantMessages) {
		t.Fatalf("fake-a turn 2 got %s", fakeA.Requests()[1].Body)
	}
}

// toolsOpenAIFunction is lookup_order as an OpenAI function tool.
const toolsOpenAIFunction = `{"type":"function","function":{"name":"lookup_order","description":"Find an order",` +
	`"parameters":{"type":"object","properties":{"order_id":{"type":"string"}},"required":["order_id"]}}}`

// toolsAnthropicCall is what an Anthropic-format vendor answers when the model calls lookup_order.
const toolsAnthropicCall = `{"id":"msg_t1","type":"message","role":"assistant","model":"small-1",` +
	`"content":[{"type":"text","text":"Let me check."},` +
	`{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{ "order_id" : "A-1" }}],` +
	`"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":20,"output_tokens":9}}`

// toolsOrderSchema is the schema of a JSON answer.
const toolsOrderSchema = `{"type":"object","properties":{"status":{"type":"string"}},"required":["status"],"additionalProperties":false}`

// toolsOnFakeB starts bobr with small-1 routed to fake-b alone, an Anthropic-format vendor that demands its key.
func toolsOnFakeB(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	anthPut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},`+
		`"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	return srv, fakeB
}

// toolsChat posts an OpenAI chat completion and decodes its 200 answer's one choice.
func toolsChat(t *testing.T, srv *servertest.Server, body string) (content json.RawMessage, calls []any, finish string) {
	t.Helper()
	resp, raw := srv.Do(t, "POST", "/v1/chat/completions", body, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content   json.RawMessage `json:"content"`
				ToolCalls []any           `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Choices) != 1 {
		t.Fatalf("answer %s (%v)", raw, err)
	}
	c := out.Choices[0]
	return c.Message.Content, c.Message.ToolCalls, c.FinishReason
}

func TestToolCallOpenAIToAnthropicEndToEnd(t *testing.T) {
	srv, fakeB := toolsOnFakeB(t)
	fakeB.Script(fakevendor.Reply{Body: toolsAnthropicCall})

	// Turn 1: the model calls the tool.
	content, calls, finish := toolsChat(t, srv, `{"model":"small-1","tools":[`+toolsOpenAIFunction+`],"tool_choice":"required",`+
		`"messages":[{"role":"user","content":"Where is A-1?"}]}`)
	wantCalls := toolsJSON(t, []byte(`[{"id":"toolu_1","type":"function","function":{"name":"lookup_order","arguments":"{\"order_id\":\"A-1\"}"}}]`))
	if finish != "tool_calls" || string(content) != `"Let me check."` || !reflect.DeepEqual(any(calls), wantCalls) {
		t.Fatalf("answer content %s calls %v finish %q", content, calls, finish)
	}
	sent := toolsJSON(t, fakeB.Requests()[0].Body).(map[string]any)
	wantTools := toolsJSON(t, []byte(`[`+toolsLookup+`]`))
	if !reflect.DeepEqual(sent["tools"], wantTools) || !reflect.DeepEqual(sent["tool_choice"], map[string]any{"type": "any"}) {
		t.Fatalf("fake-b got %s", fakeB.Requests()[0].Body)
	}

	// Turn 2: the caller sends the result back.
	toolsChat(t, srv, `{"model":"small-1","tools":[`+toolsOpenAIFunction+`],"messages":[`+
		`{"role":"user","content":"Where is A-1?"},`+
		`{"role":"assistant","content":null,"tool_calls":[{"id":"toolu_1","type":"function","function":{"name":"lookup_order","arguments":"{\"order_id\":\"A-1\"}"}}]},`+
		`{"role":"tool","tool_call_id":"toolu_1","content":"Shipped"}]}`)
	sent = toolsJSON(t, fakeB.Requests()[1].Body).(map[string]any)
	wantMessages := toolsJSON(t, []byte(`[{"role":"user","content":[{"type":"text","text":"Where is A-1?"}]},`+
		`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{"order_id":"A-1"}}]},`+
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"Shipped"}]}]}]`))
	if !reflect.DeepEqual(sent["messages"], wantMessages) {
		t.Fatalf("fake-b turn 2 got %s", fakeB.Requests()[1].Body)
	}
}

func TestJSONSchemaOpenAIToAnthropicEndToEnd(t *testing.T) {
	srv, fakeB := toolsOnFakeB(t)
	body := `{"model":"small-1","messages":[{"role":"user","content":"Status of A-1?"}],` +
		`"response_format":{"type":"json_schema","json_schema":{"name":"order","schema":` + toolsOrderSchema + `,"strict":true}}}`
	wantSchema := toolsJSON(t, []byte(toolsOrderSchema))

	// The route vendor takes a JSON schema: output_config.format.
	fakeB.Script(fakevendor.Reply{Text: `{"status":"shipped"}`})
	content, calls, finish := toolsChat(t, srv, body)
	if string(content) != `"{\"status\":\"shipped\"}"` || len(calls) != 0 || finish != "stop" {
		t.Fatalf("answer content %s calls %v finish %q", content, calls, finish)
	}
	sent := toolsJSON(t, fakeB.Requests()[0].Body).(map[string]any)
	format, _ := sent["output_config"].(map[string]any)["format"].(map[string]any)
	if format["type"] != "json_schema" || !reflect.DeepEqual(format["schema"], wantSchema) || len(format) != 2 || sent["tools"] != nil {
		t.Fatalf("fake-b got %s", fakeB.Requests()[0].Body)
	}

	// The route vendor's capabilities say it takes no JSON schema: the forced tool bobr_json.
	anthPut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},`+
		`"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"small-1","capabilities":{"thinking_levels":["low","medium","high"]}}]}]}`)
	fakeB.Script(fakevendor.Reply{Body: `{"id":"msg_j1","type":"message","role":"assistant","model":"small-1",` +
		`"content":[{"type":"tool_use","id":"toolu_1","name":"bobr_json","input":{"status":"shipped"}}],` +
		`"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":20,"output_tokens":9}}`})
	content, calls, finish = toolsChat(t, srv, body)
	if string(content) != `"{\"status\":\"shipped\"}"` || len(calls) != 0 || finish != "stop" {
		t.Fatalf("forced tool: answer content %s calls %v finish %q", content, calls, finish)
	}
	sent = toolsJSON(t, fakeB.Requests()[1].Body).(map[string]any)
	wantTools := []any{map[string]any{"name": "bobr_json", "description": "Write the answer as JSON.", "input_schema": wantSchema}}
	cfg, _ := sent["output_config"].(map[string]any)
	if !reflect.DeepEqual(sent["tools"], wantTools) || cfg["format"] != nil ||
		!reflect.DeepEqual(sent["tool_choice"], map[string]any{"type": "tool", "name": "bobr_json"}) {
		t.Fatalf("fake-b got %s", fakeB.Requests()[1].Body)
	}
}

// TestToolsNativeEndToEnd: the native route carries tools and a JSON schema to the vendor.
func TestToolsNativeEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	resp, body := srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply","request":{`+
		`"messages":[{"role":"user","content":[{"type":"text","text":"Where is A-1?"}]}],`+
		`"tools":[{"name":"lookup_order","description":"Find an order","schema":{"type":"object","properties":{"order_id":{"type":"string"}}},"strict":true}],`+
		`"tool_choice":{"mode":"auto","disable_parallel":true},`+
		`"response_format":{"type":"json_schema","name":"order","schema":`+toolsOrderSchema+`,"strict":true}}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	sent := toolsJSON(t, fakeA.Requests()[0].Body).(map[string]any)
	wantTools := toolsJSON(t, []byte(`[{"type":"function","function":{"name":"lookup_order","description":"Find an order",`+
		`"parameters":{"type":"object","properties":{"order_id":{"type":"string"}}},"strict":true}}]`))
	wantFormat := toolsJSON(t, []byte(`{"type":"json_schema","json_schema":{"name":"order","schema":`+toolsOrderSchema+`,"strict":true}}`))
	if !reflect.DeepEqual(sent["tools"], wantTools) || sent["tool_choice"] != "auto" || sent["parallel_tool_calls"] != false ||
		!reflect.DeepEqual(sent["response_format"], wantFormat) {
		t.Fatalf("fake-a got %s", fakeA.Requests()[0].Body)
	}
}
