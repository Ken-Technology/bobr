// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A key bound to a tenant reaches exactly the routes of tenantBoundPatterns, each of which exists; every other
// route, /mcp and the ingest route included, is refused to it. An unbound key reaches every route.
func TestTenantBoundRouteAllowList(t *testing.T) {
	bound := core.Principal{Project: "demo", Name: "acme-app", Kind: "key", Role: core.RoleCall, Tenant: "acme"}
	unbound := bound
	unbound.Tenant = ""
	routes := (&API{}).Routes()
	exists := map[string]bool{}
	for _, rt := range routes {
		exists[rt.Pattern] = true
		if got, want := tenantBoundRoute(rt, bound), tenantBoundPatterns[rt.Pattern]; got != want {
			t.Errorf("%s: a bound key reaches it %v, want %v", rt.Pattern, got, want)
		}
		if !tenantBoundRoute(rt, unbound) {
			t.Errorf("%s: an unbound key is refused", rt.Pattern)
		}
	}
	for pattern := range tenantBoundPatterns {
		if !exists[pattern] {
			t.Errorf("tenantBoundPatterns names %s, which is no route", pattern)
		}
	}
	for pattern := range tenantQueryPatterns {
		if !tenantBoundPatterns[pattern] {
			t.Errorf("tenantQueryPatterns names %s, which a bound key cannot reach", pattern)
		}
	}
	for _, refused := range []string{"POST /mcp", "POST /v1/ledger/calls", "GET /admin/v1/tenant-keys", "GET /admin/v1/calls"} {
		if !exists[refused] || tenantBoundRoute(Route{Pattern: refused}, bound) {
			t.Errorf("%s: a bound key reaches it", refused)
		}
	}
}

// A call takes the key's tenant when it names none; naming another is errTenantBound, and the call keeps the key's
// tenant so its refused row names no other tenant.
func TestCheckTenantBound(t *testing.T) {
	unbound := core.Principal{Project: "demo", Name: "app", Kind: "key", Role: core.RoleCall}
	for _, tenant := range []string{"", "acme", "other"} {
		in := CallInput{Principal: unbound, Tenant: tenant}
		if err := checkTenantBound(&in); err != nil || in.Tenant != tenant {
			t.Errorf("unbound, tenant %q: %v, tenant %q", tenant, err, in.Tenant)
		}
	}
	bound := unbound
	bound.Tenant = "acme"
	for _, tenant := range []string{"", "acme"} {
		in := CallInput{Principal: bound, Tenant: tenant}
		if err := checkTenantBound(&in); err != nil || in.Tenant != "acme" {
			t.Errorf("bound to acme, tenant %q: %v, tenant %q", tenant, err, in.Tenant)
		}
	}
	in := CallInput{Principal: bound, Tenant: "other"}
	if err := checkTenantBound(&in); !errors.Is(err, errTenantBound) || in.Tenant != "acme" {
		t.Errorf("bound to acme, tenant other: %v, tenant %q", err, in.Tenant)
	}
}

// boundQuery fills a missing tenant query with the key's, refuses another tenant with 403 forbidden, and leaves
// every other route and every unbound key alone. It does so on each route of tenantQueryPatterns.
func TestBoundQuery(t *testing.T) {
	bound := core.Principal{Project: "demo", Name: "acme-app", Kind: "key", Role: core.RoleCall, Tenant: "acme"}
	models := Route{Pattern: "GET /v1/models", Role: core.RoleCall, Format: FormatOpenAI}
	do := func(rt Route, p core.Principal, query string) (*http.Request, *httptest.ResponseRecorder, bool) {
		t.Helper()
		method, path, _ := strings.Cut(rt.Pattern, " ")
		r := httptest.NewRequest(method, path+"?"+query, nil)
		w := httptest.NewRecorder()
		return r, w, boundQuery(w, r, rt, p)
	}

	patterns := []string{"GET /admin/v1/resolve", "GET /admin/v1/picks", "DELETE /admin/v1/picks"}
	if len(patterns) != len(tenantQueryPatterns) {
		t.Fatalf("tenantQueryPatterns has %d routes, the test covers %d", len(tenantQueryPatterns), len(patterns))
	}
	for _, pattern := range patterns {
		if !tenantQueryPatterns[pattern] {
			t.Fatalf("%s is not in tenantQueryPatterns", pattern)
		}
		rt := Route{Pattern: pattern, Role: core.RoleCall, Format: FormatAdmin}
		// No tenant: the key's is added, the other values kept.
		r, w, ok := do(rt, bound, "operation=support.reply&entity=t-7")
		q, _ := url.ParseQuery(r.URL.RawQuery)
		if !ok || w.Body.Len() != 0 || q.Get("tenant") != "acme" || q.Get("operation") != "support.reply" || q.Get("entity") != "t-7" {
			t.Errorf("%s, no tenant: ok %v, query %q, body %s", pattern, ok, r.URL.RawQuery, w.Body)
		}
		// The key's own tenant passes as it is.
		r, w, ok = do(rt, bound, "operation=support.reply&tenant=acme")
		if !ok || w.Body.Len() != 0 || r.URL.RawQuery != "operation=support.reply&tenant=acme" {
			t.Errorf("%s, own tenant: ok %v, query %q, body %s", pattern, ok, r.URL.RawQuery, w.Body)
		}
		// Another tenant is 403 forbidden.
		_, w, ok = do(rt, bound, "operation=support.reply&tenant=other")
		var ans struct {
			Error struct{ Code string } `json:"error"`
		}
		if ok || w.Code != http.StatusForbidden || json.Unmarshal(w.Body.Bytes(), &ans) != nil || ans.Error.Code != "forbidden" {
			t.Errorf("%s, other tenant: ok %v, %d %s", pattern, ok, w.Code, w.Body)
		}
		// An unbound key changes nothing.
		unbound := bound
		unbound.Tenant = ""
		for _, query := range []string{"operation=support.reply", "operation=support.reply&tenant=other"} {
			r, w, ok = do(rt, unbound, query)
			if !ok || w.Body.Len() != 0 || r.URL.RawQuery != query {
				t.Errorf("%s, unbound %s: ok %v, query %q, body %s", pattern, query, ok, r.URL.RawQuery, w.Body)
			}
		}
	}
	// A route that takes no tenant query is never looked at.
	r, w, ok := do(models, bound, "tenant=other")
	if !ok || w.Body.Len() != 0 || r.URL.RawQuery != "tenant=other" {
		t.Errorf("models: ok %v, query %q, body %s", ok, r.URL.RawQuery, w.Body)
	}
}
