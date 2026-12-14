// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// longInput is a user message of 2000 bytes: an input estimate of 500 tokens. "Say hi" estimates 2.
var longInput = strings.Repeat("word ", 400)

// inputLimitRoute routes small-1 to fake-a, then fake-b, one tier each, with entryA and entryB added to the entries
// ("" for none).
func inputLimitRoute(t *testing.T, entryA, entryB string) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv, fakeA, fakeB := routeTwoVendors(t)
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"`+entryA+`}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"`+entryB+`}]}]}`)
	return srv, fakeA, fakeB
}

func chatBody(content string, stream bool) string {
	msg, _ := json.Marshal(content)
	s := ""
	if stream {
		s = `"stream":true,`
	}
	return `{"model":"small-1",` + s + `"messages":[{"role":"user","content":` + string(msg) + `}]}`
}

// skipRow checks that r is fake-a's skip for an input of about 500 tokens over a limit of 300.
func skipRow(t *testing.T, r core.CallRow) {
	t.Helper()
	if r.Attempt != 1 || r.Vendor != "fake-a" || r.Status != "refused" || r.ErrorKind != core.ErrContextLength || r.HTTPStatus != 0 ||
		!strings.Contains(r.ErrorMessage, "about 500 tokens, over this entry's max_input_tokens of 300") {
		t.Fatalf("skip row = %+v", r)
	}
}

// TestInputLimitEndToEnd: an input over fake-a's max_input_tokens never reaches fake-a; fake-b answers on the
// call's first send, streamed or not, and the call's rows show the skip. A short input still goes to fake-a.
func TestInputLimitEndToEnd(t *testing.T) {
	srv, fakeA, fakeB := inputLimitRoute(t, `,"max_input_tokens":300`, "")

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody(longInput, false), core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("status %d vendor %q fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack), body)
	}
	if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 || rows[1].Vendor != "fake-b" || rows[1].Status != "ok" || !rows[1].FellBack || rows[1].Tier != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	skipRow(t, rows[0])

	stream := streamPostWith(t, srv, chatBody(longInput, true))
	if text, _, _ := streamText(t, streamEvents(t, stream)); text == "" || stream.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("stream: text %q, vendor %q", text, stream.Header.Get(core.HeaderVendor))
	}
	if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 2 {
		t.Fatalf("stream: fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	rows = routeAttempts(t, srv, stream.Header.Get(core.HeaderCallID))
	if len(rows) != 2 || rows[1].Vendor != "fake-b" || rows[1].Status != "ok" {
		t.Fatalf("stream: rows = %+v", rows)
	}
	skipRow(t, rows[0])

	resp, body = srv.Do(t, "POST", "/v1/chat/completions", chatBody("Say hi", false), core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || len(fakeA.Requests()) != 1 {
		t.Fatalf("short: status %d vendor %q, fake-a got %d requests: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), len(fakeA.Requests()), body)
	}
}

// TestInputLimitUnsetEndToEnd: with no max_input_tokens, the same long input goes to fake-a, as before.
func TestInputLimitUnsetEndToEnd(t *testing.T) {
	srv, fakeA, fakeB := inputLimitRoute(t, "", "")
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody(longInput, false), core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderFellBack) == "true" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 0 || len(routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
}

// TestInputLimitAllSkippedEndToEnd: when the input is over every entry's max_input_tokens, nothing is sent and the
// call answers 400 context_length, streamed or not, as a vendor that refused the input would make it answer.
func TestInputLimitAllSkippedEndToEnd(t *testing.T) {
	srv, fakeA, fakeB := inputLimitRoute(t, `,"max_input_tokens":300`, `,"max_input_tokens":400`)
	for _, stream := range []bool{false, true} {
		resp := streamPostWith(t, srv, chatBody(longInput, stream))
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"code":"context_length"`) ||
			!strings.Contains(string(body), "max_input_tokens of 400") || resp.Header.Get(core.HeaderShouldRetry) != "false" {
			t.Fatalf("stream %v: status %d, x-should-retry %q: %s", stream, resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
		}
		if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 0 {
			t.Fatalf("stream %v: fake-a got %d requests, fake-b %d", stream, len(fakeA.Requests()), len(fakeB.Requests()))
		}
		rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
		if len(rows) != 2 || rows[1].Vendor != "fake-b" || rows[1].Status != "refused" || rows[1].ErrorKind != core.ErrContextLength {
			t.Fatalf("stream %v: rows = %+v", stream, rows)
		}
		skipRow(t, rows[0])
	}
}

