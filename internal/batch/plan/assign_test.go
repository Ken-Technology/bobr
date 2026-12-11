// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// usdRows are n rows of 1,000,000 input tokens and no output: a row costs its target's Input price in USD.
func usdRows(n int) []core.PlanRow {
	rows := rowsOf(0, n)
	for i := range rows {
		rows[i].EstInputTokens, rows[i].EstOutputTokens = 1_000_000, 0
	}
	return rows
}

// Expected cost is (1 - f) x p_t + f x p_next, p_next the cheapest other feasible candidate.
func TestPlanExpectedCost(t *testing.T) {
	a := batchTarget("fake-a", 0, core.Price{Input: 0.4})
	a.Stats.RowFailRate = 0.5
	b := fastTarget("fake-b", core.LaneSync, 1, core.Price{Input: 1.0})
	c := batchTarget("fake-c", 1, core.Price{Input: 0.6})

	// A at 0.4 failing half its rows, with B at 1.0 next, costs 0.7, and still beats B. An infeasible C is
	// no one's next.
	cands := []*candidate{{t: a, usd: 0.4, feasible: true}, {t: b, usd: 1.0, feasible: true}, {t: c, usd: 0.6}}
	setCosts(cands)
	if !near(cands[0].cost, 0.7) || !near(cands[1].cost, 1.0) || !near(cands[2].cost, 0.6) {
		t.Fatalf("costs %v %v %v", cands[0].cost, cands[1].cost, cands[2].cost)
	}
	p := Planner{}.Plan(input(0, nil, "", usdRows(1), []core.PlanTarget{a, b}))
	checkPlacement(t, p, map[string]int{"fake-a@batch": 1}, nil)

	// A failing 70% of its rows (0.3 x 0.4 + 0.7 x 0.6 = 0.54) loses to C at 0.6 failing half
	// (0.5 x 0.6 + 0.5 x 0.4 = 0.5).
	a.Stats.RowFailRate, c.Stats.RowFailRate = 0.7, 0.5
	cands = []*candidate{{t: a, usd: 0.4, feasible: true}, {t: c, usd: 0.6, feasible: true}}
	setCosts(cands)
	if !near(cands[0].cost, 0.54) || !near(cands[1].cost, 0.5) {
		t.Fatalf("costs %v %v", cands[0].cost, cands[1].cost)
	}
	p = Planner{}.Plan(input(0, nil, "", usdRows(1), []core.PlanTarget{a, c}))
	checkPlacement(t, p, map[string]int{"fake-c@batch": 1}, nil)

	// Two batch targets at one price, the first failing 5% of its rows: equal in cost, so the lower tier wins.
	ts := demoTargets("batch")
	ts[0].Stats.RowFailRate = 0.05
	cands = []*candidate{{t: ts[0], usd: 1, feasible: true}, {t: ts[1], usd: 1, feasible: true}}
	setCosts(cands)
	if !equalCost(cands[0].cost, cands[1].cost) {
		t.Fatalf("costs %v %v", cands[0].cost, cands[1].cost)
	}
	p = Planner{}.Plan(input(24*time.Hour, nil, "", rowsOf(0, 100), ts))
	checkPlacement(t, p, map[string]int{"fake-a@batch": 100}, nil)

	// A flex target's busy rate counts as its failure rate; sync never fails.
	f := fastTarget("fake-a", core.LaneFlex, 0, halfPrice)
	f.Stats.FlexBusyRate = 0.25
	s := fastTarget("fake-a", core.LaneSync, 0, modelPrice)
	s.Stats.RowFailRate = 0.9
	if failRate(f) != 0.25 || failRate(s) != 0 {
		t.Fatalf("fail rates %v %v", failRate(f), failRate(s))
	}
}

