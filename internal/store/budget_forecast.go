// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Forecasts: when each bucket of a budget runs out at its recent rate. The forecast is a straight line on
// purpose: it is easy to explain, and a daily pattern evens out over 7 days.

// forecastHorizon caps how far ahead a run-out time goes, so a tiny rate never overflows a time.Duration.
const forecastHorizon = 100 * 365 * 24 * time.Hour

// forecastBudget is one budget being forecast.
type forecastBudget struct {
	name, hash string
	spec       core.BudgetSpec    // with defaults
	start, end time.Time          // the current window; end is zero for total
	since      time.Time          // the start of the period the rate is measured over
	period     map[string]float64 // each bucket's spend in the period, in the budget's metric
}

// forecastPeriods is how many periods one statement sums: each adds three columns, and Postgres takes 1,664.
const forecastPeriods = 100

// forecastGroup is one group of the ledger rows that share every field a budget matches on, with its sums
// over each period read.
type forecastGroup struct {
	row  core.CallRow
	sums []forecastSums // by period, in the order of their starts
}

// forecastSums are a group's sums over one period.
type forecastSums struct {
	usd    float64
	tokens float64
	calls  int64
}

// BudgetForecast says when each bucket of each budget given runs out at its recent rate, by budget name.
//
// The period runs from since to now: since is the later of now - 7 days and the window's start, and
// now - 24 hours when that leaves less than a day. The rate is the bucket's spend in the period, matched
// by the same rules counting uses, over the period's length in days. Remaining is the bucket's limit
// minus its counted spend in the current window, at least 0, and the bucket runs out remaining / rate
// days from now: in the window when that is before the window ends, or for total within 7 days. A
// bucket with nothing remaining runs out now and is not in the window: the exhausted alert covers it.
//
// Only buckets with spend in the period are forecast. Each budget's list is sorted by run-out time, then
// bucket, and a budget with no forecast has no key. A total budget that has not started is skipped.
func (s *PG) BudgetForecast(ctx context.Context, project string, budgets map[string]core.BudgetSpec, now time.Time) (map[string][]core.BudgetForecast, error) {
	now = now.UTC()
	out := map[string][]core.BudgetForecast{}
	var sinces []time.Time
	all := make([]*forecastBudget, 0, len(budgets))
	for name, spec := range budgets {
		spec = spec.Defaults()
		start, end := spec.WindowAt(now)
		if spec.Window == core.BudgetTotal && start.After(now) {
			continue
		}
		since := now.Add(-7 * 24 * time.Hour)
		if start.After(since) {
			since = start
		}
		if now.Sub(since) < 24*time.Hour {
			since = now.Add(-24 * time.Hour)
		}
		sinces = append(sinces, since)
		all = append(all, &forecastBudget{name: name, hash: spec.CountHash(), spec: spec, start: start, end: end, since: since, period: map[string]float64{}})
	}
	if len(all) == 0 {
		return out, nil
	}

	// The periods' spend: one query for every distinct since, up to forecastPeriods of them, matched in Go so
	// counting and forecasting share one matching rule.
	slices.SortFunc(sinces, time.Time.Compare)
	sinces = slices.CompactFunc(sinces, time.Time.Equal)
	for part := range slices.Chunk(sinces, forecastPeriods) {
		groups, err := s.forecastGroups(ctx, project, part, now)
		if err != nil {
			return nil, err
		}
		for _, b := range all {
			i, ok := slices.BinarySearchFunc(part, b.since, time.Time.Compare)
			if !ok {
				continue
			}
			for _, g := range groups {
				sums := g.sums[i]
				if sums.calls == 0 || !b.spec.MatchesRow(g.row) {
					continue
				}
				bucket, ok := b.spec.BucketOfRow(g.row)
				if !ok {
					continue
				}
				switch b.spec.Metric {
				case core.BudgetTokens:
					b.period[bucket] += sums.tokens
				case core.BudgetCalls:
					b.period[bucket] += float64(sums.calls) * b.spec.RowAmount(g.row)
				default:
					b.period[bucket] += sums.usd
				}
			}
		}
	}

	counted, err := s.forecastSpent(ctx, project, all)
	if err != nil {
		return nil, err
	}

	for _, b := range all {
		days := now.Sub(b.since).Hours() / 24
		var list []core.BudgetForecast
		for bucket, sum := range b.period {
			if !(sum > 0) {
				continue
			}
			rate := sum / days
			spent := counted[b.name][bucket]
			remaining := max(0, b.spec.LimitFor(bucket)-spent)
			f := core.BudgetForecast{Bucket: bucket, Spent: spent, Remaining: remaining, RatePerDay: rate, Since: b.since}
			at := now
			if remaining > 0 {
				d := remaining / rate * 24 * float64(time.Hour)
				if !(d < float64(forecastHorizon)) {
					d = float64(forecastHorizon)
				}
				at = now.Add(time.Duration(d))
				if b.end.IsZero() {
					f.RunsOutInWindow = at.Before(now.Add(7 * 24 * time.Hour))
				} else {
					f.RunsOutInWindow = at.Before(b.end)
				}
			}
			f.RunsOutAt = &at
			list = append(list, f)
		}
		if len(list) == 0 {
			continue
		}
		slices.SortFunc(list, func(x, y core.BudgetForecast) int {
			return cmp.Or(x.RunsOutAt.Compare(*y.RunsOutAt), strings.Compare(x.Bucket, y.Bucket))
		})
		out[b.name] = list
	}
	return out, nil
}

