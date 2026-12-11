// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "testing"

// TestRouteVendorMaxTokensFor: an entry's max_tokens bounds the caller's and stands in for none, lowered to the
// capabilities' max output when both are set; an entry with none sends the caller's as it is.
func TestRouteVendorMaxTokensFor(t *testing.T) {
	for _, c := range []struct{ entry, maxOut, caller, want int }{
		{8000, 0, 6000, 6000},
		{3000, 0, 6000, 3000},
		{2000, 0, 0, 2000},
		{2000, 0, 2000, 2000},
		{0, 0, 6000, 6000},
		{0, 0, 0, 0},
		// A bound above the model's max output: the max output.
		{32000, 4096, 0, 4096},
		{32000, 4096, 50000, 4096},
		{32000, 4096, 2000, 2000},
		{3000, 4096, 0, 3000},
		// No bound of the entry's: the caller's as it is, even above the max output.
		{0, 4096, 50000, 50000},
		{0, 4096, 0, 0},
	} {
		caps := Capabilities{MaxOutputTokens: c.maxOut}
		if got := (RouteVendor{MaxTokens: c.entry}).MaxTokensFor(caps, c.caller); got != c.want {
			t.Errorf("entry %d, max output %d, caller %d: %d, want %d", c.entry, c.maxOut, c.caller, got, c.want)
		}
	}
}

// TestRouteVendorThinkingFor: an entry's reasoning replaces the level the call runs with; none keeps it.
func TestRouteVendorThinkingFor(t *testing.T) {
	if got := (RouteVendor{Reasoning: ThinkingHigh}).ThinkingFor(ThinkingLow); got != ThinkingHigh {
		t.Errorf("entry high, call low: %q", got)
	}
	if got := (RouteVendor{Reasoning: ThinkingNone}).ThinkingFor(ThinkingUnset); got != ThinkingNone {
		t.Errorf("entry none, call unset: %q", got)
	}
	if got := (RouteVendor{}).ThinkingFor(ThinkingLow); got != ThinkingLow {
		t.Errorf("no entry level, call low: %q", got)
	}
}

// TestCapabilitiesThinkingWithin: a level whose thinking budget is at or above the max tokens sent steps down to the
// highest declared level below it whose budget fits, else to none when declared, else to unset. Without a budget, a
// max tokens or a level that needs one, the level stays.
func TestCapabilitiesThinkingWithin(t *testing.T) {
	budgets := map[ThinkingLevel]int{ThinkingLow: 1024, ThinkingMedium: 2048, ThinkingHigh: 4096}
	withNone := Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh}, ThinkingBudgets: budgets}
	noNone := Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingHigh, ThinkingLow, ThinkingMedium}, ThinkingBudgets: budgets} // any order
	for _, c := range []struct {
		name      string
		caps      Capabilities
		level     ThinkingLevel
		maxTokens int
		want      ThinkingLevel
	}{
		{"fits", noNone, ThinkingHigh, 4097, ThinkingHigh},
		{"at the budget", noNone, ThinkingHigh, 4096, ThinkingMedium},
		{"two steps", noNone, ThinkingHigh, 2000, ThinkingLow},
		{"nothing fits, none declared", withNone, ThinkingHigh, 1000, ThinkingNone},
		{"nothing fits, no none", noNone, ThinkingHigh, 1000, ThinkingUnset},
		{"no max tokens", noNone, ThinkingHigh, 0, ThinkingHigh},
		{"none stays", withNone, ThinkingNone, 10, ThinkingNone},
		{"unset stays", noNone, ThinkingUnset, 10, ThinkingUnset},
		{"no budgets", Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingLow, ThinkingHigh}}, ThinkingHigh, 10, ThinkingHigh},
		{"a level with no budget", Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingLow, ThinkingHigh},
			ThinkingBudgets: map[ThinkingLevel]int{ThinkingLow: 1024}}, ThinkingHigh, 10, ThinkingHigh},
		{"a lower level with no budget is skipped", Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingLow, ThinkingMedium, ThinkingHigh},
			ThinkingBudgets: map[ThinkingLevel]int{ThinkingLow: 1024, ThinkingHigh: 4096}}, ThinkingHigh, 3000, ThinkingLow},
	} {
		if got := c.caps.ThinkingWithin(c.level, c.maxTokens); got != c.want {
			t.Errorf("%s: %q at %d max tokens: %q, want %q", c.name, c.level, c.maxTokens, got, c.want)
		}
	}
}

