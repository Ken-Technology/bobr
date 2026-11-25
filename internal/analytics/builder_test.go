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

// fakeRunner records each statement and answers it: a statement with GROUP BY gets grouped, the totals
// statement (no GROUP BY) gets one row of totals. It skips rollupNoJIT, a setting rather than a statement of the
// query, and counts it in noJIT.
type fakeRunner struct {
	grouped [][]any
	totals  []any
	sql     []string
	args    [][]any
	noJIT   int
}

func (f *fakeRunner) run(ctx context.Context, sql string, args []any) ([][]any, error) {
	if sql == rollupNoJIT {
		f.noJIT++
		return [][]any{{""}}, nil
	}
	f.sql = append(f.sql, sql)
	f.args = append(f.args, args)
	if strings.Contains(sql, "GROUP BY") {
		return f.grouped, nil
	}
	return [][]any{f.totals}, nil
}

func TestNormalize(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	calls := []string{"calls"}

	got, err := normalize(core.QuerySpec{Measures: []string{"cost_usd", "calls"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	want := core.QuerySpec{Grain: core.GrainAttempts, Measures: []string{"cost_usd", "calls"}, Since: now.Add(-24 * time.Hour),
		Until: now, Order: "-cost_usd", Limit: 10}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("defaults:\ngot  %+v\nwant %+v", got, want)
	}

	// A given until moves the default since with it; times come back in UTC; raw changes nothing.
	berlin := time.FixedZone("plus2", 2*3600)
	until := time.Date(2026, 11, 24, 8, 0, 0, 0, berlin)
	got, err = normalize(core.QuerySpec{Grain: core.GrainAttempts, Measures: calls, By: []string{"vendor", "model"}, Until: until,
		Interval: "day", Order: "calls", Limit: 50, Raw: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Until != until.UTC() || got.Since != until.UTC().Add(-24*time.Hour) || got.Order != "calls" || got.Limit != 50 ||
		got.Until.Location() != time.UTC || !got.Raw {
		t.Fatalf("given until: %+v", got)
	}

	since := now.Add(-time.Hour)
	for _, c := range []struct {
		name string
		q    core.QuerySpec
		msg  string
	}{
		{"grain calls", core.QuerySpec{Grain: "calls", Measures: []string{"errors"}}, "errors reads attempts: use grain attempts (bobr query without --calls)"},
		{"grain unknown", core.QuerySpec{Grain: "rows", Measures: calls}, `grain must be attempts or calls, got "rows"`},
		{"no measures", core.QuerySpec{}, "measures needs at least one measure"},
		{"unknown measure", core.QuerySpec{Measures: []string{"calls", "nope"}}, `unknown measure "nope"`},
		{"measure not built", core.QuerySpec{Measures: []string{"cache_savings_usd"}}, "measure cache_savings_usd is not built yet"},
		{"measure twice", core.QuerySpec{Measures: []string{"calls", "errors", "calls"}}, "measure calls is asked twice"},
		{"three by", core.QuerySpec{Measures: calls, By: []string{"operation", "vendor", "model"}}, "by takes at most two dimensions"},
		{"unknown by", core.QuerySpec{Measures: calls, By: []string{"vendor; DROP TABLE calls"}}, `unknown dimension "vendor; DROP TABLE calls"`},
		{"filter-only by", core.QuerySpec{Measures: calls, By: []string{"cost"}}, "cost is only a filter, not a breakdown"},
		{"by twice", core.QuerySpec{Measures: calls, By: []string{"vendor", "vendor"}}, "by vendor is asked twice"},
		{"where", core.QuerySpec{Measures: calls, Where: "vendor:"}, "vendor needs a value"},
		{"compare", core.QuerySpec{Measures: calls, Compare: "month"}, `compare must be previous or week, got "month"`},
		{"interval", core.QuerySpec{Measures: calls, Interval: "minute"}, `interval must be hour, day or week, got "minute"`},
		{"since after until", core.QuerySpec{Measures: calls, Since: now, Until: since}, "since must be before until"},
		{"since at until", core.QuerySpec{Measures: calls, Since: now, Until: now}, "since must be before until"},
		{"since after now", core.QuerySpec{Measures: calls, Since: now.Add(time.Minute)}, "since must be before until"},
		{"order delta", core.QuerySpec{Measures: calls, Order: "delta:calls"}, "order delta:calls needs compare: a delta is the change against the earlier window"},
		{"order elsewhere", core.QuerySpec{Measures: calls, Order: "-errors"}, "order names errors, which is not a measure of this query"},
		{"order unknown", core.QuerySpec{Measures: calls, Order: "cost_usd"}, "order names cost_usd, which is not a measure of this query"},
		{"limit 51", core.QuerySpec{Measures: calls, Limit: 51}, "limit must be from 1 to 50, got 51"},
		{"limit -1", core.QuerySpec{Measures: calls, Limit: -1}, "limit must be from 1 to 50, got -1"},
		{"saved", core.QuerySpec{Measures: calls, Saved: "x"}, "saved is resolved by the route"},
	} {
		_, err := normalize(c.q, now)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != c.msg {
			t.Errorf("%s: %v, want ErrInvalid %q", c.name, err, c.msg)
		}
	}
}

func TestNoCallerTextInSQL(t *testing.T) {
	const project = "x'; DROP TABLE calls; --"
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	for _, q := range []core.QuerySpec{
		{Measures: []string{"calls", "cost_usd"}, By: []string{"operation"}},
		{Measures: []string{"calls"}, By: []string{"operation", "prompt"}, Interval: "hour", Limit: 7},
		{Measures: []string{"errors"}, Interval: "week"},
		{Measures: []string{"attempts"}},
	} {
		f := &fakeRunner{totals: make([]any, len(q.Measures))}
		for i := range f.totals {
			f.totals[i] = 0.0
		}
		if _, err := Run(context.Background(), project, q, now, f.run); err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		for i, sql := range f.sql {
			for _, part := range []string{"x'", "DROP", "--"} {
				if strings.Contains(sql, part) {
					t.Errorf("%+v: statement %d holds %q of the project:\n%s", q, i, part, sql)
				}
			}
			if f.args[i][0] != project {
				t.Errorf("%+v: statement %d: the first parameter is %v, want the project", q, i, f.args[i][0])
			}
			if strings.Count(sql, "$") != len(f.args[i]) {
				t.Errorf("%+v: statement %d has %d placeholders for %d parameters:\n%s", q, i, strings.Count(sql, "$"), len(f.args[i]), sql)
			}
		}
		// The rows statement selects each by column as the catalog writes it, and nothing else as a key.
		rows := f.sql[0]
		if strings.Count(rows, ")::text AS k") != len(q.By) {
			t.Errorf("%+v: %d key columns in\n%s", q, strings.Count(rows, ")::text AS k"), rows)
		}
		for i, b := range q.By {
			d, _ := core.DimensionByName(b)
			if want := "(" + d.Column + ")::text AS k" + string(rune('1'+i)); !strings.Contains(rows, want) {
				t.Errorf("%+v: the rows statement lacks %q:\n%s", q, want, rows)
			}
		}
		if len(q.By) > 0 {
			limit := q.Limit
			if limit == 0 {
				limit = 10
			}
			if last := f.args[0][len(f.args[0])-1]; last != any(limit) {
				t.Errorf("%+v: the last parameter is %v, want the limit %d", q, last, limit)
			}
		}
	}
}

func TestRowOrderInGo(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	keysOf := func(res *core.QueryResult) [][]string {
		var out [][]string
		for _, r := range res.Rows {
			out = append(out, r.Keys)
		}
		return out
	}

	// By vendor: each row starts with the rank the top CTE gave its key; the fold (null rank) comes first and the
	// top rows out of order. "B" and "c" tie on cost and the SQL ranks them by bytes, so the upper-case B is 2.
	f := &fakeRunner{
		grouped: [][]any{{nil, nil, 5.0, 0.9}, {int64(3), "c", 1.0, 0.2}, {int64(1), "a", 2.0, 0.3}, {int64(2), "B", 1.0, 0.2}},
		totals:  []any{9.0, 1.6},
	}
	q := core.QuerySpec{Measures: []string{"calls", "cost_usd"}, By: []string{"vendor"}, Order: "-cost_usd"}
	res, err := Run(context.Background(), "demo", q, now, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"a"}, {"B"}, {"c"}, {"_other"}}; !reflect.DeepEqual(keysOf(res), want) {
		t.Errorf("-cost_usd: keys %v, want %v", keysOf(res), want)
	}
	if v := res.Rows[3].Values; *v[0] != 5 || *v[1] != 0.9 {
		t.Errorf("the fold's values: %v %v", *v[0], *v[1])
	}
	if want := `row_number() OVER (ORDER BY coalesce(sum(r.cost_usd), 0)::float8 DESC, k1 COLLATE "C") AS rank`; !strings.Contains(f.sql[0], want) {
		t.Errorf("-cost_usd ranks the top highest first, then by key bytes: want %s in\n%s", want, f.sql[0])
	}
	if len(res.Totals.Keys) != 0 || *res.Totals.Values[0] != 9 || *res.Totals.Values[1] != 1.6 || res.Source != SourceRaw ||
		res.Approximate || res.Filters == nil || len(res.Filters) != 0 {
		t.Errorf("result: %+v", res)
	}
	wantCols := []core.Column{{Name: "vendor", Kind: "key"}, {Name: "calls", Kind: "measure", Unit: core.UnitCount, Additive: true},
		{Name: "cost_usd", Kind: "measure", Unit: core.UnitUSD, Additive: true}}
	if !reflect.DeepEqual(res.Columns, wantCols) {
		t.Errorf("columns %+v", res.Columns)
	}

	q.Order = "cost_usd"
	f.sql = nil
	f.grouped = [][]any{{nil, nil, 5.0, 0.9}, {int64(2), "c", 1.0, 0.2}, {int64(3), "a", 2.0, 0.3}, {int64(1), "B", 1.0, 0.2}}
	if res, err = Run(context.Background(), "demo", q, now, f.run); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"B"}, {"c"}, {"a"}, {"_other"}}; !reflect.DeepEqual(keysOf(res), want) {
		t.Errorf("cost_usd: keys %v, want %v", keysOf(res), want)
	}
	if want := `row_number() OVER (ORDER BY coalesce(sum(r.cost_usd), 0)::float8 ASC, k1 COLLATE "C") AS rank`; !strings.Contains(f.sql[0], want) {
		t.Errorf("cost_usd ranks the top lowest first, then by key bytes: want %s in\n%s", want, f.sql[0])
	}

	// With an interval: each key keeps the rank the top CTE gave it over the whole window, its buckets ascending,
	// the fold last. b (3 calls) ranks over a, whose 2 calls each sit in both hours, so its buckets add up to 4.
	t10, t11 := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC), time.Date(2026, 11, 24, 11, 0, 0, 0, time.Local)
	f = &fakeRunner{
		grouped: [][]any{
			{nil, nil, t11, 1.0, 0.7}, {int64(2), "a", t11, 2.0, 0.1}, {int64(1), "b", t10, 3.0, 0.5}, {int64(2), "a", t10, 2.0, 0.3},
			{nil, nil, t10, 1.0, 0.2},
		},
		totals: []any{6.0, 1.8},
	}
	q = core.QuerySpec{Measures: []string{"calls", "cost_usd"}, By: []string{"vendor"}, Interval: "hour", Order: "-calls"}
	if res, err = Run(context.Background(), "demo", q, now, f.run); err != nil {
		t.Fatal(err)
	}
	h10, h11 := "2026-11-24T10:00:00Z", t11.UTC().Format(time.RFC3339)
	want := [][]string{{"b", h10}, {"a", h10}, {"a", h11}, {"_other", h10}, {"_other", h11}}
	if !reflect.DeepEqual(keysOf(res), want) {
		t.Errorf("by and interval: keys %v, want %v", keysOf(res), want)
	}
	if res.Columns[1] != (core.Column{Name: "hour", Kind: "time"}) {
		t.Errorf("columns %+v", res.Columns)
	}

	// An interval alone: the buckets ascending.
	f = &fakeRunner{grouped: [][]any{{t11, 2.0}, {t10, 1.0}}, totals: []any{3.0}}
	q = core.QuerySpec{Measures: []string{"attempts"}, Interval: "hour"}
	if res, err = Run(context.Background(), "demo", q, now, f.run); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{h10}, {h11}}; !reflect.DeepEqual(keysOf(res), want) {
		t.Errorf("interval: keys %v, want %v", keysOf(res), want)
	}

	// Neither: one statement, whose row is the totals and the only row.
	f = &fakeRunner{totals: []any{3.0, nil}}
	q = core.QuerySpec{Measures: []string{"attempts", "errors"}}
	if res, err = Run(context.Background(), "demo", q, now, f.run); err != nil {
		t.Fatal(err)
	}
	if len(f.sql) != 1 || len(res.Rows) != 1 || len(res.Rows[0].Keys) != 0 || *res.Rows[0].Values[0] != 3 || res.Rows[0].Values[1] != nil ||
		!reflect.DeepEqual(res.Rows[0], res.Totals) {
		t.Errorf("no by: %d statements, rows %+v, totals %+v", len(f.sql), res.Rows, res.Totals)
	}
}

