// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The tenant data delete (DeleteTenantData) and the session scores delete (DeleteSessionScores). What a tenant owns,
// and how each kind is found, every query held to the project and the tenant:
//
//   - its ledger rows: calls.tenant. With each batch go the rows' captures, call prefixes, verdicts, scores and label
//     items, found by the rows' attempt and call ids; the hours and the traces their costs were summed in are marked
//     dirty, so the rollups and summaries are computed again without them.
//   - its traces: a trace whose summary, a span or a call names the tenant, and none of which names another tenant.
//     It goes whole, as bobr traces delete deletes it (deleteTraceBatch). A trace that also holds another tenant's
//     spans or calls stays, less the tenant's own spans (here) and calls (with the ledger rows).
//   - its sessions: a session one of its calls or traces carries and no other tenant's call or trace carries. The
//     scores, comments and label items on the session itself go.
//   - its imported eval runs: runs that name the tenant (only an import names one), the runs made from them
//     (parent_run, such as a rescore), and their results, with the scores and label items on those results.
//   - rows that name the tenant: A/B outcomes, prompt archive versions, archived A/B experiments with their readouts
//     and assignments, stored picks, tenant keys (live and revoked), and response cache entries, as purgeWhere's
//     tenant filter selects them.
//
// A large tenant cannot time it out: each batch is its own short transaction, so no statement holds many rows and the
// project's change lock is held only while one batch runs. A run that stops part way leaves the rest for the next
// run, which deletes it; the change written at the end counts what that run deleted.

// The batch sizes; a test makes them small to run many batches on little data.
var (
	tenantRowBatch     = 2000 // ledger rows, or rows that name the tenant, per transaction
	tenantTraceBatch   = 500  // traces per transaction
	tenantSessionBatch = 1000 // sessions per transaction
)

// tenantRun runs the transactions of one tenant delete: each batch in a writeTx of its own, or, on a dry run, every
// batch in the one transaction dry, rolled back at the end. Either way a later batch sees what an earlier one deleted,
// so a dry run counts what the delete would remove.
type tenantRun struct {
	s       *PG
	project string
	tenant  string
	dry     pgx.Tx
}

// tx runs fn in a transaction of the run.
func (r *tenantRun) tx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	if r.dry != nil {
		return fn(r.dry)
	}
	return r.s.writeTx(ctx, []string{r.project}, fn)
}

// batch runs fn in a transaction of the run with counts of its own, and adds them to d once that transaction is done:
// a batch that fails and rolls back counts nothing.
func (r *tenantRun) batch(ctx context.Context, d *core.TenantDeletion, fn func(tx pgx.Tx, bd *core.TenantDeletion) error) error {
	var bd core.TenantDeletion
	if err := r.tx(ctx, func(tx pgx.Tx) error {
		bd = core.TenantDeletion{}
		return fn(tx, &bd)
	}); err != nil {
		return err
	}
	d.Add(bd)
	return nil
}

// read is what the run's reads go through: the dry run's transaction, else the pool.
func (r *tenantRun) read() querier {
	if r.dry != nil {
		return r.dry
	}
	return r.s.pool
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

// beginDry opens the dry run's transaction. It takes no change lock: nothing it does commits.
func (s *PG) beginDry(ctx context.Context) (pgx.Tx, error) {
	return s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
}

// DeleteTenantData deletes every row the tenant owns in project (see the top of this file) and writes one
// tenant_deletion change, named by the tenant, with the reason and the counts, in the last transaction. When a batch
// fails after others committed, it still writes the change, with the counts so far and complete false, and answers
// the error. A dry run counts and writes nothing.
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
		tx, err := s.beginDry(ctx)
		if err != nil {
			return res, err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		r.dry = tx
	}
	err := r.deleteAll(ctx, &res, a)
	if err != nil && !dryRun && res.Counts != (core.TenantDeletion{}) {
		// Rows went before the error: record them, with a context the caller's end does not cancel.
		if id, werr := r.writeChange(context.WithoutCancel(ctx), nil, res.Counts, false, a); werr == nil {
			res.ChangeID = id
		}
	}
	return res, err
}

