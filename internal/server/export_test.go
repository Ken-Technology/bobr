// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"net/http"
	"time"
)

// SetWriteIdle sets how long one write to a client may block, for a test, and returns what puts it back.
func SetWriteIdle(d time.Duration) (restore func()) {
	old := writeIdle
	writeIdle = d
	return func() { writeIdle = old }
}

// WithWriteDeadline wraps w the way Build wraps every request's writer.
func WithWriteDeadline(w http.ResponseWriter) http.ResponseWriter { return newDeadlineWriter(w) }
