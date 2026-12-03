// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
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

// keysDown is a store whose FindKeys, the key check's query, fails at once while down is set, as a database the
// process cannot reach does, and waits until its context ends while hang is set, as a database that stops
// answering does. It counts the FindKeys calls and remembers the deadline of the last one's context. holdNext
// holds the next call open.
type keysDown struct {
	core.Store
	down, hang atomic.Bool
	calls      atomic.Int64

	mu       sync.Mutex
	deadline time.Time   // zero when the last call's context had none
	held     *heldLookup // the next call's, from holdNext
}

// heldLookup is a FindKeys call that has read the keys and waits to answer what it read: started closes when it
// has read them, and the call answers when the test closes release.
type heldLookup struct{ started, release chan struct{} }

// holdNext makes the next FindKeys read the keys, close started, and wait for release before it answers what it
// read, as a query whose answer is still on its way does.
func (s *keysDown) holdNext() heldLookup {
	h := heldLookup{started: make(chan struct{}), release: make(chan struct{})}
	s.mu.Lock()
	s.held = &h
	s.mu.Unlock()
	return h
}

func (s *keysDown) FindKeys(ctx context.Context, sha256Hexes []string) (map[string]core.APIKey, error) {
	s.calls.Add(1)
	d, _ := ctx.Deadline()
	s.mu.Lock()
	s.deadline = d
	held := s.held
	s.held = nil
	s.mu.Unlock()
	switch {
	case s.down.Load():
		return nil, errors.New("connection refused")
	case s.hang.Load():
		<-ctx.Done()
		return nil, ctx.Err()
	}
	k, err := s.Store.FindKeys(ctx, sha256Hexes)
	if held != nil {
		close(held.started)
		select {
		case <-held.release:
		case <-ctx.Done():
		}
	}
	return k, err
}

// startKeysDown starts a server on a keysDown store, whose registry polls once an hour, so no poll drops a key.
func startKeysDown(t *testing.T) (*servertest.Server, *keysDown) {
	t.Helper()
	var keys *keysDown
	srv := servertest.Start(t, func(p *api.Parts) {
		keys = &keysDown{Store: p.Store}
		p.Store = keys
		p.Registry = registry.New(p.Store, time.Hour, slog.New(slog.DiscardHandler))
	})
	return srv, keys
}

// While the database does not answer the key check, a key the process holds keeps working from memory, so an
// outage does not take the API down; a key memory no longer holds, revoked or never made, stays refused, and
// never reaches the database. That includes a key revoked on another process that this one has read as revoked
// since, though its registry has not reloaded: the read dropped it from memory for good. The check waits at most
// a second for the database, and the warning is logged once, not once a request.
func TestKeyCheckWhenTheDatabaseIsDownServesHeldKeys(t *testing.T) {
	log := servertest.CaptureLog(t)
	srv, keys := startKeysDown(t)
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

	// The keys memory does not hold are refused with no lookup, with the database up and with it down.
	refused := []string{goneKey, seenKey, core.KeyPrefix + strings.Repeat("x", 40)}
	refuse := func(when string) {
		t.Helper()
		calls := keys.calls.Load()
		for _, k := range refused {
			resp, body := srv.Do(t, "GET", "/admin/v1/me", "", rolesAs(k)...)
			wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "invalid API key")
		}
		if n := keys.calls.Load() - calls; n != 0 {
			t.Fatalf("%s: the keys memory does not hold made %d lookups; want none", when, n)
		}
	}
	refuse("database up")

	keys.down.Store(true)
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
	refuse("database down")

	const warning = "key check: the database did not answer; serving the key this process holds"
	if n := strings.Count(log.String(), warning); n != 1 {
		t.Fatalf("the warning is logged %d times; want once:\n%s", n, log)
	}

	keys.down.Store(false)
	resp, body = srv.Do(t, "GET", "/admin/v1/me", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the database is back: %d %s", resp.StatusCode, body)
	}
}

