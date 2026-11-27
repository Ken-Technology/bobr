// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Target stats: each target's turnaround, cancel time, row failure rate, latency and flex busy rate, measured
// from its vendor batches that ended or failed and its ledger rows, or its priors until it has 10 samples. The
// Stats step serves them to the planner and the BatchTargets part to GET /admin/v1/batch/targets.

func init() {
	registerStep(func(s *Steps, d Deps) { s.Stats = newStatsStep(d) })
	registerPart(func(e *Env, p *api.BatchParts) error {
		p.Targets = targetsPart{e: e}
		return nil
	})
}

const (
	statsTTL       = 5 * time.Minute     // how long one load of a project's stats is served
	statsRetry     = 30 * time.Second    // how long the priors are served after a load failed
	statsWindow    = 30 * 24 * time.Hour // vendor batches, batch row failures and flex busy rates
	latencyWindow  = 7 * 24 * time.Hour  // sync and flex latency, and an operation's output tokens
	statsMinSample = 10                  // below it, a target's stats are its priors
)

// statsStep is the Stats step: the store's numbers, cached per (project, confidence) and per (project,
// operation).
type statsStep struct {
	store core.Store
	clock core.Clock
	log   *slog.Logger

	mu      sync.Mutex
	targets map[statsKey]*targetStats
	outputs map[outputKey]outputTokens
}

func newStatsStep(d Deps) *statsStep {
	return &statsStep{store: d.Store, clock: d.Clock, log: d.Log, targets: map[statsKey]*targetStats{}, outputs: map[outputKey]outputTokens{}}
}

type statsKey struct {
	project    string
	confidence float64
}

type outputKey struct{ project, operation string }

type vendorModel struct{ vendor, model string }

// targetStats is one load of a project's stats at one confidence; failed holds no numbers, so every
// target gets its priors.
type targetStats struct {
	at     time.Time
	failed bool
	chunks map[vendorModel]core.BatchChunkStat
	lanes  map[core.TargetKey]core.LaneStat
}

type outputTokens struct {
	at     time.Time
	failed bool
	n      int
}

// fresh says whether a load at at is still served at now: 5 minutes, or 30 seconds when it failed.
func fresh(at time.Time, failed bool, now time.Time) bool {
	ttl := statsTTL
	if failed {
		ttl = statsRetry
	}
	return now.Sub(at) < ttl
}

// Stats answers the target's measured numbers over prior: a batch target from 10 vendor batches that ended or
// failed (a failed one has no turnaround, but its rows count in the failure rate), a sync or flex target's latency
// from 10 ok rows, and a flex target's busy rate from 10 attempts.
func (s *statsStep) Stats(ctx context.Context, project string, k core.TargetKey, _ string, confidence float64, prior core.TargetStats) core.TargetStats {
	ts := s.load(ctx, project, confidence)
	st := prior
	if k.Lane == core.LaneBatch {
		c := ts.chunks[vendorModel{k.Vendor, k.VendorModel}]
		if c.Samples < statsMinSample {
			return prior
		}
		st.Source, st.Samples = sourceMeasured, c.Samples
		if c.TurnaroundSamples > 0 {
			st.TurnaroundS, st.TurnaroundP50S, st.TurnaroundP95S = c.TurnaroundS, c.TurnaroundP50S, c.TurnaroundP95S
		}
		if c.CancelSamples > 0 {
			st.CancelS = c.CancelS
		}
		if c.Attempts > 0 {
			st.RowFailRate = float64(c.Failed) / float64(c.Attempts)
		}
		return st
	}
	l := ts.lanes[k]
	if l.Samples >= statsMinSample {
		st.Source, st.Samples = sourceMeasured, l.Samples
		st.LatencyP50MS, st.LatencyP95MS = l.LatencyP50MS, l.LatencyP95MS
	}
	if k.Lane == core.LaneFlex && l.FlexAttempts >= statsMinSample {
		st.FlexBusyRate = float64(l.FlexBusy) / float64(l.FlexAttempts)
	}
	return st
}

