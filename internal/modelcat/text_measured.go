// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("family.measured", measuredText)
}

// measuredText is the text of a family.measured notice, from its data alone: names, counts and amounts, never call
// text. Data that does not decode to a measure of a family is "family.measured: <subject>".
func measuredText(n core.Notice) string {
	var d measuredData
	if err := json.Unmarshal(n.Data, &d); err != nil || d.Family == "" {
		return n.Type + ": " + n.Subject
	}
	m, from, to := d.Measured, d.FromModel, d.ToModel
	lines := []string{fmt.Sprintf("%s: 7 days on %s, measured against %s's 30 days before the move.", d.Family, to, from)}

	predicted := "predicted unknown"
	if m.PredictedDeltaMonthlyUSD != nil {
		predicted = "predicted " + formatDelta(*m.PredictedDeltaMonthlyUSD)
	}
	if m.DeltaMonthlyUSD != nil {
		lines = append(lines, fmt.Sprintf("Monthly change: measured %s, %s, at the same calls a month.", formatDelta(*m.DeltaMonthlyUSD), predicted))
	} else {
		why := m.Unknown
		if why == "" {
			why = "no measure"
		}
		lines = append(lines, fmt.Sprintf("Monthly change: measured unknown: %s; %s.", why, predicted))
	}

	b, a := m.Before, m.After
	switch {
	case b.Calls > 0 && a.Calls > 0:
		line := fmt.Sprintf("Cost per call: %s on %s, %s on %s", formatUSD(b.CostPerCallUSD), from, formatUSD(a.CostPerCallUSD), to)
		if m.DeltaPercent != nil {
			line += " (" + formatPercent(math.Round(*m.DeltaPercent)) + ")"
		}
		lines = append(lines, line+fmt.Sprintf(", from %s before and %d after.", pluralCount(b.Calls, "call"), a.Calls),
			"Tokens per call: "+measuredTokens(b.TokensPerCall, a.TokensPerCall)+".")
	case b.Calls > 0:
		lines = append(lines, fmt.Sprintf("Cost per call: %s on %s; no calls on %s yet.", formatUSD(b.CostPerCallUSD), from, to))
	case a.Calls > 0:
		lines = append(lines, fmt.Sprintf("Cost per call: no calls on %s before the move; %s on %s.", from, formatUSD(a.CostPerCallUSD), to))
	default:
		lines = append(lines, fmt.Sprintf("Cost per call: no calls on %s before the move, and none on %s after.", from, to))
	}
	return strings.Join(lines, "\n")
}

// measuredTokens is the tokens per call before and after, "input 12 -> 12, reasoning 0 -> 40, output 5 -> 9": input
// and output always, each other class when either side has some.
func measuredTokens(b, a measureTokens) string {
	var parts []string
	for _, c := range []struct {
		name          string
		before, after float64
		always        bool
	}{
		{"input", b.Input, a.Input, true},
		{"cache read", b.CacheRead, a.CacheRead, false},
		{"cache write", b.CacheWrite, a.CacheWrite, false},
		{"cache write long", b.CacheWriteLong, a.CacheWriteLong, false},
		{"reasoning", b.Reasoning, a.Reasoning, false},
		{"output", b.Output, a.Output, true},
	} {
		if c.always || c.before > 0 || c.after > 0 {
			parts = append(parts, c.name+" "+measuredCount(c.before)+" -> "+measuredCount(c.after))
		}
	}
	return strings.Join(parts, ", ")
}

// measuredCount is a count per call: "12", or one decimal when it is not whole, "12.5".
func measuredCount(x float64) string {
	return strconv.FormatFloat(math.Round(x*10)/10, 'f', -1, 64)
}
