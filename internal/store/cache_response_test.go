// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// testCacheEntry is one entry of project demo, tenant t1, with every column set.
func testCacheEntry(key byte) core.CacheEntry {
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	return core.CacheEntry{
		Key: bytes.Repeat([]byte{key}, 32), BaseKey: bytes.Repeat([]byte{key + 1}, 32),
		Project: "demo", Scope: core.CacheScopeOfTenant("t1"), Operation: "support.reply", Variant: "default",
		Parts:  core.ComponentHashes{System: 1, Messages: 2, Parameters: 3, Extra: 4, Model: 5},
		Answer: []byte("sealed answer"), SizeBytes: 13, SourceCallID: core.NewID(), SourceTenant: "t1", Vendor: "fake-a", VendorModel: "small-1",
		CostUSD: 0.000022, Tokens: 17, LatencyMS: 120, CreatedAt: at, ExpiresAt: at.Add(time.Hour),
	}
}

// getEntry reads one entry or fails the test.
func getEntry(t *testing.T, st *store.PG, project, scope string, key []byte) *core.CacheEntry {
	t.Helper()
	e, err := st.GetCacheEntry(context.Background(), project, scope, key)
	if err != nil {
		t.Fatalf("GetCacheEntry: %v", err)
	}
	return e
}

func TestCacheEntryRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	want := testCacheEntry(1)
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{want}); err != nil {
		t.Fatal(err)
	}
	got := getEntry(t, st, want.Project, want.Scope, want.Key)
	if !bytes.Equal(got.Key, want.Key) || !bytes.Equal(got.BaseKey, want.BaseKey) || got.Project != want.Project ||
		got.Scope != want.Scope || got.Operation != want.Operation || got.Variant != want.Variant || got.Parts != want.Parts ||
		!bytes.Equal(got.Answer, want.Answer) || got.SizeBytes != want.SizeBytes || got.SourceCallID != want.SourceCallID ||
		got.SourceTenant != want.SourceTenant ||
		got.Vendor != want.Vendor || got.VendorModel != want.VendorModel || got.CostUSD != want.CostUSD ||
		got.Tokens != want.Tokens || got.LatencyMS != want.LatencyMS || !got.CreatedAt.Equal(want.CreatedAt) ||
		!got.ExpiresAt.Equal(want.ExpiresAt) || got.Hits != 0 || got.LastHitAt != nil {
		t.Fatalf("round trip:\n got %+v\nwant %+v", *got, want)
	}

	// Reads pin project and scope as well as the key.
	for _, c := range []struct{ project, scope string }{{"demo", core.CacheScopeOfTenant("t2")}, {"other", want.Scope}, {"demo", core.CacheSharedScope}} {
		if _, err := st.GetCacheEntry(ctx, c.project, c.scope, want.Key); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("project %s scope %s: %v, want ErrNotFound", c.project, c.scope, err)
		}
	}

	// A put of the same key replaces the entry and starts its hits again.
	if err := st.AddCacheHits(ctx, []core.CacheHitCount{{Key: want.Key, Hits: 4, LastHitAt: want.CreatedAt.Add(time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	if e := getEntry(t, st, want.Project, want.Scope, want.Key); e.Hits != 4 || e.LastHitAt == nil {
		t.Fatalf("hits %d, last hit %v", e.Hits, e.LastHitAt)
	}
	next := want
	next.Answer, next.SizeBytes, next.SourceCallID, next.CostUSD = []byte("another sealed answer"), 21, core.NewID(), 0.5
	next.CreatedAt = want.CreatedAt.Add(2 * time.Hour)
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{next}); err != nil {
		t.Fatal(err)
	}
	got = getEntry(t, st, want.Project, want.Scope, want.Key)
	if string(got.Answer) != "another sealed answer" || got.SizeBytes != 21 || got.SourceCallID != next.SourceCallID ||
		got.CostUSD != 0.5 || !got.CreatedAt.Equal(next.CreatedAt) || got.Hits != 0 || got.LastHitAt != nil {
		t.Fatalf("replaced entry: %+v", *got)
	}
}

func TestPutCacheEntriesRefusesSensitive(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	secret, plain := testCacheEntry(1), testCacheEntry(3)
	secret.Sensitive = true
	err := st.PutCacheEntries(ctx, []core.CacheEntry{secret, plain})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "1 sensitive entries were left out") {
		t.Fatalf("PutCacheEntries: %v, want ErrInvalid saying 1 entry was left out", err)
	}
	if _, err := st.GetCacheEntry(ctx, secret.Project, secret.Scope, secret.Key); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("the sensitive entry: %v, want ErrNotFound", err)
	}
	getEntry(t, st, plain.Project, plain.Scope, plain.Key)
	if err := st.PutCacheEntries(ctx, nil); err != nil {
		t.Errorf("no entries: %v", err)
	}
}

