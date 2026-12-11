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
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// BoxPurpose is the purpose of the box that seals stored answers.
const BoxPurpose = "response_cache"

const (
	defaultQueueSize   = 1000
	defaultReadTimeout = 100 * time.Millisecond
	writeBatch         = 100             // the most queued writes one store call takes
	writeTimeout       = 5 * time.Second // one store write, and one write of the hit counts
	hitsEvery          = 10 * time.Second
	warnEvery          = time.Minute
)

// Config is what New needs.
type Config struct {
	Store    core.ResponseCacheStore
	Registry interface {
		Snapshot(project string) (*core.Snapshot, error)
	}
	Master      []byte // the master key: the cache secret and the box are derived from it
	Clock       core.Clock
	Log         *slog.Logger
	QueueSize   int           // 0 means 1000
	ReadTimeout time.Duration // 0 means 100 ms
}

// Entry is an opened stored answer.
type Entry struct {
	Key                 []byte
	Project, Scope      string
	Response            *core.Response // text parts, finish reason, usage, vendor model
	StoredAt, ExpiresAt time.Time
	SourceCallID        string
	SavedUSD            float64
	Vendor, VendorModel string
}

// Option changes how New builds the cache. Single flight (task 03) and buckets (task 05) each add one.
type Option func(*Cache)

// Waiter coalesces identical misses in one process (task 03). The no-op lets every miss lead.
type Waiter interface {
	// Join registers a miss for key by call. It returns nil when call leads (it must reach Done through
	// Fill), else a wait func that blocks until the leader's Done, ctx's end or the waiter's limit, and
	// answers the leader's entry (nil when it stored none) and whether it gave up.
	Join(key, callID string) (wait func(ctx context.Context) (e *Entry, timedOut bool))
	// Done wakes key's waiters with e (nil: nothing stored), when callID leads key; otherwise it does nothing.
	Done(key, callID string, e *Entry)
}

// SlotPicker chooses among an operation's buckets (task 05). The no-op answers handled false.
type SlotPicker interface {
	// Pick runs on a lookup whose policy sets buckets (2 to 20). It answers the entry to serve, or the key
	// of a free slot to fill (serve nil), or handled false to treat the base key as the only slot.
	// fresh reports whether an entry may still answer (TTL, max-age, route).
	Pick(ctx context.Context, project, scope string, base []byte, buckets int, fresh func(*core.CacheEntry) bool) (serve *core.CacheEntry, fill []byte, handled bool, err error)
}

// noWaiter lets every miss lead.
type noWaiter struct{}

func (noWaiter) Join(string, string) func(context.Context) (*Entry, bool) { return nil }
func (noWaiter) Done(string, string, *Entry)                              {}

// noSlots treats the base key as the only slot.
type noSlots struct{}

func (noSlots) Pick(context.Context, string, string, []byte, int, func(*core.CacheEntry) bool) (*core.CacheEntry, []byte, bool, error) {
	return nil, nil, false, nil
}

// write is one queued store write: an entry to put, or, with put nil, an entry to delete. A delete with createdAt
// set deletes the entry only while it is the row created then (see core.ResponseCacheStore.DeleteCacheEntry).
type write struct {
	put       *core.CacheEntry
	project   string
	key       []byte
	createdAt time.Time
}

// Cache is the response cache: a core.ResponseCache.
type Cache struct {
	cfg    Config
	keyer  *Keyer
	box    *secretbox.Box
	waiter Waiter
	slots  SlotPicker

	// writeMu is held by the writer from taking a batch until it has written it, and by a purge from its delete
	// until it has dropped what it selects from the buffer: an answer filled before a purge is never written after it.
	writeMu sync.Mutex

	// The write queue and the write-behind buffer: an answer is served from pending until it is written.
	mu      sync.Mutex
	queue   []write
	writing int                         // writes the writer has taken and not finished
	pending map[string]*core.CacheEntry // by key
	closed  bool

	wake         chan struct{} // a write was queued
	stop         chan struct{} // Close: write what is queued, then end
	done         chan struct{} // the writer ended
	writeCtx     context.Context
	cancelWrites context.CancelFunc

	hitMu sync.Mutex
	hits  map[string]*core.CacheHitCount // by key, since the last round of the hits job

	warnMu   sync.Mutex
	lastWarn time.Time

	storeErrors, queueFull, badEntries atomic.Int64
}

var _ core.ResponseCache = (*Cache)(nil)

