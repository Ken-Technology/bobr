// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// priceTextExample is the data of the example: demo-a's input for swift-3 from 3 to 2.4, at an output price of 12,
// with 20 calls over 1 day of 12 input and 10 output tokens each.
func priceTextExample() priceTextData {
	delta, percent := -0.00432, -4.615384615
	return priceTextData{Model: "swift-3", Catalog: "acme/swift-3",
		Changes:   []priceTextChange{{Where: "fake-a", Field: "input", Before: 3, After: 2.4}},
		SourceURL: "https://example.com/demo-prices", AsOf: "2026-11-24",
		Predicted: core.Estimate{From: "swift-3", To: "swift-3", DeltaMonthlyUSD: &delta, DeltaPercent: &percent,
			OldMonthlyUSD: 0.0936, NewMonthlyUSD: 0.08928, Calls: 20, Days: 1, Operations: 1,
			Basis: "20 calls over 1 day on 1 operation"}}
}

func priceTextOf(t *testing.T, d priceTextData) string {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return priceTextRender(core.Notice{Type: "price.changed", Subject: "model:" + d.Model, Data: raw})
}

func TestPriceChangedText(t *testing.T) {
	want := "swift-3's catalog prices changed (acme/swift-3).\n" +
		"Price per million tokens on fake-a: input $3 -> $2.4.\n" +
		"Expected monthly change: -$0.0043 (-4.6%), from 20 calls over 1 day on 1 operation, assuming the same tokens per call.\n" +
		"Source: https://example.com/demo-prices (as of 2026-11-24).\n" +
		"A price with source manual is never changed by the catalog."
	if got := priceTextOf(t, priceTextExample()); got != want {
		t.Errorf("the example:\n%s\nwant:\n%s", got, want)
	}

	unknown := priceTextExample()
	unknown.Predicted = core.Estimate{From: "swift-3", To: "swift-3", Days: 30, Unknown: "monthly change unknown: no calls in 30 days"}
	want = "swift-3's catalog prices changed (acme/swift-3).\n" +
		"Price per million tokens on fake-a: input $3 -> $2.4.\n" +
		"Monthly change unknown: no calls in 30 days.\n" +
		"Source: https://example.com/demo-prices (as of 2026-11-24).\n" +
		"A price with source manual is never changed by the catalog."
	if got := priceTextOf(t, unknown); got != want {
		t.Errorf("no calls:\n%s\nwant:\n%s", got, want)
	}

	// The model's own price has a line with no vendor; each where gets one line, in the order of the data, with
	// its amounts joined by ", ", and a line for its price per unit and unit kind. A cache or reasoning rate at 0
	// bills at another rate, so it reads unset.
	several := priceTextExample()
	several.Changes = []priceTextChange{
		{Where: "model", Field: "input", Before: 3, After: 2.4},
		{Where: "model", Field: "cache_read", Before: 0.3, After: 0.24},
		{Where: "model", Field: "cache_write", Before: 0, After: 3.75},
		{Where: "model", Field: "reasoning", Before: 12, After: 0},
		{Where: "fake-b", Field: "output", Before: 12, After: 10},
		{Where: "fake-b", Field: "per_unit", Before: 0.01, After: 0.02},
		{Where: "fake-b", Field: "unit_kind", BeforeKind: "image", AfterKind: "second"},
		{Where: "fake-c", Field: "unit_kind", AfterKind: "request"},
	}
	want = "swift-3's catalog prices changed (acme/swift-3).\n" +
		"Price per million tokens: input $3 -> $2.4, cache read $0.3 -> $0.24, cache write unset -> $3.75, reasoning $12 -> unset.\n" +
		"Price per million tokens on fake-b: output $12 -> $10.\n" +
		"Price per unit on fake-b: $0.01 -> $0.02, unit kind image -> second.\n" +
		"Price per unit on fake-c: unit kind none -> request.\n" +
		"Expected monthly change: -$0.0043 (-4.6%), from 20 calls over 1 day on 1 operation, assuming the same tokens per call.\n" +
		"Source: https://example.com/demo-prices (as of 2026-11-24).\n" +
		"A price with source manual is never changed by the catalog."
	if got := priceTextOf(t, several); got != want {
		t.Errorf("a model price and a vendor price:\n%s\nwant:\n%s", got, want)
	}

	if got := priceTextRender(core.Notice{Type: "price.changed", Subject: "model:swift-3", Data: json.RawMessage(`[]`)}); got != "price.changed: model:swift-3" {
		t.Errorf("data that is not a change: %q", got)
	}
}
