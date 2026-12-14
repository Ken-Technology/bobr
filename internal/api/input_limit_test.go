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
