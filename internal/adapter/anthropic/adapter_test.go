// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func anthTarget(fv *fakevendor.Vendor) core.Target {
	return core.Target{Project: "demo", Model: "small-1", Vendor: "fake-b", Adapter: "anthropic",
		BaseURL: fv.URL + "/", APIKey: "sk-fake-b", VendorModel: "small-1-vendor"}
}

func anthHello() *core.Request {
	return &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Say hi"}}}}}
}

// anthField asserts that body[key], marshalled again, is the JSON want.
func anthField(t *testing.T, body map[string]any, key, want string) {
	t.Helper()
	got, _ := json.Marshal(body[key])
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s = %s, want %s", key, got, want)
	}
}

func TestChat(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Text: "Hi there.", Usage: &fakevendor.Usage{Prompt: 30, Completion: 9, Cached: 10, Reasoning: 4}})
	temp := 0.2
	req := anthHello()
	req.System = []core.ContentPart{{Type: core.PartText, Text: "Be brief."}}
	req.MaxTokens, req.Temperature, req.Stop, req.Thinking = 512, &temp, []string{"END"}, core.ThinkingLow

	resp, err := anthropic.New(http.DefaultClient).Chat(context.Background(), anthTarget(fv), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Content) != 1 || resp.Content[0].Type != core.PartText || resp.Content[0].Text != "Hi there." {
		t.Fatalf("content = %+v", resp.Content)
	}
	if resp.FinishReason != "stop" || resp.VendorModel != "small-1-vendor" || !strings.HasPrefix(resp.ID, "msg_fake_") {
		t.Fatalf("response = %+v", resp)
	}
	if !json.Valid(resp.Usage.Raw) {
		t.Fatalf("usage raw = %s", resp.Usage.Raw)
	}
	resp.Usage.Raw = nil
	if want := (core.Usage{InputTokens: 20, CacheReadTokens: 10, ReasoningTokens: 4, OutputTokens: 5}); !reflect.DeepEqual(resp.Usage, want) {
		t.Fatalf("usage = %+v, want %+v", resp.Usage, want)
	}

	got := fv.Requests()
	if len(got) != 1 {
		t.Fatalf("%d requests", len(got))
	}
	r := got[0]
	if r.Method != "POST" || r.Path != "/v1/messages" {
		t.Fatalf("%s %s", r.Method, r.Path)
	}
	if r.Header.Get("x-api-key") != "sk-fake-b" || r.Header.Get("anthropic-version") != "2023-06-01" || r.Header.Get("Authorization") != "" {
		t.Fatalf("headers = %v", r.Header)
	}
	var body map[string]any
	if err := json.Unmarshal(r.Body, &body); err != nil {
		t.Fatal(err)
	}
	anthField(t, body, "model", `"small-1-vendor"`)
	anthField(t, body, "max_tokens", `512`)
	anthField(t, body, "system", `[{"type":"text","text":"Be brief."}]`)
	anthField(t, body, "messages", `[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]`)
	anthField(t, body, "temperature", `0.2`)
	anthField(t, body, "stop_sequences", `["END"]`)
	anthField(t, body, "thinking", `{"type":"adaptive"}`)
	anthField(t, body, "output_config", `{"effort":"low"}`)
	for _, k := range []string{"stream", "top_p", "tools", "service_tier", "cache_control"} {
		if _, ok := body[k]; ok {
			t.Errorf("body has %q", k)
		}
	}
}

const emptyEnd = `{"id":"m","type":"message","model":"x","content":[],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":0}}`
const emptyRefusal = `{"id":"m","type":"message","model":"x","content":[],"stop_reason":"refusal","usage":{"input_tokens":3,"output_tokens":0}}`
const schemaFailed = `{"id":"m","type":"message","model":"x","content":[{"type":"text","text":"{\"name\":\"Jo"},{"type":"tool_use","id":"tu_1","name":"lookup","input":{}}],"stop_reason":"schema_enforcement_failed","stop_details":null,"usage":{"input_tokens":3,"output_tokens":9}}`
const schemaFailedEmpty = `{"id":"m","type":"message","model":"x","content":[],"stop_reason":"schema_enforcement_failed","usage":{"input_tokens":3,"output_tokens":9}}`
const creditLow = `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`
const tooLong = `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`
const noAdaptive = `{"type":"error","error":{"type":"invalid_request_error","message":"thinking.type: adaptive is not supported on this model"}}`
const unknownTag = `{"type":"error","error":{"type":"invalid_request_error","message":"thinking: Input tag 'adaptive' found using 'type' does not match any of the expected tags: 'disabled', 'enabled'"}}`
const usageLimits = `{"type":"error","error":{"type":"invalid_request_error","message":"You have reached your specified API usage limits. You will regain access on 2026-12-01 at 00:00 UTC."}}`
const modelGone = `{"type":"error","error":{"type":"not_found_error","message":"model: small-9"}}`
const noDisabled = `{"type":"error","error":{"type":"invalid_request_error","message":"\"thinking.type.disabled\" is not supported for this model. Use \"thinking.type.adaptive\" and \"output_config.effort\" to control thinking behavior."}}`

