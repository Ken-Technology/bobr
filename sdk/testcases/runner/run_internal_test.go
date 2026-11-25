// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"reflect"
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

// answersDriver answers each message with the next of its answers and keeps the messages it got.
type answersDriver struct {
	answers []map[string]any
	got     []map[string]any
}

func (d *answersDriver) Send(msg map[string]any) (map[string]any, error) {
	d.got = append(d.got, msg)
	ans := d.answers[0]
	d.answers = d.answers[1:]
	return ans, nil
}

func (d *answersDriver) Close() error { return nil }

// TestAnswerPlaceholders proves {{answer.<key>}} takes the newest SDK answer that has the key as a non-empty
// string, in an sdk message and in an expectation, and that a key no earlier answer has fails the step.
func TestAnswerPlaceholders(t *testing.T) {
	d := &answersDriver{answers: []map[string]any{{"x": "a"}, {"x": "b", "y": ""}, {"z": 1}, {}}}
	r := &caseRun{t: t, d: d}
	for _, s := range []Step{{SDK: map[string]any{"op": "call"}}, {SDK: map[string]any{"op": "call"}}, {SDK: map[string]any{"op": "call"}}} {
		if out := r.step(s); len(out) > 0 {
			t.Fatal(out)
		}
	}

	if out := r.step(Step{SDK: map[string]any{"op": "call", "traceparent": "00-{{answer.x}}-01"}}); len(out) > 0 {
		t.Fatal(out)
	}
	if got := d.got[3]["traceparent"]; got != "00-b-01" {
		t.Errorf("the sdk message got traceparent %v, want 00-b-01", got)
	}

	s, out := r.withAnswers(Step{ExpectGateway: &GatewayExpect{Route: "POST /v1/chat/completions", Count: 1,
		LastHeader: map[string]string{"traceparent": "{{answer.x}}-{{answer.x}}"}}})
	if want := map[string]string{"traceparent": "b-b"}; len(out) > 0 || !reflect.DeepEqual(s.ExpectGateway.LastHeader, want) {
		t.Errorf("withAnswers = %v, %v; want %v", s.ExpectGateway.LastHeader, out, want)
	}

	for key, step := range map[string]Step{
		"y": {ExpectLedger: &LedgerExpect{Count: 1, Rows: []any{map[string]any{"parent_span_id": "{{answer.y}}"}}}}, // only ""
		"z": {SDK: map[string]any{"op": "call", "session": "{{answer.z}}"}},                                         // not a string
	} {
		sent := len(d.got)
		out := r.step(step)
		if want := []string{"no earlier answer has " + key}; !reflect.DeepEqual(out, want) {
			t.Errorf("step with {{answer.%s}} = %v, want %v", key, out, want)
		}
		if len(d.got) != sent {
			t.Errorf("step with {{answer.%s}} sent a message to the driver", key)
		}
	}
}
