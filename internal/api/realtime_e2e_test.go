// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// relayStub relays sockets to its vendor's base URL as ws://, on path /<kind>, with the caller's query as it
// came, and meters one second for each 100 bytes the caller sent.
type relayStub struct{ base.Base }

func (relayStub) Name() string { return "relaystub" }

func (relayStub) Relay(t core.Target, req core.RelayRequest) (*core.RelayPlan, error) {
	u := "ws" + strings.TrimPrefix(t.BaseURL, "http") + "/" + string(req.Kind)
	if enc := req.Query.Encode(); enc != "" {
		u += "?" + enc
	}
	return &core.RelayPlan{
		URL:         u,
		Header:      http.Header{"Authorization": {"Token " + t.APIKey}},
		PassHeaders: []string{"X-Vendor-Request"},
		Refused: func(status int, _ http.Header, _ []byte) *core.VendorError {
			kind := core.ErrServer
			if status == http.StatusTooManyRequests {
				kind = core.ErrRateLimit
			}
			return &core.VendorError{Kind: kind, HTTPStatus: status, Message: "refused"}
		},
		Meter: &byteMeter{kind: req.Kind},
	}, nil
}

type byteMeter struct {
	kind  core.RealtimeKind
	bytes int64
}

func (m *byteMeter) Message(fromCaller, _ bool, _ []byte, size int64) {
	if fromCaller {
		m.bytes += size
	}
}

func (m *byteMeter) Usage(time.Duration) core.Usage {
	return core.Usage{Units: float64(m.bytes) / 100, UnitKind: core.UnitSecond, UnitsCounted: true,
		Facts: map[string]string{core.FactRealtime: string(m.kind)}}
}

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "relaystub", Types: []core.OperationType{core.TypeRealtime}})
}

// rtVendor is a vendor's socket server. With status set it refuses every upgrade with it. Otherwise it answers
// each binary message with {"got":<bytes>}, a text "boom" with a 1011 close, and a close with the same code. With
// delay set, it waits that long before it answers an upgrade.
type rtVendor struct {
	*httptest.Server
	status int
	delay  time.Duration
	mu     sync.Mutex
	got    []string // each handshake: "path?query authorization"
}

func startRTVendor(t *testing.T, status int) *rtVendor {
	t.Helper()
	v := &rtVendor{status: status}
	v.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		v.got = append(v.got, r.URL.Path+"?"+r.URL.RawQuery+" "+r.Header.Get("Authorization"))
		status, delay := v.status, v.delay
		v.mu.Unlock()
		time.Sleep(delay)
		if status != 0 {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "busy", status)
			return
		}
		c, err := wsproto.Accept(w, r, http.Header{"X-Vendor-Request": {"req-1"}})
		if err != nil {
			return
		}
		defer c.Close()
		for {
			f, err := c.ReadFrame(1 << 20)
			if err != nil {
				return
			}
			switch {
			case f.Opcode == wsproto.OpClose:
				code, _ := wsproto.CloseCode(f.Payload)
				_ = c.WriteRaw(wsproto.CloseFrame(code, "", false))
				return
			case f.Opcode == wsproto.OpBinary:
				_ = c.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(fmt.Sprintf(`{"got":%d}`, len(f.Payload))), false))
			case f.Opcode == wsproto.OpText && string(f.Payload) == "boom":
				_ = c.WriteRaw(wsproto.CloseFrame(wsproto.CloseInternal, "vendor broke", false))
				_, _ = c.ReadFrame(125) // the close reply
				return
			}
		}
	}))
	t.Cleanup(v.Close)
	return v
}

// refuse makes v refuse every upgrade from now on with status.
func (v *rtVendor) refuse(status int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.status = status
}

// slow makes v wait d before it answers each upgrade from now on.
func (v *rtVendor) slow(d time.Duration) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.delay = d
}

func (v *rtVendor) handshakes() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.got...)
}

