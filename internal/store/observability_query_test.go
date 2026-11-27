// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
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
	res, err := st.Query(context.Background(), ledgerProject, q, time.Now())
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
	// raw: the source and the exact answer of the ledger read (a past window would read the rollup).
	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: fourMeasures, Raw: true}))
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
	_, err := new(store.PG).Query(context.Background(), ledgerProject, core.QuerySpec{Measures: []string{"calls"}, Limit: 51}, time.Now())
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

// cleanAttempt is a ledger row with no usage, at latency ms: queryAttempt with every token count 0.
func cleanAttempt(callID string, attempt int, op, vendor, status string, cost float64, latency int64, at time.Time) core.CallRow {
	r := queryAttempt(callID, attempt, op, vendor, status, cost, at)
	r.Usage = core.Usage{}
	r.LatencyMS, r.TTFTMS = latency, 0
	if status != "ok" {
		r.FinishReason = ""
	}
	return r
}

// queryValues runs q and returns its totals by measure name.
func queryValues(t *testing.T, st *store.PG, q core.QuerySpec) map[string]float64 {
	t.Helper()
	res := queryRun(t, st, q)
	out := map[string]float64{}
	for i, m := range q.Measures {
		if res.Totals.Values[i] == nil {
			t.Fatalf("%s is null", m)
		}
		out[m] = *res.Totals.Values[i]
	}
	return out
}

func near(got, want, tol float64) bool { return got-want <= tol && want-got <= tol }

// TestQueryEveryMeasure: every measure the SQL computes, at each grain it reads, equals the value worked out by
// hand from rows chosen so that each is known.
func TestQueryEveryMeasure(t *testing.T) {
	st := testdb.Store(t)
	at := func(m int) time.Time { return queryT0.Add(time.Duration(m) * time.Minute) }
	a, b, c, d, e, f, g := core.NewID(), core.NewID(), core.NewID(), core.NewID(), core.NewID(), core.NewID(), core.NewID()

	// A and B fall back from fake-a to fake-b. A's call runs from its first start to 1 s + 200 ms later, B's 800 ms.
	a1 := cleanAttempt(a, 1, "support.reply", "fake-a", "error", 0.000001, 100, at(1))
	a2 := cleanAttempt(a, 2, "support.reply", "fake-b", "ok", 0.000002, 200, at(1).Add(time.Second))
	a2.Usage = core.Usage{InputTokens: 100, CacheReadTokens: 50, OutputTokens: 10}
	b1 := cleanAttempt(b, 1, "support.reply", "fake-a", "error", 0, 50, at(2))
	b2 := cleanAttempt(b, 2, "support.reply", "fake-b", "ok", 0.000003, 300, at(2).Add(500*time.Millisecond))
	// C is a plain call that writes the cache; D streamed and stopped on length.
	c1 := cleanAttempt(c, 1, "support.reply", "fake-a", "ok", 0.000004, 400, at(3))
	c1.Usage = core.Usage{InputTokens: 200, CacheWriteTokens: 20, CacheWriteLongTokens: 10, Units: 2.5}
	d1 := cleanAttempt(d, 1, "support.reply", "fake-a", "ok", 0.000005, 500, at(4))
	d1.Stream, d1.TTFTMS, d1.FinishReason = true, 120, "length"
	d1.Usage = core.Usage{ReasoningTokens: 8, OutputTokens: 30}
	// E ran with usage no price covers; F's computed cost is twice what the vendor reported; G failed.
	e1 := cleanAttempt(e, 1, "support.reply", "fake-a", "ok", 0, 600, at(5))
	e1.CostSource, e1.Usage = core.CostNone, core.Usage{InputTokens: 7}
	f1 := cleanAttempt(f, 1, "support.reply", "fake-a", "ok", 0.002, 700, at(6))
	vendorCost := 0.001
	f1.Usage.VendorCostUSD = &vendorCost
	g1 := cleanAttempt(g, 1, "support.reply", "fake-a", "error", 0, 80, at(7))
	queryInsert(t, st, a1, a2, b1, b2, c1, d1, e1, f1, g1)

	want := map[string]map[string]float64{
		core.GrainAttempts: {
			"calls": 7, "attempts": 9, "errors": 3, "cost_usd": 0.002015, "wasted_cost_usd": 0.000001,
			"input_tokens": 307, "cache_read_tokens": 50, "cache_write_tokens": 20, "cache_write_long_tokens": 10,
			"reasoning_tokens": 8, "output_tokens": 40, "units": 2.5,
			"cache_share": 50.0 / (307 + 50 + 20 + 10),
			// ok attempts: 200 300 400 500 600 700 ms
			"latency_p50_ms": 450, "latency_p95_ms": 675, "latency_p99_ms": 695,
			"ttft_p50_ms": 120, "ttft_p95_ms": 120, "truncated_share": 1.0 / 6, "unpriced_calls": 1, "price_drift": 2,
		},
		core.GrainCalls: {
			"calls": 7, "failed_calls": 1, "error_rate": 1.0 / 7, "fallback_rate": 2.0 / 7, "cost_usd": 0.002015,
			"cost_per_call_usd": 0.002015 / 7,
			// calls: 80 400 500 600 700 800 1200 ms; p95 is 800 + 0.7 * 400
			"call_latency_p95_ms": 1080,
		},
	}
	// Every measure the SQL computes is checked at each grain it reads.
	for _, m := range core.Measures {
		if m.AfterAggregation {
			continue
		}
		for _, grain := range []string{core.GrainAttempts, core.GrainCalls} {
			if _, ok := want[grain][m.Name]; !ok && (m.Grain == grain || m.Grain == core.GrainBoth) {
				t.Errorf("%s at grain %s has no expected value", m.Name, grain)
			}
		}
	}
	for grain, values := range want {
		var measures []string
		for m := range values {
			measures = append(measures, m)
		}
		// raw: the exact percentiles of the ledger read (a past window would read the rollup's histograms).
		got := queryValues(t, st, queryWindow(core.QuerySpec{Grain: grain, Measures: measures, Raw: true}))
		for m, w := range values {
			if !near(got[m], w, 1e-9) {
				t.Errorf("%s at grain %s: %.12f, want %.12f", m, grain, got[m], w)
			}
		}
	}
}

