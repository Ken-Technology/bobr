// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import "github.com/Ken-Technology/bobr/internal/core"

// Pricer prices a carried price as an estimate. It wraps the foundation's pricer: a price carried from an older
// model when a vendor had no known price for the new one (source carried) is a guess, so a cost the inner pricer
// read from it is marked estimate instead of price_table. It never changes the cost, never fails and makes no call.
type Pricer struct{ Inner core.Pricer }

var _ core.Pricer = Pricer{}

// Cost answers the inner pricer's cost. When the price that applies to the attempt (the route vendor's when it
// has one, else the model's, as the foundation's pricer picks it) has source carried and the inner pricer
// answered price_table, the source is estimate.
func (p Pricer) Cost(m core.ModelSpec, rv core.RouteVendor, u core.Usage) (float64, core.CostSource) {
	cost, src := p.Inner.Cost(m, rv, u)
	price := m.Price
	if rv.Price != nil {
		price = *rv.Price // the route vendor's price replaces the model's whole
	}
	if price.Source == "carried" && src == core.CostPriceTable {
		src = core.CostEstimate
	}
	return cost, src
}
