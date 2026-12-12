// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// routeTwoVendors registers acceptance step 2, then makes fake-b an OpenAI-format vendor on a second
// fake, so a fallback can be tested whether or not the Anthropic adapter exists.
func routeTwoVendors(t *testing.T) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	routePut(t, srv, "vendor", "fake-b", `{"adapter":"openai","base_url":"`+fakeB.URL+`/v1","key_ref":"fake-b"}`)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	return srv, fakeA, fakeB
}

func routePut(t *testing.T, srv *servertest.Server, kind, name, spec string) {
	t.Helper()
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+kind+"/"+name, `{"spec":`+spec+`}`, core.HeaderReason, "route engine test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put %s %s: %d %s", kind, name, resp.StatusCode, body)
	}
}

// routeOneTier routes small-1 to fake-a alone. A test of what the pipeline does with one failed attempt
// calls it, so it sees that attempt and not the engine's fallback to fake-b.
func routeOneTier(t *testing.T, srv *servertest.Server) {
	t.Helper()
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`)
}

func routeChat(t *testing.T, srv *servertest.Server) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/chat/completions",
		`{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`, core.HeaderOperation, "support.reply")
}

func routeAttempts(t *testing.T, srv *servertest.Server, callID string) []core.CallRow {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get call %s: %d %s", callID, resp.StatusCode, body)
	}
	var out struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Attempts
}

// TestFallBackEndToEnd is acceptance step 6: fake-a answers 429, the call succeeds through fake-b,
// two rows are written, and the response header says it fell back.
func TestFallBackEndToEnd(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	fakeA.Script(fakevendor.Reply{Status: 429, RetryAfter: "1"})

	resp, body := routeChat(t, srv)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if v, fb := resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack); v != "fake-b" || fb != "true" {
		t.Fatalf("vendor %q, fell back %q", v, fb)
	}
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	if got := fakeB.Requests()[0].Header.Get("Authorization"); got != "Bearer sk-fake-b" {
		t.Fatalf("fake-b key header %q", got)
	}

	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 {
		t.Fatalf("attempts = %+v", rows)
	}
	a, b := rows[0], rows[1]
	if a.Attempt != 1 || a.Vendor != "fake-a" || a.Tier != 0 || a.Status != "error" || a.ErrorKind != core.ErrRateLimit ||
		a.HTTPStatus != 429 || a.FellBack {
		t.Fatalf("first attempt = %+v", a)
	}
	if b.Attempt != 2 || b.Vendor != "fake-b" || b.Tier != 1 || b.Status != "ok" || !b.FellBack ||
		b.CostSource != core.CostPriceTable || b.CostUSD <= 0 {
		t.Fatalf("second attempt = %+v", b)
	}
}

// TestRetryHonorsRetryAfterEndToEnd: with on rate_limit: retry, a 429 with Retry-After: 1 is retried on the
// same vendor after at least a second.
func TestRetryHonorsRetryAfterEndToEnd(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","on":{"rate_limit":"retry"}}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	fakeA.Script(fakevendor.Reply{Status: 429, RetryAfter: "1"})

	start := time.Now()
	resp, body := routeChat(t, srv)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if waited := time.Since(start); waited < 900*time.Millisecond {
		t.Fatalf("answered after %v, before Retry-After", waited)
	}
	if len(fakeA.Requests()) != 2 || len(fakeB.Requests()) != 0 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	if rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 2 || rows[1].Vendor != "fake-a" || !rows[1].FellBack {
		t.Fatalf("attempts = %+v", rows)
	}
}

// TestAttemptTimeoutEndToEnd: fake-a hangs past its route vendor's timeout_ms, and the call is answered by
// fake-b long before the call's own deadline.
func TestAttemptTimeoutEndToEnd(t *testing.T) {
	srv, fakeA, _ := routeTwoVendors(t)
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","timeout_ms":200}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	fakeA.Script(fakevendor.Reply{Delay: 2 * time.Second})

	start := time.Now()
	resp, body := routeChat(t, srv)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("answered after %v: the attempt timeout was not applied", took)
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].ErrorKind != core.ErrTimeout || rows[1].Vendor != "fake-b" {
		t.Fatalf("attempts = %+v", rows)
	}
}

// TestBadRequestStopsEndToEnd: bad_request stops at once, with no fallback.
func TestBadRequestStopsEndToEnd(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	fakeA.Script(fakevendor.Reply{Status: 400})
	resp, body := routeChat(t, srv)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if len(fakeB.Requests()) != 0 || len(routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))) != 1 {
		t.Fatalf("fake-b got %d requests", len(fakeB.Requests()))
	}
	if len(fakeA.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, want 1 (no retry)", len(fakeA.Requests()))
	}
}

// TestVendorOrderEndToEnd: an operation's vendor order reaches the engine through the resolved route.
func TestVendorOrderEndToEnd(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	routePut(t, srv, "operation", "support.reply", `{"group":"support","type":"chat","settings":`+
		`{"model":"small-1","thinking":"low","max_tokens":512,"vendors":["fake-b","fake-a"]}}`)
	resp, body := routeChat(t, srv)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
}

// TestRetryBudgetEndToEnd: with on server_error: retry and retry_ms, three 502s in a row are retried on the same
// vendor, past the two retries a rule makes without a budget, with the backoff from 1 s between them, and the call
// is served by the fourth try. Every try is a row.
func TestRetryBudgetEndToEnd(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","on":{"server_error":"retry"},"retry_ms":60000}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	fakeA.Script(fakevendor.Reply{Status: 502}, fakevendor.Reply{Status: 502}, fakevendor.Reply{Status: 502})

	start := time.Now()
	resp, body := routeChat(t, srv)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	// The waits are 1, 2 and 4 seconds, each 20% either way: 5.6 s at least.
	if waited := time.Since(start); waited < 5600*time.Millisecond {
		t.Fatalf("answered after %v, before the backoff", waited)
	}
	if len(fakeA.Requests()) != 4 || len(fakeB.Requests()) != 0 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 4 {
		t.Fatalf("attempts = %+v", rows)
	}
	for i, r := range rows[:3] {
		if r.Vendor != "fake-a" || r.Status != "error" || r.ErrorKind != core.ErrServer || r.HTTPStatus != 502 {
			t.Fatalf("attempt %d = %+v", i+1, r)
		}
	}
	if last := rows[3]; last.Vendor != "fake-a" || last.Status != "ok" {
		t.Fatalf("last attempt = %+v", last)
	}
}
