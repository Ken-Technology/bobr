// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Cache reads per lane: how much of a job's input each lane reads from the vendor's prompt cache, as the cache
// predictor (Parts.CachePredictor) sees it, folded into the plan targets' input price. Sync calls run close together
// and share the cache well, flex calls run slower, and a vendor batch reads it best-effort, so the cheapest lane on
// list price is not always the cheapest one. Only the plan's estimate changes: a row is billed what its vendor's
// usage says, priced by the normal pricer.

// cacheLanes folds the cache predictor's read and write shares per lane into the plan targets' input price.
var cacheLanes = &laneCache{ttl: 5 * time.Minute, sample: 100, timeout: 2 * time.Second}

// laneCacheMax is the most predictions a laneCache keeps; storing one more drops the oldest.
const laneCacheMax = 1000

// laneCache keeps each job and variant's prediction, or its failure, for ttl, so the predictor is asked at most once
// per ttl per job and variant.
type laneCache struct {
	mu      sync.Mutex
	entries map[laneCacheKey]laneCacheEntry
	ttl     time.Duration // how long a prediction or a failure is kept
	sample  int           // the most rows a prediction reads
	timeout time.Duration // the longest the sample read and the prediction may take together
}

// laneCacheKey is a job id and a variant.
type laneCacheKey struct{ job, variant string }

// laneCacheEntry is one kept prediction: the shares of each lane the predictor answered, the lanes it was asked for, and
// when. A failed one, and one with no request to predict on, has no shares.
type laneCacheEntry struct {
	at     time.Time
	lanes  []string
	shares map[string]laneShare
	failed bool
}

// laneShare is one lane's predicted read and write shares of the input tokens.
type laneShare struct{ read, write float64 }

// apply answers targets with each one's input price after the cache reads and writes predicted for its lane, as a
// new slice: neither targets nor the prices they were copied from change. With no predictor, no stored job (a
// plan preview), no prediction for a lane, an error or a timeout, a target keeps its price.
func (c *laneCache) apply(ctx context.Context, t *Tick, job *core.BatchJob, variant string, targets []core.PlanTarget) []core.PlanTarget {
	pred := t.Parts.CachePredictor
	if pred == nil || len(targets) == 0 || job.ID == "" {
		return targets
	}
	var lanes []string // in target order: batch, flex, sync
	for _, tg := range targets {
		if !slices.Contains(lanes, tg.Key.Lane) {
			lanes = append(lanes, tg.Key.Lane)
		}
	}
	key, now := laneCacheKey{job.ID, variant}, t.clock().Now()
	e, ok := c.get(key, now)
	if !ok || !e.failed && !containsAll(e.lanes, lanes) {
		if ok { // a later group of the job uses a lane the kept prediction was not asked for: ask for every lane
			for _, lane := range lanes {
				if !slices.Contains(e.lanes, lane) {
					e.lanes = append(slices.Clip(e.lanes), lane)
				}
			}
			lanes = e.lanes
		}
		if e, ok = c.predict(ctx, t, pred, job, variant, lanes, now); !ok {
			return targets
		}
		c.put(key, e)
	}
	out := slices.Clone(targets)
	for i := range out {
		if s, ok := e.shares[out[i].Key.Lane]; ok {
			out[i].Price = foldShares(out[i].Price, s.read, s.write)
		}
	}
	return out
}

