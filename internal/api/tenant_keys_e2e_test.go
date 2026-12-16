// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// tkVerifier is the fake KeyVerifier: it refuses wrong-key, accepts acme-1 and acme-2, fails with a plain error
// (the vendor could not be reached) for unreachable-key, answers unverified for anything else, and counts its calls.
type tkVerifier struct{ calls atomic.Int64 }

// tkUnreachable is the plain error tkVerifier answers for unreachable-key.
const tkUnreachable = "fake-a did not answer the key check in time"

func (v *tkVerifier) Verify(ctx context.Context, vendor core.VendorSpec, key string) (string, error) {
	v.calls.Add(1)
	switch key {
	case "wrong-key":
		return "", core.Errorf(core.ErrInvalid, "refused this key (401)")
	case "unreachable-key":
		return "", errors.New(tkUnreachable)
	case "acme-1", "acme-2":
		return "ok", nil
	}
	return "unverified", nil
}

// tkStart boots bobr with the fake verifier and the slice's vendors fake-a and fake-b.
func tkStart(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *tkVerifier) {
	t.Helper()
	v := &tkVerifier{}
	srv := servertest.Start(t, append([]func(*api.Parts){func(p *api.Parts) { p.KeyVerifier = v }}, tweaks...)...)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	return srv, v
}

// tkWrite is the answer of a set, a mode change or a revoke.
type tkWrite struct {
	TenantKey core.TenantKey `json:"tenant_key"`
	Change    *core.Change   `json:"change"`
}

// tkListed is the answer of a list route.
type tkListed struct {
	Keys []struct {
		core.TenantKey
		Health *core.KeyHealth `json:"health"`
	} `json:"keys"`
	NextCursor string `json:"next_cursor"`
}

func tkPath(tenant, vendor string) string {
	return "/admin/v1/tenants/" + url.PathEscape(tenant) + "/keys/" + vendor
}

// tkDo sends one tenant key write with a reason, plus the header pairs given.
func tkDo(t *testing.T, srv *servertest.Server, method, path, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, method, path, body, append([]string{core.HeaderReason, "test"}, header...)...)
}

// tkSet sets key for tenant on vendor and fails the test unless it is 200.
func tkSet(t *testing.T, srv *servertest.Server, tenant, vendor, key string) tkWrite {
	t.Helper()
	resp, body := tkDo(t, srv, "PUT", tkPath(tenant, vendor), `{"key":"`+key+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set %s on %s: %d %s", tenant, vendor, resp.StatusCode, body)
	}
	return tkDecode[tkWrite](t, body)
}

func tkDecode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

// tkListOf lists one tenant's keys (or the project's for "") with the admin key.
func tkListOf(t *testing.T, srv *servertest.Server, tenant string) (tkListed, []byte) {
	t.Helper()
	path := "/admin/v1/tenant-keys"
	if tenant != "" {
		path = "/admin/v1/tenants/" + url.PathEscape(tenant) + "/keys"
	}
	resp, body := srv.Do(t, "GET", path, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	list := tkDecode[tkListed](t, body)
	if list.Keys == nil {
		t.Fatalf("GET %s: keys is null: %s", path, body)
	}
	return list, body
}

// tkChanges answers the project's tenant_key changes and the body.
func tkChanges(t *testing.T, srv *servertest.Server) ([]core.Change, []byte) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/changes?kind=tenant_key", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("changes: %d %s", resp.StatusCode, body)
	}
	return tkDecode[struct {
		Changes []core.Change `json:"changes"`
	}](t, body).Changes, body
}

// tkNothingStored fails unless the project has no live tenant key and no tenant_key change.
func tkNothingStored(t *testing.T, srv *servertest.Server, what string) {
	t.Helper()
	if list, _ := tkListOf(t, srv, ""); len(list.Keys) != 0 {
		t.Errorf("%s stored a key: %+v", what, list.Keys)
	}
	if changes, _ := tkChanges(t, srv); len(changes) != 0 {
		t.Errorf("%s wrote changes: %+v", what, changes)
	}
}

