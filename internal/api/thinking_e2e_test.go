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

// thinkingCall makes one chat call to op and returns the body fake-a got and the newest row of op.
func thinkingCall(t *testing.T, srv *servertest.Server, fakeA *fakevendor.Vendor, op string) (map[string]any, core.CallRow) {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, op)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", op, resp.StatusCode, body)
	}
	reqs := fakeA.Requests()
	var sent map[string]any
	if err := json.Unmarshal(reqs[len(reqs)-1].Body, &sent); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--op", op, "--json")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Calls) == 0 {
		t.Fatalf("%s: no row", op)
	}
	return sent, list.Calls[0]
}

// TestThinkingLadderEndToEnd is acceptance step 9: none asked of a model that cannot turn thinking off
// sends its lowest level, and the row records asked none, sent low.
func TestThinkingLadderEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil) // small-1 declares low, medium and high
	// An operation's own level its model lacks is refused; a group level that reaches it is warned and saved.
	srv.MustCLI(t, "group", "add", "think", "--thinking", "none")
	srv.MustCLI(t, "op", "add", "support.think", "--group", "think", "--model", "small-1")
	srv.MustCLI(t, "model", "add", "plain-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	srv.MustCLI(t, "group", "add", "plain", "--thinking", "high")
	srv.MustCLI(t, "op", "add", "support.plain", "--group", "plain", "--model", "plain-1")

	sent, row := thinkingCall(t, srv, fakeA, "support.think")
	if sent["reasoning_effort"] != "low" || row.ThinkingAsked != core.ThinkingNone || row.ThinkingSent != core.ThinkingLow {
		t.Fatalf("support.think: vendor got %v, row asked %q sent %q", sent["reasoning_effort"], row.ThinkingAsked, row.ThinkingSent)
	}

	// The slice's own operation asks low, which small-1 declares: sent as it is.
	sent, row = thinkingCall(t, srv, fakeA, "support.reply")
	if sent["reasoning_effort"] != "low" || row.ThinkingAsked != core.ThinkingLow || row.ThinkingSent != core.ThinkingLow {
		t.Fatalf("support.reply: vendor got %v, row asked %q sent %q", sent["reasoning_effort"], row.ThinkingAsked, row.ThinkingSent)
	}

	// A model that declares no levels has no thinking control: no level is sent, and the row says so.
	sent, row = thinkingCall(t, srv, fakeA, "support.plain")
	if _, ok := sent["reasoning_effort"]; ok || row.ThinkingAsked != core.ThinkingHigh || row.ThinkingSent != core.ThinkingUnset {
		t.Fatalf("support.plain: vendor got %v, row asked %q sent %q", sent["reasoning_effort"], row.ThinkingAsked, row.ThinkingSent)
	}

	// A route vendor's own levels replace the model's: fake-a takes only medium and high, so low rounds up.
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},`+
		`"capabilities":{"thinking_levels":["low","medium","high"]},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","capabilities":{"thinking_levels":["medium","high"]}}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}}`, core.HeaderReason, "fake-a takes medium and high")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put small-1: %d %s", resp.StatusCode, body)
	}
	sent, row = thinkingCall(t, srv, fakeA, "support.reply")
	if sent["reasoning_effort"] != "medium" || row.ThinkingAsked != core.ThinkingLow || row.ThinkingSent != core.ThinkingMedium {
		t.Fatalf("support.reply on fake-a's levels: vendor got %v, row asked %q sent %q", sent["reasoning_effort"], row.ThinkingAsked, row.ThinkingSent)
	}
}
