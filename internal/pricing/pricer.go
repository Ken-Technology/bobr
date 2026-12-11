// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package pricing turns an attempt's usage into its cost in USD.
package pricing

import (
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Pricer prices an attempt from the vendor's reported cost, else from the price on the
// route vendor or the model. Prices are USD per million tokens, and USD per unit.
// The rules, each pinned by a case in testdata/cost-cases.json, which the SDKs read too:
//
//   - A reported vendor cost of 0 or more is the cost, source vendor_reported.
//   - The route vendor's price, when set, replaces the model's price whole.
//   - A price marked included costs 0 with source subscription: the operator's plan or allowance pays.
//   - No price, or no usage, costs 0 with source none.
//   - Each token class bills per million at its own rate. A cache class at 0 falls back
//     (cache reads and writes to input, long writes to cache_write and then input), and
//     the cost is then an estimate. Reasoning at 0 bills at output, by the contract, and
//     is not an estimate. A class with tokens and no rate even after its fallback is an estimate.
//   - Audio and image tokens are parts of the input and output tokens; text tokens are the rest.
//     Each modality bills at its own rate; a modality at 0 bills at the text rate (input or
//     output), and the cost is then an estimate.
//   - Units bill at the per_unit of the first unit rule whose when all equal the call's facts,
//     else at per_unit. A list fact (core.ListFacts) listing several values bills at the most
//     expensive rate over every combination of its values. unit_name only labels vendor_unit and
//     is never priced.
//   - When the price has a unit kind and the usage names another, the units are not priced, and
//     the cost is an estimate.
//   - A call served through a bridge (the fact bridge) bills its tokens only: its units are never
//     priced. On a price with no token rates, it costs 0 as an estimate.
//   - When bobr counted the units or the tokens itself (units_counted), a cost above 0 is an estimate.
//   - When nothing the call used has a price (tokens on a unit-only price, or units at a unit
//     price of 0 and no tokens), the cost is an estimate.
//   - Otherwise the source is price_table.
//
// Cost does not round: the pipeline rounds to 9 decimals.
type Pricer struct{}

var _ core.Pricer = Pricer{}

// Cost returns the attempt's cost and where it came from.
func (Pricer) Cost(model core.ModelSpec, rv core.RouteVendor, u core.Usage) (float64, core.CostSource) {
	if u.VendorCostUSD != nil && *u.VendorCostUSD >= 0 {
		return *u.VendorCostUSD, core.CostVendorReported
	}
	p := rv.PriceOf(model.Price) // the route vendor's price replaces the model's whole
	if p.Included {
		return 0, core.CostSubscription // the operator's plan or allowance pays for the call
	}
	if u.Facts[core.FactBridge] != "" {
		u.Units = 0 // a bridged call bills its chat tokens; its units (OCR pages) are only the record
	}
	tokenPriced := p.Input > 0 || p.CacheRead > 0 || p.CacheWrite > 0 || p.CacheWriteLong > 0 || p.Reasoning > 0 || p.Output > 0 ||
		p.AudioInput > 0 || p.ImageInput > 0 || p.AudioOutput > 0 || p.ImageOutput > 0
	unitPriced := p.PerUnit > 0 || slices.ContainsFunc(p.UnitRules, func(r core.UnitRule) bool { return r.PerUnit > 0 })
	// The modality counts are parts of InputTokens and OutputTokens, so they are not added again.
	tokens := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens + u.ReasoningTokens + u.OutputTokens
	if (!tokenPriced && !unitPriced) || (tokens == 0 && u.Units == 0) {
		return 0, core.CostNone
	}
	usd, estimate := 0.0, false
	if tokenPriced {
		// or is rate, else fallback; falling back for a class that has tokens is an estimate.
		or := func(rate, fallback float64, n int64) float64 {
			if rate != 0 {
				return rate
			}
			if n > 0 {
				estimate = true
			}
			return fallback
		}
		// Clamp the modality parts first, so they never pass the whole; text is the rest.
		audioIn := min(max(u.AudioInputTokens, 0), u.InputTokens)
		imageIn := min(max(u.ImageInputTokens, 0), u.InputTokens-audioIn)
		textIn := u.InputTokens - audioIn - imageIn
		audioOut := min(max(u.AudioOutputTokens, 0), u.OutputTokens)
		imageOut := min(max(u.ImageOutputTokens, 0), u.OutputTokens-audioOut)
		textOut := u.OutputTokens - audioOut - imageOut
		cacheRead := or(p.CacheRead, p.Input, u.CacheReadTokens)
		cacheWrite := or(p.CacheWrite, p.Input, u.CacheWriteTokens)
		cacheWriteLong := or(p.CacheWriteLong, or(p.CacheWrite, p.Input, 0), u.CacheWriteLongTokens)
		reasoning := p.Reasoning
		if reasoning == 0 {
			reasoning = p.Output // the contract: 0 means reasoning tokens bill as output; not an estimate
		}
		for _, c := range []struct {
			tokens   int64
			perMilli float64
		}{
			{textIn, p.Input}, {audioIn, or(p.AudioInput, p.Input, audioIn)}, {imageIn, or(p.ImageInput, p.Input, imageIn)},
			{u.CacheReadTokens, cacheRead}, {u.CacheWriteTokens, cacheWrite}, {u.CacheWriteLongTokens, cacheWriteLong},
			{u.ReasoningTokens, reasoning},
			{textOut, p.Output}, {audioOut, or(p.AudioOutput, p.Output, audioOut)}, {imageOut, or(p.ImageOutput, p.Output, imageOut)},
		} {
			if c.tokens > 0 && c.perMilli == 0 {
				estimate = true // a class with tokens and no rate, even after its fallback
			}
			usd += float64(c.tokens) * c.perMilli / 1e6
		}
	}
	rate, ok := unitRate(p, u)
	if u.Units > 0 {
		if ok {
			usd += u.Units * rate
		} else {
			estimate = true // units of another kind than the price's: not priced
		}
	}
	if u.UnitsCounted && usd > 0 {
		estimate = true // bobr counted the units or the tokens: the vendor reported none
	}
	if (tokens > 0 && !tokenPriced && u.Units == 0) || (u.Units > 0 && rate == 0 && tokens == 0) {
		estimate = true // nothing the call used has a price
	}
	if estimate {
		return usd, core.CostEstimate
	}
	return usd, core.CostPriceTable
}

// unitRate is the USD per unit the call's units bill at: the per_unit of the first unit rule whose
// every when entry equals the call's fact (exact and case-sensitive; an empty when matches every
// call), else the price's per_unit. A list fact (core.ListFacts) that lists several values, such as
// each model a voice agent ran, is priced for every combination of one value per list fact, and the
// most expensive rate wins, so a call bills at the priciest thing it used. ok is false when the price
// and the usage name different unit kinds: those units are not priced.
func unitRate(p core.Price, u core.Usage) (rate float64, ok bool) {
	if p.UnitKind != "" && u.UnitKind != "" && p.UnitKind != u.UnitKind {
		return 0, false
	}
	var keys []string
	var lists [][]string
	for _, k := range core.ListFacts {
		if vs := strings.Split(u.Facts[k], ","); len(vs) > 1 {
			keys, lists = append(keys, k), append(lists, vs)
		}
	}
	if len(keys) == 0 {
		return ruleRate(p, u.Facts), true
	}
	facts := maps.Clone(u.Facts)
	rate = -1
	var each func(i int)
	each = func(i int) {
		if i == len(keys) {
			rate = max(rate, ruleRate(p, facts))
			return
		}
		for _, v := range lists[i] {
			facts[keys[i]] = v
			each(i + 1)
		}
	}
	each(0)
	return rate, true
}

// ruleRate is the per_unit of the first unit rule whose every when entry equals facts', else the price's.
func ruleRate(p core.Price, facts map[string]string) float64 {
	for _, r := range p.UnitRules {
		match := true
		for k, v := range r.When {
			if f, has := facts[k]; !has || f != v {
				match = false
				break
			}
		}
		if match {
			return r.PerUnit
		}
	}
	return p.PerUnit
}
