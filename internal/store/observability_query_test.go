// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// queryT0 is the hour the query tests' rows start in; queryWindow spans it.
var queryT0 = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

func queryWindow(q core.QuerySpec) core.QuerySpec {
	q.Since, q.Until = queryT0.Add(-time.Hour), queryT0.Add(3*time.Hour)
	return q
}

// queryAttempt is a ledger row of the query tests: callRow with a vendor, a status and a cost.
func queryAttempt(callID string, attempt int, op, vendor, status string, cost float64, at time.Time) core.CallRow {
	r := callRow(callID, attempt, op, at)
	r.Vendor, r.Status, r.CostUSD = vendor, status, cost
	if status != "ok" {
		r.ErrorKind, r.HTTPStatus = core.ErrRateLimit, 429
	}
	return r
}

func queryInsert(t *testing.T, st *store.PG, rows ...core.CallRow) {
	t.Helper()
	if n, err := st.InsertCalls(context.Background(), rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert: %d %v", n, err)
	}
}

func queryRun(t *testing.T, st *store.PG, q core.QuerySpec) *core.QueryResult {
	t.Helper()
	res, err := st.Query(context.Background(), ledgerProject, q)
	if err != nil {
		t.Fatalf("query %+v: %v", q, err)
	}
	return res
}

// queryFive inserts 5 rows of 3 calls, costs 0.000000001 apart: call A fails on fake-a then answers on fake-b,
// call B answers on fake-a twice (a second attempt that also answered), call C answers on fake-b.
func queryFive(t *testing.T, st *store.PG) {
	a, b, c := core.NewID(), core.NewID(), core.NewID()
	queryInsert(t, st,
		queryAttempt(a, 1, "support.reply", "fake-a", "error", 0.000001001, queryT0.Add(1*time.Minute)),
		queryAttempt(a, 2, "support.reply", "fake-b", "ok", 0.000001002, queryT0.Add(2*time.Minute)),
		queryAttempt(b, 1, "support.reply", "fake-a", "ok", 0.000001003, queryT0.Add(3*time.Minute)),
		queryAttempt(b, 2, "support.reply", "fake-a", "ok", 0.000001004, queryT0.Add(4*time.Minute)),
		queryAttempt(c, 1, "support.reply", "fake-b", "ok", 0.000001005, queryT0.Add(5*time.Minute)),
	)
}

// queryVals prints values as text: counts whole, money with nine decimals; null as "-".
func queryVals(vs []*float64) string {
	out := ""
	for i, v := range vs {
		if i > 0 {
			out += " "
		}
		if v == nil {
			out += "-"
		} else {
			out += fmt.Sprintf("%.9f", *v)
		}
	}
	return out
}

var fourMeasures = []string{"calls", "attempts", "errors", "cost_usd"}

func TestQueryTotals(t *testing.T) {
	st := testdb.Store(t)
	queryFive(t, st)
	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: fourMeasures}))
	want := "3.000000000 5.000000000 1.000000000 0.000005015"
	if got := queryVals(res.Totals.Values); got != want {
		t.Fatalf("totals %s, want %s", got, want)
	}
	if len(res.Rows) != 1 || len(res.Rows[0].Keys) != 0 || len(res.Totals.Keys) != 0 || !reflect.DeepEqual(res.Rows[0], res.Totals) {
		t.Fatalf("rows %+v, totals %+v: want one row with no keys equal to the totals", res.Rows, res.Totals)
	}
	if res.Source != "raw" || res.Approximate || res.Filters == nil || len(res.Filters) != 0 || len(res.Columns) != 4 {
		t.Fatalf("result %+v", res)
	}
}

