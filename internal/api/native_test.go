// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// nativeMessages is the messages of a valid request, for a test to add fields next to.
const nativeMessages = `"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]`

// nativeNotValid is the message of a body the decoder refuses.
const nativeNotValid = "the body is not a valid NativeCallRequest: an unknown field, a wrong type or not JSON"

// nativeStart boots bobr with the acceptance slice on a fresh fake-a.
func nativeStart(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	return srv, fakeA
}

// nativeBody is a native call to operation op with a valid request, plus the top-level fields in more
// (each starting with a comma) and the request fields in reqMore (the same).
func nativeBody(op, more, reqMore string) string {
	return `{"operation":"` + op + `","request":{` + nativeMessages + reqMore + `}` + more + `}`
}

// nativeTurn is a native call to support.reply whose messages are a valid user message, then turn.
func nativeTurn(turn string) string {
	return `{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]},` + turn + `]}}`
}

// nativeCallOK posts a native call and decodes its 200 answer, or fails the test.
func nativeCallOK(t *testing.T, srv *servertest.Server, reqBody string, header ...string) nativeAnswer {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/calls", reqBody, header...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("native: %d %s", resp.StatusCode, body)
	}
	var got nativeAnswer
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("native: %v: %s", err, body)
	}
	return got
}

// nativeFailed checks an error answer's status, code and kind, and that it carries a call id and
// x-should-retry: false. It returns the error and the call id.
func nativeFailed(t *testing.T, resp *http.Response, body []byte, status int, code string, kind core.ErrorKind) (nativeError, string) {
	t.Helper()
	var e nativeError
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("error body: %v: %s", err, body)
	}
	if resp.StatusCode != status || e.Error.Code != code || e.Error.Kind != kind {
		t.Fatalf("got %d %s, want %d %s kind %q", resp.StatusCode, body, status, code, kind)
	}
	id := resp.Header.Get(core.HeaderCallID)
	if id == "" || resp.Header.Get(core.HeaderShouldRetry) != "false" {
		t.Fatalf("call id %q, %s %q", id, core.HeaderShouldRetry, resp.Header.Get(core.HeaderShouldRetry))
	}
	return e, id
}

// nativeOneRow returns the one row of a call, failing the test unless there is exactly one with that status.
func nativeOneRow(t *testing.T, srv *servertest.Server, callID, status string) core.CallRow {
	t.Helper()
	rows := nativeAttempts(t, srv, callID)
	if len(rows) != 1 || rows[0].Status != status {
		t.Fatalf("rows of %s = %+v, want one %s row", callID, rows, status)
	}
	return rows[0]
}

