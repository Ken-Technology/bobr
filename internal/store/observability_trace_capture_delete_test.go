// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// waitForLockWait waits up to 10 seconds until a statement of the test database that contains what waits for a lock
// of kind event ("transactionid", "tuple", "advisory", "relation"), or until done is closed.
func waitForLockWait(t *testing.T, st *store.PG, event, what string, done <-chan struct{}) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		select {
		case <-done:
			return
		default:
		}
		if delCount(t, st, `pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'
			AND wait_event = $1 AND query LIKE '%' || $2 || '%'`, event, what) > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no statement with %q waited for a %s lock", what, event)
		}
	}
}

// Deleting a capture-off trace, with bobr traces delete or by retention, deletes its record that it is capture off,
// with its spans. A span of the trace that a request stores while the deletion runs waits for it, then decides
// capture again: stored capture off, it records the trace again, so the trace stays capture off for every later
// write. Without the wait, the span could be stored after the deletion's span DELETE and before its record's: it
// stayed stored capture off while its trace read capture on, and the trace's later spans and texts were kept.
//
// The test holds the record's row, so the deletion waits right before it deletes the record.
func TestDeletingATraceKeepsALaterCaptureOffSpanOff(t *testing.T) {
	deleteWhileASpanComes(t, "pg_advisory_xact_lock", func(ctx context.Context, st *store.PG) error {
		later := minimalSpan("demo", 1)
		later.Name, later.CaptureOff = "execute_tool", true
		_, err := st.PutSpans(ctx, []core.SpanRecord{later}, nil)
		return err
	})
}

// A process of an older version, still running during a rolling upgrade, takes no trace lock of its own, but the
// statement that stores its span takes it (the spans trigger of migration 1105). So its capture-off span of a trace
// being deleted waits for the deletion too, then records the trace again. Without the lock, the span met the record
// before the deletion removed it, recorded nothing, and stayed stored capture off while its trace read capture on.
func TestDeletingATraceKeepsAnOlderProcessCaptureOffSpanOff(t *testing.T) {
	deleteWhileASpanComes(t, "INSERT INTO spans", func(ctx context.Context, st *store.PG) error {
		return storeOlderSpan(ctx, st.Pool(), "00000000000000a1", "0190a000-0000-7000-8000-0000000000c1", true)
	})
}

// deleteWhileASpanComes deletes a capture-off trace, with bobr traces delete and by retention, while put stores a
// capture-off span of it; waits is part of the statement of put that waits for the deletion's trace lock. Then the
// trace reads capture off if a capture-off span of it is stored, and its later span and texts keep nothing.
func deleteWhileASpanComes(t *testing.T, waits string, put func(context.Context, *store.PG) error) {
	for name, del := range map[string]func(context.Context, *store.PG) error{
		"bobr traces delete": func(ctx context.Context, st *store.PG) error {
			_, err := st.DeleteTrace(ctx, "demo", traceT, false, delAudit)
			return err
		},
		"retention": func(ctx context.Context, st *store.PG) error {
			_, err := st.DeleteTracesBefore(ctx, "demo", time.Now(), 1000)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			st, _ := dsSetup(t)
			first := minimalSpan("demo", 0)
			first.Name, first.CaptureOff = "invoke_agent", true
			if _, err := st.PutSpans(ctx, []core.SpanRecord{first}, nil); err != nil {
				t.Fatal(err)
			}
			refresh(t, st, 1) // retention finds a trace by its summary

			hold, err := st.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = hold.Rollback(ctx) }()
			if _, err := hold.Exec(ctx, `SELECT 1 FROM capture_off_traces WHERE project = 'demo' AND trace_id = $1 FOR UPDATE`,
				traceT); err != nil {
				t.Fatal(err)
			}
			deleted := make(chan error, 1)
			go func() { deleted <- del(ctx, st) }()
			waitForLockWait(t, st, "transactionid", "DELETE FROM capture_off_traces", nil)

			// A request of the trace stores a capture-off span while the deletion runs.
			putDone, stored := make(chan struct{}), make(chan error, 1)
			go func() {
				defer close(putDone)
				stored <- put(ctx, st)
			}()
			waitForLockWait(t, st, "advisory", waits, putDone)
			if err := hold.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-deleted; err != nil {
				t.Fatalf("delete: %v", err)
			}
			if err := <-stored; err != nil {
				t.Fatalf("storing the span: %v", err)
			}

			if n := delCount(t, st, `spans WHERE project = 'demo' AND trace_id = $1 AND capture_off`, traceT); n > 0 {
				off, err := st.CaptureOffTraces(ctx, "demo", []string{traceT})
				if err != nil || !off[traceT] {
					t.Fatalf("%d capture-off spans of the trace are stored, but it reads capture off %v (%v)", n, off[traceT], err)
				}
			}
			// Its later span and texts keep nothing.
			text := minimalSpan("demo", 2)
			text.Name, text.HasText = "my invoice for march is wrong", true
			if _, err := st.PutSpans(ctx, []core.SpanRecord{text}, nil); err != nil {
				t.Fatal(err)
			}
			gw := core.NewID()
			for _, id := range []string{text.ID, gw} {
				if err := st.PutCapture(ctx, core.Capture{CallID: id, Project: "demo", TraceID: traceT, CreatedAt: time.Now(),
					ExpiresAt: time.Now().Add(time.Hour)}, []byte("req"), []byte("resp")); err != nil {
					t.Fatal(err)
				}
			}
			if n := delCount(t, st, `spans WHERE project = 'demo' AND trace_id = $1 AND (NOT capture_off OR has_text
				OR name LIKE '%invoice%')`, traceT); n != 0 {
				t.Errorf("%d later spans of the trace kept capture on or the user's text", n)
			}
			if n := delCount(t, st, `captures WHERE call_id = ANY($1::uuid[])`, []string{text.ID, gw}); n != 0 {
				t.Errorf("%d texts of the trace were stored", n)
			}
		})
	}
}
