// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// sizesOf is each assignment's row count.
func sizesOf(p core.BatchPlan) []int {
	var out []int
	for _, a := range p.Assignments {
		out = append(out, len(a.Rows))
	}
	return out
}

func TestChunks(t *testing.T) {
	batchOnly := lanes("batch")

	t.Run("MaxRows and MaxBytes", func(t *testing.T) {
		a := batchTarget("fake-a", 0, halfPrice)
		a.Capacity.MaxRows, a.Capacity.MaxBytes = 4, 1_000
		// 400-byte rows: two to a chunk under 1,000 bytes.
		p := Planner{}.Plan(input(0, batchOnly, "", rowsOf(0, 5), []core.PlanTarget{a}))
		if got := sizesOf(p); !slices.Equal(got, []int{2, 2, 1}) {
			t.Fatalf("byte cut %v", got)
		}
		if p.Assignments[0].Bytes != 800 || p.Assignments[2].Bytes != 400 || !slices.Equal(p.Assignments[1].Rows, []int64{2, 3}) {
			t.Fatalf("chunks %+v", p.Assignments)
		}
		// A row over MaxBytes on its own is a chunk of one.
		p = Planner{}.Plan(input(0, batchOnly, "", sizedRows(0, 2, 4_000), []core.PlanTarget{a}))
		if got := sizesOf(p); !slices.Equal(got, []int{1, 1}) {
			t.Fatalf("big rows %v", got)
		}
		a.Capacity.MaxBytes = 0
		p = Planner{}.Plan(input(0, batchOnly, "", rowsOf(0, 9), []core.PlanTarget{a}))
		if got := sizesOf(p); !slices.Equal(got, []int{4, 4, 1}) {
			t.Fatalf("row cut %v", got)
		}
	})

	t.Run("waves", func(t *testing.T) {
		a := batchTarget("fake-a", 0, halfPrice)
		a.Capacity.FreeSlots, a.Capacity.MaxActive, a.Capacity.MaxRows = 1, 2, 1
		a.Stats.TurnaroundS, a.Stats.TurnaroundP50S = 600, 300
		finishes := func(p core.BatchPlan) []time.Duration {
			var out []time.Duration
			for _, as := range p.Assignments {
				out = append(out, as.EstFinish.Sub(now))
			}
			return out
		}
		// Waves 0, 1, 1, 2, 2: now + wave x 5 min + 10 min.
		p := Planner{}.Plan(input(0, batchOnly, "", rowsOf(0, 5), []core.PlanTarget{a}))
		m := time.Minute
		if got := finishes(p); !slices.Equal(got, []time.Duration{10 * m, 15 * m, 15 * m, 20 * m, 20 * m}) {
			t.Fatalf("finishes %v", got)
		}
		if p.Targets[0].EstFinish.Sub(now) != 20*m || !p.EstFinish.Equal(now.Add(20*m)) {
			t.Fatalf("totals %+v", p.Targets[0])
		}
		// No free slot now: the first chunk is wave 1.
		a.Capacity.FreeSlots = 0
		p = Planner{}.Plan(input(0, batchOnly, "", rowsOf(0, 3), []core.PlanTarget{a}))
		if got := finishes(p); !slices.Equal(got, []time.Duration{15 * m, 15 * m, 20 * m}) {
			t.Fatalf("no free slot: finishes %v", got)
		}
		// Two groups share the vendor's slots.
		a.Capacity.FreeSlots = 1
		in := input(0, batchOnly, "", rowsOf(0, 1), []core.PlanTarget{a})
		in.Groups = append(in.Groups, core.PlanGroup{Tenant: "t2", Model: "small-1", Rows: rowsOf(1, 1), Targets: []core.PlanTarget{a}})
		if got := finishes(Planner{}.Plan(in)); !slices.Equal(got, []time.Duration{10 * m, 15 * m}) {
			t.Fatalf("two groups: finishes %v", got)
		}
		// Two vendor models of one vendor share its slots too: max_active counts the vendor's batches, whatever
		// their model. With StartNow only the one free slot's chunk is planned.
		b := a
		b.Key.VendorModel = "large-1"
		in = input(0, batchOnly, "", rowsOf(0, 1), []core.PlanTarget{a})
		in.Groups = append(in.Groups, core.PlanGroup{Tenant: "t2", Model: "large-1", Rows: rowsOf(1, 1), Targets: []core.PlanTarget{b}})
		if got := finishes(Planner{}.Plan(in)); !slices.Equal(got, []time.Duration{10 * m, 15 * m}) {
			t.Fatalf("two vendor models: finishes %v", got)
		}
		if p := (Planner{StartNow: true}).Plan(in); len(p.Assignments) != 1 || p.Assignments[0].Target != a.Key {
			t.Fatalf("two vendor models, start now: %+v", p.Assignments)
		}
	})

	t.Run("sync runs of 1,000", func(t *testing.T) {
		sync := lanes("sync")
		ts := demoTargets(sync...)
		p := Planner{}.Plan(input(0, sync, "", rowsOf(0, 2_500), ts))
		if got := sizesOf(p); !slices.Equal(got, []int{1_000, 1_000, 500}) {
			t.Fatalf("sizes %v", got)
		}
		for i, n := range []int{1_000, 2_000, 2_500} {
			if want := now.Add(FastTime(ts[0], n)); !p.Assignments[i].EstFinish.Equal(want) {
				t.Fatalf("chunk %d finishes %v, want %v", i, p.Assignments[i].EstFinish, want)
			}
		}
		if p.Assignments[2].Rows[0] != 2_000 || p.Assignments[2].Rows[499] != 2_499 {
			t.Fatalf("last chunk %v...", p.Assignments[2].Rows[:3])
		}
	})

	t.Run("at-risk rows in their own chunks", func(t *testing.T) {
		// 2 hours, never: B = 120 - 6 - 60 = 54 minutes, so wave 0 only: one chunk of 10 rows. The other 15 are at
		// risk on the same target, in waves 1 and 2.
		a := batchTarget("fake-a", 0, halfPrice)
		a.Capacity.FreeSlots, a.Capacity.MaxActive, a.Capacity.MaxRows = 1, 1, 10
		a.Stats.TurnaroundS, a.Stats.TurnaroundP50S = 3600, 3600
		p := Planner{}.Plan(input(2*time.Hour, batchOnly, "", rowsOf(0, 25), []core.PlanTarget{a}))
		if got := sizesOf(p); !slices.Equal(got, []int{10, 10, 5}) {
			t.Fatalf("sizes %v", got)
		}
		risk := []bool{p.Assignments[0].AtRisk, p.Assignments[1].AtRisk, p.Assignments[2].AtRisk}
		if !slices.Equal(risk, []bool{false, true, true}) || p.AtRisk != 15 || p.Rows != 25 {
			t.Fatalf("at risk %v, plan %d of %d", risk, p.AtRisk, p.Rows)
		}
		tot := p.Targets
		if len(tot) != 1 || tot[0].Rows != 25 || tot[0].AtRisk != 15 || !tot[0].EstFinish.Equal(now.Add(3*time.Hour)) ||
			tot[0].StatsSource != "prior" || tot[0].Target != a.Key {
			t.Fatalf("totals %+v", tot)
		}
	})

	t.Run("totals per target", func(t *testing.T) {
		rows := append(rowsOf(0, 30), rowsOf(30, 20, "fake-a@batch")...)
		p := Planner{}.Plan(input(24*time.Hour, lanes("batch", "sync"), "", rows, demoTargets("batch", "sync")))
		if len(p.Targets) != 2 {
			t.Fatalf("totals %+v", p.Targets)
		}
		sum := 0.0
		for i, want := range []struct {
			key  string
			rows int
		}{{"fake-a@batch", 30}, {"fake-b@batch", 20}} {
			tot := p.Targets[i]
			if tot.Target.String() != want.key || tot.Rows != want.rows || tot.AtRisk != 0 || !tot.EstFinish.Equal(now.Add(time.Minute)) ||
				!near(tot.EstUSD, rowsUSD(core.PlanTarget{Price: halfPrice}, rowsOf(0, want.rows))) {
				t.Fatalf("total %d %+v", i, tot)
			}
			sum += tot.EstUSD
		}
		if !near(sum, p.EstUSD) {
			t.Fatalf("totals %v, plan %v", sum, p.EstUSD)
		}
		a := p.Assignments[0]
		if a.Model != "small-1" || a.Tier != 0 || a.Bytes != 30*400 {
			t.Fatalf("assignment %+v", a)
		}
	})
}

