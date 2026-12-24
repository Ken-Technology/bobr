// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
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
	// service_tier is read and dropped: only the route says what tier a call is billed at.
	if len(req.Extra) != 2 || string(req.Extra["user"]) != `"u-1"` || string(req.Extra["seed"]) != `7` {
		t.Fatalf("extra = %v", req.Extra)
	}
	sameJSON(t, mustEncode(t, req, core.Target{VendorModel: "m", ServiceTier: "priority"}), `{"model":"m",
		"messages":[{"role":"user","content":"hi"}],"max_tokens":64,"temperature":0.2,"top_p":0.9,"stop":["END"],
		"reasoning_effort":"xhigh","prompt_cache_key":"k1","service_tier":"priority","user":"u-1","seed":7}`)
	// With no tier on the target no service_tier is sent, whatever the caller or Extra says.
	extra := map[string]json.RawMessage{"user": json.RawMessage(`"u-1"`), "service_tier": json.RawMessage(`"priority"`)}
	sameJSON(t, mustEncode(t, &core.Request{Format: "openai", Messages: req.Messages, Extra: extra}, core.Target{VendorModel: "m"}),
		`{"model":"m","messages":[{"role":"user","content":"hi"}],"user":"u-1"}`)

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
		"functions":       `{"messages":[` + user + `],"functions":[{"name":"f"}]}`,
		"function call":   `{"messages":[` + user + `],"function_call":"auto"}`,
		"function role":   `{"messages":[` + user + `,{"role":"function","name":"f","content":"42"}]}`,
		"n":               `{"messages":[` + user + `],"n":2}`,
		"response format": `{"messages":[` + user + `],"response_format":{"type":"xml"}}`,
		"effort":          `{"messages":[` + user + `],"reasoning_effort":"extreme"}`,
		"empty messages":  `{"messages":[]}`,
		"no messages":     `{"model":"x"}`,
		"array body":      `[` + user + `]`,
		"not json":        `hello`,
		"bad role":        `{"messages":[{"role":"robot","content":"hi"}]}`,
		"bad max tokens":  `{"messages":[` + user + `],"max_tokens":"ten"}`,
		"bad content":     `{"messages":[{"role":"user","content":42}]}`,
		"part with no ty": `{"messages":[{"role":"user","content":[{"text":"hi"}]}]}`,
		"logprobs":        `{"messages":[` + user + `],"logprobs":true}`,
		"top logprobs":    `{"messages":[` + user + `],"top_logprobs":3}`,
		"audio":           `{"messages":[` + user + `],"audio":{"voice":"alloy","format":"wav"}}`,
		"audio modality":  `{"messages":[` + user + `],"modalities":["text","audio"]}`,
		"part type":       `{"messages":[{"role":"user","content":[{"type":"x y\u0001"}]}]}`,
	}
	for name, body := range cases {
		if _, _, err := openai.DecodeRequest([]byte(body)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	for name, want := range map[string]string{
		"functions": "use tools instead of functions", "function call": "use tools instead of functions",
		"function role": "use tools instead of functions", "n": "n above 1 is not supported",
		"logprobs":     "logprobs arrive in a later release",
		"top logprobs": "logprobs arrive in a later release", "audio": "audio output arrives in a later release",
		"audio modality": "audio output arrives in a later release",
		"part type":      "message 0: a content part's type must be at most 64 characters of a-z, 0-9 and _",
	} {
		if _, _, err := openai.DecodeRequest([]byte(cases[name])); err == nil || err.Error() != want {
			t.Errorf("%s: error %v, want %q", name, err, want)
		}
	}
	msgs := []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}
	user1 := func(p core.ContentPart) []core.Message {
		return []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Look:"}, p}}}
	}
	for name, c := range map[string]struct {
		req  *core.Request
		want string // "" checks only that there is an error
	}{
		"tool choice": {&core.Request{Messages: msgs, ToolChoice: &core.ToolChoice{Mode: "sometimes"}}, ""},
		"format":      {&core.Request{Messages: msgs, ResponseFormat: &core.ResponseFormat{Type: "xml"}}, ""},
		// An Anthropic image block with a file source has no URL.
		"image with no URL": {&core.Request{Format: "anthropic", Messages: user1(core.ContentPart{Type: core.PartImage,
			Raw: json.RawMessage(`{"type":"image","source":{"type":"file","file_id":"file_1"}}`)})},
			"an image with no URL (a file source) cannot be sent to an OpenAI-format vendor"},
		"long part type": {&core.Request{Format: "anthropic", Messages: user1(core.ContentPart{Type: core.PartType(strings.Repeat("a", 50)),
			Raw: json.RawMessage(`{}`)})}, "a " + strings.Repeat("a", 40) + " part cannot be sent to an OpenAI-format vendor"},
		// A native call's caller chooses the type: one that is not plain is not named back.
		"unplain part type": {&core.Request{Messages: user1(core.ContentPart{Type: "x y\u0001\u001b[31mRED"})},
			"a part of that type cannot be sent to an OpenAI-format vendor"},
		"unplain tool result part": {&core.Request{Messages: []core.Message{{Role: core.RoleTool, ToolCallID: "c1",
			Content: []core.ContentPart{{Type: "x y\u0001\u001b[31mRED"}}}}},
			"a tool result with a part of that type cannot be sent to an OpenAI-format vendor"},
	} {
		_, err := openai.EncodeRequest(c.req, core.Target{VendorModel: "m"})
		if err == nil || (c.want != "" && err.Error() != c.want) {
			t.Errorf("encode %s: error %v, want %q", name, err, c.want)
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
	sameJSON(t, resp.Usage.Raw, `{"prompt_tokens":100,"completion_tokens":30,"total_tokens":130,
		"prompt_tokens_details":{"cached_tokens":40},"completion_tokens_details":{"reasoning_tokens":10}}`)
	resp.Usage.Raw = nil
	if resp.ID != "chatcmpl-1" || resp.VendorModel != "m-1" || resp.FinishReason != "length" || resp.Extra != nil ||
		len(resp.Content) != 1 || resp.Content[0].Text != "Hello." || !reflect.DeepEqual(resp.Usage, want) {
		t.Fatalf("response = %+v", resp)
	}
	out, err := openai.EncodeResponse(resp, "small-1", 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, out, `{"id":"chatcmpl-1","object":"chat.completion","created":1700000000,"model":"small-1",
		"choices":[{"index":0,"message":{"role":"assistant","content":"Hello.","refusal":null},"finish_reason":"length","logprobs":null}],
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
		"failed":         {`{"choices":[{"message":{"role":"assistant","content":"{\"name\":\"Jo"},"finish_reason":"error"}]}`, core.ErrBadOutput},
		"schema failed":  {`{"choices":[{"message":{"role":"assistant","content":"{"},"finish_reason":"schema_enforcement_failed"}]}`, core.ErrBadOutput},
	} {
		resp, err := openai.DecodeResponse([]byte(c.body))
		var ve *core.VendorError
		status := 200
		if name == "failed" || name == "schema failed" {
			status = 0 // bobr's own words: the row keeps them whatever the call's capture
		}
		if !errors.As(err, &ve) || ve.Kind != c.kind || ve.HTTPStatus != status {
			t.Errorf("%s: %v, want %s", name, err, c.kind)
		}
		// An answer the vendor billed comes back with the error; one bobr could not read does not.
		if billed := name != "not json"; (resp != nil) != billed {
			t.Errorf("%s: response %+v beside the error", name, resp)
		}
	}
	// An answer with no choices still says what the vendor billed.
	resp, err = openai.DecodeResponse([]byte(`{"id":"x","model":"m","choices":[],"usage":{"prompt_tokens":20,"completion_tokens":7}}`))
	if err == nil || resp == nil || resp.Usage.InputTokens != 20 || resp.Usage.OutputTokens != 7 || resp.Format != "openai" {
		t.Fatalf("no choices, billed: %+v %v", resp, err)
	}
}

// A 200 answer bobr turns into an error keeps what the vendor billed for it.
func TestBilledErrorKeepsUsage(t *testing.T) {
	resp, err := openai.DecodeResponse([]byte(`{"id":"x","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":""},
		"finish_reason":"length"}],"usage":{"prompt_tokens":50,"completion_tokens":512,"completion_tokens_details":{"reasoning_tokens":512}}}`))
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrEmptyOutput || resp == nil {
		t.Fatalf("empty answer: %+v %v", resp, err)
	}
	if u := resp.Usage; u.InputTokens != 50 || u.ReasoningTokens != 512 || u.OutputTokens != 0 || resp.FinishReason != "length" {
		t.Fatalf("usage = %+v", u)
	}
}

// Cache writes are their own class: counted out of the input tokens, and written back to the caller.
func TestCacheWriteTokens(t *testing.T) {
	resp, err := openai.DecodeResponse([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],
		"usage":{"prompt_tokens":1000,"completion_tokens":3,"prompt_tokens_details":{"cached_tokens":60,"cache_write_tokens":900}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if u := resp.Usage; u.InputTokens != 40 || u.CacheReadTokens != 60 || u.CacheWriteTokens != 900 || u.OutputTokens != 3 {
		t.Fatalf("usage = %+v", u)
	}
	resp.Usage.CacheWriteLongTokens = 100 // an Anthropic vendor's long writes reach an OpenAI caller in the same field
	out, err := openai.EncodeResponse(resp, "m", 1)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, out, `{"id":"","object":"chat.completion","created":1,"model":"m",
		"choices":[{"index":0,"message":{"role":"assistant","content":"ok","refusal":null},"finish_reason":"stop","logprobs":null}],
		"usage":{"prompt_tokens":1100,"completion_tokens":3,"total_tokens":1103,
		"prompt_tokens_details":{"cached_tokens":60,"cache_write_tokens":1000},"completion_tokens_details":{"reasoning_tokens":0}}}`)

	// A usage object too large to keep, or one Postgres could not store, is still read; only Raw is left out.
	for name, usage := range map[string]string{
		"large":    `{"prompt_tokens":7,"note":"` + strings.Repeat("x", 5000) + `"}`,
		"nul byte": `{"prompt_tokens":7,"note":"a\u0000b"}`,
	} {
		resp, err := openai.DecodeResponse([]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":` + usage + `}`))
		if err != nil || resp.Usage.InputTokens != 7 || resp.Usage.Raw != nil {
			t.Errorf("%s: %+v %v", name, resp, err)
		}
	}
}

