// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// tdPath is the tenant delete route of tenant, or with a session its session scores route.
func tdPath(tenant, session string) string {
	p := "/admin/v1/tenants/" + url.PathEscape(tenant)
	if session == "" {
		return p + "/data"
	}
	return p + "/sessions/" + url.PathEscape(session) + "/scores"
}

// tdStart boots bobr with fake-a, which takes the operator's key and the tenant keys acme-1 and beta-1, and gives
// acme and beta each a key on fake-a, two calls in session chat-<tenant>, and a score on that session. It returns
// once every row, capture and prompt-prefix record of those calls is stored, so a dry run counts what the delete then
// removes.
func tdStart(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	a := fakevendor.Start(t)
	a.Keys = []string{"acme-1", "beta-1"}
	srv := servertest.Start(t, func(p *api.Parts) { p.KeyVerifier = &tkVerifier{} })
	srv.RegisterSlice(t, a, nil)
	for _, tenant := range []string{"acme", "beta"} {
		tkSet(t, srv, tenant, "fake-a", tenant+"-1")
		for range 2 {
			resp, body := srv.Do(t, "POST", "/v1/chat/completions", rvChat,
				core.HeaderOperation, "support.reply", core.HeaderTenant, tenant, core.HeaderSession, "chat-"+tenant)
			if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderPayer) != core.PayerTenant {
				t.Fatalf("%s's call: %d %s, payer %q", tenant, resp.StatusCode, body, resp.Header.Get(core.HeaderPayer))
			}
		}
		resp, body := srv.Do(t, "POST", "/v1/scores",
			`{"scores":[{"session_id":"chat-`+tenant+`","name":"user_rating","value":1}]}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s's score: %d %s", tenant, resp.StatusCode, body)
		}
	}
	srv.Settle(t)
	tdPrefixesLanded(t, srv)
	return srv, a
}

// tdPrefixesLanded waits until every call on srv has its prompt-prefix record: the recorder writes them off the call
// path, a batch a second, and Settle does not wait for it.
func tdPrefixesLanded(t *testing.T, srv *servertest.Server) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		calls, prefixes := tdCount(t, srv, `calls`), tdCount(t, srv, `call_prefixes WHERE call_id IN (SELECT id FROM calls)`)
		if prefixes == calls {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d calls have their prompt-prefix record after 10 seconds", prefixes, calls)
		}
	}
}

// tdCount counts the rows of a table and its WHERE on srv's database.
func tdCount(t *testing.T, srv *servertest.Server, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM `+sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// msgTenantDataDeleter is the 403 of a key below admin without the tenant_data grant.
const msgTenantDataDeleter = "deleting a tenant's data needs the admin role or the tenant_data grant"

// tdGrantKey creates an unbound key of role with the tenant_data grant through bobr key create and returns it.
func tdGrantKey(t *testing.T, srv *servertest.Server, name string, role core.Role4Key) string {
	t.Helper()
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", name, "--role", string(role), "--grant", core.GrantTenantData,
		"--json")), &out); err != nil || out.Key == "" {
		t.Fatalf("create %s key %s with tenant_data: %v", role, name, err)
	}
	return out.Key
}

// tdWantActor checks that change id is a tenant_deletion the key name wrote for OPS-9.
func tdWantActor(t *testing.T, srv *servertest.Server, id int64, name string) {
	t.Helper()
	ch, err := srv.Store.GetChange(context.Background(), srv.Project, id)
	if err != nil || ch.Kind != core.KindTenantDeletion || ch.Actor != name || ch.ActorKind != "key" || ch.OnBehalfOf != "OPS-9" {
		t.Errorf("change %d: %+v %v, want a tenant_deletion by key %s for OPS-9", id, ch, err, name)
	}
}

