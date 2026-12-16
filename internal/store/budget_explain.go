// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Recounts, explain and preview: a budget computed from the ledger, with the SQL of budget_sql.go.

// previewMaxDays is how many days back from now a preview reads at most.
const previewMaxDays = 93

// Variables, so a test can lower them.
var (
	previewTimeout = 10 * time.Second // each statement of a preview or of explain's ledger sum runs at most this long
	previewMaxRows = 1_000_000        // a preview reads at most this many rows per window
)

// BudgetDefs answers the project's budget_defs rows, every def_hash, sorted by budget and def_hash.
func (s *PG) BudgetDefs(ctx context.Context, project string) ([]core.BudgetDef, error) {
	rows, _ := s.pool.Query(ctx, `SELECT budget, def_hash, created_at, counted_at FROM budget_defs
		WHERE project = $1 ORDER BY budget COLLATE "C", def_hash COLLATE "C"`, project)
	defs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.BudgetDef, error) {
		var d core.BudgetDef
		err := row.Scan(&d.Budget, &d.DefHash, &d.CreatedAt, &d.CountedAt)
		d.CreatedAt = d.CreatedAt.UTC()
		if d.CountedAt != nil {
			at := d.CountedAt.UTC()
			d.CountedAt = &at
		}
		return d, err
	})
	if err != nil {
		return nil, err
	}
	if defs == nil {
		defs = []core.BudgetDef{}
	}
	return defs, nil
}

