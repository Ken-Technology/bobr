// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// dgSetup (deepgram_e2e_test.go) starts bobr and a fake vendor that demands key k-dg, with vendor fake-dg
// (adapter deepgram, static query mip_opt_out=true) and group support.

// dgSocketRequest is the fake vendor's last logged request on pattern.
func dgSocketRequest(fake *fakevendor.Vendor, pattern string) (sock fakevendor.Request, n int) {
	for _, q := range fake.Requests() {
		if q.Pattern == pattern {
			sock, n = q, n+1
		}
	}
	return sock, n
}

func TestDeepgramRealtimeListen(t *testing.T) {
	srv, fake := dgSetup(t)
	srv.MustCLI(t, "model", "add", "nova-live", "--type", "realtime", "--tier", "fake-dg=nova-3")
	srv.MustCLI(t, "price", "set", "nova-live", "--per-unit", "0.0001", "--unit-kind", "second")
	srv.MustCLI(t, "op", "add", "call.listen", "--group", "support", "--type", "realtime", "--model", "nova-live")

	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen?encoding=linear16&sample_rate=16000&interim_results=true&model=other",
		core.HeaderOperation, "call.listen")
	if resp.Header.Get("dg-request-id") != "fake-dg-socket" || resp.Header.Get(core.HeaderVendor) != "fake-dg" {
		t.Fatalf("101 headers %v", resp.Header)
	}
	in := realtimeFrames(conn)
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 32000), true)) // 1 second
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"Results"`) {
		t.Fatalf("results: %s", f.Payload)
	}
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"CloseStream"}`), true))
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"Metadata"`) {
		t.Fatalf("metadata: %s", f.Payload)
	}
	if f := realtimeNext(t, in); f.Opcode != wsproto.OpClose {
		t.Fatalf("close: %+v", f)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))

	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
	r := rows[0]
	if len(rows) != 1 || r.Status != "ok" || r.Type != core.TypeRealtime || r.Usage.Units != 1 || r.Usage.UnitsCounted ||
		r.CostUSD != 0.0001 || r.Usage.Facts[core.FactRealtime] != "listen" {
		t.Fatalf("rows = %+v", rows)
	}
	sock, _ := dgSocketRequest(fake, "GET /v1/listen")
	got, _ := url.ParseQuery(sock.Query)
	if got.Get("model") != "nova-3" || got.Get("mip_opt_out") != "true" || got.Get("interim_results") != "true" ||
		sock.Header.Get("Authorization") != "Token k-dg" || len(sock.Messages) != 2 {
		t.Fatalf("vendor got %s %v with %d messages", sock.Query, sock.Header, len(sock.Messages))
	}
}

// TestDeepgramRealtimeFluxAfterARefusedUpgrade: a 429 on the upgrade is rate_limit, so the route moves on to the
// next vendor; Flux sends no Metadata, so the row counts the seconds from the audio bobr relayed.
func TestDeepgramRealtimeFluxAfterARefusedUpgrade(t *testing.T) {
	srv, fake := dgSetup(t)
	srv.MustCLI(t, "vendor", "add", "fake-dg-b", "--adapter", "deepgram", "--base-url", fake.URL)
	srv.MustCLI(t, "vendor", "key", "set", "fake-dg-b", "--value", "k-dg")
	srv.MustCLI(t, "model", "add", "flux-live", "--type", "realtime", "--tier", "fake-dg=flux-general-en", "--tier", "fake-dg-b=flux-general-en")
	srv.MustCLI(t, "price", "set", "flux-live", "--per-unit", "0.0001", "--unit-kind", "second")
	srv.MustCLI(t, "op", "add", "call.turns", "--group", "support", "--type", "realtime", "--model", "flux-live")
	fake.Script(fakevendor.Reply{Status: http.StatusTooManyRequests, Path: "/v2/listen"})

	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen?encoding=linear16&sample_rate=16000&eot_threshold=0.8",
		core.HeaderOperation, "call.turns")
	if resp.Header.Get(core.HeaderVendor) != "fake-dg-b" || resp.Header.Get("dg-request-id") != "fake-dg-socket" {
		t.Fatalf("101 headers %v", resp.Header)
	}
	in := realtimeFrames(conn)
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"Connected"`) {
		t.Fatalf("connected: %s", f.Payload)
	}
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 64000), true)) // 2 seconds
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"TurnInfo"`) {
		t.Fatalf("turn info: %s", f.Payload)
	}
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"CloseStream"}`), true))
	if f := realtimeNext(t, in); f.Opcode != wsproto.OpClose {
		t.Fatalf("close: %+v", f)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))

	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 2)
	if rows[0].Vendor != "fake-dg" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrRateLimit {
		t.Fatalf("first row = %+v", rows[0])
	}
	r := rows[1]
	if len(rows) != 2 || r.Vendor != "fake-dg-b" || r.Status != "ok" || r.Usage.Units != 2 || !r.Usage.UnitsCounted ||
		r.CostUSD != 0.0002 {
		t.Fatalf("rows = %+v", rows)
	}
	sock, n := dgSocketRequest(fake, "GET /v2/listen")
	got, _ := url.ParseQuery(sock.Query)
	if n != 2 || got.Get("model") != "flux-general-en" || got.Get("eot_threshold") != "0.8" || got.Has("mip_opt_out") ||
		len(sock.Messages) != 2 {
		t.Fatalf("vendor got %d upgrades, the last %s with %d messages", n, sock.Query, len(sock.Messages))
	}
}

