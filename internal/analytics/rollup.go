// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The hourly rollup, calls_hourly: one row per project, hour and the rollup's dimensions, with the sums and counts
// every rollup measure reads and two 64-bucket histograms. The store recomputes an hour from the ledger with
// RefreshSQL; a rollup or mixed plan reads the rollup through rollupSource, with the formulas of rollupSQL.

// The limits of the rollups. Each is a number of the spec, and each has a test that crosses it.
const (
	MaxRebuildDays = 400              // the longest window a rebuild marks, the query's own range limit
	RefreshTimeout = 60 * time.Second // the statement timeout of each hour's refresh
	RefreshBatch   = 50               // the hours one RefreshRollups call of a round recomputes
	RoundBudget    = 50 * time.Second // how long one round of the job keeps refreshing
)

// histBuckets is the number of buckets of a histogram; bucket 63 is open.
const histBuckets = 64

// histFactor is the ratio of a bucket's upper bound to its lower one.
const histFactor = 1.25

// histBucket is the bucket of a value of ms milliseconds: 0 up to 1 ms, else min(63, ceil(ln(ms) / ln(1.25))). So
// bucket b holds (1.25^(b-1), 1.25^b] and bucket 63 every value above 1.25^62.
func histBucket(ms int64) int {
	return histBucketOf(float64(ms))
}

// histBucketOf is histBucket of a value that need not be whole.
func histBucketOf(v float64) int {
	if v <= 1 {
		return 0
	}
	return min(histBuckets-1, int(math.Ceil(math.Log(v)/math.Log(histFactor))))
}

// histValue is the value a percentile reads from bucket b: 1 for bucket 0, 1.25^62 for the open bucket 63, else
// the geometric middle 1.25^(b - 0.5), which is within 12% of every value in the bucket.
func histValue(b int) float64 {
	switch {
	case b <= 0:
		return 1
	case b >= histBuckets-1:
		return math.Pow(histFactor, histBuckets-2)
	}
	return math.Pow(histFactor, float64(b)-0.5)
}

// histPercentile is the p-th percentile of histogram h: the value of the first bucket whose running count reaches
// p times the total. False when h counts nothing.
func histPercentile(h []int64, p float64) (float64, bool) {
	var total int64
	for _, n := range h {
		total += n
	}
	if total == 0 {
		return 0, false
	}
	var run int64
	for b, n := range h {
		run += n
		if float64(run) >= p*float64(total) {
			return histValue(b), true
		}
	}
	return histValue(len(h) - 1), true
}

// HistogramCounts turns a list of bucket numbers into the 64 counts of a histogram. A number outside 0 to 63
// counts in the nearest bucket.
func HistogramCounts(buckets []int32) []int64 {
	out := make([]int64, histBuckets)
	for _, b := range buckets {
		out[min(max(int(b), 0), histBuckets-1)]++
	}
	return out
}

// histBucketSQL is histBucket in SQL, over a column of milliseconds.
func histBucketSQL(ms string) string {
	return "LEAST(63, GREATEST(0, CEIL(LN(GREATEST(" + ms + ", 1)::float8) / LN(1.25::float8))))::int"
}

// rollupDims are the dimension columns of calls_hourly under the ledger's column names; tagged follows them.
var rollupDims = []string{"operation", "grp", "variant", "model", "vendor", "vendor_model", "tier", "status", "error_kind",
	"cache_status", "caller", "source", "trusted", "payer"}

// rollupCounts are the sum and count columns of calls_hourly, in the order RefreshSQL answers them and the
// store writes them; latency_hist and ttft_hist follow them.
var rollupCounts = []string{"attempts", "ok_attempts", "cost_usd", "wasted_cost_usd", "input_tokens", "cache_read_tokens",
	"cache_write_tokens", "cache_write_long_tokens", "reasoning_tokens", "output_tokens", "units", "length_stops",
	"unpriced_rows", "unpriced_calls", "drift_cost_usd", "drift_vendor_cost_usd", "first_attempts", "last_ok",
	"last_failed", "fell_back_calls"}

