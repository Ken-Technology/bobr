// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func importedRun(external string, at time.Time) *core.EvalRun {
	return &core.EvalRun{ID: core.NewID(), Project: "demo", Kind: core.RunKindImport, Split: core.SplitAll, Repeats: 1,
		Executor: core.ExecutorClient, Status: core.RunDone, CreatedBy: "alice", CreatedByKind: "key",
		Candidates: []core.Candidate{{Kind: core.CandidateRecorded, Raw: "a"}}, CreatedAt: at, FinishedAt: &at, ExternalID: external}
}

func TestImportedRunOrigin(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	at := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	r := importedRun("exp-7", at)
	if err := st.CreateRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetEvalRun(ctx, "demo", r.ID)
	if err != nil || !got.CreatedAt.Equal(at) || got.ExternalID != "exp-7" {
		t.Fatalf("run %+v %v, want created %s and external id exp-7", got, err, at)
	}
	plain := importedRun("", time.Time{})
	plain.FinishedAt = nil
	if err := st.CreateRun(ctx, plain); err != nil || time.Since(plain.CreatedAt) > time.Minute || plain.ExternalID != "" {
		t.Fatalf("undated run %+v %v, want created now", plain, err)
	}
	if got, err := st.GetEvalRun(ctx, "demo", plain.ID); err != nil || got.ExternalID != "" {
		t.Fatalf("undated run %+v %v, want no external id", got, err)
	}
	ids, err := st.ImportedRunIDs(ctx, "demo", []string{"exp-7", "exp-8"})
	if err != nil || len(ids) != 1 || ids["exp-7"] != r.ID {
		t.Fatalf("imported ids %v %v", ids, err)
	}
	if ids, err := st.ImportedRunIDs(ctx, "demo", nil); err != nil || len(ids) != 0 {
		t.Fatalf("no ids: %v %v", ids, err)
	}
	if err := st.CreateRun(ctx, importedRun("exp-7", at)); !errors.Is(err, core.ErrExists) && !errors.Is(err, core.ErrConflict) {
		t.Fatalf("second run with exp-7: %v, want a conflict", err)
	}
	// Two runs without an external id never collide.
	other := importedRun("", time.Time{})
	if err := st.CreateRun(ctx, other); err != nil {
		t.Fatalf("a second run without an external id: %v", err)
	}
}
