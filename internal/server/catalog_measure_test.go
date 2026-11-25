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

// TestCatalogMeasureJobIsWired: one job catalog.measure an hour, under the job lock (not per process), whose round
// runs the catalog's measure, and does nothing when the parts have no catalog.
func TestCatalogMeasureJobIsWired(t *testing.T) {
	p, err := Wire(config.Config{MasterKey: make([]byte, 32)}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	var jobs []api.Job
	for _, j := range p.Jobs {
		if j.Name == "catalog.measure" {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) != 1 {
		t.Fatalf("%d jobs named catalog.measure, want 1", len(jobs))
	}
	j := jobs[0]
	if j.Every != time.Hour || j.PerProcess || j.Run == nil {
		t.Fatalf("job catalog.measure: every %v, per process %v, run set %v; want an hour, locked, a run", j.Every, j.PerProcess, j.Run != nil)
	}
	if p.Catalog == nil {
		t.Fatal("the parts have no catalog")
	}
	if err := j.Run(context.Background(), api.New(p)); err != nil {
		t.Errorf("a round with no due move: %v", err)
	}
	p.Catalog = nil
	if err := j.Run(context.Background(), api.New(p)); err != nil {
		t.Errorf("a round with no catalog: %v", err)
	}
}
