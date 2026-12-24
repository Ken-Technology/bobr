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
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// upstreamTarget is target on a host whose dialect says upstream stream.
func upstreamTarget(fv *fakevendor.Vendor) core.Target {
	t := target(fv)
	t.Dialect = core.Dialect{Upstream: core.DialectStream}
	return t
}

// sse writes each event's data as one server-sent event.
func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		b.WriteString("data: " + e + "\n\n")
	}
	return b.String()
}

// chunk is a chat.completion.chunk of one choice with delta and finish reason (null when "").
func chunk(delta, finish string) string {
	fr := "null"
	if finish != "" {
		fr = `"` + finish + `"`
	}
	return `{"id":"chatcmpl-7","object":"chat.completion.chunk","created":1,"model":"small-1","choices":[{"index":0,"delta":` +
		delta + `,"logprobs":null,"finish_reason":` + fr + `}]}`
}

// sentBody reads what the vendor got: whether it asked for a stream, and with which stream_options.
func sentBody(t *testing.T, r fakevendor.Request) (stream *bool, includeUsage *bool) {
	t.Helper()
	var in struct {
		Stream        *bool `json:"stream"`
		StreamOptions *struct {
			IncludeUsage *bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	if err := json.Unmarshal(r.Body, &in); err != nil {
		t.Fatal(err)
	}
	if in.StreamOptions != nil {
		includeUsage = in.StreamOptions.IncludeUsage
	}
	return in.Stream, includeUsage
}

// sameAnswer fails unless the two responses carry the same answer: everything but the id, and of the extras only
// the refusal (system_fingerprint and service_tier come only in a whole answer).
func sameAnswer(t *testing.T, plain, streamed *core.Response) {
	t.Helper()
	a, b := *plain, *streamed
	if string(a.Extra["refusal"]) != string(b.Extra["refusal"]) {
		t.Fatalf("streamed refusal %s, want %s", b.Extra["refusal"], a.Extra["refusal"])
	}
	a.ID, b.ID = "", ""
	a.Extra, b.Extra = nil, nil
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("streamed answer differs:\nplain    %+v\nstreamed %+v", a, b)
	}
}

// TestChatUpstreamStream: on a host whose dialect says upstream stream, a call the caller did not stream goes to the
// host as a stream that asks for its usage, and Chat answers what it answers for the same answer sent whole.
func TestChatUpstreamStream(t *testing.T) {
	t.Run("built answers", func(t *testing.T) {
		fv := fakevendor.Start(t)
		fv.Script(fakevendor.Reply{Text: "one two three"}, fakevendor.Reply{Text: "one two three"})
		a := openai.New(http.DefaultClient)
		plain, err := a.Chat(context.Background(), target(fv), hello())
		if err != nil {
			t.Fatal(err)
		}
		streamed, err := a.Chat(context.Background(), upstreamTarget(fv), hello())
		if err != nil {
			t.Fatal(err)
		}
		sameAnswer(t, plain, streamed)
		if streamed.Content[0].Text != "one two three" || streamed.FinishReason != "stop" || streamed.Usage.InputTokens != 12 || streamed.Usage.OutputTokens != 5 {
			t.Fatalf("streamed answer = %+v", streamed)
		}
		reqs := fv.Requests()
		if stream, _ := sentBody(t, reqs[0]); stream != nil || reqs[0].Header.Get("Accept") != "application/json" {
			t.Fatalf("plain request: stream %v, Accept %q", stream, reqs[0].Header.Get("Accept"))
		}
		stream, usage := sentBody(t, reqs[1])
		if stream == nil || !*stream || usage == nil || !*usage || reqs[1].Header.Get("Accept") != "text/event-stream" {
			t.Fatalf("upstream request %s, Accept %q", reqs[1].Body, reqs[1].Header.Get("Accept"))
		}
	})

	t.Run("reasoning, a tool call and cached tokens", func(t *testing.T) {
		usage := `{"prompt_tokens":30,"completion_tokens":20,"total_tokens":50,"prompt_tokens_details":{"cached_tokens":10},"completion_tokens_details":{"reasoning_tokens":8}}`
		whole := `{"id":"chatcmpl-7","object":"chat.completion","created":1,"model":"small-1","choices":[{"index":0,"message":{"role":"assistant",` +
			`"content":"Looking it up.","reasoning_content":"The user wants the weather.","tool_calls":[{"id":"call_1","type":"function",` +
			`"function":{"name":"get_weather","arguments":"{\"city\":\"Oslo\"}"}}]},"finish_reason":"tool_calls","logprobs":null}],"usage":` + usage + `}`
		stream := ": keep-alive\n\n" + sse(
			chunk(`{"role":"assistant","content":""}`, ""),
			chunk(`{"reasoning_content":"The user wants "}`, ""),
			chunk(`{"reasoning_content":"the weather."}`, ""),
			chunk(`{"content":"Looking "}`, ""),
			chunk(`{"content":"it up."}`, ""),
			chunk(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]}`, ""),
			chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":"}}]}`, ""),
			chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"\"Oslo\"}"}}]}`, ""),
			chunk(`{}`, "tool_calls"),
			`{"id":"chatcmpl-7","object":"chat.completion.chunk","created":1,"model":"small-1","choices":[],"usage":`+usage+`}`,
			"[DONE]")
		fv := fakevendor.Start(t)
		fv.Script(fakevendor.Reply{Body: whole}, fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: stream}})
		a := openai.New(http.DefaultClient)
		plain, err := a.Chat(context.Background(), target(fv), hello())
		if err != nil {
			t.Fatal(err)
		}
		streamed, err := a.Chat(context.Background(), upstreamTarget(fv), hello())
		if err != nil {
			t.Fatal(err)
		}
		sameAnswer(t, plain, streamed)
		if len(streamed.Content) != 2 || streamed.Content[0].Type != core.PartThinking || len(streamed.ToolCalls) != 1 ||
			string(streamed.ToolCalls[0].Arguments) != `{"city":"Oslo"}` || streamed.Usage.CacheReadTokens != 10 || streamed.Usage.ReasoningTokens != 8 {
			t.Fatalf("streamed answer = %+v", streamed)
		}
	})

	t.Run("a length finish", func(t *testing.T) {
		fv := fakevendor.Start(t)
		fv.Script(fakevendor.Reply{Text: "one two", FinishReason: "length"}, fakevendor.Reply{Text: "one two", FinishReason: "length"})
		a := openai.New(http.DefaultClient)
		plain, err := a.Chat(context.Background(), target(fv), hello())
		if err != nil {
			t.Fatal(err)
		}
		streamed, err := a.Chat(context.Background(), upstreamTarget(fv), hello())
		if err != nil {
			t.Fatal(err)
		}
		sameAnswer(t, plain, streamed)
		if streamed.FinishReason != "length" || streamed.Content[0].Text != "one two" {
			t.Fatalf("streamed answer = %+v", streamed)
		}
	})

	t.Run("a refusal", func(t *testing.T) {
		usage := `{"prompt_tokens":12,"completion_tokens":6,"total_tokens":18}`
		whole := `{"id":"chatcmpl-7","object":"chat.completion","created":1,"model":"small-1","choices":[{"index":0,"message":{"role":"assistant",` +
			`"content":null,"refusal":"I can't help with that."},"finish_reason":"stop","logprobs":null}],"usage":` + usage + `}`
		stream := sse(
			chunk(`{"role":"assistant","content":null,"refusal":""}`, ""),
			chunk(`{"refusal":"I can't "}`, ""),
			chunk(`{"refusal":"help with that."}`, ""),
			chunk(`{}`, "stop"),
			`{"id":"chatcmpl-7","object":"chat.completion.chunk","created":1,"model":"small-1","choices":[],"usage":`+usage+`}`,
			"[DONE]")
		fv := fakevendor.Start(t)
		fv.Script(fakevendor.Reply{Body: whole}, fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: stream}})
		a := openai.New(http.DefaultClient)
		plain, perr := a.Chat(context.Background(), target(fv), hello())
		streamed, serr := a.Chat(context.Background(), upstreamTarget(fv), hello())
		for _, err := range []error{perr, serr} {
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != core.ErrRefused || ve.Committed {
				t.Fatalf("error %+v, want refused", err)
			}
		}
		sameAnswer(t, plain, streamed)
		if got := string(streamed.Extra["refusal"]); got != `"I can't help with that."` {
			t.Fatalf("refusal %s", got)
		}
	})

	t.Run("tool calls that share an index", func(t *testing.T) {
		whole := `{"id":"chatcmpl-7","object":"chat.completion","created":1,"model":"small-1","choices":[{"index":0,"message":{"role":"assistant",` +
			`"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Oslo\"}"}},` +
			`{"id":"call_2","type":"function","function":{"name":"get_time","arguments":"{}"}}]},"finish_reason":"tool_calls","logprobs":null}],` +
			`"usage":{"prompt_tokens":12,"completion_tokens":5,"total_tokens":17}}`
		// A host that numbers no calls: each delta is index 0, and a new id starts the next call.
		stream := sse(
			chunk(`{"role":"assistant","content":null}`, ""),
			chunk(`{"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]}`, ""),
			chunk(`{"tool_calls":[{"function":{"arguments":"{\"city\":\"Oslo\"}"}}]}`, ""),
			chunk(`{"tool_calls":[{"id":"call_2","type":"function","function":{"name":"get_time","arguments":"{"}}]}`, ""),
			chunk(`{"tool_calls":[{"function":{"arguments":"}"}}]}`, ""),
			chunk(`{}`, "tool_calls"),
			`{"id":"chatcmpl-7","object":"chat.completion.chunk","created":1,"model":"small-1","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":5,"total_tokens":17}}`,
			"[DONE]")
		fv := fakevendor.Start(t)
		fv.Script(fakevendor.Reply{Body: whole}, fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: stream}})
		a := openai.New(http.DefaultClient)
		plain, err := a.Chat(context.Background(), target(fv), hello())
		if err != nil {
			t.Fatal(err)
		}
		streamed, err := a.Chat(context.Background(), upstreamTarget(fv), hello())
		if err != nil {
			t.Fatal(err)
		}
		sameAnswer(t, plain, streamed)
		if len(streamed.ToolCalls) != 2 || streamed.ToolCalls[1].ID != "call_2" || string(streamed.ToolCalls[1].Arguments) != "{}" {
			t.Fatalf("tool calls %+v", streamed.ToolCalls)
		}
	})

	t.Run("a json_schema call keeps its schema mode", func(t *testing.T) {
		fv := fakevendor.Start(t)
		fv.Script(fakevendor.Reply{Text: `{"ok":true}`})
		req := hello()
		req.ResponseFormat = &core.ResponseFormat{Type: "json_schema", Name: "answer", Schema: json.RawMessage(`{"type":"object"}`)}
		streamed, err := openai.New(http.DefaultClient).Chat(context.Background(), upstreamTarget(fv), req)
		if err != nil || streamed.SchemaMode != "json_schema" {
			t.Fatalf("answer %+v, err %v", streamed, err)
		}
	})
}