// rtSetup starts bobr with the relay stub and three vendors: rt-busy refuses every upgrade with 429, rt-a and
// rt-c serve sockets. Model live-m routes rt-busy, then rt-a, then rt-c, one tier each, at 0.001 USD a second;
// operation call.live (type realtime) uses it. The tweaks change the parts after the relay stub is added.
func rtSetup(t *testing.T, tweaks ...func(*api.Parts)) (srv *servertest.Server, busy, a, c *rtVendor) {
	t.Helper()
	busy, a, c = startRTVendor(t, http.StatusTooManyRequests), startRTVendor(t, 0), startRTVendor(t, 0)
	srv = servertest.Start(t, append([]func(*api.Parts){func(p *api.Parts) { p.Adapters["relaystub"] = relayStub{} }}, tweaks...)...)
	for _, args := range [][]string{
		{"vendor", "add", "rt-busy", "--adapter", "relaystub", "--base-url", busy.URL},
		{"vendor", "key", "set", "rt-busy", "--value", "k-busy"},
		{"vendor", "add", "rt-a", "--adapter", "relaystub", "--base-url", a.URL},
		{"vendor", "key", "set", "rt-a", "--value", "k-a"},
		{"vendor", "add", "rt-c", "--adapter", "relaystub", "--base-url", c.URL},
		{"vendor", "key", "set", "rt-c", "--value", "k-c"},
		{"model", "add", "live-m", "--type", "realtime", "--tier", "rt-busy=m1", "--tier", "rt-a=m1", "--tier", "rt-c=m1"},
		{"price", "set", "live-m", "--per-unit", "0.001", "--unit-kind", "second"},
		{"group", "add", "support"},
		{"op", "add", "call.live", "--group", "support", "--type", "realtime", "--model", "live-m"},
	} {
		srv.MustCLI(t, args...)
	}
	return srv, busy, a, c
}

