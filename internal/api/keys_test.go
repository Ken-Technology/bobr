// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// rolesNewKey creates a key through POST /admin/v1/keys with the admin key and returns the key and its row.
func rolesNewKey(t *testing.T, srv *servertest.Server, name string, role core.Role4Key) (string, core.APIKey) {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"`+name+`","role":"`+string(role)+`"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key %s: %d %s", name, resp.StatusCode, body)
	}
	var out struct {
		Key    string      `json:"key"`
		APIKey core.APIKey `json:"api_key"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Key, out.APIKey
}

// rolesAs is the Authorization header of key and X-Bobr-On-Behalf-Of OPS-1, which a change key's write must send,
// followed by header.
func rolesAs(key string, header ...string) []string {
	return append([]string{"Authorization", "Bearer " + key, core.HeaderOnBehalf, "OPS-1"}, header...)
}

// rolesKeyChanges returns the change rows of key name in project demo, newest first.
func rolesKeyChanges(t *testing.T, srv *servertest.Server, name string) []core.Change {
	t.Helper()
	chs, err := srv.Store.ListChanges(context.Background(), "demo", core.KindKey, name, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return chs
}

// rolesKeyID returns the id of key name in project demo.
func rolesKeyID(t *testing.T, srv *servertest.Server, name string) string {
	t.Helper()
	keys, err := srv.Store.ListKeys(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.Name == name {
			return k.ID
		}
	}
	t.Fatalf("no key %s", name)
	return ""
}

func TestKeysCreate(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"agent","role":"change"}`, core.HeaderReason, "a key for the agent")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	v := decode(t, body)
	key, _ := v["key"].(string)
	sum := sha256.Sum256([]byte(key))
	if !strings.HasPrefix(key, core.KeyPrefix) || len(key) != 45 || at(v, "api_key", "prefix") != key[:12] ||
		at(v, "api_key", "role") != "change" || at(v, "api_key", "name") != "agent" || at(v, "api_key", "project") != "demo" ||
		at(v, "api_key", "created_at") == nil || at(v, "api_key", "revoked_at") != nil ||
		strings.Contains(string(body), "sha256") || strings.Contains(string(body), hex.EncodeToString(sum[:])) {
		t.Fatalf("create: %s", body)
	}
	// The new key works at once.
	if resp, body := srv.Do(t, "GET", "/admin/v1/status", "", rolesAs(key)...); resp.StatusCode != http.StatusOK {
		t.Fatalf("status with the new key: %d %s", resp.StatusCode, body)
	}
	chs := rolesKeyChanges(t, srv, "agent")
	if len(chs) != 1 {
		t.Fatalf("changes: %+v", chs)
	}
	var after any
	_ = json.Unmarshal(chs[0].After, &after)
	if c := chs[0]; c.Version != 1 || len(c.Before) != 0 || !sameJSON(t, after, `{"name":"agent","role":"change"}`) ||
		c.Actor != "admin" || c.ActorKind != "key" || c.Reason != "a key for the agent" {
		t.Fatalf("change: %+v", c)
	}

	resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"agent","role":"read"}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
	_, gone := rolesNewKey(t, srv, "gone", core.RoleRead)
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+gone.ID, "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke gone: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"gone","role":"read"}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusConflict, "conflict", "key gone already exists")
	resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"Agent","role":"read"}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"a key name is 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
	resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"boss","role":"owner"}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "role must be call, read, change or admin")
	resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"boss","role":"read"}`, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	// A key cannot mint a higher one.
	resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"boss","role":"admin"}`, rolesAs(key, core.HeaderReason, "test")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the admin role; the caller has change")
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"boss","role":"change"}`, rolesAs(reader, core.HeaderReason, "test")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the admin role; the caller has read")
	_, body = srv.Do(t, "GET", "/admin/v1/keys", "")
	if strings.Contains(string(body), `"boss"`) {
		t.Fatalf("a refused key was stored: %s", body)
	}
}

// readBackDown is a store whose FindKey fails once for the key CreateKey stored last, as a database that drops
// the connection right after the write commits would.
type readBackDown struct {
	core.Store
	mu      sync.Mutex
	created string
}

func (s *readBackDown) CreateKey(ctx context.Context, key core.APIKey, sha256Hex string, a core.Audit) (*core.Change, error) {
	ch, err := s.Store.CreateKey(ctx, key, sha256Hex, a)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.created = sha256Hex
	return ch, err
}

func (s *readBackDown) FindKey(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
	s.mu.Lock()
	down := sha256Hex == s.created
	if down {
		s.created = ""
	}
	s.mu.Unlock()
	if down {
		return nil, errors.New("the database did not answer")
	}
	return s.Store.FindKey(ctx, sha256Hex)
}

// A key stored before its read-back fails is still answered, as the row it was stored as: a 500 would lose the
// only copy of a live key.
func TestKeysCreateWhenTheReadBackFails(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = &readBackDown{Store: p.Store} })
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"agent","role":"call","tenant":"acme","grants":["tenant_keys"]}`,
		core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Key    string      `json:"key"`
		APIKey core.APIKey `json:"api_key"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(out.Key))
	want, err := srv.Store.FindKey(context.Background(), hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatalf("the answered key is not stored: %v", err)
	}
	got := out.APIKey
	if got.ID != want.ID || got.Project != "demo" || got.Name != "agent" || got.Role != core.RoleCall ||
		got.Prefix != want.Prefix || got.Prefix != out.Key[:12] || got.Tenant != "acme" ||
		!slices.Equal(got.Grants, want.Grants) || !got.CreatedAt.Equal(want.CreatedAt) || got.RevokedAt != nil {
		t.Fatalf("answered %+v, stored %+v", got, *want)
	}
}

// The key created and key revoked lines name the project and the key's name and role, the first one also its
// tenant and grants, and neither holds the key or its hash.
func TestKeysLogLines(t *testing.T) {
	log := servertest.CaptureLog(t)
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"agent","role":"call","tenant":"acme","grants":["tenant_keys"]}`,
		core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	key, _ := decode(t, body)["key"].(string)
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+rolesKeyID(t, srv, "agent"), "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}

	text := log.String()
	lines := map[string]map[string]any{}
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		var v map[string]any
		if json.Unmarshal([]byte(l), &v) == nil && v["name"] == "agent" {
			if msg, _ := v["msg"].(string); msg == "key created" || msg == "key revoked" {
				lines[msg] = v
			}
		}
	}
	created, revoked := lines["key created"], lines["key revoked"]
	if created == nil || created["project"] != "demo" || created["role"] != "call" || created["tenant"] != "acme" ||
		created["grants"] != "tenant_keys" {
		t.Fatalf("key created line %v in:\n%s", created, text)
	}
	if revoked == nil || revoked["project"] != "demo" || revoked["role"] != "call" {
		t.Fatalf("key revoked line %v in:\n%s", revoked, text)
	}
	sum := sha256.Sum256([]byte(key))
	if key == "" || strings.Contains(text, key) || strings.Contains(text, hex.EncodeToString(sum[:])) {
		t.Fatalf("the log holds the key or its hash:\n%s", text)
	}
}

