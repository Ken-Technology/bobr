// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

var now = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

// The demo model small-1: tier 0 is fake-a sync at the model's price and fake-a flex and batch at half of it;
// tier 1 is fake-b sync at the model's price and fake-b batch at half.
var (
	modelPrice = core.Price{Input: 1, Output: 4}
	halfPrice  = core.Price{Input: 0.5, Output: 2}
)

func tk(vendor, lane string) core.TargetKey {
	return core.TargetKey{Vendor: vendor, VendorModel: "small-1", Lane: lane}
}

// batchTarget is a batch target with the demo priors: expected_minutes 1 and cancel_minutes 1, max_active 20.
func batchTarget(vendor string, tier int, p core.Price) core.PlanTarget {
	return core.PlanTarget{Key: tk(vendor, core.LaneBatch), Tier: tier, Weight: 1, Price: p,
		Capacity: core.Capacity{FreeSlots: 20, MaxActive: 20, MaxRows: 50_000, MaxBytes: 200 << 20, QueuedTokens: -1},
		Stats:    core.TargetStats{Source: "prior", TurnaroundS: 60, TurnaroundP50S: 60, TurnaroundP95S: 60, CancelS: 60}}
}

// fastTarget is a sync or flex target with the priors (sync 5 s p50 and 20 s p95, flex twice that) and
// RowsPerMinute 0, so its rate comes from its p50: 96 rows a minute on sync, 48 on flex.
func fastTarget(vendor, lane string, tier int, p core.Price) core.PlanTarget {
	st := core.TargetStats{Source: "prior", LatencyP50MS: 5_000, LatencyP95MS: 20_000}
	if lane == core.LaneFlex {
		st.LatencyP50MS, st.LatencyP95MS = 10_000, 40_000
	}
	return core.PlanTarget{Key: tk(vendor, lane), Tier: tier, Weight: 1, Price: p, Stats: st}
}

// demoTargets are the demo model's targets on lanes (all three when none), in the planner's input order: batch,
// then flex, then sync, each in tier order.
func demoTargets(lanes ...string) []core.PlanTarget {
	all := []core.PlanTarget{
		batchTarget("fake-a", 0, halfPrice), batchTarget("fake-b", 1, halfPrice),
		fastTarget("fake-a", core.LaneFlex, 0, halfPrice),
		fastTarget("fake-a", core.LaneSync, 0, modelPrice), fastTarget("fake-b", core.LaneSync, 1, modelPrice),
	}
	if len(lanes) == 0 {
		return all
	}
	return slices.DeleteFunc(all, func(t core.PlanTarget) bool { return !slices.Contains(lanes, t.Key.Lane) })
}

// rowsOf are n rows from seq first, each 400 bytes (100 input tokens) and 64 output tokens, excluding excluded.
func rowsOf(first int64, n int, excluded ...string) []core.PlanRow {
	return sizedRows(first, n, 400, excluded...)
}

// sizedRows are n rows from seq first, each bytes bytes (bytes / 4 input tokens) and 64 output tokens.
func sizedRows(first int64, n int, bytes int64, excluded ...string) []core.PlanRow {
	out := make([]core.PlanRow, n)
	for i := range out {
		seq := first + int64(i)
		out[i] = core.PlanRow{Seq: seq, ID: fmt.Sprintf("0193a5c0-0000-7000-8000-%012d", seq), EstInputTokens: int(bytes / 4),
			EstOutputTokens: 64, Bytes: bytes, Excluded: excluded}
	}
	return out
}

// input is one group of the demo model with rows and targets, a deadline after now (0: none), lanes and escalate.
func input(deadline time.Duration, lanes []string, esc core.Escalate, rows []core.PlanRow, targets []core.PlanTarget) core.BatchPlanInput {
	in := core.BatchPlanInput{Now: now, Confidence: 0.95, Escalate: esc, Lanes: lanes,
		Groups: []core.PlanGroup{{Model: "small-1", Rows: rows, Targets: targets}}}
	if deadline != 0 {
		in.Deadline = now.Add(deadline)
	}
	return in
}

func lanes(l ...string) []string { return l }

// placed is each target's rows in the plan (vendor@lane), at-risk rows counted apart as "vendor@lane at_risk".
func placed(p core.BatchPlan) map[string]int {
	out := map[string]int{}
	for _, a := range p.Assignments {
		k := a.Target.String()
		if a.AtRisk {
			k += " at_risk"
		}
		out[k] += len(a.Rows)
	}
	return out
}

