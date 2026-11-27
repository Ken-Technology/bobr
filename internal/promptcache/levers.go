// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The levers (cache spec 4.6 and 4.7): what a plan would have done to a window of recorded calls, and the
// cheapest plan found one lever at a time. Nothing here calls a vendor or writes anything.
const (
	leversMaxPlans      = 24
	leversMaxCalls      = 5000  // calls replayed per run: the window's newest
	leversReadLimit     = 50000 // calls read per variant
	leversDefaultWindow = 7 * 24 * time.Hour
	leversMaxWindow     = 31 * 24 * time.Hour
	leversDefaultHold   = 5 * time.Second // warm first's hold when the operation sets no hold_ms
	leversTie           = 1e-12           // a candidate must be cheaper by more than this to win
)

// Levers simulates plans on recorded calls and chooses the cheapest. It is core.CacheSimulator.
type Levers struct {
	store core.Store
	reg   interface {
		Snapshot(project string) (*core.Snapshot, error)
	}
	clock core.Clock
	log   *slog.Logger
	run   func(sim.Input) (sim.Result, error) // sim.Run; a test counts the runs
}

var _ core.CacheSimulator = (*Levers)(nil)

// NewLevers builds it. reg is the registry (p.Registry in wire.go).
func NewLevers(st core.Store, reg interface {
	Snapshot(project string) (*core.Snapshot, error)
}, clock core.Clock, log *slog.Logger) *Levers {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Levers{store: st, reg: reg, clock: clock, log: log, run: sim.Run}
}

// Choice is the cheapest plan for one operation variant on a window, and how it was found.
type Choice struct {
	Variant  string                  // the variant simulated
	Calls    int64                   // the window's calls
	Baseline core.CacheSimulatedRun  // the calls as recorded
	Best     core.CacheSimulatedRun  // the chosen plan's run; Best.Plan is nil when there were no calls
	Levers   []core.CacheLeverResult // the levers table
}

// Simulate replays the window once as recorded, then once per plan.
func (l *Levers) Simulate(ctx context.Context, in core.CacheSimulateInput) (*core.CacheSimulateResult, error) {
	if in.Operation == "" {
		return nil, core.Errorf(core.ErrInvalid, "operation is required")
	}
	if len(in.Plans) < 1 || len(in.Plans) > leversMaxPlans {
		return nil, core.Errorf(core.ErrInvalid, "plans must hold 1 to 24 plans")
	}
	for i, p := range in.Plans {
		if err := p.Validate(); err != nil {
			// Validate starts each of its messages with "plan: ": the position names the plan instead.
			msg := strings.TrimPrefix(strings.ReplaceAll(err.Error(), "; plan: ", "; "), "plan: ")
			return nil, core.Errorf(core.ErrInvalid, "plan %d: %s", i+1, msg)
		}
		// A fingerprint records where the system parts and the prompt end, not where tools or each message end.
		for _, b := range p.Breakpoints {
			if b != "system" && b != "message:-1" {
				return nil, core.Errorf(core.ErrInvalid, "plan %d: only the breakpoints system and message:-1 can be simulated, got %s", i+1, b)
			}
		}
	}
	w, err := l.leversLoad(ctx, in.Project, in.Operation, in.Variant, in.Since, in.Until)
	if err != nil {
		return nil, err
	}
	res := &core.CacheSimulateResult{Calls: w.total, Plans: make([]core.CacheSimulatedRun, 0, len(in.Plans))}
	if res.Baseline, err = l.leversRun(w, nil); err != nil {
		return nil, err
	}
	for i := range in.Plans {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		run, err := l.leversRun(w, &in.Plans[i])
		if err != nil {
			return nil, err
		}
		res.Plans = append(res.Plans, run)
	}
	l.log.Debug("cache simulate", "project", in.Project, "operation", in.Operation, "variant", w.variant,
		"calls", w.total, "plans", len(in.Plans), "baseline_read_share", res.Baseline.ReadShare)
	return res, nil
}