func TestQueryBy(t *testing.T) {
	st := testdb.Store(t)
	queryFive(t, st)
	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: fourMeasures, By: []string{"vendor"}}))
	wantCols := []core.Column{
		{Name: "vendor", Kind: "key"},
		{Name: "calls", Kind: "measure", Unit: core.UnitCount, Additive: true},
		{Name: "attempts", Kind: "measure", Unit: core.UnitCount, Additive: true},
		{Name: "errors", Kind: "measure", Unit: core.UnitCount, Additive: true},
		{Name: "cost_usd", Kind: "measure", Unit: core.UnitUSD, Additive: true},
	}
	if !reflect.DeepEqual(res.Columns, wantCols) {
		t.Fatalf("columns %+v", res.Columns)
	}
	// Both vendors served two calls, so they tie on calls and rank by name.
	got := map[string]string{}
	var keys []string
	for _, r := range res.Rows {
		keys = append(keys, r.Keys...)
		got[r.Keys[0]] = queryVals(r.Values)
	}
	want := map[string]string{
		"fake-a": "2.000000000 3.000000000 1.000000000 0.000003008",
		"fake-b": "2.000000000 2.000000000 0.000000000 0.000002007",
	}
	if !reflect.DeepEqual(keys, []string{"fake-a", "fake-b"}) || !reflect.DeepEqual(got, want) {
		t.Fatalf("rows %v %v, want %v", keys, got, want)
	}
	// attempts, errors and cost_usd add up to the totals; calls does not, since call A is in both rows.
	for i := 1; i < 4; i++ {
		sum := 0.0
		for _, r := range res.Rows {
			sum += *r.Values[i]
		}
		if fmt.Sprintf("%.9f", sum) != fmt.Sprintf("%.9f", *res.Totals.Values[i]) {
			t.Errorf("%s: rows sum to %.9f, totals %.9f", fourMeasures[i], sum, *res.Totals.Values[i])
		}
	}
	if *res.Totals.Values[0] != 3 {
		t.Errorf("totals calls %v, want 3", *res.Totals.Values[0])
	}
}

func TestQueryTopN(t *testing.T) {
	st := testdb.Store(t)
	var rows []core.CallRow
	for i := 1; i <= 12; i++ {
		rows = append(rows, queryAttempt(core.NewID(), 1, fmt.Sprintf("load.op%02d", i), "fake-a", "ok", float64(i)*0.000001,
			queryT0.Add(time.Duration(i)*time.Minute)))
	}
	queryInsert(t, st, rows...)

	check := func(order string, top []string) {
		t.Helper()
		res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"calls", "cost_usd"}, By: []string{"operation"}, Order: order, Limit: 5}))
		if len(res.Rows) != 6 {
			t.Fatalf("order %q: %d rows, want 6: %+v", order, len(res.Rows), res.Rows)
		}
		sum := 0.0
		for i, r := range res.Rows {
			sum += *r.Values[0]
			if i < 5 && (len(r.Keys) != 1 || r.Keys[0] != top[i] || *r.Values[0] != 1) {
				t.Errorf("order %q: row %d is %v %s, want %s with 1 call", order, i, r.Keys, queryVals(r.Values), top[i])
			}
		}
		last := res.Rows[5]
		if !reflect.DeepEqual(last.Keys, []string{"_other"}) || *last.Values[0] != 7 {
			t.Errorf("order %q: last row %v %s, want _other with 7 calls", order, last.Keys, queryVals(last.Values))
		}
		if sum != 12 || *res.Totals.Values[0] != 12 {
			t.Errorf("order %q: the rows' calls sum to %v, totals %v; want 12", order, sum, *res.Totals.Values[0])
		}
	}
	// All tie on calls: the first five names by bytes.
	check("", []string{"load.op01", "load.op02", "load.op03", "load.op04", "load.op05"})
	check("-cost_usd", []string{"load.op12", "load.op11", "load.op10", "load.op09", "load.op08"})
	check("cost_usd", []string{"load.op01", "load.op02", "load.op03", "load.op04", "load.op05"})
}

