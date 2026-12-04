// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// attemptsTwoVendors is the slice with fake-b on a fake vendor of its own, as small-1's second tier.
func attemptsTwoVendors(t *testing.T) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/vendor/fake-b",
		`{"spec":{"adapter":"openai","base_url":"`+b.URL+`/v1","key_ref":"fake-b"}}`, core.HeaderReason, "attempts test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put fake-b: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	return srv, a, b
}

// attemptsOf decodes the answer's X-Bobr-Attempts header, and checks it holds no text of the call.
func attemptsOf(t *testing.T, resp *http.Response) []map[string]any {
	t.Helper()
	v := resp.Header.Get(core.HeaderAttempts)
	raw, err := base64.RawURLEncoding.DecodeString(v)
	if v == "" || err != nil {
		t.Fatalf("X-Bobr-Attempts %q: %v", v, err)
	}
	for _, text := range []string{"Say hi", "Hello from the fake vendor", "fake vendor error"} {
		if strings.Contains(string(raw), text) {
			t.Fatalf("the attempts hold %q: %s", text, raw)
		}
	}
	var out []map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("X-Bobr-Attempts is not a JSON array: %s", raw)
	}
	return out
}

// attemptsTotal reads the answer's X-Bobr-Attempts-Total header.
func attemptsTotal(t *testing.T, resp *http.Response) int {
	t.Helper()
	n, err := strconv.Atoi(resp.Header.Get(core.HeaderAttemptsTotal))
	if err != nil {
		t.Fatalf("X-Bobr-Attempts-Total %q: %v", resp.Header.Get(core.HeaderAttemptsTotal), err)
	}
	return n
}

// wantAttempt checks the fields of one decoded attempt that the tests set apart: an error kind of "" must be
// absent, and an HTTP status of 0 is not checked.
func wantAttempt(t *testing.T, got map[string]any, n int, vendor, status, kind string, httpStatus int) {
	t.Helper()
	var wantKind any
	if kind != "" {
		wantKind = kind
	}
	if got["attempt"] != float64(n) || got["vendor"] != vendor || got["status"] != status || got["error_kind"] != wantKind ||
		httpStatus != 0 && got["http_status"] != float64(httpStatus) {
		t.Fatalf("attempt %d = %v, want %s %s %q %d", n, got, vendor, status, kind, httpStatus)
	}
}

// A first vendor that fails and a second that answers: both attempts, in order, on the chat answer and on the
// native one, where the header is the body's attempts. No header without the request header.
func TestAttemptsHeaderFallback(t *testing.T) {
	srv, a, _ := attemptsTwoVendors(t)
	a.Script(fakevendor.Reply{Status: 500})
	resp, body := chat(t, srv, sayHi, core.HeaderAttempts, "1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, body)
	}
	got := attemptsOf(t, resp)
	if len(got) != 2 || got[0]["fell_back"] != false || got[1]["fell_back"] != true || got[1]["cost_usd"].(float64) <= 0 {
		t.Fatalf("attempts = %v", got)
	}
	wantAttempt(t, got[0], 1, "fake-a", "error", string(core.ErrServer), 500)
	wantAttempt(t, got[1], 2, "fake-b", "ok", "", 0)
	if n := attemptsTotal(t, resp); n != 2 {
		t.Fatalf("X-Bobr-Attempts-Total = %d, want 2", n)
	}

	a.Script(fakevendor.Reply{Status: 500})
	resp, body = srv.Do(t, "POST", "/v1/calls",
		`{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]}}`,
		core.HeaderAttempts, "1")
	var native struct {
		Attempts []map[string]any `json:"attempts"`
	}
	if err := json.Unmarshal(body, &native); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("native: %d %s", resp.StatusCode, body)
	}
	if got := attemptsOf(t, resp); len(got) != 2 || !reflect.DeepEqual(got, native.Attempts) {
		t.Fatalf("header %v, body %v", got, native.Attempts)
	}

	resp, body = chat(t, srv, sayHi)
	if resp.StatusCode != http.StatusOK || resp.Header.Values(core.HeaderAttempts) != nil ||
		resp.Header.Values(core.HeaderAttemptsTotal) != nil {
		t.Fatalf("without the request header: %d %v %s", resp.StatusCode, resp.Header, body)
	}
}

func TestAttemptsHeaderEmbeddings(t *testing.T) {
	srv, _ := embedSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-1","input":"a text"}`,
		core.HeaderOperation, "docs.embed", core.HeaderAttempts, "1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	got := attemptsOf(t, resp)
	if len(got) != 1 {
		t.Fatalf("attempts = %v", got)
	}
	wantAttempt(t, got[0], 1, "fake-a", "ok", "", 0)
}