// With StartNow the plan holds only the vendor batches that can start now: wave 0. The rows of later waves are in
// no assignment, so they stay queued for a later tick; sync and flex chunks are all kept.
func TestPlanStartNow(t *testing.T) {
	a, b := batchTarget("fake-a", 0, halfPrice), batchTarget("fake-b", 1, halfPrice)
	a.Capacity.FreeSlots, a.Capacity.MaxActive, a.Capacity.MaxRows = 2, 2, 100
	for _, t := range []*core.PlanTarget{&a, &b} {
		t.Stats.TurnaroundS, t.Stats.TurnaroundP50S = 3600, 3600
	}
	in := input(3*time.Hour, lanes("batch"), "", rowsOf(0, 1000), []core.PlanTarget{a, b})
	full, started := Planner{}.Plan(in), Planner{StartNow: true}.Plan(in)
	checkPlacement(t, full, map[string]int{"fake-a@batch": 400, "fake-b@batch": 600}, nil)
	checkPlacement(t, started, map[string]int{"fake-a@batch": 200, "fake-b@batch": 600}, nil)
	if started.Rows != 800 || len(started.Assignments) != 3 || !slices.Equal(started.Assignments[1].Rows, seqs(100, 100)) {
		t.Fatalf("start now: %d rows in %d chunks", started.Rows, len(started.Assignments))
	}
	for _, as := range started.Assignments {
		if !as.EstFinish.Equal(now.Add(time.Hour)) {
			t.Fatalf("a chunk of a later wave: %+v", as)
		}
	}
	// No free slot: nothing on batch starts now.
	a.Capacity.FreeSlots, b.Capacity.FreeSlots = 0, 0
	p := Planner{StartNow: true}.Plan(input(3*time.Hour, lanes("batch"), "", rowsOf(0, 10), []core.PlanTarget{a, b}))
	if len(p.Assignments) != 0 || p.Rows != 0 {
		t.Fatalf("no free slot: %+v", p.Assignments)
	}
	sync := lanes("sync")
	p = Planner{StartNow: true}.Plan(input(0, sync, "", rowsOf(0, 2_500), demoTargets(sync...)))
	if got := sizesOf(p); !slices.Equal(got, []int{1_000, 1_000, 500}) {
		t.Fatalf("sync %v", got)
	}
}
