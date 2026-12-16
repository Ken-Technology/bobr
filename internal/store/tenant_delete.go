// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The tenant data delete (DeleteTenantData) and the session scores delete (DeleteSessionScores). What a tenant owns,
// and how each kind is found, every query held to the project and the tenant:
//
//   - its ledger rows: calls.tenant. With each batch go the rows' captures, call prefixes, verdicts, scores, label
//     items and eval results (with the scores and label items on those), found by the rows' attempt and call ids; the
//     hours and the traces their costs were summed in are marked dirty, so the rollups and summaries are computed
//     again without them.
//   - its traces: a trace whose summary, a span or a call names the tenant, and none of which names another tenant.
//     It goes whole, as bobr traces delete deletes it (deleteTraceBatch), with the eval results and label items on
//     it. A trace that also holds another tenant's spans or calls stays, less the tenant's own spans, with their text,
//     scores and comments (here), and calls (with the ledger rows).
//   - its sessions: a session one of its calls or traces carries and no other tenant's call, trace or span carries.
//     The scores, comments, label items and eval results on the session itself go.
//   - its imported eval runs: runs that name the tenant (only an import names one), the runs made from them
//     (parent_run, such as a rescore), and their results, with the scores and label items on those results.
//   - rows that name the tenant: A/B outcomes, prompt archive versions, archived A/B experiments with their readouts
//     and assignments, stored picks, tenant keys (live and revoked), and response cache entries, as purgeWhere's
//     tenant filter selects them.
//
// A large tenant cannot time it out: each batch is its own short transaction, so no statement holds many rows and the
// project's change lock is held only while one batch runs. The first transaction writes the run's started change and
// deletes the tenant's keys and picks, before any data goes; the last purges the cache and writes the done change. A
// run that stops part way writes a stopped change with the counts so far and leaves the rest for the next run, which
// deletes it. A dry run only reads (countTenant): it takes no lock a delete takes.

// The batch sizes; a test makes them small to run many batches on little data.
var (
	tenantRowBatch     = 2000 // ledger rows, results of one run, or rows that name the tenant, per transaction
	tenantTraceBatch   = 500  // traces per transaction
	tenantSessionBatch = 1000 // sessions per transaction
)

// The stages a whole-tenant delete's tenant_deletion changes record: started, written before anything is deleted,
// then done at the end, or stopped when an error ends the run part way.
const (
	tenantStageStarted = "started"
	tenantStageStopped = "stopped"
	tenantStageDone    = "done"
)

// tenantRun runs one tenant delete, each batch in a writeTx of its own.
type tenantRun struct {
	s       *PG
	project string
	tenant  string
}

// tenantPlan is what a tenant delete reads before it deletes anything, while the rows that tell whose each is still
// exist: a run that stops part way leaves those rows, so the next run finds the same again.
type tenantPlan struct {
	runs     []string // the eval runs that name the tenant and the runs made from them, the deepest first
	sessions []string // ownSessions
	traces   []string // candidateTraces
}

// batch runs fn in a transaction of its own with counts of its own, and adds them to d once that transaction is done:
// a batch that fails and rolls back counts nothing.
func (r *tenantRun) batch(ctx context.Context, d *core.TenantDeletion, fn func(tx pgx.Tx, bd *core.TenantDeletion) error) error {
	var bd core.TenantDeletion
	if err := r.s.writeTx(ctx, []string{r.project}, func(tx pgx.Tx) error {
		bd = core.TenantDeletion{}
		return fn(tx, &bd)
	}); err != nil {
		return err
	}
	d.Add(bd)
	return nil
}

// checkTenantTarget refuses a tenant a delete may not name: empty, or one no call could carry.
func checkTenantTarget(tenant string) error {
	if tenant == "" || !core.ValidTenant(tenant) {
		return core.Errorf(core.ErrInvalid, "tenant must be 1 to 256 bytes of plain text, with no space at either end")
	}
	return nil
}

// checkDeleteAudit is checkAudit, and a reason unless the run is dry: a delete cannot be undone, so its change says why.
func checkDeleteAudit(a core.Audit, dryRun bool) error {
	if err := checkAudit(a); err != nil {
		return err
	}
	if !dryRun && strings.TrimSpace(a.Reason) == "" {
		return core.Errorf(core.ErrInvalid, "a delete needs a reason: say why in the note")
	}
	return nil
}

// readOnly runs fn in a read-only transaction, rolled back at the end: a dry run's reads, which the database itself
// keeps from writing. Read committed, so each statement reads the newest rows and holds no snapshot past its end.
func (s *PG) readOnly(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return fn(tx)
}

// DeleteTenantData deletes every row the tenant owns in project (see the top of this file). Its first transaction
// writes a tenant_deletion change named by the tenant, with the reason and stage started, and deletes the tenant's
// keys and picks; its last writes one with stage done and the counts. When a batch fails after the first, it writes
// one with stage stopped and the counts so far, and answers the error. A dry run counts and writes nothing.
func (s *PG) DeleteTenantData(ctx context.Context, project, tenant string, dryRun bool, a core.Audit) (core.TenantDeleteResult, error) {
	res := core.TenantDeleteResult{Tenant: tenant, DryRun: dryRun}
	if err := checkTenantTarget(tenant); err != nil {
		return res, err
	}
	if err := checkDeleteAudit(a, dryRun); err != nil {
		return res, err
	}
	r := &tenantRun{s: s, project: project, tenant: tenant}
	if dryRun {
		err := s.readOnly(ctx, func(tx pgx.Tx) error {
			var err error
			res.Counts, err = r.count(ctx, tx)
			return err
		})
		return res, err
	}
	keys, err := r.start(ctx, &res.Counts, a)
	if err != nil {
		return res, err
	}
	res.ForgottenKeys = keys
	if err := r.deleteAll(ctx, &res, a); err != nil {
		// The run started: record where it stopped, with a context the caller's end does not cancel.
		if id, werr := r.writeChange(context.WithoutCancel(ctx), nil, res.Counts, tenantStageStopped, a); werr == nil {
			res.ChangeID = id
		}
		return res, err
	}
	return res, nil
}

