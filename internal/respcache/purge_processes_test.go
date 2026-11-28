// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// wallClock is the real clock: the store compares an answer's fill time with the time Postgres gave a purge.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// gatedStore is a store whose puts say on started that one began, then wait until gate is closed.
type gatedStore struct {
	core.ResponseCacheStore
	gate    chan struct{}
	started chan struct{}
}

func (s *gatedStore) PutCacheEntries(ctx context.Context, entries []core.CacheEntry) error {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-s.gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.ResponseCacheStore.PutCacheEntries(ctx, entries)
}

// TestPurgeReachesAnotherProcess runs two caches on one store, as two bobr processes. B fills an answer and its
// writer holds it; A purges the tenant; then B writes. The store leaves B's answer out, so no row of it is left and
// A misses it. An answer B fills after the purge is stored.
func TestPurgeReachesAnotherProcess(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	key := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", key, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	start := func(s core.ResponseCacheStore) *Cache {
		c, err := New(Config{Store: s, Registry: &fakeRegistry{}, Master: testMaster, Clock: wallClock{}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close(context.Background()) })
		return c
	}
	gated := &gatedStore{ResponseCacheStore: st, gate: make(chan struct{}), started: make(chan struct{}, 4)}
	a, b := start(st), start(gated)
	fill := func(q core.CacheQuery, text string) {
		t.Helper()
		l := b.Lookup(ctx, q)
		if l.Status != core.CacheMiss {
			t.Fatalf("process B's lookup before its fill: %+v", l)
		}
		b.Fill(q, l, textAnswer(text), rowOf(q))
	}

	before := cacheQuery("filled before the purge")
	fill(before, "before")
	<-gated.started // B's writer holds the answer
	if _, err := NewAdmin(st, wallClock{}, a).Purge(ctx, core.CachePurgeInput{Project: "demo",
		Filter: core.CachePurgeFilter{Tenant: "t1"}, Audit: core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}}); err != nil {
		t.Fatal(err)
	}
	after := cacheQuery("filled after the purge")
	fill(after, "after")
	close(gated.gate)
	b.Close(ctx) // B writes what it holds

	if l := a.Lookup(ctx, again(before)); l.Status != core.CacheMiss {
		t.Errorf("process A's lookup of the answer filled before the purge: %+v, want a miss", l)
	}
	if l := a.Lookup(ctx, again(after)); l.Status != core.CacheHit {
		t.Errorf("process A's lookup of the answer filled after the purge: %+v, want a hit", l)
	}
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM response_cache WHERE project = 'demo'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("response_cache holds %d entries (%v), want only the one filled after the purge", n, err)
	}
}
