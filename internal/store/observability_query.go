// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The analytics query over the ledger. internal/analytics writes the SQL; the store only runs it.

// queryTx is the transaction every statement of one query runs in. Read-only, so an analytics read never takes
// part in a write and never blocks the call path. REPEATABLE READ, so the rows and the totals read one snapshot
// of the ledger and add up even while calls land between the two statements. A read-only REPEATABLE READ
// transaction takes no extra locks and never fails to serialize.
var queryTx = pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}

// queryGates gives each store one gate of analytics.MaxConcurrent queries per project, so analytics reads never
// take every connection the call path needs.
var queryGates sync.Map // *PG -> *analytics.Gate

// queryTimeout is the statement timeout of every statement of a query. A test shortens it.
var queryTimeout = analytics.StatementTimeout

// errQueryTimeout is what a statement the timeout cancelled answers.
var errQueryTimeout = core.Errorf(core.ErrInvalid, "the query ran past 15 seconds; narrow the window, the filter or the breakdown")

// queryGate is the gate of s.
func (s *PG) queryGate() *analytics.Gate {
	g, _ := queryGates.LoadOrStore(s, analytics.NewGate(analytics.MaxConcurrent))
	return g.(*analytics.Gate)
}

// Query answers an analytics query (analytics.Run) at now, the caller's clock: the end of a window with no until,
// and the hour the planner takes as the current one. It runs in a read-only transaction of its own, so an
// analytics read never takes part in a write and never blocks the call path. A project that already runs
// analytics.MaxConcurrent queries in this process gets analytics.ErrBusy. A statement past the timeout answers an
// ErrInvalid error; any other database error is returned as it is.
func (s *PG) Query(ctx context.Context, project string, q core.QuerySpec, now time.Time) (*core.QueryResult, error) {
	leave, ok := s.queryGate().Enter(project)
	if !ok {
		return nil, analytics.ErrBusy
	}
	defer leave()
	run, done := s.queryRunner(ctx)
	defer done()
	return analytics.Run(ctx, project, q, now.UTC(), run)
}

// queryRunner returns the Runner of one query and done, which ends its transaction (queryTx). The transaction
// begins on the first statement, with the statement timeout (queryTimeout) set for it alone, so a query Run
// refuses costs no connection, and answers its error even while the database is down. Statements run one at a
// time, as every Runner's do.
func (s *PG) queryRunner(ctx context.Context) (run analytics.Runner, done func()) {
	var tx pgx.Tx
	run = func(ctx context.Context, sql string, args []any) ([][]any, error) {
		if tx == nil {
			t, err := s.pool.BeginTx(ctx, queryTx)
			if err != nil {
				return nil, err
			}
			tx = t
			ms := strconv.FormatInt(queryTimeout.Milliseconds(), 10)
			if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+ms+"ms'"); err != nil {
				return nil, err
			}
		}
		out, err := queryRows(ctx, tx, sql, args)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "57014" && ctx.Err() == nil {
			return nil, errQueryTimeout // query_canceled with the caller still waiting: the statement timeout
		}
		return out, err
	}
	done = func() {
		if tx != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx)) // nothing was written
			tx = nil
		}
	}
	return run, done
}

// queryRows runs one statement in tx and returns its rows, each a slice of scanned values.
func queryRows(ctx context.Context, tx pgx.Tx, sql string, args []any) ([][]any, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]any
	for rows.Next() {
		v, err := rows.Values()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
