// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/testspend"
)

// The run side of the test spend caps: the start check sets a run's cap and opens its counter, the
// stop rule stops or pauses a run whose call a cap refused, the end hook sets the run's spend from its
// ledger rows and closes its counter, and the loop resume_paused resumes runs the daily cap paused.
// The admitter itself is internal/eval/testspend.

func init() {
	RegisterStartCheck(testSpendStart)
	RegisterStopRule(testSpendStop)
	RegisterEndHook(testSpendEnd)
	RegisterLoop(Loop{Name: "resume_paused", Every: time.Minute, Run: resumePaused})
}

// serverPrincipal reports whether p is the server itself: the online scheduler, the drift check and
// the catalog's move evaluator start runs as the key named evals.
func serverPrincipal(p core.Principal) bool { return p.Kind == "key" && p.Name == "evals" }

// testSpendStart sets the run's cap (the one Start chose: asked, else the suite's, else the project's
// run cap), opens its counter with it, and creates the run paused until the next UTC midnight when
// the day's test spend has reached the daily cap. The server's own runs take the smaller of their cap
// and the run cap; anyone else needs role admin for a cap above the run cap. A preview (x.DryRun) opens
// no counter; it still sets the cap and the pause.
func testSpendStart(ctx context.Context, x *Exec, p core.Principal) error {
	s, run := x.Svc, x.Run
	tests, err := s.TestSettings(ctx, run.Project)
	if err != nil {
		return err
	}
	runCap, dailyCap, _ := testspend.Caps(tests)
	capUSD := run.CapUSD
	if capUSD == 0 {
		capUSD = runCap
	}
	switch {
	case serverPrincipal(p):
		capUSD = min(capUSD, runCap)
	case capUSD > runCap && p.Role != core.RoleAdmin:
		return core.Errorf(core.ErrForbidden, "a cap above tests.run_cap_usd (%s) needs the admin role", strconv.FormatFloat(runCap, 'f', -1, 64))
	}
	run.CapUSD = capUSD
	if !x.DryRun {
		if err := s.store.OpenTestRun(ctx, run.Project, run.ID, capUSD); err != nil {
			return err
		}
	}
	now := s.clock.Now().UTC()
	spent, reserved, err := s.store.DaySpent(ctx, run.Project, now)
	if err != nil {
		return err
	}
	if spent+reserved >= dailyCap {
		resume := testspend.NextMidnight(now)
		run.Status, run.StopReason, run.ResumeAt = core.RunPaused, core.StopDailyCap, &resume
	}
	return nil
}

// testSpendStop stops the run with reason budget when a call of the item was refused by the run's own
// cap, and pauses it until the next UTC midnight when one was refused by the daily cap. Any other mark,
// and the run cap of another tag, is not this rule's.
func testSpendStop(x *Exec, o *Outcome) *Stop {
	for _, m := range o.Budgets {
		if m.Action != core.BudgetBlocked {
			continue
		}
		switch m.Budget {
		case core.TestRunBudgetPrefix + x.Run.ID:
			return &Stop{Status: core.RunStopped, Reason: core.StopBudget}
		case core.TestDailyBudget:
			resume := testspend.NextMidnight(x.Svc.clock.Now())
			return &Stop{Status: core.RunPaused, Reason: core.StopDailyCap, ResumeAt: &resume}
		}
	}
	return nil
}

// testSpendEnd runs when a run ends (done, stopped or failed, never paused): it flushes the ledger when
// it can be flushed, sets the run's spend to the cost of its ledger rows, and closes its counter, so a
// later call with its tag is refused. The ledger is the truth; the counters only admit. The counter is
// closed even when the spend cannot be read.
func testSpendEnd(ctx context.Context, x *Exec) error {
	s, run := x.Svc, x.Run
	if run.Status == core.RunPaused {
		return nil
	}
	var errs []error
	if f, ok := s.ledger.(interface{ Flush(context.Context) error }); ok {
		if err := f.Flush(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	now := s.clock.Now().UTC()
	rows, err := s.store.Spend(ctx, run.Project, core.SpendFilter{By: "run", Run: run.ID,
		Since: run.CreatedAt.Add(-time.Minute), Until: now.Add(time.Minute)})
	if err != nil {
		errs = append(errs, err)
	}
	for _, r := range rows {
		if r.Total {
			run.SpentUSD = r.CostUSD
		}
	}
	if err := s.store.CloseTestRun(ctx, run.Project, run.ID); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// resumePaused clears stale reservations, then resumes, in every project, each server run the daily cap
// paused whose resume time has come. One project's error is logged and does not stop the others.
func resumePaused(ctx context.Context, s *Service) error {
	now := s.clock.Now().UTC()
	if _, err := s.store.ClearStale(ctx, now, testspend.StaleAfter); err != nil {
		s.log.Warn("eval: stale test spend reservations could not be cleared", "err", err)
	}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if err := s.resumeDailyCap(ctx, project, now); err != nil {
			if ctx.Err() != nil {
				return nil // the server is stopping
			}
			s.log.Warn("eval: runs paused by the daily cap could not be resumed", "project", project, "err", err)
		}
	}
	return nil
}

// resumeDailyCap resumes the project's server runs paused by the daily cap with a resume time at or
// before now. A client run is left for its client.
func (s *Service) resumeDailyCap(ctx context.Context, project string, now time.Time) error {
	var errs []error
	cursor := ""
	for {
		f := core.RunFilter{Status: core.RunPaused, Executor: core.ExecutorServer, Cursor: cursor, Limit: 200}
		runs, next, err := s.store.ListEvalRuns(ctx, project, f)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		for _, r := range runs {
			if r.StopReason != core.StopDailyCap || r.ResumeAt == nil || r.ResumeAt.After(now) {
				continue
			}
			if err := s.Resume(ctx, project, r.ID); err != nil {
				errs = append(errs, err)
			}
		}
		if next == "" {
			return errors.Join(errs...)
		}
		cursor = next
	}
}
