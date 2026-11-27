// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/respcache"
)

// Explain (cache spec 4.10): why one call read what it did from bobr's response cache and from the vendor's
// prompt cache. The answer holds positions, counts, ids and reasons, never text, keys or hashes.

const (
	explainCallRows      = 500  // the attempts of one call read
	explainNearestLimit  = 50   // the stored entries a miss is compared with
	explainPreviousLimit = 2000 // the previous calls a fingerprint is compared with
)

// Explainer is the cache's core.CacheExplainer.
type Explainer struct {
	store core.Store
	reg   interface {
		Snapshot(project string) (*core.Snapshot, error)
	}
	log *slog.Logger
}

var _ core.CacheExplainer = (*Explainer)(nil)

// NewExplainer builds the explainer. reg is the registry (p.Registry in wire.go).
func NewExplainer(st core.Store, reg interface {
	Snapshot(project string) (*core.Snapshot, error)
}, log *slog.Logger) *Explainer {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Explainer{store: st, reg: reg, log: log}
}

// Explain answers why one call of the project read what it did from each cache. A call the project does not
// have is an error wrapping core.ErrNotFound. A call with no fingerprint has no prompt half, and no nearest entry.
func (e *Explainer) Explain(ctx context.Context, project, callID string) (*core.CacheExplanation, error) {
	notFound := core.Errorf(core.ErrNotFound, "call %s not found", callID)
	if !core.ValidID(callID) {
		return nil, notFound
	}
	rows, _, err := e.store.ListCalls(ctx, project, core.CallFilter{CallID: callID, Limit: explainCallRows})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, notFound
	}
	row := slices.MinFunc(rows, func(a, b core.CallRow) int { return cmp.Compare(a.Attempt, b.Attempt) })
	out := &core.CacheExplanation{CallID: callID, ResponseCache: core.ResponseCacheExplanation{
		Status: cmp.Or(row.CacheStatus, core.CacheOff), Reason: row.CacheReason}}

	fp, err := e.store.GetFingerprint(ctx, project, callID)
	if errors.Is(err, core.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	snap, err := e.reg.Snapshot(project)
	if err != nil {
		return nil, err
	}
	// The call's config as the registry resolves it now. When it no longer resolves (the operation, its variant
	// or its model left the registry), the policy is nil and each vendor's rules are its adapter's.
	rs, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: project, Operation: row.Operation, Variant: row.Variant,
		Type: row.Type, Tenant: row.Tenant, Entity: row.Entity, UnitKey: row.UnitKey})
	if err != nil {
		e.log.Debug("cache explain: the call's operation does not resolve", "project", project, "call_id", callID, "error", err)
		rs = nil
	}

	if out.ResponseCache.Status == core.CacheMiss {
		if out.ResponseCache.Nearest, err = e.explainNearest(ctx, project, row, rs, fp.Parts); err != nil {
			return nil, err
		}
	}
	if out.PromptCache, err = e.explainPrompt(ctx, project, snap, rs, *fp); err != nil {
		return nil, err
	}
	return out, nil
}

// explainNearest is the stored entry of the call's scope, operation and variant whose component hashes differ
// from the call's in the fewest components, the newest on a tie; nil when there is none. The call's own entry
// does not count.
func (e *Explainer) explainNearest(ctx context.Context, project string, row core.CallRow, rs *core.Resolved,
	parts core.ComponentHashes) (*core.CacheNearestEntry, error) {
	var pol *core.CachePolicy
	if rs != nil {
		pol = rs.Settings.Cache
	}
	entries, err := e.store.NearestCacheEntries(ctx, project, respcache.Scope(pol, row.Tenant), row.Operation, row.Variant,
		explainNearestLimit)
	if err != nil {
		return nil, err
	}
	var best *core.CacheNearestEntry
	for _, en := range entries { // newest first: a later entry replaces it only with fewer differences
		if en.SourceCallID == row.CallID {
			continue
		}
		if d := parts.Differs(en.Parts); best == nil || len(d) < len(best.Differs) {
			best = &core.CacheNearestEntry{SourceCallID: en.SourceCallID, StoredAt: en.CreatedAt, Differs: d}
		}
	}
	return best, nil
}

