// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// keyCheckTimeout is the longest one batch of key lookups may take. A batch that has not answered by then has
// failed.
const keyCheckTimeout = time.Second

// keyCheckPause is how long the key check serves the keys memory holds with no lookup after a batch failed: one
// registry poll (wire.go polls every 2 seconds).
const keyCheckPause = 2 * time.Second

// keyBatchMax is the most different keys one batch looks up. A key past it waits for the batch after.
const keyBatchMax = 1000

// keyLookups runs the key check's lookups in the database in batches: one query (Store.FindKeys) looks up every
// key that the requests waiting for the batch send, and one batch runs at a time. So the database sees one key
// check query at a time from a process, however many requests and different keys it serves. V is what the query
// reads for one key: a core.APIKey for the API key check (authenticate), a core.TenantKeyState for the tenant key
// check (Store.TenantKeyStates, see checkTenantKeys). Each check has its own keyLookups.
//
// A request only takes the answer of a batch that starts after it arrives. With no batch in flight it starts one
// at once. With one in flight it joins the next, which starts when the one in flight ends, with every key sent
// meanwhile, up to keyBatchMax different keys; a key past that joins the batch after. The batch in flight may have
// read a key before a revoke committed, so a request that arrives after a revoke answered never takes its answer.
//
// A batch runs with its own deadline, keyCheckTimeout, never a request's, because many requests share it. When a
// batch fails or runs out of time, paused is true for keyCheckPause, and the batches queued behind it get its
// error with no query of their own: the key check then serves the keys memory holds with no lookup, so a database
// that hangs costs a request the timeout once a pause, not on every request. Only a failed batch starts a pause;
// a request that waits long does not.
type keyLookups[V any] struct {
	find    func(ctx context.Context, keys []string) (map[string]V, error)
	timeout time.Duration // keyCheckTimeout
	pause   time.Duration // keyCheckPause
	max     int           // keyBatchMax
	start   time.Time     // when the key check was made: pausedUntil and warnAfter count from it, on the monotonic clock

	mu      sync.Mutex
	running bool           // a batch is in flight
	queued  []*keyBatch[V] // the batches that start after it, oldest first

	pausedUntil atomic.Int64 // in nanoseconds since start; paused is true before it
	warnAfter   atomic.Int64 // in nanoseconds since start; warn is true from it
}

// keyBatch is one query's lookups. Its keys and err are set before done closes.
type keyBatch[V any] struct {
	done    chan struct{}
	waiting map[string]int // the requests that wait for each key, by its SHA-256 or id; under keyLookups.mu until it starts
	keys    map[string]V
	err     error
}

func newKeyLookups[V any](find func(ctx context.Context, keys []string) (map[string]V, error)) *keyLookups[V] {
	return &keyLookups[V]{find: find, timeout: keyCheckTimeout, pause: keyCheckPause, max: keyBatchMax, start: time.Now()}
}

