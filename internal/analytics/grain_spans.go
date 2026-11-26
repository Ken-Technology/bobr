// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The spans grain: one row per span (the spans table), windowed by its start. A span carries no price, so no
// measure of this grain is money: cost stays on calls and traces.

// spanMeasureSQL is the SQL of each spans-grain measure over the rows aliased r (the table above).
var spanMeasureSQL = map[string]string{
	"spans":             "count(*)::float8",
	"failed_spans":      "(count(*) FILTER (WHERE r.status = 'error'))::float8",
	"span_error_rate":   "coalesce((count(*) FILTER (WHERE r.status = 'error'))::float8 / nullif(count(*), 0), 0)",
	"tool_calls":        "(count(*) FILTER (WHERE r.type = 'tool'))::float8",
	"failed_tool_calls": "(count(*) FILTER (WHERE r.type = 'tool' AND r.status = 'error'))::float8",
	"tool_error_rate": "coalesce((count(*) FILTER (WHERE r.type = 'tool' AND r.status = 'error'))::float8 / " +
		"nullif(count(*) FILTER (WHERE r.type = 'tool'), 0), 0)",
	"retrievals":          "(count(*) FILTER (WHERE r.type = 'retriever'))::float8",
	"step_latency_p50_ms": "coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY r.latency_ms), 0)::float8",
	"step_latency_p95_ms": "coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY r.latency_ms), 0)::float8",
	"step_latency_p99_ms": "coalesce(percentile_cont(0.99) WITHIN GROUP (ORDER BY r.latency_ms), 0)::float8",
}

// spanColumns are the columns of spans the spans-grain measures read.
var spanColumns = []string{"status", "type", "latency_ms"}

// SpanKeys are the spans grain's filter keys: its dimensions, filter-only ones included, and the trace filter's
// env alias.
var SpanKeys = Keys{Names: spanKeyNames(), Aliases: core.TraceFilterAliases, Bool: []string{"via_gateway"}}

func spanKeyNames() []string {
	var names []string
	for _, d := range core.TraceDimensions {
		if d.Grain == core.GrainSpans {
			names = append(names, d.Name)
		}
	}
	slices.Sort(names)
	return names
}

// spanWhereSQL writes the span filters over the bare spans columns: each key's catalog Column through
// ColumnFilterSQL ("boolean" for via_gateway, "text" for the rest), ANDed; TRUE for none.
func spanWhereSQL(filters []core.Filter, args *[]any) (string, error) {
	if len(filters) == 0 {
		return "TRUE", nil
	}
	conds := make([]string, len(filters))
	for i, f := range filters {
		d, ok := core.TraceDimensionByName(core.GrainSpans, f.Key)
		if !ok {
			return "", SpanKeys.unknown(f.Key)
		}
		typ := "text"
		if f.Key == "via_gateway" {
			typ = "boolean"
		}
		c, err := ColumnFilterSQL(d.Column, typ, f, args)
		if err != nil {
			return "", err
		}
		conds[i] = c
	}
	return strings.Join(conds, " AND "), nil
}

// spanRowSource is traceRowSource for spans: FROM spans WHERE project = $1 and started_at in the window,
// selecting the keys, status, type and latency_ms.
func spanRowSource(project, since, until string, keys []string, filters []core.Filter, args *[]any) (string, error) {
	cond, err := spanWhereSQL(filters, args)
	if err != nil {
		return "", err
	}
	return "(SELECT " + strings.Join(slices.Concat(keys, spanColumns), ", ") + " FROM spans WHERE project = " + project +
		" AND started_at >= " + since + " AND started_at < " + until + " AND (" + cond + "))", nil
}
