// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/store"
)

// wallClock is the clock the capture writer reads.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// The capture writer stores one capture at a time, so a capture that waited for a trace's span write would hold back
// the captures of every other trace queued behind it, a gateway call's included, and lose its own once the write
// timed out. A capture of a trace whose lock a span write holds is set aside instead: another trace's capture is
// stored at once, and the held one once the span write ends.
func TestCaptureWriterDoesNotWaitForABusyTrace(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	box, err := secretbox.New(bytes.Repeat([]byte{0x42}, 32), capture.BoxPurpose)
	if err != nil {
		t.Fatal(err)
	}
	w := capture.New(st, box, nil, wallClock{}, slog.New(slog.NewTextHandler(io.Discard, nil)), capture.Options{})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = w.Close(ctx)
	}()

	// A span write of traceT holds its lock.
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := store.LockTracesForTest(ctx, tx, "demo", []string{traceT}, false); err != nil {
		t.Fatal(err)
	}
	held, free := core.NewID(), core.NewID()
	for _, r := range []core.CallRow{{CallID: held, TraceID: traceT}, {CallID: free, TraceID: onTrace}} {
		r.Project, r.Operation = "demo", "support.reply"
		if !w.Capture(ctx, r, []byte("my invoice for march is wrong"), []byte("a refund is on its way")) {
			t.Fatal("Capture refused")
		}
	}
	for deadline := time.Now().Add(2 * time.Second); delCount(t, st, `captures WHERE call_id = $1::uuid`, free) == 0; {
		if time.Now().After(deadline) {
			t.Fatal("another trace's capture was not stored while a span write held traceT")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if delCount(t, st, `captures WHERE call_id = $1::uuid`, held) != 0 {
		t.Fatal("the capture of traceT was stored while a span write held it")
	}

	// The span write ends with traceT capture on: its capture is stored, not lost.
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := w.Flush(fctx); err != nil {
		t.Fatal(err)
	}
	if n := delCount(t, st, `captures WHERE call_id = $1::uuid`, held); n != 1 {
		t.Errorf("the capture of traceT: %d stored, want 1", n)
	}
	if s := w.Stats(); s.Written != 2 || s.Failed != 0 {
		t.Errorf("writer stats %+v, want both written", s)
	}
}
