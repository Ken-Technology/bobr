// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// sourceFakeStore answers ActiveCachePlans with plans, or err when set, and counts its calls.
type sourceFakeStore struct {
	plans []core.CachePlanRecord
	err   error
	calls int
}

func (s *sourceFakeStore) ActiveCachePlans(ctx context.Context) ([]core.CachePlanRecord, error) {
	s.calls++
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("no deadline")
	}
	return s.plans, s.err
}

// sourceRec is an active plan of an operation variant of demo.
func sourceRec(id int64, operation, variant string) core.CachePlanRecord {
	return core.CachePlanRecord{ID: id, Project: "demo", Operation: operation, Variant: variant,
		Plan: core.CachePlan{Affinity: "tenant"}, Active: true}
}

// sourceLoad loads c with a 5-second context.
func sourceLoad(c *PlanCache) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Load(ctx)
}

func TestPlanCacheLoads(t *testing.T) {
	st := &sourceFakeStore{plans: []core.CachePlanRecord{sourceRec(1, "support.reply", "default"), sourceRec(2, "support.reply", "b")}}
	c := NewPlanCache(st, slog.New(slog.DiscardHandler))
	if _, ok := c.Plan("demo", "support.reply", "default"); ok {
		t.Fatal("a new cache has a plan")
	}
	if err := sourceLoad(c); err != nil {
		t.Fatal(err)
	}
	for _, want := range st.plans {
		got, ok := c.Plan(want.Project, want.Operation, want.Variant)
		if !ok || got.ID != want.ID || got.Plan.Affinity != "tenant" {
			t.Errorf("Plan(%s, %s, %s): %+v %v, want plan %d", want.Project, want.Operation, want.Variant, got, ok, want.ID)
		}
	}
	for _, k := range [][3]string{{"demo", "support.reply", "c"}, {"other", "support.reply", "default"}, {"demo", "support.other", "default"}} {
		if got, ok := c.Plan(k[0], k[1], k[2]); ok {
			t.Errorf("Plan(%v) found plan %d", k, got.ID)
		}
	}
}

func TestPlanCacheKeepsPlansOnError(t *testing.T) {
	st := &sourceFakeStore{plans: []core.CachePlanRecord{sourceRec(1, "support.reply", "default"), sourceRec(2, "support.reply", "b")}}
	c := NewPlanCache(st, slog.New(slog.DiscardHandler))
	if err := sourceLoad(c); err != nil {
		t.Fatal(err)
	}

	st.plans, st.err = nil, errors.New("the store is down")
	if err := sourceLoad(c); err == nil || err.Error() != "the store is down" {
		t.Fatalf("Load: %v, want the store's error", err)
	}
	for _, v := range []string{"default", "b"} {
		if _, ok := c.Plan("demo", "support.reply", v); !ok {
			t.Errorf("variant %s lost its plan after a failed load", v)
		}
	}

	st.err = nil
	if err := sourceLoad(c); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"default", "b"} {
		if got, ok := c.Plan("demo", "support.reply", v); ok {
			t.Errorf("variant %s keeps plan %d after a load with none", v, got.ID)
		}
	}
}

func TestPlanCacheJob(t *testing.T) {
	st := &sourceFakeStore{plans: []core.CachePlanRecord{sourceRec(7, "support.reply", "default")}}
	c := NewPlanCache(st, nil)
	job := c.Job()
	if job.Name != "cache.plan_source" || job.Every != time.Minute || !job.PerProcess || job.Run == nil {
		t.Fatalf("job %s every %v per process %v", job.Name, job.Every, job.PerProcess)
	}
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got, ok := c.Plan("demo", "support.reply", "default"); !ok || got.ID != 7 || st.calls != 1 {
		t.Errorf("after Run: %+v %v, %d store calls", got, ok, st.calls)
	}
}

// sourceOrderStore holds its first ActiveCachePlans call until release closes, then answers plan 1; every later
// call answers plan 2 at once. first and second close when the first and the second call start.
type sourceOrderStore struct {
	mu                     sync.Mutex
	calls                  int
	first, second, release chan struct{}
}

func (s *sourceOrderStore) ActiveCachePlans(context.Context) ([]core.CachePlanRecord, error) {
	s.mu.Lock()
	s.calls++
	n := s.calls
	s.mu.Unlock()
	switch n {
	case 1:
		close(s.first)
		<-s.release
		return []core.CachePlanRecord{sourceRec(1, "support.reply", "default")}, nil
	case 2:
		close(s.second)
	}
	return []core.CachePlanRecord{sourceRec(2, "support.reply", "default")}, nil
}

// TestPlanCacheLoadsInOrder checks a load that starts while another reads waits for it, so the older read never
// replaces the newer one.
func TestPlanCacheLoadsInOrder(t *testing.T) {
	st := &sourceOrderStore{first: make(chan struct{}), second: make(chan struct{}), release: make(chan struct{})}
	c := NewPlanCache(st, nil)
	older, newer := make(chan error, 1), make(chan error, 1)
	go func() { older <- sourceLoad(c) }()
	<-st.first
	go func() { newer <- sourceLoad(c) }()
	select {
	case <-st.second:
		t.Error("a second load read the store while the first was still reading")
	case <-time.After(100 * time.Millisecond):
	}
	close(st.release)
	for _, ch := range []chan error{older, newer} {
		if err := <-ch; err != nil {
			t.Fatal(err)
		}
	}
	if got, ok := c.Plan("demo", "support.reply", "default"); !ok || got.ID != 2 {
		t.Errorf("after both loads: plan %d (%v), want plan 2 from the load that started last", got.ID, ok)
	}
}

func TestPlanCacheWarnsOnceAMinute(t *testing.T) {
	var buf bytes.Buffer
	st := &sourceFakeStore{err: errors.New("the store is down")}
	c := NewPlanCache(st, slog.New(slog.NewTextHandler(&buf, nil)))
	warnings := func() int { return strings.Count(buf.String(), "level=WARN") }
	for range 3 {
		if err := sourceLoad(c); err == nil {
			t.Fatal("Load succeeded on a store that is down")
		}
	}
	if n := warnings(); n != 1 || !strings.Contains(buf.String(), `msg="cache plans" error="the store is down"`) {
		t.Fatalf("three failed loads in a row logged %d warnings, want 1 naming the error:\n%s", n, buf.String())
	}
	c.warnedAt = c.warnedAt.Add(-sourceWarnEvery) // a minute later
	if err := sourceLoad(c); err == nil {
		t.Fatal("Load succeeded on a store that is down")
	}
	if n := warnings(); n != 2 {
		t.Errorf("a failed load a minute after the warning: %d warnings in all, want 2", n)
	}
}