// Two equal targets in one tier and lane with weights 3 and 1 split rows 3:1, and a re-plan of some of the
// rows puts each on the target it had.
func TestPlanWeightedSplit(t *testing.T) {
	a, b := batchTarget("fake-a", 0, halfPrice), batchTarget("fake-b", 0, halfPrice)
	a.Weight, b.Weight = 3, 1
	targets := []core.PlanTarget{a, b}
	rows := rowsOf(0, 10_000)
	where := func(p core.BatchPlan) map[int64]string {
		out := map[int64]string{}
		for _, as := range p.Assignments {
			for _, s := range as.Rows {
				out[s] = as.Target.String()
			}
		}
		return out
	}
	first := where(Planner{}.Plan(input(0, nil, "", rows, targets)))
	onA := 0
	for _, v := range first {
		if v == "fake-a@batch" {
			onA++
		}
	}
	if share := float64(onA) / 10_000; math.Abs(share-0.75) > 0.02 {
		t.Fatalf("fake-a has %.4f of the rows, want 0.75", share)
	}
	again := where(Planner{}.Plan(input(0, nil, "", rows[:5_000], targets)))
	for s, v := range again {
		if first[s] != v {
			t.Fatalf("row %d moved from %s to %s", s, first[s], v)
		}
	}

	// A weight of 0 counts as 1.
	if score("fake-a@batch", "row", 0) != score("fake-a@batch", "row", 1) {
		t.Fatal("weight 0")
	}
	if s := score("fake-a@batch", "row", 3); math.IsInf(s, 0) || math.IsNaN(s) || s < 0 {
		t.Fatalf("score %v", s)
	}
}

// A target takes rows up to its capacity, the rest go to the next target, and the full one is noted.
func TestPlanCapacity(t *testing.T) {
	// 3 hours, never: B = 180 - 9 - 60 = 111 minutes, so waves 0 and 1 fit; 2 chunks of 100 rows in each.
	a, b := batchTarget("fake-a", 0, halfPrice), batchTarget("fake-b", 1, halfPrice)
	a.Capacity.FreeSlots, a.Capacity.MaxActive, a.Capacity.MaxRows = 2, 2, 100
	for _, t := range []*core.PlanTarget{&a, &b} {
		t.Stats.TurnaroundS, t.Stats.TurnaroundP50S = 3600, 3600
	}
	p := Planner{}.Plan(input(3*time.Hour, lanes("batch"), "", rowsOf(0, 1000), []core.PlanTarget{a, b}))
	checkPlacement(t, p, map[string]int{"fake-a@batch": 400, "fake-b@batch": 600}, map[string]int{"no_capacity fake-a@batch": 600})
	var finishes []time.Duration
	for _, as := range p.Assignments {
		if as.Target.Vendor == "fake-a" {
			finishes = append(finishes, as.EstFinish.Sub(now))
		}
	}
	if !slices.Equal(finishes, []time.Duration{time.Hour, time.Hour, 2 * time.Hour, 2 * time.Hour}) {
		t.Fatalf("fake-a chunks finish %v", finishes)
	}

	// No free slot now and only wave 0 in time (70 minutes, never: B = 6.5 minutes): fake-a cannot take a row.
	a.Capacity.FreeSlots = 0
	p = Planner{}.Plan(input(70*time.Minute, lanes("batch"), "", rowsOf(0, 50), []core.PlanTarget{a, b}))
	checkPlacement(t, p, map[string]int{"fake-b@batch": 50}, map[string]int{"no_capacity fake-a@batch": 50})

	// 140 s on sync: fake-a takes 144 rows, the rest spill to fake-b.
	sync := lanes("sync")
	p = Planner{}.Plan(input(140*time.Second, sync, "", rowsOf(0, 200), demoTargets(sync...)))
	checkPlacement(t, p, map[string]int{"fake-a@sync": 144, "fake-b@sync": 56}, map[string]int{"no_capacity fake-a@sync": 56})

	// When nothing has room the rest are at risk on the fastest candidate: fake-b at 200 rows a minute finishes
	// its 456 in 156.8 s, fake-a would take 207.5 s for 300.
	ts := demoTargets(sync...)
	ts[1].Capacity.RowsPerMinute = 200
	p = Planner{}.Plan(input(140*time.Second, sync, core.EscalateAuto, rowsOf(0, 600), ts))
	checkPlacement(t, p, map[string]int{"fake-a@sync": 144, "fake-b@sync": 300, "fake-b@sync at_risk": 156},
		map[string]int{"no_capacity fake-a@sync": 456, "no_capacity fake-b@sync": 156})
	if p.AtRisk != 156 || p.Rows != 600 {
		t.Fatalf("rows %d at risk %d", p.Rows, p.AtRisk)
	}

	// The at-risk finish counts the rows a target already has in the plan. fake-a (400 rows a minute, p95 20 s)
	// takes its 600 in 90 s and would finish 100 more at 125 s; fake-b (1,200 a minute, p95 115 s) can take none
	// in time but would finish the 100 alone at 120 s, so they go to fake-b. Counting only the 100, fake-a's 35 s
	// would win.
	ts = demoTargets(sync...)
	ts[0].Capacity.RowsPerMinute = 400
	ts[1].Capacity.RowsPerMinute, ts[1].Stats.LatencyP95MS = 1_200, 115_000
	p = Planner{}.Plan(input(140*time.Second, sync, core.EscalateAuto, rowsOf(0, 700), ts))
	checkPlacement(t, p, map[string]int{"fake-a@sync": 600, "fake-b@sync at_risk": 100},
		map[string]int{"no_capacity fake-a@sync": 100, "no_capacity fake-b@sync": 700})
}

