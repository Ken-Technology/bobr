// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func streamTarget(fv *fakevendor.Vendor) core.Target {
	return core.Target{Vendor: "fake-a", Adapter: "openai", BaseURL: fv.URL + "/v1", APIKey: "sk-fake-a", VendorModel: "small-1",
		Headers: map[string]string{core.HeaderHop: "1"}}
}

func streamHello() *core.Request {
	return &core.Request{Format: "openai", Stream: true, Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}},
		Extra: map[string]json.RawMessage{"stream_options": json.RawMessage(`{"include_usage":false}`)}}
}

// drain reads a stream to its end and returns the joined text, the finish reason, the last usage and the error that ended it.
func drain(t *testing.T, st core.Stream) (text, finish string, usage *core.Usage, err error) {
	t.Helper()
	defer st.Close()
	var b strings.Builder
	for {
		c, err := st.Next(context.Background())
		if err != nil {
			if err == io.EOF {
				err = nil
			}
			return b.String(), finish, usage, err
		}
		for _, p := range c.Content {
			b.WriteString(p.Text)
		}
		if c.FinishReason != "" {
			finish = c.FinishReason
		}
		if c.Usage != nil {
			usage = c.Usage
		}
	}
}

func TestChatStreamReadsChunksAndUsage(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Text: "one two three"}, fakevendor.Reply{})
	a := openai.New(http.DefaultClient)
	st, err := a.ChatStream(context.Background(), streamTarget(fv), streamHello())
	if err != nil {
		t.Fatal(err)
	}
	text, finish, usage, err := drain(t, st)
	if err != nil || text != "one two three" || finish != "stop" {
		t.Fatalf("text %q finish %q err %v", text, finish, err)
	}
	if usage == nil || usage.InputTokens != 12 || usage.OutputTokens != 5 {
		t.Fatalf("usage = %+v", usage)
	}
	got := fv.Requests()[0]
	var sent struct {
		Model         string `json:"model"`
		Stream        bool   `json:"stream"`
		StreamOptions struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	if err := json.Unmarshal(got.Body, &sent); err != nil {
		t.Fatal(err)
	}
	// The caller's include_usage: false is replaced: bobr always asks for usage.
	if !sent.Stream || !sent.StreamOptions.IncludeUsage || sent.Model != "small-1" {
		t.Fatalf("vendor body = %s", got.Body)
	}
	if got.Header.Get("Accept") != "text/event-stream" {
		t.Fatalf("Accept = %q", got.Header.Get("Accept"))
	}

	// Chat sends the same headers, except Accept.
	if _, err := a.Chat(context.Background(), streamTarget(fv), &core.Request{Format: "openai", Messages: streamHello().Messages}); err != nil {
		t.Fatal(err)
	}
	chat := fv.Requests()[1].Header.Clone()
	stream := got.Header.Clone()
	for _, h := range []http.Header{chat, stream} {
		h.Del("Accept")
		h.Del("Content-Length")
	}
	for k := range stream {
		if chat.Get(k) != stream.Get(k) {
			t.Fatalf("header %s: Chat sent %q, ChatStream %q", k, chat.Get(k), stream.Get(k))
		}
	}
	if stream.Get("Authorization") != "Bearer sk-fake-a" || stream.Get(core.HeaderHop) != "1" {
		t.Fatalf("vendor headers = %v", stream)
	}
}

func TestChatStreamFailures(t *testing.T) {
	cases := []struct {
		name  string
		reply fakevendor.Reply
		open  core.ErrorKind // the kind ChatStream returns; "" means it opens
		next  core.ErrorKind // the kind Next ends with; "" means a clean end
	}{
		{"rate limit before the stream", fakevendor.Reply{Status: 429, RetryAfter: "2"}, core.ErrRateLimit, ""},
		{"server error before the stream", fakevendor.Reply{Status: 503}, core.ErrServer, ""},
		{"no credits before the stream", fakevendor.Reply{Status: 429, Body: `{"error":{"message":"You have no credits remaining. Add credits to continue using the API.","code":null}}`}, core.ErrBilling, ""},
		{"a no-credits error event", fakevendor.Reply{Stream: &fakevendor.StreamReply{
			Raw: "data: {\"error\":{\"message\":\"You have no credits remaining. Add credits to continue using the API.\",\"type\":\"insufficient_quota\",\"code\":\"credit_balance_exhausted\"}}\n\n"}}, "", core.ErrBilling},
		{"not a stream", fakevendor.Reply{Body: `{"id":"x"}`}, core.ErrBadOutput, ""},
		{"broken after one piece", fakevendor.Reply{Stream: &fakevendor.StreamReply{BreakAfter: 1}}, "", core.ErrServer},
		{"an error event", fakevendor.Reply{Stream: &fakevendor.StreamReply{
			Raw: "data: {\"error\":{\"message\":\"overloaded\",\"type\":\"server_error\",\"code\":null}}\n\n"}}, "", core.ErrServer},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			fv.Script(c.reply)
			st, err := openai.New(http.DefaultClient).ChatStream(context.Background(), streamTarget(fv), streamHello())
			var ve *core.VendorError
			if c.open != "" {
				if !errors.As(err, &ve) || ve.Kind != c.open {
					t.Fatalf("open error %v, want kind %s", err, c.open)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, err = drain(t, st)
			if !errors.As(err, &ve) || ve.Kind != c.next {
				t.Fatalf("stream error %v, want kind %s", err, c.next)
			}
		})
	}
}

