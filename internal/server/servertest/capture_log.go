// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest

import (
	"bytes"
	"log"
	"log/slog"
	"sync"
	"sync/atomic"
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

// handler answers a handler that writes each record to l as a JSON line, at debug level and above.
func (l *Log) handler() slog.Handler {
	return slog.NewJSONHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug})
}

// captured is the Log CaptureLog set; nil when none is set. A server of an earlier test can still build its
// logger while CaptureLog runs, so it is read and written atomically.
var captured atomic.Pointer[Log]

// CaptureLog makes every server StartEmpty, Start, StartKeepingLog and Second build until t ends also write its log,
// as JSON lines at debug level, to the Log it answers, so a test can read what bobr logged: that a secret never
// reached the log, say. Until t ends, code that logs through slog.Default or the log package writes there too, and
// to the log package's output at info level as before. A test that calls it must not run in parallel.
func CaptureLog(t testing.TB) *Log {
	l := &Log{}
	captured.Store(l)
	old, out, flags := slog.Default(), log.Writer(), log.Flags()
	// A text handler on out, not old's handler: slog's own default handler writes through the log package, which
	// SetDefault points at the new handler, so each record would come back to it.
	slog.SetDefault(slog.New(slog.NewMultiHandler(slog.NewTextHandler(out, nil), l.handler())))
	t.Cleanup(func() {
		captured.Store(nil)
		slog.SetDefault(old)
		log.SetOutput(out) // SetDefault(old) leaves the log package on the capture when old is slog's own default
		log.SetFlags(flags)
	})
	return l
}

// withCaptured answers base with each record also written to the Log CaptureLog set; base when none is set.
func withCaptured(base *slog.Logger) *slog.Logger {
	l := captured.Load()
	if l == nil {
		return base
	}
	return slog.New(slog.NewMultiHandler(base.Handler(), l.handler()))
}