// New builds the cache and starts its writer. With no options, the waiter and the slot picker are no-ops.
func New(cfg Config, opts ...Option) (*Cache, error) {
	switch {
	case cfg.Store == nil:
		return nil, errors.New("respcache: no store")
	case cfg.Registry == nil:
		return nil, errors.New("respcache: no registry")
	case cfg.Clock == nil:
		return nil, errors.New("respcache: no clock")
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = defaultQueueSize
	}
	if cfg.ReadTimeout <= 0 {
		cfg.ReadTimeout = defaultReadTimeout
	}
	keyer, err := NewKeyer(cfg.Master)
	if err != nil {
		return nil, err
	}
	box, err := secretbox.New(cfg.Master, BoxPurpose)
	if err != nil {
		return nil, err
	}
	c := &Cache{cfg: cfg, keyer: keyer, box: box, waiter: noWaiter{}, slots: noSlots{},
		pending: map[string]*core.CacheEntry{}, wake: make(chan struct{}, 1), stop: make(chan struct{}),
		done: make(chan struct{}), hits: map[string]*core.CacheHitCount{}, lastWarn: cfg.Clock.Now()}
	c.writeCtx, c.cancelWrites = context.WithCancel(context.Background())
	for _, o := range opts {
		o(c)
	}
	go c.writer()
	return c, nil
}

// Lookup decides, builds the key, reads (within ReadTimeout) and checks the entry. It never fails a call: a
// store error or a slow read is a miss with reason store_error.
func (c *Cache) Lookup(ctx context.Context, q core.CacheQuery) core.CacheLookup {
	status, reason, ok := Decide(q)
	if !ok {
		return core.CacheLookup{Status: status, Reason: reason}
	}
	pol := q.Resolved.Settings.Cache
	scope := Scope(pol, q.Tenant)
	base := c.keyer.Key(q.Project, scope, q.Resolved, q.Request)
	if status == core.CacheRefresh {
		return core.CacheLookup{Status: core.CacheRefresh, Reason: ReasonNoCache, Key: hex.EncodeToString(base)}
	}
	limits := c.limits(q.Project)
	fresh := func(e *core.CacheEntry) bool { return c.stale(q, limits, e) == "" }

	fill, reason := base, ReasonNotFound
	var found *core.CacheEntry
	rctx, cancel := context.WithTimeout(ctx, c.cfg.ReadTimeout)
	handled := false
	if pol.Buckets >= 2 {
		serve, slot, h, err := c.slots.Pick(rctx, q.Project, scope, base, pol.Buckets, fresh)
		switch {
		case err != nil:
			if ctx.Err() == nil { // a caller who hung up is no store error
				c.storeErrors.Add(1)
			}
			handled, reason = true, ReasonStoreError
		case h:
			handled, found = true, serve
			if serve == nil && slot != nil {
				fill = slot
			}
		}
	}
	if !handled {
		if found = c.queued(base); found == nil || found.Project != q.Project || found.Scope != scope {
			var err error
			found, err = c.cfg.Store.GetCacheEntry(rctx, q.Project, scope, base)
			if err != nil {
				found = nil
				switch {
				case errors.Is(err, core.ErrNotFound):
				case errors.Is(err, core.ErrInvalid): // a row that does not decode: a bad entry, deleted
					c.badEntries.Add(1)
					c.enqueue(write{project: q.Project, key: base})
				default:
					if ctx.Err() == nil { // a caller who hung up is no store error
						c.storeErrors.Add(1)
					}
					reason = ReasonStoreError
				}
			}
		}
	}
	cancel()

	if found != nil {
		fill = found.Key // the slot that does not answer is the one to fill again, not slot 0
		if e, err := c.open(found); err != nil {
			c.badEntries.Add(1)
			c.enqueue(write{project: found.Project, key: found.Key})
		} else if why := c.stale(q, limits, found); why != "" {
			reason = why
		} else {
			c.countHit(e.Key)
			return e.hit()
		}
	}

	if !q.Request.Stream {
		if wait := c.waiter.Join(hex.EncodeToString(fill), q.CallID); wait != nil {
			e, timedOut := wait(ctx)
			switch {
			case e != nil && e.Project == q.Project && e.Scope == scope: // the key pins both; this is a guard
				c.countHit(e.Key)
				return e.hit()
			case timedOut:
				reason = ReasonWaitTimeout
			}
		}
	}
	return core.CacheLookup{Status: core.CacheMiss, Reason: reason, Key: hex.EncodeToString(fill)}
}

