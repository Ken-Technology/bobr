// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import "time"

// SetRefreshTimeout sets the statement timeout of each hour's refresh until the returned func restores it.
func SetRefreshTimeout(d time.Duration) (restore func()) {
	old := refreshTimeout
	refreshTimeout = d
	return func() { refreshTimeout = old }
}
