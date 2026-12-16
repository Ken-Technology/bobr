// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/gate"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// decode unmarshals a response body into a generic JSON value.
func decode(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("not a JSON object: %v: %s", err, body)
	}
	return v
}

// at walks a decoded JSON value: at(v, "error", "code").
func at(v any, path ...string) any {
	for _, p := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[p]
	}
	return v
}

// wantError checks a status and an admin-format error code, and the message when message is not "".
func wantError(t *testing.T, resp *http.Response, body []byte, status int, code, message string) {
	t.Helper()
	if resp.StatusCode != status {
		t.Fatalf("status %d, want %d: %s", resp.StatusCode, status, body)
	}
	v := decode(t, body)
	if at(v, "error", "code") != code {
		t.Fatalf("error code %v, want %s: %s", at(v, "error", "code"), code, body)
	}
	if message != "" && at(v, "error", "message") != message {
		t.Fatalf("error message %q, want %q", at(v, "error", "message"), message)
	}
}

func sameJSON(t *testing.T, got any, want string) bool {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(got, w)
}

func TestHealthz(t *testing.T) {
	srv := servertest.StartEmpty(t)
	resp, body := srv.Do(t, "GET", "/healthz", "")
	if resp.StatusCode != 200 || !sameJSON(t, decode(t, body), `{"ok":true,"sign_in":"key"}`) {
		t.Fatalf("healthz: %d %s", resp.StatusCode, body)
	}
	oidc := servertest.StartEmpty(t, func(p *api.Parts) { p.SignIn = "oidc" })
	resp, body = oidc.Do(t, "GET", "/healthz", "")
	if resp.StatusCode != 200 || !sameJSON(t, decode(t, body), `{"ok":true,"sign_in":"oidc"}`) {
		t.Fatalf("healthz with oidc: %d %s", resp.StatusCode, body)
	}
}

func TestKeyCheck(t *testing.T) {
	srv := servertest.Start(t)

	resp, body := srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "")
	wantError(t, resp, body, 401, "unauthorized", "missing API key")
	resp, body = srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "Bearer "+core.KeyPrefix+strings.Repeat("x", 40))
	wantError(t, resp, body, 401, "unauthorized", "invalid API key")

	resp, body = srv.Do(t, "GET", "/admin/v1/status", "")
	if resp.StatusCode != 200 {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	v := decode(t, body)
	if v["ready"] != true || v["project"] != "demo" || v["version"] != "test" || v["last_change_id"] == nil {
		t.Fatalf("status: %s", body)
	}

	// The OpenAI and Anthropic routes answer a key failure in their own formats.
	resp, body = srv.Do(t, "GET", "/v1/models", "", "Authorization", "")
	v = decode(t, body)
	if resp.StatusCode != 401 || at(v, "error", "type") != "invalid_request_error" || at(v, "error", "code") != "unauthorized" {
		t.Fatalf("openai format: %d %s", resp.StatusCode, body)
	}
	if _, ok := at(v, "error").(map[string]any)["param"]; !ok {
		t.Fatalf("openai format has no param: %s", body)
	}
	resp, body = srv.Do(t, "POST", "/v1/messages", "{}", "Authorization", "", "x-api-key", "bobr_wrong")
	v = decode(t, body)
	if resp.StatusCode != 401 || v["type"] != "error" || at(v, "error", "type") != "authentication_error" {
		t.Fatalf("anthropic format: %d %s", resp.StatusCode, body)
	}
	// x-api-key carries a valid key on the Anthropic route, and only there.
	resp, body = srv.Do(t, "POST", "/v1/messages", "{}", "Authorization", "", "x-api-key", srv.AdminKey)
	if resp.StatusCode != 400 || at(decode(t, body), "error", "type") != "invalid_request_error" || resp.Header.Get(core.HeaderCallID) == "" {
		t.Fatalf("anthropic route with x-api-key: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "", "x-api-key", srv.AdminKey)
	wantError(t, resp, body, 401, "unauthorized", "missing API key")

	// A revoked key is refused. A second admin key first: the project's last one cannot be revoked.
	keys, err := srv.Store.ListKeys(context.Background(), "demo")
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys: %+v %v", keys, err)
	}
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	second := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin-2", Role: core.RoleAdmin, Prefix: "bobr_admin2p"}
	if _, err := srv.Store.CreateKey(context.Background(), second, "admin-2-hash", audit); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.Store.RevokeKey(context.Background(), "demo", keys[0].ID, audit); err != nil {
		t.Fatal(err)
	}
	// Revoked in the database only, with no registry reload, as another process's revoke is: the key check asks
	// the database about a key it holds, so the next request is refused.
	resp, body = srv.Do(t, "GET", "/admin/v1/status", "")
	wantError(t, resp, body, 401, "unauthorized", "invalid API key")
}

// The status answers the circuit breaker's thresholds the server's gate runs with.
func TestStatusBreaker(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/status", "")
	v := decode(t, body)
	if resp.StatusCode != 200 || !sameJSON(t, v["breaker"],
		`{"failures":5,"cool_down_ms":30000,"vendor_cool_down_ms":300000,"max_open_ms":3600000,"slow_timeout_ms":5000}`) {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	if v["ready"] != true || v["project"] != "demo" || v["version"] != "test" || v["last_change_id"] == nil || v["skipped_objects"] == nil {
		t.Fatalf("status lost a field: %s", body)
	}
}

// The status reads breaker from the server's gate, not from the defaults, and adds no field but breaker.
func TestStatusBreakerFollowsTheGate(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Gate = gate.New(p.Clock, nil, gate.Options{Threshold: 3, CoolDown: 1500 * time.Millisecond, VendorCoolDown: 90 * time.Minute})
	})
	resp, body := srv.Do(t, "GET", "/admin/v1/status", "")
	v := decode(t, body)
	if resp.StatusCode != 200 || !sameJSON(t, v["breaker"],
		`{"failures":3,"cool_down_ms":1500,"vendor_cool_down_ms":5400000,"max_open_ms":3600000,"slow_timeout_ms":5000}`) {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	keys := []string{}
	for k := range v {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"breaker", "last_change_id", "project", "ready", "skipped_objects", "version"}; !slices.Equal(keys, want) {
		t.Fatalf("status fields = %v, want %v", keys, want)
	}
}

// silentGate is a gate that does not tell its thresholds.
type silentGate struct{ core.Gate }

// A gate with no Rules leaves breaker out, and every other field stays.
func TestStatusWithoutBreaker(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Gate = silentGate{p.Gate} })
	resp, body := srv.Do(t, "GET", "/admin/v1/status", "")
	v := decode(t, body)
	if _, ok := v["breaker"]; resp.StatusCode != 200 || ok {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	if v["ready"] != true || v["project"] != "demo" || v["version"] != "test" || v["last_change_id"] == nil || v["skipped_objects"] == nil {
		t.Fatalf("status lost a field: %s", body)
	}
}

