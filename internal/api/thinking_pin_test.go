// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	levelrules "github.com/Ken-Technology/bobr/internal/thinking"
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

// TestMismatchSaysWhatTheCallSends pins that the level rules (internal/thinking) read a stored mismatch as calls run it: the level
// its warning says each entry is sent is the level the vendor gets and the call row records, and once the model
// has the level again the setting is no longer a mismatch.
func TestMismatchSaysWhatTheCallSends(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil) // small-1 declares low, medium and high
	// A write may not set a level its model lacks, so the mismatch is stored the way one comes to exist: small-1
	// has max while support.pin is added with it, then stops declaring it.
	small1 := func(levels string) {
		t.Helper()
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},`+
			`"capabilities":{"thinking_levels":[`+levels+`]},"route":[`+
			`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("small-1 with levels %s: %d %s", levels, resp.StatusCode, body)
		}
	}
	small1(`"low","medium","high","max"`)
	srv.MustCLI(t, "op", "add", "support.pin", "--group", "support", "--model", "small-1", "--thinking", "max")
	small1(`"low","medium","high"`)
	mismatch := func() (levelrules.Mismatch, bool) {
		t.Helper()
		var objs []core.Object
		for _, kind := range []core.Kind{core.KindSettings, core.KindGroup, core.KindOperation, core.KindOverride, core.KindModel, core.KindFamily} {
			got, err := srv.Store.ListObjects(context.Background(), srv.Project, kind)
			if err != nil {
				t.Fatal(err)
			}
			objs = append(objs, got...)
		}
		for _, m := range levelrules.Mismatches(levelrules.FromObjects(objs)) {
			if m.Subject() == "operation support.pin" {
				return m, true
			}
		}
		return levelrules.Mismatch{}, false
	}

	m, ok := mismatch()
	if !ok || m.Warning() != "operation support.pin asks for thinking max, but model small-1 has only low, medium and high: it is sent high" {
		t.Fatalf("mismatch %v: %q", ok, m.Warning())
	}
	sent, row := thinkingCall(t, srv, fakeA, "support.pin")
	if len(m.Sent) != 2 || m.Sent[0].Vendor != "fake-a" || sent["reasoning_effort"] != string(m.Sent[0].Level) ||
		row.ThinkingSent != m.Sent[0].Level || row.ThinkingAsked != m.Level {
		t.Fatalf("package says %+v; vendor got %v, row asked %q sent %q", m.Sent, sent["reasoning_effort"], row.ThinkingAsked, row.ThinkingSent)
	}

	// small-1 gains max: support.pin is no longer a mismatch, and max is sent as is.
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},`+
		`"capabilities":{"thinking_levels":["low","medium","high","max"]},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("widen small-1: %d %s", resp.StatusCode, body)
	}
	if m, ok := mismatch(); ok {
		t.Fatalf("still a mismatch: %q", m.Warning())
	}
	sent, row = thinkingCall(t, srv, fakeA, "support.pin")
	if sent["reasoning_effort"] != "xhigh" || row.ThinkingSent != core.ThinkingMax {
		t.Fatalf("after the widening: vendor got %v, row sent %q", sent["reasoning_effort"], row.ThinkingSent)
	}
}
