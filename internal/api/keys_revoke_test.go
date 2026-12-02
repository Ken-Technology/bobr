// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// A key revoked on one process is refused by every other process on the same database from the moment the revoke
// answers, with no wait for a poll: the next request on the other process is 401. The other process's registry
// polls once an hour here and its snapshot does not move, so only the database can have refused the key; that
// read also drops the key from the other process's memory.
func TestRevokeStopsTheKeyOnEveryProcess(t *testing.T) {
	srv := servertest.Start(t)
	other := srv.Second(t, func(p *api.Parts) {
		p.Registry = registry.New(p.Store, time.Hour, slog.New(slog.DiscardHandler))
	})
	ctx := context.Background()

	// Each surface, with a fresh key of a role it takes, so each one's first request after the revoke is the one
	// the database refuses: the admin API, the OpenAI routes, the MCP, and the OpenAI routes with a key bound to
	// a tenant.
	cases := []struct {
		name, role, tenant string
		method, path, body string
	}{
		{"ops-admin", "admin", "", "GET", "/admin/v1/me", ""},
		{"app-call", "call", "", "GET", "/v1/models", ""},
		{"agent-mcp", "call", "", "POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`},
		{"acme-call", "call", "acme", "GET", "/v1/models", ""},
	}
	for _, c := range cases {
		resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"`+c.name+`","role":"`+c.role+`","tenant":"`+c.tenant+`"}`,
			core.HeaderReason, "test")
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s: create key: %d %s", c.name, resp.StatusCode, body)
		}
		key, id := at(decode(t, body), "key").(string), at(decode(t, body), "api_key", "id").(string)
		if err := other.Parts.Registry.Refresh(ctx, "demo"); err != nil {
			t.Fatal(err)
		}
		if _, found, _ := other.Parts.Registry.Key(keySum(key)); !found {
			t.Fatalf("%s: the other process does not hold the key before the revoke", c.name)
		}
		if resp, body := other.Do(t, c.method, c.path, c.body, rolesAs(key)...); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %s on the other process before the revoke: %d %s", c.name, c.path, resp.StatusCode, body)
		}
		before, err := other.Parts.Registry.Snapshot("demo")
		if err != nil {
			t.Fatal(err)
		}

		resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+id, "", core.HeaderReason, "test")
		if resp.StatusCode != http.StatusOK || at(decode(t, body), "revoked_at") == nil {
			t.Fatalf("%s: revoke: %d %s", c.name, resp.StatusCode, body)
		}

		// The very next request on the other process, then the one after it.
		for range 2 {
			resp, body := other.Do(t, c.method, c.path, c.body, rolesAs(key)...)
			if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), "invalid API key") {
				t.Fatalf("%s: %s on the other process after the revoke: %d %s", c.name, c.path, resp.StatusCode, body)
			}
		}
		if now, err := other.Parts.Registry.Snapshot("demo"); err != nil || now.LastChangeID != before.LastChangeID {
			t.Fatalf("%s: the other process reloaded its registry: the test no longer shows that the database refused the key", c.name)
		}
		if _, found, _ := other.Parts.Registry.Key(keySum(key)); found {
			t.Fatalf("%s: the read that refused the key left it in the other process's memory", c.name)
		}
	}
	// The project's other keys still work there.
	if resp, body := other.Do(t, "GET", "/admin/v1/me", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("the admin key on the other process: %d %s", resp.StatusCode, body)
	}
}

// keySum is the SHA-256 of key as the store and the registry index it.
func keySum(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// keysDown is a store whose FindKey fails while down is set, as a database the process cannot reach does. It
// remembers the deadline of the last FindKey's context.
type keysDown struct {
	core.Store
	down *atomic.Bool

	mu       sync.Mutex
	deadline time.Time // zero when the last call's context had none
}

func (s *keysDown) FindKey(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
	d, _ := ctx.Deadline()
	s.mu.Lock()
	s.deadline = d
	s.mu.Unlock()
	if s.down.Load() {
		return nil, errors.New("dial tcp 10.0.0.5:5432: connection refused")
	}
	return s.Store.FindKey(ctx, sha256Hex)
}

// While the database does not answer the key check, a key the process holds keeps working from memory, so an
// outage does not take the API down; a key memory no longer holds, revoked or never made, stays refused. That
// includes a key revoked on another process that this one has read as revoked since, though its registry has not
// reloaded: the read dropped it from memory for good. The check waits at most a second for the database, and the
// warning is logged once, not once a request. The registry polls once an hour here, so no poll drops a key.
func TestKeyCheckWhenTheDatabaseIsDownServesHeldKeys(t *testing.T) {
	log := servertest.CaptureLog(t)
	var down atomic.Bool
	var keys *keysDown
	srv := servertest.Start(t, func(p *api.Parts) {
		keys = &keysDown{Store: p.Store, down: &down}
		p.Store = keys
		p.Registry = registry.New(p.Store, time.Hour, slog.New(slog.DiscardHandler))
	})
	goneKey, gone := rolesNewKey(t, srv, "gone", core.RoleRead)
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+gone.ID, "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	// Revoked in the database only, as another process's revoke is: this process still holds the key until a
	// request reads it as revoked.
	seenKey, seen := rolesNewKey(t, srv, "seen", core.RoleRead)
	audit := core.Audit{Actor: "admin", ActorKind: "key", Reason: "test"}
	if _, _, err := srv.Store.RevokeKey(context.Background(), srv.Project, seen.ID, audit); err != nil {
		t.Fatal(err)
	}
	seenHash := keySum(seenKey)
	if _, found, _ := srv.Parts.Registry.Key(seenHash); !found {
		t.Fatal("the process does not hold the key revoked elsewhere")
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/me", "", rolesAs(seenKey)...)
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "invalid API key")
	if _, found, _ := srv.Parts.Registry.Key(seenHash); found {
		t.Fatal("the read that found the key revoked left it in memory")
	}

	down.Store(true)
	for range 3 {
		if resp, body := srv.Do(t, "GET", "/admin/v1/me", ""); resp.StatusCode != http.StatusOK {
			t.Fatalf("a held key with the database down: %d %s", resp.StatusCode, body)
		}
	}
	keys.mu.Lock()
	deadline := keys.deadline
	keys.mu.Unlock()
	if left := time.Until(deadline); deadline.IsZero() || left > time.Second {
		t.Fatalf("the key check's deadline is %v away; want at most a second", left)
	}
	for _, k := range []string{goneKey, seenKey, core.KeyPrefix + strings.Repeat("x", 40)} {
		resp, body = srv.Do(t, "GET", "/admin/v1/me", "", rolesAs(k)...)
		wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "invalid API key")
	}

	const warning = "key check: the database did not answer; serving the key this process holds"
	if n := strings.Count(log.String(), warning); n != 1 {
		t.Fatalf("the warning is logged %d times; want once:\n%s", n, log)
	}

	down.Store(false)
	resp, body = srv.Do(t, "GET", "/admin/v1/me", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the database is back: %d %s", resp.StatusCode, body)
	}
}

// BenchmarkKeyCheck measures one keyed request in process, without the network, on GET /admin/v1/me, which only
// answers the caller: with a key the process holds, which costs the key check one lookup in the database, serially
// and from many goroutines at once; and with a key it does not hold, which memory refuses with no query.
func BenchmarkKeyCheck(b *testing.B) {
	srv := servertest.Start(b)
	status := func(key string) int {
		req := httptest.NewRequest("GET", "/admin/v1/me", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, req)
		return rec.Code
	}
	unknown := core.KeyPrefix + strings.Repeat("x", 40)
	b.Run("held", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := status(srv.AdminKey); got != http.StatusOK {
				b.Fatalf("status %d", got)
			}
		}
	})
	b.Run("held-parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if got := status(srv.AdminKey); got != http.StatusOK {
					b.Errorf("status %d", got) // never Fatal off the benchmark's goroutine
					return
				}
			}
		})
	})
	b.Run("unknown", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := status(unknown); got != http.StatusUnauthorized {
				b.Fatalf("status %d", got)
			}
		}
	})
}
