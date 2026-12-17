// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// tdScaleCalls is the ledger rows of each tenant world in the scale test.
const tdScaleCalls = 40000

// tdScaleSeed writes a tenant world of tdScaleCalls ledger rows for the scale test, in bulk: 10 rows a session, 4 a
// trace, 3 spans a trace, a capture of every row and span, a score on every row, trace and session, a comment on
// every session, online results on a fifth of the rows and label items on a tenth.
func tdScaleSeed(t *testing.T, st *store.PG, tenant, pfx string) {
	t.Helper()
	tdExec(t, st, `INSERT INTO calls (id, call_id, attempt, project, started_at, operation, grp, variant, type, model, vendor,
		vendor_model, status, cost_source, trusted, source, tenant, session_id, trace_id, cost_usd)
		SELECT md5($2 || 'c' || g)::uuid, md5($2 || 'c' || g)::uuid, 1, 'demo', now() - ((g % 1440) * interval '1 hour'),
			'support.reply', 'support', 'default', 'chat', 'small', 'fake', 'small-1', 'ok', 'price', true, 'gateway',
			$1, $2 || '-s' || (g / 10), md5($2 || '-t' || (g / 4)), 0.001
		FROM generate_series(0, $3 - 1) g`, tenant, pfx, tdScaleCalls)
	tdExec(t, st, `INSERT INTO traces (project, trace_id, started_at, ended_at, tenant, session_id)
		SELECT 'demo', md5($2 || '-t' || k), now(), now(), $1, $2 || '-s' || (k * 4 / 10) FROM generate_series(0, $3 / 4 - 1) k`,
		tenant, pfx, tdScaleCalls)
	tdExec(t, st, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status, tenant, session_id, has_text)
		SELECT 'demo', md5($2 || '-t' || k), left(md5($2 || 'sp' || k || '/' || j), 16), md5($2 || 'spid' || k || '/' || j)::uuid,
			'step', 'span', 'internal', now(), now(), 'ok', $1, $2 || '-s' || (k * 4 / 10), true
		FROM generate_series(0, $3 / 4 - 1) k, generate_series(0, 2) j`, tenant, pfx, tdScaleCalls)
	tdExec(t, st, `DELETE FROM traces_dirty`)
	tdExec(t, st, `INSERT INTO captures (call_id, project, created_at, expires_at, request, response)
		SELECT id, 'demo', now(), now() + interval '1 day', '\x00'::bytea, '\x00'::bytea FROM calls WHERE project = 'demo' AND tenant = $1
		UNION ALL SELECT id, 'demo', now(), now() + interval '1 day', '\x00'::bytea, '\x00'::bytea FROM spans WHERE project = 'demo' AND tenant = $1`, tenant)
	tdExec(t, st, `INSERT INTO eval_scores (id, project, call_id, name, source, state, value)
		SELECT gen_random_uuid(), 'demo', id, 'r', 'feedback', 'scored', 1 FROM calls WHERE project = 'demo' AND tenant = $1`, tenant)
	tdExec(t, st, `INSERT INTO eval_scores (id, project, trace_id, name, source, state, value)
		SELECT gen_random_uuid(), 'demo', trace_id, 'r', 'feedback', 'scored', 1 FROM traces WHERE project = 'demo' AND tenant = $1`, tenant)
	tdExec(t, st, `INSERT INTO eval_scores (id, project, session_id, name, source, state, value)
		SELECT gen_random_uuid(), 'demo', s, 'r', 'feedback', 'scored', 1 FROM (SELECT DISTINCT session_id s FROM calls WHERE project = 'demo' AND tenant = $1) x`, tenant)
	tdExec(t, st, `INSERT INTO trace_comments (id, project, session_id, author, body)
		SELECT gen_random_uuid(), 'demo', s, 'ana', 'x' FROM (SELECT DISTINCT session_id s FROM calls WHERE project = 'demo' AND tenant = $1) x`, tenant)
	tdExec(t, st, `INSERT INTO eval_results (id, run_id, project, case_id, call_id, candidate, split, status, state)
		SELECT gen_random_uuid(), (SELECT id FROM eval_runs WHERE project = 'demo' AND external_id = 'online'), 'demo', 'c-' || id,
			id, 'online', 'dev', 'ok', 'scored' FROM calls WHERE project = 'demo' AND tenant = $1 AND get_byte(decode(md5(id::text), 'hex'), 0) < 52`, tenant)
	tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, call_id, reason, status)
		SELECT gen_random_uuid(), 'demo', 'tone', 'call:' || id, id, 'sampled', 'pending' FROM calls
		WHERE project = 'demo' AND tenant = $1 AND get_byte(decode(md5(id::text), 'hex'), 1) < 26`, tenant)
}

