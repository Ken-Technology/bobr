// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import "testing"

// SetExplainMaxEvents lowers the most events an explain answers until the test ends. A test that calls it must
// not run in parallel.
func SetExplainMaxEvents(t testing.TB, n int) {
	t.Helper()
	prev := explainMaxEvents
	explainMaxEvents = n
	t.Cleanup(func() { explainMaxEvents = prev })
}
