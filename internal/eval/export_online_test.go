// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import "testing"

// OnlineRound runs one round of the loop online at a time the test picks.
var OnlineRound = onlineRound

// SwapCallsLimits makes items the most calls a backfill or online run scores and rows the most ledger
// rows its planner reads until the test ends. Call it before the test starts a server.
func SwapCallsLimits(t testing.TB, items, rows int) {
	t.Helper()
	oldItems, oldRows := maxCallItems, callsScanLimit
	maxCallItems, callsScanLimit = items, rows
	t.Cleanup(func() { maxCallItems, callsScanLimit = oldItems, oldRows })
}
