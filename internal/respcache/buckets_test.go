// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ListCacheSlots lists the fake store's entries under a base key, pinned to project and scope, without answers.
func (s *fakeStore) ListCacheSlots(_ context.Context, project, scope string, base []byte) ([]core.CacheEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.CacheEntry
	for _, e := range s.entries {
		if e.Project == project && e.Scope == scope && bytes.Equal(e.BaseKey, base) {
			e.Answer = nil
			out = append(out, e)
		}
	}
	return out, nil
}

// failingSlots is the fake store with a ListCacheSlots that fails.
type failingSlots struct{ *fakeStore }

func (failingSlots) ListCacheSlots(context.Context, string, string, []byte) ([]core.CacheEntry, error) {
	return nil, errors.New("connection refused")
}

// bucketQuery is cacheQuery at temperature 0.7 with buckets n.
func bucketQuery(text string, n int) core.CacheQuery {
	q := cacheQuery(text)
	pol := *q.Resolved.Settings.Cache
	pol.Buckets = n
	q.Resolved.Settings.Cache = &pol
	q.Request.Temperature = ptr(0.7)
	return q
}

// baseKey is q's base key.
func (h *harness) baseKey(q core.CacheQuery) []byte {
	return h.c.keyer.Key(q.Project, Scope(q.Resolved.Settings.Cache, q.Tenant), q.Resolved, q.Request)
}

// pickInOrder makes the bucket picker's random choice answer picks in turn, and records each n it was asked.
func (h *harness) pickInOrder(t *testing.T, picks ...int) *[]int {
	t.Helper()
	b, ok := h.c.slots.(*bucketPicker)
	if !ok {
		t.Fatalf("slot picker %T, want *bucketPicker", h.c.slots)
	}
	var asked []int
	b.intN = func(n int) int {
		asked = append(asked, n)
		if len(picks) == 0 {
			t.Fatal("the picker chose more often than the test expected")
		}
		i := picks[0]
		picks = picks[1:]
		return i
	}
	return &asked
}

// fillSlots fills q's first len(texts) slots in order, each written to the store.
func (h *harness) fillSlots(t *testing.T, q core.CacheQuery, texts ...string) {
	t.Helper()
	base := h.baseKey(q)
	for i, text := range texts {
		l := h.fill(t, again(q), text)
		if l.Status != core.CacheMiss || l.Reason != ReasonNotFound || l.Key != hex.EncodeToString(SlotKey(base, i)) {
			t.Fatalf("fill %d: %+v, want a miss not_found under slot %d", i, l, i)
		}
		h.written(t)
	}
}

func TestSlotKey(t *testing.T) {
	base := bytes.Repeat([]byte{3}, 32)
	if !bytes.Equal(SlotKey(base, 0), base) {
		t.Error("slot 0 is not the base key")
	}
	one, two := SlotKey(base, 1), SlotKey(base, 2)
	if bytes.Equal(one, base) || bytes.Equal(two, base) || bytes.Equal(one, two) {
		t.Errorf("slots 1 %x and 2 %x are not distinct from each other and the base key", one, two)
	}
	for i, n := range []string{"1", "2"} {
		material := append([]byte("bobr-rc-slot\x00"), base...)
		material = append(append(material, 0), n...)
		want := sha256.Sum256(material)
		if got := SlotKey(base, i+1); !bytes.Equal(got, want[:]) {
			t.Errorf("slot %s: %x, want %x", n, got, want)
		}
	}
	if bytes.Equal(SlotKey(base, 1), SlotKey(bytes.Repeat([]byte{4}, 32), 1)) {
		t.Error("slot 1 of two base keys is the same key")
	}
}

func TestBucketsFillInOrder(t *testing.T) {
	h := newHarness(t, nil, WithBuckets())
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	h.fillSlots(t, q, "A", "B", "C")
	for i, text := range []string{"A", "B", "C"} {
		e, ok := h.st.stored(SlotKey(base, i))
		if !ok || !bytes.Equal(e.BaseKey, base) || e.Project != "demo" || e.Scope != "t:t1" {
			t.Fatalf("slot %d: stored %v %+v, want an entry under base key %x", i, ok, e, base)
		}
		opened, err := h.c.open(&e)
		if err != nil || opened.Response.Content[0].Text != text {
			t.Errorf("slot %d holds %+v (%v), want %q", i, opened, err, text)
		}
	}
}

