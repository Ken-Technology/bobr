// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ListCacheSlots lists the fake store's entries under a base key, pinned to project and scope, without answers.
func (s *fakeStore) ListCacheSlots(_ context.Context, project, scope string, base []byte) ([]core.CacheEntry, []core.CacheEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.CacheEntry
	for _, e := range s.entries {
		if e.Project == project && e.Scope == scope && bytes.Equal(e.BaseKey, base) {
			e.Answer = nil
			out = append(out, e)
		}
	}
	return out, nil, nil
}

// failingSlots is the fake store with a ListCacheSlots that fails.
type failingSlots struct{ *fakeStore }

func (failingSlots) ListCacheSlots(context.Context, string, string, []byte) ([]core.CacheEntry, []core.CacheEntry, error) {
	return nil, nil, errors.New("connection refused")
}

// brokenSlots is the fake store that reports the keys in broken as rows that do not decode, and leaves them out
// of the slots: each the row under it as listed, with its created_at, or the key alone when no row is there. With
// during set, it runs during once it has read the rows and before it returns them, as listRace does.
type brokenSlots struct {
	*fakeStore
	broken [][]byte
	during func()
}

func (s *brokenSlots) ListCacheSlots(ctx context.Context, project, scope string, base []byte) ([]core.CacheEntry, []core.CacheEntry, error) {
	rows, _, err := s.fakeStore.ListCacheSlots(ctx, project, scope, base)
	var broken []core.CacheEntry
	for _, k := range s.broken {
		i := slices.IndexFunc(rows, func(e core.CacheEntry) bool { return bytes.Equal(k, e.Key) })
		if i < 0 {
			broken = append(broken, core.CacheEntry{Key: k})
			continue
		}
		broken = append(broken, core.CacheEntry{Key: k, CreatedAt: rows[i].CreatedAt})
		rows = slices.Delete(rows, i, i+1)
	}
	if s.during != nil {
		s.during()
	}
	return rows, broken, err
}

// listRace is the fake store whose ListCacheSlots runs during, when set, once it has read the rows and before it
// returns them: a write that lands while the list is in flight.
type listRace struct {
	*fakeStore
	during func()
}