// load is the project's stats at confidence: the cached load while fresh, else a new one. Both queries run
// outside the lock; two loads at once are harmless, the later one is kept. A load that fails logs one Warn line
// and serves the priors for 30 seconds; one that failed because ctx ended is neither logged nor kept.
func (s *statsStep) load(ctx context.Context, project string, confidence float64) *targetStats {
	now := s.clock.Now()
	key := statsKey{project, confidence}
	s.mu.Lock()
	ts := s.targets[key]
	s.mu.Unlock()
	if ts != nil && fresh(ts.at, ts.failed, now) {
		return ts
	}

	ts = &targetStats{at: now}
	chunks, err := s.store.BatchChunkStats(ctx, project, now.Add(-statsWindow), confidence)
	var lanes []core.LaneStat
	if err == nil {
		lanes, err = s.store.LaneStats(ctx, project, now.Add(-latencyWindow), now.Add(-statsWindow))
	}
	if err != nil {
		if ctx.Err() != nil {
			return &targetStats{at: now, failed: true}
		}
		s.log.Warn("batch stats: "+err.Error(), "project", project)
		ts.failed = true
	} else {
		ts.chunks = make(map[vendorModel]core.BatchChunkStat, len(chunks))
		for _, c := range chunks {
			ts.chunks[vendorModel{c.Vendor, c.VendorModel}] = c
		}
		ts.lanes = make(map[core.TargetKey]core.LaneStat, len(lanes))
		for _, l := range lanes {
			ts.lanes[core.TargetKey{Vendor: l.Vendor, VendorModel: l.VendorModel, Lane: l.Lane}] = l
		}
	}
	s.mu.Lock()
	maps.DeleteFunc(s.targets, func(_ statsKey, old *targetStats) bool { return !fresh(old.at, old.failed, now) })
	s.targets[key] = ts
	s.mu.Unlock()
	return ts
}

// OutputTokens answers the operation's median output tokens over the last 7 days, cached 5 minutes; 0 when it
// has no ok rows or the read failed (a Warn line, and no read again for 30 seconds).
func (s *statsStep) OutputTokens(ctx context.Context, project, operation string) int {
	now := s.clock.Now()
	key := outputKey{project, operation}
	s.mu.Lock()
	o, ok := s.outputs[key]
	s.mu.Unlock()
	if ok && fresh(o.at, o.failed, now) {
		return o.n
	}
	n, err := s.store.OutputTokensMedian(ctx, project, operation, now.Add(-latencyWindow))
	o = outputTokens{at: now, n: n}
	if err != nil {
		if ctx.Err() != nil {
			return 0
		}
		s.log.Warn("batch stats: "+err.Error(), "project", project, "operation", operation)
		o = outputTokens{at: now, failed: true}
	}
	s.mu.Lock()
	maps.DeleteFunc(s.outputs, func(_ outputKey, old outputTokens) bool { return !fresh(old.at, old.failed, now) })
	s.outputs[key] = o
	s.mu.Unlock()
	return o.n
}

// targetsPart answers GET /admin/v1/batch/targets.
type targetsPart struct{ e *Env }

// Targets is one view per route entry of each model of the project, in model name order and then route order,
// with its stats from the Stats step in use at confidence 0.95 over its priors. A batch entry is listed only
// when its vendor has a batch block; it shows the vendor's batches in flight and its effective max_active. An
// unknown f.Model is core.ErrNotFound; no target is an empty list.
//
// A view's Tier is the entry's tier in the model's whole route, as a person reads the route. The planner and the
// chunks number tiers within one lane's route, without the tiers that have no entry in that lane (LaneRoute), so
// the two differ when a lane is missing from a tier: in a route whose tier 0 has only sync entries, a batch entry
// of tier 1 shows tier 1 here and plans as tier 0.
func (p targetsPart) Targets(ctx context.Context, project string, f core.TargetFilter) ([]core.TargetView, error) {
	snap, err := p.e.Registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(snap.Models))
	if f.Model != "" {
		if _, ok := snap.Models[f.Model]; !ok {
			return nil, core.Errorf(core.ErrNotFound, "model %s not found", f.Model)
		}
		names = []string{f.Model}
	}
	out := []core.TargetView{}
	var inFlight map[string]int // read once, at the first batch entry
	for _, name := range names {
		for tier, tr := range snap.Models[name].Route {
			for _, rv := range tr.Vendors {
				if f.Vendor != "" && rv.Vendor != f.Vendor {
					continue
				}
				v := core.TargetView{Target: core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: rv.LaneOf()},
					Model: name, Tier: tier}
				var vb core.VendorBatch
				if v.Target.Lane == core.LaneBatch {
					vs := snap.Vendors[rv.Vendor]
					if vs.Batch == nil {
						continue
					}
					if inFlight == nil {
						if inFlight, err = p.e.Store.ActiveChunks(ctx, project); err != nil {
							return nil, err
						}
					}
					vb = vs.Batch.Effective(vs.Adapter, core.VendorBatch{})
					v.InFlight, v.MaxActive = inFlight[rv.Vendor], vb.MaxActive
				}
				v.Stats = p.e.Steps.Stats.Stats(ctx, project, v.Target, name, defaultConfidence, priorStats(v.Target.Lane, vb))
				out = append(out, v)
			}
		}
	}
	return out, nil
}