// tdExplain writes the plan of sql, run with args inside tx and rolled back, to out under label, and answers it.
func tdExplain(t *testing.T, ctx context.Context, tx pgx.Tx, out *strings.Builder, label, sql string, args ...any) string {
	t.Helper()
	if _, err := tx.Exec(ctx, "SAVEPOINT e"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	rows, err := tx.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF, SUMMARY ON) "+sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT e"); err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(lines, "\n")
	fmt.Fprintf(out, "\n===== %s (%s)\n%s\n", label, time.Since(start).Round(time.Millisecond), plan)
	return plan
}

// tdScans lists the scan nodes of plan, each with its table or index, and the plan's execution time.
func tdScans(plan string) string {
	var scans []string
	for _, m := range regexp.MustCompile(`(?m)((?:Seq|Index Only|Index|Bitmap Heap|Bitmap Index|Function) Scan(?: using \S+)? on \S+)`).
		FindAllString(plan, -1) {
		scans = append(scans, m)
	}
	took := regexp.MustCompile(`Execution Time: \S+ ms`).FindString(plan)
	return took + "; " + strings.Join(scans, ", ")
}

// tdSeqScan finds a sequential scan of a table a batch must reach only by an index or by id.
var tdSeqScan = regexp.MustCompile(`Seq Scan on (eval_results|eval_scores|calls|eval_label_items)( |$)`)

