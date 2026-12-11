// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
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

// relayClaim is relayStub that sends the privacy claim's body fields (Target.ExtraBody) as query parameters and
// says so (RelayPlan.ExtraBodySent). Neither copies Target.Headers: the route adds them.
type relayClaim struct{ relayStub }

func (relayClaim) Name() string { return "relayclaim" }

func (r relayClaim) Relay(t core.Target, req core.RelayRequest) (*core.RelayPlan, error) {
	q := url.Values{}
	for k, v := range t.ExtraBody {
		q.Set(k, string(v))
	}
	plan, err := r.relayStub.Relay(t, core.RelayRequest{Kind: req.Kind, Query: q})
	if err == nil {
		plan.ExtraBodySent = true
	}
	return plan, err
}

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "relayclaim", Types: []core.OperationType{core.TypeRealtime}})
	core.DeclarePrivacyRequest("relaystub")
	core.DeclarePrivacyRequest("relayclaim")
}

// headerVendor is a socket server that keeps each handshake's request and each text message it gets, and serves
// the socket until it closes.
type headerVendor struct {
	*httptest.Server
	mu    sync.Mutex
	got   []*http.Request
	texts []string
}

func startHeaderVendor(t *testing.T) *headerVendor {
	t.Helper()
	v := &headerVendor{}
	v.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		v.got = append(v.got, r.Clone(context.Background()))
		v.mu.Unlock()
		c, err := wsproto.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			f, err := c.ReadFrame(1 << 20)
			if err != nil {
				return
			}
			switch f.Opcode {
			case wsproto.OpClose:
				_ = c.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", false))
				return
			case wsproto.OpText:
				v.mu.Lock()
				v.texts = append(v.texts, string(f.Payload))
				v.mu.Unlock()
			}
		}
	}))
	t.Cleanup(v.Close)
	return v
}

func (v *headerVendor) handshakes() []*http.Request {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.got)
}

// textsGot returns the text messages v got, over every socket.
func (v *headerVendor) textsGot() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.texts)
}

// rtClaimVendor adds vendor name on adapter, served by v, with a zdr request claim whose request fields are
// request, and routes live-m to it alone.
func rtClaimVendor(t *testing.T, srv *servertest.Server, name, adapter string, v *headerVendor, request string) {
	t.Helper()
	rtPrivacyVendor(t, srv, name, adapter, v, `{"zdr":"request","request":`+request+`}`)
}

// rtPrivacyVendor adds vendor name on adapter, served by v, with the privacy claims privacy, and routes live-m to
// it alone.
func rtPrivacyVendor(t *testing.T, srv *servertest.Server, name, adapter string, v *headerVendor, privacy string) {
	t.Helper()
	rtSpecVendor(t, srv, name, adapter, v.URL, "privacy", privacy)
	rtRoute(t, srv, `{"vendors":[{"vendor":"`+name+`","vendor_model":"m1"}]}`)
}

