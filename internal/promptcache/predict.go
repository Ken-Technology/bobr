// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

// Cache task 16: the prediction rows (spec 4.5), the tiers, their alerts (spec 4.11), the report and the
// job cache.predict.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/store"
)

const (
	predictDay         = 24 * time.Hour
	predictHistory     = 7 * predictDay  // the history a prediction replays, and the calls a tier counts
	predictErrorWindow = 30 * predictDay // error_30d, and the stored rows the old tier is read from
	predictMaxWindow   = 31 * predictDay // the longest refresh window
	predictReportDays  = 7 * predictDay  // the report's default window
	predictOpBudget    = 10 * time.Second
	predictMinCalls    = 50    // fewer history calls than this: the window stands in, the tier is unknown
	predictMaxCalls    = 50000 // calls per read, the newest kept
	predictPlanRows    = 1000  // a variant's plans read to find one a row ran under
	predictAlertGap    = 0.10  // achieved this far below predicted raises cache.below_prediction
	predictAlertCalls  = 200   // ... on at least this many calls
	predictJobEvery    = 10 * time.Minute
)

// predictErrSkip marks a failure of one operation that is not the store's: it is logged and the operation skipped.
var predictErrSkip = errors.New("prediction skipped")

// predictRegistry is the registry's one method the reporter reads.
type predictRegistry interface {
	Snapshot(project string) (*core.Snapshot, error)
}

// Reporter writes the prediction rows, grades tiers, raises their alerts and serves the report. It is
// core.CacheReporter.
type Reporter struct {
	store   core.Store
	reg     predictRegistry
	alerter Alerter
	clock   core.Clock
	log     *slog.Logger
	budget  time.Duration // per operation
	bound   atomic.Pointer[api.API]

	emptyMu sync.Mutex
	empty   map[predictDayRef]bool // closed days the job recomputed and found nothing to write: later rounds skip them
}

// predictDayRef is one operation's day in one project.
type predictDayRef struct {
	project, op string
	day         time.Time
}

var _ core.CacheReporter = (*Reporter)(nil)

// NewReporter builds it. reg is the registry; alerter is the one the cache jobs raise their events through.
func NewReporter(st core.Store, reg interface {
	Snapshot(project string) (*core.Snapshot, error)
},
	alerter Alerter, clock core.Clock, log *slog.Logger) *Reporter {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if alerter == nil {
		alerter = NoAlerter{}
	}
	return &Reporter{store: st, reg: reg, alerter: alerter, clock: clock, log: log, budget: predictOpBudget}
}

// Bind keeps the built API, so Refresh reads the notifier as a.Parts().Notifier when it raises.
func (r *Reporter) Bind(a *api.API) { r.bound.Store(a) }

// Job is cache.predict: every 10 minutes, in one process at a time.
func (r *Reporter) Job() api.Job {
	return api.Job{Name: "cache.predict", Every: predictJobEvery, Run: func(ctx context.Context, a *api.API) error {
		var n core.Notifier
		if a != nil {
			n = a.Parts().Notifier
		}
		return r.round(ctx, n)
	}}
}

// ---- Calls and runs ----

// predictDayOf is t's UTC midnight.
func predictDayOf(t time.Time) time.Time { return t.UTC().Truncate(predictDay) }

// predictKeep reports whether a recorded call counts: its last attempt succeeded on a vendor, off the batch lane.
func predictKeep(pc core.PrefixCall) bool {
	return pc.Status == "ok" && pc.Vendor != "" && pc.Lane != core.LaneBatch
}

// predictPromptTokens is the four prompt counts of u.
func predictPromptTokens(u core.Usage) int64 {
	return u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens
}

// predictRatio is a call's own tokens per byte: its prompt tokens over its prompt bytes, the simulator's
// default when either is 0.
func predictRatio(pc core.PrefixCall) float64 {
	tok := predictPromptTokens(pc.Usage)
	if tok <= 0 || pc.PromptBytes <= 0 {
		return sim.DefaultTokensPerByte
	}
	return float64(tok) / float64(pc.PromptBytes)
}

// predictRun replays calls against vendors: the one place that calls sim.Run. With plan nil they replay as
// recorded; else with plan applied as the levers apply it (simulate's path), and with warm first held hold (5 s
// when 0) when the plan has it. Result.Calls is in the order of calls.
func predictRun(calls []core.PrefixCall, vendors map[string]sim.Vendor, plan *core.CachePlan, hold time.Duration) (sim.Result, error) {
	in := sim.Input{Calls: make([]sim.Call, len(calls)), Vendors: vendors, Options: sim.Options{Mode: sim.ModeReplay}}
	for i, pc := range calls {
		in.Calls[i] = sim.FromPrefixCall(pc, predictRatio(pc))
		if plan != nil {
			in.Calls[i] = leversApply(in.Calls[i], pc, *plan)
		}
	}
	if plan != nil && plan.WarmFirst {
		in.Options.WarmFirst, in.Options.Hold = true, cmp.Or(hold, leversDefaultHold)
	}
	res, err := sim.Run(in)
	if err != nil {
		return sim.Result{}, fmt.Errorf("%w: %v", predictErrSkip, err)
	}
	return res, nil
}

// predictSums adds up simulated or ledger tokens of a set of calls.
type predictSums struct{ prompt, read, write float64 }

// shares is read and write over prompt; nil when there is no prompt token.
func (s predictSums) shares() (read, write *float64) {
	if s.prompt <= 0 {
		return nil, nil
	}
	rd, wr := s.read/s.prompt, s.write/s.prompt
	return &rd, &wr
}

// addRun adds one simulated call.
func (s *predictSums) addRun(cr sim.CallResult) {
	s.prompt += cr.PromptTokens
	s.read += cr.ReadTokens
	s.write += cr.WriteTokens + cr.WriteLongTokens
}