// TestChatUpstreamStreamFailures: a failure before the vendor's first output is the error Chat returns for that
// answer and leaves the route's rules to decide; one after it is Committed, so the call is not sent again, and
// carries what bobr counts the stream to have cost.
func TestChatUpstreamStreamFailures(t *testing.T) {
	role := chunk(`{"role":"assistant","content":""}`, "")
	text := chunk(`{"content":"Hello"}`, "")
	cases := []struct {
		name      string
		reply     fakevendor.Reply
		kind      core.ErrorKind
		committed bool // after the first output: committed, with a response that carries the counted usage
	}{
		{"rate limit before the stream", fakevendor.Reply{Status: 429, RetryAfter: "2"}, core.ErrRateLimit, false},
		{"server error before the stream", fakevendor.Reply{Status: 503}, core.ErrServer, false},
		{"a rate limit event before any output", raw(role, `{"type":"error","error":{"type":"rate_limit_exceeded","message":"busy"}}`), core.ErrRateLimit, false},
		{"a billing event before any output", raw(`{"type":"error","error":{"type":"billing_error","message":"no credit"}}`), core.ErrBilling, false},
		{"a bad request event before any output", raw(`{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`), core.ErrBadRequest, false},
		{"another error event before any output", raw(`{"type":"error","error":{"type":"api_error","message":"down"}}`), core.ErrServer, false},
		{"an early end before any output", raw(role), core.ErrServer, false},
		{"[DONE] before any output or finish", raw(role, "[DONE]"), core.ErrServer, false},
		{"a rate limit event after the first text", raw(role, text, `{"type":"error","error":{"type":"rate_limit_exceeded","message":"busy"}}`), core.ErrRateLimit, true},
		{"a server error event after the first text", raw(role, text, `{"error":{"message":"overloaded","type":"server_error"}}`), core.ErrServer, true},
		{"an early end after the first text", fakevendor.Reply{Stream: &fakevendor.StreamReply{BreakAfter: 1}}, core.ErrServer, true},
		{"an early end after reasoning", raw(role, chunk(`{"reasoning_content":"Thinking"}`, "")), core.ErrServer, true},
		{"[DONE] after the first text with no finish", raw(role, text, "[DONE]"), core.ErrServer, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			fv.Script(c.reply)
			resp, err := openai.New(http.DefaultClient).Chat(context.Background(), upstreamTarget(fv), hello())
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != c.kind || ve.Committed != c.committed {
				t.Fatalf("error %+v, want kind %s committed %v", err, c.kind, c.committed)
			}
			if !c.committed {
				if resp != nil {
					t.Fatalf("a failure before any output answered %+v", resp)
				}
				return
			}
			if resp == nil || !resp.Usage.UnitsCounted || resp.Usage.InputTokens < 1 || resp.Usage.OutputTokens+resp.Usage.ReasoningTokens < 1 {
				t.Fatalf("response %+v, want one with the counted usage", resp)
			}
			if len(fv.Requests()) != 1 {
				t.Fatalf("the vendor got %d requests", len(fv.Requests()))
			}
		})
	}
}

