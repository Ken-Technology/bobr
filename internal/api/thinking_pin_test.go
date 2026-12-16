// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestStoredLevelMismatchKeepsWorking pins what no thinking-level change may alter: an operation whose model
// stopped declaring its level still calls, rounded as before; an unrelated write to it still saves; and undoing the
// model change still works.
func TestStoredLevelMismatchKeepsWorking(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil) // small-1 declares low, medium and high
	srv.MustCLI(t, "op", "add", "support.pin", "--group", "support", "--model", "small-1", "--thinking", "high")

	// small-1 stops declaring high: support.pin now asks for a level its model lacks.
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},`+
		`"capabilities":{"thinking_levels":["low","medium"]},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}}`,
		core.HeaderReason, "small-1 stops at medium")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("narrow small-1: %d %s", resp.StatusCode, body)
	}
	sent, row := thinkingCall(t, srv, fakeA, "support.pin")
	if sent["reasoning_effort"] != "medium" || row.ThinkingAsked != core.ThinkingHigh || row.ThinkingSent != core.ThinkingMedium {
		t.Fatalf("after the narrowing: vendor got %v, row asked %q sent %q", sent["reasoning_effort"], row.ThinkingAsked, row.ThinkingSent)
	}

	// A write to support.pin that leaves its model and level alone still saves.
	srv.MustCLI(t, "op", "set", "support.pin", "--max-tokens", "300")
	sent, row = thinkingCall(t, srv, fakeA, "support.pin")
	if sent["reasoning_effort"] != "medium" || row.ThinkingSent != core.ThinkingMedium {
		t.Fatalf("after an unrelated write: vendor got %v, row sent %q", sent["reasoning_effort"], row.ThinkingSent)
	}

	// Undoing the narrowing is a revert like any other and is never refused.
	var list struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "model", "--name", "small-1", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Changes) == 0 {
		t.Fatal("no change of small-1")
	}
	srv.MustCLI(t, "audit", "revert", strconv.FormatInt(list.Changes[0].ID, 10)) // newest first
	sent, row = thinkingCall(t, srv, fakeA, "support.pin")
	if sent["reasoning_effort"] != "high" || row.ThinkingSent != core.ThinkingHigh {
		t.Fatalf("after the revert: vendor got %v, row sent %q", sent["reasoning_effort"], row.ThinkingSent)
	}
}
