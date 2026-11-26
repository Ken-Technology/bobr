// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// roundClock is the clock a round measures its budget with. A test replaces it.
var roundClock = time.Now

// RefreshRound is one run of the job observability.rollups: it recomputes the dirty hours of the rollup,
// RefreshBatch hours per store call, until the store answers 0 hours or an error, or RoundBudget has passed since
// the round began. The server runs the job every minute in one process at a time, under the lock
// job:observability.rollups.
func RefreshRound(ctx context.Context, st core.Store) error {
	start := roundClock()
	for {
		n, err := st.RefreshRollups(ctx, RefreshBatch)
		if err != nil || n == 0 || roundClock().Sub(start) >= RoundBudget {
			return err
		}
	}
}
