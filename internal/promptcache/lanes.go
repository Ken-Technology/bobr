// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Lanes is the cache's core.CachePredictor: it predicts a run's vendor prompt-cache share per lane.
//
// It fingerprints the requests under the plan in force and simulates the run in sim's schedule mode on
// one vendor per lane, the one the run would try first in that lane: sync with the operation's recorded
// concurrency and latency, flex with the latency doubled, and batch as the sync run with its reads scaled
// by the batch vendor's learned factor. It never calls a vendor and writes nothing. The requests are
// fingerprinted and dropped: never stored, never logged.
type Lanes struct {
	st  core.Store
	reg interface {
		Snapshot(project string) (*core.Snapshot, error)
	}
	chain Chain
	clock core.Clock
	log   *slog.Logger

	mu      sync.Mutex
	timings map[[2]string]laneKept[laneTimes]            // by project, operation
	factors map[[2]string]laneKept[laneFactor]           // by project, vendor
	ratios  map[string]laneKept[[]core.PromptTokenRatio] // by project
	fits    map[string]laneKept[[]core.CacheCalibration] // by project
}

var _ core.CachePredictor = (*Lanes)(nil)

const (
	laneMaxRequests    = 10000
	laneMaxSlots       = 256
	laneDefaultLatency = 2000 * time.Millisecond
	laneTimingWindow   = 7 * 24 * time.Hour  // the ledger a run's timing and tokens per byte come from
	laneTimingKeep     = 10 * time.Minute    // how long a timing, the tokens per byte and the fits are kept
	laneFactorWindow   = 30 * 24 * time.Hour // the ledger a batch factor comes from
	laneFactorKeep     = time.Hour           // how long a batch factor is kept
	laneFactorMinRows  = 200                 // batch rows needed before the factor is learned
	laneDefaultFactor  = 0.5
	lanePage           = 500 // one ledger page, the newest
	laneNoFingerprint  = "none of the requests could be fingerprinted: is cache.predict off for this operation, or is fingerprinting not on this server yet?"
)

// laneKept is a value kept in memory since at.
type laneKept[T any] struct {
	at time.Time
	v  T
}

// laneTimes is how a run's calls go: in flight at once, and each call's latency and first byte.
type laneTimes struct {
	slots              int
	latency, firstByte time.Duration
}

// laneFactor is a batch vendor's achieved read share over its modeled one, and whether it is the default.
type laneFactor struct {
	factor   float64
	estimate bool
}

// laneTokens is what one simulated run read and wrote, each summed over the calls and rounded once.
type laneTokens struct{ read, write int64 }

// NewLanes builds the predictor. reg is the registry (p.Registry in wire.go); chain is the cache
// planner, whose Fingerprint, Source and Apply steps it uses.
func NewLanes(st core.Store, reg interface {
	Snapshot(project string) (*core.Snapshot, error)
}, chain Chain, clock core.Clock, log *slog.Logger) *Lanes {
	if chain.Fingerprint == nil {
		chain.Fingerprint = NoFingerprint{}
	}
	if chain.Source == nil {
		chain.Source = NoSource{}
	}
	if chain.Apply == nil {
		chain.Apply = NoApply{}
	}
	return &Lanes{st: st, reg: reg, chain: chain, clock: clock, log: log,
		timings: map[[2]string]laneKept[laneTimes]{}, factors: map[[2]string]laneKept[laneFactor]{},
		ratios: map[string]laneKept[[]core.PromptTokenRatio]{}, fits: map[string]laneKept[[]core.CacheCalibration]{}}
}

