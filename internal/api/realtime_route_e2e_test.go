// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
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
