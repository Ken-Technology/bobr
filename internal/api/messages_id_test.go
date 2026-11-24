// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestMessagesIDs: POST /v1/messages answers a msg_ id, whatever format the vendor speaks. The route does not
// stream yet; the stream writer's message_start id is checked in the anthropic package (TestMessageIDs).
func TestMessagesIDs(t *testing.T) {
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	id := func() string {
		t.Helper()
		resp, body := msgsPost(t, srv, `{"model":"small-1","max_tokens":100,"messages":[{"role":"user","content":"Say hi"}]}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d: %s", resp.StatusCode, body)
		}
		var msg struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(body, &msg); err != nil {
			t.Fatal(err)
		}
		return msg.ID
	}

	// fake-a, an OpenAI-format vendor, answers a chatcmpl- id.
	if got := id(); !strings.HasPrefix(got, "msg_") || strings.Contains(got, "chatcmpl") || len(got) <= len("msg_") {
		t.Fatalf("served by fake-a: id %q", got)
	}

	// fake-b, an Anthropic-format vendor: its own msg_ id goes out unchanged.
	anthPut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},`+
		`"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	if got := id(); !strings.HasPrefix(got, "msg_fake_") {
		t.Fatalf("served by fake-b: id %q", got)
	}
}