// Choose finds the cheapest plan on the window [since, until): lifetime and breakpoints together, then
// affinity, then its split, each on what the step before chose. A candidate wins only when it costs less a
// day than the best so far, so a tie goes to the value tried first. Warm first runs once on the chosen plan,
// for the table. variant "" means the busiest variant. Task 21 calls it from the job cache.plans.
func (l *Levers) Choose(ctx context.Context, project, operation, variant string, since, until time.Time) (*Choice, error) {
	if operation == "" {
		return nil, core.Errorf(core.ErrInvalid, "operation is required")
	}
	w, err := l.leversLoad(ctx, project, operation, variant, since, until)
	if err != nil {
		return nil, err
	}
	ch := &Choice{Variant: w.variant, Calls: w.total}
	if len(w.calls) == 0 {
		return ch, nil
	}
	run := func(p *core.CachePlan) (core.CacheSimulatedRun, error) {
		if err := ctx.Err(); err != nil {
			return core.CacheSimulatedRun{}, err
		}
		return l.leversRun(w, p)
	}
	row := func(lever, value string, r core.CacheSimulatedRun) {
		ch.Levers = append(ch.Levers, core.CacheLeverResult{Lever: lever, Value: value, ReadShare: r.ReadShare, USDDay: r.InputCostUSDDay})
	}
	if ch.Baseline, err = run(nil); err != nil {
		return nil, err
	}

	var hasLong, hasBreakpoints, hasAffinity bool
	rpm := 0 // the lowest overflow_rpm above 0 of the route's vendors
	for _, r := range w.route {
		hasLong = hasLong || r.LongTTLSeconds > 0
		hasBreakpoints = hasBreakpoints || r.Mode == core.PromptCacheBreakpoints
		hasAffinity = hasAffinity || (r.Affinity != "" && r.Affinity != core.AffinityNone)
		if r.OverflowRPM > 0 && (rpm == 0 || r.OverflowRPM < rpm) {
			rpm = r.OverflowRPM
		}
	}

	// Lifetime and breakpoints, together. No breakpoints is one run: a lifetime changes nothing without them.
	ttls := []string{core.CacheTTLShort}
	if hasLong {
		ttls = append(ttls, core.CacheTTLLong)
	}
	sets := [][]string{nil}
	if hasBreakpoints {
		sets = append(sets, []string{"system"}, []string{"system", "message:-1"})
	}
	best := core.CachePlan{TTL: core.CacheTTLShort, AffinitySplit: 1}
	none, err := run(&best)
	if err != nil {
		return nil, err
	}
	bestRun := none
	runs := map[string]core.CacheSimulatedRun{} // by lifetime and breakpoints
	for _, ttl := range ttls {
		for _, set := range sets[1:] {
			p := core.CachePlan{TTL: ttl, Breakpoints: set, AffinitySplit: 1}
			r, err := run(&p)
			if err != nil {
				return nil, err
			}
			runs[ttl+" "+leversLabel(set)] = r
			if leversCheaper(r, bestRun) {
				best, bestRun = p, r
			}
		}
	}
	at := func(ttl string, set []string) core.CacheSimulatedRun {
		if len(set) == 0 {
			return none
		}
		return runs[ttl+" "+leversLabel(set)]
	}
	for _, ttl := range ttls {
		row("ttl", ttl, at(ttl, best.Breakpoints))
	}
	for _, set := range sets {
		row("breakpoints", leversLabel(set), at(best.TTL, set))
	}

	// Affinity, when a vendor of the route keeps the calls of one key together; none is the plan chosen so far.
	if hasAffinity {
		values := []string{"none", "signature"}
		for _, v := range []string{"tenant", "entity", "session"} {
			if slices.ContainsFunc(w.pcs, func(pc core.PrefixCall) bool { return leversValue(pc, v) != "" }) {
				values = append(values, v)
			}
		}
		base, baseRun := best, bestRun
		best.Affinity = "none"
		for _, v := range values {
			r := baseRun
			if v != "none" {
				p := base
				p.Affinity = v
				if r, err = run(&p); err != nil {
					return nil, err
				}
				if leversCheaper(r, bestRun) {
					best, bestRun = p, r
				}
			}
			row("affinity", v, r)
		}
		// The split, when the busiest key of the chosen affinity reaches a vendor's overflow_rpm in a minute.
		if best.Affinity != "none" && rpm > 0 && leversBusiestKey(leversApplied(w, best)) >= rpm {
			row("affinity_split", "1", bestRun)
			base := best
			for _, k := range []int{2, 4, 8} {
				p := base
				p.AffinitySplit = k
				r, err := run(&p)
				if err != nil {
					return nil, err
				}
				row("affinity_split", strconv.Itoa(k), r)
				if leversCheaper(r, bestRun) {
					best, bestRun = p, r
				}
			}
		}
	}

	// Warm first: shown, never chosen. It is on whenever the operation holds calls, so the plan's run then has it.
	warm := best
	warm.WarmFirst = true
	warmRun, err := run(&warm)
	if err != nil {
		return nil, err
	}
	row("warm_first", "on", warmRun)
	if w.hold > 0 {
		best, bestRun = warm, warmRun
	}
	plan := leversClone(best)
	bestRun.Plan = &plan
	ch.Best = bestRun
	l.log.Debug("cache levers", "project", project, "operation", operation, "variant", w.variant, "calls", w.total,
		"baseline_read_share", ch.Baseline.ReadShare, "read_share", ch.Best.ReadShare)
	return ch, nil
}