// addUsage adds what the ledger says one call read and wrote.
func (s *predictSums) addUsage(u core.Usage) {
	s.prompt += float64(predictPromptTokens(u))
	s.read += float64(u.CacheReadTokens)
	s.write += float64(u.CacheWriteTokens + u.CacheWriteLongTokens)
}

// predictMean is a weighted mean that falls back to the plain mean when every weight is 0.
type predictMean struct{ wsum, wval, n, sum float64 }

// add adds v (when set) with weight w.
func (m *predictMean) add(v *float64, w float64) {
	if v == nil {
		return
	}
	m.wsum += w
	m.wval += w * *v
	m.n++
	m.sum += *v
}

// value is the mean: weighted when a weight is above 0, plain otherwise, nil when nothing was added.
func (m predictMean) value() *float64 {
	switch {
	case m.n == 0:
		return nil
	case m.wsum > 0:
		v := m.wval / m.wsum
		return &v
	}
	v := m.sum / m.n
	return &v
}

// predictMajorModel is the vendor model most of vendor's calls ran on, the first by name on a tie.
func predictMajorModel(calls []core.PrefixCall, vendor string) string {
	count := map[string]int{}
	for _, pc := range calls {
		if pc.Vendor == vendor {
			count[pc.VendorModel]++
		}
	}
	best, most := "", 0
	for m, n := range count {
		if n > most || n == most && m < best {
			best, most = m, n
		}
	}
	return best
}

// predictVendors is the simulator's vendors of an operation variant's calls, with each vendor's calibration id,
// and the variant's hold_ms. Rules come from the variant's effective route (its first entry of the vendor), else
// the adapter's defaults; replicas and stickiness from the newest fit of the vendor model most of the vendor's
// calls ran on, else 1 and 1 with id 0. A vendor missing from the snapshot is left out, so its calls drop. An
// error means the variant does not resolve.
func predictVendors(snap *core.Snapshot, op, variant string, calls []core.PrefixCall, fits []core.CacheCalibration) (map[string]sim.Vendor, map[string]int64, time.Duration, error) {
	res, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: snap.Project, Operation: op, Variant: variant})
	if err != nil {
		return nil, nil, 0, err
	}
	vendors, ids := map[string]sim.Vendor{}, map[string]int64{}
	for _, pc := range calls {
		if _, done := vendors[pc.Vendor]; done {
			continue
		}
		spec, ok := snap.Vendors[pc.Vendor]
		if !ok {
			continue
		}
		rules, onRoute := core.PromptCacheRules{}, false
		for _, tier := range res.Model.Route {
			for _, rv := range tier.Vendors {
				if rv.Vendor == pc.Vendor && !onRoute {
					rules, onRoute = rv.CacheRules(spec.Adapter), true
				}
			}
		}
		if !onRoute {
			rules = *core.DefaultPromptCacheRules(spec.Adapter)
		}
		v := sim.Vendor{Adapter: spec.Adapter, Rules: rules, Replicas: 1, Stickiness: 1}
		model := predictMajorModel(calls, pc.Vendor)
		var fit *core.CacheCalibration
		for i := range fits {
			f := &fits[i]
			if f.Vendor == pc.Vendor && f.VendorModel == model && (fit == nil || f.ComputedAt.After(fit.ComputedAt)) {
				fit = f
			}
		}
		if fit != nil {
			v.Replicas, v.Stickiness, ids[pc.Vendor] = fit.Replicas, fit.Stickiness, fit.ID
		}
		vendors[pc.Vendor] = v
	}
	return vendors, ids, res.Settings.Cache.Hold(), nil
}

// predictOnVendors is the calls whose vendor is in vendors.
func predictOnVendors(calls []core.PrefixCall, vendors map[string]sim.Vendor) []core.PrefixCall {
	return slices.DeleteFunc(slices.Clone(calls), func(pc core.PrefixCall) bool {
		_, ok := vendors[pc.Vendor]
		return !ok
	})
}

// predictByVariant groups calls by variant, keeping their order, with the variants sorted.
func predictByVariant(calls []core.PrefixCall) ([]string, map[string][]core.PrefixCall) {
	by := map[string][]core.PrefixCall{}
	for _, pc := range calls {
		by[pc.Variant] = append(by[pc.Variant], pc)
	}
	names := make([]string, 0, len(by))
	for v := range by {
		names = append(names, v)
	}
	slices.Sort(names)
	return names, by
}

// predictPredicted replays history under plan q and gives each vendor's predicted read and write shares: the
// calls that ran under q, as sent, when they number 50 or more; else all of them with plan (q's levers) applied,
// warm first held hold, or as sent when plan is nil (no plan, or one no longer stored). runs caches the replays
// by plan (-1: all of them as sent).
func predictPredicted(history []core.PrefixCall, q int64, plan *core.CachePlan, hold time.Duration, vendors map[string]sim.Vendor,
	runs map[int64]map[string][2]*float64) (map[string][2]*float64, error) {
	sel, key, apply := history, int64(-1), (*core.CachePlan)(nil)
	var under []core.PrefixCall
	for _, pc := range history {
		if pc.CachePlanID == q {
			under = append(under, pc)
		}
	}
	switch {
	case len(under) >= predictMinCalls:
		sel, key = under, q
	case plan != nil:
		key, apply = q, plan
	}
	if got, ok := runs[key]; ok {
		return got, nil
	}
	out := map[string][2]*float64{}
	if len(sel) > 0 {
		res, err := predictRun(sel, vendors, apply, hold)
		if err != nil {
			return nil, err
		}
		sums := map[string]*predictSums{}
		for i, pc := range sel {
			s := sums[pc.Vendor]
			if s == nil {
				s = &predictSums{}
				sums[pc.Vendor] = s
			}
			s.addRun(res.Calls[i])
		}
		for v, s := range sums {
			rd, wr := s.shares()
			out[v] = [2]*float64{rd, wr}
		}
	}
	runs[key] = out
	return out, nil
}

