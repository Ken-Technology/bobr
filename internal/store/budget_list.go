// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Reads: each budget's state in its current window, and a page of one budget's buckets. Both read
// budget_spend in SQL and never load a budget's buckets into Go, since a budget may hold up to
// core.MaxBudgetBuckets of them.

// budgetRead is one live budget as the reads see it at one time: its spec with defaults, its def hash,
// its window, its lowest alert fraction, and the bucket names its bucket_limits give an exception for.
type budgetRead struct {
	name       string
	spec       core.BudgetSpec
	hash       string
	start, end time.Time // end zero for total
	alert      float64
	exceptions map[string]float64 // bucket name ("tenant=t-big") -> limit
}

// readBudget computes what the reads need of one budget at now.
func readBudget(name string, spec core.BudgetSpec, now time.Time) budgetRead {
	d := spec.Defaults()
	start, end := d.WindowAt(now)
	alert := d.AlertAt[0]
	for _, a := range d.AlertAt {
		alert = min(alert, a)
	}
	b := budgetRead{name: name, spec: d, hash: d.CountHash(), start: start, end: end, alert: alert}
	// LimitFor reads a bucket_limits key as the value of the one split_by dimension.
	if len(d.SplitBy) == 1 && len(d.BucketLimits) > 0 {
		b.exceptions = make(map[string]float64, len(d.BucketLimits))
		for k, l := range d.BucketLimits {
			b.exceptions[string(d.SplitBy[0])+"="+k] = l
		}
	}
	return b
}

// decodeBudget decodes a stored budget spec.
func decodeBudget(o core.Object) (core.BudgetSpec, error) {
	decoded, err := core.DecodeSpec(core.KindBudget, o.Spec)
	if err != nil {
		return core.BudgetSpec{}, err
	}
	spec, ok := decoded.(*core.BudgetSpec)
	if !ok || spec == nil {
		return core.BudgetSpec{}, fmt.Errorf("budget %s decodes to %T", o.Name, decoded)
	}
	return *spec, nil
}

// checkBucket answers core.ErrInvalid unless bucket names a bucket the budget can have: one dimension=value
// pair per split_by dimension, in core.BudgetDims order, as BucketOf names it. An unsplit budget has only its
// bucket "", which no bucket names. The message never repeats bucket, which is the caller's text.
func checkBucket(name string, spec core.BudgetSpec, bucket string) error {
	var dims []string
	for _, d := range core.BudgetDims {
		if slices.Contains(spec.SplitBy, d) {
			dims = append(dims, string(d))
		}
	}
	if len(dims) == 0 {
		return core.Errorf(core.ErrInvalid, "budget %s is not split, so it has one bucket; leave bucket out", name)
	}
	parts := strings.Split(bucket, ",")
	ok := len(parts) == len(dims)
	for i := 0; ok && i < len(parts); i++ {
		dim, value, found := strings.Cut(parts[i], "=")
		ok = found && dim == dims[i] && core.ValidBucketValue(value)
	}
	if ok {
		return nil
	}
	shape := make([]string, len(dims))
	for i, d := range dims {
		shape[i] = d + "=<value>"
	}
	return core.Errorf(core.ErrInvalid, "budget %s is split by %s, so its buckets are named %s", name,
		strings.Join(dims, " and "), strings.Join(shape, ","))
}

// bucketLevel is the state of one bucket: over when a soft budget spent above its limit, exhausted at the limit
// (or above it for a hard budget), alert at or above the lowest alert fraction, else ok. The comparisons are
// float8's, as in ListBudgets' query, so both read a bucket the same.
func bucketLevel(spent, limit, alert float64, hard bool) core.BudgetLevel {
	switch {
	case spent > limit && !hard:
		return core.BudgetLevelOver
	case spent >= limit:
		return core.BudgetLevelExhausted
	case spent >= limit*alert:
		return core.BudgetLevelAlert
	}
	return core.BudgetLevelOK
}

// levelRank orders bucket states from best to worst; a budget's state is its worst bucket's.
var levelRank = map[core.BudgetLevel]int{core.BudgetLevelOK: 0, core.BudgetLevelAlert: 1, core.BudgetLevelExhausted: 2, core.BudgetLevelOver: 3}

