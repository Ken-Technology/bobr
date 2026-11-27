// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// keyedPinSlice is the slice with tenant acme's fallback-mode key for fake-a: acme's support.reply route is fake-a on
// acme's key, then the operator's fake-a, then fake-b.
func keyedPinSlice(t *testing.T) (srv *servertest.Server, fakeA, fakeB *fakevendor.Vendor) {
	t.Helper()
	srv = servertest.Start(t)
	fakeA, fakeB = fakevendor.Start(t), fakevendor.Start(t)
	fakeA.Keys = []string{"acme-key-1"}
	srv.RegisterSlice(t, fakeA, fakeB)
	putTenantKey(t, srv, "acme", "fake-a", acmeKeyID, "acme-key-1", core.KeyModeFallback)
	return srv, fakeA, fakeB
}

// keyedPinCall sends chat call n on support.reply for tenant in session and wants 200.
func keyedPinCall(t *testing.T, srv *servertest.Server, tenant, session string, n int) *http.Response {
	t.Helper()
	chat := fmt.Sprintf(`{"model":"small-1","messages":[{"role":"user","content":"Where is my order? (call %d)"}]}`, n)
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chat,
		core.HeaderOperation, "support.reply", core.HeaderTenant, tenant, core.HeaderSession, session)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call %d for %s: %d %s", n, tenant, resp.StatusCode, body)
	}
	return resp
}

// authsSince is the Authorization header of each request v received after its first n.
func authsSince(v *fakevendor.Vendor, n int) []string {
	var out []string
	for _, r := range v.Requests()[n:] {
		out = append(out, r.Header.Get("Authorization"))
	}
	return out
}

// TestSessionPinKeepsTenantKeyFirst: acme's key fails once in a session and the operator's key serves that call.
// The session's next calls still go to acme's key first, and acme pays for them.
func TestSessionPinKeepsTenantKeyFirst(t *testing.T) {
	srv, fakeA, _ := keyedPinSlice(t)
	fakeA.Script(fakevendor.Reply{Status: http.StatusInternalServerError}) // the first request: on acme's key

	resp := keyedPinCall(t, srv, "acme", "sess-pin-1", 1)
	if got := authsSince(fakeA, 0); fmt.Sprint(got) != "[Bearer acme-key-1 Bearer sk-fake-a]" {
		t.Fatalf("call 1: fake-a got %v, want acme's key, then the operator's", got)
	}
	if resp.Header.Get(core.HeaderPayer) != core.PayerOperator || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("call 1: %s %q, %s %q", core.HeaderPayer, resp.Header.Get(core.HeaderPayer),
			core.HeaderFellBack, resp.Header.Get(core.HeaderFellBack))
	}

	for n := 2; n <= 4; n++ {
		before := len(fakeA.Requests())
		resp := keyedPinCall(t, srv, "acme", "sess-pin-1", n)
		if got := authsSince(fakeA, before); fmt.Sprint(got) != "[Bearer acme-key-1]" {
			t.Errorf("call %d: fake-a got %v, want acme's key only", n, got)
		}
		if resp.Header.Get(core.HeaderPayer) != core.PayerTenant || resp.Header.Get(core.HeaderFellBack) != "" {
			t.Errorf("call %d: %s %q, %s %q, want tenant and none", n, core.HeaderPayer, resp.Header.Get(core.HeaderPayer),
				core.HeaderFellBack, resp.Header.Get(core.HeaderFellBack))
		}
	}
}

// TestSessionPinPerTenant: t1, with no key, gets its session pinned on the operator's fake-b. acme, in a session with
// the same id, still runs on its own key, and t1's pin holds.
func TestSessionPinPerTenant(t *testing.T) {
	srv, fakeA, fakeB := keyedPinSlice(t)
	fakeA.Script(fakevendor.Reply{Status: http.StatusInternalServerError}) // t1's first request, on the operator's fake-a

	resp := keyedPinCall(t, srv, "t1", "shared", 1)
	if resp.Header.Get(core.HeaderVendor) != "fake-b" || len(fakeB.Requests()) != 1 {
		t.Fatalf("t1, call 1: served by %q, fake-b got %d requests", resp.Header.Get(core.HeaderVendor), len(fakeB.Requests()))
	}

	before := len(fakeA.Requests())
	resp = keyedPinCall(t, srv, "acme", "shared", 2)
	if got := authsSince(fakeA, before); fmt.Sprint(got) != "[Bearer acme-key-1]" || len(fakeB.Requests()) != 1 {
		t.Fatalf("acme: fake-a got %v, fake-b %d requests; want acme's key only, first", got, len(fakeB.Requests()))
	}
	if resp.Header.Get(core.HeaderPayer) != core.PayerTenant {
		t.Fatalf("acme: %s %q, want tenant", core.HeaderPayer, resp.Header.Get(core.HeaderPayer))
	}

	if resp = keyedPinCall(t, srv, "t1", "shared", 3); resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("t1, call 3: served by %q, want its pin, fake-b", resp.Header.Get(core.HeaderVendor))
	}
}