// ---- One pass's project ----

// predictProject is what a pass reads once per project.
type predictProject struct {
	name   string
	snap   *core.Snapshot
	fits   []core.CacheCalibration
	plans  map[[2]string]int64       // the active plan id by operation and variant
	levers map[int64]*core.CachePlan // plans by id as read (planOf); nil for one the store does not have
	limits core.CacheLimits
}

// load reads a project's snapshot and fits. A fit store not built yet gives no fits.
func (r *Reporter) load(ctx context.Context, project string) (*predictProject, error) {
	snap, err := r.reg.Snapshot(project)
	if err != nil {
		return nil, err
	}
	fits, err := r.store.ListCacheCalibrations(ctx, project)
	if errors.Is(err, store.ErrNotBuilt) {
		fits, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &predictProject{name: project, snap: snap, fits: fits, plans: map[[2]string]int64{}, levers: map[int64]*core.CachePlan{},
		limits: snap.Settings.CacheLimits()}, nil
}

// planOf is plan id of op's variant: nil for id 0, or for a plan the store no longer has, whose calls then
// replay as sent. A plan not known yet is read with the variant's history, once a pass.
func (r *Reporter) planOf(ctx context.Context, pp *predictProject, op, variant string, id int64) (*core.CachePlan, error) {
	if id == 0 {
		return nil, nil
	}
	if p, ok := pp.levers[id]; ok {
		return p, nil
	}
	recs, err := r.store.CachePlanHistory(ctx, pp.name, op, variant, predictPlanRows)
	if err != nil {
		return nil, err
	}
	for _, rec := range recs {
		pp.levers[rec.ID] = &rec.Plan
	}
	if _, ok := pp.levers[id]; !ok {
		pp.levers[id] = nil
	}
	return pp.levers[id], nil
}

// calls reads the counted calls of op that started in [since, until). When more than predictMaxCalls started
// then, the read is cut to the newest predictMaxCalls, and cutFrom is the first day it can describe: the day after
// the oldest call's when the read reaches a later day (the oldest call's day was read only in part), else the
// oldest call's day, of which the read holds the newest calls. When the read was not cut, cutFrom is zero.
func (r *Reporter) calls(ctx context.Context, project, op string, since, until time.Time) (kept []core.PrefixCall, cutFrom time.Time, err error) {
	// One call more than kept tells a window of exactly predictMaxCalls calls, read whole, from a cut one.
	got, err := r.store.PrefixCalls(ctx, core.PrefixQuery{Project: project, Operation: op, Since: since, Until: until, Limit: predictMaxCalls + 1})
	if err != nil {
		return nil, time.Time{}, err
	}
	if len(got) > predictMaxCalls {
		got = got[len(got)-predictMaxCalls:] // oldest first: the newest stay
		byStart := func(a, b core.PrefixCall) int { return a.StartedAt.Compare(b.StartedAt) }
		cutFrom = predictDayOf(slices.MinFunc(got, byStart).StartedAt)
		if predictDayOf(slices.MaxFunc(got, byStart).StartedAt).After(cutFrom) {
			cutFrom = cutFrom.Add(predictDay)
		}
	}
	return slices.DeleteFunc(got, func(pc core.PrefixCall) bool { return !predictKeep(pc) }), cutFrom, nil
}

// predictKey is the unique key of a row within one project and operation.
type predictKey struct {
	variant, vendor, model string
	day                    time.Time
	plan                   int64
}

func predictKeyOf(p core.CachePrediction) predictKey {
	return predictKey{p.Variant, p.Vendor, p.VendorModel, p.Day.UTC(), p.PlanID}
}

// predictCallKey is the key of the row a call counts in.
func predictCallKey(pc core.PrefixCall) predictKey {
	return predictKey{pc.Variant, pc.Vendor, pc.VendorModel, predictDayOf(pc.StartedAt), pc.CachePlanID}
}

// predictIndex is stored rows by key.
func predictIndex(stored []core.CachePrediction) map[predictKey]core.CachePrediction {
	by := make(map[predictKey]core.CachePrediction, len(stored))
	for _, s := range stored {
		by[predictKeyOf(s)] = s
	}
	return by
}

// predictFillStored gives each row with no predicted share the one stored for its key, as the store's upsert
// keeps it, so the row's alerts see the share the database holds.
func predictFillStored(rows []core.CachePrediction, storedBy map[predictKey]core.CachePrediction) {
	for i := range rows {
		if s, ok := storedBy[predictKeyOf(rows[i])]; ok && rows[i].PredictedRead == nil {
			rows[i].PredictedRead, rows[i].PredictedWrite = s.PredictedRead, s.PredictedWrite
		}
	}
}

// predictNewest is the newest row: the newest day, then the newest computed_at, then the most calls. ok is
// false when rows is empty.
func predictNewest(rows []core.CachePrediction) (core.CachePrediction, bool) {
	if len(rows) == 0 {
		return core.CachePrediction{}, false
	}
	return slices.MaxFunc(rows, func(a, b core.CachePrediction) int {
		return cmp.Or(a.Day.Compare(b.Day), a.ComputedAt.Compare(b.ComputedAt), cmp.Compare(a.Calls, b.Calls))
	}), true
}

// ---- Tiers ----

// predictGrade is the tier of a predicted read share under the project's limits.
func predictGrade(share float64, l core.CacheLimits) core.CacheTier {
	switch {
	case share >= l.HotShare:
		return core.TierHot
	case share >= l.WarmShare:
		return core.TierWarm
	}
	return core.TierCold
}

// predictRouteNone reports whether every vendor on the route of every variant of op has prompt cache mode none.
func predictRouteNone(snap *core.Snapshot, op string) bool {
	spec, ok := snap.Operations[op]
	if !ok {
		return false
	}
	variants := []string{core.DefaultVariant}
	if len(spec.Variants) > 0 {
		variants = variants[:0]
		for _, v := range spec.Variants {
			variants = append(variants, v.Name)
		}
	}
	seen := false
	for _, variant := range variants {
		res, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: snap.Project, Operation: op, Variant: variant})
		if err != nil {
			continue
		}
		for _, tier := range res.Model.Route {
			for _, rv := range tier.Vendors {
				seen = true
				if rv.CacheRules(snap.Vendors[rv.Vendor].Adapter).Mode != core.PromptCacheNone {
					return false
				}
			}
		}
	}
	return seen
}

