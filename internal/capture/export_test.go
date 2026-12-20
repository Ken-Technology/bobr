// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package capture

import "time"

// SetFailLogEvery sets the shortest time between two "captures not stored" lines, which is a minute
// outside tests. Call it before any capture fails.
func SetFailLogEvery(w *Writer, d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failEvery = d
}

// SetBusyTimes sets how long a capture the store answers core.ErrBusy for waits before it is tried again, and how
// long it is tried before it counts as failed: 100ms and 30s outside tests. Call it before any capture.
func SetBusyTimes(w *Writer, retry, give time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busyRetry, w.busyFor = retry, give
}
