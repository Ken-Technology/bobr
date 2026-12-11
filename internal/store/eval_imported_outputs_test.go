// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Migration 0503 keeps the outputs of results imported before it: it clears their expiry, which the import set to
// the import plus tests.output_days, on the results of runs of kind import only, and a second run changes nothing.
// The expiry sweep then leaves an imported output with no expiry alone, and still deletes a generated output past
// its expiry and an imported one whose expiry tests.imported_output_days set.
func TestMigrationKeepsImportedOutputs(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	past := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	expired := func(res core.EvalResult) core.EvalResult {
		res.OutputExpiresAt = &past
		return res
	}
	importRun := func() *core.EvalRun {
		return &core.EvalRun{ID: core.NewID(), Project: "demo", Kind: core.RunKindImport, Split: core.SplitAll, Repeats: 1,
			Executor: core.ExecutorClient, Status: core.RunDone, CreatedBy: "admin", CreatedByKind: "key"}
	}

	// As the version before wrote them: a generated result and two imported ones, each past its expiry.
	generated := reuseRun(t, st, "demo")
	gen := expired(resultFixture(generated, "generated", "fine"))
	put(t, st, keys, gen)
	imported := importRun()
	first, second := expired(resultFixture(imported, "one", "fine")), expired(resultFixture(imported, "two", "fine"))
	second.CaseID, second.ID = "c02", core.ResultID(imported.ID, "c02", "variant:default", 0)
	if _, err := st.CreateImportedRun(ctx, keys, imported, []core.EvalResult{first, second}); err != nil {
		t.Fatal(err)
	}

	sql, err := store.Migrations.ReadFile("migrations/0503_eval_imported_outputs_kept.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int64{2, 0} {
		tag, err := st.Pool().Exec(ctx, string(sql))
		if err != nil || tag.RowsAffected() != want {
			t.Fatalf("migration run %d: %d rows, %v; want %d", i+1, tag.RowsAffected(), err, want)
		}
	}
	expiry := func(id string) *time.Time {
		t.Helper()
		got, err := st.GetResult(ctx, keys, "demo", id)
		if err != nil {
			t.Fatal(err)
		}
		return got.OutputExpiresAt
	}
	for _, id := range []string{first.ID, second.ID} {
		if at := expiry(id); at != nil {
			t.Errorf("imported result %s expires at %v after the migration, want never", id, at)
		}
	}
	if at := expiry(gen.ID); at == nil || !at.Equal(past) {
		t.Errorf("the generated result expires at %v after the migration, want %s as before", at, past)
	}

	// An import with tests.imported_output_days set, written after the migration, past its expiry.
	limited := importRun()
	dated := expired(resultFixture(limited, "dated", "fine"))
	if _, err := st.CreateImportedRun(ctx, keys, limited, []core.EvalResult{dated}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.ExpireOutputs(ctx, time.Now().AddDate(100, 0, 0)); err != nil || n != 2 {
		t.Fatalf("ExpireOutputs a century on: %d, %v; want the generated output and the dated import's", n, err)
	}
	for id, kept := range map[string]bool{first.ID: true, second.ID: true, gen.ID: false, dated.ID: false} {
		got, err := st.GetResult(ctx, keys, "demo", id)
		if err != nil {
			t.Fatal(err)
		}
		if has := got.Output != nil && got.Scores[0].Reason != ""; has != kept {
			t.Errorf("result %s keeps its output and reason: %v, want %v", id, has, kept)
		}
	}
}