// Predict answers one LanePrediction per lane asked, in the order asked. Bad input is an error
// wrapping core.ErrInvalid; an unknown operation or variant, the resolver's error.
func (l *Lanes) Predict(ctx context.Context, in core.CachePredictInput) ([]core.LanePrediction, error) {
	if err := laneValidate(in); err != nil {
		return nil, err
	}
	snap, err := l.reg.Snapshot(in.Project)
	if err != nil {
		return nil, err
	}
	rs, err := registry.ResolveFrom(snap, core.ResolveInput{Project: in.Project, Operation: in.Operation,
		Variant: in.Variant, Fallback: in.Variant == ""})
	// The resolver runs an operation it does not know on the project's defaults; a prediction needs a real one.
	// The resolver's own refusals of the name come first: not an operation name (invalid), or an operation
	// stored in a form this server cannot read (unreadable).
	if _, ok := snap.Operations[in.Operation]; !ok && core.ValidName(in.Operation) && !errors.Is(err, core.ErrUnreadable) {
		return nil, core.Errorf(core.ErrNotFound, "operation %s does not exist", in.Operation)
	}
	if err != nil {
		return nil, err
	}
	fps, long := l.laneFingerprints(ctx, in, rs)
	if len(fps) == 0 {
		return nil, core.Errorf(core.ErrInvalid, laneNoFingerprint)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	syncRV, err := laneVendor(snap, rs, core.LaneSync)
	if err != nil {
		return nil, err
	}
	tpb := l.laneTokensPerByte(ctx, in.Project, in.Operation, syncRV.VendorModel)
	var prompt int64
	for _, fp := range fps {
		prompt += int64(math.Round(float64(fp.PromptBytes) * tpb))
	}
	fits, err := laneRead(l, l.fits, in.Project, laneTimingKeep, func(time.Time) ([]core.CacheCalibration, error) {
		return l.st.ListCacheCalibrations(ctx, in.Project)
	})
	if err != nil {
		fits = nil // task 17 not built yet, or no fit: one replica, always sticky
	}
	timing := l.laneTiming(ctx, in.Project, in.Operation)
	hold := rs.Settings.Cache.Hold()
	run := func(rv core.RouteVendor, t laneTimes) (laneTokens, error) {
		return laneSimulate(fps, tpb, rv, snap.Vendors[rv.Vendor].Adapter, fits, t, hold)
	}
	var syncTok *laneTokens // the sync run, which batch reuses
	syncRun := func() (laneTokens, error) {
		if syncTok == nil {
			tok, err := run(syncRV, timing)
			if err != nil {
				return laneTokens{}, err
			}
			syncTok = &tok
		}
		return *syncTok, nil
	}

	out := make([]core.LanePrediction, 0, len(in.Lanes))
	for _, lane := range in.Lanes {
		rv, err := laneVendor(snap, rs, lane)
		if err != nil {
			return nil, err
		}
		row := core.LanePrediction{Lane: lane, Calls: len(fps), PromptTokens: prompt}
		var tok laneTokens
		switch lane {
		case core.LaneSync:
			tok, err = syncRun()
		case core.LaneFlex:
			tok, err = run(rv, laneTimes{slots: timing.slots, latency: 2 * timing.latency, firstByte: 2 * timing.firstByte})
		case core.LaneBatch:
			tok, err = syncRun()
			f := l.laneBatchFactor(ctx, in.Project, rv.Vendor)
			tok.read = int64(math.Round(float64(tok.read) * f.factor))
			row.Estimate = f.estimate
		}
		if err != nil {
			return nil, err
		}
		row.ReadTokens, row.WriteTokens = tok.read, tok.write
		if prompt > 0 {
			row.ReadShare, row.WriteShare = float64(tok.read)/float64(prompt), float64(tok.write)/float64(prompt)
		}
		if p := lanePrice(rs, rv, lane); p != nil {
			cost := laneCost(*p, prompt, tok.read, tok.write, long)
			row.InputCostUSD = &cost
		}
		out = append(out, row)
	}
	// A deadline or a caller gone during the ledger reads would leave the defaults in the rows: answer it instead.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.log.Debug("cache predict", "project", in.Project, "operation", in.Operation, "variant", rs.Variant,
		"lanes", in.Lanes, "requests", len(in.Requests), "calls", len(fps), "slots", timing.slots,
		"latency_ms", timing.latency.Milliseconds())
	return out, nil
}

