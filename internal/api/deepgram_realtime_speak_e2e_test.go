// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

func TestDeepgramRealtimeSpeak(t *testing.T) {
	srv, fake := dgSetup(t)
	for _, args := range [][]string{
		{"model", "add", "aura-live", "--type", "realtime", "--tier", "fake-dg=aura-2-thalia-en"},
		{"price", "set", "aura-live", "--per-unit", "0.00003", "--unit-kind", "character"},
		{"op", "add", "call.say", "--group", "support", "--type", "realtime", "--model", "aura-live"},
		{"model", "add", "flux-live", "--type", "realtime", "--tier", "fake-dg=flux-drew-en"},
		{"price", "set", "flux-live", "--per-unit", "0.000045", "--unit-kind", "character"},
		{"op", "add", "call.say-flux", "--group", "support", "--type", "realtime", "--model", "flux-live"},
	} {
		srv.MustCLI(t, args...)
	}
	for _, c := range []struct {
		op, pattern, model string
		counted            bool
		cost               float64
	}{
		{"call.say", "GET /v1/speak", "aura-2-thalia-en", true, 0.00033},    // v1 reports no count: bobr counts 11 characters
		{"call.say-flux", "GET /v2/speak", "flux-drew-en", false, 0.000495}, // v2's SessionMetadata says 11
	} {
		t.Run(c.op, func(t *testing.T) {
			conn, resp := realtimeDial(t, srv, "/v1/realtime/speak?encoding=linear16&sample_rate=24000", core.HeaderOperation, c.op)
			in := realtimeFrames(conn)
			_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Speak","text":"hello there"}`), true))
			_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Flush"}`), true))
			_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Close"}`), true))
			audio := 0
			for {
				f := realtimeNext(t, in)
				if f.Opcode == wsproto.OpBinary {
					audio += len(f.Payload)
				}
				if f.Opcode == wsproto.OpClose {
					break
				}
			}
			_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
			if audio != 22 {
				t.Fatalf("audio bytes %d, want 22", audio)
			}
			rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
			r := rows[0]
			if r.Status != "ok" || r.Usage.Units != 11 || r.Usage.UnitKind != core.UnitCharacter || r.Usage.UnitsCounted != c.counted ||
				r.CostUSD != c.cost || r.Usage.Facts[core.FactRealtime] != "speak" || !strings.HasPrefix(r.Vendor, "fake-dg") {
				t.Fatalf("row = %+v", r)
			}
			sock, n := dgSocketRequest(fake, c.pattern)
			got, _ := url.ParseQuery(sock.Query)
			if n != 1 || got.Get("model") != c.model || got.Get("mip_opt_out") != "true" || got.Get("sample_rate") != "24000" ||
				sock.Header.Get("Authorization") != "Token k-dg" || len(sock.Messages) != 3 {
				t.Fatalf("vendor got %d upgrades, the last %s %v with %d messages", n, sock.Query, sock.Header, len(sock.Messages))
			}
		})
	}
}

// A Speak message with a field the vendor ignores, of a JSON type the meter's vendor fields do not take: the
// vendor speaks its 11 characters, and the row bills them.
func TestDeepgramRealtimeSpeakExtraField(t *testing.T) {
	srv, _ := dgSetup(t)
	for _, args := range [][]string{
		{"model", "add", "aura-live", "--type", "realtime", "--tier", "fake-dg=aura-2-thalia-en"},
		{"price", "set", "aura-live", "--per-unit", "0.00003", "--unit-kind", "character"},
		{"op", "add", "call.say", "--group", "support", "--type", "realtime", "--model", "aura-live"},
	} {
		srv.MustCLI(t, args...)
	}
	conn, resp := realtimeDial(t, srv, "/v1/realtime/speak?encoding=linear16", core.HeaderOperation, "call.say")
	in := realtimeFrames(conn)
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Speak","text":"hello there","billable_character_count":"x"}`), true))
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Flush"}`), true))
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Close"}`), true))
	audio := 0
	for {
		f := realtimeNext(t, in)
		if f.Opcode == wsproto.OpBinary {
			audio += len(f.Payload)
		}
		if f.Opcode == wsproto.OpClose {
			break
		}
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	if audio != 22 {
		t.Fatalf("audio bytes %d, want 22", audio)
	}
	r := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)[0]
	if r.Status != "ok" || r.Usage.Units != 11 || !r.Usage.UnitsCounted || r.CostUSD != 0.00033 {
		t.Fatalf("row = %+v", r)
	}
}

// A Speak message sent as a binary frame: the speak meter reads only text, so bobr refuses it with 1008 before the
// vendor gets any of it, and the row is bad_request. The text Speak before it still reaches the vendor and bills.
func TestDeepgramRealtimeSpeakBinaryRefused(t *testing.T) {
	srv, fake := dgSetup(t)
	for _, args := range [][]string{
		{"model", "add", "aura-live", "--type", "realtime", "--tier", "fake-dg=aura-2-thalia-en"},
		{"price", "set", "aura-live", "--per-unit", "0.00003", "--unit-kind", "character"},
		{"op", "add", "call.say", "--group", "support", "--type", "realtime", "--model", "aura-live"},
	} {
		srv.MustCLI(t, args...)
	}
	conn, resp := realtimeDial(t, srv, "/v1/realtime/speak?encoding=linear16", core.HeaderOperation, "call.say")
	in := realtimeFrames(conn)
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Speak","text":"hi"}`), true))
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, []byte(`{"type":"Speak","text":"hello there"}`), true))
	code := 0
	for code == 0 {
		if f := realtimeNext(t, in); f.Opcode == wsproto.OpClose {
			code, _ = wsproto.CloseCode(f.Payload)
		}
	}
	r := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)[0]
	if code != wsproto.ClosePolicy || r.Status != "error" || r.ErrorKind != core.ErrBadRequest || r.Usage.Units != 2 || !r.Usage.UnitsCounted {
		t.Fatalf("close %d, row %+v", code, r)
	}
	sock, _ := dgSocketRequest(fake, "GET /v1/speak")
	if len(sock.Messages) != 1 || string(sock.Messages[0].Data) != `{"type":"Speak","text":"hi"}` {
		t.Fatalf("the vendor got %d messages", len(sock.Messages))
	}
}
