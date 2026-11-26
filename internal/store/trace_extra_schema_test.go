// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// textMarks answers the marked captures as "project capture_id", in order.
func textMarks(t *testing.T, st *store.PG) []string {
	t.Helper()
	rows, _ := st.Pool().Query(context.Background(), `SELECT project || ' ' || capture_id FROM trace_text_dirty ORDER BY 1`)
	marks, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return marks
}

// wantSQLState fails the test unless err is a Postgres error with code.
func wantSQLState(t *testing.T, what string, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Errorf("%s: %v, want SQLSTATE %s", what, err, code)
	}
}

// Inserting a capture of a project with search on marks it for the index, once; a project that is not listed
// gets no mark.
func TestTraceTextTrigger(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "a")
	newProject(t, st, "b")
	if _, err := st.Pool().Exec(ctx, `INSERT INTO trace_search_projects (project) VALUES ('a')`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	put := func(project, id string) {
		t.Helper()
		c := core.Capture{CallID: id, Project: project, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := st.PutCapture(ctx, c, []byte("req"), []byte("resp")); err != nil {
			t.Fatal(err)
		}
	}
	idA, idB := core.NewID(), core.NewID()
	put("a", idA)
	put("b", idB)
	if got, want := textMarks(t, st), []string{"a " + idA}; !slices.Equal(got, want) {
		t.Fatalf("marks after one capture each: %q, want %q", got, want)
	}

	put("a", idA) // ON CONFLICT DO NOTHING: no row is inserted
	if got := textMarks(t, st); len(got) != 1 {
		t.Fatalf("marks after the same capture again: %q, want one", got)
	}
	if _, err := st.Pool().Exec(ctx, `DELETE FROM trace_text_dirty`); err != nil {
		t.Fatal(err)
	}
	put("a", idA) // still no row inserted, so the trigger marks nothing
	if got := textMarks(t, st); len(got) != 0 {
		t.Fatalf("a capture write that inserted no row marked %q", got)
	}

	id1, id2 := core.NewID(), core.NewID()
	if _, err := st.Pool().Exec(ctx, `INSERT INTO captures (call_id, project, expires_at, request, response)
		VALUES ($1, 'a', now() + interval '1 hour', '\x01', '\x02'), ($2, 'a', now() + interval '1 hour', '\x01', '\x02')`,
		id1, id2); err != nil {
		t.Fatal(err)
	}
	want := []string{"a " + id1, "a " + id2}
	slices.Sort(want)
	if got := textMarks(t, st); !slices.Equal(got, want) {
		t.Fatalf("marks after two captures in one statement: %q, want %q", got, want)
	}
}

// An index row goes with its capture, needs a stored capture, and search needs a stored project.
func TestTraceTextCascade(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	pool := st.Pool()
	const insertText = `INSERT INTO trace_text_index (capture_id, project, trace_id, expires_at, input, output)
		VALUES ($1, 'demo', '0af7651916cd43dd8448eb211c80319c', now() + interval '1 hour',
		to_tsvector('simple', 'refund'), to_tsvector('simple', ''))`
	now := time.Now().UTC()
	id := core.NewID()
	if err := st.PutCapture(ctx, core.Capture{CallID: id, Project: "demo", CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
		[]byte("req"), []byte("resp")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, insertText, id); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM trace_text_index WHERE input @@ to_tsquery('simple', 'refund')`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("index rows matching refund: %d (%v), want 1", n, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM captures WHERE call_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM trace_text_index`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("index rows after the capture's delete: %d (%v), want 0", n, err)
	}

	_, err := pool.Exec(ctx, insertText, core.NewID())
	wantSQLState(t, "an index row of no capture", err, "23503")
	_, err = pool.Exec(ctx, `INSERT INTO trace_search_projects (project) VALUES ('nobody')`)
	wantSQLState(t, "search for no project", err, "23503")
}

// A dataset's subject defaults to call; eval_runs takes the two trace run kinds beside every kind it took.
func TestEvalTraceColumns(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	pool := st.Pool()

	if _, err := pool.Exec(ctx, `INSERT INTO eval_datasets (project, name, kind) VALUES ('demo', 'gold', 'cases')`); err != nil {
		t.Fatal(err)
	}
	var subject string
	if err := pool.QueryRow(ctx, `SELECT subject FROM eval_datasets WHERE project = 'demo' AND name = 'gold'`).Scan(&subject); err != nil || subject != "call" {
		t.Fatalf("a new dataset's subject: %q (%v), want call", subject, err)
	}
	for _, s := range []string{"trace", "session"} {
		if _, err := pool.Exec(ctx, `INSERT INTO eval_datasets (project, name, kind, subject) VALUES ('demo', $1, 'cases', $1)`, s); err != nil {
			t.Errorf("subject %s: %v", s, err)
		}
	}
	_, err := pool.Exec(ctx, `INSERT INTO eval_datasets (project, name, kind, subject) VALUES ('demo', 'odd', 'cases', 'robot')`)
	wantSQLState(t, "subject robot", err, "23514")

	run := func(kind string) error {
		_, err := pool.Exec(ctx, `INSERT INTO eval_runs (id, project, kind, specs, candidates, executor, status, cap_usd, created_by, created_by_kind)
			VALUES ($1, 'demo', $2, '{}', '[]', 'server', 'running', 5, 'ci', 'key')`, core.NewID(), kind)
		return err
	}
	for _, kind := range []string{core.RunKindTraceBackfill, core.RunKindTraceOnline, core.RunKindRun, core.RunKindCalibration,
		core.RunKindBackfill, core.RunKindOnline, core.RunKindRescore, core.RunKindImport} {
		if err := run(kind); err != nil {
			t.Errorf("run kind %s: %v", kind, err)
		}
	}
	wantSQLState(t, "run kind robot", run("robot"), "23514")

	result := core.NewID()
	var runID string
	if err := pool.QueryRow(ctx, `SELECT id FROM eval_runs WHERE kind = 'trace_online'`).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO eval_results (id, run_id, project, case_id, candidate, split, status, state, trace_id)
		VALUES ($1, $2, 'demo', 'case-1', 'stable', 'all', 'ok', 'scored', '0af7651916cd43dd8448eb211c80319c')`, result, runID); err != nil {
		t.Errorf("a result on a trace: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO eval_label_items (id, project, rubric, subject_key, reason, status, session_id)
		VALUES ($1, 'demo', 'helpful', 'session:s1', 'sample', 'pending', 's1')`, core.NewID()); err != nil {
		t.Errorf("a label item on a session: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO eval_cases (project, dataset, id, valid_from, split, content_mac, input, trace)
		VALUES ('demo', 'trace', 'case-1', now(), 'holdout', 'mac', '\x01', '\x02')`); err != nil {
		t.Errorf("a case with a sealed transcript: %v", err)
	}
}
