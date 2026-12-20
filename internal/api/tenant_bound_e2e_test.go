// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// acmeKeyBody creates the key the tenant-bound tests act as: a call key bound to tenant acme with grant tenant_keys.
const acmeKeyBody = `{"name":"acme-app","role":"call","tenant":"acme","grants":["tenant_keys"]}`

// tbNewKey creates a key from body through POST /admin/v1/keys with the admin key, wants 201, and returns the key.
func tbNewKey(t *testing.T, srv *servertest.Server, body string) string {
	t.Helper()
	resp, got := srv.Do(t, "POST", "/admin/v1/keys", body, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key %s: %d %s", body, resp.StatusCode, got)
	}
	key, _ := decode(t, got)["key"].(string)
	return key
}

// tbStatus wants status from one request, and fails with the body.
func tbStatus(t *testing.T, srv *servertest.Server, want int, method, path, body string, header ...string) []byte {
	t.Helper()
	resp, got := srv.Do(t, method, path, body, header...)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: %d %s, want %d", method, path, resp.StatusCode, got, want)
	}
	return got
}

// A bound key calls only as its tenant: no tenant becomes its own, another is 403 forbidden in the route's format,
// reaches no vendor, and its refused row names the key's tenant.
func TestTenantBoundKeyCallsAsItsTenant(t *testing.T) {
	srv := servertest.Start(t)
	fa, fb := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fa, fb)
	acme := tbNewKey(t, srv, acmeKeyBody)

	resp, body := chat(t, srv, sayHi, rolesAs(acme)...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("no tenant: %d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.Tenant != "acme" || row.Caller != "acme-app" {
		t.Fatalf("no tenant: row = %+v", row)
	}
	sent := len(fa.Requests()) + len(fb.Requests())

	resp, body = chat(t, srv, sayHi, rolesAs(acme, core.HeaderTenant, "other")...)
	wantOpenAIError(t, resp, body, http.StatusForbidden, "forbidden", "")
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.Tenant != "acme" || row.Vendor != "" {
		t.Fatalf("other: row = %+v", row)
	}

	resp, body = srv.Do(t, "POST", "/v1/messages",
		`{"model":"small-1","max_tokens":100,"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]}`,
		"Authorization", "", "x-api-key", acme, "anthropic-version", "2023-06-01",
		core.HeaderOperation, "support.reply", core.HeaderTenant, "other")
	if v := decode(t, body); resp.StatusCode != http.StatusForbidden || v["type"] != "error" || at(v, "error", "type") != "permission_error" {
		t.Fatalf("messages as other: %d %s", resp.StatusCode, body)
	}

	const native = `{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]}`
	resp, body = srv.Do(t, "POST", "/v1/calls", native+`,"tenant":"other"}`, rolesAs(acme)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = srv.Do(t, "POST", "/v1/calls", native+`}`, rolesAs(acme, core.HeaderTenant, "other")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	if row := oneRow(t, srv, resp); row.Tenant != "acme" {
		t.Fatalf("native as other: row = %+v", row)
	}

	if n := len(fa.Requests()) + len(fb.Requests()); n != sent {
		t.Fatalf("the vendors got %d new requests from calls naming another tenant", n-sent)
	}

	resp, body = chat(t, srv, sayHi, rolesAs(acme, core.HeaderTenant, "acme")...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("as acme: %d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.Tenant != "acme" {
		t.Fatalf("as acme: row = %+v", row)
	}
}

// The allow-list beats the role: a bound key reaches the call, resolve, picks and tenant key routes only.
func TestTenantBoundKeyRoutes(t *testing.T) {
	srv, _ := slice(t)
	acme := tbNewKey(t, srv, acmeKeyBody)

	tbStatus(t, srv, http.StatusOK, "GET", "/v1/models", "", rolesAs(acme)...)
	tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/resolve?operation=support.reply", "", rolesAs(acme)...)
	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply&tenant=other", "", rolesAs(acme)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	if status, _ := mcpSend(t, srv, "tools/list", nil, "Authorization", "Bearer "+acme); status != http.StatusForbidden {
		t.Fatalf("POST /mcp: %d, want 403", status)
	}
	resp, body = srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, ingestRow(map[string]any{"external_id": "acme-1"})), rolesAs(acme)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	const patch = `{"patch":{"settings":{"max_tokens":256}}}`
	agent := tbNewKey(t, srv, `{"name":"acme-agent","role":"change","tenant":"acme"}`)
	resp, body = srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", patch, rolesAs(agent, core.HeaderReason, "test")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/spend", "", rolesAs(agent)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	changer, _ := rolesNewKey(t, srv, "changer", core.RoleChange)
	tbStatus(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/operation/support.reply", patch, rolesAs(changer, core.HeaderReason, "test")...)
	tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/spend", "", rolesAs(changer)...)
}

// A bound key's resolve with no tenant query resolves for its tenant.
func TestTenantBoundResolveUsesItsTenant(t *testing.T) {
	srv, _ := slice(t)
	srv.MustCLI(t, "model", "add", "alt-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	srv.MustCLI(t, "override", "add", "acme-alt", "--tenant", "acme", "--op", "support.reply", "--model", "alt-1")
	acme := tbNewKey(t, srv, acmeKeyBody)

	for _, c := range []struct {
		header []string
		want   string
	}{{rolesAs(acme), "alt-1"}, {nil, "small-1"}} {
		body := tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/resolve?operation=support.reply", "", c.header...)
		var res core.Resolved
		if err := json.Unmarshal(body, &res); err != nil || res.ModelName != c.want {
			t.Errorf("resolve: model %q, want %q (%v)", res.ModelName, c.want, err)
		}
	}
}

// A bound key checks the budgets for its own tenant: no tenant query becomes its own, and another tenant
// is 403 forbidden, so no tenant reads another's buckets.
func TestTenantBoundBudgetCheck(t *testing.T) {
	srv, _ := slice(t)
	srv.MustCLI(t, "set", "budget", "acme-cap", "--spec", `{"match":{"operation":["support.reply"]},"split_by":["tenant"],"limit":5}`, "--reason", "test")
	acme := tbNewKey(t, srv, acmeKeyBody)

	for _, q := range []string{"", "&tenant=acme"} {
		body := tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/budget-check?operation=support.reply"+q, "", rolesAs(acme)...)
		var c core.BudgetCheck
		if err := json.Unmarshal(body, &c); err != nil || c.Tenant != "acme" || len(c.Budgets) != 1 || c.Budgets[0].Bucket != "tenant=acme" {
			t.Errorf("check%s: %s, want tenant acme and bucket tenant=acme (%v)", q, body, err)
		}
	}
	for _, q := range []string{"&tenant=other", "&tenant=acme&tenant=other"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/budget-check?operation=support.reply"+q, "", rolesAs(acme)...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
}

// POST /admin/v1/keys takes tenant and grants, answers and lists them, refuses what the rules refuse, and its dry
// run writes the change the real create writes.
func TestKeyCreateTenantAndGrants(t *testing.T) {
	srv := servertest.Start(t)

	resp, body := srv.Do(t, "POST", "/admin/v1/keys?dry_run=true", acmeKeyBody, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	var dry struct {
		Change core.Change `json:"change"`
	}
	if err := json.Unmarshal(body, &dry); err != nil {
		t.Fatal(err)
	}
	if keys, _ := srv.Store.ListKeys(t.Context(), "demo"); slices.ContainsFunc(keys, func(k core.APIKey) bool { return k.Name == "acme-app" }) {
		t.Fatal("the dry run created a key")
	}

	resp, body = srv.Do(t, "POST", "/admin/v1/keys", acmeKeyBody, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var created struct {
		APIKey core.APIKey `json:"api_key"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.APIKey.Tenant != "acme" ||
		!slices.Equal(created.APIKey.Grants, []string{core.GrantTenantKeys}) {
		t.Fatalf("create: %s %v", body, err)
	}
	chs := rolesKeyChanges(t, srv, "acme-app")
	if len(chs) != 1 || string(dry.Change.After) != `{"name":"acme-app","role":"call","tenant":"acme","grants":["tenant_keys"]}` ||
		!jsonEqual(t, dry.Change.After, chs[0].After) {
		t.Fatalf("dry run after %s, the real create's %+v", dry.Change.After, chs)
	}

	var listed []core.APIKey
	if err := json.Unmarshal(tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/keys", ""), &listed); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(listed, func(k core.APIKey) bool { return k.Name == "acme-app" })
	if i < 0 || listed[i].Tenant != "acme" || !slices.Equal(listed[i].Grants, []string{core.GrantTenantKeys}) {
		t.Fatalf("list: %+v", listed)
	}

	for _, c := range []struct{ body, msg string }{
		{`{"name":"r","role":"read","tenant":"acme"}`, "tenant and grants are allowed only on call and change keys"},
		{`{"name":"a","role":"admin","grants":["tenant_keys"]}`, "tenant and grants are allowed only on call and change keys"},
		{`{"name":"b","role":"call","grants":["bogus"]}`, `grant must be tenant_keys, tenant_data, budget-limits:<budget>, rate-limits:<rate limit> or prompts:<prompt or prefix/>, not "bogus"`},
		{`{"name":"p","role":"call","grants":["prompts:Support/"]}`, `grant must be tenant_keys, tenant_data, budget-limits:<budget>, rate-limits:<rate limit> or prompts:<prompt or prefix/>, not "prompts:Support/"`},
		{`{"name":"d","role":"call","grants":["tenant_keys","tenant_keys"]}`, "grant tenant_keys is given twice"},
		{`{"name":"l","role":"call","tenant":"` + strings.Repeat("t", 257) + `"}`, "tenant must be at most 256 bytes of plain text, with no space at either end"},
		{`{"name":"c","role":"call","tenant":"a\nb"}`, "tenant must be at most 256 bytes of plain text, with no space at either end"},
		{`{"name":"s","role":"call","tenant":" acme"}`, "tenant must be at most 256 bytes of plain text, with no space at either end"},
		{`{"name":"t","role":"call","tenant":"acme\t"}`, "tenant must be at most 256 bytes of plain text, with no space at either end"},
	} {
		for _, path := range []string{"/admin/v1/keys", "/admin/v1/keys?dry_run=true"} {
			resp, body := srv.Do(t, "POST", path, c.body, core.HeaderReason, "test")
			wantError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
		}
	}
	if keys, _ := srv.Store.ListKeys(t.Context(), "demo"); len(keys) != 2 {
		t.Fatalf("keys after the refusals: %+v", keys)
	}
}

// jsonEqual reports whether two JSON texts decode to equal values.
func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		t.Fatalf("not JSON: %s %s", a, b)
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return string(xb) == string(yb)
}

// A grant reaches the principal, so core.HasGrant sees it.
func TestGrantReachesPrincipal(t *testing.T) {
	srv := servertest.Start(t)
	key := tbNewKey(t, srv, `{"name":"agent","role":"change","grants":["tenant_keys"]}`)
	v := decode(t, tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/me", "", rolesAs(key)...))
	grants, _ := v["grants"].([]any)
	if len(grants) != 1 || grants[0] != core.GrantTenantKeys || hasKey(v, "tenant") || v["role"] != "change" {
		t.Fatalf("me: %v", v)
	}
	v = decode(t, tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/me", ""))
	if hasKey(v, "tenant") || hasKey(v, "grants") {
		t.Fatalf("the admin key's me: %v", v)
	}
}

// A key with no tenant works as before: it reaches the ledger and /mcp, and calls as any tenant.
func TestPlainKeyUnchanged(t *testing.T) {
	srv, _ := slice(t)
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/calls", "", rolesAs(reader)...)
	if status, out := mcpSend(t, srv, "tools/list", nil, "Authorization", "Bearer "+reader); status != http.StatusOK || out["result"] == nil {
		t.Fatalf("POST /mcp: %d %v", status, out)
	}
	caller, _ := rolesNewKey(t, srv, "app", core.RoleCall)
	for _, tenant := range []string{"acme", "other"} {
		resp, body := chat(t, srv, sayHi, rolesAs(caller, core.HeaderTenant, tenant)...)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tenant %s: %d %s", tenant, resp.StatusCode, body)
		}
		if row := oneRow(t, srv, resp); row.Tenant != tenant {
			t.Fatalf("tenant %s: row = %+v", tenant, row)
		}
	}
	resp, body := chat(t, srv, sayHi, rolesAs(caller)...)
	if row := oneRow(t, srv, resp); resp.StatusCode != http.StatusOK || row.Tenant != "" {
		t.Fatalf("no tenant: %d %s, row = %+v", resp.StatusCode, body, row)
	}
}

// bobr key create takes --tenant and --grant, and bobr key list shows them.
func TestTenantBoundKeyCLI(t *testing.T) {
	srv := servertest.Start(t)
	out := srv.MustCLI(t, "key", "create", "acme-app", "--role", "call", "--tenant", "acme", "--grant", "tenant_keys", "--json")
	v := decode(t, []byte(out))
	if at(v, "api_key", "tenant") != "acme" {
		t.Fatalf("key create --json: %s", out)
	}
	if grants, _ := at(v, "api_key", "grants").([]any); len(grants) != 1 || grants[0] != core.GrantTenantKeys {
		t.Fatalf("key create --json: %s", out)
	}

	list := srv.MustCLI(t, "key", "list")
	lines := strings.Split(strings.TrimSpace(list), "\n")
	if head := strings.Fields(lines[0]); len(head) < 4 || head[len(head)-4] != "TENANT" || head[len(head)-3] != "GRANTS" {
		t.Fatalf("key list header: %s", list)
	}
	found := false
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		switch {
		case len(f) > 1 && f[1] == "acme-app":
			found = f[len(f)-3] == "acme" && f[len(f)-2] == "tenant_keys"
		case len(f) > 1 && f[1] == "admin":
			if f[len(f)-3] != "-" || f[len(f)-2] != "-" {
				t.Errorf("the admin key's row: %s", line)
			}
		}
	}
	if !found {
		t.Fatalf("key list has no row acme-app acme tenant_keys:\n%s", list)
	}

	_, stderr, code := srv.CLI(t, "key", "create", "x", "--role", "read", "--tenant", "acme")
	if code != 5 || !strings.Contains(stderr, "error: invalid") {
		t.Fatalf("key create --role read --tenant: exit %d, stderr %s", code, stderr)
	}
}