// start runs the first transaction of a delete: it writes the started change, then deletes the tenant's stored picks
// and its tenant keys (live and revoked), so they stop before any data goes: a deleted key reads as revoked to every
// process's key check. It answers the ids of the live keys it deleted.
func (r *tenantRun) start(ctx context.Context, d *core.TenantDeletion, a core.Audit) ([]string, error) {
	var live []string
	err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
		live = nil
		if _, err := r.writeChange(ctx, tx, core.TenantDeletion{}, tenantStageStarted, a); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM picks WHERE project = $1 AND tenant = $2`, r.project, r.tenant)
		if err != nil {
			return err
		}
		d.Picks += tag.RowsAffected()
		var id string
		var isLive bool
		rows, _ := tx.Query(ctx, `DELETE FROM tenant_keys WHERE project = $1 AND tenant = $2 RETURNING id, revoked_at IS NULL`,
			r.project, r.tenant)
		_, err = pgx.ForEachRow(rows, []any{&id, &isLive}, func() error {
			d.TenantKeys++
			if isLive {
				live = append(live, id)
			}
			return nil
		})
		return err
	})
	return live, err
}

// deleteAll runs every step of a tenant delete after start, adding what each deletes to res.Counts. The sessions and
// the traces go before the ledger rows that tell whose they are. The last transaction purges the tenant's cache
// entries, which writes its own cache change named tenant:<tenant>, as bobr cache purge does (its time keeps any
// process from storing an answer to the tenant that it filled before the purge), and writes the done change.
func (r *tenantRun) deleteAll(ctx context.Context, res *core.TenantDeleteResult, a core.Audit) error {
	p, err := r.plan(ctx, r.s.pool)
	if err != nil {
		return err
	}
	for _, step := range []func(context.Context, *core.TenantDeletion) error{
		func(ctx context.Context, d *core.TenantDeletion) error { return r.deleteEvalRuns(ctx, p.runs, d) },
		func(ctx context.Context, d *core.TenantDeletion) error { return r.deleteSessions(ctx, p.sessions, d) },
		func(ctx context.Context, d *core.TenantDeletion) error { return r.deleteTraces(ctx, p.traces, d) },
		r.deleteCalls,
		r.deleteNamedRows,
	} {
		if err := step(ctx, &res.Counts); err != nil {
			return err
		}
	}
	var changeID int64
	err = r.batch(ctx, &res.Counts, func(tx pgx.Tx, d *core.TenantDeletion) error {
		n, _, err := purgeCacheTx(ctx, tx, r.project, core.CachePurgeFilter{Tenant: r.tenant}, a)
		if err != nil {
			return err
		}
		d.CacheEntries = n
		total := res.Counts
		total.Add(*d)
		changeID, err = r.writeChange(ctx, tx, total, tenantStageDone, a)
		return err
	})
	if err != nil {
		return err
	}
	res.ChangeID = changeID
	return nil
}

// writeChange writes a tenant_deletion change of a whole-tenant delete, with its stage and counts, in tx, or in a
// transaction of its own when tx is nil, and answers its id.
func (r *tenantRun) writeChange(ctx context.Context, tx pgx.Tx, counts core.TenantDeletion, stage string, a core.Audit) (int64, error) {
	after, err := json.Marshal(map[string]any{"tenant": r.tenant, "scope": core.TenantDeleteAll, "stage": stage,
		"complete": stage == tenantStageDone, "counts": counts})
	if err != nil {
		return 0, err
	}
	var id int64
	write := func(tx pgx.Tx) error {
		ch, err := auditedChange(ctx, tx, r.project, core.KindTenantDeletion, r.tenant, nil, after, a)
		if err == nil {
			id = ch.ID
		}
		return err
	}
	if tx != nil {
		return id, write(tx)
	}
	return id, r.s.writeTx(ctx, []string{r.project}, write)
}

// plan reads the run's plan through q.
func (r *tenantRun) plan(ctx context.Context, q querier) (tenantPlan, error) {
	var p tenantPlan
	var err error
	if p.runs, err = r.evalRuns(ctx, q); err != nil {
		return p, err
	}
	if p.sessions, err = r.ownSessions(ctx, q); err != nil {
		return p, err
	}
	p.traces, err = r.candidateTraces(ctx, q)
	return p, err
}

// evalRuns answers the eval runs that name the tenant (only an import names one) and every run made from one of them
// (parent_run, at any depth, such as a rescore), the deepest first, reading through q.
func (r *tenantRun) evalRuns(ctx context.Context, q querier) ([]string, error) {
	rows, _ := q.Query(ctx, `
		WITH RECURSIVE runs(id, depth) AS (
			SELECT id, 0 FROM eval_runs WHERE project = $1 AND tenant = $2
			UNION SELECT e.id, runs.depth + 1 FROM eval_runs e JOIN runs ON e.parent_run = runs.id WHERE e.project = $1)
		SELECT id::text FROM runs GROUP BY id ORDER BY max(depth) DESC, id`, r.project, r.tenant)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// otherTenantInSession is the condition that a call, trace summary or span of a tenant other than $2 in project $1
// carries session sess, an SQL expression. A span counts when it is of a trace summed up in the session, or of a
// trace not summed up yet (traces_dirty); each lookup can use an index.
func otherTenantInSession(sess string) string {
	return `(EXISTS (SELECT 1 FROM calls c WHERE c.project = $1 AND c.session_id = ` + sess + ` AND c.tenant NOT IN ('', $2))
		OR EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.session_id = ` + sess + ` AND t.tenant NOT IN ('', $2))
		OR EXISTS (SELECT 1 FROM traces t JOIN spans s ON s.project = t.project AND s.trace_id = t.trace_id
			WHERE t.project = $1 AND t.session_id = ` + sess + ` AND s.session_id = ` + sess + ` AND s.tenant NOT IN ('', $2))
		OR EXISTS (SELECT 1 FROM traces_dirty d JOIN spans s ON s.project = d.project AND s.trace_id = d.trace_id
			WHERE d.project = $1 AND s.session_id = ` + sess + ` AND s.tenant NOT IN ('', $2)))`
}

// ownSessions answers the sessions that are the tenant's: carried by one of its calls or trace summaries, and by no
// call, trace summary or span of another tenant. A row with no tenant is no other tenant's.
func (r *tenantRun) ownSessions(ctx context.Context, q querier) ([]string, error) {
	rows, _ := q.Query(ctx, `
		WITH mine AS (
			SELECT DISTINCT session_id FROM calls WHERE project = $1 AND tenant = $2 AND session_id <> ''
			UNION SELECT session_id FROM traces WHERE project = $1 AND tenant = $2 AND session_id <> '')
		SELECT m.session_id FROM mine m WHERE NOT `+otherTenantInSession("m.session_id")+`
		ORDER BY 1`, r.project, r.tenant)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// candidateTraces answers the traces that may be the tenant's: its trace summaries, the traces of its calls, and the
// traces that hold one of its spans. The last reads the project's spans once, with no lock. deleteTraces decides on
// each.
func (r *tenantRun) candidateTraces(ctx context.Context, q querier) ([]string, error) {
	rows, _ := q.Query(ctx, `
		SELECT trace_id FROM traces WHERE project = $1 AND tenant = $2
		UNION SELECT DISTINCT trace_id FROM calls WHERE project = $1 AND tenant = $2 AND trace_id <> ''
		UNION SELECT DISTINCT trace_id FROM spans WHERE project = $1 AND tenant = $2
		ORDER BY 1`, r.project, r.tenant)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// otherTenantIn is the condition that a trace (the outer query's trace_id, as tid) holds a summary, span or call of
// a tenant other than $2 in project $1.
const otherTenantIn = `(EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.trace_id = tid AND t.tenant NOT IN ('', $2))
	OR EXISTS (SELECT 1 FROM spans s WHERE s.project = $1 AND s.trace_id = tid AND s.tenant NOT IN ('', $2))
	OR EXISTS (SELECT 1 FROM calls c WHERE c.project = $1 AND c.trace_id = tid AND c.tenant NOT IN ('', $2)))`

// splitTraces parts ids into the traces that are the tenant's alone (whole) and those that hold another tenant's
// summary, span or call too (mixed), reading through q.
func (r *tenantRun) splitTraces(ctx context.Context, q querier, ids []string) (whole, mixed []string, err error) {
	rows, _ := q.Query(ctx, `SELECT tid, `+otherTenantIn+` FROM unnest($3::text[]) AS u(tid)`, r.project, r.tenant, ids)
	var id string
	var shared bool
	_, err = pgx.ForEachRow(rows, []any{&id, &shared}, func() error {
		if shared {
			mixed = append(mixed, id)
		} else {
			whole = append(whole, id)
		}
		return nil
	})
	return whole, mixed, err
}

// deleteTraces deletes the candidate traces that are the tenant's alone, whole, tenantTraceBatch a transaction, with
// the eval results and label items on them. Of a candidate that holds another tenant's summary, span or call, it
// deletes only the tenant's own spans (deleteOwnSpans). It takes the traces' capture locks before it decides, so a
// span written meanwhile, which takes the same lock, is either seen or waits until the batch ends.
func (r *tenantRun) deleteTraces(ctx context.Context, ids []string, d *core.TenantDeletion) error {
	for batch := range slices.Chunk(ids, tenantTraceBatch) {
		err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			if err := lockTraces(ctx, tx, r.project, batch, false); err != nil {
				return err
			}
			whole, mixed, err := r.splitTraces(ctx, tx, batch)
			if err != nil {
				return err
			}
			if len(whole) > 0 {
				td, err := r.s.deleteTraceBatch(ctx, tx, r.project, whole)
				if err != nil {
					return err
				}
				d.Traces += td.Traces
				d.Spans += td.Spans
				d.Comments += td.Comments
				d.Media += td.Media
				d.Scores += td.Scores
				d.Captures += td.Captures
				if _, err := deleteResults(ctx, tx, r.project, `trace_id = ANY($2)`, d, whole); err != nil {
					return err
				}
				tag, err := tx.Exec(ctx, `DELETE FROM eval_label_items WHERE project = $1 AND trace_id = ANY($2)`, r.project, whole)
				if err != nil {
					return err
				}
				d.LabelItems += tag.RowsAffected()
			}
			if len(mixed) > 0 {
				return r.deleteOwnSpans(ctx, tx, mixed, d)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// deleteOwnSpans deletes the tenant's spans of traces that hold another tenant's too, with their text and the scores
// and comments on them, and marks those traces dirty. The caller holds the traces' capture locks.
func (r *tenantRun) deleteOwnSpans(ctx context.Context, tx pgx.Tx, traceIDs []string, d *core.TenantDeletion) error {
	var spanIDs, traceOf, spanOf []string
	var id, trace, span string
	rows, _ := tx.Query(ctx, `DELETE FROM spans WHERE project = $1 AND trace_id = ANY($2) AND tenant = $3
		RETURNING id::text, trace_id, span_id`, r.project, traceIDs, r.tenant)
	if _, err := pgx.ForEachRow(rows, []any{&id, &trace, &span}, func() error {
		spanIDs, traceOf, spanOf = append(spanIDs, id), append(traceOf, trace), append(spanOf, span)
		return nil
	}); err != nil {
		return err
	}
	if len(spanIDs) == 0 {
		return nil
	}
	d.Spans += int64(len(spanIDs))
	n, err := deleteCaptures(ctx, tx, r.project, spanIDs)
	if err != nil {
		return err
	}
	d.Captures += n
	for _, c := range []struct {
		n   *int64
		sql string
	}{
		{&d.Scores, `DELETE FROM eval_scores e USING unnest($2::text[], $3::text[]) AS u(trace_id, span_id)
			WHERE e.project = $1 AND e.trace_id = u.trace_id AND e.span_id = u.span_id`},
		{&d.Comments, `DELETE FROM trace_comments c USING unnest($2::text[], $3::text[]) AS u(trace_id, span_id)
			WHERE c.project = $1 AND c.trace_id = u.trace_id AND c.span_id = u.span_id`},
	} {
		tag, err := tx.Exec(ctx, c.sql, r.project, traceOf, spanOf)
		if err != nil {
			return err
		}
		*c.n += tag.RowsAffected()
	}
	_, err = tx.Exec(ctx, `INSERT INTO traces_dirty (project, trace_id)
		SELECT DISTINCT $1::text COLLATE "C", t COLLATE "C" FROM unnest($2::text[]) AS u(t) ORDER BY 2
		ON CONFLICT DO NOTHING`, r.project, traceIDs)
	return err
}

// deleteResults deletes, in tx, the eval results of project that where selects ($1 is the project, args are $2 on),
// with the scores and label items on them, counts them in d, and answers how many results went.
func deleteResults(ctx context.Context, tx pgx.Tx, project, where string, d *core.TenantDeletion, args ...any) (int, error) {
	rows, _ := tx.Query(ctx, `DELETE FROM eval_results WHERE project = $1 AND `+where+` RETURNING id::text`,
		append([]any{project}, args...)...)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	d.EvalResults += int64(len(ids))
	for _, c := range []struct {
		n   *int64
		sql string
	}{
		{&d.Scores, `DELETE FROM eval_scores WHERE project = $1 AND result_id = ANY($2::uuid[])`},
		{&d.LabelItems, `DELETE FROM eval_label_items WHERE project = $1 AND result_id = ANY($2::uuid[])`},
	} {
		tag, err := tx.Exec(ctx, c.sql, project, ids)
		if err != nil {
			return 0, err
		}
		*c.n += tag.RowsAffected()
	}
	return len(ids), nil
}

// deleteCalls deletes the tenant's ledger rows, tenantRowBatch a transaction, until none is left, and with each batch
// what hangs on those rows by id. It marks the hours the rows were summed in dirty (markHoursDirty) and the traces they
// were in, so rollups and summaries no longer count them.
func (r *tenantRun) deleteCalls(ctx context.Context, d *core.TenantDeletion) error {
	for {
		var n int
		err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			n = 0
			rows, _ := tx.Query(ctx, `DELETE FROM calls WHERE id IN (
					SELECT id FROM calls WHERE project = $1 AND tenant = $2 LIMIT $3)
				AND project = $1 AND tenant = $2
				RETURNING id::text, call_id::text, trace_id, started_at`, r.project, r.tenant, tenantRowBatch)
			var ids, traceIDs []string
			var hours []time.Time
			seen := map[string]bool{}
			var id, callID, trace string
			var at time.Time
			if _, err := pgx.ForEachRow(rows, []any{&id, &callID, &trace, &at}, func() error {
				n++
				ids, hours = append(ids, id), append(hours, at)
				if !seen[callID] {
					seen[callID] = true
					ids = append(ids, callID)
				}
				if trace != "" {
					traceIDs = append(traceIDs, trace)
				}
				return nil
			}); err != nil {
				return err
			}
			if n == 0 {
				return nil
			}
			d.Calls += int64(n)
			return r.deleteCallDependents(ctx, tx, ids, hours, traceIDs, d)
		})
		if err != nil {
			return err
		}
		if n < tenantRowBatch {
			return nil
		}
	}
}

// deleteCallDependents deletes, in tx, what hangs on the ledger rows just deleted, by their attempt and call ids, and
// marks their hours and traces dirty.
func (r *tenantRun) deleteCallDependents(ctx context.Context, tx pgx.Tx, ids []string, hours []time.Time, traceIDs []string, d *core.TenantDeletion) error {
	n, err := deleteCaptures(ctx, tx, r.project, ids)
	if err != nil {
		return err
	}
	d.Captures += n
	for _, c := range []struct {
		n   *int64
		sql string
	}{
		{&d.CallPrefixes, `DELETE FROM call_prefixes WHERE project = $1 AND call_id = ANY($2::uuid[])`},
		{&d.CallVerdicts, `DELETE FROM call_verdicts WHERE project = $1 AND call_id = ANY($2::uuid[])`},
		{&d.Scores, `DELETE FROM eval_scores WHERE project = $1 AND call_id = ANY($2::uuid[])`},
		{&d.LabelItems, `DELETE FROM eval_label_items WHERE project = $1 AND call_id = ANY($2::uuid[])`},
	} {
		tag, err := tx.Exec(ctx, c.sql, r.project, ids)
		if err != nil {
			return err
		}
		*c.n += tag.RowsAffected()
	}
	if _, err := deleteResults(ctx, tx, r.project, `call_id = ANY($2::uuid[])`, d, ids); err != nil {
		return err
	}
	projects := make([]string, len(hours))
	for i := range projects {
		projects[i] = r.project
	}
	if err := markHoursDirty(ctx, tx, projects, hours); err != nil {
		return err
	}
	if len(traceIDs) == 0 {
		return nil
	}
	// Only the traces that are still there: deleteTraces has already removed the tenant's own.
	_, err = tx.Exec(ctx, `INSERT INTO traces_dirty (project, trace_id)
		SELECT DISTINCT $1::text COLLATE "C", u.t COLLATE "C" FROM unnest($2::text[]) AS u(t)
		WHERE EXISTS (SELECT 1 FROM traces x WHERE x.project = $1 AND x.trace_id = u.t)
			OR EXISTS (SELECT 1 FROM spans x WHERE x.project = $1 AND x.trace_id = u.t)
		ORDER BY 2 ON CONFLICT DO NOTHING`, r.project, traceIDs)
	return err
}

// deleteSessions deletes, tenantSessionBatch sessions a transaction, the scores, comments and label items on the
// tenant's sessions themselves (those that name the session and no call, trace or result), and the eval results on
// those sessions, with the scores and label items on them.
func (r *tenantRun) deleteSessions(ctx context.Context, sessions []string, d *core.TenantDeletion) error {
	for batch := range slices.Chunk(sessions, tenantSessionBatch) {
		err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			for _, c := range []struct {
				n   *int64
				sql string
			}{
				{&d.Scores, `DELETE FROM eval_scores WHERE project = $1 AND session_id = ANY($2)
					AND call_id IS NULL AND trace_id IS NULL AND result_id IS NULL`},
				{&d.Comments, `DELETE FROM trace_comments WHERE project = $1 AND session_id = ANY($2) AND trace_id = ''`},
				{&d.LabelItems, `DELETE FROM eval_label_items WHERE project = $1 AND session_id = ANY($2)
					AND call_id IS NULL AND trace_id IS NULL AND result_id IS NULL`},
			} {
				tag, err := tx.Exec(ctx, c.sql, r.project, batch)
				if err != nil {
					return err
				}
				*c.n += tag.RowsAffected()
			}
			_, err := deleteResults(ctx, tx, r.project, `session_id = ANY($2)`, d, batch)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// deleteEvalRuns deletes the runs of the plan, the deepest first so no run outlives its parent. Of each, its results go
// tenantRowBatch a transaction, with the scores and label items on them; the transaction that finds fewer left also
// deletes the run. A calibration that points at a deleted run keeps its numbers and loses the pointer.
func (r *tenantRun) deleteEvalRuns(ctx context.Context, runs []string, d *core.TenantDeletion) error {
	for _, run := range runs {
		for done := false; !done; {
			err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
				n, err := deleteResults(ctx, tx, r.project, `id IN (SELECT id FROM eval_results WHERE project = $1 AND run_id = $2 LIMIT $3)`,
					d, run, tenantRowBatch)
				if err != nil || n == tenantRowBatch {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE eval_calibrations SET run_id = NULL WHERE project = $1 AND run_id = $2`, r.project, run); err != nil {
					return err
				}
				tag, err := tx.Exec(ctx, `DELETE FROM eval_runs WHERE project = $1 AND id = $2`, r.project, run)
				if err != nil {
					return err
				}
				d.EvalRuns += tag.RowsAffected()
				done = true
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// deleteNamedRows deletes the rows that name the tenant in a column of their own, tenantRowBatch a transaction:
// A/B outcomes, prompt archive versions, and archived A/B experiments with their readouts and assignments.
func (r *tenantRun) deleteNamedRows(ctx context.Context, d *core.TenantDeletion) error {
	for _, c := range []struct {
		n   func(*core.TenantDeletion) *int64
		sql string // deletes at most $3 rows of tenant $2 in project $1
	}{
		{func(d *core.TenantDeletion) *int64 { return &d.Outcomes }, `DELETE FROM ab_outcomes WHERE id IN (
			SELECT id FROM ab_outcomes WHERE project = $1 AND tenant = $2 LIMIT $3) AND project = $1 AND tenant = $2`},
		{func(d *core.TenantDeletion) *int64 { return &d.PromptVersions }, `DELETE FROM prompt_archive
			WHERE (project, tenant, name, version) IN (
				SELECT project, tenant, name, version FROM prompt_archive WHERE project = $1 AND tenant = $2 LIMIT $3)`},
	} {
		for {
			var got int64
			err := r.batch(ctx, d, func(tx pgx.Tx, bd *core.TenantDeletion) error {
				tag, err := tx.Exec(ctx, c.sql, r.project, r.tenant, tenantRowBatch)
				got = tag.RowsAffected()
				*c.n(bd) = got
				return err
			})
			if err != nil {
				return err
			}
			if got < int64(tenantRowBatch) {
				break
			}
		}
	}
	for {
		var n int
		err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			rows, _ := tx.Query(ctx, `SELECT name FROM ab_archive_experiments WHERE project = $1 AND tenant = $2 LIMIT $3`,
				r.project, r.tenant, tenantRowBatch)
			names, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if n = len(names); err != nil || n == 0 {
				return err
			}
			for _, q := range []string{
				`DELETE FROM ab_archive_readouts WHERE project = $1 AND experiment = ANY($2)`,
				`DELETE FROM ab_archive_assignments WHERE project = $1 AND experiment = ANY($2)`,
			} {
				if _, err := tx.Exec(ctx, q, r.project, names); err != nil {
					return err
				}
			}
			tag, err := tx.Exec(ctx, `DELETE FROM ab_archive_experiments WHERE project = $1 AND tenant = $2 AND name = ANY($3)`,
				r.project, r.tenant, names)
			d.ABArchive = tag.RowsAffected()
			return err
		})
		if err != nil {
			return err
		}
		if n < tenantRowBatch {
			return nil
		}
	}
}

