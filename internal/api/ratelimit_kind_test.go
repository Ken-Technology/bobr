// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const rlSpec = `{"split_by":["tenant"],"rpm":60,"wait_ms":30000}`

func putRateLimit(t *testing.T, srv *servertest.Server, name, spec string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "PUT", "/admin/v1/objects/rate_limit/"+name, `{"spec":`+spec+`}`, core.HeaderReason, "rate limit test")
}

// A rate limit is written, read back, lands in the snapshot with its defaults, and names what exists.
func TestRateLimitKindRoundTrip(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t)) // group support, operation support.reply, model small-1
	spec := `{"match":{"group":["support"],"operation":["support.reply"],"model":["small-1"]},"split_by":["tenant"],"rpm":60,"wait_ms":30000}`
	tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/per-tenant", `{"spec":`+spec+`}`, core.HeaderReason, "test")
	var obj core.Object
	if err := json.Unmarshal(tbStatus(t, srv, http.StatusOK, "GET", "/admin/v1/objects/rate_limit/per-tenant", ""), &obj); err != nil {
		t.Fatal(err)
	}
	if !jsonEqual(t, obj.Spec, json.RawMessage(spec)) {
		t.Fatalf("spec %s", obj.Spec)
	}
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.RateLimits["per-tenant"]; got.RPM != 60 || got.Mode != core.RateLimitEnforce || got.NoTenant != core.RateLimitSkip {
		t.Fatalf("snapshot rate limit %+v", got)
	}

	// Each name a rate limit points at must exist; group unsorted always does.
	for _, c := range []struct{ name, spec, want string }{
		{"missing-group", `{"match":{"group":["nope"]},"rpm":5}`, "rate limit missing-group names group nope, which does not exist"},
		{"missing-op", `{"exclude":{"operation":["nope.op"]},"rpm":5}`, "rate limit missing-op names operation nope.op, which does not exist"},
		{"missing-model", `{"match":{"model":["ghost"]},"rpm":5}`, "rate limit missing-model names model ghost, which does not exist"},
	} {
		resp, body := putRateLimit(t, srv, c.name, c.spec)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
		if !strings.Contains(string(body), c.want) {
			t.Errorf("%s: body %s, want %q", c.name, body, c.want)
		}
	}
	tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/unsorted", `{"spec":{"match":{"group":["unsorted"]},"rpm":5}}`,
		core.HeaderReason, "test")

	// What a rate limit names cannot be deleted while it does.
	for _, c := range []struct{ kind, name string }{{"group", "support"}, {"operation", "support.reply"}, {"model", "small-1"}} {
		resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/"+c.kind+"/"+c.name, "", core.HeaderReason, "test")
		if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "rate_limit per-tenant") {
			t.Errorf("delete %s %s: %d %s, want 409 naming rate_limit per-tenant", c.kind, c.name, resp.StatusCode, body)
		}
	}

	// A bad spec is refused with its own message.
	resp, body := putRateLimit(t, srv, "bad", `{"rpm":10,"no_tenant":"count"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if !strings.Contains(string(body), "no_tenant: needs split_by [tenant]") {
		t.Fatalf("body %s", body)
	}
}

// The CLI writes, reads, lists, exports and applies a rate limit like any kind.
func TestRateLimitKindCLI(t *testing.T) {
	srv := servertest.Start(t)
	out := srv.MustCLI(t, "set", "rate_limit", "per-tenant", "--spec",
		`{"split_by":["tenant"],"rpm":60,"bucket_limits":{"acme":600,"staff":0},"wait_ms":30000}`, "--reason", "test")
	if !strings.Contains(out, "rate_limit per-tenant is now version 1") {
		t.Fatalf("set: %q", out)
	}
	if out := srv.MustCLI(t, "get", "rate_limit", "per-tenant"); !strings.Contains(out, `"staff": 0`) && !strings.Contains(out, "staff: 0") {
		t.Fatalf("get: %q", out)
	}
	if out := srv.MustCLI(t, "list", "rate_limit"); !strings.Contains(out, "per-tenant") {
		t.Fatalf("list: %q", out)
	}
	exported := srv.MustCLI(t, "export")
	if !strings.Contains(exported, "kind: rate_limit") || !strings.Contains(exported, "per-tenant") {
		t.Fatalf("export lists no rate limit:\n%s", exported)
	}
	file := filepath.Join(t.TempDir(), "registry.yaml")
	if err := os.WriteFile(file, []byte(exported), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := srv.MustCLI(t, "apply", file, "--dry-run"); strings.TrimSpace(out) != "no changes" {
		t.Fatalf("apply of the export: %q, want no changes", out)
	}
	srv.MustCLI(t, "set", "rate_limit", "per-tenant", "--patch", `{"rpm":30}`, "--reason", "test")
	srv.MustCLI(t, "revert", "rate_limit", "per-tenant")
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.RateLimits["per-tenant"]; got.RPM != 60 || got.BucketLimits["acme"] != 600 {
		t.Fatalf("after revert: %+v", got)
	}
	srv.MustCLI(t, "delete", "rate_limit", "per-tenant", "--reason", "test")
	snap, err = srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.RateLimits["per-tenant"]; ok {
		t.Fatal("deleted rate limit still in the snapshot")
	}
}

// A project holds at most MaxRateLimitsPerProject rate limits.
func TestRateLimitKindCap(t *testing.T) {
	srv := servertest.Start(t)
	for i := range core.MaxRateLimitsPerProject {
		tbStatus(t, srv, http.StatusOK, "PUT", fmt.Sprintf("/admin/v1/objects/rate_limit/rl-%d", i), `{"spec":{"rpm":5}}`, core.HeaderReason, "cap")
	}
	resp, body := putRateLimit(t, srv, "one-more", `{"rpm":5}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if !strings.Contains(string(body), "a project may have at most 100 rate limits") {
		t.Fatalf("body %s", body)
	}
	// A write to one the project already has is not a new one.
	tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/rl-0", `{"spec":{"rpm":6}}`, core.HeaderReason, "cap")
}

