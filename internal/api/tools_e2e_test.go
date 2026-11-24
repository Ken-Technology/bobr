// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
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

// TestToolCallStopReasonEndToEnd: OpenAI answers finish_reason stop when tool_choice names one function, and an
// Anthropic caller still gets stop_reason tool_use with the tool_use block, as Anthropic always sends them.
func TestToolCallStopReasonEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeA.Script(fakevendor.Reply{Body: strings.Replace(toolsOpenAICall, `"finish_reason":"tool_calls"`, `"finish_reason":"stop"`, 1)})
	resp, body := toolsMessages(t, srv, `{"model":"small-1","max_tokens":100,"tools":[`+toolsLookup+`],`+
		`"tool_choice":{"type":"tool","name":"lookup_order"},"messages":[{"role":"user","content":"Where is A-1?"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	got := toolsJSON(t, body).(map[string]any)
	wantContent := toolsJSON(t, []byte(`[{"type":"tool_use","id":"call_1","name":"lookup_order","input":{"order_id":"A-1"}}]`))
	if got["stop_reason"] != "tool_use" || !reflect.DeepEqual(got["content"], wantContent) {
		t.Fatalf("answer %s", body)
	}
	sent := toolsJSON(t, fakeA.Requests()[0].Body).(map[string]any)
	if !reflect.DeepEqual(sent["tool_choice"], map[string]any{"type": "function", "function": map[string]any{"name": "lookup_order"}}) {
		t.Fatalf("fake-a got %s", fakeA.Requests()[0].Body)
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
func toolsOnFakeB(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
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

// toolsEvents writes server-sent events from pairs of event name and data.
func toolsEvents(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		b.WriteString("event: " + pairs[i] + "\ndata: " + pairs[i+1] + "\n\n")
	}
	return b.String()
}

// toolsStreamChunk is one chat.completion.chunk with its tool call deltas.
type toolsStreamChunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

// TestToolCallStreamEndToEnd: a streamed tool call from an Anthropic-format vendor reaches an OpenAI caller as
// delta.tool_calls fragments, and the captured answer carries the whole call.
func TestToolCallStreamEndToEnd(t *testing.T) {
	capt := &streamCapturer{}
	srv, fakeB := toolsOnFakeB(t, func(p *api.Parts) { capt.st, p.Capturer = p.Store, capt })
	fakeB.Script(fakevendor.Reply{Body: toolsEvents(
		"message_start", `{"type":"message_start","message":{"id":"msg_s1","type":"message","role":"assistant","model":"small-1","content":[],"stop_reason":null,"usage":{"input_tokens":20,"output_tokens":1}}}`,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Let me check."}}`,
		"content_block_stop", `{"type":"content_block_stop","index":0}`,
		"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{}}}`,
		"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"order_id\": "}}`,
		"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"A-1\"}"}}`,
		"content_block_stop", `{"type":"content_block_stop","index":1}`,
		"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":9}}`,
		"message_stop", `{"type":"message_stop"}`,
	)})
	resp := streamPost(t, srv, `{"model":"small-1","stream":true,"tools":[`+toolsOpenAIFunction+`],"tool_choice":"required",`+
		`"messages":[{"role":"user","content":"Where is A-1?"}]}`)
	events := streamEvents(t, resp)
	var text, args, finish string
	var ids, names []string
	for _, d := range events {
		if d == "[DONE]" || d == "EOF" {
			continue
		}
		var c toolsStreamChunk
		if err := json.Unmarshal([]byte(d), &c); err != nil || c.Error != nil {
			t.Fatalf("event %s", d)
		}
		if len(c.Choices) == 0 {
			continue
		}
		text += c.Choices[0].Delta.Content
		for _, tc := range c.Choices[0].Delta.ToolCalls {
			if tc.Index != 0 {
				t.Fatalf("event %s", d)
			}
			if tc.ID != "" {
				ids, names = append(ids, tc.ID), append(names, tc.Function.Name)
			}
			args += tc.Function.Arguments
		}
		if fr := c.Choices[0].FinishReason; fr != nil {
			finish = *fr
		}
	}
	if text != "Let me check." || !reflect.DeepEqual(ids, []string{"toolu_1"}) || !reflect.DeepEqual(names, []string{"lookup_order"}) ||
		args != `{"order_id": "A-1"}` || finish != "tool_calls" || events[len(events)-2] != "[DONE]" {
		t.Fatalf("events %q", events)
	}
	sent := toolsJSON(t, fakeB.Requests()[0].Body).(map[string]any)
	if !reflect.DeepEqual(sent["tools"], toolsJSON(t, []byte(`[`+toolsLookup+`]`))) || sent["stream"] != true {
		t.Fatalf("fake-b got %s", fakeB.Requests()[0].Body)
	}

	if row := oneRow(t, srv, resp); !row.HasCapture || row.FinishReason != "tool_calls" {
		t.Fatalf("row = %+v", row)
	}
	capt.mu.Lock()
	defer capt.mu.Unlock()
	var got core.Response
	if err := json.Unmarshal(capt.response, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.ToolCalls) != 1 || got.ToolCalls[0].ID != "toolu_1" || got.ToolCalls[0].Name != "lookup_order" ||
		string(got.ToolCalls[0].Arguments) != `{"order_id":"A-1"}` || got.FinishReason != "tool_calls" {
		t.Fatalf("captured %s", capt.response)
	}
}

// TestToolCallStreamCommitEndToEnd: a tool call delta commits the stream, so a failure after it ends the stream
// and the route engine never tries the next vendor.
func TestToolCallStreamCommitEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\"," +
		"\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":null,\"tool_calls\":[{\"index\":0,\"id\":\"call_1\"," +
		"\"type\":\"function\",\"function\":{\"name\":\"lookup_order\",\"arguments\":\"\"}}]},\"finish_reason\":null}]}\n\n"}})
	resp := streamPost(t, srv, `{"model":"small-1","stream":true,"tools":[`+toolsOpenAIFunction+`],`+
		`"messages":[{"role":"user","content":"Where is A-1?"}]}`)
	if resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("headers = %v", resp.Header)
	}
	events := streamEvents(t, resp)
	if len(events) != 3 || events[2] != "EOF" {
		t.Fatalf("events %q", events)
	}
	var first toolsStreamChunk
	if err := json.Unmarshal([]byte(events[0]), &first); err != nil || len(first.Choices) != 1 ||
		len(first.Choices[0].Delta.ToolCalls) != 1 || first.Choices[0].Delta.ToolCalls[0].ID != "call_1" {
		t.Fatalf("first event %s", events[0])
	}
	streamErrorEvent(t, events[1], "server_error")
	if n := len(fakeB.Requests()); n != 0 {
		t.Fatalf("fake-b got %d requests", n)
	}
}