// downStore is a store that cannot reach its database.
type downStore struct{ core.Store }

func (downStore) FindKeys(context.Context, []string) (map[string]core.APIKey, error) {
	return nil, errors.New("dial tcp 10.0.0.5:5432: connection refused")
}

// A database that does not answer is never "invalid API key": the caller must retry, never drop its key.
func TestKeyCheckWhenTheDatabaseIsDown(t *testing.T) {
	st := downStore{}
	// A registry that has loaded nothing cannot tell whether the key exists, so the key check asks the store.
	a := api.New(api.Parts{Store: st, Registry: registry.New(st, time.Hour, slog.New(slog.DiscardHandler)),
		Log: slog.New(slog.DiscardHandler), Version: "test"})
	for path, wantType := range map[string]string{"/admin/v1/status": "", "/v1/models": "server_error"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+core.KeyPrefix+strings.Repeat("x", 40))
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		v := decode(t, rec.Body.Bytes())
		if rec.Code != 503 || rec.Header().Get("Retry-After") != "1" || at(v, "error", "code") != "unavailable" ||
			(wantType != "" && at(v, "error", "type") != wantType) || strings.Contains(rec.Body.String(), "10.0.0.5") {
			t.Fatalf("%s: %d %v %s", path, rec.Code, rec.Header(), rec.Body)
		}
	}
}

