// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"net/http"
	"time"
)

// writeIdle is how long one write to a client may block. A client that stops reading without
// closing its connection is cut off after it, so its handler returns and frees what it holds.
var writeIdle = 30 * time.Second

// deadlineWriter sets the connection's write deadline to now + writeIdle before every Write and
// Flush. It unwraps to the writer it wraps, so http.ResponseController reaches the connection.
type deadlineWriter struct {
	http.ResponseWriter
	rc *http.ResponseController // on the wrapped writer
}

func newDeadlineWriter(w http.ResponseWriter) *deadlineWriter {
	return &deadlineWriter{ResponseWriter: w, rc: http.NewResponseController(w)}
}

// extend moves the write deadline to now + writeIdle. A writer with no connection to set it on
// (http.ErrNotSupported), or one whose connection is gone, is left as it is.
func (d *deadlineWriter) extend() {
	_ = d.rc.SetWriteDeadline(time.Now().Add(writeIdle))
}

func (d *deadlineWriter) Write(p []byte) (int, error) {
	d.extend()
	return d.ResponseWriter.Write(p)
}

// FlushError flushes what is buffered, with a fresh deadline. http.ResponseController.Flush calls it.
func (d *deadlineWriter) FlushError() error {
	d.extend()
	return d.rc.Flush()
}

// Flush is http.Flusher's Flush, for a handler that asserts the interface.
func (d *deadlineWriter) Flush() { _ = d.FlushError() }

// Unwrap returns the writer it wraps, for http.ResponseController.
func (d *deadlineWriter) Unwrap() http.ResponseWriter { return d.ResponseWriter }
