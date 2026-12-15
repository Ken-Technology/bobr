// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Leases for hard budgets: each process draws the holds of its tries from a lease per hard bucket,
// granted in one short transaction against the bucket's counter and the other processes' leases.

// maxBuckets is the most buckets a budget counts in one window: core.MaxBudgetBuckets. A test lowers it.
var maxBuckets = core.MaxBudgetBuckets

// leaseTTL is how long a lease row stays live without a renewal.
const leaseTTL = "30 seconds"

// Lease sets this process's unused lease on one hard bucket to min(want, limit - spent - the other
// processes' live leases - this process's tries not yet counted), at least 0, in one transaction that
// holds the bucket's budget_spend row lock. The stored row's amount is that unused lease plus
// req.Pending. A bucket the budget has not counted yet answers ErrConflict when the budget already
// has maxBuckets buckets in the window, and writes nothing. A limit, want or pending that is NaN or
// infinite answers ErrInvalid and writes nothing. The caller sets the deadline.
func (s *PG) Lease(ctx context.Context, req core.LeaseRequest) (core.LeaseGrant, error) {
	for _, v := range []float64{req.Limit, req.Want, req.Pending} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return core.LeaseGrant{}, core.Errorf(core.ErrInvalid, "lease of budget %s: limit, want and pending must be finite", req.Budget)
		}
	}
	var g core.LeaseGrant
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		// A recount takes this key alone, so a grant never reads a bucket mid-recount.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtext('bobr.budgets'), hashtext($1))`, req.Project); err != nil {
			return err
		}
		key := []any{req.Project, req.Budget, req.DefHash, req.WindowStart, req.Bucket}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM budget_spend
			WHERE project = $1 AND budget = $2 AND def_hash = $3 AND window_start = $4 AND bucket = $5)`, key...).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM budget_spend
				WHERE project = $1 AND budget = $2 AND def_hash = $3 AND window_start = $4 LIMIT $5) t`,
				req.Project, req.Budget, req.DefHash, req.WindowStart, maxBuckets).Scan(&n); err != nil {
				return err
			}
			if n >= maxBuckets {
				return core.Errorf(core.ErrConflict, "budget %s has %d buckets in this window", req.Budget, n)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket)
				VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, key...); err != nil {
				return err
			}
		}
		if err := tx.QueryRow(ctx, `SELECT spent::float8 FROM budget_spend
			WHERE project = $1 AND budget = $2 AND def_hash = $3 AND window_start = $4 AND bucket = $5 FOR UPDATE`, key...).Scan(&g.Spent); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(amount), 0)::float8 FROM budget_leases
			WHERE project = $1 AND budget = $2 AND def_hash = $3 AND window_start = $4 AND bucket = $5
			AND node <> $6 AND expires_at > now()`, append(key, req.Node)...).Scan(&g.Others); err != nil {
			return err
		}
		g.Amount = max(0, min(req.Want, req.Limit-g.Spent-g.Others-req.Pending))
		return tx.QueryRow(ctx, `
			INSERT INTO budget_leases (project, budget, def_hash, window_start, bucket, node, amount, unused, in_flight, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now() + interval '`+leaseTTL+`')
			ON CONFLICT (project, budget, def_hash, window_start, bucket, node)
			DO UPDATE SET amount = EXCLUDED.amount, unused = EXCLUDED.unused, in_flight = EXCLUDED.in_flight, expires_at = EXCLUDED.expires_at
			RETURNING expires_at`, append(key, req.Node, g.Amount+req.Pending, g.Amount, req.InFlight)...).Scan(&g.ExpiresAt)
	})
	if err != nil {
		return core.LeaseGrant{}, err
	}
	g.ExpiresAt = g.ExpiresAt.UTC()
	return g, nil
}

// capWarned holds, per budget (project, budget and def hash, as a spendKey with zero window and bucket
// ""), the last window countRows found full, so each budget window is logged once per process and the
// map holds one entry per budget.
var capWarned sync.Map

// capBuckets is the bucket cap of countRows: keys, sorted, less the buckets a budget has not counted yet
// in their window once it has maxBuckets buckets there. Walking each budget window's keys in order, a new
// bucket is kept while the count stays below maxBuckets; the rest are not counted. A budget with no
// split_by has one bucket, "", and is never read.
func capBuckets(ctx context.Context, tx pgx.Tx, keys []spendKey) ([]spendKey, error) {
	kept := make([]spendKey, 0, len(keys))
	for i := 0; i < len(keys); {
		k := keys[i]
		j := i + 1
		for j < len(keys) && keys[j].project == k.project && keys[j].budget == k.budget && keys[j].hash == k.hash && keys[j].window.Equal(k.window) {
			j++
		}
		group := keys[i:j]
		i = j
		if len(group) == 1 && group[0].bucket == "" {
			kept = append(kept, group...)
			continue
		}
		buckets := make([]string, len(group))
		for n, g := range group {
			buckets[n] = g.bucket
		}
		var have []string
		var n int
		// The count runs only when a bucket of the batch is new.
		if err := tx.QueryRow(ctx, `
			WITH have AS (
				SELECT bucket FROM budget_spend
				WHERE project = $1 AND budget = $2 AND def_hash = $3 AND window_start = $4 AND bucket = ANY($5::text[]))
			SELECT COALESCE(array_agg(bucket), '{}'::text[]),
				CASE WHEN count(*) < cardinality($5::text[]) THEN (SELECT count(*) FROM (SELECT 1 FROM budget_spend
					WHERE project = $1 AND budget = $2 AND def_hash = $3 AND window_start = $4 LIMIT $6) t) ELSE 0 END
			FROM have`, k.project, k.budget, k.hash, k.window, buckets, maxBuckets).Scan(&have, &n); err != nil {
			return nil, err
		}
		exists := make(map[string]bool, len(have))
		for _, b := range have {
			exists[b] = true
		}
		for _, g := range group {
			switch {
			case exists[g.bucket]:
				kept = append(kept, g)
			case n < maxBuckets:
				kept = append(kept, g)
				n++
			default:
				if last, logged := capWarned.Swap(spendKey{g.project, g.budget, g.hash, time.Time{}, ""}, g.window); !logged || !last.(time.Time).Equal(g.window) {
					slog.Warn(fmt.Sprintf("budget %s reached %d buckets in this window; new buckets are not counted", g.budget, n),
						"project", g.project, "window_start", g.window)
				}
			}
		}
	}
	return kept, nil
}

// DropLeases deletes every lease the node holds.
func (s *PG) DropLeases(ctx context.Context, node string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM budget_leases WHERE node = $1`, node)
	return err
}

