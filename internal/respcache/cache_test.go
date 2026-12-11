// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// fakeClock is a clock a test moves.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeRegistry answers one project's settings.
type fakeRegistry struct {
	mu       sync.Mutex
	settings core.SettingsSpec
}

func (r *fakeRegistry) Snapshot(project string) (*core.Snapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &core.Snapshot{Project: project, Settings: r.settings}, nil
}

func (r *fakeRegistry) setMaxTTL(seconds int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settings.CacheMaxTTLSeconds = seconds
}

// fakeStore keeps entries in memory. Its hooks block, fail or record what it was asked.
type fakeStore struct {
	core.ResponseCacheStore // the methods this task does not call panic

	mu         sync.Mutex
	entries    map[string]core.CacheEntry
	gets       int
	getHook    func(ctx context.Context) error // runs before a get; its error is the get's
	block      chan struct{}                   // a put waits until it is closed, or its context ends
	putStarted chan struct{}                   // receives once per put, when not full
	puts       int
	deleted    [][]byte
	hits       [][]core.CacheHitCount
}

func newFakeStore() *fakeStore {
	return &fakeStore{entries: map[string]core.CacheEntry{}, putStarted: make(chan struct{}, 16)}
}

func (s *fakeStore) GetCacheEntry(ctx context.Context, project, scope string, key []byte) (*core.CacheEntry, error) {
	s.mu.Lock()
	s.gets++
	hook := s.getHook
	s.mu.Unlock()
	if hook != nil {
		if err := hook(ctx); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[string(key)]
	if !ok || e.Project != project || e.Scope != scope {
		return nil, core.Errorf(core.ErrNotFound, "no entry")
	}
	return &e, nil
}

func (s *fakeStore) PutCacheEntries(ctx context.Context, entries []core.CacheEntry) error {
	select {
	case s.putStarted <- struct{}{}:
	default:
	}
	s.mu.Lock()
	block := s.block
	s.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts++
	for _, e := range entries {
		if e.Sensitive {
			return core.Errorf(core.ErrInvalid, "sensitive")
		}
		s.entries[string(e.Key)] = e
	}
	return nil
}

// DeleteCacheEntry deletes the entry under key, as the store does: with createdAt set, only while it is the entry
// created then.
func (s *fakeStore) DeleteCacheEntry(ctx context.Context, project string, key []byte, createdAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.entries[string(key)]; ok && e.Project == project && (createdAt.IsZero() || e.CreatedAt.Equal(createdAt)) {
		delete(s.entries, string(key))
	}
	s.deleted = append(s.deleted, key)
	return nil
}

// AddCacheHits records the call and, as the store does, adds the hits of the keys it has and skips the rest.
func (s *fakeStore) AddCacheHits(ctx context.Context, hits []core.CacheHitCount) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hits = append(s.hits, hits)
	for _, h := range hits {
		if e, ok := s.entries[string(h.Key)]; ok {
			e.Hits += h.Hits
			s.entries[string(h.Key)] = e
		}
	}
	return nil
}

// PurgeCacheEntries deletes the project's entries f selects, as the store does, and counts them; a dry run only counts.
func (s *fakeStore) PurgeCacheEntries(_ context.Context, project string, f core.CachePurgeFilter, dryRun bool, _ core.Audit) (int64, *core.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for k, e := range s.entries {
		tenant := f.Tenant != "" && (e.Scope == core.CacheScopeOfTenant(f.Tenant) || (e.Scope == core.CacheSharedScope && e.SourceTenant == f.Tenant))
		if e.Project == project && (f.All || (f.Operation != "" && e.Operation == f.Operation) || tenant) {
			n++
			if !dryRun {
				delete(s.entries, k)
			}
		}
	}
	if dryRun {
		return n, nil, nil
	}
	return n, &core.Change{ID: 1, Kind: core.KindCache}, nil
}

// stored returns the entry under key and whether there is one.
func (s *fakeStore) stored(key []byte) (core.CacheEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[string(key)]
	return e, ok
}

func (s *fakeStore) getCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

// logRecorder keeps every record logged.
type logRecorder struct {
	mu      sync.Mutex
	records []slog.Record
}

func (r *logRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (r *logRecorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, rec.Clone())
	return nil
}
func (r *logRecorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *logRecorder) WithGroup(string) slog.Handler      { return r }

// warnings returns the Warn records whose message is msg, each as its attributes.
func (r *logRecorder) warnings(msg string) []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]any
	for _, rec := range r.records {
		if rec.Level == slog.LevelWarn && rec.Message == msg {
			attrs := map[string]any{}
			rec.Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.Any(); return true })
			out = append(out, attrs)
		}
	}
	return out
}

