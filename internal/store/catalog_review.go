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

// The review queue: listing review items, and closing or reopening one.

// ListReview lists the project's review items and the server's (project ""), newest first, at most 500 unless
// q.All. Status "" means open, "all" any status.
func (s *PG) ListReview(ctx context.Context, q core.ReviewQuery) ([]core.ReviewItem, error) {
	status := q.Status
	if status == "" {
		status = "open"
	}
	var limit *int64 // NULL: no limit
	if !q.All {
		limit = new(int64(500))
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+reviewColumns+` FROM review_items
		WHERE project IN ($1, '')
		  AND ($2 = 'all' OR status = $2) AND ($3 = '' OR kind = $3) AND ($4::bigint = 0 OR id = $4::bigint)
		ORDER BY id DESC
		LIMIT $5::bigint`, q.Project, status, q.Kind, q.ID, limit)
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.ReviewItem, error) { return scanReview(row) })
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []core.ReviewItem{}
	}
	return items, nil
}

// CountOpenReview counts the open review items of projects ("" is the server's) opened from from to to, both
// included, by kind. It reads every such item: ListReview's 500 does not cap it.
func (s *PG) CountOpenReview(ctx context.Context, projects []string, from, to time.Time) (map[string]int, error) {
	rows, _ := s.pool.Query(ctx, `SELECT kind, count(*) FROM review_items
		WHERE project = ANY($1) AND status = 'open' AND opened_at >= $2 AND opened_at <= $3
		GROUP BY kind`, nonNil(projects), from, to)
	out := map[string]int{}
	var kind string
	var n int
	_, err := pgx.ForEachRow(rows, []any{&kind, &n}, func() error {
		out[kind] = n
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ResolveReview closes an open item the project can see with status accepted or rejected (a person's answer) or
// closed (bobr's, once the item no longer applies), or with status open reopens a rejected unmatched item
// (opened_at stays; by, reason and at are not stored). Each is one statement, so two people cannot both close one
// item. An item the project cannot see is ErrNotFound; one in another state is ErrConflict.
func (s *PG) ResolveReview(ctx context.Context, project string, id int64, status, by, reason string, at time.Time) (core.ReviewItem, error) {
	var row pgx.Row
	switch status {
	case "accepted", "rejected", "closed":
		row = s.pool.QueryRow(ctx, `UPDATE review_items SET status = $3, resolved_at = $4, resolved_by = $5, reason = $6
			WHERE id = $1 AND project IN ($2, '') AND status = 'open'
			RETURNING `+reviewColumns, id, project, status, at, by, reason)
	case "open":
		row = s.pool.QueryRow(ctx, `UPDATE review_items SET status = 'open', resolved_at = NULL, resolved_by = '', reason = ''
			WHERE id = $1 AND project IN ($2, '') AND status = 'rejected' AND kind = 'unmatched'
			RETURNING `+reviewColumns, id, project)
	default:
		return core.ReviewItem{}, core.Errorf(core.ErrInvalid, "a review item is resolved as accepted, rejected, closed or open, not %q", status)
	}
	it, err := scanReview(row)
	if err == nil {
		return it, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		// An open item with the same subject makes a reopen a unique violation.
		return core.ReviewItem{}, pgError(err, "", "review item cannot be reopened: an open item has its subject")
	}
	var current string
	err = s.pool.QueryRow(ctx, `SELECT status FROM review_items WHERE id = $1 AND project IN ($2, '')`, id, project).Scan(&current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return core.ReviewItem{}, core.Errorf(core.ErrNotFound, "review item %d does not exist", id)
	case err != nil:
		return core.ReviewItem{}, err
	case status == "open":
		return core.ReviewItem{}, core.Errorf(core.ErrConflict, "review item %d is not a rejected unmatched item, so it cannot be reopened", id)
	}
	return core.ReviewItem{}, core.Errorf(core.ErrConflict, "review item %d is already %s", id, current)
}