// deleteAll runs every step of a tenant delete, adding what each deletes to res.Counts. The sessions and the traces
// are read first, while the rows that tell whose they are still exist, and both go before the ledger rows: a run that
// stops part way leaves those rows, so the next run finds the same sessions and traces again.
func (r *tenantRun) deleteAll(ctx context.Context, res *core.TenantDeleteResult, a core.Audit) error {
	sessions, err := r.ownSessions(ctx)
	if err != nil {
		return err
	}
	traces, err := r.candidateTraces(ctx)
	if err != nil {
		return err
	}
	for _, step := range []func(context.Context, *core.TenantDeletion) error{
		r.deleteEvalRuns,
		func(ctx context.Context, d *core.TenantDeletion) error { return r.deleteSessions(ctx, sessions, d) },
		func(ctx context.Context, d *core.TenantDeletion) error { return r.deleteTraces(ctx, traces, d) },
		r.deleteCalls,
		r.deleteNamedRows,
	} {
		if err := step(ctx, &res.Counts); err != nil {
			return err
		}
	}
	var keys []string
	var changeID int64
	err = r.batch(ctx, &res.Counts, func(tx pgx.Tx, bd *core.TenantDeletion) error {
		var err error
		if keys, err = r.deleteTenantConfig(ctx, tx, bd, a); err != nil || r.dry != nil {
			return err
		}
		total := res.Counts
		total.Add(*bd)
		changeID, err = r.writeChange(ctx, tx, total, true, a)
		return err
	})
	if err != nil {
		return err
	}
	res.ForgottenKeys, res.ChangeID = keys, changeID
	return nil
}

