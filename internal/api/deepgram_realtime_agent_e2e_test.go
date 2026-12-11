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
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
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

	// A vendor with a static query is refused before any dial: unavailable, as its config cannot serve the socket,
	// and its row is refused.
	_, _, err := realtimeTry(t, srv, "/v1/realtime/agent", core.HeaderOperation, "call.agent-static")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusBadGateway || he.Header.Get(core.HeaderErrorKind) != string(core.ErrUnavailable) ||
		!strings.Contains(string(he.Body), "static query") {
		t.Fatalf("static query: %v", err)
	}
	if r := realtimeRows(t, srv, he.Header.Get(core.HeaderCallID), 1)[0]; r.Status != "refused" || r.ErrorKind != core.ErrUnavailable {
		t.Fatalf("static query row = %+v", r)
	}
	if _, n := dgSocketRequest(fake, "GET /v1/agent/converse"); n != 1 {
		t.Fatalf("the vendor saw %d agent sockets, want 1", n)
	}
}

// agentSession opens an agent socket on op, sends msgs (text) after the Welcome, then one audio message, waits
// for its echo so the vendor has read them all, closes, and returns the socket's row.
func agentSession(t *testing.T, srv *servertest.Server, header []string, msgs ...string) core.CallRow {
	t.Helper()
	conn, resp := realtimeDial(t, srv, "/v1/realtime/agent", header...)
	in := realtimeFrames(conn)
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"Welcome"`) {
		t.Fatalf("welcome: %s", f.Payload)
	}
	for _, msg := range msgs {
		_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(msg), true))
	}
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"SettingsApplied"`) {
		t.Fatalf("applied: %s", f.Payload)
	}
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 64), true))
	if f := realtimeNext(t, in); f.Opcode != wsproto.OpBinary {
		t.Fatalf("agent audio: %+v", f)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	return realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)[0]
}

// agentRefusal opens an agent socket on op, sends frames (each one encoded, masked frame), reads until bobr's
// close, and returns its code and the socket's row.
func agentRefusal(t *testing.T, srv *servertest.Server, header []string, frames ...[]byte) (int, core.CallRow) {
	t.Helper()
	conn, resp := realtimeDial(t, srv, "/v1/realtime/agent", header...)
	in := realtimeFrames(conn)
	for _, f := range frames {
		_ = conn.WriteRaw(f)
	}
	for {
		if f := realtimeNext(t, in); f.Opcode == wsproto.OpClose {
			code, _ := wsproto.CloseCode(f.Payload)
			return code, realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)[0]
		}
	}
}

func agentText(s string) []byte { return wsproto.Encode(wsproto.OpText, []byte(s), true) }

// agentSetupClaim adds fake-dga with a request claim that sets mip_opt_out, and the operation call.agent on it.
func agentSetupClaim(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv, fake := dgSetup(t)
	for _, args := range [][]string{
		{"vendor", "add", "fake-dga", "--adapter", "deepgram", "--base-url", fake.URL},
		{"vendor", "key", "set", "fake-dga", "--value", "k-dg"},
		{"set", "vendor", "fake-dga", "--patch", `{"privacy":{"no_training":"request","request":{"body":{"mip_opt_out":true}}}}`,
			"--reason", "mip_opt_out on request"},
		{"model", "add", "agent-live", "--type", "realtime", "--tier", "fake-dga=voice-agent"},
		{"op", "add", "call.agent", "--group", "support", "--type", "realtime", "--model", "agent-live"},
	} {
		srv.MustCLI(t, args...)
	}
	return srv, fake
}

