// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func verdictF(f float64) *float64 { return &f }

// verdictRow is one verdict row of call callID in project verdict-p1, operation lead.fit, vendor fake-w1, model
// judge-1, created at at and kept 30 days.
func verdictRow(callID, item, question, kind string, at time.Time) core.VerdictRow {
	return core.VerdictRow{CallID: callID, Project: "verdict-p1", Operation: "lead.fit", Vendor: "fake-w1", VendorModel: "judge-1",
		ItemID: item, QuestionID: question, Kind: kind, Source: core.ProbabilityVendor, CreatedAt: at, ExpiresAt: at.AddDate(0, 0, 30)}
}

// verdictDaily reads every verdict_daily row of the project, by question, kind and choice ("<question>/<kind>/<choice>").
func verdictDaily(t *testing.T, st *store.PG, project string) map[string]core.VerdictDaily {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT project, operation, question_id, kind, vendor, vendor_model, day,
		choice, n, abstained, sum_num, sum_num_sq FROM verdict_daily WHERE project = $1`, project)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]core.VerdictDaily{}
	for rows.Next() {
		var d core.VerdictDaily
		if err := rows.Scan(&d.Project, &d.Operation, &d.QuestionID, &d.Kind, &d.Vendor, &d.VendorModel, &d.Day,
			&d.Choice, &d.N, &d.Abstained, &d.SumNum, &d.SumNumSq); err != nil {
			t.Fatal(err)
		}
		key := d.QuestionID + "/" + d.Kind + "/" + d.Choice
		if _, dup := out[key]; dup {
			t.Fatalf("two verdict_daily rows for %s", key)
		}
		out[key] = d
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// wantDaily checks one rollup row's counts and sums.
func wantDaily(t *testing.T, daily map[string]core.VerdictDaily, key string, n, abstained int64, sum, sumSq float64) {
	t.Helper()
	d, ok := daily[key]
	if !ok {
		t.Errorf("no verdict_daily row %s in %+v", key, daily)
		return
	}
	if d.N != n || d.Abstained != abstained || math.Abs(d.SumNum-sum) > 1e-9 || math.Abs(d.SumNumSq-sumSq) > 1e-9 {
		t.Errorf("verdict_daily %s: n %d abstained %d sum %g sum_sq %g, want %d %d %g %g", key, d.N, d.Abstained,
			d.SumNum, d.SumNumSq, n, abstained, sum, sumSq)
	}
}

func TestVerdictStoreInsert(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	a := core.NewID()

	// One call's six rows.
	rows := []core.VerdictRow{
		verdictRow(a, "c1", "b2b", core.EvalBoolean, at),
		verdictRow(a, "c1", "size", core.EvalChoice, at),
		verdictRow(a, "c1", "intent", core.EvalScore, at),
		verdictRow(a, "c2", "b2b", core.EvalBoolean, at),
		verdictRow(a, "c2", "size", core.EvalChoice, at),
		verdictRow(a, "c2", "intent", core.EvalScore, at),
	}
	rows[0].ValueNum, rows[0].Probability = verdictF(1), verdictF(0.9)
	rows[1].ValueText, rows[1].Confidence = "mid", verdictF(0.8)
	rows[2].ValueNum, rows[2].ValueText = verdictF(1.2), "medium"
	rows[3].Abstained = true
	rows[4].ValueText, rows[4].Probability = "small", verdictF(0.6)
	rows[5].ValueNum, rows[5].ValueText = verdictF(2), "high"
	if err := st.InsertVerdicts(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got, err := st.ListVerdicts(ctx, "verdict-p1", a)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.VerdictRow{rows[0], rows[2], rows[1], rows[3], rows[5], rows[4]} // by item, then question
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListVerdicts:\n got  %+v\n want %+v", got, want)
	}
	for _, r := range got {
		if r.CreatedAt.Location() != time.UTC || r.ExpiresAt.Location() != time.UTC {
			t.Errorf("row %s/%s: times not in UTC: %v %v", r.ItemID, r.QuestionID, r.CreatedAt, r.ExpiresAt)
		}
	}

	daily := verdictDaily(t, st, "verdict-p1")
	if len(daily) != 4 {
		t.Fatalf("verdict_daily rows %+v", daily)
	}
	// The abstained boolean counts in the '' row's n and abstained, and adds no value.
	wantDaily(t, daily, "b2b/boolean/", 2, 1, 1, 1)
	wantDaily(t, daily, "intent/score/", 2, 0, 3.2, 1.2*1.2+4)
	wantDaily(t, daily, "size/choice/mid", 1, 0, 0, 0)
	wantDaily(t, daily, "size/choice/small", 1, 0, 0, 0)
	if d := daily["b2b/boolean/"]; d.Project != "verdict-p1" || d.Operation != "lead.fit" || d.Vendor != "fake-w1" ||
		d.VendorModel != "judge-1" || !d.Day.Equal(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("verdict_daily key %+v", d)
	}

	// A second call on the same day adds to the same rollup rows.
	b := core.NewID()
	second := []core.VerdictRow{
		verdictRow(b, "c1", "b2b", core.EvalBoolean, at.Add(time.Hour)),
		verdictRow(b, "c1", "size", core.EvalChoice, at.Add(time.Hour)),
		verdictRow(b, "c1", "intent", core.EvalScore, at.Add(time.Hour)),
	}
	second[0].ValueNum = verdictF(1)
	second[1].ValueText = "mid"
	second[2].ValueNum, second[2].ValueText = verdictF(0.5), "low"
	if err := st.InsertVerdicts(ctx, second); err != nil {
		t.Fatal(err)
	}
	daily = verdictDaily(t, st, "verdict-p1")
	wantDaily(t, daily, "b2b/boolean/", 3, 1, 2, 2)
	wantDaily(t, daily, "intent/score/", 3, 0, 3.7, 1.2*1.2+4+0.25)
	wantDaily(t, daily, "size/choice/mid", 2, 0, 0, 0)

	// Two calls in one InsertVerdicts with the same rollup key: written once, with the sum.
	c, d := core.NewID(), core.NewID()
	two := []core.VerdictRow{verdictRow(c, "c1", "b2b", core.EvalBoolean, at), verdictRow(d, "c1", "b2b", core.EvalBoolean, at)}
	two[0].ValueNum, two[1].ValueNum = verdictF(0), verdictF(1)
	if err := st.InsertVerdicts(ctx, two); err != nil {
		t.Fatalf("two calls with one rollup key: %v", err)
	}
	wantDaily(t, verdictDaily(t, st, "verdict-p1"), "b2b/boolean/", 5, 1, 3, 3)

	// Question q is a boolean in one call and a score in another on the same day: one '' row per kind.
	e, f := core.NewID(), core.NewID()
	kinds := []core.VerdictRow{verdictRow(e, "c1", "q", core.EvalBoolean, at), verdictRow(f, "c1", "q", core.EvalScore, at)}
	kinds[0].ValueNum = verdictF(1)
	kinds[1].ValueNum, kinds[1].ValueText = verdictF(2.5), "high"
	if err := st.InsertVerdicts(ctx, kinds[:1]); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertVerdicts(ctx, kinds[1:]); err != nil {
		t.Fatal(err)
	}
	daily = verdictDaily(t, st, "verdict-p1")
	wantDaily(t, daily, "q/boolean/", 1, 0, 1, 1)
	wantDaily(t, daily, "q/score/", 1, 0, 2.5, 6.25)

	// No rows: nothing to do.
	if err := st.InsertVerdicts(ctx, nil); err != nil {
		t.Fatalf("no rows: %v", err)
	}
}

// Ids, choices and levels are the caller's strings: a NUL or bytes that are not UTF-8 never fail the batch, and
// two ids that differ only by a NUL and a U+FFFD never fail the rows of the other calls written with them.
func TestVerdictStoreCallerText(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	a, b := core.NewID(), core.NewID()
	rows := []core.VerdictRow{
		verdictRow(a, "c\x001", "size", core.EvalChoice, at),
		verdictRow(a, "c�1", "size", core.EvalChoice, at),
		verdictRow(b, "c1", "b2b", core.EvalBoolean, at),
	}
	rows[0].ValueText = "m\x00id\xff"
	rows[1].ValueText = "small"
	if err := st.InsertVerdicts(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got, err := st.ListVerdicts(ctx, "verdict-p1", a)
	if err != nil || len(got) != 1 || got[0].ItemID != "c�1" || got[0].ValueText != "m�id�" {
		t.Fatalf("call a: %+v %v", got, err)
	}
	if got, err := st.ListVerdicts(ctx, "verdict-p1", b); err != nil || len(got) != 1 {
		t.Fatalf("call b: %+v %v", got, err)
	}
	if _, ok := verdictDaily(t, st, "verdict-p1")["size/choice/m�id�"]; !ok {
		t.Fatalf("no rollup row for the cleaned choice")
	}
}

func TestVerdictStoreDayInUTC(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := time.Date(2026, 11, 20, 23, 30, 0, 0, time.FixedZone("UTC-5", -5*3600))
	if err := st.InsertVerdicts(ctx, []core.VerdictRow{verdictRow(core.NewID(), "c1", "b2b", core.EvalBoolean, at)}); err != nil {
		t.Fatal(err)
	}
	var day string
	if err := st.Pool().QueryRow(ctx, `SELECT day::text FROM verdict_daily WHERE project = 'verdict-p1'`).Scan(&day); err != nil {
		t.Fatal(err)
	}
	if day != "2026-11-21" {
		t.Fatalf("day %s, want 2026-11-21", day)
	}
}

func TestVerdictStoreAtomic(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	a := core.NewID()
	rows := []core.VerdictRow{verdictRow(a, "c1", "b2b", core.EvalBoolean, at), verdictRow(a, "c2", "b2b", core.EvalBoolean, at)}
	rows[0].ValueNum, rows[1].ValueNum = verdictF(1), verdictF(0)
	if err := st.InsertVerdicts(ctx, rows); err != nil {
		t.Fatal(err)
	}
	before := verdictDaily(t, st, "verdict-p1")

	// The same rows again, after a new call's row: the batch fails and writes nothing.
	fresh := verdictRow(core.NewID(), "c1", "b2b", core.EvalBoolean, at)
	fresh.ValueNum = verdictF(1)
	if err := st.InsertVerdicts(ctx, append([]core.VerdictRow{fresh}, rows...)); err == nil {
		t.Fatal("the same rows were inserted twice")
	}
	if after := verdictDaily(t, st, "verdict-p1"); !reflect.DeepEqual(after, before) {
		t.Fatalf("the rollup changed:\n before %+v\n after  %+v", before, after)
	}
	if got, err := st.ListVerdicts(ctx, "verdict-p1", fresh.CallID); err != nil || len(got) != 0 {
		t.Fatalf("the failed batch stored %+v %v", got, err)
	}
}

func TestVerdictStoreList(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	a := core.NewID()
	if err := st.InsertVerdicts(ctx, []core.VerdictRow{verdictRow(a, "c1", "b2b", core.EvalBoolean, time.Now())}); err != nil {
		t.Fatal(err)
	}
	for name, q := range map[string]struct{ project, id string }{
		"another project's call": {"verdict-p2", a},
		"an unknown call":        {"verdict-p1", core.NewID()},
		"an id that is no UUID":  {"verdict-p1", "not-a-uuid"},
	} {
		got, err := st.ListVerdicts(ctx, q.project, q.id)
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("%s: %#v %v, want an empty slice", name, got, err)
		}
	}
}

func TestVerdictStoreSweep(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	row := func(item string, created, expires time.Time) core.VerdictRow {
		r := verdictRow(core.NewID(), item, "b2b", core.EvalBoolean, created)
		r.ExpiresAt = expires
		return r
	}
	expired := row("c1", now.Add(-time.Hour), now.Add(-time.Second))
	kept := row("c2", now.Add(-time.Hour), now.Add(time.Second))
	old := row("c3", now.AddDate(0, 0, -401), now.Add(time.Hour))     // its rollup day is deleted
	recent := row("c4", now.AddDate(0, 0, -399), now.Add(time.Hour)) // its rollup day is kept
	if err := st.InsertVerdicts(ctx, []core.VerdictRow{expired, kept, old, recent}); err != nil {
		t.Fatal(err)
	}
	n, err := st.SweepVerdicts(ctx, now)
	if err != nil || n != 2 {
		t.Fatalf("SweepVerdicts: %d %v, want 2 (one row, one rollup row)", n, err)
	}
	for _, c := range []struct {
		r    core.VerdictRow
		want int
	}{{expired, 0}, {kept, 1}, {old, 1}, {recent, 1}} {
		if got, err := st.ListVerdicts(ctx, "verdict-p1", c.r.CallID); err != nil || len(got) != c.want {
			t.Errorf("row %s: %d left (%v), want %d", c.r.ItemID, len(got), err, c.want)
		}
	}
	var days []string
	rows, _ := st.Pool().Query(ctx, `SELECT day::text FROM verdict_daily ORDER BY day`)
	for rows.Next() {
		var d string
		_ = rows.Scan(&d)
		days = append(days, d)
	}
	if rows.Err() != nil || !reflect.DeepEqual(days, []string{"2025-10-22", "2026-11-25"}) {
		t.Fatalf("rollup days left %v %v", days, rows.Err())
	}
}
