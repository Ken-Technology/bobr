// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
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

// A socket open when the drain begins keeps relaying, and the drain ends when the socket does, with an ok row. A
// socket asked for meanwhile is refused before any dial: the drain would neither wait for it nor close it.
func TestDrainRealtimeLetsASocketFinish(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	in := realtimeFrames(conn)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		srv.API.DrainRealtime(context.Background()) // no deadline: only the socket's end ends it
	}()
	var he *wsproto.HandshakeError
	for i := 0; ; i++ { // the drain begins on its own goroutine
		_, _, err := realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
		if errors.As(err, &he) && he.Status == http.StatusServiceUnavailable {
			break
		}
		if err == nil || i == 100 {
			t.Fatalf("a socket during the drain: %v", err)
		}
		realtimeWait()
	}
	if he.Header.Get("Retry-After") != "1" || he.Header.Get(core.HeaderError) != string(core.ErrLimited) ||
		!strings.Contains(string(he.Body), "bobr is stopping") {
		t.Fatalf("a socket during the drain: %d %v %s", he.Status, he.Header, he.Body)
	}
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 300), true))
	if f := realtimeNext(t, in); string(f.Payload) != `{"got":300}` {
		t.Fatalf("vendor answer during the drain %q", f.Payload)
	}
	select {
	case <-drained:
		t.Fatal("the drain ended while a socket was open")
	default:
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	if f := realtimeNext(t, in); f.Opcode != wsproto.OpClose {
		t.Fatalf("close reply: %+v", f)
	}
	select {
	case <-drained:
	case <-time.After(10 * time.Second):
		t.Fatal("the drain did not end with the last socket")
	}
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 2)
	if last := rows[len(rows)-1]; last.Status != "ok" || last.Usage.Units != 3 {
		t.Fatalf("row = %+v", last)
	}
	_, body := srv.Do(t, "GET", "/metrics", "")
	if regexp.MustCompile(`bobr_realtime_refused_total`).Match(body) { // it counts only the cap's refusals
		t.Fatalf("metrics:\n%s", body)
	}
}

// A socket that outlasts the drain is closed with 1001 and the stop's reason, and its row says canceled.
func TestDrainRealtimeClosesASocketThatOutlastsIt(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	in := realtimeFrames(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	srv.API.DrainRealtime(ctx)
	if waited := time.Since(start); waited < 200*time.Millisecond {
		t.Fatalf("the drain returned after %v, before its window ended", waited)
	}
	f := realtimeNext(t, in)
	if code, reason := wsproto.CloseCode(f.Payload); f.Opcode != wsproto.OpClose || code != wsproto.CloseGoingAway || reason != "bobr: the server is stopping" {
		t.Fatalf("close = %d %q", code, reason)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseGoingAway, "", true)) // the reply: the socket ends now, not after CloseWait
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 2)
	if last := rows[len(rows)-1]; last.Status != "error" || last.ErrorKind != core.ErrCanceled {
		t.Fatalf("row = %+v", last)
	}
	for i := 0; ; i++ { // the gauge drops when the closed socket's handler returns, a moment after its row
		_, body := srv.Do(t, "GET", "/metrics", "")
		if regexp.MustCompile(`bobr_realtime_sockets\{[^}]*project="demo"[^}]*\} 0\b`).Match(body) {
			break
		}
		if i == 100 {
			t.Fatalf("metrics:\n%s", body)
		}
		realtimeWait()
	}
}

// With no socket open, the drain returns at once.
func TestDrainRealtimeWithNoSocket(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.API.DrainRealtime(context.Background())
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the drain waited with no socket open")
	}
}

// realtimeWait pauses 20 ms between tries while a closed socket's handler returns.
func realtimeWait() { time.Sleep(20 * time.Millisecond) }
