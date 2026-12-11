// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// reserveRoute routes small-1 to fake-a, then fake-b in a last tier, keeping reserve (a JSON number, or "" for
// none) of each call's deadline for fake-b.
func reserveRoute(t *testing.T, reserve string) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv, fakeA, fakeB := routeTwoVendors(t)
	field := ""
	if reserve != "" {
		field = `"reserve_ms":` + reserve + `,`
	}
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},`+
		field+`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	return srv, fakeA, fakeB
}

// TestReserveCutsTheSlowFirstTier is the slow-first, reliable-last route: a deadline of 1 s with 300 ms kept for
// the last tier. The slow first tier is cut at about 700 ms, its row says why, and the last tier answers 200
// within the deadline.
func TestReserveCutsTheSlowFirstTier(t *testing.T) {
	srv, fakeA, fakeB := reserveRoute(t, "300")
	fakeA.Script(fakevendor.Reply{Delay: 1500 * time.Millisecond})

	start := time.Now()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply", core.HeaderDeadline, "1000")
	took := time.Since(start)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if took >= time.Second || len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 1 {
		t.Fatalf("took %v; fake-a got %d requests, fake-b %d", took, len(fakeA.Requests()), len(fakeB.Requests()))
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 {
		t.Fatalf("attempts = %+v", rows)
	}
	a, b := rows[0], rows[1]
	if a.Vendor != "fake-a" || a.Status != "error" || a.ErrorKind != core.ErrTimeout || !strings.Contains(a.ErrorMessage, "reserve_ms") ||
		a.LatencyMS < 500 || a.LatencyMS > 900 {
		t.Fatalf("first attempt = %+v", a)
	}
	if b.Vendor != "fake-b" || b.Status != "ok" || b.Tier != 1 {
		t.Fatalf("second attempt = %+v", b)
	}
}

// TestReserveCutsAStreamOnlyBeforeItsFirstChunk: a stream with no content by the deadline less the reserve is cut
// and the last tier streams the answer; a stream that started before then runs to its end past it.
func TestReserveCutsAStreamOnlyBeforeItsFirstChunk(t *testing.T) {
	srv, fakeA, _ := reserveRoute(t, "1500")
	fakeA.Script(fakevendor.Reply{Delay: 1500 * time.Millisecond})
	resp := streamPostWith(t, srv, streamSayHi, core.HeaderDeadline, "2000")
	events := streamEvents(t, resp)
	if text, _, _ := streamText(t, events); text == "" || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 || rows[0].ErrorKind != core.ErrTimeout || !strings.Contains(rows[0].ErrorMessage, "reserve_ms") || rows[1].Status != "ok" {
		t.Fatalf("rows = %+v", rows)
	}

	// Five pieces 200 ms apart: the last comes 800 ms after the first, well past the reserve's 500 ms.
	fakeA.Script(fakevendor.Reply{Text: "one two three four five", Stream: &fakevendor.StreamReply{Gap: 200 * time.Millisecond}})
	resp = streamPostWith(t, srv, streamSayHi, core.HeaderDeadline, "2000")
	events = streamEvents(t, resp)
	if text, _, _ := streamText(t, events); text != "one two three four five" || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("vendor %q, events %q", resp.Header.Get(core.HeaderVendor), events)
	}
	if row := oneRow(t, srv, resp); row.Status != "ok" || row.LatencyMS < 700 {
		t.Fatalf("row = %+v", row)
	}
}

// TestReserveHeader: X-Bobr-Reserve-Ms overrides the model's reserve_ms for one call, on the OpenAI, Anthropic and
// native routes, and with no deadline nothing is kept. A reserve as long as the deadline skips the first tier at
// once: its row says so and fake-a gets nothing.
func TestReserveHeader(t *testing.T) {
	srv, fakeA, _ := reserveRoute(t, "600000")
	const chatBody = `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`
	const msgBody = `{"model":"small-1","max_tokens":50,"messages":[{"role":"user","content":"Say hi"}]}`
	for _, c := range []struct {
		name, path, body string
		header           []string
		vendor           string
	}{
		{"registry reserve", "/v1/chat/completions", chatBody, []string{core.HeaderDeadline, "5000"}, "fake-b"},
		{"no deadline", "/v1/chat/completions", chatBody, nil, "fake-a"},
		{"header turns it off", "/v1/chat/completions", chatBody, []string{core.HeaderDeadline, "5000", core.HeaderReserve, "0"}, "fake-a"},
		{"header shorter", "/v1/chat/completions", chatBody, []string{core.HeaderDeadline, "5000", core.HeaderReserve, "100"}, "fake-a"},
		{"anthropic", "/v1/messages", msgBody, []string{core.HeaderDeadline, "5000", core.HeaderReserve, "0"}, "fake-a"},
		{"native", "/v1/calls", nativeBody("support.reply", "", ""), []string{core.HeaderDeadline, "5000", core.HeaderReserve, "0"}, "fake-a"},
		{"native registry reserve", "/v1/calls", nativeBody("support.reply", `,"deadline_ms":5000`, ""), nil, "fake-b"},
	} {
		before := len(fakeA.Requests())
		resp, body := srv.Do(t, "POST", c.path, c.body, append([]string{core.HeaderOperation, "support.reply"}, c.header...)...)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != c.vendor {
			t.Fatalf("%s: status %d vendor %q: %s", c.name, resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
		}
		if c.vendor == "fake-b" {
			rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
			if len(rows) != 2 || len(fakeA.Requests()) != before || rows[0].ErrorKind != core.ErrTimeout ||
				!strings.Contains(rows[0].ErrorMessage, "skipped") {
				t.Fatalf("%s: rows = %+v", c.name, rows)
			}
		}
	}

	srv, fakeA, _ = reserveRoute(t, "")
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody,
		core.HeaderOperation, "support.reply", core.HeaderDeadline, "5000", core.HeaderReserve, "5000")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || len(fakeA.Requests()) != 0 {
		t.Fatalf("header with no registry reserve: status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	for _, bad := range []string{"abc", "-1", "600001", "1.5"} {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody, core.HeaderOperation, "support.reply", core.HeaderReserve, bad)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "X-Bobr-Reserve-Ms must be a whole number from 0 to 600000") {
			t.Fatalf("reserve %q: status %d: %s", bad, resp.StatusCode, body)
		}
	}
}