// predictReaches reports whether a call's prompt reaches its vendor's minimum: not on a vendor with no cache,
// and at least min_tokens prompt tokens, counted as the simulator counts them.
func predictReaches(pc core.PrefixCall, vendors map[string]sim.Vendor) bool {
	v, ok := vendors[pc.Vendor]
	if !ok || v.Rules.Mode == core.PromptCacheNone {
		return false
	}
	return int64(math.Floor(float64(pc.PromptBytes)*predictRatio(pc))) >= int64(v.Rules.MinTokens)
}

// predictTierOf grades an operation: none when its route has no cache or no call reaches a minimum, unknown under
// 50 counted calls, else by share (nil: unknown).
func predictTierOf(pp *predictProject, op string, counted int, reach bool, share *float64) core.CacheTier {
	switch {
	case predictRouteNone(pp.snap, op):
		return core.TierNone
	case counted < predictMinCalls:
		return core.TierUnknown
	case !reach:
		return core.TierNone
	case share == nil:
		return core.TierUnknown
	}
	return predictGrade(*share, pp.limits)
}

// ---- The rows of a window ----

// predictOut is what predictOp computed for one window.
type predictOut struct {
	rows    []core.CachePrediction
	calls   int       // counted calls the rows describe
	from    time.Time // the first day the rows describe: the window's first day, unless its read was cut
	counted int       // counted calls in the 7 days before the window's end, for the tier
	reach   bool      // a call of the window reaches its vendor's minimum
}

// grade is the operation's tier from the rows: the calls-weighted predicted read share of the newest day's rows.
func (o predictOut) grade(pp *predictProject, op string) core.CacheTier {
	var share predictMean
	if newest, ok := predictNewest(o.rows); ok {
		for _, row := range o.rows {
			if row.Day.Equal(newest.Day) {
				share.add(row.PredictedRead, float64(row.Calls))
			}
		}
	}
	return predictTierOf(pp, op, o.counted, o.reach, share.value())
}

// predictOp computes op's rows for the window [since, until), computed at now: one per variant, vendor, vendor
// model, UTC day and plan of the window's calls, with calls, modeled and achieved from the window and predicted
// from the 7 days before it (the window itself when those hold under 50 calls of the variant), and what the
// tier needs (predictOut.grade). A row whose key known reports true gets no predicted share (one is stored),
// and the 7 days before are read only when a row needs one; known nil means none is known.
//
// A read cut at predictMaxCalls holds only the newest calls: the days before its oldest call are not read at all
// and that day only in part. When the read reaches a later day, the rows describe the days after the oldest
// call's (out.from) and that day and the ones before stay as stored. When every call read is on one day, the rows
// describe that day from its newest calls, as the job's pass of a busy day does, and the days before stay.
func (r *Reporter) predictOp(ctx context.Context, pp *predictProject, op string, since, until, now time.Time, known func(predictKey) bool) (predictOut, error) {
	window, cutFrom, err := r.calls(ctx, pp.name, op, since, until)
	if err != nil {
		return predictOut{}, err
	}
	out := predictOut{from: predictDayOf(since)}
	countRecent := func(calls []core.PrefixCall) {
		for _, pc := range calls {
			if !pc.StartedAt.Before(until.Add(-predictHistory)) {
				out.counted++
			}
		}
	}
	countRecent(window)
	if cutFrom.After(out.from) {
		out.from = cutFrom
		window = slices.DeleteFunc(window, func(pc core.PrefixCall) bool { return pc.StartedAt.Before(out.from) })
	}
	out.calls = len(window)
	var before []core.PrefixCall
	if known == nil || slices.ContainsFunc(window, func(pc core.PrefixCall) bool { return !known(predictCallKey(pc)) }) {
		if before, _, err = r.calls(ctx, pp.name, op, since.Add(-predictHistory), since); err != nil {
			return predictOut{}, err
		}
	}
	countRecent(before)

	names, byVariant := predictByVariant(window)
	_, histByVariant := predictByVariant(before)
	for _, variant := range names {
		wcalls, hcalls := byVariant[variant], histByVariant[variant]
		vendors, ids, hold, err := predictVendors(pp.snap, op, variant, append(slices.Clone(hcalls), wcalls...), pp.fits)
		if err != nil {
			r.log.Debug("cache predictions: variant does not resolve", "project", pp.name, "operation", op, "variant", variant, "err", err)
			continue
		}
		wcalls, hcalls = predictOnVendors(wcalls, vendors), predictOnVendors(hcalls, vendors)
		if len(wcalls) == 0 {
			continue
		}
		if len(hcalls) < predictMinCalls {
			hcalls = wcalls
		}
		for _, pc := range wcalls {
			out.reach = out.reach || predictReaches(pc, vendors)
		}
		modeled, err := predictRun(wcalls, vendors, nil, 0)
		if err != nil {
			return predictOut{}, err
		}
		type group struct {
			sim, usage predictSums
			calls      int64
		}
		groups := map[predictKey]*group{}
		var keys []predictKey
		for i, pc := range wcalls {
			k := predictCallKey(pc)
			g := groups[k]
			if g == nil {
				g = &group{}
				groups[k] = g
				keys = append(keys, k)
			}
			g.calls++
			g.sim.addRun(modeled.Calls[i])
			g.usage.addUsage(pc.Usage)
		}
		runs := map[int64]map[string][2]*float64{}
		for _, k := range keys {
			g := groups[k]
			var p [2]*float64
			if known == nil || !known(k) {
				plan, err := r.planOf(ctx, pp, op, variant, k.plan)
				if err != nil {
					return predictOut{}, err
				}
				pred, err := predictPredicted(hcalls, k.plan, plan, hold, vendors, runs)
				if err != nil {
					return predictOut{}, err
				}
				p = pred[k.vendor]
			}
			modeledRead, _ := g.sim.shares()
			achRead, achWrite := g.usage.shares()
			out.rows = append(out.rows, core.CachePrediction{
				Project: pp.name, Operation: op, Variant: variant, Vendor: k.vendor, VendorModel: k.model, Day: k.day,
				Calls: g.calls, PredictedRead: p[0], PredictedWrite: p[1], ModeledRead: modeledRead,
				AchievedRead: achRead, AchievedWrite: achWrite, PlanID: k.plan, CalibrationID: ids[k.vendor], ComputedAt: now,
			})
		}
	}
	return out, nil
}

