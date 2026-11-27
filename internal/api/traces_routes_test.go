// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// traceAdminRoutes are the trace store's admin routes, each answered by a stub until its task lands.
var traceAdminRoutes = []string{
	"GET /admin/v1/traces",
	"GET /admin/v1/traces/{trace_id}",
	"GET /admin/v1/traces/{trace_id}/spans/{span_id}",
	"GET /admin/v1/traces/{trace_id}/otlp",
	"GET /admin/v1/traces/{trace_id}/scores",
	"POST /admin/v1/traces/send",
	"DELETE /admin/v1/traces/{trace_id}",
	"POST /admin/v1/traces/delete",
	"GET /admin/v1/sessions",
	"GET /admin/v1/sessions/{session_id}",
	"GET /admin/v1/sessions/{session_id}/scores",
	"GET /admin/v1/users",
	"GET /admin/v1/users/{user_id}",
	"GET /admin/v1/comments",
	"POST /admin/v1/comments",
	"DELETE /admin/v1/comments/{id}",
	"GET /admin/v1/media/{id}",
}

// traceLangfuseRoutes are the Langfuse-shaped trace routes.
var traceLangfuseRoutes = []string{
	"POST /api/public/otel/v1/traces",
	"GET /api/public/projects",
	"POST /api/public/scores",
	"POST /api/public/ingestion",
	"POST /api/public/media",
	"PUT /api/public/media/{id}/upload",
	"PATCH /api/public/media/{id}",
}

var traceParams = strings.NewReplacer("{trace_id}", "0af7651916cd43dd8448eb211c80319c", "{span_id}", "b7ad6b7169203331",
	"{session_id}", "sess-42", "{user_id}", "user-7", "{id}", "01900000-0000-7000-8000-000000000001")

// doPattern sends a request to a route pattern with its parameters filled, {} as the body of a write, and the
// given headers.
func doPattern(t *testing.T, srv *servertest.Server, pattern string, header ...string) (*http.Response, []byte) {
	t.Helper()
	method, path, _ := strings.Cut(pattern, " ")
	body := ""
	if method == "POST" || method == "PUT" || method == "PATCH" {
		body = "{}"
	}
	return srv.Do(t, method, traceParams.Replace(path), body, header...)
}

// wantLangfuseNotBuilt checks a 404 in the Langfuse routes' error format: Langfuse's {"message", "error"} once
// its task builds that format, the admin shape it is written as until then.
func wantLangfuseNotBuilt(t *testing.T, resp *http.Response, body []byte, pattern string) {
	t.Helper()
	msg := pattern + " is not built yet"
	var v map[string]any
	if resp.StatusCode != http.StatusNotFound || json.Unmarshal(body, &v) != nil {
		t.Fatalf("%s: %d %s, want a JSON 404", pattern, resp.StatusCode, body)
	}
	if e, ok := v["error"].(map[string]any); ok && len(v) == 1 && e["code"] == "not_found" && e["message"] == msg {
		return
	}
	if _, ok := v["error"].(string); ok && len(v) == 2 && v["message"] == msg {
		return
	}
	t.Fatalf("%s: %s, want the Langfuse format with %q", pattern, body, msg)
}