// writeChange writes the tenant_deletion change of a whole-tenant delete in tx, or in a transaction of its own when tx
// is nil, and answers its id.
func (r *tenantRun) writeChange(ctx context.Context, tx pgx.Tx, counts core.TenantDeletion, complete bool, a core.Audit) (int64, error) {
	after, err := json.Marshal(map[string]any{"tenant": r.tenant, "scope": core.TenantDeleteAll, "complete": complete, "counts": counts})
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

// ownSessions answers the sessions that are the tenant's: carried by one of its calls or trace summaries, and by no
// call or trace summary of another tenant. A row with no tenant is no other tenant's.
func (r *tenantRun) ownSessions(ctx context.Context) ([]string, error) {
	rows, _ := r.read().Query(ctx, `
		WITH mine AS (
			SELECT DISTINCT session_id FROM calls WHERE project = $1 AND tenant = $2 AND session_id <> ''
			UNION SELECT session_id FROM traces WHERE project = $1 AND tenant = $2 AND session_id <> '')
		SELECT m.session_id FROM mine m
		WHERE NOT EXISTS (SELECT 1 FROM calls c WHERE c.project = $1 AND c.session_id = m.session_id AND c.tenant NOT IN ('', $2))
			AND NOT EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.session_id = m.session_id AND t.tenant NOT IN ('', $2))
		ORDER BY 1`, r.project, r.tenant)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// candidateTraces answers the traces that may be the tenant's: its trace summaries, the traces of its calls, and the
// traces not summed up yet (traces_dirty) with a span of the tenant. deleteTraces decides on each.
func (r *tenantRun) candidateTraces(ctx context.Context) ([]string, error) {
	rows, _ := r.read().Query(ctx, `
		SELECT trace_id FROM traces WHERE project = $1 AND tenant = $2
		UNION SELECT DISTINCT trace_id FROM calls WHERE project = $1 AND tenant = $2 AND trace_id <> ''
		UNION SELECT DISTINCT s.trace_id FROM traces_dirty d
			JOIN spans s ON s.project = d.project AND s.trace_id = d.trace_id
			WHERE d.project = $1 AND s.tenant = $2
		ORDER BY 1`, r.project, r.tenant)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// otherTenantIn is the condition that a trace (the outer query's trace_id, as tid) holds a summary, span or call of
// a tenant other than $2 in project $1.
const otherTenantIn = `(EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.trace_id = tid AND t.tenant NOT IN ('', $2))
	OR EXISTS (SELECT 1 FROM spans s WHERE s.project = $1 AND s.trace_id = tid AND s.tenant NOT IN ('', $2))
	OR EXISTS (SELECT 1 FROM calls c WHERE c.project = $1 AND c.trace_id = tid AND c.tenant NOT IN ('', $2)))`

// deleteTraces deletes the candidate traces that are the tenant's alone, whole, tenantTraceBatch a transaction. Of a
// candidate that holds another tenant's summary, span or call, it deletes only the tenant's own spans, with their
// text and scores, and marks the trace dirty so its summary is computed again. It takes the traces' capture locks
// before it decides, so a span written meanwhile, which takes the same lock, is either seen or waits until the batch
// ends.
func (r *tenantRun) deleteTraces(ctx context.Context, ids []string, d *core.TenantDeletion) error {
	for batch := range slices.Chunk(ids, tenantTraceBatch) {
		err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			if err := lockTraces(ctx, tx, r.project, batch, false); err != nil {
				return err
			}
			rows, _ := tx.Query(ctx, `SELECT tid, `+otherTenantIn+` FROM unnest($3::text[]) AS u(tid)`, r.project, r.tenant, batch)
			var whole, mixed []string
			var id string
			var shared bool
			if _, err := pgx.ForEachRow(rows, []any{&id, &shared}, func() error {
				if shared {
					mixed = append(mixed, id)
				} else {
					whole = append(whole, id)
				}
				return nil
			}); err != nil {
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

// deleteOwnSpans deletes the tenant's spans of traces that hold another tenant's too, with their text and the scores on
// them, and marks those traces dirty. The caller holds the traces' capture locks.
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
	tag, err := tx.Exec(ctx, `DELETE FROM eval_scores e USING unnest($2::text[], $3::text[]) AS u(trace_id, span_id)
		WHERE e.project = $1 AND e.trace_id = u.trace_id AND e.span_id = u.span_id`, r.project, traceOf, spanOf)
	if err != nil {
		return err
	}
	d.Scores += tag.RowsAffected()
	_, err = tx.Exec(ctx, `INSERT INTO traces_dirty (project, trace_id)
		SELECT DISTINCT $1::text COLLATE "C", t COLLATE "C" FROM unnest($2::text[]) AS u(t) ORDER BY 2
		ON CONFLICT DO NOTHING`, r.project, traceIDs)
	return err
}

// deleteCalls deletes the tenant's ledger rows, tenantRowBatch a transaction, until none is left, and with each batch
// what hangs on those rows by id. It marks the hours the rows were summed in dirty, taking each hour's rollup lock
// shared as an insert does (calls_mark_hours_dirty), and the traces they were in, so rollups and summaries no longer
// count them.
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
	const hourOf = `SELECT DISTINCT $1::text COLLATE "C" AS project, date_trunc('hour', at, 'UTC') AS hour FROM unnest($2::timestamptz[]) AS u(at)`
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtext('bobr.rollup'), calls_hour_lock_key(h.project, h.hour))
		FROM (`+hourOf+`) AS h`, r.project, hours); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO calls_hourly_dirty (project, hour) `+hourOf+` ORDER BY 1, 2 ON CONFLICT DO NOTHING`,
		r.project, hours); err != nil {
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
// tenant's sessions themselves: those that name the session and no call, trace or result.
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
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// deleteEvalRuns deletes the eval runs that name the tenant and every run made from one of them (parent_run, at any
// depth), one run a transaction, the newest descendants first so no run outlives its parent: each run's results, the
// scores and label items on them, and the run. A calibration that points at a deleted run keeps its numbers and loses
// the pointer.
func (r *tenantRun) deleteEvalRuns(ctx context.Context, d *core.TenantDeletion) error {
	rows, _ := r.read().Query(ctx, `
		WITH RECURSIVE runs(id, depth) AS (
			SELECT id, 0 FROM eval_runs WHERE project = $1 AND tenant = $2
			UNION SELECT e.id, runs.depth + 1 FROM eval_runs e JOIN runs ON e.parent_run = runs.id WHERE e.project = $1)
		SELECT id::text FROM runs GROUP BY id ORDER BY max(depth) DESC, id`, r.project, r.tenant)
	runs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, run := range runs {
		err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			rows, _ := tx.Query(ctx, `SELECT id::text FROM eval_results WHERE run_id = $1 AND project = $2`, run, r.project)
			results, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			for _, c := range []struct {
				n   *int64
				sql string
			}{
				{&d.Scores, `DELETE FROM eval_scores WHERE project = $1 AND result_id = ANY($2::uuid[])`},
				{&d.LabelItems, `DELETE FROM eval_label_items WHERE project = $1 AND result_id = ANY($2::uuid[])`},
				{&d.EvalResults, `DELETE FROM eval_results WHERE project = $1 AND id = ANY($2::uuid[])`},
			} {
				tag, err := tx.Exec(ctx, c.sql, r.project, results)
				if err != nil {
					return err
				}
				*c.n += tag.RowsAffected()
			}
			if _, err := tx.Exec(ctx, `UPDATE eval_calibrations SET run_id = NULL WHERE project = $1 AND run_id = $2`, r.project, run); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `DELETE FROM eval_runs WHERE project = $1 AND id = $2`, r.project, run)
			if err != nil {
				return err
			}
			d.EvalRuns += tag.RowsAffected()
			return nil
		})
		if err != nil {
			return err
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

// deleteTenantConfig deletes, in tx, the tenant's stored picks, its tenant keys (live and revoked; a deleted key reads
// as revoked to every process's key check) and its response cache entries, and answers the ids of its live keys. The
// cache purge writes its own cache change named tenant:<tenant> unless the run is dry, as bobr cache purge does: its
// time keeps any process from storing an answer to the tenant that it filled before the purge.
func (r *tenantRun) deleteTenantConfig(ctx context.Context, tx pgx.Tx, d *core.TenantDeletion, a core.Audit) ([]string, error) {
	tag, err := tx.Exec(ctx, `DELETE FROM picks WHERE project = $1 AND tenant = $2`, r.project, r.tenant)
	if err != nil {
		return nil, err
	}
	d.Picks += tag.RowsAffected()
	var live []string
	var id string
	var isLive bool
	rows, _ := tx.Query(ctx, `DELETE FROM tenant_keys WHERE project = $1 AND tenant = $2 RETURNING id, revoked_at IS NULL`,
		r.project, r.tenant)
	if _, err := pgx.ForEachRow(rows, []any{&id, &isLive}, func() error {
		d.TenantKeys++
		if isLive {
			live = append(live, id)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	filter := core.CachePurgeFilter{Tenant: r.tenant}
	name, where, args, err := purgeWhere(r.project, filter)
	if err != nil {
		return nil, err
	}
	if tag, err = tx.Exec(ctx, `DELETE FROM response_cache WHERE `+where, args...); err != nil {
		return nil, err
	}
	d.CacheEntries += tag.RowsAffected()
	if r.dry != nil {
		return live, nil
	}
	after, err := json.Marshal(struct {
		Filter  core.CachePurgeFilter `json:"filter"`
		Deleted int64                 `json:"deleted"`
	}{filter, tag.RowsAffected()})
	if err != nil {
		return nil, err
	}
	_, err = auditedChange(ctx, tx, r.project, core.KindCache, name, nil, after, a)
	return live, err
}

// DeleteSessionScores deletes the scores of one session of the tenant, in one transaction: the scores on the session
// itself, when the session is the tenant's (ownSessions' rule: none of another tenant's calls or traces carries it),
// the scores on the tenant's calls that carry the session, and those on the traces (and their spans) of the session
// that are the tenant's alone, as deleteTraces decides: its summary or one of its calls names the tenant, and nothing
// in it names another. A session's scores are few, so one transaction holds them. It writes one
// tenant_deletion change named by the tenant, with the session and the count; a dry run counts and writes nothing.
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
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM eval_scores e WHERE e.project = $1 AND (
			(e.session_id = $3 AND e.call_id IS NULL AND e.trace_id IS NULL AND e.result_id IS NULL
				AND (EXISTS (SELECT 1 FROM calls c WHERE c.project = $1 AND c.session_id = $3 AND c.tenant = $2)
					OR EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.session_id = $3 AND t.tenant = $2))
				AND NOT EXISTS (SELECT 1 FROM calls c WHERE c.project = $1 AND c.session_id = $3 AND c.tenant NOT IN ('', $2))
				AND NOT EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.session_id = $3 AND t.tenant NOT IN ('', $2)))
			OR e.call_id IN (SELECT c.call_id FROM calls c WHERE c.project = $1 AND c.session_id = $3 AND c.tenant = $2)
			OR e.call_id IN (SELECT c.id FROM calls c WHERE c.project = $1 AND c.session_id = $3 AND c.tenant = $2)
			OR e.trace_id IN (SELECT tid FROM (
				SELECT t.trace_id AS tid FROM traces t WHERE t.project = $1 AND t.session_id = $3 AND t.tenant = $2
				UNION SELECT c.trace_id FROM calls c WHERE c.project = $1 AND c.session_id = $3 AND c.tenant = $2 AND c.trace_id <> ''
				) AS mine WHERE NOT `+otherTenantIn+`))`,
			project, tenant, session)
		if err != nil {
			return err
		}
		res.Counts.Scores = tag.RowsAffected()
		if dryRun {
			return errDryRun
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
	if err != nil && !errors.Is(err, errDryRun) {
		return res, err
	}
	return res, nil
}
