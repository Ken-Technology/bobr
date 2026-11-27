// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache"
)

// steps is one fake of every step, each appending its name to one log.
type steps struct {
	log      []string
	fp       *core.Fingerprint
	plan     *core.CachePlanRecord // nil: the source has no plan
	applied  *core.CachePlanRecord
	recorded struct {
		fp     *core.Fingerprint
		planID int64
		last   core.Attempt
	}
}

type fakeFingerprint struct{ s *steps }

func (f fakeFingerprint) Fingerprint(context.Context, core.PlanInput, *core.Request) *core.Fingerprint {
	f.s.log = append(f.s.log, "fingerprint")
	return f.s.fp
}

type fakeSource struct{ s *steps }

func (f fakeSource) Plan(project, operation, variant string) (core.CachePlanRecord, bool) {
	f.s.log = append(f.s.log, "source")
	if f.s.plan == nil || project != "demo" || operation != "support.reply" || variant != "a" {
		return core.CachePlanRecord{}, false
	}
	return *f.s.plan, true
}

type fakeApply struct{ s *steps }

func (f fakeApply) Apply(_ context.Context, _ core.PlanInput, plan *core.CachePlanRecord, _ *core.Fingerprint, _ *core.Request, _ *core.RouteHints) int64 {
	f.s.log = append(f.s.log, "apply")
	f.s.applied = plan
	return plan.ID
}

type fakeHold struct{ s *steps }

func (f fakeHold) Hold(context.Context, core.PlanInput, *core.Fingerprint, *core.Request) func() {
	f.s.log = append(f.s.log, "hold")
	return func() { f.s.log = append(f.s.log, "release") }
}

type fakeRecord struct{ s *steps }

func (f fakeRecord) Record(_ core.PlanInput, fp *core.Fingerprint, _ *core.Request, planID int64, last core.Attempt) {
	f.s.log = append(f.s.log, "record")
	f.s.recorded.fp, f.s.recorded.planID, f.s.recorded.last = fp, planID, last
}

func (s *steps) chain() promptcache.Chain {
	return promptcache.Chain{Fingerprint: fakeFingerprint{s}, Source: fakeSource{s}, Apply: fakeApply{s}, Hold: fakeHold{s}, Record: fakeRecord{s}}
}

var chatIn = core.PlanInput{CallID: "c1", Project: "demo", Resolved: &core.Resolved{Operation: "support.reply", Variant: "a"}}

func TestChainOrder(t *testing.T) {
	s := &steps{fp: &core.Fingerprint{CallID: "c1"}, plan: &core.CachePlanRecord{ID: 7, Plan: core.CachePlan{TTL: core.CacheTTLLong}}}
	planID, done := s.chain().Plan(context.Background(), chatIn, &core.Request{}, &core.RouteHints{})
	if planID != 7 {
		t.Fatalf("plan id %d, want 7", planID)
	}
	if want := []string{"fingerprint", "source", "apply", "hold"}; !slices.Equal(s.log, want) {
		t.Fatalf("steps %v, want %v", s.log, want)
	}
	if s.applied == nil || s.applied.ID != 7 || s.applied.Plan.TTL != core.CacheTTLLong {
		t.Fatalf("apply got %+v", s.applied)
	}
	if done == nil {
		t.Fatal("done is nil")
	}
	last := core.Attempt{Target: core.Target{Vendor: "fake-a"}, Latency: time.Second}
	done(last)
	if want := []string{"fingerprint", "source", "apply", "hold", "release", "record"}; !slices.Equal(s.log, want) {
		t.Fatalf("steps %v, want %v", s.log, want)
	}
	if s.recorded.planID != 7 || s.recorded.fp != s.fp || s.recorded.last.Target.Vendor != "fake-a" || s.recorded.last.Latency != time.Second {
		t.Fatalf("recorded %+v", s.recorded)
	}
}

func TestChainNoPlan(t *testing.T) {
	s := &steps{fp: &core.Fingerprint{CallID: "c1"}}
	planID, done := s.chain().Plan(context.Background(), chatIn, &core.Request{}, &core.RouteHints{})
	if planID != 0 || done == nil {
		t.Fatalf("plan id %d, done nil %v", planID, done == nil)
	}
	done(core.Attempt{})
	if want := []string{"fingerprint", "source", "hold", "release", "record"}; !slices.Equal(s.log, want) {
		t.Fatalf("steps %v, want %v", s.log, want)
	}
	if s.recorded.planID != 0 || s.recorded.fp != s.fp {
		t.Fatalf("recorded %+v", s.recorded)
	}
}

func TestChainNotChat(t *testing.T) {
	for _, c := range []struct {
		name string
		in   core.PlanInput
		req  *core.Request
	}{
		{"no request", chatIn, nil},
		{"no resolved config", core.PlanInput{CallID: "c1", Project: "demo"}, &core.Request{}},
	} {
		s := &steps{plan: &core.CachePlanRecord{ID: 7}}
		planID, done := s.chain().Plan(context.Background(), c.in, c.req, &core.RouteHints{})
		if planID != 0 || done != nil || len(s.log) != 0 {
			t.Errorf("%s: plan id %d, done nil %v, steps %v", c.name, planID, done == nil, s.log)
		}
	}
}

func TestNoOpChain(t *testing.T) {
	c := promptcache.Chain{Fingerprint: promptcache.NoFingerprint{}, Source: promptcache.NoSource{}, Apply: promptcache.NoApply{},
		Hold: promptcache.NoHold{}, Record: promptcache.NoRecord{}}
	temp := 0.5
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}},
		Temperature: &temp}
	h := &core.RouteHints{SessionID: "s1"}
	planID, done := c.Plan(context.Background(), chatIn, req, h)
	if planID != 0 || done == nil {
		t.Fatalf("plan id %d, done nil %v", planID, done == nil)
	}
	done(core.Attempt{})
	if req.PromptCacheKey != "" || req.Messages[0].Content[0].Cache != nil || h.SessionID != "s1" || h.CacheKey != "" {
		t.Fatalf("the no-op chain changed the call: %+v %+v", req, h)
	}
	if claimed, err := (promptcache.NoAlerter{}).Raise(context.Background(), nil, core.CacheAlert{Type: core.AlertTierChanged}); claimed || err != nil {
		t.Fatalf("NoAlerter.Raise: claimed %v, %v; want nothing claimed", claimed, err)
	}
}
