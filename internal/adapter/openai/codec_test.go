// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
)

// jsonValue decodes b into a generic JSON value.
func jsonValue(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return v
}

func sameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	if !reflect.DeepEqual(jsonValue(t, got), jsonValue(t, []byte(want))) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func mustDecode(t *testing.T, body string) (*core.Request, string) {
	t.Helper()
	req, model, err := openai.DecodeRequest([]byte(body))
	if err != nil {
		t.Fatalf("DecodeRequest(%s): %v", body, err)
	}
	return req, model
}

func mustEncode(t *testing.T, req *core.Request, tg core.Target) []byte {
	t.Helper()
	b, err := openai.EncodeRequest(req, tg)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	return b
}

func TestOfficialClientBody(t *testing.T) {
	req, model := mustDecode(t, `{"messages":[{"role":"user","content":"Say hi"}],"model":"small-1"}`)
	want := &core.Request{Format: "openai", Messages: []core.Message{{Role: core.RoleUser,
		Content: []core.ContentPart{{Type: core.PartText, Text: "Say hi"}}}}}
	if model != "small-1" || !reflect.DeepEqual(req, want) {
		t.Fatalf("model %q, request %+v", model, req)
	}
	sameJSON(t, mustEncode(t, req, core.Target{VendorModel: "m-1"}), `{"model":"m-1","messages":[{"role":"user","content":"Say hi"}]}`)
}

func TestSystemMessages(t *testing.T) {
	req, _ := mustDecode(t, `{"model":"x","messages":[
		{"role":"system","content":"Be brief."},
		{"role":"developer","content":"Use English.","name":"dev"},
		{"role":"user","content":"hi"},
		{"role":"system","content":"Later."}]}`)
	if len(req.System) != 2 || req.System[0].Text != "Be brief." || req.System[1].Text != "Use English." {
		t.Fatalf("system = %+v", req.System)
	}
	if len(req.Messages) != 2 || req.Messages[1].Role != core.RoleSystem || req.Messages[1].Content[0].Text != "Later." {
		t.Fatalf("messages = %+v", req.Messages)
	}
	sameJSON(t, mustEncode(t, req, core.Target{VendorModel: "m"}), `{"model":"m","messages":[
		{"role":"system","content":[{"type":"text","text":"Be brief."},{"type":"text","text":"Use English."}]},
		{"role":"user","content":"hi"},
		{"role":"system","content":"Later."}]}`)
}

func TestContentPartsRoundTrip(t *testing.T) {
	parts := `[{"type":"text","text":"What is this?"},
		{"type":"image_url","image_url":{"url":"https://example.com/a.png","detail":"low"}},
		{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}}]`
	req, _ := mustDecode(t, `{"model":"x","messages":[{"role":"user","content":`+parts+`}]}`)
	c := req.Messages[0].Content
	if len(c) != 3 || c[0].Type != core.PartText || c[1].Type != core.PartImage || c[1].ImageURL != "https://example.com/a.png" ||
		c[2].Type != "input_audio" || len(c[2].Raw) == 0 {
		t.Fatalf("parts = %+v", c)
	}
	sameJSON(t, mustEncode(t, req, core.Target{VendorModel: "x"}), `{"model":"x","messages":[{"role":"user","content":`+parts+`}]}`)

	// A thinking part is left out; null content is no parts.
	req = &core.Request{Messages: []core.Message{
		{Role: core.RoleAssistant, Content: []core.ContentPart{{Type: core.PartThinking, Text: "hmm"}, {Type: core.PartText, Text: "ok"}}},
		{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartImage, ImageURL: "data:image/png;base64,AA"}}},
	}}
	sameJSON(t, mustEncode(t, req, core.Target{VendorModel: "x"}), `{"model":"x","messages":[
		{"role":"assistant","content":"ok"},
		{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AA"}}]}]}`)
	req, _ = mustDecode(t, `{"messages":[{"role":"assistant","content":null}]}`)
	if len(req.Messages) != 1 || req.Messages[0].Content != nil {
		t.Fatalf("null content = %+v", req.Messages)
	}
}

