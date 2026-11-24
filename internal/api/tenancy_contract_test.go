// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// tenancyKey creates a key with role and returns it.
func tenancyKey(t *testing.T, srv *servertest.Server, name string, role core.Role4Key) string {
	t.Helper()
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", name, "--role", string(role), "--json")), &created); err != nil || created.Key == "" {
		t.Fatalf("key create %s: %v", name, err)
	}
	return created.Key
}

// Every tenancy route answers 404 not_found "<pattern> is not built yet" until its task merges, and the two read
// routes refuse a call key.
func TestTenancyRoutesNotBuilt(t *testing.T) {
	srv := servertest.Start(t)
	call := "Bearer " + tenancyKey(t, srv, "app-1", core.RoleCall)
	routes := []struct {
		pattern string
		role    core.Role4Key
	}{
		{"PUT /admin/v1/tenants/{tenant}/keys/{vendor}", core.RoleCall},
		{"PATCH /admin/v1/tenants/{tenant}/keys/{vendor}", core.RoleCall},
		{"DELETE /admin/v1/tenants/{tenant}/keys/{vendor}", core.RoleCall},
		{"GET /admin/v1/tenants/{tenant}/keys", core.RoleCall},
		{"GET /admin/v1/tenant-keys", core.RoleRead},
		{"PUT /admin/v1/picks", core.RoleCall},
		{"DELETE /admin/v1/picks", core.RoleCall},
		{"GET /admin/v1/picks", core.RoleCall},
	}
	fill := strings.NewReplacer("{tenant}", "acme", "{vendor}", "fake-a")
	for _, rt := range routes {
		method, path, _ := strings.Cut(rt.pattern, " ")
		body := ""
		if method == http.MethodPut || method == http.MethodPatch {
			body = "{}"
		}
		resp, got := srv.Do(t, method, fill.Replace(path), body, core.HeaderReason, "r")
		wantError(t, resp, got, http.StatusNotFound, "not_found", rt.pattern+" is not built yet")

		resp, got = srv.Do(t, method, fill.Replace(path), body, "Authorization", call, core.HeaderReason, "r")
		if rt.role == core.RoleCall {
			wantError(t, resp, got, http.StatusNotFound, "not_found", rt.pattern+" is not built yet")
		} else {
			wantError(t, resp, got, http.StatusForbidden, "forbidden", "")
		}
	}
	if n := len(api.New(srv.Parts).Routes()); n < len(routes) {
		t.Fatalf("the route table has %d routes", n)
	}
}

// refusingResolver answers every call with the refusal it holds.
type refusingResolver struct {
	core.Resolver
	rf *atomic.Pointer[core.Refusal]
}

func (x refusingResolver) Resolve(context.Context, *core.Snapshot, core.ResolveInput) (*core.Resolved, error) {
	return nil, x.rf.Load()
}

// A *core.Refusal from the resolver is answered with its status and code in each call format, with one refused
// row of its kind, and nothing goes to a vendor.
func TestRefusalAnswered(t *testing.T) {
	var rf atomic.Pointer[core.Refusal]
	rf.Store(&core.Refusal{Status: http.StatusBadRequest, Code: core.CodePickNotAllowed, Kind: core.ErrBadRequest, Message: "m"})
	srv := servertest.Start(t, func(p *api.Parts) { p.Resolver = refusingResolver{p.Resolver, &rf} })
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)

	chat := `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`
	messages := `{"model":"small-1","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`
	native := `{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}}`
	oneRow := func(name string, resp *http.Response) {
		t.Helper()
		if resp.Header.Get(core.HeaderShouldRetry) != "false" {
			t.Errorf("%s: x-should-retry %q", name, resp.Header.Get(core.HeaderShouldRetry))
		}
		srv.Settle(t)
		rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{CallID: resp.Header.Get(core.HeaderCallID)})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrBadRequest || rows[0].Vendor != "" {
			t.Errorf("%s: rows = %+v, want one refused row of kind bad_request", name, rows)
		}
	}

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chat, core.HeaderOperation, "support.reply")
	if v := decode(t, body); resp.StatusCode != http.StatusBadRequest || at(v, "error", "code") != core.CodePickNotAllowed ||
		at(v, "error", "type") != "invalid_request_error" || at(v, "error", "message") != "m" {
		t.Errorf("chat: %d %s", resp.StatusCode, body)
	}
	oneRow("chat", resp)

	resp, body = srv.Do(t, "POST", "/v1/chat/completions", strings.Replace(chat, `"messages"`, `"stream":true,"messages"`, 1),
		core.HeaderOperation, "support.reply")
	if v := decode(t, body); resp.StatusCode != http.StatusBadRequest || at(v, "error", "code") != core.CodePickNotAllowed {
		t.Errorf("chat stream: %d %s", resp.StatusCode, body)
	}
	oneRow("chat stream", resp)

	resp, body = srv.Do(t, "POST", "/v1/messages", messages, core.HeaderOperation, "support.reply")
	if v := decode(t, body); resp.StatusCode != http.StatusBadRequest || v["type"] != "error" ||
		at(v, "error", "type") != "invalid_request_error" || at(v, "error", "message") != "m" {
		t.Errorf("messages: %d %s", resp.StatusCode, body)
	}
	oneRow("messages", resp)

	resp, body = srv.Do(t, "POST", "/v1/calls", native)
	if v := decode(t, body); resp.StatusCode != http.StatusBadRequest || at(v, "error", "code") != core.CodePickNotAllowed ||
		at(v, "error", "kind") != string(core.ErrBadRequest) || at(v, "error", "message") != "m" {
		t.Errorf("native: %d %s", resp.StatusCode, body)
	}
	oneRow("native", resp)

	rf.Store(&core.Refusal{Status: http.StatusForbidden, Code: "forbidden", Kind: core.ErrBadRequest, Message: "not this tenant"})
	resp, body = srv.Do(t, "POST", "/v1/calls", native)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "not this tenant")
	oneRow("native 403", resp)
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", chat, core.HeaderOperation, "support.reply")
	if v := decode(t, body); resp.StatusCode != http.StatusForbidden || at(v, "error", "code") != "forbidden" {
		t.Errorf("chat 403: %d %s", resp.StatusCode, body)
	}
	oneRow("chat 403", resp)

	if n := len(fakeA.Requests()) + len(fakeB.Requests()); n != 0 {
		t.Fatalf("the fake vendors received %d requests, want none", n)
	}
}

