// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// KeyLookupsWaiting is how many requests on a wait for a queued batch of the key check: the tests of package
// api_test wait for them before they let the batch in flight end.
func KeyLookupsWaiting(a *API) int {
	return a.lookups.waiting()
}

// ResolveLive is a's resolveLive, the resolve with the tenant key check, for the benchmark in package api_test.
func ResolveLive(a *API, ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	_, res, err := a.resolveLive(ctx, snap, in)
	return res, err
}

// waiting is how many requests wait for a queued batch.
func (l *keyLookups[V]) waiting() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, b := range l.queued {
		for _, w := range b.waiting {
			n += w
		}
	}
	return n
}

// fakeFind is a FindKeys that answers each hash with a key named after the call's number, from 1, and records the
// hashes of each call. When block is set, call 1 tells started and waits for release before it answers.
type fakeFind struct {
	block            bool
	started, release chan struct{}

	mu    sync.Mutex
	calls [][]string
}

func newFakeFind(block bool) *fakeFind {
	return &fakeFind{block: block, started: make(chan struct{}), release: make(chan struct{})}
}

func (f *fakeFind) find(ctx context.Context, hashes []string) (map[string]core.APIKey, error) {
	f.mu.Lock()
	f.calls = append(f.calls, slices.Sorted(slices.Values(hashes)))
	n := len(f.calls)
	f.mu.Unlock()
	if f.block && n == 1 {
		close(f.started)
		<-f.release
	}
	keys := map[string]core.APIKey{}
	for _, h := range hashes {
		keys[h] = core.APIKey{Name: strconv.Itoa(n)}
	}
	return keys, nil
}

func (f *fakeFind) callsSoFar() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// getAsync runs l.get in the background; the answer arrives on the channel it returns.
func getAsync(ctx context.Context, l *keyLookups[core.APIKey], h string) <-chan string {
	answer := make(chan string, 1)
	go func() {
		k, err := l.get(ctx, h)
		if err != nil {
			answer <- "error: " + err.Error()
			return
		}
		answer <- k.Name
	}()
	return answer
}

// waitWaiting waits up to 5 seconds until n requests wait for a queued batch of l.
func waitWaiting(t *testing.T, l *keyLookups[core.APIKey], n int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); l.waiting() != n; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited 5s for %d requests to queue; %d did", n, l.waiting())
		}
	}
}

// The requests that arrive while a batch is in flight, whatever their keys, all wait for one next batch, which
// starts only when the one in flight has ended: never for the batch in flight, which may have read their key
// before they arrived. The database sees two queries for any number of requests and keys.
func TestKeyLookupsShareOnlyABatchThatStartsLater(t *testing.T) {
	f := newFakeFind(true)
	l := newKeyLookups(f.find)

	first := getAsync(context.Background(), l, "h")
	<-f.started
	var later []<-chan string
	for range 10 {
		later = append(later, getAsync(context.Background(), l, "h"))
	}
	for _, h := range []string{"a", "b", "c"} {
		later = append(later, getAsync(context.Background(), l, h))
	}
	waitWaiting(t, l, 13)
	if n := len(f.callsSoFar()); n != 1 {
		t.Fatalf("%d queries while the first was in flight; want 1", n)
	}
	l.mu.Lock()
	queued := len(l.queued)
	l.mu.Unlock()
	if queued != 1 {
		t.Fatalf("%d batches queued; want 1", queued)
	}

	close(f.release)
	if got := <-first; got != "1" {
		t.Fatalf("the first request got %q; want query 1", got)
	}
	for _, c := range later {
		if got := <-c; got != "2" {
			t.Fatalf("a later request got %q; want query 2", got)
		}
	}
	if got := <-getAsync(context.Background(), l, "h"); got != "3" {
		t.Fatalf("a request after both queries got %q; want query 3", got)
	}
	want := [][]string{{"h"}, {"a", "b", "c", "h"}, {"h"}}
	if calls := f.callsSoFar(); !slices.EqualFunc(calls, want, slices.Equal) {
		t.Fatalf("queries %v; want %v", calls, want)
	}
}

