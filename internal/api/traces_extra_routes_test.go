// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// Every route of the traces' second part answers 404 "<pattern> is not built yet" in its route's format, behind
// its role.
func TestTraceExtraRoutesNotBuilt(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	const trace = "0af7651916cd43dd8448eb211c80319c"

	var admin struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	for _, c := range []struct{ method, path, pattern string }{
		{"GET", "/admin/v1/traces/" + trace + "/graph", "GET /admin/v1/traces/{trace_id}/graph"},
		{"POST", "/admin/v1/eval/datasets/d/from-traces", "POST /admin/v1/eval/datasets/{name}/from-traces"},
	} {
		resp, body := srv.Do(t, c.method, c.path, "{}", core.HeaderReason, "test")
		if err := json.Unmarshal(body, &admin); resp.StatusCode != http.StatusNotFound || err != nil ||
			admin.Error.Code != "not_found" || admin.Error.Message != c.pattern+" is not built yet" {
			t.Errorf("%s %s: %d %s, want 404 not_found %q", c.method, c.path, resp.StatusCode, body, c.pattern+" is not built yet")
		}
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/eval/datasets/d/from-traces", "{}", core.HeaderReason, "test",
		"Authorization", "Bearer "+keys[core.RoleRead])
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("from-traces with a read key: %d %s, want 403", resp.StatusCode, body)
	}

	for _, c := range []struct{ path, pattern string }{
		{"/api/public/traces", "GET /api/public/traces"},
		{"/api/public/traces/" + trace, "GET /api/public/traces/{traceId}"},
		{"/api/public/observations", "GET /api/public/observations"},
		{"/api/public/observations/00f067aa0ba902b7", "GET /api/public/observations/{observationId}"},
		{"/api/public/sessions", "GET /api/public/sessions"},
		{"/api/public/sessions/sess-42", "GET /api/public/sessions/{sessionId}"},
		{"/api/public/scores", "GET /api/public/scores"},
		{"/api/public/v2/scores", "GET /api/public/v2/scores"},
		{"/api/public/v2/observations", "GET /api/public/v2/observations"},
		{"/api/public/v3/scores", "GET /api/public/v3/scores"},
	} {
		resp, body := langfuseGet(t, srv, c.path, keys[core.RoleRead])
		var lf map[string]string
		if err := json.Unmarshal(body, &lf); resp.StatusCode != http.StatusNotFound || err != nil || len(lf) != 2 ||
			lf["message"] != c.pattern+" is not built yet" || lf["error"] != "LangfuseNotFoundError" {
			t.Errorf("%s with a read key: %d %s, want 404 in Langfuse's shape", c.path, resp.StatusCode, body)
		}
		resp, body = langfuseGet(t, srv, c.path, keys[core.RoleCall])
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"ForbiddenError"`) {
			t.Errorf("%s with a call key: %d %s, want 403 in Langfuse's shape", c.path, resp.StatusCode, body)
		}
	}
}

// observability.traces.search_text is a bool: "yes" is refused by name, true is written and read back.
func TestTraceSearchTextWrite(t *testing.T) {
	srv := servertest.Start(t)
	out, errOut, code := srv.CLI(t, "set", "settings", "project", "--patch",
		`{"observability":{"traces":{"search_text":"yes"}}}`, "--reason", "test")
	if code == 0 || !strings.Contains(out+errOut, "search_text") {
		t.Fatalf("search_text \"yes\": exit %d, stdout %q, stderr %q; want a refusal naming search_text", code, out, errOut)
	}
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"observability":{"traces":{"search_text":true}}}`, "--reason", "test")
	var settings struct {
		Spec core.SettingsSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "settings", "project", "--json")), &settings); err != nil {
		t.Fatal(err)
	}
	if o := settings.Spec.Observability; o == nil || o.Traces == nil || !o.Traces.SearchText {
		t.Fatalf("settings after the write: %+v, want search_text true", o)
	}
}
