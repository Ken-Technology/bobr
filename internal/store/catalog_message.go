// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Usage sums and notice reads: what the estimator and the notice routes read. Token sums only, never call text.

// UsageSums sums the production rows of one model: status ok, trusted, through the gateway, no run tag, from
// q.Since and before q.Until when it is set, of family q.Family when it is set. One sum per operation, vendor
// and payer, in that order; both payers come back. With q.ByLane each sum is one lane's too, in Lane. Units leave
// out calls served through a bridge (the fact bridge): such a call bills its chat tokens, and its units are only the
// record.
func (s *PG) UsageSums(ctx context.Context, q core.UsageQuery) ([]core.UsageSum, error) {
	if q.Model == "" || q.Since.IsZero() {
		return nil, core.Errorf(core.ErrInvalid, "UsageSums needs a model and a start")
	}
	var until *time.Time
	if !q.Until.IsZero() {
		until = &q.Until
	}
	rows, _ := s.pool.Query(ctx, `SELECT operation, vendor, payer, CASE WHEN $7::bool THEN lane ELSE '' END AS by_lane,
			count(*), sum(input_tokens)::bigint, sum(cache_read_tokens)::bigint,
			sum(cache_write_tokens)::bigint, sum(cache_write_long_tokens)::bigint, sum(reasoning_tokens)::bigint,
			sum(output_tokens)::bigint, COALESCE(sum(units) FILTER (WHERE NOT facts ? 'bridge'), 0),
			COALESCE(sum(vendor_cost_usd), 0)::float8, min(started_at),
			sum(cost_usd)::float8
		FROM calls
		WHERE project = $1 AND model = $2 AND ($3::text = '' OR family = $3)
			AND started_at >= $4 AND ($5::timestamptz IS NULL OR started_at < $5)
			AND status = 'ok' AND trusted AND source = $6 AND run = ''
		GROUP BY operation, vendor, payer, by_lane
		ORDER BY operation, vendor, payer, by_lane`, q.Project, q.Model, q.Family, q.Since, until, core.SourceGateway, q.ByLane)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.UsageSum, error) {
		u := core.UsageSum{Model: q.Model}
		err := row.Scan(&u.Operation, &u.Vendor, &u.Payer, &u.Lane, &u.Calls, &u.InputTokens, &u.CacheReadTokens,
			&u.CacheWriteTokens, &u.CacheWriteLongTokens, &u.ReasoningTokens, &u.OutputTokens, &u.Units,
			&u.VendorCostUSD, &u.First, &u.CostUSD)
		u.First = u.First.UTC()
		return u, err
	})
}

const noticeColumns = `id, project, type, subject, text, data, created_at, delivery, deliveries, next_attempt_at`

// scanNotice reads one row of noticeColumns. An empty deliveries object is nil, as Notify stores a notice with none.
func scanNotice(row pgx.Row) (core.Notice, error) {
	var n core.Notice
	var data, deliveries []byte
	var next *time.Time
	if err := row.Scan(&n.ID, &n.Project, &n.Type, &n.Subject, &n.Text, &data, &n.CreatedAt, &n.Delivery,
		&deliveries, &next); err != nil {
		return core.Notice{}, err
	}
	n.Data = json.RawMessage(data)
	if err := json.Unmarshal(deliveries, &n.Deliveries); err != nil {
		return core.Notice{}, err
	}
	if len(n.Deliveries) == 0 {
		n.Deliveries = nil
	}
	n.CreatedAt = n.CreatedAt.UTC()
	if next != nil {
		n.NextAttemptAt = next.UTC()
	}
	return n, nil
}

// ListNotices answers the project's notices, newest first: of type q.Type, made at or after q.Since and with an
// id below q.BeforeID, each when set. Limit 0 means 50, at most 500.
func (s *PG) ListNotices(ctx context.Context, q core.NoticeQuery) ([]core.Notice, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	var since *time.Time
	if !q.Since.IsZero() {
		since = &q.Since
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+noticeColumns+` FROM notices
		WHERE project = $1 AND ($2::text = '' OR type = $2) AND ($3::timestamptz IS NULL OR created_at >= $3)
			AND ($4::bigint = 0 OR id < $4)
		ORDER BY id DESC LIMIT $5`, q.Project, q.Type, since, q.BeforeID, limit)
	notices, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Notice, error) { return scanNotice(row) })
	if err != nil {
		return nil, err
	}
	if notices == nil {
		notices = []core.Notice{}
	}
	return notices, nil
}

// GetNotice answers one notice of the project; a notice of another project is not found.
func (s *PG) GetNotice(ctx context.Context, project string, id int64) (core.Notice, error) {
	n, err := scanNotice(s.pool.QueryRow(ctx, `SELECT `+noticeColumns+` FROM notices WHERE project = $1 AND id = $2`, project, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return core.Notice{}, core.Errorf(core.ErrNotFound, "notice %d does not exist", id)
	}
	return n, err
}