// boundsTries is how many counted tries the overshoot estimate reads at most; boundsScan is how many
// ledger rows it scans to find them.
const (
	boundsTries = 200
	boundsScan  = 2000
)

// BudgetBounds says how far a hard budget can miss its limit in its current window: the tries in flight
// across its live leases, the largest sum of unused live leases on one bucket, and in_flight x (p99 -
// p95) of the cost of the last 200 counted tries in its scope. It reads up to 2,000 ledger rows; it is
// not on the call path.
func (s *PG) BudgetBounds(ctx context.Context, project, name string, spec core.BudgetSpec, now time.Time) (core.BudgetBounds, error) {
	spec = spec.Defaults()
	start, _ := spec.WindowAt(now)
	hash := spec.CountHash()
	var b core.BudgetBounds
	rows, _ := s.pool.Query(ctx, `
		SELECT bucket, COALESCE(SUM(in_flight), 0)::int8, COALESCE(SUM(unused), 0)::float8 FROM budget_leases
		WHERE project = $1 AND budget = $2 AND def_hash = $3 AND window_start = $4 AND expires_at > now()
		GROUP BY bucket`, project, name, hash, start)
	for rows.Next() {
		var bucket string
		var inFlight int64
		var unused float64
		if err := rows.Scan(&bucket, &inFlight, &unused); err != nil {
			rows.Close()
			return core.BudgetBounds{}, err
		}
		b.InFlight += int(inFlight)
		b.EarlyRefusalMax = max(b.EarlyRefusalMax, unused)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return core.BudgetBounds{}, err
	}

	q := `SELECT vendor, model, grp, operation, tenant, payer, caller, trusted, status, error_kind, cost_usd::float8,
		input_tokens, cache_read_tokens, cache_write_tokens, cache_write_long_tokens, reasoning_tokens, output_tokens, started_at
		FROM calls WHERE project = $1 AND trusted AND started_at >= $2`
	args := []any{project, start}
	for _, f := range []struct {
		column string
		values []string
	}{{"vendor", spec.Match.Vendor}, {"model", spec.Match.Model}, {"grp", spec.Match.Group},
		{"operation", spec.Match.Operation}, {"tenant", spec.Match.Tenant}, {"caller", spec.Match.Caller}} {
		if len(f.values) > 0 {
			args = append(args, f.values)
			q += fmt.Sprintf(" AND %s = ANY($%d)", f.column, len(args))
		}
	}
	args = append(args, boundsScan)
	q += fmt.Sprintf(" ORDER BY started_at DESC LIMIT $%d", len(args))
	rows, _ = s.pool.Query(ctx, q, args...)
	defer rows.Close()
	var costs []float64
	for rows.Next() {
		var r core.CallRow
		var errorKind string
		u := &r.Usage
		if err := rows.Scan(&r.Vendor, &r.Model, &r.Group, &r.Operation, &r.Tenant, &r.Payer, &r.Caller, &r.Trusted, &r.Status, &errorKind, &r.CostUSD,
			&u.InputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &u.CacheWriteLongTokens, &u.ReasoningTokens, &u.OutputTokens, &r.StartedAt); err != nil {
			return core.BudgetBounds{}, err
		}
		r.ErrorKind = core.ErrorKind(errorKind)
		if !spec.MatchesRow(r) {
			continue
		}
		if a := spec.RowAmount(r); a > 0 {
			if costs = append(costs, a); len(costs) == boundsTries {
				break
			}
		}
	}
	if err := rows.Err(); err != nil {
		return core.BudgetBounds{}, err
	}
	if len(costs) >= 2 {
		slices.Sort(costs)
		b.OvershootEstimate = float64(b.InFlight) * max(0, nearestRank(costs, 99)-nearestRank(costs, 95))
	}
	return b, nil
}

// nearestRank is the pct-th percentile of sorted by nearest rank: its ceil(pct/100 x n)-th value.
func nearestRank(sorted []float64, pct int) float64 {
	rank := (pct*len(sorted) + 99) / 100
	return sorted[min(max(rank, 1), len(sorted))-1]
}