// noteMap is the plan's notes as "code vendor@lane" (or "code" with no target) -> rows.
func noteMap(p core.BatchPlan) map[string]int {
	out := map[string]int{}
	for _, n := range p.Notes {
		k := n.Code
		if n.Target != nil {
			k += " " + n.Target.String()
		}
		if _, dup := out[k]; dup {
			panic("two notes for " + k)
		}
		out[k] = n.Rows
	}
	return out
}

// checkPlacement fails unless the plan placed exactly want and noted exactly notes (nil: any notes).
func checkPlacement(t *testing.T, p core.BatchPlan, want map[string]int, notes map[string]int) {
	t.Helper()
	if got := placed(p); !maps.Equal(got, want) {
		t.Errorf("placed %v, want %v", got, want)
	}
	if notes != nil {
		if got := noteMap(p); !maps.Equal(got, notes) {
			t.Errorf("notes %v, want %v", got, notes)
		}
	}
}

// The worked example: 10,000 rows, batch turnaround 70 minutes at the confidence, sync and flex at 400 rows a
// minute, cancel 10 minutes. Margin 18 minutes and fast time 25 minutes over 6 hours: batch fits with room to
// escalate. Over 90 minutes it does not, so the rows go to flex when the job allows it, else sync; with never,
// 90 minutes fits batch (70 <= 90 - 4.5).
func TestPlanWorkedExample(t *testing.T) {
	targets := func(ls ...string) []core.PlanTarget {
		b := batchTarget("fake-a", 0, halfPrice)
		b.Stats = core.TargetStats{Source: "measured", Samples: 40, TurnaroundS: 70 * 60, TurnaroundP50S: 40 * 60, TurnaroundP95S: 70 * 60, CancelS: 10 * 60}
		f := fastTarget("fake-a", core.LaneFlex, 0, halfPrice)
		f.Capacity.RowsPerMinute = 400
		s := fastTarget("fake-a", core.LaneSync, 0, modelPrice)
		s.Capacity.RowsPerMinute = 400
		return slices.DeleteFunc([]core.PlanTarget{b, f, s}, func(t core.PlanTarget) bool {
			return len(ls) > 0 && !slices.Contains(ls, t.Key.Lane)
		})
	}
	rows := rowsOf(0, 10_000)
	cases := []struct {
		name     string
		deadline time.Duration
		lanes    []string
		esc      core.Escalate
		want     string
		tooSlow  bool
	}{
		{"6 hours auto", 6 * time.Hour, nil, core.EscalateAuto, "fake-a@batch", false},
		{"90 minutes auto with flex", 90 * time.Minute, nil, core.EscalateAuto, "fake-a@flex", true},
		{"90 minutes auto without flex", 90 * time.Minute, lanes("batch", "sync"), core.EscalateAuto, "fake-a@sync", true},
		{"90 minutes never", 90 * time.Minute, nil, core.EscalateNever, "fake-a@batch", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := Planner{}.Plan(input(c.deadline, c.lanes, c.esc, rows, targets(c.lanes...)))
			notes := map[string]int{}
			if c.tooSlow {
				notes["batch_too_slow fake-a@batch"] = 10_000
			}
			checkPlacement(t, p, map[string]int{c.want: 10_000}, notes)
			if c.want == "fake-a@batch" && p.EstUSD*2 != p.SyncEquivalentUSD {
				t.Errorf("est %v, sync equivalent %v: batch is not half price", p.EstUSD, p.SyncEquivalentUSD)
			}
			if p.AtRisk != 0 || p.Rows != 10_000 {
				t.Errorf("rows %d, at risk %d", p.Rows, p.AtRisk)
			}
		})
	}
}

