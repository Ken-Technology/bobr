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

// sweepFlights is the number of flights at which Join first drops the abandoned ones.
const sweepFlights = 1024

// WithSingleFlight makes identical misses in this process wait for one vendor call, up to limit
// (DefaultWaitLimit when 0) or the call's deadline. Flights age on time.Now, not the cache's clock: its
// monotonic reading keeps a system clock set back or forward from stretching or cutting the wait.
func WithSingleFlight(limit time.Duration) Option {
	return func(c *Cache) { c.waiter = newFlights(limit, time.Now) }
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
	mu      sync.Mutex
	m       map[string]*flight
	limit   time.Duration
	now     func() time.Time // ages a flight: time.Now, a fake in tests. A wait's timer runs on real time.
	sweepAt int              // the number of flights at which Join next drops the abandoned ones
}

var _ Waiter = (*flights)(nil)

// newFlights is a waiter with limit (DefaultWaitLimit when 0) on the clock now.
func newFlights(limit time.Duration, now func() time.Time) *flights {
	return &flights{m: map[string]*flight{}, limit: cmp.Or(limit, DefaultWaitLimit), now: now, sweepAt: sweepFlights}
}

// Join leads key when no flight is open on it, or the open one has reached the limit; else it waits for that one.
func (f *flights) Join(key, callID string) func(ctx context.Context) (*Entry, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	fl := f.m[key]
	if fl == nil || now.Sub(fl.started) >= f.limit {
		if len(f.m) >= f.sweepAt {
			f.sweep(now)
		}
		f.m[key] = &flight{leader: callID, started: now, done: make(chan struct{})}
		return nil
	}
	return func(ctx context.Context) (*Entry, bool) { return f.wait(ctx, fl) }
}

// sweep drops the flights that have reached the limit, such as one whose leader panicked before Fill on a
// key nobody asks again, and puts the next sweep at twice the flights left, at least sweepFlights, so a
// process with many flights open does not scan them on every Join. f.mu is held.
func (f *flights) sweep(now time.Time) {
	for k, fl := range f.m {
		if now.Sub(fl.started) >= f.limit {
			delete(f.m, k)
		}
	}
	f.sweepAt = max(sweepFlights, 2*len(f.m))
}

// wait blocks until fl's leader is done (its entry, false), or ctx ends or what is left of the limit
// passes (nil, true). It never waits longer than the limit, even when the clock reads before fl started.
func (f *flights) wait(ctx context.Context, fl *flight) (*Entry, bool) {
	timer := time.NewTimer(min(f.limit, f.limit-f.now().Sub(fl.started)))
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