func TestChatFailures(t *testing.T) {
	huge := `{"error":{"message":"` + strings.Repeat("x", 32<<20) + `"}}` // over the 32 MiB an answer may hold
	cases := []struct {
		name      string
		reply     fakevendor.Reply
		timeout   time.Duration // 0 means no deadline
		kind      core.ErrorKind
		status    int
		retry     time.Duration
		message   string // "" means not checked
		suffix    string // "" means not checked
		withUsage bool   // the response comes back too, with input tokens 3
	}{
		{name: "rate limit", reply: fakevendor.Reply{Status: 429, RetryAfter: "2"}, kind: core.ErrRateLimit, status: 429, retry: 2 * time.Second},
		{name: "huge rate limit", reply: fakevendor.Reply{Status: 429, RetryAfter: "2", Body: huge}, kind: core.ErrRateLimit, status: 429, retry: 2 * time.Second},
		{name: "huge answer", reply: fakevendor.Reply{Body: huge}, kind: core.ErrBadOutput, status: 200},
		{name: "overloaded", reply: fakevendor.Reply{Status: 529}, kind: core.ErrServer, status: 529},
		{name: "auth", reply: fakevendor.Reply{Status: 401}, kind: core.ErrAuth, status: 401},
		{name: "billing", reply: fakevendor.Reply{Status: 402}, kind: core.ErrBilling, status: 402},
		{name: "bad request", reply: fakevendor.Reply{Status: 400}, kind: core.ErrBadRequest, status: 400, message: "fake vendor error 400"},
		{name: "credit low", reply: fakevendor.Reply{Status: 400, Body: creditLow}, kind: core.ErrBilling, status: 400},
		{name: "too long", reply: fakevendor.Reply{Status: 400, Body: tooLong}, kind: core.ErrContextLength, status: 400},
		{name: "no adaptive", reply: fakevendor.Reply{Status: 400, Body: noAdaptive}, kind: core.ErrBadRequest, status: 400, suffix: "is not supported)"},
		{name: "no disabled", reply: fakevendor.Reply{Status: 400, Body: noDisabled}, kind: core.ErrBadRequest, status: 400, suffix: "to control thinking behavior."},
		{name: "unknown thinking tag", reply: fakevendor.Reply{Status: 400, Body: unknownTag}, kind: core.ErrBadRequest, status: 400, suffix: "is not supported)"},
		{name: "retry-after capped", reply: fakevendor.Reply{Status: 429, RetryAfter: "99999"}, kind: core.ErrRateLimit, status: 429, retry: time.Hour},
		{name: "too long on 413", reply: fakevendor.Reply{Status: 413, Body: tooLong}, kind: core.ErrContextLength, status: 413},
		{name: "usage limits", reply: fakevendor.Reply{Status: 400, Body: usageLimits}, kind: core.ErrBilling, status: 400},
		{name: "not_found_error on 400", reply: fakevendor.Reply{Status: 400, Body: modelGone}, kind: core.ErrUnavailable, status: 400},
		{name: "request timeout", reply: fakevendor.Reply{Status: 408}, kind: core.ErrTimeout, status: 408},
		{name: "not found", reply: fakevendor.Reply{Status: 404}, kind: core.ErrUnavailable, status: 404},
		{name: "gateway timeout", reply: fakevendor.Reply{Status: 504}, kind: core.ErrTimeout, status: 504},
		{name: "empty", reply: fakevendor.Reply{Body: emptyEnd}, kind: core.ErrEmptyOutput, status: 200, withUsage: true},
		{name: "refusal", reply: fakevendor.Reply{Body: emptyRefusal}, kind: core.ErrRefused, status: 200, withUsage: true},
		{name: "schema failed", reply: fakevendor.Reply{Body: schemaFailed}, kind: core.ErrBadOutput, suffix: "finish reason schema_enforcement_failed", withUsage: true},
		{name: "schema failed, no content", reply: fakevendor.Reply{Body: schemaFailedEmpty}, kind: core.ErrBadOutput, suffix: "finish reason schema_enforcement_failed", withUsage: true},
		{name: "not json", reply: fakevendor.Reply{Body: "not json"}, kind: core.ErrBadOutput, status: 200},
		{name: "deadline", reply: fakevendor.Reply{Delay: time.Second}, timeout: 50 * time.Millisecond, kind: core.ErrTimeout, status: 0, message: "timed out"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			fv.Script(c.reply)
			ctx := context.Background()
			if c.timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, c.timeout)
				defer cancel()
			}
			resp, err := anthropic.New(http.DefaultClient).Chat(ctx, anthTarget(fv), anthHello())
			var ve *core.VendorError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v (%T), want a *core.VendorError", err, err)
			}
			if ve.Kind != c.kind || ve.HTTPStatus != c.status || ve.RetryAfter != c.retry {
				t.Fatalf("err = %+v", ve)
			}
			if c.message != "" && ve.Message != c.message {
				t.Errorf("message = %q, want %q", ve.Message, c.message)
			}
			if c.suffix != "" && !strings.HasSuffix(ve.Message, c.suffix) {
				t.Errorf("message = %q, want it to end with %q", ve.Message, c.suffix)
			}
			if c.withUsage {
				if resp == nil || resp.Usage.InputTokens != 3 {
					t.Fatalf("response = %+v, want one with input tokens 3", resp)
				}
				if len(resp.Content) != 0 || len(resp.ToolCalls) != 0 {
					t.Fatalf("response = %+v, want none of the failed answer", resp)
				}
			} else if resp != nil {
				t.Fatalf("response = %+v, want nil", resp)
			}
		})
	}
}