func TestChatStreamOpenDetails(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Status: 429, RetryAfter: "2"}, fakevendor.Reply{Body: `{"id":"x"}`})
	a := openai.New(http.DefaultClient)
	_, err := a.ChatStream(context.Background(), streamTarget(fv), streamHello())
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.HTTPStatus != 429 || ve.RetryAfter != 2*time.Second {
		t.Fatalf("rate limit = %+v", err)
	}
	_, err = a.ChatStream(context.Background(), streamTarget(fv), streamHello())
	if !errors.As(err, &ve) || ve.HTTPStatus != 200 || ve.Message != "the vendor did not answer with a stream" {
		t.Fatalf("not a stream = %+v", err)
	}
	// An encode error is bad_request, and nothing is sent.
	req := streamHello()
	req.ToolChoice = &core.ToolChoice{Mode: "sometimes"}
	_, err = a.ChatStream(context.Background(), streamTarget(fv), req)
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || ve.HTTPStatus != 0 || !strings.HasPrefix(ve.Message, "bobr: ") {
		t.Fatalf("encode error = %+v", err)
	}
	if n := len(fv.Requests()); n != 2 {
		t.Fatalf("the vendor got %d requests", n)
	}
}

func TestChatStreamCanceled(t *testing.T) {
	fv := fakevendor.Start(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	fv.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{Hold: hold}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := openai.New(http.DefaultClient).ChatStream(ctx, streamTarget(fv), streamHello())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for range 2 { // the role chunk, then "one"
		if _, err := st.Next(ctx); err != nil {
			t.Fatal(err)
		}
	}
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err = st.Next(ctx)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrCanceled || ve.Message != "canceled" {
		t.Fatalf("error = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
}

// streamServer serves body as an event stream to every request.
func streamServer(t *testing.T, body func(w io.Writer)) core.Target {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		body(w)
	}))
	t.Cleanup(srv.Close)
	return core.Target{Vendor: "own", Adapter: "openai", BaseURL: srv.URL + "/v1/", VendorModel: "m"}
}

func TestChatStreamEventRules(t *testing.T) {
	target := streamServer(t, func(w io.Writer) {
		io.WriteString(w, ": a comment\r\n"+
			"event: message\r\nid: 1\r\nretry: 10\r\n\r\n"+ // no data: skipped
			"data: {\"id\":\"c1\",\"model\":\"m\",\r\ndata:\"choices\":[{\"index\":0,\"delta\":{\"content\":\"one\"},\"finish_reason\":null}]}\r\n\r\n"+
			"data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"+
			"data: {\"id\":\"c1\",\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n")
	})
	st, err := openai.New(http.DefaultClient).ChatStream(context.Background(), target, streamHello())
	if err != nil {
		t.Fatal(err)
	}
	// The body ends after a finish reason with no [DONE]: a clean end.
	text, finish, usage, err := drain(t, st)
	if err != nil || text != "one" || finish != "stop" || usage == nil || usage.InputTokens != 3 || usage.OutputTokens != 2 {
		t.Fatalf("text %q finish %q usage %+v err %v", text, finish, usage, err)
	}
	if _, err := st.Next(context.Background()); err != io.EOF {
		t.Fatalf("Next after the end = %v", err)
	}
}

func TestChatStreamDoneIsFinal(t *testing.T) {
	target := streamServer(t, func(w io.Writer) {
		io.WriteString(w, "data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"one\"}}]}\n\ndata: [DONE]\n\ndata: {\"id\":\"c2\"}\n\n")
	})
	st, err := openai.New(http.DefaultClient).ChatStream(context.Background(), target, streamHello())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if c, err := st.Next(context.Background()); err != nil || c.ID != "c1" {
		t.Fatalf("first = %+v, %v", c, err)
	}
	for range 2 {
		if _, err := st.Next(context.Background()); err != io.EOF {
			t.Fatalf("after [DONE] = %v", err)
		}
	}
}

func TestChatStreamEventTooLarge(t *testing.T) {
	big := strings.Repeat("x", 9<<20)
	for name, write := range map[string]func(w io.Writer){
		"one line":   func(w io.Writer) { io.WriteString(w, "data: "+big+"\n\n") },
		"many lines": func(w io.Writer) { io.WriteString(w, strings.Repeat("data: "+big[:1<<20]+"\n", 9)+"\n") },
	} {
		t.Run(name, func(t *testing.T) {
			st, err := openai.New(http.DefaultClient).ChatStream(context.Background(), streamServer(t, write), streamHello())
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, err = drain(t, st)
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput {
				t.Fatalf("error = %v", err)
			}
		})
	}
}
