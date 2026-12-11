// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// A run keeps its tenant through create, read, list and update, and the list filters by it.
func TestEvalRunTenant(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	when := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	acme, plain := importedRun("t-1", when), importedRun("t-2", when.Add(time.Hour))
	acme.Tenant = "acme"
	for _, r := range []*core.EvalRun{acme, plain} {
		if err := st.CreateRun(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.GetEvalRun(ctx, "demo", acme.ID)
	if err != nil || got.Tenant != "acme" {
		t.Fatalf("run %+v %v, want tenant acme", got, err)
	}
	if got, err = st.GetEvalRun(ctx, "demo", plain.ID); err != nil || got.Tenant != "" {
		t.Fatalf("run %+v %v, want no tenant", got, err)
	}
	runs, _, err := st.ListEvalRuns(ctx, "demo", core.RunFilter{Tenant: "acme"})
	if err != nil || len(runs) != 1 || runs[0].ID != acme.ID {
		t.Fatalf("tenant acme: %v %v", runs, err)
	}
	if runs, _, err = st.ListEvalRuns(ctx, "demo", core.RunFilter{}); err != nil || len(runs) != 2 {
		t.Fatalf("every run: %v %v", runs, err)
	}
	acme.Summary = &core.RunSummary{}
	if err := st.UpdateRun(ctx, acme); err != nil {
		t.Fatal(err)
	}
	if got, err = st.GetEvalRun(ctx, "demo", acme.ID); err != nil || got.Tenant != "acme" {
		t.Fatalf("after update %+v %v, want tenant acme", got, err)
	}
}
