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
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// rtPrivacySetup adds to dgSetup's bobr and fake vendor: vendor fake-dgp (adapter deepgram, no static query) with a
// no-training request claim that sends mip_opt_out=true, vendor fake-dgx whose no-training claim also has a field
// that is an object, which no query parameter can carry, vendor fake-dgn with no claim, an operation per kind on
// fake-dgp, call.listen-x on fake-dgx, and call.listen-n on fake-dgn.
func rtPrivacySetup(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv, fake := dgSetup(t)
	for _, args := range [][]string{
		{"vendor", "add", "fake-dgp", "--adapter", "deepgram", "--base-url", fake.URL},
		{"vendor", "key", "set", "fake-dgp", "--value", "k-dg"},
		{"set", "vendor", "fake-dgp", "--patch", `{"privacy":{"no_training":"request","request":{"body":{"mip_opt_out":true}}}}`,
			"--reason", "mip_opt_out on request"},
		{"vendor", "add", "fake-dgx", "--adapter", "deepgram", "--base-url", fake.URL},
		{"vendor", "key", "set", "fake-dgx", "--value", "k-dg"},
		{"set", "vendor", "fake-dgx", "--patch", `{"privacy":{"no_training":"request","request":{"body":{"mip_opt_out":true,"retention":{"days":0}}}}}`,
			"--reason", "a claim field that is an object"},
		{"vendor", "add", "fake-dgn", "--adapter", "deepgram", "--base-url", fake.URL},
		{"vendor", "key", "set", "fake-dgn", "--value", "k-dg"},
		{"model", "add", "listen-p", "--type", "realtime", "--tier", "fake-dgp=nova-3"},
		{"model", "add", "speak-p", "--type", "realtime", "--tier", "fake-dgp=aura-2-thalia-en"},
		{"model", "add", "agent-p", "--type", "realtime", "--tier", "fake-dgp=voice-agent"},
		{"model", "add", "listen-x", "--type", "realtime", "--tier", "fake-dgx=nova-3"},
		{"model", "add", "listen-n", "--type", "realtime", "--tier", "fake-dgn=nova-3"},
		{"op", "add", "call.listen-p", "--group", "support", "--type", "realtime", "--model", "listen-p"},
		{"op", "add", "call.speak-p", "--group", "support", "--type", "realtime", "--model", "speak-p"},
		{"op", "add", "call.agent-p", "--group", "support", "--type", "realtime", "--model", "agent-p"},
		{"op", "add", "call.listen-x", "--group", "support", "--type", "realtime", "--model", "listen-x"},
		{"op", "add", "call.listen-n", "--group", "support", "--type", "realtime", "--model", "listen-n"},
	} {
		srv.MustCLI(t, args...)
	}
	return srv, fake
}

// rtClose sends a normal close and waits for the socket's row.
func rtClose(t *testing.T, srv *servertest.Server, conn *wsproto.Conn, resp *http.Response) core.CallRow {
	t.Helper()
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
	return rows[len(rows)-1]
}

