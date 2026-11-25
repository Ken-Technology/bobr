// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestParseOrder: the four forms of order, and the orders a query refuses.
func TestParseOrder(t *testing.T) {
	measures := []string{"calls", "cache_share"}
	for _, c := range []struct {
		order, compare, measure string
		byDelta, desc           bool
	}{
		{"", "", "calls", false, true},
		{"calls", "", "calls", false, false},
		{"-cache_share", "", "cache_share", false, true},
		{"delta:calls", "previous", "calls", true, true},
		{"-delta:cache_share", "week", "cache_share", true, false},
	} {
		m, byDelta, desc, err := parseOrder(c.order, measures, c.compare)
		if err != nil || m != c.measure || byDelta != c.byDelta || desc != c.desc {
			t.Errorf("%q: %s %v %v %v, want %s by delta %v, highest first %v", c.order, m, byDelta, desc, err, c.measure, c.byDelta, c.desc)
		}
	}
	for order, msg := range map[string]string{
		"delta:calls":  "order delta:calls needs compare: a delta is the change against the earlier window",
		"-delta:calls": "order -delta:calls needs compare: a delta is the change against the earlier window",
		"cost_usd":     "order names cost_usd, which is not a measure of this query",
		"delta:errors": "order names errors, which is not a measure of this query",
	} {
		if _, _, _, err := parseOrder(order, measures, ""); !errors.Is(err, core.ErrInvalid) || err.Error() != msg {
			t.Errorf("%q: %v, want %q", order, err, msg)
		}
	}
}

func TestCompareWindow(t *testing.T) {
	since, until := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC), time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	s, u, err := compareWindow("previous", since, until)
	if err != nil || !s.Equal(since.Add(-2*time.Hour)) || !u.Equal(since) {
		t.Errorf("previous: %v %v %v", s, u, err)
	}
	s, u, err = compareWindow("week", since, until)
	if err != nil || !s.Equal(since.AddDate(0, 0, -7)) || !u.Equal(until.AddDate(0, 0, -7)) {
		t.Errorf("week: %v %v %v", s, u, err)
	}
	if _, _, err = compareWindow("month", since, until); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("month: %v", err)
	}
}

// queueRunner answers each statement with the next answer in order, and records the statements. It skips
// rollupNoJIT, a setting rather than a statement of the query.
type queueRunner struct {
	answers [][][]any
	sql     []string
	args    [][]any
}

func (f *queueRunner) run(ctx context.Context, sql string, args []any) ([][]any, error) {
	if sql == rollupNoJIT {
		return [][]any{{""}}, nil
	}
	f.sql, f.args = append(f.sql, sql), append(f.args, args)
	if len(f.answers) == 0 {
		return nil, errors.New("no answer left")
	}
	a := f.answers[0]
	f.answers = f.answers[1:]
	return a, nil
}

func ptrs(vs ...float64) []*float64 {
	out := make([]*float64, len(vs))
	for i := range vs {
		out[i] = &vs[i]
	}
	return out
}

