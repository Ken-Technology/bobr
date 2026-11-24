// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestMCPOriginOK checks the Origin rule of POST /mcp: none, or the request's own host in any case.
func TestMCPOriginOK(t *testing.T) {
	for _, c := range []struct {
		origin, host string
		ok           bool
	}{
		{"", "bobr.example.com", true},
		{"https://bobr.example.com", "bobr.example.com", true},
		{"HTTPS://BOBR.Example.COM", "bobr.example.com", true},
		{"https://bobr.example.com:8443", "BOBR.EXAMPLE.COM:8443", true},
		{"https://bobr.example.com:8443", "bobr.example.com", false},
		{"https://evil.example", "bobr.example.com", false},
		{"null", "bobr.example.com", false},
	} {
		r := httptest.NewRequest("POST", "/mcp", nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if got := mcpOriginOK(r); got != c.ok {
			t.Errorf("Origin %q, Host %q: %v, want %v", c.origin, c.host, got, c.ok)
		}
	}
}

// TestMCPReadBody checks that an MCP message is read through the call bodies' budget: it holds its share
// until its request ends, gets 503 limited when there is no room, and gives a refused body's share back.
func TestMCPReadBody(t *testing.T) {
	a, _ := testAPI()
	old := bodyWait
	t.Cleanup(func() { bodyWait = old })
	bodyWait = 50 * time.Millisecond
	read := func(body io.Reader, size int64) (*httptest.ResponseRecorder, []byte, bool, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		r := httptest.NewRequest("POST", "/mcp", body).WithContext(ctx)
		r.ContentLength = size
		rec := httptest.NewRecorder()
		b, ok := a.mcpReadBody(rec, r)
		return rec, b, ok, cancel
	}
	const msg = `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	_, b, ok, done := read(strings.NewReader(msg), int64(len(msg)))
	if !ok || string(b) != msg {
		t.Fatalf("a message: %q %v", b, ok)
	}
	if a.bodies.TryAcquire(bodyBudget) {
		t.Fatal("the whole budget was free while an MCP message was held")
	}
	done()
	deadline := time.Now().Add(2 * time.Second)
	for !a.bodies.TryAcquire(bodyBudget) { // now this test holds the whole budget
		if time.Now().After(deadline) {
			t.Fatal("the message's share was not given back when its request ended")
		}
		time.Sleep(time.Millisecond)
	}

	rec, _, ok, done := read(strings.NewReader(msg), int64(len(msg)))
	defer done()
	if ok || rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"limited"`) {
		t.Fatalf("no room: %d %s", rec.Code, rec.Body)
	}
	a.bodies.Release(bodyBudget)

	// A body too large is refused, declared or not, and gives its share back.
	for _, size := range []int64{mcpMaxBody + 1, -1} {
		rec, _, ok, done := read(&endless{left: mcpMaxBody + 1}, size)
		done()
		if ok || rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "larger than 16 MiB") {
			t.Fatalf("a body over 16 MiB, length %d: %d %s", size, rec.Code, rec.Body)
		}
	}
	if !a.bodies.TryAcquire(bodyBudget) {
		t.Fatal("a refused MCP body kept its share of the budget")
	}
}
