// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// early0503 is the first form of migration 0503, which a build from the source ran for a few hours: it cleared the
// expiry of every imported result, in projects that set tests.output_days too.
const early0503 = `UPDATE eval_results SET output_expires_at = NULL
WHERE output_expires_at IS NOT NULL AND run_id IN (SELECT id FROM eval_runs WHERE kind = 'import')`

// importedUpgrade is a database as a release before 0503 left it, with the projects of settings (each stored as that
// release stored it, a tests.output_days out of range included) and one imported result with an output in each, plus
// project demo with no settings, an imported result there and one of a generated run, and one whose output the sweep
// already deleted. Each expiry is what that release set: the import plus tests.output_days, else 90. It answers the
// store, the results by name, and the expiry of each, read back from the database.
func importedUpgrade(t *testing.T, settings map[string]string) (*store.PG, map[string]core.EvalResult) {
	t.Helper()
	ctx := context.Background()
	st, keys := dsSetup(t)
	pool := st.Pool()
	if _, err := pool.Exec(ctx, `ALTER TABLE registry_objects DROP CONSTRAINT registry_objects_settings_output_days`); err != nil {
		t.Fatal(err)
	}
	importRun := func(project string) *core.EvalRun {
		return &core.EvalRun{ID: core.NewID(), Project: project, Kind: core.RunKindImport, Split: core.SplitAll, Repeats: 1,
			Executor: core.ExecutorClient, Status: core.RunDone, CreatedBy: "admin", CreatedByKind: "key"}
	}
	results := map[string]core.EvalResult{}
	days := map[string]int{"demo": 90}
	for project, spec := range settings {
		newProject(t, st, project)
		if _, err := pool.Exec(ctx, `INSERT INTO registry_objects (project, kind, name, version, spec, updated_by)
			VALUES ($1, 'settings', 'project', 1, $2, 'admin')`, project, spec); err != nil {
			t.Fatal(err)
		}
		var d int
		if err := pool.QueryRow(ctx, `SELECT COALESCE((spec #>> '{tests,output_days}')::int, 0) FROM registry_objects
			WHERE project = $1 AND kind = 'settings'`, project).Scan(&d); err != nil {
			t.Fatal(err)
		}
		days[project] = (&core.TestSettings{OutputDays: d}).OutputDaysOrDefault()
	}
	for project := range days {
		run := importRun(project)
		res := resultFixture(run, "imported", "fine")
		if _, err := st.CreateImportedRun(ctx, keys, run, []core.EvalResult{res}); err != nil {
			t.Fatal(err)
		}
		results[project] = res
		if project == "demo" {
			gone := resultFixture(run, "gone", "fine")
			gone.CaseID, gone.ID, gone.Output = "c02", core.ResultID(run.ID, "c02", "variant:default", 0), nil
			put(t, st, keys, gone)
			results["gone"] = gone
		}
	}
	generated := resultFixture(reuseRun(t, st, "demo"), "generated", "fine")
	put(t, st, keys, generated)
	results["generated"] = generated
	for name, res := range results {
		d := days[res.Project]
		if _, err := pool.Exec(ctx, `UPDATE eval_results SET output_expires_at = created_at + make_interval(days => $2) WHERE id = $1`,
			res.ID, d); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return st, results
}

// expiries reads the expiry of each result by name, the zero time for none.
func expiries(t *testing.T, st *store.PG, results map[string]core.EvalResult) map[string]time.Time {
	t.Helper()
	out := map[string]time.Time{}
	for name, res := range results {
		var at *time.Time
		if err := st.Pool().QueryRow(context.Background(), `SELECT output_expires_at FROM eval_results WHERE id = $1`, res.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		if at != nil {
			out[name] = at.UTC()
		}
	}
	return out
}

// migrate runs migration files, or SQL text, in order, and answers the rows the last one changed.
func migrate(t *testing.T, st *store.PG, steps ...string) int64 {
	t.Helper()
	var n int64
	for _, step := range steps {
		sql := step
		if b, err := store.Migrations.ReadFile("migrations/" + step); err == nil {
			sql = string(b)
		}
		tag, err := st.Pool().Exec(context.Background(), sql)
		if err != nil {
			t.Fatalf("%.40s: %v", step, err)
		}
		n = tag.RowsAffected()
	}
	return n
}

const (
	m0503 = "0503_eval_imported_outputs_kept.sql"
	m0504 = "0504_settings_output_days_in_range.sql"
	m0505 = "0505_eval_imported_outputs_expiry_restored.sql"
)

// On a database that a release before 0503 left, the upgrade's 0503 and 0504 leave no imported output without an
// expiry in a project that set tests.output_days, so migration 0505 changes no row, whatever tests.output_days held.
func TestMigrationRestoreExpiryNoOpAfterRelease(t *testing.T) {
	st, results := importedUpgrade(t, map[string]string{
		"short": `{"tests":{"output_days":7}}`, "none": `{"tests":{"run_cap_usd":2}}`,
		"below": `{"tests":{"output_days":-1}}`, "above": `{"tests":{"output_days":100000}}`,
	})
	migrate(t, st, m0503, m0504)
	before := expiries(t, st, results)
	if n := migrate(t, st, m0505); n != 0 {
		t.Fatalf("migration 0505 changed %d rows, want none", n)
	}
	if after := expiries(t, st, results); !maps.Equal(before, after) {
		t.Fatalf("expiries before 0505 %v, after %v", before, after)
	}
	// What 0503 as released left: the import into short and into above keep theirs, the others none.
	for _, name := range []string{"short", "above", "gone", "generated"} {
		if before[name].IsZero() {
			t.Errorf("%s has no expiry after 0503 as released", name)
		}
	}
	for _, name := range []string{"demo", "none", "below"} {
		if !before[name].IsZero() {
			t.Errorf("%s expires at %v after 0503 as released, want never", name, before[name])
		}
	}
}

// On a database that ran 0503's first form, migration 0505 gives an imported output with no expiry, in a project
// that set tests.output_days and not tests.imported_output_days, the import plus tests.output_days: what that project
// had before, and what 0503 as released would have left. 0504 ran first, so a value above 36500 counts 36500, and
// below 0 sets none. An import with no output, a generated result and the imports of the other projects are left as
// they are, and a second run changes nothing.
func TestMigrationRestoreExpiryAfterEarly0503(t *testing.T) {
	st, results := importedUpgrade(t, map[string]string{
		"short": `{"tests":{"output_days":7}}`, "none": `{"tests":{"run_cap_usd":2}}`,
		"below": `{"tests":{"output_days":-1}}`, "above": `{"tests":{"output_days":100000}}`,
		"own": `{"tests":{"output_days":7,"imported_output_days":0}}`,
	})
	stored := expiries(t, st, results)
	migrate(t, st, early0503, m0504)
	if n := migrate(t, st, m0505); n != 2 {
		t.Fatalf("migration 0505 changed %d rows, want the imports into short and above", n)
	}
	if n := migrate(t, st, m0505); n != 0 {
		t.Fatalf("a second run of 0505 changed %d rows", n)
	}
	got := expiries(t, st, results)
	created := func(name string) time.Time {
		t.Helper()
		var at time.Time
		if err := st.Pool().QueryRow(context.Background(), `SELECT created_at FROM eval_results WHERE id = $1`, results[name].ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at.UTC()
	}
	if !got["short"].Equal(stored["short"]) || !got["short"].Equal(created("short").AddDate(0, 0, 7)) {
		t.Errorf("short expires at %v, want %v as before", got["short"], stored["short"])
	}
	if want := created("above").AddDate(0, 0, 36500); !got["above"].Equal(want) {
		t.Errorf("above expires at %v, want %v", got["above"], want)
	}
	if !got["generated"].Equal(stored["generated"]) {
		t.Errorf("the generated result expires at %v, want %v as before", got["generated"], stored["generated"])
	}
	for _, name := range []string{"demo", "none", "below", "own", "gone"} {
		if !got[name].IsZero() {
			t.Errorf("%s expires at %v, want never, as 0503's first form left it", name, got[name])
		}
	}
}
