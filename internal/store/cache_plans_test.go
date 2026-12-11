// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// cachePlanT0 is when the first plan of each test is created.
var cachePlanT0 = time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

// cachePlanRec is an active plan of project demo for operation and variant, created at.
func cachePlanRec(operation, variant string, plan core.CachePlan, at time.Time) core.CachePlanRecord {
	return core.CachePlanRecord{
		Project: "demo", Operation: operation, Variant: variant, Plan: plan,
		ExpectedReadShare: 0.7, SavingUSDDay: 1.5,
		Levers: []core.CacheLeverResult{{Lever: "affinity", Value: "none", ReadShare: 0.2, USDDay: 4},
			{Lever: "affinity", Value: "signature", ReadShare: 0.7, USDDay: 2.5}},
		Reason: "saves $1.50 a day", Active: true, CreatedAt: at,
	}
}

// cachePlanActivate activates rec, or fails the test.
func cachePlanActivate(t *testing.T, st *store.PG, rec core.CachePlanRecord, endReason string) int64 {
	t.Helper()
	id, err := st.ActivateCachePlan(context.Background(), rec, endReason)
	if err != nil || id <= 0 {
		t.Fatalf("activate %s/%s: id %d, %v", rec.Operation, rec.Variant, id, err)
	}
	return id
}

// cachePlanRows is every row of the table, oldest first.
func cachePlanRows(t *testing.T, st *store.PG) []core.CachePlanRecord {
	t.Helper()
	rows, err := st.CachePlanHistory(context.Background(), "demo", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]core.CachePlanRecord, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		out = append(out, rows[i])
	}
	return out
}

func TestActivateCachePlan(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	planA := core.CachePlan{Affinity: "signature", AffinitySplit: 1}
	recA := cachePlanRec("support.reply", "default", planA, cachePlanT0)
	a := cachePlanActivate(t, st, recA, "replaced")

	got := cachePlanRows(t, st)
	want := recA
	want.ID = a
	if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("after A: %+v\nwant %+v", got, want)
	}

	planB := core.CachePlan{TTL: core.CacheTTLLong, Breakpoints: []string{"system"}, AffinitySplit: 1}
	recB := cachePlanRec("support.reply", "default", planB, cachePlanT0.Add(3*time.Hour))
	recB.Reason, recB.ExpectedReadShare = "B", 0.8
	b := cachePlanActivate(t, st, recB, "replaced")
	got = cachePlanRows(t, st)
	if len(got) != 2 || got[0].ID != a || got[1].ID != b {
		t.Fatalf("after B: %+v", got)
	}
	if ga := got[0]; ga.Active || ga.EndedAt == nil || !ga.EndedAt.Equal(recB.CreatedAt) || ga.EndReason != "replaced" {
		t.Errorf("A after B: active %v, ended %v, end reason %q; want ended at B's created_at, replaced", ga.Active, ga.EndedAt, ga.EndReason)
	}
	if gb := got[1]; !gb.Active || gb.EndedAt != nil || gb.EndReason != "" || !reflect.DeepEqual(gb.Plan, planB) ||
		gb.Reason != "B" || gb.ExpectedReadShare != 0.8 || !gb.CreatedAt.Equal(recB.CreatedAt) {
		t.Errorf("B: %+v", gb)
	}
	active, err := st.ActiveCachePlans(ctx)
	if err != nil || len(active) != 1 || active[0].ID != b {
		t.Fatalf("active plans %+v, %v; want only B (%d)", active, err, b)
	}

	// A zero created_at is now, and the row it replaces ends at that same instant.
	before := time.Now().UTC()
	recC := cachePlanRec("support.reply", "default", core.CachePlan{AffinitySplit: 1}, time.Time{})
	c := cachePlanActivate(t, st, recC, "reverted")
	got = cachePlanRows(t, st)
	if gc, gb := got[2], got[1]; gc.ID != c || gc.CreatedAt.Before(before.Truncate(time.Microsecond)) || gb.EndedAt == nil ||
		!gb.EndedAt.Equal(gc.CreatedAt) || gb.EndReason != "reverted" {
		t.Errorf("C with no created_at: created %v; B ended %v (%s)", gc.CreatedAt, gb.EndedAt, gb.EndReason)
	}

	// A bad plan or end reason writes nothing.
	bad := cachePlanRec("support.reply", "default", core.CachePlan{TTL: "forever"}, cachePlanT0.Add(5*time.Hour))
	if _, err := st.ActivateCachePlan(ctx, bad, "replaced"); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a bad plan: %v, want ErrInvalid", err)
	}
	ok := cachePlanRec("support.reply", "default", planA, cachePlanT0.Add(5*time.Hour))
	for _, reason := range []string{"", "expired", "Replaced"} {
		if _, err := st.ActivateCachePlan(ctx, ok, reason); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("end reason %q: %v, want ErrInvalid", reason, err)
		}
	}
	if after := cachePlanRows(t, st); len(after) != 3 || !after[2].Active || after[2].ID != c {
		t.Errorf("after the refused writes: %+v, want the 3 rows with C active", after)
	}
}

