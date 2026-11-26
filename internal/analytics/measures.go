// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// unpricedSQL is the test for a row that ran but has no cost, a copy of the store's spendUnpriced: cost source
// none, and either usage that no price covers or a successful call that reported no usage. A cache hit costs
// nothing on purpose. A store test keeps unpriced_calls equal to the spend report's UnpricedCalls.
const unpricedSQL = `r.cost_source = 'none' AND (r.units > 0
         OR r.input_tokens + r.cache_read_tokens + r.cache_write_tokens + r.cache_write_long_tokens
            + r.reasoning_tokens + r.output_tokens > 0
         OR (r.status = 'ok' AND r.cache_status <> 'hit'))`

// driftSQL keeps the rows price_drift reads: a vendor-reported cost and a cost bobr computed itself.
const driftSQL = `r.vendor_cost_usd > 0 AND r.cost_source IN ('price_table', 'estimate')`

// ratio is num over den as float8, 0 when den is 0. Both are SQL. num is cast to numeric, so counts divide as
// numbers rather than integers, and sums of money divide exactly before the one cast to float8.
func ratio(num, den string) string {
	return "coalesce((" + num + ")::numeric / nullif(" + den + ", 0), 0)::float8"
}

// percentile is the p-th continuous percentile of column over the rows filter keeps ("" keeps every row), 0 when
// there is none.
func percentile(p, column, filter string) string {
	sql := "percentile_cont(" + p + ") WITHIN GROUP (ORDER BY " + column + ")"
	if filter != "" {
		sql += " FILTER (WHERE " + filter + ")"
	}
	return "coalesce(" + sql + ", 0)::float8"
}

// measureSQL is the SQL of each measure this package builds, over the rows aliased r: at the attempts grain the
// ledger rows, at the calls grain one row per call (grain_calls.go), which also has failed_attempts. A measure of
// one grain only is read only at that grain (grainOf); calls is the one measure whose SQL differs by grain
// (measureExpr). Each yields float8, never null. Costs are summed as exact numerics and turned to float8 only
// at the end. The measures marked AfterAggregation have no SQL here: post computes them.
var measureSQL = map[string]string{
	"calls":                   "count(DISTINCT r.call_id)::float8",
	"attempts":                "count(*)::float8",
	"errors":                  "(count(*) FILTER (WHERE r.status <> 'ok'))::float8",
	"failed_calls":            "(count(*) FILTER (WHERE r.status <> 'ok'))::float8",
	"error_rate":              ratio("count(*) FILTER (WHERE r.status <> 'ok')", "count(*)"),
	"fallback_rate":           ratio("count(*) FILTER (WHERE r.status = 'ok' AND r.failed_attempts > 0)", "count(*)"),
	"cost_usd":                "coalesce(sum(r.cost_usd), 0)::float8",
	"wasted_cost_usd":         "coalesce(sum(r.cost_usd) FILTER (WHERE r.status <> 'ok'), 0)::float8",
	"cost_per_call_usd":       ratio("sum(r.cost_usd)", "count(*)"),
	"input_tokens":            "coalesce(sum(r.input_tokens), 0)::float8",
	"cache_read_tokens":       "coalesce(sum(r.cache_read_tokens), 0)::float8",
	"cache_write_tokens":      "coalesce(sum(r.cache_write_tokens), 0)::float8",
	"cache_write_long_tokens": "coalesce(sum(r.cache_write_long_tokens), 0)::float8",
	"reasoning_tokens":        "coalesce(sum(r.reasoning_tokens), 0)::float8",
	"output_tokens":           "coalesce(sum(r.output_tokens), 0)::float8",
	"units":                   "coalesce(sum(r.units), 0)::float8",
	"cache_share": ratio("sum(r.cache_read_tokens)",
		"sum(r.input_tokens + r.cache_read_tokens + r.cache_write_tokens + r.cache_write_long_tokens)"),
	"latency_p50_ms":      percentile("0.5", "r.latency_ms", "r.status = 'ok'"),
	"latency_p95_ms":      percentile("0.95", "r.latency_ms", "r.status = 'ok'"),
	"latency_p99_ms":      percentile("0.99", "r.latency_ms", "r.status = 'ok'"),
	"call_latency_p95_ms": percentile("0.95", "r.latency_ms", ""),
	"ttft_p50_ms":         percentile("0.5", "r.ttft_ms", "r.status = 'ok' AND r.stream"),
	"ttft_p95_ms":         percentile("0.95", "r.ttft_ms", "r.status = 'ok' AND r.stream"),
	"truncated_share": ratio("count(*) FILTER (WHERE r.status = 'ok' AND r.finish_reason = 'length')",
		"count(*) FILTER (WHERE r.status = 'ok')"),
	"unpriced_calls": "(count(DISTINCT r.call_id) FILTER (WHERE " + unpricedSQL + "))::float8",
	"price_drift": ratio("sum(r.cost_usd) FILTER (WHERE "+driftSQL+")",
		"sum(r.vendor_cost_usd) FILTER (WHERE "+driftSQL+")"),
}

// afterAggregation is the value the SQL gives a measure post computes: 0 until post fills it. It is an aggregate,
// so a statement whose measures are all computed by post still gives one row: the totals statement has no GROUP BY.
const afterAggregation = "(0 * count(*))::float8"

// measureExpr is the SQL of measure m at grain: at the calls grain each row is one call, so calls is count(*).
// A measure post computes is 0 in the SQL. The traces and spans grains read their own tables (grain_traces.go,
// grain_spans.go).
func measureExpr(grain, m string) string {
	switch grain {
	case core.GrainTraces:
		return traceMeasureSQL[m]
	case core.GrainSpans:
		return spanMeasureSQL[m]
	}
	if grain == core.GrainCalls && m == "calls" {
		return "count(*)::float8"
	}
	if sql, ok := measureSQL[m]; ok {
		return sql
	}
	return afterAggregation
}

// measureList is the SQL of the measures at grain, in order, separated by commas.
func measureList(grain string, measures []string) string {
	sql := make([]string, len(measures))
	for i, m := range measures {
		sql[i] = measureExpr(grain, m)
	}
	return strings.Join(sql, ", ")
}
