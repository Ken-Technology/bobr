// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Two after-run passes of one project never run a step at the same time: the second waits for the first.
func TestAfterRunOneAtATime(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	var inside, most atomic.Int32
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	registerAfterRun(1, "test.slow", func(context.Context, *Service, string, *RunResult, RunOptions) error {
		n := inside.Add(1)
		defer inside.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		entered <- struct{}{}
		<-release
		return nil
	})
	var wg sync.WaitGroup
	defer wg.Wait()
	defer free()
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.s.afterRun(context.Background(), &RunResult{Run: core.CatalogRun{ID: int64(i + 1), Project: "demo"}}, "demo", RunOptions{})
		}()
	}
	<-entered
	select {
	case <-entered:
		t.Fatal("a second after-run pass of demo started while the first still ran")
	case <-time.After(500 * time.Millisecond):
	}
	free()
	wg.Wait()
	if got := most.Load(); got != 1 {
		t.Errorf("%d passes ran at once, want 1", got)
	}
}

// A pass that waited afterRunWait for a lock held elsewhere goes on without it: a run's steps are never lost.
func TestAfterRunGoesOnAfterTheWait(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	saved := afterRunWait
	afterRunWait = 100 * time.Millisecond
	t.Cleanup(func() { afterRunWait = saved })
	var ran atomic.Int32
	registerAfterRun(1, "test.count", func(context.Context, *Service, string, *RunResult, RunOptions) error {
		ran.Add(1)
		return nil
	})
	unlock, ok, err := e.st.TryLock(context.Background(), "catalog.after-run:demo")
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	defer unlock()
	start := time.Now()
	e.s.afterRun(context.Background(), &RunResult{Run: core.CatalogRun{ID: 1, Project: "demo"}}, "demo", RunOptions{})
	if waited := time.Since(start); ran.Load() != 1 || waited < afterRunWait {
		t.Fatalf("the step ran %d times after %v, want once after at least %v", ran.Load(), waited, afterRunWait)
	}
}

// The lock is one project's: while demo's is held, a pass of another project runs at once, and a pass gives its own
// lock back when it ends, so the next pass of that project does not wait either.
func TestAfterRunOtherProjectsDoNotWait(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	createProject(t, e.st, "other")
	saved := afterRunWait
	afterRunWait = 5 * time.Second
	t.Cleanup(func() { afterRunWait = saved })
	var ran []string
	registerAfterRun(1, "test.note", func(_ context.Context, _ *Service, p string, _ *RunResult, _ RunOptions) error {
		ran = append(ran, p)
		return nil
	})
	ctx := context.Background()
	unlock, ok, err := e.st.TryLock(ctx, "catalog.after-run:demo")
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	defer unlock()
	start := time.Now()
	e.s.afterRun(ctx, &RunResult{Run: core.CatalogRun{ID: 1, Project: "other"}}, "other", RunOptions{})
	if waited := time.Since(start); waited >= time.Second || len(ran) != 1 || ran[0] != "other" {
		t.Fatalf("other's pass ran %v after %v, want at once", ran, waited)
	}
	again, ok, err := e.st.TryLock(ctx, "catalog.after-run:other")
	if err != nil || !ok {
		t.Fatalf("other's after-run lock after its pass: %v %v, want free", ok, err)
	}
	again()
}

// A pass whose context ends while it waits for the lock runs no step: the caller has gone.
func TestAfterRunSkipsWhenTheContextEnds(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	var ran atomic.Int32
	registerAfterRun(1, "test.count", func(context.Context, *Service, string, *RunResult, RunOptions) error {
		ran.Add(1)
		return nil
	})
	unlock, ok, err := e.st.TryLock(context.Background(), "catalog.after-run:demo")
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	e.s.afterRun(ctx, &RunResult{Run: core.CatalogRun{ID: 1, Project: "demo"}}, "demo", RunOptions{})
	if waited := time.Since(start); ran.Load() != 0 || waited >= afterRunWait {
		t.Fatalf("the step ran %d times after %v, want none, back when the context ended", ran.Load(), waited)
	}
}
