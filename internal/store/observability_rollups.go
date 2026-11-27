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
// many it recomputed. Each hour it picks counts toward limit. An hour a ledger insert or another refresh holds stays
// dirty for a later call, and so does an hour whose refresh fails: the call goes on with the next hour and returns
// the first error, so one hour that always fails never stops the others. It stops early when no dirty hour is left
// that it has not tried and another refresh is not already recomputing, and then analyzes calls_hourly_dirty when
// its statistics are stale (analyzeDirty).
func (s *PG) RefreshRollups(ctx context.Context, limit int) (hours int, err error) {
	var skipProjects []string
	var skipHours []time.Time
	for range limit {
		project, hour, res, herr := s.refreshHour(ctx, skipProjects, skipHours)
		if err == nil {
			err = herr
		}
		switch res {
		case hourNone:
			if err == nil {
				err = s.analyzeDirty(ctx)
			}
			return hours, err
		case hourDone:
			hours++
		default:
			skipProjects, skipHours = append(skipProjects, project), append(skipHours, hour)
		}
	}
	return hours, err
}

// analyzeDirty runs ANALYZE on calls_hourly_dirty when its statistics count more than analytics.RefreshBatch hours,
// or were never taken, once no dirty hour is left to refresh. After a rebuild's hours are drained, the planner would
// otherwise go on costing the rollup read by the hours just emptied until autovacuum next analyzes the table.
func (s *PG) analyzeDirty(ctx context.Context) error {
	var stale bool
	if err := s.pool.QueryRow(ctx, `SELECT reltuples < 0 OR reltuples > $1::int FROM pg_class
		WHERE oid = 'calls_hourly_dirty'::regclass`, analytics.RefreshBatch).Scan(&stale); err != nil || !stale {
		return err
	}
	_, err := s.pool.Exec(ctx, `ANALYZE calls_hourly_dirty`)
	return err
}

// hourResult is what refreshHour did.
type hourResult int

const (
	hourNone   hourResult = iota // no dirty hour was left to try, or the pick failed
	hourDone                     // recomputed
	hourBusy                     // held by a ledger insert or another refresh: left dirty
	hourFailed                   // failed: left dirty, with the error
)

// rollupTryLock is the SQL that tries the exclusive lock of the hour of project $1 whose start is the SQL hour,
// without waiting: true when it took it (0902_rollup_locks.sql).
func rollupTryLock(hour string) string {
	return "pg_try_advisory_xact_lock(hashtext('bobr.rollup'), calls_hour_lock_key($1, " + hour + "))"
}

// refreshHour recomputes the oldest dirty hour that skip does not name and no other refresh holds, in one
// transaction, with a statement timeout of refreshTimeout.
//
// It locks the hour's dirty row (FOR UPDATE SKIP LOCKED, which never makes a ledger insert wait: the trigger's ON
// CONFLICT DO NOTHING passes a row that is only locked), then takes the hour's lock without waiting. A ledger insert
// holds that lock, shared, from its trigger until it commits, so an hour still being written is left dirty, never
// recomputed without rows the refresh cannot see yet. From here no row of the hour commits before this transaction
// does: an insert waits for the lock, then marks the hour again.
//
// It marks dirty each earlier hour holding an attempt of a call that has a later attempt in this hour, so that
// attempt stops counting as its call's last; only earlier hours, so two hours never mark each other forever. It
// takes those hours' locks too, without waiting, and leaves this hour dirty when one is held: an insert into one of
// them may be waiting for this hour's lock, so waiting for its mark could deadlock. Holding them, its marks wait on
// nothing that waits on it. Then it deletes the hour's dirty row and replaces the hour's rollup rows with the
// groups of RefreshSQL, written with one batch of inserts.
//
// A call whose unpriced attempt lands in an earlier hour after a later attempt's hour was recomputed counts in
// unpriced_calls of both hours until a rebuild recomputes the later one: a refresh marks earlier hours, never later
// ones. Only an import out of order makes that happen.
func (s *PG) refreshHour(ctx context.Context, skipProjects []string, skipHours []time.Time) (string, time.Time, hourResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", time.Time{}, hourNone, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var project string
	var hour time.Time
	err = tx.QueryRow(ctx, `SELECT project, hour FROM calls_hourly_dirty
		WHERE (project, hour) NOT IN (SELECT * FROM unnest($1::text[], $2::timestamptz[]))
		ORDER BY hour, project LIMIT 1 FOR UPDATE SKIP LOCKED`, skipProjects, skipHours).Scan(&project, &hour)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, hourNone, nil
	}
	if err != nil {
		return "", time.Time{}, hourNone, err
	}
	res, err := refreshLocked(ctx, tx, project, hour)
	if err != nil {
		return project, hour, hourFailed, err
	}
	return project, hour, res, nil
}

// refreshLocked is the rest of refreshHour, once it holds the dirty row of the project's hour: hourDone when it
// committed the hour's rollup, hourBusy when a lock it needs is held.
func refreshLocked(ctx context.Context, tx pgx.Tx, project string, hour time.Time) (hourResult, error) {
	ms := strconv.FormatInt(refreshTimeout.Milliseconds(), 10)
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+ms+"ms'"); err != nil {
		return hourFailed, err
	}
	var locked bool
	if err := tx.QueryRow(ctx, "SELECT "+rollupTryLock("$2"), project, hour).Scan(&locked); err != nil {
		return hourFailed, err
	}
	if !locked {
		return hourBusy, nil
	}
	var earlier []time.Time
	if err := tx.QueryRow(ctx, `SELECT coalesce(array_agg(e.hour ORDER BY e.hour), '{}'), coalesce(bool_and(`+
		rollupTryLock("e.hour")+`), true)
		FROM (SELECT DISTINCT date_trunc('hour', c1.started_at, 'UTC') AS hour FROM calls c2
		  JOIN calls c1 ON c1.call_id = c2.call_id AND c1.project = c2.project
		  WHERE c2.project = $1 AND c2.started_at >= $2 AND c2.started_at < $2 + interval '1 hour' AND c2.attempt > 1
		    AND c1.started_at < $2) AS e`, project, hour).Scan(&earlier, &locked); err != nil {
		return hourFailed, err
	}
	if !locked {
		return hourBusy, nil
	}
	if len(earlier) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO calls_hourly_dirty (project, hour)
			SELECT $1, h FROM unnest($2::timestamptz[]) AS h ORDER BY h
			ON CONFLICT DO NOTHING`, project, earlier); err != nil {
			return hourFailed, err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM calls_hourly_dirty WHERE project = $1 AND hour = $2`, project, hour); err != nil {
		return hourFailed, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM calls_hourly WHERE project = $1 AND hour = $2`, project, hour); err != nil {
		return hourFailed, err
	}
	groups, err := rollupGroups(ctx, tx, project, hour)
	if err != nil {
		return hourFailed, err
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
			return hourFailed, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return hourFailed, err
	}
	return hourDone, nil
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