func TestKeysCreateDryRun(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys?dry_run=true", `{"name":"agent","role":"change"}`,
		core.HeaderReason, "test", core.HeaderOnBehalf, "issue 7")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	v := decode(t, body)
	if at(v, "change", "id") != 0.0 || at(v, "change", "version") != 1.0 || at(v, "change", "kind") != "key" ||
		at(v, "change", "name") != "agent" || at(v, "change", "before") != nil ||
		!sameJSON(t, at(v, "change", "after"), `{"name":"agent","role":"change"}`) || at(v, "change", "reason") != "test" ||
		at(v, "change", "actor") != "admin" || at(v, "change", "actor_kind") != "key" ||
		at(v, "change", "on_behalf_of") != "issue 7" || at(v, "change", "created_at") == nil || v["key"] != nil {
		t.Fatalf("dry run: %s", body)
	}
	_, body = srv.Do(t, "GET", "/admin/v1/keys", "")
	if strings.Contains(string(body), `"agent"`) || len(rolesKeyChanges(t, srv, "agent")) != 0 {
		t.Fatalf("a dry run stored a key: %s", body)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/keys?dry_run=true", `{"name":"admin","role":"read"}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusConflict, "conflict", "key admin already exists")
}

// A key keeps the client it was made for: the create answers it, the list answers it, its change row holds it, and
// a key made without one says nothing of it.
func TestKeysClient(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"coder","role":"call","client":"claude-code"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	if v := decode(t, body); at(v, "api_key", "client") != "claude-code" || at(v, "api_key", "role") != "call" {
		t.Fatalf("create: %s", body)
	}
	chs := rolesKeyChanges(t, srv, "coder")
	var after any
	if len(chs) != 1 || json.Unmarshal(chs[0].After, &after) != nil ||
		!sameJSON(t, after, `{"name":"coder","role":"call","client":"claude-code"}`) {
		t.Fatalf("changes: %+v", chs)
	}

	rolesNewKey(t, srv, "plain", core.RoleCall)
	_, body = srv.Do(t, "GET", "/admin/v1/keys", "")
	var keys []map[string]any
	if err := json.Unmarshal(body, &keys); err != nil {
		t.Fatal(err)
	}
	seen := map[string]any{}
	for _, k := range keys {
		client, has := k["client"]
		if has {
			seen[k["name"].(string)] = client
		}
	}
	if len(seen) != 1 || seen["coder"] != "claude-code" {
		t.Fatalf("the list's clients %v, want only coder's: %s", seen, body)
	}

	// A dry run answers the change with the client and stores nothing.
	resp, body = srv.Do(t, "POST", "/admin/v1/keys?dry_run=true", `{"name":"coder-2","role":"change","client":"codex"}`, core.HeaderReason, "test")
	if v := decode(t, body); resp.StatusCode != http.StatusOK ||
		!sameJSON(t, at(v, "change", "after"), `{"name":"coder-2","role":"change","client":"codex"}`) {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}

	for _, bad := range []string{"Claude Code", "-cli", strings.Repeat("a", 65)} {
		resp, body = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"odd","role":"call","client":"`+bad+`"}`, core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", core.KeyClientRule)
	}
	_, body = srv.Do(t, "GET", "/admin/v1/keys", "")
	if strings.Contains(string(body), `"odd"`) || strings.Contains(string(body), `"coder-2"`) {
		t.Fatalf("a refused or dry-run key was stored: %s", body)
	}

	// The role change, the rename and both revokes answer the key with its client, and a key with none without one.
	coder, plain := rolesKeyID(t, srv, "coder"), rolesKeyID(t, srv, "plain")
	clients := func(what string, raw []byte, keys []any, want ...any) {
		t.Helper()
		if len(keys) != len(want) {
			t.Fatalf("%s answers %d keys, want %d: %s", what, len(keys), len(want), raw)
		}
		for i, k := range keys {
			if got := k.(map[string]any)["client"]; got != want[i] {
				t.Fatalf("%s: key %d has the client %v, want %v: %s", what, i, got, want[i], raw)
			}
		}
	}
	ids := `{"ids":["` + coder + `","` + plain + `"]`
	resp, body = srv.Do(t, "POST", "/admin/v1/keys/update", ids+`,"role":"read"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("role change: %d %s", resp.StatusCode, body)
	}
	byID := func(v map[string]any) []any { // the batch answers its keys in id order
		out := make([]any, 2)
		for _, k := range v["keys"].([]any) {
			out[map[string]int{coder: 0, plain: 1}[k.(map[string]any)["id"].(string)]] = k
		}
		return out
	}
	clients("the role change", body, byID(decode(t, body)), "claude-code", nil)
	resp, body = srv.Do(t, "POST", "/admin/v1/keys/"+coder+"/rename", `{"to":"coder-3"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rename: %d %s", resp.StatusCode, body)
	}
	clients("the rename", body, []any{decode(t, body)["key"]}, "claude-code")
	resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+coder+"?dry_run=true", "", core.HeaderReason, "test")
	if v := decode(t, body); resp.StatusCode != http.StatusOK ||
		!sameJSON(t, at(v, "change", "before"), `{"name":"coder-3","role":"read","client":"claude-code"}`) {
		t.Fatalf("revoke dry run: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/keys/revoke", `{"ids":["`+plain+`"]}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bulk revoke: %d %s", resp.StatusCode, body)
	}
	clients("the bulk revoke", body, decode(t, body)["keys"].([]any), nil)
	resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+coder, "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	clients("the revoke", body, []any{decode(t, body)}, "claude-code")
	if chs := rolesKeyChanges(t, srv, "coder-3"); len(chs) != 4 || json.Unmarshal(chs[0].Before, &after) != nil ||
		!sameJSON(t, after, `{"name":"coder-3","role":"read","client":"claude-code"}`) {
		t.Fatalf("the revoked key's changes: %+v", chs)
	}
}