// explainVendor is what explain knows of one vendor's prompt cache for a call.
type explainVendor struct {
	adapter string
	rules   core.PromptCacheRules
	cached  bool // the vendor has a prompt cache: its mode is not none and the capabilities in force set prompt_cache
}

// explainRules is the prompt cache of vendor at vendorModel: the route vendor of that name in the call's effective
// route (the one at vendorModel first), its rules or its adapter's; a vendor no longer in the route has its
// adapter's defaults, and a vendor not in the registry none. rs is nil when the call no longer resolves; then only
// the rules' mode decides whether the vendor caches.
func explainRules(snap *core.Snapshot, rs *core.Resolved, vendor, vendorModel string) explainVendor {
	spec, known := snap.Vendors[vendor]
	adapter := spec.Adapter
	if rs == nil {
		if !known {
			return explainVendor{rules: core.PromptCacheRules{Mode: core.PromptCacheNone}}
		}
		rules := *core.DefaultPromptCacheRules(adapter)
		return explainVendor{adapter: adapter, rules: rules, cached: rules.Mode != core.PromptCacheNone}
	}
	if ep, ok := rs.Vendors[vendor]; ok {
		adapter, known = ep.Adapter, true
	}
	var rv *core.RouteVendor
	for _, tier := range rs.Model.Route {
		for i := range tier.Vendors {
			if c := &tier.Vendors[i]; c.Vendor == vendor && (rv == nil || c.VendorModel == vendorModel && rv.VendorModel != vendorModel) {
				rv = c
			}
		}
	}
	caps := rs.Model.Capabilities
	var rules core.PromptCacheRules
	switch {
	case rv != nil:
		rules = rv.CacheRules(adapter)
		if rv.Capabilities != nil {
			caps = *rv.Capabilities
		}
	case known:
		rules = *core.DefaultPromptCacheRules(adapter)
	default:
		return explainVendor{rules: core.PromptCacheRules{Mode: core.PromptCacheNone}}
	}
	return explainVendor{adapter: adapter, rules: rules, cached: rules.Mode != core.PromptCacheNone && caps.PromptCache}
}

// explainPrompt is the prompt half for the call's fingerprint c.
func (e *Explainer) explainPrompt(ctx context.Context, project string, snap *core.Snapshot, rs *core.Resolved,
	c core.PrefixCall) (*core.PromptCacheExplanation, error) {
	out := &core.PromptCacheExplanation{Vendor: c.Vendor, ReadTokens: c.Usage.CacheReadTokens}
	prev, err := e.store.PreviousPrefixCalls(ctx, project, c.Operation, c.StartedAt, explainPreviousLimit)
	if err != nil {
		return nil, err
	}
	v := explainRules(snap, rs, c.Vendor, c.VendorModel)
	p, shared := explainPrevious(c, v, prev)
	if p != nil {
		out.PreviousCallID = p.CallID
		out.SharedTokens = explainSharedTokens(c, shared)
		out.FirstDifference = shared
		if shared >= c.PromptBytes {
			out.FirstDifference = -1
		}
	}
	out.ModeledTokens = e.explainModeled(ctx, project, snap, rs, prev, c)
	out.Cause = explainCause(c, v, p, shared, out.SharedTokens)
	return out, nil
}

// explainShared is the shared length of two prompts' marks, both sorted by offset: the largest offset at which
// both have a mark with the same hash. ok is false when they have no such mark.
func explainShared(a, b []core.Mark) (shared int, ok bool) {
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case a[i].Offset < b[j].Offset:
			i++
		case a[i].Offset > b[j].Offset:
			j++
		default:
			if a[i].Hash == b[j].Hash {
				shared, ok = a[i].Offset, true
			}
			i++
			j++
		}
	}
	return shared, ok
}

