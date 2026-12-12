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

// SetStopWait sets how long stop waits for the requests in flight and the jobs, for a test, and returns what puts
// it back.
func SetStopWait(d time.Duration) (restore func()) {
	old := stopWait
	stopWait = d
	return func() { stopWait = old }
}

// WithWriteDeadline wraps w the way Build wraps every request's writer.
func WithWriteDeadline(w http.ResponseWriter) http.ResponseWriter { return newDeadlineWriter(w) }
