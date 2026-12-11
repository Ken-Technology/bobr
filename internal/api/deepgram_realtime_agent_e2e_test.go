// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

func TestDeepgramRealtimeAgent(t *testing.T) {
	srv, fake := dgSetup(t)
	for _, args := range [][]string{
		// The agent's vendor has no static query: fake-dg's mip_opt_out=true would be refused on an agent socket.
		{"vendor", "add", "fake-dga", "--adapter", "deepgram", "--base-url", fake.URL},
		{"vendor", "key", "set", "fake-dga", "--value", "k-dg"},
		{"model", "add", "agent-live", "--type", "realtime", "--tier", "fake-dga=voice-agent"},
		{"price", "set", "agent-live", "--per-unit", "0.001", "--unit-kind", "second"},
		{"op", "add", "call.agent", "--group", "support", "--type", "realtime", "--model", "agent-live"},
		{"model", "add", "agent-static", "--type", "realtime", "--tier", "fake-dg=voice-agent"},
		{"op", "add", "call.agent-static", "--group", "support", "--type", "realtime", "--model", "agent-static"},
	} {
		srv.MustCLI(t, args...)
	}

	conn, resp := realtimeDial(t, srv, "/v1/realtime/agent", core.HeaderOperation, "call.agent")
	in := realtimeFrames(conn)
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"Welcome"`) {
		t.Fatalf("welcome: %s", f.Payload)
	}
	settings := `{"type":"Settings","mip_opt_out":true}`
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(settings), true))
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"SettingsApplied"`) {
		t.Fatalf("applied: %s", f.Payload)
	}
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 640), true))
	if f := realtimeNext(t, in); f.Opcode != wsproto.OpBinary || len(f.Payload) != 640 {
		t.Fatalf("agent audio: %+v", f)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
	if r := rows[0]; r.Status != "ok" || r.Usage.UnitKind != core.UnitSecond || !r.Usage.UnitsCounted ||
		r.Usage.Facts[core.FactRealtime] != "agent" || r.Usage.Units <= 0 || r.Usage.Units > 30 ||
		math.Abs(r.CostUSD-r.Usage.Units*0.001) > 1e-9 {
		t.Fatalf("row = %+v", r)
	}
	// With no claim, the vendor gets the caller's Settings as it was sent, on a URL with no query.
	sock, _ := dgSocketRequest(fake, "GET /v1/agent/converse")
	if sock.Query != "" || sock.Header.Get("Authorization") != "Token k-dg" || len(sock.Messages) != 2 ||
		string(sock.Messages[0].Data) != settings {
		t.Fatalf("vendor got %q %v with %d messages", sock.Query, sock.Header, len(sock.Messages))
	}

	// A vendor with a static query is refused before any dial.
	_, _, err := realtimeTry(t, srv, "/v1/realtime/agent", core.HeaderOperation, "call.agent-static")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusBadRequest || !strings.Contains(string(he.Body), "static query") {
		t.Fatalf("static query: %v", err)
	}
	if _, n := dgSocketRequest(fake, "GET /v1/agent/converse"); n != 1 {
		t.Fatalf("the vendor saw %d agent sockets, want 1", n)
	}
}
