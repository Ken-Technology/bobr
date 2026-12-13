// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import "context"

// The span rules' reads: spans per trace, which spans are sensitive, and which traces have capture off.
// Observability task 43 fills them.

// SpanCounts answers the spans stored per trace id. A trace with no stored span is absent from the map.
func (s *PG) SpanCounts(ctx context.Context, project string, traceIDs []string) (map[string]int, error) {
	out := map[string]int{}
	if len(traceIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT trace_id, count(*) FROM spans
		WHERE project = $1 AND trace_id = ANY($2::text[]) GROUP BY trace_id`, project, traceIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// SensitiveSpans answers which stored spans, by (trace id, span id), are sensitive: true for each key whose
// span is stored and sensitive; every other key is absent.
func (s *PG) SensitiveSpans(ctx context.Context, project string, keys [][2]string) (map[[2]string]bool, error) {
	out := map[[2]string]bool{}
	if len(keys) == 0 {
		return out, nil
	}
	traces, spans := make([]string, len(keys)), make([]string, len(keys))
	for i, k := range keys {
		traces[i], spans[i] = k[0], k[1]
	}
	rows, err := s.pool.Query(ctx, `SELECT s.trace_id, s.span_id FROM spans s
		JOIN unnest($2::text[], $3::text[]) AS k(trace_id, span_id) ON s.trace_id = k.trace_id AND s.span_id = k.span_id
		WHERE s.project = $1 AND s.sensitive`, project, traces, spans)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k [2]string
		if err := rows.Scan(&k[0], &k[1]); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// CaptureOffTraces answers which of traceIDs have a stored span with capture_off: true for each; every other id is
// absent.
func (s *PG) CaptureOffTraces(ctx context.Context, project string, traceIDs []string) (map[string]bool, error) {
	return captureOffIn(ctx, s.pool, project, traceIDs)
}

// captureOffIn is CaptureOffTraces on q: the pool, or the transaction of a write that holds the traces' locks
// (lockTraces). It reads spans_capture_off (migration 1104), which holds only the capture-off spans, so a trace
// with capture on costs no more to check than one with few spans.
func captureOffIn(ctx context.Context, q querier, project string, traceIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(traceIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT DISTINCT trace_id FROM spans
		WHERE project = $1 AND trace_id = ANY($2::text[]) AND capture_off`, project, traceIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