// TestInputLimitSensitiveRow: a sensitive operation's rows keep no error message, but a skip for the input keeps
// bobr's text, which holds only the estimate and the limit.
func TestInputLimitSensitiveRow(t *testing.T) {
	srv, _, _ := inputLimitRoute(t, `,"max_input_tokens":300`, "")
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody(longInput, false), core.HeaderOperation, "support.secret")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 || !rows[0].Sensitive {
		t.Fatalf("rows = %+v", rows)
	}
	skipRow(t, rows[0])
}

// TestInputLimitTrailingSkipKeepsTheVendor: fake-a answers 500, then fake-b is skipped for the input's size. The call
// answers fake-a's failure, and the skip, which sent nothing, does not take its place: X-Bobr-Vendor and the message
// name fake-a.
func TestInputLimitTrailingSkipKeepsTheVendor(t *testing.T) {
	srv, fakeA, fakeB := inputLimitRoute(t, "", `,"max_input_tokens":300`)
	fakeA.SetDefault(fakevendor.Reply{Status: 500})
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody(longInput, false), core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusBadGateway || resp.Header.Get(core.HeaderVendor) != "fake-a" ||
		!strings.Contains(string(body), "vendor fake-a: server_error") || len(fakeB.Requests()) != 0 {
		t.Fatalf("status %d vendor %q, fake-b got %d requests: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), len(fakeB.Requests()), body)
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if n := len(rows); n < 2 || rows[n-1].Vendor != "fake-b" || !rows[n-1].SkippedForInput() || rows[n-2].Vendor != "fake-a" || rows[n-2].Status != "error" {
		t.Fatalf("rows = %+v", rows)
	}
}

// TestInputLimitTenantKeyRejectedBeforeASkip: the tenant's key on fake-k fails auth, then fake-a is skipped for the
// input's size. The call answers tenant_key_rejected, as it does when fake-k's failure ends the call: the skip sent
// nothing, so the answer does not blame bobr's own key.
func TestInputLimitTenantKeyRejectedBeforeASkip(t *testing.T) {
	s := newByokSlice(t, false)
	routePut(t, s.srv, "model", "byok-1", `{"types":["chat"],"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-k","vendor_model":"byok-1"}]},{"vendors":[{"vendor":"fake-a","vendor_model":"byok-1","max_input_tokens":1}]}]}`)
	s.putKey(t, byokKeyAcme, "acme", "acme-dead")
	s.use(byokKeyAcme, false)
	seenA := len(s.a.Requests())
	resp, body := s.call(t)
	wantRejected(t, resp, body, core.ErrAuth)
	if resp.Header.Get(core.HeaderVendor) != "fake-k" || len(s.a.Requests()) != seenA {
		t.Fatalf("vendor %q, fake-a got %d requests", resp.Header.Get(core.HeaderVendor), len(s.a.Requests())-seenA)
	}
}

// TestInputLimitSkipKeepsTheBudgetMark: a soft budget holds fake-a back, so fake-b runs first, rerouted, and answers
// 500; the held-back run's fake-a, over the budget, is skipped for the input's size. The answer's X-Bobr-Budget and
// X-Bobr-Vendor are fake-b's: nothing went over the budget.
func TestInputLimitSkipKeepsTheBudgetMark(t *testing.T) {
	srv, _, fakeB := budgetSlice(t)
	putBudget(t, srv, "fake-a-monthly", `{"match":{"vendor":["fake-a"]},"limit":3}`)
	srv.WaitBudgetState(t)
	for call := 1; call <= 3; call++ { // each costs exactly 1: fake-a's budget is spent
		if resp, body := budgetCall(t, srv, "support.metered", "metered-1"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
			t.Fatalf("call %d: %d vendor %q: %s", call, resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
		}
	}
	routePut(t, srv, "model", "metered-1", `{"types":["chat"],"price":{"input":50000,"output":80000},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"metered-1","max_input_tokens":1}]},{"vendors":[{"vendor":"fake-b","vendor_model":"metered-1"}]}]}`)
	fakeB.SetDefault(fakevendor.Reply{Status: 500})
	resp, body := budgetCall(t, srv, "support.metered", "metered-1")
	hdr := resp.Header.Get(core.HeaderBudget)
	if resp.StatusCode != http.StatusBadGateway || resp.Header.Get(core.HeaderVendor) != "fake-b" || !strings.Contains(hdr, "action=rerouted") {
		t.Fatalf("status %d vendor %q budget %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), hdr, body)
	}
	rows := callRows(t, srv, resp)
	if n := len(rows); n < 2 || !rows[n-1].SkippedForInput() || rows[n-1].Vendor != "fake-a" || rows[n-1].BudgetAction != core.BudgetOver {
		t.Fatalf("rows = %+v, want the held-back fake-a's skip last", rows)
	}
}

// TestInputLimitFlexSkippedGoesOnSync: the flex entry's max_input_tokens is under the input, so the flex run only
// skips it. A skip says nothing about flex being busy, but the sync entries may take the input: the call goes on
// to sync, which answers, as it does when flex is busy.
func TestInputLimitFlexSkippedGoesOnSync(t *testing.T) {
	s := newFlexSetup(t)
	s.putModel(t, "small-1", flexModelWith(`,"max_input_tokens":2`))
	resp, out := s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	rows := s.rows(t, out.CallID)
	if len(rows) != 2 || !rows[0].SkippedForInput() || rows[0].Lane != core.LaneFlex || rows[1].Status != "ok" || rows[1].Lane != core.LaneSync {
		t.Fatalf("rows = %+v", rows)
	}
	if reqs := flexChats(s.a); len(reqs) != 1 || strings.Contains(string(reqs[0].Body), `"service_tier":"flex"`) {
		t.Fatalf("fake-a got %d chat requests, want one on sync", len(reqs))
	}
}

// TestInputLimitSyncSkippedKeepsFlexError: flex answers 429, so the call goes on to sync, whose every entry is skipped
// for the input's size. Flex's vendor might take the input once it is not busy, so the call answers its rate_limit,
// on lane flex, not a context_length that says not to retry.
func TestInputLimitSyncSkippedKeepsFlexError(t *testing.T) {
	s := newFlexSetup(t)
	s.putModel(t, "small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_input_tokens":2},`+
		`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","on":{"rate_limit":"next_vendor"}}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1","max_input_tokens":2}]}]}}`)
	s.a.SetDefault(fakevendor.Reply{Status: 429})
	resp, out := s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusTooManyRequests, core.LaneFlex)
	if out.Error.Kind != core.ErrRateLimit || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("error %+v, vendor %q", out.Error, resp.Header.Get(core.HeaderVendor))
	}
	rows := s.rows(t, resp.Header.Get(core.HeaderCallID))
	if n := len(rows); n != 3 || rows[0].Lane != core.LaneFlex || rows[0].ErrorKind != core.ErrRateLimit || !rows[1].SkippedForInput() || !rows[2].SkippedForInput() {
		t.Fatalf("rows = %+v", rows)
	}
	if len(s.b.Requests()) != 0 {
		t.Fatalf("fake-b got %d requests", len(s.b.Requests()))
	}
}
