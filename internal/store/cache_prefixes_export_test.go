// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import "testing"

// SetFingerprintDeleteBatch makes DeleteFingerprintsBefore delete n rows a statement until t ends.
// The test must not run in parallel.
func SetFingerprintDeleteBatch(t testing.TB, n int64) {
	old := fingerprintDeleteBatch
	fingerprintDeleteBatch = n
	t.Cleanup(func() { fingerprintDeleteBatch = old })
}
