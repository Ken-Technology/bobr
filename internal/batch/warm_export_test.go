// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"testing"
	"time"
)

// SetWarmWait sets the most a chunk's warms hold up its submit until the test ends. A test that calls it must not
// run in parallel.
func SetWarmWait(t testing.TB, d time.Duration) {
	t.Helper()
	prev := warmWait
	warmWait = d
	t.Cleanup(func() { warmWait = prev })
}

// SetWarmParallel sets the warm calls a chunk runs at once until the test ends. A test that calls it must not run
// in parallel.
func SetWarmParallel(t testing.TB, n int) {
	t.Helper()
	prev := warmParallel
	warmParallel = n
	t.Cleanup(func() { warmParallel = prev })
}
