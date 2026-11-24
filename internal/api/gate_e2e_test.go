// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/gate"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
)

type gateClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *gateClock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *gateClock) Add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.now = c.now.Add(d) }

// gateServer boots bobr with a gate on a fake clock and simple.Router, which never falls back,
// so a refusal is the call's answer.
func gateServer(t *testing.T) (*servertest.Server, *fakevendor.Vendor, *gateClock) {
	t.Helper()
	clk := &gateClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Gate = gate.New(clk, p.Log, gate.Options{})
		p.Router = simple.Router{Gate: p.Gate}
	})
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	return srv, fakeA, clk
}

func gateChat(t *testing.T, srv *servertest.Server) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/chat/completions",
		`{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`, core.HeaderOperation, "support.reply")
}

func gateErrorCode(t *testing.T, body []byte) string {
	t.Helper()
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("error body %s: %v", body, err)
	}
	return e.Error.Code
}

// TestDefaultGateIsWired: the server's own wiring, with no part swapped out, has a gate in front of each
// vendor. A 401 from fake-a opens its vendor circuit, so the next call is refused without sending.
func TestDefaultGateIsWired(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	// RegisterSlice puts fake-b, at an address nothing answers, in tier 1: route small-1 to fake-a alone, so
	// each call's answer is fake-a's.
	anthPut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},`+
		`"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`)
	fakeA.SetDefault(fakevendor.Reply{Status: 401})

	resp, body := gateChat(t, srv)
	if resp.StatusCode != http.StatusBadGateway || gateErrorCode(t, body) != "auth" {
		t.Fatalf("first call: status %d: %s", resp.StatusCode, body)
	}
	resp, body = gateChat(t, srv)
	if resp.StatusCode != http.StatusServiceUnavailable || gateErrorCode(t, body) != "circuit_open" || resp.Header.Get("Retry-After") != "300" {
		t.Fatalf("second call: status %d, Retry-After %q: %s", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	if n := len(fakeA.Requests()); n != 1 {
		t.Fatalf("fake-a got %d requests, want 1: the open vendor circuit must not send", n)
	}
}

// TestCircuitBreakerEndToEnd is acceptance step 7: after 5 straight failures on fake-a, the next call skips it
// without sending, and it is tried again once after the cool-down.
func TestCircuitBreakerEndToEnd(t *testing.T) {
	srv, fakeA, clk := gateServer(t)
	fakeA.SetDefault(fakevendor.Reply{Status: 500})
	for i := 0; i < 5; i++ {
		if resp, body := gateChat(t, srv); resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("failure %d: status %d: %s", i+1, resp.StatusCode, body)
		}
	}

	resp, body := gateChat(t, srv)
	if resp.StatusCode != http.StatusServiceUnavailable || gateErrorCode(t, body) != "circuit_open" ||
		resp.Header.Get("Retry-After") != "30" || resp.Header.Get(core.HeaderShouldRetry) != "true" {
		t.Fatalf("sixth call: status %d, Retry-After %q, x-should-retry %q: %s", resp.StatusCode,
			resp.Header.Get("Retry-After"), resp.Header.Get(core.HeaderShouldRetry), body)
	}
	if n := len(fakeA.Requests()); n != 5 {
		t.Fatalf("fake-a got %d requests, want 5: the open circuit must not send", n)
	}

	clk.Add(30 * time.Second)
	fakeA.SetDefault(fakevendor.Reply{})
	if resp, body := gateChat(t, srv); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("trial: status %d: %s", resp.StatusCode, body)
	}
	if resp, body := gateChat(t, srv); resp.StatusCode != http.StatusOK {
		t.Fatalf("after the trial: status %d: %s", resp.StatusCode, body)
	}
	if n := len(fakeA.Requests()); n != 7 {
		t.Fatalf("fake-a got %d requests, want 7", n)
	}

	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--op", "support.reply", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	refused := 0
	for _, row := range list.Calls {
		if row.ErrorKind == core.ErrCircuitOpen {
			refused++
			if row.Vendor != "fake-a" || row.Status == "ok" {
				t.Fatalf("refusal row = %+v", row)
			}
		}
	}
	if len(list.Calls) != 8 || refused != 1 {
		t.Fatalf("%d rows, %d circuit_open; want 8 and 1", len(list.Calls), refused)
	}
}

// TestRPMLimitEndToEnd: the model's route caps fake-a at one request a minute.
func TestRPMLimitEndToEnd(t *testing.T) {
	srv, fakeA, clk := gateServer(t)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1",
		`{"spec":{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","limits":{"rpm":1}}]}]}}`,
		core.HeaderReason, "gate test: one request a minute")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put model: %d %s", resp.StatusCode, body)
	}
	if resp, body := gateChat(t, srv); resp.StatusCode != http.StatusOK {
		t.Fatalf("first call: %d %s", resp.StatusCode, body)
	}
	resp, body = gateChat(t, srv)
	if resp.StatusCode != http.StatusServiceUnavailable || gateErrorCode(t, body) != "limited" || resp.Header.Get("Retry-After") != "60" {
		t.Fatalf("second call: status %d, Retry-After %q: %s", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	if n := len(fakeA.Requests()); n != 1 {
		t.Fatalf("fake-a got %d requests, want 1", n)
	}
	clk.Add(time.Minute)
	if resp, body := gateChat(t, srv); resp.StatusCode != http.StatusOK {
		t.Fatalf("a minute later: %d %s", resp.StatusCode, body)
	}
}