// realtimeDial opens a socket on bobr's path with the admin key and the header pairs; it fails the test unless
// bobr answers 101.
func realtimeDial(t *testing.T, srv *servertest.Server, path string, header ...string) (*wsproto.Conn, *http.Response) {
	t.Helper()
	c, resp, err := realtimeTry(t, srv, path, header...)
	if err != nil {
		var he *wsproto.HandshakeError
		if errors.As(err, &he) {
			t.Fatalf("upgrade refused: %d %s", he.Status, he.Body)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, resp
}

// realtimeTry is realtimeDial that returns the dial's error.
func realtimeTry(t *testing.T, srv *servertest.Server, path string, header ...string) (*wsproto.Conn, *http.Response, error) {
	t.Helper()
	srv.Settle(t)
	h := http.Header{"Authorization": {"Bearer " + srv.AdminKey}}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return wsproto.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+path, h, nil, nil)
}

// realtimeFrames reads c's frames in the background until it ends.
func realtimeFrames(c *wsproto.Conn) <-chan wsproto.Frame {
	ch := make(chan wsproto.Frame, 64)
	go func() {
		defer close(ch)
		for {
			f, err := c.ReadFrame(4 << 20)
			if err != nil {
				return
			}
			ch <- f
		}
	}()
	return ch
}

func realtimeNext(t *testing.T, ch <-chan wsproto.Frame) wsproto.Frame {
	t.Helper()
	select {
	case f, ok := <-ch:
		if !ok {
			t.Fatal("the socket ended")
		}
		return f
	case <-time.After(10 * time.Second):
		t.Fatal("no frame within 10 s")
	}
	return wsproto.Frame{}
}

// realtimeRows waits up to 10 s for the call's first n attempt rows: a socket's row is written as it closes.
func realtimeRows(t *testing.T, srv *servertest.Server, callID string, n int) []core.CallRow {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
		var out struct {
			Attempts []core.CallRow `json:"attempts"`
		}
		if resp.StatusCode == http.StatusOK && json.Unmarshal(body, &out) == nil && len(out.Attempts) >= n {
			return out.Attempts
		}
		if time.Now().After(deadline) {
			t.Fatalf("call %s: fewer than %d rows after 10 s: %d %s", callID, n, resp.StatusCode, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRealtimeRelaysAfterAFailedUpgrade(t *testing.T) {
	srv, busy, a, c := rtSetup(t)
	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen?encoding=linear16&model=live-m", core.HeaderOperation, "call.live")
	callID := resp.Header.Get(core.HeaderCallID)
	if callID == "" || resp.Header.Get(core.HeaderVendor) != "rt-a" || resp.Header.Get(core.HeaderModel) != "live-m" ||
		resp.Header.Get("X-Vendor-Request") != "req-1" {
		t.Fatalf("101 headers: %v", resp.Header)
	}
	in := realtimeFrames(conn)
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 500), true))
	if f := realtimeNext(t, in); string(f.Payload) != `{"got":500}` {
		t.Fatalf("vendor answer %q", f.Payload)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	if f := realtimeNext(t, in); f.Opcode != wsproto.OpClose {
		t.Fatalf("close reply: %+v", f)
	}
	rows := realtimeRows(t, srv, callID, 2)
	if rows[0].Vendor != "rt-busy" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrRateLimit {
		t.Fatalf("first row = %+v", rows[0])
	}
	r := rows[1]
	if len(rows) != 2 || r.Vendor != "rt-a" || r.Type != core.TypeRealtime || r.Status != "ok" || r.Usage.Units != 5 ||
		r.Usage.UnitKind != core.UnitSecond || r.CostUSD != 0.005 || r.Usage.Facts[core.FactRealtime] != "listen" {
		t.Fatalf("rows = %+v", rows)
	}
	// The vendor got the key bobr holds and the query without model; rt-c was never dialed.
	if got := a.handshakes(); len(got) != 1 || got[0] != "/listen?encoding=linear16 Token k-a" {
		t.Fatalf("rt-a handshakes = %q", got)
	}
	if len(busy.handshakes()) != 1 || len(c.handshakes()) != 0 {
		t.Fatalf("busy %q, c %q", busy.handshakes(), c.handshakes())
	}
}

func TestRealtimeNeverFailsOverAfterTheUpgrade(t *testing.T) {
	srv, _, _, c := rtSetup(t)
	conn, resp := realtimeDial(t, srv, "/v1/realtime/speak", core.HeaderOperation, "call.live")
	in := realtimeFrames(conn)
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte("boom"), true))
	f := realtimeNext(t, in)
	if code, reason := wsproto.CloseCode(f.Payload); f.Opcode != wsproto.OpClose || code != wsproto.CloseInternal || reason != "vendor broke" {
		t.Fatalf("close = %d %q", code, reason)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseInternal, "", true))
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 2)
	last := rows[len(rows)-1]
	if len(rows) != 2 || last.Vendor != "rt-a" || last.Status != "error" || last.ErrorKind != core.ErrServer {
		t.Fatalf("rows = %+v", rows)
	}
	if n := len(c.handshakes()); n != 0 {
		t.Fatalf("rt-c got %d handshakes after the socket opened", n)
	}
}

func TestRealtimeLife(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	conn, resp := realtimeDial(t, srv, "/v1/realtime/agent", core.HeaderOperation, "call.live", core.HeaderDeadline, "300")
	f := realtimeNext(t, realtimeFrames(conn))
	if code, _ := wsproto.CloseCode(f.Payload); f.Opcode != wsproto.OpClose || code != wsproto.CloseGoingAway {
		t.Fatalf("close = %+v", f)
	}
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 2)
	if last := rows[len(rows)-1]; last.Status != "error" || last.ErrorKind != core.ErrTimeout || last.LatencyMS < 250 {
		t.Fatalf("row = %+v", last)
	}
}

