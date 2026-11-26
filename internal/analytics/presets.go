// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import "github.com/Ken-Technology/bobr/internal/core"

// Presets are the built-in shared views every project starts from, in the order the app lists them. Each is one
// measure by one dimension. They are never stored and cannot be changed or deleted; the app builds each title
// from the name ("Cost by operation"), so the names stay as they are.
var Presets = []core.View{
	preset("cost-by-operation", "cost_usd", "operation"),
	preset("errors-by-vendor", "errors", "vendor"),
	preset("p95-latency-by-model", "latency_p95_ms", "model"),
	preset("cache-share-by-operation", "cache_share", "operation"),
	preset("wasted-cost-by-vendor", "wasted_cost_usd", "vendor"),
	preset("ttft-by-operation", "ttft_p95_ms", "operation"),
	preset("unpriced-calls-by-model", "unpriced_calls", "model"),
	preset("price-drift-by-model", "price_drift", "model"),
	preset("cost-per-trace-by-name", "cost_per_trace_usd", "trace_name"),
	preset("tool-errors-by-tool", "failed_tool_calls", "tool"),
	preset("slowest-steps-by-name", "step_latency_p95_ms", "span_name"),
}

// Preset looks one preset up by name.
func Preset(name string) (core.View, bool) {
	for _, v := range Presets {
		if v.Name == name {
			return v, true
		}
	}
	return core.View{}, false
}

// preset is a shared analytics view of one measure by one dimension, updated by bobr.
func preset(name, measure, by string) core.View {
	return core.View{Name: name, Page: "analytics", UpdatedBy: "bobr",
		Query: core.QuerySpec{Measures: []string{measure}, By: []string{by}}}
}
