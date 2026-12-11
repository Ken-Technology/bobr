// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// rtRoute replaces live-m's route with tiers, a JSON list's items, keeping its type and price.
func rtRoute(t *testing.T, srv *servertest.Server, tiers string) {
	t.Helper()
	routePut(t, srv, "model", "live-m", `{"types":["realtime"],"price":{"per_unit":0.001,"unit_kind":"second"},"route":[`+tiers+`]}`)
}

// TestRealtimeCircuitScoresTheHandshake: the gate scores a socket at its 101, as a success. Five sockets on rt-a
// that each run out their life end with a timeout the gate would count (past rt-a's timeout_ms), and rt-a's
// circuit stays closed. A socket still holds rt-a's concurrency slot until it closes.
func TestRealtimeCircuitScoresTheHandshake(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	rtRoute(t, srv, `{"vendors":[{"vendor":"rt-a","vendor_model":"m1","timeout_ms":100,"limits":{"concurrency":1}}]},`+
		`{"vendors":[{"vendor":"rt-c","vendor_model":"m1"}]}`)
	for i := 1; i <= 5; i++ {
		conn, resp := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live", core.HeaderDeadline, "300")
		if v := resp.Header.Get(core.HeaderVendor); v != "rt-a" {
			t.Fatalf("socket %d opened on %q", i, v)
		}
		realtimeNext(t, realtimeFrames(conn)) // the close at the end of its life
		rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
		if r := rows[0]; len(rows) != 1 || r.Status != "error" || r.ErrorKind != core.ErrTimeout || r.LatencyMS < 250 {
			t.Fatalf("socket %d rows = %+v", i, rows)
		}
	}

	held, resp := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	if v := resp.Header.Get(core.HeaderVendor); v != "rt-a" {
		t.Fatalf("the sixth socket opened on %q: rows %+v", v, realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1))
	}
	_, resp = realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
	if v := resp.Header.Get(core.HeaderVendor); v != "rt-c" || rows[0].Vendor != "rt-a" || rows[0].ErrorKind != core.ErrLimited {
		t.Fatalf("with a socket open on rt-a, the next opened on %q; rows %+v", v, rows)
	}
	held.Close()
}

// stalledVendor takes TCP connections and never answers, like a load balancer in front of a hung backend. It
// returns its base URL.
func stalledVendor(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	return "http://" + ln.Addr().String()
}

// TestRealtimeHandshakeTimeout: a vendor that takes the connection and never answers the upgrade, on a route
// entry with no timeout_ms, is given up after the handshake timeout, and the socket opens on the next vendor.
// The timeout ends with the dial: the socket outlives it.
func TestRealtimeHandshakeTimeout(t *testing.T) {
	srv, _, _, _ := rtSetup(t, func(p *api.Parts) { p.RealtimeOpen = 300 * time.Millisecond })
	srv.MustCLI(t, "vendor", "add", "rt-stall", "--adapter", "relaystub", "--base-url", stalledVendor(t))
	srv.MustCLI(t, "vendor", "key", "set", "rt-stall", "--value", "k-stall")
	rtRoute(t, srv, `{"vendors":[{"vendor":"rt-stall","vendor_model":"m1"}]},{"vendors":[{"vendor":"rt-a","vendor_model":"m1"}]}`)

	start := time.Now()
	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	if v := resp.Header.Get(core.HeaderVendor); v != "rt-a" {
		t.Fatalf("opened on %q", v)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("opened after %v", took)
	}
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
	if r := rows[0]; r.Vendor != "rt-stall" || r.ErrorKind != core.ErrTimeout || r.LatencyMS < 250 {
		t.Fatalf("first row = %+v", r)
	}
	time.Sleep(500 * time.Millisecond) // past the handshake timeout
	in := realtimeFrames(conn)
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 10), true))
	if f := realtimeNext(t, in); string(f.Payload) != `{"got":10}` {
		t.Fatalf("after the handshake timeout: %+v", f)
	}
}

// holdRecorder keeps the HoldFor of each attempt, then admits it as the admitter it wraps does.
type holdRecorder struct {
	core.Admitter
	mu    sync.Mutex
	holds []time.Duration
}

func (h *holdRecorder) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	h.mu.Lock()
	h.holds = append(h.holds, in.HoldFor)
	h.mu.Unlock()
	return h.Admitter.Admit(ctx, in)
}

// take returns the holds kept so far and forgets them.
func (h *holdRecorder) take() []time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.holds
	h.holds = nil
	return out
}

// TestRealtimeHoldsBudgetsForTheSocketsLife: each attempt of a socket asks the budgets to hold its money in
// flight for the socket's life and the close wait, not the 10 minutes a call gets: a socket lives up to 4 hours.
func TestRealtimeHoldsBudgetsForTheSocketsLife(t *testing.T) {
	rec := &holdRecorder{}
	srv, _, _, _ := rtSetup(t, func(p *api.Parts) { rec.Admitter, p.Admitter = p.Admitter, rec })
	for _, c := range []struct {
		deadline string
		want     time.Duration
	}{{"7200000", 2*time.Hour + 5*time.Second}, {"", time.Hour + 5*time.Second}} {
		header := []string{core.HeaderOperation, "call.live"}
		if c.deadline != "" {
			header = append(header, core.HeaderDeadline, c.deadline)
		}
		conn, _ := realtimeDial(t, srv, "/v1/realtime/listen", header...)
		conn.Close()
		holds := rec.take()
		if len(holds) == 0 || slices.ContainsFunc(holds, func(d time.Duration) bool { return d != c.want }) {
			t.Errorf("deadline %q: holds %v, want each %v", c.deadline, holds, c.want)
		}
	}
}
