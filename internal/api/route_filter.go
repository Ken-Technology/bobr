// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// Step 3a's route filters. Each leaves out of one call's route the entries that cannot take the call, before the rate
// limits, the cache plan and the routers see the route, as a resolver leaves out an entry for a static reason: the
// engine, a pool, a budget and the session pin see a shorter route. Every call type runs them. A filter is built only
// when an entry of the route has a rule it reads, so a route with none costs one look per entry and changes nothing.
// Today there are two: max_input_tokens (inputLimit), then rate limits at entry (entryRateLimit), which leaves out
// every entry or none.

// A routeFilter is one rule of step 3a, built for one call.
type routeFilter struct {
	// leaves reports whether the call leaves rv, an entry of route tier tier, out of its route.
	leaves func(ctx context.Context, tier int, rv core.RouteVendor) bool
	// whole leaves out every entry or none: the entries leaves reports only when it reports the route's last ones.
	// When it reports some and not all, they stay in the route, the routers get them (core.RouteHints.RateFull), and
	// stay records them on res.
	whole bool
	stay  func(res *CallResult, out []core.RouteVendor)
	// left records on res the entries out it left out, in route order: the rows' note on them, for one. With last
	// they were the route's last entries, and it returns the call's error, never nil: the call is refused and sends
	// nothing. Else it returns nil.
	left func(res *CallResult, out []core.RouteVendor, last bool) error
}

// routeFilters are the filters step 3a runs for a call, in order: the call's input against each entry's
// max_input_tokens, then each entry's rate limit at entry. snap is the snapshot the call resolved on, req the chat
// request (nil for a call Do makes), and in the call.
func (a *API) routeFilters(snap *core.Snapshot, rs *core.Resolved, req *core.Request, in *CallInput) []routeFilter {
	var fs []routeFilter
	if f, ok := a.inputLimit(snap, rs, req, in.InputSize); ok {
		fs = append(fs, f)
	}
	if f, ok := a.entryRateLimit(snap, rs, in); ok {
		fs = append(fs, f)
	}
	return fs
}

// filterRoute is route without each entry leaves reports true for, and those entries in route order. A tier left
// with no entry stays, empty and with no pool, so tier numbers hold; the slices are new, and route's are never
// written. With no entry left out it is route itself and nil.
func filterRoute(ctx context.Context, route []core.Tier,
	leaves func(ctx context.Context, tier int, rv core.RouteVendor) bool) (kept []core.Tier, out []core.RouteVendor) {
	kept = make([]core.Tier, len(route))
	for i, t := range route {
		var vs []core.RouteVendor
		for _, rv := range t.Vendors {
			if leaves(ctx, i, rv) {
				out = append(out, rv)
			} else {
				vs = append(vs, rv)
			}
		}
		if len(vs) > 0 {
			kept[i] = core.Tier{Vendors: vs, Pool: t.Pool}
		}
	}
	if out == nil {
		return route, nil
	}
	return kept, out
}

// inputLimit is the max_input_tokens filter: it leaves out each entry whose limit the call's input estimate there is
// over (core.RouteVendor.OverInput). A chat call's estimate is its request's (inputEstimate), made once, the same at
// every entry. A call Do makes is estimated at each entry that sets the field by size, with the entry's target and
// adapter, since what an entry sends can differ: an evaluation sends a chat request through via chat, and its own
// body, which a mapped vendor's mapping shapes, elsewhere. An entry size cannot estimate stays. false when no entry of
// the route sets max_input_tokens, or the call has neither a request nor a size: nothing is estimated.
func (a *API) inputLimit(snap *core.Snapshot, rs *core.Resolved, req *core.Request,
	size func(context.Context, core.Adapter, core.Target) (int, bool)) (routeFilter, bool) {
	if req == nil && size == nil || !inputLimited(rs.Model.Route) {
		return routeFilter{}, false
	}
	chat := -1   // the chat request's estimate, once made
	var ns []int // the estimate at each entry left out, in route order
	estimate := func(ctx context.Context, tier int, rv core.RouteVendor) (int, bool) {
		if req != nil {
			if chat < 0 {
				chat = inputEstimate(req)
			}
			return chat, true
		}
		t, err := simple.TargetFor(snap, rs.ModelName, tier, rv)
		if err != nil {
			return 0, false
		}
		ad := a.p.Adapters[t.Adapter]
		if ad == nil {
			return 0, false
		}
		return size(ctx, ad, t)
	}
	return routeFilter{
		leaves: func(ctx context.Context, tier int, rv core.RouteVendor) bool {
			if rv.MaxInputTokens == nil {
				return false
			}
			n, ok := estimate(ctx, tier, rv)
			if !ok || !rv.OverInput(n) {
				return false
			}
			ns = append(ns, n)
			return true
		},
		left: func(res *CallResult, out []core.RouteVendor, last bool) error {
			res.LeftOut = append(res.LeftOut, out...)
			res.inputNote = joinNotes(res.inputNote, leftOutNote(out, ns))
			res.leftOut = res.inputNote
			if !last {
				return nil
			}
			res.overInput = true
			lo, hi := slices.Min(ns), slices.Max(ns)
			about := fmt.Sprint(lo)
			if hi != lo {
				about = fmt.Sprintf("%d to %d", lo, hi)
			}
			return &core.VendorError{Kind: core.ErrContextLength,
				Message: "bobr: the input is about " + about + " tokens, over every route entry's max_input_tokens"}
		},
	}, true
}

