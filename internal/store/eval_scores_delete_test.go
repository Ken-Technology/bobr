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

// TestDeleteScore: an app's own score goes by its id or by its external id, and leaves the lists and the A/B
// score sums at once. A second delete, another project's delete and an unknown id are ErrNotFound; a score
// that is not an app's own (here an imported one) is ErrConflict and stays.
func TestDeleteScore(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	call := ssCall(t, st, "u1", "default", time.Minute)
	scores := []core.Score{callScore(call, "thumbs", 1, "", ""), callScore(call, "thumbs", 0, "", "fb-1")}
	if _, err := st.UpsertCallScores(ctx, keys, scores); err != nil {
		t.Fatal(err)
	}
	wantScores(t, "before", ssSums(t, st, core.UnitUnit, "thumbs"), []core.UnitScore{
		{Unit: "u1", Variant: "default", Source: "feedback", Sum: 0.5, Count: 1}})

	for _, c := range []struct{ project, id, external string }{
		{"other", scores[0].ID, ""}, {"other", "", "fb-1"}, {"demo", core.NewID(), ""}, {"demo", "", "fb-2"},
	} {
		if err := st.DeleteScore(ctx, c.project, c.id, c.external); !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("delete %+v: %v, want ErrNotFound", c, err)
		}
	}
	if err := st.DeleteScore(ctx, "demo", scores[0].ID, ""); err != nil {
		t.Fatalf("delete by id: %v", err)
	}
	if err := st.DeleteScore(ctx, "demo", scores[0].ID, ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a second delete: %v, want ErrNotFound", err)
	}
	wantScores(t, "after the delete by id", ssSums(t, st, core.UnitUnit, "thumbs"), []core.UnitScore{
		{Unit: "u1", Variant: "default", Source: "feedback", Sum: 0, Count: 1}})
	if err := st.DeleteScore(ctx, "demo", "", "fb-1"); err != nil {
		t.Fatalf("delete by external id: %v", err)
	}
	if got := ssSums(t, st, core.UnitUnit, "thumbs"); len(got) != 0 {
		t.Fatalf("score sums after both deletes: %+v", got)
	}
	if got, err := st.ListCallScores(ctx, keys, "demo", call); err != nil || len(got) != 0 {
		t.Fatalf("listed after both deletes: %+v, %v", got, err)
	}

	imported := core.Score{ID: core.NewID(), Project: "demo", ResultID: core.NewID(), RunID: core.NewID(), Name: "accuracy",
		Source: core.ScoreSourceImported, State: core.StateScored, Value: fptr(0.8), ExternalID: "langfuse:x"}
	if err := st.PutScores(ctx, keys, []core.Score{imported}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{imported.ID, ""}, {"", "langfuse:x"}} {
		if err := st.DeleteScore(ctx, "demo", c[0], c[1]); !errors.Is(err, core.ErrConflict) {
			t.Fatalf("delete the imported score by %q: %v, want ErrConflict", c, err)
		}
	}
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM eval_scores WHERE id = $1`, imported.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the imported score after the refused deletes: %d rows, %v", n, err)
	}
}
