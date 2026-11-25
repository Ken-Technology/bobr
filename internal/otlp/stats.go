// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// What ingest did with each span, counted per project and UTC day in ingest_stats and per process for /metrics.

const (
	OutcomeAccepted             = "accepted"
	OutcomeDuplicate            = "duplicate"
	OutcomeSkippedGateway       = "skipped_gateway"
	OutcomeSkippedNotModel      = "skipped_not_model"
	OutcomeSkippedOuterSpan     = "skipped_outer_span"
	OutcomeTextDroppedSensitive = "text_dropped_sensitive"
	OutcomeRejectedInvalid      = "rejected_invalid"
	OutcomeRejectedLimit        = "rejected_limit"
)

// Outcomes lists the outcomes in funnel order.
var Outcomes = []string{OutcomeAccepted, OutcomeDuplicate, OutcomeSkippedGateway, OutcomeSkippedNotModel,
	OutcomeSkippedOuterSpan, OutcomeTextDroppedSensitive, OutcomeRejectedInvalid, OutcomeRejectedLimit}

// statsTimeout is the most the write of one request's counts to ingest_stats may take.
const statsTimeout = 5 * time.Second

// record adds one request's counts to the process counters and to ingest_stats for the UTC day of now.
// A store error is logged at Warn and does not change the answer: the rows are already written.
// Counts of 0 are left out.
func (in *Ingester) record(ctx context.Context, project string, now time.Time, counts map[string]int64) {
	maps.DeleteFunc(counts, func(_ string, n int64) bool { return n == 0 })
	if len(counts) == 0 {
		return
	}
	in.mu.Lock()
	if in.counts[project] == nil {
		in.counts[project] = map[string]int64{}
	}
	for o, n := range counts {
		in.counts[project][o] += n
	}
	in.mu.Unlock()
	// Not the request's context: an app that hangs up after its rows were written still has them counted.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), statsTimeout)
	defer cancel()
	if err := in.st.AddIngestStats(ctx, project, now, counts); err != nil {
		in.log.Warn("otlp ingest: the funnel counts were not stored", "project", project, "err", err)
	}
}

// Metrics is one counter sample per project and outcome: bobr_ingest_spans_total{project,outcome},
// Help "Spans posted to /otlp/v1/traces, by what ingest did with them". A project appears once it
// has counted a span; its outcomes not seen yet are 0.
func (in *Ingester) Metrics() []core.Metric {
	in.mu.Lock()
	defer in.mu.Unlock()
	var out []core.Metric
	for _, project := range slices.Sorted(maps.Keys(in.counts)) {
		for _, o := range Outcomes {
			out = append(out, core.Metric{
				Name:   "bobr_ingest_spans_total",
				Help:   "Spans posted to /otlp/v1/traces, by what ingest did with them",
				Type:   "counter",
				Labels: map[string]string{"project": project, "outcome": o},
				Value:  float64(in.counts[project][o]),
			})
		}
	}
	return out
}