// The dry run's counts, one statement a kind over the plan, each the union of what the delete's steps remove of that
// kind, row by row, so it counts exactly what the delete then removes. Each part of a union is a join or an indexed
// lookup of its own. Arguments: @project, @tenant, @runs (the plan's runs), @sessions (its sessions), and @whole and
// @mixed (its traces as splitTraces parts them).
const (
	// tdCallsOf joins calls c of the tenant: its ledger rows.
	tdCallsOf = `c.project = @project AND c.tenant = @tenant`
	// tdResultIDs selects the ids of the eval results the delete removes: those of its runs, sessions, whole traces
	// and ledger rows (by attempt id or call id).
	tdResultIDs = `
		SELECT r.id FROM eval_results r WHERE r.project = @project AND r.run_id = ANY(@runs::uuid[])
		UNION SELECT r.id FROM eval_results r WHERE r.project = @project AND r.session_id = ANY(@sessions::text[])
		UNION SELECT r.id FROM eval_results r WHERE r.project = @project AND r.trace_id = ANY(@whole::text[])
		UNION SELECT r.id FROM eval_results r JOIN calls c ON c.project = r.project AND c.id = r.call_id WHERE ` + tdCallsOf + `
		UNION SELECT r.id FROM eval_results r JOIN calls c ON c.project = r.project AND c.call_id = r.call_id WHERE ` + tdCallsOf
	// tdOwnSpans joins spans s of the tenant in its mixed traces: deleteOwnSpans'.
	tdOwnSpans = `s.project = @project AND s.trace_id = ANY(@mixed::text[]) AND s.tenant = @tenant`
)

