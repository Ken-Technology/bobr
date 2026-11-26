// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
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

// The trace list: summaries of a project, filtered by the trace filter, keyset paged. Observability task 46.

// traceOrders maps each order to its column, and the type its cursor value is cast to; the trace id breaks ties
// in the same direction.
var traceOrders = map[string]struct {
	col, typ string
	desc     bool
}{
	"-started_at":  {"t.started_at", "timestamptz", true},
	"started_at":   {"t.started_at", "timestamptz", false},
	"-cost_usd":    {"t.cost_usd", "numeric", true},
	"-duration_ms": {"t.duration_ms", "bigint", true},
	"-errors":      {"t.errors", "bigint", true},
}

// traceCursor is the decoded cursor of the trace list: the last row's order value as text, and its trace id.
type traceCursor struct {
	Order   string `json:"order"`
	Value   string `json:"value"`
	TraceID string `json:"trace_id"`
}

// errTraceListTimeout is what a page the statement timeout cancelled answers.
var errTraceListTimeout = core.Errorf(core.ErrInvalid, "the trace list ran past 15 seconds; narrow the window or the filter")

// ListTraces answers one page of trace summaries and the next page's cursor ("" on the last page). The list is
// never nil. It reads in a read-only transaction with the analytics statement timeout (15 seconds), so a list
// never blocks the call path.
func (s *PG) ListTraces(ctx context.Context, project string, f core.TraceFilter) ([]core.TraceSummary, string, error) {
	order := f.Order
	if order == "" {
		order = "-started_at"
	}
	o, ok := traceOrders[order]
	if !ok {
		return nil, "", core.Errorf(core.ErrInvalid, "order must be one of -started_at, started_at, -cost_usd, -duration_ms, -errors")
	}
	limit := f.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 200 {
		return nil, "", core.Errorf(core.ErrInvalid, "limit must be from 1 to 200")
	}
	args := []any{project}
	param := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	sql := `SELECT ` + traceColumns + ` FROM traces t WHERE t.project = $1`
	if !f.Since.IsZero() {
		sql += ` AND t.started_at >= ` + param(f.Since)
	}
	if !f.Until.IsZero() {
		sql += ` AND t.started_at < ` + param(f.Until)
	}
	where, err := traces.WhereSQL("t", f.Where, &args)
	if err != nil {
		return nil, "", err
	}
	sql += ` AND (` + where + `)`
	dir, cmp := "ASC", ">"
	if o.desc {
		dir, cmp = "DESC", "<"
	}
	if f.Cursor != "" {
		v, id, err := decodeTraceCursor(f.Cursor, order, o.typ)
		if err != nil {
			return nil, "", err
		}
		sql += ` AND (` + o.col + `, t.trace_id) ` + cmp + ` (` + param(v) + `::` + o.typ + `, ` + param(id) + `)`
	}
	sql += ` ORDER BY ` + o.col + ` ` + dir + `, t.trace_id ` + dir + ` LIMIT ` + strconv.Itoa(limit+1)

	out, err := s.readTraces(ctx, sql, args)
	if err != nil {
		return nil, "", err
	}
	if len(out) <= limit {
		return out, "", nil
	}
	out = out[:limit]
	last := out[limit-1]
	var v string
	switch order {
	case "-started_at", "started_at":
		v = last.StartedAt.UTC().Format(time.RFC3339Nano)
	case "-cost_usd":
		v = strconv.FormatFloat(last.CostUSD, 'f', 9, 64)
	case "-duration_ms":
		v = strconv.FormatInt(last.DurationMS, 10)
	case "-errors":
		v = strconv.FormatInt(last.Errors, 10)
	}
	b, _ := json.Marshal(traceCursor{Order: order, Value: v, TraceID: last.TraceID}) // strings always marshal
	return out, base64.RawURLEncoding.EncodeToString(b), nil
}

// decodeTraceCursor reads a cursor of the trace list made for order, and answers its value as the parameter of
// typ, and its trace id.
func decodeTraceCursor(c, order, typ string) (any, string, error) {
	bad := core.Errorf(core.ErrInvalid, "cursor is not one this list gave")
	b, err := base64.RawURLEncoding.DecodeString(c)
	var cur traceCursor
	if err != nil || json.Unmarshal(b, &cur) != nil || cur.TraceID == "" {
		return nil, "", bad
	}
	if cur.Order != order {
		return nil, "", core.Errorf(core.ErrInvalid, "cursor was made for order %s, not %s", cur.Order, order)
	}
	switch typ {
	case "timestamptz":
		at, err := time.Parse(time.RFC3339Nano, cur.Value)
		if err != nil {
			return nil, "", bad
		}
		return at, cur.TraceID, nil
	case "numeric":
		if _, err := strconv.ParseFloat(cur.Value, 64); err != nil {
			return nil, "", bad
		}
		return cur.Value, cur.TraceID, nil
	default:
		n, err := strconv.ParseInt(cur.Value, 10, 64)
		if err != nil {
			return nil, "", bad
		}
		return n, cur.TraceID, nil
	}
}

// readTraces runs the list's statement in a read-only transaction of its own with the statement timeout of
// analytics queries (queryTimeout), as Query does.
func (s *PG) readTraces(ctx context.Context, sql string, args []any) ([]core.TraceSummary, error) {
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
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (core.TraceSummary, error) { return scanTrace(r) })
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "57014" && ctx.Err() == nil {
		return nil, errTraceListTimeout // query_canceled with the caller still waiting: the statement timeout
	}
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.TraceSummary{}
	}
	return out, nil
}