// predictZeroRows is the stored rows of the days in [since, until) that rows does not rewrite, written again with
// calls 0, tier tier and computed now, so the rows of those days describe only the calls just computed.
func predictZeroRows(stored, rows []core.CachePrediction, since, until time.Time, tier core.CacheTier, now time.Time) []core.CachePrediction {
	written := map[predictKey]bool{}
	for _, row := range rows {
		written[predictKeyOf(row)] = true
	}
	first := predictDayOf(since)
	var out []core.CachePrediction
	for _, s := range stored {
		if s.Day.Before(first) || !s.Day.Before(until) || written[predictKeyOf(s)] {
			continue
		}
		s.Calls, s.Tier, s.ComputedAt = 0, tier, now
		out = append(out, s)
	}
	return out
}

// ---- Alerts ----

// predictBelowBody is the body of cache.below_prediction.
type predictBelowBody struct {
	Vendor        string  `json:"vendor"`
	VendorModel   string  `json:"vendor_model"`
	PredictedRead float64 `json:"predicted_read"`
	AchievedRead  float64 `json:"achieved_read"`
	Calls         int64   `json:"calls"`
	PlanID        int64   `json:"plan_id"`
}

// predictTierBody is the body of cache.tier_changed.
type predictTierBody struct {
	OldTier core.CacheTier `json:"old_tier"`
	NewTier core.CacheTier `json:"new_tier"`
}

// predictAlerts raises cache.below_prediction for each row whose achieved read share is more than 0.10 below its
// predicted one on at least 200 calls, and cache.tier_changed when newTier differs from a stored oldTier, on day.
// A failed raise is logged at Warn. It returns how many events this call claimed, not those kept before; with no
// notifier it raises nothing.
func (r *Reporter) predictAlerts(ctx context.Context, n core.Notifier, project, op string, rows []core.CachePrediction,
	oldTier, newTier core.CacheTier, day time.Time) int {
	if n == nil {
		return 0
	}
	now := r.clock.Now()
	claimed := 0
	raise := func(ev core.CacheAlert, body any) {
		b, err := json.Marshal(body)
		ok := false
		if err == nil {
			ev.Body, ev.Project, ev.Operation, ev.CreatedAt = b, project, op, now
			ok, err = r.alerter.Raise(ctx, n, ev)
		}
		if ok {
			claimed++
		}
		if err != nil {
			r.log.Warn("cache predictions: raise an alert", "project", project, "operation", op, "type", ev.Type, "err", err)
		}
	}
	for _, row := range rows {
		if row.Calls < predictAlertCalls || row.PredictedRead == nil || row.AchievedRead == nil ||
			*row.PredictedRead-*row.AchievedRead <= predictAlertGap {
			continue
		}
		raise(core.CacheAlert{Type: core.AlertBelowPrediction, Variant: row.Variant, Vendor: row.Vendor, Day: row.Day},
			predictBelowBody{Vendor: row.Vendor, VendorModel: row.VendorModel, PredictedRead: *row.PredictedRead,
				AchievedRead: *row.AchievedRead, Calls: row.Calls, PlanID: row.PlanID})
	}
	if oldTier != "" && newTier != "" && newTier != oldTier {
		raise(core.CacheAlert{Type: core.AlertTierChanged, Day: predictDayOf(day)}, predictTierBody{OldTier: oldTier, NewTier: newTier})
	}
	return claimed
}

// ---- Refresh ----