// tdCounts are the dry run's count statements, by kind. Picks and tenant keys count what start deletes; the cache's is
// counted apart, by purgeWhere.
var tdCounts = []struct {
	n   func(*core.TenantDeletion) *int64
	sql string
}{
	{func(d *core.TenantDeletion) *int64 { return &d.Calls }, `SELECT count(*) FROM calls c WHERE ` + tdCallsOf},
	{func(d *core.TenantDeletion) *int64 { return &d.Captures }, `SELECT count(*) FROM (
		SELECT k.call_id FROM captures k JOIN spans s ON k.call_id = s.id
			WHERE s.project = @project AND s.trace_id = ANY(@whole::text[]) AND k.project = @project
		UNION SELECT k.call_id FROM captures k JOIN calls c ON k.call_id = c.call_id
			WHERE c.project = @project AND c.trace_id = ANY(@whole::text[]) AND k.project = @project
		UNION SELECT k.call_id FROM captures k JOIN spans s ON k.call_id = s.id WHERE ` + tdOwnSpans + ` AND k.project = @project
		UNION SELECT k.call_id FROM captures k JOIN calls c ON k.call_id = c.id WHERE ` + tdCallsOf + ` AND k.project = @project
		UNION SELECT k.call_id FROM captures k JOIN calls c ON k.call_id = c.call_id WHERE ` + tdCallsOf + ` AND k.project = @project) x`},
	{func(d *core.TenantDeletion) *int64 { return &d.CallPrefixes }, `SELECT count(*) FROM (
		SELECT p.call_id FROM call_prefixes p JOIN calls c ON p.call_id = c.id WHERE ` + tdCallsOf + ` AND p.project = @project
		UNION SELECT p.call_id FROM call_prefixes p JOIN calls c ON p.call_id = c.call_id WHERE ` + tdCallsOf + ` AND p.project = @project) x`},
	{func(d *core.TenantDeletion) *int64 { return &d.CallVerdicts }, `SELECT count(*) FROM (
		SELECT v.call_id, v.item_id, v.question_id FROM call_verdicts v JOIN calls c ON v.call_id = c.id
			WHERE ` + tdCallsOf + ` AND v.project = @project
		UNION SELECT v.call_id, v.item_id, v.question_id FROM call_verdicts v JOIN calls c ON v.call_id = c.call_id
			WHERE ` + tdCallsOf + ` AND v.project = @project) x`},
	{func(d *core.TenantDeletion) *int64 { return &d.Scores }, `WITH res AS (` + tdResultIDs + `)
		SELECT count(*) FROM (
			SELECT e.id FROM eval_scores e JOIN res ON e.result_id = res.id WHERE e.project = @project
			UNION SELECT e.id FROM eval_scores e WHERE e.project = @project AND e.session_id = ANY(@sessions::text[])
				AND e.call_id IS NULL AND e.trace_id IS NULL AND e.result_id IS NULL
			UNION SELECT e.id FROM eval_scores e WHERE e.project = @project AND e.trace_id = ANY(@whole::text[])
			UNION SELECT e.id FROM eval_scores e JOIN spans s ON e.project = s.project AND e.trace_id = s.trace_id
				AND e.span_id = s.span_id WHERE ` + tdOwnSpans + `
			UNION SELECT e.id FROM eval_scores e JOIN calls c ON e.project = c.project AND e.call_id = c.id WHERE ` + tdCallsOf + `
			UNION SELECT e.id FROM eval_scores e JOIN calls c ON e.project = c.project AND e.call_id = c.call_id WHERE ` + tdCallsOf + `) x`},
	{func(d *core.TenantDeletion) *int64 { return &d.LabelItems }, `WITH res AS (` + tdResultIDs + `)
		SELECT count(*) FROM (
			SELECT l.id FROM eval_label_items l JOIN res ON l.result_id = res.id WHERE l.project = @project
			UNION SELECT l.id FROM eval_label_items l WHERE l.project = @project AND l.session_id = ANY(@sessions::text[])
				AND l.call_id IS NULL AND l.trace_id IS NULL AND l.result_id IS NULL
			UNION SELECT l.id FROM eval_label_items l WHERE l.project = @project AND l.trace_id = ANY(@whole::text[])
			UNION SELECT l.id FROM eval_label_items l JOIN calls c ON l.project = c.project AND l.call_id = c.id WHERE ` + tdCallsOf + `
			UNION SELECT l.id FROM eval_label_items l JOIN calls c ON l.project = c.project AND l.call_id = c.call_id WHERE ` + tdCallsOf + `) x`},
	{func(d *core.TenantDeletion) *int64 { return &d.Outcomes }, `SELECT count(*) FROM ab_outcomes WHERE project = @project AND tenant = @tenant`},
	{func(d *core.TenantDeletion) *int64 { return &d.EvalRuns }, `SELECT count(*) FROM eval_runs WHERE project = @project AND id = ANY(@runs::uuid[])`},
	{func(d *core.TenantDeletion) *int64 { return &d.EvalResults }, `SELECT count(*) FROM (` + tdResultIDs + `) x`},
	{func(d *core.TenantDeletion) *int64 { return &d.Traces }, `SELECT count(*) FROM (
		SELECT trace_id FROM spans WHERE project = @project AND trace_id = ANY(@whole::text[])
		UNION SELECT trace_id FROM traces WHERE project = @project AND trace_id = ANY(@whole::text[])) x`},
	{func(d *core.TenantDeletion) *int64 { return &d.Spans }, `SELECT
		(SELECT count(*) FROM spans WHERE project = @project AND trace_id = ANY(@whole::text[]))
		+ (SELECT count(*) FROM spans s WHERE ` + tdOwnSpans + `)`},
	{func(d *core.TenantDeletion) *int64 { return &d.Comments }, `SELECT count(*) FROM (
		SELECT m.id FROM trace_comments m WHERE m.project = @project AND m.trace_id = ANY(@whole::text[])
		UNION SELECT m.id FROM trace_comments m WHERE m.project = @project AND m.session_id = ANY(@sessions::text[]) AND m.trace_id = ''
		UNION SELECT m.id FROM trace_comments m JOIN spans s ON m.project = s.project AND m.trace_id = s.trace_id
			AND m.span_id = s.span_id WHERE ` + tdOwnSpans + `) x`},
	{func(d *core.TenantDeletion) *int64 { return &d.Media }, `SELECT count(*) FROM trace_media WHERE project = @project AND trace_id = ANY(@whole::text[])`},
	{func(d *core.TenantDeletion) *int64 { return &d.PromptVersions }, `SELECT count(*) FROM prompt_archive WHERE project = @project AND tenant = @tenant`},
	{func(d *core.TenantDeletion) *int64 { return &d.ABArchive }, `SELECT count(*) FROM ab_archive_experiments WHERE project = @project AND tenant = @tenant`},
	{func(d *core.TenantDeletion) *int64 { return &d.TenantKeys }, `SELECT count(*) FROM tenant_keys WHERE project = @project AND tenant = @tenant`},
	{func(d *core.TenantDeletion) *int64 { return &d.Picks }, `SELECT count(*) FROM picks WHERE project = @project AND tenant = @tenant`},
}