// harness is a cache on a fake store, registry and clock.
type harness struct {
	c     *Cache
	st    *fakeStore
	reg   *fakeRegistry
	clock *fakeClock
	log   *logRecorder
}

func newHarness(t *testing.T, change func(cfg *Config), opts ...Option) *harness {
	t.Helper()
	h := &harness{st: newFakeStore(), reg: &fakeRegistry{}, clock: &fakeClock{now: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)},
		log: &logRecorder{}}
	cfg := Config{Store: h.st, Registry: h.reg, Master: testMaster, Clock: h.clock, Log: slog.New(h.log)}
	if change != nil {
		change(&cfg)
	}
	c, err := New(cfg, opts...)
	if err != nil {
		t.Fatal(err)
	}
	h.c = c
	t.Cleanup(func() {
		h.st.mu.Lock()
		if h.st.block != nil {
			select {
			case <-h.st.block:
			default:
				close(h.st.block)
			}
		}
		h.st.mu.Unlock()
		c.Close(context.Background())
	})
	return h
}

// blockPuts makes every put wait until the returned func runs.
func (h *harness) blockPuts() (release func()) {
	block := make(chan struct{})
	h.st.mu.Lock()
	h.st.block = block
	h.st.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(block) }) }
}

// written waits until nothing is queued or being written.
func (h *harness) written(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.c.mu.Lock()
		idle := len(h.c.queue) == 0 && h.c.writing == 0
		h.c.mu.Unlock()
		if idle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the writer did not write the queue within 5 seconds")
		}
		time.Sleep(time.Millisecond)
	}
}

// queuedCount is the writes queued or being written.
func (h *harness) queuedCount() int {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	return len(h.c.queue) + h.c.writing
}

// cacheQuery is a call of tenant t1 on support.reply, routed fake-a/small-1, with a 1-hour TTL, asking text.
func cacheQuery(text string) core.CacheQuery {
	q := testQuery()
	q.Request.Messages[0].Content[0].Text = text
	q.Resolved.Settings.Cache.TTLSeconds = 3600
	q.Resolved.Model.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}}}
	return q
}

// again is q as a new call: the same request, another call id. The config and the request are copies, so
// a test may replace their fields.
func again(q core.CacheQuery) core.CacheQuery {
	q.CallID = core.NewID()
	rs, req := *q.Resolved, *q.Request
	q.Resolved, q.Request = &rs, &req
	return q
}

// textAnswer is a finished answer with text and usage, including the vendor's raw usage.
func textAnswer(text string) *core.Response {
	return &core.Response{ID: "chatcmpl-vendor", VendorModel: "small-1-2026-10", FinishReason: "stop",
		Content: []core.ContentPart{{Type: core.PartText, Text: text}},
		Usage:   core.Usage{InputTokens: 12, OutputTokens: 5, Raw: json.RawMessage(`{"prompt_tokens":12}`)}}
}

// rowOf is the row of the attempt that answered q.
func rowOf(q core.CacheQuery) core.CallRow {
	return core.CallRow{ID: q.CallID, CallID: q.CallID, Vendor: "fake-a", VendorModel: "small-1", CostUSD: 0.000022, LatencyMS: 120}
}

// fill looks q up, expects a miss or a refresh, and fills it with text.
func (h *harness) fill(t *testing.T, q core.CacheQuery, text string) core.CacheLookup {
	t.Helper()
	l := h.c.Lookup(context.Background(), q)
	if l.Status != core.CacheMiss && l.Status != core.CacheRefresh {
		t.Fatalf("lookup before fill: %+v", l)
	}
	h.c.Fill(q, l, textAnswer(text), rowOf(q))
	return l
}

// wantHit looks q up and expects a hit with text.
func (h *harness) wantHit(t *testing.T, q core.CacheQuery, text string) core.CacheLookup {
	t.Helper()
	l := h.c.Lookup(context.Background(), q)
	if l.Status != core.CacheHit || l.Response == nil || len(l.Response.Content) != 1 || l.Response.Content[0].Text != text {
		t.Fatalf("lookup: %+v, want a hit with %q", l, text)
	}
	return l
}

// wantMiss looks q up and expects a miss with reason.
func (h *harness) wantMiss(t *testing.T, q core.CacheQuery, reason string) core.CacheLookup {
	t.Helper()
	l := h.c.Lookup(context.Background(), q)
	if l.Status != core.CacheMiss || l.Reason != reason || l.Key == "" || l.Response != nil {
		t.Fatalf("lookup: %+v, want a miss %s with a key", l, reason)
	}
	return l
}