// RollupColumns are the columns of calls_hourly the store writes for one group, in the order of a RefreshSQL row
// with its two bucket lists made histograms: project and hour, the dimensions, tagged, the counts, latency_hist and
// ttft_hist.
var RollupColumns = slices.Concat([]string{"project", "hour"}, rollupDims, []string{"tagged"}, rollupCounts,
	[]string{"latency_hist", "ttft_hist"})

// aliasR matches the alias r of a column in the SQL of unpricedSQL and driftSQL.
var aliasR = regexp.MustCompile(`\br\.`)

// realias is sql, a condition over the alias r, over alias instead.
func realias(sql, alias string) string {
	return aliasR.ReplaceAllString(sql, alias+".")
}

// rowCountsSQL is the select list that turns one ledger row, aliased r, into its share of a rollup row: one count
// column per rollupCounts entry, then latency_b and ttft_b, the row's histogram buckets (null for a row the
// histogram does not count). The tests are the raw measures' own (measures.go), so a rollup answers what the raw
// read answers: a row is unpriced and drifts as the raw read says. A row is the last attempt of its call when no
// row of the same project and call id has a higher attempt; it counts in unpriced_calls only when no earlier
// attempt of its call is unpriced, so a call counts once however many of its attempts are unpriced.
func rowCountsSQL() string {
	unpriced := "(" + unpricedSQL + ")"
	earlierUnpriced := "EXISTS (SELECT 1 FROM calls x WHERE x.call_id = r.call_id AND x.project = r.project AND x.attempt < r.attempt AND (" +
		realias(unpricedSQL, "x") + "))"
	last := "NOT EXISTS (SELECT 1 FROM calls x WHERE x.call_id = r.call_id AND x.project = r.project AND x.attempt > r.attempt)"
	drift := "(" + driftSQL + ")"
	flag := func(cond string) string { return "(" + cond + ")::int::bigint" }
	cols := []string{
		"1::bigint AS attempts",
		flag("r.status = 'ok'") + " AS ok_attempts",
		"r.cost_usd",
		"CASE WHEN r.status <> 'ok' THEN r.cost_usd ELSE 0 END::numeric(18,9) AS wasted_cost_usd",
		"r.input_tokens", "r.cache_read_tokens", "r.cache_write_tokens", "r.cache_write_long_tokens", "r.reasoning_tokens",
		"r.output_tokens", "r.units",
		flag("r.status = 'ok' AND r.finish_reason = 'length'") + " AS length_stops",
		flag(unpriced) + " AS unpriced_rows",
		flag(unpriced+" AND NOT "+earlierUnpriced) + " AS unpriced_calls",
		"CASE WHEN " + drift + " THEN r.cost_usd ELSE 0 END::numeric(18,9) AS drift_cost_usd",
		"CASE WHEN " + drift + " THEN r.vendor_cost_usd ELSE 0 END::numeric(18,9) AS drift_vendor_cost_usd",
		flag("r.attempt = 1") + " AS first_attempts",
		flag("r.status = 'ok' AND "+last) + " AS last_ok",
		flag("r.status <> 'ok' AND "+last) + " AS last_failed",
		flag("r.status = 'ok' AND r.attempt > 1 AND "+last) + " AS fell_back_calls",
		"CASE WHEN r.status = 'ok' THEN " + histBucketSQL("r.latency_ms") + " END AS latency_b",
		"CASE WHEN r.status = 'ok' AND r.stream THEN " + histBucketSQL("r.ttft_ms") + " END AS ttft_b",
	}
	return strings.Join(cols, ",\n  ")
}

