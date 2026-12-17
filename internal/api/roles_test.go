// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// rolesKeys creates one key per role through POST /admin/v1/keys and returns them by role.
func rolesKeys(t *testing.T, srv *servertest.Server) map[core.Role4Key]string {
	t.Helper()
	keys := map[core.Role4Key]string{core.RoleAdmin: srv.AdminKey}
	for _, role := range []core.Role4Key{core.RoleCall, core.RoleRead, core.RoleChange} {
		resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"k-`+string(role)+`","role":"`+string(role)+`"}`,
			core.HeaderReason, "test")
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s key: %d %s", role, resp.StatusCode, body)
		}
		var out struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(body, &out); err != nil || !strings.HasPrefix(out.Key, core.KeyPrefix) {
			t.Fatalf("create %s key: %v %s", role, err, body)
		}
		keys[role] = out.Key
	}
	return keys
}

func TestRolesEveryRoute(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	below := map[core.Role4Key]core.Role4Key{core.RoleRead: core.RoleCall, core.RoleChange: core.RoleRead, core.RoleAdmin: core.RoleChange}
	fill := strings.NewReplacer("{kind}", "group", "{name}", "nope", "{id}", "1", "{tenant}", "acme", "{session}", "chat-1")
	// Routes open to call whose handler needs admin or a grant: every key below admin without the grant gets the
	// handler's 403, and an admin key does not.
	byHandler := map[string]string{
		"DELETE /admin/v1/tenants/{tenant}/data":                      "deleting a tenant's data needs the admin role or the tenant_data grant",
		"DELETE /admin/v1/tenants/{tenant}/sessions/{session}/scores": "deleting a tenant's data needs the admin role or the tenant_data grant",
	}
	checked := 0
	for _, rt := range api.New(srv.Parts).Routes() {
		method, path, _ := strings.Cut(rt.Pattern, " ")
		path = fill.Replace(path)
		if msg, ok := byHandler[rt.Pattern]; ok {
			delete(byHandler, rt.Pattern)
			for _, role := range []core.Role4Key{core.RoleCall, core.RoleRead, core.RoleChange} {
				resp, body := srv.Do(t, method, path, "{}", "Authorization", "Bearer "+keys[role], core.HeaderReason, "test")
				if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), msg) {
					t.Errorf("%s with a %s key: %d %s, want 403 %q", rt.Pattern, role, resp.StatusCode, body, msg)
				}
			}
			if resp, body := srv.Do(t, method, path, "{}", "Authorization", "Bearer "+keys[core.RoleAdmin], core.HeaderReason, "test"); resp.StatusCode == http.StatusForbidden {
				t.Errorf("%s with an admin key: 403 %s", rt.Pattern, body)
			}
		}
		if rt.Role == api.RoleNone || rt.Role == core.RoleCall {
			continue
		}
		resp, body := srv.Do(t, method, path, "{}", "Authorization", "Bearer "+keys[below[rt.Role]], core.HeaderReason, "test")
		forbidden := `"forbidden"`
		if rt.Format == api.FormatLangfuse { // Langfuse names an error by its status
			forbidden = `"ForbiddenError"`
		}
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), forbidden) {
			t.Errorf("%s with a %s key: %d %s, want 403 forbidden", rt.Pattern, below[rt.Role], resp.StatusCode, body)
		}
		// Taking, submitting and skipping a label are for people: with no sign-in provider, an admin key.
		key := keys[rt.Role]
		switch rt.Pattern {
		case "POST /admin/v1/eval/labels/next", "POST /admin/v1/eval/labels/{item}/submit", "POST /admin/v1/eval/labels/{item}/skip":
			key = keys[core.RoleAdmin]
		}
		resp, body = srv.Do(t, method, path, "{}", "Authorization", "Bearer "+key, core.HeaderReason, "test")
		if resp.StatusCode == http.StatusForbidden {
			t.Errorf("%s with a %s key: 403 %s", rt.Pattern, rt.Role, body)
		}
		checked++
	}
	if checked < 19 { // the route table has 19 routes above call: 10 read, 4 change, 5 admin
		t.Fatalf("checked %d routes; the route table has more", checked)
	}
	for pattern := range byHandler {
		t.Errorf("%s is not in the route table", pattern)
	}
}

func TestRolesRoleAtLeast(t *testing.T) {
	order := []core.Role4Key{core.RoleCall, core.RoleRead, core.RoleChange, core.RoleAdmin}
	for i, have := range order {
		for j, need := range order {
			if got := api.RoleAtLeast(have, need); got != (i >= j) {
				t.Errorf("RoleAtLeast(%s, %s) = %t", have, need, got)
			}
		}
	}
	for _, have := range append(order, "owner", "") {
		if !api.RoleAtLeast(have, api.RoleNone) {
			t.Errorf("RoleAtLeast(%q, RoleNone) = false", have)
		}
	}
	for _, need := range order {
		for _, have := range []core.Role4Key{"owner", ""} {
			if api.RoleAtLeast(have, need) {
				t.Errorf("RoleAtLeast(%q, %s) = true", have, need)
			}
		}
	}
}

// TestRolesMatchOpenAPI ties the route table to api/openapi.yaml: each route's Role is its operation's
// x-bobr-role, and the file has no operation the table lacks.
func TestRolesMatchOpenAPI(t *testing.T) {
	data, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"` // path, then method or "parameters"
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	inFile := map[string]core.Role4Key{}
	for path, item := range doc.Paths {
		for method, v := range item {
			switch method {
			case "get", "put", "post", "delete", "patch":
			default:
				continue
			}
			op, _ := v.(map[string]any)
			role, _ := op["x-bobr-role"].(string)
			switch role {
			case "none", "bootstrap":
				role = string(api.RoleNone)
			case "call", "read", "change", "admin":
			default:
				t.Errorf("%s %s: x-bobr-role %q", strings.ToUpper(method), path, role)
			}
			inFile[strings.ToUpper(method)+" "+path] = core.Role4Key(role)
		}
	}
	routes := api.New(api.Parts{}).Routes()
	for _, rt := range routes {
		role, ok := inFile[rt.Pattern]
		switch {
		case !ok:
			t.Errorf("%s is in the route table, not in api/openapi.yaml", rt.Pattern)
		case role != rt.Role:
			t.Errorf("%s: the route table says %q, api/openapi.yaml %q", rt.Pattern, rt.Role, role)
		}
		delete(inFile, rt.Pattern)
	}
	for pattern := range inFile {
		t.Errorf("%s is in api/openapi.yaml, not in the route table", pattern)
	}
	if len(routes) < 33 {
		t.Fatalf("the route table has %d routes", len(routes))
	}
}