func TestCreateProjectWithoutToken(t *testing.T) {
	srv := servertest.StartEmpty(t)
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"demo"}`)
	if resp.StatusCode != 201 {
		t.Fatalf("first project: %d %s", resp.StatusCode, body)
	}
	v := decode(t, body)
	key, _ := v["key"].(string)
	if v["project"] != "demo" || len(key) != 45 || !strings.HasPrefix(key, core.KeyPrefix) {
		t.Fatalf("first project: %s", body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "Bearer "+key)
	if resp.StatusCode != 200 {
		t.Fatalf("the new key does not work: %d %s", resp.StatusCode, body)
	}
	for _, b := range []string{`{"name":"second"}`, `{"name":"Bad Name"}`, `not json`} {
		resp, body = srv.Do(t, "POST", "/admin/v1/projects", b)
		wantError(t, resp, body, 401, "unauthorized", "a project exists; set BOBR_BOOTSTRAP_TOKEN on the server to create another")
	}
	// The project's change log starts with its admin key.
	changes, err := srv.Store.ListChanges(context.Background(), "demo", "", "", 0, 0)
	if err != nil || len(changes) != 1 || changes[0].ActorKind != "bootstrap" || changes[0].Kind != core.KindKey {
		t.Fatalf("changes: %+v %v", changes, err)
	}
}

func TestCreateProjectWithToken(t *testing.T) {
	srv := servertest.StartEmpty(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	ctx := context.Background()
	for _, auth := range []string{"", "Bearer nope", "Bearer tok2", "tok"} {
		resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"demo"}`, "Authorization", auth)
		wantError(t, resp, body, 401, "unauthorized", "creating a project needs the bootstrap token")
		if projects, _ := srv.Store.ListProjects(ctx); len(projects) != 0 {
			t.Fatalf("authorization %q created %v", auth, projects)
		}
	}
	for _, name := range []string{"demo", "other"} {
		resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"`+name+`"}`, "Authorization", "Bearer tok")
		if resp.StatusCode != 201 {
			t.Fatalf("project %s: %d %s", name, resp.StatusCode, body)
		}
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"Bad Name"}`, "Authorization", "Bearer tok")
	wantError(t, resp, body, 400, "invalid", "")
	resp, body = srv.Do(t, "POST", "/admin/v1/projects", `{"name":"demo"}`, "Authorization", "Bearer tok")
	wantError(t, resp, body, 409, "conflict", "")
	resp, body = srv.Do(t, "POST", "/admin/v1/projects", `{"name":"x","extra":1}`, "Authorization", "Bearer tok")
	wantError(t, resp, body, 400, "invalid", "")
	if projects, _ := srv.Store.ListProjects(ctx); !reflect.DeepEqual(projects, []string{"demo", "other"}) {
		t.Fatalf("projects %v", projects)
	}
}

