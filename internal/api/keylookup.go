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
// check query at a time from a process, however many requests and different keys it serves.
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
type keyLookups struct {
	find    func(ctx context.Context, sha256Hexes []string) (map[string]core.APIKey, error)
	timeout time.Duration // keyCheckTimeout
	pause   time.Duration // keyCheckPause
	max     int           // keyBatchMax
	start   time.Time     // when the key check was made: pausedUntil and warnAfter count from it, on the monotonic clock

	mu      sync.Mutex
	running bool        // a batch is in flight
	queued  []*keyBatch // the batches that start after it, oldest first

	pausedUntil atomic.Int64 // in nanoseconds since start; paused is true before it
	warnAfter   atomic.Int64 // in nanoseconds since start; warn is true from it
}

// keyBatch is one query's lookups. Its keys and err are set before done closes.
type keyBatch struct {
	done    chan struct{}
	waiting map[string]int // the requests that wait for each key, by its SHA-256; under keyLookups.mu until it starts
	keys    map[string]core.APIKey
	err     error
}

func newKeyLookups(find func(ctx context.Context, sha256Hexes []string) (map[string]core.APIKey, error)) *keyLookups {
	return &keyLookups{find: find, timeout: keyCheckTimeout, pause: keyCheckPause, max: keyBatchMax, start: time.Now()}
}

// get returns the key with this SHA-256 as a batch that starts after the call read it, revoked or not, or that
// batch's error: core.ErrNotFound when the database has no such key. It returns ctx's error when ctx ends first.
// It waits for the batch in flight, if any, and then its own, each at most l.timeout.
func (l *keyLookups) get(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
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

// join returns the batch a request with this key that arrives now waits for: a new one it starts when none is in
// flight, else a queued one, which starts later.
func (l *keyLookups) join(sha256Hex string) *keyBatch {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.running {
		b := newKeyBatch()
		b.waiting[sha256Hex] = 1
		l.running = true
		go l.run(b)
		return b
	}
	for _, b := range l.queued {
		if _, ok := b.waiting[sha256Hex]; ok {
			b.waiting[sha256Hex]++
			return b
		}
	}
	if n := len(l.queued); n == 0 || len(l.queued[n-1].waiting) >= l.max {
		l.queued = append(l.queued, newKeyBatch())
	}
	b := l.queued[len(l.queued)-1]
	b.waiting[sha256Hex]++
	return b
}

func newKeyBatch() *keyBatch {
	return &keyBatch{done: make(chan struct{}), waiting: map[string]int{}}
}

// run runs b, then each queued batch in turn. When a batch fails, the queued ones do not run: their requests get
// the same error, and the next request to arrive starts a batch again. The queue moves on before b's requests get
// its answer, so a request that arrives after that answer never joins a batch the failed one dropped.
func (l *keyLookups) run(b *keyBatch) {
	for b != nil {
		b.keys, b.err = l.lookup(slices.Collect(maps.Keys(b.waiting)))
		if b.err != nil {
			l.failed()
		}

		l.mu.Lock()
		var next *keyBatch
		var dropped []*keyBatch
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

// lookup is one Store.FindKeys, with a deadline of its own, l.timeout, which it keeps even when the store does
// not: its requests get an answer by then, and the next batch can start. A panic is its error.
func (l *keyLookups) lookup(sha256Hexes []string) (map[string]core.APIKey, error) {
	ctx, cancel := context.WithTimeout(context.Background(), l.timeout)
	defer cancel()
	type result struct {
		keys map[string]core.APIKey
		err  error
	}
	answer := make(chan result, 1)
	go func() {
		defer func() {
			if v := recover(); v != nil {
				answer <- result{err: fmt.Errorf("the key lookup panicked: %T", v)}
			}
		}()
		keys, err := l.find(ctx, sha256Hexes)
		answer <- result{keys, err}
	}()
	select {
	case r := <-answer:
		return r.keys, r.err
	case <-ctx.Done():
		return nil, fmt.Errorf("the key lookup did not answer within %v: %w", l.timeout, ctx.Err())
	}
}

// failed starts a pause: paused is true for l.pause from now.
func (l *keyLookups) failed() { l.pausedUntil.Store(int64(time.Since(l.start) + l.pause)) }

// paused reports whether a batch failed less than l.pause ago.
func (l *keyLookups) paused() bool { return int64(time.Since(l.start)) < l.pausedUntil.Load() }

// warn reports whether the key check may log that it served a key from memory now: at most once every
// keyCheckWarnEvery, because during an outage every request would.
func (l *keyLookups) warn() bool {
	now, after := int64(time.Since(l.start)), l.warnAfter.Load()
	return now >= after && l.warnAfter.CompareAndSwap(after, now+int64(keyCheckWarnEvery))
}