// TestReserveSkipRowIsRefused: an entry the reserve skipped never reached its vendor, so its row is refused, not a
// sent error, and a calls budget counts it as no call to that vendor.
func TestReserveSkipRowIsRefused(t *testing.T) {
	srv, fakeA, fakeB := reserveRoute(t, "")
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply", core.HeaderDeadline, "5000", core.HeaderReserve, "5000")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 1 {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 {
		t.Fatalf("attempts = %+v", rows)
	}
	skipped, calls := rows[0], core.BudgetSpec{Metric: core.BudgetCalls}
	if skipped.Vendor != "fake-a" || skipped.Status != "refused" || skipped.ErrorKind != core.ErrTimeout ||
		!strings.Contains(skipped.ErrorMessage, "skipped") {
		t.Fatalf("skipped row = %+v", skipped)
	}
	if n := calls.RowAmount(skipped); n != 0 {
		t.Fatalf("a calls budget counts the skipped attempt as %v calls to fake-a", n)
	}
	if n := calls.RowAmount(rows[1]); rows[1].Status != "ok" || n != 1 {
		t.Fatalf("answered row = %+v, counted %v", rows[1], n)
	}
}

// TestReserveMessageOnASensitiveRow: a sensitive operation's rows keep no error message, but a reserve skip or cut
// keeps bobr's fixed text, which holds nothing of the call: without it the row reads as the vendor's own timeout.
func TestReserveMessageOnASensitiveRow(t *testing.T) {
	srv, fakeA, _ := reserveRoute(t, "")
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	const chatBody = `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`
	fakeA.Script(fakevendor.Reply{Delay: 1500 * time.Millisecond})
	for _, c := range []struct {
		name, reserve, deadline, message string
	}{
		{"skipped", "5000", "5000", "skipped"},
		{"cut", "300", "1000", "cut short"},
	} {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody,
			core.HeaderOperation, "support.secret", core.HeaderDeadline, c.deadline, core.HeaderReserve, c.reserve)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
			t.Fatalf("%s: status %d vendor %q: %s", c.name, resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
		}
		rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
		if len(rows) != 2 || !rows[0].Sensitive || rows[0].Vendor != "fake-a" || rows[0].ErrorKind != core.ErrTimeout ||
			!strings.Contains(rows[0].ErrorMessage, "reserve_ms") || !strings.Contains(rows[0].ErrorMessage, c.message) {
			t.Fatalf("%s: rows = %+v", c.name, rows)
		}
	}
}

// TestReserveNotFromABatchDeadline: a deadline batch execution set on a row (SetBatchDeadline) is bobr's own bound,
// not the caller's, so the route keeps no reserve from it. The same deadline set as a caller's skips fake-a.
func TestReserveNotFromABatchDeadline(t *testing.T) {
	srv, fakeA, _ := reserveRoute(t, "600000")
	a := api.New(srv.Parts)
	input := func() api.CallInput {
		return api.CallInput{Principal: core.Principal{Project: "demo", Name: "admin", Kind: "key", Role: core.RoleCall},
			Operation: "support.reply", Request: &core.Request{Messages: []core.Message{{Role: core.RoleUser,
				Content: []core.ContentPart{{Type: core.PartText, Text: "Say hi"}}}}}}
	}
	batch := input()
	batch.SetBatchDeadline(5000)
	if res := a.Call(context.Background(), batch); res.Err != nil || res.Vendor != "fake-a" || len(res.Rows) != 1 || len(fakeA.Requests()) != 1 {
		t.Fatalf("batch deadline: err %v, vendor %q, rows %+v", res.Err, res.Vendor, res.Rows)
	}
	caller := input()
	caller.DeadlineMS = 5000
	if res := a.Call(context.Background(), caller); res.Err != nil || res.Vendor != "fake-b" || len(fakeA.Requests()) != 1 {
		t.Fatalf("caller's deadline: err %v, vendor %q, rows %+v", res.Err, res.Vendor, res.Rows)
	}
}

// TestReserveNeedsTwoTiers: a model whose route has one tier refuses reserve_ms when it is written.
func TestReserveNeedsTwoTiers(t *testing.T) {
	srv, _, _ := routeTwoVendors(t)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":["chat"],"reserve_ms":3000,"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},{"vendor":"fake-b","vendor_model":"small-1"}]}]}}`, core.HeaderReason, "reserve test")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "reserve_ms: needs a route of at least two tiers") {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
}