func TestObjects(t *testing.T) {
	srv := servertest.Start(t)
	reason := []string{"X-Bobr-Reason", "set up support"}
	path := "/admin/v1/objects/group/support"

	resp, body := srv.Do(t, "GET", "/admin/v1/objects/group", "")
	if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("empty list: %d %s", resp.StatusCode, body)
	}

	// A write needs no note: a dry run with none, or with a blank one, answers what it would write.
	for _, h := range [][]string{nil, {"X-Bobr-Reason", "  "}} {
		resp, body = srv.Do(t, "PUT", path+"?dry_run=true", `{"spec":{"owners":["a@example.com"]}}`, h...)
		if resp.StatusCode != 200 || at(decode(t, body), "change", "id") != 0.0 || at(decode(t, body), "change", "reason") != "" {
			t.Fatalf("dry run with the note header %q: %d %s", h, resp.StatusCode, body)
		}
	}

	resp, body = srv.Do(t, "PUT", path, `{"spec":{"owners":["a@example.com"]}}`, "X-Bobr-Reason", "set up support", "X-Bobr-On-Behalf-Of", "OPS-1")
	if resp.StatusCode != 200 {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	v := decode(t, body)
	if at(v, "object", "version") != 1.0 || at(v, "object", "kind") != "group" || at(v, "change", "reason") != "set up support" ||
		at(v, "change", "on_behalf_of") != "OPS-1" || at(v, "change", "actor") != "admin" || at(v, "change", "actor_kind") != "key" {
		t.Fatalf("create: %s", body)
	}

	// The process that made the change serves it at once.
	snap, err := srv.Parts.Registry.Snapshot("demo")
	if err != nil || len(snap.Groups) != 1 {
		t.Fatalf("snapshot after the write: %+v %v", snap, err)
	}

	resp, body = srv.Do(t, "PUT", path, `{"spec":{"owners":["a@example.com"]}}`, reason...)
	v = decode(t, body)
	if resp.StatusCode != 200 || v["changed"] != false || at(v, "error", "code") != "no_change" || at(v, "object", "version") != 1.0 {
		t.Fatalf("no change: %d %s", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "PUT", path+"?dry_run=true", `{"spec":{"owners":["b@example.com"]}}`, reason...)
	v = decode(t, body)
	if resp.StatusCode != 200 || at(v, "change", "id") != 0.0 || at(v, "object", "version") != 2.0 {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", path, "")
	if resp.StatusCode != 200 || at(decode(t, body), "version") != 1.0 {
		t.Fatalf("after the dry run: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "PUT", path+"?dry_run=maybe", `{"spec":{}}`, reason...)
	wantError(t, resp, body, 400, "invalid", "dry_run must be true or false")

	resp, body = srv.Do(t, "PUT", path, `{"spec":{},"expected_version":0}`, reason...)
	wantError(t, resp, body, 409, "conflict", "")
	resp, body = srv.Do(t, "PUT", path, `{"spec":{"nope":1}}`, reason...)
	wantError(t, resp, body, 400, "invalid", "")
	resp, body = srv.Do(t, "PUT", path, `{}`, reason...)
	wantError(t, resp, body, 400, "invalid", "spec is required")
	resp, body = srv.Do(t, "PUT", path, `{"spec":{},"extra":1}`, reason...)
	wantError(t, resp, body, 400, "invalid", "")
	for _, kind := range []string{"nope", "secret", "key"} {
		resp, body = srv.Do(t, "PUT", "/admin/v1/objects/"+kind+"/support", `{"spec":{}}`, reason...)
		wantError(t, resp, body, 404, "not_found", "")
		resp, body = srv.Do(t, "GET", "/admin/v1/objects/"+kind+"/support", "")
		wantError(t, resp, body, 404, "not_found", "")
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/nope", "")
	wantError(t, resp, body, 400, "invalid", "")

	resp, body = srv.Do(t, "GET", "/admin/v1/objects/group", "")
	var list []core.Object
	if err := json.Unmarshal(body, &list); err != nil || resp.StatusCode != 200 || len(list) != 1 || list[0].Name != "support" {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}

	// Delete: a dry run first, then the delete.
	resp, body = srv.Do(t, "DELETE", path+"?dry_run=true", "")
	if resp.StatusCode != 200 || at(decode(t, body), "change", "id") != 0.0 {
		t.Fatalf("dry run delete: %d %s", resp.StatusCode, body)
	}
	if resp, _ = srv.Do(t, "GET", path, ""); resp.StatusCode != 200 {
		t.Fatalf("a dry run delete deleted: %d", resp.StatusCode)
	}
	resp, body = srv.Do(t, "DELETE", path, "", reason...)
	v = decode(t, body)
	if resp.StatusCode != 200 || at(v, "object", "deleted") != true || at(v, "change", "after") != nil || at(v, "change", "before") == nil {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", path, "")
	wantError(t, resp, body, 404, "not_found", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/group", "")
	if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("list after delete: %s", body)
	}
	resp, body = srv.Do(t, "DELETE", path, "", reason...)
	wantError(t, resp, body, 404, "not_found", "")
}

func TestSecrets(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()

	resp, body := srv.Do(t, "PUT", "/admin/v1/secrets/fake-a", `{"value":"sk-test"}`, "X-Bobr-Reason", longNote)
	wantError(t, resp, body, 400, "invalid", tooLongNote)
	if _, err := srv.Store.GetSecret(ctx, "demo", "fake-a"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a refused write stored the secret: %v", err)
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/secrets/fake-a", `{"value":"sk-test"}`,
		"X-Bobr-Reason", "vendor key", "X-Bobr-On-Behalf-Of", "OPS-1")
	if resp.StatusCode != 200 || !sameJSON(t, decode(t, body), `{"vendors":[]}`) {
		t.Fatalf("put secret: %d %q", resp.StatusCode, body)
	}
	sealed, err := srv.Store.GetSecret(ctx, "demo", "fake-a")
	if err != nil || strings.Contains(string(sealed), "sk-test") {
		t.Fatalf("stored secret: %q %v", sealed, err)
	}
	if plain, err := srv.Parts.Box.Open(sealed, secretbox.SecretAAD("demo", "fake-a")); err != nil || string(plain) != "sk-test" {
		t.Fatalf("open the stored secret: %q %v", plain, err)
	}
	changes, err := srv.Store.ListChanges(ctx, "demo", core.KindSecret, "", 0, 0)
	if err != nil || len(changes) != 1 {
		t.Fatalf("secret changes: %+v %v", changes, err)
	}
	ch := changes[0]
	raw, _ := json.Marshal(ch)
	if ch.Name != "fake-a" || ch.Reason != "vendor key" || ch.Actor != "admin" || ch.OnBehalfOf != "OPS-1" ||
		!sameJSON(t, decode(t, ch.After), `{"name":"fake-a"}`) || strings.Contains(string(raw), "sk-test") {
		t.Fatalf("secret change: %s", raw)
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/secrets/fake-a", `{"value":""}`, "X-Bobr-Reason", "x")
	wantError(t, resp, body, 400, "invalid", "value is required")
	resp, body = srv.Do(t, "PUT", "/admin/v1/secrets/Bad%20Name", `{"value":"x"}`, "X-Bobr-Reason", "x")
	wantError(t, resp, body, 400, "invalid", "")
	if resp, _ = srv.Do(t, "GET", "/admin/v1/secrets/fake-a", ""); resp.StatusCode != 404 && resp.StatusCode != 405 {
		t.Fatalf("a secret is readable: %d", resp.StatusCode)
	}

	// Dry runs store nothing and answer the change the write would make.
	resp, body = srv.Do(t, "PUT", "/admin/v1/secrets/fake-b?dry_run=true", `{"value":"sk-b"}`, "X-Bobr-Reason", "try")
	v := decode(t, body)
	if resp.StatusCode != 200 || at(v, "change", "id") != 0.0 || at(v, "change", "kind") != "secret" ||
		at(v, "change", "version") != 1.0 || at(v, "change", "before") != nil ||
		!sameJSON(t, at(v, "change", "after"), `{"name":"fake-b"}`) || at(v, "change", "reason") != "try" {
		t.Fatalf("dry run of a new secret: %d %s", resp.StatusCode, body)
	}
	if _, err := srv.Store.GetSecret(ctx, "demo", "fake-b"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a dry run stored the secret: %v", err)
	}
	if changes, _ := srv.Store.ListChanges(ctx, "demo", core.KindSecret, "", 0, 0); len(changes) != 1 {
		t.Fatalf("a dry run wrote a change: %+v", changes)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/secrets/fake-a?dry_run=true", `{"value":"sk-new"}`, "X-Bobr-Reason", "try")
	v = decode(t, body)
	if resp.StatusCode != 200 || at(v, "change", "version") != 2.0 || !sameJSON(t, at(v, "change", "before"), `{"name":"fake-a"}`) {
		t.Fatalf("dry run of a replaced secret: %d %s", resp.StatusCode, body)
	}
	if plain, _ := srv.Parts.Box.Open(mustSecret(t, srv, "fake-a"), secretbox.SecretAAD("demo", "fake-a")); string(plain) != "sk-test" {
		t.Fatalf("a dry run replaced the secret with %q", plain)
	}
}

func mustSecret(t *testing.T, srv *servertest.Server, name string) []byte {
	t.Helper()
	b, err := srv.Store.GetSecret(context.Background(), "demo", name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// X-Bobr-Reason and X-Bobr-On-Behalf-Of are stored on the change: each is at most 1,000 bytes of valid
// UTF-8 with no control characters, and anything else is a 400, never a failed insert.
func TestAuditHeadersAreBounded(t *testing.T) {
	srv := servertest.Start(t)
	path := "/admin/v1/objects/group/support"
	const msg = " must be at most 1000 bytes of valid UTF-8, with no control characters"
	for name, h := range map[string][]string{
		"an invalid byte":       {"X-Bobr-Reason", "why\xff"},
		"a long reason":         {"X-Bobr-Reason", strings.Repeat("r", 1001)},
		"a tab":                 {"X-Bobr-Reason", "a\tb"},
		"on behalf, invalid":    {"X-Bobr-Reason", "ok", "X-Bobr-On-Behalf-Of", "DEV-\xfe"},
		"on behalf, long":       {"X-Bobr-Reason", "ok", "X-Bobr-On-Behalf-Of", strings.Repeat("o", 1001)},
		"a secret's bad reason": {"X-Bobr-Reason", "why\xff"},
	} {
		method, p, body := "PUT", path, `{"spec":{}}`
		if name == "a secret's bad reason" {
			p, body = "/admin/v1/secrets/fake-a", `{"value":"sk-1"}`
		}
		resp, got := srv.Do(t, method, p, body, h...)
		header := h[len(h)-2]
		wantError(t, resp, got, 400, "invalid", header+msg)
	}
	resp, body := srv.Do(t, "PUT", path, `{"spec":{}}`, "X-Bobr-Reason", strings.Repeat("r", 1000), "X-Bobr-On-Behalf-Of", "OPS-1 é")
	if resp.StatusCode != 200 {
		t.Fatalf("a 1,000-byte reason: %d %s", resp.StatusCode, body)
	}
}

// TestUnknownRoutes: an unknown API path is the JSON 404, and a route needs its key. The 404 answer in
// each error format is tested by TestNotFoundFormats in internal_test.go.
func TestUnknownRoutes(t *testing.T) {
	srv := servertest.Start(t)
	// A path outside the API goes to the web app (TestWebApp); an unknown API path is the JSON 404.
	resp, body := srv.Do(t, "GET", "/v1/nope", "")
	wantError(t, resp, body, 404, "not_found", "")
	// A route needs its key whatever it answers.
	resp, body = srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "")
	wantError(t, resp, body, 401, "unauthorized", "missing API key")
}
