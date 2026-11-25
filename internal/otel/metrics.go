// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import "github.com/Ken-Technology/bobr/internal/core"

var _ core.MetricsSource = (*Exporter)(nil)

const (
	metricExportSpans = "bobr_otel_export_spans_total"
	metricExportQueue = "bobr_otel_export_queue"
)

// Metrics reports the export counters of every lane: bobr_otel_export_spans_total{project,exporter,outcome}
// (counter; outcomes sent, dropped and failed, from the running totals) and bobr_otel_export_queue{project,exporter}
// (gauge; calls waiting in the lane's queue). Lanes are sorted by project and exporter, and each metric's
// samples come together.
func (e *Exporter) Metrics() []core.Metric {
	lanes := e.q.sortedLanes()
	spans := make([]core.Metric, 0, 3*len(lanes))
	queued := make([]core.Metric, 0, len(lanes))
	for _, l := range lanes {
		l.mu.Lock()
		totals := [3]int64{l.totalSent, l.totalDropped, l.totalFailed}
		l.mu.Unlock()
		for i, outcome := range []string{"sent", "dropped", "failed"} {
			spans = append(spans, core.Metric{Name: metricExportSpans, Type: "counter",
				Help:   "Spans the span exporter sent, dropped because its queue was full, or gave up on after its tries.",
				Labels: map[string]string{"project": l.key.Project, "exporter": l.key.Exporter, "outcome": outcome},
				Value:  float64(totals[i])})
		}
		queued = append(queued, core.Metric{Name: metricExportQueue, Type: "gauge",
			Help:   "Calls waiting in an exporter's queue in this process.",
			Labels: map[string]string{"project": l.key.Project, "exporter": l.key.Exporter},
			Value:  float64(len(l.ch))})
	}
	return append(spans, queued...)
}
