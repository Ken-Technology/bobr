// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/verdict"
)

// wire.go builds the verdict writer, its sweep job and the closer that stops it. A sweep round runs.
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
	var sweep []api.Job
	for _, j := range srv.Parts.Jobs {
		if j.Name == "adapters.verdict_sweep" {
			sweep = append(sweep, j)
		}
	}
	if len(sweep) != 1 {
		t.Fatalf("%d jobs named adapters.verdict_sweep, want 1", len(sweep))
	}
	j := sweep[0]
	if j.Every != time.Hour || j.PerProcess || j.Run == nil {
		t.Fatalf("job %s: every %v, per process %v, run set %v", j.Name, j.Every, j.PerProcess, j.Run != nil)
	}

	// A round deletes the rows whose expires_at has passed, by the server's clock, and keeps the others.
	ctx := context.Background()
	now := srv.Parts.Clock.Now()
	row := func(callID string, expires time.Time) core.VerdictRow {
		return core.VerdictRow{CallID: callID, Project: "demo", Operation: "lead.fit", Vendor: "fake-w1", VendorModel: "judge-1",
			ItemID: "c1", QuestionID: "b2b", Kind: core.EvalBoolean, Source: core.ProbabilityVendor,
			CreatedAt: expires.Add(-time.Hour), ExpiresAt: expires}
	}
	expired, kept := core.NewID(), core.NewID()
	if err := srv.Store.InsertVerdicts(ctx, []core.VerdictRow{row(expired, now.Add(-time.Minute)), row(kept, now.Add(time.Hour))}); err != nil {
		t.Fatal(err)
	}
	if err := j.Run(ctx, api.New(srv.Parts)); err != nil {
		t.Fatalf("a sweep round: %v", err)
	}
	for id, want := range map[string]int{expired: 0, kept: 1} {
		rows, err := srv.Store.ListVerdicts(ctx, "demo", id)
		if err != nil || len(rows) != want {
			t.Errorf("call %s after the sweep: %d rows (%v), want %d", id, len(rows), err, want)
		}
	}
}
