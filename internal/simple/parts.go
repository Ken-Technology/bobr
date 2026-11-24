// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package simple holds small stand-ins for the call-path parts: no-op hooks, an always-open gate, a router
// with no fallback rules, and a ledger that writes rows directly. Tests use them as doubles; wire.go wires
// only the hooks.
package simple

import (
	"context"
	"log/slog"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Gate always allows: no circuit breaker, no limits.
type Gate struct{}

var _ core.Gate = Gate{}

// Allow returns a done that does nothing with the usage and the error, and a nil refusal.
func (Gate) Allow(core.Target) (func(core.Usage, *core.VendorError), *core.VendorError) {
	return func(core.Usage, *core.VendorError) {}, nil
}

// Capturer stores nothing.
type Capturer struct{}

var _ core.Capturer = Capturer{}

// Capture stores nothing and returns false, so every row says has_capture false.
func (Capturer) Capture(context.Context, core.CallRow, []byte, []byte) bool { return false }

// Ledger inserts each row as it is recorded, on the call path. A failed
// insert logs a warning and never fails the call.
type Ledger struct {
	st  core.Store
	log *slog.Logger
}

var _ core.Ledger = (*Ledger)(nil)

// NewLedger returns a ledger that writes to st.
func NewLedger(st core.Store, log *slog.Logger) *Ledger {
	return &Ledger{st: st, log: log}
}

// Record inserts the row with its own 5-second context, so a cancelled request still records.
func (l *Ledger) Record(row core.CallRow) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := l.st.InsertCalls(ctx, []core.CallRow{row}); err != nil {
		l.log.Warn("ledger: row not stored", "call_id", row.CallID, "attempt", row.Attempt, "err", err)
	}
}

// Close has nothing to flush.
func (l *Ledger) Close(context.Context) error { return nil }
