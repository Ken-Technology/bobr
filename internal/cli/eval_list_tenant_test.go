// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
)

// A server older than the runs list's tenant filter ignores it and answers every run. bobr eval list --tenant refuses
// that answer, under --json too, rather than print other tenants' runs as the tenant's; an answer of the tenant's runs
// only, or a list with no tenant asked, prints as before.
func TestEvalListRefusesAnotherTenantsRuns(t *testing.T) {
	body := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/v1/eval/runs" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	const run = `"kind":"import","status":"done","created_at":"2025-03-01T10:00:00Z"`
	const want = "listing eval runs by tenant needs a bobr server of v0.2.8 or newer"

	// An old server: no run answers a tenant.
	body = `{"runs":[{"id":"r1",` + run + `},{"id":"r2",` + run + `}]}`
	out, errOut, code := contractRun(t, srv.URL, "eval", "list", "--tenant", "acme", "--json")
	v := contractJSON(t, "eval list --tenant on an old server", out)
	if msg, _ := v["error"].(map[string]any)["message"].(string); code != cli.ExitAPI || contractErrorCode(v) != cli.CodeUnsupported ||
		!strings.Contains(msg, want) || errOut != "" {
		t.Fatalf("--json: exit %d, stdout %s, stderr %q; want exit %d and code %s", code, out, errOut, cli.ExitAPI, cli.CodeUnsupported)
	}
	out, errOut, code = contractRun(t, srv.URL, "eval", "list", "--tenant", "acme")
	if code != cli.ExitAPI || out != "" || !strings.HasPrefix(errOut, "error: ") || !strings.Contains(errOut, want) {
		t.Fatalf("table: exit %d, stdout %q, stderr %q; want exit %d and the error only", code, out, errOut, cli.ExitAPI)
	}
	if out, _, code = contractRun(t, srv.URL, "eval", "list", "--json"); code != cli.ExitOK || !strings.Contains(out, `"r2"`) {
		t.Fatalf("no tenant asked: exit %d, stdout %s", code, out)
	}

	// One run of the tenant is not enough: another tenant's run in the answer is refused too.
	body = `{"runs":[{"id":"r1","tenant":"acme",` + run + `},{"id":"r2","tenant":"globex",` + run + `}]}`
	if _, errOut, code = contractRun(t, srv.URL, "eval", "list", "--tenant", "acme"); code != cli.ExitAPI || !strings.Contains(errOut, want) {
		t.Fatalf("a globex run in acme's list: exit %d, stderr %q", code, errOut)
	}

	// A server with the filter: only the tenant's runs, or none.
	for _, b := range []string{`{"runs":[{"id":"r1","tenant":"acme",` + run + `}]}`, `{"runs":[]}`} {
		body = b
		if out, errOut, code = contractRun(t, srv.URL, "eval", "list", "--tenant", "acme"); code != cli.ExitOK || errOut != "" ||
			!strings.HasPrefix(out, "ID") {
			t.Fatalf("answer %s: exit %d, stdout %q, stderr %q", b, code, out, errOut)
		}
	}
}
