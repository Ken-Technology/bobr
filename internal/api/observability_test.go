// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// observabilityRoutes are the workstream's routes, each answered by a stub until its task lands.
var observabilityRoutes = []string{
	"GET /admin/v1/views",
	"GET /admin/v1/views/{name}",
	"PUT /admin/v1/views/{name}",
	"DELETE /admin/v1/views/{name}",
	"GET /admin/v1/alerts",
	"GET /admin/v1/alerts/{name}/events",
	"POST /admin/v1/channels/{name}/test",
	"GET /admin/v1/otel/status",
	"POST /admin/v1/otel/replay",
	"POST /admin/v1/analytics/rebuild",
	"GET /metrics",
}

// Each new route answers 404 not_found "<pattern> is not built yet", behind its role.
func TestObservabilityRoutesNotBuilt(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	do := func(pattern string, role core.Role4Key) (*http.Response, []byte) {
		method, path, _ := strings.Cut(pattern, " ")
		path = strings.ReplaceAll(path, "{name}", "local")
		body := ""
		if method == "POST" || method == "PUT" {
			body = "{}"
		}
		return srv.Do(t, method, path, body, "Authorization", "Bearer "+keys[role])
	}
	for _, pattern := range observabilityRoutes {
		resp, body := do(pattern, core.RoleAdmin)
		wantError(t, resp, body, http.StatusNotFound, "not_found", pattern+" is not built yet")
	}
	for _, c := range []struct {
		pattern string
		role    core.Role4Key
	}{
		{"POST /admin/v1/otel/replay", core.RoleRead},
		{"POST /admin/v1/otel/exporters/{name}/test", core.RoleRead},
		{"POST /admin/v1/channels/{name}/test", core.RoleRead},
		{"POST /admin/v1/analytics/rebuild", core.RoleRead},
		{"POST /admin/v1/analytics/rebuild", core.RoleChange},
		{"GET /metrics", core.RoleCall},
		{"POST /admin/v1/query", core.RoleCall},
	} {
		resp, body := do(c.pattern, c.role)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s with a %s key: %d %s, want 403", c.pattern, c.role, resp.StatusCode, body)
		}
	}
	// POST /otlp/v1/traces is built (task 08), behind role call: an empty export from a call key is taken.
	if resp, body := do("POST /otlp/v1/traces", core.RoleCall); resp.StatusCode != http.StatusOK {
		t.Errorf("POST /otlp/v1/traces with a call key: %d %s, want 200", resp.StatusCode, body)
	}

	var got []string
	for _, rt := range api.New(srv.Parts).Routes() {
		for _, p := range observabilityRoutes {
			if rt.Pattern == p {
				got = append(got, p)
			}
		}
	}
	if len(got) != len(observabilityRoutes) {
		t.Fatalf("Routes() has %d of the %d observability routes: %v", len(got), len(observabilityRoutes), got)
	}
}

// /otlp and /metrics belong to the API: a path there that no route has answers the JSON 404, never the web app.
func TestObservabilityAPIPaths(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Web = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<!doctype html>web app")) })
	})
	resp, body := srv.Do(t, "GET", "/app/calls", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "web app") {
		t.Fatalf("GET /app/calls: %d %s, want the web app", resp.StatusCode, body)
	}
	for _, c := range [][2]string{{"GET", "/otlp/v1/traces"}, {"GET", "/otlp"}, {"HEAD", "/otlp/v1/logs"}, {"POST", "/metrics"}} {
		resp, body := srv.Do(t, c[0], c[1], "")
		if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") ||
			strings.Contains(string(body), "web app") {
			t.Errorf("%s %s: %d %q %s, want the JSON 404", c[0], c[1], resp.StatusCode, resp.Header.Get("Content-Type"), body)
		}
	}
}

// The call list takes source otel, and refuses q until the filter grammar is built rather than ignore it.
func TestCallsSourceOtelAndQ(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/calls?source=otel", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("source=otel: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?source=nope", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "source must be gateway, ingest, import, playground, eval or otel")
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?q=vendor:fake-a", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"q is not built yet: the filter grammar on the call list comes with observability task 14")
}

// A change key writes an alert that names a channel of the settings, and one that names a missing channel is refused.
func TestAlertWriteNamesMissingChannel(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "set", "settings", "project", "--patch",
		`{"observability":{"channels":{"hook":{"type":"webhook","url":"http://127.0.0.1:9/hook"}}}}`, "--reason", "test")

	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "agent", "--role", "change", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = created.Key
	defer func() { srv.Env["BOBR_KEY"] = admin }()

	spec := func(channel string) string {
		return `{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.5},"notify":["` + channel + `"]}`
	}
	srv.MustCLI(t, "set", "alert", "support-errors", "--spec", spec("hook"), "--reason", "test")
	out, errOut, code := srv.CLI(t, "set", "alert", "support-errors", "--spec", spec("nope"), "--reason", "test")
	if code != cli.ExitAPI || !strings.Contains(out+errOut, "alert support-errors names channel nope") {
		t.Fatalf("an alert that names channel nope: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	var list []core.Object
	listed := srv.MustCLI(t, "list", "alert", "--json")
	if err := json.Unmarshal([]byte(listed), &list); err != nil {
		t.Fatalf("list alert --json: %v: %s", err, listed)
	}
	if len(list) != 1 || list[0].Name != "support-errors" || list[0].Kind != core.KindAlert || !strings.Contains(string(list[0].Spec), `"hook"`) {
		t.Fatalf("list alert --json: %s", listed)
	}
}