func TestEndCachePlan(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	plan := core.CachePlan{Affinity: "signature", AffinitySplit: 1}
	a := cachePlanActivate(t, st, cachePlanRec("support.reply", "a", plan, cachePlanT0), "replaced")
	b := cachePlanActivate(t, st, cachePlanRec("support.reply", "b", plan, cachePlanT0), "replaced")

	at := cachePlanT0.Add(26 * time.Hour)
	if err := st.EndCachePlan(ctx, "demo", "support.reply", "a", "off", at); err != nil {
		t.Fatal(err)
	}
	rows := cachePlanRows(t, st)
	byID := map[int64]core.CachePlanRecord{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if ra := byID[a]; ra.Active || ra.EndedAt == nil || !ra.EndedAt.Equal(at) || ra.EndReason != "off" {
		t.Errorf("a: %+v, want ended at %v with off", ra, at)
	}
	if rb := byID[b]; !rb.Active || rb.EndedAt != nil || rb.EndReason != "" {
		t.Errorf("b: %+v, want untouched", rb)
	}

	// No active row: nil, and nothing changes.
	if err := st.EndCachePlan(ctx, "demo", "support.reply", "a", "reverted", at.Add(time.Hour)); err != nil {
		t.Fatalf("no active row: %v", err)
	}
	if ra := cachePlanRows(t, st); !reflect.DeepEqual(ra, rows) {
		t.Errorf("after ending nothing: %+v\nwant %+v", ra, rows)
	}
	if err := st.EndCachePlan(ctx, "demo", "support.reply", "b", "gone", at); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("end reason gone: %v, want ErrInvalid", err)
	}
	// The planner ends a plan whose operation stopped setting a model with no_model.
	if err := st.EndCachePlan(ctx, "demo", "support.reply", "b", "no_model", at); err != nil {
		t.Fatalf("end reason no_model: %v", err)
	}
	for _, r := range cachePlanRows(t, st) {
		if r.ID == b && (r.Active || r.EndReason != "no_model") {
			t.Errorf("b: %+v, want ended with no_model", r)
		}
	}
}

func TestCachePlanHistory(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	plan := core.CachePlan{Affinity: "signature", AffinitySplit: 1}
	a1 := cachePlanActivate(t, st, cachePlanRec("support.reply", "a", plan, cachePlanT0), "replaced")
	b1 := cachePlanActivate(t, st, cachePlanRec("support.reply", "b", plan, cachePlanT0.Add(time.Hour)), "replaced")
	l1 := cachePlanActivate(t, st, cachePlanRec("support.long", "default", plan, cachePlanT0.Add(2*time.Hour)), "replaced")
	a2 := cachePlanActivate(t, st, cachePlanRec("support.reply", "a", plan, cachePlanT0.Add(3*time.Hour)), "replaced")
	// The same created_at: the higher id is newer.
	a3 := cachePlanActivate(t, st, cachePlanRec("support.reply", "a", plan, cachePlanT0.Add(3*time.Hour)), "reverted")

	ids := func(rows []core.CachePlanRecord) []int64 {
		out := []int64{}
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	for _, tc := range []struct {
		project, operation, variant string
		limit                       int
		want                        []int64
	}{
		{"demo", "support.reply", "a", 0, []int64{a3, a2, a1}},
		{"demo", "support.reply", "", 0, []int64{a3, a2, b1, a1}},
		{"demo", "", "", 0, []int64{a3, a2, l1, b1, a1}},
		{"demo", "support.long", "", 10, []int64{l1}},
		{"demo", "support.reply", "", 2, []int64{a3, a2}},
		{"demo", "support.reply", "c", 0, []int64{}},
		{"other", "", "", 0, []int64{}},
	} {
		got, err := st.CachePlanHistory(ctx, tc.project, tc.operation, tc.variant, tc.limit)
		if err != nil || got == nil || !reflect.DeepEqual(ids(got), tc.want) {
			t.Errorf("%s %q %q limit %d: %v %v, want %v", tc.project, tc.operation, tc.variant, tc.limit, ids(got), err, tc.want)
		}
	}
	got, err := st.CachePlanHistory(ctx, "demo", "support.reply", "a", 0)
	if err != nil {
		t.Fatal(err)
	}
	if r := got[1]; r.Active || r.EndReason != "reverted" || r.EndedAt == nil || len(r.Levers) != 2 || r.Plan.Affinity != "signature" {
		t.Errorf("a2: %+v", r)
	}
	if r := got[0]; !r.Active || r.Levers == nil {
		t.Errorf("a3: %+v", r)
	}

	// Levers stored as null read as [].
	if _, err := st.Pool().Exec(ctx, `UPDATE cache_plans SET levers = 'null' WHERE id = $1`, l1); err != nil {
		t.Fatal(err)
	}
	got, err = st.CachePlanHistory(ctx, "demo", "support.long", "default", 1)
	if err != nil || len(got) != 1 || got[0].Levers == nil || len(got[0].Levers) != 0 {
		t.Errorf("null levers: %+v %v, want []", got, err)
	}
}
