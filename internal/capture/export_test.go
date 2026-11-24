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
