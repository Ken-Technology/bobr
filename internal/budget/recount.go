// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Recounts and the drift check. budget.recount fills the counter of each definition the counter has not
// counted from the ledger; budget.drift proves once a day that each counter equals the ledger, and
// recounts one that does not. Both run in one process at a time.

func init() {
	register("recount", 2*time.Second, false, recountRound)
	register("drift", 24*time.Hour, false, driftRound)
}

// driftTolerance is the largest difference between a counter and the ledger that is not drift.
const driftTolerance = 1e-9

// liveBudget is one live budget object of a project.
type liveBudget struct {
	name      string
	spec      core.BudgetSpec // with defaults
	hash      string
	updatedAt time.Time
}

// liveBudgets reads the project's live budgets. A spec that does not decode is logged and left out.
func (s *Service) liveBudgets(ctx context.Context, project string) ([]liveBudget, error) {
	objs, err := s.store.ListObjects(ctx, project, core.KindBudget)
	if err != nil {
		return nil, err
	}
	out := make([]liveBudget, 0, len(objs))
	for _, o := range objs {
		if o.Deleted {
			continue
		}
		decoded, err := core.DecodeSpec(core.KindBudget, o.Spec)
		spec, ok := decoded.(*core.BudgetSpec)
		if err != nil || !ok {
			s.log.Warn("budget: a budget does not decode; it is not recounted", "project", project, "budget", o.Name, "err", err)
			continue
		}
		d := spec.Defaults()
		out = append(out, liveBudget{name: o.Name, spec: d, hash: d.CountHash(), updatedAt: o.UpdatedAt})
	}
	return out, nil
}

// defsOf reads the project's definitions by budget and def hash.
func (s *Service) defsOf(ctx context.Context, project string) (map[[2]string]core.BudgetDef, error) {
	defs, err := s.store.BudgetDefs(ctx, project)
	if err != nil {
		return nil, err
	}
	out := make(map[[2]string]core.BudgetDef, len(defs))
	for _, d := range defs {
		out[[2]string{d.Budget, d.DefHash}] = d
	}
	return out, nil
}

// eachProject runs fn for each project, each behind its own failure boundary: an error or a panic is
// logged at Warn and the round goes on. It fails only when the projects cannot be listed.
func (s *Service) eachProject(ctx context.Context, job string, fn func(project string) error) error {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if err := guarded(func() error { return fn(p) }); err != nil {
			s.log.Warn("budget: "+job+" failed for a project", "project", p, "err", err)
		}
	}
	return nil
}

// guarded runs fn, turning a panic into an error.
func guarded(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return fn()
}

// recountRound recounts each live budget whose current definition has no budget_defs row, a row not
// counted yet, or a row counted before the object last changed: a definition that changed away and back,
// or a budget deleted and created again, missed rows in between. A limit edit gets a recount too; it
// yields the same counter, and the budget never reads counting for it.
func recountRound(ctx context.Context, s *Service, _ *api.API) error {
	return s.eachProject(ctx, "recount", func(project string) error {
		budgets, err := s.liveBudgets(ctx, project)
		if err != nil {
			return err
		}
		defs, err := s.defsOf(ctx, project)
		if err != nil {
			return err
		}
		for _, b := range budgets {
			d, ok := defs[[2]string{b.name, b.hash}]
			if ok && d.CountedAt != nil && !d.CountedAt.Before(b.updatedAt) {
				continue
			}
			start := time.Now()
			if err := guarded(func() error { return s.store.Recount(ctx, project, b.name, b.spec, s.clock.Now()) }); err != nil {
				s.log.Warn("budget: recount failed", "project", project, "budget", b.name, "def_hash", b.hash, "err", err)
				continue
			}
			s.log.Info("budget recounted", "project", project, "budget", b.name, "def_hash", b.hash,
				"duration_ms", time.Since(start).Milliseconds())
		}
		return nil
	})
}

// driftRound compares each live budget's counter with the ledger in its current window and, except for
// total, its last closed one. A stable reading that differs is logged at Warn and fixed by a recount of
// that window. A definition the recount job still owes a recount (not counted yet, or counted before the
// object last changed) is left to it: a recount here would set counted_at and hide that debt. A window
// that ended before the definition was first seen never had its rows counted under it, so filling it is
// logged at Info.
func driftRound(ctx context.Context, s *Service, _ *api.API) error {
	return s.eachProject(ctx, "drift check", func(project string) error {
		budgets, err := s.liveBudgets(ctx, project)
		if err != nil {
			return err
		}
		defs, err := s.defsOf(ctx, project)
		if err != nil {
			return err
		}
		for _, b := range budgets {
			d, ok := defs[[2]string{b.name, b.hash}]
			if !ok || d.CountedAt == nil || d.CountedAt.Before(b.updatedAt) {
				continue
			}
			if err := guarded(func() error { return s.driftBudget(ctx, project, b, d) }); err != nil {
				s.log.Warn("budget: drift check failed", "project", project, "budget", b.name, "def_hash", b.hash, "err", err)
			}
		}
		return nil
	})
}

// driftBudget checks one budget's windows and recounts each that drifted.
func (s *Service) driftBudget(ctx context.Context, project string, b liveBudget, d core.BudgetDef) error {
	start, _ := b.spec.WindowAt(s.clock.Now())
	windows := []time.Time{start}
	if b.spec.Window != core.BudgetTotal {
		prev, _ := b.spec.WindowAt(start.Add(-time.Nanosecond))
		windows = append(windows, prev)
	}
	for _, w := range windows {
		r, err := store.ReadBudget(ctx, s.store, project, b.name, b.spec, w)
		if err != nil {
			return err
		}
		if !r.Stable {
			s.log.Info("budget drift check skipped: the counter moved while it was read", "project", project, "budget", b.name,
				"def_hash", b.hash, "window_start", w)
			continue
		}
		if r.Counting || !drifted(r) {
			continue
		}
		_, end := b.spec.WindowAt(w)
		attrs := []any{"project", project, "budget", b.name, "def_hash", b.hash, "window_start", w,
			"counter", r.Counter, "ledger", r.Ledger, "drift", r.Counter - r.Ledger}
		if !end.IsZero() && !d.CreatedAt.Before(end) {
			s.log.Info("budget window filled from the ledger", attrs...)
		} else {
			s.log.Warn("budget drift: the counter differs from the ledger; recounting", attrs...)
		}
		if err := s.store.Recount(ctx, project, b.name, b.spec, w); err != nil {
			return err
		}
	}
	return nil
}

// drifted reports whether the counter and the ledger differ in total or in any bucket.
func drifted(r store.BudgetReading) bool {
	if math.Abs(r.Counter-r.Ledger) > driftTolerance {
		return true
	}
	for _, m := range []map[string]float64{r.CounterBuckets, r.LedgerBuckets} {
		for b := range m {
			if math.Abs(r.CounterBuckets[b]-r.LedgerBuckets[b]) > driftTolerance {
				return true
			}
		}
	}
	return false
}
