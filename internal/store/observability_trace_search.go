// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The trace text search index (observability task 73). Its rows hold words, unsealed, of the captures of projects
// with observability.traces.search_text on; each row dies with its capture (ON DELETE CASCADE).

// SyncTextSearch adds and removes trace_search_projects rows: on names each project with search on. A removed
// project's marks go with it.
func (s *PG) SyncTextSearch(ctx context.Context, on map[string]bool) error {
	list := []string{}
	for p, ok := range on {
		if ok {
			list = append(list, p)
		}
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO trace_search_projects (project, backfill_before)
			SELECT p, now() FROM unnest($1::text[]) p ON CONFLICT DO NOTHING`, list); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `WITH gone AS (DELETE FROM trace_search_projects WHERE NOT (project = ANY($1::text[])) RETURNING project)
			DELETE FROM trace_text_dirty d USING gone WHERE d.project = gone.project`, list)
		return err
	})
}

// MarkTextBackfill marks up to limit owners of project that started at or before its backfill_before, newest
// first, each with a live capture: spans with text that are not sensitive, and gateway calls inside a trace. It
// moves backfill_before to the oldest start marked, so owners sharing that start are not skipped (marking one
// again is harmless), or just before it when every owner marked shares one start, and to null (done) when fewer
// than limit were marked.
func (s *PG) MarkTextBackfill(ctx context.Context, project string, limit int) (bool, error) {
	done := true
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var before *time.Time
		err := tx.QueryRow(ctx, `SELECT backfill_before FROM trace_search_projects WHERE project = $1 FOR UPDATE`, project).Scan(&before)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && before == nil {
			return nil
		}
		if err != nil {
			return err
		}
		var n int
		var oldest, newest *time.Time
		err = tx.QueryRow(ctx, `WITH pick AS (
			SELECT * FROM (
			  (SELECT s.id AS capture_id, s.started_at FROM spans s
			   WHERE s.project = $1 AND s.started_at <= $2 AND s.has_text AND NOT s.sensitive
			     AND EXISTS (SELECT 1 FROM captures c WHERE c.call_id = s.id AND c.expires_at > now())
			   ORDER BY s.started_at DESC LIMIT $3)
			  UNION ALL
			  (SELECT r.call_id, r.started_at FROM calls r
			   WHERE r.project = $1 AND r.started_at <= $2 AND r.trace_id <> '' AND r.parent_span_id <> '' AND r.has_capture
			     AND NOT r.sensitive AND EXISTS (SELECT 1 FROM captures c WHERE c.call_id = r.call_id AND c.expires_at > now())
			   ORDER BY r.started_at DESC LIMIT $3)) u
			ORDER BY started_at DESC LIMIT $3),
		ins AS (INSERT INTO trace_text_dirty (capture_id, project) SELECT DISTINCT capture_id, $1 FROM pick ON CONFLICT DO NOTHING)
		SELECT count(*), min(started_at), max(started_at) FROM pick`, project, *before, limit).Scan(&n, &oldest, &newest)
		if err != nil {
			return err
		}
		switch {
		case n < limit:
			oldest = nil
		case oldest.Equal(*newest): // one start fills the batch: <= it would mark the same owners again
			done, *oldest = false, oldest.Add(-time.Microsecond)
		default:
			done = false
		}
		_, err = tx.Exec(ctx, `UPDATE trace_search_projects SET backfill_before = $2 WHERE project = $1`, project, oldest)
		return err
	})
	return done, err
}

// ClaimTextDirty deletes up to limit marks, oldest first, and answers them with their owners joined: the span
// whose id is the capture id, else the call whose call id it is. A call outside a trace is Found with no TraceID,
// so the job drops it at once instead of keeping it as an owner not stored yet.
func (s *PG) ClaimTextDirty(ctx context.Context, limit int) ([]core.TextOwner, error) {
	rows, _ := s.pool.Query(ctx, `WITH d AS (
		DELETE FROM trace_text_dirty WHERE capture_id IN (
		  SELECT capture_id FROM trace_text_dirty ORDER BY marked_at, capture_id LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING capture_id, project, marked_at)
	SELECT d.capture_id::text, d.project, d.marked_at, s.id IS NOT NULL OR r.call_id IS NOT NULL,
	  coalesce(s.trace_id, r.trace_id, ''), coalesce(s.span_id, ''), coalesce(s.call_id::text, r.call_id::text, ''),
	  coalesce(s.operation, r.operation, ''), coalesce(s.tenant, r.tenant, ''),
	  coalesce(s.sensitive OR coalesce(sr.sensitive, false), r.sensitive, false)
	FROM d
	LEFT JOIN spans s ON s.id = d.capture_id AND s.project = d.project
	LEFT JOIN LATERAL (SELECT bool_or(x.sensitive OR x.privacy = 'zdr') AS sensitive FROM calls x
	  WHERE s.call_id IS NOT NULL AND x.call_id = s.call_id) sr ON true
	LEFT JOIN LATERAL (SELECT x.call_id,
	    CASE WHEN bool_and(x.trace_id <> '' AND x.parent_span_id <> '') THEN min(x.trace_id) ELSE '' END AS trace_id,
	    min(x.operation) AS operation, min(x.tenant) AS tenant, bool_or(x.sensitive OR x.privacy = 'zdr') AS sensitive FROM calls x
	  WHERE s.id IS NULL AND x.call_id = d.capture_id AND x.project = d.project
	  GROUP BY x.call_id) r ON true
	ORDER BY d.marked_at, d.capture_id`, limit)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (core.TextOwner, error) {
		var o core.TextOwner
		err := r.Scan(&o.CaptureID, &o.Project, &o.MarkedAt, &o.Found, &o.TraceID, &o.SpanID, &o.CallID, &o.Operation, &o.Tenant, &o.Sensitive)
		return o, err
	})
}

// RequeueTextDirty marks again the captures whose owners are not stored yet, keeping their first mark's time.
func (s *PG) RequeueTextDirty(ctx context.Context, owners []core.TextOwner) error {
	if len(owners) == 0 {
		return nil
	}
	ids, projects, at := make([]string, len(owners)), make([]string, len(owners)), make([]time.Time, len(owners))
	for i, o := range owners {
		ids[i], projects[i], at[i] = o.CaptureID, o.Project, o.MarkedAt
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO trace_text_dirty (capture_id, project, marked_at)
		SELECT * FROM unnest($1::uuid[], $2::text[], $3::timestamptz[]) ON CONFLICT DO NOTHING`, ids, projects, at)
	return err
}

// PutTraceText stores index rows, each side as to_tsvector('simple', ...), with their capture's expires_at, and
// answers how many it wrote. A row whose capture is gone is not written and does not fail the others.
func (s *PG) PutTraceText(ctx context.Context, rows []core.TraceTextRow) (int, error) {
	n, err := s.putTraceText(ctx, rows)
	if !skippable(err) {
		return n, err
	}
	n = 0 // a capture went between the join and the insert, or a text is past what a tsvector holds: one at a time
	for _, r := range rows {
		m, err := s.putTraceText(ctx, []core.TraceTextRow{r})
		if err != nil && !skippable(err) {
			return n, err
		}
		n += m
	}
	return n, nil
}

// skippable is an error that fails one index row only: its capture is gone (23503) or its text is past a
// tsvector's limits (54000).
func skippable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "23503" || pgErr.Code == "54000")
}

