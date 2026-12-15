// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"math"
	"strings"

	"github.com/Ken-Technology/bobr/internal/store"
)

func init() {
	registerGuard(40, "disagree", guardDisagree)
}

// disagreeRatio is how far, as a share of the stored price, another source's price of one offer may be.
const disagreeRatio = 0.25

// guardDisagree finds an offer whose batch price differs by more than disagreeRatio from the stored price another
// source wrote. When the run keeps the stored price (store.KeepsPrice: an attach-only batch writes none, except
// OpenRouter's on its own offers, and an offer whose stored link outranks the batch's, or whose stored price is
// OpenRouter's, keeps its own), the problem only opens its review item: the run still writes. When the run would
// write the batch's price, the problem stops it, unless both prices were read at one source URL. One problem per
// offer names every class that differs.
func guardDisagree(in guardInput) []guardProblem {
	var problems []guardProblem
	for _, o := range in.Batch.Offers {
		key := o.Provider + "/" + o.ProviderModel
		stored, ok := in.Stored[key]
		if !ok {
			continue
		}
		kept := store.KeepsPrice(in.Batch, stored, o)
		if !kept && o.Price.SourceURL == stored.Price.SourceURL {
			continue
		}
		var parts []string
		for _, c := range priceClasses {
			v, old := c.Get(o.Price), c.Get(stored.Price)
			if v > 0 && old > 0 && math.Abs(v-old)/old > disagreeRatio {
				parts = append(parts, c.Field+" ("+guardNum(v)+" against "+guardNum(old)+")")
			}
		}
		if len(parts) == 0 {
			continue
		}
		text := "offer " + key + ": " + in.Source + "'s price differs from the stored one by more than " + guardNum(disagreeRatio*100) +
			"% on " + strings.Join(parts, " and ")
		if kept {
			text += "; the stored price is kept"
		}
		problems = append(problems, guardProblem{Subject: "offer:" + key + " disagree", Text: text, Warn: kept})
	}
	return problems
}