// TestQueryCallsGrain: at the calls grain a call's dimensions come from its last attempt, its cost is summed over
// its attempts and its latency runs from its first start to its last end; filters apply to the calls.
func TestQueryCallsGrain(t *testing.T) {
	st := testdb.Store(t)
	a, b, c := core.NewID(), core.NewID(), core.NewID()
	queryInsert(t, st,
		queryAttempt(a, 1, "support.reply", "fake-a", "error", 0.000001001, queryT0.Add(1*time.Minute)),
		queryAttempt(a, 2, "support.reply", "fake-b", "ok", 0.000001002, queryT0.Add(2*time.Minute)),
		queryAttempt(b, 1, "support.reply", "fake-a", "ok", 0.000001003, queryT0.Add(3*time.Minute)),
		queryAttempt(b, 2, "support.reply", "fake-a", "ok", 0.000001004, queryT0.Add(4*time.Minute)),
		queryAttempt(c, 1, "support.reply", "fake-b", "ok", 0.000001005, queryT0.Add(5*time.Minute)),
	)
	res := queryRun(t, st, queryWindow(core.QuerySpec{Grain: core.GrainCalls, Measures: []string{"calls", "cost_usd"}, By: []string{"vendor"}}))
	got := map[string]string{}
	for _, r := range res.Rows {
		got[r.Keys[0]] = queryVals(r.Values)
	}
	// A fell back to fake-b: it is one call there, with both attempts' cost, and none on fake-a.
	want := map[string]string{"fake-b": "2.000000000 0.000003008", "fake-a": "1.000000000 0.000002007"}
	if !reflect.DeepEqual(got, want) || queryVals(res.Totals.Values) != "3.000000000 0.000005015" {
		t.Fatalf("by vendor: rows %v totals %s, want %v", got, queryVals(res.Totals.Values), want)
	}

	// A's call runs from its first start to its second attempt's end: a minute and 120 ms.
	v := queryValues(t, st, queryWindow(core.QuerySpec{Measures: []string{"call_latency_p95_ms"}, Where: "call_id:" + a}))
	if v["call_latency_p95_ms"] != 60120 {
		t.Fatalf("call latency %v, want 60120", v["call_latency_p95_ms"])
	}

	// vendor:fake-a at the calls grain keeps the calls whose last attempt ran there: B only, not A.
	v = queryValues(t, st, queryWindow(core.QuerySpec{Grain: core.GrainCalls, Measures: []string{"calls"}, Where: "vendor:fake-a"}))
	if v["calls"] != 1 {
		t.Fatalf("calls grain vendor:fake-a: %v calls, want 1", v["calls"])
	}
	v = queryValues(t, st, queryWindow(core.QuerySpec{Measures: []string{"calls"}, Where: "vendor:fake-a"}))
	if v["calls"] != 2 {
		t.Fatalf("attempts grain vendor:fake-a: %v calls, want 2", v["calls"])
	}
	// cost:>0.000002 reads a call's summed cost: A and B, though no attempt costs that much.
	v = queryValues(t, st, queryWindow(core.QuerySpec{Grain: core.GrainCalls, Measures: []string{"calls"}, Where: "cost:>0.000002"}))
	if v["calls"] != 2 {
		t.Fatalf("calls grain cost:>0.000002: %v calls, want 2", v["calls"])
	}

	// error_rate with no grain reads calls: no call's last attempt failed, though one attempt did.
	res = queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"error_rate", "failed_calls"}}))
	if queryVals(res.Totals.Values) != "0.000000000 0.000000000" {
		t.Fatalf("error_rate with no grain: %s, want 0 0", queryVals(res.Totals.Values))
	}

	// A series at the calls grain buckets each call by its first start.
	res = queryRun(t, st, queryWindow(core.QuerySpec{Grain: core.GrainCalls, Measures: []string{"calls"}, Interval: "hour"}))
	if len(res.Rows) != 1 || res.Rows[0].Keys[0] != "2026-11-20T10:00:00Z" || *res.Rows[0].Values[0] != 3 {
		t.Fatalf("calls by hour: %+v", res.Rows)
	}
}

