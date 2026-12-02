// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"reflect"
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
	if resp.StatusCode != http.StatusOK || resp.Header.Values(core.HeaderAttempts) != nil {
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
			resp.Header.Values(core.HeaderAttempts) != nil || resp.Header.Get(core.HeaderCallID) == "" {
			t.Fatalf("%s: %d %v %s", path, resp.StatusCode, resp.Header, body)
		}
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
}
