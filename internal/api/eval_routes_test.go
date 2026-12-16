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

// Every eval route sits behind its role: a key one role below it answers 403, POST /v1/scores with no
// key answers 401, and a key of its role gets past the key check, whatever the handler then answers.
func TestEvalRoutesBehindTheirRoles(t *testing.T) {
	srv := servertest.Start(t)
	keys := map[core.Role4Key]string{core.RoleAdmin: srv.AdminKey}
	for _, role := range []core.Role4Key{core.RoleCall, core.RoleRead, core.RoleChange} {
		var created struct {
			Key string `json:"key"`
		}
		out := srv.MustCLI(t, "key", "create", "evals-"+string(role), "--role", string(role), "--json")
		if err := json.Unmarshal([]byte(out), &created); err != nil || created.Key == "" {
			t.Fatalf("key create %s: %v: %s", role, err, out)
		}
		keys[role] = created.Key
	}
	below := map[core.Role4Key]core.Role4Key{core.RoleRead: core.RoleCall, core.RoleChange: core.RoleRead, core.RoleAdmin: core.RoleChange}
	id, item := core.NewID(), core.NewID()
	routes := []struct {
		method, path string
		role         core.Role4Key
	}{
		{"GET", "/admin/v1/eval/datasets", core.RoleRead},
		{"PUT", "/admin/v1/eval/datasets/d1", core.RoleChange},
		{"GET", "/admin/v1/eval/datasets/d1", core.RoleRead},
		{"DELETE", "/admin/v1/eval/datasets/d1", core.RoleChange},
		{"GET", "/admin/v1/eval/datasets/d1/cases", core.RoleRead},
		{"POST", "/admin/v1/eval/datasets/d1/cases", core.RoleChange},
		{"DELETE", "/admin/v1/eval/datasets/d1/cases/c01", core.RoleChange},
		{"POST", "/admin/v1/eval/datasets/d1/from-calls", core.RoleChange},
		{"POST", "/admin/v1/eval/datasets/d1/revert", core.RoleChange},
		{"POST", "/admin/v1/eval/datasets/d1/rename", core.RoleChange},
		{"POST", "/admin/v1/eval/datasets/delete", core.RoleChange},
		{"POST", "/admin/v1/eval/datasets/update", core.RoleChange},
		{"POST", "/admin/v1/eval/datasets/d1/from-traces", core.RoleChange}, // observability task 70
		{"GET", "/admin/v1/eval/runs", core.RoleRead},
		{"POST", "/admin/v1/eval/runs", core.RoleChange},
		{"GET", "/admin/v1/eval/runs/" + id, core.RoleRead},
		{"POST", "/admin/v1/eval/runs/" + id + "/stop", core.RoleChange},
		{"GET", "/admin/v1/eval/runs/" + id + "/results", core.RoleRead},
		{"GET", "/admin/v1/eval/runs/" + id + "/results/c01", core.RoleRead},
		{"GET", "/admin/v1/eval/runs/" + id + "/cases", core.RoleRead},
		{"GET", "/admin/v1/eval/runs/" + id + "/diff", core.RoleRead},
		{"GET", "/admin/v1/eval/runs/" + id + "/gate", core.RoleRead},
		{"GET", "/admin/v1/eval/runs/" + id + "/checks", core.RoleRead},
		{"POST", "/admin/v1/eval/runs/" + id + "/rescore", core.RoleChange},
		{"POST", "/admin/v1/eval/runs/" + id + "/results", core.RoleChange},
		{"POST", "/admin/v1/eval/runs/" + id + "/finish", core.RoleChange},
		{"GET", "/admin/v1/eval/runs/" + id + "/export", core.RoleRead},
		{"POST", "/admin/v1/eval/import", core.RoleChange},
		{"POST", "/admin/v1/eval/labels/import", core.RoleAdmin},
		{"POST", "/admin/v1/eval/import/langfuse", core.RoleAdmin},
		{"GET", "/admin/v1/eval/judges/j1", core.RoleRead},
		{"GET", "/admin/v1/eval/judges/j1/calibration", core.RoleRead},
		{"GET", "/admin/v1/eval/judges/j1/verdicts", core.RoleRead},
		{"POST", "/admin/v1/eval/judges/j1/calibrate", core.RoleChange},
		{"GET", "/admin/v1/eval/judges/j1/disagreements", core.RoleRead},
		{"GET", "/admin/v1/eval/labels", core.RoleRead},
		{"POST", "/admin/v1/eval/labels/enqueue", core.RoleChange},
		{"POST", "/admin/v1/eval/labels/next", core.RoleChange},
		{"POST", "/admin/v1/eval/labels/" + item + "/submit", core.RoleChange},
		{"POST", "/admin/v1/eval/labels/" + item + "/skip", core.RoleChange},
		{"POST", "/v1/scores", core.RoleCall},
		{"GET", "/admin/v1/calls/" + id + "/scores", core.RoleRead},
	}

	// The table holds every eval route of the route table.
	evalRoutes := 0
	for _, rt := range api.New(srv.Parts).Routes() {
		if strings.Contains(rt.Pattern, "/admin/v1/eval/") || rt.Pattern == "POST /v1/scores" ||
			rt.Pattern == "GET /admin/v1/calls/{id}/scores" {
			evalRoutes++
		}
	}
	if evalRoutes != len(routes) {
		t.Fatalf("the route table has %d eval routes, this test %d", evalRoutes, len(routes))
	}

	for _, rt := range routes {
		name := rt.method + " " + rt.path
		if rt.role == core.RoleCall {
			resp, body := srv.Do(t, rt.method, rt.path, "{}", "Authorization", "")
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s with no key: %d %s, want 401", name, resp.StatusCode, body)
			}
		} else {
			low := below[rt.role]
			resp, body := srv.Do(t, rt.method, rt.path, "{}", "Authorization", "Bearer "+keys[low], core.HeaderReason, "test")
			if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"forbidden"`) {
				t.Errorf("%s with a %s key: %d %s, want 403 forbidden", name, low, resp.StatusCode, body)
			}
		}
		// Taking, submitting and skipping a label are for people: with no sign-in provider, an admin key.
		key := keys[rt.role]
		if strings.HasPrefix(rt.path, "/admin/v1/eval/labels/") && rt.role == core.RoleChange && !strings.HasSuffix(rt.path, "/enqueue") {
			key = keys[core.RoleAdmin]
		}
		resp, body := srv.Do(t, rt.method, rt.path, "{}", "Authorization", "Bearer "+key, core.HeaderReason, "test")
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusMethodNotAllowed:
			t.Errorf("%s with a %s key: %d %s", name, rt.role, resp.StatusCode, body)
		}
	}
}
