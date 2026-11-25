// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"errors"
	"log/slog"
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