// The demo the acceptance test plans, on priors unless a case says otherwise.
func TestPlanDemo(t *testing.T) {
	measured := func(ls ...string) []core.PlanTarget {
		ts := demoTargets(ls...)
		ts[0].Stats = core.TargetStats{Source: "measured", Samples: 25, TurnaroundS: 300, TurnaroundP50S: 120, TurnaroundP95S: 300,
			CancelS: 60, RowFailRate: 0.04}
		return ts
	}
	allBatch := []string{"fake-a@batch", "fake-b@batch"}
	cases := []struct {
		name     string
		rows     []core.PlanRow
		deadline time.Duration
		lanes    []string
		esc      core.Escalate
		targets  []core.PlanTarget // nil: demoTargets(lanes...)
		want     map[string]int
		notes    map[string]int
		source   string
	}{
		{name: "100 rows within 24 hours", rows: rowsOf(0, 100), deadline: 24 * time.Hour,
			want: map[string]int{"fake-a@batch": 100}, notes: map[string]int{}, source: "prior"},
		{name: "100 rows within 5 minutes, escalate never", rows: rowsOf(0, 100), deadline: 5 * time.Minute,
			want: map[string]int{"fake-a@batch": 100}, notes: map[string]int{}},
		{name: "100 rows within 5 minutes, batch and flex, auto", rows: rowsOf(0, 100), deadline: 5 * time.Minute,
			lanes: lanes("batch", "flex"), esc: core.EscalateAuto, want: map[string]int{"fake-a@flex": 100},
			notes: map[string]int{"batch_too_slow fake-a@batch": 100, "batch_too_slow fake-b@batch": 100}},
		{name: "100 rows within 5 minutes, batch only, auto", rows: rowsOf(0, 100), deadline: 5 * time.Minute,
			lanes: lanes("batch"), esc: core.EscalateAuto, want: map[string]int{"fake-a@batch at_risk": 100},
			notes: map[string]int{"batch_too_slow fake-a@batch": 100, "batch_too_slow fake-b@batch": 100}},
		{name: "30 rows that excluded fake-a@batch, batch and sync", rows: rowsOf(0, 30, "fake-a@batch"), deadline: 24 * time.Hour,
			lanes: lanes("batch", "sync"), want: map[string]int{"fake-b@batch": 30}, notes: map[string]int{"excluded fake-a@batch": 30}},
		{name: "30 rows that excluded fake-a@batch, every lane", rows: rowsOf(0, 30, "fake-a@batch"), deadline: 24 * time.Hour,
			want: map[string]int{"fake-a@flex": 30}, notes: map[string]int{"excluded fake-a@batch": 30}},
		{name: "50 rows within 6 minutes, batch and sync, auto", rows: rowsOf(0, 50), deadline: 6 * time.Minute,
			lanes: lanes("batch", "sync"), esc: core.EscalateAuto, want: map[string]int{"fake-a@batch": 50}, notes: map[string]int{}},
		{name: "the same 50 rows after escalation", rows: rowsOf(0, 50, allBatch...), deadline: 140 * time.Second,
			lanes: lanes("batch", "sync"), esc: core.EscalateAuto, want: map[string]int{"fake-a@sync": 50},
			notes: map[string]int{"excluded fake-a@batch": 50, "excluded fake-b@batch": 50}},
		{name: "20 rows within 20 minutes, flex and sync", rows: rowsOf(0, 20), deadline: 20 * time.Minute,
			lanes: lanes("flex", "sync"), want: map[string]int{"fake-a@flex": 20}, notes: map[string]int{}},
		{name: "learned stats: fake-a@batch measured with failures", rows: rowsOf(0, 100), deadline: 24 * time.Hour,
			targets: measured(), want: map[string]int{"fake-a@batch": 100}, notes: map[string]int{}, source: "measured"},
		{name: "prefix order: 200 rows, batch only, learned stats", rows: rowsOf(0, 200), deadline: 24 * time.Hour,
			lanes: lanes("batch"), targets: measured("batch"), want: map[string]int{"fake-a@batch": 200}, source: "measured"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			targets := c.targets
			if targets == nil {
				targets = demoTargets(c.lanes...)
			}
			p := Planner{}.Plan(input(c.deadline, c.lanes, c.esc, c.rows, targets))
			checkPlacement(t, p, c.want, c.notes)
			atRisk := 0
			for k, n := range c.want {
				if strings.HasSuffix(k, "at_risk") {
					atRisk += n
				}
			}
			if p.AtRisk != atRisk || p.Rows != len(c.rows) {
				t.Errorf("rows %d at risk %d, want %d and %d", p.Rows, p.AtRisk, len(c.rows), atRisk)
			}
			if c.source != "" && p.StatsSource != c.source {
				t.Errorf("stats source %q, want %q", p.StatsSource, c.source)
			}
		})
	}

	// The first case: half price, exactly.
	p := Planner{}.Plan(input(24*time.Hour, nil, "", rowsOf(0, 100), demoTargets()))
	if p.EstUSD == 0 || p.EstUSD*2 != p.SyncEquivalentUSD {
		t.Fatalf("est %v, sync equivalent %v", p.EstUSD, p.SyncEquivalentUSD)
	}
	// 100 x (100 x 0.5 + 64 x 2) / 1e6
	if !near(p.EstUSD, 0.0178) || p.EstFinish == nil || !p.EstFinish.Equal(now.Add(time.Minute)) {
		t.Fatalf("plan %+v", p)
	}
}

