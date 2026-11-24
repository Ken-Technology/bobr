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

// Query answers an analytics query (analytics.Run) in a read-only transaction of its own, so an analytics
// read never takes part in a write and never blocks the call path. A database error is returned as it is.
func (s *PG) Query(ctx context.Context, project string, q core.QuerySpec) (*core.QueryResult, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }() // nothing was written
	run := func(ctx context.Context, sql string, args []any) ([][]any, error) {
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
	return analytics.Run(ctx, project, q, time.Now().UTC(), run)
}