// A batch holds at most l.max different keys: a key past that joins the batch after, and a key already queued
// joins the batch that holds it. The queued batches run one at a time, in order.
func TestKeyLookupsBatchHoldsAtMostMaxKeys(t *testing.T) {
	f := newFakeFind(true)
	l := newKeyLookups(f.find)
	l.max = 3

	first := getAsync(context.Background(), l, "h")
	<-f.started
	answers := map[string]<-chan string{}
	for _, h := range []string{"k0", "k1", "k2", "k3", "k4", "k5", "k6"} {
		answers[h] = getAsync(context.Background(), l, h)
		waitWaiting(t, l, len(answers)) // in this order
	}
	again := getAsync(context.Background(), l, "k1") // already in the first queued batch
	waitWaiting(t, l, len(answers)+1)

	close(f.release)
	<-first
	want := map[string]string{"k0": "2", "k1": "2", "k2": "2", "k3": "3", "k4": "3", "k5": "3", "k6": "4"}
	for h, c := range answers {
		if got := <-c; got != want[h] {
			t.Fatalf("%s got query %q; want %s", h, got, want[h])
		}
	}
	if got := <-again; got != "2" {
		t.Fatalf("a key already queued got query %q; want 2, the batch that holds it", got)
	}
	wantCalls := [][]string{{"h"}, {"k0", "k1", "k2"}, {"k3", "k4", "k5"}, {"k6"}}
	if calls := f.callsSoFar(); !slices.EqualFunc(calls, wantCalls, slices.Equal) {
		t.Fatalf("queries %v; want %v", calls, wantCalls)
	}
}

// getAll joins every key before it waits, so a call's keys share one query: with no batch in flight, one batch it
// starts; with one in flight, the next one, never the one in flight. A key the database does not have is left out of
// the answer. Keys past l.max go to the batch after, and getAll waits for both.
func TestKeyLookupsGetAllSharesOneBatch(t *testing.T) {
	f := newFakeFind(true)
	l := newKeyLookups(f.find)
	l.max = 3

	first := make(chan map[string]core.APIKey, 1)
	go func() {
		got, _ := l.getAll(context.Background(), []string{"a", "b"})
		first <- got
	}()
	<-f.started
	later := make(chan map[string]core.APIKey, 1)
	go func() {
		got, _ := l.getAll(context.Background(), []string{"a", "c", "d", "e"})
		later <- got
	}()
	waitWaiting(t, l, 4)
	close(f.release)

	if got := <-first; len(got) != 2 || got["a"].Name != "1" || got["b"].Name != "1" {
		t.Fatalf("the first call got %v; want a and b from query 1", got)
	}
	got := <-later
	if len(got) != 4 || got["a"].Name != "2" || got["c"].Name != "2" || got["d"].Name != "2" || got["e"].Name != "3" {
		t.Fatalf("the later call got %v; want a, c and d from query 2 and e from query 3", got)
	}
	wantCalls := [][]string{{"a", "b"}, {"a", "c", "d"}, {"e"}}
	if calls := f.callsSoFar(); !slices.EqualFunc(calls, wantCalls, slices.Equal) {
		t.Fatalf("queries %v; want %v", calls, wantCalls)
	}

	none := newKeyLookups(func(ctx context.Context, keys []string) (map[string]core.TenantKeyState, error) {
		return map[string]core.TenantKeyState{"live": {Live: true}}, nil
	})
	if got, err := none.getAll(context.Background(), []string{"live", "unknown"}); err != nil || len(got) != 1 || !got["live"].Live {
		t.Fatalf("a key the database does not have: %v %v", got, err)
	}
}

