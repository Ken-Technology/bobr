// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

var planNow = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

func key(vendor, lane string) core.TargetKey {
	return core.TargetKey{Vendor: vendor, VendorModel: "small-1", Lane: lane}
}

// batchTarget is a batch target with its prior turnaround of one hour.
func batchTarget(vendor string, tier int, price core.Price, maxRows int, maxBytes int64, free int) core.PlanTarget {
	return core.PlanTarget{Key: key(vendor, core.LaneBatch), Tier: tier, Weight: 1, Price: price,
		Capacity: core.Capacity{FreeSlots: free, MaxActive: free, MaxRows: maxRows, MaxBytes: maxBytes, QueuedTokens: -1},
		Stats:    core.TargetStats{Source: "prior", TurnaroundS: 3600, TurnaroundP50S: 3600, TurnaroundP95S: 3600, CancelS: 600}}
}

// syncTarget is a sync target that takes 96 rows a minute.
func syncTarget(vendor string, tier int, price core.Price) core.PlanTarget {
	return core.PlanTarget{Key: key(vendor, core.LaneSync), Tier: tier, Weight: 1, Price: price,
		Capacity: core.Capacity{RowsPerMinute: 96}, Stats: core.TargetStats{Source: "prior", LatencyP50MS: 5000, LatencyP95MS: 20000}}
}

// planRows are rows from seq first, each 100 input and 50 output tokens and 10 bytes, excluding excluded.
func planRows(first int64, n int, excluded ...string) []core.PlanRow {
	out := make([]core.PlanRow, n)
	for i := range out {
		out[i] = core.PlanRow{Seq: first + int64(i), ID: "id", EstInputTokens: 100, EstOutputTokens: 50, Bytes: 10, Excluded: excluded}
	}
	return out
}