// laneValidate checks a prediction's input, in the order the errors are listed.
func laneValidate(in core.CachePredictInput) error {
	if in.Operation == "" {
		return core.Errorf(core.ErrInvalid, "operation is required")
	}
	if n := len(in.Requests); n < 1 || n > laneMaxRequests {
		return core.Errorf(core.ErrInvalid, "requests: give 1 to %d, got %d", laneMaxRequests, n)
	}
	for i, r := range in.Requests {
		if r == nil {
			return core.Errorf(core.ErrInvalid, "requests[%d] is empty", i)
		}
	}
	if n := len(in.Lanes); n < 1 || n > 3 {
		return core.Errorf(core.ErrInvalid, "lanes: give 1 to 3 of sync, flex, batch")
	}
	for _, lane := range in.Lanes {
		switch lane {
		case core.LaneSync, core.LaneFlex, core.LaneBatch:
		default:
			return core.Errorf(core.ErrInvalid, "lanes: %q is not sync, flex or batch", lane)
		}
	}
	for i, lane := range in.Lanes {
		if slices.Contains(in.Lanes[:i], lane) {
			return core.Errorf(core.ErrInvalid, "lanes: %s is listed twice", lane)
		}
	}
	return nil
}

// laneFingerprints fingerprints each request under the plan in force: when the plan source has a plan,
// it is applied to a copy of the request, which is fingerprinted again when the applier applied it. A
// request whose fingerprint is nil is left out. long reports whether an applied plan writes at the long
// lifetime.
func (l *Lanes) laneFingerprints(ctx context.Context, in core.CachePredictInput, rs *core.Resolved) (fps []*core.Fingerprint, long bool) {
	rec, hasPlan := l.chain.Source.Plan(in.Project, in.Operation, rs.Variant)
	applied := false
	fps = make([]*core.Fingerprint, 0, len(in.Requests))
	for i, req := range in.Requests {
		pin := core.PlanInput{CallID: "predict-" + strconv.Itoa(i+1), Project: in.Project, Resolved: rs}
		fp := l.chain.Fingerprint.Fingerprint(ctx, pin, req)
		if hasPlan {
			c, plan := *req, rec
			if l.chain.Apply.Apply(ctx, pin, &plan, fp, &c, &core.RouteHints{}) > 0 {
				applied = true
				fp = l.chain.Fingerprint.Fingerprint(ctx, pin, &c)
			}
		}
		if fp != nil {
			fps = append(fps, fp)
		}
	}
	return fps, applied && rec.Plan.TTL == core.CacheTTLLong
}

// laneVendor is the entry a lane's run is predicted on, the one the run would try first in that lane: for sync
// the first entry of the effective route; for flex and batch the first entry of that lane in the model's full
// route or, when the operation sets a vendor order (rs.Settings.Vendors), that lane's entry of the first vendor
// of the order that has one, as the batch lanes route; else the sync one.
func laneVendor(snap *core.Snapshot, rs *core.Resolved, lane string) (core.RouteVendor, error) {
	if len(rs.Model.Route) == 0 || len(rs.Model.Route[0].Vendors) == 0 {
		return core.RouteVendor{}, core.Errorf(core.ErrInvalid, "model %s has no sync route entry", rs.ModelName)
	}
	syncRV := rs.Model.Route[0].Vendors[0]
	if lane == core.LaneSync {
		return syncRV, nil
	}
	order := rs.Settings.Vendors
	if len(order) == 0 {
		order = []string{""} // any vendor
	}
	for _, name := range order {
		for _, tier := range snap.Models[rs.ModelName].Route {
			for _, rv := range tier.Vendors {
				if rv.LaneOf() == lane && (name == "" || rv.Vendor == name) {
					return rv, nil
				}
			}
		}
	}
	return syncRV, nil
}

// lanePrice is the price of a lane's entry: for sync its own price, else the model's; for flex and batch its
// own price only. A price whose Input is 0 is no price: nil.
func lanePrice(rs *core.Resolved, rv core.RouteVendor, lane string) *core.Price {
	p := rv.Price
	if p == nil && lane == core.LaneSync {
		p = &rs.Model.Price
	}
	if p == nil || p.Input == 0 {
		return nil
	}
	return p
}

// laneCost is the input cost in USD: the uncached tokens at Input, the read ones at CacheRead (Input when 0),
// and the written ones at CacheWrite (Input when 0), or at CacheWriteLong (CacheWrite when 0) when long.
func laneCost(p core.Price, prompt, read, write int64, long bool) float64 {
	uncached := max(0, prompt-read-write)
	readRate := laneOr(p.CacheRead, p.Input)
	writeRate := laneOr(p.CacheWrite, p.Input)
	if long {
		writeRate = laneOr(p.CacheWriteLong, writeRate)
	}
	return (float64(uncached)*p.Input + float64(read)*readRate + float64(write)*writeRate) / 1e6
}