// count answers what a delete of the tenant would remove, reading through q and taking no lock: the plan, its traces
// parted as deleteTraces parts them, then one count a kind (tdCounts) and the cache entries a tenant purge selects.
func (r *tenantRun) count(ctx context.Context, q pgx.Tx) (core.TenantDeletion, error) {
	var d core.TenantDeletion
	p, err := r.plan(ctx, q)
	if err != nil {
		return d, err
	}
	whole, mixed, err := r.splitTraces(ctx, q, p.traces)
	if err != nil {
		return d, err
	}
	nonNil := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	args := pgx.NamedArgs{"project": r.project, "tenant": r.tenant, "runs": nonNil(p.runs), "sessions": nonNil(p.sessions),
		"whole": nonNil(whole), "mixed": nonNil(mixed)}
	for _, c := range tdCounts {
		if err := q.QueryRow(ctx, c.sql, args).Scan(c.n(&d)); err != nil {
			return d, err
		}
	}
	_, where, wargs, err := purgeWhere(r.project, core.CachePurgeFilter{Tenant: r.tenant})
	if err != nil {
		return d, err
	}
	err = q.QueryRow(ctx, `SELECT count(*) FROM response_cache WHERE `+where, wargs...).Scan(&d.CacheEntries)
	return d, err
}