// TestTenantKeySetRefusedKeyStoresNothing: a key the vendor refuses is 400 with the vendor's name, and nothing is
// stored.
func TestTenantKeySetRefusedKeyStoresNothing(t *testing.T) {
	srv, v := tkStart(t)
	resp, body := tkDo(t, srv, "PUT", tkPath("acme", "fake-a"), `{"key":"wrong-key"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "fake-a refused this key (401)")
	if v.calls.Load() != 1 {
		t.Errorf("the verifier was called %d times", v.calls.Load())
	}
	tkNothingStored(t, srv, "a refused key")
}

// TestTenantKeySetHidesKey: no answer shows the key, the row holds it only sealed, and the sealed value opens only
// for its own project, tenant, vendor and id.
func TestTenantKeySetHidesKey(t *testing.T) {
	srv, _ := tkStart(t)
	resp, put := tkDo(t, srv, "PUT", tkPath("acme", "fake-a"), `{"key":"acme-1"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set: %d %s", resp.StatusCode, put)
	}
	w := tkDecode[tkWrite](t, put)
	k := w.TenantKey
	if !regexp.MustCompile(`^tk_[a-z2-7]{26}$`).MatchString(k.ID) || k.Hint != "me-1" || k.Verified != "ok" ||
		k.Mode != core.KeyModeFallback || k.Tenant != "acme" || k.Vendor != "fake-a" || k.Project != "demo" || k.CreatedBy != "admin" {
		t.Errorf("set answered %+v", k)
	}
	if w.Change == nil || w.Change.ID == 0 || w.Change.Kind != core.KindTenantKey || w.Change.Name != "acme/fake-a" {
		t.Errorf("set's change: %+v", w.Change)
	}
	_, tenantList := tkListOf(t, srv, "acme")
	_, projectList := tkListOf(t, srv, "")
	_, changes := tkChanges(t, srv)
	for name, body := range map[string][]byte{"the PUT": put, "the tenant list": tenantList, "the project list": projectList, "the changes": changes} {
		if bytes.Contains(body, []byte("acme-1")) {
			t.Errorf("%s shows the key: %s", name, body)
		}
	}

	var sealed []byte
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT sealed FROM tenant_keys WHERE id = $1`, k.ID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if len(sealed) == 0 || bytes.Contains(sealed, []byte("acme-1")) {
		t.Fatalf("the row's sealed value: %q", sealed)
	}
	plain, err := srv.Parts.TenantKeyBox.Open(sealed, secretbox.TenantKeyAAD("demo", "acme", "fake-a", k.ID))
	if err != nil || string(plain) != "acme-1" {
		t.Errorf("open with its own AAD: %q, %v", plain, err)
	}
	if _, err := srv.Parts.TenantKeyBox.Open(sealed, secretbox.TenantKeyAAD("demo", "beta", "fake-a", k.ID)); err == nil {
		t.Error("the sealed key opens for tenant beta")
	}
	if _, err := srv.Parts.Box.Open(sealed, secretbox.TenantKeyAAD("demo", "acme", "fake-a", k.ID)); err == nil {
		t.Error("the sealed key opens in the secrets box")
	}
}

// TestTenantKeyAccess: setting, changing and revoking need admin (or the grant); listing a tenant's keys needs read.
func TestTenantKeyAccess(t *testing.T) {
	srv, _ := tkStart(t)
	change := "Bearer " + tenancyKey(t, srv, "ops-1", core.RoleChange)
	call := "Bearer " + tenancyKey(t, srv, "app-1", core.RoleCall)
	read := "Bearer " + tenancyKey(t, srv, "viewer-1", core.RoleRead)
	tkSet(t, srv, "acme", "fake-a", "acme-1")

	const writer = "setting a tenant key, changing its mode or revoking it needs the admin role or the tenant_keys grant"
	for _, key := range []string{change, call} {
		resp, body := tkDo(t, srv, "PUT", tkPath("acme", "fake-a"), `{"key":"acme-2"}`, "Authorization", key, core.HeaderOnBehalf, "OPS-1")
		wantError(t, resp, body, http.StatusForbidden, "forbidden", writer)
		resp, body = tkDo(t, srv, "PATCH", tkPath("acme", "fake-a"), `{"mode":"exclusive"}`, "Authorization", key, core.HeaderOnBehalf, "OPS-1")
		wantError(t, resp, body, http.StatusForbidden, "forbidden", writer)
		resp, body = tkDo(t, srv, "DELETE", tkPath("acme", "fake-a"), "", "Authorization", key, core.HeaderOnBehalf, "OPS-1")
		wantError(t, resp, body, http.StatusForbidden, "forbidden", writer)
	}
	if list, _ := tkListOf(t, srv, "acme"); len(list.Keys) != 1 || list.Keys[0].Hint != "me-1" || list.Keys[0].Mode != core.KeyModeFallback {
		t.Errorf("a refused write changed the key: %+v", list.Keys)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/tenants/acme/keys", "", "Authorization", call)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "listing a tenant's keys needs the read role or a key bound to that tenant")
	if resp, body = srv.Do(t, "GET", "/admin/v1/tenants/acme/keys", "", "Authorization", read); resp.StatusCode != http.StatusOK {
		t.Errorf("the tenant list with a read key: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/tenant-keys", "", "Authorization", call)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	if resp, body = srv.Do(t, "GET", "/admin/v1/tenant-keys", "", "Authorization", read); resp.StatusCode != http.StatusOK {
		t.Errorf("the project list with a read key: %d %s", resp.StatusCode, body)
	}
}

// TestTenantKeyReplaceAndRevoke: a new key replaces the old at once in this process's snapshot; a revoke drops it.
func TestTenantKeyReplaceAndRevoke(t *testing.T) {
	srv, _ := tkStart(t)
	first := tkSet(t, srv, "acme", "fake-a", "acme-1").TenantKey
	second := tkSet(t, srv, "acme", "fake-a", "acme-2").TenantKey
	if second.ID == first.ID {
		t.Fatal("a replace kept the id")
	}
	if list, _ := tkListOf(t, srv, "acme"); len(list.Keys) != 1 || list.Keys[0].ID != second.ID || list.Keys[0].Hint != "me-2" {
		t.Errorf("list after replace: %+v", list.Keys)
	}
	snap, err := srv.Parts.Registry.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.TenantKeys[second.ID]; !ok || len(snap.TenantKeys) != 1 || snap.TenantKeyIDs["acme\x00fake-a"] != second.ID {
		t.Errorf("the snapshot right after the replace: %v %v", snap.TenantKeys, snap.TenantKeyIDs)
	}

	resp, body := tkDo(t, srv, "DELETE", tkPath("acme", "fake-a"), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	w := tkDecode[tkWrite](t, body)
	if w.TenantKey.ID != second.ID || w.TenantKey.RevokedAt == nil || w.Change == nil || len(w.Change.After) != 0 {
		t.Errorf("revoke answered %s", body)
	}
	if list, _ := tkListOf(t, srv, "acme"); len(list.Keys) != 0 {
		t.Errorf("list after revoke: %+v", list.Keys)
	}
	if snap, _ = srv.Parts.Registry.Snapshot("demo"); len(snap.TenantKeys) != 0 || len(snap.TenantKeyIDs) != 0 {
		t.Errorf("the snapshot right after the revoke: %v", snap.TenantKeys)
	}
	resp, body = tkDo(t, srv, "DELETE", tkPath("acme", "fake-a"), "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "this tenant has no live key for fake-a")
}

// TestTenantKeyModeRoute: PATCH changes the mode in place; an unchanged mode writes nothing; a replace keeps the mode.
func TestTenantKeyModeRoute(t *testing.T) {
	srv, _ := tkStart(t)
	id := tkSet(t, srv, "acme", "fake-a", "acme-1").TenantKey.ID
	resp, body := tkDo(t, srv, "PATCH", tkPath("acme", "fake-a"), `{"mode":"exclusive"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch: %d %s", resp.StatusCode, body)
	}
	w := tkDecode[tkWrite](t, body)
	if w.TenantKey.ID != id || w.TenantKey.Mode != core.KeyModeExclusive || w.Change == nil || w.Change.Kind != core.KindTenantKey ||
		w.Change.ID == 0 || w.Change.Version != 2 {
		t.Fatalf("patch answered %s", body)
	}
	snap, err := srv.Parts.Registry.Snapshot("demo")
	if err != nil || snap.TenantKeys[id].Mode != core.KeyModeExclusive {
		t.Errorf("the snapshot right after the patch: %+v, %v", snap.TenantKeys[id], err)
	}

	before, _ := tkChanges(t, srv)
	resp, body = tkDo(t, srv, "PATCH", tkPath("acme", "fake-a"), `{"mode":"exclusive"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"change":null`) || tkDecode[tkWrite](t, body).TenantKey.ID != id {
		t.Errorf("the same patch again: %d %s", resp.StatusCode, body)
	}
	if after, _ := tkChanges(t, srv); len(after) != len(before) {
		t.Errorf("an unchanged mode wrote %d changes", len(after)-len(before))
	}

	for _, bad := range []string{`{"mode":"required"}`, `{}`, `{"mode":""}`} {
		resp, body = tkDo(t, srv, "PATCH", tkPath("acme", "fake-a"), bad)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	}
	resp, body = tkDo(t, srv, "PATCH", tkPath("nobody", "fake-a"), `{"mode":"fallback"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "this tenant has no live key for fake-a")
	resp, body = tkDo(t, srv, "PATCH", tkPath("nobody", "fake-a")+"?dry_run=true", `{"mode":"fallback"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "this tenant has no live key for fake-a")

	resp, body = tkDo(t, srv, "PATCH", tkPath("acme", "fake-a")+"?dry_run=true", `{"mode":"fallback"}`)
	w = tkDecode[tkWrite](t, body)
	if resp.StatusCode != http.StatusOK || w.Change == nil || w.Change.ID != 0 || w.Change.Version != 3 || w.TenantKey.Mode != core.KeyModeFallback {
		t.Errorf("a dry run: %d %s", resp.StatusCode, body)
	}
	if list, _ := tkListOf(t, srv, "acme"); list.Keys[0].Mode != core.KeyModeExclusive {
		t.Errorf("the dry run changed the mode to %q", list.Keys[0].Mode)
	}
	resp, body = tkDo(t, srv, "PATCH", tkPath("acme", "fake-a")+"?dry_run=true", `{"mode":"exclusive"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"change":null`) {
		t.Errorf("a dry run of the same mode: %d %s", resp.StatusCode, body)
	}

	if k := tkSet(t, srv, "acme", "fake-a", "acme-2").TenantKey; k.Mode != core.KeyModeExclusive || k.ID == id {
		t.Errorf("a replace without a mode: %+v, want mode exclusive kept", k)
	}
}

// TestTenantKeyDryRun: a dry run verifies and shows the change the write would make, and stores nothing.
func TestTenantKeyDryRun(t *testing.T) {
	srv, v := tkStart(t)
	resp, body := tkDo(t, srv, "PUT", tkPath("acme", "fake-a")+"?dry_run=true", `{"key":"acme-1"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	dry := tkDecode[tkWrite](t, body)
	if dry.Change == nil || dry.Change.ID != 0 || dry.Change.Version != 1 || dry.Change.Name != "acme/fake-a" || len(dry.Change.Before) != 0 ||
		dry.TenantKey.Hint != "me-1" || dry.TenantKey.Verified != "ok" || dry.TenantKey.Mode != core.KeyModeFallback {
		t.Fatalf("dry run answered %s", body)
	}
	if bytes.Contains(body, []byte("acme-1")) {
		t.Errorf("the dry run shows the key: %s", body)
	}
	if v.calls.Load() != 1 {
		t.Errorf("the verifier was called %d times, want 1", v.calls.Load())
	}
	tkNothingStored(t, srv, "a dry run")

	// The dry run's change is the one the store writes, but for the id.
	real := tkSet(t, srv, "acme", "fake-a", "acme-1")
	var dryAfter, realAfter map[string]any
	_ = json.Unmarshal(dry.Change.After, &dryAfter)
	_ = json.Unmarshal(real.Change.After, &realAfter)
	delete(dryAfter, "id")
	delete(realAfter, "id")
	if !reflect.DeepEqual(dryAfter, realAfter) || real.Change.Version != dry.Change.Version {
		t.Errorf("the dry run's change %s differs from the write's %s", dry.Change.After, real.Change.After)
	}

	resp, body = tkDo(t, srv, "DELETE", tkPath("acme", "fake-a")+"?dry_run=true", "")
	w := tkDecode[tkWrite](t, body)
	if resp.StatusCode != http.StatusOK || w.Change == nil || w.Change.ID != 0 || w.Change.Version != 2 || len(w.Change.After) != 0 ||
		!strings.Contains(string(w.Change.Before), real.TenantKey.ID) || w.TenantKey.RevokedAt != nil {
		t.Errorf("a revoke's dry run: %d %s", resp.StatusCode, body)
	}
	if list, _ := tkListOf(t, srv, "acme"); len(list.Keys) != 1 {
		t.Error("the revoke's dry run revoked the key")
	}
	resp, body = tkDo(t, srv, "DELETE", tkPath("beta", "fake-a")+"?dry_run=true", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "this tenant has no live key for fake-a")
}

// TestTenantKeyBadInput: each bad input is refused, and nothing is stored.
func TestTenantKeyBadInput(t *testing.T) {
	srv, _ := tkStart(t)
	for _, c := range []struct {
		name, path, body string
		header           []string
		status           int
		code             string
	}{
		{"an unknown vendor", tkPath("acme", "nope"), `{"key":"acme-1"}`, nil, http.StatusNotFound, "not_found"},
		{"an empty key", tkPath("acme", "fake-a"), `{"key":""}`, nil, http.StatusBadRequest, "invalid"},
		{"a key with a line break", tkPath("acme", "fake-a"), `{"key":"acme-1\n"}`, nil, http.StatusBadRequest, "invalid"},
		{"a key with a tab", tkPath("acme", "fake-a"), `{"key":"acme\t1"}`, nil, http.StatusBadRequest, "invalid"},
		{"a key of 4097 bytes", tkPath("acme", "fake-a"), `{"key":"` + strings.Repeat("k", 4097) + `"}`, nil, http.StatusConflict, "conflict"},
		{"zdr request", tkPath("acme", "fake-a"), `{"key":"acme-1","privacy":{"zdr":"request"}}`, nil, http.StatusBadRequest, "invalid"},
		{"zdr account without evidence", tkPath("acme", "fake-a"), `{"key":"acme-1","privacy":{"zdr":"account"}}`, nil, http.StatusBadRequest, "invalid"},
		{"request fields", tkPath("acme", "fake-a"), `{"key":"acme-1","privacy":{"request":{"body":{"zdr":true}}}}`, nil, http.StatusBadRequest, "invalid"},
		{"the region none", tkPath("acme", "fake-a"), `{"key":"acme-1","privacy":{"regions":["none"]}}`, nil, http.StatusBadRequest, "invalid"},
		{"mode maybe", tkPath("acme", "fake-a"), `{"key":"acme-1","mode":"maybe"}`, nil, http.StatusBadRequest, "invalid"},
		{"an unknown field", tkPath("acme", "fake-a"), `{"key":"acme-1","base_url":"http://x"}`, nil, http.StatusBadRequest, "invalid"},
		{"a note over 1,000 bytes", tkPath("acme", "fake-a"), `{"key":"acme-1"}`, []string{core.HeaderReason, longNote}, http.StatusBadRequest, "invalid"},
		{"a tenant of 257 bytes", tkPath(strings.Repeat("t", 257), "fake-a"), `{"key":"acme-1"}`, nil, http.StatusBadRequest, "invalid"},
		{"a tenant with a space", tkPath(" acme", "fake-a"), `{"key":"acme-1"}`, nil, http.StatusBadRequest, "invalid"},
		{"a tenant ending in a space", tkPath("acme ", "fake-a"), `{"key":"acme-1"}`, nil, http.StatusBadRequest, "invalid"},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp, body := tkDo(t, srv, "PUT", c.path, c.body, c.header...)
			wantError(t, resp, body, c.status, c.code, "")
			if bytes.Contains(body, []byte("acme-1")) {
				t.Errorf("the error shows the key: %s", body)
			}
		})
	}
	tkNothingStored(t, srv, "bad input")
	resp, body := tkDo(t, srv, "DELETE", tkPath("acme", "Bad%20Name"), "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "vendor must be a vendor name")
	resp, body = srv.Do(t, "GET", "/admin/v1/tenant-keys?limit=501", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "limit must be a whole number from 1 to 500")
	resp, body = srv.Do(t, "GET", "/admin/v1/tenant-keys?vendor=Bad%20Name", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "vendor must be a vendor name")
	resp, body = srv.Do(t, "GET", "/admin/v1/tenants/acme/keys?cursor=xyz", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "the cursor is not one this route gave")
}

// TestTenantKeyUnverifiedIsStored: a key the vendor neither accepts nor refuses is stored unverified, as is a key set
// with verify false, which is never checked.
func TestTenantKeyUnverifiedIsStored(t *testing.T) {
	srv, v := tkStart(t)
	if k := tkSet(t, srv, "acme", "fake-a", "other-key").TenantKey; k.Verified != "unverified" {
		t.Errorf("an unverified key: %+v", k)
	}
	calls := v.calls.Load()
	resp, body := tkDo(t, srv, "PUT", tkPath("beta", "fake-a"), `{"key":"acme-1","verify":false}`)
	if resp.StatusCode != http.StatusOK || tkDecode[tkWrite](t, body).TenantKey.Verified != "unverified" {
		t.Errorf("verify false: %d %s", resp.StatusCode, body)
	}
	if v.calls.Load() != calls {
		t.Error("verify false called the verifier")
	}
}

// TestTenantKeyVerifierErrorStoresUnverified: when the check itself fails (the verifier's plain error, not a
// refusal), the key is stored unverified and the failure is logged as a warning, without the key.
func TestTenantKeyVerifierErrorStoresUnverified(t *testing.T) {
	var logs tkLog
	srv, v := tkStart(t, func(p *api.Parts) {
		p.Log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	w := tkSet(t, srv, "acme", "fake-a", "unreachable-key")
	if w.TenantKey.Verified != "unverified" || w.Change == nil || v.calls.Load() != 1 {
		t.Errorf("a key whose check failed: %+v, change %v, %d checks", w.TenantKey, w.Change, v.calls.Load())
	}
	if list, _ := tkListOf(t, srv, "acme"); len(list.Keys) != 1 || list.Keys[0].Verified != "unverified" {
		t.Errorf("listed %+v", list.Keys)
	}
	var warned bool
	for line := range strings.Lines(logs.String()) {
		var rec struct{ Level, Msg, Vendor, Err string }
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Msg == "tenant key check failed" {
			warned = rec.Level == "WARN" && rec.Vendor == "fake-a" && rec.Err == tkUnreachable
		}
	}
	if out := logs.String(); !warned || strings.Contains(out, "unreachable-key") {
		t.Errorf("want one warning naming the vendor and the error, never the key:\n%s", out)
	}
}

// TestTenantKeyClaimsStored: a key's own claims are answered and listed as given.
func TestTenantKeyClaimsStored(t *testing.T) {
	srv, _ := tkStart(t)
	resp, body := tkDo(t, srv, "PUT", tkPath("acme", "fake-a"), `{"key":"acme-1","privacy":{"zdr":"account","regions":["eu-west-1"],"evidence":"test DPA"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set: %d %s", resp.StatusCode, body)
	}
	want := &core.VendorPrivacy{ZDR: core.PrivacyAccount, Regions: []string{"eu-west-1"}, Evidence: "test DPA"}
	if got := tkDecode[tkWrite](t, body).TenantKey.Privacy; !reflect.DeepEqual(got, want) {
		t.Errorf("answered %+v", got)
	}
	if list, _ := tkListOf(t, srv, "acme"); len(list.Keys) != 1 || !reflect.DeepEqual(list.Keys[0].Privacy, want) {
		t.Errorf("listed %+v", list.Keys)
	}
}

// TestTenantKeyNotRevertible: a tenant_key change cannot be reverted; to undo a key, set it again.
func TestTenantKeyNotRevertible(t *testing.T) {
	srv, _ := tkStart(t)
	w := tkSet(t, srv, "acme", "fake-a", "acme-1")
	resp, body := tkDo(t, srv, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", w.Change.ID), "")
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Errorf("revert of a tenant_key change: %d %s", resp.StatusCode, body)
	}
	if list, _ := tkListOf(t, srv, "acme"); len(list.Keys) != 1 || list.Keys[0].ID != w.TenantKey.ID {
		t.Errorf("the key after a refused revert: %+v", list.Keys)
	}
}

// tkLog is a buffer for a logger that many goroutines write to.
type tkLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *tkLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *tkLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestTenantKeyNeverLogged: no log line holds a key, refused or stored.
func TestTenantKeyNeverLogged(t *testing.T) {
	var logs tkLog
	srv, _ := tkStart(t, func(p *api.Parts) {
		p.Log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	resp, body := tkDo(t, srv, "PUT", tkPath("acme", "fake-a"), `{"key":"wrong-key"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	tkSet(t, srv, "acme", "fake-a", "acme-1")
	tkListOf(t, srv, "acme")
	tkListOf(t, srv, "")
	if resp, body = tkDo(t, srv, "DELETE", tkPath("acme", "fake-a"), ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	out := logs.String()
	if !strings.Contains(out, "tenant key set") || !strings.Contains(out, "tenant key revoked") {
		t.Fatalf("the logger saw no tenant key lines:\n%s", out)
	}
	for _, secret := range []string{"wrong-key", "acme-1"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log holds %q:\n%s", secret, out)
		}
	}
}

// TestTenantKeyTenantWithSlash: a tenant with a space and a slash, sent path-escaped, is stored and listed as it is.
func TestTenantKeyTenantWithSlash(t *testing.T) {
	srv, _ := tkStart(t)
	const tenant = "acme corp/eu"
	if k := tkSet(t, srv, tenant, "fake-a", "acme-1").TenantKey; k.Tenant != tenant {
		t.Fatalf("stored tenant %q", k.Tenant)
	}
	if list, _ := tkListOf(t, srv, tenant); len(list.Keys) != 1 || list.Keys[0].Tenant != tenant {
		t.Errorf("listed %+v", list.Keys)
	}
	if out := srv.MustCLI(t, "tenant-key", "list", tenant); !strings.Contains(out, tenant) || !strings.Contains(out, "me-1") {
		t.Errorf("tenant-key list %q:\n%s", tenant, out)
	}
	if out := srv.MustCLI(t, "tenant-key", "revoke", tenant, "fake-a"); !strings.Contains(out, "Revoked tenant key") {
		t.Errorf("tenant-key revoke %q:\n%s", tenant, out)
	}
}

// tkHealthStore answers TenantKeyHealth as told: a fixed health per id, an error wrapping ErrNotFound, or another error.
type tkHealthStore struct {
	core.Store
	mode *atomic.Int32 // 0 fixed, 1 not built, 2 broken
}

var tkHealthAt = time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)

func (s tkHealthStore) TenantKeyHealth(ctx context.Context, project string, ids []string, since time.Time) (map[string]core.KeyHealth, error) {
	switch s.mode.Load() {
	case 1:
		return nil, core.Errorf(core.ErrNotFound, "not built yet")
	case 2:
		return nil, errors.New("the ledger is down")
	}
	if since.After(time.Now().Add(-29*24*time.Hour)) || since.Before(time.Now().Add(-31*24*time.Hour)) {
		return nil, fmt.Errorf("since %v is not 30 days ago", since)
	}
	out := map[string]core.KeyHealth{}
	for _, id := range ids {
		ok := tkHealthAt.Add(5 * time.Minute)
		out[id] = core.KeyHealth{LastOKAt: &ok, LastErrorAt: &tkHealthAt, LastErrorKind: "auth", Calls30d: 12}
	}
	return out, nil
}

// TestTenantKeyListHealth: each listed key carries its health; while health is not built the keys come without it;
// any other health error is a 500.
func TestTenantKeyListHealth(t *testing.T) {
	var mode atomic.Int32
	srv, _ := tkStart(t, func(p *api.Parts) { p.Store = tkHealthStore{Store: p.Store, mode: &mode} })
	tkSet(t, srv, "acme", "fake-a", "acme-1")
	for _, tenant := range []string{"acme", ""} {
		list, _ := tkListOf(t, srv, tenant)
		h := list.Keys[0].Health
		if len(list.Keys) != 1 || h == nil || h.Calls30d != 12 || h.LastErrorKind != "auth" || h.LastOKAt == nil ||
			!h.LastOKAt.Equal(tkHealthAt.Add(5*time.Minute)) || h.LastErrorAt == nil || !h.LastErrorAt.Equal(tkHealthAt) {
			t.Errorf("list %q with health: %+v", tenant, list.Keys)
		}
	}
	if out := srv.MustCLI(t, "tenant-key", "list"); !strings.Contains(out, "auth 2026-11-24T10:00:00Z") || !strings.Contains(out, "2026-11-24T10:05:00Z") {
		t.Errorf("tenant-key list with health:\n%s", out)
	}

	mode.Store(1)
	list, body := tkListOf(t, srv, "acme")
	if len(list.Keys) != 1 || list.Keys[0].Health != nil || strings.Contains(string(body), "health") {
		t.Errorf("list while health is not built: %s", body)
	}
	if out := srv.MustCLI(t, "tenant-key", "list", "acme"); !strings.Contains(out, "me-1") {
		t.Errorf("tenant-key list without health:\n%s", out)
	}

	mode.Store(2)
	resp, body := srv.Do(t, "GET", "/admin/v1/tenants/acme/keys", "")
	wantError(t, resp, body, http.StatusInternalServerError, "internal", "")
}

// tkCLIStdin runs the CLI with stdin as standard input, as `printf acme-1 | bobr ...` does.
func tkCLIStdin(t *testing.T, srv *servertest.Server, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	srv.Settle(t)
	var out, errOut bytes.Buffer
	code = cli.Main(context.Background(), cli.Env{Args: args, Getenv: func(k string) string { return srv.Env[k] },
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut, Version: "test"})
	return out.String(), errOut.String(), code
}

// TestTenantKeyCLI: the acceptance steps for tenant keys, from the CLI.
func TestTenantKeyCLI(t *testing.T) {
	srv, _ := tkStart(t)
	change := tenancyKey(t, srv, "ops-1", core.RoleChange)

	out, errOut, code := tkCLIStdin(t, srv, "wrong-key", "tenant-key", "set", "acme", "fake-a", "--value", "-")
	if code != cli.ExitAPI || !strings.Contains(errOut, "error: invalid") || !strings.Contains(errOut, "fake-a refused this key (401)") {
		t.Errorf("a refused key: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	tkNothingStored(t, srv, "a refused key")
	out, errOut, code = tkCLIStdin(t, srv, "acme-1", "tenant-key", "set", "acme", "fake-a", "--value", "-")
	if code != cli.ExitOK || !strings.Contains(out, "tk_") || !strings.Contains(out, "me-1") || strings.Contains(out, "acme-1") {
		t.Errorf("set: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	out = srv.MustCLI(t, "tenant-key", "list", "acme", "--json")
	list := tkDecode[tkListed](t, []byte(out))
	if len(list.Keys) != 1 || list.Keys[0].Vendor != "fake-a" || list.Keys[0].Hint != "me-1" || list.Keys[0].Verified != "ok" ||
		list.Keys[0].Mode != core.KeyModeFallback || strings.Contains(out, "acme-1") {
		t.Errorf("tenant-key list acme --json:\n%s", out)
	}
	id := list.Keys[0].ID

	srv.Env["BOBR_KEY"] = change
	_, errOut, code = tkCLIStdin(t, srv, "acme-x", "tenant-key", "set", "acme", "fake-a", "--value", "-", "--on-behalf-of", "OPS-1")
	if code != cli.ExitAPI || !strings.Contains(errOut, "error: forbidden") {
		t.Errorf("set with a change key: exit %d, stderr %q", code, errOut)
	}
	_, errOut, code = srv.CLI(t, "tenant-key", "mode", "acme", "fake-a", "fallback", "--reason", "test", "--on-behalf-of", "OPS-1")
	if code != cli.ExitAPI || !strings.Contains(errOut, "error: forbidden") {
		t.Errorf("mode with a change key: exit %d, stderr %q", code, errOut)
	}
	srv.Env["BOBR_KEY"] = srv.AdminKey

	if out = srv.MustCLI(t, "tenant-key", "mode", "acme", "fake-a", "fallback", "--reason", "test"); !strings.Contains(out, id) ||
		!strings.Contains(out, "is already in mode fallback") {
		t.Errorf("mode fallback on a fallback key:\n%s", out)
	}
	if out = srv.MustCLI(t, "tenant-key", "list"); !strings.Contains(out, "TENANT") || !strings.Contains(out, "MODE") ||
		!strings.Contains(out, id) || strings.Contains(out, "acme-1") {
		t.Errorf("tenant-key list:\n%s", out)
	}

	srv.MustCLI(t, "tenant-key", "set", "acme", "fake-a", "--value", "acme-2", "--zdr", "account", "--evidence", "x", "--region", "eu-west-1")
	list = tkDecode[tkListed](t, []byte(srv.MustCLI(t, "tenant-key", "list", "acme", "--json")))
	want := &core.VendorPrivacy{ZDR: core.PrivacyAccount, Regions: []string{"eu-west-1"}, Evidence: "x"}
	if len(list.Keys) != 1 || !reflect.DeepEqual(list.Keys[0].Privacy, want) {
		t.Errorf("the claims set from the CLI: %+v", list.Keys)
	}
	if out = srv.MustCLI(t, "tenant-key", "set", "acme", "fake-a", "--value", "acme-1", "--mode", "exclusive"); !strings.Contains(out, "mode exclusive") {
		t.Errorf("set --mode exclusive:\n%s", out)
	}
	if out = srv.MustCLI(t, "tenant-key", "mode", "acme", "fake-a", "fallback"); !strings.Contains(out, "is now in mode fallback") {
		t.Errorf("mode fallback:\n%s", out)
	}
	if out = srv.MustCLI(t, "tenant-key", "mode", "acme", "fake-a", "fallback"); !strings.Contains(out, "is already in mode fallback") {
		t.Errorf("mode fallback again:\n%s", out)
	}
	if out = srv.MustCLI(t, "tenant-key", "mode", "acme", "fake-a", "exclusive", "--dry-run"); !strings.Contains(out, "dry run") {
		t.Errorf("mode --dry-run:\n%s", out)
	}
	if out = srv.MustCLI(t, "tenant-key", "revoke", "acme", "fake-a", "--dry-run"); !strings.Contains(out, "would be revoked") {
		t.Errorf("revoke --dry-run:\n%s", out)
	}
	if out = srv.MustCLI(t, "tenant-key", "revoke", "acme", "fake-a"); !strings.Contains(out, "Revoked tenant key") {
		t.Errorf("revoke:\n%s", out)
	}
	if out = srv.MustCLI(t, "tenant-key", "list"); out != "no tenant keys\n" {
		t.Errorf("an empty list:\n%s", out)
	}
}

// TestTenantKeyNotAnMCPTool: an agent may list, change the mode of and revoke tenant keys, never set one.
func TestTenantKeyNotAnMCPTool(t *testing.T) {
	srv, _ := tkStart(t)
	status, out := mcpSend(t, srv, "tools/list", nil)
	res, _ := out["result"].(map[string]any)
	tools, _ := res["tools"].([]any)
	names := map[string]bool{}
	for _, x := range tools {
		tool, _ := x.(map[string]any)
		name, _ := tool["name"].(string)
		names[name] = true
	}
	if status != http.StatusOK || !names["tenant_key_list"] || !names["tenant_key_mode"] || !names["tenant_key_revoke"] || names["tenant_key_set"] {
		t.Fatalf("tools/list: status %d, tools %v", status, names)
	}
	status, out = mcpSend(t, srv, "tools/call", map[string]any{"name": "tenant_key_set",
		"arguments": map[string]any{"tenant": "acme", "vendor": "fake-a", "value": "acme-1", "reason": "test"}})
	if msg, _ := at(out, "error", "message").(string); !strings.Contains(msg, "unknown tool") {
		t.Errorf("tools/call tenant_key_set: status %d, answer %v", status, out)
	}
	tkNothingStored(t, srv, "tools/call tenant_key_set")

	id := tkSet(t, srv, "acme", "fake-a", "acme-1").TenantKey.ID
	res = mcpTool(t, srv, "tenant_key_mode", map[string]any{"tenant": "acme", "vendor": "fake-a", "mode": "exclusive", "reason": "test"})
	if res["isError"] == true || !strings.Contains(mcpText(res), "exclusive") {
		t.Errorf("tenant_key_mode: %v", res)
	}
	if list, _ := tkListOf(t, srv, "acme"); list.Keys[0].ID != id || list.Keys[0].Mode != core.KeyModeExclusive {
		t.Errorf("after tenant_key_mode: %+v", list.Keys)
	}

	change := "Bearer " + tenancyKey(t, srv, "ops-1", core.RoleChange)
	status, out = mcpSend(t, srv, "tools/call", map[string]any{"name": "tenant_key_mode",
		"arguments": map[string]any{"tenant": "acme", "vendor": "fake-a", "mode": "fallback", "reason": "test", "on-behalf-of": "OPS-1"}}, "Authorization", change)
	res, _ = out["result"].(map[string]any)
	if status != http.StatusOK || res["isError"] != true || !strings.Contains(mcpText(res), "forbidden") {
		t.Errorf("tenant_key_mode with a change key: status %d, answer %v", status, out)
	}
	if list, _ := tkListOf(t, srv, "acme"); list.Keys[0].Mode != core.KeyModeExclusive {
		t.Errorf("a refused tenant_key_mode changed the mode to %q", list.Keys[0].Mode)
	}
	res = mcpTool(t, srv, "tenant_key_list", map[string]any{"tenant": "acme"})
	if res["isError"] == true || !strings.Contains(mcpText(res), id) || strings.Contains(mcpText(res), "acme-1") {
		t.Errorf("tenant_key_list: %v", res)
	}
	res = mcpTool(t, srv, "tenant_key_revoke", map[string]any{"tenant": "acme", "vendor": "fake-a", "reason": "test"})
	if res["isError"] == true {
		t.Errorf("tenant_key_revoke: %v", res)
	}
	if list, _ := tkListOf(t, srv, "acme"); len(list.Keys) != 0 {
		t.Errorf("after tenant_key_revoke: %+v", list.Keys)
	}
}