// TestQueryGrainMismatch: a measure the grain cannot read is refused with the grain it needs.
func TestQueryGrainMismatch(t *testing.T) {
	st := testdb.Store(t)
	for _, c := range []struct {
		q   core.QuerySpec
		msg string
	}{
		{core.QuerySpec{Grain: core.GrainCalls, Measures: []string{"latency_p95_ms"}}, "latency_p95_ms reads attempts: use grain attempts (bobr query without --calls)"},
		{core.QuerySpec{Grain: core.GrainAttempts, Measures: []string{"error_rate"}}, "error_rate reads calls: use grain calls (bobr query --calls)"},
		{core.QuerySpec{Measures: []string{"error_rate", "attempts"}}, "error_rate reads calls and attempts reads attempts: ask for them in two queries"},
	} {
		_, err := st.Query(context.Background(), ledgerProject, queryWindow(c.q), time.Now())
		if !errors.Is(err, core.ErrInvalid) || err.Error() != c.msg {
			t.Errorf("%+v: %v, want %q", c.q, err, c.msg)
		}
	}
}

// TestQueryTopNOthers: the fold of a breakdown sums to the totals, and a ratio in _other is computed over its own
// rows, not averaged over its keys.
func TestQueryTopNOthers(t *testing.T) {
	st := testdb.Store(t)
	var rows []core.CallRow
	pooledRead, pooledAll := 0.0, 0.0
	meanShare := 0.0
	for i := 1; i <= 12; i++ {
		r := cleanAttempt(core.NewID(), 1, fmt.Sprintf("load.op%02d", i), "fake-a", "ok", 0.000001, 100, queryT0.Add(time.Duration(i)*time.Minute))
		r.Usage = core.Usage{InputTokens: int64(10 * i), CacheReadTokens: 10}
		rows = append(rows, r)
		if i > 5 {
			pooledRead += 10
			pooledAll += float64(10*i + 10)
			meanShare += 10 / float64(10*i+10) / 7
		}
	}
	queryInsert(t, st, rows...)
	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"calls", "cache_share"}, By: []string{"operation"}, Limit: 5}))
	if len(res.Rows) != 6 {
		t.Fatalf("%d rows, want 6: %+v", len(res.Rows), res.Rows)
	}
	sum := 0.0
	for _, r := range res.Rows {
		sum += *r.Values[0]
	}
	other := res.Rows[5]
	if !reflect.DeepEqual(other.Keys, []string{"_other"}) || *other.Values[0] != 7 || sum != *res.Totals.Values[0] || sum != 12 {
		t.Fatalf("rows %+v: want _other last with 7 calls, the 6 rows summing to the totals' 12", res.Rows)
	}
	share := *other.Values[1]
	if !near(share, pooledRead/pooledAll, 1e-12) || near(share, meanShare, 1e-4) {
		t.Fatalf("_other cache_share %v, want %v over its rows (not the mean of its keys' shares, %v)", share, pooledRead/pooledAll, meanShare)
	}
}

