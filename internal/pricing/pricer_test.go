// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pricing_test

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
)

// TestPricerRules runs the pricer on every case of the shared cost fixture, which the SDKs read too.
func TestPricerRules(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/cost-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		ToleranceUSD float64 `json:"tolerance_usd"`
		Cases        []struct {
			Name        string          `json:"name"`
			Price       core.Price      `json:"price"`
			VendorPrice *core.Price     `json:"vendor_price"`
			Usage       core.Usage      `json:"usage"`
			CostUSD     float64         `json:"cost_usd"`
			CostSource  core.CostSource `json:"cost_source"`
		} `json:"cases"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&fixture); err != nil {
		t.Fatalf("cost-cases.json: %v", err)
	}
	if len(fixture.Cases) == 0 || fixture.ToleranceUSD <= 0 {
		t.Fatalf("cost-cases.json has %d cases and tolerance %v", len(fixture.Cases), fixture.ToleranceUSD)
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			usd, src := pricing.Pricer{}.Cost(core.ModelSpec{Price: c.Price}, core.RouteVendor{Price: c.VendorPrice}, c.Usage)
			if src != c.CostSource || math.Abs(usd-c.CostUSD) > fixture.ToleranceUSD {
				t.Fatalf("cost %v %s, want %v %s", usd, src, c.CostUSD, c.CostSource)
			}
		})
	}
}
