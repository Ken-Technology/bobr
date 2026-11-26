// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"testing"
)

// The swap helpers external tests use. Call them before the test starts a server, so the server has
// stopped when the registry entry is put back.

// SwapStopRules makes rules the stop rules until the test ends.
func SwapStopRules(t testing.TB, rules ...StopRule) {
	t.Helper()
	old := stopRules
	stopRules = rules
	t.Cleanup(func() { stopRules = old })
}

// SwapPairScorer makes f the pair scorer factory of typ until the test ends.
func SwapPairScorer(t testing.TB, typ string, f PairScorerFactory) {
	t.Helper()
	old, had := pairScorers[typ]
	pairScorers[typ] = f
	t.Cleanup(func() {
		if had {
			pairScorers[typ] = old
		} else {
			delete(pairScorers, typ)
		}
	})
}

// SwapScorer makes f the scorer factory of typ until the test ends.
func SwapScorer(t testing.TB, typ string, f ScorerFactory) {
	t.Helper()
	old, had := scorers[typ]
	scorers[typ] = f
	t.Cleanup(func() {
		if had {
			scorers[typ] = old
		} else {
			delete(scorers, typ)
		}
	})
}

// ExecuteForTest executes one run in the caller's goroutine, as the executor does.
func ExecuteForTest(ctx context.Context, s *Service, project, id string) { s.execute(ctx, project, id) }
