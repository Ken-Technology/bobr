// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package ratelimit enforces rate_limit objects on the call path: one in-memory token bucket per project, rate
// limit and bucket, in each process, refilling at the limit's requests a minute divided over the live processes.
// A call that finds a bucket full waits its turn up to the limit's wait_ms, else is refused with 429. A limit at
// entry keeps the same buckets for the tries at the route entries that name it (Room, TakeTry), and never waits.
// Only the job reads the database, for the count of live processes; a call never does.
package ratelimit

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

const liveEvery = 10 * time.Second // how often the job reads the live processes

// Options is what New builds a Limiter from.
type Options struct {
	Nodes interface { // the live processes (core.Store has it); nil counts this process alone
		LiveNodes(ctx context.Context) ([]core.NodeInfo, error)
	}
	Node  string                               // this process's node id, as the budget heartbeat writes it
	Clock core.Clock                           // nil: the system clock
	After func(time.Duration) <-chan time.Time // how a wait ends; nil: time.After
	Log   *slog.Logger                         // nil: slog.Default()
}

// Limiter is the rate limiter of one process.
type Limiter struct {
	o       Options
	mu      sync.Mutex
	live    int // live processes, this one included; at least 1
	buckets map[bucketKey]*bucket
}

var _ core.RateLimiter = (*Limiter)(nil)

type bucketKey struct{ project, limit, bucket string }

type bucket struct {
	tokens float64   // requests it may let through now; below 0 while calls wait for tokens they already hold
	at     time.Time // when tokens was last brought up to date
	per    float64   // seconds to refill one token: 60 * live / rpm
	burst  float64   // the most tokens it holds: max(1, rpm / live)
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// New returns a Limiter that counts this process alone until its job's first round.
func New(o Options) *Limiter {
	if o.Clock == nil {
		o.Clock = systemClock{}
	}
	if o.After == nil {
		o.After = time.After
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Limiter{o: o, live: 1, buckets: map[bucketKey]*bucket{}}
}

// Jobs is the limiter's one job, ratelimit.live: every 10 seconds each process counts the live processes and
// drops the buckets that have refilled.
func (l *Limiter) Jobs() []api.Job {
	return []api.Job{{Name: "ratelimit.live", Every: liveEvery, PerProcess: true,
		Run: func(ctx context.Context, _ *api.API) error { return l.Refresh(ctx) }}}
}

// Refresh counts the live processes (this one too when it is not listed yet) and drops the buckets that have
// refilled to full: a new bucket starts full, so dropping one changes nothing a call sees. When the read fails it
// keeps the last count and returns the error, which the job logs.
func (l *Limiter) Refresh(ctx context.Context) error {
	live, err := 0, error(nil)
	if l.o.Nodes != nil {
		var nodes []core.NodeInfo
		if nodes, err = l.o.Nodes.LiveNodes(ctx); err == nil {
			live = len(nodes)
			if !slices.ContainsFunc(nodes, func(n core.NodeInfo) bool { return n.ID == l.o.Node }) {
				live++
			}
		}
	}
	now := l.o.Clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if live > 0 {
		l.live = live
	}
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.at).Seconds()/b.per >= b.burst {
			delete(l.buckets, k)
		}
	}
	if err != nil {
		return fmt.Errorf("ratelimit: live processes: %w", err)
	}
	return nil
}

// hit is one rate limit that counts the call.
type hit struct {
	name   string
	spec   core.RateLimitSpec
	bucket string
	rpm    int
	b      *bucket
}

