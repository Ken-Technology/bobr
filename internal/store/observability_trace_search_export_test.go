// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"testing"
	"time"
)

// SetTextSearchTimeout sets the statement timeout of a trace list with a text term to d until t ends.
func SetTextSearchTimeout(t *testing.T, d time.Duration) {
	old := textSearchTimeout
	textSearchTimeout = d
	t.Cleanup(func() { textSearchTimeout = old })
}