func TestDeepgramRealtimeListenRefusesCallback(t *testing.T) {
	srv, fake := dgSetup(t)
	srv.MustCLI(t, "model", "add", "nova-live", "--type", "realtime", "--tier", "fake-dg=nova-3")
	srv.MustCLI(t, "op", "add", "call.listen", "--group", "support", "--type", "realtime", "--model", "nova-live")
	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen?callback=https://example.com/x", core.HeaderOperation, "call.listen")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusBadRequest || !strings.Contains(string(he.Body), "callback") {
		t.Fatalf("err = %v", err)
	}
	if _, n := dgSocketRequest(fake, "GET /v1/listen"); n != 0 {
		t.Fatal("bobr dialed the vendor with a refused query")
	}
}

// TestDeepgramRealtimeListenMeteredForms: a parameter the meter reads, sent in another form Deepgram may read the
// same way (multichannel=True, as Python's urlencode writes it), is refused before the dial: Deepgram would bill
// both channels while the meter counted one.
func TestDeepgramRealtimeListenMeteredForms(t *testing.T) {
	srv, fake := dgSetup(t)
	srv.MustCLI(t, "model", "add", "nova-live", "--type", "realtime", "--tier", "fake-dg=nova-3")
	srv.MustCLI(t, "op", "add", "call.listen", "--group", "support", "--type", "realtime", "--model", "nova-live")
	for _, query := range []string{"multichannel=True&channels=2", "encoding=LINEAR16&sample_rate=16000"} {
		_, _, err := realtimeTry(t, srv, "/v1/realtime/listen?"+query, core.HeaderOperation, "call.listen")
		var he *wsproto.HandshakeError
		if !errors.As(err, &he) || he.Status != http.StatusBadRequest || he.Header.Get(core.HeaderErrorKind) != string(core.ErrBadRequest) ||
			!strings.Contains(string(he.Body), "the form bobr meters") {
			t.Fatalf("%s: err = %v", query, err)
		}
		rows := realtimeRows(t, srv, he.Header.Get(core.HeaderCallID), 1)
		if r := rows[0]; len(rows) != 1 || r.Status != "refused" || r.ErrorKind != core.ErrBadRequest {
			t.Fatalf("%s: rows %+v", query, rows)
		}
	}
	if _, n := dgSocketRequest(fake, "GET /v1/listen"); n != 0 {
		t.Fatal("bobr dialed the vendor with a refused query")
	}
}

// TestDeepgramRealtimeListenDiarize: a live socket with diarize=true records the fact diarize, as a prerecorded
// transcription does, so a price's diarize=true rule bills it.
func TestDeepgramRealtimeListenDiarize(t *testing.T) {
	srv, _ := dgSetup(t)
	srv.MustCLI(t, "model", "add", "nova-live", "--type", "realtime", "--tier", "fake-dg=nova-3")
	srv.MustCLI(t, "price", "set", "nova-live", "--per-unit", "0.0001", "--unit-kind", "second", "--rule", "diarize=true:0.0003")
	srv.MustCLI(t, "op", "add", "call.listen", "--group", "support", "--type", "realtime", "--model", "nova-live")

	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen?encoding=linear16&sample_rate=16000&diarize=true", core.HeaderOperation, "call.listen")
	in := realtimeFrames(conn)
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 32000), true)) // 1 second
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"Results"`) {
		t.Fatalf("results: %s", f.Payload)
	}
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"CloseStream"}`), true))
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"Metadata"`) {
		t.Fatalf("metadata: %s", f.Payload)
	}
	if f := realtimeNext(t, in); f.Opcode != wsproto.OpClose {
		t.Fatalf("close: %+v", f)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
	if r := rows[0]; len(rows) != 1 || r.Status != "ok" || r.Usage.Units != 1 || r.Usage.Facts[core.FactDiarize] != "true" ||
		r.CostUSD != 0.0003 {
		t.Fatalf("rows = %+v", rows)
	}
}