func TestMissFillHit(t *testing.T) {
	h := newHarness(t, nil)
	q := cacheQuery("Say hi to Ana")
	l := h.wantMiss(t, q, ReasonNotFound)
	key := h.c.keyer.Key("demo", core.CacheScopeOfTenant("t1"), q.Resolved, q.Request)
	if l.Key != hex.EncodeToString(key) {
		t.Fatalf("key %s, want the base key %x", l.Key, key)
	}
	filledAt := h.clock.Now()
	h.c.Fill(q, l, textAnswer("Hi Ana"), rowOf(q))
	h.written(t)
	h.clock.Add(time.Minute)

	gets := h.st.getCount()
	hit := h.wantHit(t, again(q), "Hi Ana")
	if h.st.getCount() != gets+1 {
		t.Error("the hit did not come from the store")
	}
	if hit.SourceCallID != q.CallID || hit.SavedUSD != 0.000022 || !hit.StoredAt.Equal(filledAt) {
		t.Errorf("hit: source %s saved %v stored %v; want %s, 0.000022, %v", hit.SourceCallID, hit.SavedUSD, hit.StoredAt, q.CallID, filledAt)
	}
	if hit.Response.FinishReason != "stop" || hit.Response.VendorModel != "small-1" || hit.Response.Usage.OutputTokens != 5 {
		t.Errorf("hit response: %+v", *hit.Response)
	}

	// The stored row: its answer opens only with the box of purpose response_cache and associated data project \0 key.
	e, ok := h.st.stored(key)
	if !ok {
		t.Fatal("nothing stored under the key")
	}
	if e.Project != "demo" || e.Scope != "t:t1" || e.Operation != "support.reply" || e.Variant != "default" ||
		!bytes.Equal(e.BaseKey, key) || e.Parts != h.c.keyer.ComponentHashes(q.Resolved, q.Request) || e.SourceCallID != q.CallID ||
		e.Vendor != "fake-a" || e.VendorModel != "small-1" || e.Tokens != 17 || e.LatencyMS != 120 || e.SizeBytes != len(e.Answer) ||
		!e.ExpiresAt.Equal(filledAt.Add(time.Hour)) || e.Sensitive {
		t.Errorf("stored entry: %+v", e)
	}
	if bytes.Contains(e.Answer, []byte("Hi Ana")) {
		t.Error("the stored answer holds its text in the clear")
	}
	box, err := secretbox.New(testMaster, "response_cache")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := box.Open(e.Answer, append([]byte("demo\x00"), key...)); err != nil {
		t.Errorf("the answer does not open with project \\0 key: %v", err)
	}
	for _, aad := range [][]byte{key, append([]byte("other\x00"), key...), []byte("demo\x00")} {
		if _, err := box.Open(e.Answer, aad); err == nil {
			t.Errorf("the answer opens with associated data %q", aad)
		}
	}
}

func TestPendingIsServed(t *testing.T) {
	h := newHarness(t, nil)
	release := h.blockPuts()
	q := cacheQuery("Say hi to Ana")
	h.fill(t, q, "Hi Ana")

	gets := h.st.getCount()
	h.wantHit(t, again(q), "Hi Ana")
	if h.st.getCount() != gets {
		t.Error("a queued answer was read from the store")
	}
	release()
	h.written(t)
	if h.c.queued(h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request)) != nil {
		t.Fatal("a written answer is still in the buffer")
	}
	h.wantHit(t, again(q), "Hi Ana")
	if h.st.getCount() != gets+1 {
		t.Error("after the write the hit did not come from the store")
	}
}

func TestTTLAtReadTime(t *testing.T) {
	h := newHarness(t, nil)
	q := cacheQuery("Say hi to Ana")
	h.fill(t, q, "Hi Ana")
	h.written(t)

	h.clock.Add(31 * time.Minute)
	h.wantHit(t, again(q), "Hi Ana")
	short := again(q)
	short.Resolved.Settings.Cache = &core.CachePolicy{Response: true, TTLSeconds: 1800}
	h.wantMiss(t, short, ReasonTooOld)
	h.clock.Add(28 * time.Minute)
	h.wantHit(t, again(q), "Hi Ana") // 59 minutes with ttl_seconds 3600

	// The project's maximum, lowered after the fill, applies at once.
	q2 := cacheQuery("Say bye to Ana")
	h.fill(t, q2, "Bye Ana")
	h.written(t)
	h.reg.setMaxTTL(600)
	h.clock.Add(601 * time.Second)
	h.wantMiss(t, again(q2), ReasonTooOld)

	// Past its expires_at an entry is too old whatever the TTL now says.
	h.reg.setMaxTTL(0)
	h.clock.Add(time.Hour)
	long := again(q2)
	long.Resolved.Settings.Cache = &core.CachePolicy{Response: true, TTLSeconds: 86400}
	h.wantMiss(t, long, ReasonTooOld)
}