// When a batch fails, the queued batches get its error with no query of their own, the key check pauses, and the
// next request starts a batch again. The pause ends after l.pause. A key the database does not have is an answer,
// ErrNotFound, not a failure.
func TestKeyLookupsFailedBatch(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	refused := errors.New("connection refused")
	l := newKeyLookups(func(ctx context.Context, hashes []string) (map[string]core.APIKey, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return nil, refused
		}
		return map[string]core.APIKey{"h": {Name: "agent"}}, nil
	})
	l.pause = 50 * time.Millisecond
	l.max = 1

	first := getAsync(context.Background(), l, "h")
	<-started
	queued := []<-chan string{getAsync(context.Background(), l, "h"), getAsync(context.Background(), l, "g")}
	waitWaiting(t, l, 2)
	close(release)
	for _, c := range append(queued, first) {
		if got := <-c; got != "error: "+refused.Error() {
			t.Fatalf("a request got %q; want the failed query's error", got)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d queries; want 1: the queued batches get the failed one's error", n)
	}
	if !l.paused() {
		t.Fatal("no pause after a failed batch")
	}
	if k, err := l.get(context.Background(), "h"); err != nil || k.Name != "agent" {
		t.Fatalf("a request after the failed batch: %+v %v", k, err)
	}
	time.Sleep(l.pause)
	if l.paused() {
		t.Fatalf("still paused %v after the failed batch", l.pause)
	}

	none := newKeyLookups(func(ctx context.Context, hashes []string) (map[string]core.APIKey, error) {
		return map[string]core.APIKey{}, nil
	})
	if _, err := none.get(context.Background(), "h"); !errors.Is(err, core.ErrNotFound) || none.paused() {
		t.Fatalf("a key the database does not have: %v, paused %v", err, none.paused())
	}
}

