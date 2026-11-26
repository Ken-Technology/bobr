// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Where a window reads from.
const (
	SourceRaw    = "raw"
	SourceRollup = "rollup"
	SourceMixed  = "mixed"
)

// Plan says where one window of a query reads from.
type Plan struct {
	Source string    // SourceRaw, SourceRollup or SourceMixed
	Since  time.Time // the window
	Until  time.Time
	// RollupSince and RollupUntil are the hours [RollupSince, RollupUntil) a rollup or mixed plan reads from the
	// rollup; a mixed plan reads the edges [Since, RollupSince) and [RollupUntil, Until) raw. Zero on a raw plan.
	RollupSince time.Time
	RollupUntil time.Time
}

// callLevelKeys are the keys every attempt of a call shares; the interval's time bucket is one too.
var callLevelKeys = []string{"operation", "group", "variant", "caller", "source", "trusted", "tagged", "payer"}

// PlanWindow decides how the window [since, until) of q reads at now: raw, rollup or mixed.
//
// It reads raw at the traces and spans grains, whatever the window; when q asks for raw; when q's interval is not hour, day or week; when a by entry or a where key is
// not a dimension the rollup holds (InRollup); when a measure is computed after the SQL, is call_latency_p95_ms or
// has no rollup formula; when a measure needs whole calls (calls at the attempts grain, unpriced_calls, cost_usd
// and cost_per_call_usd at the calls grain) and a by entry or a where key is not one every attempt of a call
// shares; or when the window holds no whole hour before the current one. A query with compare reads the rollup only
// when both its windows can, so both read with the same formulas, and, with an interval, only when the comparison
// window is a whole number of hours earlier, so its rollup hours fall in the buckets its rows do.
//
// Otherwise the rollup hours are [a, b): a is since rounded up to the hour, b is until rounded down to the hour or
// the start of the current hour, whichever is earlier. The plan is rollup when a is since and b is until, else
// mixed.
func PlanWindow(q core.QuerySpec, since, until, now time.Time) Plan {
	if q.Grain == core.GrainTraces || q.Grain == core.GrainSpans {
		return Plan{Source: SourceRaw, Since: since, Until: until}
	}
	raw := Plan{Source: SourceRaw, Since: since, Until: until}
	if !rollupReads(q) {
		return raw
	}
	if q.Compare != "" {
		cs, cu, err := compareWindow(q.Compare, q.Since, q.Until)
		if err != nil || q.Interval != "" && q.Since.Sub(cs)%time.Hour != 0 {
			return raw
		}
		for _, w := range [][2]time.Time{{q.Since, q.Until}, {cs, cu}} {
			if a, b := rollupHours(w[0], w[1], now); !a.Before(b) {
				return raw
			}
		}
	}
	a, b := rollupHours(since, until, now)
	if !a.Before(b) {
		return raw
	}
	plan := Plan{Source: SourceMixed, Since: since, Until: until, RollupSince: a, RollupUntil: b}
	if a.Equal(since) && b.Equal(until) {
		plan.Source = SourceRollup
	}
	return plan
}

// rollupHours are the whole hours of [since, until) the rollup can answer at now: [a, b), a being since rounded up
// to the hour, b until rounded down to the hour or the start of now's hour, whichever is earlier. Empty when a is
// not before b.
func rollupHours(since, until, now time.Time) (a, b time.Time) {
	since, until, now = since.UTC(), until.UTC(), now.UTC()
	a = since.Truncate(time.Hour)
	if a.Before(since) {
		a = a.Add(time.Hour)
	}
	b = until.Truncate(time.Hour)
	if current := now.Truncate(time.Hour); current.Before(b) {
		b = current
	}
	return a, b
}

// rollupReads reports whether every part of q can read the rollup, whatever its window.
func rollupReads(q core.QuerySpec) bool {
	if q.Raw || q.Interval != "" && !slices.Contains(core.Intervals, q.Interval) {
		return false
	}
	filters, err := ParseWhere(q.Where)
	if err != nil {
		return false
	}
	keys := slices.Clone(q.By)
	for _, f := range filters {
		keys = append(keys, f.Key)
	}
	for _, k := range keys {
		if d, ok := core.DimensionByName(k); !ok || !d.InRollup {
			return false
		}
	}
	grain := q.Grain
	if grain == "" {
		if grain, err = grainOf(q); err != nil {
			return false
		}
	}
	wholeCalls := false
	for _, m := range q.Measures {
		def, ok := core.MeasureByName(m)
		if !ok || def.AfterAggregation || m == "call_latency_p95_ms" {
			return false
		}
		if _, ok := rollupSQL[m]; !ok {
			return false
		}
		wholeCalls = wholeCalls || needsWholeCalls(grain, m)
	}
	if wholeCalls {
		for _, k := range keys {
			if !slices.Contains(callLevelKeys, k) {
				return false
			}
		}
	}
	return true
}

// needsWholeCalls reports whether measure m at grain counts each call once over all its attempts, which the rollup
// answers only when every key of the query is one all of a call's attempts share: calls at the attempts grain (its
// distinct call ids), unpriced_calls, and cost_usd and cost_per_call_usd at the calls grain (each call's cost summed
// over its attempts, under its last attempt's keys).
func needsWholeCalls(grain, m string) bool {
	switch m {
	case "unpriced_calls":
		return true
	case "calls":
		return grain == core.GrainAttempts
	case "cost_usd", "cost_per_call_usd":
		return grain == core.GrainCalls
	}
	return false
}
