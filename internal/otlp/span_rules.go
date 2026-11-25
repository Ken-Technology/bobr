// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The trace store's rules: sensitivity, sampling, limits and the time window. Observability task 43 fills it.

// spanSensitivity sets s.sensitive on each span of list (every span that passed the check, in
// request order) before the row step.
//
// This stub: a span is sensitive when its operation is registered sensitive (with a row, the row's
// operation; else its bobr.operation attribute) or it carries bobr.sensitive true.
func (in *Ingester) spanSensitivity(ctx context.Context, project string, snap *core.Snapshot, list []*spanIn) error {
	for _, s := range list {
		op := s.attr("bobr.operation")
		if s.row != nil {
			op = s.row.Operation
		}
		s.sensitive = snap.Operations[op].Sensitive || s.attr("bobr.sensitive") == "true"
	}
	return nil
}

// filterSpans applies the trace settings to the spans that may be stored: it sets s.drop on each
// span sampling, the per-trace limit or the time window drops, and counts it.
//
// This stub drops nothing.
func (in *Ingester) filterSpans(ctx context.Context, project string, ts core.TraceSettings, now time.Time, list []*spanIn, counts map[string]int64) error {
	return nil
}

// stripSensitive clears what a sensitive span never keeps: attributes, trace metadata and event attributes.
func stripSensitive(rec *core.SpanRecord) {
	rec.Attributes, rec.TraceMetadata = nil, nil
	for i := range rec.Events {
		rec.Events[i].Attributes = nil
	}
}

// noteSpanOutcomes adds one request's trace-store outcomes to the process counters behind
// bobr_trace_spans_total.
//
// This stub does nothing.
func (in *Ingester) noteSpanOutcomes(project string, counts map[string]int64) {}