// ListBudgets answers every live budget of the project, sorted by name, each with its state, spend and
// bucket counts per state in the window that holds now, and no buckets. A budget whose spec does not decode
// is left out with a warning, so one bad object hides no other.
func (s *PG) ListBudgets(ctx context.Context, project string, now time.Time) ([]core.BudgetStatus, error) {
	objs, err := s.ListObjects(ctx, project, core.KindBudget)
	if err != nil {
		return nil, err
	}
	budgets := make([]budgetRead, 0, len(objs))
	for _, o := range objs {
		spec, err := decodeBudget(o)
		if err != nil {
			slog.Warn("budget: a budget does not decode; it is left out of the list", "project", project, "budget", o.Name, "err", err)
			continue
		}
		budgets = append(budgets, readBudget(o.Name, spec, now))
	}
	out := make([]core.BudgetStatus, 0, len(budgets))
	if len(budgets) == 0 {
		return out, nil
	}

	// Which definitions are counted: a budget with no row for its def hash, or one with counted_at null, is counting.
	type defKey struct{ budget, hash string }
	counted := map[defKey]bool{}
	rows, _ := s.pool.Query(ctx, `SELECT budget, def_hash, counted_at IS NOT NULL FROM budget_defs WHERE project = $1`, project)
	for rows.Next() {
		var k defKey
		var done bool
		if err := rows.Scan(&k.budget, &k.hash, &done); err != nil {
			rows.Close()
			return nil, err
		}
		counted[k] = done
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// One query counts every budget's buckets per state in its window.
	n := len(budgets)
	names, hashes, starts := make([]string, n), make([]string, n), make([]time.Time, n)
	limits, alerts, hards := make([]float64, n), make([]float64, n), make([]bool, n)
	var xBudgets, xBuckets []string
	var xLimits []float64
	for i, b := range budgets {
		names[i], hashes[i], starts[i] = b.name, b.hash, b.start
		limits[i], alerts[i], hards[i] = b.spec.Limit, b.alert, b.spec.Hard
		for bucket, l := range b.exceptions {
			xBudgets, xBuckets, xLimits = append(xBudgets, b.name), append(xBuckets, bucket), append(xLimits, l)
		}
	}
	type summary struct {
		buckets                     int
		spent, used                 float64
		over, exhausted, alert, oks int
	}
	sums := map[string]summary{}
	rows, _ = s.pool.Query(ctx, `
		WITH b(budget, def_hash, window_start, lim, alert, hard) AS (
		       SELECT * FROM unnest($2::text[], $3::text[], $4::timestamptz[], $5::float8[], $6::float8[], $7::bool[])),
		     x(budget, bucket, lim) AS (SELECT * FROM unnest($8::text[], $9::text[], $10::float8[])),
		     s AS (SELECT b.budget, b.alert, b.hard, sp.bucket, sp.spent::float8 AS spent, COALESCE(x.lim, b.lim) AS lim
		           FROM b JOIN budget_spend sp ON sp.project = $1 AND sp.budget = b.budget AND sp.def_hash = b.def_hash AND sp.window_start = b.window_start
		           LEFT JOIN x ON x.budget = b.budget AND x.bucket = sp.bucket)
		SELECT budget, count(*), COALESCE(sum(spent), 0), COALESCE(max(spent / lim), 0),
		       count(*) FILTER (WHERE spent > lim AND NOT hard),
		       count(*) FILTER (WHERE spent = lim OR (spent > lim AND hard)),
		       count(*) FILTER (WHERE spent >= lim * alert AND spent < lim),
		       count(*) FILTER (WHERE spent < lim * alert)
		FROM s GROUP BY budget`,
		project, names, hashes, starts, limits, alerts, hards, xBudgets, xBuckets, xLimits)
	for rows.Next() {
		var name string
		var m summary
		if err := rows.Scan(&name, &m.buckets, &m.spent, &m.used, &m.over, &m.exhausted, &m.alert, &m.oks); err != nil {
			rows.Close()
			return nil, err
		}
		sums[name] = m
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, b := range budgets {
		st := core.BudgetStatus{Name: b.name, Spec: b.spec, DefHash: b.hash, State: core.BudgetLevelOK, WindowStart: b.start,
			Limit: b.spec.Limit, BucketCounts: map[core.BudgetLevel]int{}}
		if !b.end.IsZero() {
			end := b.end
			st.ResetsAt = &end
		}
		m, ok := sums[b.name]
		switch {
		case ok:
			st.Spent, st.Used = m.spent, m.used
			for level, count := range map[core.BudgetLevel]int{core.BudgetLevelOver: m.over, core.BudgetLevelExhausted: m.exhausted,
				core.BudgetLevelAlert: m.alert, core.BudgetLevelOK: m.oks} {
				if count > 0 {
					st.BucketCounts[level] = count
					if levelRank[level] > levelRank[st.State] {
						st.State = level
					}
				}
			}
		case len(b.spec.SplitBy) == 0:
			// An unsplit budget always has its one bucket, at 0 until a row counts.
			st.BucketCounts[core.BudgetLevelOK] = 1
		}
		if !counted[defKey{b.name, b.hash}] {
			st.State = core.BudgetLevelCounting
		}
		out = append(out, st)
	}
	return out, nil
}

// BudgetBuckets answers a page of one budget's buckets in the window that holds f.Now: sorted by used share,
// highest first, then by name, or only the bucket f.Bucket (spend 0 when it has no row). The cursor is the
// next offset; nextCursor is "" on the last page. A budget that is deleted or does not exist answers
// core.ErrNotFound; a cursor this store did not give, a page above 1000, or a bucket the budget's split_by
// cannot name, core.ErrInvalid.
func (s *PG) BudgetBuckets(ctx context.Context, f core.BudgetBucketFilter) (buckets []core.BudgetBucket, nextCursor string, err error) {
	limit := f.Limit
	switch {
	case limit == 0:
		limit = 100
	case limit < 0 || limit > 1000:
		return nil, "", core.Errorf(core.ErrInvalid, "limit must be from 1 to 1000, got %d", f.Limit)
	}
	offset := 0
	if f.Cursor != "" {
		offset, err = strconv.Atoi(f.Cursor)
		if err != nil || offset < 0 || strconv.Itoa(offset) != f.Cursor {
			return nil, "", core.Errorf(core.ErrInvalid, "the cursor is not one this server gave; pass the next_cursor of the previous page")
		}
	}
	o, err := s.GetObject(ctx, f.Project, core.KindBudget, f.Budget)
	if err != nil {
		return nil, "", err
	}
	spec, err := decodeBudget(*o)
	if err != nil {
		return nil, "", fmt.Errorf("budget %s does not decode: %w", f.Budget, err)
	}
	b := readBudget(f.Budget, spec, f.Now)
	bucket := func(name string, spent float64) core.BudgetBucket {
		l := b.spec.LimitFor(name)
		return core.BudgetBucket{Bucket: name, Spent: spent, Limit: l, Used: spent / l, Remaining: max(l-spent, 0),
			State: bucketLevel(spent, l, b.alert, b.spec.Hard)}
	}

	if f.Bucket != "" {
		if err := checkBucket(f.Budget, b.spec, f.Bucket); err != nil {
			return nil, "", err
		}
		var spent float64
		err := s.pool.QueryRow(ctx, `SELECT spent::float8 FROM budget_spend
			WHERE project = $1 AND budget = $2 AND def_hash = $3 AND window_start = $4 AND bucket = $5`,
			f.Project, f.Budget, b.hash, b.start, f.Bucket).Scan(&spent)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, "", err
		}
		return []core.BudgetBucket{bucket(f.Bucket, spent)}, "", nil
	}

	xBuckets, xLimits := make([]string, 0, len(b.exceptions)), make([]float64, 0, len(b.exceptions))
	for name, l := range b.exceptions {
		xBuckets, xLimits = append(xBuckets, name), append(xLimits, l)
	}
	rows, _ := s.pool.Query(ctx, `
		SELECT s.bucket, s.spent::float8 FROM budget_spend s LEFT JOIN unnest($6::text[], $7::float8[]) x(bucket, lim) USING (bucket)
		WHERE s.project = $1 AND s.budget = $2 AND s.def_hash = $3 AND s.window_start = $4
		ORDER BY s.spent::float8 / COALESCE(x.lim, $5) DESC, s.bucket COLLATE "C"
		OFFSET $8 LIMIT $9`,
		f.Project, f.Budget, b.hash, b.start, b.spec.Limit, xBuckets, xLimits, offset, limit+1)
	buckets = []core.BudgetBucket{}
	for rows.Next() {
		var name string
		var spent float64
		if err := rows.Scan(&name, &spent); err != nil {
			rows.Close()
			return nil, "", err
		}
		buckets = append(buckets, bucket(name, spent))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(buckets) > limit {
		return buckets[:limit], strconv.Itoa(offset + limit), nil
	}
	if len(buckets) == 0 && offset == 0 && len(b.spec.SplitBy) == 0 {
		// An unsplit budget always has its one bucket, at 0 until a row counts, as ListBudgets reads it.
		buckets = append(buckets, bucket("", 0))
	}
	return buckets, "", nil
}
