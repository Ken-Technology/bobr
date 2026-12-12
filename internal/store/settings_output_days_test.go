// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// Migration 0504 sets a tests.output_days an older release stored out of 0 to 36500 within it, so the project
// settings decode again, with their defaults and members: before it they load as skipped, whole. Below 0 loses the
// key, which means the default 90 as it did, and above 36500 becomes 36500. Each object it changes gets a new version
// and a change row by the migration, a value in range is left alone, and a second run changes nothing. After it the
// database refuses such a value in a live settings object, as a process of an older release would write it during a
// rolling upgrade, so the settings cannot be skipped again; this release's own write refuses it as invalid first.
func TestMigrationOutputDaysInRange(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	pool := st.Pool()
	// The database as an older release left it: no check yet, and settings stored with any output_days.
	if _, err := pool.Exec(ctx, `ALTER TABLE registry_objects DROP CONSTRAINT registry_objects_settings_output_days`); err != nil {
		t.Fatal(err)
	}
	stored := map[string]string{"below": "-1", "above": "100000", "inside": "30"}
	for project, days := range stored {
		newProject(t, st, project)
		spec := `{"defaults":{"model":"small-1"},"members":{"ana@example.com":"admin"},"tests":{"output_days":` + days + `,"run_cap_usd":2}}`
		if _, err := pool.Exec(ctx, `INSERT INTO registry_objects (project, kind, name, version, spec, updated_by)
			VALUES ($1, 'settings', 'project', 1, $2, 'admin')`, project, spec); err != nil {
			t.Fatal(err)
		}
	}
	load := func(project string) *core.Snapshot {
		t.Helper()
		snap, err := st.LoadSnapshot(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	for _, project := range []string{"below", "above"} {
		if snap := load(project); len(snap.Skipped) != 1 || snap.Settings.Defaults.Model != "" {
			t.Fatalf("project %s before the migration: skipped %v, default model %q; want its settings skipped",
				project, snap.Skipped, snap.Settings.Defaults.Model)
		}
	}

	sql, err := store.Migrations.ReadFile("migrations/0504_settings_output_days_in_range.sql")
	if err != nil {
		t.Fatal(err)
	}
	changes := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM registry_changes WHERE actor = 'migration'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i, want := range []int{2, 2} {
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("migration run %d: %v", i+1, err)
		}
		if n := changes(); n != want {
			t.Fatalf("after migration run %d: %d change rows by the migration, want %d", i+1, n, want)
		}
	}

	for project, want := range map[string]struct {
		days    int
		version int64
		key     bool
	}{"below": {0, 2, false}, "above": {36500, 2, true}, "inside": {30, 1, true}} {
		snap := load(project)
		s := snap.Settings
		if len(snap.Skipped) != 0 || s.Defaults.Model != "small-1" || s.Members["ana@example.com"] != core.RoleAdmin ||
			s.Tests == nil || s.Tests.OutputDays != want.days || s.Tests.RunCapUSD != 2 {
			t.Errorf("project %s after the migration: skipped %v, settings %+v, tests %+v; want its defaults, members, "+
				"run cap and output_days %d", project, snap.Skipped, s, s.Tests, want.days)
		}
		obj, err := st.GetObject(ctx, project, core.KindSettings, "project")
		if err != nil {
			t.Fatal(err)
		}
		var raw struct {
			Tests map[string]json.RawMessage `json:"tests"`
		}
		if err := json.Unmarshal(obj.Spec, &raw); err != nil {
			t.Fatal(err)
		}
		if _, key := raw.Tests["output_days"]; key != want.key || obj.Version != want.version {
			t.Errorf("project %s: spec %s at version %d; want output_days stored %v, version %d", project, obj.Spec,
				obj.Version, want.key, want.version)
		}
		if want.version == 1 {
			continue
		}
		list, err := st.ListChanges(ctx, project, core.KindSettings, "project", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Version != 2 || list[0].Actor != "migration" || list[0].ActorKind != "system" ||
			!sameSpec(list[0].After, obj.Spec) || !sameSpec(list[0].Before, json.RawMessage(
			`{"defaults":{"model":"small-1"},"members":{"ana@example.com":"admin"},"tests":{"output_days":`+stored[project]+`,"run_cap_usd":2}}`)) {
			t.Errorf("project %s: changes %+v; want one by the migration, from the stored spec to the live one", project, list)
		}
	}

	// A write as a process of an older release makes it: the database refuses it and the settings stay as they are.
	for _, days := range []string{"-1", "36501"} {
		_, err := pool.Exec(ctx, `UPDATE registry_objects SET version = version + 1,
			spec = jsonb_set(spec, '{tests,output_days}', $2::jsonb) WHERE project = $1 AND kind = 'settings'`, "inside", days)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Errorf("an older process's write of output_days %s: %v; want a check violation", days, err)
		}
		if _, _, err := st.Put(ctx, core.PutObject{Project: "inside", Kind: core.KindSettings, Name: "project",
			Spec: json.RawMessage(`{"tests":{"output_days":` + days + `}}`), Reason: "r", Actor: "admin", ActorKind: "key"}); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("this release's write of output_days %s: %v; want invalid", days, err)
		}
	}
	if snap := load("inside"); len(snap.Skipped) != 0 || snap.Settings.Tests.OutputDays != 30 {
		t.Errorf("project inside after the refused writes: skipped %v, tests %+v", snap.Skipped, snap.Settings.Tests)
	}
	// A deleted settings object keeps the spec it had, whatever it holds.
	if _, err := pool.Exec(ctx, `UPDATE registry_objects SET deleted = true,
		spec = jsonb_set(spec, '{tests,output_days}', '-1') WHERE project = 'inside' AND kind = 'settings'`); err != nil {
		t.Errorf("deleting a settings object: %v", err)
	}
}

// sameSpec reports whether a and b hold the same JSON.
func sameSpec(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ax, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return string(ax) == string(by)
}