// TestRouteVendorShape: a route entry capped below the thinking budget of the level a call runs with there sends
// the highest level whose budget fits, mapped by the entry's capabilities when it has them.
func TestRouteVendorShape(t *testing.T) {
	model := Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingLow, ThinkingHigh},
		ThinkingBudgets: map[ThinkingLevel]int{ThinkingLow: 1024, ThinkingHigh: 4096}}
	req := Request{MaxTokens: 6000, Thinking: ThinkingHigh}
	ran := RouteVendor{MaxTokens: 2000}.Shape(&req, ThinkingHigh, model, ladder{})
	if ran != ThinkingHigh || req.MaxTokens != 2000 || req.Thinking != ThinkingLow {
		t.Errorf("capped at 2000: ran %q, sent %d max tokens at %q; want high, 2000, low", ran, req.MaxTokens, req.Thinking)
	}
	req = Request{MaxTokens: 6000}
	own := &Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingHigh}, ThinkingBudgets: map[ThinkingLevel]int{ThinkingHigh: 1500}}
	ran = RouteVendor{MaxTokens: 2000, Reasoning: ThinkingMedium, Capabilities: own}.Shape(&req, ThinkingLow, model, ladder{})
	if ran != ThinkingMedium || req.MaxTokens != 2000 || req.Thinking != ThinkingHigh {
		t.Errorf("own capabilities: ran %q, sent %d max tokens at %q; want medium, 2000, high", ran, req.MaxTokens, req.Thinking)
	}
}

// ladder is MapThinking as a ThinkingMapper, as thinking.Ladder wires it.
type ladder struct{}

func (ladder) Map(caps Capabilities, asked ThinkingLevel) ThinkingLevel {
	return MapThinking(caps, asked)
}

// TestRouteVendorOverridden: an explicit max_tokens or thinking level (an eval candidate's, a playground column's)
// drops the entry's own for that call; one it does not set keeps the entry's.
func TestRouteVendorOverridden(t *testing.T) {
	rv := RouteVendor{Vendor: "v1", MaxTokens: 3000, Reasoning: ThinkingHigh}
	for _, c := range []struct {
		name      string
		s         *Settings
		maxTokens int
		reasoning ThinkingLevel
	}{
		{"no override", nil, 3000, ThinkingHigh},
		{"model only", &Settings{Model: "m"}, 3000, ThinkingHigh},
		{"max tokens", &Settings{MaxTokens: 6000}, 0, ThinkingHigh},
		{"thinking", &Settings{Thinking: ThinkingLow}, 3000, ThinkingUnset},
		{"both", &Settings{MaxTokens: 6000, Thinking: ThinkingLow}, 0, ThinkingUnset},
	} {
		got := rv.Overridden(c.s)
		if got.MaxTokens != c.maxTokens || got.Reasoning != c.reasoning || got.Vendor != "v1" {
			t.Errorf("%s: %+v, want max tokens %d, reasoning %q", c.name, got, c.maxTokens, c.reasoning)
		}
	}
	if rv.MaxTokens != 3000 || rv.Reasoning != ThinkingHigh {
		t.Errorf("the entry itself changed: %+v", rv)
	}
}

// TestPlanTargetOutputTokens: a row's output estimate, capped at the target's max tokens when it has one.
func TestPlanTargetOutputTokens(t *testing.T) {
	for _, c := range []struct{ maxTokens, est, want int }{{2000, 5000, 2000}, {2000, 1000, 1000}, {0, 5000, 5000}} {
		if got := (PlanTarget{MaxTokens: c.maxTokens}).OutputTokens(c.est); got != c.want {
			t.Errorf("max tokens %d, estimate %d: %d, want %d", c.maxTokens, c.est, got, c.want)
		}
	}
}
