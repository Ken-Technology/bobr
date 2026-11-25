// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"cmp"
	"context"
	"sync"
	"time"
)

// DefaultWaitLimit is the longest an identical miss waits for its leader.
const DefaultWaitLimit = 60 * time.Second

// WithSingleFlight makes identical misses in this process wait for one vendor call, up to limit
// (DefaultWaitLimit when 0) or the call's deadline.
func WithSingleFlight(limit time.Duration) Option {
	return func(c *Cache) { c.waiter = newFlights(limit, c.cfg.Clock.Now) }
}

// flight is one leader's vendor call that identical misses wait for.
type flight struct {
	leader  string        // the leading call id
	started time.Time     // from the cache's clock
	done    chan struct{} // closed by Done
	entry   *Entry        // set before done is closed; nil when the leader stored nothing
}

// flights is the single-flight Waiter: one flight per key at a time, in this process. A flight older than
// limit is abandoned: its waiters stop at the limit and the next Join on its key leads a new one, so a
// leader that never reaches Done costs one limit's wait, never a key stuck for the life of the process.
type flights struct {
	mu    sync.Mutex
	m     map[string]*flight
	limit time.Duration
	now   func() time.Time // the cache's clock: it ages a flight. A wait's timer runs on real time.
}

var _ Waiter = (*flights)(nil)

// newFlights is a waiter with limit (DefaultWaitLimit when 0) on the clock now.
func newFlights(limit time.Duration, now func() time.Time) *flights {
	return &flights{m: map[string]*flight{}, limit: cmp.Or(limit, DefaultWaitLimit), now: now}
}

// Join leads key when no flight is open on it, or the open one has reached the limit; else it waits for that one.
func (f *flights) Join(key, callID string) func(ctx context.Context) (*Entry, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	fl := f.m[key]
	if fl == nil || now.Sub(fl.started) >= f.limit {
		f.m[key] = &flight{leader: callID, started: now, done: make(chan struct{})}
		return nil
	}
	return func(ctx context.Context) (*Entry, bool) { return f.wait(ctx, fl) }
}

// wait blocks until fl's leader is done (its entry, false), or ctx ends or what is left of the limit
// passes (nil, true).
func (f *flights) wait(ctx context.Context, fl *flight) (*Entry, bool) {
	timer := time.NewTimer(f.limit - f.now().Sub(fl.started))
	defer timer.Stop()
	select {
	case <-fl.done:
		return fl.entry, false
	case <-ctx.Done():
		return nil, true
	case <-timer.C:
		return nil, true
	}
}

// Done wakes key's waiters with e when callID leads key. It takes the flight off the map before it wakes
// them, so a call that joins later leads a new flight or, more often, finds the answer queued or stored.
func (f *flights) Done(key, callID string, e *Entry) {
	f.mu.Lock()
	fl := f.m[key]
	if fl == nil || fl.leader != callID {
		f.mu.Unlock()
		return
	}
	fl.entry = e
	delete(f.m, key)
	f.mu.Unlock()
	close(fl.done)
}