// predict reads the job's sample and asks the predictor for lanes, within c.timeout. An error, a timeout or a panic
// is a failed entry, logged at Warn with the job, the operation and the error, never request text. ok is false when
// ctx itself ended (the server stops): nothing is kept then.
func (c *laneCache) predict(ctx context.Context, t *Tick, pred core.CachePredictor, job *core.BatchJob, variant string,
	lanes []string, now time.Time) (e laneCacheEntry, ok bool) {
	e = laneCacheEntry{at: now, lanes: lanes}
	pctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	reqs, err := c.requests(pctx, t, job)
	if err == nil && len(reqs) == 0 {
		return e, true // nothing to predict on: the estimate counts no cache reads
	}
	var rows []core.LanePrediction
	if err == nil {
		rows, err = safePredict(pctx, pred, core.CachePredictInput{Project: job.Project, Operation: job.Operation,
			Variant: variant, Requests: reqs, Lanes: lanes})
	}
	if ctx.Err() != nil {
		return e, false
	}
	if err != nil {
		t.log().Warn("batch: the cache predictor failed; the plan counts no cache reads for this job and variant for now",
			"job", job.ID, "operation", job.Operation, "variant", variant, "err", err)
		e.failed = true
		return e, true
	}
	e.shares = map[string]laneShare{}
	for _, p := range rows {
		if slices.Contains(lanes, p.Lane) {
			e.shares[p.Lane] = laneShare{p.ReadShare, p.WriteShare}
		}
	}
	return e, true
}

// safePredict asks pred, answering a panic as an error. The panic value is never logged: it might hold text.
func safePredict(ctx context.Context, pred core.CachePredictor, in core.CachePredictInput) (rows []core.LanePrediction, err error) {
	defer func() {
		if recover() != nil {
			rows, err = nil, errors.New("the cache predictor panicked")
		}
	}()
	return pred.Predict(ctx, in)
}

// requests are the chat requests of the job's first c.sample rows that still hold their text, in seq order. A row
// that does not open, or holds an embedding, is left out.
func (c *laneCache) requests(ctx context.Context, t *Tick, job *core.BatchJob) ([]*core.Request, error) {
	rows, err := t.store().SampleRequests(ctx, job.Project, job.ID, c.sample)
	if err != nil {
		return nil, err
	}
	var out []*core.Request
	for _, r := range rows {
		if text, err := t.Env.OpenText(job.ID, r.ID, r.Request); err == nil && text.Request != nil {
			out = append(out, text.Request)
		}
	}
	return out, nil
}

// get is the entry of k when it is younger than c.ttl at now.
func (c *laneCache) get(k laneCacheKey, now time.Time) (laneCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if !ok || now.Sub(e.at) >= c.ttl {
		return laneCacheEntry{}, false
	}
	return e, true
}

// put keeps e under k. Entries older than c.ttl go first, then the oldest while laneCacheMax are kept.
func (c *laneCache) put(k laneCacheKey, e laneCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[laneCacheKey]laneCacheEntry{}
	}
	delete(c.entries, k)
	for key, old := range c.entries {
		if e.at.Sub(old.at) >= c.ttl {
			delete(c.entries, key)
		}
	}
	for len(c.entries) >= laneCacheMax {
		var oldest laneCacheKey
		first := true
		for key, old := range c.entries {
			if first || old.at.Before(c.entries[oldest].at) {
				oldest, first = key, false
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[k] = e
}

// containsAll reports whether have holds every lane of want.
func containsAll(have, want []string) bool {
	for _, lane := range want {
		if !slices.Contains(have, lane) {
			return false
		}
	}
	return true
}

// foldShares is the price rule: the input price after reads at r and writes at w.
// Input becomes (1 - r - w) x Input + r x read + w x write, where read is CacheRead (Input when 0) and write is
// CacheWrite (Input when 0); r and w are clamped to 0..1 and w is cut so that r + w <= 1. The result is rounded to
// 9 decimals; with no reads and no writes the price is answered as it is. No other field changes.
func foldShares(p core.Price, r, w float64) core.Price {
	r = unitShare(r)
	w = min(unitShare(w), 1-r)
	if r == 0 && w == 0 {
		return p
	}
	read, write := cmp.Or(p.CacheRead, p.Input), cmp.Or(p.CacheWrite, p.Input)
	p.Input = math.Round(((1-r-w)*p.Input+r*read+w*write)*1e9) / 1e9
	return p
}

// unitShare is x clamped to 0..1; NaN is 0.
func unitShare(x float64) float64 {
	if !(x > 0) {
		return 0
	}
	return min(x, 1)
}