func TestMaxAge(t *testing.T) {
	h := newHarness(t, nil)
	q := cacheQuery("Say hi to Ana")
	h.fill(t, q, "Hi Ana")
	h.written(t)
	h.clock.Add(61 * time.Second)

	old := again(q)
	old.Control = core.ParseCacheControl("max-age=60")
	l := h.wantMiss(t, old, ReasonTooOld)
	h.c.Fill(old, l, textAnswer("Hello Ana"), rowOf(old))
	h.written(t)
	hit := h.wantHit(t, again(old), "Hello Ana")
	if hit.SourceCallID != old.CallID {
		t.Errorf("source %s, want the refilling call %s", hit.SourceCallID, old.CallID)
	}
}

// TestMaxAgeZeroIsTooOld: max-age=0 accepts no entry, even one stored this instant, and its answer replaces the entry.
func TestMaxAgeZeroIsTooOld(t *testing.T) {
	h := newHarness(t, nil)
	q := cacheQuery("Say hi to Ana")
	h.fill(t, q, "Hi Ana")
	h.written(t)
	h.wantHit(t, again(q), "Hi Ana")

	zero := again(q)
	zero.Control = core.ParseCacheControl("max-age=0")
	l := h.wantMiss(t, zero, ReasonTooOld)
	h.c.Fill(zero, l, textAnswer("Hello Ana"), rowOf(zero))
	h.written(t)
	if hit := h.wantHit(t, again(q), "Hello Ana"); hit.SourceCallID != zero.CallID {
		t.Errorf("source %s, want the refilling call %s", hit.SourceCallID, zero.CallID)
	}
}

func TestRouteLeft(t *testing.T) {
	h := newHarness(t, nil)
	q := cacheQuery("Say hi to Ana")
	h.fill(t, q, "Hi Ana")
	h.written(t)

	swapped := again(q)
	swapped.Resolved.Model.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1-v2"}}}}
	h.wantMiss(t, swapped, ReasonNotFound)

	fallback := again(q)
	fallback.Resolved.Model.Route = []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1-b"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "other"}, {Vendor: "fake-a", VendorModel: "small-1"}}},
	}
	h.wantHit(t, fallback, "Hi Ana")
}

func TestRefresh(t *testing.T) {
	h := newHarness(t, nil)
	q := cacheQuery("Say hi to Ana")
	h.fill(t, q, "Hi Ana")
	h.written(t)

	gets := h.st.getCount()
	refresh := again(q)
	refresh.Control.NoCache = true
	l := h.c.Lookup(context.Background(), refresh)
	if l.Status != core.CacheRefresh || l.Reason != ReasonNoCache || l.Key == "" || l.Response != nil {
		t.Fatalf("lookup: %+v, want refresh no_cache with a key", l)
	}
	if h.st.getCount() != gets {
		t.Error("a refresh read the store")
	}
	h.c.Fill(refresh, l, textAnswer("Hello again"), rowOf(refresh))
	h.written(t)
	if hit := h.wantHit(t, again(q), "Hello again"); hit.SourceCallID != refresh.CallID {
		t.Errorf("source %s, want %s", hit.SourceCallID, refresh.CallID)
	}
}