func TestBucketsSeeQueuedFills(t *testing.T) {
	h := newHarness(t, nil, WithBuckets())
	release := h.blockPuts()
	defer release()
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	for i, text := range []string{"A", "B", "C"} {
		l := h.fill(t, again(q), text)
		if l.Status != core.CacheMiss || l.Key != hex.EncodeToString(SlotKey(base, i)) {
			t.Fatalf("fill %d: %+v, want a miss under slot %d", i, l, i)
		}
	}
	h.st.mu.Lock()
	stored := len(h.st.entries)
	h.st.mu.Unlock()
	if stored != 0 {
		t.Fatal("a blocked put reached the store")
	}
	gets := h.st.getCount()
	l := h.c.Lookup(context.Background(), again(q))
	if l.Status != core.CacheHit || l.Response == nil {
		t.Fatalf("fourth lookup: %+v, want a hit from the buffer", l)
	}
	if text := l.Response.Content[0].Text; text != "A" && text != "B" && text != "C" {
		t.Errorf("hit %q, want A, B or C", text)
	}
	if h.st.getCount() != gets {
		t.Error("a queued slot was read from the store")
	}
}

func TestBucketsServeAtRandom(t *testing.T) {
	h := newHarness(t, nil, WithBuckets())
	q := bucketQuery("Tell a joke", 3)
	h.fillSlots(t, q, "A", "B", "C")
	asked := h.pickInOrder(t, 0, 1, 2)
	for _, text := range []string{"A", "B", "C"} {
		h.wantHit(t, again(q), text)
	}
	if len(*asked) != 3 || (*asked)[0] != 3 || (*asked)[1] != 3 || (*asked)[2] != 3 {
		t.Errorf("intN asked %v, want 3 three times", *asked)
	}
}

func TestBucketsStaleSlotIsFree(t *testing.T) {
	h := newHarness(t, nil, WithBuckets())
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	h.fillSlots(t, q, "A", "B", "C")
	slot1 := SlotKey(base, 1)
	h.st.mu.Lock()
	e := h.st.entries[string(slot1)]
	e.CreatedAt = h.clock.Now().Add(-2 * time.Hour) // older than the 1-hour TTL
	h.st.entries[string(slot1)] = e
	h.st.mu.Unlock()

	l := h.wantMiss(t, again(q), ReasonNotFound)
	if l.Key != hex.EncodeToString(slot1) {
		t.Fatalf("key %s, want slot 1", l.Key)
	}
	r := again(q)
	h.c.Fill(r, l, textAnswer("D"), rowOf(r))
	h.written(t)
	h.pickInOrder(t, 1)
	h.wantHit(t, again(q), "D")
}

func TestBucketsSlotGone(t *testing.T) {
	h := newHarness(t, nil, WithBuckets())
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	h.fillSlots(t, q, "A", "B", "C")
	h.pickInOrder(t, 1)
	h.st.getHook = func(context.Context) error { return core.Errorf(core.ErrNotFound, "swept") }
	if l := h.wantMiss(t, again(q), ReasonNotFound); l.Key != hex.EncodeToString(SlotKey(base, 1)) {
		t.Fatalf("key %s, want slot 1", l.Key)
	}
	if n := h.c.storeErrors.Load(); n != 0 {
		t.Errorf("store errors %d, want 0", n)
	}
}

func TestBucketsKeepOldEntry(t *testing.T) {
	h := newHarness(t, nil, WithBuckets())
	old := cacheQuery("Tell a joke") // temperature 0, no buckets: the base key is the only key
	h.fill(t, old, "old")
	h.written(t)
	base := h.baseKey(old)

	q := again(old)
	pol := *q.Resolved.Settings.Cache
	pol.Buckets = 2
	q.Resolved.Settings.Cache = &pol
	if !bytes.Equal(h.baseKey(q), base) {
		t.Fatal("buckets changed the base key")
	}
	l := h.wantMiss(t, q, ReasonNotFound)
	if l.Key != hex.EncodeToString(SlotKey(base, 1)) {
		t.Fatalf("key %s, want slot 1: the old entry is slot 0", l.Key)
	}
	h.c.Fill(q, l, textAnswer("new"), rowOf(q))
	h.written(t)
	h.pickInOrder(t, 0, 1)
	h.wantHit(t, again(q), "old")
	h.wantHit(t, again(q), "new")

	// Dropping buckets again serves slot 0.
	h.wantHit(t, again(old), "old")
}

func TestBucketsOffWithoutOption(t *testing.T) {
	h := newHarness(t, nil)
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	if l := h.fill(t, q, "A"); l.Key != hex.EncodeToString(base) {
		t.Fatalf("key %s, want the base key", l.Key)
	}
	h.written(t)
	for range 3 {
		h.wantHit(t, again(q), "A")
	}
}

func TestBucketsStoreError(t *testing.T) {
	h := newHarness(t, func(cfg *Config) { cfg.Store = failingSlots{cfg.Store.(*fakeStore)} }, WithBuckets())
	h.wantMiss(t, bucketQuery("Tell a joke", 3), ReasonStoreError)
	if n := h.c.storeErrors.Load(); n != 1 {
		t.Errorf("store errors %d, want 1", n)
	}
}
