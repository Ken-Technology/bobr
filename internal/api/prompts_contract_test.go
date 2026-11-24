// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestPromptObjectWrite checks that a change key writes the two prompt kinds through the generic object
// routes, and that the CLI's list and get show them.
func TestPromptObjectWrite(t *testing.T) {
	srv := servertest.Start(t)
	changeKey, _ := rolesNewKey(t, srv, "agent", core.RoleChange)

	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/prompt/support%2Fa", `{"spec":{"type":"text","text":"Hi {{name}}"}}`,
		rolesAs(changeKey, core.HeaderReason, "first prompt")...)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "object", "version") != 1.0 || at(decode(t, body), "object", "name") != "support/a" {
		t.Fatalf("put prompt: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/prompt_labels/support%2Fa", `{"spec":{"labels":{"production":1}}}`,
		rolesAs(changeKey, core.HeaderReason, "label it")...)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "object", "version") != 1.0 {
		t.Fatalf("put prompt_labels: %d %s", resp.StatusCode, body)
	}

	// The store's own snapshot decodes both kinds and leaves them out, so none is skipped.
	srv.Settle(t)
	if resp, body := srv.Do(t, "GET", "/admin/v1/status", ""); resp.StatusCode != http.StatusOK ||
		!sameJSON(t, at(decode(t, body), "skipped_objects"), `[]`) {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}

	srv.Env["BOBR_KEY"] = changeKey
	var objs []core.Object
	if out := srv.MustCLI(t, "list", "prompt", "--json"); json.Unmarshal([]byte(out), &objs) != nil || len(objs) != 1 ||
		objs[0].Name != "support/a" || objs[0].Version != 1 {
		t.Fatalf("bobr list prompt: %s", out)
	}
	var obj core.Object
	if out := srv.MustCLI(t, "get", "prompt", "support/a", "--json"); json.Unmarshal([]byte(out), &obj) != nil ||
		obj.Kind != core.KindPrompt || obj.Version != 1 || !sameJSON(t, decodeAny(t, obj.Spec), `{"type":"text","text":"Hi {{name}}"}`) {
		t.Fatalf("bobr get prompt: %s", out)
	}
	if out := srv.MustCLI(t, "get", "prompt_labels", "support/a", "--json"); !strings.Contains(out, `"production": 1`) {
		t.Fatalf("bobr get prompt_labels: %s", out)
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/prompt/Support%2FA", `{"spec":{"type":"text","text":"Hi"}}`,
		rolesAs(changeKey, core.HeaderReason, "test")...)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", `prompt name "Support/A" must be 1-256 characters: segments of a-z, `+
		`0-9, '.', '_' and '-', each starting with a letter or digit, joined by '/', with no '..'`)
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/prompt_labels/a%2F%2Fb", `{"spec":{"labels":{}}}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/prompt/support%2Fb", `{"spec":{"type":"chat"}}`,
		rolesAs(changeKey, core.HeaderReason, "test")...)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, "messages: must hold 1 to 100 messages") {
		t.Fatalf("invalid spec: %s", body)
	}
	// Every other kind keeps its own name rule.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/group/support%2Fa", `{"spec":{}}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		`group name "support/a" must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`)

	// Apply checks a prompt document's name by the prompt name rule and says so.
	resp, body = srv.Do(t, "POST", "/admin/v1/apply", `[{"kind":"prompt","name":"Support/A","spec":{"type":"text","text":"Hi"}}]`,
		core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", `document 1: prompt name "Support/A" must be 1-256 characters: `+
		`segments of a-z, 0-9, '.', '_' and '-', each starting with a letter or digit, joined by '/', with no '..'`)
}