func TestQueryTwoByAndOtherCalls(t *testing.T) {
	st := testdb.Store(t)
	a, b, c, d := core.NewID(), core.NewID(), core.NewID(), core.NewID()
	queryInsert(t, st,
		queryAttempt(a, 1, "support.reply", "fake-a", "error", 0.000001, queryT0.Add(1*time.Minute)),
		queryAttempt(a, 2, "support.reply", "fake-b", "ok", 0.000002, queryT0.Add(2*time.Minute)),
		queryAttempt(b, 1, "support.reply", "fake-a", "ok", 0.000003, queryT0.Add(3*time.Minute)),
		queryAttempt(c, 1, "support.other", "fake-b", "ok", 0.000004, queryT0.Add(4*time.Minute)),
		queryAttempt(d, 1, "support.zeta", "fake-a", "error", 0.000005, queryT0.Add(5*time.Minute)),
		queryAttempt(d, 2, "support.zeta", "fake-b", "ok", 0.000006, queryT0.Add(6*time.Minute)),
	)
	text := func(res *core.QueryResult) []string {
		var out []string
		for _, r := range res.Rows {
			out = append(out, fmt.Sprintf("%v %v", r.Keys, *r.Values[0]))
		}
		return out
	}
	q := queryWindow(core.QuerySpec{Measures: []string{"calls"}, By: []string{"operation", "vendor"}})
	res := queryRun(t, st, q)
	// Call A's two attempts sit in two vendor rows: once in each, once in the totals.
	want := []string{"[support.reply fake-a] 2", "[support.other fake-b] 1", "[support.reply fake-b] 1", "[support.zeta fake-a] 1",
		"[support.zeta fake-b] 1"}
	if got := text(res); !reflect.DeepEqual(got, want) || *res.Totals.Values[0] != 4 {
		t.Fatalf("rows %q totals %v, want %q and 4", got, *res.Totals.Values[0], want)
	}
	// Limit 2 folds the last three pairs; the fold counts the distinct calls of its rows (A and D), not 3.
	q.Limit = 2
	res = queryRun(t, st, q)
	want = []string{"[support.reply fake-a] 2", "[support.other fake-b] 1", "[_other _other] 2"}
	if got := text(res); !reflect.DeepEqual(got, want) || *res.Totals.Values[0] != 4 {
		t.Fatalf("limit 2: rows %q totals %v, want %q and 4", got, *res.Totals.Values[0], want)
	}
}

func TestQueryInterval(t *testing.T) {
	st := testdb.Store(t)
	row := func(model string, at time.Time) core.CallRow {
		r := queryAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, at)
		r.Model = model
		return r
	}
	queryInsert(t, st,
		row("small-1", queryT0.Add(15*time.Minute)),
		row("small-2", queryT0.Add(45*time.Minute)),
		row("small-1", queryT0.Add(2*time.Hour+5*time.Minute)),
	)
	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"attempts"}, Interval: "hour"}))
	var got []string
	for _, r := range res.Rows {
		got = append(got, fmt.Sprintf("%v %v", r.Keys, *r.Values[0]))
	}
	if want := []string{"[2026-11-20T10:00:00Z] 2", "[2026-11-20T12:00:00Z] 1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("hour: rows %q, want %q", got, want)
	}
	wantCols := []core.Column{{Name: "hour", Kind: "time"}, {Name: "attempts", Kind: "measure", Unit: core.UnitCount, Additive: true}}
	if !reflect.DeepEqual(res.Columns, wantCols) || *res.Totals.Values[0] != 3 {
		t.Fatalf("hour: columns %+v totals %v", res.Columns, *res.Totals.Values[0])
	}

	res = queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"attempts"}, By: []string{"model"}, Interval: "day"}))
	got = nil
	for _, r := range res.Rows {
		got = append(got, fmt.Sprintf("%v %v", r.Keys, *r.Values[0]))
	}
	if want := []string{"[small-1 2026-11-20T00:00:00Z] 2", "[small-2 2026-11-20T00:00:00Z] 1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("day by model: rows %q, want %q", got, want)
	}
	if res.Columns[0] != (core.Column{Name: "model", Kind: "key"}) || res.Columns[1] != (core.Column{Name: "day", Kind: "time"}) {
		t.Fatalf("day by model: columns %+v", res.Columns)
	}

	// A week starts on Monday: 2026-11-20 is a Friday.
	res = queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"attempts"}, Interval: "week"}))
	if len(res.Rows) != 1 || res.Rows[0].Keys[0] != "2026-11-16T00:00:00Z" {
		t.Fatalf("week: rows %+v", res.Rows)
	}
}

func TestQueryWindowAndProject(t *testing.T) {
	st := testdb.Store(t)
	since, until := queryT0, queryT0.Add(time.Hour)
	at := func(when time.Time) core.CallRow {
		return queryAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, when)
	}
	elsewhere := at(since.Add(time.Minute))
	elsewhere.Project = "other-project"
	queryInsert(t, st,
		at(since.Add(-time.Microsecond)), // before since
		at(since),                        // at since: counted
		at(since.Add(30*time.Minute)),    // inside: counted
		at(until),                        // at until: not counted
		elsewhere,                        // another project
	)
	res := queryRun(t, st, core.QuerySpec{Measures: []string{"calls"}, Since: since, Until: until})
	if got := *res.Totals.Values[0]; got != 2 {
		t.Fatalf("calls %v, want 2", got)
	}
}