// entryRateLimit is the filter of the rate limits at entry: when the bucket of the rate limit at entry that each entry
// left names (core.RouteVendor.RateLimit) holds no request for the call now (core.RateLimiter.Room), it leaves every
// entry out, and the call is refused as a full rate limit refuses one: 429 rate_limited, with the wait until the
// first of their buckets has room (rateRefusal). Else it leaves out none: a bucket full now may have room by the time
// the route reaches its entry, after a wait or a slow try elsewhere, so the try decides (limitTry), and an entry it
// refuses is left out then (CallResult.rateLeft). The entries full now go to the routers (core.RouteHints.RateFull),
// so that a pool does not queue for a member the try would refuse. It takes nothing. false when no entry of the
// route names a rate limit, or the call is of a type the field does not apply to (entryBucket).
func (a *API) entryRateLimit(snap *core.Snapshot, rs *core.Resolved, in *CallInput) (routeFilter, bool) {
	if !entryRateLimited(in.Type) || !slices.ContainsFunc(rs.Model.Route, func(t core.Tier) bool {
		return slices.ContainsFunc(t.Vendors, func(rv core.RouteVendor) bool { return rv.RateLimit != "" })
	}) {
		return routeFilter{}, false
	}
	var fulls []entryFull // at each entry left out, in route order
	return routeFilter{
		whole: true,
		leaves: func(_ context.Context, _ int, rv core.RouteVendor) bool {
			b, ok := entryBucket(snap, rs, rs.ModelName, in, rv)
			if !ok {
				return false
			}
			wait := a.p.RateLimiter.Room(b)
			if wait <= 0 {
				return false
			}
			fulls = append(fulls, entryFull{b, wait})
			return true
		},
		stay: func(res *CallResult, _ []core.RouteVendor) { res.rateStart = fulls },
		left: func(res *CallResult, out []core.RouteVendor, last bool) error {
			for i, rv := range out {
				res.rateLeft(rv, fulls[i])
			}
			return res.rateRefusal()
		},
	}, true
}

// startWait is the wait step 3a found for bucket b (CallResult.rateStart), for an entry left out with no wait of its
// own: one a pool passed over. 0 when step 3a found b with room.
func (res *CallResult) startWait(b core.EntryBucket) time.Duration {
	if i := slices.IndexFunc(res.rateStart, func(f entryFull) bool { return f.EntryBucket == b }); i >= 0 {
		return res.rateStart[i].wait
	}
	return 0
}

// entryFull is a bucket of a rate limit at entry that held no request for the call, and how long until it holds one.
type entryFull struct {
	core.EntryBucket
	wait time.Duration
}

// rateLeft records on res that the call left rv out because the bucket of the rate limit at entry it names was full
// for it, at step 3a or at its try: in RateLeftOut, and in the rows' note, which each row recorded from then on
// carries. An entry left out again keeps its place, with the later wait.
func (res *CallResult) rateLeft(rv core.RouteVendor, f entryFull) {
	same := func(x core.RouteVendor) bool {
		return x.Vendor == rv.Vendor && x.VendorModel == rv.VendorModel && x.Credential == rv.Credential && x.LaneOf() == rv.LaneOf()
	}
	if i := slices.IndexFunc(res.RateLeftOut, same); i >= 0 {
		res.rateFulls[i] = f
	} else {
		res.RateLeftOut, res.rateFulls = append(res.RateLeftOut, rv), append(res.rateFulls, f)
	}
	res.leftOut = joinNotes(res.inputNote, rateLeftOutNote(res.RateLeftOut, res.rateFulls))
}