// explainPrevious is the previous call explain names for c, and the bytes they share: of the calls whose entry c
// could have read on its vendor v (explainReadable), the one sharing the longest prefix with c; when there is none,
// of every previous call. prev is newest first, each a call that succeeded; the latest wins a tie. nil when no
// previous call shares a mark with c. A call c could have read gives the cause worth acting on (other_replica or
// prefix_changed), where an older call sharing more would only say expired.
func explainPrevious(c core.PrefixCall, v explainVendor, prev []core.PrefixCall) (*core.PrefixCall, int) {
	var best, readable *core.PrefixCall
	most, mostReadable := 0, 0
	for i := range prev {
		s, ok := explainShared(prev[i].Marks, c.Marks)
		if !ok {
			continue
		}
		if best == nil || s > most {
			best, most = &prev[i], s
		}
		if (readable == nil || s > mostReadable) && explainReadable(c, v, prev[i], explainSharedTokens(c, s)) {
			readable, mostReadable = &prev[i], s
		}
	}
	if readable != nil {
		return readable, mostReadable
	}
	return best, most
}

// explainReadable reports whether c could have read p's entry on c's vendor v: p ran on that vendor, the two share
// at least the vendor's minimum (and at least one token), and p's entry was readable and not expired when c's
// attempt started.
func explainReadable(c core.PrefixCall, v explainVendor, p core.PrefixCall, sharedTokens int64) bool {
	return p.Vendor == c.Vendor && sharedTokens > 0 && sharedTokens >= int64(v.rules.MinTokens) && explainTiming(c, v, p) == ""
}

// explainSharedTokens is shared bytes of c's prompt in tokens, at c's own tokens per byte.
func explainSharedTokens(c core.PrefixCall, shared int) int64 {
	return int64(math.Round(float64(shared) * explainTokensPerByte(c)))
}

// explainPromptTokens is the prompt tokens the ledger holds for a call's last attempt: its four prompt counts.
func explainPromptTokens(pc core.PrefixCall) int64 {
	u := pc.Usage
	return u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens
}

// explainTokensPerByte is a call's own prompt tokens over its prompt bytes, 0.25 when either is 0.
func explainTokensPerByte(pc core.PrefixCall) float64 {
	if t := explainPromptTokens(pc); t > 0 && pc.PromptBytes > 0 {
		return float64(t) / float64(pc.PromptBytes)
	}
	return sim.DefaultTokensPerByte
}

// explainModeled is the tokens the simulator says c reads when it replays the previous calls (prev is newest
// first) and c, each at its own tokens per byte, each vendor model as its own cache under its vendor's rules and
// newest fit (replicas 1 and stickiness 1 without one). A simulator error is logged at Debug and gives 0.
func (e *Explainer) explainModeled(ctx context.Context, project string, snap *core.Snapshot, rs *core.Resolved,
	prev []core.PrefixCall, c core.PrefixCall) int64 {
	fits := map[[2]string]core.CacheCalibration{}
	if list, err := e.store.ListCacheCalibrations(ctx, project); err == nil {
		for _, f := range list {
			k := [2]string{f.Vendor, f.VendorModel}
			if old, ok := fits[k]; !ok || f.ComputedAt.After(old.ComputedAt) {
				fits[k] = f
			}
		}
	}
	in := sim.Input{Vendors: map[string]sim.Vendor{}, Options: sim.Options{Mode: sim.ModeReplay}}
	add := func(pc core.PrefixCall) {
		key := pc.Vendor + "\x00" + pc.VendorModel
		if _, ok := in.Vendors[key]; !ok {
			ev := explainRules(snap, rs, pc.Vendor, pc.VendorModel)
			v := sim.Vendor{Adapter: ev.adapter, Rules: ev.rules, Replicas: 1, Stickiness: 1}
			if !ev.cached {
				v.Rules = core.PromptCacheRules{Mode: core.PromptCacheNone}
			}
			if f, ok := fits[[2]string{pc.Vendor, pc.VendorModel}]; ok && f.Replicas > 0 && f.Stickiness >= 0 && f.Stickiness <= 1 {
				v.Replicas, v.Stickiness = f.Replicas, f.Stickiness
			}
			in.Vendors[key] = v
		}
		call := sim.FromPrefixCall(pc, explainTokensPerByte(pc))
		call.Vendor = key
		in.Calls = append(in.Calls, call)
	}
	for i := len(prev) - 1; i >= 0; i-- {
		add(prev[i])
	}
	add(c)
	res, err := sim.Run(in)
	if err != nil {
		e.log.Debug("cache explain: the simulator refused the calls", "project", project, "call_id", c.CallID, "error", err)
		return 0
	}
	return int64(math.Round(res.Calls[len(res.Calls)-1].ReadTokens))
}

