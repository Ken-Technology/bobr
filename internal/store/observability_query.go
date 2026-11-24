// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The analytics query over the ledger. internal/analytics writes the SQL; the store only runs it.

// queryTx is the transaction every statement of one query runs in. Read-only, so an analytics read never takes
// part in a write and never blocks the call path. REPEATABLE READ, so the rows and the totals read one snapshot
// of the ledger and add up even while calls land between the two statements. A read-only REPEATABLE READ
// transaction takes no extra locks and never fails to serialize.
var queryTx = pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}

// Query answers an analytics query (analytics.Run) in a read-only transaction of its own, so an analytics
// read never takes part in a write and never blocks the call path. A database error is returned as it is.
func (s *PG) Query(ctx context.Context, project string, q core.QuerySpec) (*core.QueryResult, error) {
	run, done := s.queryRunner(ctx)
	defer done()
	return analytics.Run(ctx, project, q, time.Now().UTC(), run)
}

// queryRunner returns the Runner of one query and done, which ends its transaction (queryTx). The transaction
// begins on the first statement, so a query Run refuses costs no connection, and answers its error even while
// the database is down. Statements run one at a time, as every Runner's do.
func (s *PG) queryRunner(ctx context.Context) (run analytics.Runner, done func()) {
	var tx pgx.Tx
	run = func(ctx context.Context, sql string, args []any) ([][]any, error) {
		if tx == nil {
			t, err := s.pool.BeginTx(ctx, queryTx)
			if err != nil {
				return nil, err
			}
			tx = t
		}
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
	done = func() {
		if tx != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx)) // nothing was written
			tx = nil
		}
	}
	return run, done
}
