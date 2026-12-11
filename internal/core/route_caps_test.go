// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "testing"

// TestRouteVendorMaxTokensFor: an entry's max_tokens bounds the caller's and stands in for none; an entry with
// none sends the caller's as it is.
func TestRouteVendorMaxTokensFor(t *testing.T) {
	for _, c := range []struct{ entry, caller, want int }{
		{8000, 6000, 6000},
		{3000, 6000, 3000},
		{2000, 0, 2000},
		{2000, 2000, 2000},
		{0, 6000, 6000},
		{0, 0, 0},
	} {
		if got := (RouteVendor{MaxTokens: c.entry}).MaxTokensFor(c.caller); got != c.want {
			t.Errorf("entry %d, caller %d: %d, want %d", c.entry, c.caller, got, c.want)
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
