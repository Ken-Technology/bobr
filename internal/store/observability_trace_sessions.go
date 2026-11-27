// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Sessions and users. Observability task 48. Neither has a table: a session is the traces whose summary has its
// session_id plus its calls outside traces (a session id, no parent span, and no summary of their trace); a user is
// user_id on trace summaries. Money is a sum of ledger rows: the summaries' cost and the outside rows' cost, as
// numeric.

// sessionTraceCap is how many trace summaries GetSession answers at most.
const sessionTraceCap = 1000

var (
	errSessionListTimeout = core.Errorf(core.ErrInvalid, "the session list ran past 15 seconds; narrow the window or the filter")
	errUserListTimeout    = core.Errorf(core.ErrInvalid, "the user list ran past 15 seconds; narrow the window")
)

// sessionQuery is one read of session or user lines: a window and a filter, or one session (or user) over all time.
type sessionQuery struct {
	project, id  string // id: the session (or user) id, "" for every one
	since, until time.Time
	where        []core.Filter
	limit        int
	cursor       string
	slow         error // what a read the statement timeout cancelled answers; nil: the list's own message
}

// detailTimeout is what reading one session or user (what: "session" or "user") answers when the statement
// timeout cancelled it. The detail routes take no window or filter, so the list's advice would not fit.
func detailTimeout(what, id string) error {
	return core.Errorf(core.ErrInvalid, "%s %s took more than 15 seconds to read", what, id)
}

// lineCursor is the decoded cursor of the session and user lists: the last line's last_at, and its id.
type lineCursor struct {
	LastAt string `json:"last_at"`
	ID     string `json:"id"`
}

// ListSessions answers one page of sessions with something in the window, the latest last_at first, and the next
// page's cursor ("" on the last page). The list is never nil.
func (s *PG) ListSessions(ctx context.Context, project string, f core.ListFilter) ([]core.SessionSummary, string, error) {
	return s.sessionLines(ctx, sessionQuery{project: project, since: f.Since, until: f.Until, where: f.Where,
		limit: f.Limit, cursor: f.Cursor})
}

// GetSession answers a session's line over all time and its trace summaries in start order, at most 1,000; none:
// core.ErrNotFound.
func (s *PG) GetSession(ctx context.Context, project, sessionID string) (*core.SessionSummary, []core.TraceSummary, error) {
	if sessionID == "" { // sessionLines reads every session for no id
		return nil, nil, core.Errorf(core.ErrNotFound, "no session has an empty id")
	}
	slow := detailTimeout("session", sessionID)
	lines, _, err := s.sessionLines(ctx, sessionQuery{project: project, id: sessionID, limit: 1, slow: slow})
	if err != nil {
		return nil, nil, err
	}
	if len(lines) == 0 {
		return nil, nil, core.Errorf(core.ErrNotFound, "session %s is not stored", sessionID)
	}
	list, err := readTimed(ctx, s, `SELECT `+traceColumns+` FROM traces WHERE project = $1 AND session_id = $2
		ORDER BY started_at, trace_id LIMIT `+strconv.Itoa(sessionTraceCap), []any{project, sessionID}, slow,
		func(r pgx.CollectableRow) (core.TraceSummary, error) { return scanTrace(r) })
	if err != nil {
		return nil, nil, err
	}
	return &lines[0], list, nil
}

// ListUsers answers one page of users with a trace in the window, the latest last_at first, and the next page's
// cursor. It takes no filter.
func (s *PG) ListUsers(ctx context.Context, project string, f core.ListFilter) ([]core.UserSummary, string, error) {
	if len(f.Where) > 0 {
		return nil, "", core.Errorf(core.ErrInvalid, "the user list takes no filter")
	}
	return s.userLines(ctx, sessionQuery{project: project, since: f.Since, until: f.Until, limit: f.Limit, cursor: f.Cursor})
}

// GetUser answers a user's line over all time; none: core.ErrNotFound.
func (s *PG) GetUser(ctx context.Context, project, userID string) (*core.UserSummary, error) {
	if userID == "" { // userLines reads every user for no id
		return nil, core.Errorf(core.ErrNotFound, "no user has an empty id")
	}
	lines, _, err := s.userLines(ctx, sessionQuery{project: project, id: userID, limit: 1, slow: detailTimeout("user", userID)})
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, core.Errorf(core.ErrNotFound, "user %s is not stored", userID)
	}
	return &lines[0], nil
}

