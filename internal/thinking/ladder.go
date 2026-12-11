// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package thinking maps the thinking level a call asks for onto the levels a model or vendor declares.
package thinking

import "github.com/Ken-Technology/bobr/internal/core"

// Ladder is the core.ThinkingMapper bobr wires.
type Ladder struct{}

var _ core.ThinkingMapper = Ladder{}

// Map returns the level to send for the level asked, by the declared levels in caps. The rule is core.MapThinking,
// so a write checks a route entry's reasoning as a call maps it.
func (Ladder) Map(caps core.Capabilities, asked core.ThinkingLevel) core.ThinkingLevel {
	return core.MapThinking(caps, asked)
}
