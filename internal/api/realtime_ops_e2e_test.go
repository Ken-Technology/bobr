// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

func TestRealtimeSocketCap(t *testing.T) {
	srv, _, _, _ := rtSetup(t, func(p *api.Parts) { p.RealtimeMaxSockets = 1 })
	first, _ := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusServiceUnavailable || he.Header.Get("Retry-After") != "1" ||
		he.Header.Get("x-should-retry") != "true" || he.Header.Get(core.HeaderError) != string(core.ErrLimited) ||
		!strings.Contains(string(he.Body), "BOBR_REALTIME_MAX_SOCKETS") {
		t.Fatalf("second socket: %v", err)
	}
	_, body := srv.Do(t, "GET", "/metrics", "")
	if !regexp.MustCompile(`bobr_realtime_sockets\{[^}]*project="demo"[^}]*\} 1\b`).Match(body) ||
		!regexp.MustCompile(`bobr_realtime_refused_total\{[^}]*project="demo"[^}]*\} 1\b`).Match(body) {
		t.Fatalf("metrics:\n%s", body)
	}
	in := realtimeFrames(first)
	_ = first.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	realtimeNext(t, in) // the close reply: the slot is free once the handler returns
	for i := 0; ; i++ {
		c, _, err := realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
		if err == nil {
			c.Close()
			break
		}
		if i == 100 {
			t.Fatalf("the slot did not come back: %v", err)
		}
		realtimeWait()
	}
}

func TestCloseRealtime(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	in := realtimeFrames(conn)
	srv.API.CloseRealtime()
	f := realtimeNext(t, in)
	if code, reason := wsproto.CloseCode(f.Payload); f.Opcode != wsproto.OpClose || code != wsproto.CloseGoingAway || reason != "bobr: the server is stopping" {
		t.Fatalf("close = %d %q", code, reason)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseGoingAway, "", true)) // the reply: the socket ends now, not after CloseWait
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 2)
	if last := rows[len(rows)-1]; last.Status != "error" || last.ErrorKind != core.ErrCanceled {
		t.Fatalf("row = %+v", last)
	}
	// A socket that comes once the stop has begun is refused before any dial: no CloseRealtime would close it.
	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusServiceUnavailable || he.Header.Get("Retry-After") != "1" ||
		he.Header.Get(core.HeaderError) != string(core.ErrLimited) || !strings.Contains(string(he.Body), "bobr is stopping") {
		t.Fatalf("a socket after the stop: %v", err)
	}
	for i := 0; ; i++ { // the gauge drops when the closed socket's handler returns, a moment after its row
		_, body := srv.Do(t, "GET", "/metrics", "")
		if regexp.MustCompile(`bobr_realtime_refused_total`).Match(body) { // it counts only the cap's refusals
			t.Fatalf("metrics:\n%s", body)
		}
		if regexp.MustCompile(`bobr_realtime_sockets\{[^}]*project="demo"[^}]*\} 0\b`).Match(body) {
			break
		}
		if i == 100 {
			t.Fatalf("metrics:\n%s", body)
		}
		realtimeWait()
	}
}

// realtimeWait pauses 20 ms between tries while a closed socket's handler returns.
func realtimeWait() { time.Sleep(20 * time.Millisecond) }