func TestKeysRevoke(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	key, row := rolesNewKey(t, srv, "agent", core.RoleChange)

	resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+row.ID+"?dry_run=true", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	v := decode(t, body)
	if at(v, "change", "id") != 0.0 || at(v, "change", "version") != 2.0 || at(v, "change", "kind") != "key" ||
		at(v, "change", "name") != "agent" || at(v, "change", "after") != nil ||
		!sameJSON(t, at(v, "change", "before"), `{"name":"agent","role":"change"}`) || at(v, "change", "actor") != "admin" {
		t.Fatalf("dry run: %s", body)
	}
	if resp, body := srv.Do(t, "GET", "/admin/v1/status", "", rolesAs(key)...); resp.StatusCode != http.StatusOK {
		t.Fatalf("the key after a dry run: %d %s", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+row.ID, "", core.HeaderReason, "test")
	v = decode(t, body)
	revokedAt := at(v, "revoked_at")
	if resp.StatusCode != http.StatusOK || revokedAt == nil || v["id"] != row.ID || v["name"] != "agent" {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	// Its very next request, with no wait.
	resp, body = srv.Do(t, "GET", "/admin/v1/status", "", rolesAs(key)...)
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "invalid API key")

	n := len(rolesKeyChanges(t, srv, "agent"))
	for _, q := range []string{"", "?dry_run=true"} {
		resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+row.ID+q, "", core.HeaderReason, "test")
		if resp.StatusCode != http.StatusOK || at(decode(t, body), "revoked_at") != revokedAt {
			t.Fatalf("revoke again%s: %d %s", q, resp.StatusCode, body)
		}
	}
	if got := len(rolesKeyChanges(t, srv, "agent")); n != 2 || got != n {
		t.Fatalf("key changes: %d after the revoke, %d after revoking again", n, got)
	}

	resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/nope", "", core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "key nope does not exist")
	resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+row.ID, "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	// A key of another project is not found.
	other := core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_bbbbbbb"}
	if _, err := srv.Store.CreateProject(ctx, "other", other, fmt.Sprintf("%064x", 2), false); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"", "?dry_run=true"} {
		resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+other.ID+q, "", core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusNotFound, "not_found", "")
	}
	if k, err := srv.Store.FindKey(ctx, fmt.Sprintf("%064x", 2)); err != nil || k.RevokedAt != nil {
		t.Fatalf("the other project's key: %+v %v", k, err)
	}
}

