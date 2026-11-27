// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// acmeKeyID is the id of tenant acme's key for fake-a in these tests.
const acmeKeyID = "tk_01jabcdefghjkmnpqrstvwxyz0"

// keyRoutingOpen reports whether the call path opens tenant keys (task 03): only then does the key step put a call
// on a tenant key rather than refuse it.
func keyRoutingOpen() bool {
	payer, _ := core.PayerOf(core.RouteVendor{Credential: "tk_probe"})
	return payer == core.PayerTenant
}

// putTenantKey stores tenant's live key for vendor with id, sealed as task 07 seals it so the call path can open
// it, and reloads the snapshot. A test does not need the tenant key routes for it.
func putTenantKey(t *testing.T, srv *servertest.Server, tenant, vendor, id, secret string, mode core.TenantKeyMode) {
	t.Helper()
	sealed, err := srv.Parts.TenantKeyBox.Seal([]byte(secret), secretbox.TenantKeyAAD(srv.Project, tenant, vendor, id))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := srv.Store.Pool().Exec(ctx, `INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, mode, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, 'unverified', $7, 'test')`, id, srv.Project, tenant, vendor, sealed, secret[len(secret)-4:], string(mode)); err != nil {
		t.Fatal(err)
	}
	refreshSnapshot(t, srv)
}

func refreshSnapshot(t *testing.T, srv *servertest.Server) {
	t.Helper()
	if err := srv.Parts.Registry.Refresh(context.Background(), srv.Project); err != nil {
		t.Fatal(err)
	}
}

// resolveFor answers GET /admin/v1/resolve for support.reply and tenant, and the decoded config when it is 200.
func resolveFor(t *testing.T, srv *servertest.Server, tenant string) (*http.Response, []byte, *core.Resolved) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply&tenant="+tenant, "")
	if resp.StatusCode != http.StatusOK {
		return resp, body, nil
	}
	var res core.Resolved
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("resolve: %v: %s", err, body)
	}
	return resp, body, &res
}

// routeOf is each tier's entries as vendor/credential.
func routeOf(res *core.Resolved) [][]string {
	out := [][]string{}
	for _, tier := range res.Model.Route {
		var names []string
		for _, rv := range tier.Vendors {
			names = append(names, rv.Vendor+"/"+rv.Credential)
		}
		out = append(out, names)
	}
	return out
}

func sameRoute(got, want [][]string) bool {
	b1, _ := json.Marshal(got)
	b2, _ := json.Marshal(want)
	return string(b1) == string(b2)
}

// TestResolveRoutesOnTenantKey: GET /admin/v1/resolve puts acme's call on acme's key for fake-a, first, then the
// operator's route; in exclusive mode on that key only. Until the call path opens tenant keys it refuses instead.
func TestResolveRoutesOnTenantKey(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	putTenantKey(t, srv, "acme", "fake-a", acmeKeyID, "acme-key-1", core.KeyModeFallback)

	resp, body, res := resolveFor(t, srv, "t1")
	if res == nil || strings.Contains(string(body), `"credential"`) || !sameRoute(routeOf(res), [][]string{{"fake-a/"}, {"fake-b/"}}) {
		t.Fatalf("t1: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "acme-key-1") {
		t.Fatalf("the resolve answer shows a tenant key: %s", body)
	}

	resp, body, res = resolveFor(t, srv, "acme")
	if !keyRoutingOpen() {
		// The guard: before task 03 a tenant-key entry would be sent, and paid, on the operator's key.
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "tenant keys are not built yet")
		return
	}
	if res == nil {
		t.Fatalf("acme: %d %s", resp.StatusCode, body)
	}
	if got := routeOf(res); !sameRoute(got, [][]string{{"fake-a/" + acmeKeyID}, {"fake-a/"}, {"fake-b/"}}) {
		t.Errorf("acme, fallback: route %v", got)
	}
	if len(res.Dropped) != 0 || !res.NoDirectFallback {
		t.Errorf("acme, fallback: dropped %+v, no_direct_fallback %v", res.Dropped, res.NoDirectFallback)
	}
	if strings.Contains(string(body), "acme-key-1") {
		t.Fatalf("the resolve answer shows a tenant key: %s", body)
	}

	if _, err := srv.Store.Pool().Exec(context.Background(), `UPDATE tenant_keys SET mode = 'exclusive' WHERE id = $1`, acmeKeyID); err != nil {
		t.Fatal(err)
	}
	refreshSnapshot(t, srv)
	resp, body, res = resolveFor(t, srv, "acme")
	if res == nil {
		t.Fatalf("acme, exclusive: %d %s", resp.StatusCode, body)
	}
	if got := routeOf(res); !sameRoute(got, [][]string{{"fake-a/" + acmeKeyID}}) {
		t.Errorf("acme, exclusive: route %v", got)
	}
	reason := "operator key not used: tenant has its own key"
	if want := []core.RouteDrop{{Vendor: "fake-a", Reason: reason}, {Vendor: "fake-b", Reason: reason}}; !sameDrops(res.Dropped, want) {
		t.Errorf("acme, exclusive: dropped %+v, want %+v", res.Dropped, want)
	}
	if !res.NoDirectFallback {
		t.Error("acme, exclusive: no_direct_fallback is not set")
	}
}