// RefreshSQL is the statement that recomputes one hour of the rollup, with the project as $1 and the hour's start
// as $2: one row per group of the hour's ledger rows by the rollup's dimensions and tagged, with every sum and
// count computed in SQL (money stays exact numeric) and each histogram as the list of its rows' bucket numbers,
// null when it counts no row. Its columns are RollupColumns without project and hour.
func RefreshSQL() string {
	dims := make([]string, len(rollupDims))
	for i, d := range rollupDims {
		dims[i] = "x." + d
	}
	sums := make([]string, len(rollupCounts))
	for i, c := range rollupCounts {
		sums[i] = "sum(x." + c + ")"
		if !strings.HasSuffix(c, "_usd") && c != "units" {
			sums[i] += "::bigint"
		}
	}
	keys := append(slices.Clone(dims), "x.tagged")
	group := make([]string, len(keys))
	for i := range keys {
		group[i] = strconv.Itoa(i + 1)
	}
	return "SELECT " + strings.Join(keys, ", ") + ",\n  " + strings.Join(sums, ", ") + ",\n" +
		"  array_agg(x.latency_b) FILTER (WHERE x.latency_b IS NOT NULL),\n" +
		"  array_agg(x.ttft_b) FILTER (WHERE x.ttft_b IS NOT NULL)\n" +
		"FROM (SELECT " + prefixed("r.", rollupDims) + ", r.run <> '' AS tagged,\n  " + rowCountsSQL() + "\n" +
		"  FROM calls r WHERE r.project = $1 AND r.started_at >= $2 AND r.started_at < $2 + interval '1 hour') AS x\n" +
		"GROUP BY " + strings.Join(group, ", ")
}

// prefixed is each column with prefix, separated by commas.
func prefixed(prefix string, cols []string) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = prefix + c
	}
	return strings.Join(out, ", ")
}

// rawColumns are the ledger columns rowCountsSQL and the rollup's dimensions read.
var rawColumns = slices.Concat(rollupDims, []string{"project", "call_id", "attempt", "run", "started_at", "finish_reason",
	"stream", "input_tokens", "cache_read_tokens", "cache_write_tokens", "cache_write_long_tokens", "reasoning_tokens",
	"output_tokens", "units", "vendor_cost_usd", "cost_usd", "cost_source", "latency_ms", "ttft_ms"})

// histArraySQL is the 64-count histogram of one row whose bucket is the column b: a 1 at the bucket, all zeros when
// b is null.
func histArraySQL(b string) string {
	return "CASE WHEN " + b + " IS NULL THEN array_fill(0::bigint, ARRAY[64]) ELSE array_fill(0::bigint, ARRAY[" + b +
		"]) || 1::bigint || array_fill(0::bigint, ARRAY[63 - " + b + "]) END"
}