func TestKeysLastAdminKey(t *testing.T) {
	srv := servertest.Start(t)
	adminID := rolesKeyID(t, srv, "admin")
	n := len(rolesKeyChanges(t, srv, "admin"))
	for _, q := range []string{"?dry_run=true", ""} {
		resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+adminID+q, "", core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusConflict, "conflict", "this is the project's last admin key")
	}
	if resp, body := srv.Do(t, "GET", "/admin/v1/status", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("the admin key after the refusal: %d %s", resp.StatusCode, body)
	}
	if got := len(rolesKeyChanges(t, srv, "admin")); got != n {
		t.Fatalf("a refused revoke wrote %d change rows", got-n)
	}

	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "admin2", "--role", "admin", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+adminID+"?dry_run=true", "", rolesAs(created.Key, core.HeaderReason, "test")...)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "change", "name") != "admin" {
		t.Fatalf("dry run with a second admin key: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+adminID, "", rolesAs(created.Key, core.HeaderReason, "test")...)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "revoked_at") == nil {
		t.Fatalf("revoke the first admin key: %d %s", resp.StatusCode, body)
	}
	// admin2 is now the last one.
	resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+rolesKeyID(t, srv, "admin2"), "", rolesAs(created.Key, core.HeaderReason, "test")...)
	wantError(t, resp, body, http.StatusConflict, "conflict", "this is the project's last admin key")
}