// get returns the key with this SHA-256 as a batch that starts after the call read it, revoked or not, or that
// batch's error: core.ErrNotFound when the database has no such key. It returns ctx's error when ctx ends first.
// It waits for the batch in flight, if any, and then its own, each at most l.timeout.
func (l *keyLookups[V]) get(ctx context.Context, sha256Hex string) (*V, error) {
	b := l.join(sha256Hex)
	select {
	case <-b.done:
		if b.err != nil {
			return nil, b.err
		}
		k, ok := b.keys[sha256Hex]
		if !ok {
			return nil, core.Errorf(core.ErrNotFound, "no such key")
		}
		return &k, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// getAll is get for several keys at once: what batches that start after the call read for each key, by key; a key
// the database does not have is not in the map. It joins every key at once, so keys that fit in one batch share one
// query. It returns the error of a batch it waits for, or ctx's error when ctx ends first.
func (l *keyLookups[V]) getAll(ctx context.Context, keys []string) (map[string]V, error) {
	batches := l.joinAll(keys)
	for _, b := range batches {
		select {
		case <-b.done:
			if b.err != nil {
				return nil, b.err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	found := make(map[string]V, len(keys))
	for _, b := range batches {
		for _, k := range keys {
			if v, ok := b.keys[k]; ok {
				found[k] = v
			}
		}
	}
	return found, nil
}

// join returns the batch a request with this key that arrives now waits for: a new one it starts when none is in
// flight, else a queued one, which starts later.
func (l *keyLookups[V]) join(sha256Hex string) *keyBatch[V] {
	return l.joinAll([]string{sha256Hex})[0]
}

// joinAll is join for a request with several keys, under one lock: with no batch in flight, the keys start one new
// batch together, up to l.max of them, and the rest queue; with one in flight, each joins a queued batch. It answers
// each batch the keys joined, once, in the order they start.
func (l *keyLookups[V]) joinAll(keys []string) []*keyBatch[V] {
	l.mu.Lock()
	defer l.mu.Unlock()
	var start *keyBatch[V]
	if !l.running {
		start = newKeyBatch[V]()
		l.running = true
		defer func() { go l.run(start) }() // runs before the unlock: start is complete by then
	}
	batches := make([]*keyBatch[V], 0, 1)
	for _, key := range keys {
		b := l.queuedFor(key) // nil when start is set: nothing is queued while no batch is in flight
		if start != nil {
			if _, has := start.waiting[key]; has || len(start.waiting) < l.max {
				b = start
			}
		}
		if b == nil {
			if n := len(l.queued); n == 0 || len(l.queued[n-1].waiting) >= l.max {
				l.queued = append(l.queued, newKeyBatch[V]())
			}
			b = l.queued[len(l.queued)-1]
		}
		b.waiting[key]++
		if !slices.Contains(batches, b) {
			batches = append(batches, b)
		}
	}
	return batches
}

// queuedFor answers the queued batch that already waits for key, or nil. Its caller holds l.mu.
func (l *keyLookups[V]) queuedFor(key string) *keyBatch[V] {
	for _, b := range l.queued {
		if _, ok := b.waiting[key]; ok {
			return b
		}
	}
	return nil
}

func newKeyBatch[V any]() *keyBatch[V] {
	return &keyBatch[V]{done: make(chan struct{}), waiting: map[string]int{}}
}

// run runs b, then each queued batch in turn. When a batch fails, the queued ones do not run: their requests get
// the same error, and the next request to arrive starts a batch again. The queue moves on before b's requests get
// its answer, so a request that arrives after that answer never joins a batch the failed one dropped.
func (l *keyLookups[V]) run(b *keyBatch[V]) {
	for b != nil {
		b.keys, b.err = l.lookup(slices.Collect(maps.Keys(b.waiting)))
		if b.err != nil {
			l.failed()
		}

		l.mu.Lock()
		var next *keyBatch[V]
		var dropped []*keyBatch[V]
		switch {
		case b.err != nil:
			dropped, l.queued = l.queued, nil
		case len(l.queued) > 0:
			next = l.queued[0]
			l.queued = slices.Delete(l.queued, 0, 1)
		}
		l.running = next != nil
		l.mu.Unlock()
		close(b.done)
		for _, d := range dropped {
			d.err = b.err
			close(d.done)
		}
		b = next
	}
}

// lookup is one l.find (Store.FindKeys or Store.TenantKeyStates), with a deadline of its own, l.timeout, which it
// keeps even when the store does not: its requests get an answer by then, and the next batch can start. A panic is
// its error.
func (l *keyLookups[V]) lookup(keys []string) (map[string]V, error) {
	ctx, cancel := context.WithTimeout(context.Background(), l.timeout)
	defer cancel()
	type result struct {
		keys map[string]V
		err  error
	}
	answer := make(chan result, 1)
	go func() {
		defer func() {
			if v := recover(); v != nil {
				answer <- result{err: fmt.Errorf("the key lookup panicked: %T", v)}
			}
		}()
		found, err := l.find(ctx, keys)
		answer <- result{found, err}
	}()
	select {
	case r := <-answer:
		return r.keys, r.err
	case <-ctx.Done():
		return nil, fmt.Errorf("the key lookup did not answer within %v: %w", l.timeout, ctx.Err())
	}
}

// failed starts a pause: paused is true for l.pause from now.
func (l *keyLookups[V]) failed() { l.pausedUntil.Store(int64(time.Since(l.start) + l.pause)) }

// paused reports whether a batch failed less than l.pause ago.
func (l *keyLookups[V]) paused() bool { return int64(time.Since(l.start)) < l.pausedUntil.Load() }

// warn reports whether the key check may log that it served a key from memory now: at most once every
// keyCheckWarnEvery, because during an outage every request would.
func (l *keyLookups[V]) warn() bool {
	now, after := int64(time.Since(l.start)), l.warnAfter.Load()
	return now >= after && l.warnAfter.CompareAndSwap(after, now+int64(keyCheckWarnEvery))
}
