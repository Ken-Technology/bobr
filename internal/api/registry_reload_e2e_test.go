// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// failingReloads is a store whose LoadSnapshot fails while fail is set, as a database that does not answer the
// registry's reload after a write does.
type failingReloads struct {
	core.Store
	fail *atomic.Bool
}

func (s failingReloads) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	if s.fail.Load() {
		return nil, errors.New("the database did not answer")
	}
	return s.Store.LoadSnapshot(ctx, project)
}

// TestWritesAnswerRegistryReload: while this process cannot reload the registry, each write that reloads it
// answers its success with the registry_reload warning, as the object routes do, instead of only logging it.
func TestWritesAnswerRegistryReload(t *testing.T) {
	const token = "bootstrap-test-token"
	var fail atomic.Bool
	srv := servertest.Start(t, func(p *api.Parts) {
		// Only the registry's loads fail: a handler that reads the store itself still reads it.
		p.Registry = registry.New(failingReloads{Store: p.Store, fail: &fail}, 2*time.Second, slog.New(slog.DiscardHandler))
		p.KeyVerifier, p.BootstrapToken = &tkVerifier{}, token
	})

	// What the writes below change: a key to revoke, a secret to delete, an operation with a pick list, a tenant
	// key to change and revoke, and a billing hold to release.
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	srv.MustCLI(t, "model", "add", "alt-1", "--tier", "fake-a")
	srv.MustCLI(t, "op", "add", "support.pickable", "--group", "support", "--model", "small-1", "--pick", "alt-1")
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"gone","role":"read"}`, core.HeaderReason, "test")
	var gone struct {
		APIKey core.APIKey `json:"api_key"`
	}
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &gone) != nil {
		t.Fatalf("create key gone: %d %s", resp.StatusCode, body)
	}
	for _, w := range [][3]string{
		{"PUT", "/admin/v1/secrets/old-secret", `{"value":"v"}`},
		{"PUT", "/admin/v1/tenants/acme/keys/fake-a", `{"key":"acme-1"}`},
	} {
		if resp, body := srv.Do(t, w[0], w[1], w[2], core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %d %s", w[0], w[1], resp.StatusCode, body)
		}
	}
	hold := core.VendorHold{Project: "demo", Vendor: "fake-a", Reason: "billing", HeldUntil: time.Now().Add(time.Hour)}
	if err := srv.Store.SetHold(context.Background(), hold); err != nil {
		t.Fatal(err)
	}

	fail.Store(true)
	for _, w := range []struct{ method, path, body string }{
		{"POST", "/admin/v1/projects", `{"name":"other"}`},
		{"POST", "/admin/v1/keys", `{"name":"new","role":"read"}`},
		{"DELETE", "/admin/v1/keys/" + gone.APIKey.ID, ""},
		{"PUT", "/admin/v1/secrets/new-secret", `{"value":"v"}`},
		{"DELETE", "/admin/v1/secrets/old-secret", ""},
		{"PUT", "/admin/v1/picks", `{"operation":"support.pickable","tenant":"t1","model":"alt-1"}`},
		{"DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t1", ""},
		{"PUT", "/admin/v1/tenants/beta/keys/fake-a", `{"key":"acme-2"}`},
		{"PATCH", "/admin/v1/tenants/acme/keys/fake-a", `{"mode":"exclusive"}`},
		{"DELETE", "/admin/v1/tenants/acme/keys/fake-a", ""},
		{"POST", "/admin/v1/capacity/release", `{"vendor":"fake-a"}`},
		{"POST", "/admin/v1/prompts/push", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"A"}}]}`},
		{"POST", "/admin/v1/operations/support.reply/variants", `{"name":"concise"}`},
	} {
		header := []string{core.HeaderReason, "test"}
		if w.path == "/admin/v1/projects" {
			header = []string{"Authorization", "Bearer " + token}
		}
		resp, body := srv.Do(t, w.method, w.path, w.body, header...)
		var ans struct {
			Warnings []core.CheckResult `json:"warnings"`
		}
		if resp.StatusCode/100 != 2 || json.Unmarshal(body, &ans) != nil || len(ans.Warnings) == 0 ||
			ans.Warnings[len(ans.Warnings)-1].Name != "registry_reload" {
			t.Errorf("%s %s with the reload failing: %d %s; want a success with the registry_reload warning", w.method, w.path,
				resp.StatusCode, body)
		}
	}
}
