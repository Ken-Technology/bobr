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
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestCatalogEvalsIsWired: the catalog compares through the eval service, and one job catalog.evals a minute, under
// the job lock (not per process), polls the running compares, and does nothing when the parts have no catalog.
func TestCatalogEvalsIsWired(t *testing.T) {
	p, err := Wire(config.Config{MasterKey: make([]byte, 32)}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	if p.Catalog == nil {
		t.Fatal("the parts have no catalog")
	}
	if ev, ok := p.Catalog.Evaluator.(*eval.Service); !ok || ev == nil || ev != p.Evals {
		t.Fatalf("catalog evaluator %T %v, want the eval service", p.Catalog.Evaluator, p.Catalog.Evaluator)
	}
	var jobs []api.Job
	for _, j := range p.Jobs {
		if j.Name == "catalog.evals" {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) != 1 {
		t.Fatalf("%d jobs named catalog.evals, want 1", len(jobs))
	}
	j := jobs[0]
	if j.Every != time.Minute || j.PerProcess || j.Run == nil {
		t.Fatalf("job catalog.evals: every %v, per process %v, run set %v; want a minute, locked, a run", j.Every, j.PerProcess, j.Run != nil)
	}
	if err := j.Run(context.Background(), api.New(p)); err != nil {
		t.Errorf("a round with no move: %v", err)
	}
	p.Catalog = nil
	if err := j.Run(context.Background(), api.New(p)); err != nil {
		t.Errorf("a round with no catalog: %v", err)
	}
}
