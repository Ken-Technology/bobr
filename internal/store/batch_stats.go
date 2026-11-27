// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The batch target stats: what each target measured, read from the project's vendor batches and its ledger rows
// inside a window. Each query pins the project and reads on an index that holds only what it counts:
// batch_chunks_samples (project, vendor, vendor_model, lane, ended_at DESC WHERE state IN ('ended', 'failed'))
// for chunks, calls_project_lane_time (project, lane, started_at DESC WHERE lane IN ('batch', 'flex')) for the
// batch and flex rows, calls_project_time (project, started_at DESC, id) for the last 7 days' sync rows, and
// calls_project_operation_time (project, operation, started_at DESC) for an operation's output tokens.

// chunkStatsSQL is the samples of each (vendor, vendor model): its submitted vendor batches that ended or failed
// since $2. A failed one counts as a sample only; the turnaround and the cancel time are the ended ones'.
const chunkStatsSQL = `
	WITH d AS (
		SELECT vendor, vendor_model,
			state = 'ended' AND cancel_requested_at IS NULL AS turnaround,
			state = 'ended' AND cancel_requested_at IS NOT NULL AS cancel,
			extract(epoch FROM ended_at - coalesce(cancel_requested_at, submitted_at))::float8 AS s
		FROM batch_chunks
		WHERE project = $1 AND lane = 'batch' AND state IN ('ended', 'failed') AND ended_at >= $2 AND submitted_at IS NOT NULL)
	SELECT vendor, vendor_model, count(*),
		count(*) FILTER (WHERE turnaround),
		coalesce(percentile_cont($3::float8) WITHIN GROUP (ORDER BY s) FILTER (WHERE turnaround), 0),
		coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY s) FILTER (WHERE turnaround), 0),
		coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY s) FILTER (WHERE turnaround), 0),
		count(*) FILTER (WHERE cancel),
		coalesce(percentile_cont($3::float8) WITHIN GROUP (ORDER BY s) FILTER (WHERE cancel), 0)
	FROM d GROUP BY vendor, vendor_model ORDER BY vendor, vendor_model`

// batchRowStatsSQL is the attempts and failures of each (vendor, vendor model) on the batch lane since $2. A
// cancel or a refused admission is not the vendor failing the row: kinds canceled and budget count in neither.
const batchRowStatsSQL = `
	SELECT vendor, vendor_model, count(*), count(*) FILTER (WHERE status = 'error')
	FROM calls
	WHERE project = $1 AND lane = 'batch' AND started_at >= $2 AND error_kind NOT IN ('canceled', 'budget')
	GROUP BY vendor, vendor_model ORDER BY vendor, vendor_model`

// laneStatsSQL is the sync and flex numbers: latency from ok rows since $2, busy counts from flex rows since $3.
// Sync rows are read only since $2, the flex rows since the earlier of the two.
const laneStatsSQL = `
	SELECT vendor, vendor_model, lane,
		count(*) FILTER (WHERE status = 'ok' AND started_at >= $2),
		coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY latency_ms::float8) FILTER (WHERE status = 'ok' AND started_at >= $2), 0),
		coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms::float8) FILTER (WHERE status = 'ok' AND started_at >= $2), 0),
		count(*) FILTER (WHERE lane = 'flex' AND started_at >= $3),
		count(*) FILTER (WHERE lane = 'flex' AND started_at >= $3 AND error_kind IN ('rate_limit', 'unavailable'))
	FROM calls
	WHERE project = $1 AND (lane = 'sync' AND started_at >= $2 OR lane = 'flex' AND started_at >= least($2::timestamptz, $3::timestamptz))
	GROUP BY vendor, vendor_model, lane ORDER BY vendor, vendor_model, lane`

// BatchChunkStats reads the project's submitted vendor batches that ended or failed since since, and its
// batch-lane ledger rows started since since, and merges them by (vendor, vendor model). An abandoned chunk is
// not a sample.
func (s *PG) BatchChunkStats(ctx context.Context, project string, since time.Time, confidence float64) ([]core.BatchChunkStat, error) {
	rows, err := s.pool.Query(ctx, chunkStatsSQL, project, since, confidence)
	if err != nil {
		return nil, err
	}
	type vm struct{ vendor, model string }
	var out []core.BatchChunkStat
	at := map[vm]int{}
	for rows.Next() {
		var c core.BatchChunkStat
		if err := rows.Scan(&c.Vendor, &c.VendorModel, &c.Samples, &c.TurnaroundSamples, &c.TurnaroundS, &c.TurnaroundP50S,
			&c.TurnaroundP95S, &c.CancelSamples, &c.CancelS); err != nil {
			rows.Close()
			return nil, err
		}
		at[vm{c.Vendor, c.VendorModel}] = len(out)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, batchRowStatsSQL, project, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var vendor, model string
		var attempts, failed int64
		if err := rows.Scan(&vendor, &model, &attempts, &failed); err != nil {
			return nil, err
		}
		i, ok := at[vm{vendor, model}]
		if !ok {
			i = len(out)
			at[vm{vendor, model}] = i
			out = append(out, core.BatchChunkStat{Vendor: vendor, VendorModel: model})
		}
		out[i].Attempts, out[i].Failed = attempts, failed
	}
	return out, rows.Err()
}

// LaneStats reads the project's sync ledger rows since latencySince and its flex ones since the earlier of the
// two windows, in one pass.
func (s *PG) LaneStats(ctx context.Context, project string, latencySince, busySince time.Time) ([]core.LaneStat, error) {
	rows, err := s.pool.Query(ctx, laneStatsSQL, project, latencySince, busySince)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.LaneStat
	for rows.Next() {
		var l core.LaneStat
		if err := rows.Scan(&l.Vendor, &l.VendorModel, &l.Lane, &l.Samples, &l.LatencyP50MS, &l.LatencyP95MS,
			&l.FlexAttempts, &l.FlexBusy); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// OutputTokensMedian is the rounded median output_tokens of the operation's ok rows since since; 0 when none.
func (s *PG) OutputTokensMedian(ctx context.Context, project, operation string, since time.Time) (int, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(round(percentile_cont(0.5) WITHIN GROUP (ORDER BY output_tokens::float8)), 0)::bigint
		FROM calls WHERE project = $1 AND operation = $2 AND started_at >= $3 AND status = 'ok'`,
		project, operation, since).Scan(&n)
	return int(n), err
}
