// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The forecast job: every 10 minutes, in one process at a time, it alerts on each bucket that runs out at its
// recent rate before its window ends. A rate over days moves little in 10 minutes, and each round reads the
// ledger rows of those days. The store's BudgetForecast does the sums, so budget show reads the same numbers.

func init() {
	register("forecast", 10*time.Minute, false, func(ctx context.Context, s *Service, a *api.API) error {
		return s.forecastRound(ctx)
	})
}

// forecastTimeout is how long one forecast round may run, well inside its period, so a hung query cannot
// keep the job's lock from the other processes.
const forecastTimeout = 50 * time.Second

// forecastRound fires one forecast alert per bucket and window that runs out before its window ends. Fire
// skips an alert this process already queued for the same budget, def hash, bucket and window, and the
// alerts job claims each one once in the database, so a bucket on course to run out alerts once per
// window however often the round runs. A project that fails is logged and the rest go on; the first
// error is returned. When the round's context ends (a stop, or its time limit), it stops there and logs
// nothing more: the job's runner logs the error it returns.
func (s *Service) forecastRound(ctx context.Context) error {
	if s.store == nil || s.reg == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, forecastTimeout)
	defer cancel()
	now := s.clock.Now()
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	var first error
	for _, project := range projects {
		if ctx.Err() != nil {
			return cmp.Or(first, ctx.Err())
		}
		if err := s.forecastProject(ctx, project, now); err != nil {
			if !errors.Is(err, ctx.Err()) {
				s.log.Warn("budget: forecast", "project", project, "err", err)
			}
			if first == nil {
				first = err
			}
		}
	}
	return first
}

// forecastProject forecasts all of one project's budgets in one store call and fires an alert for each
// bucket that runs out in its window. Every mode is forecast: an observe budget's alert carries its mode.
func (s *Service) forecastProject(ctx context.Context, project string, now time.Time) error {
	snap, err := s.reg.Snapshot(project)
	if err != nil {
		return err
	}
	if len(snap.Budgets) == 0 {
		return nil
	}
	forecasts, err := s.store.BudgetForecast(ctx, project, snap.Budgets, now)
	if err != nil {
		return err
	}
	for name, list := range forecasts {
		spec, ok := snap.Budgets[name]
		if !ok {
			continue
		}
		start, _ := spec.WindowAt(now)
		hash := spec.CountHash()
		for _, f := range list {
			if !f.RunsOutInWindow {
				continue
			}
			s.Fire(core.BudgetAlert{
				Project: project, Budget: name, DefHash: hash, Bucket: f.Bucket,
				WindowStart: start, Kind: core.BudgetAlertForecast,
				Spent: f.Spent, Limit: spec.LimitFor(f.Bucket), Metric: spec.Metric, Mode: spec.Mode,
				RunsOutAt: f.RunsOutAt, FiredAt: now,
			})
		}
	}
	return nil
}
