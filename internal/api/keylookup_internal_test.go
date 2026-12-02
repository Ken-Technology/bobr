// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// KeyLookupWaiting is how many requests on a wait for the next lookup of the key with this SHA-256: the tests of
// package api_test wait for them before they let the lookup in flight end.
func KeyLookupWaiting(a *API, sha256Hex string) int {
	a.lookups.mu.Lock()
	defer a.lookups.mu.Unlock()
	if q := a.lookups.queues[sha256Hex]; q != nil && q.next != nil {
		return q.next.waiting
	}
	return 0
}

// The requests that arrive while a lookup is in flight all wait for one next lookup, which starts only when the
// one in flight has ended: never for the lookup in flight, which may have read the key before they arrived.
// The database sees two lookups for any number of requests.
func TestKeyLookupsShareOnlyALookupThatStartsLater(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan int32, 4), make(chan struct{})
	l := newKeyLookups(func(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
		n := calls.Add(1)
		started <- n
		if n == 1 {
			<-release
		}
		return &core.APIKey{Name: strconv.Itoa(int(n))}, nil
	})

	first := l.join("h")
	if n := <-started; n != 1 {
		t.Fatalf("lookup %d started first", n)
	}
	var later []*keyLookup
	for range 10 {
		later = append(later, l.join("h"))
	}
	for _, lk := range later {
		if lk == first || lk != later[0] {
			t.Fatal("a request that arrived during a lookup does not wait for the one next lookup")
		}
	}
	if later[0].waiting != 10 {
		t.Fatalf("%d requests wait for the next lookup; want 10", later[0].waiting)
	}
	select {
	case n := <-started:
		t.Fatalf("lookup %d started while the first was in flight", n)
	default:
	}

	close(release)
	<-first.done
	<-later[0].done
	if first.key.Name != "1" || later[0].key.Name != "2" {
		t.Fatalf("the first request got lookup %s and the later ones lookup %s; want 1 and 2", first.key.Name, later[0].key.Name)
	}
	if k, err := l.get(context.Background(), "h"); err != nil || k.Name != "3" {
		t.Fatalf("a request after both lookups: %+v %v; want lookup 3", k, err)
	}
	if n := calls.Load(); n != 3 {
		t.Fatalf("%d lookups; want 3", n)
	}
}

// When a lookup fails, the requests waiting for the next one get its error with no lookup of their own, the key
// check pauses, and the next request starts a lookup again. The pause ends after l.pause.
func TestKeyLookupsFailedLookup(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}, 4), make(chan struct{})
	refused := errors.New("connection refused")
	l := newKeyLookups(func(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
		if calls.Add(1) == 1 {
			started <- struct{}{}
			<-release
			return nil, refused
		}
		return &core.APIKey{Name: "agent"}, nil
	})
	l.pause = 50 * time.Millisecond

	first := l.join("h")
	<-started
	next := l.join("h")
	close(release)
	<-first.done
	<-next.done
	if !errors.Is(first.err, refused) || !errors.Is(next.err, refused) {
		t.Fatalf("errors %v and %v; want the lookup's error for both", first.err, next.err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d lookups; want 1: the requests waiting for the next lookup get the failed one's error", n)
	}
	if !l.paused() {
		t.Fatal("no pause after a failed lookup")
	}
	if k, err := l.get(context.Background(), "h"); err != nil || k.Name != "agent" {
		t.Fatalf("a request after the failed lookup: %+v %v", k, err)
	}
	time.Sleep(l.pause)
	if l.paused() {
		t.Fatalf("still paused %v after the failed lookup", l.pause)
	}

	// A not-found key is an answer, not a failure: no pause.
	l2 := newKeyLookups(func(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
		return nil, core.Errorf(core.ErrNotFound, "no such key")
	})
	if _, err := l2.get(context.Background(), "h"); !errors.Is(err, core.ErrNotFound) || l2.paused() {
		t.Fatalf("a key the database does not have: %v, paused %v", err, l2.paused())
	}
}

// A request waits at most l.timeout for a lookup, which runs with that deadline of its own and pauses the key
// check when it runs out. A request whose client goes away stops waiting and starts no pause. A lookup that panics
// answers its requests with an error and leaves the key's next lookup free to start.
func TestKeyLookupsTimeoutCancelAndPanic(t *testing.T) {
	var deadline atomic.Int64
	hang := func() *keyLookups {
		l := newKeyLookups(func(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
			d, _ := ctx.Deadline()
			deadline.Store(int64(time.Until(d)))
			<-ctx.Done()
			return nil, ctx.Err()
		})
		l.timeout = 50 * time.Millisecond
		return l
	}

	l := hang()
	start := time.Now()
	// The request's own timer and the lookup's deadline end together; either error is the failure.
	if _, err := l.get(context.Background(), "h"); err == nil || !l.paused() {
		t.Fatalf("a lookup that does not answer: %v, paused %v", err, l.paused())
	}
	if d := time.Since(start); d > 10*l.timeout {
		t.Fatalf("the request waited %v; want about %v", d, l.timeout)
	}
	if d := time.Duration(deadline.Load()); d <= 0 || d > l.timeout {
		t.Fatalf("the lookup's deadline was %v away; want at most %v", d, l.timeout)
	}

	l = hang()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.get(ctx, "h"); !errors.Is(err, context.Canceled) || l.paused() {
		t.Fatalf("a request whose client went away: %v, paused %v", err, l.paused())
	}

	var calls atomic.Int32
	p := newKeyLookups(func(ctx context.Context, sha256Hex string) (*core.APIKey, error) {
		if calls.Add(1) == 1 {
			panic("boom")
		}
		return &core.APIKey{Name: "agent"}, nil
	})
	if _, err := p.get(context.Background(), "h"); err == nil || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("a lookup that panicked: %v", err)
	}
	if k, err := p.get(context.Background(), "h"); err != nil || k.Name != "agent" {
		t.Fatalf("the lookup after a panic: %+v %v", k, err)
	}
}
