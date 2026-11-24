// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// WebhookDue returns, by name, the projects with a change after their change webhook cursor whose next
// try is due. A project with no cursor row counts as at change 0, due now.
func (s *PG) WebhookDue(ctx context.Context) ([]string, error) {
	rows, _ := s.pool.Query(ctx, `
		SELECT p.name FROM projects p
		LEFT JOIN change_webhook_cursors w ON w.project = p.name
		WHERE (w.project IS NULL OR w.next_at <= now())
		  AND EXISTS (SELECT 1 FROM registry_changes c WHERE c.project = p.name AND c.id > coalesce(w.change_id, 0))
		ORDER BY p.name`)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// DeliverWebhook claims the project's change webhook cursor and hands deliver the next changes after it, up
// to limit, oldest first, with the tries that failed in a row so far. The cursor row is locked with FOR
// UPDATE SKIP LOCKED until deliver returns, so only one process delivers a project at a time: claimed is
// false when another holds it, or when its next try is not due yet. The cursor then moves past the first
// done changes. retryIn above 0 adds one to tries and puts the next try retryIn from now; 0 sets tries
// to 0. A project with no cursor row starts at change 0. With no change after the cursor, deliver is not
// called and claimed is true.
func (s *PG) DeliverWebhook(ctx context.Context, project string, limit int,
	deliver func(changes []core.Change, tries int) (done int, retryIn time.Duration)) (claimed bool, err error) {
	if limit <= 0 {
		limit = 20
	}
	// Its own statement, committed at once: a new row held uncommitted would block every other process
	// that tries to insert it until this delivery ends.
	if _, err := s.pool.Exec(ctx, `INSERT INTO change_webhook_cursors (project, change_id) VALUES ($1, 0)
		ON CONFLICT (project) DO NOTHING`, project); err != nil {
		return false, pgError(err, "", "")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var cursor int64
	var tries int
	err = tx.QueryRow(ctx, `SELECT change_id, tries FROM change_webhook_cursors
		WHERE project = $1 AND next_at <= now() FOR UPDATE SKIP LOCKED`, project).Scan(&cursor, &tries)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	rows, _ := tx.Query(ctx, `SELECT `+changeColumns+` FROM registry_changes
		WHERE project = $1 AND id > $2 ORDER BY id LIMIT $3`, project, cursor, limit)
	changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Change, error) { return scanChange(row) })
	if err != nil {
		return false, err
	}
	if len(changes) == 0 {
		return true, tx.Commit(ctx)
	}
	done, retryIn := deliver(changes, tries)
	done = min(max(done, 0), len(changes))
	if done > 0 {
		cursor = changes[done-1].ID
	}
	// The changes delivered count even when ctx ended while they were sent: fewer repeats after a restart.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if retryIn > 0 {
		_, err = tx.Exec(wctx, `UPDATE change_webhook_cursors SET change_id = $2, tries = tries + 1,
			next_at = clock_timestamp() + $3 * interval '1 microsecond', updated_at = clock_timestamp() WHERE project = $1`,
			project, cursor, retryIn.Microseconds())
	} else {
		_, err = tx.Exec(wctx, `UPDATE change_webhook_cursors SET change_id = $2, tries = 0,
			updated_at = clock_timestamp() WHERE project = $1`, project, cursor)
	}
	if err != nil {
		return true, err
	}
	return true, tx.Commit(wctx)
}