// QueuedTokens closes wave 0 once its chunks would pass the budget; -1 sets no cap.
func TestPlanQueuedTokens(t *testing.T) {
	a := batchTarget("fake-a", 0, halfPrice)
	a.Capacity = core.Capacity{FreeSlots: 5, MaxActive: 5, MaxRows: 10, QueuedTokens: 2_500} // 25 rows of 100 tokens
	chunks := func(p core.BatchPlan) (sizes []int, finishes []time.Duration) {
		for _, as := range p.Assignments {
			sizes = append(sizes, len(as.Rows))
			finishes = append(finishes, as.EstFinish.Sub(now))
		}
		return sizes, finishes
	}
	m, m2 := time.Minute, 2*time.Minute
	sizes, finishes := chunks(Planner{}.Plan(input(0, nil, "", rowsOf(0, 60), []core.PlanTarget{a})))
	if !slices.Equal(sizes, []int{10, 10, 5, 10, 10, 10, 5}) || !slices.Equal(finishes, []time.Duration{m, m, m, m2, m2, m2, m2}) {
		t.Fatalf("with a budget: sizes %v finishes %v", sizes, finishes)
	}

	a.Capacity.QueuedTokens = -1
	sizes, finishes = chunks(Planner{}.Plan(input(0, nil, "", rowsOf(0, 60), []core.PlanTarget{a})))
	if !slices.Equal(sizes, []int{10, 10, 10, 10, 10, 10}) || !slices.Equal(finishes, []time.Duration{m, m, m, m, m, m2}) {
		t.Fatalf("no cap: sizes %v finishes %v", sizes, finishes)
	}

	// With only wave 0 in time (100 s: B = 10 s), the budget is the capacity: 25 rows, the rest at risk.
	a.Capacity.QueuedTokens = 2_500
	p := Planner{}.Plan(input(100*time.Second, nil, "", rowsOf(0, 60), []core.PlanTarget{a}))
	checkPlacement(t, p, map[string]int{"fake-a@batch": 25, "fake-a@batch at_risk": 35}, map[string]int{"no_capacity fake-a@batch": 35})

	// The budget is per vendor model: two vendor models of one vendor each enqueue 20 rows (2,000 tokens) in wave 0,
	// though together they pass 2,500.
	b := a
	b.Key.VendorModel = "large-1"
	in := input(0, nil, "", rowsOf(0, 20), []core.PlanTarget{a})
	in.Groups = append(in.Groups, core.PlanGroup{Model: "large-1", Rows: rowsOf(20, 20), Targets: []core.PlanTarget{b}})
	sizes, finishes = chunks(Planner{}.Plan(in))
	if !slices.Equal(sizes, []int{10, 10, 10, 10}) || !slices.Equal(finishes, []time.Duration{m, m, m, m}) {
		t.Fatalf("two vendor models: sizes %v finishes %v", sizes, finishes)
	}
}

