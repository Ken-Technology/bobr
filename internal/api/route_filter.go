// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// Step 3a's route filters. Each leaves out of one call's route the entries that cannot take the call, before the rate
// limits, the cache plan and the routers see the route, as a resolver leaves out an entry for a static reason: the
// engine, a pool, a budget and the session pin see a shorter route. Every call type runs them. A filter is built only
// when an entry of the route has a rule it reads, so a route with none costs one look per entry and changes nothing.
// Today there is one: max_input_tokens (inputLimit).

// A routeFilter is one rule of step 3a, built for one call.
type routeFilter struct {
	// leaves reports whether the call leaves rv, an entry of route tier tier, out of its route.
	leaves func(ctx context.Context, tier int, rv core.RouteVendor) bool
	// left records on res the entries out it left out, in route order: the rows' note on them, for one. With last
	// they were the route's last entries, and it returns the call's error, never nil: the call is refused and sends
	// nothing. Else it returns nil.
	left func(res *CallResult, out []core.RouteVendor, last bool) *core.VendorError
}

// routeFilters are the filters step 3a runs for a call, in order: the call's input against each entry's
// max_input_tokens. snap is the snapshot the call resolved on, req the chat request (nil for a call Do makes), and
// size the call's CallInput.InputSize.
func (a *API) routeFilters(snap *core.Snapshot, rs *core.Resolved, req *core.Request,
	size func(context.Context, core.Adapter, core.Target) (int, bool)) []routeFilter {
	var fs []routeFilter
	if f, ok := a.inputLimit(snap, rs, req, size); ok {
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
		left: func(res *CallResult, out []core.RouteVendor, last bool) *core.VendorError {
			res.LeftOut = append(res.LeftOut, out...)
			res.leftOut = joinNotes(res.leftOut, leftOutNote(out, ns))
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
