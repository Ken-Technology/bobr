// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package job is the A/B report job. It is the one package under internal/ab that imports internal/api.
package job

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime/debug"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/ab/report"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Job is the A/B report job. Each round it reports every project that is due: the current phase of each running
// experiment, and the final report of each ended one that has none yet. It calls hooks, in order, with each report
// it computes, then stores the report.
func Job(hooks ...ab.ReportHook) api.Job {
	j := &run{hooks: hooks, lastRound: map[string]time.Time{}, hourly: map[expKey]time.Time{}, final: map[finalKey]bool{}}
	return api.Job{Name: "ab.report", Every: 10 * time.Second, Run: j.round}
}

// run is the job's state. Only the job's own goroutine uses it, one round at a time, so it has no mutex.
type run struct {
	hooks []ab.ReportHook
	// lastRound holds, by project, when this process last reported it, or the newest stored report it read in
	// place of that.
	lastRound map[string]time.Time
	// hourly holds the earliest time of the next computation of an experiment whose report timed out.
	hourly map[expKey]time.Time
	// final holds the ended experiments whose final report is done, so they are not read again.
	final map[finalKey]bool
}

type expKey struct{ project, experiment string }

type finalKey struct {
	project, experiment string
	endedAt             int64 // ended_at in Unix nanoseconds; 0 for none
}

// round reports each project that is due. One project's or one experiment's failure is logged and never stops
// the others.
func (j *run) round(ctx context.Context, a *api.API) error {
	p := a.Parts()
	now := p.Clock.Now()
	projects, err := p.Store.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if ctx.Err() != nil {
			return nil
		}
		j.project(ctx, p, project, now)
	}
	return nil
}

// project reports the experiments of one project when this process's last round of it is at least one report
// interval old. A report a person reads with fresh=true is stored too, so the store's newest computed_at is not
// the job's clock: it is read only when this process has no round of the project yet, so a restart, or another
// process that takes the lock, carries on where the last round stopped.
func (j *run) project(ctx context.Context, p api.Parts, project string, now time.Time) {
	snap, err := p.Registry.Snapshot(project)
	if err != nil {
		p.Log.Warn("ab report: reading the registry failed", "project", project, "err", err)
		return
	}
	if len(snap.Experiments) == 0 {
		return
	}
	lastRound, ok := j.lastRound[project]
	if !ok {
		last, err := p.Store.LatestReport(ctx, project, "", 0)
		switch {
		case err == nil:
			lastRound = last.ComputedAt
		case errors.Is(err, core.ErrNotFound):
		default:
			p.Log.Warn("ab report: reading the newest report failed", "project", project, "err", err)
			return
		}
	}
	if !lastRound.IsZero() && now.Sub(lastRound) < snap.Settings.AB.ReportEvery() {
		j.lastRound[project] = lastRound
		return
	}
	j.lastRound[project] = now

	env := report.Env{Store: p.Store, Phases: phase.New(p.Store), Metrics: metrics.Default, Now: p.Clock.Now}
	hook := ab.HookEnv{Store: p.Store, Notifier: p.Notifier, Refresh: p.Registry.Refresh, Now: p.Clock.Now}
	for _, name := range slices.Sorted(maps.Keys(snap.Experiments)) {
		if ctx.Err() != nil {
			return
		}
		spec := snap.Experiments[name].WithDefaults()
		switch spec.State {
		case core.ExperimentRunning:
			j.report(ctx, p, env, hook, snap, name, spec, now)
		case core.ExperimentStopped, core.ExperimentConcluded:
			key := finalKey{project: project, experiment: name}
			if spec.EndedAt != nil {
				key.endedAt = spec.EndedAt.UnixNano()
			}
			if j.final[key] {
				continue
			}
			last, err := p.Store.LatestReport(ctx, project, name, 0)
			switch {
			case err == nil:
				// Only the last phase's report is the final one: a read of an earlier phase after the stop stores
				// that phase's report, with its end, after it.
				if belongs(last, spec) && last.End != nil && last.Phase == last.Phases {
					j.final[key] = true // the final report exists
					continue
				}
			case errors.Is(err, core.ErrNotFound):
			default:
				p.Log.Warn("ab report: reading the newest report failed", "project", project, "experiment", name, "err", err)
				continue
			}
			if j.report(ctx, p, env, hook, snap, name, spec, now) {
				j.final[key] = true
			}
		}
	}
}

