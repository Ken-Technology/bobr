// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package thinking_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

func levels(ls ...core.ThinkingLevel) core.Capabilities {
	return core.Capabilities{ThinkingLevels: ls}
}

func TestMap(t *testing.T) {
	const (
		unset   = core.ThinkingUnset
		none    = core.ThinkingNone
		minimal = core.ThinkingMinimal
		low     = core.ThinkingLow
		medium  = core.ThinkingMedium
		high    = core.ThinkingHigh
		maximum = core.ThinkingMax
	)
	cases := []struct {
		caps  core.Capabilities
		asked core.ThinkingLevel
		want  core.ThinkingLevel
	}{
		{levels(low, medium, high), none, low}, // acceptance step 9
		{levels(low, medium, high), minimal, low},
		{levels(low, medium, high), medium, medium},
		{levels(low, medium, high), maximum, high},
		{levels(low, high), medium, high},
		{levels(high, low), medium, high}, // declared in any order
		{levels(high, low), none, low},
		{levels(minimal, maximum), high, maximum},
		{levels(none, low, high), none, none},
		{levels(none, high), minimal, high},
		{levels(none), low, unset},
		{levels(none), none, none},
		{levels(), high, unset},
		{levels(low), unset, unset},
		{levels(low), "huge", unset},
	}
	for _, c := range cases {
		if got := (thinking.Ladder{}).Map(c.caps, c.asked); got != c.want {
			t.Errorf("Map(%v, %q) = %q, want %q", c.caps.ThinkingLevels, c.asked, got, c.want)
		}
	}
}

func rank(l core.ThinkingLevel) int { return slices.Index(core.ThinkingLadder, l) }

// TestMapProperties checks every set of declared levels against every asked level.
func TestMapProperties(t *testing.T) {
	asks := append([]core.ThinkingLevel{core.ThinkingUnset}, core.ThinkingLadder...)
	for mask := 0; mask < 1<<len(core.ThinkingLadder); mask++ {
		var declared []core.ThinkingLevel
		for i, l := range core.ThinkingLadder {
			if mask&(1<<i) != 0 {
				declared = append(declared, l)
			}
		}
		thinks := slices.ContainsFunc(declared, func(l core.ThinkingLevel) bool { return l != core.ThinkingNone })
		for _, asked := range asks {
			sent := thinking.Ladder{}.Map(levels(declared...), asked)
			name := fmt.Sprintf("declared %v, asked %q, sent %q", declared, asked, sent)
			if sent != core.ThinkingUnset && !slices.Contains(declared, sent) {
				t.Errorf("%s: sent a level the model does not declare", name)
			}
			if sent == core.ThinkingNone && asked != core.ThinkingNone {
				t.Errorf("%s: rounded to off", name)
			}
			if (asked == core.ThinkingUnset || len(declared) == 0) && sent != core.ThinkingUnset {
				t.Errorf("%s: sent a level with nothing to map", name)
			}
			if asked != core.ThinkingUnset && slices.Contains(declared, asked) && sent != asked {
				t.Errorf("%s: changed a level the model declares", name)
			}
			if asked != core.ThinkingUnset && thinks && sent == core.ThinkingUnset {
				t.Errorf("%s: sent nothing to a model that thinks", name)
			}
			above := slices.ContainsFunc(declared, func(l core.ThinkingLevel) bool {
				return l != core.ThinkingNone && rank(l) >= rank(asked)
			})
			if asked != core.ThinkingUnset && asked != core.ThinkingNone && above && rank(sent) < rank(asked) {
				t.Errorf("%s: rounded down with a level above", name)
			}
		}
	}
}
