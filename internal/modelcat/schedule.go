// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"errors"
	"hash/fnv"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The catalog.fetch job: every minute, in one process at a time, it runs each source that is due and then sends
// catalog.stale for each source that went stale.

const (
	staleFailures = 3              // failed runs in a row that make a source stale
	staleAfter    = 24 * time.Hour // the time without a good run that makes a source stale
	lastStartRuns = 50             // the runs read to find a source's last start
	staleNotices  = 500            // the catalog.stale notices read to find one about a source
)

// candidate is one source the job may run: a server source (Project "") or vendors for one project.
type candidate struct {
	Source, Project string // Project "" for a server source
	Every           time.Duration
}

// jitter is a fixed wait added to every, below a tenth of it, in whole seconds: FNV-1a 32 of the source and the
// project. It spreads sources and projects apart, and is the same every round, so a source keeps its slot.
func jitter(source, project string, every time.Duration) time.Duration {
	tenth := int64(every/time.Second) / 10
	if tenth <= 0 {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(source + "\x00" + project))
	return time.Duration(int64(h.Sum32())%tenth) * time.Second
}

// isDue reports whether c runs now: it never started (a zero lastStart), or its interval and its jitter have
// passed since its last start.
func isDue(now, lastStart time.Time, c candidate) bool {
	return lastStart.IsZero() || !now.Before(lastStart.Add(c.Every+jitter(c.Source, c.Project, c.Every)))
}

// isStale reports whether a source that runs every interval is stale: three failed runs in a row, or a last good
// run 24 hours ago or more, or twice its interval ago when that is longer, so a daily source is not stale while its
// next run is merely not due yet.
func isStale(st core.SourceState, now time.Time, every time.Duration) bool {
	return st.Failures >= staleFailures || (!st.LastOKAt.IsZero() && now.Sub(st.LastOKAt) >= max(staleAfter, 2*every))
}

// notRunnable reports whether the job leaves a source out though nothing skips it: a source that is not built in
// and not a file.
func notRunnable(in SourceInfo) bool { return !in.BuiltIn && in.Kind != "file" }

// candidates are the sources a round considers, from Sources: each that is not skipped, except seed (it has its
// own job) and a source that is not built in and not a file, server sources first by name, then vendors once
// per project by name.
func candidates(infos []SourceInfo, projects []string) []candidate {
	var server, vendors []candidate
	for _, in := range infos {
		if in.Skipped != "" || in.Name == "seed" || notRunnable(in) {
			continue
		}
		every := time.Duration(cmp.Or(max(in.EverySeconds, 0), defaultEvery)) * time.Second
		if in.Name == "vendors" {
			for _, p := range projects {
				vendors = append(vendors, candidate{Source: in.Name, Project: p, Every: every})
			}
			continue
		}
		server = append(server, candidate{Source: in.Name, Every: every})
	}
	slices.SortFunc(server, func(a, b candidate) int { return cmp.Compare(a.Source, b.Source) })
	slices.SortFunc(vendors, func(a, b candidate) int { return cmp.Compare(a.Project, b.Project) })
	return append(server, vendors...)
}

// FetchDue runs every source that is due, one after the other, then sends catalog.stale where a source
// went stale. prober is handed to each run (the planner's gate 70 uses it). It returns ctx's error when
// ctx ends, and nil otherwise: a source's failure is the source's, logged and kept on its state.
func (s *Service) FetchDue(ctx context.Context, prober core.Prober) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	admin, err := s.AdminProject(ctx)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) && s.cfg.CatalogAdminProject == "" {
			s.log.Debug("catalog.fetch: no project exists yet, nothing to fetch")
			return ctx.Err()
		}
		return s.roundFailed(ctx, "the catalog admin project is not known", err)
	}
	infos, err := s.Sources(ctx, admin)
	if err != nil {
		return s.roundFailed(ctx, "the sources were not read", err)
	}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return s.roundFailed(ctx, "the projects were not listed", err)
	}
	var odd []string
	for _, in := range infos {
		if in.Skipped == "" && notRunnable(in) {
			odd = append(odd, in.Name)
		}
	}
	if len(odd) > 0 {
		s.log.Debug("catalog.fetch skips sources that are neither built in nor files", "sources", odd)
	}
	cands := candidates(infos, projects)
	ran := 0
	for _, c := range cands {
		if err := ctx.Err(); err != nil {
			return err
		}
		last, err := s.lastStart(ctx, c)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.log.Warn("catalog.fetch: the last run was not read; the source waits for the next round",
				"source", c.Source, "project", c.Project, "err", err)
			continue
		}
		if !isDue(s.clock.Now(), last, c) {
			continue
		}
		_, err = s.Run(ctx, c.Source, c.Project, RunOptions{Prober: prober})
		switch {
		case errors.Is(err, ErrRunning):
			s.log.Debug("catalog.fetch: another process runs the source; it waits for the next round",
				"source", c.Source, "project", c.Project)
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			s.log.Warn("catalog.fetch: the source did not run", "source", c.Source, "project", c.Project, "err", err)
		default:
			ran++
		}
	}
	for _, c := range cands {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.sendStale(ctx, c, admin)
	}
	s.log.Debug("catalog.fetch round", "candidates", len(cands), "ran", ran)
	return ctx.Err()
}

// roundFailed logs why a round stopped before any source ran, and answers ctx's error, or nil.
func (s *Service) roundFailed(ctx context.Context, what string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.log.Warn("catalog.fetch: round skipped: "+what, "err", err)
	return nil
}

// lastStart is when c's newest run that is not a dry run started; zero when it has none in its newest runs.
// A run still running counts, so a long run is not started twice.
func (s *Service) lastStart(ctx context.Context, c candidate) (time.Time, error) {
	runs, err := s.store.ListRuns(ctx, c.Source, c.Project, 0, lastStartRuns)
	if err != nil {
		return time.Time{}, err
	}
	for _, r := range runs {
		if r.Project == c.Project && r.Status != "dry_run" {
			return r.StartedAt, nil
		}
	}
	return time.Time{}, nil
}

// sendStale sends one catalog.stale notice when c is stale and has none for this episode: none since its last
// good run, or none at all when it never had one. A server source's notice goes to the catalog admin project,
// a project's vendors' to that project. A failure is logged.
func (s *Service) sendStale(ctx context.Context, c candidate, admin string) {
	state, to := c.Source, admin
	if c.Project != "" {
		state, to = "vendors:"+c.Project, c.Project
	}
	st, err := s.store.GetSourceState(ctx, state)
	if err != nil {
		s.log.Warn("catalog.fetch: source state not read; no stale check", "source", c.Source, "project", c.Project, "err", err)
		return
	}
	if !isStale(st, s.clock.Now(), c.Every) {
		return
	}
	n := staleNotice(c.Source, c.Project, to, st)
	sent, err := s.store.ListNotices(ctx, core.NoticeQuery{Project: to, Type: n.Type, Since: st.LastOKAt, Limit: staleNotices})
	if err != nil {
		s.log.Warn("catalog.fetch: notices not read; no catalog.stale sent", "source", c.Source, "project", c.Project, "err", err)
		return
	}
	if slices.ContainsFunc(sent, func(old core.Notice) bool { return old.Subject == n.Subject }) {
		return
	}
	if _, err := s.Notify(ctx, n); err != nil {
		s.log.Warn("catalog.stale notice not stored", "source", c.Source, "project", c.Project, "err", err)
	}
}