// A batch has a deadline of its own, l.timeout, and pauses the key check when it runs out, even when the store
// ignores it. A request has no deadline of its own: one that waits longer than l.timeout behind a slow batch still
// gets its own batch's answer, and starts no pause. A request whose client goes away stops waiting, starts no
// pause and takes nothing from the requests that share its batch. A batch that panics answers its requests with
// an error and leaves the next batch free to start.
func TestKeyLookupsTimeoutCancelAndPanic(t *testing.T) {
	t.Run("deadline", func(t *testing.T) {
		var deadline atomic.Int64
		hang := newKeyLookups(func(ctx context.Context, hashes []string) (map[string]core.APIKey, error) {
			d, _ := ctx.Deadline()
			deadline.Store(int64(time.Until(d)))
			<-ctx.Done()
			return nil, ctx.Err()
		})
		hang.timeout = 50 * time.Millisecond
		if _, err := hang.get(context.Background(), "h"); !errors.Is(err, context.DeadlineExceeded) || !hang.paused() {
			t.Fatalf("a batch that does not answer: %v, paused %v", err, hang.paused())
		}
		if d := time.Duration(deadline.Load()); d <= 0 || d > hang.timeout {
			t.Fatalf("the batch's deadline was %v away; want at most %v", d, hang.timeout)
		}
	})

	t.Run("store ignores the deadline", func(t *testing.T) {
		stuck := make(chan struct{})
		defer close(stuck)
		var calls atomic.Int32
		deaf := newKeyLookups(func(ctx context.Context, hashes []string) (map[string]core.APIKey, error) {
			calls.Add(1)
			<-stuck // ignores ctx
			return nil, nil
		})
		deaf.timeout = 50 * time.Millisecond
		start := time.Now()
		if _, err := deaf.get(context.Background(), "h"); !errors.Is(err, context.DeadlineExceeded) || !deaf.paused() {
			t.Fatalf("a store that ignores the deadline: %v, paused %v", err, deaf.paused())
		}
		if d := time.Since(start); d > 20*deaf.timeout {
			t.Fatalf("the request waited %v; want about %v", d, deaf.timeout)
		}
		// A request that arrives after the failed batch answered starts a batch of its own.
		if _, err := deaf.get(context.Background(), "h"); err == nil || calls.Load() != 2 {
			t.Fatalf("the next batch after a stuck one: %v, %d queries; want 2", err, calls.Load())
		}
	})

	t.Run("slow batch", func(t *testing.T) {
		// Each query takes 60% of the deadline, so a request queued behind one waits longer than the deadline.
		const slowQuery = 600 * time.Millisecond // of keyCheckTimeout, a second
		var calls atomic.Int32
		started := make(chan struct{}, 2)
		slow := newKeyLookups(func(ctx context.Context, hashes []string) (map[string]core.APIKey, error) {
			n := calls.Add(1)
			started <- struct{}{}
			time.Sleep(slowQuery)
			return map[string]core.APIKey{"h": {Name: strconv.Itoa(int(n))}}, nil
		})
		start := time.Now()
		first := getAsync(context.Background(), slow, "h")
		<-started
		if k, err := slow.get(context.Background(), "h"); err != nil || k.Name != "2" || slow.paused() {
			t.Fatalf("a request queued behind a slow batch: %+v %v, paused %v", k, err, slow.paused())
		}
		if d := time.Since(start); d <= slow.timeout {
			t.Fatalf("the queued request waited %v; want two queries, more than the deadline %v", d, slow.timeout)
		}
		if got := <-first; got != "1" {
			t.Fatalf("the first request got %q", got)
		}
	})

	t.Run("client gone", func(t *testing.T) {
		f := newFakeFind(true)
		shared := newKeyLookups(f.find)
		inFlight := getAsync(context.Background(), shared, "h")
		<-f.started
		ctx, cancel := context.WithCancel(context.Background())
		gone := getAsync(ctx, shared, "h")
		stays := getAsync(context.Background(), shared, "h")
		waitWaiting(t, shared, 2)
		cancel()
		if got := <-gone; got != "error: "+context.Canceled.Error() {
			t.Fatalf("a request whose client went away: %q", got)
		}
		close(f.release)
		if a, b := <-inFlight, <-stays; a != "1" || b != "2" || shared.paused() {
			t.Fatalf("the requests beside one whose client went away: %q and %q, paused %v", a, b, shared.paused())
		}
	})

	t.Run("panic", func(t *testing.T) {
		var calls atomic.Int32
		p := newKeyLookups(func(ctx context.Context, hashes []string) (map[string]core.APIKey, error) {
			if calls.Add(1) == 1 {
				panic("boom")
			}
			return map[string]core.APIKey{"h": {Name: "agent"}}, nil
		})
		if _, err := p.get(context.Background(), "h"); err == nil || !strings.Contains(err.Error(), "panicked") {
			t.Fatalf("a batch that panicked: %v", err)
		}
		if k, err := p.get(context.Background(), "h"); err != nil || k.Name != "agent" {
			t.Fatalf("the batch after a panic: %+v %v", k, err)
		}
	})
}

// The pause and the warning count on the monotonic clock from when the key check was made, so a wall clock that
// steps does not move them. The warning is due at once, then at most once every keyCheckWarnEvery.
func TestKeyLookupsPauseAndWarnClock(t *testing.T) {
	l := newKeyLookups[core.APIKey](nil)
	if l.paused() {
		t.Fatal("paused before any batch failed")
	}
	if !l.warn() || l.warn() {
		t.Fatal("the first warning is not due at once, or the second is due right after it")
	}
	l.failed()
	if !l.paused() {
		t.Fatal("not paused after a failed batch")
	}
	if until := time.Duration(l.pausedUntil.Load()) - time.Since(l.start); until <= 0 || until > l.pause {
		t.Fatalf("the pause ends %v from now; want at most %v", until, l.pause)
	}
	if after := time.Duration(l.warnAfter.Load()) - time.Since(l.start); after <= 0 || after > keyCheckWarnEvery {
		t.Fatalf("the next warning is due %v from now; want at most %v", after, keyCheckWarnEvery)
	}
}