// leversWindow is what the runs of one window share.
type leversWindow struct {
	variant string
	total   int64                 // the window's calls
	pcs     []core.PrefixCall     // the newest leversMaxCalls of them, oldest first
	calls   []sim.Call            // pcs as recorded
	vendors map[string]sim.Vendor // each vendor of the calls
	route   []core.PromptCacheRules
	hold    time.Duration // the operation's hold_ms
	scale   float64       // total / kept: a run's cost stands for the whole window
	days    float64       // the days the window spans: from its oldest counted call to its end, at least 1
}

// leversLoad checks the window, reads its calls and builds what the runs need.
func (l *Levers) leversLoad(ctx context.Context, project, operation, variant string, since, until time.Time) (leversWindow, error) {
	if until.IsZero() {
		until = l.clock.Now()
	}
	if since.IsZero() {
		since = until.Add(-leversDefaultWindow)
	}
	if !until.After(since) {
		return leversWindow{}, core.Errorf(core.ErrInvalid, "until must be after since")
	}
	if until.Sub(since) > leversMaxWindow {
		return leversWindow{}, core.Errorf(core.ErrInvalid, "the window is at most 31 days")
	}
	snap, err := l.reg.Snapshot(project)
	if err != nil {
		return leversWindow{}, err
	}
	if _, ok := snap.Operations[operation]; !ok {
		return leversWindow{}, core.Errorf(core.ErrNotFound, "no operation %s", operation)
	}
	w := leversWindow{variant: variant, scale: 1, days: 1}
	read := func(variant string) ([]core.PrefixCall, error) {
		return l.store.PrefixCalls(ctx, core.PrefixQuery{Project: project, Operation: operation, Variant: variant,
			Since: since, Until: until, Limit: leversReadLimit})
	}
	// skip is a call simulate does not count: its last attempt failed, reached no vendor or ran on the batch lane.
	skip := func(pc core.PrefixCall) bool {
		return pc.Status != "ok" || pc.Vendor == "" || pc.Lane == core.LaneBatch
	}
	if variant == "" {
		all, err := read("")
		if err != nil {
			return leversWindow{}, err
		}
		if w.variant = leversBusiestVariant(slices.DeleteFunc(all, skip)); w.variant == "" {
			return w, nil
		}
	}
	pcs, err := read(w.variant)
	if err != nil {
		return leversWindow{}, err
	}
	// At the limit the store kept only the newest calls, so the window is cut to the whole hours they cover
	// (spec 7: newest whole hours first): the calls counted and the days they span stay the same stretch.
	if len(pcs) >= leversReadLimit {
		start := leversReadStart(pcs, until)
		pcs = slices.DeleteFunc(pcs, func(pc core.PrefixCall) bool { return pc.StartedAt.Before(start) })
	}
	// A row the simulator refuses would fail every run of the window: it is left out and counted.
	refused := 0
	pcs = slices.DeleteFunc(pcs, func(pc core.PrefixCall) bool {
		if _, ok := snap.Vendors[pc.Vendor]; skip(pc) || !ok {
			return true
		}
		if !leversValid(pc) {
			refused++
			return true
		}
		return false
	})
	if refused > 0 {
		l.log.Debug("cache levers: left out recorded calls the simulator refuses", "project", project,
			"operation", operation, "variant", w.variant, "calls", refused)
	}
	if len(pcs) == 0 {
		return w, nil
	}
	res, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: project, Operation: operation, Variant: w.variant})
	if err != nil {
		return leversWindow{}, err
	}
	w.hold = res.Settings.Cache.Hold()
	for _, tier := range res.Model.Route {
		for _, rv := range tier.Vendors {
			if v, ok := snap.Vendors[rv.Vendor]; ok {
				w.route = append(w.route, rv.CacheRules(v.Adapter))
			}
		}
	}

	slices.SortStableFunc(pcs, func(a, b core.PrefixCall) int { return a.AttemptAt.Compare(b.AttemptAt) })
	w.total = int64(len(pcs))
	// The cost a day is over the days the calls span (spec 4.6), from the oldest to the window's end and at least
	// one: an operation with an hour of traffic in a 7-day window is not charged a seventh of it a day.
	oldest := slices.MinFunc(pcs, func(a, b core.PrefixCall) int { return a.StartedAt.Compare(b.StartedAt) }).StartedAt
	w.days = max(1, until.Sub(oldest).Hours()/24)
	if len(pcs) > leversMaxCalls {
		pcs = pcs[len(pcs)-leversMaxCalls:]
	}
	w.scale = float64(w.total) / float64(len(pcs))
	w.pcs = pcs
	w.calls = make([]sim.Call, len(pcs))
	for i, pc := range pcs {
		w.calls[i] = sim.FromPrefixCall(pc, leversTokensPerByte(pc))
	}
	if w.vendors, err = l.leversVendors(ctx, project, snap, res, pcs); err != nil {
		return leversWindow{}, err
	}
	return w, nil
}