// TestChatTransport: a request that gets no answer has a fixed message that names no address.
func TestChatTransport(t *testing.T) {
	fv := fakevendor.Start(t)
	target := anthTarget(fv)
	fv.Close()
	_, err := anthropic.New(http.DefaultClient).Chat(context.Background(), target, anthHello())
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.HTTPStatus != 0 || ve.Message != "connection failed" {
		t.Fatalf("closed vendor: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = anthropic.New(http.DefaultClient).Chat(ctx, target, anthHello())
	if !errors.As(err, &ve) || ve.Kind != core.ErrCanceled || ve.Message != "canceled" {
		t.Fatalf("cancelled: %v", err)
	}
}

// TestChatHeaders: the key goes in key_header when the vendor sets one, and the vendor's own headers
// replace the adapter's, so a vendor spec can send another anthropic-version.
func TestChatHeaders(t *testing.T) {
	fv := fakevendor.Start(t)
	target := anthTarget(fv)
	target.KeyHeader = "api-key"
	target.Headers = map[string]string{"anthropic-version": "2026-10-21", "X-Bobr-Hop": "1"}
	if _, err := anthropic.New(http.DefaultClient).Chat(context.Background(), target, anthHello()); err != nil {
		t.Fatal(err)
	}
	h := fv.Requests()[0].Header
	if h.Get("api-key") != "sk-fake-b" || h.Get("x-api-key") != "" || h.Get("anthropic-version") != "2026-10-21" ||
		h.Get("X-Bobr-Hop") != "1" || h.Get("Content-Type") != "application/json" || h.Get("Accept") != "application/json" {
		t.Fatalf("headers = %v", h)
	}
}

func TestEmbedRerankUnsupported(t *testing.T) {
	a := anthropic.New(nil)
	if a.Name() != "anthropic" {
		t.Fatalf("name = %q", a.Name())
	}
	if out, err := a.Embed(context.Background(), core.Target{}, &core.EmbedRequest{}); out != nil || !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("embed = %v, %v", out, err)
	}
	if out, err := a.Rerank(context.Background(), core.Target{}, &core.RerankRequest{}); out != nil || !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("rerank = %v, %v", out, err)
	}
}