func TestFillStoresOnlyText(t *testing.T) {
	h := newHarness(t, nil)
	q := cacheQuery("Say hi to Ana")
	l := h.c.Lookup(context.Background(), q)
	resp := textAnswer("Hi Ana")
	resp.Content = append([]core.ContentPart{{Type: core.PartThinking, Text: "a private chain", Signature: "sig-vendor-account"}}, resp.Content...)
	resp.Extra = map[string]json.RawMessage{"system_fingerprint": json.RawMessage(`"fp"`)}
	h.c.Fill(q, l, resp, rowOf(q))
	h.written(t)

	hit := h.wantHit(t, again(q), "Hi Ana")
	if p := hit.Response.Content[0]; p.Type != core.PartText || p.Signature != "" || p.Raw != nil {
		t.Errorf("part: %+v", p)
	}
	if hit.Response.Usage.Raw != nil || hit.Response.Usage.InputTokens != 12 || hit.Response.Extra != nil {
		t.Errorf("usage %+v, extra %v", hit.Response.Usage, hit.Response.Extra)
	}
	e, _ := h.st.stored(h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request))
	plain, err := h.c.box.Open(e.Answer, aad(e.Project, e.Key))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"a private chain", "sig-vendor-account", "prompt_tokens", "fp"} {
		if strings.Contains(string(plain), s) {
			t.Errorf("the stored answer holds %q: %s", s, plain)
		}
	}
	// A hit is a copy: changing it changes no later hit.
	hit.Response.Content[0].Text = "changed"
	h.wantHit(t, again(q), "Hi Ana")
}

func TestFillSkips(t *testing.T) {
	h := newHarness(t, nil)
	for _, c := range []struct {
		name   string
		change func(q *core.CacheQuery, r *core.Response) *core.Response
	}{
		{"nil answer", func(*core.CacheQuery, *core.Response) *core.Response { return nil }},
		{"length", func(_ *core.CacheQuery, r *core.Response) *core.Response { r.FinishReason = "length"; return r }},
		{"no-store", func(q *core.CacheQuery, r *core.Response) *core.Response { q.Control.NoStore = true; return r }},
		{"sensitive", func(q *core.CacheQuery, r *core.Response) *core.Response { q.Resolved.Sensitive = true; return r }},
		{"tool call", func(_ *core.CacheQuery, r *core.Response) *core.Response {
			r.FinishReason, r.ToolCalls = "stop", []core.ToolCall{{ID: "c1", Name: "f", Arguments: json.RawMessage(`{}`)}}
			return r
		}},
		{"refusal", func(_ *core.CacheQuery, r *core.Response) *core.Response {
			r.Extra = map[string]json.RawMessage{"refusal": json.RawMessage(`"no"`)}
			return r
		}},
		{"over 1 MiB", func(_ *core.CacheQuery, r *core.Response) *core.Response {
			r.Content[0].Text = strings.Repeat("a", MaxAnswerBytes)
			return r
		}},
	} {
		q := cacheQuery("prompt " + c.name)
		l := core.CacheLookup{Status: core.CacheMiss, Reason: ReasonNotFound,
			Key: hex.EncodeToString(h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request))}
		resp := c.change(&q, textAnswer("Hi"))
		h.c.Fill(q, l, resp, rowOf(q))
		if n := h.queuedCount(); n != 0 {
			t.Errorf("%s: %d writes queued", c.name, n)
		}
	}
	// A hit, a bypass and an off lookup are never filled, nor a miss without a key.
	q := cacheQuery("Say hi to Ana")
	for _, l := range []core.CacheLookup{{Status: core.CacheHit, Key: "00"}, {Status: core.CacheBypass, Key: "00"},
		{Status: core.CacheOff}, {Status: core.CacheMiss}} {
		h.c.Fill(q, l, textAnswer("Hi"), rowOf(q))
	}
	h.written(t)
	if h.st.puts != 0 || len(h.st.entries) != 0 {
		t.Errorf("%d puts, %d entries", h.st.puts, len(h.st.entries))
	}
}

func TestReadBudget(t *testing.T) {
	h := newHarness(t, nil)
	var left time.Duration
	h.st.getHook = func(ctx context.Context) error {
		d, ok := ctx.Deadline()
		if !ok {
			return errors.New("no deadline")
		}
		left = time.Until(d)
		return nil
	}
	h.wantMiss(t, cacheQuery("Say hi to Ana"), ReasonNotFound)
	if left <= 0 || left > 100*time.Millisecond {
		t.Errorf("the read's deadline was %v away, want at most 100ms", left)
	}

	h.st.getHook = func(context.Context) error { return errors.New("connection refused") }
	h.wantMiss(t, cacheQuery("Say hi to Ana"), ReasonStoreError)

	// A read that hangs ends at the budget: still a miss, well before the call's own deadline.
	h.st.getHook = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	start := time.Now()
	h.wantMiss(t, cacheQuery("Say hi to Ana"), ReasonStoreError)
	if d := time.Since(start); d > time.Second {
		t.Errorf("the slow read took %v", d)
	}
	if n := h.c.storeErrors.Load(); n != 2 {
		t.Errorf("store errors %d, want 2", n)
	}
}