// laneOr is rate, else fallback when rate is 0.
func laneOr(rate, fallback float64) float64 {
	if rate != 0 {
		return rate
	}
	return fallback
}

// laneTokensPerByte is the operation's prompt tokens over its fingerprinted bytes on vendorModel (the vendor's
// own id, which the ledger keys the ratios by) in the last 7 days, else sim.DefaultTokensPerByte. The
// project's ratios read from the ledger are kept for 10 minutes.
func (l *Lanes) laneTokensPerByte(ctx context.Context, project, operation, vendorModel string) float64 {
	ratios, err := laneRead(l, l.ratios, project, laneTimingKeep, func(now time.Time) ([]core.PromptTokenRatio, error) {
		return l.st.PromptTokenRatios(ctx, project, now.Add(-laneTimingWindow))
	})
	if err != nil {
		return sim.DefaultTokensPerByte
	}
	for _, r := range ratios {
		if r.Operation == operation && r.Model == vendorModel && r.PromptBytes > 0 && r.PromptTokens > 0 {
			return float64(r.PromptTokens) / float64(r.PromptBytes)
		}
	}
	return sim.DefaultTokensPerByte
}

// laneFit is the fitted replicas and stickiness of rv's vendor and vendor model, else 1 and 1.
func laneFit(fits []core.CacheCalibration, rv core.RouteVendor) (replicas int, stickiness float64) {
	for _, c := range fits {
		if c.Vendor == rv.Vendor && c.VendorModel == rv.VendorModel {
			stickiness = c.Stickiness
			if !(stickiness >= 0) { // NaN or below 0
				stickiness = 1
			}
			return max(c.Replicas, 1), min(stickiness, 1)
		}
	}
	return 1, 1
}

// laneSimulate runs the calls of fps in order in sim's schedule mode on rv, with t's timing and hold as the
// warm-first hold when above 0.
func laneSimulate(fps []*core.Fingerprint, tpb float64, rv core.RouteVendor, adapter string, fits []core.CacheCalibration,
	t laneTimes, hold time.Duration) (laneTokens, error) {
	calls := make([]sim.Call, len(fps))
	for i, fp := range fps {
		calls[i] = sim.Call{ID: strconv.Itoa(i + 1), Vendor: rv.Vendor, Latency: t.latency, FirstByte: t.firstByte,
			PromptBytes: fp.PromptBytes, TokensPerByte: tpb, Marks: fp.Marks, Breakpoints: fp.Breakpoints,
			Signature: fp.Signature, Affinity: fp.Affinity}
	}
	replicas, stickiness := laneFit(fits, rv)
	res, err := sim.Run(sim.Input{
		Calls:   calls,
		Vendors: map[string]sim.Vendor{rv.Vendor: {Adapter: adapter, Rules: rv.CacheRules(adapter), Replicas: replicas, Stickiness: stickiness}},
		Options: sim.Options{Mode: sim.ModeSchedule, Slots: t.slots, WarmFirst: hold > 0, Hold: hold},
	})
	if err != nil {
		return laneTokens{}, fmt.Errorf("cache predict: %w", err)
	}
	return laneTokens{read: int64(math.Round(res.ReadTokens)), write: int64(math.Round(res.WriteTokens + res.WriteLongTokens))}, nil
}

// laneTiming is how the operation's sync calls ran in the last 7 days, from the newest page of its ok sync
// rows: the median latency and first byte, and the 95th percentile of the calls in flight at each call's
// start. No rows, or an error: 1 slot and 2,000 ms, no first byte. A timing read from the ledger is kept for
// 10 minutes.
func (l *Lanes) laneTiming(ctx context.Context, project, operation string) laneTimes {
	t, err := laneRead(l, l.timings, [2]string{project, operation}, laneTimingKeep, func(now time.Time) (laneTimes, error) {
		rows, _, err := l.st.ListCalls(ctx, project, core.CallFilter{Operation: operation, Lane: core.LaneSync, Status: "ok",
			Since: now.Add(-laneTimingWindow), Until: now, Limit: lanePage})
		if err != nil {
			return laneTimes{}, err
		}
		return laneTimingOf(rows), nil
	})
	if err != nil {
		return laneTimes{slots: 1, latency: laneDefaultLatency}
	}
	return t
}