// When the database stops answering, the request whose lookup times out waits the second, and the key check then
// pauses the lookups of the keys it holds: the requests that follow make no lookup and answer at once, from
// memory. A key it does not hold is still refused with no lookup.
func TestKeyCheckPausesLookupsAfterOneFails(t *testing.T) {
	srv, keys := startKeysDown(t)
	if resp, body := srv.Do(t, "GET", "/admin/v1/me", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("before: %d %s", resp.StatusCode, body)
	}

	keys.hang.Store(true)
	start := time.Now()
	if resp, body := srv.Do(t, "GET", "/admin/v1/me", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("the request whose lookup timed out: %d %s", resp.StatusCode, body)
	}
	if d := time.Since(start); d < 900*time.Millisecond {
		t.Fatalf("the request whose lookup timed out answered in %v; want about a second", d)
	}
	calls := keys.calls.Load()
	for range 5 {
		start := time.Now()
		if resp, body := srv.Do(t, "GET", "/admin/v1/me", ""); resp.StatusCode != http.StatusOK {
			t.Fatalf("a held key in the pause: %d %s", resp.StatusCode, body)
		}
		if d := time.Since(start); d > 500*time.Millisecond {
			t.Fatalf("a held key in the pause answered in %v; want at once", d)
		}
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/me", "", rolesAs(core.KeyPrefix+strings.Repeat("x", 40))...)
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "invalid API key")
	if n := keys.calls.Load() - calls; n != 0 {
		t.Fatalf("%d lookups in the pause; want none", n)
	}
}

// serveKey sends GET /admin/v1/me with key to h in process and returns the status.
func serveKey(h http.Handler, key string) int {
	req := httptest.NewRequest("GET", "/admin/v1/me", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// waitFor waits up to 5 seconds for cond.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited 5s for %s", what)
		}
	}
}

// Concurrent requests share the key check's queries, whatever their keys: while one query is in flight, every
// request that arrives waits for the one next query, which looks up all their keys. So 32 requests with one key and
// 8 with 8 other keys make 2 queries, not 40 and not 9.
func TestKeyCheckBatchesLookups(t *testing.T) {
	srv, keys := startKeysDown(t)
	a := api.New(srv.Parts) // its own key check, which KeyLookupsWaiting reads
	h := a.Handler()
	if code := serveKey(h, srv.AdminKey); code != http.StatusOK {
		t.Fatalf("before: %d", code)
	}
	var others []string
	for i := range 8 {
		key, _ := rolesNewKey(t, srv, fmt.Sprintf("agent-%d", i), core.RoleRead)
		others = append(others, key)
	}

	const n = 32
	before := keys.calls.Load()
	held := keys.holdNext()
	codes := make(chan int, n+len(others))
	go func() { codes <- serveKey(h, srv.AdminKey) }()
	<-held.started
	for range n - 1 {
		go func() { codes <- serveKey(h, srv.AdminKey) }()
	}
	for _, key := range others {
		go func() { codes <- serveKey(h, key) }()
	}
	waitFor(t, "the requests to wait for the next query", func() bool {
		return api.KeyLookupsWaiting(a) == n-1+len(others)
	})
	close(held.release)
	for range n + len(others) {
		if code := <-codes; code != http.StatusOK {
			t.Fatalf("a request: %d", code)
		}
	}
	if got := keys.calls.Load() - before; got != 2 {
		t.Fatalf("%d requests with %d keys made %d queries; want 2", n+len(others), 1+len(others), got)
	}
}

// A request whose client goes away while its key check waits for the database is refused, never served from
// memory: here the key is revoked in the database only, so memory would still let it in.
func TestKeyCheckClientGoneIsNotServedFromMemory(t *testing.T) {
	srv, keys := startKeysDown(t)
	a := api.New(srv.Parts)
	h := a.Handler()
	key, k := rolesNewKey(t, srv, "agent", core.RoleRead)
	audit := core.Audit{Actor: "admin", ActorKind: "key", Reason: "test"}
	if _, _, err := srv.Store.RevokeKey(context.Background(), srv.Project, k.ID, audit); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := srv.Parts.Registry.Key(keySum(key)); !found {
		t.Fatal("the process does not hold the key revoked elsewhere")
	}

	held := keys.holdNext()
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/admin/v1/me", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(rec, req)
	}()
	<-held.started
	cancel()
	<-done
	close(held.release)
	if rec.Code != 499 {
		t.Fatalf("a request whose client went away during the key check: %d %s; want 499", rec.Code, rec.Body)
	}
	if code := serveKey(h, key); code != http.StatusUnauthorized {
		t.Fatalf("the next request: %d; want 401", code)
	}
}