// Empty lanes mean all three: rows that excluded fake-a@batch go to fake-a@flex, as cheap as fake-b@batch and a
// lower tier. With lanes batch and sync they go to fake-b@batch, and the flex target is noted lane_not_allowed.
func TestPlanDefaultLanesAllThree(t *testing.T) {
	rows := rowsOf(0, 100, "fake-a@batch")
	p := Planner{}.Plan(input(24*time.Hour, nil, "", rows, demoTargets()))
	checkPlacement(t, p, map[string]int{"fake-a@flex": 100}, map[string]int{"excluded fake-a@batch": 100})

	p = Planner{}.Plan(input(24*time.Hour, lanes("batch", "sync"), "", rows, demoTargets()))
	checkPlacement(t, p, map[string]int{"fake-b@batch": 100},
		map[string]int{"excluded fake-a@batch": 100, "lane_not_allowed fake-a@flex": 100})
}

// A deadline the batch target misses only for the room auto keeps to escalate (F(n) + C): with auto the rows go
// to sync; with never they take the batch.
func TestPlanEscalateNever(t *testing.T) {
	// L 180 s, m 30 s, T 60 s: B = 90 s with never; F(100) = 82.5 s and C = 60 s take it below 0 with auto.
	rows := rowsOf(0, 100)
	ls := lanes("batch", "sync")
	p := Planner{}.Plan(input(180*time.Second, ls, core.EscalateAuto, rows, demoTargets(ls...)))
	checkPlacement(t, p, map[string]int{"fake-a@sync": 100},
		map[string]int{"batch_too_slow fake-a@batch": 100, "batch_too_slow fake-b@batch": 100})
	for _, esc := range []core.Escalate{core.EscalateNever, ""} {
		p = Planner{}.Plan(input(180*time.Second, ls, esc, rows, demoTargets(ls...)))
		checkPlacement(t, p, map[string]int{"fake-a@batch": 100}, map[string]int{})
	}
}

// Lanes batch only: with auto there is nothing to escalate to, so every row is at risk; with never and a
// deadline that fits, none is.
func TestPlanBatchOnlyAtRisk(t *testing.T) {
	ls := lanes("batch")
	p := Planner{}.Plan(input(time.Hour, ls, core.EscalateAuto, rowsOf(0, 40), demoTargets(ls...)))
	checkPlacement(t, p, map[string]int{"fake-a@batch at_risk": 40}, nil)
	if p.AtRisk != 40 || len(p.Assignments) != 1 || !p.Assignments[0].AtRisk || p.Targets[0].AtRisk != 40 {
		t.Fatalf("plan %+v", p)
	}
	p = Planner{}.Plan(input(time.Hour, ls, core.EscalateNever, rowsOf(0, 40), demoTargets(ls...)))
	checkPlacement(t, p, map[string]int{"fake-a@batch": 40}, map[string]int{})
	if p.AtRisk != 0 {
		t.Fatalf("at risk %d", p.AtRisk)
	}
}

// A deadline already past: every row is at risk. With never they go to the cheapest candidate, fake-a@batch;
// with auto to the fastest, fake-a@sync (82.5 s against an hour's turnaround).
func TestPlanAtRiskNeverIsCheap(t *testing.T) {
	ls := lanes("batch", "sync")
	targets := demoTargets(ls...)
	for i := range targets {
		if targets[i].Key.Lane == core.LaneBatch {
			targets[i].Stats.TurnaroundS, targets[i].Stats.TurnaroundP50S = 3600, 3600
		}
	}
	notes := map[string]int{"batch_too_slow fake-a@batch": 100, "batch_too_slow fake-b@batch": 100,
		"no_capacity fake-a@sync": 100, "no_capacity fake-b@sync": 100}
	p := Planner{}.Plan(input(-time.Minute, ls, core.EscalateNever, rowsOf(0, 100), targets))
	checkPlacement(t, p, map[string]int{"fake-a@batch at_risk": 100}, notes)
	p = Planner{}.Plan(input(-time.Minute, ls, core.EscalateAuto, rowsOf(0, 100), targets))
	checkPlacement(t, p, map[string]int{"fake-a@sync at_risk": 100}, notes)
	if p.AtRisk != 100 {
		t.Fatalf("at risk %d", p.AtRisk)
	}
}