func TestKeyString(t *testing.T) {
	at := time.Date(2026, 11, 24, 12, 30, 0, 0, time.FixedZone("plus2", 2*3600))
	for _, c := range []struct {
		in   any
		want string
	}{
		{"fake-a", "fake-a"}, {int16(2), "2"}, {int32(-3), "-3"}, {int64(40), "40"}, {7, "7"}, {true, "true"}, {false, "false"},
		{at, "2026-11-24T10:30:00Z"}, {nil, ""},
	} {
		if got := keyString(c.in); got != c.want {
			t.Errorf("keyString(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSQLHelpers(t *testing.T) {
	if got := placeholder(3); got != "$3" {
		t.Errorf("placeholder(3) = %q", got)
	}
	if got := timeBucket("week", "started_at"); got != "date_trunc('week', started_at, 'UTC')" {
		t.Errorf("timeBucket = %q", got)
	}
	if got := byteOrder("k1"); got != `k1 COLLATE "C"` {
		t.Errorf("byteOrder = %q", got)
	}
	// Every measure the builder knows is one of the catalog's.
	for name := range measureSQL {
		if _, ok := core.MeasureByName(name); !ok {
			t.Errorf("measureSQL has %s, which the catalog lacks", name)
		}
	}
}

// TestMeasureIndex: measureIndex counts only the measure columns, so it skips each by key and the time bucket,
// and answers -1 for a measure the query does not ask for, a key column and the time column.
func TestMeasureIndex(t *testing.T) {
	q := core.QuerySpec{Measures: []string{"calls", "cost_usd", "cache_share"}, By: []string{"operation", "vendor"}, Interval: "hour"}
	res := &core.QueryResult{Columns: columns(q)}
	for name, want := range map[string]int{
		"calls": 0, "cost_usd": 1, "cache_share": 2,
		"errors": -1, "operation": -1, "vendor": -1, "hour": -1,
	} {
		if got := measureIndex(res, name); got != want {
			t.Errorf("measureIndex(%s) = %d, want %d", name, got, want)
		}
	}
	if got := measureIndex(&core.QueryResult{Columns: columns(core.QuerySpec{Measures: []string{"calls"}})}, "calls"); got != 0 {
		t.Errorf("without keys: measureIndex(calls) = %d, want 0", got)
	}
}