// explainCause is the first cause that holds, in the order of cache spec 4.10, for call c on vendor v, given the
// previous call p (nil for none) sharing shared bytes, sharedTokens tokens, with it.
func explainCause(c core.PrefixCall, v explainVendor, p *core.PrefixCall, shared int, sharedTokens int64) core.CacheMissCause {
	minTokens := int64(v.rules.MinTokens)
	prompt := explainPromptTokens(c)
	if prompt == 0 { // the vendor reported no usage: the default ratio stands in
		prompt = int64(math.Round(float64(c.PromptBytes) * sim.DefaultTokensPerByte))
	}
	switch {
	case c.Usage.CacheReadTokens > 0:
		return core.CauseHit
	case !v.cached:
		return core.CauseNoCache
	case prompt < minTokens:
		return core.CauseBelowMinimum
	case p == nil, sharedTokens < minTokens, minTokens == 0 && sharedTokens == 0:
		return core.CauseFirstCall
	case p.Vendor != c.Vendor:
		return core.CauseOtherVendor
	}
	if cause := explainTiming(c, v, *p); cause != "" {
		return cause
	}
	if v.rules.Mode == core.PromptCacheBreakpoints && !explainCachePoint(*p, v.adapter, shared) {
		return core.CausePrefixChanged
	}
	return core.CauseOtherReplica
}

// explainTiming is in_flight when p's entry on vendor v was not readable yet when c's attempt started, expired when
// its lifetime had ended by then, else "".
func explainTiming(c core.PrefixCall, v explainVendor, p core.PrefixCall) core.CacheMissCause {
	end := p.AttemptAt.Add(time.Duration(p.LatencyMS) * time.Millisecond)
	readable := end
	if v.rules.ReadableAt == core.ReadableAtFirstByte && p.TTFTMS > 0 {
		readable = p.AttemptAt.Add(time.Duration(p.TTFTMS) * time.Millisecond)
	}
	if readable.After(c.AttemptAt) {
		return core.CauseInFlight
	}
	ttl := v.rules.TTLSeconds
	if v.rules.LongTTLSeconds > 0 && slices.ContainsFunc(p.Breakpoints, func(b core.Breakpoint) bool { return b.TTL == core.CacheTTLLong }) {
		ttl = v.rules.LongTTLSeconds
	}
	if c.AttemptAt.Sub(end) > explainSeconds(ttl) {
		return core.CauseExpired
	}
	return ""
}

// explainCachePoint reports whether a cache point of p lies within the first shared bytes: one of its breakpoints
// on a mark at or below shared, or, for a keyed call with no breakpoint to an anthropic vendor (which the adapter
// sends one at the prompt's end), its prompt length.
func explainCachePoint(p core.PrefixCall, adapter string, shared int) bool {
	if len(p.Breakpoints) == 0 {
		return p.Affinity != 0 && adapter == "anthropic" && p.PromptBytes <= shared
	}
	return slices.ContainsFunc(p.Breakpoints, func(b core.Breakpoint) bool {
		return b.Mark >= 0 && b.Mark < len(p.Marks) && p.Marks[b.Mark].Offset <= shared
	})
}

// explainSeconds is n seconds as a duration, the largest duration when that does not fit.
func explainSeconds(n int) time.Duration {
	if int64(n) > math.MaxInt64/int64(time.Second) {
		return math.MaxInt64
	}
	return time.Duration(n) * time.Second
}