// compareLines prints each row as "keys value previous delta" for the first measure.
func compareLines(t *testing.T, res *core.QueryResult) []string {
	t.Helper()
	var out []string
	for _, r := range res.Rows {
		if len(r.Previous) != len(r.Values) || len(r.Delta) != len(r.Values) {
			t.Fatalf("row %+v lacks previous or delta", r)
		}
		out = append(out, fmt.Sprintf("%v %v %v %v", r.Keys, *r.Values[0], *r.Previous[0], *r.Delta[0]))
	}
	return out
}

// TestQueryCompare: with compare every row and the totals get the earlier window's values and the change, and
// ordering by delta ranks the keys by that change.
func TestQueryCompare(t *testing.T) {
	st := testdb.Store(t)
	var rows []core.CallRow
	add := func(op string, n int, at time.Time) {
		for i := range n {
			rows = append(rows, queryAttempt(core.NewID(), 1, op, "fake-a", "ok", 0.000001, at.Add(time.Duration(i)*time.Second)))
		}
	}
	// The window is [T0, T0+1h); previous is the hour before. a grows by 3, c by 2, d (only before) falls by 1,
	// b falls by 2.
	add("a", 4, queryT0.Add(10*time.Minute))
	add("a", 1, queryT0.Add(-50*time.Minute))
	add("b", 1, queryT0.Add(10*time.Minute))
	add("b", 3, queryT0.Add(-50*time.Minute))
	add("c", 2, queryT0.Add(20*time.Minute))
	add("d", 1, queryT0.Add(-20*time.Minute))
	// w ran a week before; h runs in two hours of a two-hour window and of the two hours before.
	add("w", 1, queryT0.Add(-7*24*time.Hour+10*time.Minute))
	add("h", 1, queryT0.Add(2*time.Hour+10*time.Minute))
	add("h", 2, queryT0.Add(3*time.Hour+10*time.Minute))
	add("h", 1, queryT0.Add(10*time.Minute))
	queryInsert(t, st, rows...)
	hour := core.QuerySpec{Measures: []string{"calls"}, By: []string{"operation"}, Since: queryT0, Until: queryT0.Add(time.Hour),
		Compare: "previous", Where: "operation:a,b,c,d"}

	q := hour
	q.Order = "delta:calls"
	res := queryRun(t, st, q)
	want := []string{"[a] 4 1 3", "[c] 2 0 2", "[d] 0 1 -1", "[b] 1 3 -2"}
	if got := compareLines(t, res); !reflect.DeepEqual(got, want) {
		t.Fatalf("delta:calls: %q, want %q", got, want)
	}
	if queryVals(res.Totals.Values) != "7.000000000" || queryVals(res.Totals.Previous) != "5.000000000" || queryVals(res.Totals.Delta) != "2.000000000" {
		t.Fatalf("totals %+v", res.Totals)
	}
	q.Order = "-delta:calls"
	if got, want := compareLines(t, queryRun(t, st, q)), []string{"[b] 1 3 -2", "[d] 0 1 -1", "[c] 2 0 2", "[a] 4 1 3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("-delta:calls: %q, want %q", got, want)
	}
	// Limit 2 keeps a and c; _other holds b and d in both windows.
	q.Order, q.Limit = "delta:calls", 2
	if got, want := compareLines(t, queryRun(t, st, q)), []string{"[a] 4 1 3", "[c] 2 0 2", "[_other] 1 4 -3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("delta:calls limit 2: %q, want %q", got, want)
	}
	// Ordered by the measure itself, the keys rank by the current window's calls; d, only before, ranks with 0.
	q.Order, q.Limit = "", 0
	if got, want := compareLines(t, queryRun(t, st, q)), []string{"[a] 4 1 3", "[c] 2 0 2", "[b] 1 3 -2", "[d] 0 1 -1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("-calls: %q, want %q", got, want)
	}

	// With no breakdown, the one row is the totals, with the window before's.
	q = hour
	q.By = nil
	if got, want := compareLines(t, queryRun(t, st, q)), []string{"[] 7 5 2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("no by: %q, want %q", got, want)
	}

	// week reads the same window 7 days earlier.
	q = hour
	q.Compare, q.Where = "week", "operation:w"
	if got, want := compareLines(t, queryRun(t, st, q)), []string{"[w] 0 1 -1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("week: %q, want %q", got, want)
	}

	// With interval hour, each bucket of the previous window is matched to its bucket shifted by the window's length.
	q = core.QuerySpec{Measures: []string{"calls"}, Since: queryT0.Add(2 * time.Hour), Until: queryT0.Add(4 * time.Hour),
		Interval: "hour", Compare: "previous", Where: "operation:h"}
	want = []string{"[2026-11-20T12:00:00Z] 1 1 0", "[2026-11-20T13:00:00Z] 2 0 2"}
	if got := compareLines(t, queryRun(t, st, q)); !reflect.DeepEqual(got, want) {
		t.Fatalf("hour: %q, want %q", got, want)
	}
	q.By = []string{"operation"}
	want = []string{"[h 2026-11-20T12:00:00Z] 1 1 0", "[h 2026-11-20T13:00:00Z] 2 0 2"}
	if got := compareLines(t, queryRun(t, st, q)); !reflect.DeepEqual(got, want) {
		t.Fatalf("hour by operation: %q, want %q", got, want)
	}
}

