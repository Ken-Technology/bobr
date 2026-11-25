// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The hourly rollups, calls_hourly. A statement trigger on calls marks the hour of every inserted row in
// calls_hourly_dirty; RefreshRollups recomputes the dirty hours from the ledger, and MarkRollupsDirty marks a range
// for recomputing (bobr analytics rebuild).

// refreshTimeout is the statement timeout of each hour's refresh. A test shortens it.
var refreshTimeout = analytics.RefreshTimeout

// MarkRollupsDirty marks every hour of the project from since's hour up to, not including, until for recomputing.
// until not after since, or a range of more than analytics.MaxRebuildDays days, is a core.ErrInvalid error.
func (s *PG) MarkRollupsDirty(ctx context.Context, project string, since, until time.Time) error {
	if !since.Before(until) {
		return core.Errorf(core.ErrInvalid, "since must be before until")
	}
	if until.Sub(since) > analytics.MaxRebuildDays*24*time.Hour {
		return core.Errorf(core.ErrInvalid, "a rebuild covers at most 400 days")
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO calls_hourly_dirty (project, hour)
		SELECT $1, h FROM generate_series(date_trunc('hour', $2::timestamptz, 'UTC'), $3::timestamptz, interval '1 hour') AS h
		WHERE h < $3::timestamptz
		ORDER BY h
		ON CONFLICT DO NOTHING`, project, since, until)
	return err
}

// RefreshRollups recomputes up to limit dirty hours, the oldest first, each in its own transaction, and returns how
// many it did. It stops early when no dirty hour is left that another refresh is not already recomputing.
func (s *PG) RefreshRollups(ctx context.Context, limit int) (hours int, err error) {
	for hours < limit {
		done, err := s.refreshHour(ctx)
		if err != nil || !done {
			return hours, err
		}
		hours++
	}
	return hours, nil
}

// refreshHour recomputes the oldest dirty hour no other refresh holds, in one transaction, with a statement
// timeout of refreshTimeout. False when there is none.
//
// The order keeps every wait one way. It locks the hour's dirty row (FOR UPDATE SKIP LOCKED, which never makes a
// ledger insert wait: the trigger's ON CONFLICT DO NOTHING passes a row that is only locked). It marks dirty each
// earlier hour holding an attempt of a call that has a later attempt in this hour, so that attempt stops counting as
// its call's last; only earlier hours, so two hours never mark each other forever. Then it deletes the hour's dirty
// row: a ledger insert into this hour from here on waits for the commit, then marks the hour again, so its rows are
// recomputed by a later refresh and never lost. It waits on nothing after that. Then it replaces the hour's rollup
// rows with the groups of RefreshSQL, written with one batch of inserts.
func (s *PG) refreshHour(ctx context.Context) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var project string
	var hour time.Time
	err = tx.QueryRow(ctx, `SELECT project, hour FROM calls_hourly_dirty ORDER BY hour, project LIMIT 1 FOR UPDATE SKIP LOCKED`).
		Scan(&project, &hour)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	ms := strconv.FormatInt(refreshTimeout.Milliseconds(), 10)
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+ms+"ms'"); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO calls_hourly_dirty (project, hour)
		SELECT DISTINCT c1.project, date_trunc('hour', c1.started_at, 'UTC') FROM calls c2
		JOIN calls c1 ON c1.call_id = c2.call_id AND c1.project = c2.project
		WHERE c2.project = $1 AND c2.started_at >= $2 AND c2.started_at < $2 + interval '1 hour' AND c2.attempt > 1
		  AND c1.started_at < $2
		ORDER BY 1, 2
		ON CONFLICT DO NOTHING`, project, hour); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM calls_hourly_dirty WHERE project = $1 AND hour = $2`, project, hour); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM calls_hourly WHERE project = $1 AND hour = $2`, project, hour); err != nil {
		return false, err
	}
	groups, err := rollupGroups(ctx, tx, project, hour)
	if err != nil {
		return false, err
	}
	if len(groups) > 0 {
		cols := analytics.RollupColumns
		marks := make([]string, len(cols))
		for i := range marks {
			marks[i] = "$" + strconv.Itoa(i+1)
		}
		insert := "INSERT INTO calls_hourly (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(marks, ", ") + ")"
		b := &pgx.Batch{}
		for _, g := range groups {
			b.Queue(insert, g...)
		}
		if err := tx.SendBatch(ctx, b).Close(); err != nil {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
}

// rollupGroups reads the groups of one hour with analytics.RefreshSQL, each as the values of the columns of
// analytics.RollupColumns: the bucket lists become 64 counts, and money stays an exact numeric.
func rollupGroups(ctx context.Context, tx pgx.Tx, project string, hour time.Time) ([][]any, error) {
	rows, err := tx.Query(ctx, analytics.RefreshSQL(), project, hour)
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
		n := len(v)
		if n < 2 {
			return nil, errors.New("store: a rollup group has too few columns")
		}
		group := append([]any{project, hour}, v[:n-2]...)
		for _, list := range v[n-2:] {
			buckets, err := bucketList(list)
			if err != nil {
				return nil, err
			}
			group = append(group, analytics.HistogramCounts(buckets))
		}
		out = append(out, group)
	}
	return out, rows.Err()
}

// bucketList is a scanned list of bucket numbers: an int4 array, or null for no rows.
func bucketList(v any) ([]int32, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case []any:
		out := make([]int32, 0, len(x))
		for _, b := range x {
			n, ok := b.(int32)
			if !ok {
				return nil, errors.New("store: a rollup bucket is not an int4")
			}
			out = append(out, n)
		}
		return out, nil
	}
	return nil, errors.New("store: a rollup bucket list is not an array")
}