// belongs reports whether r, the newest stored report of an experiment, is of this run of it: computed after
// spec's start, not by an earlier experiment of the same name.
func belongs(r *core.Report, spec core.ExperimentSpec) bool {
	return spec.StartedAt != nil && !r.ComputedAt.Before(*spec.StartedAt)
}

// report computes the report of name's current phase, calls the hooks and stores it. It answers true when
// nothing is left to report for name: the report is stored, or the experiment has no phase to report.
func (j *run) report(ctx context.Context, p api.Parts, env report.Env, hook ab.HookEnv, snap *core.Snapshot, name string,
	spec core.ExperimentSpec, now time.Time) bool {
	project := snap.Project
	key := expKey{project, name}
	hourly := false
	if next, ok := j.hourly[key]; ok {
		if now.Before(next) {
			return false
		}
		hourly = true
		j.hourly[key] = now.Add(time.Hour)
	}

	rep, err := report.Compute(ctx, env, snap, name, 0)
	switch {
	case errors.Is(err, core.ErrReportTimeout):
		j.hourly[key] = now.Add(time.Hour)
		j.markHourly(ctx, p, project, name, spec)
		p.Log.Warn("ab report timed out; computing it once an hour", "project", project, "experiment", name)
		return false
	case errors.Is(err, core.ErrNotFound):
		// Deleted since the snapshot, or no phase yet (such as an experiment that never ran here).
		p.Log.Debug("ab report: nothing to report", "project", project, "experiment", name, "err", err)
		return true
	case err != nil:
		p.Log.Warn("ab report failed", "project", project, "experiment", name, "err", err)
		return false
	}
	rep.Hourly = hourly

	// Without the alerts already sent, the hooks would send them again: skip rather than store it without them.
	if err := report.CarryAlerts(ctx, p.Store, rep); err != nil {
		p.Log.Warn("ab report: reading the stored alerts failed", "project", project, "experiment", name, "err", err)
		return false
	}
	for _, h := range j.hooks {
		afterReport(ctx, p, hook, h, rep)
	}
	// The hooks may have sent alerts: store their record even when the server is stopping, or the next round
	// sends them again.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := p.Store.SaveReport(sctx, project, rep); err != nil {
		p.Log.Warn("ab report: storing the report failed", "project", project, "experiment", name, "err", err)
		return false
	}
	return true
}

// afterReport calls h with rep. Its error or panic is logged, so one hook never stops the next one or the round.
func afterReport(ctx context.Context, p api.Parts, env ab.HookEnv, h ab.ReportHook, rep *core.Report) {
	defer func() {
		if recover() != nil { // the stack only: the value might hold report data
			p.Log.Error("ab report hook panicked", "project", rep.Project, "experiment", rep.Experiment, "hook", fmt.Sprintf("%T", h),
				"stack", string(debug.Stack()))
		}
	}()
	if err := h.AfterReport(ctx, env, rep); err != nil {
		p.Log.Warn("ab report hook failed", "project", rep.Project, "experiment", rep.Experiment, "hook", fmt.Sprintf("%T", h), "err", err)
	}
}

// markHourly marks the newest stored report of name, when it is of this run of it, as computed once an hour. It
// keeps its computed_at, so it rewrites its own hour.
func (j *run) markHourly(ctx context.Context, p api.Parts, project, name string, spec core.ExperimentSpec) {
	last, err := p.Store.LatestReport(ctx, project, name, 0)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return
	case err != nil:
		p.Log.Warn("ab report: reading the newest report failed", "project", project, "experiment", name, "err", err)
		return
	case !belongs(last, spec) || last.Hourly:
		return
	}
	last.Hourly = true
	if err := p.Store.SaveReport(ctx, project, last); err != nil {
		p.Log.Warn("ab report: marking the report hourly failed", "project", project, "experiment", name, "err", err)
	}
}
