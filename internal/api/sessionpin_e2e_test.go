// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/sessionpin"
)

const pinChat = `{"model":"small-1","messages":[{"role":"user","content":"Where is my order?"}]}`

// pinCall sends one chat call on support.reply, in session when it is not "", and returns the vendor that served it.
func pinCall(t *testing.T, srv *servertest.Server, session string) string {
	t.Helper()
	h := []string{core.HeaderOperation, "support.reply"}
	if session != "" {
		h = append(h, core.HeaderSession, session)
	}
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", pinChat, h...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("session %q: %d %s", session, resp.StatusCode, body)
	}
	return resp.Header.Get(core.HeaderVendor)
}

// pinLastBody returns the JSON body of the last request v received.
func pinLastBody(t *testing.T, v *fakevendor.Vendor) map[string]any {
	t.Helper()
	reqs := v.Requests()
	if len(reqs) == 0 {
		t.Fatal("the fake vendor got no request")
	}
	var m map[string]any
	if err := json.Unmarshal(reqs[len(reqs)-1].Body, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSessionPinEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)

	// s-1 is served by fake-a, the first vendor of the route, and pinned there.
	if v := pinCall(t, srv, "s-1"); v != "fake-a" {
		t.Fatalf("first call of s-1 went to %q", v)
	}

	// Turn the route around and turn prompt caching on.
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1",
		`{"spec":{"types":["chat"],"capabilities":{"prompt_cache":true,"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},`+
			`"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}}`,
		core.HeaderReason, "test: turn the route around")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put model: %d %s", resp.StatusCode, body)
	}

	// A new session follows the new route once the registry has the change.
	deadline := time.Now().Add(5 * time.Second)
	for i := 0; ; i++ {
		if v := pinCall(t, srv, fmt.Sprintf("probe-%d", i)); v == "fake-b" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no call reached fake-b after the route changed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The Anthropic vendor gets automatic caching for a session on a model with prompt_cache.
	if cc, ok := pinLastBody(t, fakeB)["cache_control"].(map[string]any); !ok || cc["type"] != "ephemeral" {
		t.Fatalf("fake-b got no automatic caching: %v", pinLastBody(t, fakeB))
	}

	// s-1 stays on fake-a, which gets a cache key made from the session, not the session itself.
	if v := pinCall(t, srv, "s-1"); v != "fake-a" {
		t.Fatalf("pinned session s-1 went to %q", v)
	}
	want := sessionpin.CacheKey(srv.Project, "small-1", "s-1")
	if got := pinLastBody(t, fakeA)["prompt_cache_key"]; got != want {
		t.Fatalf("prompt_cache_key = %v, want %q", got, want)
	}
	reqs := fakeA.Requests()
	if got := reqs[len(reqs)-1].Header.Get("x-session-affinity"); got != want {
		t.Fatalf("x-session-affinity = %q, want %q", got, want)
	}

	// A call with no session follows the route and asks for no caching.
	if v := pinCall(t, srv, ""); v != "fake-b" {
		t.Fatalf("call with no session went to %q", v)
	}
	if cc, ok := pinLastBody(t, fakeB)["cache_control"]; ok {
		t.Fatalf("a call with no session asked fake-b to cache: %v", cc)
	}
}