// leversVendors builds one sim.Vendor per vendor of the calls: its adapter, the rules and price of its first
// entry in the route (the model's price when it is not there or sets none), and the newest fit of the vendor
// model most of its calls ran on (1 replica, stickiness 1 without one).
func (l *Levers) leversVendors(ctx context.Context, project string, snap *core.Snapshot, res *core.Resolved,
	pcs []core.PrefixCall) (map[string]sim.Vendor, error) {
	fits, err := l.store.ListCacheCalibrations(ctx, project)
	if err != nil && !errors.Is(err, store.ErrNotBuilt) {
		return nil, err
	}
	models := map[string]map[string]int{} // vendor -> vendor model -> calls
	for _, pc := range pcs {
		if models[pc.Vendor] == nil {
			models[pc.Vendor] = map[string]int{}
		}
		models[pc.Vendor][pc.VendorModel]++
	}
	out := make(map[string]sim.Vendor, len(models))
	for name, counts := range models {
		adapter := snap.Vendors[name].Adapter
		v := sim.Vendor{Adapter: adapter, Rules: *core.DefaultPromptCacheRules(adapter), Replicas: 1, Stickiness: 1, Price: res.Model.Price}
	route:
		for _, tier := range res.Model.Route {
			for _, rv := range tier.Vendors {
				if rv.Vendor == name {
					v.Rules = rv.CacheRules(adapter)
					if rv.Price != nil {
						v.Price = *rv.Price
					}
					break route
				}
			}
		}
		model, most := "", -1
		for m, n := range counts {
			if n > most || (n == most && m < model) {
				model, most = m, n
			}
		}
		var fit *core.CacheCalibration
		for i := range fits {
			f := &fits[i]
			if f.Vendor == name && f.VendorModel == model && (fit == nil || f.ComputedAt.After(fit.ComputedAt)) {
				fit = f
			}
		}
		if fit != nil {
			v.Replicas, v.Stickiness = fit.Replicas, fit.Stickiness
		}
		out[name] = v
	}
	return out, nil
}

