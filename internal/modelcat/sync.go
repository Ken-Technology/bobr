// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// syncEvery is how often one source may run on request.
const syncEvery = time.Minute

// SyncResult is what a sync did: each run, and the moves and notices its after-run steps made.
type SyncResult struct {
	Runs    []core.CatalogRun `json:"runs"`
	Moves   []core.Move       `json:"moves"`
	Notices []core.Notice     `json:"notices"`
	Running []string          `json:"running"` // sources another process was running
}

// LimitedError is a sync of a source that ran less than a minute ago.
type LimitedError struct {
	Source     string
	RetryAfter time.Duration
}

func (e *LimitedError) Error() string {
	return fmt.Sprintf("catalog source %s ran less than a minute ago; try again in %ds", e.Source, retrySeconds(e.RetryAfter))
}

// RetrySeconds is RetryAfter in whole seconds, rounded up, at least 1.
func (e *LimitedError) RetrySeconds() int { return retrySeconds(e.RetryAfter) }

func retrySeconds(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}

// Sync runs sources now, one after another, for project: sources empty means every enabled source that is not
// skipped, vendors (this project's) last, so its listings match the offers the other runs wrote, and seed never
// (Seed loads it into an empty catalog). A source that ran less than a minute ago answers *LimitedError before
// anything runs, and again under the source's lock, so two syncs that both passed the first check run it once.
// A source another process runs is listed in Running; any other error ends the sync with it. The answer holds
// only project's moves and notices: a server source's after-run steps plan every project, and the server's own
// notices (catalog.guarded, catalog.stale) belong to the catalog admin project.
func (s *Service) Sync(ctx context.Context, project string, sources []string, opts RunOptions) (SyncResult, error) {
	res := SyncResult{Runs: []core.CatalogRun{}, Moves: []core.Move{}, Notices: []core.Notice{}, Running: []string{}}
	if len(sources) == 0 {
		infos, err := s.Sources(ctx, project)
		if err != nil {
			return res, err
		}
		var vendors []string
		for _, in := range infos {
			switch {
			case in.Skipped != "":
			case in.Name == "seed": // the seed loads only into an empty catalog, through Seed
			case in.Kind == "vendors":
				if project != "" {
					vendors = append(vendors, in.Name)
				}
			default:
				sources = append(sources, in.Name)
			}
		}
		sources = append(sources, vendors...)
	}
	for _, name := range sources {
		spec, _, err := s.sourceSpec(ctx, name)
		if err != nil {
			return res, err
		}
		st, err := s.store.GetSourceState(ctx, stateName(name, spec, project))
		if err != nil {
			return res, err
		}
		if err := s.limited(ctx, name, st); err != nil {
			return res, err
		}
	}
	opts.limited = true
	for _, name := range sources {
		rr, err := s.Run(ctx, name, project, opts)
		if errors.Is(err, ErrRunning) {
			res.Running = append(res.Running, name)
			continue
		}
		if rr.Run.ID != 0 {
			res.Runs = append(res.Runs, rr.Run)
			for _, m := range rr.Moves {
				if m.Project == project {
					res.Moves = append(res.Moves, m)
				}
			}
			for _, n := range rr.Notices {
				if n.Project == project {
					res.Notices = append(res.Notices, n)
				}
			}
		}
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

// limited answers *LimitedError when the source named name, whose state is st, started its last run less than a
// minute ago.
func (s *Service) limited(ctx context.Context, name string, st core.SourceState) error {
	if st.LastRun == 0 {
		return nil
	}
	last, err := s.store.GetRun(ctx, st.LastRun)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if since := s.clock.Now().Sub(last.StartedAt); since < syncEvery {
		return &LimitedError{Source: name, RetryAfter: syncEvery - since}
	}
	return nil
}