// Fill queues resp under the lookup's key when the rules allow, and wakes the key's waiters with it (with nil
// when it stores nothing). It never blocks: a full queue drops the answer.
func (c *Cache) Fill(q core.CacheQuery, l core.CacheLookup, resp *core.Response, row core.CallRow) {
	if (l.Status != core.CacheMiss && l.Status != core.CacheRefresh) || l.Key == "" {
		return
	}
	e, opened := c.build(q, l.Key, resp, row)
	if e == nil || !c.enqueue(write{put: e}) {
		c.waiter.Done(l.Key, q.CallID, nil)
		return
	}
	c.waiter.Done(l.Key, q.CallID, opened)
}

// build seals resp as the entry under hexKey, and opens it as waiters get it; nil when it may not be stored.
func (c *Cache) build(q core.CacheQuery, hexKey string, resp *core.Response, row core.CallRow) (*core.CacheEntry, *Entry) {
	key, err := hex.DecodeString(hexKey)
	if err != nil || len(key) == 0 || row.CallID == "" {
		return nil, nil
	}
	a, plain, why := storedForm(q, resp)
	if why != "" {
		return nil, nil
	}
	sealed, err := c.box.Seal(plain, aad(q.Project, key))
	if err != nil {
		return nil, nil
	}
	rs, pol := q.Resolved, q.Resolved.Settings.Cache
	scope := Scope(pol, q.Tenant)
	now := c.cfg.Clock.Now()
	u := resp.Usage
	e := &core.CacheEntry{
		Key: key, BaseKey: c.keyer.Key(q.Project, scope, rs, q.Request), Project: q.Project, Scope: scope,
		Operation: rs.Operation, Variant: rs.Variant, Parts: c.keyer.ComponentHashes(rs, q.Request),
		Answer: sealed, SizeBytes: len(sealed), SourceCallID: row.CallID, SourceTenant: q.Tenant, Vendor: row.Vendor, VendorModel: row.VendorModel,
		CostUSD: row.CostUSD, LatencyMS: row.LatencyMS,
		Tokens:    u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens + u.ReasoningTokens + u.OutputTokens,
		CreatedAt: now, ExpiresAt: now.Add(min(pol.TTL(), c.limits(q.Project).MaxTTL)),
		Sensitive: rs.Sensitive,
	}
	return e, entryOf(e, a)
}

// open opens and decodes a stored answer.
func (c *Cache) open(e *core.CacheEntry) (*Entry, error) {
	plain, err := c.box.Open(e.Answer, aad(e.Project, e.Key))
	if err != nil {
		return nil, err
	}
	var a storedAnswer
	if err := json.Unmarshal(plain, &a); err != nil {
		return nil, err
	}
	if a.FinishReason == "" || len(a.Content) == 0 {
		return nil, errors.New("respcache: the stored answer is empty")
	}
	return entryOf(e, &a), nil
}

// entryOf is the opened form of e, whose answer is a.
func entryOf(e *core.CacheEntry, a *storedAnswer) *Entry {
	return &Entry{Key: e.Key, Project: e.Project, Scope: e.Scope,
		Response: &core.Response{VendorModel: e.VendorModel, Content: a.Content, FinishReason: a.FinishReason, Usage: a.Usage},
		StoredAt: e.CreatedAt, ExpiresAt: e.ExpiresAt, SourceCallID: e.SourceCallID, SavedUSD: e.CostUSD,
		Vendor: e.Vendor, VendorModel: e.VendorModel}
}

// hit is the lookup that serves e, with a copy of its answer: every hit shares the entry.
func (e *Entry) hit() core.CacheLookup {
	resp := *e.Response
	resp.Content = slices.Clone(resp.Content)
	resp.Usage.Facts = maps.Clone(resp.Usage.Facts)
	return core.CacheLookup{Status: core.CacheHit, Response: &resp, StoredAt: e.StoredAt, SourceCallID: e.SourceCallID, SavedUSD: e.SavedUSD}
}

// aad is the associated data of a sealed answer: its project and key, so an answer copied to another key does not open.
func aad(project string, key []byte) []byte {
	return append([]byte(project+"\x00"), key...)
}

// stale says why e may not answer q now: too_old past the TTL in force (clamped to the project's maximum),
// past its expires_at or past the caller's max-age; not_found when the vendor model that wrote it left the
// effective route; "" when it may answer.
func (c *Cache) stale(q core.CacheQuery, limits core.CacheLimits, e *core.CacheEntry) string {
	now := c.cfg.Clock.Now()
	age := now.Sub(e.CreatedAt)
	switch {
	case age >= min(q.Resolved.Settings.Cache.TTL(), limits.MaxTTL), !now.Before(e.ExpiresAt):
		return ReasonTooOld
	case q.Control.HasMaxAge && age >= q.Control.MaxAge:
		return ReasonTooOld
	case !inRoute(q.Resolved.Model.Route, e.Vendor, e.VendorModel):
		return ReasonNotFound
	}
	return ""
}

