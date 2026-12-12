// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func target(fv *fakevendor.Vendor) core.Target {
	return core.Target{Vendor: "fake-a", Adapter: "openai", BaseURL: fv.URL + "/v1", APIKey: "sk-fake-a", VendorModel: "small-1"}
}

func hello() *core.Request {
	return &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
}

func TestChatSendsAndReads(t *testing.T) {
	fv := fakevendor.Start(t)
	resp, err := openai.New(http.DefaultClient).Chat(context.Background(), target(fv), hello())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content[0].Text != "Hello from the fake vendor." || resp.Usage.InputTokens != 12 || resp.Usage.OutputTokens != 5 {
		t.Fatalf("response = %+v", resp)
	}
	got := fv.Requests()[0]
	if got.Path != "/v1/chat/completions" || got.Header.Get("Authorization") != "Bearer sk-fake-a" {
		t.Fatalf("request = %s %v", got.Path, got.Header)
	}
}

// TestChatKeyHeader: a vendor whose spec sets key_header gets the bare key in that header and no Authorization header.
func TestChatKeyHeader(t *testing.T) {
	fv := fakevendor.Start(t)
	tg := target(fv)
	tg.KeyHeader = "api-key"
	if _, err := openai.New(http.DefaultClient).Chat(context.Background(), tg, hello()); err != nil {
		t.Fatal(err)
	}
	got := fv.Requests()[0]
	if got.Header.Get("api-key") != "sk-fake-a" || got.Header.Get("Authorization") != "" {
		t.Fatalf("headers = %v", got.Header)
	}
}

func TestChatFailureKinds(t *testing.T) {
	huge := `{"error":{"message":"` + strings.Repeat("x", 32<<20) + `"}}` // over the 32 MiB an answer may hold
	cases := []struct {
		name    string
		reply   fakevendor.Reply
		timeout time.Duration
		kind    core.ErrorKind
		status  int
		retry   time.Duration
	}{
		{"rate limit", fakevendor.Reply{Status: 429, RetryAfter: "2"}, 0, core.ErrRateLimit, 429, 2 * time.Second},
		{"huge rate limit", fakevendor.Reply{Status: 429, RetryAfter: "2", Body: huge}, 0, core.ErrRateLimit, 429, 2 * time.Second},
		{"huge answer", fakevendor.Reply{Body: huge}, 0, core.ErrBadOutput, 200, 0},
		{"quota", fakevendor.Reply{Status: 429, Body: `{"error":{"message":"quota","code":"insufficient_quota"}}`}, 0, core.ErrBilling, 429, 0},
		{"no credits", fakevendor.Reply{Status: 429, Body: `{"error":{"message":"You have no credits remaining. Add credits to continue using the API.","type":"insufficient_quota","param":null,"code":"credit_balance_exhausted"}}`}, 0, core.ErrBilling, 429, 0},
		{"no credits by message", fakevendor.Reply{Status: 429, Body: `{"error":{"message":"You have no credits remaining. Add credits to continue using the API.","type":null,"param":null,"code":null}}`}, 0, core.ErrBilling, 429, 0},
		{"auth", fakevendor.Reply{Status: 401}, 0, core.ErrAuth, 401, 0},
		{"bad request", fakevendor.Reply{Status: 400}, 0, core.ErrBadRequest, 400, 0},
		{"too long", fakevendor.Reply{Status: 400, Body: `{"error":{"message":"too long","code":"context_length_exceeded"}}`}, 0, core.ErrContextLength, 400, 0},
		{"no such model", fakevendor.Reply{Status: 404, Body: `{"error":{"message":"The model m does not exist","code":"model_not_found"}}`}, 0, core.ErrUnavailable, 404, 0},
		{"filtered", fakevendor.Reply{Status: 400, Body: `{"error":{"message":"no","code":"content_filter"}}`}, 0, core.ErrRefused, 400, 0},
		{"server", fakevendor.Reply{Status: 503}, 0, core.ErrServer, 503, 0},
		{"gateway timeout", fakevendor.Reply{Status: 504}, 0, core.ErrTimeout, 504, 0},
		{"slow", fakevendor.Reply{Delay: 2 * time.Second}, 100 * time.Millisecond, core.ErrTimeout, 0, 0},
		{"not json", fakevendor.Reply{Body: `not json`}, 0, core.ErrBadOutput, 200, 0},
		{"empty", fakevendor.Reply{Body: `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}]}`}, 0, core.ErrEmptyOutput, 200, 0},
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
			_, err := openai.New(http.DefaultClient).Chat(ctx, target(fv), hello())
			var ve *core.VendorError
			if !errors.As(err, &ve) {
				t.Fatalf("error %v is not a *core.VendorError", err)
			}
			if ve.Kind != c.kind || ve.HTTPStatus != c.status || ve.RetryAfter != c.retry {
				t.Fatalf("got %+v, want kind %s status %d retry %v", ve, c.kind, c.status, c.retry)
			}
		})
	}
}

func TestCancelledAndUnreachable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fv := fakevendor.Start(t)
	_, err := openai.New(http.DefaultClient).Chat(ctx, target(fv), hello())
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrCanceled {
		t.Fatalf("cancelled: %v", err)
	}
	dead := core.Target{Vendor: "gone", Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1", VendorModel: "m"}
	_, err = openai.New(http.DefaultClient).Chat(context.Background(), dead, hello())
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.HTTPStatus != 0 || ve.Message != "connection failed" {
		t.Fatalf("unreachable: %v", err)
	}
}

// A 200 answer with no text is an error the vendor still billed: the response comes back beside it.
func TestChatBilledError(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Body: `{"id":"x","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":null,
		"refusal":"I can't help with that."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":7}}`})
	resp, err := openai.New(http.DefaultClient).Chat(context.Background(), target(fv), hello())
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrRefused || resp == nil || resp.Usage.InputTokens != 20 || resp.Usage.OutputTokens != 7 {
		t.Fatalf("refusal: %+v %v", resp, err)
	}
}

// An answer that stops half way has fixed text, never Go's error with the vendor's address in it.
func TestChatAnswerCutShort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 4096)
		_, _ = conn.Read(buf)
		_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 500\r\n\r\n{\"id\":"))
		_ = conn.Close()
	}()
	tg := core.Target{Vendor: "cut", Adapter: "openai", BaseURL: "http://" + ln.Addr().String() + "/v1", VendorModel: "m"}
	_, err = openai.New(http.DefaultClient).Chat(context.Background(), tg, hello())
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.Message != "the answer ended early" {
		t.Fatalf("cut answer: %v", err)
	}
}
