// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestRollupJobWired: one job observability.rollups a minute, under the job lock (not per process), whose run
// recomputes the dirty hours of the store.
func TestRollupJobWired(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	p, err := Wire(config.Config{MasterKey: make([]byte, 32)}, st, slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	var job *api.Job
	for i, j := range p.Jobs {
		if j.Name != "observability.rollups" {
			continue
		}
		if job != nil {
			t.Fatal("two jobs named observability.rollups")
		}
		job = &p.Jobs[i]
	}
	if job == nil {
		t.Fatal("no job named observability.rollups")
	}
	if job.Every != time.Minute || job.PerProcess || job.Run == nil {
		t.Fatalf("job observability.rollups: every %v, per process %v, run set %v; want a minute, locked, a run",
			job.Every, job.PerProcess, job.Run != nil)
	}
	hour := time.Now().UTC().Truncate(time.Hour).Add(-3 * time.Hour)
	if err := st.MarkRollupsDirty(ctx, "demo", hour, hour.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := job.Run(ctx, api.New(p)); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM calls_hourly_dirty`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("dirty hours after a run: %d %v, want 0", left, err)
	}
}
