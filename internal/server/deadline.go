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

// writePiece is the most one deadline covers. A Write larger than it goes out in pieces of this
// size, each with a fresh deadline, so a large answer cuts off only a client that stops reading,
// never one that reads it slowly.
const writePiece = 64 << 10

// deadlineWriter sets the connection's write deadline to now + writeIdle before every Flush and
// every writePiece bytes written. It unwraps to the writer it wraps, so http.ResponseController
// reaches the connection.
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

// Write writes p in pieces of at most writePiece bytes, each with a fresh deadline. An empty p is
// still written once, so it sends the header as it would unwrapped.
func (d *deadlineWriter) Write(p []byte) (int, error) {
	n := 0
	for {
		piece := p[n:]
		if len(piece) > writePiece {
			piece = piece[:writePiece]
		}
		d.extend()
		m, err := d.ResponseWriter.Write(piece)
		n += m
		if err != nil || n == len(p) {
			return n, err
		}
	}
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