// TestCallerGoneIsNoStoreError: a read that fails because the caller hung up is a miss but no store error.
func TestCallerGoneIsNoStoreError(t *testing.T) {
	h := newHarness(t, nil)
	h.st.getHook = func(ctx context.Context) error { return ctx.Err() }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if l := h.c.Lookup(ctx, cacheQuery("Say hi to Ana")); l.Status != core.CacheMiss || l.Reason != ReasonStoreError {
		t.Fatalf("lookup of a gone caller: %+v", l)
	}
	if n := h.c.storeErrors.Load(); n != 0 {
		t.Errorf("store errors %d, want 0", n)
	}
}

// TestBadPartsDeleted: an entry the store cannot decode (ErrInvalid) is a bad entry: a miss, counted, and deleted.
func TestBadPartsDeleted(t *testing.T) {
	h := newHarness(t, nil)
	q := cacheQuery("bad parts")
	key := h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request)
	h.st.mu.Lock()
	h.st.entries[string(key)] = core.CacheEntry{Key: key, Project: "demo", Scope: "t:t1"}
	h.st.mu.Unlock()
	h.st.getHook = func(context.Context) error {
		return core.Errorf(core.ErrInvalid, "component hashes must be 40 bytes, got 1")
	}
	h.wantMiss(t, q, ReasonNotFound)
	h.written(t)
	if _, ok := h.st.stored(key); ok {
		t.Error("the entry that does not decode was not deleted")
	}
	if b, s := h.c.badEntries.Load(), h.c.storeErrors.Load(); b != 1 || s != 0 {
		t.Errorf("bad entries %d, store errors %d, want 1 and 0", b, s)
	}
}

func TestBadEntryDeleted(t *testing.T) {
	h := newHarness(t, nil)
	for i, answer := range []func(key []byte) []byte{
		func([]byte) []byte { return []byte("not sealed") },
		func(key []byte) []byte {
			sealed, err := h.c.box.Seal([]byte("not json"), aad("demo", key))
			if err != nil {
				t.Fatal(err)
			}
			return sealed
		},
	} {
		q := cacheQuery("bad entry " + string(rune('a'+i)))
		key := h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request)
		h.st.mu.Lock()
		h.st.entries[string(key)] = core.CacheEntry{Key: key, BaseKey: key, Project: "demo", Scope: "t:t1", Answer: answer(key),
			SourceCallID: core.NewID(), Vendor: "fake-a", VendorModel: "small-1", CreatedAt: h.clock.Now(), ExpiresAt: h.clock.Now().Add(time.Hour)}
		h.st.mu.Unlock()
		h.wantMiss(t, q, ReasonNotFound)
		h.written(t)
		if _, ok := h.st.stored(key); ok {
			t.Errorf("entry %d was not deleted", i)
		}
	}
	if n := h.c.badEntries.Load(); n != 2 {
		t.Errorf("bad entries %d, want 2", n)
	}
}

func TestQueueFull(t *testing.T) {
	h := newHarness(t, func(cfg *Config) { cfg.QueueSize = 1 })
	release := h.blockPuts()
	defer release()
	h.fill(t, cacheQuery("first"), "one")
	<-h.st.putStarted // the writer holds the first answer
	second := cacheQuery("second")
	h.fill(t, second, "two")
	if h.c.queued(h.c.keyer.Key("demo", "t:t1", second.Resolved, second.Request)) != nil {
		t.Fatal("the dropped answer is in the buffer")
	}
	if n := h.c.queueFull.Load(); n != 1 {
		t.Fatalf("queue full %d, want 1", n)
	}

	job := h.c.HitsJob()
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if w := h.log.warnings("response cache"); len(w) != 0 {
		t.Fatalf("a warning before a minute passed: %v", w)
	}
	h.clock.Add(61 * time.Second)
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	w := h.log.warnings("response cache")
	if len(w) != 1 || w[0]["queue_full"] != int64(1) || w[0]["store_errors"] != int64(0) || w[0]["bad_entries"] != int64(0) {
		t.Fatalf("warnings %v, want one with queue_full 1", w)
	}
	h.fill(t, cacheQuery("third"), "three") // dropped too
	h.clock.Add(30 * time.Second)
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if w := h.log.warnings("response cache"); len(w) != 1 {
		t.Fatalf("%d warnings within the minute, want 1", len(w))
	}
}

