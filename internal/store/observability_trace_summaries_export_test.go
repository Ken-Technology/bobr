// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"testing"
	"time"
)

// SetSettleWait sets how long RefreshTraces waits for the writes in flight, until t ends. The test must not run
// in parallel.
func SetSettleWait(t testing.TB, d time.Duration) {
	old := settleWait
	settleWait = d
	t.Cleanup(func() { settleWait = old })
}