// Recount recounts the window holding now of budget name, for spec.CountHash(). It first marks the
// definition (a budget_defs row with counted_at null, ON CONFLICT DO NOTHING, committed on its own, so
// a new budget reads counting), then in one transaction under the project's exclusive budgets lock
// deletes that window's budget_spend rows of the definition, inserts the ledger's sums per bucket and
// sets counted_at.
//
// Ledger batches take the same lock shared (lockBudgetCounts) before they insert, so every batch either
// committed before the recount reads the ledger or counts its rows after the recount committed: no row
// is counted twice or missed. An error rolls the recount back and leaves the definition as it was.
func (s *PG) Recount(ctx context.Context, project, name string, spec core.BudgetSpec, now time.Time) error {
	spec = spec.Defaults()
	start, end := spec.WindowAt(now)
	hash := spec.CountHash()
	if _, err := s.pool.Exec(ctx, `INSERT INTO budget_defs (project, budget, def_hash) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		project, name, hash); err != nil {
		return err
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bobr.budgets'), hashtext($1))`, project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM budget_spend WHERE project = $1 AND budget = $2 AND def_hash = $3 AND window_start = $4`,
			project, name, hash, start); err != nil {
			return err
		}
		buckets, err := ledgerBuckets(ctx, tx, spec, newBudgetQuery(project, spec, start, end, true))
		if err != nil {
			return err
		}
		// The sums go in as exact decimals: through a float8 Postgres would keep only 15 digits, and a
		// bucket of a million dollars or more would never equal the ledger again.
		names := slices.Sorted(maps.Keys(buckets))
		amounts := make([]pgtype.Numeric, len(names))
		for i, b := range names {
			amounts[i] = buckets[b]
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent, updated_at)
			SELECT $1, $2, $3, $4, k, a, now()
			FROM unnest($5::text[], $6::numeric[]) AS t(k, a)
			ORDER BY k`, project, name, hash, start, names, amounts); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE budget_defs SET counted_at = now() WHERE project = $1 AND budget = $2 AND def_hash = $3`,
			project, name, hash)
		return err
	})
}

// LedgerSum sums the trusted ledger rows that count toward spec in the window starting at windowStart,
// per bucket (rows in no bucket are left out), and answers the printable SQL that computes their total.
//
// Any read key can ask for it through explain, so it runs like a preview: read-only, its statement
// stopped after previewTimeout.
func (s *PG) LedgerSum(ctx context.Context, project string, spec core.BudgetSpec, windowStart time.Time) (buckets map[string]float64, sql string, err error) {
	spec = spec.Defaults()
	_, end := spec.WindowAt(windowStart)
	q := newBudgetQuery(project, spec, windowStart, end, true)
	var exact map[string]pgtype.Numeric
	if err = s.cappedRead(ctx, "the ledger sum", func(tx pgx.Tx) (err error) {
		exact, err = ledgerBuckets(ctx, tx, spec, q)
		return err
	}); err != nil {
		return nil, "", err
	}
	buckets = make(map[string]float64, len(exact))
	for b, n := range exact {
		f, err := n.Float64Value()
		if err != nil {
			return nil, "", err
		}
		buckets[b] = f.Float64
	}
	if sql, err = literal(q.total()); err != nil {
		return nil, "", err
	}
	return buckets, sql, nil
}

// cappedRead runs fn in a read-only transaction in which each statement runs at most previewTimeout. A
// statement the timeout stops answers core.ErrInvalid, saying that what (as "the preview") took too long.
func (s *PG) cappedRead(ctx context.Context, what string, fn func(tx pgx.Tx) error) error {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = '%dms'", previewTimeout.Milliseconds())); err != nil {
			return err
		}
		return fn(tx)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "57014" && ctx.Err() == nil {
		return core.Errorf(core.ErrInvalid, "%s took over %s seconds; narrow its match", what,
			strconv.FormatFloat(previewTimeout.Seconds(), 'f', -1, 64))
	}
	return err
}

// UntrustedSpend sums the untrusted rows in spec's scope in the window holding now, every bucket.
func (s *PG) UntrustedSpend(ctx context.Context, project string, spec core.BudgetSpec, now time.Time) (float64, error) {
	spec = spec.Defaults()
	start, end := spec.WindowAt(now)
	sql, args := newBudgetQuery(project, spec, start, end, false).sum()
	var spent float64
	err := s.pool.QueryRow(ctx, sql, args...).Scan(&spent)
	return spent, err
}

// ledgerBuckets runs q's grouped query and names each row's bucket in Go, as the counter does; a row whose
// values may not name a bucket is left out, and so is the one row of an unsplit budget with nothing in
// scope. Each sum is exact. Distinct column values name distinct buckets, so each bucket is one row and
// nothing is added here.
func ledgerBuckets(ctx context.Context, db querier, spec core.BudgetSpec, q *budgetQuery) (map[string]pgtype.Numeric, error) {
	sql, args := q.grouped()
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]pgtype.Numeric{}
	values := make([]string, len(q.dims))
	for rows.Next() {
		var spent pgtype.Numeric
		dest := make([]any, 0, len(values)+1)
		for i := range values {
			dest = append(dest, &values[i])
		}
		if err := rows.Scan(append(dest, &spent)...); err != nil {
			return nil, err
		}
		bucket, ok := budgetBucket(spec, q.split, values)
		if !ok || !spent.Valid {
			continue
		}
		out[bucket] = spent
	}
	return out, rows.Err()
}

// PreviewBudget replays an unsaved budget over the ledger's current window (the one holding now) and
// the one before it. Every slice in the answer is [] when empty, never nil: OpenAPI makes each one a
// required array.
//
// A window that starts more than previewMaxDays before now starts then instead; each statement runs at
// most previewTimeout and each window reads at most previewMaxRows rows. Nothing is written.
func (s *PG) PreviewBudget(ctx context.Context, project string, spec core.BudgetSpec, now time.Time) (core.BudgetPreview, error) {
	spec = spec.Defaults()
	loc, err := time.LoadLocation(spec.Timezone)
	if err != nil {
		return core.BudgetPreview{}, core.Errorf(core.ErrInvalid, "timezone %q does not load: %v", spec.Timezone, err)
	}
	now = now.UTC()
	floor := now.AddDate(0, 0, -previewMaxDays)
	type window struct{ start, end, until time.Time } // until: the rows read end there
	start, end := spec.WindowAt(now)
	windows := []window{{start, end, now}}
	if spec.Window != core.BudgetTotal {
		ps, pe := spec.WindowAt(start.Add(-time.Nanosecond))
		windows = append(windows, window{ps, pe, pe})
	}

	out := core.BudgetPreview{Windows: make([]core.BudgetPreviewWindow, 0, len(windows))}
	err = s.cappedRead(ctx, "the preview", func(tx pgx.Tx) error {
		for _, w := range windows {
			from := w.start
			if from.Before(floor) {
				from = floor
			}
			pw := core.BudgetPreviewWindow{Start: from, Buckets: []core.BudgetPreviewBucket{}}
			if !w.end.IsZero() {
				end := w.end
				pw.End = &end
			}
			buckets, err := previewWindow(ctx, tx, project, spec, from, w.until, loc)
			if err != nil {
				return err
			}
			pw.Buckets = buckets
			out.Windows = append(out.Windows, pw)
		}
		return nil
	})
	if err != nil {
		return core.BudgetPreview{}, err
	}
	return out, nil
}

// previewWindow replays spec over the rows started in [from, until), per bucket, sorted by bucket name.
func previewWindow(ctx context.Context, tx pgx.Tx, project string, spec core.BudgetSpec, from, until time.Time, loc *time.Location) ([]core.BudgetPreviewBucket, error) {
	q := newBudgetQuery(project, spec, from, until, true)
	dims, inner := "", ""
	partition := ""
	if len(q.dims) > 0 {
		dims = strings.Join(q.dims, ", ") + ", "
		inner = strings.Join(q.dimSelect(), ", ") + ", " // a mapped column under its own name
		partition = "PARTITION BY " + strings.Join(q.dims, ", ") + " "
	}
	// running is the bucket's spend up to and with the row, before the spend up to the row; both summed as
	// numeric, so a limit is reached exactly when the counter would reach it.
	sql := "SELECT " + dims + "started_at, (sum(a) OVER w)::float8 AS running, (sum(a) OVER w - a)::float8 AS before\n" +
		"FROM (SELECT " + inner + "started_at, id, " + q.amount + " AS a FROM calls WHERE " + q.whereSQL() + ") c\n" +
		"WINDOW w AS (" + partition + "ORDER BY started_at, id)\n" +
		"ORDER BY " + dims + "started_at, id\n" +
		fmt.Sprintf("LIMIT %d", previewMaxRows+1)
	rows, err := tx.Query(ctx, sql, q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type state struct {
		b    *core.BudgetPreviewBucket
		next int // the index in spec.AlertAt of the next threshold to reach
	}
	byName := map[string]*state{}
	values := make([]string, len(q.dims))
	n := 0
	for rows.Next() {
		if n++; n > previewMaxRows {
			return nil, core.Errorf(core.ErrInvalid, "the preview reads too many rows; narrow its match")
		}
		var at time.Time
		var running, before float64
		dest := make([]any, 0, len(values)+3)
		for i := range values {
			dest = append(dest, &values[i])
		}
		if err := rows.Scan(append(dest, &at, &running, &before)...); err != nil {
			return nil, err
		}
		name, ok := budgetBucket(spec, q.split, values)
		if !ok {
			continue
		}
		st := byName[name]
		if st == nil {
			st = &state{b: &core.BudgetPreviewBucket{Bucket: name, Limit: spec.LimitFor(name),
				Crossed: []core.BudgetCrossing{}, Days: []core.BudgetBurnDay{}}}
			byName[name] = st
		}
		b, at := st.b, at.UTC()
		b.Spent = running
		for st.next < len(spec.AlertAt) && running >= spec.AlertAt[st.next]*b.Limit {
			b.Crossed = append(b.Crossed, core.BudgetCrossing{Fraction: spec.AlertAt[st.next], At: at})
			st.next++
		}
		if b.ExhaustedAt == nil && running >= b.Limit {
			b.ExhaustedAt = &at
		}
		if before >= b.Limit {
			b.CallsAfterLimit++
		}
		day := at.In(loc).Format("2006-01-02")
		if last := len(b.Days) - 1; last >= 0 && b.Days[last].Day == day {
			b.Days[last].Spent = running
		} else {
			b.Days = append(b.Days, core.BudgetBurnDay{Day: day, Spent: running})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]core.BudgetPreviewBucket, 0, len(byName))
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		out = append(out, *byName[name].b)
	}
	return out, nil
}

// BudgetReading is one window of a budget: its counter and the ledger's sum of the same rows.
type BudgetReading struct {
	Counter, Ledger               float64            // the sums over every bucket
	CounterBuckets, LedgerBuckets map[string]float64 // by bucket
	SQL                           string             // the printable SQL of the ledger's total
	Counting                      bool               // the definition's recount has not finished
	Stable                        bool               // the two counter reads around the ledger read agreed
}

// ReadBudget reads the counter of spec's definition in the window starting at windowStart, then the
// ledger, then the counter again. A ledger batch adds its rows and its counts in one commit, so when the two
// counter reads agree the ledger read between them saw the same rows. When they differ it reads all three
// again, at most three times in all, and answers the last reading.
func ReadBudget(ctx context.Context, st core.BudgetStore, project, name string, spec core.BudgetSpec, windowStart time.Time) (BudgetReading, error) {
	spec = spec.Defaults()
	key := core.BudgetKey{Budget: name, DefHash: spec.CountHash(), WindowStart: windowStart.UTC()}
	counter := func() (core.BudgetCount, error) {
		counts, _, err := st.BudgetState(ctx, project, []core.BudgetKey{key})
		if err != nil {
			return core.BudgetCount{}, err
		}
		if len(counts) != 1 {
			return core.BudgetCount{}, fmt.Errorf("budget state answered %d counts for one key", len(counts))
		}
		return counts[0], nil
	}
	var r BudgetReading
	for range 3 {
		first, err := counter()
		if err != nil {
			return BudgetReading{}, err
		}
		ledger, sql, err := st.LedgerSum(ctx, project, spec, windowStart)
		if err != nil {
			return BudgetReading{}, err
		}
		second, err := counter()
		if err != nil {
			return BudgetReading{}, err
		}
		r = BudgetReading{CounterBuckets: second.Buckets, LedgerBuckets: ledger, SQL: sql, Counting: second.Counting,
			Stable: first.Counting == second.Counting && maps.Equal(first.Buckets, second.Buckets)}
		r.Counter, r.Ledger = sumValues(second.Buckets), sumValues(ledger)
		if r.Stable {
			break
		}
	}
	return r, nil
}

// sumValues adds the values in bucket order, so the same buckets always give the same float.
func sumValues(m map[string]float64) float64 {
	total := 0.0
	for _, k := range slices.Sorted(maps.Keys(m)) {
		total += m[k]
	}
	return total
}