func (s *listRace) ListCacheSlots(ctx context.Context, project, scope string, base []byte) ([]core.CacheEntry, []core.CacheEntry, error) {
	rows, broken, err := s.fakeStore.ListCacheSlots(ctx, project, scope, base)
	if s.during != nil {
		s.during()
	}
	return rows, broken, err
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

// TestBucketsSeeFillWrittenDuringList: an answer the writer stores and takes out of the buffer while the list is
// in flight still fills its slot: the list read the table before the answer reached it, and the buffer no longer
// holds it, so a picker that read the buffer after the list would see the slot free and send the call to the vendor.
func TestBucketsSeeFillWrittenDuringList(t *testing.T) {
	st := &listRace{}
	h := newHarness(t, func(cfg *Config) {
		st.fakeStore = cfg.Store.(*fakeStore)
		cfg.Store = st
	}, WithBuckets())
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	h.fillSlots(t, q, "A", "B")
	release := h.blockPuts()
	defer release()
	if l := h.fill(t, again(q), "C"); l.Key != hex.EncodeToString(SlotKey(base, 2)) {
		t.Fatalf("fill: key %s, want slot 2", l.Key)
	}
	st.during = func() {
		st.during = nil
		release()
		h.written(t)
	}
	h.pickInOrder(t, 2)
	h.wantHit(t, again(q), "C")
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

// TestBucketsSlotInvalid: a picked slot that no longer decodes is a bad entry: a miss filed under that slot,
// counted, and deleted.
func TestBucketsSlotInvalid(t *testing.T) {
	h := newHarness(t, nil, WithBuckets())
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	h.fillSlots(t, q, "A", "B", "C")
	h.pickInOrder(t, 1)
	h.st.getHook = func(context.Context) error {
		return core.Errorf(core.ErrInvalid, "component hashes must be 40 bytes, got 1")
	}
	slot1 := SlotKey(base, 1)
	if l := h.wantMiss(t, again(q), ReasonNotFound); l.Key != hex.EncodeToString(slot1) {
		t.Fatalf("key %s, want slot 1", l.Key)
	}
	h.written(t)
	if _, ok := h.st.stored(slot1); ok {
		t.Error("the slot that does not decode was not deleted")
	}
	if b, s := h.c.badEntries.Load(), h.c.storeErrors.Load(); b != 1 || s != 0 {
		t.Errorf("bad entries %d, store errors %d, want 1 and 0", b, s)
	}
}

// TestBucketsBrokenRows: rows the list leaves out because they do not decode are bad entries, counted and
// deleted, and the lowest of their slots is filled; a row whose slot's answer waits in the buffer is left to it.
func TestBucketsBrokenRows(t *testing.T) {
	st := &brokenSlots{}
	h := newHarness(t, func(cfg *Config) {
		st.fakeStore = cfg.Store.(*fakeStore)
		cfg.Store = st
	}, WithBuckets())
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	h.fillSlots(t, q, "A", "B", "C")
	slot1, slot2 := SlotKey(base, 1), SlotKey(base, 2)
	st.broken = [][]byte{slot1, slot2}

	l := h.wantMiss(t, again(q), ReasonNotFound)
	if l.Key != hex.EncodeToString(slot1) {
		t.Fatalf("key %s, want slot 1", l.Key)
	}
	h.written(t)
	for i, k := range [][]byte{slot1, slot2} {
		if _, ok := h.st.stored(k); ok {
			t.Errorf("broken slot %d was not deleted", i+1)
		}
	}
	if b, s := h.c.badEntries.Load(), h.c.storeErrors.Load(); b != 2 || s != 0 {
		t.Errorf("bad entries %d, store errors %d, want 2 and 0", b, s)
	}

	// Slot 1's answer waits in the buffer: the next lookup counts and deletes only slot 2's row, and fills it.
	release := h.blockPuts()
	defer release()
	r := again(q)
	h.c.Fill(r, l, textAnswer("D"), rowOf(r))
	if l := h.wantMiss(t, again(q), ReasonNotFound); l.Key != hex.EncodeToString(slot2) {
		t.Fatalf("key %s, want slot 2", l.Key)
	}
	if b := h.c.badEntries.Load(); b != 3 {
		t.Errorf("bad entries %d, want 3: slot 1's queued answer is no bad entry", b)
	}
	release()
	h.written(t)
	if e, ok := h.st.stored(slot1); !ok || e.SourceCallID != r.CallID {
		t.Errorf("slot 1 holds %+v (%v), want the queued answer, not deleted after it", e, ok)
	}
}

// TestBucketsBrokenRowRefilledDuringList: slot 1's row does not decode. A first caller finds it, counts it, queues
// its delete and fills slot 1 with D. A second caller reads D in the buffer; while its list is in flight, the writer
// deletes the broken row, writes D and takes it out of the buffer, so the list still reports the broken row. D
// replaced that row: the second caller neither counts it again nor deletes D, and serves D.
func TestBucketsBrokenRowRefilledDuringList(t *testing.T) {
	st := &brokenSlots{}
	h := newHarness(t, func(cfg *Config) {
		st.fakeStore = cfg.Store.(*fakeStore)
		cfg.Store = st
	}, WithBuckets())
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	h.fillSlots(t, q, "A", "B", "C")
	slot1 := SlotKey(base, 1)
	st.broken = [][]byte{slot1}
	for len(h.st.putStarted) > 0 {
		<-h.st.putStarted
	}

	// The writer holds another answer, so what the first caller queues waits behind it.
	release := h.blockPuts()
	defer release()
	h.fill(t, cacheQuery("Something else"), "other")
	<-h.st.putStarted

	h.clock.Add(time.Second) // D is created after the broken row
	r := again(q)
	l := h.wantMiss(t, r, ReasonNotFound)
	if l.Key != hex.EncodeToString(slot1) {
		t.Fatalf("first caller: key %s, want slot 1", l.Key)
	}
	h.c.Fill(r, l, textAnswer("D"), rowOf(r))

	st.during = func() {
		st.during = nil
		release()
		h.written(t)
	}
	h.pickInOrder(t, 1)
	h.wantHit(t, again(q), "D")
	h.written(t)
	if e, ok := h.st.stored(slot1); !ok || e.SourceCallID != r.CallID {
		t.Fatalf("slot 1 holds %+v (%v): D, a good answer written to slot 1, was deleted as a bad entry", e, ok)
	}
	if b, s := h.c.badEntries.Load(), h.c.storeErrors.Load(); b != 1 || s != 0 {
		t.Errorf("bad entries %d, store errors %d, want 1 and 0: one row did not decode", b, s)
	}
}

// TestBucketsBrokenRowRefilledByAnotherProcess: slot 1's row does not decode, and another process, which shares the
// store, refills slot 1 with D while this process's list is in flight. The list reports the broken row and no
// buffer here holds D, so this process counts the row and frees its slot; its delete is of the row as listed, its
// created_at too, so it misses D. D stays, and is served from then on.
func TestBucketsBrokenRowRefilledByAnotherProcess(t *testing.T) {
	st := &brokenSlots{}
	h := newHarness(t, func(cfg *Config) {
		st.fakeStore = cfg.Store.(*fakeStore)
		cfg.Store = st
	}, WithBuckets())
	other := &harness{st: h.st, reg: h.reg, clock: h.clock, log: &logRecorder{}}
	c, err := New(Config{Store: st, Registry: h.reg, Master: testMaster, Clock: h.clock, Log: slog.New(other.log)}, WithBuckets())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	other.c = c

	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	h.fillSlots(t, q, "A", "B", "C")
	slot1 := SlotKey(base, 1)
	st.broken = [][]byte{slot1}

	h.clock.Add(time.Second) // D is created after the broken row
	r := again(q)
	st.during = func() {
		st.during = nil
		if l := other.fill(t, r, "D"); l.Key != hex.EncodeToString(slot1) {
			t.Fatalf("the other process: key %s, want slot 1", l.Key)
		}
		other.written(t)
		st.broken = nil // D decodes
	}
	if l := h.wantMiss(t, again(q), ReasonNotFound); l.Key != hex.EncodeToString(slot1) {
		t.Fatalf("key %s, want slot 1, which the list reported broken", l.Key)
	}
	h.written(t)
	if e, ok := h.st.stored(slot1); !ok || e.SourceCallID != r.CallID {
		t.Fatalf("slot 1 holds %+v (%v): the delete of the broken row removed D, the answer written over it", e, ok)
	}
	if b, s := h.c.badEntries.Load(), h.c.storeErrors.Load(); b != 1 || s != 0 {
		t.Errorf("bad entries %d, store errors %d, want 1 and 0", b, s)
	}
	h.pickInOrder(t, 1)
	h.wantHit(t, again(q), "D")
}

// TestBucketsQueuedOtherScope: an entry in the buffer under a slot's key but of another project or scope does
// not fill that slot.
func TestBucketsQueuedOtherScope(t *testing.T) {
	h := newHarness(t, nil, WithBuckets())
	release := h.blockPuts()
	defer release()
	q := bucketQuery("Tell a joke", 3)
	base := h.baseKey(q)
	now := h.clock.Now()
	for _, ps := range [][2]string{{"other", "t:t1"}, {"demo", "t:t2"}} {
		h.c.enqueue(write{put: &core.CacheEntry{Key: SlotKey(base, 0), BaseKey: base, Project: ps[0], Scope: ps[1],
			SourceCallID: core.NewID(), Vendor: "fake-a", VendorModel: "small-1", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}})
		if l := h.wantMiss(t, again(q), ReasonNotFound); l.Key != hex.EncodeToString(base) {
			t.Errorf("project %s scope %s in the buffer: key %s, want slot 0", ps[0], ps[1], l.Key)
		}
	}
}

// TestBucketsCapped: buckets above 20 keep 20 answers: with 20 filled, a call is served one of them.
func TestBucketsCapped(t *testing.T) {
	h := newHarness(t, nil, WithBuckets())
	q := bucketQuery("Tell a joke", core.MaxCacheBuckets+5)
	texts := make([]string, core.MaxCacheBuckets)
	for i := range texts {
		texts[i] = "answer " + strconv.Itoa(i)
	}
	h.fillSlots(t, q, texts...)
	asked := h.pickInOrder(t, core.MaxCacheBuckets-1)
	h.wantHit(t, again(q), texts[core.MaxCacheBuckets-1])
	if len(*asked) != 1 || (*asked)[0] != core.MaxCacheBuckets {
		t.Errorf("intN asked %v, want %d", *asked, core.MaxCacheBuckets)
	}
}
