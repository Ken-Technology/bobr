// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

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
// acme and beta each a key on fake-a, two calls in session chat-<tenant>, and a score on that session.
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
	return srv, a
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

// The tenant delete over HTTP: only an admin may run it, a real run needs a reason, the dry run counts what the delete
// then removes, the run writes a tenant_deletion change with who, the tenant, the reason and the counts, the tenant's
// key stops on this process at once, beta keeps everything, and a second run deletes nothing.
func TestTenantDeleteOverHTTP(t *testing.T) {
	srv, a := tdStart(t)
	for _, role := range []core.Role4Key{core.RoleCall, core.RoleRead, core.RoleChange} {
		key := checkKey(t, srv, "td-"+string(role), role)
		for _, path := range []string{tdPath("acme", ""), tdPath("acme", "chat-acme")} {
			resp, body := srv.Do(t, "DELETE", path, "", "Authorization", "Bearer "+key, core.HeaderReason, "x",
				core.HeaderOnBehalf, "OPS-1")
			wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the admin role; the caller has "+string(role))
		}
	}
	var bound struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "acme-app", "--role", "call", "--tenant", "acme",
		"--grant", "tenant_keys", "--json")), &bound); err != nil || bound.Key == "" {
		t.Fatalf("bound key: %v", err)
	}
	resp, body := srv.Do(t, "DELETE", tdPath("acme", ""), "", "Authorization", "Bearer "+bound.Key, core.HeaderReason, "x")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the admin role; the caller has call")
	resp, body = srv.Do(t, "DELETE", tdPath("acme", ""), "")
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
	if !dry.DryRun || dry.Counts.Calls != 2 || dry.Counts.TenantKeys != 1 || dry.Counts.Scores != 1 || dry.ChangeID != 0 {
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
	ch, err := srv.Store.GetChange(context.Background(), srv.Project, res.ChangeID)
	if err != nil {
		t.Fatal(err)
	}
	var after struct {
		Tenant string              `json:"tenant"`
		Scope  string              `json:"scope"`
		Counts core.TenantDeletion `json:"counts"`
	}
	if err := json.Unmarshal(ch.After, &after); err != nil {
		t.Fatal(err)
	}
	if ch.Kind != core.KindTenantDeletion || ch.Name != "acme" || ch.Actor != "admin" || ch.Reason != "acme closed its account" ||
		ch.OnBehalfOf != "OPS-1" || after.Tenant != "acme" || after.Scope != core.TenantDeleteAll || after.Counts != res.Counts {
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