// An override whose privacy asks for nothing ({}) never lifts an operation's requirement: the override's tenant is
// held to it like any other, and nothing reaches the vendor that does not meet it. fake-b is the one vendor that
// meets zdr, so the requirement may be written.
func TestEmptyPrivacyKeepsRequirement(t *testing.T) {
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"privacy":{"zdr":"account","evidence":"test DPA"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"privacy":{"zdr":true}}}`, "--reason", "r")
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/override/lift-t1",
		`{"spec":{"tenant":"t1","operation":"support.reply","settings":{"privacy":{}}}}`, core.HeaderReason, "r")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put override: %d %s", resp.StatusCode, body)
	}
	chat := `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`
	for _, tenant := range []string{"t1", "t2"} {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", chat, core.HeaderOperation, "support.reply", core.HeaderTenant, tenant)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderPrivacy) != "zdr" {
			t.Errorf("tenant %s: %d %v %s", tenant, resp.StatusCode, resp.Header, body)
		}
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("fake-a received %d requests, want none", n)
	}
}

// A call that uses none of the tenancy features answers as before: the wrapper is transparent, and the call's
// config hash is the registry's own.
func TestPlainCallUnchanged(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, "support.reply", core.HeaderTenant, "acme")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-1" || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("chat: %d %s=%q %s=%q: %s", resp.StatusCode, core.HeaderModel, resp.Header.Get(core.HeaderModel),
			core.HeaderVendor, resp.Header.Get(core.HeaderVendor), body)
	}
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{CallID: resp.Header.Get(core.HeaderCallID)})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Status != "ok" || rows[0].Payer != core.PayerOperator || rows[0].TenantKeyID != "" ||
		rows[0].Privacy != "" || rows[0].PrivacyMet || rows[0].Picked != "" || len(rows[0].ConfigHash) != 16 {
		t.Fatalf("rows = %+v", rows)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply&tenant=acme", "")
	var resolved core.Resolved
	if err := json.Unmarshal(body, &resolved); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("resolve: %d %v %s", resp.StatusCode, err, body)
	}
	if resolved.ConfigHash != rows[0].ConfigHash {
		t.Errorf("resolve config_hash %s, the call row's %s", resolved.ConfigHash, rows[0].ConfigHash)
	}
	for _, key := range []string{`"privacy"`, `"picked"`, `"dropped"`, `"credential"`, `"send"`} {
		if strings.Contains(string(body), key) {
			t.Errorf("resolve answers %s for a plain call: %s", key, body)
		}
	}

	// No resolver wrapper of another workstream on main changes a plain call's answer, so the hash is the
	// registry's own, from ResolveFrom.
	snap, err := srv.Store.LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "support.reply", Type: core.TypeChat, Tenant: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	if got := registry.ConfigHash(plain); got != rows[0].ConfigHash || plain.ConfigHash != got {
		t.Errorf("ResolveFrom config hash %s (%s), the call row's %s", got, plain.ConfigHash, rows[0].ConfigHash)
	}
}
