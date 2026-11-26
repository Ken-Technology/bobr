// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"maps"
	"slices"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The trace store's outcomes per process, for /metrics: bobr_trace_spans_total{project,outcome}.

// spanStats holds one Ingester's trace-store outcome totals per project, since the process started.
type spanStats struct {
	mu     sync.Mutex
	counts map[string]map[string]int64 // project -> outcome -> total
}

// spanStatsByIngester keeps each Ingester's spanStats: ingest.go is not this task's file.
var spanStatsByIngester sync.Map

// statsFor answers the Ingester's spanStats, kept in a package-level sync.Map keyed by the *Ingester.
func statsFor(in *Ingester) *spanStats {
	if st, ok := spanStatsByIngester.Load(in); ok {
		return st.(*spanStats)
	}
	st, _ := spanStatsByIngester.LoadOrStore(in, &spanStats{counts: map[string]map[string]int64{}})
	return st.(*spanStats)
}

// add adds the counts of each outcome of core.SpanOutcomes to project's totals.
func (st *spanStats) add(project string, counts map[string]int64) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, o := range core.SpanOutcomes {
		if n := counts[o]; n > 0 {
			if st.counts[project] == nil {
				st.counts[project] = map[string]int64{}
			}
			st.counts[project][o] += n
		}
	}
}

// Metrics is one counter sample per project (sorted) and outcome (in core.SpanOutcomes order) with a
// total above 0.
func (st *spanStats) Metrics() []core.Metric {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []core.Metric
	for _, project := range slices.Sorted(maps.Keys(st.counts)) {
		for _, o := range core.SpanOutcomes {
			if n := st.counts[project][o]; n > 0 {
				out = append(out, core.Metric{
					Name:   "bobr_trace_spans_total",
					Help:   "Spans posted to /otlp/v1/traces, by what the trace store did with them",
					Type:   "counter",
					Labels: map[string]string{"project": project, "outcome": o},
					Value:  float64(n),
				})
			}
		}
	}
	return out
}

// SpanMetrics answers the source of bobr_trace_spans_total for /metrics.
func (in *Ingester) SpanMetrics() core.MetricsSource { return statsFor(in) }