// A tenant delete stays indexed at scale: with three worlds of 40,000 ledger rows (acme, beta, and rows that name no
// tenant), a 300,000-result import that names no tenant and one of 5,000 that names acme, no statement of a batch, and
// no session scores delete, scans eval_results, eval_scores, calls or eval_label_items whole. The plan's reads, once a
// run, may. The dry run counts what the delete removes, and a capture of another tenant never answers busy while the
// delete runs. It takes a few minutes, so it runs only with BOBR_TEST_SCALE=1; BOBR_TEST_SCALE_OUT names a file for
// every plan and number.
func TestDeleteTenantDataScale(t *testing.T) {
	if os.Getenv("BOBR_TEST_SCALE") != "1" {
		t.Skip("set BOBR_TEST_SCALE=1 to run the tenant delete at scale")
	}
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	tdOnlineRun(t, st, "demo")
	start := time.Now()
	tdScaleSeed(t, st, "acme", "acme")
	tdScaleSeed(t, st, "beta", "beta")
	tdScaleSeed(t, st, "", "anon")
	// A span of beta in every 10th trace of acme.
	tdExec(t, st, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status, tenant)
		SELECT 'demo', md5('acme-t' || k), 'b' || left(md5('mix' || k), 15), gen_random_uuid(), 'x', 'span', 'internal', now(), now(), 'ok', 'beta'
		FROM generate_series(0, $1 / 4 - 1, 10) k`, tdScaleCalls)
	tdExec(t, st, `DELETE FROM traces_dirty`)
	// A big import that names no tenant: 300,000 results, a score on each and label items on a sixth.
	big, acmeRun := "00000000-0000-0000-0000-0000000000aa", "00000000-0000-0000-0000-0000000000bb"
	tdExec(t, st, `INSERT INTO eval_runs (id, project, kind, specs, candidates, executor, status, cap_usd, created_by, created_by_kind)
		VALUES ($1, 'demo', 'import', '{}', '[]', 'client', 'done', 0, 'admin', 'key')`, big)
	tdExec(t, st, `INSERT INTO eval_results (id, run_id, project, case_id, session_id, candidate, split, status, state, output)
		SELECT gen_random_uuid(), $1, 'demo', 'big-' || g, 'big-s' || (g / 3), 'imported', 'dev', 'ok', 'scored', '\x01'
		FROM generate_series(1, 300000) g`, big)
	tdExec(t, st, `INSERT INTO eval_scores (id, project, result_id, run_id, session_id, name, source, state, value)
		SELECT gen_random_uuid(), 'demo', id, run_id, session_id, 'r', 'imported', 'scored', 1 FROM eval_results WHERE run_id = $1`, big)
	tdExec(t, st, `INSERT INTO eval_label_items (id, project, rubric, subject_key, result_id, reason, status)
		SELECT gen_random_uuid(), 'demo', 'tone', 'res:' || id, id, 'sampled', 'pending' FROM eval_results
		WHERE run_id = $1 AND get_byte(decode(md5(id::text), 'hex'), 0) < 40`, big)
	// Acme's import: 5,000 results in acme's sessions.
	tdExec(t, st, `INSERT INTO eval_runs (id, project, kind, specs, candidates, executor, status, cap_usd, created_by, created_by_kind, tenant)
		VALUES ($1, 'demo', 'import', '{}', '[]', 'client', 'done', 0, 'admin', 'key', 'acme')`, acmeRun)
	tdExec(t, st, `INSERT INTO eval_results (id, run_id, project, case_id, session_id, candidate, split, status, state, output)
		SELECT gen_random_uuid(), $1, 'demo', 'imp-' || g, 'acme-s' || (g % 4000), 'imported', 'dev', 'ok', 'scored', '\x01'
		FROM generate_series(1, 5000) g`, acmeRun)
	tdExec(t, st, `INSERT INTO eval_scores (id, project, result_id, run_id, session_id, name, source, state, value)
		SELECT gen_random_uuid(), 'demo', id, run_id, session_id, 'r', 'imported', 'scored', 1 FROM eval_results WHERE run_id = $1`, acmeRun)
	tdExec(t, st, `ANALYZE`)
	// out gets every plan and number, summary the numbers alone.
	var out, summary strings.Builder
	note := func(format string, args ...any) {
		fmt.Fprintf(&out, format, args...)
		fmt.Fprintf(&summary, format, args...)
	}
	note("seeded in %s\n", time.Since(start).Round(time.Millisecond))
	for _, table := range []string{"calls", "spans", "traces", "captures", "eval_scores", "eval_results", "eval_label_items", "trace_comments"} {
		note("  %-18s %d\n", table, delCount(t, st, table))
	}

	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	ids := func(sql string, args ...any) []string {
		rows, _ := tx.Query(ctx, sql, args...)
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	sessions := ids(`SELECT DISTINCT session_id FROM calls WHERE project = 'demo' AND tenant = 'acme' ORDER BY 1 LIMIT 1000`)
	traces := ids(`SELECT trace_id FROM traces WHERE project = 'demo' AND tenant = 'acme' ORDER BY 1 LIMIT 500`)
	calls := ids(`SELECT id::text FROM calls WHERE project = 'demo' AND tenant = 'acme' ORDER BY started_at LIMIT 2000`)
	callResults := ids(`SELECT r.id::text FROM eval_results r JOIN calls c ON c.id = r.call_id WHERE c.tenant = 'acme' LIMIT 2000`)
	labels := ids(`SELECT l.id::text FROM eval_label_items l JOIN calls c ON c.id = l.call_id WHERE c.tenant = 'acme' LIMIT 2000`)
	runs, foreign := []string{acmeRun}, []string{}
	callIDs := append(append([]string{}, calls...), calls...) // a batch sends each row's attempt id and call id
	var hours int
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT date_trunc('hour', started_at)) FROM calls WHERE id = ANY($1::uuid[])`,
		calls).Scan(&hours); err != nil {
		t.Fatal(err)
	}
	note("\nthe oldest 2,000 of acme's rows, one ledger batch, fall in %d hours: the rollup-hour locks it takes\n", hours)

	ex := func(label, sql string, args ...any) string { return tdExplain(t, ctx, tx, &out, label, sql, args...) }
	q := store.TenantDeleteSQL
	// The plan's reads, once a run.
	ex("plan: runs", store.TenantDeleteRuns, "demo", "acme")
	ex("plan: candidate sessions", q["candidate sessions"], "demo", "acme")
	ex("plan: candidate traces", q["candidate traces"], "demo", "acme")
	ex("plan: call results", q["call results"], "demo", "acme")
	ex("plan: label items", q["label items"], "demo", "acme", traces, sessions, runs, callResults)
	// The statements of the batches, and the session scores delete: each must reach the four tables by index or id.
	batches := []struct {
		label, sql string
		args       []any
	}{
		{"runs: results", q["run results batch"], []any{"demo", acmeRun, 2000}},
		{"results: scores", `DELETE FROM eval_scores WHERE project = $1 AND result_id = ANY($2::uuid[])`, []any{"demo", callResults}},
		{"results: label items", `DELETE FROM eval_label_items WHERE project = $1 AND id = ANY($2::uuid[])`, []any{"demo", labels}},
		{"sessions: owned", q["owned sessions"], []any{"demo", "acme", sessions, foreign}},
		{"sessions: scores", `DELETE FROM eval_scores WHERE project = $1 AND session_id = ANY($2)
			AND call_id IS NULL AND trace_id IS NULL AND result_id IS NULL`, []any{"demo", sessions}},
		{"sessions: comments", `DELETE FROM trace_comments WHERE project = $1 AND session_id = ANY($2) AND session_id <> ''
			AND trace_id = ''`, []any{"demo", sessions}},
		{"sessions: results", `DELETE FROM eval_results WHERE project = $1 AND session_id = ANY($2) AND NOT (run_id = ANY($3::uuid[]))
			RETURNING id::text`, []any{"demo", sessions, foreign}},
		{"traces: split", q["split traces"], []any{"demo", "acme", traces}},
		{"traces: spans", `DELETE FROM spans WHERE project = $1 AND trace_id = ANY($2) RETURNING id::text, trace_id`, []any{"demo", traces}},
		{"traces: calls of the traces", `SELECT DISTINCT call_id::text FROM calls WHERE project = $1 AND trace_id = ANY($2)`, []any{"demo", traces}},
		{"traces: scores", `DELETE FROM eval_scores WHERE project = $1 AND trace_id = ANY($2)`, []any{"demo", traces}},
		{"traces: results", `DELETE FROM eval_results WHERE project = $1 AND trace_id = ANY($2) RETURNING id::text`, []any{"demo", traces}},
		{"traces: own spans", `DELETE FROM spans WHERE project = $1 AND trace_id = ANY($2) AND tenant = $3
			RETURNING id::text, trace_id, span_id`, []any{"demo", traces, "acme"}},
		{"call results: results", `DELETE FROM eval_results WHERE project = $1 AND id = ANY($2::uuid[]) RETURNING id::text`,
			[]any{"demo", callResults}},
		{"calls: rows", q["calls batch"], []any{"demo", "acme", 2000}},
		{"calls: scores", `DELETE FROM eval_scores WHERE project = $1 AND call_id = ANY($2::uuid[])`, []any{"demo", callIDs}},
		{"calls: captures", `DELETE FROM captures WHERE project = $1 AND call_id = ANY($2::uuid[])`, []any{"demo", callIDs}},
		{"keep: rows", q["usage batch"], []any{"demo", "acme", time.Now().Add(-30 * 24 * time.Hour), "00000000-0000-0000-0000-000000000000", 2000}},
		{"keep: clear", q["usage clear"], []any{"demo", calls}},
		{"keep: content left", q["usage content left"], []any{"demo", "acme"}},
		{"session scores delete", `DELETE FROM eval_scores WHERE project = $1 AND id = ANY(ARRAY(` + q["session score ids"] + `))`,
			[]any{"demo", "acme", "acme-s7", runs, []string{}, foreign}},
		{"done: late spans", q["late spans"], []any{"demo", "acme"}},
	}
	for _, b := range batches {
		plan := ex(b.label, b.sql, b.args...)
		if m := tdSeqScan.FindString(plan); m != "" {
			t.Errorf("%s: %s, want an index or id lookup", b.label, m)
		}
		note("%-28s %s\n", b.label+":", tdScans(plan))
	}
	_ = tx.Rollback(ctx)

	t0 := time.Now()
	dry, err := st.DeleteTenantData(ctx, "demo", "acme", "", true, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	note("\ndry run took %s: %+v\n", time.Since(t0).Round(time.Millisecond), dry.Counts)

	// The delete, with captures of another tenant on traces of their own written beside it, as a capture writer does.
	stop := make(chan struct{})
	var mu sync.Mutex
	var ok, busy, other int
	var slowest time.Duration
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			c := core.Capture{CallID: core.NewID(), Project: "demo", TraceID: fmt.Sprintf("%032x", i+1), CreatedAt: time.Now(),
				ExpiresAt: time.Now().Add(time.Hour)}
			s := time.Now()
			err := st.PutCapture(ctx, c, []byte("req"), []byte("resp"))
			mu.Lock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, core.ErrBusy):
				busy++
			default:
				other++
			}
			slowest = max(slowest, time.Since(s))
			mu.Unlock()
			time.Sleep(20 * time.Millisecond)
		}
	})
	t1 := time.Now()
	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	took := time.Since(t1)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	note("delete took %s: %+v\ncomplete %v, remaining %+v\n", took.Round(time.Millisecond), res.Counts, *res.Complete, *res.Remaining)
	note("captures of another tenant meanwhile: ok=%d busy=%d other=%d slowest=%s\n", ok, busy, other, slowest.Round(time.Millisecond))
	if dry.Counts != res.Counts {
		t.Errorf("deleted %+v, the dry run counted %+v", res.Counts, dry.Counts)
	}
	if busy > 0 || other > 0 {
		t.Errorf("captures of another tenant: %d busy, %d failed", busy, other)
	}
	if !*res.Complete {
		t.Errorf("the delete left %+v", *res.Remaining)
	}
	if path := os.Getenv("BOBR_TEST_SCALE_OUT"); path != "" {
		if err := os.WriteFile(path, []byte(out.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("\n" + summary.String())
}