func TestFields(t *testing.T) {
	req, _ := mustDecode(t, `{"model":"x","messages":[{"role":"user","content":"hi"}],
		"max_tokens":10,"max_completion_tokens":64,"temperature":0.2,"top_p":0.9,"stop":"END",
		"reasoning_effort":"xhigh","prompt_cache_key":"k1","n":1,"response_format":{"type":"text"},
		"user":"u-1","seed":7,"service_tier":"flex","stream":false}`)
	if req.MaxTokens != 64 || *req.Temperature != 0.2 || *req.TopP != 0.9 || !reflect.DeepEqual(req.Stop, []string{"END"}) ||
		req.Thinking != core.ThinkingMax || req.PromptCacheKey != "k1" || req.Stream {
		t.Fatalf("request = %+v", req)
	}
	if len(req.Extra) != 3 || string(req.Extra["user"]) != `"u-1"` || string(req.Extra["seed"]) != `7` {
		t.Fatalf("extra = %v", req.Extra)
	}
	sameJSON(t, mustEncode(t, req, core.Target{VendorModel: "m", ServiceTier: "priority"}), `{"model":"m",
		"messages":[{"role":"user","content":"hi"}],"max_tokens":64,"temperature":0.2,"top_p":0.9,"stop":["END"],
		"reasoning_effort":"xhigh","prompt_cache_key":"k1","service_tier":"priority","user":"u-1","seed":7}`)
	// With no tier on the target, the caller's own service_tier passes through.
	sameJSON(t, mustEncode(t, &core.Request{Messages: req.Messages, Extra: req.Extra}, core.Target{VendorModel: "m"}),
		`{"model":"m","messages":[{"role":"user","content":"hi"}],"service_tier":"flex","user":"u-1","seed":7}`)

	small := &core.Request{MaxTokens: 64, Messages: req.Messages}
	sameJSON(t, mustEncode(t, small, core.Target{VendorModel: "m", MaxTokensField: "max_completion_tokens"}),
		`{"model":"m","messages":[{"role":"user","content":"hi"}],"max_completion_tokens":64}`)

	req, _ = mustDecode(t, `{"messages":[{"role":"user","content":"hi"}],"stop":["a","b"],"stream":true,"reasoning_effort":"low"}`)
	if !reflect.DeepEqual(req.Stop, []string{"a", "b"}) || !req.Stream || req.Thinking != core.ThinkingLow {
		t.Fatalf("request = %+v", req)
	}
	if b := mustEncode(t, req, core.Target{VendorModel: "m"}); jsonValue(t, b).(map[string]any)["stream"] != nil {
		t.Fatalf("encoded a stream: %s", b)
	}
}

