// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// msgsPost sends an Anthropic-format call with the key in x-api-key, as the official Anthropic client does.
func msgsPost(t *testing.T, srv *servertest.Server, body string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/messages", body,
		"Authorization", "", "x-api-key", srv.AdminKey, "anthropic-version", "2023-06-01",
		core.HeaderOperation, "support.reply")
}

func TestMessagesEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)

	resp, body := msgsPost(t, srv, `{"model":"small-1","max_tokens":100,"system":"Be brief.",`+
		`"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}],"top_k":5,"metadata":{"user_id":"u-1"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderCallID) == "" {
		t.Fatalf("headers %v", resp.Header)
	}
	var msg struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Type != "message" || msg.Role != "assistant" || msg.Model != "small-1" || msg.StopReason != "end_turn" ||
		len(msg.Content) != 1 || msg.Content[0].Type != "text" || msg.Content[0].Text != "Hello from the fake vendor." ||
		msg.Usage.InputTokens != 12 || msg.Usage.OutputTokens != 5 {
		t.Fatalf("message = %s", body)
	}

	reqs := fakeA.Requests()
	if len(reqs) != 1 {
		t.Fatalf("fake-a got %d requests", len(reqs))
	}
	var sent struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		MaxTokens int             `json:"max_tokens"`
		TopK      json.RawMessage `json:"top_k"`
		Metadata  json.RawMessage `json:"metadata"`
	}
	if err := json.Unmarshal(reqs[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Messages) != 2 || sent.Messages[0].Role != "system" || string(sent.Messages[0].Content) != `"Be brief."` ||
		sent.Messages[1].Role != "user" || string(sent.Messages[1].Content) != `"Say hi"` {
		t.Fatalf("fake-a body %s", reqs[0].Body)
	}
	if sent.MaxTokens != 512 || sent.TopK != nil || sent.Metadata != nil {
		t.Fatalf("fake-a got max_tokens %d, top_k %s, metadata %s", sent.MaxTokens, sent.TopK, sent.Metadata)
	}
}

// msgsOneVendor routes small-1 to fake-a alone, so a test means the same thing whether or not the
// route engine (which can fall back to fake-b) is merged.
func msgsOneVendor(t *testing.T, srv *servertest.Server) {
	t.Helper()
	resp, b := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}}`, core.HeaderReason, "one vendor")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put model: %d %s", resp.StatusCode, b)
	}
}

// msgsError reads an Anthropic error answer.
func msgsError(t *testing.T, body []byte) (typ, errType, message string) {
	t.Helper()
	var e struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return e.Type, e.Error.Type, e.Error.Message
}

func TestMessagesVendorErrorEndToEnd(t *testing.T) {
	for _, c := range []struct {
		name    string
		reply   fakevendor.Reply
		status  int
		errType string
	}{
		{"rate limit", fakevendor.Reply{Status: 429, RetryAfter: "3"}, 429, "rate_limit_error"},
		{"model gone", fakevendor.Reply{Status: 404, Body: `{"error":{"message":"The model does not exist",` +
			`"type":"invalid_request_error","code":"model_not_found"}}`}, 404, "not_found_error"},
		{"too long", fakevendor.Reply{Status: 400, Body: `{"error":{"message":"maximum context length exceeded",` +
			`"type":"invalid_request_error","code":"context_length_exceeded"}}`}, 400, "invalid_request_error"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := servertest.Start(t)
			fakeA := fakevendor.Start(t)
			srv.RegisterSlice(t, fakeA, nil)
			msgsOneVendor(t, srv)
			fakeA.SetDefault(c.reply)

			resp, body := msgsPost(t, srv, `{"model":"small-1","max_tokens":100,"messages":[{"role":"user","content":"Say hi"}]}`)
			typ, errType, msg := msgsError(t, body)
			if resp.StatusCode != c.status || typ != "error" || errType != c.errType || msg == "" ||
				resp.Header.Get(core.HeaderCallID) == "" || resp.Header.Get(core.HeaderShouldRetry) != "false" {
				t.Fatalf("status %d headers %v body %s", resp.StatusCode, resp.Header, body)
			}
			if c.status == 429 && resp.Header.Get("Retry-After") != "3" {
				t.Fatalf("Retry-After %q", resp.Header.Get("Retry-After"))
			}
		})
	}
}

func TestMessagesRefusedEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)

	resp, body := msgsPost(t, srv, `{"model":"small-1","max_tokens":100,"messages":[]}`)
	typ, errType, _ := msgsError(t, body)
	callID := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusBadRequest || typ != "error" || errType != "invalid_request_error" || callID == "" {
		t.Fatalf("status %d call id %q body %s", resp.StatusCode, callID, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	var call struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &call); err != nil || resp.StatusCode != http.StatusOK ||
		len(call.Attempts) != 1 || call.Attempts[0].Status != "refused" {
		t.Fatalf("call %d %s (%v)", resp.StatusCode, body, err)
	}
	if len(fakeA.Requests()) != 0 {
		t.Fatalf("fake-a got %d requests", len(fakeA.Requests()))
	}
}

// TestMessagesStreamRefusedEndToEnd: until the pipeline streams, "stream": true is refused in Anthropic's
// shape, with a call id and a refused row, and the vendor gets nothing. The streaming task replaces this test
// when it wires the stream writer into the route.
func TestMessagesStreamRefusedEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)

	resp, body := msgsPost(t, srv, `{"model":"small-1","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"Say hi"}]}`)
	typ, errType, msg := msgsError(t, body)
	callID := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusBadRequest || typ != "error" || errType != "invalid_request_error" ||
		msg != "streaming arrives in a later release" || callID == "" || resp.Header.Get(core.HeaderShouldRetry) != "false" {
		t.Fatalf("status %d headers %v body %s", resp.StatusCode, resp.Header, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	var call struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &call); err != nil || resp.StatusCode != http.StatusOK ||
		len(call.Attempts) != 1 || call.Attempts[0].Status != "refused" {
		t.Fatalf("call %d %s (%v)", resp.StatusCode, body, err)
	}
	if len(fakeA.Requests()) != 0 {
		t.Fatalf("fake-a got %d requests", len(fakeA.Requests()))
	}
}
