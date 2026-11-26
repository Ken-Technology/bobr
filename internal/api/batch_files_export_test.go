// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

// SetMaxUploadBytes sets the most bytes an upload's file may hold until restore runs: a test lowers the 200 MiB
// limit to reach it with a small body. A test that calls it must not run in parallel with another upload.
func SetMaxUploadBytes(n int64) (restore func()) {
	prev := maxUploadBytes.Swap(n)
	return func() { maxUploadBytes.Store(prev) }
}
