// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Counting: InsertCalls adds each stored row to the budgets it counts toward, in the batch's own
// transaction, and calls the count hook after the commit; BudgetState reads the counters.

var _ core.BudgetStore = (*PG)(nil)

// budgetCount is the count hook InsertCalls calls after each commit, and its order.
//
// Why the order matters: under mu, every batch this process committed before a BudgetState read has
// had its hook called, and no batch can commit during the read. So the rows of hook calls 1 to seq
// are exactly this process's rows in the read, and the budget service, which drops its own entries
// up to seq, never counts a row twice.
type budgetCount struct {
	hook   atomic.Pointer[func([]core.CallRow)]
	mu     sync.RWMutex // InsertCalls holds it shared from before its commit until its hook returned; BudgetState holds it alone while it reads
	hookMu sync.Mutex   // serializes hook calls
	seq    uint64       // hook calls made; read and written under hookMu
}

// SetCountHook sets the func InsertCalls calls after each commit with the rows it stored. A nil hook
// clears it.
func (s *PG) SetCountHook(hook func(counted []core.CallRow)) {
	if hook == nil {
		s.budgets.hook.Store(nil)
		return
	}
	s.budgets.hook.Store(&hook)
}

// lockBudgetCounts takes the shared budgets lock of each project of rows, in sorted order. A recount
// takes the same key alone, so it never runs while a batch counts into the project.
func lockBudgetCounts(ctx context.Context, tx pgx.Tx, rows []core.CallRow) error {
	projects := make([]string, 0, 1)
	for _, r := range rows {
		projects = append(projects, r.Project)
	}
	slices.Sort(projects)
	for _, p := range slices.Compact(projects) {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtext('bobr.budgets'), hashtext($1))`, p); err != nil {
			return err
		}
	}
	return nil
}

// countedHook calls the count hook with the rows a committed batch stored, one call at a time. A
// hook that panics is logged, and the batch stays stored. With no hook set it does nothing, and
// the call is not counted in seq.
func (s *PG) countedHook(stored []core.CallRow) {
	hook := s.budgets.hook.Load()
	if hook == nil {
		return
	}
	s.budgets.hookMu.Lock()
	defer s.budgets.hookMu.Unlock()
	s.budgets.seq++
	defer func() {
		if p := recover(); p != nil {
			slog.Error("budget: the count hook panicked", "rows", len(stored), "panic", p)
		}
	}()
	(*hook)(stored)
}

// spendKey is one budget_spend row.
type spendKey struct {
	project, budget, hash string
	window                time.Time
	bucket                string
}

// countRows adds each stored row to the budgets of its project it counts toward, in tx. Every mode
// counts, observe included: its alerts read the spend. The upsert runs in key order, so two batches
// never deadlock on budget_spend.
func (s *PG) countRows(ctx context.Context, tx pgx.Tx, stored []core.CallRow) error {
	if len(stored) == 0 {
		return nil
	}
	projects := make([]string, 0, 1)
	for _, r := range stored {
		projects = append(projects, r.Project)
	}
	slices.Sort(projects)
	projects = slices.Compact(projects)

	type budget struct {
		name, hash string
		spec       core.BudgetSpec
	}
	byProject := map[string][]budget{}
	rows, _ := tx.Query(ctx, `SELECT project, name, spec FROM registry_objects
		WHERE project = ANY($1) AND kind = $2 AND NOT deleted ORDER BY project, name COLLATE "C"`, projects, string(core.KindBudget))
	defer rows.Close()
	for rows.Next() {
		var project, name string
		var raw []byte
		if err := rows.Scan(&project, &name, &raw); err != nil {
			return err
		}
		decoded, err := core.DecodeSpec(core.KindBudget, raw)
		spec, ok := decoded.(*core.BudgetSpec)
		if err != nil || !ok {
			slog.Warn("budget: a budget does not decode; it counts nothing", "project", project, "budget", name, "err", err)
			continue
		}
		d := spec.Defaults()
		byProject[project] = append(byProject[project], budget{name: name, hash: d.CountHash(), spec: d})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()

	add := map[spendKey]float64{}
	for _, r := range stored {
		for _, b := range byProject[r.Project] {
			if !b.spec.MatchesRow(r) || !b.spec.InWindow(r.StartedAt) {
				continue
			}
			bucket, ok := b.spec.BucketOfRow(r)
			amount := b.spec.RowAmount(r)
			if !ok || !(amount > 0) {
				continue
			}
			start, _ := b.spec.WindowAt(r.StartedAt)
			add[spendKey{r.Project, b.name, b.hash, start, bucket}] += amount
		}
	}
	if len(add) == 0 {
		return nil
	}
	keys := make([]spendKey, 0, len(add))
	for k := range add {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b spendKey) int {
		return cmp.Or(strings.Compare(a.project, b.project), strings.Compare(a.budget, b.budget), strings.Compare(a.hash, b.hash),
			a.window.Compare(b.window), strings.Compare(a.bucket, b.bucket))
	})
	keys, err := capBuckets(ctx, tx, keys)
	if err != nil || len(keys) == 0 {
		return err
	}
	ps, bs, hs, ks := make([]string, len(keys)), make([]string, len(keys)), make([]string, len(keys)), make([]string, len(keys))
	ws, as := make([]time.Time, len(keys)), make([]float64, len(keys))
	for i, k := range keys {
		ps[i], bs[i], hs[i], ws[i], ks[i], as[i] = k.project, k.budget, k.hash, k.window, k.bucket, add[k]
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent, updated_at)
		SELECT p, b, h, w, k, a, now()
		FROM unnest($1::text[], $2::text[], $3::text[], $4::timestamptz[], $5::text[], $6::float8[]) AS t(p, b, h, w, k, a)
		ORDER BY p, b, h, w, k
		ON CONFLICT (project, budget, def_hash, window_start, bucket)
		DO UPDATE SET spent = budget_spend.spent + EXCLUDED.spent, updated_at = now()`, ps, bs, hs, ws, ks, as)
	return err
}

