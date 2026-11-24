// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package thinking maps the thinking level a call asks for onto the levels a model or vendor declares.
package thinking

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Ladder is the core.ThinkingMapper bobr wires.
type Ladder struct{}

var _ core.ThinkingMapper = Ladder{}

// Map returns the level to send for the level asked, by the declared levels in caps.
// A declared level is sent as it is. Any other level rounds up to the nearest
// declared level, or down to the highest one when none is above. None is sent only
// when it was asked and is declared, so rounding never turns thinking off. Nothing
// is sent when nothing was asked, when asked is off the ladder, or when caps
// declare no level to send.
func (Ladder) Map(caps core.Capabilities, asked core.ThinkingLevel) core.ThinkingLevel {
	want := slices.Index(core.ThinkingLadder, asked)
	if want < 0 {
		return core.ThinkingUnset
	}
	up, top := -1, -1 // the ranks of the lowest candidate at or above asked, and of the highest candidate
	for _, l := range caps.ThinkingLevels {
		r := slices.Index(core.ThinkingLadder, l)
		if r < 0 || (l == core.ThinkingNone && asked != core.ThinkingNone) {
			continue
		}
		if r >= want && (up < 0 || r < up) {
			up = r
		}
		top = max(top, r)
	}
	switch {
	case up >= 0:
		return core.ThinkingLadder[up]
	case top >= 0:
		return core.ThinkingLadder[top]
	}
	return core.ThinkingUnset
}
