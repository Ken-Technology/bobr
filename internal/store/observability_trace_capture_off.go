// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Capture off for what is already stored of a trace. An SDK sends a span when it ends, so the span that turns capture
// off for its trace (an agent span that names the tenant) often comes after the spans inside it, which were stored
// while capture looked on. OTLP ingest calls ApplyCaptureOff for every trace of a request that has capture off.

// capturedTraces selects which of the traces $2 of project $1 keep what capture off does not keep: a span stored
// without capture_off, or a capture of a call of the trace.
const capturedTraces = `SELECT t FROM unnest($2::text[]) AS t
	WHERE EXISTS (SELECT 1 FROM spans s WHERE s.project = $1 AND s.trace_id = t AND NOT s.capture_off)
	OR EXISTS (SELECT 1 FROM calls c JOIN captures k ON k.call_id = c.call_id
		WHERE c.project = $1 AND c.trace_id = t AND k.project = $1)
	ORDER BY t`

// updateCaptureOff stores back what capture off keeps of the spans $1 (spanRow JSON) and marks them capture off.
const updateCaptureOff = `UPDATE spans s SET name = r.name, tool = r.tool, agent = r.agent, trace_name = r.trace_name,
  tags = ARRAY(SELECT jsonb_array_elements_text(r.tags)), trace_metadata = r.trace_metadata, attributes = r.attributes,
  events = r.events, dropped_attributes = r.dropped_attributes, capture_off = true, has_text = false
FROM jsonb_to_recordset($1::jsonb) AS r(project text, trace_id text, span_id text, name text, tool text, agent text,
  trace_name text, tags jsonb, trace_metadata jsonb, attributes jsonb, events jsonb, dropped_attributes integer)
WHERE s.project = r.project AND s.trace_id = r.trace_id AND s.span_id = r.span_id`

// ApplyCaptureOff implements core.TraceStore: one read for the traces that keep anything capture off does not keep,
// then one transaction for each of them.
func (s *PG) ApplyCaptureOff(ctx context.Context, project string, traceIDs []string, filter func(*core.SpanRecord)) (int, int64, error) {
	if len(traceIDs) == 0 {
		return 0, 0, nil
	}
	rows, _ := s.pool.Query(ctx, capturedTraces, project, traceIDs)
	open, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, err
	}
	spans, captures := 0, int64(0)
	for _, t := range open {
		n, c, err := s.applyCaptureOff(ctx, project, t, filter)
		if err != nil {
			return spans, captures, err
		}
		spans, captures = spans+n, captures+c
	}
	return spans, captures, nil
}

// applyCaptureOff gives one trace capture off in one transaction. It takes the spans stored without capture_off
// 1,000 at a time, locked, until none is left, so it holds at most 1,000 in memory and a span another request stores
// meanwhile is not missed. Then it deletes the captures of those spans and of the trace's calls (their search index
// rows go with them), the index's marks of those captures and any index row of the trace left. When a span changed,
// it also deletes the trace's media, clears its imported scores' reasons, takes the names, tags and metadata out of
// its summary and marks the summary for rebuild: the summary may hold a span's name from before.
func (s *PG) applyCaptureOff(ctx context.Context, project, traceID string, filter func(*core.SpanRecord)) (int, int64, error) {
	changed, deleted := 0, int64(0)
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		changed, deleted = 0, 0
		var ids []string // the capture ids: the changed spans', then the calls'
		for {
			recs, err := querySpans(ctx, tx, `WHERE project = $1 AND trace_id = $2 AND NOT capture_off
				ORDER BY span_id LIMIT `+strconv.Itoa(putSpansChunk)+` FOR UPDATE`, project, traceID)
			if err != nil {
				return err
			}
			if len(recs) == 0 {
				break
			}
			rows := make([]spanRow, len(recs))
			for i := range recs {
				filter(&recs[i])
				rows[i], ids = toSpanRow(recs[i]), append(ids, recs[i].ID)
			}
			body, err := json.Marshal(rows)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, updateCaptureOff, string(body)); err != nil {
				return err
			}
			changed += len(recs)
		}
		rows, _ := tx.Query(ctx, `SELECT DISTINCT call_id::text FROM calls WHERE project = $1 AND trace_id = $2`, project, traceID)
		calls, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		ids = append(ids, calls...) // spans' and calls' ids are uuid columns: every one is a UUID
		if deleted, err = deleteCaptures(ctx, tx, project, ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM trace_text_dirty WHERE capture_id = ANY($1::uuid[]) AND project = $2`, ids, project); err != nil {
			return err
		}
		stmts := []string{`DELETE FROM trace_text_index WHERE project = $1 AND trace_id = $2`}
		if changed > 0 {
			stmts = append(stmts,
				`DELETE FROM trace_media WHERE project = $1 AND trace_id = $2`,
				`UPDATE eval_scores SET reason = NULL WHERE project = $1 AND trace_id = $2 AND source = 'imported' AND reason IS NOT NULL`,
				`UPDATE traces SET name = '', names = '{}', tools = '{}', agents = '{}', failed_steps = '{}', tags = '{}',
					metadata = '{}' WHERE project = $1 AND trace_id = $2`,
				`INSERT INTO traces_dirty (project, trace_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`)
		}
		for _, q := range stmts {
			if _, err := tx.Exec(ctx, q, project, traceID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return changed, deleted, nil
}