func (s *PG) putTraceText(ctx context.Context, rows []core.TraceTextRow) (int, error) {
	cols := make([][]string, 9)
	for _, r := range rows {
		for i, v := range []string{r.CaptureID, r.Project, r.TraceID, r.SpanID, r.CallID, r.Operation, r.Tenant, r.Input, r.Output} {
			cols[i] = append(cols[i], v)
		}
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO trace_text_index (capture_id, project, trace_id, span_id, call_id, operation, tenant,
		  expires_at, input, output)
		SELECT u.capture_id, u.project, u.trace_id, u.span_id, nullif(u.call_id, '')::uuid, u.operation, u.tenant, c.expires_at,
		  to_tsvector('simple', u.input), to_tsvector('simple', u.output)
		FROM unnest($1::uuid[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[], $9::text[])
		  AS u(capture_id, project, trace_id, span_id, call_id, operation, tenant, input, output)
		JOIN captures c ON c.call_id = u.capture_id AND c.project = u.project
		ON CONFLICT (capture_id) DO UPDATE SET input = EXCLUDED.input, output = EXCLUDED.output, expires_at = EXCLUDED.expires_at,
		  indexed_at = now()`,
		cols[0], cols[1], cols[2], cols[3], cols[4], cols[5], cols[6], cols[7], cols[8])
	return int(tag.RowsAffected()), err
}

// DeleteTraceText deletes up to limit index rows of project whose operation is in operations or tenant in
// tenants, and answers how many; nil lists delete every row of the project.
func (s *PG) DeleteTraceText(ctx context.Context, project string, operations, tenants []string, limit int) (int64, error) {
	cond, args := "TRUE", []any{project, limit}
	if operations != nil || tenants != nil {
		cond, args = "(operation = ANY($3::text[]) OR tenant = ANY($4::text[]))", append(args, operations, tenants)
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM trace_text_index WHERE capture_id IN (
		SELECT capture_id FROM trace_text_index WHERE project = $1 AND `+cond+` LIMIT $2)`, args...)
	return tag.RowsAffected(), err
}

// TraceTextMatches answers, per trace id, the live indexed texts the terms matched: one match per row and side,
// in the step's start order, at most TextMaxMatches a trace.
func (s *PG) TraceTextMatches(ctx context.Context, project string, traceIDs []string, terms []core.TextTerm) (map[string][]core.TraceTextMatch, error) {
	return s.traceTextMatches(ctx, project, traceIDs, terms, textSearchTimeout)
}

// traceTextMatches is TraceTextMatches under the statement timeout d.
func (s *PG) traceTextMatches(ctx context.Context, project string, traceIDs []string, terms []core.TextTerm, d time.Duration) (map[string][]core.TraceTextMatch, error) {
	out := map[string][]core.TraceTextMatch{}
	if len(traceIDs) == 0 || len(terms) == 0 {
		return out, nil
	}
	args := []any{project, traceIDs}
	var in, outs []string
	for _, t := range terms {
		q := traces.TextQuery(t, &args)
		if t.Side != core.TextKeyOutput {
			in = append(in, "i.input @@ "+q)
		}
		if t.Side != core.TextKeyInput {
			outs = append(outs, "i.output @@ "+q)
		}
	}
	or := func(c []string) string {
		if len(c) == 0 {
			return "FALSE"
		}
		return "(" + strings.Join(c, " OR ") + ")"
	}
	sql := `WITH m AS (
		SELECT i.trace_id, i.span_id, i.call_id, i.capture_id, ` + or(in) + ` AS in_hit, ` + or(outs) + ` AS out_hit
		FROM trace_text_index i JOIN captures c ON c.call_id = i.capture_id
		WHERE i.project = $1 AND i.trace_id = ANY($2::text[]) AND i.expires_at > now() AND c.expires_at > now())
	SELECT trace_id, span_id, call_id, name, in_hit, out_hit FROM (
	  SELECT m.trace_id, m.span_id, coalesce(m.call_id::text, '') AS call_id, coalesce(s.name, r.operation, '') AS name, m.in_hit,
	    m.out_hit, row_number() OVER (PARTITION BY m.trace_id ORDER BY coalesce(s.started_at, r.started_at), m.capture_id) AS n
	  FROM m
	  LEFT JOIN spans s ON m.span_id <> '' AND s.project = $1 AND s.trace_id = m.trace_id AND s.span_id = m.span_id
	  LEFT JOIN LATERAL (SELECT x.operation, x.started_at FROM calls x WHERE m.span_id = '' AND x.call_id = m.call_id
	    ORDER BY x.attempt LIMIT 1) r ON true
	  WHERE m.in_hit OR m.out_hit) k
	WHERE n <= ` + strconv.Itoa(core.TextMaxMatches) + `
	ORDER BY trace_id, n`
	err := s.inReadTx(ctx, d, core.ErrTextSearchSlow, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, sql, args...)
		var traceID string
		var m core.TraceTextMatch
		var inHit, outHit bool
		_, err := pgx.ForEachRow(rows, []any{&traceID, &m.SpanID, &m.CallID, &m.Name, &inHit, &outHit}, func() error {
			for _, side := range []struct {
				name string
				hit  bool
			}{{core.TextSideInput, inHit}, {core.TextSideOutput, outHit}} {
				if side.hit && len(out[traceID]) < core.TextMaxMatches {
					mm := m
					mm.Side = side.name
					out[traceID] = append(out[traceID], mm)
				}
			}
			return nil
		})
		return err
	})
	return out, err
}