// rollupRelation is the relation a rollup or mixed plan reads, over the placeholders of the project, the window
// [since, until) and the rollup hours [a, b), each used once (a one-row subquery w names them for the rest):
// rollup-shaped rows, each with the ledger's dimension columns, run (what the tagged filter reads: "tagged" or ""),
// started_at (the hour, for a rollup row) and the columns of rollupCounts and the histograms. The calls_hourly rows
// of the hours in [a, b) that are not dirty, UNION ALL the ledger rows of the edges [since, a) and [b, until) and of
// the dirty hours in [a, b), each projected into the same columns: an hour marked for recomputing reads raw until
// the job has recomputed it, so the answer never lags the ledger.
func rollupRelation(project, since, until, a, b string) string {
	params := "(SELECT " + project + "::text AS project, " + since + "::timestamptz AS since, " + until +
		"::timestamptz AS until, " + a + "::timestamptz AS a, " + b + "::timestamptz AS b) AS w"
	rollup := "SELECT " + prefixed("h.", rollupDims) + ", CASE WHEN h.tagged THEN 'tagged' ELSE '' END AS run, h.hour AS started_at, " +
		prefixed("h.", rollupCounts) + ", h.latency_hist, h.ttft_hist\n" +
		"  FROM calls_hourly h WHERE h.project = w.project AND h.hour >= w.a AND h.hour < w.b\n" +
		"  AND NOT EXISTS (SELECT 1 FROM calls_hourly_dirty d WHERE d.project = h.project AND d.hour = h.hour)"
	// The ledger rows the relation reads raw: three range scans, so each uses the (project, started_at) index with
	// its own bounds, never one scan of the whole window. The dirty hours' rows come from a LATERAL subquery that
	// OFFSET 0 keeps Postgres from flattening into a join: inside it each hour's bounds are parameters, which the
	// planner costs as one narrow range, so it reads every dirty hour with the index. As a join it costs each dirty
	// hour at a ninth of the ledger, and once the statistics of calls_hourly_dirty still count the hours a refresh has
	// just emptied, it scans the whole ledger instead.
	cols := prefixed("r.", rawColumns)
	ledger := "(SELECT " + cols + " FROM calls r WHERE r.project = w.project AND r.started_at >= w.since AND r.started_at < w.a\n" +
		"    UNION ALL SELECT " + cols + " FROM calls r WHERE r.project = w.project AND r.started_at >= w.b AND r.started_at < w.until\n" +
		"    UNION ALL SELECT " + cols + " FROM calls_hourly_dirty d CROSS JOIN LATERAL (SELECT " + cols + " FROM calls r\n" +
		"      WHERE r.project = d.project AND r.started_at >= d.hour AND r.started_at < d.hour + interval '1 hour' OFFSET 0) AS r\n" +
		"      WHERE d.project = w.project AND d.hour >= w.a AND d.hour < w.b) AS r"
	raw := "SELECT " + prefixed("x.", rollupDims) + ", x.run, x.started_at, " + prefixed("x.", rollupCounts) + ",\n    " +
		histArraySQL("x.latency_b") + " AS latency_hist,\n    " + histArraySQL("x.ttft_b") + " AS ttft_hist\n" +
		"  FROM (SELECT " + prefixed("r.", rollupDims) + ", r.run, r.started_at,\n  " + rowCountsSQL() + "\n" +
		"    FROM " + ledger + ") AS x"
	return "(SELECT v.* FROM " + params + " CROSS JOIN LATERAL (" + rollup + "\nUNION ALL\n" + raw + ") AS v)"
}

// rollupNoJIT turns JIT compiling off for the rest of the transaction of the query's statements. A rollup read
// runs it first.
const rollupNoJIT = "SELECT set_config('jit', 'off', true)"

// rollupSource is rowSource on a rollup or mixed plan: the rows of rollupRelation over window i with the where
// filters applied, the key columns added when keyed. The relation names its columns as the ledger does, so the
// filters, the by columns and the time buckets read it as they read the ledger. Both grains read it as it is: its
// columns already count each call once, by its last attempt.
func (b *builder) rollupSource(i int, keyed bool, args *[]any) (string, error) {
	project, since, until := b.windowParams(i, args)
	p := b.windows[i].plan
	*args = append(*args, p.RollupSince, p.RollupUntil)
	n := len(*args)
	from, to := placeholder(n-1), placeholder(n)
	cond, err := b.where(args)
	if err != nil {
		return "", err
	}
	if cond != "" {
		cond = " WHERE " + cond
	}
	sel := []string{"u.*"}
	if keyed {
		sel = append(sel, b.selectKeys(i)...)
	}
	return "(SELECT " + strings.Join(sel, ", ") + " FROM " + rollupRelation(project, since, until, from, to) + " AS u" + cond + ")", nil
}

// lastAttempts is the calls the rollup counts: each by its last attempt.
const lastAttempts = "(r.last_ok + r.last_failed)"

// sumOf is the sum of a rollup column over the rows aliased r, 0 when there is none.
func sumOf(col string) string {
	return "coalesce(sum(r." + col + "), 0)::float8"
}

