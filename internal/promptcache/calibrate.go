// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Calibration (cache spec 4.4): how many replicas keep separate caches at a vendor model, and how often a keyed
// call reaches the replica that holds its cache, fitted by replaying recorded calls through the simulator.

const (
	calibrateMinCalls  = 500                 // a vendor model with fewer calls in the window gets no fit
	calibrateMaxCalls  = 5000                // the newest calls of a vendor model a fit replays
	calibrateBudget    = 10 * time.Second    // per vendor model
	calibrateWindow    = 7 * 24 * time.Hour  // the default window, and the job's
	calibrateMaxWindow = 31 * 24 * time.Hour // the longest window
)

// calibrateReplicas is the replica counts searched, fewest first: on a tie the fewer replicas stay.
var calibrateReplicas = []int{1, 2, 4, 8, 16, 32}

// calibrateStickiness is the stickiness searched when a vendor model has keyed calls, highest first: on a
// tie the higher stays.
var calibrateStickiness = []float64{1, 0.8, 0.5, 0}

// Calibrator fits vendor models' replicas and stickiness. It is core.CacheCalibrator.
type Calibrator struct {
	store core.Store
	reg   interface {
		Snapshot(project string) (*core.Snapshot, error)
	}
	clock  core.Clock
	log    *slog.Logger
	budget time.Duration // per vendor model; calibrateBudget
}

var _ core.CacheCalibrator = (*Calibrator)(nil)

// NewCalibrator builds it. reg is the registry (p.Registry in wire.go).
func NewCalibrator(st core.Store, reg interface {
	Snapshot(project string) (*core.Snapshot, error)
}, clock core.Clock, log *slog.Logger) *Calibrator {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Calibrator{store: st, reg: reg, clock: clock, log: log, budget: calibrateBudget}
}

// List is the newest fit per vendor and vendor model of the project, sorted by vendor and vendor model.
func (c *Calibrator) List(ctx context.Context, project string) ([]core.CacheCalibration, error) {
	fits, err := c.store.ListCacheCalibrations(ctx, project)
	if err != nil {
		return nil, err
	}
	if fits == nil {
		fits = []core.CacheCalibration{}
	}
	return fits, nil
}

// calibrateGroupKey is one vendor model.
type calibrateGroupKey struct{ vendor, model string }

// Calibrate fits every vendor model of the project (or of in.Vendor) with at least 500 calls in the window, and
// stores each fit unless in.DryRun. The window defaults to the 7 days before now and is at most 31 days. A
// vendor model that fails or runs past 10 seconds is logged and left out, and its last fit stays. The result
// is sorted by vendor and vendor model; [] when no vendor model has a fit.
func (c *Calibrator) Calibrate(ctx context.Context, in core.CacheCalibrateInput) ([]core.CacheCalibration, error) {
	now := c.clock.Now().UTC()
	if in.Until.IsZero() {
		in.Until = now
	}
	if in.Since.IsZero() {
		in.Since = in.Until.Add(-calibrateWindow)
	}
	in.Since, in.Until = in.Since.UTC(), in.Until.UTC()
	switch {
	case !in.Until.After(in.Since):
		return nil, core.Errorf(core.ErrInvalid, "until must be after since")
	case in.Until.Sub(in.Since) > calibrateMaxWindow:
		return nil, core.Errorf(core.ErrInvalid, "the window is at most 31 days")
	}
	snap, err := c.reg.Snapshot(in.Project)
	if err != nil {
		return nil, err
	}
	if _, ok := snap.Vendors[in.Vendor]; in.Vendor != "" && !ok {
		return nil, core.Errorf(core.ErrInvalid, "no vendor %s in this project", in.Vendor)
	}

	groups := map[calibrateGroupKey][]core.PrefixCall{}
	for _, op := range slices.Sorted(maps.Keys(snap.Operations)) {
		calls, err := c.store.PrefixCalls(ctx, core.PrefixQuery{Project: in.Project, Operation: op, Vendor: in.Vendor,
			Since: in.Since, Until: in.Until})
		if err != nil {
			return nil, err
		}
		for _, pc := range calls {
			if pc.Status != "ok" || pc.Vendor == "" || pc.Lane == core.LaneBatch || in.Vendor != "" && pc.Vendor != in.Vendor {
				continue
			}
			k := calibrateGroupKey{pc.Vendor, pc.VendorModel}
			groups[k] = append(groups[k], pc)
		}
		// Keep memory bounded: a vendor model needs only its newest calls, and the floor is far below them.
		for k, g := range groups {
			if len(g) > 2*calibrateMaxCalls {
				groups[k] = calibrateNewest(g)
			}
		}
	}

	keys := slices.SortedFunc(maps.Keys(groups), func(a, b calibrateGroupKey) int {
		return cmp.Or(cmp.Compare(a.vendor, b.vendor), cmp.Compare(a.model, b.model))
	})
	fits := []core.CacheCalibration{}
	for _, k := range keys {
		calls := groups[k]
		if len(calls) < calibrateMinCalls {
			continue
		}
		gctx, cancel := context.WithTimeout(ctx, c.budget)
		fit, ok, err := c.calibrateGroup(gctx, snap, k.vendor, k.model, calls)
		cancel()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			c.log.Warn("cache calibrate: vendor model skipped", "project", in.Project, "vendor", k.vendor,
				"vendor_model", k.model, "calls", len(calls), "err", err)
			continue
		}
		if !ok {
			continue
		}
		fit.WindowStart, fit.WindowEnd, fit.ComputedAt = in.Since, in.Until, c.clock.Now().UTC()
		if !in.DryRun {
			if fit.ID, err = c.store.PutCacheCalibration(ctx, fit); err != nil {
				return nil, err
			}
		}
		c.log.Debug("cache calibrate: fitted", "project", in.Project, "vendor", k.vendor, "vendor_model", k.model,
			"calls", fit.Calls, "replicas", fit.Replicas, "stickiness", fit.Stickiness, "error", fit.Error, "dry_run", in.DryRun)
		fits = append(fits, fit)
	}
	return fits, nil
}