// The notes: lane_not_allowed, excluded with the excluding rows, privacy_unmet copied from its group, one note
// per (target, code) with the rows summed, sorted by target then code; unpriced_lane with the rows placed on an
// unpriced target, whose price is the model's, so the plan shows no saving.
func TestPlanNotes(t *testing.T) {
	in := core.BatchPlanInput{Now: now, Deadline: now.Add(24 * time.Hour), Lanes: lanes("batch", "sync"), Groups: []core.PlanGroup{
		{Tenant: "t1", Model: "small-1", Rows: append(rowsOf(0, 20), rowsOf(20, 10, "fake-a@batch")...), Targets: demoTargets()},
		{Tenant: "t2", Model: "small-1", Rows: rowsOf(30, 5), Targets: demoTargets("sync"),
			Notes: []core.PlanNote{{Code: "privacy_unmet", Rows: 5, Detail: "sync only"}}},
		{Tenant: "t3", Model: "small-1", Rows: rowsOf(35, 7), Targets: demoTargets()},
	}}
	p := Planner{}.Plan(in)
	checkPlacement(t, p, map[string]int{"fake-a@batch": 27, "fake-b@batch": 10, "fake-a@sync": 5},
		map[string]int{"privacy_unmet": 5, "excluded fake-a@batch": 10, "lane_not_allowed fake-a@flex": 37})
	var order []string
	for _, n := range p.Notes {
		order = append(order, n.Code)
	}
	if !slices.Equal(order, []string{"privacy_unmet", "excluded", "lane_not_allowed"}) {
		t.Fatalf("note order %v", order)
	}
	if p.Notes[0].Target != nil || p.Notes[0].Detail != "sync only" {
		t.Fatalf("privacy note %+v", p.Notes[0])
	}

	c := batchTarget("fake-c", 0, modelPrice)
	c.Unpriced = true
	p = Planner{}.Plan(input(24*time.Hour, nil, "", rowsOf(0, 40),
		[]core.PlanTarget{c, fastTarget("fake-a", core.LaneSync, 0, modelPrice)}))
	checkPlacement(t, p, map[string]int{"fake-c@batch": 40}, map[string]int{"unpriced_lane fake-c@batch": 40})
	if p.EstUSD == 0 || p.EstUSD != p.SyncEquivalentUSD {
		t.Fatalf("est %v, sync equivalent %v", p.EstUSD, p.SyncEquivalentUSD)
	}

	// A group with no sync target counts its own price as the sync equivalent: no saving is invented.
	p = Planner{}.Plan(input(24*time.Hour, nil, "", rowsOf(0, 40), demoTargets("batch")))
	if p.EstUSD == 0 || p.EstUSD != p.SyncEquivalentUSD {
		t.Fatalf("no sync target: est %v, sync equivalent %v", p.EstUSD, p.SyncEquivalentUSD)
	}
}

func TestEqualCost(t *testing.T) {
	for _, c := range []struct {
		a, b float64
		want bool
	}{
		{1, 1, true}, {0, 0, true}, {1, 1 + 1e-10, true}, {1, 1 + 1e-8, false}, {0.0178, 0.0178 * (1 + 5e-10), true}, {0, 1e-20, false},
	} {
		if got := equalCost(c.a, c.b); got != c.want {
			t.Errorf("equalCost(%v, %v) = %v", c.a, c.b, got)
		}
	}
}

// A target's entry max_tokens caps the output a row is priced at there: a row estimated at 5,000 output tokens
// costs at most the entry's 2,000 at it, so a target dearer per token can still be the cheaper one.
func TestPlanEntryMaxTokensPrice(t *testing.T) {
	a := batchTarget("fake-a", 0, core.Price{Output: 1.0})
	a.MaxTokens = 2000
	b := batchTarget("fake-b", 0, core.Price{Output: 0.6})
	rows := rowsOf(0, 1)
	rows[0].EstInputTokens, rows[0].EstOutputTokens = 0, 5000
	if pa, pb := price(a, rows[0]), price(b, rows[0]); !near(pa, 0.002) || !near(pb, 0.003) {
		t.Fatalf("prices %v and %v, want 0.002 (2,000 x 1.0) and 0.003 (5,000 x 0.6)", pa, pb)
	}
	p := Planner{}.Plan(input(0, nil, "", rows, []core.PlanTarget{a, b}))
	checkPlacement(t, p, map[string]int{"fake-a@batch": 1}, nil)
	if !near(p.EstUSD, 0.002) {
		t.Fatalf("plan est %v, want 0.002", p.EstUSD)
	}
}