// TestRolesEndToEnd is acceptance step 16's role half: with a change key, a switch works and adding
// a vendor key is refused with 403, and exactly one change row (the one the webhook sends) is written.
func TestRolesEndToEnd(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a", "--price-input", "1", "--price-output", "2",
		"--thinking-levels", "low,medium,high")

	var created struct {
		Key    string      `json:"key"`
		APIKey core.APIKey `json:"api_key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "agent", "--role", "change", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Key, core.KeyPrefix) || created.APIKey.Role != core.RoleChange {
		t.Fatalf("created %+v", created)
	}
	before, err := srv.Store.ListChanges(ctx, "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	asAgent := func(header ...string) []string {
		return rolesAs(created.Key, header...)
	}

	// The switch works.
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/support.reply",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-2","thinking":"low","max_tokens":512}}}`,
		asAgent(core.HeaderReason, "test")...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch with a change key: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-2" {
		t.Fatalf("call after the switch: %d %s %s", resp.StatusCode, resp.Header.Get(core.HeaderModel), body)
	}

	// The vendor key is refused, through the API and through the CLI.
	resp, body = srv.Do(t, "PUT", "/admin/v1/secrets/fake-a", `{"value":"sk-new"}`, asAgent(core.HeaderReason, "rotate")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	srv.Env["BOBR_KEY"] = created.Key
	stdout, _, code := srv.CLI(t, "vendor", "key", "set", "fake-a", "--value", "sk-new", "--json")
	srv.Env["BOBR_KEY"] = srv.AdminKey
	if code == 0 || at(decode(t, []byte(stdout)), "error", "code") != "forbidden" {
		t.Fatalf("vendor key set with a change key: exit %d, stdout %q", code, stdout)
	}

	// Exactly one change row was written: the switch, by the change key.
	after, err := srv.Store.ListChanges(ctx, "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before)+1 {
		t.Fatalf("%d change rows written, want 1", len(after)-len(before))
	}
	if c := after[0]; c.Kind != core.KindOperation || c.Name != "support.reply" || c.Actor != "agent" || c.ActorKind != "key" {
		t.Fatalf("the change = %+v", c)
	}
}