func TestKeysList(t *testing.T) {
	srv := servertest.Start(t)
	_, agent := rolesNewKey(t, srv, "agent", core.RoleChange)
	rolesNewKey(t, srv, "reader", core.RoleRead)
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+agent.ID, "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/keys", "")
	var keys []core.APIKey
	if err := json.Unmarshal(body, &keys); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %v %s", resp.StatusCode, err, body)
	}
	if len(keys) != 3 || keys[0].Name != "admin" || keys[1].Name != "agent" || keys[2].Name != "reader" ||
		keys[0].RevokedAt != nil || keys[1].RevokedAt == nil || keys[2].RevokedAt != nil || keys[1].Role != core.RoleChange ||
		strings.Contains(string(body), "sha256") {
		t.Fatalf("list: %s", body)
	}
	for _, k := range keys {
		if k.Project != "demo" || k.ID == "" || len(k.Prefix) != 12 || k.CreatedAt.IsZero() {
			t.Fatalf("list: %+v", k)
		}
	}
}

func TestRolesAdminRule(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	change, _ := rolesNewKey(t, srv, "agent", core.RoleChange)
	asChange := func(header ...string) []string { return rolesAs(change, append(header, core.HeaderReason, "test")...) }
	before, err := srv.Store.ListChanges(ctx, "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}

	const vendor = `{"spec":{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","key_ref":"fake-c"}}`
	const settings = `{"spec":{"capture_days":7}}`
	const sensitive = `{"spec":{"group":"support","type":"chat","sensitive":true,"settings":{"model":"small-1","thinking":"low","max_tokens":512}}}`
	for _, q := range []string{"", "?dry_run=true"} {
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/vendor/fake-c"+q, vendor, asChange()...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to vendor fake-c needs the admin role")
		resp, body = srv.Do(t, "PUT", "/admin/v1/objects/settings/project"+q, settings, asChange()...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to settings project needs the admin role")
		resp, body = srv.Do(t, "DELETE", "/admin/v1/objects/vendor/fake-a"+q, "", asChange()...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to vendor fake-a needs the admin role")
		resp, body = srv.Do(t, "PUT", "/admin/v1/objects/operation/support.reply"+q, sensitive, asChange()...)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to operation support.reply needs the admin role")
	}
	after, err := srv.Store.ListChanges(ctx, "demo", "", "", 0, 500)
	if err != nil || len(after) != len(before) {
		t.Fatalf("refused writes wrote %d change rows (%v)", len(after)-len(before), err)
	}

	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/support.reply",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low","max_tokens":256}}}`, asChange()...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("max_tokens with a change key: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/group/billing", `{"spec":{}}`, asChange()...); resp.StatusCode != http.StatusOK {
		t.Fatalf("group with a change key: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-a", "", rolesAs(change)...); resp.StatusCode != http.StatusOK {
		t.Fatalf("read a vendor with a change key: %d %s", resp.StatusCode, body)
	}

	// The admin key makes the same writes.
	for path, spec := range map[string]string{"vendor/fake-c": vendor, "settings/project": settings, "operation/support.reply": sensitive} {
		if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+path, spec, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s with the admin key: %d %s", path, resp.StatusCode, body)
		}
	}
	// Turning sensitive off again needs admin too.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/operation/support.reply",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low","max_tokens":512}}}`, asChange()...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