// sessionScoresWhere selects, as e in eval_scores, the scores DeleteSessionScores deletes: the scores on session $3
// itself when the session is the tenant's (one of its calls or traces carries it, and no call, trace or span of another
// tenant does: ownSessions' rule), the scores on the tenant's calls that carry the session, those on the traces (and
// their spans) of the session that are the tenant's alone, as deleteTraces decides (its summary or one of its calls
// names the tenant, and nothing in it names another), and those of the session in the tenant's eval runs ($4) or on
// their results of the session ($5).
var sessionScoresWhere = `e.project = $1 AND (
	(e.session_id = $3 AND e.call_id IS NULL AND e.trace_id IS NULL AND e.result_id IS NULL
		AND (EXISTS (SELECT 1 FROM calls c WHERE c.project = $1 AND c.session_id = $3 AND c.tenant = $2)
			OR EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.session_id = $3 AND t.tenant = $2))
		AND NOT ` + otherTenantInSession("$3") + `)
	OR e.call_id IN (SELECT c.call_id FROM calls c WHERE c.project = $1 AND c.session_id = $3 AND c.tenant = $2)
	OR e.call_id IN (SELECT c.id FROM calls c WHERE c.project = $1 AND c.session_id = $3 AND c.tenant = $2)
	OR e.trace_id IN (SELECT tid FROM (
		SELECT t.trace_id AS tid FROM traces t WHERE t.project = $1 AND t.session_id = $3 AND t.tenant = $2
		UNION SELECT c.trace_id FROM calls c WHERE c.project = $1 AND c.session_id = $3 AND c.tenant = $2 AND c.trace_id <> ''
		) AS mine WHERE NOT ` + otherTenantIn + `)
	OR (e.session_id = $3 AND e.run_id = ANY($4::uuid[]))
	OR e.result_id = ANY($5::uuid[]))`