// What the vendor said beside the text goes back to the caller: the refusal, the fingerprint, the tier.
func TestAnswerExtras(t *testing.T) {
	resp, err := openai.DecodeResponse([]byte(`{"id":"c1","model":"m","system_fingerprint":"fp_1","service_tier":"default",
		"choices":[{"index":0,"message":{"role":"assistant","content":"Partly.","refusal":"I can't do the rest."},"finish_reason":"stop"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Extra) != 3 || string(resp.Extra["refusal"]) != `"I can't do the rest."` {
		t.Fatalf("extra = %v", resp.Extra)
	}
	out, err := openai.EncodeResponse(resp, "small-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	top := jsonValue(t, out).(map[string]any)
	msg := top["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if top["system_fingerprint"] != "fp_1" || top["service_tier"] != "default" || msg["refusal"] != "I can't do the rest." {
		t.Fatalf("answer = %s", out)
	}
	// A vendor that sent none of them: no fingerprint and no tier, and a null refusal.
	out, _ = openai.EncodeResponse(&core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "ok"}}}, "m", 1)
	top = jsonValue(t, out).(map[string]any)
	if _, has := top["system_fingerprint"]; has || top["service_tier"] != nil {
		t.Fatalf("answer = %s", out)
	}
	// Another format's extras mean something else in OpenAI's: they are never written.
	resp.Format = "anthropic"
	out, _ = openai.EncodeResponse(resp, "m", 1)
	top = jsonValue(t, out).(map[string]any)
	msg = top["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if _, has := top["system_fingerprint"]; has || top["service_tier"] != nil || msg["refusal"] != nil {
		t.Fatalf("answer from another format = %s", out)
	}
}

// A text part with a key bobr does not model, such as a vendor's cache marker, goes to the vendor as it came.
func TestTextPartKeepsItsKeys(t *testing.T) {
	part := `{"type":"text","text":"Long manual.","cache_control":{"type":"ephemeral"}}`
	req, _ := mustDecode(t, `{"model":"x","messages":[{"role":"user","content":[`+part+`]},{"role":"user","content":[{"type":"text","text":"plain"}]}]}`)
	if c := req.Messages[0].Content[0]; c.Text != "Long manual." || len(c.Raw) == 0 {
		t.Fatalf("part = %+v", c)
	}
	if c := req.Messages[1].Content[0]; c.Raw != nil {
		t.Fatalf("a plain text part kept a Raw: %+v", c)
	}
	sameJSON(t, mustEncode(t, req, core.Target{VendorModel: "x"}),
		`{"model":"x","messages":[{"role":"user","content":[`+part+`]},{"role":"user","content":"plain"}]}`)
}

// Extra and a part's Raw came in one format's words: only a request that came in as OpenAI's passes them on.
func TestOtherFormatDropsExtraAndRaw(t *testing.T) {
	raw := json.RawMessage(`{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}}`)
	req := &core.Request{Format: "anthropic", Extra: map[string]json.RawMessage{"top_k": json.RawMessage(`5`)},
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
			{Type: core.PartText, Text: "Look:", Raw: json.RawMessage(`{"type":"text","text":"Look:","citations":[]}`)},
			{Type: core.PartImage, ImageURL: "https://example.com/a.png", Raw: raw}}}}}
	sameJSON(t, mustEncode(t, req, core.Target{VendorModel: "m"}), `{"model":"m","messages":[{"role":"user","content":[
		{"type":"text","text":"Look:"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`)

	req.Messages[0].Content = []core.ContentPart{{Type: "document", Raw: json.RawMessage(`{"type":"document"}`)}}
	if _, err := openai.EncodeRequest(req, core.Target{VendorModel: "m"}); err == nil {
		t.Fatal("a part with only another format's Raw was sent")
	}
}
