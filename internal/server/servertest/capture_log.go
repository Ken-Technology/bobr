// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest

import (
	"bytes"
	"log/slog"
	"sync"
	"testing"
)

// Log holds what the servers wrote to their log since CaptureLog, as JSON lines. It is safe for concurrent use.
type Log struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// String answers everything logged so far.
func (l *Log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// captured is the Log CaptureLog set; nil when none is set.
var captured *Log

// CaptureLog makes every server StartEmpty, Start, StartKeepingLog and Second build until t ends also write its log,
// as JSON lines at debug level, to the Log it answers, so a test can read what bobr logged: that a secret never
// reached the log, say. A test that calls it must not run in parallel.
func CaptureLog(t testing.TB) *Log {
	l := &Log{}
	captured = l
	t.Cleanup(func() { captured = nil })
	return l
}

// withCaptured answers log with each record also written to the Log CaptureLog set; log when none is set.
func withCaptured(log *slog.Logger) *slog.Logger {
	if captured == nil {
		return log
	}
	return slog.New(slog.NewMultiHandler(log.Handler(), slog.NewJSONHandler(captured, &slog.HandlerOptions{Level: slog.LevelDebug})))
}
