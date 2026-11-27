// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("family.moved", renderMoved)
}

// The amount helpers every notice text uses. An amount under $1 gets four decimals, $1 and over two.

// formatUSD is an amount in dollars: "$0.0192", "$12.50", "-$3.10". An amount that rounds to 0 has no sign.
func formatUSD(x float64) string {
	a := math.Abs(x)
	s := strconv.FormatFloat(a, 'f', 4, 64)
	if math.Round(a*1e4)/1e4 >= 1 {
		s = strconv.FormatFloat(a, 'f', 2, 64)
	}
	if x < 0 && s != "0.0000" {
		return "-$" + s
	}
	return "$" + s
}

// formatDelta is a change in dollars with its sign: "+$0.0192", "-$0.0192"; 0 is "+$0.0000".
func formatDelta(x float64) string {
	s := formatUSD(x)
	if strings.HasPrefix(s, "-") {
		return s
	}
	return "+" + s
}

// formatPrice is a price per million tokens in its shortest form: "$2", "$2.4", "$0.15".
func formatPrice(x float64) string {
	return "$" + strconv.FormatFloat(x, 'f', -1, 64)
}

// formatPercent is a change in percent with its sign, at most one decimal and no trailing zeros: "+50%", "-2.5%".
func formatPercent(p float64) string {
	r := math.Round(p*10) / 10
	if r == 0 {
		return "+0%"
	}
	s := strconv.FormatFloat(r, 'f', -1, 64)
	if r > 0 {
		s = "+" + s
	}
	return s + "%"
}

// changeSentence is the estimate as one sentence: "Expected monthly change: +$0.0192 (+50%), from 20 calls over
// 1 day on 1 operation, assuming the same tokens per call." or "Monthly change unknown: no calls in 30 days."
func changeSentence(e core.Estimate) string {
	if e.Unknown != "" || e.DeltaMonthlyUSD == nil {
		why := e.Unknown
		if why == "" {
			why = "monthly change unknown"
		}
		return strings.ToUpper(why[:1]) + why[1:] + "."
	}
	s := "Expected monthly change: " + formatDelta(*e.DeltaMonthlyUSD)
	if e.DeltaPercent != nil {
		s += " (" + formatPercent(*e.DeltaPercent) + ")"
	}
	return s + ", from " + e.Basis + ", assuming the same tokens per call."
}

// renderMoved is the text of a family.moved notice, from its data, a core.MoveMessage. Data that does not decode
// to a move of a family is "family.moved: <subject>".
func renderMoved(n core.Notice) string {
	var m core.MoveMessage
	if err := json.Unmarshal(n.Data, &m); err != nil || m.Family == "" {
		return n.Type + ": " + n.Subject
	}
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }

	if m.Released != "" {
		add("%s moved from %s to %s (%s, released %s).", m.Family, m.From, m.To, m.Identity, m.Released)
	} else {
		add("%s moved from %s to %s (%s).", m.Family, m.From, m.To, m.Identity)
	}

	served := make([]string, len(m.ServedBy))
	for i, v := range m.ServedBy {
		served[i] = v.Vendor + " since " + v.Since.UTC().Format("2006-01-02 15:04 UTC")
	}
	line := "Served by " + strings.Join(served, ", ") + "."
	if len(served) == 0 {
		line = "No route vendor serves it yet."
	}
	switch len(m.NotYet) {
	case 0:
	case 1:
		line += " " + m.NotYet[0] + " does not serve it yet; it joins the route when it does."
	default:
		line += " " + andList(m.NotYet) + " do not serve it yet; each joins the route when it does."
	}
	lines = append(lines, line)

	for _, p := range m.Prices {
		if p.Unknown || p.New.Source == "carried" {
			add("Price per million tokens on %s: new price unknown, carried from %s (input %s, output %s).",
				p.Vendor, m.From, formatPrice(p.Old.Input), formatPrice(p.Old.Output))
			continue
		}
		line := fmt.Sprintf("Price per million tokens on %s: input %s -> %s, output %s -> %s", p.Vendor,
			formatPrice(p.Old.Input), formatPrice(p.New.Input), formatPrice(p.Old.Output), formatPrice(p.New.Output))
		oldRate, newRate := billedRates(p.Old), billedRates(p.New)
		for _, c := range []struct {
			name             string
			set              bool // either side sets the class
			oldRate, newRate float64
		}{
			{"cache read", p.Old.CacheRead > 0 || p.New.CacheRead > 0, oldRate.CacheRead, newRate.CacheRead},
			{"cache write", p.Old.CacheWrite > 0 || p.New.CacheWrite > 0, oldRate.CacheWrite, newRate.CacheWrite},
			{"long cache write", p.Old.CacheWriteLong > 0 || p.New.CacheWriteLong > 0, oldRate.CacheWriteLong, newRate.CacheWriteLong},
			{"reasoning", p.Old.Reasoning > 0 || p.New.Reasoning > 0, oldRate.Reasoning, newRate.Reasoning},
		} {
			if c.set {
				line += fmt.Sprintf(", %s %s -> %s", c.name, formatPrice(c.oldRate), formatPrice(c.newRate))
			}
		}
		lines = append(lines, line+".")
	}

	lines = append(lines, changeSentence(m.Predicted))
	for _, note := range m.Predicted.Notes {
		add("Note: %s.", note)
	}

	line = "Moved: none."
	if len(m.Moved) > 0 {
		line = "Moved: " + strings.Join(m.Moved, ", ") + "."
	}
	if len(m.Pinned) > 0 {
		ops := make([]string, 0, len(m.Pinned))
		for op := range m.Pinned {
			ops = append(ops, op)
		}
		slices.Sort(ops)
		for i, op := range ops {
			ops[i] = op + " (" + m.Pinned[op] + ")"
		}
		line += " Pinned, not moved: " + strings.Join(ops, ", ") + "."
	}
	lines = append(lines, line)

	if len(m.Evals) > 0 {
		for _, e := range m.Evals {
			add("Eval: %s.", strings.TrimSuffix(e, "."))
		}
	} else {
		for _, op := range m.Moved {
			add("Eval: %s has no test set.", op)
		}
	}

	add(`Undo: bobr family revert %s --reason "<why>"`, m.Family)
	return strings.Join(lines, "\n")
}

// billedRates is p with each cache and reasoning rate at 0 replaced by the rate pricing.Pricer bills that class at:
// cache reads and writes at input, long cache writes at the cache write rate (input when that is 0 too), and
// reasoning at output.
func billedRates(p core.Price) core.Price {
	if p.CacheRead == 0 {
		p.CacheRead = p.Input
	}
	if p.CacheWrite == 0 {
		p.CacheWrite = p.Input
	}
	if p.CacheWriteLong == 0 {
		p.CacheWriteLong = p.CacheWrite
	}
	if p.Reasoning == 0 {
		p.Reasoning = p.Output
	}
	return p
}

// andList is "a and b", or "a, b and c".
func andList(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