// TestNativeRefusals: every body the native route does not take answers 400 invalid with a call id and
// one refused row, and none reaches the vendor.
func TestNativeRefusals(t *testing.T) {
	srv, fakeA := nativeStart(t)
	const op = "support.reply"
	for _, c := range []struct{ name, body, msg string }{
		{"empty object", `{}`, "operation is required"},
		{"blank operation", nativeBody("  ", "", ""), "operation is required"},
		{"no request", `{"operation":"support.reply"}`, "request is required"},
		{"null request", `{"operation":"support.reply","request":null}`, "request is required"},
		{"no messages", `{"operation":"support.reply","request":{"messages":[]}}`, "request.messages needs at least one message"},
		{"stream", nativeBody(op, "", `,"stream":true`), "the native route does not stream; use /v1/chat/completions"},
		{"unknown role", nativeTurn(`{"role":"banana","content":[{"type":"text","text":"hi"}]}`), "request.messages: unknown role"},
		{"no role", nativeTurn(`{"content":[{"type":"text","text":"hi"}]}`), "request.messages: unknown role"},
		{"extra", nativeBody(op, "", `,"extra":{"logprobs":true}`), "request.extra is not accepted on the native route"},
		{"thinking off the ladder", nativeBody(op, "", `,"thinking":"huge"`), "request.thinking: unknown level"},
		{"deadline below 0", nativeBody(op, `,"deadline_ms":-1`, ""), "deadline_ms must be from 0 to 600000"},
		{"deadline above 10 minutes", nativeBody(op, `,"deadline_ms":600001`, ""), "deadline_ms must be from 0 to 600000"},
		{"unknown top-level field", nativeBody(op, `,"prompt":"x"`, ""), nativeNotValid},
		{"unknown request field", nativeBody(op, "", `,"temprature":0.2`), nativeNotValid},
		{"unknown part field", `{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi","secret_word":1}]}]}}`,
			nativeNotValid},
		{"wrong type", nativeBody(op, `,"deadline_ms":"5000"`, ""), nativeNotValid},
		{"two objects", nativeBody(op, "", "") + ` {}`, nativeNotValid},
		{"an array", `[` + nativeBody(op, "", "") + `]`, nativeNotValid},
		{"not JSON", `operation=support.reply`, nativeNotValid},
		{"empty body", ``, nativeNotValid},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp, body := srv.Do(t, "POST", "/v1/calls", c.body)
			e, id := nativeFailed(t, resp, body, http.StatusBadRequest, "invalid", "")
			if e.Error.Message != c.msg {
				t.Fatalf("message %q, want %q", e.Error.Message, c.msg)
			}
			// The row keeps bobr's own words, never the caller's text.
			if row := nativeOneRow(t, srv, id, "refused"); row.ErrorKind != core.ErrBadRequest || row.ErrorMessage != c.msg {
				t.Fatalf("row = %+v", row)
			}
		})
	}
	if reqs := fakeA.Requests(); len(reqs) != 0 {
		t.Fatalf("fake-a got %d requests, want none", len(reqs))
	}
}