// Refresh recomputes the rows of a window now, for one operation or every operation, and raises their alerts. A
// day of the window that has closed is recomputed whole: a row computed after its day's end is final, so the job
// would never redo a closed day refreshed in part.
func (r *Reporter) Refresh(ctx context.Context, in core.CacheRefreshInput) (*core.CacheRefreshResult, error) {
	now := r.clock.Now()
	until, since := in.Until, in.Since
	if until.IsZero() {
		until = now
	}
	if since.IsZero() {
		since = until.Add(-predictDay)
	}
	switch {
	case !until.After(since):
		return nil, core.Errorf(core.ErrInvalid, "until must be after since")
	case until.Sub(since) > predictMaxWindow:
		return nil, core.Errorf(core.ErrInvalid, "the window is at most 31 days")
	}
	end := until // the tier alert's day is the requested end's
	if d := predictDayOf(since); !d.Add(predictDay).After(now) {
		since = d
	}
	if d := predictDayOf(until); !d.Equal(until) && !d.Add(predictDay).After(now) {
		until = d.Add(predictDay)
	}
	snap, err := r.reg.Snapshot(in.Project)
	if err != nil {
		return nil, err
	}
	ops := []string{in.Operation}
	if in.Operation == "" {
		ops = ops[:0]
		for name := range snap.Operations {
			ops = append(ops, name)
		}
		slices.Sort(ops)
	}
	res := &core.CacheRefreshResult{}
	if len(ops) == 0 {
		return res, nil
	}
	pp, err := r.load(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	var n core.Notifier
	if a := r.bound.Load(); a != nil {
		n = a.Parts().Notifier
	}
	for _, op := range ops {
		opCtx, cancel := context.WithTimeout(ctx, r.budget)
		rows, oldTier, newTier, err := r.refreshOp(opCtx, pp, op, since, until)
		cancel()
		if err != nil {
			if r.skipped(ctx, opCtx, pp.name, op, err) {
				continue
			}
			return nil, err
		}
		res.Rows += len(rows)
		res.Alerts += r.predictAlerts(ctx, n, pp.name, op, rows, oldTier, newTier, end)
	}
	return res, nil
}

// skipped logs at Warn and reports true when err is one operation's own failure: its time ran out, or a
// failure that is not the store's. Any other error is the caller's to return.
func (r *Reporter) skipped(ctx, opCtx context.Context, project, op string, err error) bool {
	// opCtx is cancelled by now, so only the deadline it reached (Err keeps it after cancel) is a timeout.
	timedOut := errors.Is(opCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	if !timedOut && !errors.Is(err, predictErrSkip) {
		return false
	}
	r.log.Warn("cache predictions: operation skipped; its last rows stay", "project", project, "operation", op,
		"timed_out", timedOut, "err", err)
	return true
}

// refreshOp computes and writes op's rows of the window, with the stored rows of the days it touches that it
// does not rewrite written again with calls 0. It returns the rows written and the old and new tiers.
func (r *Reporter) refreshOp(ctx context.Context, pp *predictProject, op string, since, until time.Time) ([]core.CachePrediction, core.CacheTier, core.CacheTier, error) {
	now := r.clock.Now() // one time for every row of the pass, so none looks newer than another
	from := since
	if t := until.Add(-predictErrorWindow); t.Before(from) {
		from = t
	}
	stored, err := r.store.ListCachePredictions(ctx, core.CachePredictionQuery{Project: pp.name, Operation: op, Since: from, Until: until})
	if err != nil {
		return nil, "", "", err
	}
	oldTier := core.CacheTier("")
	if newest, ok := predictNewest(stored); ok {
		oldTier = newest.Tier
	}
	got, err := r.predictOp(ctx, pp, op, since, until, now, nil)
	if err != nil {
		return nil, "", "", err
	}
	predictFillStored(got.rows, predictIndex(stored))
	tier := got.grade(pp, op)
	if got.calls == 0 && oldTier != "" {
		tier = oldTier // nothing ran in the window: nothing to grade
	}
	for i := range got.rows {
		got.rows[i].Tier = tier
	}
	rows := append(got.rows, predictZeroRows(stored, got.rows, got.from, until, tier, now)...)
	if err := ctx.Err(); err != nil {
		return nil, "", "", err
	}
	if err := r.store.PutCachePredictions(ctx, rows); err != nil {
		return nil, "", "", err
	}
	return rows, oldTier, tier, nil
}

// ---- The job ----

// round is one round of cache.predict: for each project, and each of its operations with ledger calls in the
// last 7 days, the new day's predicted rows and the closed days' rows. A project that fails is logged at Warn
// and the round goes on.
func (r *Reporter) round(ctx context.Context, n core.Notifier) error {
	projects, err := r.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	plans, err := r.store.ActiveCachePlans(ctx)
	if errors.Is(err, store.ErrNotBuilt) {
		plans, err = nil, nil
	}
	if err != nil {
		return err
	}
	now := r.clock.Now()
	r.emptyMu.Lock()
	for ref := range r.empty {
		if ref.day.Before(predictDayOf(now).Add(-predictHistory)) {
			delete(r.empty, ref)
		}
	}
	r.emptyMu.Unlock()
	for _, project := range projects {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch err := r.roundProject(ctx, n, project, plans, now); {
		case errors.Is(err, store.ErrNotBuilt):
			// A store this pass reads is not built yet (cache task 07's fingerprints): nothing to predict from.
			r.log.Debug("cache predictions: project skipped this round", "project", project, "err", err)
		case err != nil:
			r.log.Warn("cache predictions: project skipped this round", "project", project, "err", err)
		}
	}
	return nil
}

// roundProject runs the day passes of every operation of project with ledger calls since 7 days before today.
func (r *Reporter) roundProject(ctx context.Context, n core.Notifier, project string, plans []core.CachePlanRecord, now time.Time) error {
	today := predictDayOf(now)
	usage, err := r.store.DailyCacheUsage(ctx, core.CachePredictionQuery{Project: project, Since: today.Add(-predictHistory), Until: now})
	if err != nil {
		return err
	}
	days := map[string]map[time.Time]bool{} // the days with calls, by operation
	for _, u := range usage {
		if u.Lane == core.LaneBatch {
			continue
		}
		if days[u.Operation] == nil {
			days[u.Operation] = map[time.Time]bool{}
		}
		days[u.Operation][predictDayOf(u.Day)] = true
	}
	if len(days) == 0 {
		return nil
	}
	pp, err := r.load(ctx, project)
	if err != nil {
		return err
	}
	for _, rec := range plans {
		if rec.Project == project {
			pp.plans[[2]string{rec.Operation, rec.Variant}] = rec.ID
			pp.levers[rec.ID] = &rec.Plan
		}
	}
	ops := make([]string, 0, len(days))
	for op := range days {
		ops = append(ops, op)
	}
	slices.Sort(ops)
	for _, op := range ops {
		opCtx, cancel := context.WithTimeout(ctx, r.budget)
		closed, oldTier, newTier, err := r.dayPasses(opCtx, pp, op, today, days[op])
		cancel()
		// What was written before an error stays, so its alerts are raised either way.
		r.predictAlerts(ctx, n, project, op, closed, oldTier, newTier, today)
		if err != nil {
			if r.skipped(ctx, opCtx, project, op, err) {
				continue
			}
			return err
		}
	}
	return nil
}

// predictWasEmpty reports whether the job recomputed op's closed day and found nothing to write.
func (r *Reporter) predictWasEmpty(ref predictDayRef) bool {
	r.emptyMu.Lock()
	defer r.emptyMu.Unlock()
	return r.empty[ref]
}

// predictMarkEmpty records that the job recomputed op's closed day and found nothing to write: no fingerprinted
// call it counts (an operation that is not chat, or gone, or a vendor that left) and no stored row.
func (r *Reporter) predictMarkEmpty(ref predictDayRef) {
	r.emptyMu.Lock()
	defer r.emptyMu.Unlock()
	if r.empty == nil {
		r.empty = map[predictDayRef]bool{}
	}
	r.empty[ref] = true
}

// dayPasses writes what is due for op: today's predicted rows (predictAhead), then each closed day of the 7
// before today, newest first, that has ledger calls and no row computed at or after its end, recomputed whole, a
// predicted share already stored kept (and not computed again). Every row written carries the tier of today's
// predicted share. Each day is its own write, so what is done when the budget runs out stays and the next round
// goes on from there. It returns the closed days' rows written, for their alerts, and the old and new tiers (new
// is "" when nothing was written), with what was written before an error.
func (r *Reporter) dayPasses(ctx context.Context, pp *predictProject, op string, today time.Time, days map[time.Time]bool) (closed []core.CachePrediction, oldTier, newTier core.CacheTier, err error) {
	stored, err := r.store.ListCachePredictions(ctx, core.CachePredictionQuery{Project: pp.name, Operation: op,
		Since: today.Add(-predictErrorWindow), Until: today.Add(predictDay)})
	if err != nil {
		return nil, "", "", err
	}
	if newest, ok := predictNewest(stored); ok {
		oldTier = newest.Tier
	}
	storedBy := predictIndex(stored)
	hist, _, err := r.calls(ctx, pp.name, op, today.Add(-predictHistory), today)
	if err != nil {
		return nil, oldTier, "", err
	}
	now := r.clock.Now()
	ahead, share, reach, err := r.predictAhead(pp, op, today, hist, stored, now)
	if err != nil {
		return nil, oldTier, "", err
	}
	tier := predictTierOf(pp, op, len(hist), reach, share.value())
	put := func(rows []core.CachePrediction) error {
		for i := range rows {
			rows[i].Tier = tier
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.store.PutCachePredictions(ctx, rows); err != nil {
			return err
		}
		newTier = tier
		return nil
	}
	if len(ahead) > 0 {
		if err := put(ahead); err != nil {
			return nil, oldTier, "", err
		}
	}

	known := func(k predictKey) bool {
		s, ok := storedBy[k]
		return ok && s.PredictedRead != nil
	}
	for d := today.Add(-predictDay); !d.Before(today.Add(-predictHistory)); d = d.Add(-predictDay) {
		ref := predictDayRef{pp.name, op, d}
		if !days[d] || r.predictWasEmpty(ref) || slices.ContainsFunc(stored, func(s core.CachePrediction) bool {
			return s.Day.Equal(d) && !s.ComputedAt.Before(d.Add(predictDay))
		}) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return closed, oldTier, newTier, err
		}
		got, err := r.predictOp(ctx, pp, op, d, d.Add(predictDay), now, known)
		if err != nil {
			return closed, oldTier, newTier, err
		}
		predictFillStored(got.rows, storedBy)
		rows := append(got.rows, predictZeroRows(stored, got.rows, got.from, d.Add(predictDay), "", now)...)
		if len(rows) == 0 {
			r.predictMarkEmpty(ref)
			continue
		}
		if err := put(rows); err != nil {
			return closed, oldTier, newTier, err
		}
		closed = append(closed, rows...)
	}
	return closed, oldTier, newTier, nil
}

// predictAhead computes the new day's predicted rows: for each variant and vendor of hist (the 7 days before
// day), when day has no row of that vendor under the variant's plan in force with a predicted share, one row
// predicted from hist under that plan, with calls 0 (or the stored row's). share is day's predicted read share,
// written now or stored, weighted by each vendor's calls in hist; reach says whether a call of hist reaches its
// vendor's minimum. Rows are computed at now.
func (r *Reporter) predictAhead(pp *predictProject, op string, day time.Time, hist []core.PrefixCall, stored []core.CachePrediction, now time.Time) ([]core.CachePrediction, predictMean, bool, error) {
	var rows []core.CachePrediction
	var share predictMean
	reach := false
	names, byVariant := predictByVariant(hist)
	for _, variant := range names {
		vendors, ids, hold, err := predictVendors(pp.snap, op, variant, byVariant[variant], pp.fits)
		if err != nil {
			r.log.Debug("cache predictions: variant does not resolve", "project", pp.name, "operation", op, "variant", variant, "err", err)
			continue
		}
		calls := predictOnVendors(byVariant[variant], vendors)
		count := map[string]int{}
		for _, pc := range calls {
			count[pc.Vendor]++
			reach = reach || predictReaches(pc, vendors)
		}
		seen := make([]string, 0, len(count))
		for v := range count {
			seen = append(seen, v)
		}
		slices.Sort(seen)
		plan := pp.plans[[2]string{op, variant}]
		runs := map[int64]map[string][2]*float64{}
		for _, v := range seen {
			i := slices.IndexFunc(stored, func(s core.CachePrediction) bool {
				return s.Day.Equal(day) && s.Variant == variant && s.Vendor == v && s.PlanID == plan && s.PredictedRead != nil
			})
			if i >= 0 {
				share.add(stored[i].PredictedRead, float64(count[v]))
				continue
			}
			pred, err := predictPredicted(calls, plan, pp.levers[plan], hold, vendors, runs)
			if err != nil {
				return nil, predictMean{}, false, err
			}
			p := pred[v]
			if p[0] == nil {
				continue
			}
			row := core.CachePrediction{Project: pp.name, Operation: op, Variant: variant, Vendor: v,
				VendorModel: predictMajorModel(calls, v), Day: day, PredictedRead: p[0], PredictedWrite: p[1], PlanID: plan,
				CalibrationID: ids[v], ComputedAt: now}
			if j := slices.IndexFunc(stored, func(s core.CachePrediction) bool { return predictKeyOf(s) == predictKeyOf(row) }); j >= 0 {
				row.Calls = stored[j].Calls // a row of the day without a prediction keeps its calls
			}
			rows = append(rows, row)
			share.add(p[0], float64(count[v]))
		}
	}
	return rows, share, reach, nil
}

// ---- The report ----

// Report sums the rows of a window (default the last 7 UTC days) per operation, variant and vendor, with each
// operation and vendor's error over the 30 days before the window's end.
func (r *Reporter) Report(ctx context.Context, in core.CacheReportInput) (*core.CacheReport, error) {
	until, since := in.Until, in.Since
	if until.IsZero() {
		until = r.clock.Now()
	}
	if since.IsZero() {
		// The 7 days that end with until's: rows are by day, so a since mid-day would bring an eighth.
		since = predictDayOf(until.Add(-time.Nanosecond)).Add(predictDay - predictReportDays)
	}
	if !until.After(since) {
		return nil, core.Errorf(core.ErrInvalid, "until must be after since")
	}
	q := core.CachePredictionQuery{Project: in.Project, Operation: in.Operation, Since: since, Until: until}
	rows, err := r.store.ListCachePredictions(ctx, q)
	if err != nil {
		return nil, err
	}
	rep := &core.CacheReport{Rows: []core.CacheReportRow{}}
	if len(rows) == 0 {
		return rep, nil
	}
	q.Since = until.Add(-predictErrorWindow)
	past, err := r.store.ListCachePredictions(ctx, q)
	if err != nil {
		return nil, err
	}
	usage, err := r.store.DailyCacheUsage(ctx, q)
	if err != nil {
		return nil, err
	}
	errs := predictErrors(past, usage)

	type key struct{ op, variant, vendor string }
	groups := map[key][]core.CachePrediction{}
	for _, row := range rows {
		k := key{row.Operation, row.Variant, row.Vendor}
		groups[k] = append(groups[k], row)
	}
	for k, group := range groups {
		var calls int64
		var pr, pw, mr, ar, aw predictMean
		for _, row := range group {
			calls += row.Calls
			w := float64(row.Calls)
			pr.add(row.PredictedRead, w)
			pw.add(row.PredictedWrite, w)
			mr.add(row.ModeledRead, w)
			ar.add(row.AchievedRead, w)
			aw.add(row.AchievedWrite, w)
		}
		newest, _ := predictNewest(group)
		at := newest.ComputedAt
		rep.Rows = append(rep.Rows, core.CacheReportRow{
			Operation: k.op, Variant: k.variant, Vendor: k.vendor, VendorModel: newest.VendorModel, Calls: calls,
			PredictedRead: pr.value(), PredictedWrite: pw.value(), ModeledRead: mr.value(), AchievedRead: ar.value(),
			AchievedWrite: aw.value(), Tier: newest.Tier, Error30d: errs[[2]string{k.op, k.vendor}], PlanID: newest.PlanID,
			CalibrationID: newest.CalibrationID, ComputedAt: &at,
		})
	}
	slices.SortFunc(rep.Rows, func(a, b core.CacheReportRow) int {
		return cmp.Or(cmp.Compare(a.Operation, b.Operation), cmp.Compare(a.Variant, b.Variant), cmp.Compare(a.Vendor, b.Vendor))
	})
	return rep, nil
}

// predictErrors is error_30d by operation and vendor: the mean of each day's |predicted_read - achieved_read|
// (each the calls-weighted mean of the day's rows of the operation and vendor, every variant together), weighted
// by the day's prompt tokens in the ledger off the batch lane. An operation and vendor with no day that has both
// shares is missing.
func predictErrors(rows []core.CachePrediction, usage []core.DailyCacheUsage) map[[2]string]*float64 {
	type dayKey struct {
		op, vendor string
		day        time.Time
	}
	type pair struct{ predicted, achieved predictMean }
	days := map[dayKey]*pair{}
	var keys []dayKey
	for _, row := range rows {
		k := dayKey{row.Operation, row.Vendor, row.Day.UTC()}
		p := days[k]
		if p == nil {
			p = &pair{}
			days[k] = p
			keys = append(keys, k)
		}
		p.predicted.add(row.PredictedRead, float64(row.Calls))
		p.achieved.add(row.AchievedRead, float64(row.Calls))
	}
	weight := map[dayKey]float64{}
	for _, u := range usage {
		if u.Lane == core.LaneBatch {
			continue
		}
		weight[dayKey{u.Operation, u.Vendor, predictDayOf(u.Day)}] +=
			float64(u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens)
	}
	slices.SortFunc(keys, func(a, b dayKey) int {
		return cmp.Or(cmp.Compare(a.op, b.op), cmp.Compare(a.vendor, b.vendor), a.day.Compare(b.day))
	})
	means := map[[2]string]*predictMean{}
	for _, k := range keys {
		p, a := days[k].predicted.value(), days[k].achieved.value()
		if p == nil || a == nil {
			continue
		}
		m := means[[2]string{k.op, k.vendor}]
		if m == nil {
			m = &predictMean{}
			means[[2]string{k.op, k.vendor}] = m
		}
		gap := math.Abs(*p - *a)
		m.add(&gap, weight[k])
	}
	out := make(map[[2]string]*float64, len(means))
	for k, m := range means {
		out[k] = m.value()
	}
	return out
}