// A request that arrives after a revoke answered never takes the answer of a lookup that started before it: here
// that lookup read the key as live before the revoke and answers after it. The request that started it gets 200,
// as it would have before the revoke; the one that arrived after the revoke waits for the next lookup, which reads
// the revoke, and gets 401.
func TestKeyCheckAfterARevokeSharesNoEarlierLookup(t *testing.T) {
	srv, keys := startKeysDown(t)
	a := api.New(srv.Parts)
	h := a.Handler()
	key, k := rolesNewKey(t, srv, "agent", core.RoleRead)
	if code := serveKey(h, key); code != http.StatusOK {
		t.Fatalf("before the revoke: %d", code)
	}

	before := keys.calls.Load()
	held := keys.holdNext()
	early := make(chan int, 1)
	go func() { early <- serveKey(h, key) }()
	<-held.started // the lookup has read the key, live

	// Revoked in the database only, as another process's revoke is.
	audit := core.Audit{Actor: "admin", ActorKind: "key", Reason: "test"}
	if _, _, err := srv.Store.RevokeKey(context.Background(), srv.Project, k.ID, audit); err != nil {
		t.Fatal(err)
	}
	late := make(chan int, 1)
	go func() { late <- serveKey(h, key) }()
	waitFor(t, "the request after the revoke to wait for the next query", func() bool {
		return api.KeyLookupsWaiting(a) == 1
	})
	close(held.release)

	if code := <-early; code != http.StatusOK {
		t.Fatalf("the request that arrived before the revoke: %d; want 200", code)
	}
	if code := <-late; code != http.StatusUnauthorized {
		t.Fatalf("the request that arrived after the revoke: %d; want 401", code)
	}
	if got := keys.calls.Load() - before; got != 2 {
		t.Fatalf("%d lookups; want 2", got)
	}
}

// BenchmarkKeyCheck measures one keyed request in process, without the network, on GET /admin/v1/me, which only
// answers the caller. With a key the process holds, which costs the key check a lookup in the database: one request
// at a time, then 64 and 512 at once with one key and with 512 keys, whose requests share the key check's queries
// either way. With a key it does not hold, which memory refuses with no query.
func BenchmarkKeyCheck(b *testing.B) {
	srv := servertest.Start(b)
	ctx := context.Background()
	audit := core.Audit{Actor: "admin", ActorKind: "key", Reason: "bench"}
	var many []string
	for i := range 512 {
		key := core.KeyPrefix + fmt.Sprintf("%040d", i)
		k := core.APIKey{ID: core.NewID(), Project: srv.Project, Name: fmt.Sprintf("bench-%d", i), Role: core.RoleRead, Prefix: key[:12]}
		if _, err := srv.Store.CreateKey(ctx, k, keySum(key), audit); err != nil {
			b.Fatal(err)
		}
		many = append(many, key)
	}
	if err := srv.Parts.Registry.Refresh(ctx, srv.Project); err != nil {
		b.Fatal(err)
	}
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
	parallel := func(b *testing.B, requests int, keys []string) {
		b.ReportAllocs()
		b.SetParallelism(max(1, requests/runtime.GOMAXPROCS(0)))
		var next atomic.Int64
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if got := status(keys[next.Add(1)%int64(len(keys))]); got != http.StatusOK {
					b.Errorf("status %d", got) // never Fatal off the benchmark's goroutine
					return
				}
			}
		})
	}
	for _, n := range []int{64, 512} {
		b.Run(fmt.Sprintf("one-key-%d", n), func(b *testing.B) { parallel(b, n, []string{srv.AdminKey}) })
		b.Run(fmt.Sprintf("512-keys-%d", n), func(b *testing.B) { parallel(b, n, many) })
	}
	b.Run("unknown", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := status(unknown); got != http.StatusUnauthorized {
				b.Fatalf("status %d", got)
			}
		}
	})
}