// TestNativeInputLimits: the pipeline checks the values the body sets as it checks headers.
func TestNativeInputLimits(t *testing.T) {
	srv, fakeA := nativeStart(t)
	for _, c := range []struct{ name, more, reqMore string }{
		{"tenant over 256 bytes", `,"tenant":"` + strings.Repeat("t", 300) + `"`, ""},
		{"entity with a control character", `,"entity":"a\u0001b"`, ""},
		{"model over 256 bytes", `,"model":"` + strings.Repeat("m", 300) + `"`, ""},
		// With no X-Bobr-Session header, request.session_id is the session, and it gets the same check.
		{"session over 256 bytes", "", `,"session_id":"` + strings.Repeat("s", 300) + `"`},
		{"session with a control character", "", `,"session_id":"a\u0001b"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", c.more, c.reqMore))
			_, id := nativeFailed(t, resp, body, http.StatusBadRequest, "invalid", "")
			// The refused row never stores the value it refused.
			if row := nativeOneRow(t, srv, id, "refused"); row.Tenant != "" || row.Entity != "" || row.Model != "" {
				t.Fatalf("row = %+v", row)
			}
		})
	}
	if reqs := fakeA.Requests(); len(reqs) != 0 {
		t.Fatalf("fake-a got %d requests, want none", len(reqs))
	}
}

// TestNativeModelFromBody: an operation that names no model runs on the body's model.
func TestNativeModelFromBody(t *testing.T) {
	srv, fakeA := nativeStart(t)
	srv.MustCLI(t, "op", "add", "support.free", "--group", "support")

	got := nativeCallOK(t, srv, nativeBody("support.free", `,"model":"small-1"`, ""))
	if got.Model != "small-1" || got.Vendor != "fake-a" {
		t.Fatalf("answer = %+v", got)
	}

	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.free", `,"model":"nope-1"`, ""))
	_, id := nativeFailed(t, resp, body, http.StatusNotFound, "not_found", "")
	nativeOneRow(t, srv, id, "refused")
	if reqs := fakeA.Requests(); len(reqs) != 1 {
		t.Fatalf("fake-a got %d requests, want 1", len(reqs))
	}
}

// TestNativeAnswerLeavesVendorExtraOut: the vendor's own answer fields stay out of the native answer,
// since only a route of the vendor's format writes them back (api/openapi.yaml, Response.extra).
func TestNativeAnswerLeavesVendorExtraOut(t *testing.T) {
	srv, _ := nativeStart(t)
	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", "", ""))
	var out struct {
		Response map[string]json.RawMessage `json:"response"`
	}
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("native: %d %s", resp.StatusCode, body)
	}
	if _, ok := out.Response["extra"]; ok || len(out.Response["content"]) == 0 {
		t.Fatalf("response = %s", body)
	}
}

// TestNativeBodyOverHeaders: a field the body sets replaces its X-Bobr-* header, and a header still
// counts when the body leaves its field empty.
func TestNativeBodyOverHeaders(t *testing.T) {
	srv, _ := nativeStart(t)
	// A level on the ladder and text output pass the checks.
	got := nativeCallOK(t, srv, nativeBody("support.reply", `,"tenant":"t1"`, `,"thinking":"medium","response_format":{"type":"text"}`),
		core.HeaderTenant, "h1", core.HeaderUnit, "u-h", core.HeaderEntity, "e-h", core.HeaderOperation, "other.op")
	row := nativeOneRow(t, srv, got.CallID, "ok")
	if row.Operation != "support.reply" || row.Tenant != "t1" || row.UnitKey != "u-h" || row.Entity != "e-h" {
		t.Fatalf("row = %+v", row)
	}

	// Body values are trimmed as headers are: a blank one leaves the header in place.
	got = nativeCallOK(t, srv, nativeBody("support.reply", `,"tenant":"   ","entity":" e-b "`, ""),
		core.HeaderTenant, "h1", core.HeaderUnit, "u-h")
	row = nativeOneRow(t, srv, got.CallID, "ok")
	if row.Tenant != "h1" || row.Entity != "e-b" || row.UnitKey != "u-h" {
		t.Fatalf("row = %+v", row)
	}
}

// TestNativeRequestIsNative: the route marks the request native whatever its format field says, so a
// part's raw form, kept only for a same-format pass-through, never reaches the vendor.
func TestNativeRequestIsNative(t *testing.T) {
	srv, fakeA := nativeStart(t)
	nativeCallOK(t, srv, `{"operation":"support.reply","request":{"format":"openai","messages":[{"role":"user","content":[`+
		`{"type":"text","text":"hi","raw":{"type":"text","text":"hi","native_marker":"raw-only"}}]}]}}`)
	reqs := fakeA.Requests()
	if len(reqs) != 1 {
		t.Fatalf("fake-a got %d requests, want 1", len(reqs))
	}
	if strings.Contains(string(reqs[0].Body), "raw-only") {
		t.Fatalf("vendor body = %s", reqs[0].Body)
	}
}

// TestNativeVendorError: a vendor's 400 answers 400 vendor_error with kind bad_request, in the admin format.
func TestNativeVendorError(t *testing.T) {
	srv, fakeA := nativeStart(t)
	fakeA.Script(fakevendor.Reply{Status: http.StatusBadRequest})

	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", "", ""))
	e, id := nativeFailed(t, resp, body, http.StatusBadRequest, "vendor_error", core.ErrBadRequest)
	if !strings.HasPrefix(e.Error.Message, "vendor fake-a: bad_request:") || resp.Header.Get(core.HeaderCost) != "0" ||
		resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderModel) != "small-1" {
		t.Fatalf("answer = %s, headers = %v", body, resp.Header)
	}
	if row := nativeOneRow(t, srv, id, "error"); row.ErrorKind != core.ErrBadRequest || row.Vendor != "fake-a" {
		t.Fatalf("row = %+v", row)
	}
}

// TestNativeDeadline: deadline_ms bounds the call, and running out of time answers 504 timeout.
func TestNativeDeadline(t *testing.T) {
	srv, fakeA := nativeStart(t)
	fakeA.Script(fakevendor.Reply{Delay: 2 * time.Second})

	start := time.Now()
	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", `,"deadline_ms":200`, ""))
	took := time.Since(start)
	_, id := nativeFailed(t, resp, body, http.StatusGatewayTimeout, "vendor_error", core.ErrTimeout)
	if took >= 1500*time.Millisecond {
		t.Fatalf("the call took %v, want under 1.5s", took)
	}
	if row := nativeOneRow(t, srv, id, "error"); row.ErrorKind != core.ErrTimeout {
		t.Fatalf("row = %+v", row)
	}

	// The largest deadline the contract allows is taken.
	nativeCallOK(t, srv, nativeBody("support.reply", `,"deadline_ms":600000`, ""))
}

// TestNativeShortDeadlinesKeepVendor: a short deadline is the caller's choice, so six in a row leave the
// vendor in use for the next call.
func TestNativeShortDeadlinesKeepVendor(t *testing.T) {
	srv, fakeA := nativeStart(t)
	for range 6 {
		fakeA.Script(fakevendor.Reply{Delay: 2 * time.Second})
	}
	for i := range 6 {
		resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", `,"deadline_ms":200`, ""))
		t.Logf("call %d: %d", i+1, resp.StatusCode)
		nativeFailed(t, resp, body, http.StatusGatewayTimeout, "vendor_error", core.ErrTimeout)
	}
	got := nativeCallOK(t, srv, nativeBody("support.reply", "", ""))
	if got.Vendor != "fake-a" {
		t.Fatalf("answer = %+v", got)
	}
	if reqs := fakeA.Requests(); len(reqs) != 7 {
		t.Fatalf("fake-a got %d requests, want 7", len(reqs))
	}
}

// nativeSessionRouter records the session of each call it routes, then hands the call to the router it wraps.
type nativeSessionRouter struct {
	core.Router
	mu       sync.Mutex
	sessions []string
}

func (r *nativeSessionRouter) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints,
	send core.Send, onAttempt func(core.Attempt)) error {
	r.mu.Lock()
	r.sessions = append(r.sessions, h.SessionID)
	r.mu.Unlock()
	return r.Router.Do(ctx, snap, res, h, send, onAttempt)
}

// TestNativeSessionFromBody: the session is X-Bobr-Session, or request.session_id when the header is absent.
func TestNativeSessionFromBody(t *testing.T) {
	rec := &nativeSessionRouter{}
	srv, _ := nativeStart(t, func(p *api.Parts) { rec.Router, p.Router = p.Router, rec })

	nativeCallOK(t, srv, nativeBody("support.reply", "", `,"session_id":"s-1"`))
	nativeCallOK(t, srv, nativeBody("support.reply", "", `,"session_id":"s-1"`), core.HeaderSession, "h-1")
	// A blank session_id is no session, as a blank header is, and never reaches the router unchecked.
	nativeCallOK(t, srv, nativeBody("support.reply", "", `,"session_id":"`+strings.Repeat(" ", 300)+`"`))
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.sessions) != 3 || rec.sessions[0] != "s-1" || rec.sessions[1] != "h-1" || rec.sessions[2] != "" {
		t.Fatalf("sessions = %q, want [s-1 h-1 \"\"]", rec.sessions)
	}
}

// TestNativeCacheHitAttempts: a native call answered from the response cache lists one attempt, ok, with no vendor.
func TestNativeCacheHitAttempts(t *testing.T) {
	stored := &core.Response{ID: "chatcmpl-old", VendorModel: "small-1", FinishReason: "stop",
		Content: []core.ContentPart{{Type: core.PartText, Text: "The stored answer."}}, Usage: core.Usage{InputTokens: 12, OutputTokens: 5}}
	rec := &hookRec{lookup: core.CacheLookup{Status: core.CacheHit, Response: stored, StoredAt: time.Now(), SourceCallID: "S"}}
	srv, fakeA := nativeStart(t, rec.wire)
	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", "", ""))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("native: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Attempts []map[string]any `json:"attempts"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Attempts) != 1 || out.Attempts[0]["status"] != "ok" || out.Attempts[0]["vendor"] != "" {
		t.Fatalf("attempts = %s", body)
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("fake-a got %d requests, want none", n)
	}
}
