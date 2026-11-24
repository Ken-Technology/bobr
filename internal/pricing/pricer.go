// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package pricing turns an attempt's usage into its cost in USD.
package pricing

import "github.com/Ken-Technology/bobr/internal/core"

// Pricer prices an attempt from the vendor's reported cost, else from the price on the
// route vendor or the model. Prices are USD per million tokens, and USD per unit.
// The rules, each pinned by a case in testdata/cost-cases.json, which the SDKs read too:
//
//   - A reported vendor cost of 0 or more is the cost, source vendor_reported.
//   - The route vendor's price, when set, replaces the model's price whole.
//   - No price, or no usage, costs 0 with source none.
//   - Each token class bills per million at its own rate. A cache class at 0 falls back
//     (cache reads and writes to input, long writes to cache_write and then input), and
//     the cost is then an estimate. Reasoning at 0 bills at output, by the contract, and
//     is not an estimate. A class with tokens and no rate even after its fallback is an estimate.
//   - Units bill at per_unit.
//   - When nothing the call used has a price (tokens on a unit-only price, or units on a
//     price with no per_unit and no tokens), the cost is an estimate.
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
	p := model.Price
	if rv.Price != nil {
		p = *rv.Price // replaces the model's price whole
	}
	tokenPriced := p.Input > 0 || p.CacheRead > 0 || p.CacheWrite > 0 || p.CacheWriteLong > 0 || p.Reasoning > 0 || p.Output > 0
	tokens := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens + u.ReasoningTokens + u.OutputTokens
	if (!tokenPriced && p.PerUnit == 0) || (tokens == 0 && u.Units == 0) {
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
			{u.InputTokens, p.Input}, {u.CacheReadTokens, cacheRead}, {u.CacheWriteTokens, cacheWrite},
			{u.CacheWriteLongTokens, cacheWriteLong}, {u.ReasoningTokens, reasoning}, {u.OutputTokens, p.Output},
		} {
			if c.tokens > 0 && c.perMilli == 0 {
				estimate = true // a class with tokens and no rate, even after its fallback
			}
			usd += float64(c.tokens) * c.perMilli / 1e6
		}
	}
	usd += u.Units * p.PerUnit
	if (tokens > 0 && !tokenPriced && u.Units == 0) || (u.Units > 0 && p.PerUnit == 0 && tokens == 0) {
		estimate = true // nothing the call used has a price
	}
	if estimate {
		return usd, core.CostEstimate
	}
	return usd, core.CostPriceTable
}