// With no deadline every target is feasible: the cheapest wins, sync has no cap, no row is at risk, and the
// plan still says when it finishes.
func TestPlanNoDeadline(t *testing.T) {
	p := Planner{}.Plan(input(0, nil, core.EscalateAuto, rowsOf(0, 100), demoTargets()))
	checkPlacement(t, p, map[string]int{"fake-a@batch": 100}, map[string]int{})
	if p.EstFinish == nil || !p.EstFinish.Equal(now.Add(time.Minute)) {
		t.Fatalf("finish %v", p.EstFinish)
	}

	sync := lanes("sync")
	p = Planner{}.Plan(input(0, sync, core.EscalateAuto, rowsOf(0, 100_000), demoTargets(sync...)))
	checkPlacement(t, p, map[string]int{"fake-a@sync": 100_000}, map[string]int{})
	want := now.Add(FastTime(demoTargets(sync...)[0], 100_000))
	if p.AtRisk != 0 || len(p.Assignments) != 100 || p.EstFinish == nil || !p.EstFinish.Equal(want) {
		t.Fatalf("at risk %d, %d chunks, finish %v want %v", p.AtRisk, len(p.Assignments), p.EstFinish, want)
	}
}

// Rows that excluded different targets are planned apart, each on its best remaining target; a sync target's
// capacity is shared by every partition.
func TestPlanPartitions(t *testing.T) {
	ls := lanes("batch", "sync")
	var rows []core.PlanRow
	rows = append(rows, rowsOf(0, 10)...)
	rows = append(rows, rowsOf(10, 10, "fake-a@batch")...)
	rows = append(rows, rowsOf(20, 10)...)
	rows = append(rows, rowsOf(30, 10, "fake-b@batch", "fake-a@batch")...)
	rows = append(rows, rowsOf(40, 10, "fake-a@batch", "fake-b@batch", "fake-a@batch")...)
	p := Planner{}.Plan(input(24*time.Hour, ls, "", rows, demoTargets(ls...)))
	checkPlacement(t, p, map[string]int{"fake-a@batch": 20, "fake-b@batch": 10, "fake-a@sync": 20},
		map[string]int{"excluded fake-a@batch": 30, "excluded fake-b@batch": 20})
	for _, a := range p.Assignments {
		if a.Target.String() == "fake-a@batch" && !slices.Equal(a.Rows, seqs(0, 10, 20, 10)) {
			t.Fatalf("fake-a@batch rows %v", a.Rows)
		}
	}

	// 140 s on sync: 144 rows each. The first partition's 100 rows leave fake-a@sync 44 for the second, which
	// excluded fake-b@sync, so its other 56 are at risk on fake-a@sync.
	sync := lanes("sync")
	rows = append(rowsOf(0, 100), rowsOf(100, 100, "fake-b@sync")...)
	p = Planner{}.Plan(input(140*time.Second, sync, "", rows, demoTargets(sync...)))
	checkPlacement(t, p, map[string]int{"fake-a@sync": 144, "fake-a@sync at_risk": 56},
		map[string]int{"excluded fake-b@sync": 100, "no_capacity fake-a@sync": 56})

	// A partition with no candidate at all is left out; its notes say why.
	rows = append(rowsOf(0, 5), rowsOf(5, 3, "fake-a@sync", "fake-b@sync")...)
	p = Planner{}.Plan(input(time.Hour, sync, "", rows, demoTargets()))
	checkPlacement(t, p, map[string]int{"fake-a@sync": 5}, map[string]int{"excluded fake-a@sync": 3, "excluded fake-b@sync": 3,
		"lane_not_allowed fake-a@batch": 8, "lane_not_allowed fake-b@batch": 8, "lane_not_allowed fake-a@flex": 8})
	if p.Rows != 5 || p.AtRisk != 0 {
		t.Fatalf("rows %d at risk %d", p.Rows, p.AtRisk)
	}
}

// seqs are the runs [first, first+n) of each (first, n) pair, in order.
func seqs(pairs ...int64) []int64 {
	var out []int64
	for i := 0; i < len(pairs); i += 2 {
		for s := pairs[i]; s < pairs[i]+pairs[i+1]; s++ {
			out = append(out, s)
		}
	}
	return out
}