// The grant rate-limits:<name> lets a call key set that limit's bucket_limits in bulk, and nothing else.
func TestRateLimitGrant(t *testing.T) {
	srv := servertest.Start(t)
	for _, name := range []string{"per-tenant", "other"} {
		tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/"+name, `{"spec":`+rlSpec+`}`, core.HeaderReason, "test")
	}
	limits := tbNewKey(t, srv, `{"name":"plan-sync","role":"call","grants":["rate-limits:per-tenant"]}`)

	many := map[string]int{}
	for i := range 3000 {
		many[fmt.Sprintf("tenant-%04d", i)] = 30 + i%5*30
	}
	patch, _ := json.Marshal(map[string]any{"bucket_limits": many})
	tbStatus(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/rate_limit/per-tenant", `{"patch":`+string(patch)+`}`,
		rolesAs(limits, core.HeaderReason, "plan sync")...)
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(snap.RateLimits["per-tenant"].BucketLimits); n != 3000 {
		t.Fatalf("bucket_limits holds %d keys, want 3000", n)
	}
	chs, err := srv.Store.ListChanges(t.Context(), srv.Project, core.KindRateLimit, "per-tenant", 0, 10)
	if err != nil || len(chs) == 0 || chs[0].Actor != "plan-sync" || chs[0].ActorKind != "key" || chs[0].Reason != "plan sync" {
		t.Fatalf("change rows %+v, %v", chs, err)
	}

	for _, patch := range []string{`{"rpm":600}`, `{"bucket_limits":{"acme":1},"wait_ms":0}`} {
		resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/rate_limit/per-tenant", `{"patch":`+patch+`}`, rolesAs(limits, core.HeaderReason, "x")...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to rate_limit per-tenant needs the admin role")
	}
	// The grant names one rate limit: another stays at the route's own role.
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/rate_limit/other", `{"patch":{"bucket_limits":{"acme":1}}}`, rolesAs(limits, core.HeaderReason, "x")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the change role; the caller has call")
	// The grant opens PATCH only, for a change key holding it too: PUT, DELETE and revert need admin.
	agent := tbNewKey(t, srv, `{"name":"plan-sync-agent","role":"change","grants":["rate-limits:per-tenant"]}`)
	for _, c := range []struct{ method, path, body string }{
		{"PUT", "/admin/v1/objects/rate_limit/per-tenant", `{"spec":` + rlSpec + `}`},
		{"DELETE", "/admin/v1/objects/rate_limit/per-tenant", ""},
		{"POST", "/admin/v1/objects/rate_limit/per-tenant/revert", ""},
	} {
		resp, body := srv.Do(t, c.method, c.path, c.body, rolesAs(agent, core.HeaderReason, "x")...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to rate_limit per-tenant needs the admin role")
	}
	tbStatus(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/rate_limit/per-tenant", `{"patch":{"bucket_limits":{"acme":0}}}`,
		rolesAs(agent, core.HeaderReason, "staff")...)
	// A budget grant of the same name opens no rate limit.
	budgetKey := tbNewKey(t, srv, `{"name":"budget-sync","role":"call","grants":["budget-limits:per-tenant"]}`)
	resp, body = srv.Do(t, "PATCH", "/admin/v1/objects/rate_limit/per-tenant", `{"patch":{"bucket_limits":{"acme":1}}}`, rolesAs(budgetKey, core.HeaderReason, "x")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the change role; the caller has call")

	bound := tbNewKey(t, srv, `{"name":"bound","role":"call","tenant":"acme","grants":["rate-limits:per-tenant"]}`)
	resp, body = srv.Do(t, "PATCH", "/admin/v1/objects/rate_limit/per-tenant", `{"patch":{"bucket_limits":{"acme":1}}}`, rolesAs(bound, core.HeaderReason, "x")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "a key bound to a tenant may not use this route")
}
