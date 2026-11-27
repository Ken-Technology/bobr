// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"errors"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The traces grain: one row per trace summary (the traces table), windowed by its start, filtered by the trace
// filter of internal/traces. It and the spans grain (grain_spans.go) read the raw tables, never a rollup. A query
// reads one grain: the grain of its measures.

// ParseTraceWhere and TraceWhereSQL are the trace filter of task 46 (internal/traces), set by that
// package's init: it imports this package, so this package cannot import it.
var (
	ParseTraceWhere func(q string) ([]core.Filter, error)
	TraceWhereSQL   func(alias string, filters []core.Filter, args *[]any) (string, error)
)

// errTracesNotLinked is what a traces-grain query answers in a binary that does not link internal/traces.
var errTracesNotLinked = errors.New("the traces grain is not linked into this binary")

// traceMeasureSQL is the SQL of each traces-grain measure over the rows aliased r (the table above).
var traceMeasureSQL = map[string]string{
	"traces":                "count(*)::float8",
	"failed_traces":         "(count(*) FILTER (WHERE r.status = 'error'))::float8",
	"trace_error_rate":      "coalesce((count(*) FILTER (WHERE r.status = 'error'))::float8 / nullif(count(*), 0), 0)",
	"trace_cost_usd":        "coalesce(sum(r.cost_usd), 0)::float8",
	"cost_per_trace_usd":    "coalesce((sum(r.cost_usd) / nullif(count(*), 0))::float8, 0)",
	"sessions":              "count(DISTINCT nullif(r.session_id, ''))::float8",
	"users":                 "count(DISTINCT nullif(r.user_id, ''))::float8",
	"cost_per_session_usd":  "coalesce((sum(r.cost_usd) / nullif(count(DISTINCT nullif(r.session_id, '')), 0))::float8, 0)",
	"cost_per_user_usd":     "coalesce((sum(r.cost_usd) / nullif(count(DISTINCT nullif(r.user_id, '')), 0))::float8, 0)",
	"trace_duration_p50_ms": "coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY r.duration_ms), 0)::float8",
	"trace_duration_p95_ms": "coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY r.duration_ms), 0)::float8",
	"steps_per_trace":       "coalesce(avg(r.spans), 0)::float8",
	"trace_input_tokens":    "coalesce(sum(r.input_tokens), 0)::float8",
	"trace_output_tokens":   "coalesce(sum(r.output_tokens), 0)::float8",
}

// traceColumns are the columns of traces the traces-grain measures read.
var traceColumns = []string{"status", "cost_usd", "session_id", "user_id", "duration_ms", "spans", "input_tokens", "output_tokens"}

// traceRowSource writes the FROM relation of a traces-grain window: the summaries of the project whose
// start is in [since, until), the filters ANDed in, with the key columns cast to text and the columns
// the measures read. project, since and until are the window's placeholders (builder.windowParams), keys the
// select list of the key columns (builder.selectKeys).
func traceRowSource(project, since, until string, keys []string, filters []core.Filter, args *[]any) (string, error) {
	if TraceWhereSQL == nil {
		return "", errTracesNotLinked
	}
	cond, err := TraceWhereSQL("t", filters, args)
	if err != nil {
		return "", err
	}
	return "(SELECT " + strings.Join(slices.Concat(keys, traceColumns), ", ") + " FROM traces t WHERE t.project = " + project +
		" AND t.started_at >= " + since + " AND t.started_at < " + until + " AND (" + cond + "))", nil
}

// isTraceGrain reports whether grain is the traces or the spans grain.
func isTraceGrain(grain string) bool {
	return grain == core.GrainTraces || grain == core.GrainSpans
}

// measureDef finds a measure in the ledger catalog, then in the trace catalog.
func measureDef(name string) (core.MeasureDef, bool) {
	if def, ok := core.MeasureByName(name); ok {
		return def, true
	}
	return core.TraceMeasureByName(name)
}

// dimensionDef finds a dimension of grain: in the trace catalog at the traces and spans grains, else in the
// ledger catalog.
func dimensionDef(grain, name string) (core.DimensionDef, bool) {
	if isTraceGrain(grain) {
		return core.TraceDimensionByName(grain, name)
	}
	return core.DimensionByName(name)
}

// breakdowns are the names of the dimensions of a trace grain that may break down (not filter-only), sorted.
func breakdowns(grain string) []string {
	var out []string
	for _, d := range core.TraceDimensions {
		if d.Grain == grain && !d.FilterOnly {
			out = append(out, d.Name)
		}
	}
	slices.Sort(out)
	return out
}

// measureGrain is the grain measure m reads: a trace measure's own; for a ledger measure calls when it reads
// only calls, else attempts. ok is false for a measure in neither catalog.
func measureGrain(m string) (string, bool) {
	if def, ok := core.TraceMeasureByName(m); ok {
		return def.Grain, true
	}
	def, ok := core.MeasureByName(m)
	switch {
	case !ok:
		return "", false
	case def.Grain == core.GrainCalls:
		return core.GrainCalls, true
	}
	return core.GrainAttempts, true
}

// grainClass is what one query may not mix: a trace grain is its own class, and the two ledger grains share one,
// since a ledger measure like calls reads either. So the mixing message names a pair that really clashes.
func grainClass(grain string) string {
	if isTraceGrain(grain) {
		return grain
	}
	return "ledger"
}

// traceGrainOf answers the grain of a query that reads traces or spans: ok is false for a ledger query
// (grainOf decides it, as before). Every error wraps core.ErrInvalid.
func traceGrainOf(q core.QuerySpec) (grain string, ok bool, err error) {
	ok = isTraceGrain(q.Grain) || slices.ContainsFunc(q.Measures, func(m string) bool {
		_, trace := core.TraceMeasureByName(m)
		return trace
	})
	if !ok {
		return "", false, nil
	}
	first := ""
	for _, m := range q.Measures {
		g, known := measureGrain(m)
		switch {
		case !known:
			return "", true, core.Errorf(core.ErrInvalid, "unknown measure %q", m)
		case first == "":
			first, grain = m, g
		case grainClass(g) != grainClass(grain):
			return "", true, core.Errorf(core.ErrInvalid, "%s reads %s and %s reads %s; one query reads one grain", first, grain, m, g)
		}
	}
	if q.Grain != "" && q.Grain != grain {
		return "", true, core.Errorf(core.ErrInvalid, "%s reads %s, not %s", first, grain, q.Grain)
	}
	return grain, true, nil
}

// parseWhere reads q.Where with the filter of grain: the trace filter at the traces grain, the span keys at the
// spans grain, the call filter at the ledger grains.
func parseWhere(grain, where string) ([]core.Filter, error) {
	switch grain {
	case core.GrainTraces:
		if ParseTraceWhere == nil || TraceWhereSQL == nil {
			return nil, errTracesNotLinked
		}
		return ParseTraceWhere(where)
	case core.GrainSpans:
		return ParseWhereWith(where, SpanKeys)
	}
	return ParseWhere(where)
}

// AlertGrain answers the grain an alert on measure reads and the measure that counts its rows for
// min_calls: calls for the ledger grains, traces or spans for the trace grains. ok is false for a
// measure in neither catalog.
func AlertGrain(measure string) (grain, count string, ok bool) {
	grain, ok = measureGrain(measure)
	switch {
	case !ok:
		return "", "", false
	case isTraceGrain(grain):
		return grain, grain, true // the count measure of each trace grain bears its name: traces, spans
	}
	return grain, "calls", true
}