// TestCompareMerge: the rows of both windows are matched by key, a key only in the comparison window is a row of
// its own ranked by the top CTE, each row gets Previous and Delta, and the totals too.
func TestCompareMerge(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	f := &queueRunner{answers: [][][]any{
		{{int64(1), "a", 5.0}, {nil, nil, 1.0}, {int64(3), "c", 2.0}}, // current rows: a, c and the fold
		{{8.0}}, // current totals
		{{int64(2), "b", 4.0}, {int64(3), "c", 3.0}}, // previous rows: b only there, c in both
		{{7.0}}, // previous totals
	}}
	q := core.QuerySpec{Measures: []string{"calls"}, By: []string{"vendor"}, Since: now.Add(-time.Hour), Until: now,
		Compare: "previous", Order: "delta:calls"}
	res, err := Run(context.Background(), "demo", q, now, f.run)
	if err != nil {
		t.Fatal(err)
	}
	type line struct {
		keys                  string
		value, previous, diff float64
	}
	var got []line
	for _, r := range res.Rows {
		got = append(got, line{strings.Join(r.Keys, ","), *r.Values[0], *r.Previous[0], *r.Delta[0]})
	}
	want := []line{{"a", 5, 0, 5}, {"b", 0, 4, -4}, {"c", 2, 3, -1}, {"_other", 1, 0, 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows %+v, want %+v", got, want)
	}
	if *res.Totals.Values[0] != 8 || *res.Totals.Previous[0] != 7 || *res.Totals.Delta[0] != 1 {
		t.Fatalf("totals %+v", res.Totals)
	}

	// Ordered by delta, both windows' statements rank the keys over both windows; the previous one reads its own
	// rows. The previous window is the hour before.
	if len(f.sql) != 4 {
		t.Fatalf("%d statements, want 4", len(f.sql))
	}
	for _, i := range []int{0, 2} {
		for _, part := range []string{"WITH cur AS", "prev AS", "FULL JOIN", "coalesce(a.v, 0) - coalesce(p.v, 0) DESC"} {
			if !strings.Contains(f.sql[i], part) {
				t.Errorf("statement %d lacks %q:\n%s", i, part, f.sql[i])
			}
		}
	}
	if !strings.Contains(f.sql[0], "FROM cur AS r LEFT JOIN top") || !strings.Contains(f.sql[2], "FROM prev AS r LEFT JOIN top") {
		t.Errorf("the rows statements read the wrong window:\n%s\n%s", f.sql[0], f.sql[2])
	}
	if f.args[3][1] != now.Add(-2*time.Hour) || f.args[3][2] != now.Add(-time.Hour) {
		t.Errorf("previous totals window %v", f.args[3])
	}
	for i, sql := range f.sql {
		if strings.Count(sql, "$") != len(f.args[i]) {
			t.Errorf("statement %d has %d placeholders for %d parameters", i, strings.Count(sql, "$"), len(f.args[i]))
		}
	}
}

// TestCompareSQL: without a delta order, the keys rank by the current value; the comparison window's statement
// folds by the same top CTE; with an interval its buckets are shifted onto the current window's.
func TestCompareSQL(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	f := &queueRunner{answers: [][][]any{{}, {{0.0}}, {}, {{0.0}}}}
	q := core.QuerySpec{Measures: []string{"calls"}, By: []string{"vendor"}, Interval: "hour", Since: now.Add(-time.Hour),
		Until: now, Compare: "week"}
	res, err := Run(context.Background(), "demo", q, now, f.run)
	if err != nil {
		t.Fatal(err)
	}
	// Both statements rank the keys of both windows by the current value, a missing one 0.
	for _, i := range []int{0, 2} {
		if !strings.Contains(f.sql[i], "prev AS") || !strings.Contains(f.sql[i], "FULL JOIN") ||
			!strings.Contains(f.sql[i], "row_number() OVER (ORDER BY coalesce(a.v, 0) DESC, k1 COLLATE \"C\") AS rank") {
			t.Errorf("statement %d:\n%s", i, f.sql[i])
		}
	}
	if !strings.Contains(f.sql[0], "FROM cur AS r LEFT JOIN top") || !strings.Contains(f.sql[2], "FROM prev AS r LEFT JOIN top") {
		t.Errorf("the rows statements read the wrong window:\n%s\n%s", f.sql[0], f.sql[2])
	}
	// The week before is bucketed shifted by 7 days, the current window as it is.
	if want := "date_trunc('hour', started_at + interval '604800000000 microseconds', 'UTC') AS bucket"; !strings.Contains(f.sql[2], want) ||
		strings.Count(f.sql[2], "microseconds") != 1 || !strings.Contains(f.sql[2], "date_trunc('hour', started_at, 'UTC') AS bucket") {
		t.Errorf("want %s once in\n%s", want, f.sql[2])
	}
	if len(res.Rows) != 0 || res.Totals.Previous == nil || *res.Totals.Delta[0] != 0 {
		t.Errorf("result %+v", res)
	}
}

// TestScope: the Scope post gets holds each window's rows with parameters numbered from 1, the key expressions in
// column order, the keys of the rows that are not _other, and the comparison window as Prev.
func TestScope(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	for _, grain := range []string{core.GrainAttempts, core.GrainCalls} {
		q := core.QuerySpec{Grain: grain, Measures: []string{"calls"}, By: []string{"operation", "vendor"}, Interval: "hour",
			Where: "tenant:acme", Since: now.Add(-time.Hour), Until: now, Compare: "previous"}
		b, err := prepare("demo", q, now)
		if err != nil {
			t.Fatal(err)
		}
		h := time.Date(2026, 11, 24, 11, 0, 0, 0, time.UTC)
		rows := [][]row{
			{{rank: 1, keys: []string{"faq", "fake-a"}, bucket: h}, {other: true, keys: []string{"_other", "_other"}, bucket: h}},
			{{rank: 2, keys: []string{"faq", "fake-b"}, bucket: h}},
		}
		sc, err := b.scope(0, rows)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(sc.Keys, []string{"r.k1", "r.k2", "r.bucket"}) || sc.Project != "demo" || sc.Spec.Grain != grain ||
			sc.Spec.Limit != 10 || sc.Spec.Order != "-calls" {
			t.Fatalf("%s: scope %+v", grain, sc)
		}
		if want := map[string]bool{"faq\x00fake-a\x002026-11-24T11:00:00Z": true}; !reflect.DeepEqual(sc.Top, want) {
			t.Fatalf("%s: top %v", grain, sc.Top)
		}
		if strings.Count(sc.Rows, "$") != len(sc.Args) || !strings.Contains(sc.Rows, "$1") || sc.Args[0] != "demo" ||
			sc.Args[1] != now.Add(-time.Hour) || !reflect.DeepEqual(sc.Args[3], []string{"acme"}) {
			t.Fatalf("%s: rows %s\nargs %v", grain, sc.Rows, sc.Args)
		}
		p := sc.Prev
		if p == nil || p.Prev != nil || p.Spec.Compare != "" || !p.Spec.Since.Equal(now.Add(-2*time.Hour)) ||
			!reflect.DeepEqual(p.Top, map[string]bool{"faq\x00fake-b\x002026-11-24T11:00:00Z": true}) ||
			!strings.Contains(p.Rows, "interval '3600000000 microseconds'") || p.Args[1] != now.Add(-2*time.Hour) {
			t.Fatalf("%s: prev %+v", grain, p)
		}
		// Each row of the calls grain's Rows is an attempt of a call that passes the filter, with the call's keys.
		if grain == core.GrainCalls && (!strings.Contains(sc.Rows, "SELECT w.*, f.k1, f.k2, f.bucket FROM w JOIN") ||
			!strings.Contains(sc.Rows, "FROM c WHERE tenant = ANY($4)) AS f USING (call_id)")) {
			t.Fatalf("calls grain rows: %s", sc.Rows)
		}
		if grain == core.GrainCalls {
			t.Log(sc.Rows)
		}
	}
}

// TestFillDeltasRoundsUSD: the delta of a sum in USD is rounded to the 9 decimals its amounts are kept at, so two
// rounded values give no float noise; the delta of any other measure, a USD ratio included, is left as it is.
func TestFillDeltasRoundsUSD(t *testing.T) {
	v := func(x float64) *float64 { return &x }
	ratio, ratioPrev := 3e-10, 1e-10
	res := &core.QueryResult{
		Columns: columns(core.QuerySpec{Measures: []string{"cost_usd", MeasureCacheSavings, "cost_per_call_usd"}, By: []string{"vendor"}}),
		Rows: []core.QueryRow{{Keys: []string{"fake-a"},
			Values: []*float64{v(0.008675), v(0.008675), v(ratio)}, Previous: []*float64{v(0.00175), v(0.00175), v(ratioPrev)}}},
		Totals: core.QueryRow{Values: []*float64{v(0.008675), nil, v(ratio)}, Previous: []*float64{v(0.00175), v(0.00175), v(ratioPrev)}},
	}
	fillDeltas(res)
	for name, d := range map[string][]*float64{"row": res.Rows[0].Delta, "totals": res.Totals.Delta} {
		if *d[0] != 0.006925 || *d[2] != ratio-ratioPrev {
			t.Errorf("%s deltas %v and %v, want 0.006925 and %v", name, *d[0], *d[2], ratio-ratioPrev)
		}
	}
	if d := res.Rows[0].Delta[1]; *d != 0.006925 {
		t.Errorf("cache savings delta %v, want 0.006925", *d)
	}
	if res.Totals.Delta[1] != nil {
		t.Errorf("a null value's delta is %v, want null", *res.Totals.Delta[1])
	}
}
