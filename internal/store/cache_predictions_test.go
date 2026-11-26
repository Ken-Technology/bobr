// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// predictDay0 is the first day of the prediction store tests.
var predictDay0 = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)

// predictShare is a pointer to v.
func predictShare(v float64) *float64 { return &v }

// predictRow is a row of project demo with every share set.
func predictRow(op, variant string, day time.Time, plan int64) core.CachePrediction {
	return core.CachePrediction{
		Project: "demo", Operation: op, Variant: variant, Vendor: "fake-a", VendorModel: "small-1", Day: day, Calls: 100,
		PredictedRead: predictShare(0.8), PredictedWrite: predictShare(0.1), ModeledRead: predictShare(0.75),
		AchievedRead: predictShare(0.7), AchievedWrite: predictShare(0.12), Tier: core.TierHot, PlanID: plan,
		CalibrationID: 3, ComputedAt: day.Add(25 * time.Hour),
	}
}

func TestPutCachePredictionsUpserts(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	if err := st.PutCachePredictions(ctx, nil); err != nil {
		t.Fatalf("empty slice: %v", err)
	}

	first := predictRow("support.reply", "default", predictDay0, 0)
	if err := st.PutCachePredictions(ctx, []core.CachePrediction{first}); err != nil {
		t.Fatal(err)
	}
	// The same key again: no predicted share, another achieved share, other calls, tier and calibration.
	second := first
	second.PredictedRead, second.PredictedWrite = nil, nil
	second.AchievedRead, second.Calls, second.Tier, second.CalibrationID = predictShare(0.3), 250, core.TierCold, 4
	second.ComputedAt = first.ComputedAt.Add(time.Hour)
	// The same key under plan 7 is a second row.
	other := predictRow("support.reply", "default", predictDay0, 7)
	other.ModeledRead = nil
	if err := st.PutCachePredictions(ctx, []core.CachePrediction{second, other}); err != nil {
		t.Fatal(err)
	}

	got, err := st.ListCachePredictions(ctx, core.CachePredictionQuery{Project: "demo", Since: predictDay0, Until: predictDay0.Add(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	want := second
	want.PredictedRead, want.PredictedWrite = first.PredictedRead, first.PredictedWrite
	if len(got) != 2 {
		t.Fatalf("%d rows, want 2: %+v", len(got), got)
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("upserted row\n got %+v\nwant %+v", got[0], want)
	}
	if !reflect.DeepEqual(got[1], other) {
		t.Errorf("plan 7 row\n got %+v\nwant %+v", got[1], other)
	}
}

func TestListCachePredictions(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	day := func(n int) time.Time { return predictDay0.AddDate(0, 0, n) }
	var rows []core.CachePrediction
	for d := range 3 {
		for _, op := range []string{"support.reply", "support.triage"} {
			for _, v := range []string{"default", "b"} {
				rows = append(rows, predictRow(op, v, day(d), 0))
			}
		}
	}
	bare := core.CachePrediction{Project: "demo", Operation: "support.reply", Variant: "default", Vendor: "fake-b",
		VendorModel: "small-1", Day: day(1), Tier: core.TierUnknown, ComputedAt: day(1).Add(time.Minute)}
	rows = append(rows, bare)
	other := predictRow("support.reply", "default", day(1), 0)
	other.Project = "other"
	rows = append(rows, other)
	if err := st.PutCachePredictions(ctx, rows); err != nil {
		t.Fatal(err)
	}

	list := func(q core.CachePredictionQuery) []core.CachePrediction {
		t.Helper()
		q.Project = "demo"
		got, err := st.ListCachePredictions(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil {
			t.Fatal("ListCachePredictions answered nil, want a slice")
		}
		return got
	}

	// Every row of the project, oldest day first, then by operation, variant and vendor.
	all := list(core.CachePredictionQuery{Since: day(0), Until: day(3)})
	if len(all) != 13 {
		t.Fatalf("%d rows, want 13", len(all))
	}
	for i := 1; i < len(all); i++ {
		if all[i].Day.Before(all[i-1].Day) {
			t.Fatalf("row %d is on %s after %s: want the oldest day first", i, all[i].Day, all[i-1].Day)
		}
	}
	for _, r := range all {
		if r.Day.Location() != time.UTC || !r.Day.Equal(r.Day.Truncate(24*time.Hour)) {
			t.Fatalf("day %v, want UTC midnight", r.Day)
		}
	}

	// Operation and variant filter; a Since of 10:00 includes its day; Until is exclusive by day.
	got := list(core.CachePredictionQuery{Operation: "support.reply", Variant: "default", Since: day(1).Add(10 * time.Hour), Until: day(2)})
	if len(got) != 2 || got[0].Vendor != "fake-a" || got[1].Vendor != "fake-b" || !got[0].Day.Equal(day(1)) {
		t.Fatalf("support.reply default on day 1: %+v", got)
	}
	// The bare row keeps its nil shares.
	b := got[1]
	if b.PredictedRead != nil || b.PredictedWrite != nil || b.ModeledRead != nil || b.AchievedRead != nil || b.AchievedWrite != nil {
		t.Fatalf("bare row %+v, want nil shares", b)
	}
	// An Until inside a day includes that day.
	got = list(core.CachePredictionQuery{Operation: "support.triage", Since: day(2), Until: day(2).Add(time.Minute)})
	if len(got) != 2 || got[0].Variant != "b" || got[1].Variant != "default" {
		t.Fatalf("support.triage on day 2: %+v", got)
	}
	// No row in the window: an empty slice.
	if got = list(core.CachePredictionQuery{Since: day(5), Until: day(6)}); len(got) != 0 {
		t.Fatalf("day 5: %+v", got)
	}
}

func TestDailyCacheUsage(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	since := predictDay0.Add(6 * time.Hour)
	until := predictDay0.Add(24*time.Hour + 18*time.Hour)
	row := func(op, vendor, lane, status string, plan int64, at time.Time) core.CallRow {
		r := callRow(core.NewID(), 1, op, at)
		r.Vendor, r.Lane, r.Status, r.CachePlanID = vendor, lane, status, plan
		r.Usage = core.Usage{InputTokens: 100, CacheReadTokens: 50, CacheWriteTokens: 20, CacheWriteLongTokens: 5}
		return r
	}
	day0, day1 := predictDay0.Add(8*time.Hour), predictDay0.Add(24*time.Hour+9*time.Hour)
	calls := []core.CallRow{
		row("support.reply", "fake-a", core.LaneSync, "ok", 0, day0),
		row("support.reply", "fake-a", core.LaneSync, "ok", 0, day0.Add(time.Minute)),
		row("support.reply", "fake-a", core.LaneSync, "ok", 7, day0.Add(2*time.Minute)),
		row("support.reply", "fake-a", core.LaneBatch, "ok", 0, day0),
		row("support.reply", "fake-b", core.LaneSync, "ok", 0, day0),
		row("support.reply", "fake-a", core.LaneSync, "ok", 0, day1),
		row("support.triage", "fake-a", core.LaneSync, "ok", 0, day1),
		row("support.reply", "fake-a", core.LaneSync, "error", 0, day0),       // failed: not counted
		row("support.reply", "", core.LaneSync, "ok", 0, day0),                // a cache hit: no vendor
		row("support.reply", "fake-a", core.LaneSync, "ok", 0, since.Add(-1)), // before the window
		row("support.reply", "fake-a", core.LaneSync, "ok", 0, until),         // at the window's end: out
	}
	foreign := row("support.reply", "fake-a", core.LaneSync, "ok", 0, day0)
	foreign.Project = "other"
	calls = append(calls, foreign)
	if _, err := st.InsertCalls(ctx, calls); err != nil {
		t.Fatal(err)
	}

	got, err := st.DailyCacheUsage(ctx, core.CachePredictionQuery{Project: ledgerProject, Since: since, Until: until})
	if err != nil {
		t.Fatal(err)
	}
	u := func(op, vendor, lane string, plan int64, day time.Time, n int64) core.DailyCacheUsage {
		return core.DailyCacheUsage{Operation: op, Variant: "default", Vendor: vendor, VendorModel: "small-1-2026", Lane: lane,
			PlanID: plan, Day: day, Calls: n, InputTokens: 100 * n, CacheReadTokens: 50 * n, CacheWriteTokens: 20 * n,
			CacheWriteLongTokens: 5 * n}
	}
	d0, d1 := predictDay0, predictDay0.Add(24*time.Hour)
	want := []core.DailyCacheUsage{
		u("support.reply", "fake-a", core.LaneBatch, 0, d0, 1),
		u("support.reply", "fake-a", core.LaneSync, 0, d0, 2),
		u("support.reply", "fake-a", core.LaneSync, 7, d0, 1),
		u("support.reply", "fake-b", core.LaneSync, 0, d0, 1),
		u("support.reply", "fake-a", core.LaneSync, 0, d1, 1),
		u("support.triage", "fake-a", core.LaneSync, 0, d1, 1),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("usage\n got %+v\nwant %+v", got, want)
	}

	// The operation and variant filters.
	got, err = st.DailyCacheUsage(ctx, core.CachePredictionQuery{Project: ledgerProject, Operation: "support.triage", Since: since, Until: until})
	if err != nil || len(got) != 1 || got[0].Operation != "support.triage" {
		t.Fatalf("support.triage: %+v %v", got, err)
	}
	got, err = st.DailyCacheUsage(ctx, core.CachePredictionQuery{Project: ledgerProject, Variant: "b", Since: since, Until: until})
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("variant b: %+v %v, want an empty slice", got, err)
	}
}
