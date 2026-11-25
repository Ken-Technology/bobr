// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/verdict"
)

// wire.go builds the verdict writer, its sweep job and the closer that stops it.
func TestVerdictsWiring(t *testing.T) {
	var w *verdict.Writer
	// Cleanups run last registered first: this one runs after the server's stop, which must have closed the writer.
	t.Cleanup(func() {
		if w == nil {
			return
		}
		before := w.Stats().Dropped
		w.Add(core.VerdictBatch{CallID: core.NewID(), Project: "demo", Rows: make([]core.VerdictRow, 2)})
		if got := w.Stats().Dropped - before; got != 2 {
			t.Errorf("after the stop, Add dropped %d rows, want 2: the stop did not close the writer", got)
		}
	})
	srv := servertest.StartEmpty(t)

	var ok bool
	if w, ok = srv.Parts.Verdicts.(*verdict.Writer); !ok {
		t.Fatalf("Parts.Verdicts is %T, want *verdict.Writer", srv.Parts.Verdicts)
	}
	found := 0
	for _, j := range srv.Parts.Jobs {
		if j.Name != "adapters.verdict_sweep" {
			continue
		}
		found++
		if j.Every != time.Hour || j.PerProcess || j.Run == nil {
			t.Errorf("job %s: every %v, per process %v, run set %v", j.Name, j.Every, j.PerProcess, j.Run != nil)
		}
	}
	if found != 1 {
		t.Fatalf("%d jobs named adapters.verdict_sweep, want 1", found)
	}
}