// The tenant delete over HTTP: only an admin or a key with the tenant_data grant may run it, a key bound to a tenant
// never, a real run needs a reason, the dry run counts what the delete then removes, the run writes a tenant_deletion
// change with who, the tenant, the reason and the counts, the tenant's key stops on this process at once, beta keeps
// everything, and a second run deletes nothing.
func TestTenantDeleteOverHTTP(t *testing.T) {
	srv, a := tdStart(t)
	for _, role := range []core.Role4Key{core.RoleCall, core.RoleRead, core.RoleChange} {
		key := checkKey(t, srv, "td-"+string(role), role)
		for _, path := range []string{tdPath("acme", ""), tdPath("acme", "chat-acme"), tdPath("acme", "") + "?dry_run=true",
			tdPath("acme", "chat-acme") + "?dry_run=true"} {
			resp, body := srv.Do(t, "DELETE", path, "", "Authorization", "Bearer "+key, core.HeaderReason, "x",
				core.HeaderOnBehalf, "OPS-1")
			wantError(t, resp, body, http.StatusForbidden, "forbidden", msgTenantDataDeleter)
		}
	}
	var bound struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "acme-app", "--role", "call", "--tenant", "acme",
		"--grant", "tenant_keys", "--json")), &bound); err != nil || bound.Key == "" {
		t.Fatalf("bound key: %v", err)
	}
	// A bound key reaches neither route, for its own tenant or another: the route check refuses it before the handler.
	for _, tenant := range []string{"acme", "beta"} {
		for _, path := range []string{tdPath(tenant, ""), tdPath(tenant, "chat-"+tenant), tdPath(tenant, "") + "?dry_run=true"} {
			resp, body := srv.Do(t, "DELETE", path, "", "Authorization", "Bearer "+bound.Key, core.HeaderReason, "x")
			wantError(t, resp, body, http.StatusForbidden, "forbidden", "a key bound to a tenant may not use this route")
		}
	}
	resp, body := srv.Do(t, "DELETE", tdPath("acme", ""), "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "a delete needs a reason: say why in the note")
	resp, body = srv.Do(t, "DELETE", tdPath(" acme", ""), "", core.HeaderReason, "x")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "tenant must be 1 to 256 bytes of plain text, with no space at either end")
	if n := tdCount(t, srv, `calls WHERE tenant = 'acme'`); n != 2 {
		t.Fatalf("a refused delete removed rows: %d of acme's 2 left", n)
	}

	resp, body = srv.Do(t, "DELETE", tdPath("acme", "")+"?dry_run=true", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	dry := tkDecode[core.TenantDeleteResult](t, body)
	if !dry.DryRun || dry.Counts.Calls != 2 || dry.Counts.TenantKeys != 1 || dry.Counts.Scores != 1 || dry.ChangeID != 0 ||
		strings.Contains(string(body), `"complete"`) || strings.Contains(string(body), `"remaining"`) {
		t.Fatalf("dry run %s", body)
	}
	if !strings.Contains(string(body), `"cache_entries":0`) {
		t.Errorf("the answer leaves out a zero count: %s", body)
	}
	if n := tdCount(t, srv, `calls WHERE tenant = 'acme'`); n != 2 {
		t.Fatalf("the dry run removed rows: %d of acme's 2 left", n)
	}

	resp, body = srv.Do(t, "DELETE", tdPath("acme", ""), "", core.HeaderReason, "acme closed its account", core.HeaderOnBehalf, "OPS-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	res := tkDecode[core.TenantDeleteResult](t, body)
	if res.Counts != dry.Counts || res.DryRun || res.ChangeID == 0 || res.Tenant != "acme" {
		t.Fatalf("delete %s; the dry run counted %+v", body, dry.Counts)
	}
	// Nothing of acme was left at the end: the answer says complete, with every remaining kind at 0.
	if res.Complete == nil || !*res.Complete || res.Remaining == nil || *res.Remaining != (core.TenantRemaining{}) ||
		!strings.Contains(string(body), `"remaining":{"calls":0,"spans":0,"eval_runs":0,"tenant_keys":0,"picks":0,"cache_entries":0,"batch_rows":0}`) {
		t.Errorf("delete %s, want complete with nothing remaining", body)
	}
	ch, err := srv.Store.GetChange(context.Background(), srv.Project, res.ChangeID)
	if err != nil {
		t.Fatal(err)
	}
	var after struct {
		Tenant    string               `json:"tenant"`
		Scope     string               `json:"scope"`
		Counts    core.TenantDeletion  `json:"counts"`
		Complete  bool                 `json:"complete"`
		Remaining core.TenantRemaining `json:"remaining"`
	}
	if err := json.Unmarshal(ch.After, &after); err != nil {
		t.Fatal(err)
	}
	if ch.Kind != core.KindTenantDeletion || ch.Name != "acme" || ch.Actor != "admin" || ch.Reason != "acme closed its account" ||
		ch.OnBehalfOf != "OPS-1" || after.Tenant != "acme" || after.Scope != core.TenantDeleteAll || after.Counts != res.Counts ||
		!after.Complete || after.Remaining != *res.Remaining {
		t.Errorf("change %+v, after %s", ch, ch.After)
	}

	// The key is gone from this process at once: acme's next call runs on the operator's key; beta's on its own.
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil || snap.TenantKeyIDs["acme\x00fake-a"] != "" || snap.TenantKeyIDs["beta\x00fake-a"] == "" {
		t.Fatalf("snapshot keys %v (%v): want beta's only", snap.TenantKeyIDs, err)
	}
	for tenant, want := range map[string]struct{ payer, key string }{
		"acme": {core.PayerOperator, "sk-fake-a"}, "beta": {core.PayerTenant, "beta-1"},
	} {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", rvChat, core.HeaderOperation, "support.reply", core.HeaderTenant, tenant)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderPayer) != want.payer || lastAuth(t, a) != "Bearer "+want.key {
			t.Errorf("%s's call after the delete: %d %s, payer %q, key %q", tenant, resp.StatusCode, body,
				resp.Header.Get(core.HeaderPayer), lastAuth(t, a))
		}
	}
	srv.Settle(t)
	for q, want := range map[string]int{
		`calls WHERE tenant = 'beta'`:                      3,
		`tenant_keys WHERE tenant = 'beta'`:                1,
		`eval_scores WHERE session_id = 'chat-beta'`:       1,
		`eval_scores WHERE session_id = 'chat-acme'`:       0,
		`calls WHERE tenant = 'acme' AND session_id <> ''`: 0,
	} {
		if n := tdCount(t, srv, q); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}

	// Again: only the call made after the delete is left to delete.
	resp, body = srv.Do(t, "DELETE", tdPath("acme", ""), "", core.HeaderReason, "again")
	if again := tkDecode[core.TenantDeleteResult](t, body); resp.StatusCode != http.StatusOK ||
		again.Counts != (core.TenantDeletion{Calls: 1, Captures: again.Counts.Captures, CallPrefixes: again.Counts.CallPrefixes}) {
		t.Errorf("second run: %d %s, want the one new call", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "DELETE", tdPath("acme", ""), "", core.HeaderReason, "and again")
	if again := tkDecode[core.TenantDeleteResult](t, body); resp.StatusCode != http.StatusOK || again.Counts != (core.TenantDeletion{}) {
		t.Errorf("third run: %d %s, want nothing", resp.StatusCode, body)
	}
}

// The tenant_data grant: an unbound call or change key with it runs both deletes, dry and real, and each change names
// that key; a key bound to a tenant cannot carry it; and it opens no other admin route.
func TestTenantDeleteGrant(t *testing.T) {
	srv, _ := tdStart(t)
	keys := map[core.Role4Key]string{}
	for _, c := range []struct {
		role   core.Role4Key
		tenant string
	}{{core.RoleCall, "acme"}, {core.RoleChange, "beta"}} {
		name := "erase-" + string(c.role)
		keys[c.role] = tdGrantKey(t, srv, name, c.role)
		// A change key names who each write is for, dry run included.
		auth := []string{"Authorization", "Bearer " + keys[c.role], core.HeaderOnBehalf, "OPS-9"}

		// The session's scores first: the tenant delete would leave none.
		session := tdPath(c.tenant, "chat-"+c.tenant)
		resp, body := srv.Do(t, "DELETE", session+"?dry_run=true", "", auth...)
		if dry := tkDecode[core.SessionScoreDeleteResult](t, body); resp.StatusCode != http.StatusOK || !dry.DryRun || dry.Counts.Scores != 1 {
			t.Fatalf("%s key, session dry run: %d %s", c.role, resp.StatusCode, body)
		}
		resp, body = srv.Do(t, "DELETE", session, "", append(auth, core.HeaderReason, "the user asked")...)
		scores := tkDecode[core.SessionScoreDeleteResult](t, body)
		if resp.StatusCode != http.StatusOK || scores.Counts.Scores != 1 || scores.ChangeID == 0 {
			t.Fatalf("%s key, session delete: %d %s", c.role, resp.StatusCode, body)
		}
		tdWantActor(t, srv, scores.ChangeID, name)

		resp, body = srv.Do(t, "DELETE", tdPath(c.tenant, "")+"?dry_run=true", "", auth...)
		dry := tkDecode[core.TenantDeleteResult](t, body)
		if resp.StatusCode != http.StatusOK || !dry.DryRun || dry.Counts.Calls != 2 || dry.Counts.TenantKeys != 1 {
			t.Fatalf("%s key, dry run: %d %s", c.role, resp.StatusCode, body)
		}
		resp, body = srv.Do(t, "DELETE", tdPath(c.tenant, ""), "", append(auth, core.HeaderReason, c.tenant+" closed its account")...)
		res := tkDecode[core.TenantDeleteResult](t, body)
		if resp.StatusCode != http.StatusOK || res.DryRun || res.Counts != dry.Counts || res.ChangeID == 0 {
			t.Fatalf("%s key, delete: %d %s; the dry run counted %+v", c.role, resp.StatusCode, body, dry.Counts)
		}
		tdWantActor(t, srv, res.ChangeID, name)
		if n := tdCount(t, srv, `calls WHERE tenant = $1`, c.tenant); n != 0 {
			t.Errorf("%s key: %d of %s's calls left", c.role, n, c.tenant)
		}
	}

	// A key bound to a tenant cannot carry the grant, over HTTP and from the CLI.
	for _, body := range []string{`{"name":"acme-erase","role":"call","tenant":"acme","grants":["tenant_data"]}`,
		`{"name":"acme-erase","role":"change","tenant":"acme","grants":["tenant_keys","tenant_data"]}`} {
		for _, path := range []string{"/admin/v1/keys", "/admin/v1/keys?dry_run=true"} {
			resp, out := srv.Do(t, "POST", path, body, core.HeaderReason, "test")
			wantError(t, resp, out, http.StatusBadRequest, "invalid", "a key bound to a tenant cannot carry tenant_data")
		}
	}
	_, stderr, code := srv.CLI(t, "key", "create", "acme-erase", "--role", "call", "--tenant", "acme", "--grant", "tenant_data")
	if code != 5 || !strings.Contains(stderr, "a key bound to a tenant cannot carry tenant_data") {
		t.Errorf("bound key with tenant_data from the CLI: exit %d, %s", code, stderr)
	}
	if ks, err := srv.Store.ListKeys(context.Background(), srv.Project); err != nil || slices.ContainsFunc(ks, func(k core.APIKey) bool {
		return k.Name == "acme-erase"
	}) {
		t.Errorf("a refused key was stored: %v", err)
	}

	// The grant opens nothing else: deleting a trace or revoking a key still needs admin, and setting a tenant key
	// needs admin or tenant_keys.
	for role, key := range keys {
		auth := []string{"Authorization", "Bearer " + key, core.HeaderReason, "x", core.HeaderOnBehalf, "OPS-9"}
		resp, body := srv.Do(t, "DELETE", "/admin/v1/traces/4bf92f3577b34da6a3ce929d0e0e4736", "", auth...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the admin role; the caller has "+string(role))
		resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/1", "", auth...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the admin role; the caller has "+string(role))
		resp, body = srv.Do(t, "PUT", "/admin/v1/tenants/acme/keys/fake-a", `{"key":"acme-2"}`, auth...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden",
			"setting a tenant key, changing its mode or revoking it needs the admin role or the tenant_keys grant")
	}
}

// A delete that stops part way has already deleted the tenant's keys, in its first transaction: this process drops
// them from memory too, so acme's next call runs on the operator's key while its data is still there.
func TestTenantDeleteStoppedDropsKeys(t *testing.T) {
	srv, a := tdStart(t)
	ctx := context.Background()
	for _, q := range []string{
		`CREATE FUNCTION td_refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'ledger rows are held'; END $$`,
		`CREATE TRIGGER td_refuse BEFORE DELETE ON calls FOR EACH STATEMENT EXECUTE FUNCTION td_refuse()`,
	} {
		if _, err := srv.Store.Pool().Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	resp, body := srv.Do(t, "DELETE", tdPath("acme", ""), "", core.HeaderReason, "acme closed its account")
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("delete through a refused ledger delete: %d %s", resp.StatusCode, body)
	}
	if n := tdCount(t, srv, `calls WHERE tenant = 'acme'`); n != 2 {
		t.Fatalf("%d of acme's 2 ledger rows left, want both", n)
	}
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil || snap.TenantKeyIDs["acme\x00fake-a"] != "" || snap.TenantKeyIDs["beta\x00fake-a"] == "" {
		t.Fatalf("snapshot keys %v (%v): want beta's only", snap.TenantKeyIDs, err)
	}
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", rvChat, core.HeaderOperation, "support.reply", core.HeaderTenant, "acme")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderPayer) != core.PayerOperator || lastAuth(t, a) != "Bearer sk-fake-a" {
		t.Errorf("acme's call after the stopped delete: %d %s, payer %q, key %q", resp.StatusCode, body,
			resp.Header.Get(core.HeaderPayer), lastAuth(t, a))
	}
}