// leversRun replays the window: as recorded when plan is nil, else with the plan applied, and with warm
// first held at the operation's hold_ms (5 s when 0) when the plan has it.
func (l *Levers) leversRun(w leversWindow, plan *core.CachePlan) (core.CacheSimulatedRun, error) {
	var out core.CacheSimulatedRun
	if plan != nil {
		p := leversClone(*plan)
		out.Plan = &p
	}
	if len(w.calls) == 0 {
		return out, nil
	}
	calls, opts := w.calls, sim.Options{Mode: sim.ModeReplay}
	if plan != nil {
		calls = leversApplied(w, *plan)
		if plan.WarmFirst {
			opts.WarmFirst, opts.Hold = true, cmp.Or(w.hold, leversDefaultHold)
		}
	}
	res, err := l.run(sim.Input{Calls: calls, Vendors: w.vendors, Options: opts})
	if err != nil {
		return out, err
	}
	var held time.Duration
	for _, c := range res.Calls {
		held += c.Held
	}
	out.ReadShare, out.WriteShare = res.ReadShare, res.WriteShare
	out.InputCostUSDDay = res.Cost.Total * w.scale / w.days
	out.AddedWaitMS = int64(math.Round(float64(held) / float64(len(res.Calls)) / float64(time.Millisecond)))
	return out, nil
}

// leversApplied is the window's calls with plan applied.
func leversApplied(w leversWindow, plan core.CachePlan) []sim.Call {
	calls := make([]sim.Call, len(w.calls))
	for i := range w.calls {
		calls[i] = leversApply(w.calls[i], w.pcs[i], plan)
	}
	return calls
}

// leversApply applies plan to a recorded call, as the apply step applies it to a live one. A call that ran
// under a plan carries that plan's hints and key, which the caller's cannot be told apart from, so the plan
// simulated replaces them all; a call that ran under none keeps the caller's. Breakpoints go only where the
// start has none, the key only where it has none. It copies every slice it changes.
func leversApply(c sim.Call, pc core.PrefixCall, plan core.CachePlan) sim.Call {
	if pc.CachePlanID > 0 {
		c.Breakpoints, c.Affinity = nil, 0
	}
	if len(c.Breakpoints) == 0 && len(plan.Breakpoints) > 0 {
		ttl := cmp.Or(plan.TTL, core.CacheTTLShort)
		var bps []core.Breakpoint
		for _, pos := range plan.Breakpoints {
			mark := -1
			switch pos {
			case "system":
				if c.Signature != 0 {
					mark = slices.IndexFunc(c.Marks, func(m core.Mark) bool { return m.PartEnd && m.Hash == c.Signature })
				}
			case "message:-1":
				mark = len(c.Marks) - 1
			}
			if mark >= 0 {
				bps = append(bps, core.Breakpoint{Mark: mark, TTL: ttl})
			}
		}
		slices.SortFunc(bps, func(a, b core.Breakpoint) int { return a.Mark - b.Mark })
		c.Breakpoints = slices.CompactFunc(bps, func(a, b core.Breakpoint) bool { return a.Mark == b.Mark })
	}
	if c.Affinity == 0 {
		c.Affinity = leversKey(pc, plan)
	}
	return c
}

// leversKey is the key plan gives a call that sent none; 0 is no key. The tenant, entity and session keys
// are FNV-1a 64 hashes; a split of k mixes in the call id's hash modulo k, so a call always gets the
// same sub-key and one key spreads over at most k.
func leversKey(pc core.PrefixCall, plan core.CachePlan) uint64 {
	var key uint64
	switch plan.Affinity {
	case "signature":
		key = pc.Signature
	case "tenant", "entity", "session":
		if v := leversValue(pc, plan.Affinity); v != "" {
			key = leversFNV(plan.Affinity[:1] + ":" + v)
		}
	}
	if key == 0 || plan.AffinitySplit <= 1 {
		return key
	}
	var b [9]byte
	binary.BigEndian.PutUint64(b[:8], key)
	b[8] = byte(leversFNV(pc.CallID) % uint64(plan.AffinitySplit))
	return leversFNV(string(b[:]))
}

