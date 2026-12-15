// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestCountRunCases counts the distinct cases with a result in a run, whatever the candidates and repeats.
func TestCountRunCases(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := runFixture(t, st)
	res := func(caseID, cand string, repeat int) core.EvalResult {
		return core.EvalResult{ID: core.ResultID(r.ID, caseID, cand, repeat), RunID: r.ID, Project: r.Project, CaseID: caseID,
			Candidate: cand, Repeat: repeat, Split: core.SplitDev, Status: core.ResultOK, State: core.StateUnscored}
	}
	if n, err := st.CountRunCases(ctx, "demo", r.ID); err != nil || n != 0 {
		t.Fatalf("a run with no result: %d %v", n, err)
	}
	if _, err := st.PutResults(ctx, keys, []core.EvalResult{
		res("c01", "variant:default", 0), res("c01", "variant:default", 1), res("c01", "stable", 0), res("c02", "stable", 0),
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.CountRunCases(ctx, "demo", r.ID); err != nil || n != 2 {
		t.Errorf("CountRunCases = %d %v, want 2", n, err)
	}
	if n, err := st.CountRunCases(ctx, "other", r.ID); err != nil || n != 0 {
		t.Errorf("another project: %d %v, want 0", n, err)
	}
	if n, err := st.CountRunCases(ctx, "demo", "not-a-uuid"); err != nil || n != 0 {
		t.Errorf("an id that is not a UUID: %d %v, want 0", n, err)
	}
}

// TestCountDatasetCases counts what ListCases answers: the cases live at a time, on a split.
func TestCountDatasetCases(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	first := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	second := first.Add(24 * time.Hour)
	var early, late []core.Case
	for i := 1; i <= 10; i++ {
		c := dsCase(fmt.Sprintf("c%02d", i), fmt.Sprintf("question %d", i))
		if i <= 6 {
			early = append(early, c)
		} else {
			late = append(late, c)
		}
	}
	if _, _, err := st.PutCasesAt(ctx, k, "demo", "gold", early, first, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutCasesAt(ctx, k, "demo", "gold", late, second, dsAudit, false); err != nil {
		t.Fatal(err)
	}
	between := first.Add(time.Hour)
	before := first.Add(-time.Hour)
	for _, at := range []*time.Time{nil, &between, &before} {
		for _, split := range []string{"", core.SplitAll, core.SplitDev, core.SplitHoldout} {
			f := core.CaseFilter{Split: split}
			if at != nil {
				f.AsOf = *at
			}
			want, _, err := st.ListCases(ctx, k, "demo", "gold", f)
			if err != nil {
				t.Fatal(err)
			}
			got, err := st.CountDatasetCases(ctx, "demo", "gold", split, at)
			if err != nil || got != len(want) {
				t.Errorf("CountDatasetCases(split %q, at %v) = %d %v, want %d as ListCases answers", split, at, got, err, len(want))
			}
		}
	}
	if n, _ := st.CountDatasetCases(ctx, "demo", "gold", "", nil); n != 10 {
		t.Errorf("every live case: %d, want 10", n)
	}
	if n, _ := st.CountDatasetCases(ctx, "demo", "gold", "", &between); n != 6 {
		t.Errorf("the cases live between the writes: %d, want 6", n)
	}
	if _, err := st.CountDatasetCases(ctx, "demo", "gold", "train", nil); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("split train: %v, want invalid", err)
	}
	if _, err := st.CountDatasetCases(ctx, "demo", "missing", "", nil); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a missing dataset: %v, want not found", err)
	}
	if _, err := st.DeleteDataset(ctx, "demo", "gold", dsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CountDatasetCases(ctx, "demo", "gold", "", nil); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a deleted dataset: %v, want not found", err)
	}
}
