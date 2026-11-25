// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestCatalogFetchJobIsWired: the server runs catalog.fetch every minute in one process at a time. A process's
// first round, at start, fetches nothing; the next one runs what is due.
func TestCatalogFetchJobIsWired(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	srv, err := Build(config.Config{MasterKey: make([]byte, 32), CatalogOffline: true}, st, slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	if srv.Parts.Catalog == nil {
		t.Fatal("Parts.Catalog is nil")
	}
	var jobs []api.Job
	for _, j := range srv.Parts.Jobs {
		if j.Name == "catalog.fetch" {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) != 1 {
		t.Fatalf("Parts.Jobs has %d catalog.fetch jobs, want 1", len(jobs))
	}
	j := jobs[0]
	if j.Every != time.Minute || j.PerProcess || j.Run == nil || j.Drain != nil {
		t.Fatalf("catalog.fetch: every %v, per process %v, run set %v, drain set %v; want every minute, under the job lock, "+
			"a Run and no Drain", j.Every, j.PerProcess, j.Run != nil, j.Drain != nil)
	}

	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, fmt.Sprintf("%064x", 1), false); err != nil {
		t.Fatal(err)
	}
	vendorsRuns := func() int {
		t.Helper()
		runs, err := st.ListRuns(ctx, "vendors", "demo", 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		return len(runs)
	}
	if err := j.Run(ctx, srv.API); err != nil {
		t.Fatalf("first round: %v", err)
	}
	if n := vendorsRuns(); n != 0 {
		t.Fatalf("the first round ran vendors %d times, want none", n)
	}
	if err := j.Run(ctx, srv.API); err != nil {
		t.Fatalf("second round: %v", err)
	}
	if n := vendorsRuns(); n != 1 {
		t.Fatalf("the second round ran vendors %d times, want once", n)
	}
	if err := j.Run(ctx, srv.API); err != nil {
		t.Fatalf("third round: %v", err)
	}
	if n := vendorsRuns(); n != 1 {
		t.Fatalf("vendors ran %d times in two rounds a moment apart, want once", n)
	}
}