// TestChatUpstreamStreamBrokenUsage: a stream that breaks after a usage it sent early is billed at least what bobr
// counts of the request and of what it streamed, as a caller's broken stream is.
func TestChatUpstreamStreamBrokenUsage(t *testing.T) {
	early := `{"id":"chatcmpl-7","object":"chat.completion.chunk","created":1,"model":"small-1","choices":[{"index":0,"delta":` +
		`{"content":"Hello"},"finish_reason":null}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	fv := fakevendor.Start(t)
	fv.Script(raw(early, chunk(`{"content":"`+strings.Repeat("word ", 80)+`"}`, "")))
	req := hello()
	req.Messages[0].Content[0].Text = strings.Repeat("question ", 40)
	resp, err := openai.New(http.DefaultClient).Chat(context.Background(), upstreamTarget(fv), req)
	var ve *core.VendorError
	if !errors.As(err, &ve) || !ve.Committed || resp == nil {
		t.Fatalf("answer %+v, err %+v: want a committed failure with a response", resp, err)
	}
	if u := resp.Usage; !u.UnitsCounted || u.InputTokens < 50 || u.OutputTokens < 50 {
		t.Fatalf("usage %+v, want the 360 bytes of input and the 405 streamed bytes counted", u)
	}
}

// raw is a reply whose stream is the given events.
func raw(events ...string) fakevendor.Reply {
	return fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: sse(events...)}}
}

// TestChatUpstreamStreamEnds: after its finish chunk the answer is whole, so a failure that follows it fails
// nothing, and a stream that carried no usage is counted. The call's own deadline after the first output is a
// timeout the route's rules decide, not committed.
func TestChatUpstreamStreamEnds(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(raw(chunk(`{"content":"Hello"}`, ""), chunk(`{}`, "stop"), `{"type":"error","error":{"type":"api_error","message":"late"}}`))
	resp, err := openai.New(http.DefaultClient).Chat(context.Background(), upstreamTarget(fv), hello())
	if err != nil || resp.Content[0].Text != "Hello" || resp.FinishReason != "stop" || !resp.Usage.UnitsCounted || resp.Usage.OutputTokens != 2 {
		t.Fatalf("answer %+v, err %v", resp, err)
	}

	// A finish chunk that says the answer failed is no whole answer: it fails uncommitted, billed, with none of its text.
	fv.Script(raw(chunk(`{"content":"Hel"}`, ""), chunk(`{}`, "error"), "[DONE]"))
	resp, err = openai.New(http.DefaultClient).Chat(context.Background(), upstreamTarget(fv), hello())
	var failed *core.VendorError
	if !errors.As(err, &failed) || failed.Kind != core.ErrBadOutput || failed.Committed || resp == nil || len(resp.Content) != 0 || resp.Usage.OutputTokens < 1 {
		t.Fatalf("answer %+v, err %+v: want an uncommitted bad_output with the usage", resp, err)
	}

	fv.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{Gap: 5 * time.Second}})
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	resp, err = openai.New(http.DefaultClient).Chat(ctx, upstreamTarget(fv), hello())
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrTimeout || ve.Committed || resp == nil || !resp.Usage.UnitsCounted {
		t.Fatalf("answer %+v, err %+v: want an uncommitted timeout with the counted usage", resp, err)
	}
}

// TestChatWithoutUpstreamStream: a host whose dialect says nothing, or as_asked, gets one request and one answer, as
// before upstream existed, and its error events are read as before.
func TestChatWithoutUpstreamStream(t *testing.T) {
	for _, up := range []string{"", core.DialectAsAsked} {
		fv := fakevendor.Start(t)
		tg := target(fv)
		tg.Dialect.Upstream = up
		resp, err := openai.New(http.DefaultClient).Chat(context.Background(), tg, hello())
		if err != nil || resp.Content[0].Text != "Hello from the fake vendor." {
			t.Fatalf("upstream %q: answer %+v, err %v", up, resp, err)
		}
		got := fv.Requests()[0]
		if stream, usage := sentBody(t, got); stream != nil || usage != nil || got.Header.Get("Accept") != "application/json" {
			t.Fatalf("upstream %q: vendor body %s, Accept %q", up, got.Body, got.Header.Get("Accept"))
		}
	}

	// A caller's own stream on such a host reads a typed error event as it always did: a server_error.
	fv := fakevendor.Start(t)
	fv.Script(raw(`{"type":"error","error":{"type":"rate_limit_exceeded","message":"busy"}}`))
	st, err := openai.New(http.DefaultClient).ChatStream(context.Background(), streamTarget(fv), streamHello())
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = drain(t, st)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer {
		t.Fatalf("stream error %v, want a server_error", err)
	}
}
