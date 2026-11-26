// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

// SetFromCallsLimits sets the most cases one addCasesFromCalls makes and the most one of its writes takes until
// restore runs. A test that calls it must not run in parallel with another from-calls request.
func SetFromCallsLimits(sample, chunk int) (restore func()) {
	prevSample, prevChunk := maxFromCallsSample.Swap(int64(sample)), fromCallsChunk.Swap(int64(chunk))
	return func() {
		maxFromCallsSample.Store(prevSample)
		fromCallsChunk.Store(prevChunk)
	}
}
