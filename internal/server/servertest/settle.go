// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest

import (
	"context"
	"testing"
	"time"
)

// flusher is a part that writes in the background and can wait until it has
// written everything it was given: the ledger writer and the capture writer.
type flusher interface {
	Flush(ctx context.Context) error
}

// Settle waits until the ledger and the capturer have written everything they
// were given, so a test reads what its calls recorded. Do and CLI call it
// before every request; a test that reads s.Store directly calls it first.
// It waits up to a minute: the capturer writes one capture at a time, and on a
// busy machine 500 of them took over 10 seconds.
func (s *Server) Settle(t testing.TB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, part := range []any{s.Parts.Ledger, s.Parts.Capturer} {
		if f, ok := part.(flusher); ok {
			if err := f.Flush(ctx); err != nil {
				t.Fatalf("servertest: settle: %v", err)
			}
		}
	}
}