func TestHitsJob(t *testing.T) {
	h := newHarness(t, nil)
	job := h.c.HitsJob()
	if job.Name != "cache.hits" || job.Every != 10*time.Second || !job.PerProcess || job.Run == nil {
		t.Fatalf("job: %+v", job)
	}
	q := cacheQuery("Say hi to Ana")
	h.fill(t, q, "Hi Ana")
	h.written(t)
	h.wantHit(t, again(q), "Hi Ana")
	h.clock.Add(time.Second)
	h.wantHit(t, again(q), "Hi Ana")
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	key := h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request)
	if len(h.st.hits) != 1 || len(h.st.hits[0]) != 1 || !bytes.Equal(h.st.hits[0][0].Key, key) || h.st.hits[0][0].Hits != 2 ||
		!h.st.hits[0][0].LastHitAt.Equal(h.clock.Now()) {
		t.Fatalf("AddCacheHits calls: %+v", h.st.hits)
	}
	// A round with no hits writes nothing.
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(h.st.hits) != 1 {
		t.Errorf("%d AddCacheHits calls, want 1", len(h.st.hits))
	}
}

// TestHitsOfAQueuedAnswer: a hit served from the write-behind buffer waits for its entry's write, so a round that
// runs first does not lose it (the store skips a key it does not have).
func TestHitsOfAQueuedAnswer(t *testing.T) {
	h := newHarness(t, nil)
	release := h.blockPuts()
	q := cacheQuery("Say hi to Ana")
	h.fill(t, q, "Hi Ana")
	h.wantHit(t, again(q), "Hi Ana") // from the buffer
	job := h.c.HitsJob()
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	release()
	h.written(t)
	h.wantHit(t, again(q), "Hi Ana") // from the store
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	key := h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request)
	if e, ok := h.st.stored(key); !ok || e.Hits != 2 {
		t.Fatalf("stored hits %d (stored %v), want 2", e.Hits, ok)
	}
}

func TestClose(t *testing.T) {
	h := newHarness(t, nil)
	release := h.blockPuts()
	q := cacheQuery("Say hi to Ana")
	h.fill(t, q, "Hi Ana")
	h.wantHit(t, again(q), "Hi Ana") // from the buffer: one hit to write at close
	done := make(chan struct{})
	go func() {
		h.c.Close(context.Background())
		close(done)
	}()
	release()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
	key := h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request)
	if _, ok := h.st.stored(key); !ok {
		t.Error("Close did not write the queued answer")
	}
	if len(h.st.hits) != 1 || h.st.hits[0][0].Hits != 1 {
		t.Errorf("hit counts at close: %+v", h.st.hits)
	}
	late := cacheQuery("after close")
	h.c.Fill(late, core.CacheLookup{Status: core.CacheMiss, Key: hex.EncodeToString(key[:16])}, textAnswer("late"), rowOf(late))
	if n := h.queuedCount(); n != 0 {
		t.Errorf("a fill after Close queued %d writes", n)
	}
}

func TestCloseWindowEnds(t *testing.T) {
	h := newHarness(t, nil)
	h.blockPuts()
	h.fill(t, cacheQuery("Say hi to Ana"), "Hi Ana")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	h.c.Close(ctx)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Close took %v past its window", d)
	}
	if len(h.st.entries) != 0 {
		t.Error("an answer was written after the window ended")
	}
}

// recWaiter records the seam's calls; join answers what wait returns.
type recWaiter struct {
	mu     sync.Mutex
	joined []string
	done   []doneCall
	wait   func(ctx context.Context) (*Entry, bool)
}

type doneCall struct {
	key, callID string
	e           *Entry
}

func (w *recWaiter) Join(key, callID string) func(ctx context.Context) (*Entry, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.joined = append(w.joined, key)
	return w.wait
}

func (w *recWaiter) Done(key, callID string, e *Entry) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.done = append(w.done, doneCall{key, callID, e})
}

// recSlots answers Pick with fixed values.
type recSlots struct {
	serve   *core.CacheEntry
	fill    []byte
	handled bool
	picks   int
}

func (s *recSlots) Pick(_ context.Context, _, _ string, _ []byte, buckets int, _ func(*core.CacheEntry) bool) (*core.CacheEntry, []byte, bool, error) {
	s.picks++
	return s.serve, s.fill, s.handled, nil
}