// calibrateNewest sorts calls by their attempt's start, in place, and returns the newest calibrateMaxCalls.
func calibrateNewest(calls []core.PrefixCall) []core.PrefixCall {
	slices.SortStableFunc(calls, func(a, b core.PrefixCall) int { return a.AttemptAt.Compare(b.AttemptAt) })
	if len(calls) > calibrateMaxCalls {
		calls = calls[len(calls)-calibrateMaxCalls:]
	}
	return calls
}

// calibrateOp is one operation's share of a vendor model's calls: the simulator's input, and per call the
// index of its cell (its UTC day) in cells.
type calibrateOp struct {
	calls []sim.Call
	cell  []int
}

// calibrateCell is one operation and UTC day: what the ledger says the vendor read, and the prompt tokens it
// weighs. modeled sums one run's reads and prompt tokens.
type calibrateCell struct {
	achieved, weight           float64
	modeledRead, modeledPrompt float64
}

// calibrateGroup fits one vendor model on its calls (at least calibrateMinCalls; sorted in place): the newest
// calibrateMaxCalls, each operation replayed apart under every pair of the grid. ok is false when the vendor model
// has nothing to fit: its vendor left the snapshot, its rules cache nothing, or the ledger gives none of its calls
// prompt tokens. The fit's window and time are the caller's.
func (c *Calibrator) calibrateGroup(ctx context.Context, snap *core.Snapshot, vendor, model string,
	calls []core.PrefixCall) (fit core.CacheCalibration, ok bool, err error) {
	calls = calibrateNewest(calls)
	spec, found := snap.Vendors[vendor]
	if !found {
		c.log.Debug("cache calibrate: vendor not in the registry", "project", snap.Project, "vendor", vendor, "vendor_model", model)
		return fit, false, nil
	}
	rules := calibrateRules(snap, spec.Adapter, vendor, model, calls)
	if rules.Mode == core.PromptCacheNone {
		return fit, false, nil
	}

	var ops []calibrateOp
	var cells []calibrateCell
	keyed := false
	byOp := map[string]int{}
	cellOf := map[[2]string]int{}
	for _, pc := range calls {
		keyed = keyed || pc.Affinity != 0
		i, seen := byOp[pc.Operation]
		if !seen {
			i = len(ops)
			byOp[pc.Operation] = i
			ops = append(ops, calibrateOp{})
		}
		day := pc.AttemptAt.UTC().Format(time.DateOnly)
		ci, seen := cellOf[[2]string{pc.Operation, day}]
		if !seen {
			ci = len(cells)
			cellOf[[2]string{pc.Operation, day}] = ci
			cells = append(cells, calibrateCell{})
		}
		u := pc.Usage
		prompt := float64(u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens)
		cells[ci].achieved += float64(u.CacheReadTokens)
		cells[ci].weight += prompt
		tpb := sim.DefaultTokensPerByte
		if prompt > 0 && pc.PromptBytes > 0 {
			tpb = prompt / float64(pc.PromptBytes)
		}
		ops[i].calls = append(ops[i].calls, sim.FromPrefixCall(pc, tpb))
		ops[i].cell = append(ops[i].cell, ci)
	}
	if !slices.ContainsFunc(cells, func(c calibrateCell) bool { return c.weight > 0 }) {
		// No call has prompt tokens (a vendor that reports no usage): every pair would score 0, a perfect fit
		// made of nothing. Keep the last fit instead.
		c.log.Debug("cache calibrate: no prompt tokens to fit on", "project", snap.Project, "vendor", vendor,
			"vendor_model", model, "calls", len(calls))
		return fit, false, nil
	}

	stickiness := calibrateStickiness
	if !keyed {
		// Stickiness changes only keyed calls: with none it is not searched.
		stickiness = []float64{0}
		if rules.Affinity != "" && rules.Affinity != core.AffinityNone {
			stickiness = []float64{1}
		}
	}
	best := math.Inf(1)
	for _, replicas := range calibrateReplicas {
		for _, s := range stickiness {
			e, err := calibrateError(ctx, ops, cells, vendor, sim.Vendor{Adapter: spec.Adapter, Rules: rules,
				Replicas: replicas, Stickiness: s})
			if err != nil {
				return fit, false, err
			}
			if e < best { // strictly lower: on a tie the pair searched first stays
				best = e
				fit = core.CacheCalibration{Project: snap.Project, Vendor: vendor, VendorModel: model, Replicas: replicas,
					Stickiness: s, Error: e, Calls: int64(len(calls))}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return fit, false, err // ran past its budget during the last run
	}
	return fit, true, nil
}

// calibrateError is the error of one pair: the token-weighted mean over the cells of |modeled - achieved| read
// share, each operation replayed apart. Cells whose calls the ledger gives no prompt tokens are left out; with
// none left the error is 0. It checks ctx before each run.
func calibrateError(ctx context.Context, ops []calibrateOp, cells []calibrateCell, vendor string, v sim.Vendor) (float64, error) {
	for i := range cells {
		cells[i].modeledRead, cells[i].modeledPrompt = 0, 0
	}
	for _, op := range ops {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		res, err := sim.Run(sim.Input{Calls: op.calls, Vendors: map[string]sim.Vendor{vendor: v},
			Options: sim.Options{Mode: sim.ModeReplay}})
		if err != nil {
			return 0, err
		}
		for j, cr := range res.Calls {
			cell := &cells[op.cell[j]]
			cell.modeledRead += cr.ReadTokens
			cell.modeledPrompt += cr.PromptTokens
		}
	}
	var sum, weight float64
	for _, cell := range cells {
		if cell.weight <= 0 {
			continue
		}
		modeled := 0.0
		if cell.modeledPrompt > 0 {
			modeled = cell.modeledRead / cell.modeledPrompt
		}
		sum += cell.weight * math.Abs(modeled-cell.achieved/cell.weight)
		weight += cell.weight
	}
	if weight == 0 {
		return 0, nil
	}
	return sum / weight, nil
}

// calibrateRules is the vendor's prompt-cache rules for a vendor model: those of the route vendor of the
// operation variant with the most of its calls (the first by operation and variant on a tie), resolved now; the
// first route vendor of that vendor and vendor model, else of that vendor. When the vendor is not on the route
// any more, or the variant does not resolve, the adapter's defaults.
func calibrateRules(snap *core.Snapshot, adapter, vendor, model string, calls []core.PrefixCall) core.PromptCacheRules {
	count := map[[2]string]int{}
	for _, pc := range calls {
		count[[2]string{pc.Operation, pc.Variant}]++
	}
	var top [2]string
	most := 0
	for _, k := range slices.SortedFunc(maps.Keys(count), func(a, b [2]string) int {
		return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1]))
	}) {
		if count[k] > most {
			top, most = k, count[k]
		}
	}
	res, err := registry.ResolveFrom(snap, core.ResolveInput{Project: snap.Project, Operation: top[0], Variant: top[1]})
	if err != nil {
		return *core.DefaultPromptCacheRules(adapter)
	}
	var first *core.RouteVendor
	for _, tier := range res.Model.Route {
		for i := range tier.Vendors {
			rv := &tier.Vendors[i]
			if rv.Vendor != vendor {
				continue
			}
			if rv.VendorModel == model {
				return rv.CacheRules(adapter)
			}
			if first == nil {
				first = rv
			}
		}
	}
	if first != nil {
		return first.CacheRules(adapter)
	}
	return *core.DefaultPromptCacheRules(adapter)
}

// Job is cache.calibrate: every 24 hours, in one process at a time, it fits every vendor model of every project
// over the 7 days before now and stores the fits. A project that fails is logged and the round goes on.
func (c *Calibrator) Job() api.Job {
	return api.Job{
		Name:  "cache.calibrate",
		Every: 24 * time.Hour,
		Run: func(ctx context.Context, _ *api.API) error {
			projects, err := c.store.ListProjects(ctx)
			if err != nil {
				return err
			}
			for _, p := range projects {
				now := c.clock.Now().UTC()
				fits, err := c.Calibrate(ctx, core.CacheCalibrateInput{Project: p, Since: now.Add(-calibrateWindow), Until: now})
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err != nil {
					c.log.Warn("cache calibrate: project skipped", "project", p, "err", err)
					continue
				}
				c.log.Debug("cache calibrate: project done", "project", p, "fits", len(fits))
			}
			return nil
		},
	}
}