func TestRolesMe(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/me", "")
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body), `{"project":"demo","name":"admin","kind":"key","role":"admin"}`) {
		t.Fatalf("me as admin: %d %s", resp.StatusCode, body)
	}
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body = srv.Do(t, "GET", "/admin/v1/me", "", rolesAs(reader)...)
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body), `{"project":"demo","name":"reader","kind":"key","role":"read"}`) {
		t.Fatalf("me as reader: %d %s", resp.StatusCode, body)
	}
	caller, _ := rolesNewKey(t, srv, "caller", core.RoleCall)
	resp, body = srv.Do(t, "GET", "/admin/v1/me", "", rolesAs(caller)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the read role; the caller has call")
	resp, body = srv.Do(t, "GET", "/admin/v1/me", "", "Authorization", "")
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "missing API key")
}

func TestKeysCLI(t *testing.T) {
	srv := servertest.Start(t)
	out := srv.MustCLI(t, "key", "create", "agent2", "--role", "read")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 || lines[0] != "Created key agent2 with role read." || lines[1] != "Key (shown once):" ||
		!strings.HasPrefix(lines[2], core.KeyPrefix) || len(lines[2]) != 45 {
		t.Fatalf("key create:\n%s", out)
	}
	srv.Env["BOBR_KEY"] = lines[2]
	if out := srv.MustCLI(t, "whoami"); out != "agent2 (key) in project demo, role read\n" {
		t.Fatalf("whoami as agent2: %q", out)
	}
	srv.Env["BOBR_KEY"] = srv.AdminKey

	out = srv.MustCLI(t, "key", "list")
	if strings.Join(strings.Fields(strings.Split(out, "\n")[0]), " ") != "ID NAME ROLE PREFIX CREATED REVOKED TENANT GRANTS LAST USED" {
		t.Fatalf("key list header:\n%s", out)
	}
	row := func(out, name string) []string {
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) == 9 && f[1] == name {
				return f
			}
		}
		t.Fatalf("key list has no %s:\n%s", name, out)
		return nil
	}
	id := rolesKeyID(t, srv, "agent2")
	if f := row(out, "agent2"); f[0] != id || f[2] != "read" || f[3] != lines[2][:12] || f[5] != "-" {
		t.Fatalf("key list row: %q", f)
	}

	if out := srv.MustCLI(t, "key", "revoke", id, "--dry-run"); out != "dry run: key agent2 would be revoked; nothing was written\n" {
		t.Fatalf("key revoke --dry-run: %q", out)
	}
	if out := srv.MustCLI(t, "key", "revoke", id); out != "key agent2 is revoked\n" {
		t.Fatalf("key revoke: %q", out)
	}
	if f := row(srv.MustCLI(t, "key", "list"), "agent2"); f[5] == "-" {
		t.Fatalf("key list row after the revoke: %q", f)
	}
	if out := srv.MustCLI(t, "whoami"); out != "admin (key) in project demo, role admin\n" {
		t.Fatalf("whoami: %q", out)
	}
	if out := srv.MustCLI(t, "key", "create", "x", "--role", "read", "--dry-run"); out != "dry run: key x would be created with role read; nothing was written\n" {
		t.Fatalf("key create --dry-run: %q", out)
	}
	out = srv.MustCLI(t, "key", "create", "x", "--role", "read", "--dry-run", "--json")
	if v := decode(t, []byte(out)); at(v, "change", "name") != "x" || at(v, "change", "id") != 0.0 {
		t.Fatalf("key create --dry-run --json: %s", out)
	}
	// An error answer: the project's last admin key.
	_, stderr, code := srv.CLI(t, "key", "revoke", rolesKeyID(t, srv, "admin"))
	if code == 0 || stderr != "error: conflict: this is the project's last admin key\n" {
		t.Fatalf("key revoke of the last admin key: exit %d, %q", code, stderr)
	}
}