// rtSpecVendor adds vendor name on adapter at baseURL, with key k-<name>, and sets field of its spec to the JSON
// value.
func rtSpecVendor(t *testing.T, srv *servertest.Server, name, adapter, baseURL, field, value string) {
	t.Helper()
	srv.MustCLI(t, "vendor", "add", name, "--adapter", adapter, "--base-url", baseURL)
	srv.MustCLI(t, "vendor", "key", "set", name, "--value", "k-"+name)
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/vendor/"+name, "")
	var obj struct {
		Spec map[string]json.RawMessage `json:"spec"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &obj) != nil || obj.Spec == nil {
		t.Fatalf("get vendor %s: %d %s", name, resp.StatusCode, body)
	}
	obj.Spec[field] = json.RawMessage(value)
	spec, _ := json.Marshal(obj.Spec)
	routePut(t, srv, "vendor", name, string(spec))
}

// TestRealtimeSendsTheClaimHeaders: the route adds the privacy claim's headers (Target.Headers) to the plan's
// before it dials, whatever the adapter copied.
func TestRealtimeSendsTheClaimHeaders(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	v := startHeaderVendor(t)
	rtClaimVendor(t, srv, "rt-z", "relaystub", v, `{"headers":{"X-Zero-Retention":"on"}}`)
	conn, _ := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live", core.HeaderPrivacy, "zdr")
	conn.Close()
	got := v.handshakes()
	if len(got) != 1 || got[0].Header.Get("X-Zero-Retention") != "on" || got[0].Header.Get("Authorization") != "Token k-rt-z" {
		var headers []http.Header
		for _, r := range got {
			headers = append(headers, r.Header)
		}
		t.Fatalf("handshake headers %v", headers)
	}
}

// TestRealtimeRefusesAClaimThePlanDropped: a call that relies on a claim with body fields (Target.ExtraBody) is
// refused with privacy_unmet before the dial when the adapter's plan does not say it sent them, and its row is
// refused, not privacy_met: nothing went out. One whose plan does goes through.
func TestRealtimeRefusesAClaimThePlanDropped(t *testing.T) {
	srv, _, _, _ := rtSetup(t, func(p *api.Parts) { p.Adapters["relayclaim"] = relayClaim{} })
	v := startHeaderVendor(t)
	rtClaimVendor(t, srv, "rt-z", "relaystub", v, `{"body":{"zdr":true}}`)
	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live", core.HeaderPrivacy, "zdr")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusBadRequest || he.Header.Get(core.HeaderError) != "privacy_unmet" ||
		he.Header.Get(core.HeaderErrorKind) != string(core.ErrPrivacy) {
		t.Fatalf("a plan that dropped the claim's body: %v", err)
	}
	if n := len(v.handshakes()); n != 0 {
		t.Fatalf("the vendor got %d handshakes", n)
	}
	rows := realtimeRows(t, srv, he.Header.Get(core.HeaderCallID), 1)
	if r := rows[0]; len(rows) != 1 || r.Status != "refused" || r.ErrorKind != core.ErrPrivacy || r.PrivacyMet || r.Sent() {
		t.Fatalf("the refused socket's rows %+v", rows)
	}

	w := startHeaderVendor(t)
	rtClaimVendor(t, srv, "rt-y", "relayclaim", w, `{"body":{"zdr":true}}`)
	conn, _ := realtimeDial(t, srv, "/v1/realtime/listen", core.HeaderOperation, "call.live", core.HeaderPrivacy, "zdr")
	conn.Close()
	if got := w.handshakes(); len(got) != 1 || got[0].URL.Query().Get("zdr") != "true" {
		t.Fatalf("a plan that sent the claim's body: %v", got)
	}
}

// TestRealtimeAgentChecksUnderAnAccountClaim: a call whose privacy requirement a deepgram vendor meets by its
// account or its regions, with no request fields, gets the voice agent's checks all the same: a Settings that
// would send the conversation to another address closes the socket with 1008, privacy_unmet, before the vendor
// gets it. A Settings that stays with Deepgram passes, and a call with no requirement is not checked.
func TestRealtimeAgentChecksUnderAnAccountClaim(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	v := startHeaderVendor(t)
	rtPrivacyVendor(t, srv, "dg-z", "deepgram", v, `{"zdr":"account","regions":["eu"],"evidence":"assumed for the test"}`)
	elsewhere := `{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"},` +
		`"endpoint":{"url":"https://elsewhere.example"}}}}`
	for _, need := range []string{"zdr", "region=eu"} {
		conn, resp := realtimeDial(t, srv, "/v1/realtime/agent", core.HeaderOperation, "call.live", core.HeaderPrivacy, need)
		in := realtimeFrames(conn)
		_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(elsewhere), true))
		f := realtimeNext(t, in)
		if code, _ := wsproto.CloseCode(f.Payload); f.Opcode != wsproto.OpClose || code != wsproto.ClosePolicy {
			t.Fatalf("%s: close %+v, want 1008", need, f)
		}
		rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)
		if r := rows[0]; len(rows) != 1 || r.Vendor != "dg-z" || r.Status != "error" || r.ErrorKind != core.ErrPrivacy {
			t.Fatalf("%s: rows %+v", need, rows)
		}
	}
	if got := v.textsGot(); len(got) != 0 {
		t.Fatalf("the vendor got %q under a claim", got)
	}

	stays := `{"type":"Settings","agent":{"think":{"provider":{"type":"open_ai","model":"gpt-4o-mini"}}}}`
	for _, c := range []struct{ need, msg string }{{"zdr", stays}, {"", elsewhere}} {
		header := []string{core.HeaderOperation, "call.live"}
		if c.need != "" {
			header = append(header, core.HeaderPrivacy, c.need)
		}
		conn, resp := realtimeDial(t, srv, "/v1/realtime/agent", header...)
		in := realtimeFrames(conn)
		_ = conn.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(c.msg), true))
		_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
		if f := realtimeNext(t, in); f.Opcode != wsproto.OpClose {
			t.Fatalf("%q: close reply %+v", c.need, f)
		}
		if r := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 1)[0]; r.Status != "ok" {
			t.Fatalf("%q: row %+v", c.need, r)
		}
	}
	if got := v.textsGot(); len(got) != 2 || !strings.Contains(got[0], "gpt-4o-mini") || got[1] != elsewhere {
		t.Fatalf("the vendor got %q", got)
	}
}