// Under a privacy claim, nothing the caller sends may route the conversation to an address the claim does not
// cover: Settings and every later message are checked before the vendor gets them. Without one, they pass.
func TestDeepgramRealtimeAgentClaimKeepsTheConversation(t *testing.T) {
	srv, fake := agentSetupClaim(t)
	claim := []string{core.HeaderOperation, "call.agent", core.HeaderPrivacy, "no-training"}
	settings := `{"type":"Settings","mip_opt_out":false,"agent":{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"}}}}`
	endpoint := `"endpoint":{"url":"https://elsewhere.example/v1"}`
	updateThink := `{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},` + endpoint + `}}`
	for _, c := range []struct {
		name      string
		msgs      []string
		vendorGot int // messages
	}{
		{"a think endpoint in Settings", []string{`{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","model":"x"},` + endpoint + `}}}`}, 0},
		{"a saved agent configuration", []string{`{"type":"Settings","agent":"a3d1b2c4-0000-4000-8000-000000000000"}`}, 0},
		{"a function endpoint in Settings", []string{`{"type":"Settings","agent":{"think":{"functions":[{"name":"f",` + endpoint + `}]}}}`}, 0},
		{"an UpdateThink endpoint", []string{settings, updateThink}, 1},
		{"an UpdateSpeak endpoint", []string{settings,
			`{"type":"UpdateSpeak","speak":{"provider":{"type":"eleven_labs","model_id":"eleven_turbo_v2_5"},` + endpoint + `}}`}, 1},
	} {
		var frames [][]byte
		for _, m := range c.msgs {
			frames = append(frames, agentText(m))
		}
		code, row := agentRefusal(t, srv, claim, frames...)
		sock, _ := dgSocketRequest(fake, "GET /v1/agent/converse")
		if code != wsproto.ClosePolicy || row.Status != "error" || row.ErrorKind != core.ErrPrivacy || len(sock.Messages) != c.vendorGot {
			t.Errorf("%s: close %d, row %s %s %q, the vendor got %d messages", c.name, code, row.Status, row.ErrorKind, row.ErrorMessage,
				len(sock.Messages))
		} else if c.vendorGot == 1 && !strings.Contains(string(sock.Messages[0].Data), `"mip_opt_out":true`) {
			t.Errorf("%s: the vendor got %s", c.name, sock.Messages[0].Data)
		}
	}
	// Without the claim, the caller's messages pass as sent.
	settingsOut := `{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},` + endpoint + `}}}`
	if r := agentSession(t, srv, []string{core.HeaderOperation, "call.agent"}, settingsOut, updateThink); r.Status != "ok" {
		t.Fatalf("without the claim: %+v", r)
	}
	if sock, _ := dgSocketRequest(fake, "GET /v1/agent/converse"); len(sock.Messages) != 3 || string(sock.Messages[0].Data) != settingsOut ||
		string(sock.Messages[1].Data) != updateThink {
		t.Fatalf("without the claim the vendor got %d messages", len(sock.Messages))
	}
}

// Under a claim, the first message carries it, so a binary first message is privacy_unmet: the claim could not
// reach the vendor, which gets nothing. The claim's fields do reach it in Settings, over the caller's own.
func TestDeepgramRealtimeAgentClaimEndToEnd(t *testing.T) {
	srv, fake := agentSetupClaim(t)
	claim := []string{core.HeaderOperation, "call.agent", core.HeaderPrivacy, "no-training"}
	if r := agentSession(t, srv, claim, `{"type":"Settings","mip_opt_out":false}`); r.Status != "ok" || r.Privacy != "no-training" {
		t.Fatalf("settings: %+v", r)
	}
	if sock, _ := dgSocketRequest(fake, "GET /v1/agent/converse"); len(sock.Messages) != 2 ||
		string(sock.Messages[0].Data) != `{"mip_opt_out":true,"type":"Settings"}` {
		t.Fatalf("the vendor got %d messages", len(sock.Messages))
	}
	code, row := agentRefusal(t, srv, claim, wsproto.Encode(wsproto.OpBinary, make([]byte, 64), true))
	if code != wsproto.ClosePolicy || row.Status != "error" || row.ErrorKind != core.ErrPrivacy {
		t.Fatalf("binary first: close %d, row %s %s %q", code, row.Status, row.ErrorKind, row.ErrorMessage)
	}
	if sock, n := dgSocketRequest(fake, "GET /v1/agent/converse"); n != 2 || len(sock.Messages) != 0 {
		t.Fatalf("the vendor saw %d sockets, the last with %d messages", n, len(sock.Messages))
	}
}

