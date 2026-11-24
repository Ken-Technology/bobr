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

type nativeAnswer struct {
	CallID   string        `json:"call_id"`
	Response core.Response `json:"response"`
	Vendor   string        `json:"vendor"`
	Model    string        `json:"model"`
	Variant  string        `json:"variant"`
	CostUSD  float64       `json:"cost_usd"`
}

type nativeError struct {
	Error struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Kind    core.ErrorKind `json:"kind"`
	} `json:"error"`
}

// nativeRows returns the ledger rows of one operation, newest first.
func nativeRows(t *testing.T, srv *servertest.Server, op string) []core.CallRow {
	t.Helper()
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--op", op, "--json")), &list); err != nil {
		t.Fatal(err)
	}
	return list.Calls
}

// nativeAttempts returns every row of one call, by its call id.
func nativeAttempts(t *testing.T, srv *servertest.Server, callID string) []core.CallRow {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get call %q: %d %s", callID, resp.StatusCode, body)
	}
	var out struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Attempts
}

// TestNativeCallEndToEnd is acceptance step 4: the native route with the same operation and no model
// in the request is served by small-1 and writes a second row.
func TestNativeCallEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)

	// Step 3 first, through the OpenAI route, so the native call writes the second row.
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "POST", "/v1/calls", `{
		"operation": "support.reply",
		"request": {"messages": [{"role": "user", "content": [{"type": "text", "text": "Say hi"}]}]},
		"tenant": "t1", "entity": "ticket-7", "unit": "u-42", "deadline_ms": 5000}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("native: %d %s", resp.StatusCode, body)
	}
	var got nativeAnswer
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Vendor != "fake-a" || got.Model != "small-1" || got.Variant != "default" || got.CostUSD <= 0 ||
		got.CallID == "" || got.CallID != resp.Header.Get(core.HeaderCallID) ||
		resp.Header.Get(core.HeaderModel) != "small-1" || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("answer = %s, headers = %v", body, resp.Header)
	}
	if len(got.Response.Content) != 1 || got.Response.Content[0].Text != "Hello from the fake vendor." ||
		got.Response.FinishReason != "stop" || got.Response.Usage.InputTokens != 12 || got.Response.Usage.OutputTokens != 5 {
		t.Fatalf("response = %+v", got.Response)
	}

	// fake-a got the operation's model and settings.
	reqs := fakeA.Requests()
	if len(reqs) != 2 {
		t.Fatalf("fake-a got %d requests, want 2", len(reqs))
	}
	var sent struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
		Effort    string `json:"reasoning_effort"`
	}
	if err := json.Unmarshal(reqs[1].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Model != "small-1" || sent.MaxTokens != 512 || sent.Effort != "low" {
		t.Fatalf("vendor body = %s", reqs[1].Body)
	}

	// A second row, with the native call's scope.
	rows := nativeRows(t, srv, "support.reply")
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	row := rows[0]
	if row.ID != got.CallID || row.Model != "small-1" || row.Status != "ok" || row.Vendor != "fake-a" ||
		row.Tenant != "t1" || row.Entity != "ticket-7" || row.UnitKey != "u-42" || row.Usage.InputTokens != 12 {
		t.Fatalf("row = %+v", row)
	}
}