// leversValue is the call's tenant, entity or session id.
func leversValue(pc core.PrefixCall, affinity string) string {
	switch affinity {
	case "tenant":
		return pc.Tenant
	case "entity":
		return pc.Entity
	case "session":
		return pc.SessionID
	}
	return ""
}

// leversFNV is the FNV-1a 64 hash of s.
func leversFNV(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

// leversTokensPerByte is a call's own ratio: its usage's prompt tokens over its prompt bytes, the
// simulator's default when either is 0.
func leversTokensPerByte(pc core.PrefixCall) float64 {
	u := pc.Usage
	tokens := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens
	if tokens <= 0 || pc.PromptBytes <= 0 {
		return sim.DefaultTokensPerByte
	}
	return float64(tokens) / float64(pc.PromptBytes)
}

// leversReadStart is where a window starts when the store answered only its newest calls: the newest whole
// hours back from until that begin after the oldest call read, since calls at that very instant may have been
// cut. When the calls read span an hour or less, it is the oldest call's start.
func leversReadStart(pcs []core.PrefixCall, until time.Time) time.Time {
	oldest := slices.MinFunc(pcs, func(a, b core.PrefixCall) int { return a.StartedAt.Compare(b.StartedAt) }).StartedAt
	hours := (until.Sub(oldest) - 1) / time.Hour // the whole hours that fit after oldest
	if hours < 1 {
		return oldest
	}
	return until.Add(-hours * time.Hour)
}

// leversValid reports whether sim.Run takes a recorded call: the simulator's checks of one call that a
// recorded row can fail (its tokens per byte and vendor are set by the levers).
func leversValid(pc core.PrefixCall) bool {
	if pc.LatencyMS < 0 || pc.TTFTMS < 0 || pc.PromptBytes < 0 {
		return false
	}
	for j, m := range pc.Marks {
		if m.Offset < 0 || m.Offset > pc.PromptBytes || (j > 0 && m.Offset < pc.Marks[j-1].Offset) {
			return false
		}
	}
	for _, b := range pc.Breakpoints {
		if b.Mark < 0 || b.Mark >= len(pc.Marks) || (b.TTL != core.CacheTTLShort && b.TTL != core.CacheTTLLong) {
			return false
		}
	}
	return true
}

// leversBusiestVariant is the variant with the most calls, ties by name; "" when there are none.
func leversBusiestVariant(pcs []core.PrefixCall) string {
	counts := map[string]int{}
	for _, pc := range pcs {
		counts[pc.Variant]++
	}
	best, most := "", 0
	for v, n := range counts {
		if n > most || (n == most && v < best) {
			best, most = v, n
		}
	}
	return best
}

// leversBusiestKey is the most calls of one key that start within one minute. The calls are in start order.
func leversBusiestKey(calls []sim.Call) int {
	starts := map[uint64][]time.Time{}
	most := 0
	for _, c := range calls {
		if c.Affinity == 0 {
			continue
		}
		s := starts[c.Affinity]
		n := 0
		for n < len(s) && !s[n].After(c.Start.Add(-time.Minute)) {
			n++
		}
		s = append(s[n:], c.Start)
		starts[c.Affinity] = s
		most = max(most, len(s))
	}
	return most
}

// leversCheaper reports whether a costs less a day than b by more than the tie margin.
func leversCheaper(a, b core.CacheSimulatedRun) bool {
	return a.InputCostUSDDay < b.InputCostUSDDay-leversTie
}

// leversLabel is a breakpoints value of the levers table: "none", "system" or "system,message:-1".
func leversLabel(set []string) string {
	if len(set) == 0 {
		return "none"
	}
	return strings.Join(set, ",")
}

// leversClone is p with its own copy of the breakpoints.
func leversClone(p core.CachePlan) core.CachePlan {
	p.Breakpoints = slices.Clone(p.Breakpoints)
	return p
}