// sessionLines reads session lines. A call that belongs to a summarized trace counts in that trace only: the
// outside part keeps the rows with no parent span whose trace has no summary.
func (s *PG) sessionLines(ctx context.Context, q sessionQuery) ([]core.SessionSummary, string, error) {
	limit, err := lineLimit(q.limit)
	if err != nil {
		return nil, "", err
	}
	args := []any{q.project}
	param := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	window := func(alias string) string {
		w := ""
		if q.id != "" {
			w += ` AND ` + alias + `.session_id = ` + param(q.id)
		}
		if !q.since.IsZero() {
			w += ` AND ` + alias + `.started_at >= ` + param(q.since)
		}
		if !q.until.IsZero() {
			w += ` AND ` + alias + `.started_at < ` + param(q.until)
		}
		return w
	}
	sql := `WITH t AS (
		SELECT t.session_id, t.started_at, t.ended_at, t.calls, t.cost_usd, t.errors, t.user_id, t.environment, t.tags
		FROM traces t WHERE t.project = $1 AND t.session_id <> ''` + window("t") + `
	), c AS (
		SELECT c.session_id, c.call_id, min(c.started_at) AS first_at,
			max(c.started_at + c.latency_ms * interval '1 millisecond') AS last_at, sum(c.cost_usd) AS cost_usd,
			(array_agg(c.status ORDER BY c.attempt DESC, c.started_at DESC))[1] <> 'ok' AS failed
		FROM calls c
		WHERE c.project = $1 AND c.session_id <> '' AND c.parent_span_id = ''` + window("c") + `
			AND NOT EXISTS (SELECT 1 FROM traces x WHERE x.project = c.project AND x.trace_id = c.trace_id)
		GROUP BY c.session_id, c.call_id
	), s AS (
		SELECT session_id, min(first_at) AS first_at, max(last_at) AS last_at, sum(n_traces)::bigint AS traces,
			sum(n_calls)::bigint AS calls, sum(cost_usd) AS cost_usd, sum(n_errors)::bigint AS errors,
			coalesce((array_agg(user_id ORDER BY first_at) FILTER (WHERE user_id <> ''))[1], '') AS user_id
		FROM (
			SELECT session_id, started_at AS first_at, ended_at AS last_at, 1::bigint AS n_traces, calls AS n_calls,
				cost_usd::numeric AS cost_usd, errors AS n_errors, user_id FROM t
			UNION ALL
			SELECT session_id, first_at, last_at, 0, 1, cost_usd, CASE WHEN failed THEN 1 ELSE 0 END, '' FROM c
		) u
		GROUP BY session_id
	)
	SELECT s.session_id, s.first_at, s.last_at, s.traces, s.calls, s.cost_usd::float8, s.errors, s.user_id FROM s`
	where, err := traces.SessionWhereSQL(q.where, &args)
	if err != nil {
		return nil, "", err
	}
	sql += ` WHERE (` + where + `)`
	if q.cursor != "" {
		at, id, err := decodeLineCursor(q.cursor)
		if err != nil {
			return nil, "", err
		}
		sql += ` AND (s.last_at, s.session_id) < (` + param(at) + `::timestamptz, ` + param(id) + `)`
	}
	sql += ` ORDER BY s.last_at DESC, s.session_id DESC LIMIT ` + strconv.Itoa(limit+1)

	out, err := readTimed(ctx, s, sql, args, cmp.Or(q.slow, errSessionListTimeout), func(r pgx.CollectableRow) (core.SessionSummary, error) {
		var l core.SessionSummary
		err := r.Scan(&l.SessionID, &l.FirstAt, &l.LastAt, &l.Traces, &l.Calls, &l.CostUSD, &l.Errors, &l.UserID)
		l.FirstAt, l.LastAt = l.FirstAt.UTC(), l.LastAt.UTC()
		return l, err
	})
	if err != nil || len(out) <= limit {
		return out, "", err
	}
	out = out[:limit]
	return out, lineCursorOf(out[limit-1].LastAt, out[limit-1].SessionID), nil
}

