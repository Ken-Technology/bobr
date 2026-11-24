// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// heldLedger keeps every row it is given until Flush, as a ledger writer whose batch has not
// been written yet does, then hands them to the real writer.
type heldLedger struct {
	inner core.Ledger
	mu    sync.Mutex
	held  []core.CallRow
}

func (l *heldLedger) Record(row core.CallRow) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.held = append(l.held, row)
}

func (l *heldLedger) Flush(ctx context.Context) error {
	l.mu.Lock()
	rows := l.held
	l.held = nil
	l.mu.Unlock()
	for _, row := range rows {
		l.inner.Record(row)
	}
	if f, ok := l.inner.(interface{ Flush(context.Context) error }); ok {
		return f.Flush(ctx)
	}
	return nil
}

func (l *heldLedger) Close(ctx context.Context) error {
	if err := l.Flush(ctx); err != nil {
		return err
	}
	return l.inner.Close(ctx)
}

// TestExpectLedgerSettlesFirst proves expect_ledger counts the rows the ledger writer still holds:
// without that, a case that expects no row (or N rows) passes before the next row is written.
func TestExpectLedgerSettlesFirst(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Ledger = &heldLedger{inner: p.Ledger} })
	id := core.NewID()
	srv.Parts.Ledger.Record(core.CallRow{ID: id, CallID: id, Attempt: 1, Project: srv.Project, StartedAt: time.Now(),
		Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1",
		Vendor: "fake-a", VendorModel: "small-1", Status: "ok", CostSource: core.CostNone, CacheStatus: "off",
		Trusted: true, Source: "gateway"})

	r := &caseRun{t: t, srv: srv}
	if out := r.expectLedger(&LedgerExpect{Count: 0}); len(out) == 0 {
		t.Fatal("expect_ledger with count 0 passed while the writer held one row; it must settle the ledger first")
	}
	if out := r.expectLedger(&LedgerExpect{Count: 1, Rows: []any{map[string]any{"id": id, "status": "ok"}}}); len(out) > 0 {
		t.Fatalf("expect_ledger with count 1: %v", out)
	}
}