func TestAddCacheHits(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	e := testCacheEntry(1)
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{e}); err != nil {
		t.Fatal(err)
	}
	t1, t2 := e.CreatedAt.Add(time.Minute), e.CreatedAt.Add(2*time.Minute)
	unknown := bytes.Repeat([]byte{9}, 32)
	if err := st.AddCacheHits(ctx, []core.CacheHitCount{{Key: e.Key, Hits: 2, LastHitAt: t2}, {Key: unknown, Hits: 1, LastHitAt: t2}}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddCacheHits(ctx, []core.CacheHitCount{{Key: e.Key, Hits: 3, LastHitAt: t1}}); err != nil {
		t.Fatal(err)
	}
	got := getEntry(t, st, e.Project, e.Scope, e.Key)
	if got.Hits != 5 || got.LastHitAt == nil || !got.LastHitAt.Equal(t2) {
		t.Fatalf("hits %d, last hit %v; want 5 at %v (never moved back)", got.Hits, got.LastHitAt, t2)
	}
	if err := st.AddCacheHits(ctx, nil); err != nil {
		t.Errorf("no hits: %v", err)
	}
}

func TestDeleteCacheEntry(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	e := testCacheEntry(1)
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{e}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteCacheEntry(ctx, "other", e.Key, time.Time{}); err != nil {
		t.Fatal(err)
	}
	getEntry(t, st, e.Project, e.Scope, e.Key) // another project's delete leaves it
	if err := st.DeleteCacheEntry(ctx, e.Project, e.Key, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetCacheEntry(ctx, e.Project, e.Scope, e.Key); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("after delete: %v, want ErrNotFound", err)
	}
	if err := st.DeleteCacheEntry(ctx, e.Project, e.Key, time.Time{}); err != nil {
		t.Errorf("a second delete: %v", err)
	}
}

// TestDeleteCacheEntryAsListed: a delete with created_at removes the entry only while it is the row created then.
// An answer written over that row under the same key has a new created_at and stays; the row's own created_at, as
// the store read it back, deletes it.
func TestDeleteCacheEntryAsListed(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	old := testCacheEntry(1)
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{old}); err != nil {
		t.Fatal(err)
	}
	listed := getEntry(t, st, old.Project, old.Scope, old.Key).CreatedAt
	newer := old
	newer.CreatedAt = old.CreatedAt.Add(time.Second)
	newer.SourceCallID = core.NewID()
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{newer}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteCacheEntry(ctx, old.Project, old.Key, listed); err != nil {
		t.Fatal(err)
	}
	if got := getEntry(t, st, old.Project, old.Scope, old.Key); got.SourceCallID != newer.SourceCallID {
		t.Fatalf("after a delete of the row as listed: source call %s, want the newer answer's %s", got.SourceCallID, newer.SourceCallID)
	}
	at := getEntry(t, st, old.Project, old.Scope, old.Key).CreatedAt
	if err := st.DeleteCacheEntry(ctx, old.Project, old.Key, at); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetCacheEntry(ctx, old.Project, old.Scope, old.Key); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("after a delete at its own created_at: %v, want ErrNotFound", err)
	}
}

// TestGetCacheEntryBadParts: a row whose component hashes do not decode is ErrInvalid, which the cache reads as a
// bad entry to delete, not as a store error.
func TestGetCacheEntryBadParts(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	e := testCacheEntry(1)
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{e}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE response_cache SET parts = '\x01' WHERE key = $1`, e.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetCacheEntry(ctx, e.Project, e.Scope, e.Key); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a corrupt parts column: %v, want ErrInvalid", err)
	}
}
