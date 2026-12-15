// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// longInput is a user message of 2000 bytes: an input estimate of 500 tokens. "Say hi" estimates 2.
var longInput = strings.Repeat("word ", 400)

// noteA is the rows' left_out when fake-a's entry, with max_input_tokens 300, is left out for longInput.
const noteA = "left out for an input of about 500 tokens: fake-a small-1 (max_input_tokens 300)"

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

// TestInputLimitLeavesOutAnEntry: an input over fake-a's max_input_tokens runs on the route without fake-a, streamed
// or not: fake-b answers as the call's one attempt, in its configured tier 1, and the row names fake-a in left_out.
// A short input still goes to fake-a, with no note.
func TestInputLimitLeavesOutAnEntry(t *testing.T) {
	srv, fakeA, fakeB := inputLimitRoute(t, `,"max_input_tokens":300`, "")

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody(longInput, false), core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "" {
		t.Fatalf("status %d vendor %q fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack), body)
	}
	if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Attempt != 1 || rows[0].Vendor != "fake-b" || rows[0].Status != "ok" || rows[0].Tier != 1 || rows[0].LeftOut != noteA {
		t.Fatalf("rows = %+v", rows)
	}

	stream := streamPostWith(t, srv, chatBody(longInput, true))
	if text, _, _ := streamText(t, streamEvents(t, stream)); text == "" || stream.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("stream: text %q, vendor %q", text, stream.Header.Get(core.HeaderVendor))
	}
	if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 2 {
		t.Fatalf("stream: fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
	if rows = routeAttempts(t, srv, stream.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Vendor != "fake-b" || rows[0].LeftOut != noteA {
		t.Fatalf("stream: rows = %+v", rows)
	}

	resp, body = srv.Do(t, "POST", "/v1/chat/completions", chatBody("Say hi", false), core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || len(fakeA.Requests()) != 1 {
		t.Fatalf("short: status %d vendor %q, fake-a got %d requests: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), len(fakeA.Requests()), body)
	}
	if rows = routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].LeftOut != "" {
		t.Fatalf("short: rows = %+v", rows)
	}
}

// TestInputLimitUnsetEndToEnd: with no max_input_tokens, the same long input goes to fake-a, as before, with no note.
func TestInputLimitUnsetEndToEnd(t *testing.T) {
	srv, fakeA, fakeB := inputLimitRoute(t, "", "")
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody(longInput, false), core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderFellBack) == "true" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 0 || len(rows) != 1 || rows[0].LeftOut != "" {
		t.Fatalf("fake-a got %d requests, fake-b %d; rows = %+v", len(fakeA.Requests()), len(fakeB.Requests()), rows)
	}
}

// TestInputLimitNoEntryLeft: when the input is over every entry's max_input_tokens, nothing is sent and the call
// answers 400 context_length with x-should-retry false, streamed or not. Its one row is refused, with no vendor, and
// names both entries.
func TestInputLimitNoEntryLeft(t *testing.T) {
	srv, fakeA, fakeB := inputLimitRoute(t, `,"max_input_tokens":300`, `,"max_input_tokens":400`)
	const note = "left out for an input of about 500 tokens: fake-a small-1 (max_input_tokens 300), fake-b small-1 (max_input_tokens 400)"
	for _, stream := range []bool{false, true} {
		resp := streamPostWith(t, srv, chatBody(longInput, stream))
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"code":"context_length"`) ||
			!strings.Contains(string(body), "about 500 tokens, over every route entry's max_input_tokens") ||
			resp.Header.Get(core.HeaderShouldRetry) != "false" {
			t.Fatalf("stream %v: status %d, x-should-retry %q: %s", stream, resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
		}
		if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 0 {
			t.Fatalf("stream %v: fake-a got %d requests, fake-b %d", stream, len(fakeA.Requests()), len(fakeB.Requests()))
		}
		rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
		if len(rows) != 1 || rows[0].Vendor != "" || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrContextLength || rows[0].LeftOut != note {
			t.Fatalf("stream %v: rows = %+v", stream, rows)
		}
	}
}

// TestInputLimitSensitiveNoteAndMetric: a sensitive operation's row keeps its note, which holds no request text, as
// it keeps no error message; and /metrics counts each entry left out, by vendor and model.
func TestInputLimitSensitiveNoteAndMetric(t *testing.T) {
	srv, _, _ := inputLimitRoute(t, `,"max_input_tokens":300`, "")
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody(longInput, false), core.HeaderOperation, "support.secret")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || !rows[0].Sensitive || rows[0].LeftOut != noteA {
		t.Fatalf("rows = %+v", rows)
	}
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body = srv.Do(t, "GET", "/metrics", "", rolesAs(reader)...)
	if want := `bobr_input_left_out_total{project="demo",model="small-1",vendor="fake-a"} 1` + "\n"; resp.StatusCode != http.StatusOK ||
		!strings.Contains(string(body), want) || strings.Contains(string(body), `bobr_input_left_out_total{project="demo",model="small-1",vendor="fake-b"}`) {
		t.Fatalf("GET /metrics: %d, want %q:\n%s", resp.StatusCode, want, body)
	}
}

// TestInputLimitBudgetHeldBack: a soft budget holds fake-a back behind fake-b, and the input is over fake-a's
// max_input_tokens. The call runs on the route without fake-a, so fake-b's 500 is its answer, as on any route without
// fake-a, and fake-a, which would have taken the call over the budget, is never sent it.
func TestInputLimitBudgetHeldBack(t *testing.T) {
	srv, fakeA, fakeB := budgetSlice(t)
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
	if resp.StatusCode != http.StatusBadGateway || resp.Header.Get(core.HeaderVendor) != "fake-b" || !strings.Contains(string(body), "vendor fake-b: server_error") {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if n := len(fakeA.Requests()); n != 3 {
		t.Fatalf("fake-a got %d requests, want the 3 before the limit", n)
	}
	for _, r := range callRows(t, srv, resp) {
		if r.Vendor != "fake-b" || r.LeftOut == "" {
			t.Fatalf("row %+v: want fake-b's, with fake-a left out", r)
		}
	}
}

// TestInputLimitPoolMember: the first tier is a pool of fake-p1 alone, with max_input_tokens 100 and room for one
// call, which a slow short call takes. A long call leaves fake-p1 out: it neither waits in the pool's queue for
// fake-p1's slot nor goes to it, and fake-b answers at once.
func TestInputLimitPoolMember(t *testing.T) {
	srv := servertest.Start(t)
	p1, b := fakevendor.Start(t), fakevendor.Start(t)
	for name, v := range map[string]*fakevendor.Vendor{"fake-p1": p1, "fake-b": b} {
		srv.MustCLI(t, "vendor", "add", name, "--adapter", "openai", "--base-url", v.URL+"/v1")
		srv.MustCLI(t, "vendor", "key", "set", name, "--value", "sk-"+name)
		v.Key = "sk-" + name
	}
	p1.SetDefault(fakevendor.Reply{Delay: 3 * time.Second})
	srv.MustCLI(t, "set", "model", "pooled-1", "--reason", "pool test", "--spec", `{"types":["chat"],"price":{"input":1,"output":2},"route":[`+
		`{"pool":{"initial":1,"queue_ms":10000},"vendors":[{"vendor":"fake-p1","vendor_model":"m-1","limits":{"concurrency":1},"max_input_tokens":100}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"m-1"}]}]}`)
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "op", "add", "support.pooled", "--group", "support", "--model", "pooled-1")

	slow := make(chan string, 1)
	go func() { slow <- poolCall(srv) }()
	for deadline := time.Now().Add(2 * time.Second); len(p1.Requests()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the slow short call never reached fake-p1")
		}
	}
	start := time.Now()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", strings.Replace(chatBody(longInput, false), "small-1", "pooled-1", 1),
		core.HeaderOperation, "support.pooled")
	took := time.Since(start)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || took > 2*time.Second {
		t.Fatalf("long call: %d vendor %q after %v: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), took, body)
	}
	if s := <-slow; s != "200" || len(p1.Requests()) != 1 || len(b.Requests()) != 1 {
		t.Fatalf("slow call %s; fake-p1 got %d requests, fake-b %d", s, len(p1.Requests()), len(b.Requests()))
	}
}

// TestInputLimitFlexLeftOutGoesOnSync: the input is over the flex entry's max_input_tokens, so the flex run has no
// entry and sends nothing. Like a busy flex, it goes on to sync, which answers.
func TestInputLimitFlexLeftOutGoesOnSync(t *testing.T) {
	s := newFlexSetup(t)
	s.putModel(t, "small-1", flexModelWith(`,"max_input_tokens":2`))
	resp, out := s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	rows := s.rows(t, out.CallID)
	if len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrContextLength ||
		!strings.Contains(rows[0].LeftOut, "fake-a small-1 (max_input_tokens 2)") || rows[1].Status != "ok" || rows[1].Lane != core.LaneSync || rows[1].LeftOut != "" {
		t.Fatalf("rows = %+v", rows)
	}
	if reqs := flexChats(s.a); len(reqs) != 1 || strings.Contains(string(reqs[0].Body), `"service_tier":"flex"`) {
		t.Fatalf("fake-a got %d chat requests, want one on sync", len(reqs))
	}
}

// TestInputLimitSyncLeftOutKeepsFlexError: flex answers 429, so the call goes on to sync, whose every entry the input
// is over. The flex vendor might take the call once it is not busy, so the call answers its rate_limit, not a
// context_length that says not to retry. When the input is over the flex entry too, no lane has an entry: 400
// context_length, and nothing is sent.
func TestInputLimitSyncLeftOutKeepsFlexError(t *testing.T) {
	s := newFlexSetup(t)
	model := func(flex string) string {
		return `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"route":[` +
			`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_input_tokens":2},` +
			`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","on":{"rate_limit":"next_vendor"}` + flex + `}]},` +
			`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1","max_input_tokens":2}]}]}}`
	}
	s.putModel(t, "small-1", model(""))
	s.a.SetDefault(fakevendor.Reply{Status: 429})
	resp, out := s.call(t, "support.reply", 600000)
	if resp.StatusCode != http.StatusTooManyRequests || out.Error.Kind != core.ErrRateLimit || resp.Header.Get(core.HeaderVendor) != "fake-a" ||
		resp.Header.Get(core.HeaderLane) != core.LaneFlex {
		t.Fatalf("answer %d, error %+v, vendor %q, lane %q; want flex's 429 on lane flex", resp.StatusCode, out.Error,
			resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderLane))
	}
	rows := s.rows(t, resp.Header.Get(core.HeaderCallID))
	if n := len(rows); n < 2 || rows[0].Lane != core.LaneFlex || rows[0].ErrorKind != core.ErrRateLimit ||
		rows[n-1].Lane != core.LaneSync || rows[n-1].Status != "refused" || rows[n-1].ErrorKind != core.ErrContextLength || rows[n-1].LeftOut == "" {
		t.Fatalf("rows = %+v", rows)
	}
	if len(s.b.Requests()) != 0 {
		t.Fatalf("fake-b got %d requests", len(s.b.Requests()))
	}

	s.putModel(t, "small-1", model(`,"max_input_tokens":2`))
	seen := len(s.a.Requests())
	resp, out = s.call(t, "support.reply", 600000)
	if resp.StatusCode != http.StatusBadRequest || out.Error.Kind != core.ErrContextLength || resp.Header.Get(core.HeaderShouldRetry) != "false" {
		t.Fatalf("every lane: answer %d, error %+v, x-should-retry %q", resp.StatusCode, out.Error, resp.Header.Get(core.HeaderShouldRetry))
	}
	if len(s.a.Requests()) != seen || len(s.b.Requests()) != 0 {
		t.Fatalf("every lane: fake-a got %d requests, fake-b %d", len(s.a.Requests())-seen, len(s.b.Requests()))
	}
	if lane := resp.Header.Get(core.HeaderLane); lane != core.LaneSync {
		t.Fatalf("every lane: lane %q, want sync, the last row's", lane)
	}
	if rows := s.rows(t, resp.Header.Get(core.HeaderCallID)); len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[1].Lane != core.LaneSync ||
		rows[0].ErrorKind != core.ErrContextLength || rows[1].ErrorKind != core.ErrContextLength {
		t.Fatalf("every lane: rows = %+v", rows)
	}
}

// TestInputLimitSyncLeftOutAfterFlexRefused: the flex lane refuses the call before resolving it, here for the
// call's own privacy requirement, which comes back on every call, so the call goes on to sync. The input is over
// every sync entry the requirement leaves, so the answer is sync's 400 context_length, which tells the caller to
// shorten the input, not flex's privacy refusal. Nothing is sent.
func TestInputLimitSyncLeftOutAfterFlexRefused(t *testing.T) {
	s := newFlexSetup(t)
	s.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch",
		`{"privacy":{"no_training":"account","evidence":"assumed for this test, not proven"}}`, "--reason", "test: no training")
	s.putModel(t, "small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_input_tokens":2},`+
		`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","price":{"input":0.5,"output":1}}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1","max_input_tokens":2}]}]}}`)
	resp, out := s.call(t, "support.reply", 600000, core.HeaderPrivacy, "no-training")
	if resp.StatusCode != http.StatusBadRequest || out.Error.Kind != core.ErrContextLength || resp.Header.Get(core.HeaderShouldRetry) != "false" ||
		resp.Header.Get(core.HeaderLane) != core.LaneSync {
		t.Fatalf("answer %d, error %+v, x-should-retry %q, lane %q; want sync's 400 context_length", resp.StatusCode, out.Error,
			resp.Header.Get(core.HeaderShouldRetry), resp.Header.Get(core.HeaderLane))
	}
	rows := s.rows(t, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrPrivacy ||
		rows[1].Lane != core.LaneSync || rows[1].Status != "refused" || rows[1].ErrorKind != core.ErrContextLength ||
		!strings.Contains(rows[1].LeftOut, "fake-a small-1 (max_input_tokens 2)") {
		t.Fatalf("rows = %+v", rows)
	}
	if n := len(s.a.Requests()) + len(s.b.Requests()); n != 0 {
		t.Fatalf("the vendors got %d requests, want none", n)
	}
}

// TestInputLimitMovesTheSessionPin: a session pinned to fake-a, whose entry takes 300 tokens of input, sends long
// calls: each runs on the route without fake-a, and the first one's server, of fake-b and fake-c sharing tier 1, takes
// the pin. A session's input only grows, so the pin does not stay on an entry it outgrew: every long call after goes to
// that one vendor, and so does a short call.
func TestInputLimitMovesTheSessionPin(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	fakeC := fakevendor.Start(t)
	fakeC.Key = "sk-fake-c"
	srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", fakeC.URL+"/v1")
	srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "sk-fake-c")
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_input_tokens":300}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"},{"vendor":"fake-c","vendor_model":"small-1"}]}]}`)
	call := func(content string) string {
		t.Helper()
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody(content, false), core.HeaderOperation, "support.reply",
			core.HeaderTenant, "acme", core.HeaderSession, "s-1")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d: %s", resp.StatusCode, body)
		}
		return resp.Header.Get(core.HeaderVendor)
	}
	if v := call("Say hi"); v != "fake-a" {
		t.Fatalf("first call served by %q, want fake-a, which the session pins", v)
	}
	first := call(longInput)
	var got []string
	for range 11 {
		got = append(got, call(longInput))
	}
	for i, v := range got {
		if v != first {
			t.Fatalf("long calls served by %s then %v: call %d left the pin", first, got, i+2)
		}
	}
	if v := call("Say hi"); v != first || len(fakeA.Requests()) != 1 || len(fakeB.Requests())+len(fakeC.Requests()) != 13 {
		t.Fatalf("short call after them served by %q, want %s; fake-a got %d requests", v, first, len(fakeA.Requests()))
	}
}