// inRoute reports whether some tier of route holds vendor with vendorModel.
func inRoute(route []core.Tier, vendor, vendorModel string) bool {
	for _, t := range route {
		for _, rv := range t.Vendors {
			if rv.Vendor == vendor && rv.VendorModel == vendorModel {
				return true
			}
		}
	}
	return false
}

// limits is the project's cache limits, the defaults when its snapshot cannot be read.
func (c *Cache) limits(project string) core.CacheLimits {
	snap, err := c.cfg.Registry.Snapshot(project)
	if err != nil || snap == nil {
		return (*core.SettingsSpec)(nil).CacheLimits()
	}
	return snap.Settings.CacheLimits()
}

// queued returns the sealed entry waiting in the write-behind buffer under key, or nil.
func (c *Cache) queued(key []byte) *core.CacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending[string(key)]
}

// enqueue adds w to the write queue without blocking. It reports false when the cache is closed or the
// queue is full: QueueSize writes are queued or being written. A full queue counts a dropped answer.
func (c *Cache) enqueue(w write) bool {
	c.mu.Lock()
	switch {
	case c.closed:
		c.mu.Unlock()
		return false
	case len(c.queue)+c.writing >= c.cfg.QueueSize:
		c.mu.Unlock()
		if w.put != nil {
			c.queueFull.Add(1)
		}
		return false
	}
	c.queue = append(c.queue, w)
	if w.put != nil {
		c.pending[string(w.put.Key)] = w.put
	}
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return true
}

// writer writes the queue until Close: each batch, then waits for more.
func (c *Cache) writer() {
	defer close(c.done)
	stopping := false
	for {
		if !stopping {
			select {
			case <-c.wake:
			case <-c.stop:
				stopping = true
			}
		}
		for c.writeNext() {
		}
		if stopping {
			return
		}
	}
}

// writeNext takes one batch and writes it, holding writeMu throughout; false when nothing was queued.
func (c *Cache) writeNext() bool {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	batch := c.take()
	if len(batch) == 0 {
		return false
	}
	c.write(batch)
	return true
}

// purge runs del, the store's delete of the entries f selects in project, between two of the writer's batches,
// then drops the answers f selects from the write queue and the buffer, whether or not del failed: an answer filled
// before the purge is neither served from memory after it nor written after its delete. Another process's buffer is
// out of reach; its writes go through the store, which leaves out an answer filled before a purge that selects it.
func (c *Cache) purge(project string, f core.CachePurgeFilter, del func() error) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	err := del()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queue = slices.DeleteFunc(c.queue, func(w write) bool { return w.put != nil && purged(project, f, w.put) })
	maps.DeleteFunc(c.pending, func(_ string, e *core.CacheEntry) bool { return purged(project, f, e) })
	return err
}

// purged reports whether f selects e in project, as the store's purge does: the operation's entries, the tenant's
// own entries and the project-scope entries its calls wrote, or all.
func purged(project string, f core.CachePurgeFilter, e *core.CacheEntry) bool {
	switch {
	case e.Project != project:
		return false
	case f.Operation != "":
		return e.Operation == f.Operation
	case f.Tenant != "":
		return e.Scope == core.CacheScopeOfTenant(f.Tenant) || (e.Scope == core.CacheSharedScope && e.SourceTenant == f.Tenant)
	}
	return f.All
}

// take removes up to writeBatch writes from the queue. Once Close's window has ended it drops the rest.
func (c *Cache) take() []write {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.writeCtx.Err() != nil {
		c.queue = nil
		clear(c.pending)
		return nil
	}
	n := min(len(c.queue), writeBatch)
	batch := slices.Clone(c.queue[:n])
	c.queue = slices.Delete(c.queue, 0, n)
	c.writing += n
	return batch
}

