// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// keyCheckTimeout is the longest the key check waits for the database before it serves a key from memory.
const keyCheckTimeout = time.Second

// keyCheckPause is how long the key check serves the keys memory holds with no lookup after a lookup failed: one
// registry poll (wire.go polls every 2 seconds).
const keyCheckPause = 2 * time.Second

// errKeyCheckTimeout is what a request gets when its lookup has not answered within keyCheckTimeout.
var errKeyCheckTimeout = errors.New("the key lookup did not answer within a second")

// keyLookups runs the key check's lookups in the database (Store.FindKey), sharing each among the concurrent
// requests that send the same key, so the database sees at most one lookup of a key at a time however many
// requests send it.
//
// A request only waits for a lookup that starts after it arrives. With no lookup of its key in flight it starts
// one; with one in flight it waits for the next, which starts when the one in flight ends and which every request
// that arrives meanwhile shares. The lookup in flight may have read the key before a revoke committed, so a
// request that arrives after a revoke answered never takes that lookup's answer. A request waits about two round
// trips at most.
//
// When a lookup fails, the requests waiting for the next one get its error too, and paused is true for
// keyCheckPause: the key check then serves the keys memory holds with no lookup, so a database that hangs costs a
// request the timeout once a pause, not on every request.
type keyLookups struct {
	find    func(ctx context.Context, sha256Hex string) (*core.APIKey, error)
	timeout time.Duration // keyCheckTimeout
	pause   time.Duration // keyCheckPause

	mu     sync.Mutex
	queues map[string]*keyQueue // by the key's SHA-256, while a lookup of the key is in flight

	pausedUntil atomic.Int64 // in Unix nanoseconds; paused is true before it
}

// keyQueue is one key's lookups while one is in flight.
type keyQueue struct {
	next *keyLookup // starts when the one in flight ends; nil while no request waits for it
}

// keyLookup is one lookup. Its key and err are set before done closes.
type keyLookup struct {
	done    chan struct{}
	waiting int // the requests that wait for it, under keyLookups.mu
	key     *core.APIKey
	err     error
}

func newKeyLookups(find func(ctx context.Context, sha256Hex string) (*core.APIKey, error)) *keyLookups {
	return &keyLookups{find: find, timeout: keyCheckTimeout, pause: keyCheckPause, queues: map[string]*keyQueue{}}
}

// get returns the key with this SHA-256 as a lookup that starts after the call reads it, revoked or not, or that
// lookup's error. It waits at most l.timeout, and returns ctx's error when ctx ends first.
func (l *keyLookups) get(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
	lk := l.join(sha256Hex)
	timer := time.NewTimer(l.timeout)
	defer timer.Stop()
	select {
	case <-lk.done:
		return lk.key, lk.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		l.failed()
		return nil, errKeyCheckTimeout
	}
}

// join returns the lookup of the key a request that arrives now waits for: the next one when one is in flight,
// else a new one it starts.
func (l *keyLookups) join(sha256Hex string) *keyLookup {
	l.mu.Lock()
	defer l.mu.Unlock()
	if q := l.queues[sha256Hex]; q != nil {
		if q.next == nil {
			q.next = &keyLookup{done: make(chan struct{})}
		}
		q.next.waiting++
		return q.next
	}
	q, lk := &keyQueue{}, &keyLookup{done: make(chan struct{}), waiting: 1}
	l.queues[sha256Hex] = q
	go l.run(sha256Hex, q, lk)
	return lk
}

// run runs lk, then the next lookup of the key while a request waits for one. When a lookup fails, the next one
// does not run: its requests get the same error, and the next request to arrive starts a lookup again.
func (l *keyLookups) run(sha256Hex string, q *keyQueue, lk *keyLookup) {
	for lk != nil {
		lk.key, lk.err = l.lookup(sha256Hex)
		failed := lk.err != nil && !errors.Is(lk.err, core.ErrNotFound)
		if failed {
			l.failed()
		}
		close(lk.done)

		l.mu.Lock()
		next := q.next
		q.next = nil
		if next == nil || failed {
			delete(l.queues, sha256Hex)
		}
		l.mu.Unlock()
		if next != nil && failed {
			next.err = lk.err
			close(next.done)
			next = nil
		}
		lk = next
	}
}

// lookup is one Store.FindKey, with its own timeout: no one request's context, because several share it. A panic
// is its error, so the requests waiting for it get an answer and the key's next lookup can start.
func (l *keyLookups) lookup(sha256Hex string) (key *core.APIKey, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), l.timeout)
	defer cancel()
	defer func() {
		if v := recover(); v != nil {
			key, err = nil, fmt.Errorf("the key lookup panicked: %T", v)
		}
	}()
	return l.find(ctx, sha256Hex)
}

// failed starts a pause: paused is true for l.pause from now.
func (l *keyLookups) failed() { l.pausedUntil.Store(time.Now().Add(l.pause).UnixNano()) }

// paused reports whether a lookup failed less than l.pause ago.
func (l *keyLookups) paused() bool { return time.Now().UnixNano() < l.pausedUntil.Load() }