// histPercentileSQL is histPercentile in SQL: the p-th percentile of the histogram column hist summed over the rows
// aliased r, 0 when it counts nothing. A scalar subquery reads the 64 sums with their running count and takes the
// value of the first bucket whose running count reaches p times the total.
func histPercentileSQL(p, hist string) string {
	sums := make([]string, histBuckets)
	for i := range sums {
		sums[i] = "sum(r." + hist + "[" + strconv.Itoa(i+1) + "])"
	}
	value := "CASE WHEN h.i = 1 THEN 1::float8 WHEN h.i = " + strconv.Itoa(histBuckets) + " THEN power(1.25::float8, " +
		strconv.Itoa(histBuckets-2) + ") ELSE power(1.25::float8, (h.i - 1.5)::float8) END"
	return "coalesce((SELECT " + value + " FROM (SELECT u.i, sum(u.n) OVER (ORDER BY u.i) AS run, sum(u.n) OVER () AS total\n" +
		"    FROM unnest(ARRAY[" + strings.Join(sums, ", ") + "]) WITH ORDINALITY AS u(n, i)) AS h\n" +
		"  WHERE h.total > 0 AND h.run >= " + p + " * h.total ORDER BY h.i LIMIT 1), 0)::float8"
}

// rollupSQL is the SQL of each measure over rollup-shaped rows aliased r (rollupRelation), at either grain unless
// rollupExpr says otherwise. Each yields float8, never null; money is summed as exact numerics. A measure missing
// here never reads the rollup (the planner reads raw).
var rollupSQL = map[string]string{
	"attempts":                sumOf("attempts"),
	"errors":                  "(coalesce(sum(r.attempts), 0) - coalesce(sum(r.ok_attempts), 0))::float8",
	"calls":                   sumOf("first_attempts"),
	"failed_calls":            sumOf("last_failed"),
	"error_rate":              ratio("sum(r.last_failed)", "sum"+lastAttempts),
	"fallback_rate":           ratio("sum(r.fell_back_calls)", "sum"+lastAttempts),
	"cost_usd":                sumOf("cost_usd"),
	"wasted_cost_usd":         sumOf("wasted_cost_usd"),
	"cost_per_call_usd":       ratio("sum(r.cost_usd)", "sum"+lastAttempts),
	"input_tokens":            sumOf("input_tokens"),
	"cache_read_tokens":       sumOf("cache_read_tokens"),
	"cache_write_tokens":      sumOf("cache_write_tokens"),
	"cache_write_long_tokens": sumOf("cache_write_long_tokens"),
	"reasoning_tokens":        sumOf("reasoning_tokens"),
	"output_tokens":           sumOf("output_tokens"),
	"units":                   sumOf("units"),
	"cache_share": ratio("sum(r.cache_read_tokens)",
		"sum(r.input_tokens + r.cache_read_tokens + r.cache_write_tokens + r.cache_write_long_tokens)"),
	"latency_p50_ms":  histPercentileSQL("0.5", "latency_hist"),
	"latency_p95_ms":  histPercentileSQL("0.95", "latency_hist"),
	"latency_p99_ms":  histPercentileSQL("0.99", "latency_hist"),
	"ttft_p50_ms":     histPercentileSQL("0.5", "ttft_hist"),
	"ttft_p95_ms":     histPercentileSQL("0.95", "ttft_hist"),
	"truncated_share": ratio("sum(r.length_stops)", "sum(r.ok_attempts)"),
	"unpriced_calls":  sumOf("unpriced_calls"),
	"price_drift":     ratio("sum(r.drift_cost_usd)", "sum(r.drift_vendor_cost_usd)"),
}

// rollupPercentiles are the measures a rollup reads from a histogram: approximate, within 12%.
var rollupPercentiles = []string{"latency_p50_ms", "latency_p95_ms", "latency_p99_ms", "ttft_p50_ms", "ttft_p95_ms"}

// rollupExpr is the SQL of measure m at grain over rollup-shaped rows: at the calls grain calls counts the last
// attempts. A measure the rollup does not hold is 0, as measureExpr makes a measure post computes; the planner
// never reads the rollup for one.
func rollupExpr(grain, m string) string {
	if grain == core.GrainCalls && m == "calls" {
		return "coalesce(sum" + lastAttempts + ", 0)::float8"
	}
	if sql, ok := rollupSQL[m]; ok {
		return sql
	}
	return afterAggregation
}
