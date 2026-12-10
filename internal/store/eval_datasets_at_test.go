// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestPutCasesAt: a write dated at dates its cases, the rows it closes, its change row and the empty dataset at
// that time, and a write dated before a newer row is a conflict.
func TestPutCasesAt(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	at := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	counts, ch, err := st.PutCasesAt(ctx, k, "demo", "gold", []core.Case{dsCase("a1", "first")}, at, dsAudit, false)
	if err != nil || counts.Added != 1 || ch == nil || !ch.CreatedAt.Equal(at) {
		t.Fatalf("dated write %+v %+v %v", counts, ch, err)
	}
	d, err := st.GetDataset(ctx, "demo", "gold")
	if err != nil || !d.CreatedAt.Equal(at) {
		t.Fatalf("dataset %+v %v, want created at %s", d, err, at)
	}
	liveFrom := func(id string) time.Time {
		t.Helper()
		var from time.Time
		if err := st.Pool().QueryRow(ctx, `SELECT valid_from FROM eval_cases
			WHERE project = 'demo' AND dataset = 'gold' AND id = $1 AND valid_to IS NULL`, id).Scan(&from); err != nil {
			t.Fatal(err)
		}
		return from
	}
	if !liveFrom("a1").Equal(at) {
		t.Fatalf("a1 valid from %s, want %s", liveFrom("a1"), at)
	}

	// Another batch dated the same time is taken.
	if counts, _, err = st.PutCasesAt(ctx, k, "demo", "gold", []core.Case{dsCase("a2", "second")}, at, dsAudit, false); err != nil || counts.Added != 1 {
		t.Fatalf("second batch at the same time %+v %v", counts, err)
	}
	// Replacing a case whose live version starts exactly at at is a conflict: two versions cannot start at once.
	if _, _, err = st.PutCasesAt(ctx, k, "demo", "gold", []core.Case{dsCase("a2", "again")}, at, dsAudit, false); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("replace dated at its live version's start: %v, want a conflict", err)
	}

	later := at.Add(24 * time.Hour)
	if counts, _, err = st.PutCasesAt(ctx, k, "demo", "gold", []core.Case{dsCase("a1", "edited")}, later, dsAudit, false); err != nil || counts.Changed != 1 {
		t.Fatalf("later dated edit %+v %v", counts, err)
	}
	var closedTo time.Time
	if err := st.Pool().QueryRow(ctx, `SELECT valid_to FROM eval_cases
		WHERE project = 'demo' AND dataset = 'gold' AND id = 'a1' AND valid_to IS NOT NULL`).Scan(&closedTo); err != nil {
		t.Fatal(err)
	}
	if !closedTo.Equal(later) || !liveFrom("a1").Equal(later) {
		t.Fatalf("a1 closed at %s and live from %s, want both %s", closedTo, liveFrom("a1"), later)
	}
	if d, _ = st.GetDataset(ctx, "demo", "gold"); !d.CreatedAt.Equal(at) {
		t.Fatalf("dataset created at %s after a later write, want %s", d.CreatedAt, at)
	}

	if _, _, err = st.PutCasesAt(ctx, k, "demo", "gold", []core.Case{dsCase("b1", "late")}, at.Add(time.Hour), dsAudit, false); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("write dated before a newer row: %v, want a conflict", err)
	}
	if _, _, err = st.PutCasesAt(ctx, k, "demo", "gold", []core.Case{dsCase("b1", "late")}, time.Time{}, dsAudit, false); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("zero at: %v, want invalid", err)
	}
	if _, _, err = st.PutCases(ctx, k, "demo", "gold", []core.Case{dsCase("c1", "now")}, dsAudit, false); err != nil || time.Since(liveFrom("c1")) > time.Minute {
		t.Fatalf("undated write: %v, c1 from %s", err, liveFrom("c1"))
	}
}
