// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Migration 0503 keeps the outputs of results imported before it, in projects whose settings do not set
// tests.output_days: it clears their expiry, which the import set to the import plus tests.output_days, on the results
// of runs of kind import that still hold an output, and a second run changes nothing. A project that set
// tests.output_days keeps the expiry it chose, since its new imports follow it too, and a result whose output is gone
// keeps its row as it was. The expiry sweep then leaves an imported output with no expiry alone, and still deletes a
// generated output past its expiry and an imported one whose expiry the project's settings set.
func TestMigrationKeepsImportedOutputs(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	past := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	expired := func(res core.EvalResult) core.EvalResult {
		res.OutputExpiresAt = &past
		return res
	}
	importRun := func(project string) *core.EvalRun {
		return &core.EvalRun{ID: core.NewID(), Project: project, Kind: core.RunKindImport, Split: core.SplitAll, Repeats: 1,
			Executor: core.ExecutorClient, Status: core.RunDone, CreatedBy: "admin", CreatedByKind: "key"}
	}
	// Project short set tests.output_days to 7; project demo has no settings, and project zero sets output_days 0,
	// which means the default.
	settings := func(project, spec string) {
		t.Helper()
		newProject(t, st, project)
		if _, _, err := st.Put(ctx, core.PutObject{Project: project, Kind: core.KindSettings, Name: "project",
			Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatal(err)
		}
	}
	settings("short", `{"tests":{"output_days":7}}`)
	settings("zero", `{"tests":{"output_days":0,"run_cap_usd":2}}`)

	// As the version before wrote them: a generated result and two imported ones, each past its expiry.
	generated := reuseRun(t, st, "demo")
	gen := expired(resultFixture(generated, "generated", "fine"))
	put(t, st, keys, gen)
	imported := importRun("demo")
	first, second := expired(resultFixture(imported, "one", "fine")), expired(resultFixture(imported, "two", "fine"))
	second.CaseID, second.ID = "c02", core.ResultID(imported.ID, "c02", "variant:default", 0)
	if _, err := st.CreateImportedRun(ctx, keys, imported, []core.EvalResult{first, second}); err != nil {
		t.Fatal(err)
	}
	// An imported result whose output the sweep already deleted, the import into project short, and the import into
	// project zero.
	gone := expired(resultFixture(imported, "gone", "fine"))
	gone.CaseID, gone.ID, gone.Output = "c03", core.ResultID(imported.ID, "c03", "variant:default", 0), nil
	put(t, st, keys, gone)
	shortRun := importRun("short")
	short := expired(resultFixture(shortRun, "short", "fine"))
	if _, err := st.CreateImportedRun(ctx, keys, shortRun, []core.EvalResult{short}); err != nil {
		t.Fatal(err)
	}
	zeroRun := importRun("zero")
	zero := expired(resultFixture(zeroRun, "zero", "fine"))
	if _, err := st.CreateImportedRun(ctx, keys, zeroRun, []core.EvalResult{zero}); err != nil {
		t.Fatal(err)
	}

	sql, err := store.Migrations.ReadFile("migrations/0503_eval_imported_outputs_kept.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int64{3, 0} {
		tag, err := st.Pool().Exec(ctx, string(sql))
		if err != nil || tag.RowsAffected() != want {
			t.Fatalf("migration run %d: %d rows, %v; want %d", i+1, tag.RowsAffected(), err, want)
		}
	}
	expiry := func(project, id string) *time.Time {
		t.Helper()
		got, err := st.GetResult(ctx, keys, project, id)
		if err != nil {
			t.Fatal(err)
		}
		return got.OutputExpiresAt
	}
	for project, id := range map[string]string{"demo": first.ID, "zero": zero.ID} {
		if at := expiry(project, id); at != nil {
			t.Errorf("imported result %s of project %s expires at %v after the migration, want never", id, project, at)
		}
	}
	if at := expiry("demo", second.ID); at != nil {
		t.Errorf("imported result %s expires at %v after the migration, want never", second.ID, at)
	}
	for _, r := range []struct{ project, id, what string }{
		{"demo", gen.ID, "the generated result"},
		{"demo", gone.ID, "the imported result with no output"},
		{"short", short.ID, "the import into the project that set tests.output_days"},
	} {
		if at := expiry(r.project, r.id); at == nil || !at.Equal(past) {
			t.Errorf("%s expires at %v after the migration, want %s as before", r.what, at, past)
		}
	}

	// An import with tests.imported_output_days set, written after the migration, past its expiry.
	limited := importRun("demo")
	dated := expired(resultFixture(limited, "dated", "fine"))
	if _, err := st.CreateImportedRun(ctx, keys, limited, []core.EvalResult{dated}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.ExpireOutputs(ctx, time.Now().AddDate(100, 0, 0)); err != nil || n != 3 {
		t.Fatalf("ExpireOutputs a century on: %d, %v; want the generated output, the dated import's and project short's", n, err)
	}
	for _, r := range []struct {
		project, id string
		kept        bool
	}{
		{"demo", first.ID, true}, {"demo", second.ID, true}, {"zero", zero.ID, true},
		{"demo", gen.ID, false}, {"demo", dated.ID, false}, {"short", short.ID, false},
	} {
		got, err := st.GetResult(ctx, keys, r.project, r.id)
		if err != nil {
			t.Fatal(err)
		}
		if has := got.Output != nil && got.Scores[0].Reason != ""; has != r.kept {
			t.Errorf("result %s of project %s keeps its output and reason: %v, want %v", r.id, r.project, has, r.kept)
		}
	}
}
