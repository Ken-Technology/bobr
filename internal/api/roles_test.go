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
	fill := strings.NewReplacer("{kind}", "group", "{name}", "nope", "{id}", "1")
	checked := 0
	for _, rt := range api.New(srv.Parts).Routes() {
		if rt.Role == api.RoleNone || rt.Role == core.RoleCall {
			continue
		}
		method, path, _ := strings.Cut(rt.Pattern, " ")
		path = fill.Replace(path)
		resp, body := srv.Do(t, method, path, "{}", "Authorization", "Bearer "+keys[below[rt.Role]], core.HeaderReason, "test")
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"forbidden"`) {
			t.Errorf("%s with a %s key: %d %s, want 403 forbidden", rt.Pattern, below[rt.Role], resp.StatusCode, body)
		}
		resp, body = srv.Do(t, method, path, "{}", "Authorization", "Bearer "+keys[rt.Role], core.HeaderReason, "test")
		if resp.StatusCode == http.StatusForbidden {
			t.Errorf("%s with a %s key: 403 %s", rt.Pattern, rt.Role, body)
		}
		checked++
	}
	if checked < 19 { // the route table has 19 routes above call: 10 read, 4 change, 5 admin
		t.Fatalf("checked %d routes; the route table has more", checked)
	}
}