// TestQueryEchoesFilters: the answer holds the parsed where, and counts only the rows it keeps.
func TestQueryEchoesFilters(t *testing.T) {
	st := testdb.Store(t)
	queryInsert(t, st,
		queryAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, queryT0.Add(1*time.Minute)),
		queryAttempt(core.NewID(), 1, "support.reply", "fake-a", "error", 0.000001, queryT0.Add(2*time.Minute)),
		queryAttempt(core.NewID(), 1, "support.other", "fake-b", "error", 0.000001, queryT0.Add(3*time.Minute)),
		queryAttempt(core.NewID(), 1, "billing.charge", "fake-a", "error", 0.000001, queryT0.Add(4*time.Minute)),
	)
	where := "operation:support.* -status:ok"
	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"attempts"}, By: []string{"operation"}, Where: where}))
	filters, err := analytics.ParseWhere(where)
	if err != nil || !reflect.DeepEqual(res.Filters, filters) || len(filters) != 2 {
		t.Fatalf("filters %+v, want %+v (%v)", res.Filters, filters, err)
	}
	if *res.Totals.Values[0] != 2 || len(res.Rows) != 2 {
		t.Fatalf("rows %+v totals %v, want the 2 failed support rows", res.Rows, *res.Totals.Values[0])
	}
	// An unknown key is refused with the keys.
	_, err = st.Query(context.Background(), ledgerProject, queryWindow(core.QuerySpec{Measures: []string{"calls"}, Where: "nope:1"}), time.Now())
	if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), "unknown key nope; the keys are ") {
		t.Fatalf("nope:1: %v", err)
	}
}

// TestQueryFilterEveryKey: a filter on every key of the catalog, with values of every shape, runs against
// Postgres at both grains and answers rows or an ErrInvalid (400), never a database error (500): each parameter
// has its column's type, and text Postgres refuses is refused before it gets there.
func TestQueryFilterEveryKey(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	queryFive(t, st)
	values := []string{"x", "1", "-1", "1.5", "x*", "1*", "true", ">1", "<=0.5", `""`, `"a b"`, "9223372036854775808",
		"a\x00b", "\xff"}
	for _, d := range core.Dimensions {
		for _, v := range values {
			for _, grain := range []string{core.GrainAttempts, core.GrainCalls} {
				where := d.Name + ":" + v
				q := queryWindow(core.QuerySpec{Grain: grain, Measures: []string{"calls"}, By: []string{"vendor"}, Where: where})
				if _, err := st.Query(ctx, ledgerProject, q, time.Now()); err != nil && !errors.Is(err, core.ErrInvalid) {
					t.Errorf("%q at %s: %v, want rows or an ErrInvalid", where, grain, err)
				}
			}
		}
	}

	// model_version is a bigint: a whole number matches, anything else is a 400 with its message.
	v := queryValues(t, st, queryWindow(core.QuerySpec{Measures: []string{"calls"}, Where: "model_version:2"}))
	if v["calls"] != 3 {
		t.Fatalf("model_version:2: %v calls, want 3", v["calls"])
	}
	for where, want := range map[string]string{
		"model_version:abc": "model_version takes a whole number",
		"model_version:1*":  "model_version takes no prefix",
		"tenant:a\x00b":     "a filter holds a NUL byte or text that is not UTF-8",
	} {
		_, err := st.Query(ctx, ledgerProject, queryWindow(core.QuerySpec{Measures: []string{"calls"}, Where: where}), time.Now())
		if !errors.Is(err, core.ErrInvalid) || err.Error() != want {
			t.Errorf("%q: %v, want an ErrInvalid %q", where, err, want)
		}
	}
}

