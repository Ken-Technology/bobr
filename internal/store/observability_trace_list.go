// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
	rest, terms, err := traces.TextTerms(f.Where)
	if err != nil {
		return nil, "", err
	}
	where, err := traces.WhereSQL("t", rest, &args)
	if err != nil {
		return nil, "", err
	}
	sql += ` AND (` + where + `)`
	timeout, slow := queryTimeout, errTraceListTimeout
	if len(terms) > 0 { // task 73: the text terms, under their own timeout
		sql += ` AND ` + traces.TextWhereSQL("t", terms, &args)
		timeout, slow = textSearchTimeout, core.ErrTextSearchSlow
	}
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

	start := time.Now()
	out, err := s.readTraces(ctx, sql, args, timeout, slow)
	if err != nil {
		return nil, "", err
	}
	next := len(out) > limit
	out = out[:min(len(out), limit)]
	if err := s.setMatches(ctx, project, out, terms, timeout-time.Since(start)); err != nil {
		return nil, "", err
	}
	if !next {
		return out, "", nil
	}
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

// cursorDecimal is the shape of the cost value a cursor holds: a plain decimal, as FormatFloat 'f' writes it.
var cursorDecimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// decodeTraceCursor reads a cursor of the trace list made for order, and answers its value as the parameter of
// typ, and its trace id.
func decodeTraceCursor(c, order, typ string) (any, string, error) {
	bad := core.Errorf(core.ErrInvalid, "cursor is not one this list gave")
	b, err := base64.RawURLEncoding.DecodeString(c)
	var cur traceCursor
	if err != nil || json.Unmarshal(b, &cur) != nil || cur.TraceID == "" || strings.ContainsRune(cur.TraceID, 0) ||
		!utf8.ValidString(cur.TraceID) { // Postgres refuses a NUL or invalid UTF-8 in text: a 500, not this 400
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
		if !cursorDecimal.MatchString(cur.Value) { // not ParseFloat: it takes 0x1p-2, which numeric refuses, and NaN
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

// textSearchTimeout is the statement timeout of a list with a text term. A test shortens it.
var textSearchTimeout = core.TextSearchTimeout

// setMatches sets each summary's Matches from the positive text terms of every group, when there is one, within
// left: the part of the list's text search timeout the list's own statement did not use.
func (s *PG) setMatches(ctx context.Context, project string, out []core.TraceSummary, terms [][]core.TextTerm, left time.Duration) error {
	var positive []core.TextTerm
	for _, g := range terms {
		for _, t := range g {
			if !t.Negate {
				positive = append(positive, t)
			}
		}
	}
	if len(positive) == 0 || len(out) == 0 {
		return nil
	}
	ids := make([]string, len(out))
	for i, t := range out {
		ids[i] = t.TraceID
	}
	if left < time.Millisecond { // statement_timeout 0 would mean none
		return core.ErrTextSearchSlow
	}
	matches, err := s.traceTextMatches(ctx, project, ids, positive, left)
	for i := range out {
		out[i].Matches = matches[out[i].TraceID]
	}
	return err
}

// readTraces runs the list's statement in a read-only transaction of its own with the statement timeout d, as
// Query does; a statement the timeout cancelled answers slow.
func (s *PG) readTraces(ctx context.Context, sql string, args []any, d time.Duration, slow error) ([]core.TraceSummary, error) {
	out := []core.TraceSummary{}
	err := s.inReadTx(ctx, d, slow, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, sql, args...)
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (core.TraceSummary, error) { return scanTrace(r) })
		out = append(out, list...)
		return err
	})
	return out, err
}

// inReadTx runs fn in a read-only transaction of its own with the statement timeout d; a statement the timeout
// cancelled while the caller still waits answers slow.
func (s *PG) inReadTx(ctx context.Context, d time.Duration, slow error, fn func(pgx.Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, queryTx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }() // nothing was written
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+strconv.FormatInt(d.Milliseconds(), 10)+"ms'"); err != nil {
		return err
	}
	err = fn(tx)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "57014" && ctx.Err() == nil {
		return slow // query_canceled with the caller still waiting: the statement timeout
	}
	return err
}
