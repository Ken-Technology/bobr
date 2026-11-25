// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import "testing"

// SetLatencySampleCalls sets the call budget per arm of LatencySample to n until t ends. The test must not run
// in parallel.
func SetLatencySampleCalls(t testing.TB, n int) {
	old := latencySampleCalls
	latencySampleCalls = n
	t.Cleanup(func() { latencySampleCalls = old })
}
