// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Catalog history: each field a run changed in a catalog model or offer, kept for good. Rows are never updated
// or deleted.

// historyChunk is the most rows one AddHistory statement inserts.
const historyChunk = 1000

// historyValue is a change's before or after as a jsonb value: empty and JSON null are SQL NULL.
func historyValue(raw json.RawMessage) json.RawMessage {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return raw
}

// AddHistory stores a run's changes in the order given, so their ids follow that order, in one transaction: a
// run's history is stored whole or not at all. No changes: no statement.
func (s *PG) AddHistory(ctx context.Context, runID int64, changes []core.CatalogChange) error {
	if len(changes) == 0 {
		return nil
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for start := 0; start < len(changes); start += historyChunk {
			chunk := changes[start:min(start+historyChunk, len(changes))]
			runs := make([]int64, len(chunk))
			subjects, fields := make([]string, len(chunk)), make([]string, len(chunk))
			befores, afters := make([]json.RawMessage, len(chunk)), make([]json.RawMessage, len(chunk))
			for i, c := range chunk {
				runs[i], subjects[i], fields[i] = runID, c.Subject, c.Field
				befores[i], afters[i] = historyValue(c.Before), historyValue(c.After)
			}
			// unnest reads the arrays in order, so the ids follow the order given.
			if _, err := tx.Exec(ctx, `INSERT INTO catalog_history (run_id, subject, field, before, after)
				SELECT * FROM unnest($1::bigint[], $2::text[], $3::text[], $4::jsonb[], $5::jsonb[])`,
				runs, subjects, fields, befores, afters); err != nil {
				return err
			}
		}
		return nil
	})
}

// History returns catalog history rows, newest first: one run's, the runs' after a run, or the runs' started at
// or after a time. A SQL NULL value reads back as JSON null.
func (s *PG) History(ctx context.Context, q core.HistoryQuery) ([]core.CatalogChange, error) {
	limit := q.Limit
	switch {
	case limit == 0:
		limit = 500
	case limit < 0 || limit > 5000:
		return nil, core.Errorf(core.ErrInvalid, "history limit must be from 1 to 5000")
	}
	rows, _ := s.pool.Query(ctx, `SELECT h.run_id, h.subject, h.field, h.before, h.after
		FROM catalog_history h JOIN catalog_runs r ON r.id = h.run_id
		WHERE ($1::bigint = 0 OR h.run_id = $1)
			AND ($2::bigint = 0 OR h.run_id > $2)
			AND ($3::timestamptz IS NULL OR r.started_at >= $3)
		ORDER BY h.id DESC
		LIMIT $4`, q.RunID, q.AfterRun, timeOrNull(q.Since), limit)
	changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.CatalogChange, error) {
		var c core.CatalogChange
		var before, after []byte
		if err := row.Scan(&c.RunID, &c.Subject, &c.Field, &before, &after); err != nil {
			return c, err
		}
		c.Before, c.After = historyRead(before), historyRead(after)
		return c, nil
	})
	if err != nil {
		return nil, err
	}
	if changes == nil {
		changes = []core.CatalogChange{}
	}
	return changes, nil
}

// historyRead is a stored jsonb value as read back: SQL NULL is JSON null.
func historyRead(raw []byte) json.RawMessage {
	if raw == nil {
		return json.RawMessage("null")
	}
	return json.RawMessage(raw)
}