func TestQuerySnapshot(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	queryFive(t, st)
	count := func(run func(context.Context, string, []any) ([][]any, error)) float64 {
		t.Helper()
		rows, err := run(ctx, "SELECT count(*)::float8 FROM calls WHERE project = $1", []any{ledgerProject})
		if err != nil || len(rows) != 1 {
			t.Fatalf("count: %v %v", rows, err)
		}
		return rows[0][0].(float64)
	}

	// Every statement of one query runs in one read-only REPEATABLE READ transaction.
	run, done := st.QueryRunner(ctx)
	defer done()
	for name, want := range map[string]string{"transaction_read_only": "on", "transaction_isolation": "repeatable read"} {
		rows, err := run(ctx, "SHOW "+name, nil)
		if err != nil || len(rows) != 1 || rows[0][0] != want {
			t.Fatalf("SHOW %s: %v %v, want %q", name, rows, err, want)
		}
	}

	// A call that lands between two statements of a query is in neither, so the rows and the totals add up.
	if got := count(run); got != 5 {
		t.Fatalf("first statement counts %v rows, want 5", got)
	}
	queryInsert(t, st, queryAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, queryT0.Add(10*time.Minute)))
	if got := count(run); got != 5 {
		t.Fatalf("second statement counts %v rows, want the first statement's 5", got)
	}
	done()

	// The next query sees it.
	run, done = st.QueryRunner(ctx)
	defer done()
	if got := count(run); got != 6 {
		t.Fatalf("the next query counts %v rows, want 6", got)
	}
}

func TestQueryRefusedTouchesNoDatabase(t *testing.T) {
	// A store with no pool: a query Run refuses answers its 400 error without beginning a transaction.
	_, err := new(store.PG).Query(context.Background(), ledgerProject, core.QuerySpec{Measures: []string{"calls"}, Limit: 51})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "limit must be from 1 to 50, got 51" {
		t.Fatalf("got %v, want the ErrInvalid of the limit", err)
	}
}

func TestQueryIntervalRanksByWindow(t *testing.T) {
	st := testdb.Store(t)
	// fake-b serves one call whose three attempts fall in three hours: 1 call over the window, 1 in each bucket.
	// fake-a serves two calls in one hour. By calls over the window, fake-a ranks first, though fake-b's buckets
	// add up to 3.
	b := core.NewID()
	queryInsert(t, st,
		queryAttempt(b, 1, "support.reply", "fake-b", "error", 0.000001, queryT0.Add(15*time.Minute)),
		queryAttempt(b, 2, "support.reply", "fake-b", "error", 0.000001, queryT0.Add(time.Hour+15*time.Minute)),
		queryAttempt(b, 3, "support.reply", "fake-b", "ok", 0.000001, queryT0.Add(2*time.Hour+15*time.Minute)),
		queryAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, queryT0.Add(20*time.Minute)),
		queryAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, queryT0.Add(25*time.Minute)),
	)
	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"calls"}, By: []string{"vendor"}, Interval: "hour"}))
	var got []string
	for _, r := range res.Rows {
		got = append(got, fmt.Sprintf("%v %v", r.Keys, *r.Values[0]))
	}
	want := []string{"[fake-a 2026-11-20T10:00:00Z] 2", "[fake-b 2026-11-20T10:00:00Z] 1", "[fake-b 2026-11-20T11:00:00Z] 1",
		"[fake-b 2026-11-20T12:00:00Z] 1"}
	if !reflect.DeepEqual(got, want) || *res.Totals.Values[0] != 3 {
		t.Fatalf("rows %q totals %v, want %q and 3", got, *res.Totals.Values[0], want)
	}
	// With limit 1 fake-a is the top key, the same key that leads the rows above, and fake-b folds.
	q := queryWindow(core.QuerySpec{Measures: []string{"calls"}, By: []string{"vendor"}, Interval: "hour", Limit: 1})
	res = queryRun(t, st, q)
	got = nil
	for _, r := range res.Rows {
		got = append(got, fmt.Sprintf("%v %v", r.Keys, *r.Values[0]))
	}
	want = []string{"[fake-a 2026-11-20T10:00:00Z] 2", "[_other 2026-11-20T10:00:00Z] 1", "[_other 2026-11-20T11:00:00Z] 1",
		"[_other 2026-11-20T12:00:00Z] 1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("limit 1: rows %q, want %q", got, want)
	}
}