// forecastGroups reads the project's trusted ledger rows from the first of sinces, which are sorted, to now,
// once, grouped by every field a budget matches on, buckets by or counts by. Each group has its sums from each
// since to now. The period is a filter on each sum and not one more key to group by: Postgres would expect
// a group per row from such a key, and sort the rows instead of hashing them.
func (s *PG) forecastGroups(ctx context.Context, project string, sinces []time.Time, now time.Time) ([]forecastGroup, error) {
	args := []any{project, now}
	var sums strings.Builder
	for _, since := range sinces {
		args = append(args, since)
		fmt.Fprintf(&sums, `,
			COALESCE(SUM(cost_usd) FILTER (WHERE started_at >= $%[1]d), 0)::float8,
			COALESCE(SUM(input_tokens + cache_read_tokens + cache_write_tokens + cache_write_long_tokens + reasoning_tokens + output_tokens)
				FILTER (WHERE started_at >= $%[1]d), 0)::float8,
			COUNT(*) FILTER (WHERE started_at >= $%[1]d)`, len(args))
	}
	rows, _ := s.pool.Query(ctx, `
		SELECT vendor, model, grp, operation, tenant, payer, caller, status, error_kind`+sums.String()+`
		FROM calls
		WHERE project = $1 AND trusted AND started_at >= $3 AND started_at < $2
		GROUP BY 1, 2, 3, 4, 5, 6, 7, 8, 9`, args...)
	defer rows.Close()
	var out []forecastGroup
	for rows.Next() {
		// A group spans days: its row starts now, so a live exempt entry keeps its models out of the rate and
		// an expired one puts them back.
		g := forecastGroup{row: core.CallRow{Trusted: true, StartedAt: now}, sums: make([]forecastSums, len(sinces))}
		r := &g.row
		var errorKind string
		dest := []any{&r.Vendor, &r.Model, &r.Group, &r.Operation, &r.Tenant, &r.Payer, &r.Caller, &r.Status, &errorKind}
		for i := range g.sums {
			dest = append(dest, &g.sums[i].usd, &g.sums[i].tokens, &g.sums[i].calls)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		r.ErrorKind = core.ErrorKind(errorKind)
		out = append(out, g)
	}
	return out, rows.Err()
}

// forecastSpent reads the counted spend of each budget's current window: spent by budget, then bucket.
func (s *PG) forecastSpent(ctx context.Context, project string, budgets []*forecastBudget) (map[string]map[string]float64, error) {
	bs, hs, ws := make([]string, len(budgets)), make([]string, len(budgets)), make([]time.Time, len(budgets))
	for i, b := range budgets {
		bs[i], hs[i], ws[i] = b.name, b.hash, b.start
	}
	rows, _ := s.pool.Query(ctx, `
		SELECT s.budget, s.bucket, s.spent::float8 FROM budget_spend s
		JOIN unnest($2::text[], $3::text[], $4::timestamptz[]) AS k(b, h, w)
			ON s.budget = k.b AND s.def_hash = k.h AND s.window_start = k.w
		WHERE s.project = $1`, project, bs, hs, ws)
	defer rows.Close()
	out := map[string]map[string]float64{}
	for rows.Next() {
		var budget, bucket string
		var spent float64
		if err := rows.Scan(&budget, &bucket, &spent); err != nil {
			return nil, err
		}
		if out[budget] == nil {
			out[budget] = map[string]float64{}
		}
		out[budget][bucket] = spent
	}
	return out, rows.Err()
}