func sameDrops(got, want []core.RouteDrop) bool {
	b1, _ := json.Marshal(got)
	b2, _ := json.Marshal(want)
	return string(b1) == string(b2)
}

// TestResolveRequiredRefuses: with tenant_keys required, a tenant with no key is refused 400 tenant_key_required,
// naming the operation and the route's vendors, never the tenant.
func TestResolveRequiredRefuses(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	putTenantKey(t, srv, "acme", "fake-a", acmeKeyID, "acme-key-1", core.KeyModeFallback)
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"settings":{"tenant_keys":"required"}}}`,
		core.HeaderReason, "tenant keys required test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set tenant_keys required: %d %s", resp.StatusCode, body)
	}

	resp, body, _ = resolveFor(t, srv, "t1")
	wantError(t, resp, body, http.StatusBadRequest, core.CodeTenantKeyRequired,
		"operation support.reply requires the tenant's own key, and the tenant has none for fake-a, fake-b")
	resp, body, _ = resolveFor(t, srv, "")
	wantError(t, resp, body, http.StatusBadRequest, core.CodeTenantKeyRequired,
		"operation support.reply requires the tenant's own key, and the call names no tenant")

	resp, body, res := resolveFor(t, srv, "acme")
	if !keyRoutingOpen() {
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "tenant keys are not built yet")
		return
	}
	// The key's fallback mode does not widen required.
	if res == nil || !sameRoute(routeOf(res), [][]string{{"fake-a/" + acmeKeyID}}) {
		t.Fatalf("acme, required: %d %s", resp.StatusCode, body)
	}
}

// TestCallRunsOnTenantKey: a chat call for acme reaches fake-a with acme's key, and t1's with the operator's.
func TestCallRunsOnTenantKey(t *testing.T) {
	if !keyRoutingOpen() {
		t.Skip("the call path does not open tenant keys until task 03 of the tenancy workstream is merged")
	}
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	fakeA.Keys = []string{"acme-key-1"}
	srv.RegisterSlice(t, fakeA, nil)
	putTenantKey(t, srv, "acme", "fake-a", acmeKeyID, "acme-key-1", core.KeyModeFallback)

	call := func(tenant string) (*http.Response, string) {
		t.Helper()
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
			core.HeaderOperation, "support.reply", core.HeaderTenant, tenant)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call for %s: %d %s", tenant, resp.StatusCode, body)
		}
		reqs := fakeA.Requests()
		if len(reqs) == 0 {
			t.Fatalf("call for %s: fake-a received nothing", tenant)
		}
		return resp, reqs[len(reqs)-1].Header.Get("Authorization")
	}
	resp, auth := call("acme")
	if auth != "Bearer acme-key-1" || resp.Header.Get(core.HeaderPayer) != core.PayerTenant {
		t.Errorf("acme: Authorization %q, %s %q", auth, core.HeaderPayer, resp.Header.Get(core.HeaderPayer))
	}
	resp, auth = call("t1")
	if auth != "Bearer sk-fake-a" || resp.Header.Get(core.HeaderPayer) != core.PayerOperator {
		t.Errorf("t1: Authorization %q, %s %q", auth, core.HeaderPayer, resp.Header.Get(core.HeaderPayer))
	}
}