// A row with core.BatchMaxAttempts attempts is in no assignment; one with fewer is.
func TestPlanAttemptsCap(t *testing.T) {
	rows := rowsOf(0, 5)
	rows[2].Attempts = core.BatchMaxAttempts
	rows[3].Attempts = core.BatchMaxAttempts - 1
	rows[4].Attempts = core.BatchMaxAttempts + 1
	p := Planner{}.Plan(input(24*time.Hour, nil, "", rows, demoTargets()))
	if len(p.Assignments) != 1 || !slices.Equal(p.Assignments[0].Rows, []int64{0, 1, 3}) || p.Rows != 3 {
		t.Fatalf("plan %+v", p)
	}
	rows = rowsOf(0, 2)
	rows[0].Attempts, rows[1].Attempts = 4, 4
	p = Planner{}.Plan(input(24*time.Hour, nil, "", rows, demoTargets()))
	if len(p.Assignments) != 0 || p.Rows != 0 || p.EstFinish != nil {
		t.Fatalf("plan %+v", p)
	}
}

// The same input gives the same plan, and the input is left as it was. No rows give empty lists, never null.
func TestPlanDeterministic(t *testing.T) {
	rows := append(rowsOf(0, 3000), rowsOf(3000, 500, "fake-a@batch")...)
	rows = append(rows, rowsOf(3500, 300, "fake-a@batch", "fake-b@batch")...)
	weighted := demoTargets()
	weighted = append(weighted[:1], append([]core.PlanTarget{batchTarget("fake-c", 0, halfPrice)}, weighted[1:]...)...)
	weighted[1].Weight = 3
	in := core.BatchPlanInput{Now: now, Deadline: now.Add(10 * time.Minute), Escalate: core.EscalateAuto, Lanes: lanes("batch", "sync"),
		Groups: []core.PlanGroup{
			{Tenant: "t1", Model: "small-1", Rows: rows, Targets: weighted},
			{Tenant: "t2", Model: "small-1", Rows: rowsOf(4000, 400), Targets: demoTargets("sync"),
				Notes: []core.PlanNote{{Code: "privacy_unmet", Rows: 400}}},
		}}
	before, _ := json.Marshal(in)
	a, b := Planner{}.Plan(in), Planner{}.Plan(in)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two plans of one input differ")
	}
	if after, _ := json.Marshal(in); string(after) != string(before) {
		t.Fatal("the plan changed its input")
	}
	if len(a.Assignments) == 0 {
		t.Fatal("no assignments")
	}

	for _, in := range []core.BatchPlanInput{{Now: now}, input(time.Hour, nil, "", nil, demoTargets())} {
		p := Planner{}.Plan(in)
		if p.Assignments == nil || p.Targets == nil || len(p.Assignments) != 0 || len(p.Targets) != 0 || p.EstFinish != nil ||
			p.StatsSource != "prior" {
			t.Fatalf("empty plan %+v", p)
		}
		out, _ := json.Marshal(p)
		if !strings.Contains(string(out), `"assignments":[]`) || !strings.Contains(string(out), `"targets":[]`) {
			t.Fatalf("json %s", out)
		}
	}
}

// The plan's stats source: prior when no target that got rows is measured, measured when all are, mixed when
// some are.
func TestPlanStatsSource(t *testing.T) {
	measured := demoTargets()
	measured[0].Stats.Source, measured[0].Stats.Samples = "measured", 12
	rows := append(rowsOf(0, 10), rowsOf(10, 10, "fake-a@batch")...)
	ls := lanes("batch", "sync")
	for _, c := range []struct {
		name    string
		rows    []core.PlanRow
		targets []core.PlanTarget
		want    string
	}{
		{"prior", rows, demoTargets(), "prior"},
		{"measured", rowsOf(0, 10), measured, "measured"},
		{"mixed", rows, measured, "mixed"},
	} {
		p := Planner{}.Plan(input(24*time.Hour, ls, "", c.rows, c.targets))
		if p.StatsSource != c.want {
			t.Errorf("%s: stats source %q (targets %+v)", c.name, p.StatsSource, p.Targets)
		}
	}
	if statsSource(nil) != "prior" || statsSource([]string{"measured", "prior"}) != "mixed" {
		t.Fatal("statsSource")
	}
}

func near(a, b float64) bool { return equalCost(a, b) }