// TestPromptRoutesNotBuilt checks that every prompt route is served, on a stub that answers 404 not built yet.
func TestPromptRoutesNotBuilt(t *testing.T) {
	srv := servertest.Start(t)
	for _, c := range []struct{ pattern, path, body string }{
		{"GET /admin/v1/prompts", "/admin/v1/prompts", ""},
		{"GET /admin/v1/prompts/{name}", "/admin/v1/prompts/support%2Fa", ""},
		{"GET /admin/v1/prompts/{name}/versions", "/admin/v1/prompts/support%2Fa/versions", ""},
		{"GET /admin/v1/prompts/{name}/diff", "/admin/v1/prompts/support%2Fa/diff?from=1&to=2", ""},
		{"GET /admin/v1/prompts/{name}/stats", "/admin/v1/prompts/support%2Fa/stats", ""},
		{"PUT /admin/v1/prompts/{name}/labels/{label}", "/admin/v1/prompts/support%2Fa/labels/production", `{"version":1}`},
		{"DELETE /admin/v1/prompts/{name}/labels/{label}", "/admin/v1/prompts/support%2Fa/labels/production", ""},
		{"POST /admin/v1/prompts/{name}/check", "/admin/v1/prompts/support%2Fa/check", `{"version":1}`},
		{"POST /admin/v1/prompts/render", "/admin/v1/prompts/render", `{"name":"support/a"}`},
		{"POST /admin/v1/prompts/push", "/admin/v1/prompts/push", `{"prompts":[]}`},
		{"PUT /admin/v1/operations/{name}/prompt", "/admin/v1/operations/support.reply/prompt", `{"prompt":null}`},
		{"POST /admin/v1/playground/runs", "/admin/v1/playground/runs", `{"columns":[{"operation":"support.reply"}]}`},
		{"GET /v1/prompts/{name}", "/v1/prompts/support%2Fa", ""},
		{"GET /v1/prompts", "/v1/prompts", ""},
		{"GET /api/public/v2/prompts/{name}", "/api/public/v2/prompts/support%2Fa", ""},
		{"GET /api/public/v2/prompts", "/api/public/v2/prompts", ""},
	} {
		method, _, _ := strings.Cut(c.pattern, " ")
		resp, body := srv.Do(t, method, c.path, c.body, core.HeaderReason, "test")
		if resp.StatusCode != http.StatusNotFound || at(decode(t, body), "error", "code") != "not_found" ||
			at(decode(t, body), "error", "message") != c.pattern+" is not built yet" {
			t.Errorf("%s %s: %d %s", method, c.path, resp.StatusCode, body)
		}
	}
}

// promptPutRecorder is a store that records every PutObject that reaches Put and PutMany.
type promptPutRecorder struct {
	core.Store
	mu   sync.Mutex
	puts []core.PutObject
}

func (s *promptPutRecorder) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	s.record(in)
	return s.Store.Put(ctx, in)
}

func (s *promptPutRecorder) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	s.record(puts...)
	return s.Store.PutMany(ctx, puts)
}

func (s *promptPutRecorder) record(puts ...core.PutObject) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts = append(s.puts, puts...)
}

// take returns the puts recorded since the last take.
func (s *promptPutRecorder) take() []core.PutObject {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.puts
	s.puts = nil
	return out
}

// TestPromptWriteActorRole checks that every registry write path sets PutObject.ActorRole from the caller's role.
func TestPromptWriteActorRole(t *testing.T) {
	rec := &promptPutRecorder{}
	srv := servertest.Start(t, func(p *api.Parts) { rec.Store, p.Store = p.Store, rec })
	changeKey, _ := rolesNewKey(t, srv, "agent", core.RoleChange)
	rec.take()

	step := func(name string, role core.Role4Key, method, path, body string, header ...string) []byte {
		t.Helper()
		resp, got := srv.Do(t, method, path, body, append([]string{core.HeaderReason, "test"}, header...)...)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", name, resp.StatusCode, got)
		}
		puts := rec.take()
		if len(puts) == 0 {
			t.Fatalf("%s: no write reached the store", name)
		}
		for _, p := range puts {
			if p.ActorRole != role {
				t.Errorf("%s: %s %s reached the store with ActorRole %q, want %q", name, p.Kind, p.Name, p.ActorRole, role)
			}
		}
		return got
	}

	created := step("object put", core.RoleChange, "PUT", "/admin/v1/objects/prompt/support%2Fa",
		`{"spec":{"type":"text","text":"Hi {{name}}"}}`, "Authorization", "Bearer "+changeKey)
	createID, _ := at(decode(t, created), "change", "id").(float64)
	step("patch", core.RoleAdmin, "PATCH", "/admin/v1/objects/prompt/support%2Fa", `{"patch":{"text":"Hello {{name}}"}}`)
	step("delete", core.RoleAdmin, "DELETE", "/admin/v1/objects/prompt/support%2Fa", "")
	step("object revert", core.RoleAdmin, "POST", "/admin/v1/objects/prompt/support%2Fa/revert", "")
	step("change revert", core.RoleChange, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", int64(createID)), "",
		"Authorization", "Bearer "+changeKey)
	step("apply", core.RoleAdmin, "POST", "/admin/v1/apply", `[{"kind":"prompt","name":"support/b","spec":{"type":"text","text":"Hi"}}]`,
		"Content-Type", "application/json")
}