// An error answer carries every attempt: a 429 after every vendor, and a call refused before any vendor.
func TestAttemptsHeaderOnErrors(t *testing.T) {
	srv, a, b := attemptsTwoVendors(t)
	a.Script(fakevendor.Reply{Status: 429})
	b.Script(fakevendor.Reply{Status: 429})
	resp, body := chat(t, srv, sayHi, core.HeaderAttempts, "1")
	wantOpenAIError(t, resp, body, http.StatusTooManyRequests, "rate_limit", "")
	got := attemptsOf(t, resp)
	if len(got) != 2 {
		t.Fatalf("attempts = %v", got)
	}
	wantAttempt(t, got[0], 1, "fake-a", "error", string(core.ErrRateLimit), 429)
	wantAttempt(t, got[1], 2, "fake-b", "error", string(core.ErrRateLimit), 429)

	resp, body = chat(t, srv, `{"model":"small-9","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.nope", core.HeaderAttempts, "1")
	wantOpenAIError(t, resp, body, http.StatusNotFound, "not_found", "")
	got = attemptsOf(t, resp)
	if len(got) != 1 {
		t.Fatalf("refused: attempts = %v", got)
	}
	wantAttempt(t, got[0], 1, "", "refused", string(core.ErrBadRequest), 0)
}

// Any value but 1 is refused before a vendor is asked, and the refusal lists no attempts.
func TestAttemptsHeaderBadValue(t *testing.T) {
	srv, fv := slice(t)
	for path, call := range map[string]string{
		"/v1/chat/completions": sayHi,
		"/v1/calls":            `{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}}`,
	} {
		resp, body := srv.Do(t, "POST", path, call, core.HeaderOperation, "support.reply", core.HeaderAttempts, "yes")
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "X-Bobr-Attempts must be 1") ||
			resp.Header.Values(core.HeaderAttempts) != nil || resp.Header.Values(core.HeaderAttemptsTotal) != nil ||
			resp.Header.Get(core.HeaderCallID) == "" {
			t.Fatalf("%s: %d %v %s", path, resp.StatusCode, resp.Header, body)
		}
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
}

// TestAttemptsHeaderCapped: a call that answers on its eighth vendor, after seven 429s, has more attempts than
// fit in the header's 2048 bytes. The header keeps the newest that fit, the answering one last, the count header
// says 8, and every answer header together stays under the 4 KiB a proxy such as nginx holds by default.
func TestAttemptsHeaderCapped(t *testing.T) {
	srv, fv := slice(t)
	const n = 8
	tiers := `{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}`
	for i := 2; i <= n; i++ {
		name := "spare-" + strconv.Itoa(i)
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/vendor/"+name,
			`{"spec":{"adapter":"openai","base_url":"`+fv.URL+`/v1","key_ref":"`+name+`"}}`, core.HeaderReason, "attempts test")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("put %s: %d %s", name, resp.StatusCode, body)
		}
		srv.MustCLI(t, "vendor", "key", "set", name, "--value", fv.Key) // one fake vendor serves them all
		tiers += `,{"vendors":[{"vendor":"` + name + `","vendor_model":"small-1"}]}`
	}
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1",
		`{"spec":{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
			tiers+`]}}`, core.HeaderReason, "attempts test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put small-1: %d %s", resp.StatusCode, body)
	}
	for range n - 1 {
		fv.Script(fakevendor.Reply{Status: 429})
	}

	resp, body = chat(t, srv, sayHi, core.HeaderAttempts, "1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "spare-8" {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, body)
	}
	if v := resp.Header.Get(core.HeaderAttempts); len(v) > 2048 {
		t.Fatalf("X-Bobr-Attempts is %d bytes, over 2048", len(v))
	}
	got := attemptsOf(t, resp)
	if len(got) == 0 || len(got) >= n {
		t.Fatalf("the header lists %d attempts, want fewer than %d and at least 1", len(got), n)
	}
	for i, a := range got { // the newest, in order
		k := n - len(got) + 1 + i
		wantKind, status, vendor := string(core.ErrRateLimit), "error", "spare-"+strconv.Itoa(k)
		if k == n {
			wantKind, status = "", "ok"
		}
		wantAttempt(t, a, k, vendor, status, wantKind, 0)
	}
	if total := attemptsTotal(t, resp); total != n {
		t.Fatalf("X-Bobr-Attempts-Total = %d, want %d", total, n)
	}
	size := len("HTTP/1.1 200 OK\r\n\r\n")
	for name, values := range resp.Header {
		for _, v := range values {
			size += len(name) + len(": ") + len(v) + len("\r\n")
		}
	}
	if size >= 4096 {
		t.Fatalf("the answer's headers take %d bytes, over 4 KiB: %v", size, resp.Header)
	}
}

// A stream that begins carries neither attempts header, even after a fallback. A streamed call whose vendors all
// fail before the first chunk answers as an error that is not streamed, with every attempt.
func TestAttemptsHeaderStreams(t *testing.T) {
	srv, fakeA, fakeB := streamTwoVendors(t)
	fakeA.Script(fakevendor.Reply{Status: 500})
	resp := streamPostWith(t, srv, streamSayHi, core.HeaderAttempts, "1")
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get(core.HeaderFellBack) != "true" || resp.Header.Values(core.HeaderAttempts) != nil ||
		resp.Header.Values(core.HeaderAttemptsTotal) != nil {
		t.Fatalf("stream: %d %v %s", resp.StatusCode, resp.Header, b)
	}

	fakeA.Script(fakevendor.Reply{Status: 500})
	fakeB.Script(fakevendor.Reply{Status: 500})
	resp = streamPostWith(t, srv, streamSayHi, core.HeaderAttempts, "1")
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway || resp.Header.Get("Content-Type") == "text/event-stream" {
		t.Fatalf("failed stream: %d %v %s", resp.StatusCode, resp.Header, b)
	}
	got := attemptsOf(t, resp)
	if len(got) != 2 || attemptsTotal(t, resp) != 2 {
		t.Fatalf("attempts = %v", got)
	}
	wantAttempt(t, got[0], 1, "fake-a", "error", string(core.ErrServer), 500)
	wantAttempt(t, got[1], 2, "fake-b", "error", string(core.ErrServer), 500)
}