// Take implements core.RateLimiter. Every enforce limit that counts the call must have room. When some are full,
// the call waits for the slowest of them, if that is within the smallest wait_ms among the full ones and before
// ctx's deadline; else it is refused and takes nothing. A waiting call takes its tokens at once, so a bucket goes
// below 0 and the next call waits behind it. An observe limit takes a token only when one is free and never holds
// the call.
func (l *Limiter) Take(ctx context.Context, in core.RateLimitInput) core.RateLimitTake {
	if in.Snap == nil || len(in.Snap.RateLimits) == 0 {
		return core.RateLimitTake{}
	}
	var enforce, observe []hit
	for _, name := range slices.Sorted(maps.Keys(in.Snap.RateLimits)) {
		spec := in.Snap.RateLimits[name]
		if spec.AtEntry() {
			continue // counts tries at the entries that name it (TakeTry), never calls
		}
		bk, rpm, ok := spec.Bucket(in.Call)
		if !ok {
			continue
		}
		h := hit{name: name, spec: spec, bucket: bk, rpm: rpm}
		if spec.Mode == core.RateLimitObserve {
			observe = append(observe, h)
		} else {
			enforce = append(enforce, h)
		}
	}
	if len(enforce)+len(observe) == 0 {
		return core.RateLimitTake{}
	}

	l.mu.Lock()
	now := l.o.Clock.Now()
	var wait time.Duration       // until every enforce bucket has a token for this call
	allowed := time.Duration(-1) // the smallest wait_ms of the full limits; -1 while none is full
	var worst *hit               // the full limit with the longest wait
	for i := range enforce {
		h := &enforce[i]
		h.b = l.refill(bucketKey{in.Project, h.name, h.bucket}, h.rpm, now)
		if w := h.b.wait(); w > 0 {
			if ms := time.Duration(h.spec.WaitMS) * time.Millisecond; allowed < 0 || ms < allowed {
				allowed = ms
			}
			if w > wait {
				wait, worst = w, h
			}
		}
	}
	if worst != nil && (wait > allowed || !fits(ctx, wait)) {
		l.mu.Unlock()
		return core.RateLimitTake{Mark: mark(worst, core.RateLimitRefused), Err: &core.Refusal{
			Status: http.StatusTooManyRequests, Code: core.CodeRateLimited, Kind: core.ErrLimited, RetryAfter: wait,
			Message: fmt.Sprintf("rate limit %s is full for %s (rpm %d)", worst.name, label(worst.bucket), worst.rpm)}}
	}
	for i := range enforce {
		enforce[i].b.tokens-- // below 0 holds this call's place behind the calls already waiting
	}
	var m *core.RateLimitMark
	if worst != nil {
		m = mark(worst, core.RateLimitWaited)
	}
	for i := range observe {
		h := &observe[i]
		b := l.refill(bucketKey{in.Project, h.name, h.bucket}, h.rpm, now)
		if b.wait() > 0 {
			if m == nil {
				m = mark(h, core.RateLimitObserved)
			}
			continue
		}
		b.tokens--
	}
	l.mu.Unlock()
	if wait == 0 {
		return core.RateLimitTake{Mark: m}
	}

	select {
	case <-l.o.After(wait):
		return core.RateLimitTake{Waited: wait, Mark: m}
	case <-ctx.Done():
		l.mu.Lock()
		for i := range enforce {
			b := enforce[i].b
			b.tokens = min(b.tokens+1, b.burst)
		}
		l.mu.Unlock()
		return core.RateLimitTake{Mark: m, Err: &core.VendorError{Kind: core.ErrCanceled,
			Message: "bobr: the caller went away while a rate limit held the call"}}
	}
}

// Room implements core.RateLimiter for a rate limit at entry: how long until b holds a whole request, in this
// process's share of it, as Take sees a bucket. It takes nothing.
func (l *Limiter) Room(b core.EntryBucket) time.Duration {
	if b.RPM <= 0 {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.refill(bucketKey{b.Project, b.Limit, b.Bucket}, b.RPM, l.o.Clock.Now()).wait()
}

// TakeTry implements core.RateLimiter for a rate limit at entry: it takes one request from b when b holds a whole
// one, under the lock, so two tries never take its last; else it takes nothing and returns the wait. A try never
// waits, so the bucket never goes below 0. give puts the request back, once, up to the bucket's size.
func (l *Limiter) TakeTry(b core.EntryBucket) (give func(), wait time.Duration) {
	if b.RPM <= 0 {
		return func() {}, 0
	}
	k := bucketKey{b.Project, b.Limit, b.Bucket}
	l.mu.Lock()
	defer l.mu.Unlock()
	bk := l.refill(k, b.RPM, l.o.Clock.Now())
	if w := bk.wait(); w > 0 {
		return nil, w
	}
	bk.tokens--
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			// The job may have dropped the bucket meanwhile, when it refilled: a new one starts full.
			if cur := l.buckets[k]; cur != nil {
				cur.tokens = min(cur.tokens+1, cur.burst)
			}
		})
	}, 0
}

// refill finds or makes bucket k, sized for rpm over the live processes, and adds the tokens due since its last
// use. Call with l.mu held.
func (l *Limiter) refill(k bucketKey, rpm int, now time.Time) *bucket {
	live := float64(max(1, l.live))
	per, burst := 60*live/float64(rpm), max(1, float64(rpm)/live)
	b := l.buckets[k]
	if b == nil {
		b = &bucket{tokens: burst, at: now}
		l.buckets[k] = b
	}
	if el := now.Sub(b.at).Seconds(); el > 0 && b.per > 0 {
		b.tokens += el / b.per
	}
	b.tokens, b.at, b.per, b.burst = min(b.tokens, burst), now, per, burst
	return b
}

// wait is how long until the bucket holds a whole token: 0 when it does now.
func (b *bucket) wait() time.Duration {
	if b.tokens >= 1 {
		return 0
	}
	return time.Duration(math.Round((1 - b.tokens) * b.per * float64(time.Second)))
}

// fits reports whether ctx's deadline, if any, leaves at least d.
func fits(ctx context.Context, d time.Duration) bool {
	dl, ok := ctx.Deadline()
	return !ok || time.Until(dl) >= d
}

func mark(h *hit, action string) *core.RateLimitMark {
	return &core.RateLimitMark{Action: action, Name: h.name, Bucket: h.bucket, RPM: h.rpm}
}

func label(bucket string) string {
	if bucket == "" {
		return "all calls"
	}
	return bucket
}