// write sends one batch to the store, deletes first, and then takes its answers out of the buffer.
func (c *Cache) write(batch []write) {
	ctx, cancel := context.WithTimeout(c.writeCtx, writeTimeout)
	defer cancel()
	var puts []core.CacheEntry
	for _, w := range batch {
		if w.put != nil {
			puts = append(puts, *w.put)
		} else if err := c.cfg.Store.DeleteCacheEntry(ctx, w.project, w.key, w.createdAt); err != nil {
			c.storeErrors.Add(1)
		}
	}
	if len(puts) > 0 {
		if err := c.cfg.Store.PutCacheEntries(ctx, puts); err != nil {
			c.storeErrors.Add(1)
		}
	}
	c.mu.Lock()
	for _, w := range batch {
		if w.put != nil && c.pending[string(w.put.Key)] == w.put {
			delete(c.pending, string(w.put.Key))
		}
	}
	c.writing -= len(batch)
	c.mu.Unlock()
}

// countHit adds one hit to key's count of this round.
func (c *Cache) countHit(key []byte) {
	now := c.cfg.Clock.Now()
	c.hitMu.Lock()
	defer c.hitMu.Unlock()
	h := c.hits[string(key)]
	if h == nil {
		h = &core.CacheHitCount{Key: key}
		c.hits[string(key)] = h
	}
	h.Hits++
	h.LastHitAt = now
}

// HitsJob is the PerProcess job "cache.hits": every 10 seconds it writes the hit counts summed since
// its last round, and logs the warning of the minute when one is due.
func (c *Cache) HitsJob() api.Job {
	return api.Job{Name: "cache.hits", Every: hitsEvery, PerProcess: true,
		Run: func(ctx context.Context, _ *api.API) error {
			c.writeHits(ctx)
			c.warn()
			return nil
		}}
}

// writeHits swaps the hit counts for an empty map and writes them; on an error they are dropped. The counts of
// an answer still in the write-behind buffer go back to the next round: the store skips a key it does not have.
func (c *Cache) writeHits(ctx context.Context) {
	c.hitMu.Lock()
	hits := c.hits
	c.hits = map[string]*core.CacheHitCount{}
	c.hitMu.Unlock()
	var later []*core.CacheHitCount
	c.mu.Lock()
	for k, h := range hits {
		if c.pending[k] != nil {
			later = append(later, h)
			delete(hits, k)
		}
	}
	c.mu.Unlock()
	if len(later) > 0 {
		c.hitMu.Lock()
		for _, h := range later {
			if cur := c.hits[string(h.Key)]; cur != nil {
				cur.Hits += h.Hits
				if h.LastHitAt.After(cur.LastHitAt) {
					cur.LastHitAt = h.LastHitAt
				}
			} else {
				c.hits[string(h.Key)] = h
			}
		}
		c.hitMu.Unlock()
	}
	if len(hits) == 0 {
		return
	}
	list := make([]core.CacheHitCount, 0, len(hits))
	for _, h := range hits {
		list = append(list, *h)
	}
	// One order everywhere, so two processes that add hits to the same entries never wait on each other.
	slices.SortFunc(list, func(a, b core.CacheHitCount) int { return bytes.Compare(a.Key, b.Key) })
	wctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	if err := c.cfg.Store.AddCacheHits(wctx, list); err != nil {
		c.cfg.Log.Warn("response cache: hit counts were not written", "entries", len(list), "error", err)
	}
}

// warn logs the counts of store errors, dropped answers and bad entries, at most once a minute, when one is
// above 0, and starts them again. It holds no text, no key and no tenant.
func (c *Cache) warn() {
	now := c.cfg.Clock.Now()
	c.warnMu.Lock()
	if now.Sub(c.lastWarn) < warnEvery {
		c.warnMu.Unlock()
		return
	}
	storeErrors, queueFull, badEntries := c.storeErrors.Load(), c.queueFull.Load(), c.badEntries.Load()
	if storeErrors == 0 && queueFull == 0 && badEntries == 0 {
		c.warnMu.Unlock()
		return
	}
	c.storeErrors.Add(-storeErrors)
	c.queueFull.Add(-queueFull)
	c.badEntries.Add(-badEntries)
	c.lastWarn = now
	c.warnMu.Unlock()
	c.cfg.Log.Warn("response cache", "store_errors", storeErrors, "queue_full", queueFull, "bad_entries", badEntries)
}

// Close stops taking fills, writes what is queued until ctx ends, then writes the last hit counts.
func (c *Cache) Close(ctx context.Context) {
	c.mu.Lock()
	first := !c.closed
	c.closed = true
	c.mu.Unlock()
	if first {
		close(c.stop)
	}
	select {
	case <-c.done:
	case <-ctx.Done():
		c.cancelWrites() // what is left is dropped
		<-c.done
	}
	c.cancelWrites()
	c.writeHits(ctx)
}
