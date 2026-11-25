// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import "github.com/Ken-Technology/bobr/internal/core"

// cost_per_call is what an arm spends per call: every attempt's cost over the calls. A response cache hit
// costs 0 and counts as a call: that is the arm's real cost.
func init() {
	Default.Register(Call("cost_per_call", core.BetterLower, core.UnitColCost, core.UnitColCalls))
}