func TestNoOpSeams(t *testing.T) {
	h := newHarness(t, nil)
	if _, ok := h.c.waiter.(noWaiter); !ok {
		t.Errorf("waiter %T, want the no-op", h.c.waiter)
	}
	if _, ok := h.c.slots.(noSlots); !ok {
		t.Errorf("slot picker %T, want the no-op", h.c.slots)
	}
	// With buckets 3 and no picker, the base key is the only slot: read, filled and hit.
	q := cacheQuery("Say hi to Ana")
	q.Resolved.Settings.Cache.Buckets = 3
	q.Request.Temperature = ptr(0.7)
	base := h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request)
	if l := h.fill(t, q, "Hi Ana"); l.Key != hex.EncodeToString(base) {
		t.Fatalf("key %s, want the base key", l.Key)
	}
	h.written(t)
	h.wantHit(t, again(q), "Hi Ana")
}

func TestSeams(t *testing.T) {
	w := &recWaiter{}
	slots := &recSlots{}
	h := newHarness(t, nil, func(c *Cache) { c.waiter = w }, func(c *Cache) { c.slots = slots })
	q := cacheQuery("Say hi to Ana")
	key := hex.EncodeToString(h.c.keyer.Key("demo", "t:t1", q.Resolved, q.Request))

	// A miss joins under its key, and Fill hands the leader's entry to Done; nothing stored hands nil.
	l := h.fill(t, q, "Hi Ana")
	if len(w.joined) != 1 || w.joined[0] != key || len(w.done) != 1 || w.done[0].key != key || w.done[0].callID != q.CallID ||
		w.done[0].e == nil || w.done[0].e.Response.Content[0].Text != "Hi Ana" || w.done[0].e.SourceCallID != q.CallID {
		t.Fatalf("joined %v, done %+v", w.joined, w.done)
	}
	h.c.Fill(q, l, nil, core.CallRow{})
	if len(w.done) != 2 || w.done[1].e != nil {
		t.Fatalf("done after a failed call: %+v", w.done[1:])
	}
	h.written(t)

	// A waiter served by its leader is a hit; one that gave up is a miss wait_timeout. A stream never waits.
	other := cacheQuery("Say bye to Ana")
	w.wait = func(context.Context) (*Entry, bool) { return w.done[0].e, false }
	h.wantHit(t, other, "Hi Ana")
	w.wait = func(context.Context) (*Entry, bool) { return nil, true }
	h.wantMiss(t, other, ReasonWaitTimeout)
	w.wait = func(context.Context) (*Entry, bool) { return nil, false }
	h.wantMiss(t, other, ReasonNotFound)
	// A leader's entry of another project or scope never answers, though the key pins both.
	for _, change := range []func(e *Entry){func(e *Entry) { e.Project = "other" }, func(e *Entry) { e.Scope = "t:t2" }} {
		e := *w.done[0].e
		change(&e)
		w.wait = func(context.Context) (*Entry, bool) { return &e, false }
		h.wantMiss(t, other, ReasonNotFound)
	}
	stream := again(other)
	stream.Request.Stream = true
	joins := len(w.joined)
	h.wantMiss(t, stream, ReasonNotFound)
	if len(w.joined) != joins {
		t.Error("a streamed call joined")
	}
	w.wait = nil

	// With buckets, the picker's free slot is the key to fill, and an entry it serves is a hit.
	b := cacheQuery("bucketed")
	b.Resolved.Settings.Cache.Buckets = 3
	slot := bytes.Repeat([]byte{5}, 32)
	slots.handled, slots.fill = true, slot
	if l := h.wantMiss(t, b, ReasonNotFound); l.Key != hex.EncodeToString(slot) {
		t.Fatalf("key %s, want the free slot", l.Key)
	}
	h.c.Fill(b, core.CacheLookup{Status: core.CacheMiss, Key: hex.EncodeToString(slot)}, textAnswer("slot answer"), rowOf(b))
	h.written(t)
	stored, ok := h.st.stored(slot)
	if !ok || !bytes.Equal(stored.BaseKey, h.c.keyer.Key("demo", "t:t1", b.Resolved, b.Request)) {
		t.Fatalf("the slot entry: %v %+v", ok, stored)
	}
	slots.serve, slots.fill = &stored, nil
	h.wantHit(t, again(b), "slot answer")
	if slots.picks != 2 {
		t.Errorf("%d picks, want 2", slots.picks)
	}

	// A served slot that does not open is deleted and filled again under its own key, never under slot 0.
	broken := stored
	broken.Answer = []byte("not sealed")
	slots.serve = &broken
	if l := h.wantMiss(t, again(b), ReasonNotFound); l.Key != hex.EncodeToString(slot) {
		t.Fatalf("key %s, want the broken slot %x", l.Key, slot)
	}
	h.written(t)
	if _, ok := h.st.stored(slot); ok {
		t.Error("the slot that does not open was not deleted")
	}
}
