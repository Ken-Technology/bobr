// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// abRoutes are the A/B routes with the lowest role each allows.
var abRoutes = []struct {
	pattern string
	role    core.Role4Key
}{
	{"GET /admin/v1/experiments", core.RoleRead},
	{"POST /admin/v1/experiments/{name}/stop", core.RoleChange},
	{"POST /admin/v1/experiments/{name}/conclude", core.RoleChange},
	{"GET /admin/v1/experiments/{name}/report", core.RoleRead},
	{"GET /admin/v1/experiments/{name}/history", core.RoleRead},
	{"POST /admin/v1/experiments/{name}/replay", core.RoleChange},
	{"GET /admin/v1/operations/{name}/plan", core.RoleRead},
	{"POST /admin/v1/operations/{name}/variants", core.RoleChange},
	{"PATCH /admin/v1/operations/{name}/variants/{variant}", core.RoleChange},
	{"DELETE /admin/v1/operations/{name}/variants/{variant}", core.RoleChange},
	{"POST /v1/outcomes", core.RoleCall},
	{"GET /admin/v1/outcomes", core.RoleRead},
}

// TestABRoutesAnswerNotBuilt: each A/B route checks the role first, then answers 404 not built yet.
func TestABRoutesAnswerNotBuilt(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	fill := strings.NewReplacer("{name}", "x", "{variant}", "concise")
	for _, rt := range abRoutes {
		method, path, _ := strings.Cut(rt.pattern, " ")
		resp, body := srv.Do(t, method, fill.Replace(path), "{}", "Authorization", "Bearer "+keys[rt.role], core.HeaderReason, "test")
		if resp.StatusCode != http.StatusNotFound || at(decode(t, body), "error", "code") != "not_found" ||
			at(decode(t, body), "error", "message") != rt.pattern+" is not built yet" {
			t.Errorf("%s with a %s key: %d %s, want 404 not built yet", rt.pattern, rt.role, resp.StatusCode, body)
		}
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/experiments/x/start", "{}", "Authorization", "Bearer "+keys[core.RoleRead],
		core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

// abDraft is a draft experiment on support.draft.
const abDraft = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"error_rate","max_worse":0.02}]}`

// abSlice is refsSlice with operation support.draft, which has variants default and concise.
func abSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := refsSlice(t)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/support.draft", `{"spec":{"group":"support","type":"chat",`+
		`"settings":{"model":"small-1"},"variants":[{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"max_tokens":200}}]}}`,
		core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put operation support.draft: %d %s", resp.StatusCode, body)
	}
	return srv
}

// TestExperimentKindRoundTrip: an experiment is a registry object that export writes after the operations and
// apply reads back with no change.
func TestExperimentKindRoundTrip(t *testing.T) {
	srv := abSlice(t)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/experiment/draft-concise", `{"spec":`+abDraft+`}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put experiment draft-concise: %d %s", resp.StatusCode, body)
	}

	exported := srv.MustCLI(t, "export")
	op, exp := strings.Index(exported, "name: support.draft"), strings.Index(exported, "kind: experiment")
	if op < 0 || exp < op || !strings.Contains(exported[exp:], "name: draft-concise") {
		t.Fatalf("export does not hold experiment draft-concise after operation support.draft:\n%s", exported)
	}
	path := filepath.Join(t.TempDir(), "registry.yaml")
	if err := os.WriteFile(path, []byte(exported), 0o600); err != nil {
		t.Fatal(err)
	}
	out, stderr, code := srv.CLI(t, "apply", path, "--dry-run")
	if code != 0 || out != "no changes\n" {
		t.Fatalf("apply --dry-run of the export: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

// TestExperimentRefsOverHTTP: a draft naming a missing operation or control answers 400; deleting the operation
// under a draft answers 409; a concluded experiment blocks nothing.
func TestExperimentRefsOverHTTP(t *testing.T) {
	srv := abSlice(t)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/experiment/x1", `{"spec":{"operation":"nope","primary":{"metric":"cost_per_call"}}}`,
		core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"this change names objects that do not exist: experiment x1 names operation nope, which does not exist")
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/experiment/x1",
		`{"spec":{"operation":"support.draft","control":"gone","primary":{"metric":"cost_per_call"}}}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "experiment x1 names control gone, which operation support.draft does not have")

	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/experiment/draft-concise", `{"spec":`+abDraft+`}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put experiment draft-concise: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/objects/operation/support.draft", "", core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusConflict, "conflict", "operation support.draft is still used by experiment draft-concise")
	// Removing the control variant leaves the operation in place, so the rule answers 400, not 409.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/operation/support.draft", `{"spec":{"group":"support","type":"chat",`+
		`"settings":{"model":"small-1"},"variants":[{"name":"concise","weight":100}]}}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "experiment draft-concise names control default, which operation support.draft does not have")

	// The state guard refuses a draft turned concluded, so the concluded one is a new object.
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/experiment/draft-concise", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete draft-concise: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/experiment/draft-concise", `{"spec":{"operation":"support.draft",`+
		`"primary":{"metric":"cost_per_call"},"state":"concluded","started_at":"2026-11-02T09:00:00Z","ended_at":"2026-11-09T09:00:00Z",`+
		`"end_reason":"concluded","shipped":"concise"}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("conclude draft-concise: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/operation/support.draft", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete support.draft under a concluded experiment: %d %s", resp.StatusCode, body)
	}
}