func TestRefusedRequests(t *testing.T) {
	user := `{"role":"user","content":"hi"}`
	cases := map[string]string{
		"tools":           `{"messages":[` + user + `],"tools":[{"type":"function","function":{"name":"f"}}]}`,
		"tool choice":     `{"messages":[` + user + `],"tool_choice":"auto"}`,
		"functions":       `{"messages":[` + user + `],"functions":[{"name":"f"}]}`,
		"tool role":       `{"messages":[` + user + `,{"role":"tool","tool_call_id":"c1","content":"42"}]}`,
		"tool calls":      `{"messages":[{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]}]}`,
		"n":               `{"messages":[` + user + `],"n":2}`,
		"json object":     `{"messages":[` + user + `],"response_format":{"type":"json_object"}}`,
		"json schema":     `{"messages":[` + user + `],"response_format":{"type":"json_schema","json_schema":{"name":"x"}}}`,
		"effort":          `{"messages":[` + user + `],"reasoning_effort":"extreme"}`,
		"empty messages":  `{"messages":[]}`,
		"no messages":     `{"model":"x"}`,
		"array body":      `[` + user + `]`,
		"not json":        `hello`,
		"bad role":        `{"messages":[{"role":"robot","content":"hi"}]}`,
		"bad max tokens":  `{"messages":[` + user + `],"max_tokens":"ten"}`,
		"bad content":     `{"messages":[{"role":"user","content":42}]}`,
		"part with no ty": `{"messages":[{"role":"user","content":[{"text":"hi"}]}]}`,
	}
	for name, body := range cases {
		if _, _, err := openai.DecodeRequest([]byte(body)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	for name, want := range map[string]string{
		"tools": "tools arrive in a later release", "tool role": "tools arrive in a later release",
		"tool calls": "tools arrive in a later release", "n": "n above 1 is not supported",
		"json object": "JSON output arrives in a later release",
	} {
		if _, _, err := openai.DecodeRequest([]byte(cases[name])); err == nil || err.Error() != want {
			t.Errorf("%s: error %v, want %q", name, err, want)
		}
	}
	msgs := []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}
	for name, req := range map[string]*core.Request{
		"tools":       {Messages: msgs, Tools: []core.Tool{{Name: "f"}}},
		"tool choice": {Messages: msgs, ToolChoice: &core.ToolChoice{Mode: "auto"}},
		"json":        {Messages: msgs, ResponseFormat: &core.ResponseFormat{Type: "json_object"}},
	} {
		if _, err := openai.EncodeRequest(req, core.Target{VendorModel: "m"}); err == nil {
			t.Errorf("encode %s: no error", name)
		}
	}
}

func TestResponses(t *testing.T) {
	body := `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"m-1",
		"choices":[{"index":0,"message":{"role":"assistant","content":"Hello."},"finish_reason":"length","logprobs":null}],
		"usage":{"prompt_tokens":100,"completion_tokens":30,"total_tokens":130,
		"prompt_tokens_details":{"cached_tokens":40},"completion_tokens_details":{"reasoning_tokens":10}}}`
	resp, err := openai.DecodeResponse([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	want := core.Usage{InputTokens: 60, CacheReadTokens: 40, ReasoningTokens: 10, OutputTokens: 20}
	if resp.ID != "chatcmpl-1" || resp.VendorModel != "m-1" || resp.FinishReason != "length" ||
		len(resp.Content) != 1 || resp.Content[0].Text != "Hello." || !reflect.DeepEqual(resp.Usage, want) {
		t.Fatalf("response = %+v", resp)
	}
	out, err := openai.EncodeResponse(resp, "small-1", 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, out, `{"id":"chatcmpl-1","object":"chat.completion","created":1700000000,"model":"small-1",
		"choices":[{"index":0,"message":{"role":"assistant","content":"Hello."},"finish_reason":"length","logprobs":null}],
		"usage":{"prompt_tokens":100,"completion_tokens":30,"total_tokens":130,
		"prompt_tokens_details":{"cached_tokens":40},"completion_tokens_details":{"reasoning_tokens":10}}}`)

	// Array content is joined; an empty finish reason is written as stop.
	resp, err = openai.DecodeResponse([]byte(`{"choices":[{"message":{"content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}}]}`))
	if err != nil || resp.Content[0].Text != "ab" {
		t.Fatalf("array content: %+v %v", resp, err)
	}
	if out, _ := openai.EncodeResponse(resp, "m", 1); jsonValue(t, out).(map[string]any)["choices"].([]any)[0].(map[string]any)["finish_reason"] != "stop" {
		t.Fatalf("finish reason: %s", out)
	}

	for name, c := range map[string]struct {
		body string
		kind core.ErrorKind
	}{
		"not json":       {`not json`, core.ErrBadOutput},
		"no choices":     {`{"id":"x","choices":[]}`, core.ErrBadOutput},
		"empty":          {`{"choices":[{"message":{"role":"assistant","content":""},"finish_reason":"stop"}]}`, core.ErrEmptyOutput},
		"content filter": {`{"choices":[{"message":{"role":"assistant","content":""},"finish_reason":"content_filter"}]}`, core.ErrRefused},
		"refusal":        {`{"choices":[{"message":{"role":"assistant","content":null,"refusal":"I can't."},"finish_reason":"stop"}]}`, core.ErrRefused},
	} {
		_, err := openai.DecodeResponse([]byte(c.body))
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != c.kind || ve.HTTPStatus != 200 {
			t.Errorf("%s: %v, want %s", name, err, c.kind)
		}
	}
}
