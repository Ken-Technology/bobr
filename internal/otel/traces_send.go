// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// Exported wrappers over the builder, content, legacy, replay and export code, for the trace export and send of
// internal/traces (observability task 52), which reaches them through its Spans interface.

// RefBase is BOBR_PUBLIC_URL without its trailing slash, "" when unset.
func (e *Exporter) RefBase() string { return strings.TrimRight(e.d.PublicURL, "/") }

// CallSpans rebuilds the gateway's call and attempt spans of one trace's ledger rows as replay does: rows of
// source gateway, playground or eval only, grouped by (call id, lane) with a batch row alone, each group through
// replayEnd, BuildSpans (the project's snapshot vendors), applyContent with the given mode, and applyLegacy when
// legacy is set. No exporter filter and no sampling apply. It answers them in one ResourceSpans with bobr's
// resource (batchFor with a zero ExporterSpec), or nil when no row is left.
func (e *Exporter) CallSpans(ctx context.Context, project, content string, legacy bool, rows []core.CallRow) (*tracepb.ResourceSpans, error) {
	var groups [][]core.CallRow
	at := map[groupKey]int{}
	for _, r := range rows {
		if !replayable(r.Source) {
			continue
		}
		k := groupKey{r.CallID, cmp.Or(r.Lane, core.LaneSync)}
		if i, ok := at[k]; ok && r.Lane != core.LaneBatch {
			groups[i] = append(groups[i], r)
			continue
		}
		if r.Lane != core.LaneBatch {
			at[k] = len(groups)
		}
		groups = append(groups, []core.CallRow{r})
	}
	if len(groups) == 0 {
		return nil, nil
	}
	snap, err := e.d.Snapshots.Snapshot(project)
	if err != nil {
		return nil, err
	}
	var in SpanInput
	if snap != nil {
		in.Vendors = snap.Vendors
	}
	var spans []*tracepb.Span
	for _, g := range groups {
		end := replayEnd(project, g)
		built := BuildSpans(end, in)
		if built == nil {
			continue
		}
		applyContent(ctx, content, end, built, e.d.PublicURL, e.d.Captures)
		if legacy {
			applyLegacy(built)
		}
		spans = append(spans, built...)
	}
	if len(spans) == 0 {
		return nil, nil
	}
	return e.batchFor(project, core.ExporterSpec{}, spans), nil
}

// RowContent puts the text attributes of a content mode on an app's model-call span from its ledger row's
// capture, as applyContent puts them on an attempt span (it calls applyContent with that one row).
func (e *Exporter) RowContent(ctx context.Context, project, content string, row core.CallRow, span *tracepb.Span) {
	applyContent(ctx, content, replayEnd(project, []core.CallRow{row}), []*tracepb.Span{{}, span}, e.d.PublicURL, e.d.Captures)
}

// Target answers the content mode ("" reads as ref) and legacy flag of one exporter of the project, for traces
// send: core.ErrNotFound `exporter "<name>" does not exist`; core.ErrInvalid `exporter "<name>" is disabled;
// enable it with bobr otel exporter set first`, or the target's HeadersErr wrapped as ErrInvalid.
func (e *Exporter) Target(project, exporter string) (content string, legacy bool, err error) {
	t, err := e.sendTarget(project, exporter)
	if err != nil {
		return "", false, err
	}
	return cmp.Or(t.Spec.Content, core.ContentRef), t.Spec.Legacy, nil
}

// sendTarget is the exporter Target and Send read, with Target's errors.
func (e *Exporter) sendTarget(project, exporter string) (target, error) {
	ts, _, err := e.targets(project, true)
	if err != nil {
		return target{}, err
	}
	i := slices.IndexFunc(ts, func(t target) bool { return t.Name == exporter })
	switch {
	case i < 0:
		return target{}, core.Errorf(core.ErrNotFound, "exporter %q does not exist", exporter)
	case ts[i].Spec.Disabled:
		return target{}, core.Errorf(core.ErrInvalid, "exporter %q is disabled; enable it with bobr otel exporter set first", exporter)
	case ts[i].HeadersErr != nil:
		return target{}, core.Errorf(core.ErrInvalid, "exporter %q: %v", exporter, ts[i].HeadersErr)
	}
	return ts[i], nil
}

// Send posts a request's resource spans to one exporter: each ResourceSpans in batches of at most 512 spans,
// each POST through export with 10 seconds. It reads the target again (Target's errors), and answers the spans
// sent and the first failed POST's error.
func (e *Exporter) Send(ctx context.Context, project, exporter string, req *coltracepb.ExportTraceServiceRequest) (int, error) {
	t, err := e.sendTarget(project, exporter)
	if err != nil {
		return 0, err
	}
	sent := 0
	var first error
	for _, rs := range req.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for chunk := range slices.Chunk(ss.GetSpans(), batchSpans) {
				batch := &tracepb.ResourceSpans{Resource: rs.GetResource(), SchemaUrl: rs.GetSchemaUrl(),
					ScopeSpans: []*tracepb.ScopeSpans{{Scope: ss.GetScope(), SchemaUrl: ss.GetSchemaUrl(), Spans: chunk}}}
				pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				_, _, err := e.export(pctx, t.Spec, t.Headers, batch)
				cancel()
				if err != nil {
					first = cmp.Or(first, err)
					continue
				}
				sent += len(chunk)
			}
		}
	}
	return sent, first
}

// JSON is task 06's OTLP JSON encoder.
func (e *Exporter) JSON(req *coltracepb.ExportTraceServiceRequest) ([]byte, error) {
	return encodeJSON(req)
}
