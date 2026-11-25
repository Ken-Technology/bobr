// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// measuredExample is the data of TestMeasureAfterSevenDays: 20 calls over one day on swift-2 before the move, 14
// on swift-3 after.
func measuredExample() measuredData {
	delta, percent, predicted := 0.18, 30.0, 0.0192
	return measuredData{MoveID: 7, Family: "swift", FromModel: "swift-2", ToModel: "swift-3", Measured: measureResult{
		DeltaMonthlyUSD: &delta, DeltaPercent: &percent, PredictedDeltaMonthlyUSD: &predicted,
		Before: measureSide{Model: "swift-2", Calls: 20, CostUSD: 0.02, CostPerCallUSD: 0.001,
			TokensPerCall: measureTokens{Input: 12, Output: 5}},
		After: measureSide{Model: "swift-3", Calls: 14, CostUSD: 0.0182, CostPerCallUSD: 0.0013,
			TokensPerCall: measureTokens{Input: 12, Reasoning: 40, Output: 9}},
	}}
}

// measuredRender renders the family.measured text of d through the registered text.
func measuredRender(t *testing.T, d measuredData) string {
	t.Helper()
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return texts["family.measured"](core.Notice{Type: "family.measured", Subject: "family:" + d.Family, Data: data})
}

func TestMeasuredText(t *testing.T) {
	if got := measuredRender(t, measuredExample()); got != measureExampleText {
		t.Errorf("text:\n%s\nwant:\n%s", got, measureExampleText)
	}

	noAfter := measuredExample()
	noAfter.Measured.DeltaMonthlyUSD, noAfter.Measured.DeltaPercent = nil, nil
	noAfter.Measured.Unknown = "no calls on swift-3 in the 7 days after the move"
	noAfter.Measured.After = measureSide{Model: "swift-3"}
	want := `swift: 7 days on swift-3, measured against swift-2's 30 days before the move.
Monthly change: measured unknown: no calls on swift-3 in the 7 days after the move; predicted +$0.0192.
Cost per call: $0.0010 on swift-2; no calls on swift-3 yet.`
	if got := measuredRender(t, noAfter); got != want {
		t.Errorf("no calls after:\n%s\nwant:\n%s", got, want)
	}

	noBefore := measuredExample()
	noBefore.Measured.DeltaMonthlyUSD, noBefore.Measured.DeltaPercent, noBefore.Measured.PredictedDeltaMonthlyUSD = nil, nil, nil
	noBefore.Measured.Unknown = "no calls on swift-2 in the 30 days before the move"
	noBefore.Measured.Before = measureSide{Model: "swift-2"}
	want = `swift: 7 days on swift-3, measured against swift-2's 30 days before the move.
Monthly change: measured unknown: no calls on swift-2 in the 30 days before the move; predicted unknown.
Cost per call: no calls on swift-2 before the move; $0.0013 on swift-3.`
	if got := measuredRender(t, noBefore); got != want {
		t.Errorf("no calls before:\n%s\nwant:\n%s", got, want)
	}

	// Predicted unknown, amounts of $1 and more, a fall, and every token class with a part of a token.
	big := measuredExample()
	delta, percent := -5.0, -12.4
	big.Measured.DeltaMonthlyUSD, big.Measured.DeltaPercent, big.Measured.PredictedDeltaMonthlyUSD = &delta, &percent, nil
	big.Measured.Before.CostPerCallUSD, big.Measured.After.CostPerCallUSD = 1.5, 1.25
	big.Measured.Before.Calls, big.Measured.After.Calls = 1, 3
	big.Measured.Before.TokensPerCall = measureTokens{Input: 12.25, CacheRead: 3, Output: 5}
	big.Measured.After.TokensPerCall = measureTokens{Input: 12, CacheWrite: 0.5, CacheWriteLong: 2, Output: 9.96}
	want = `swift: 7 days on swift-3, measured against swift-2's 30 days before the move.
Monthly change: measured -$5.00, predicted unknown, at the same calls a month.
Cost per call: $1.50 on swift-2, $1.25 on swift-3 (-12%), from 1 call before and 3 after.
Tokens per call: input 12.3 -> 12, cache read 3 -> 0, cache write 0 -> 0.5, cache write long 0 -> 2, output 5 -> 10.`
	if got := measuredRender(t, big); got != want {
		t.Errorf("big amounts:\n%s\nwant:\n%s", got, want)
	}

	if got := texts["family.measured"](core.Notice{Type: "family.measured", Subject: "family:swift", Data: json.RawMessage(`{}`)}); got != "family.measured: family:swift" {
		t.Errorf("empty data: %q", got)
	}
}