// rateRefusal is the call's refusal when the rate limits at entry left out every entry it had, nothing sent: 429
// rate_limited, as a full rate limit refuses a call, with the wait and the X-Bobr-Rate-Limit mark of the bucket that
// has room first. It sets rateFull.
func (res *CallResult) rateRefusal() error {
	first := slices.MinFunc(res.rateFulls, func(x, y entryFull) int { return cmp.Compare(x.wait, y.wait) })
	res.rateFull = true
	res.RateLimit = &core.RateLimitMark{Action: core.RateLimitRefused, Name: first.Limit, Bucket: first.Bucket, RPM: first.RPM}
	return &core.Refusal{Status: http.StatusTooManyRequests, Code: core.CodeRateLimited, Kind: core.ErrLimited,
		RetryAfter: first.wait, Message: fmt.Sprintf("rate limit %s is full for %s (rpm %d) at its route entries, and no other route entry is left",
			first.Limit, bucketLabel(first.Bucket), first.RPM)}
}

// TenantRateRefused reports whether the call was refused because the rate limits at entry left out every entry it
// had, each for one tenant's bucket: another tenant's call may go to the same entries now.
func (res *CallResult) TenantRateRefused() bool {
	return res.rateFull && !slices.ContainsFunc(res.rateFulls, func(f entryFull) bool { return !f.PerTenant() })
}

// entryRateLimited reports whether a call of type typ counts at an entry's rate limit at entry: a chat or an
// evaluation call, the types a model must include to take the field. Another type's call at the same entry, such as
// an embedding on a model that serves both, is not counted.
func entryRateLimited(typ core.OperationType) bool {
	return typ == core.TypeChat || typ == core.TypeEvaluation
}

// entryBucket is the bucket of the rate limit at entry rv names that a call in of model counts in, the model the
// entry is in, and true; false when rv names none, or the limit does not count the call (core.RateLimitSpec.Bucket:
// not matched, excluded, no tenant on a limit split by tenant that skips such calls, or a bucket_limits value of 0).
// An entry on a tenant's own key (core.RouteVendor.Credential) is never counted: the limit keeps the operator's
// account under a vendor's rate, and the tenant's key has a rate of its own. A name the snapshot holds no limit at
// entry for is not counted: a write refuses one, so the entry was written so before the rule, and the call runs as
// it did then.
func entryBucket(snap *core.Snapshot, rs *core.Resolved, model string, in *CallInput, rv core.RouteVendor) (core.EntryBucket, bool) {
	if rv.RateLimit == "" || rv.Credential != "" || !entryRateLimited(in.Type) {
		return core.EntryBucket{}, false
	}
	spec, ok := snap.RateLimits[rv.RateLimit]
	if !ok || !spec.AtEntry() {
		return core.EntryBucket{}, false
	}
	bucket, rpm, counted := spec.Bucket(core.RateLimitCall{Group: rs.Group, Operation: rs.Operation, Model: model, Tenant: in.Tenant})
	if !counted {
		return core.EntryBucket{}, false
	}
	return core.EntryBucket{Project: snap.Project, Limit: rv.RateLimit, Bucket: bucket, RPM: rpm}, true
}

// limitTry is do with the try's request taken from b, the bucket of the rate limit at entry the try's route entry
// names, just before do sends: only a try that goes out spends one, so an entry the call never reaches keeps its
// minute, and a retry at the entry spends one more. A bucket with no request for the try refuses it, nothing sent,
// with kind limited and core.VendorError.EntryRate: the call leaves the entry out (CallResult.rateLeft), writes no
// row for it, and the route moves on. A try that sent nothing after all (core.VendorError.NotSent) puts its request
// back; one the vendor answered with an error keeps it spent: it was sent.
func (a *API) limitTry(b core.EntryBucket, do func(context.Context, core.Adapter, core.Target) (core.Usage, error)) func(context.Context, core.Adapter, core.Target) (core.Usage, error) {
	return func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		give, wait := a.p.RateLimiter.TakeTry(b)
		if give == nil {
			return core.Usage{}, &core.VendorError{Kind: core.ErrLimited, NotSent: true, EntryRate: true, RetryAfter: wait,
				Message: fmt.Sprintf("bobr: rate limit %s is full for %s (rpm %d)", b.Limit, bucketLabel(b.Bucket), b.RPM)}
		}
		u, err := do(ctx, ad, t)
		if ve := (*core.VendorError)(nil); errors.As(err, &ve) && ve.NotSent {
			give()
		}
		return u, err
	}
}

