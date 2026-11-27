// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The settled reads of trace evals (observability task 75): the traces, or the sessions, that ended in a window,
// oldest end first, for a trace_backfill or trace_online run. They read summaries only, in a read-only
// transaction with the analytics statement timeout, never on the call path.

var errSettledTimeout = core.Errorf(core.ErrInvalid, "the settled read ran past 15 seconds; narrow the window or the filter")

// settledArgs checks a settled read's window and limit and answers its first three parameters and its where.
func settledArgs(project string, after, before time.Time, f core.TraceFilter, limit int) ([]any, string, error) {
	if limit < 1 || limit > core.FromTracesMaxRead {
		return nil, "", core.Errorf(core.ErrInvalid, "limit must be from 1 to 1000")
	}
	if !before.After(after) {
		return nil, "", core.Errorf(core.ErrInvalid, "after must be before before")
	}
	args := []any{project, after, before}
	where, err := traces.WhereSQL("t", f.Where, &args)
	return args, where, err
}

// SettledTraces answers up to limit traces f.Where selects that ended in (after, before], by ended_at, then
// trace id. f's other fields are ignored.
func (s *PG) SettledTraces(ctx context.Context, project string, after, before time.Time, f core.TraceFilter, limit int) ([]core.TraceSummary, error) {
	args, where, err := settledArgs(project, after, before, f, limit)
	if err != nil {
		return nil, err
	}
	sql := `SELECT ` + traceColumns + ` FROM traces t
		WHERE t.project = $1 AND t.ended_at > $2 AND t.ended_at <= $3 AND (` + where + `)
		ORDER BY t.ended_at, t.trace_id LIMIT ` + strconv.Itoa(limit)
	return readTimed(ctx, s, sql, args, errSettledTimeout, func(r pgx.CollectableRow) (core.TraceSummary, error) { return scanTrace(r) })
}

// SettledSessions answers up to limit sessions with a trace f.Where selects that ended in (after, before], and
// whose last trace ended in it, by that end, then session id. A session's numbers count its traces only, not its
// calls outside traces. f's other fields are ignored.
func (s *PG) SettledSessions(ctx context.Context, project string, after, before time.Time, f core.TraceFilter, limit int) ([]core.SessionSummary, error) {
	args, where, err := settledArgs(project, after, before, f, limit)
	if err != nil {
		return nil, err
	}
	sql := `WITH hit AS (
		SELECT DISTINCT t.session_id FROM traces t
		WHERE t.project = $1 AND t.session_id <> '' AND t.ended_at > $2 AND t.ended_at <= $3 AND (` + where + `)
	), s AS (
		SELECT u.session_id, min(u.started_at) AS first_at, max(u.ended_at) AS last_at, count(*) AS traces,
			sum(u.calls)::bigint AS calls, sum(u.cost_usd::numeric) AS cost_usd, sum(u.errors)::bigint AS errors,
			coalesce((array_agg(u.user_id ORDER BY u.started_at) FILTER (WHERE u.user_id <> ''))[1], '') AS user_id
		FROM traces u JOIN hit h ON h.session_id = u.session_id
		WHERE u.project = $1
		GROUP BY u.session_id
	)
	SELECT session_id, first_at, last_at, traces, calls, cost_usd::float8, errors, user_id FROM s
	WHERE last_at > $2 AND last_at <= $3
	ORDER BY last_at, session_id LIMIT ` + strconv.Itoa(limit)
	return readTimed(ctx, s, sql, args, errSettledTimeout, func(r pgx.CollectableRow) (core.SessionSummary, error) {
		var l core.SessionSummary
		err := r.Scan(&l.SessionID, &l.FirstAt, &l.LastAt, &l.Traces, &l.Calls, &l.CostUSD, &l.Errors, &l.UserID)
		l.FirstAt, l.LastAt = l.FirstAt.UTC(), l.LastAt.UTC()
		return l, err
	})
}
