// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"math"
	"strings"
)

func init() {
	registerGuard(40, "disagree", guardDisagree)
}

// disagreeRatio is how far, as a share of the stored price, another source's price of one offer may be.
const disagreeRatio = 0.25

// guardDisagree trips when the batch's price of an offer differs by more than disagreeRatio from the stored price
// another source wrote: always for an attach-only batch, which never writes a price, else when the two prices were
// read at different source URLs. One problem per offer names every class that differs.
func guardDisagree(in guardInput) []guardProblem {
	var problems []guardProblem
	for _, o := range in.Batch.Offers {
		key := o.Provider + "/" + o.ProviderModel
		stored, ok := in.Stored[key]
		if !ok || (!in.Batch.AttachOnly && o.Price.SourceURL == stored.Price.SourceURL) {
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
		problems = append(problems, guardProblem{Subject: "offer:" + key + " disagree",
			Text: "offer " + key + ": " + in.Source + "'s price differs from the stored one by more than " + guardNum(disagreeRatio*100) +
				"% on " + strings.Join(parts, " and ")})
	}
	return problems
}
