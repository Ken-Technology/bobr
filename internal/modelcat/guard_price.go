// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

func init() {
	registerGuard(30, "price", guardPrice)
}

// The token prices a batch may write, in USD per million tokens, and the most one run may move a stored one,
// up or down.
const (
	priceMin  = 0.001
	priceMax  = 1000
	priceJump = 3.0
)

// priceClasses are the token price classes both price guards read, in this order: every price per million
// tokens. per_unit is not a token price.
var priceClasses = []struct {
	Field string // the JSON key under price: input, cache_read, ..., image_output
	Get   func(core.Price) float64
}{
	{"input", func(p core.Price) float64 { return p.Input }},
	{"cache_read", func(p core.Price) float64 { return p.CacheRead }},
	{"cache_write", func(p core.Price) float64 { return p.CacheWrite }},
	{"cache_write_long", func(p core.Price) float64 { return p.CacheWriteLong }},
	{"reasoning", func(p core.Price) float64 { return p.Reasoning }},
	{"output", func(p core.Price) float64 { return p.Output }},
	{"audio_input", func(p core.Price) float64 { return p.AudioInput }},
	{"image_input", func(p core.Price) float64 { return p.ImageInput }},
	{"audio_output", func(p core.Price) float64 { return p.AudioOutput }},
	{"image_output", func(p core.Price) float64 { return p.ImageOutput }},
}

// guardNum is a number as a guard writes it: its shortest form, with no exponent ("2.4", "2400", "0.001").
func guardNum(x float64) string {
	return strconv.FormatFloat(x, 'f', -1, 64)
}

// guardPrice trips on a token price outside priceMin to priceMax, and on one that moves more than priceJump times
// up or down from the source's own last good value. Only a price the run writes is checked (store.KeepsPrice): an
// attach-only batch writes none, except OpenRouter's on its own offers, and an offer whose stored link outranks the
// batch's, or whose stored price is OpenRouter's, keeps its stored price. The jump is measured once the source has
// had a good run: before that, a stored price the run replaces is not the source's own but the seed's, or another
// source's that ranks no higher. A price equal to the stored one is no change: a person who accepted a price
// outside the range is not asked again every run.
func guardPrice(in guardInput) []guardProblem {
	if in.Batch.AttachOnly && in.Batch.PriceProvider == "" {
		return nil
	}
	rangeText := "outside " + guardNum(priceMin) + " to " + guardNum(priceMax) + " USD per million tokens"
	jumpText := "more than " + guardNum(priceJump) + "x"
	var problems []guardProblem
	for _, o := range in.Batch.Offers {
		key := o.Provider + "/" + o.ProviderModel
		stored, has := in.Stored[key]
		if has && store.KeepsPrice(in.Batch, stored, o) || !has && in.Batch.AttachOnly {
			continue // the write keeps the stored price, or creates no offer
		}
		own := has && in.LastOK.ID > 0 // the stored price is the source's last good value
		for _, c := range priceClasses {
			v := c.Get(o.Price)
			if v == 0 {
				continue // not priced
			}
			old := 0.0
			if has {
				old = c.Get(stored.Price)
			}
			if v == old {
				continue
			}
			out := v < priceMin || v > priceMax
			jump := own && old > 0 && (v > priceJump*old || v < old/priceJump)
			if !out && !jump {
				continue
			}
			what := "offer " + key + " price." + c.Field
			var text string
			switch {
			case jump && out:
				text = what + " would change from " + guardNum(old) + " to " + guardNum(v) + ": " + jumpText + ", and " + rangeText
			case jump:
				text = what + " would change from " + guardNum(old) + " to " + guardNum(v) + ": " + jumpText
			case old > 0:
				text = what + " would change from " + guardNum(old) + " to " + guardNum(v) + ": " + rangeText
			default:
				text = what + " would be " + guardNum(v) + ": " + rangeText
			}
			problems = append(problems, guardProblem{Subject: "offer:" + key + " price." + c.Field, Text: text})
		}
	}
	return problems
}