// TestQueryFilterPrompt: prompt:"" finds the calls a by prompt breakdown shows under "", and each key of that
// breakdown filters back to its own calls, so a chip taken from a row finds the row's calls.
func TestQueryFilterPrompt(t *testing.T) {
	st := testdb.Store(t)
	bare := func(m int) core.CallRow {
		r := queryAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, queryT0.Add(time.Duration(m)*time.Minute))
		r.PromptName, r.PromptVersion = "", 0
		return r
	}
	queryInsert(t, st,
		queryAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, queryT0.Add(1*time.Minute)), // reply@4
		bare(2), bare(3),
	)
	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"calls"}, By: []string{"prompt"}}))
	got := map[string]float64{}
	for _, r := range res.Rows {
		got[r.Keys[0]] = *r.Values[0]
	}
	if want := map[string]float64{"reply@4": 1, "": 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("by prompt: %v, want %v", got, want)
	}
	for key, n := range got {
		for _, grain := range []string{core.GrainAttempts, core.GrainCalls} {
			v := queryValues(t, st, queryWindow(core.QuerySpec{Grain: grain, Measures: []string{"calls"}, Where: `prompt:"` + key + `"`}))
			if v["calls"] != n {
				t.Errorf("prompt:%q at %s: %v calls, want %v", key, grain, v["calls"], n)
			}
		}
	}
	v := queryValues(t, st, queryWindow(core.QuerySpec{Measures: []string{"calls"}, Where: `-prompt:""`}))
	if v["calls"] != 1 {
		t.Fatalf(`-prompt:"": %v calls, want 1`, v["calls"])
	}
}

// TestQueryFilterCostExact: a cost filter compares to the nano-dollar at 18 digits, where a float64 would round
// two costs a nano-dollar apart to one number.
func TestQueryFilterCostExact(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	a, b := core.NewID(), core.NewID()
	queryInsert(t, st,
		queryAttempt(a, 1, "support.reply", "fake-a", "ok", 0, queryT0.Add(1*time.Minute)),
		queryAttempt(b, 1, "support.reply", "fake-a", "ok", 0, queryT0.Add(2*time.Minute)),
	)
	for id, cost := range map[string]string{a: "123456789.123456789", b: "123456789.123456788"} {
		if _, err := st.Pool().Exec(ctx, "UPDATE calls SET cost_usd = $1::numeric WHERE call_id = $2::uuid", cost, id); err != nil {
			t.Fatal(err)
		}
	}
	for where, want := range map[string]float64{
		"cost:123456789.123456789":                     1,
		"cost:123456789.123456789,123456789.123456788": 2,
		"cost:>123456789.123456788":                    1,
		"cost:>=123456789.123456788":                   2,
		"cost:<123456789.123456789":                    1,
		"cost:<=123456789.123456787":                   0,
	} {
		for _, grain := range []string{core.GrainAttempts, core.GrainCalls} {
			v := queryValues(t, st, queryWindow(core.QuerySpec{Grain: grain, Measures: []string{"calls"}, Where: where}))
			if v["calls"] != want {
				t.Errorf("%s at %s: %v calls, want %v", where, grain, v["calls"], want)
			}
		}
	}
}

