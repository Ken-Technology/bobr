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
// polls once an hour here, so its memory still holds the key, and only the database can have refused it.
func TestRevokeStopsTheKeyOnEveryProcess(t *testing.T) {
	srv := servertest.Start(t)
	other := srv.Second(t, func(p *api.Parts) {
		p.Registry = registry.New(p.Store, time.Hour, slog.New(slog.DiscardHandler))
	})
	ctx := context.Background()

	key, row := rolesNewKey(t, srv, "agent", core.RoleChange)
	sum := sha256.Sum256([]byte(key))
	hash := hex.EncodeToString(sum[:])
	if err := other.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := other.Parts.Registry.Key(hash); !found {
		t.Fatal("the other process does not hold the key before the revoke")
	}
	resp, body := other.Do(t, "GET", "/admin/v1/me", "", rolesAs(key)...)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "role") != "change" {
		t.Fatalf("me on the other process before the revoke: %d %s", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "DELETE", "/admin/v1/keys/"+row.ID, "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "revoked_at") == nil {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}

	// The very next request on the other process, on each surface: the admin API, the OpenAI routes and the MCP.
	resp, body = other.Do(t, "GET", "/admin/v1/me", "", rolesAs(key)...)
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "invalid API key")
	resp, body = other.Do(t, "GET", "/v1/models", "", rolesAs(key)...)
	if resp.StatusCode != http.StatusUnauthorized || at(decode(t, body), "error", "code") != "unauthorized" {
		t.Fatalf("/v1/models on the other process after the revoke: %d %s", resp.StatusCode, body)
	}
	resp, body = other.Do(t, "POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, rolesAs(key)...)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/mcp on the other process after the revoke: %d %s", resp.StatusCode, body)
	}
	if _, found, _ := other.Parts.Registry.Key(hash); !found {
		t.Fatal("the other process reloaded its registry: the test no longer shows that the database refused the key")
	}
	// The other keys of the project still work there.
	if resp, body := other.Do(t, "GET", "/admin/v1/me", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("the admin key on the other process: %d %s", resp.StatusCode, body)
	}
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
// outage does not take the API down; a key memory no longer holds, revoked or never made, stays refused. The check
// waits at most a second for the database, and the warning is logged once, not once a request.
func TestKeyCheckWhenTheDatabaseIsDownServesHeldKeys(t *testing.T) {
	log := servertest.CaptureLog(t)
	var down atomic.Bool
	var keys *keysDown
	srv := servertest.Start(t, func(p *api.Parts) {
		keys = &keysDown{Store: p.Store, down: &down}
		p.Store = keys
	})
	goneKey, gone := rolesNewKey(t, srv, "gone", core.RoleRead)
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+gone.ID, "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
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
	resp, body := srv.Do(t, "GET", "/admin/v1/me", "", rolesAs(goneKey)...)
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "invalid API key")
	resp, body = srv.Do(t, "GET", "/admin/v1/me", "", rolesAs(core.KeyPrefix+strings.Repeat("x", 40))...)
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "invalid API key")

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