// Each trace route answers 404 not_found "<pattern> is not built yet", behind its role.
func TestTraceRoutesNotBuilt(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	for _, pattern := range traceAdminRoutes {
		if pattern == "GET /admin/v1/traces/{trace_id}" { // built by task 41: traces_test.go
			continue
		}
		if pattern == "GET /admin/v1/traces/{trace_id}/spans/{span_id}" || pattern == "GET /admin/v1/media/{id}" {
			continue // built by task 44: trace_text_test.go
		}
		if pattern == "GET /admin/v1/traces" { // built by task 46: traces_list_test.go
			continue
		}
		if strings.Contains(pattern, " /admin/v1/comments") { // built by task 51: trace_comments_test.go
			continue
		}
		if strings.HasSuffix(pattern, "/scores") { // built by task 50: trace_scores_test.go
			continue
		}
		if strings.HasSuffix(pattern, "/otlp") || strings.HasPrefix(pattern, "POST /admin/v1/traces/") ||
			strings.HasPrefix(pattern, "DELETE /admin/v1/traces/") { // built by task 52: traces_export_test.go
			continue
		}
		switch pattern { // built by task 48: sessions_test.go
		case "GET /admin/v1/sessions", "GET /admin/v1/sessions/{session_id}", "GET /admin/v1/users", "GET /admin/v1/users/{user_id}":
			continue
		}
		resp, body := doPattern(t, srv, pattern, "Authorization", "Bearer "+keys[core.RoleAdmin], core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusNotFound, "not_found", pattern+" is not built yet")
	}
	for _, pattern := range []string{"POST /admin/v1/traces/send", "DELETE /admin/v1/traces/{trace_id}",
		"POST /admin/v1/traces/delete", "POST /admin/v1/comments"} {
		resp, body := doPattern(t, srv, pattern, "Authorization", "Bearer "+keys[core.RoleRead], core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
	for _, pattern := range []string{"GET /admin/v1/traces", "GET /admin/v1/sessions", "DELETE /admin/v1/comments/{id}"} {
		resp, body := doPattern(t, srv, pattern, "Authorization", "Bearer "+keys[core.RoleCall])
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}

	got := map[string]bool{}
	for _, rt := range api.New(srv.Parts).Routes() {
		got[rt.Pattern] = true
	}
	for _, p := range append(append([]string{}, traceAdminRoutes...), traceLangfuseRoutes...) {
		if !got[p] {
			t.Errorf("Routes() has no %s", p)
		}
	}
}

// The Langfuse-shaped trace routes answer in their own format; the upload takes no key; /api/public is the API's.
func TestLangfuseTraceRoutes(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Web = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<!doctype html>web app")) })
	})
	keys := rolesKeys(t, srv)
	for _, pattern := range traceLangfuseRoutes {
		resp, body := doPattern(t, srv, pattern, "Authorization", "Bearer "+keys[core.RoleCall])
		wantLangfuseNotBuilt(t, resp, body, pattern)
	}

	// The upload is signed by its query, not a key: with no key it reaches its handler, not 401.
	resp, body := srv.Do(t, "PUT", "/api/public/media/x/upload", "", "Authorization", "")
	wantLangfuseNotBuilt(t, resp, body, "PUT /api/public/media/{id}/upload")
	resp, body = srv.Do(t, "GET", "/api/public/projects", "", "Authorization", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/public/projects with no key: %d %s, want 401", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "GET", "/api/public/nope", "")
	if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") ||
		strings.Contains(string(body), "web app") {
		t.Errorf("GET /api/public/nope: %d %q %s, want the JSON 404", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
}

// observability.traces is written through the settings object: a sample of 2 is refused with its path, and a
// sample of 0.5 is stored and read back.
func TestTraceSettingsWrite(t *testing.T) {
	srv := servertest.Start(t)
	out, errOut, code := srv.CLI(t, "set", "settings", "project", "--patch", `{"observability":{"traces":{"sample":2}}}`, "--reason", "test")
	if code == 0 || !strings.Contains(out+errOut, "observability.traces.sample") {
		t.Fatalf("sample 2: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"observability":{"traces":{"sample":0.5}}}`, "--reason", "test")
	var settings core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "settings", "--json")), &settings); err != nil {
		t.Fatal(err)
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(settings.Spec, &spec); err != nil || spec.Observability == nil || spec.Observability.Traces == nil ||
		spec.Observability.Traces.Sample == nil || *spec.Observability.Traces.Sample != 0.5 {
		t.Fatalf("get settings: %v %s", err, settings.Spec)
	}
}