// A vendor's request claim, written in the registry with bobr set vendor --patch, reaches Deepgram on every
// realtime kind, and only on the sockets that need it. When it cannot reach the vendor, the vendor gets nothing:
// an agent socket whose first message cannot carry it closes with 1008; a listen socket whose claim has a field no
// query parameter can carry is refused before the dial; and an operation whose only vendor makes no claim is
// refused before any route entry is tried. Each writes a privacy row.
func TestRealtimePrivacyClaimThroughTheRegistry(t *testing.T) {
	srv, fake := rtPrivacySetup(t)

	// listen and speak: the claim's field is a query parameter, only when the call needs no training.
	for _, c := range []struct{ op, path, pattern string }{
		{"call.listen-p", "/v1/realtime/listen", "GET /v1/listen"},
		{"call.speak-p", "/v1/realtime/speak", "GET /v1/speak"},
	} {
		for _, need := range []bool{true, false} {
			h := []string{core.HeaderOperation, c.op}
			if need {
				h = append(h, core.HeaderPrivacy, "no-training")
			}
			conn, resp := realtimeDial(t, srv, c.path, h...)
			r := rtClose(t, srv, conn, resp)
			if r.Status != "ok" || (r.Privacy == "no-training") != need || r.PrivacyMet != need {
				t.Fatalf("%s need=%v: row %+v", c.op, need, r)
			}
			sock, n := dgSocketRequest(fake, c.pattern)
			q, _ := url.ParseQuery(sock.Query)
			if n == 0 || (q.Get("mip_opt_out") == "true") != need || (!need && q.Has("mip_opt_out")) {
				t.Fatalf("%s need=%v: the vendor's query %q", c.op, need, sock.Query)
			}
		}
	}

	// agent: the claim's field is set at the top level of the caller's Settings, over the caller's own value.
	conn, resp := realtimeDial(t, srv, "/v1/realtime/agent", core.HeaderOperation, "call.agent-p", core.HeaderPrivacy, "no-training")
	in := realtimeFrames(conn)
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"Welcome"`) {
		t.Fatalf("welcome: %s", f.Payload)
	}
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Settings","mip_opt_out":false}`), true))
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"SettingsApplied"`) {
		t.Fatalf("applied: %s", f.Payload)
	}
	if r := rtClose(t, srv, conn, resp); r.Status != "ok" || r.Privacy != "no-training" || !r.PrivacyMet {
		t.Fatalf("agent row %+v", r)
	}
	sock, _ := dgSocketRequest(fake, "GET /v1/agent/converse")
	if len(sock.Messages) == 0 || !strings.Contains(string(sock.Messages[0].Data), `"mip_opt_out":true`) {
		t.Fatalf("the vendor's Settings: %+v", sock.Messages)
	}

	// agent, without the need: the caller's Settings goes as sent, with no claim field added.
	conn, resp = realtimeDial(t, srv, "/v1/realtime/agent", core.HeaderOperation, "call.agent-p")
	in = realtimeFrames(conn)
	realtimeNext(t, in) // Welcome
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Settings"}`), true))
	if f := realtimeNext(t, in); !strings.Contains(string(f.Payload), `"type":"SettingsApplied"`) {
		t.Fatalf("applied: %s", f.Payload)
	}
	if r := rtClose(t, srv, conn, resp); r.Status != "ok" || r.Privacy != "" {
		t.Fatalf("agent row without the need %+v", r)
	}
	if sock, _ := dgSocketRequest(fake, "GET /v1/agent/converse"); len(sock.Messages) == 0 ||
		string(sock.Messages[0].Data) != `{"type":"Settings"}` {
		t.Fatalf("the vendor's Settings without the need: %+v", sock.Messages)
	}

	// agent: a first message that cannot carry the claim closes 1008, and the vendor gets nothing.
	before := len(fake.Requests())
	conn, resp = realtimeDial(t, srv, "/v1/realtime/agent", core.HeaderOperation, "call.agent-p", core.HeaderPrivacy, "no-training")
	in = realtimeFrames(conn)
	realtimeNext(t, in) // Welcome
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 64), true))
	if f := realtimeNext(t, in); f.Opcode != wsproto.OpClose {
		t.Fatalf("want a close, got %+v", f)
	} else if code, _ := wsproto.CloseCode(f.Payload); code != wsproto.ClosePolicy {
		t.Fatalf("close %d", code)
	}
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
	if r := rows[len(rows)-1]; r.Status != "error" || r.ErrorKind != core.ErrPrivacy {
		t.Fatalf("row %+v", r)
	}
	reqs := fake.Requests()
	if len(reqs) != before+1 || len(reqs[len(reqs)-1].Messages) != 0 {
		t.Fatalf("the vendor got %d sockets, the last with %d messages", len(reqs)-before, len(reqs[len(reqs)-1].Messages))
	}

	// listen: a claim with a field that is an object cannot go in the query, so the socket is refused before the
	// dial, 400 privacy_unmet, with one refused row: the claim never reached the vendor, so privacy is not met.
	before = len(fake.Requests())
	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.listen-x", core.HeaderPrivacy, "no-training")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusBadRequest || he.Header.Get(core.HeaderError) != "privacy_unmet" ||
		he.Header.Get(core.HeaderErrorKind) != string(core.ErrPrivacy) || !strings.Contains(string(he.Body), "retention") {
		t.Fatalf("a claim field that is an object: %v", err)
	}
	if n := len(fake.Requests()); n != before {
		t.Fatalf("bobr dialed %d sockets for a claim the socket cannot carry", n-before)
	}
	rows = realtimeRows(t, srv, he.Header.Get(core.HeaderCallID), 1)
	if r := rows[0]; len(rows) != 1 || r.Vendor != "fake-dgx" || r.Status != "refused" || r.ErrorKind != core.ErrPrivacy ||
		r.PrivacyMet || r.Sent() {
		t.Fatalf("a claim field that is an object: rows %+v", rows)
	}

	// No vendor meets the need: 400 privacy_unmet before any dial, with the code in X-Bobr-Error, and one refused
	// row with kind privacy.
	before = len(fake.Requests())
	_, _, err = realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.listen-n", core.HeaderPrivacy, "no-training")
	if !errors.As(err, &he) || he.Status != http.StatusBadRequest || !strings.Contains(string(he.Body), "privacy_unmet") ||
		he.Header.Get(core.HeaderError) != "privacy_unmet" || he.Header.Get(core.HeaderErrorKind) != string(core.ErrPrivacy) {
		t.Fatalf("unmet: %v", err)
	}
	if n := len(fake.Requests()); n != before {
		t.Fatalf("bobr dialed %d sockets for a call no vendor meets", n-before)
	}
	rows = realtimeRows(t, srv, he.Header.Get(core.HeaderCallID), 1)
	if r := rows[0]; len(rows) != 1 || r.Status != "refused" || r.ErrorKind != core.ErrPrivacy || r.PrivacyMet || r.Sent() {
		t.Fatalf("unmet: rows %+v", rows)
	}
}
