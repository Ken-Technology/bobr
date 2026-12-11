// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// etRuns lists the project's runs with query and answers "<external id>@<tenant>" for each, sorted.
func etRuns(t *testing.T, srv *servertest.Server, query string) []string {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/eval/runs"+query, "")
	var ans struct {
		Runs []core.EvalRun `json:"runs"`
	}
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("list runs %s: %d %s", query, resp.StatusCode, body)
	}
	out := []string{}
	for _, r := range ans.Runs {
		out = append(out, r.ExternalID+"@"+r.Tenant)
	}
	slices.Sort(out)
	return out
}

// An imported run keeps the tenant it belongs to: the request's, or the file's run_tenant, which wins. Only an admin
// key names one, the tenant rule holds, the runs list filters by it, and a key bound to a tenant reads no run.
func TestEvalImportTenant(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	change := []string{"Authorization", "Bearer " + keys[core.RoleChange]}
	fileTenant := eoPlain + "run_tenant: meta.by\n" // eoFile's meta.by is "alice"

	resp, out := eoImport(t, srv, eoPlain, `,"tenant":"acme"`, change...)
	wantError(t, resp, out, http.StatusForbidden, "forbidden", "tenant needs an admin key")
	resp, out = eoImport(t, srv, fileTenant, "", change...)
	wantError(t, resp, out, http.StatusForbidden, "forbidden", "tenant needs an admin key")
	for _, bad := range []string{" acme", strings.Repeat("a", 257), "a\tb"} {
		if resp, out := eoImport(t, srv, eoPlain, `,"tenant":`+jsonText(bad)); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("tenant %q: %d %s, want 400", bad, resp.StatusCode, out)
		}
	}
	if n := eoRuns(t, srv); n != 0 {
		t.Fatalf("%d runs after refused imports, want 0", n)
	}

	for _, c := range []struct{ mapping, extra string }{
		{eoPlain, `,"tenant":"acme","external_id":"t-acme"`},
		{fileTenant, `,"tenant":"acme","external_id":"t-file"`}, // the file's tenant wins
		{eoPlain, `,"external_id":"t-none"`},
	} {
		resp, out := eoImport(t, srv, c.mapping, c.extra)
		var ans eoAnswer
		if err := json.Unmarshal(out, &ans); err != nil || resp.StatusCode != http.StatusOK || len(ans.Runs) != 1 {
			t.Fatalf("import %s: %d %s", c.extra, resp.StatusCode, out)
		}
		if c.extra == `,"external_id":"t-none"` && strings.Contains(string(out), `"tenant":`) {
			t.Fatalf("a run with no tenant answers a tenant key: %s", out)
		}
	}
	if got := strings.Join(etRuns(t, srv, ""), " "); got != "t-acme@acme t-file@alice t-none@" {
		t.Fatalf("every run: %s", got)
	}
	if got := strings.Join(etRuns(t, srv, "?tenant=acme"), " "); got != "t-acme@acme" {
		t.Fatalf("tenant acme: %s", got)
	}
	resp, out = srv.Do(t, "GET", "/admin/v1/eval/runs?tenant=%20acme", "")
	wantError(t, resp, out, http.StatusBadRequest, "invalid", "tenant must be at most 256 bytes of plain text, with no space at either end")

	dir := t.TempDir()
	file, mapping := filepath.Join(dir, "results.json"), filepath.Join(dir, "map.yaml")
	if err := os.WriteFile(file, []byte(eoFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mapping, []byte(eoPlain), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.MustCLI(t, "eval", "import", "--format", "json", "--file", file, "--map", mapping, "--tenant", "globex", "--external-id", "t-cli")
	if listed := srv.MustCLI(t, "eval", "list", "--tenant", "globex", "--json"); !strings.Contains(listed, `"t-cli"`) ||
		strings.Contains(listed, "t-acme") {
		t.Fatalf("eval list --tenant globex:\n%s", listed)
	}

	bound := tbNewKey(t, srv, `{"name":"acme-change","role":"change","tenant":"acme"}`)
	resp, out = srv.Do(t, "GET", "/admin/v1/eval/runs?tenant=acme", "", "Authorization", "Bearer "+bound)
	wantError(t, resp, out, http.StatusForbidden, "forbidden", "a key bound to a tenant may not use this route")

	// A label import takes no tenant.
	resp, out = srv.Do(t, "POST", "/admin/v1/eval/labels/import?format=csv", `{"file":"subject,rubric,labeler\n","tenant":"acme"}`)
	wantError(t, resp, out, http.StatusBadRequest, "invalid", "at, by, external_id and tenant are for bobr eval import only")
}