// BudgetState reads the counted spend of each key, one BudgetCount per key in key order. seq is the
// number of count-hook calls this store had made when it read; see budgetCount.
func (s *PG) BudgetState(ctx context.Context, project string, keys []core.BudgetKey) (counts []core.BudgetCount, seq uint64, err error) {
	s.budgets.mu.Lock()
	defer s.budgets.mu.Unlock()
	s.budgets.hookMu.Lock()
	seq = s.budgets.seq
	s.budgets.hookMu.Unlock()
	counts, err = s.readSpend(ctx, project, keys)
	if err != nil {
		return nil, 0, err
	}
	return counts, seq, nil
}

// BudgetSpend reads the counted spend of each key as BudgetState does, without the budgets lock: a
// batch may commit during the read, so it answers no seq.
func (s *PG) BudgetSpend(ctx context.Context, project string, keys []core.BudgetKey) ([]core.BudgetCount, error) {
	return s.readSpend(ctx, project, keys)
}

// readSpend is the read of BudgetState and BudgetSpend.
func (s *PG) readSpend(ctx context.Context, project string, keys []core.BudgetKey) ([]core.BudgetCount, error) {
	type defKey struct{ budget, hash string }
	type windowKey struct {
		budget, hash string
		window       time.Time
	}
	bs, hs, ws := make([]string, len(keys)), make([]string, len(keys)), make([]time.Time, len(keys))
	for i, k := range keys {
		bs[i], hs[i], ws[i] = k.Budget, k.DefHash, k.WindowStart
	}
	spent := map[windowKey]map[string]float64{}
	rows, _ := s.pool.Query(ctx, `
		SELECT s.budget, s.def_hash, s.window_start, s.bucket, s.spent::float8
		FROM budget_spend s
		JOIN unnest($2::text[], $3::text[], $4::timestamptz[]) AS k(b, h, w) ON s.budget = k.b AND s.def_hash = k.h AND s.window_start = k.w
		WHERE s.project = $1`, project, bs, hs, ws)
	for rows.Next() {
		var k windowKey
		var bucket string
		var amount float64
		if err := rows.Scan(&k.budget, &k.hash, &k.window, &bucket, &amount); err != nil {
			rows.Close()
			return nil, err
		}
		k.window = k.window.UTC()
		if spent[k] == nil {
			spent[k] = map[string]float64{}
		}
		spent[k][bucket] = amount
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	counting := map[defKey]bool{}
	rows, _ = s.pool.Query(ctx, `SELECT budget, def_hash FROM budget_defs WHERE project = $1 AND counted_at IS NULL`, project)
	for rows.Next() {
		var k defKey
		if err := rows.Scan(&k.budget, &k.hash); err != nil {
			rows.Close()
			return nil, err
		}
		counting[k] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	counts := make([]core.BudgetCount, len(keys))
	for i, k := range keys {
		buckets := spent[windowKey{k.Budget, k.DefHash, k.WindowStart.UTC()}]
		if buckets == nil {
			buckets = map[string]float64{}
		}
		counts[i] = core.BudgetCount{Key: k, Counting: counting[defKey{k.Budget, k.DefHash}], Buckets: buckets}
	}
	return counts, nil
}
