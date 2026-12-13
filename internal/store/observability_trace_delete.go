// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Trace deletion, audited by a trace_deletion change (observability task 52). A trace's spans, summary,
// comments, media, the scores that target it or a span of it, the captures of its spans and of its calls, its
// dirty mark and its capture-off record go. Its ledger rows stay, with their costs and without text, and so do the scores on its calls.

const (
	maxDeleteTraces = 100_000 // traces one filter delete matches at most
	deleteBatch     = 1000    // traces per transaction of a filter delete
	deletePage      = 200     // traces per ListTraces page, its largest
)

// deleteTraceBatch deletes the traces ids of project and everything of them inside tx, and counts what went. A
// trace counts once when its summary or a span of it went.
//
// It takes the traces' capture locks first (lockTraces), as a span write does, so a span of one of them that a
// request writes meanwhile waits for tx to end and then decides capture off again, the trace's record gone; a span an
// older process writes waits too, in migration 1105's spans trigger, and then records the trace again. Without them,
// such a span could be stored capture off after the spans' DELETE and before the record's, and its trace would read
// capture on from then on.
func (s *PG) deleteTraceBatch(ctx context.Context, tx pgx.Tx, project string, ids []string) (core.TraceDeletion, error) {
	var d core.TraceDeletion
	if err := lockTraces(ctx, tx, project, ids, false); err != nil {
		return d, err
	}
	var spanIDs []string
	gone := map[string]bool{}
	var id, trace string
	rows, _ := tx.Query(ctx, `DELETE FROM spans WHERE project = $1 AND trace_id = ANY($2) RETURNING id::text, trace_id`, project, ids)
	if _, err := pgx.ForEachRow(rows, []any{&id, &trace}, func() error {
		spanIDs, gone[trace] = append(spanIDs, id), true
		return nil
	}); err != nil {
		return d, err
	}
	d.Spans = int64(len(spanIDs))
	rows, _ = tx.Query(ctx, `SELECT DISTINCT call_id::text FROM calls WHERE project = $1 AND trace_id = ANY($2)`, project, ids)
	callIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return d, err
	}
	if d.Captures, err = deleteCaptures(ctx, tx, project, append(spanIDs, callIDs...)); err != nil {
		return d, err
	}
	for _, c := range []struct {
		n   *int64
		sql string
	}{
		{&d.Comments, `DELETE FROM trace_comments WHERE project = $1 AND trace_id = ANY($2)`},
		{&d.Media, `DELETE FROM trace_media WHERE project = $1 AND trace_id = ANY($2)`},
		{&d.Scores, `DELETE FROM eval_scores WHERE project = $1 AND trace_id = ANY($2)`},
	} {
		tag, err := tx.Exec(ctx, c.sql, project, ids)
		if err != nil {
			return d, err
		}
		*c.n = tag.RowsAffected()
	}
	rows, _ = tx.Query(ctx, `DELETE FROM traces WHERE project = $1 AND trace_id = ANY($2) RETURNING trace_id`, project, ids)
	summaries, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return d, err
	}
	for _, t := range summaries {
		gone[t] = true
	}
	d.Traces = int64(len(gone))
	for _, q := range []string{
		`DELETE FROM traces_dirty WHERE project = $1 AND trace_id = ANY($2)`,
		`DELETE FROM capture_off_traces WHERE project = $1 AND trace_id = ANY($2)`,
	} {
		if _, err := tx.Exec(ctx, q, project, ids); err != nil {
			return d, err
		}
	}
	return d, nil
}