// userLines reads user lines from the trace summaries.
func (s *PG) userLines(ctx context.Context, q sessionQuery) ([]core.UserSummary, string, error) {
	limit, err := lineLimit(q.limit)
	if err != nil {
		return nil, "", err
	}
	args := []any{q.project}
	param := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	sql := `SELECT t.user_id, count(*), count(DISTINCT t.session_id) FILTER (WHERE t.session_id <> ''),
		sum(t.cost_usd)::float8, sum(t.errors)::bigint, min(t.started_at), max(t.ended_at)
		FROM traces t WHERE t.project = $1 AND t.user_id <> ''`
	if q.id != "" {
		sql += ` AND t.user_id = ` + param(q.id)
	}
	if !q.since.IsZero() {
		sql += ` AND t.started_at >= ` + param(q.since)
	}
	if !q.until.IsZero() {
		sql += ` AND t.started_at < ` + param(q.until)
	}
	sql += ` GROUP BY t.user_id`
	if q.cursor != "" {
		at, id, err := decodeLineCursor(q.cursor)
		if err != nil {
			return nil, "", err
		}
		sql += ` HAVING (max(t.ended_at), t.user_id) < (` + param(at) + `::timestamptz, ` + param(id) + `)`
	}
	sql += ` ORDER BY max(t.ended_at) DESC, t.user_id DESC LIMIT ` + strconv.Itoa(limit+1)

	out, err := readTimed(ctx, s, sql, args, cmp.Or(q.slow, errUserListTimeout), func(r pgx.CollectableRow) (core.UserSummary, error) {
		var u core.UserSummary
		err := r.Scan(&u.UserID, &u.Traces, &u.Sessions, &u.CostUSD, &u.Errors, &u.FirstAt, &u.LastAt)
		u.FirstAt, u.LastAt = u.FirstAt.UTC(), u.LastAt.UTC()
		return u, err
	})
	if err != nil || len(out) <= limit {
		return out, "", err
	}
	out = out[:limit]
	return out, lineCursorOf(out[limit-1].LastAt, out[limit-1].UserID), nil
}

// lineLimit is a page size of the session and user lists: 0 means 50, else 1 to 200.
func lineLimit(n int) (int, error) {
	if n == 0 {
		return 50, nil
	}
	if n < 1 || n > 200 {
		return 0, core.Errorf(core.ErrInvalid, "limit must be from 1 to 200")
	}
	return n, nil
}

// lineCursorOf is the cursor after a line: base64url without padding of {"last_at", "id"}.
func lineCursorOf(lastAt time.Time, id string) string {
	b, _ := json.Marshal(lineCursor{LastAt: lastAt.UTC().Format(time.RFC3339Nano), ID: id}) // strings always marshal
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeLineCursor reads a cursor lineCursorOf made.
func decodeLineCursor(c string) (time.Time, string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	var cur lineCursor
	if err != nil || json.Unmarshal(b, &cur) != nil || cur.ID == "" {
		return time.Time{}, "", core.Errorf(core.ErrInvalid, "cursor is not one this list gave")
	}
	at, err := time.Parse(time.RFC3339Nano, cur.LastAt)
	if err != nil {
		return time.Time{}, "", core.Errorf(core.ErrInvalid, "cursor is not one this list gave")
	}
	return at, cur.ID, nil
}

// readTimed runs one statement in a read-only transaction of its own with the statement timeout of analytics
// queries (15 seconds), as the trace list does; a statement the timeout cancelled answers timeout. The list is
// never nil.
func readTimed[T any](ctx context.Context, s *PG, sql string, args []any, timeout error, scan pgx.RowToFunc[T]) ([]T, error) {
	tx, err := s.pool.BeginTx(ctx, queryTx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }() // nothing was written
	ms := strconv.FormatInt(queryTimeout.Milliseconds(), 10)
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+ms+"ms'"); err != nil {
		return nil, err
	}
	rows, _ := tx.Query(ctx, sql, args...)
	out, err := pgx.CollectRows(rows, scan)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "57014" && ctx.Err() == nil {
		return nil, timeout // query_canceled with the caller still waiting: the statement timeout
	}
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []T{}
	}
	return out, nil
}
