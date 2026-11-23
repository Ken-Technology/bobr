// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// A key reaches only its own project: routes never name the project, and
// nothing a key of project a sends reads or changes project b.
func TestProjectIsolation(t *testing.T) {
	srv := servertest.StartEmpty(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	ctx := context.Background()
	keys := map[string]string{}
	for _, name := range []string{"a", "b"} {
		resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"`+name+`"}`, "Authorization", "Bearer tok")
		if resp.StatusCode != 201 {
			t.Fatalf("project %s: %d %s", name, resp.StatusCode, body)
		}
		keys[name], _ = decode(t, body)["key"].(string)
	}
	as := func(project, method, path, body string, header ...string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, method, path, body, append([]string{"Authorization", "Bearer " + keys[project]}, header...)...)
	}
	reason := []string{"X-Bobr-Reason", "test"}

	for _, name := range []string{"only-b", "shared"} {
		if resp, body := as("b", "PUT", "/admin/v1/objects/group/"+name, `{"spec":{"owners":["b@example.com"]}}`, reason...); resp.StatusCode != 200 {
			t.Fatalf("b puts %s: %d %s", name, resp.StatusCode, body)
		}
	}
	if resp, body := as("b", "PUT", "/admin/v1/secrets/vk", `{"value":"sk-b"}`, reason...); resp.StatusCode != 204 {
		t.Fatalf("b puts its secret: %d %s", resp.StatusCode, body)
	}
	lastB, _ := srv.Store.LastChangeID(ctx, "b")

	// a cannot read, list, delete or version-check b's objects.
	resp, body := as("a", "GET", "/admin/v1/objects/group/only-b", "")
	wantError(t, resp, body, 404, "not_found", "")
	resp, body = as("a", "GET", "/admin/v1/objects/group", "")
	if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("a lists groups: %d %s", resp.StatusCode, body)
	}
	resp, body = as("a", "DELETE", "/admin/v1/objects/group/only-b", "", reason...)
	wantError(t, resp, body, 404, "not_found", "")
	resp, body = as("a", "PUT", "/admin/v1/objects/group/only-b", `{"spec":{},"expected_version":1}`, reason...)
	wantError(t, resp, body, 409, "conflict", "")

	// a writing the same names writes its own objects and secret, never b's.
	resp, body = as("a", "PUT", "/admin/v1/objects/group/shared", `{"spec":{"owners":["a@example.com"]}}`, reason...)
	if v := decode(t, body); resp.StatusCode != 200 || at(v, "object", "project") != "a" || at(v, "object", "version") != 1.0 {
		t.Fatalf("a puts shared: %d %s", resp.StatusCode, body)
	}
	if resp, body := as("a", "PUT", "/admin/v1/secrets/vk", `{"value":"sk-a"}`, reason...); resp.StatusCode != 204 {
		t.Fatalf("a puts vk: %d %s", resp.StatusCode, body)
	}
	for _, name := range []string{"only-b", "shared"} {
		obj, err := srv.Store.GetObject(ctx, "b", core.KindGroup, name)
		if err != nil {
			t.Fatal(err)
		}
		var spec any
		_ = json.Unmarshal(obj.Spec, &spec)
		if obj.Version != 1 || !sameJSON(t, spec, `{"owners":["b@example.com"]}`) {
			t.Fatalf("b's %s after a's writes: %+v %v", name, obj, err)
		}
	}
	sealed, err := srv.Store.GetSecret(ctx, "b", "vk")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := srv.Parts.Box.Open(sealed, secretbox.SecretAAD("b", "vk")); err != nil || string(plain) != "sk-b" {
		t.Fatalf("b's secret after a's write: %q %v", plain, err)
	}
	if _, err := srv.Parts.Box.Open(sealed, secretbox.SecretAAD("a", "vk")); err == nil {
		t.Fatal("b's sealed secret opens as a's")
	}

	// Changes: a's writes are a's changes only, and a's status reports a's position.
	// GET /admin/v1/changes is not built yet; it reads the same project-scoped store call.
	if last, _ := srv.Store.LastChangeID(ctx, "b"); last != lastB {
		t.Fatalf("a's writes moved b's last change from %d to %d", lastB, last)
	}
	changes, err := srv.Store.ListChanges(ctx, "a", "", "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range changes {
		if ch.Project != "a" || ch.Name == "only-b" {
			t.Fatalf("a's changes hold %+v", ch)
		}
	}
	lastA, _ := srv.Store.LastChangeID(ctx, "a")
	resp, body = as("a", "GET", "/admin/v1/status", "")
	if v := decode(t, body); resp.StatusCode != 200 || v["project"] != "a" || v["last_change_id"] != float64(lastA) {
		t.Fatalf("a's status: %d %s, want project a at change %d", resp.StatusCode, body, lastA)
	}
}