// The session scores delete over HTTP: the dry run counts, the delete removes beta's session score and writes its
// change, a second run counts 0, and acme's session score stays.
func TestSessionScoresDeleteOverHTTP(t *testing.T) {
	srv, _ := tdStart(t)
	resp, body := srv.Do(t, "DELETE", tdPath("beta", "chat-beta")+"?dry_run=true", "")
	if dry := tkDecode[core.SessionScoreDeleteResult](t, body); resp.StatusCode != http.StatusOK || dry.Counts.Scores != 1 || !dry.DryRun {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "DELETE", tdPath("beta", "chat-beta"), "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "a delete needs a reason: say why in the note")
	resp, body = srv.Do(t, "DELETE", tdPath("beta", "chat-beta"), "", core.HeaderReason, "beta purged the chat")
	res := tkDecode[core.SessionScoreDeleteResult](t, body)
	if resp.StatusCode != http.StatusOK || res.Counts.Scores != 1 || res.ChangeID == 0 || res.Session != "chat-beta" {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "DELETE", tdPath("beta", "chat-beta"), "", core.HeaderReason, "again")
	if again := tkDecode[core.SessionScoreDeleteResult](t, body); resp.StatusCode != http.StatusOK || again.Counts.Scores != 0 {
		t.Errorf("second run: %d %s", resp.StatusCode, body)
	}
	if n, m := tdCount(t, srv, `eval_scores WHERE session_id = 'chat-acme'`), tdCount(t, srv, `calls WHERE session_id = 'chat-beta'`); n != 1 || m != 2 {
		t.Errorf("acme's session score %d, beta's calls %d; want 1 and 2", n, m)
	}
}

// bobr tenant delete and bobr tenant delete-session-scores: the dry run's lines, the refusal without a note, and the
// delete's lines; neither is an MCP tool.
func TestTenantDeleteCLI(t *testing.T) {
	srv, _ := tdStart(t)
	out := srv.MustCLI(t, "tenant", "delete", "acme", "--dry-run")
	if !strings.HasPrefix(out, "Would delete the data of tenant acme:\n") || !strings.Contains(out, "  calls            2\n") ||
		!strings.Contains(out, "  tenant_keys      1\n") || strings.Contains(out, "cache_entries") {
		t.Errorf("dry run:\n%s", out)
	}
	_, stderr, code := srv.CLI(t, "tenant", "delete", "acme")
	if code != 5 || !strings.Contains(stderr, "a delete needs a reason") {
		t.Errorf("no note: exit %d, %s", code, stderr)
	}
	out = srv.MustCLI(t, "tenant", "delete", "acme", "--note", "acme left")
	if !strings.HasPrefix(out, "Deleted the data of tenant acme (change ") || !strings.Contains(out, "  calls            2\n") {
		t.Errorf("delete:\n%s", out)
	}
	if out := srv.MustCLI(t, "tenant", "delete", "acme", "--note", "again"); !strings.HasPrefix(out, "Tenant acme held no data to delete (change ") {
		t.Errorf("second run:\n%s", out)
	}
	if out := srv.MustCLI(t, "tenant", "delete-session-scores", "beta", "chat-beta", "--dry-run"); out != "Would delete 1 scores of session chat-beta of tenant beta.\n" {
		t.Errorf("session dry run: %q", out)
	}
	if out := srv.MustCLI(t, "tenant", "delete-session-scores", "beta", "chat-beta", "--note", "purged"); !strings.HasPrefix(out,
		"Deleted 1 scores of session chat-beta of tenant beta (change ") {
		t.Errorf("session delete: %q", out)
	}
	var schema struct {
		Commands []struct {
			Words []string `json:"words"`
			MCP   bool     `json:"mcp"`
			Write bool     `json:"write"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "schema")), &schema); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, c := range schema.Commands {
		if w := strings.Join(c.Words, " "); w == "tenant delete" || w == "tenant delete-session-scores" {
			found++
			if c.MCP || !c.Write {
				t.Errorf("%s: mcp %v, write %v; want a CLI-only write", w, c.MCP, c.Write)
			}
		}
	}
	if found != 2 {
		t.Errorf("bobr schema lists %d of the 2 commands", found)
	}
}

// msgTenantKeep is the 400 of a keep the tenant data delete does not take.
const msgTenantKeep = "keep must be usage, given once: keep=usage keeps the tenant's ledger rows as usage records"

// The tenant delete with keep=usage over HTTP: any other keep is refused with 400, dry run or not, and deletes
// nothing; the dry run answers "keep": "usage" and counts acme's 2 ledger rows as kept, not deleted; the delete keeps
// them with their session, trace and capture cleared, and deletes the rest as it does without keep; acme's spend
// report answers the same before and after, by every key that is not content; beta keeps everything; the change says
// what was kept; a rerun deletes nothing and keeps the same 2 rows; and the CLI's --keep-usage sends it.
func TestTenantDeleteKeepUsageOverHTTP(t *testing.T) {
	srv, _ := tdStart(t)
	for _, q := range []string{"keep=all", "keep=", "keep=USAGE", "keep=usage&keep=usage", "keep=usage,calls", "keep=usage%20"} {
		for _, dry := range []string{"", "&dry_run=true"} {
			resp, body := srv.Do(t, "DELETE", tdPath("acme", "")+"?"+q+dry, "", core.HeaderReason, "x")
			wantError(t, resp, body, http.StatusBadRequest, "invalid", msgTenantKeep)
		}
	}
	if n := tdCount(t, srv, `calls WHERE tenant = 'acme' AND session_id = 'chat-acme'`); n != 2 {
		t.Fatalf("a refused delete changed rows: %d of acme's 2 left as they were", n)
	}
	if n := tdCount(t, srv, `registry_changes WHERE kind = 'tenant_deletion'`); n != 0 {
		t.Fatalf("a refused delete wrote %d changes", n)
	}

	// acme's spend, by every key a kept row keeps, over a fixed window.
	since, until := time.Now().Add(-24*time.Hour).UTC().Format(time.RFC3339), time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	spend := func() map[string]string {
		out := map[string]string{}
		for _, by := range []string{"tenant", "group", "operation", "model", "vendor", "tier", "status", "day", "lane", "source", "payer",
			"variant", "caller"} {
			resp, body := srv.Do(t, "GET", "/admin/v1/spend?tenant=acme&by="+by+"&since="+since+"&until="+until, "")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("spend by %s: %d %s", by, resp.StatusCode, body)
			}
			out[by] = string(body)
		}
		return out
	}
	before := spend()
	if !strings.Contains(before["tenant"], `"calls":2`) {
		t.Fatalf("acme's spend before the delete: %s", before["tenant"])
	}
	betaCaptures := tdCount(t, srv, `captures WHERE call_id IN (SELECT id FROM calls WHERE tenant = 'beta')`)

	resp, body := srv.Do(t, "DELETE", tdPath("acme", "")+"?keep=usage&dry_run=true", "")
	dry := tkDecode[core.TenantDeleteResult](t, body)
	if resp.StatusCode != http.StatusOK || !dry.DryRun || dry.Keep != core.TenantKeepUsage || dry.Counts.Calls != 0 ||
		dry.Counts.KeptCalls != 2 || dry.Counts.TenantKeys != 1 || dry.Counts.Scores != 1 ||
		!strings.Contains(string(body), `"keep":"usage"`) || strings.Contains(string(body), `"complete"`) {
		t.Fatalf("keep=usage dry run: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "DELETE", tdPath("acme", "")+"?keep=usage", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "a delete needs a reason: say why in the note")

	resp, body = srv.Do(t, "DELETE", tdPath("acme", "")+"?keep=usage", "", core.HeaderReason, "acme asked to be erased",
		core.HeaderOnBehalf, "OPS-1")
	res := tkDecode[core.TenantDeleteResult](t, body)
	if resp.StatusCode != http.StatusOK || res.DryRun || res.Keep != core.TenantKeepUsage || res.Counts != dry.Counts ||
		res.ChangeID == 0 || res.Complete == nil || !*res.Complete || res.Remaining == nil || *res.Remaining != (core.TenantRemaining{}) ||
		!strings.Contains(string(body), `"keep":"usage"`) || !strings.Contains(string(body), `"kept_calls":2`) {
		t.Fatalf("keep=usage delete: %d %s; the dry run counted %+v", resp.StatusCode, body, dry.Counts)
	}
	srv.Settle(t)
	for q, want := range map[string]int{
		`calls WHERE tenant = 'acme'`: 2,
		`calls WHERE tenant = 'acme' AND session_id = '' AND trace_id = '' AND NOT has_capture AND cost_usd > 0 AND input_tokens > 0`: 2,
		`captures WHERE call_id IN (SELECT id FROM calls WHERE tenant = 'acme')`:                                                      0,
		`eval_scores WHERE session_id = 'chat-acme'`:                                                                                  0,
		`tenant_keys WHERE tenant = 'acme'`:                                                                                           0,
		`calls WHERE tenant = 'beta' AND session_id = 'chat-beta' AND trace_id <> ''`:                                                 2,
		`captures WHERE call_id IN (SELECT id FROM calls WHERE tenant = 'beta')`:                                                      betaCaptures,
		`eval_scores WHERE session_id = 'chat-beta'`:                                                                                  1,
		`tenant_keys WHERE tenant = 'beta'`:                                                                                           1,
	} {
		if n := tdCount(t, srv, q); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}
	after := spend()
	for by, b := range before {
		if after[by] != b {
			t.Errorf("acme's spend by %s changed:\nbefore %s\nafter  %s", by, b, after[by])
		}
	}
	ch, err := srv.Store.GetChange(context.Background(), srv.Project, res.ChangeID)
	if err != nil {
		t.Fatal(err)
	}
	var change struct {
		Keep   string              `json:"keep"`
		Counts core.TenantDeletion `json:"counts"`
	}
	if err := json.Unmarshal(ch.After, &change); err != nil || change.Keep != core.TenantKeepUsage || change.Counts != res.Counts {
		t.Errorf("the done change %s (%v), want keep usage and the answer's counts", ch.After, err)
	}

	// Again: nothing left to delete, the same 2 rows kept; the CLI's flag sends keep=usage.
	resp, body = srv.Do(t, "DELETE", tdPath("acme", "")+"?keep=usage", "", core.HeaderReason, "again")
	if again := tkDecode[core.TenantDeleteResult](t, body); resp.StatusCode != http.StatusOK || again.Keep != core.TenantKeepUsage ||
		again.Counts != (core.TenantDeletion{KeptCalls: 2}) || again.Complete == nil || !*again.Complete {
		t.Errorf("second run: %d %s, want nothing deleted and 2 rows kept", resp.StatusCode, body)
	}
	if out := srv.MustCLI(t, "tenant", "delete", "acme", "--keep-usage", "--note", "and again"); !strings.HasPrefix(out,
		"Tenant acme held no data to delete, keeping its usage rows (change ") || !strings.HasSuffix(out, "):\n  kept_calls       2\n") {
		t.Errorf("CLI rerun:\n%s", out)
	}
	out := srv.MustCLI(t, "tenant", "delete", "beta", "--keep-usage", "--dry-run")
	if !strings.HasPrefix(out, "Would delete the data of tenant beta, keeping its usage rows:\n") ||
		!strings.Contains(out, "  kept_calls       2\n") || strings.Contains(out, "  calls ") || !strings.Contains(out, "  tenant_keys      1\n") {
		t.Errorf("CLI dry run:\n%s", out)
	}
	if after := spend(); after["tenant"] != before["tenant"] {
		t.Errorf("acme's spend after the reruns %s, want %s", after["tenant"], before["tenant"])
	}
}