// bucketLabel is a rate limit bucket as messages name it: "all calls" for a limit with no split_by.
func bucketLabel(bucket string) string {
	if bucket == "" {
		return "all calls"
	}
	return bucket
}

// rateLeftOutNote is the rows' note (core.CallRow.LeftOut) on the entries out a call left out for a full bucket of
// the rate limit at entry each names, fulls[i] that of out[i]: each entry's vendor, vendor model and tenant key when
// it runs on one, after its limit and bucket. Entries of one limit and bucket share them: "left out for rate limit
// per-tenant, full for tenant=acme (rpm 600): a m, b m"; another starts a group of its own after a semicolon,
// "; rate limit other, full for all calls (rpm 30): c m". Cut to 500 characters.
func rateLeftOutNote(out []core.RouteVendor, fulls []entryFull) string {
	var b strings.Builder
	b.WriteString("left out for")
	done := make([]bool, len(out))
	for i := range out {
		if done[i] {
			continue
		}
		if i > 0 {
			b.WriteByte(';')
		}
		fi := fulls[i].EntryBucket
		fmt.Fprintf(&b, " rate limit %s, full for %s (rpm %d):", fi.Limit, bucketLabel(fi.Bucket), fi.RPM)
		first := true
		for j := i; j < len(out); j++ {
			if done[j] || fulls[j].EntryBucket != fi {
				continue
			}
			done[j] = true
			if !first {
				b.WriteByte(',')
			}
			first = false
			fmt.Fprintf(&b, " %s %s", out[j].Vendor, out[j].VendorModel)
			if out[j].Credential != "" {
				fmt.Fprintf(&b, " on tenant key %s", out[j].Credential)
			}
		}
	}
	return cutRunes(b.String(), 500)
}

// inputLimited reports whether an entry of route sets max_input_tokens.
func inputLimited(route []core.Tier) bool {
	for _, t := range route {
		for _, rv := range t.Vendors {
			if rv.MaxInputTokens != nil {
				return true
			}
		}
	}
	return false
}

// leftOutNote is the rows' note (core.CallRow.LeftOut) on the entries out a call left out, ns[i] the input estimate
// at out[i]: each entry's vendor, vendor model, tenant key when it runs on one, and limit, after the estimate. Entries
// with the same estimate share it, as every entry of a chat call does: "left out for an input of about 3000 tokens:
// a m (max_input_tokens 2000), b m (max_input_tokens 2400)"; another estimate starts a group of its own after a
// semicolon, "; about 2600 tokens: c m (max_input_tokens 2500)". Cut to 500 characters.
func leftOutNote(out []core.RouteVendor, ns []int) string {
	var b strings.Builder
	b.WriteString("left out for an input of")
	done := make([]bool, len(out))
	for i := range out {
		if done[i] {
			continue
		}
		if i > 0 {
			b.WriteByte(';')
		}
		fmt.Fprintf(&b, " about %d tokens:", ns[i])
		first := true
		for j := i; j < len(out); j++ {
			if done[j] || ns[j] != ns[i] {
				continue
			}
			done[j] = true
			if !first {
				b.WriteByte(',')
			}
			first = false
			rv := out[j]
			fmt.Fprintf(&b, " %s %s", rv.Vendor, rv.VendorModel)
			if rv.Credential != "" {
				fmt.Fprintf(&b, " on tenant key %s", rv.Credential)
			}
			fmt.Fprintf(&b, " (max_input_tokens %d)", *rv.MaxInputTokens)
		}
	}
	return cutRunes(b.String(), 500)
}

// joinNotes is the rows' note with a filter's note added: "; " between the two, cut to 500 characters.
func joinNotes(note, add string) string {
	if note == "" {
		return add
	}
	return cutRunes(note+"; "+add, 500)
}