// TestQueryStatementTimeout: a statement past the timeout answers the 15-second message as ErrInvalid; the
// timeout is set on the query's transaction only.
func TestQueryStatementTimeout(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	run, done := st.QueryRunner(ctx)
	rows, err := run(ctx, "SHOW statement_timeout", nil)
	done()
	if err != nil || len(rows) != 1 || rows[0][0] != "15s" {
		t.Fatalf("statement_timeout %v %v, want 15s", rows, err)
	}

	store.SetQueryTimeout(t, 50*time.Millisecond)
	run, done = st.QueryRunner(ctx)
	defer done()
	_, err = run(ctx, "SELECT pg_sleep(1)", nil)
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "the query ran past 15 seconds; narrow the window, the filter or the breakdown" {
		t.Fatalf("a slow statement: %v", err)
	}
}

// TestQueryBusy: with four queries running for a project, a fifth answers ErrBusy; another project still runs.
func TestQueryBusy(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	gate := st.QueryGate()
	var leaves []func()
	for range 4 {
		leave, ok := gate.Enter("demo")
		if !ok {
			t.Fatal("a slot was refused")
		}
		leaves = append(leaves, leave)
	}
	q := core.QuerySpec{Measures: []string{"calls"}}
	if _, err := st.Query(ctx, "demo", q, time.Now()); !errors.Is(err, analytics.ErrBusy) {
		t.Fatalf("a fifth query: %v, want ErrBusy", err)
	}
	if _, err := st.Query(ctx, "other", q, time.Now()); err != nil {
		t.Fatalf("another project: %v", err)
	}
	leaves[0]()
	if _, err := st.Query(ctx, "demo", q, time.Now()); err != nil {
		t.Fatalf("after a query ended: %v", err)
	}
}

// TestUnpricedMatchesSpend: unpriced_calls by operation is the spend report's UnpricedCalls, on the same rows.
func TestUnpricedMatchesSpend(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := func(m int) time.Time { return queryT0.Add(time.Duration(m) * time.Minute) }
	row := func(callID string, attempt int, op, status string, source core.CostSource, usage core.Usage, cache core.CacheStatus, m int) core.CallRow {
		r := cleanAttempt(callID, attempt, op, "fake-a", status, 0, 100, at(m))
		r.CostSource, r.Usage, r.CacheStatus = source, usage, cache
		return r
	}
	twice := core.NewID()
	queryInsert(t, st,
		row(core.NewID(), 1, "op.tokens", "ok", core.CostNone, core.Usage{InputTokens: 5}, "off", 1), // usage no price covers
		row(core.NewID(), 1, "op.tokens", "ok", core.CostPriceTable, core.Usage{InputTokens: 5}, "off", 2),
		row(core.NewID(), 1, "op.units", "error", core.CostNone, core.Usage{Units: 1}, "off", 3), // units, though it failed
		row(core.NewID(), 1, "op.nousage", "ok", core.CostNone, core.Usage{}, "off", 4),          // ok with no usage
		row(core.NewID(), 1, "op.nousage", "ok", core.CostNone, core.Usage{}, core.CacheHit, 5),  // a cache hit costs nothing
		row(core.NewID(), 1, "op.nousage", "error", core.CostNone, core.Usage{}, "off", 6),       // failed with no usage
		row(twice, 1, "op.twice", "ok", core.CostNone, core.Usage{OutputTokens: 1}, "off", 7),    // one call, two unpriced rows
		row(twice, 2, "op.twice", "ok", core.CostNone, core.Usage{OutputTokens: 1}, "off", 8),
		row(core.NewID(), 1, "op.priced", "ok", core.CostVendorReported, core.Usage{InputTokens: 9}, "off", 9),
	)
	q := queryWindow(core.QuerySpec{Measures: []string{"unpriced_calls"}, By: []string{"operation"}})
	res := queryRun(t, st, q)
	got := map[string]int64{}
	for _, r := range res.Rows {
		got[r.Keys[0]] = int64(*r.Values[0])
	}
	spend, err := st.Spend(ctx, ledgerProject, core.SpendFilter{By: "operation", Since: q.Since, Until: q.Until})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{}
	var total int64
	for _, r := range spend {
		if r.Total {
			total = r.UnpricedCalls
			continue
		}
		want[r.Key] = r.UnpricedCalls
	}
	if !reflect.DeepEqual(got, want) || int64(*res.Totals.Values[0]) != total || total != 4 {
		t.Fatalf("query %v (total %v), spend %v (total %d)", got, *res.Totals.Values[0], want, total)
	}
}
