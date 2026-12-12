// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
)

func decodeChunk(t *testing.T, data string) *core.Chunk {
	t.Helper()
	c, err := openai.DecodeChunk([]byte(data))
	if err != nil {
		t.Fatalf("DecodeChunk(%s): %v", data, err)
	}
	return c
}

func chunkText(c *core.Chunk) string {
	var b strings.Builder
	for _, p := range c.Content {
		if p.Type == core.PartText {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func TestDecodeChunk(t *testing.T) {
	c := decodeChunk(t, `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m-1","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}],"usage":null}`)
	if c.ID != "c1" || c.VendorModel != "m-1" || len(c.Content) != 0 || len(c.ToolCalls) != 0 || c.FinishReason != "" || c.Usage != nil {
		t.Fatalf("role chunk = %+v", c)
	}
	c = decodeChunk(t, `{"id":"c1","model":"m-1","choices":[{"index":0,"delta":{"content":"Hel"},"logprobs":null,"finish_reason":null}],"obfuscation":"x","system_fingerprint":"fp","service_tier":"default"}`)
	if len(c.Content) != 1 || c.Content[0].Type != core.PartText || c.Content[0].Text != "Hel" || c.FinishReason != "" {
		t.Fatalf("content chunk = %+v", c)
	}
	c = decodeChunk(t, `{"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`)
	if c.FinishReason != "length" || len(c.Content) != 0 {
		t.Fatalf("finish chunk = %+v", c)
	}
	c = decodeChunk(t, `{"id":"c1","choices":[{"index":0,"delta":{"reasoning_content":"let me think","refusal":null},"finish_reason":null}]}`)
	if len(c.Content) != 0 || len(c.ToolCalls) != 0 {
		t.Fatalf("reasoning chunk = %+v", c)
	}
	c = decodeChunk(t, `{"id":"c1","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":30,"total_tokens":130,"prompt_tokens_details":{"cached_tokens":40},"completion_tokens_details":{"reasoning_tokens":10}}}`)
	if u := c.Usage; u == nil || u.InputTokens != 60 || u.CacheReadTokens != 40 || u.ReasoningTokens != 10 || u.OutputTokens != 20 || len(u.Raw) == 0 {
		t.Fatalf("usage chunk = %+v", c.Usage)
	}

	a := decodeChunk(t, `{"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":""}}]},"finish_reason":null}]}`)
	b := decodeChunk(t, `{"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"q\":1}"}}]},"finish_reason":null}]}`)
	if len(a.ToolCalls) != 1 || len(b.ToolCalls) != 1 {
		t.Fatalf("tool call chunks = %+v, %+v", a, b)
	}
	if d := a.ToolCalls[0]; d.Index != 0 || d.ID != "call_1" || d.Name != "lookup" {
		t.Fatalf("first fragment = %+v", d)
	}
	if d := b.ToolCalls[0]; d.Index != 0 || d.ID != "" || d.Name != "" {
		t.Fatalf("second fragment = %+v", d)
	}
	if args := a.ToolCalls[0].Arguments + b.ToolCalls[0].Arguments; args != `{"q":1}` {
		t.Fatalf("arguments = %q", args)
	}
}

func TestDecodeChunkErrors(t *testing.T) {
	cases := []struct {
		data   string
		kind   core.ErrorKind
		status int
		msg    string
	}{
		{`{"error":{"message":"overloaded","type":"server_error","code":null}}`, core.ErrServer, 200, "overloaded"},
		{`{"error":{"message":"blocked","type":"invalid_request_error","code":"content_filter"}}`, core.ErrRefused, 200, "blocked"},
		{`{"error":{"message":"blocked","code":"content_policy_violation"}}`, core.ErrRefused, 200, "blocked"},
		{`{"error":{"message":"no credit","code":"insufficient_quota"}}`, core.ErrBilling, 200, "no credit"},
		{`{"error":{"message":"limit","code":"billing_hard_limit_reached"}}`, core.ErrBilling, 200, "limit"},
		{`{"error":{"message":"inactive","code":"billing_not_active"}}`, core.ErrBilling, 200, "inactive"},
		{`{"error":{"message":"empty","type":"insufficient_quota","code":"credit_balance_exhausted"}}`, core.ErrBilling, 200, "empty"},
		{`{"error":{"message":"spent","code":"project_spend_limit_exceeded"}}`, core.ErrBilling, 200, "spent"},
		{`{"error":{"message":"quota","type":"insufficient_quota","code":null}}`, core.ErrBilling, 200, "quota"},
		{`{"error":{"message":"You have no credits remaining. Add credits to continue using the API.","code":null}}`, core.ErrBilling, 200, ""},
		{`{"error":{"message":"Busy: you have no credits remaining","type":"server_error"}}`, core.ErrServer, 200, ""},
		{`{"error":{"message":"busy","type":"insufficient_quota","code":"server_error"}}`, core.ErrServer, 200, "busy"},
		{`{"error":{"code":429,"type":"insufficient_quota","message":"Rate limit reached, retry in 20s"}}`, core.ErrServer, 200, ""},
		{`{"error":{"code":429,"message":"You have no credits remaining."}}`, core.ErrServer, 200, ""},
		{`{"error":{"message":"` + strings.Repeat("x", 400) + `"}}`, core.ErrServer, 200, strings.Repeat("x", 300)},
		{`not json`, core.ErrBadOutput, 200, ""},
		{`[1]`, core.ErrBadOutput, 200, ""},
		{`null`, core.ErrBadOutput, 200, ""},
	}
	for _, c := range cases {
		_, err := openai.DecodeChunk([]byte(c.data))
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != c.kind || ve.HTTPStatus != c.status || (c.msg != "" && ve.Message != c.msg) {
			t.Errorf("DecodeChunk(%.40s) = %v, want kind %s status %d message %.20q", c.data, err, c.kind, c.status, c.msg)
		}
	}
}

func TestEncodeChunk(t *testing.T) {
	enc := func(c *core.Chunk, role bool) string {
		t.Helper()
		b, err := openai.EncodeChunk(c, "chatcmpl-1", "small-1", 7, role)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	head := `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":7,"model":"small-1","choices":[{"index":0,`
	cases := []struct {
		c    *core.Chunk
		role bool
		want string
	}{
		{&core.Chunk{}, true, head + `"delta":{"role":"assistant","content":""},"logprobs":null,"finish_reason":null}]}`},
		{&core.Chunk{Content: []core.ContentPart{{Type: core.PartText, Text: "Hel"}}}, false, head + `"delta":{"content":"Hel"},"logprobs":null,"finish_reason":null}]}`},
		{&core.Chunk{Content: []core.ContentPart{{Type: core.PartText, Text: "Hel"}}}, true, head + `"delta":{"role":"assistant","content":"Hel"},"logprobs":null,"finish_reason":null}]}`},
		{&core.Chunk{FinishReason: "stop"}, false, head + `"delta":{},"logprobs":null,"finish_reason":"stop"}]}`},
		{&core.Chunk{FinishReason: "stop", Usage: &core.Usage{InputTokens: 3}}, false, head + `"delta":{},"logprobs":null,"finish_reason":"stop"}]}`},
		{&core.Chunk{Content: []core.ContentPart{{Type: core.PartThinking, Text: "hmm"}}}, false, head + `"delta":{},"logprobs":null,"finish_reason":null}]}`},
		{&core.Chunk{ToolCalls: []core.ToolCallDelta{{Index: 0, ID: "call_1", Name: "lookup", Arguments: `{"q"`}}}, false,
			head + `"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\""}}]},"logprobs":null,"finish_reason":null}]}`},
		{&core.Chunk{ToolCalls: []core.ToolCallDelta{{Index: 1, Arguments: `:1}`}}}, false,
			head + `"delta":{"tool_calls":[{"index":1,"function":{"arguments":":1}"}}]},"logprobs":null,"finish_reason":null}]}`},
	}
	for _, c := range cases {
		if got := enc(c.c, c.role); got != c.want {
			t.Errorf("EncodeChunk(%+v, role %v)\n got  %s\n want %s", c.c, c.role, got, c.want)
		}
	}
}

func TestEncodeUsageChunk(t *testing.T) {
	b, err := openai.EncodeUsageChunk(core.Usage{InputTokens: 60, CacheReadTokens: 40, ReasoningTokens: 10, OutputTokens: 20}, "chatcmpl-1", "small-1", 7)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, b, `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":7,"model":"small-1","choices":[],
		"usage":{"prompt_tokens":100,"completion_tokens":30,"total_tokens":130,"prompt_tokens_details":{"cached_tokens":40},
		"completion_tokens_details":{"reasoning_tokens":10}}}`)
	// It reads back as the same usage.
	c := decodeChunk(t, string(b))
	if u := c.Usage; u == nil || u.InputTokens != 60 || u.CacheReadTokens != 40 || u.ReasoningTokens != 10 || u.OutputTokens != 20 {
		t.Fatalf("usage = %+v", c.Usage)
	}
}

func TestChunkRoundTrip(t *testing.T) {
	for _, c := range []*core.Chunk{
		{Content: []core.ContentPart{{Type: core.PartText, Text: "Hel"}}},
		{Content: []core.ContentPart{{Type: core.PartText, Text: "a <b> & \"c\"\n"}}},
		{FinishReason: "length"},
		{ToolCalls: []core.ToolCallDelta{{Index: 0, ID: "call_1", Name: "lookup", Arguments: ""}}},
		{ToolCalls: []core.ToolCallDelta{{Index: 2, Arguments: `{"q":1}`}}},
		{ToolCalls: []core.ToolCallDelta{{Index: 0, Arguments: `{"q"`}, {Index: 1, ID: "call_2", Name: "find"}}, FinishReason: "tool_calls"},
	} {
		for _, role := range []bool{false, true} {
			b, err := openai.EncodeChunk(c, "chatcmpl-1", "small-1", 7, role)
			if err != nil {
				t.Fatal(err)
			}
			got := decodeChunk(t, string(b))
			if chunkText(got) != chunkText(c) || got.FinishReason != c.FinishReason || !reflect.DeepEqual(got.ToolCalls, c.ToolCalls) ||
				got.ID != "chatcmpl-1" || got.VendorModel != "small-1" {
				t.Errorf("round trip of %+v (role %v) = %+v", c, role, got)
			}
		}
	}
}