// The caller's Settings and updates pick Deepgram's price tier: the row records the models as facts, and the
// price's unit rules bill the most expensive one seen.
func TestDeepgramRealtimeAgentPricesTheModels(t *testing.T) {
	srv, fake := dgSetup(t)
	for _, args := range [][]string{
		{"vendor", "add", "fake-dga", "--adapter", "deepgram", "--base-url", fake.URL},
		{"vendor", "key", "set", "fake-dga", "--value", "k-dg"},
		{"model", "add", "agent-standard", "--type", "realtime", "--tier", "fake-dga=standard"},
		{"price", "set", "agent-standard", "--per-unit", "0.0027", "--unit-kind", "second",
			"--rule", "agent_think=open_ai/gpt-4o-mini:0.00125"},
		{"op", "add", "call.agent", "--group", "support", "--type", "realtime", "--model", "agent-standard"},
	} {
		srv.MustCLI(t, args...)
	}
	settings := func(think string) string {
		return `{"type":"Settings","agent":{"listen":{"provider":{"type":"deepgram","model":"nova-3"}},` +
			`"think":{"provider":` + think + `},"speak":{"provider":{"type":"deepgram","model":"aura-2-thalia-en"}}}}`
	}
	op := []string{core.HeaderOperation, "call.agent"}
	for _, c := range []struct {
		name  string
		msgs  []string
		think string  // the row's agent_think fact
		rate  float64 // USD per second
	}{
		{"a standard model", []string{settings(`{"type":"open_ai","model":"gpt-4o-mini"}`)}, "open_ai/gpt-4o-mini", 0.00125},
		{"an advanced model", []string{settings(`{"type":"anthropic","model":"claude-sonnet-4-5"}`)}, "anthropic/claude-sonnet-4-5", 0.0027},
		{"an update to an advanced model", []string{settings(`{"type":"open_ai","model":"gpt-4o-mini"}`),
			`{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-5"}}}`}, "open_ai/gpt-4o-mini,open_ai/gpt-5", 0.0027},
		{"a saved agent configuration", []string{`{"type":"Settings","agent":"a3d1b2c4-0000-4000-8000-000000000000"}`}, "unknown", 0.0027},
	} {
		r := agentSession(t, srv, op, c.msgs...)
		if r.Status != "ok" || r.Usage.Facts[core.FactAgentThink] != c.think || r.Usage.Facts[core.FactRealtime] != "agent" ||
			r.Usage.Units <= 0 || math.Abs(r.CostUSD-r.Usage.Units*c.rate) > 1e-9 {
			t.Errorf("%s: row = %+v", c.name, r)
		}
		if c.think != "unknown" && (r.Usage.Facts[core.FactAgentListen] != "deepgram/nova-3" ||
			r.Usage.Facts[core.FactAgentSpeak] != "deepgram/aura-2-thalia-en") {
			t.Errorf("%s: facts %v", c.name, r.Usage.Facts)
		}
	}
	// With no claim, the vendor gets every message as the caller sent it.
	var socks []fakevendor.Request
	for _, q := range fake.Requests() {
		if q.Pattern == "GET /v1/agent/converse" {
			socks = append(socks, q)
		}
	}
	if len(socks) != 4 || len(socks[2].Messages) != 3 ||
		string(socks[2].Messages[1].Data) != `{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-5"}}}` {
		t.Fatalf("the vendor got %d sockets", len(socks))
	}
}

// A caller's binary message that is a JSON object never reaches the vendor, which might read it as a control
// message bobr neither checks nor meters: privacy_unmet under a claim, else bad_request. Audio still passes.
func TestDeepgramRealtimeAgentRefusesBinaryJSON(t *testing.T) {
	srv, fake := agentSetupClaim(t)
	settings := agentText(`{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"}}}}`)
	update := wsproto.Encode(wsproto.OpBinary, []byte(`{"type":"UpdateThink","think":{"provider":{"type":"open_ai","model":"gpt-5"},`+
		`"endpoint":{"url":"https://elsewhere.example"}}}`), true)
	for _, c := range []struct {
		header []string
		kind   core.ErrorKind
	}{
		{[]string{core.HeaderOperation, "call.agent", core.HeaderPrivacy, "no-training"}, core.ErrPrivacy},
		{[]string{core.HeaderOperation, "call.agent"}, core.ErrBadRequest},
	} {
		code, row := agentRefusal(t, srv, c.header, settings, update)
		sock, _ := dgSocketRequest(fake, "GET /v1/agent/converse")
		if code != wsproto.ClosePolicy || row.Status != "error" || row.ErrorKind != c.kind || len(sock.Messages) != 1 {
			t.Errorf("%v: close %d, row %s %s %q, the vendor got %d messages", c.header, code, row.Status, row.ErrorKind,
				row.ErrorMessage, len(sock.Messages))
		}
	}
	// agentSession sends audio after its Settings: it goes through, under the claim too.
	claim := []string{core.HeaderOperation, "call.agent", core.HeaderPrivacy, "no-training"}
	if r := agentSession(t, srv, claim, `{"type":"Settings"}`); r.Status != "ok" {
		t.Fatalf("audio under a claim: %+v", r)
	}
}