// DeleteTrace deletes one trace and everything of it, and writes one trace_deletion change with the trace id
// and the counts in the same transaction. A trace with no span, no summary and no row is ErrNotFound; a dry run
// answers one trace and writes nothing.
func (s *PG) DeleteTrace(ctx context.Context, project, traceID string, dryRun bool, a core.Audit) (core.TraceDeletion, error) {
	if err := checkAudit(a); err != nil {
		return core.TraceDeletion{}, err
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM spans WHERE project = $1 AND trace_id = $2)
		OR EXISTS (SELECT 1 FROM traces WHERE project = $1 AND trace_id = $2)
		OR EXISTS (SELECT 1 FROM calls WHERE project = $1 AND trace_id = $2)`, project, traceID).Scan(&exists); err != nil {
		return core.TraceDeletion{}, err
	}
	if !exists {
		return core.TraceDeletion{}, core.Errorf(core.ErrNotFound, "trace %s does not exist", traceID)
	}
	if dryRun {
		return core.TraceDeletion{Traces: 1}, nil
	}
	var d core.TraceDeletion
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		var err error
		if d, err = s.deleteTraceBatch(ctx, tx, project, []string{traceID}); err != nil {
			return err
		}
		d.Traces = 1 // a trace of ledger rows alone has no summary or span to count it
		after, err := json.Marshal(map[string]any{"trace_id": traceID, "counts": d})
		if err != nil {
			return err
		}
		_, err = auditedChange(ctx, tx, project, core.KindTraceDeletion, traceID, nil, after, a)
		return err
	})
	if err != nil {
		return core.TraceDeletion{}, err
	}
	return d, nil
}

// DeleteTraces deletes the traces f selects (at most 100,000, by f.Where in the window from f.Since) and
// everything of them, 1,000 traces a transaction. The first transaction also writes the one trace_deletion
// change, with the filters, the window and the traces matched, so the change commits with the first deletes.
// A failing batch ends the run with its error and the counts so far; a dry run counts and writes nothing.
func (s *PG) DeleteTraces(ctx context.Context, project string, f core.TraceFilter, dryRun bool, a core.Audit) (core.TraceDeletion, error) {
	if err := checkAudit(a); err != nil {
		return core.TraceDeletion{}, err
	}
	switch {
	case len(f.Where) == 0:
		return core.TraceDeletion{}, core.Errorf(core.ErrInvalid,
			"where is required: to delete traces by age, use retention (bobr traces settings --keep-days)")
	case f.Since.IsZero():
		return core.TraceDeletion{}, core.Errorf(core.ErrInvalid, "since is required")
	}
	var ids []string
	page := core.TraceFilter{Where: f.Where, Since: f.Since, Until: f.Until, Limit: deletePage}
	for {
		list, next, err := s.ListTraces(ctx, project, page)
		if err != nil {
			return core.TraceDeletion{}, err
		}
		for _, t := range list {
			ids = append(ids, t.TraceID)
		}
		if len(ids) > maxDeleteTraces {
			return core.TraceDeletion{}, core.Errorf(core.ErrInvalid,
				"the filter matches more than %d traces; narrow it with since and until", maxDeleteTraces)
		}
		if next == "" {
			break
		}
		page.Cursor = next
	}
	if dryRun {
		return core.TraceDeletion{Traces: int64(len(ids))}, nil
	}
	change := map[string]any{"filters": f.Where, "since": f.Since, "traces": len(ids)}
	if !f.Until.IsZero() {
		change["until"] = f.Until
	}
	after, err := json.Marshal(change)
	if err != nil {
		return core.TraceDeletion{}, err
	}
	batches := slices.Collect(slices.Chunk(ids, deleteBatch))
	if len(batches) == 0 {
		batches = [][]string{{}} // the change is written all the same
	}
	var total core.TraceDeletion
	for i, batch := range batches {
		var d core.TraceDeletion
		err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
			var err error
			if d, err = s.deleteTraceBatch(ctx, tx, project, batch); err != nil {
				return err
			}
			if i == 0 {
				_, err = auditedChange(ctx, tx, project, core.KindTraceDeletion, "filter", nil, after, a)
			}
			return err
		})
		if err != nil {
			return total, err
		}
		total.Traces += d.Traces
		total.Spans += d.Spans
		total.Comments += d.Comments
		total.Media += d.Media
		total.Scores += d.Scores
		total.Captures += d.Captures
	}
	return total, nil
}
