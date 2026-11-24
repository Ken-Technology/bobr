// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// overrideBody is a chat request; effort "" leaves reasoning_effort out.
func overrideBody(effort string, stream bool) string {
	body := map[string]any{"model": "small-1", "messages": []any{map[string]any{"role": "user", "content": "Say hi"}}}
	if effort != "" {
		body["reasoning_effort"] = effort
	}
	if stream {
		body["stream"] = true
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// overrideSent is the reasoning_effort of the last request fake-a got.
func overrideSent(t *testing.T, fakeA *fakevendor.Vendor) any {
	t.Helper()
	reqs := fakeA.Requests()
	var sent map[string]any
	if err := json.Unmarshal(reqs[len(reqs)-1].Body, &sent); err != nil {
		t.Fatal(err)
	}
	return sent["reasoning_effort"]
}

// overrideRow is the first row of the call an answer names.
func overrideRow(t *testing.T, srv *servertest.Server, resp *http.Response) core.CallRow {
	t.Helper()
	rows := anthAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) == 0 {
		t.Fatal("no row")
	}
	return rows[0]
}

// TestThinkingOverride: when the registry's thinking level replaces a different level the request asked for,
// every answer of the call says so in X-Bobr-Thinking-Override, and the row keeps both levels.
func TestThinkingOverride(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	// support.reply sets thinking low; support.open sets no level.
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "op", "add", "support.open", "--group", "support", "--model", "small-1")
	const want = "caller=none, registry=low"

	// The registry wins, and the answer and the row say the caller's level was replaced.
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", overrideBody("none", false), core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderThinkingOverride) != want {
		t.Fatalf("plain: %d, override %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderThinkingOverride), body)
	}
	if got := overrideSent(t, fakeA); got != "low" {
		t.Fatalf("vendor got reasoning_effort %v", got)
	}
	if row := overrideRow(t, srv, resp); row.ThinkingCaller != core.ThinkingNone || row.ThinkingAsked != core.ThinkingLow ||
		row.ThinkingSent != core.ThinkingLow {
		t.Fatalf("row caller %q asked %q sent %q", row.ThinkingCaller, row.ThinkingAsked, row.ThinkingSent)
	}

	// Streamed: the header goes out with the stream's start.
	resp = streamPost(t, srv, overrideBody("none", true))
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderThinkingOverride) != want {
		t.Fatalf("stream: %d, override %q", resp.StatusCode, resp.Header.Get(core.HeaderThinkingOverride))
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	if row := overrideRow(t, srv, resp); row.ThinkingCaller != core.ThinkingNone || row.ThinkingAsked != core.ThinkingLow || !row.Stream {
		t.Fatalf("stream row caller %q asked %q", row.ThinkingCaller, row.ThinkingAsked)
	}

	// An error answer of the call carries it too.
	fakeA.Script(fakevendor.Reply{Status: http.StatusBadRequest})
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", overrideBody("none", false), core.HeaderOperation, "support.reply")
	if resp.StatusCode == http.StatusOK || resp.Header.Get(core.HeaderThinkingOverride) != want {
		t.Fatalf("error: %d, override %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderThinkingOverride), body)
	}

	// The same level as the registry's, or none asked: nothing was replaced.
	for _, effort := range []string{"low", ""} {
		resp, body = srv.Do(t, "POST", "/v1/chat/completions", overrideBody(effort, false), core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusOK || resp.Header.Values(core.HeaderThinkingOverride) != nil {
			t.Fatalf("effort %q: %d, override %q: %s", effort, resp.StatusCode, resp.Header.Get(core.HeaderThinkingOverride), body)
		}
		if row := overrideRow(t, srv, resp); row.ThinkingCaller != core.ThinkingLevel(effort) || row.ThinkingAsked != core.ThinkingLow {
			t.Fatalf("effort %q: row caller %q asked %q", effort, row.ThinkingCaller, row.ThinkingAsked)
		}
	}

	// An operation that sets no level runs the request's: nothing was replaced.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", overrideBody("none", false), core.HeaderOperation, "support.open")
	if resp.StatusCode != http.StatusOK || resp.Header.Values(core.HeaderThinkingOverride) != nil {
		t.Fatalf("support.open: %d, override %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderThinkingOverride), body)
	}
	if row := overrideRow(t, srv, resp); row.ThinkingCaller != core.ThinkingNone || row.ThinkingAsked != core.ThinkingNone {
		t.Fatalf("support.open: row caller %q asked %q", row.ThinkingCaller, row.ThinkingAsked)
	}
}
