// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// planNow is the clock of the planner tests: half past noon.
var planNow = time.Date(2026, 11, 24, 12, 30, 0, 0, time.UTC)

func planAt(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestPlanRollup(t *testing.T) {
	q := core.QuerySpec{Measures: []string{"calls", "cost_usd", "latency_p95_ms"}, By: []string{"operation"},
		Since: planAt("2026-09-25T00:00:00Z"), Until: planAt("2026-11-24T12:00:00Z")}
	p := PlanWindow(q, q.Since, q.Until, planNow)
	if p.Source != SourceRollup || !p.RollupSince.Equal(q.Since) || !p.RollupUntil.Equal(q.Until) || !p.Since.Equal(q.Since) ||
		!p.Until.Equal(q.Until) {
		t.Fatalf("plan %+v, want rollup over the whole window", p)
	}
	// Each interval of an hour or more reads the rollup too.
	for _, interval := range core.Intervals {
		q.Interval = interval
		if p := PlanWindow(q, q.Since, q.Until, planNow); p.Source != SourceRollup {
			t.Errorf("interval %s: %s, want rollup", interval, p.Source)
		}
	}
}

func TestPlanMixed(t *testing.T) {
	q := core.QuerySpec{Measures: []string{"calls", "cost_usd", "latency_p95_ms"}, By: []string{"operation"},
		Since: planAt("2026-09-25T00:20:00Z"), Until: planNow}
	p := PlanWindow(q, q.Since, q.Until, planNow)
	if p.Source != SourceMixed || !p.RollupSince.Equal(planAt("2026-09-25T01:00:00Z")) ||
		!p.RollupUntil.Equal(planAt("2026-11-24T12:00:00Z")) {
		t.Fatalf("plan %+v, want mixed with edges [00:20, 01:00) and [12:00, 12:30)", p)
	}
	// An until in the future still reads raw from the start of the current hour.
	p = PlanWindow(q, q.Since, planAt("2026-11-24T15:00:00Z"), planNow)
	if p.Source != SourceMixed || !p.RollupUntil.Equal(planAt("2026-11-24T12:00:00Z")) {
		t.Fatalf("until in the future: %+v", p)
	}
}

func TestPlanRaw(t *testing.T) {
	since, until := planAt("2026-11-20T00:00:00Z"), planAt("2026-11-24T12:00:00Z")
	base := core.QuerySpec{Measures: []string{"calls", "cost_usd"}, By: []string{"operation"}}
	for _, c := range []struct {
		name         string
		edit         func(*core.QuerySpec)
		since, until time.Time
	}{
		{"raw true", func(q *core.QuerySpec) { q.Raw = true }, since, until},
		{"by tenant", func(q *core.QuerySpec) { q.By = []string{"tenant"} }, since, until},
		{"by attempt", func(q *core.QuerySpec) { q.By = []string{"attempt"} }, since, until},
		{"where tenant", func(q *core.QuerySpec) { q.Where = "tenant:t1" }, since, until},
		{"where cost", func(q *core.QuerySpec) { q.Where = "cost:>0.01" }, since, until},
		{"where run", func(q *core.QuerySpec) { q.Where = "run:r1" }, since, until},
		{"a bad where", func(q *core.QuerySpec) { q.Where = "nope:1" }, since, until},
		{"cache_savings_usd", func(q *core.QuerySpec) { q.Measures = []string{"cache_savings_usd"} }, since, until},
		{"call_latency_p95_ms", func(q *core.QuerySpec) { q.Measures = []string{"call_latency_p95_ms"}; q.Grain = core.GrainCalls }, since, until},
		{"calls by vendor", func(q *core.QuerySpec) { q.Measures = []string{"calls"}; q.By = []string{"vendor"} }, since, until},
		{"calls where status", func(q *core.QuerySpec) { q.Measures = []string{"calls"}; q.Where = "status:error" }, since, until},
		{"unpriced_calls where status", func(q *core.QuerySpec) {
			q.Measures, q.By, q.Where = []string{"unpriced_calls"}, nil, "status:error"
		}, since, until},
		{"calls-grain cost by vendor", func(q *core.QuerySpec) {
			q.Grain, q.Measures, q.By = core.GrainCalls, []string{"cost_usd"}, []string{"vendor"}
		}, since, until},
		{"a bad interval", func(q *core.QuerySpec) { q.Interval = "minute" }, since, until},
		{"inside the current hour", func(*core.QuerySpec) {}, planAt("2026-11-24T12:05:00Z"), planNow},
		{"no whole hour", func(*core.QuerySpec) {}, planAt("2026-11-24T10:05:00Z"), planAt("2026-11-24T10:55:00Z")},
		{"compare with the earlier window inside no hour", func(q *core.QuerySpec) { q.Compare = "previous" },
			planAt("2026-11-24T10:50:00Z"), planAt("2026-11-24T12:20:00Z")},
		{"compare by hour with a shift of part of an hour", func(q *core.QuerySpec) { q.Compare, q.Interval = "previous", "day" },
			planAt("2026-11-20T00:20:00Z"), planAt("2026-11-24T12:00:00Z")},
	} {
		q := base
		q.Since, q.Until = c.since, c.until
		c.edit(&q)
		if p := PlanWindow(q, q.Since, q.Until, planNow); p.Source != SourceRaw || !p.RollupSince.IsZero() {
			t.Errorf("%s: %+v, want raw", c.name, p)
		}
	}
	// The call-level keys keep the whole-call measures on the rollup.
	q := base
	q.Since, q.Until, q.Measures, q.By, q.Where = since, until, []string{"calls", "unpriced_calls"}, []string{"operation", "payer"}, "tagged:true trusted:true"
	if p := PlanWindow(q, since, until, planNow); p.Source != SourceRollup {
		t.Errorf("calls by operation and payer where tagged and trusted: %s, want rollup", p.Source)
	}
	// A compare whose windows both hold whole hours reads the rollup, the earlier window too.
	q = base
	q.Since, q.Until, q.Compare, q.Interval = since, until, "week", "day"
	cs, cu, _ := compareWindow(q.Compare, since, until)
	if p, prev := PlanWindow(q, since, until, planNow), PlanWindow(q, cs, cu, planNow); p.Source != SourceRollup || prev.Source != SourceRollup {
		t.Errorf("compare week: %s and %s, want rollup", p.Source, prev.Source)
	}
}

func TestPlanCallsGrain(t *testing.T) {
	q := core.QuerySpec{Grain: core.GrainCalls, Measures: []string{"error_rate", "calls", "failed_calls", "fallback_rate"},
		By: []string{"vendor"}, Where: "status:ok,error", Since: planAt("2026-11-20T00:00:00Z"), Until: planAt("2026-11-24T12:00:00Z")}
	if p := PlanWindow(q, q.Since, q.Until, planNow); p.Source != SourceRollup {
		t.Fatalf("error_rate by vendor at the calls grain: %+v, want rollup", p)
	}
	// Grain left out: error_rate reads calls, and so does the plan.
	q.Grain = ""
	if p := PlanWindow(q, q.Since, q.Until, planNow); p.Source != SourceRollup {
		t.Fatalf("no grain: %+v, want rollup", p)
	}
}