// DeleteSessionScores deletes the scores of one session of the tenant (sessionScoresWhere), and the session's results in
// the tenant's eval runs (evalRuns: an import tagged with the tenant, and the runs made from it), whose output holds the
// session's text, with the label items on them. All of it goes in one transaction: a session's rows are few. It writes
// one tenant_deletion change named by the tenant, with the session and the counts. A dry run counts them, with the same
// conditions, and only reads.
func (s *PG) DeleteSessionScores(ctx context.Context, project, tenant, session string, dryRun bool, a core.Audit) (core.SessionScoreDeleteResult, error) {
	res := core.SessionScoreDeleteResult{Tenant: tenant, Session: session, DryRun: dryRun}
	if err := checkTenantTarget(tenant); err != nil {
		return res, err
	}
	if session == "" {
		return res, core.Errorf(core.ErrInvalid, "session must not be empty")
	}
	if err := checkDeleteAudit(a, dryRun); err != nil {
		return res, err
	}
	r := &tenantRun{s: s, project: project, tenant: tenant}
	// targets reads the tenant's runs and the session's results in them.
	targets := func(tx pgx.Tx) (runs, results []string, err error) {
		if runs, err = r.evalRuns(ctx, tx); err != nil || len(runs) == 0 {
			return []string{}, []string{}, err
		}
		rows, _ := tx.Query(ctx, `SELECT id::text FROM eval_results WHERE project = $1 AND session_id = $2 AND run_id = ANY($3::uuid[])`,
			project, session, runs)
		results, err = pgx.CollectRows(rows, pgx.RowTo[string])
		if results == nil {
			results = []string{}
		}
		return runs, results, err
	}
	const labelItems = `eval_label_items WHERE project = $1 AND result_id = ANY($2::uuid[])`
	if dryRun {
		err := s.readOnly(ctx, func(tx pgx.Tx) error {
			runs, results, err := targets(tx)
			if err != nil {
				return err
			}
			res.Counts.EvalResults = int64(len(results))
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM eval_scores e WHERE `+sessionScoresWhere, project, tenant, session, runs,
				results).Scan(&res.Counts.Scores); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT count(*) FROM `+labelItems, project, results).Scan(&res.Counts.LabelItems)
		})
		return res, err
	}
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		runs, results, err := targets(tx)
		if err != nil {
			return err
		}
		for _, c := range []struct {
			n    *int64
			sql  string
			args []any
		}{
			{&res.Counts.Scores, `DELETE FROM eval_scores e WHERE ` + sessionScoresWhere, []any{project, tenant, session, runs, results}},
			{&res.Counts.LabelItems, `DELETE FROM ` + labelItems, []any{project, results}},
			{&res.Counts.EvalResults, `DELETE FROM eval_results WHERE project = $1 AND id = ANY($2::uuid[])`, []any{project, results}},
		} {
			tag, err := tx.Exec(ctx, c.sql, c.args...)
			if err != nil {
				return err
			}
			*c.n = tag.RowsAffected()
		}
		after, err := json.Marshal(map[string]any{"tenant": tenant, "scope": core.TenantDeleteSessionScores, "session": session,
			"complete": true, "counts": res.Counts})
		if err != nil {
			return err
		}
		ch, err := auditedChange(ctx, tx, project, core.KindTenantDeletion, tenant, nil, after, a)
		if err == nil {
			res.ChangeID = ch.ID
		}
		return err
	})
	return res, err
}