var (
	batchPrice = core.Price{Input: 0.5, Output: 1}
	syncPrice  = core.Price{Input: 1, Output: 2}
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

// Every row goes to the first batch target; the plan prices it at the batch price and its sync equivalent at
// the first sync target's.
func TestPlanV0FirstBatchTarget(t *testing.T) {
	in := core.BatchPlanInput{Now: planNow, Groups: []core.PlanGroup{{Model: "small-1", Rows: planRows(0, 100), Targets: []core.PlanTarget{
		batchTarget("fake-a", 0, batchPrice, 50_000, 1<<20, 20), batchTarget("fake-b", 1, batchPrice, 50_000, 1<<20, 20),
		syncTarget("fake-a", 0, syncPrice)}}}}
	plan := planV0{}.Plan(in)
	if len(plan.Assignments) != 1 {
		t.Fatalf("assignments %+v", plan.Assignments)
	}
	a := plan.Assignments[0]
	if a.Target != key("fake-a", core.LaneBatch) || len(a.Rows) != 100 || a.Rows[0] != 0 || a.Rows[99] != 99 || a.Bytes != 1000 ||
		a.Model != "small-1" || a.Tier != 0 || !a.EstFinish.Equal(planNow.Add(time.Hour)) {
		t.Fatalf("assignment %+v", a)
	}
	// 100 rows x (100 x 0.5 + 50 x 1) / 1e6 and x (100 x 1 + 50 x 2) / 1e6.
	if !near(a.EstUSD, 0.01) || !near(plan.EstUSD, 0.01) || !near(plan.SyncEquivalentUSD, 0.02) {
		t.Fatalf("est %v, plan est %v, sync equivalent %v", a.EstUSD, plan.EstUSD, plan.SyncEquivalentUSD)
	}
	if plan.Rows != 100 || plan.StatsSource != "prior" || plan.EstFinish == nil || !plan.EstFinish.Equal(planNow.Add(time.Hour)) ||
		len(plan.Targets) != 1 || plan.Targets[0].Rows != 100 || len(plan.Notes) != 0 {
		t.Fatalf("plan %+v", plan)
	}
}

// A row that excluded the first batch target goes to the next; one that excluded both goes to sync, at the
// sync target's rows per minute.
func TestPlanV0Excluded(t *testing.T) {
	rows := append(append(planRows(0, 5), planRows(5, 5, "fake-a@batch")...), planRows(10, 96, "fake-a@batch", "fake-b@batch")...)
	in := core.BatchPlanInput{Now: planNow, Groups: []core.PlanGroup{{Model: "small-1", Rows: rows, Targets: []core.PlanTarget{
		batchTarget("fake-a", 0, batchPrice, 50_000, 1<<20, 20), batchTarget("fake-b", 1, batchPrice, 50_000, 1<<20, 20),
		syncTarget("fake-a", 0, syncPrice)}}}}
	plan := planV0{}.Plan(in)
	want := []struct {
		target core.TargetKey
		first  int64
		n      int
	}{{key("fake-a", core.LaneBatch), 0, 5}, {key("fake-b", core.LaneBatch), 5, 5}, {key("fake-a", core.LaneSync), 10, 96}}
	if len(plan.Assignments) != len(want) {
		t.Fatalf("assignments %+v", plan.Assignments)
	}
	for i, w := range want {
		a := plan.Assignments[i]
		if a.Target != w.target || len(a.Rows) != w.n || a.Rows[0] != w.first {
			t.Errorf("assignment %d: %s %d rows from %d, want %s %d from %d", i, a.Target, len(a.Rows), a.Rows[0], w.target, w.n, w.first)
		}
	}
	if s := plan.Assignments[2]; !s.EstFinish.Equal(planNow.Add(time.Minute)) {
		t.Errorf("96 rows at 96 a minute finish at %v", s.EstFinish)
	}
}

// A batch target's rows are cut at its MaxRows and MaxBytes, into at most its free slots of chunks; the rest
// stay queued with a note.
func TestPlanV0CutsAndSlots(t *testing.T) {
	in := core.BatchPlanInput{Now: planNow, Groups: []core.PlanGroup{{Model: "small-1", Rows: planRows(0, 100),
		Targets: []core.PlanTarget{batchTarget("fake-a", 0, batchPrice, 40, 1<<20, 2)}}}}
	plan := planV0{}.Plan(in)
	if len(plan.Assignments) != 2 || len(plan.Assignments[0].Rows) != 40 || len(plan.Assignments[1].Rows) != 40 ||
		plan.Assignments[1].Rows[0] != 40 || plan.Rows != 80 {
		t.Fatalf("by rows: %+v", plan.Assignments)
	}
	if len(plan.Notes) != 1 || plan.Notes[0].Code != "no_capacity" || plan.Notes[0].Rows != 20 || plan.Notes[0].Target == nil ||
		*plan.Notes[0].Target != key("fake-a", core.LaneBatch) {
		t.Fatalf("notes %+v", plan.Notes)
	}

	// 10 bytes a row, 250 bytes a chunk: 25 rows each.
	in.Groups[0].Targets = []core.PlanTarget{batchTarget("fake-a", 0, batchPrice, 1000, 250, 10)}
	plan = planV0{}.Plan(in)
	if len(plan.Assignments) != 4 {
		t.Fatalf("by bytes: %d assignments", len(plan.Assignments))
	}
	for _, a := range plan.Assignments {
		if len(a.Rows) != 25 || a.Bytes != 250 {
			t.Errorf("by bytes: %d rows, %d bytes", len(a.Rows), a.Bytes)
		}
	}

	// Two groups on one vendor share its free slots.
	in.Groups = []core.PlanGroup{
		{Tenant: "t1", Model: "small-1", Rows: planRows(0, 10), Targets: []core.PlanTarget{batchTarget("fake-a", 0, batchPrice, 1000, 1<<20, 1)}},
		{Tenant: "t2", Model: "small-1", Rows: planRows(10, 10), Targets: []core.PlanTarget{batchTarget("fake-a", 0, batchPrice, 1000, 1<<20, 1)}},
	}
	if plan = (planV0{}).Plan(in); len(plan.Assignments) != 1 || plan.Assignments[0].Rows[0] != 0 {
		t.Fatalf("two groups, one slot: %+v", plan.Assignments)
	}

	// Sync chunks hold at most 1,000 rows.
	in.Groups = []core.PlanGroup{{Model: "small-1", Rows: planRows(0, 2500), Targets: []core.PlanTarget{syncTarget("fake-a", 0, syncPrice)}}}
	if plan = (planV0{}).Plan(in); len(plan.Assignments) != 3 || len(plan.Assignments[2].Rows) != 500 {
		t.Fatalf("sync chunks: %d", len(plan.Assignments))
	}
}

// A group with no target assigns nothing and notes no_capacity with its rows.
func TestPlanV0NoTarget(t *testing.T) {
	in := core.BatchPlanInput{Now: planNow, Groups: []core.PlanGroup{{Tenant: "t1", Model: "small-1", Rows: planRows(0, 7),
		Notes: []core.PlanNote{{Code: "privacy_unmet", Rows: 7}}}}}
	plan := planV0{}.Plan(in)
	if len(plan.Assignments) != 0 || plan.Rows != 0 || plan.EstFinish != nil || plan.Assignments == nil || plan.Targets == nil {
		t.Fatalf("plan %+v", plan)
	}
	if len(plan.Notes) != 2 || plan.Notes[0].Code != "privacy_unmet" || plan.Notes[1].Code != "no_capacity" || plan.Notes[1].Rows != 7 ||
		plan.Notes[1].Target != nil {
		t.Fatalf("notes %+v", plan.Notes)
	}
}

// The same input gives the same plan, with measured and prior targets mixed.
func TestPlanV0Deterministic(t *testing.T) {
	measured := syncTarget("fake-b", 1, syncPrice)
	measured.Stats.Source = "measured"
	in := core.BatchPlanInput{Now: planNow, Groups: []core.PlanGroup{
		{Tenant: "t1", Model: "small-1", Rows: planRows(0, 30), Targets: []core.PlanTarget{
			batchTarget("fake-a", 0, batchPrice, 7, 1<<20, 3), syncTarget("fake-a", 0, syncPrice)}},
		{Tenant: "t2", Model: "small-1", Rows: planRows(30, 30, "fake-a@sync"), Targets: []core.PlanTarget{
			syncTarget("fake-a", 0, syncPrice), measured}},
		{Tenant: "t3", Model: "small-1", Rows: planRows(60, 5)},
	}}
	first := planV0{}.Plan(in)
	for range 20 {
		if again := (planV0{}).Plan(in); !reflect.DeepEqual(first, again) {
			t.Fatalf("plans differ:\n%+v\n%+v", first, again)
		}
	}
	if first.StatsSource != "mixed" || len(first.Assignments) != 4 {
		t.Fatalf("plan %+v", first)
	}
}

// A target's entry max_tokens caps the output its rows are priced at: 100 rows x (100 x 0.5 + 20 x 1) / 1e6.
func TestPlanV0EntryMaxTokens(t *testing.T) {
	capped := batchTarget("fake-a", 0, batchPrice, 50_000, 1<<20, 20)
	capped.MaxTokens = 20
	in := core.BatchPlanInput{Now: planNow, Groups: []core.PlanGroup{{Model: "small-1", Rows: planRows(0, 100), Targets: []core.PlanTarget{
		capped, syncTarget("fake-a", 0, syncPrice)}}}}
	plan := planV0{}.Plan(in)
	if len(plan.Assignments) != 1 || !near(plan.Assignments[0].EstUSD, 0.007) || !near(plan.EstUSD, 0.007) || !near(plan.SyncEquivalentUSD, 0.02) {
		t.Fatalf("plan %+v, want est 0.007 and sync equivalent 0.02", plan)
	}
}