// TestRealtimeLifeCountsTheDial: X-Bobr-Deadline-Ms runs from when bobr takes the request, so the dial counts
// against it and bounds it. With a vendor that takes 600 ms to answer its upgrade, a 400 ms life ends the dial: 504
// vendor_error, kind timeout, no socket, and the route's next vendor is never dialed. A 1000 ms life opens the
// socket and closes it about 400 ms after its 101, not 1000 ms after, and the row's latency counts the dial too.
func TestRealtimeLifeCountsTheDial(t *testing.T) {
	srv, _, a, c := rtSetup(t)
	srv.MustCLI(t, "model", "add", "slow-m", "--type", "realtime", "--tier", "rt-a=m1", "--tier", "rt-c=m1")
	srv.MustCLI(t, "price", "set", "slow-m", "--per-unit", "0.001", "--unit-kind", "second")
	srv.MustCLI(t, "op", "add", "call.slow", "--group", "support", "--type", "realtime", "--model", "slow-m")
	a.slow(600 * time.Millisecond)

	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.slow", core.HeaderDeadline, "400")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusGatewayTimeout || he.Header.Get(core.HeaderError) != "vendor_error" ||
		he.Header.Get(core.HeaderErrorKind) != string(core.ErrTimeout) || !strings.Contains(string(he.Body), "did not open in time") {
		t.Fatalf("a 400 ms life and a 600 ms upgrade: %v", err)
	}
	rows := realtimeRows(t, srv, he.Header.Get(core.HeaderCallID), 1)
	if r := rows[0]; len(rows) != 1 || r.Vendor != "rt-a" || r.Status != "error" || r.ErrorKind != core.ErrTimeout {
		t.Fatalf("a dial the life cut: rows %+v", rows)
	}
	if n := len(c.handshakes()); n != 0 {
		t.Fatalf("rt-c got %d handshakes after the life ran out", n)
	}

	start := time.Now()
	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.slow", core.HeaderDeadline, "1000")
	opened := time.Now()
	f := realtimeNext(t, realtimeFrames(conn))
	closed := time.Now()
	if code, reason := wsproto.CloseCode(f.Payload); f.Opcode != wsproto.OpClose || code != wsproto.CloseGoingAway ||
		reason != "bobr: the socket's time is up" {
		t.Fatalf("close = %d %q", code, reason)
	}
	if d := opened.Sub(start); d < 600*time.Millisecond {
		t.Fatalf("the 101 came %v after the request, before the vendor's 600 ms upgrade", d)
	}
	// The socket had what the dial left of the 1000 ms, about 400 ms, not 1000 ms from its 101.
	if d := closed.Sub(opened); d >= 900*time.Millisecond {
		t.Fatalf("the socket closed %v after its 101: its life started at the 101, not at the request", d)
	}
	rows = realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
	if r := rows[len(rows)-1]; r.Status != "error" || r.ErrorKind != core.ErrTimeout || r.LatencyMS < 900 {
		t.Fatalf("row = %+v, want a timeout whose latency counts the dial and the socket, about 1000 ms", r)
	}
}

func TestRealtimeRefusals(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	resp, body := srv.Do(t, "GET", "/v1/realtime/listen", "", core.HeaderOperation, "call.live")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "upgrade") || resp.Header.Get(core.HeaderError) != "invalid" {
		t.Fatalf("plain GET: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if resp, body := srv.Do(t, "GET", "/v1/realtime/shout", "", core.HeaderOperation, "call.live"); resp.StatusCode != http.StatusNotFound ||
		resp.Header.Get(core.HeaderError) != "not_found" {
		t.Fatalf("unknown kind: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if resp, body := srv.Do(t, "GET", "/v1/realtime/listen", "", "Authorization", ""); resp.StatusCode != http.StatusUnauthorized ||
		resp.Header.Get(core.HeaderError) != "unauthorized" {
		t.Fatalf("no key: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live", core.HeaderDeadline, "14400001")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusBadRequest || !strings.Contains(string(he.Body), "14400000") ||
		he.Header.Get(core.HeaderError) != "invalid" || he.Header.Get(core.HeaderCallID) == "" {
		t.Fatalf("deadline over 4 hours: %v", err)
	}
}

// TestRealtimeErrorHeaderFromTheVendor: when every vendor refuses the upgrade, the answer names the code and the
// kind in headers, which a websocket client reads when it cannot read the body.
func TestRealtimeErrorHeaderFromTheVendor(t *testing.T) {
	srv, _, a, c := rtSetup(t)
	a.refuse(http.StatusTooManyRequests)
	c.refuse(http.StatusTooManyRequests)
	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Header.Get(core.HeaderError) != "vendor_error" || he.Header.Get(core.HeaderErrorKind) != string(core.ErrRateLimit) {
		t.Fatalf("every vendor refused: %v", err)
	}
}