// TestRealtimeRefusalsBeforeTheDialAreNotSent: a relay's refusal before the dial writes a refused row, which
// counts as no call sent. A deepgram vendor whose static query an agent socket cannot carry is unavailable, so
// the route moves on to its next vendor; a query parameter bobr does not relay is bad_request, which stops it.
func TestRealtimeRefusalsBeforeTheDialAreNotSent(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	static, plain := startHeaderVendor(t), startHeaderVendor(t)
	rtSpecVendor(t, srv, "dg-static", "deepgram", static.URL, "query", `{"mip_opt_out":"true"}`)
	rtSpecVendor(t, srv, "dg-plain", "deepgram", plain.URL, "query", `{}`)
	rtRoute(t, srv, `{"vendors":[{"vendor":"dg-static","vendor_model":"voice-agent"}]},{"vendors":[{"vendor":"dg-plain","vendor_model":"voice-agent"}]}`)
	conn, resp := realtimeDial(t, srv, "/v1/realtime/agent", core.HeaderOperation, "call.live")
	if v := resp.Header.Get(core.HeaderVendor); v != "dg-plain" {
		t.Fatalf("the socket opened on %q, want dg-plain", v)
	}
	in := realtimeFrames(conn)
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	if f := realtimeNext(t, in); f.Opcode != wsproto.OpClose {
		t.Fatalf("close reply %+v", f)
	}
	rows := realtimeRows(t, srv, resp.Header.Get(core.HeaderCallID), 2)
	if r := rows[0]; len(rows) != 2 || r.Vendor != "dg-static" || r.Status != "refused" || r.ErrorKind != core.ErrUnavailable || r.Sent() {
		t.Fatalf("the static query's row %+v", rows)
	}
	if r := rows[1]; r.Vendor != "dg-plain" || r.Status != "ok" {
		t.Fatalf("the socket's row %+v", r)
	}
	if n := len(static.handshakes()); n != 0 {
		t.Fatalf("dg-static got %d handshakes", n)
	}

	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen?callback=https://elsewhere.example", core.HeaderOperation, "call.live")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusBadRequest || he.Header.Get(core.HeaderErrorKind) != string(core.ErrBadRequest) {
		t.Fatalf("a query parameter bobr does not relay: %v", err)
	}
	rows = realtimeRows(t, srv, he.Header.Get(core.HeaderCallID), 1)
	if r := rows[0]; len(rows) != 1 || r.Vendor != "dg-static" || r.Status != "refused" || r.ErrorKind != core.ErrBadRequest || r.Sent() {
		t.Fatalf("the bad query's rows %+v", rows)
	}
	if n := len(static.handshakes()) + len(plain.handshakes()); n != 1 {
		t.Fatalf("the vendors got %d handshakes, want only the agent socket's", n)
	}
}