// laneTimingOf is the timing of rows; see laneTiming.
func laneTimingOf(rows []core.CallRow) laneTimes {
	if len(rows) == 0 {
		return laneTimes{slots: 1, latency: laneDefaultLatency}
	}
	lat := make([]int64, 0, len(rows))
	var ttft []int64
	for _, r := range rows {
		lat = append(lat, r.LatencyMS)
		if r.TTFTMS > 0 {
			ttft = append(ttft, r.TTFTMS)
		}
	}
	counts := make([]int, len(rows))
	for i, r := range rows {
		for j, o := range rows {
			if j == i || !o.StartedAt.After(r.StartedAt) && o.StartedAt.Add(time.Duration(o.LatencyMS)*time.Millisecond).After(r.StartedAt) {
				counts[i]++
			}
		}
	}
	slices.Sort(counts)
	p95 := counts[int(math.Ceil(0.95*float64(len(counts))))-1]
	return laneTimes{slots: min(max(p95, 1), laneMaxSlots), latency: time.Duration(laneMedian(lat)) * time.Millisecond,
		firstByte: time.Duration(laneMedian(ttft)) * time.Millisecond}
}

// laneMedian is the median of v, 0 when v is empty. It sorts v.
func laneMedian(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	slices.Sort(v)
	n := len(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}

// laneBatchFactor is how the vendor's batch rows of the last 30 days read from its prompt cache against its
// sync rows: the read share of the newest page of its ok batch rows over that of its ok sync rows, cut to 0
// to 1. Fewer than 200 batch rows, a sync share of 0, or an error: 0.5, an estimate. A factor read from the
// ledger is kept for an hour.
func (l *Lanes) laneBatchFactor(ctx context.Context, project, vendor string) laneFactor {
	def := laneFactor{factor: laneDefaultFactor, estimate: true}
	f, err := laneRead(l, l.factors, [2]string{project, vendor}, laneFactorKeep, func(now time.Time) (laneFactor, error) {
		page := func(lane string) ([]core.CallRow, error) {
			rows, _, err := l.st.ListCalls(ctx, project, core.CallFilter{Vendor: vendor, Lane: lane, Status: "ok",
				Since: now.Add(-laneFactorWindow), Until: now, Limit: lanePage})
			return rows, err
		}
		batch, err := page(core.LaneBatch)
		if err != nil || len(batch) < laneFactorMinRows {
			return def, err
		}
		syncRows, err := page(core.LaneSync)
		if err != nil {
			return def, err
		}
		if s := laneReadShare(syncRows); s > 0 {
			return laneFactor{factor: min(max(laneReadShare(batch)/s, 0), 1)}, nil
		}
		return def, nil
	})
	if err != nil {
		return def
	}
	return f
}

// laneRead is m's value at key when it was read less than keep ago on the clock, else what read answers, which
// is kept when it answers no error.
func laneRead[K comparable, T any](l *Lanes, m map[K]laneKept[T], key K, keep time.Duration, read func(now time.Time) (T, error)) (T, error) {
	now := l.clock.Now()
	l.mu.Lock()
	kept, ok := m[key]
	l.mu.Unlock()
	if ok && !now.Before(kept.at) && now.Sub(kept.at) < keep {
		return kept.v, nil
	}
	v, err := read(now)
	if err != nil {
		var zero T
		return zero, err
	}
	l.mu.Lock()
	m[key] = laneKept[T]{at: now, v: v}
	l.mu.Unlock()
	return v, nil
}

// laneReadShare is the rows' cache read tokens over their prompt tokens, 0 when they have none.
func laneReadShare(rows []core.CallRow) float64 {
	var read, prompt int64
	for _, r := range rows {
		u := r.Usage
		read += u.CacheReadTokens
		prompt += u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens
	}
	if prompt <= 0 {
		return 0
	}
	return float64(read) / float64(prompt)
}
