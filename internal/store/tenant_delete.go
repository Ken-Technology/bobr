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
//     dirty, so the rollups and summaries are computed again without them. The eval results on the rows, with the
//     scores and label items on those, go just before them.
//   - its traces: a trace whose summary, a span or a call names the tenant, and none of which names another tenant.
//     It goes whole, as bobr traces delete deletes it (deleteTraceBatch), with the eval results and label items on
//     it. A trace that also holds another tenant's spans or calls stays, less the tenant's own spans, with their text,
//     media, scores and comments (here), and calls (with the ledger rows).
//   - its sessions: a session one of its calls or traces carries and that nothing of another tenant carries: no call,
//     trace or span, and no result of an eval run another tenant's import named (foreign runs). Each batch decides
//     it again, so a session another tenant joins while the run goes stays. The scores, comments, label items and
//     eval results on the session itself go, but never a result of a foreign run.
//   - its imported eval runs: runs that name the tenant (only an import names one), the runs made from them
//     (parent_run, such as a rescore), and their results, with the scores and label items on those results.
//   - rows that name the tenant: A/B outcomes, prompt archive versions, archived A/B experiments with their readouts
//     and assignments, stored picks, tenant keys (live and revoked), and response cache entries, as purgeWhere's
//     tenant filter selects them.
//   - its batch rows: batch_rows.tenant, with their sealed request and result, one job at a time, each batch under the
//     job's row lock, as the scheduler takes it before it moves a row (deleteBatchRows). A row still queued is
//     canceled first, so its job never sends it, and goes with the rows that have ended (terminalRowStates); the bytes
//     of their requests come off the job's bytes, as retention and a sensitive read take them. A row still running
//     stays, and so does every row of a job with a vendor batch that has not ended (batchHeld), since a billed answer
//     of it needs the row's metadata to be recorded; of those that have ended, the request and result go at once.
//     Both are counted in remaining, so the run is not complete until a rerun after they end. The jobs' totals stay,
//     and their counts but for the queued rows moved to canceled: they count rows, not anyone's content.
//
// keep=usage (core.TenantKeepUsage) keeps the ledger rows as usage records: every step above runs as it does without
// it, the eval results, captures, call prefixes, verdicts, scores and label items on the rows included, but the rows
// themselves stay, with every column that can hold or point at the tenant's content cleared (usageCleared). No hour
// is marked dirty for them, and the hourly rollups' columns are all kept, so a rollup computed again sums them as
// before. Spend, budget, quota, capacity, usage sum and ledger reads of the tenant answer the same totals as before
// the delete. Only another tenant's trace loses them: the keep step clears the rows' trace link and marks the traces
// they were in dirty, so a summary computed again no longer takes their session or cost.
//
// A large tenant cannot time it out: each batch is its own short transaction, and reads and deletes its rows by an
// index or by id. The data batches write no change, so they take no project lock: capture and cache writes of the
// project, which take that lock shared, never wait for them. A trace batch takes the capture locks of its own traces.
// The first transaction takes the project's change lock, writes the run's started change and deletes the tenant's
// keys and picks, before any data goes; the last takes it, purges the cache, counts what of the tenant is left
// (remaining, with the spans and batch rows read just before it) and writes the done change, complete when nothing
// is. A run that stops part way writes a stopped change with the counts so far and leaves the rest for the next run,
// which deletes it. A dry run only reads (count), each read in a read-only transaction of its own: it takes no lock a
// delete takes.
//
// eval_results has no index on call_id, and eval_label_items none on the columns that tie an item to a call, trace,
// session or result. So the plan reads the ids of the results on the tenant's ledger rows and of the label items on
// what the run may delete once (planIDs), and the batches delete those by id. A result or label item written on the
// tenant's rows after the plan can stay.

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
	keep    string     // core.TenantKeepUsage keeps the ledger rows as usage records; "" deletes them
	started int64      // the run's started change, which its done or stopped change names
	p       tenantPlan // what the run read before it deleted anything
}

// tenantPlan is what a tenant delete reads before it deletes anything, while the rows that tell whose each is still
// exist: a run that stops part way leaves those rows, so the next run finds the same again.
type tenantPlan struct {
	runs     []string   // the eval runs that name the tenant and the runs made from them, the deepest first (evalRuns)
	foreign  []string   // the eval runs that name another tenant and the runs made from them (foreignRuns)
	sessions []string   // the sessions its calls and trace summaries carry (candidateSessions); ownedSessions decides
	traces   []string   // candidateTraces; splitTraces decides
	results  []string   // the eval results on its ledger rows (callResultsSQL), read by planIDs
	labels   labelIndex // the label items on what the run may delete (labelItemsSQL), read by planIDs
}

// labelIndex holds the ids of label items by what each hangs on: a call id, a trace, a result, or a session (an item
// on the session itself, with no call, trace or result). A batch deletes the items of its rows by those ids.
type labelIndex struct{ byCall, byTrace, bySession, byResult map[string][]string }

// of answers the label item ids m holds for keys.
func (x labelIndex) of(m map[string][]string, keys []string) []string {
	var ids []string
	for _, k := range keys {
		ids = append(ids, m[k]...)
	}
	return ids
}

// tdQuerier reads: the pool, or a transaction.
type tdQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// tdRead runs one read of a plan or a count, through the querier it gives fn.
type tdRead func(fn func(q tdQuerier) error) error

// poolRead reads through the pool, each statement in a transaction of its own: a delete's plan.
func (r *tenantRun) poolRead(fn func(q tdQuerier) error) error { return fn(r.s.pool) }

// dryRead reads in a read-only transaction of its own each time, which the database keeps from writing and which
// holds its locks only while its one statement runs: a dry run's reads.
func (r *tenantRun) dryRead(ctx context.Context) tdRead {
	return func(fn func(q tdQuerier) error) error {
		return r.s.readOnly(ctx, func(tx pgx.Tx) error { return fn(tx) })
	}
}

// batch runs fn in a transaction of its own with counts of its own, and adds them to d once that transaction is done:
// a batch that fails and rolls back counts nothing. It takes no project lock: a data batch writes no change.
func (r *tenantRun) batch(ctx context.Context, d *core.TenantDeletion, fn func(tx pgx.Tx, bd *core.TenantDeletion) error) error {
	return r.batchLocking(ctx, nil, d, fn)
}

// lockedBatch is batch holding the project's change lock (writeTx): for the transactions that write a change.
func (r *tenantRun) lockedBatch(ctx context.Context, d *core.TenantDeletion, fn func(tx pgx.Tx, bd *core.TenantDeletion) error) error {
	return r.batchLocking(ctx, []string{r.project}, d, fn)
}

func (r *tenantRun) batchLocking(ctx context.Context, projects []string, d *core.TenantDeletion,
	fn func(tx pgx.Tx, bd *core.TenantDeletion) error) error {
	var bd core.TenantDeletion
	if err := r.s.writeTx(ctx, projects, func(tx pgx.Tx) error {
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

// DeleteTenantData deletes every row the tenant owns in project (see the top of this file), but with keep usage its
// ledger rows, which it keeps as usage records. Its first transaction writes a tenant_deletion change named by the
// tenant, with the reason and stage started, and deletes the tenant's keys and picks; its last writes one with stage
// done, the counts, and what of the tenant it found left (complete, remaining), which it answers too. When a batch
// fails after the first, it writes one with stage stopped and the counts so far, and answers the error. Both name the
// started change, and each names what the run keeps. A dry run counts and writes nothing.
func (s *PG) DeleteTenantData(ctx context.Context, project, tenant, keep string, dryRun bool, a core.Audit) (core.TenantDeleteResult, error) {
	res := core.TenantDeleteResult{Tenant: tenant, Keep: keep, DryRun: dryRun}
	if err := checkTenantTarget(tenant); err != nil {
		return res, err
	}
	if !core.ValidTenantKeep(keep) {
		return res, core.Errorf(core.ErrInvalid, "keep must be %s, or empty to keep nothing", core.TenantKeepUsage)
	}
	if err := checkDeleteAudit(a, dryRun); err != nil {
		return res, err
	}
	r := &tenantRun{s: s, project: project, tenant: tenant, keep: keep}
	if dryRun {
		var err error
		res.Counts, err = r.count(ctx)
		return res, err
	}
	keys, err := r.start(ctx, &res.Counts, a)
	if err != nil {
		return res, err
	}
	res.ForgottenKeys = keys
	if err := r.deleteAll(ctx, &res, a); err != nil {
		// The run started: record where it stopped, with a context the caller's end does not cancel.
		if id, werr := r.writeChange(context.WithoutCancel(ctx), nil, res.Counts, tenantStageStopped, nil, a); werr == nil {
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
	err := r.lockedBatch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
		live = nil
		id, err := r.writeChange(ctx, tx, core.TenantDeletion{}, tenantStageStarted, nil, a)
		if err != nil {
			return err
		}
		r.started = id
		tag, err := tx.Exec(ctx, `DELETE FROM picks WHERE project = $1 AND tenant = $2`, r.project, r.tenant)
		if err != nil {
			return err
		}
		d.Picks += tag.RowsAffected()
		var key string
		var isLive bool
		rows, _ := tx.Query(ctx, `DELETE FROM tenant_keys WHERE project = $1 AND tenant = $2 RETURNING id, revoked_at IS NULL`,
			r.project, r.tenant)
		_, err = pgx.ForEachRow(rows, []any{&key, &isLive}, func() error {
			d.TenantKeys++
			if isLive {
				live = append(live, key)
			}
			return nil
		})
		return err
	})
	return live, err
}

// deleteAll runs every step of a tenant delete after start, adding what each deletes to res.Counts. The sessions and
// the traces go before the ledger rows that tell whose they are; with keep usage, the rows' content is cleared
// (keepCalls) instead. The last transaction purges the tenant's cache entries, which writes its own cache change named
// tenant:<tenant>, as bobr cache purge does (its time keeps any process from storing an answer to the tenant that it
// filled before the purge), counts what of the tenant is left, and writes the done change with those counts; it
// answers them as Complete and Remaining.
func (r *tenantRun) deleteAll(ctx context.Context, res *core.TenantDeleteResult, a core.Audit) error {
	var err error
	if r.p, err = r.plan(ctx, r.poolRead); err != nil {
		return err
	}
	if err := r.planIDs(ctx, r.poolRead); err != nil {
		return err
	}
	calls := r.deleteCalls
	if r.keep == core.TenantKeepUsage {
		calls = r.keepCalls
	}
	for _, step := range []func(context.Context, *core.TenantDeletion) error{
		r.deleteEvalRuns, r.deleteSessions, r.deleteTraces, r.deleteCallResults, calls, r.deleteNamedRows, r.deleteBatchRows,
	} {
		if err := step(ctx, &res.Counts); err != nil {
			return err
		}
	}
	// The tenant's spans and batch rows left, read before the last transaction so it holds the change lock no longer
	// for them. With keep usage, so are its kept rows that still hold content: the read goes through every kept row.
	var spans, batchRows, keptCalls int64
	if err := r.s.pool.QueryRow(ctx, lateSpansSQL, r.project, r.tenant).Scan(&spans); err != nil {
		return err
	}
	if err := r.s.pool.QueryRow(ctx, batchRowsLeftSQL, r.project, r.tenant).Scan(&batchRows); err != nil {
		return err
	}
	if r.keep == core.TenantKeepUsage {
		if err := r.s.pool.QueryRow(ctx, usageContentLeftSQL, r.project, r.tenant).Scan(&keptCalls); err != nil {
			return err
		}
	}
	var changeID int64
	var left core.TenantRemaining
	err = r.lockedBatch(ctx, &res.Counts, func(tx pgx.Tx, d *core.TenantDeletion) error {
		n, _, err := purgeCacheTx(ctx, tx, r.project, core.CachePurgeFilter{Tenant: r.tenant}, a)
		if err != nil {
			return err
		}
		d.CacheEntries = n
		if left, err = r.remaining(ctx, tx); err != nil {
			return err
		}
		left.Spans, left.BatchRows = spans, batchRows
		if r.keep == core.TenantKeepUsage {
			left.Calls = keptCalls
		}
		total := res.Counts
		total.Add(*d)
		changeID, err = r.writeChange(ctx, tx, total, tenantStageDone, &left, a)
		return err
	})
	if err != nil {
		return err
	}
	complete := left == (core.TenantRemaining{})
	res.ChangeID, res.Complete, res.Remaining = changeID, &complete, &left
	return nil
}

// lateSpansSQL counts the spans of tenant $2 in the traces of project $1 not summed up yet (traces_dirty, which every
// span write marks): a span that came after the trace step, such as an agent or tool span with no ledger row, which
// often arrives last. It reads the summarizer's short backlog (traces_dirty) and each of its traces' spans by the spans
// primary key. A span whose trace was summed up since it came is not counted.
const lateSpansSQL = `SELECT count(*) FROM traces_dirty d JOIN spans s ON s.project = d.project AND s.trace_id = d.trace_id
	WHERE d.project = $1 AND s.tenant = $2`

// remaining counts, in the run's last transaction, what of the tenant is left: rows written while the run went, such
// as calls of traffic that did not stop, or keys set again. Each count is one lookup by an index on the tenant. The
// cache's runs after the purge in the same transaction, under the change lock every cache fill takes shared. The
// spans (lateSpansSQL), the batch rows (batchRowsLeftSQL), and with keep usage the kept rows that still hold content
// (usageContentLeftSQL), are read before that transaction, by deleteAll, which puts them in place of this count's.
func (r *tenantRun) remaining(ctx context.Context, tx pgx.Tx) (core.TenantRemaining, error) {
	var left core.TenantRemaining
	if err := tx.QueryRow(ctx, remainingSQL(r.keep), r.project, r.tenant).
		Scan(&left.Calls, &left.EvalRuns, &left.TenantKeys, &left.Picks); err != nil {
		return left, err
	}
	_, where, args, err := purgeWhere(r.project, core.CachePurgeFilter{Tenant: r.tenant})
	if err != nil {
		return left, err
	}
	err = tx.QueryRow(ctx, `SELECT count(*) FROM response_cache WHERE `+where, args...).Scan(&left.CacheEntries)
	return left, err
}

// remainingSQL counts, for remaining, the tenant's ledger rows, eval runs, tenant keys and picks in project $1. With
// keep usage it reads no ledger row and answers 0 for them: the tenant's rows are all still there, and deleteAll reads
// which of them still hold content before the last transaction, so the project's change lock is never held for a read
// of every kept row.
func remainingSQL(keep string) string {
	calls := `(SELECT count(*) FROM calls WHERE project = $1 AND tenant = $2 AND tenant <> '')`
	if keep == core.TenantKeepUsage {
		calls = `0::bigint`
	}
	return `SELECT ` + calls + `,
		(SELECT count(*) FROM eval_runs WHERE project = $1 AND tenant = $2 AND tenant <> ''),
		(SELECT count(*) FROM tenant_keys WHERE project = $1 AND tenant = $2),
		(SELECT count(*) FROM picks WHERE project = $1 AND tenant = $2)`
}

// writeChange writes a tenant_deletion change of a whole-tenant delete, with its stage and counts, and the run's
// started change when it has one, in tx, or in a transaction of its own when tx is nil, and answers its id. The done
// change also holds what the run found left (left): complete is true when nothing is.
func (r *tenantRun) writeChange(ctx context.Context, tx pgx.Tx, counts core.TenantDeletion, stage string, left *core.TenantRemaining,
	a core.Audit) (int64, error) {
	after := map[string]any{"tenant": r.tenant, "scope": core.TenantDeleteAll, "stage": stage, "counts": counts,
		"complete": stage == tenantStageDone && left != nil && *left == (core.TenantRemaining{})}
	if r.keep != "" {
		after["keep"] = r.keep
	}
	if left != nil {
		after["remaining"] = left
	}
	if r.started != 0 {
		after["started_change"] = r.started
	}
	b, err := json.Marshal(after)
	if err != nil {
		return 0, err
	}
	var id int64
	write := func(tx pgx.Tx) error {
		ch, err := auditedChange(ctx, tx, r.project, core.KindTenantDeletion, r.tenant, nil, b, a)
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

// plan reads the run's eval runs, foreign runs, candidate sessions and candidate traces, each read through read.
func (r *tenantRun) plan(ctx context.Context, read tdRead) (tenantPlan, error) {
	var p tenantPlan
	for _, step := range []func(q tdQuerier) error{
		func(q tdQuerier) (err error) { p.runs, err = r.evalRuns(ctx, q); return err },
		func(q tdQuerier) (err error) { p.foreign, err = r.foreignRuns(ctx, q); return err },
		func(q tdQuerier) (err error) { p.sessions, err = r.collect(ctx, q, candidateSessionsSQL); return err },
		func(q tdQuerier) (err error) { p.traces, err = r.collect(ctx, q, candidateTracesSQL); return err },
	} {
		if err := read(step); err != nil {
			return p, err
		}
	}
	p.foreign = nonNil(p.foreign)
	return p, nil
}

// planIDs reads, after plan, the ids of the eval results on the tenant's ledger rows and the ids of the label items on
// what the run may delete, each read through read, into r.p.
func (r *tenantRun) planIDs(ctx context.Context, read tdRead) error {
	if err := read(func(q tdQuerier) (err error) {
		r.p.results, err = r.collect(ctx, q, callResultsSQL)
		return err
	}); err != nil {
		return err
	}
	return read(func(q tdQuerier) error {
		x := labelIndex{byCall: map[string][]string{}, byTrace: map[string][]string{}, bySession: map[string][]string{},
			byResult: map[string][]string{}}
		rows, _ := q.Query(ctx, labelItemsSQL, r.project, r.tenant, nonNil(r.p.traces), nonNil(r.p.sessions), nonNil(r.p.runs),
			nonNil(r.p.results))
		var id, call, trace, session, result string
		add := func(m map[string][]string, key string) {
			if key != "" {
				m[key] = append(m[key], id)
			}
		}
		_, err := pgx.ForEachRow(rows, []any{&id, &call, &trace, &session, &result}, func() error {
			add(x.byCall, call)
			add(x.byTrace, trace)
			add(x.byResult, result)
			if call == "" && trace == "" && result == "" {
				add(x.bySession, session)
			}
			return nil
		})
		r.p.labels = x
		return err
	})
}

// collect reads the one text column sql selects, with the project and the tenant as $1 and $2, through q.
func (r *tenantRun) collect(ctx context.Context, q tdQuerier, sql string) ([]string, error) {
	rows, _ := q.Query(ctx, sql, r.project, r.tenant)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// runTree selects the ids of the eval runs of project $1 that cond picks, and of every run made from one of them
// (parent_run, at any depth, such as a rescore), the deepest first.
func runTree(cond string) string {
	return `WITH RECURSIVE runs(id, depth) AS (
			SELECT id, 0 FROM eval_runs WHERE project = $1 AND tenant <> '' AND ` + cond + `
			UNION SELECT e.id, runs.depth + 1 FROM eval_runs e JOIN runs ON e.parent_run = runs.id WHERE e.project = $1)
		SELECT id::text FROM runs GROUP BY id ORDER BY max(depth) DESC, id`
}

// evalRuns answers the eval runs that name the tenant (only an import names one) and every run made from one of them,
// the deepest first, reading through q.
func (r *tenantRun) evalRuns(ctx context.Context, q tdQuerier) ([]string, error) {
	return r.collect(ctx, q, runTree(`tenant = $2`))
}

// foreignRuns answers the eval runs that name a tenant other than the run's, and every run made from one of them: the
// results of those are another tenant's, whatever session they carry.
func (r *tenantRun) foreignRuns(ctx context.Context, q tdQuerier) ([]string, error) {
	return r.collect(ctx, q, runTree(`tenant <> $2`))
}

// noOtherTenantInSession is the condition that nothing of a tenant other than $2 in project $1 carries session sess,
// an SQL expression: no call, trace summary or span (of a trace summed up in the session, or of a trace not summed up
// yet: traces_dirty), and no result of the foreign runs, the uuid[] foreign. An AND of NOT EXISTS, so Postgres plans
// each as an anti-join on an index; the terms that rule out an empty session let calls_session and traces_session,
// which hold only rows with a session, serve them.
func noOtherTenantInSession(sess, foreign string) string {
	return `NOT EXISTS (SELECT 1 FROM calls c WHERE c.project = $1 AND c.session_id = ` + sess + ` AND c.session_id <> ''
			AND c.tenant NOT IN ('', $2))
		AND NOT EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.session_id = ` + sess + ` AND t.session_id <> ''
			AND t.tenant NOT IN ('', $2))
		AND NOT EXISTS (SELECT 1 FROM traces t JOIN spans s ON s.project = t.project AND s.trace_id = t.trace_id
			WHERE t.project = $1 AND t.session_id = ` + sess + ` AND t.session_id <> '' AND s.session_id = ` + sess + `
			AND s.tenant NOT IN ('', $2))
		AND NOT EXISTS (SELECT 1 FROM traces_dirty d JOIN spans s ON s.project = d.project AND s.trace_id = d.trace_id
			WHERE d.project = $1 AND s.session_id = ` + sess + ` AND s.tenant NOT IN ('', $2))
		AND NOT EXISTS (SELECT 1 FROM eval_results r WHERE r.project = $1 AND r.session_id = ` + sess + `
			AND r.run_id = ANY(` + foreign + `::uuid[]))`
}

// candidateSessionsSQL selects the sessions one of the tenant's calls or trace summaries carries. ownedSessions
// decides which are the tenant's.
const candidateSessionsSQL = `
	SELECT DISTINCT session_id FROM calls WHERE project = $1 AND tenant = $2 AND tenant <> '' AND session_id <> ''
	UNION SELECT session_id FROM traces WHERE project = $1 AND tenant = $2 AND session_id <> ''
	ORDER BY 1`

// ownedSessionsSQL selects which of sessions $3 are the tenant's now (noOtherTenantInSession, with the foreign runs
// $4). A row with no tenant is no other tenant's.
var ownedSessionsSQL = `SELECT u.s FROM unnest($3::text[]) AS u(s) WHERE ` + noOtherTenantInSession("u.s", "$4") + ` ORDER BY 1`

// ownedSessions answers which of sessions are the tenant's now, given the foreign runs, reading through q: a delete
// asks again in each batch, with the foreign runs read again in that batch, so a session another tenant joined since
// the plan stays, by a call, a span or an import. A dry run passes the plan's foreign runs.
func (r *tenantRun) ownedSessions(ctx context.Context, q tdQuerier, sessions, foreign []string) ([]string, error) {
	rows, _ := q.Query(ctx, ownedSessionsSQL, r.project, r.tenant, sessions, foreign)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// candidateTracesSQL selects the traces that may be the tenant's: its trace summaries, the traces of its calls, and
// the traces that hold one of its spans. The last reads the project's spans once, with no lock. deleteTraces decides
// on each.
const candidateTracesSQL = `
	SELECT trace_id FROM traces WHERE project = $1 AND tenant = $2
	UNION SELECT DISTINCT trace_id FROM calls WHERE project = $1 AND tenant = $2 AND tenant <> '' AND trace_id <> ''
	UNION SELECT DISTINCT trace_id FROM spans WHERE project = $1 AND tenant = $2
	ORDER BY 1`

// callResultsSQL selects the ids of the eval results on the tenant's ledger rows, by attempt id or call id: two hash
// joins, read once, since eval_results has no index on call_id.
const callResultsSQL = `
	SELECT r.id::text FROM eval_results r JOIN calls c ON c.project = r.project AND c.id = r.call_id
		WHERE c.project = $1 AND c.tenant = $2 AND c.tenant <> '' AND r.project = $1
	UNION SELECT r.id::text FROM eval_results r JOIN calls c ON c.project = r.project AND c.call_id = r.call_id
		WHERE c.project = $1 AND c.tenant = $2 AND c.tenant <> '' AND r.project = $1
	ORDER BY 1`

// labelItemsSQL selects the label items on what a delete of tenant $2 may remove, with what each hangs on ("" for
// none): on its ledger rows (by attempt id or call id), on the candidate traces $3, on the candidate sessions $4
// themselves, and on the results of its runs $5, of the results on its ledger rows $6, and of the results on those
// sessions and traces. One scan of the project's label items, which have no index on those columns.
const labelItemsSQL = `
	WITH l AS MATERIALIZED (SELECT id, call_id, trace_id, session_id, result_id FROM eval_label_items WHERE project = $1),
	mine AS (SELECT id, call_id FROM calls WHERE project = $1 AND tenant = $2 AND tenant <> ''),
	res AS (SELECT id FROM eval_results WHERE project = $1 AND run_id = ANY($5::uuid[])
		UNION SELECT id FROM eval_results WHERE project = $1 AND session_id = ANY($4::text[])
		UNION SELECT id FROM eval_results WHERE project = $1 AND trace_id = ANY($3::text[])
		UNION SELECT unnest($6::uuid[])),
	hit AS (SELECT l.* FROM l JOIN mine ON l.call_id = mine.id
		UNION SELECT l.* FROM l JOIN mine ON l.call_id = mine.call_id
		UNION SELECT l.* FROM l WHERE l.trace_id = ANY($3::text[])
		UNION SELECT l.* FROM l WHERE l.session_id = ANY($4::text[]) AND l.call_id IS NULL AND l.trace_id IS NULL
			AND l.result_id IS NULL
		UNION SELECT l.* FROM l JOIN res ON l.result_id = res.id)
	SELECT id::text, coalesce(call_id::text, ''), coalesce(trace_id, ''), coalesce(session_id, ''), coalesce(result_id::text, '')
	FROM hit ORDER BY 1`

// otherTenantIn is the condition that a trace (the outer query's trace_id, as tid) holds a summary, span or call of
// a tenant other than $2 in project $1.
const otherTenantIn = `(EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.trace_id = tid AND t.tenant NOT IN ('', $2))
	OR EXISTS (SELECT 1 FROM spans s WHERE s.project = $1 AND s.trace_id = tid AND s.tenant NOT IN ('', $2))
	OR EXISTS (SELECT 1 FROM calls c WHERE c.project = $1 AND c.trace_id = tid AND c.tenant NOT IN ('', $2)))`

// splitTracesSQL answers, for each of traces $3, whether it holds a summary, span or call of a tenant other than $2 in
// project $1. Each trace's three lookups sit in one LATERAL subquery with LIMIT 1, which Postgres can only run per
// trace, by each table's trace index, never as one hashed scan of the table, however the project's tables grow.
const splitTracesSQL = `SELECT u.tid, x.hit IS NOT NULL FROM unnest($3::text[]) AS u(tid)
	LEFT JOIN LATERAL (
		SELECT 1 AS hit FROM traces t WHERE t.project = $1 AND t.trace_id = u.tid AND t.tenant NOT IN ('', $2)
		UNION ALL SELECT 1 FROM spans s WHERE s.project = $1 AND s.trace_id = u.tid AND s.tenant NOT IN ('', $2)
		UNION ALL SELECT 1 FROM calls c WHERE c.project = $1 AND c.trace_id = u.tid AND c.tenant NOT IN ('', $2)
		LIMIT 1) x ON true`

// splitTraces parts ids into the traces that are the tenant's alone (whole) and those that hold another tenant's
// summary, span or call too (mixed), reading through q.
func (r *tenantRun) splitTraces(ctx context.Context, q tdQuerier, ids []string) (whole, mixed []string, err error) {
	rows, _ := q.Query(ctx, splitTracesSQL, r.project, r.tenant, ids)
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

// deleteLabelItems deletes, in tx, the label items of ids (by the plan's labelIndex) and counts them in d.
func (r *tenantRun) deleteLabelItems(ctx context.Context, tx pgx.Tx, ids []string, d *core.TenantDeletion) error {
	if len(ids) == 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, `DELETE FROM eval_label_items WHERE project = $1 AND id = ANY($2::uuid[])`, r.project, ids)
	d.LabelItems += tag.RowsAffected()
	return err
}

// deleteTraces deletes the candidate traces that are the tenant's alone, whole, tenantTraceBatch a transaction, with
// the eval results and label items on them. Of a candidate that holds another tenant's summary, span or call, it
// deletes only the tenant's own spans (deleteOwnSpans). It takes the traces' capture locks before it decides, so a
// span written meanwhile, which takes the same lock, is either seen or waits until the batch ends.
func (r *tenantRun) deleteTraces(ctx context.Context, d *core.TenantDeletion) error {
	for batch := range slices.Chunk(r.p.traces, tenantTraceBatch) {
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
				if _, err := r.deleteResults(ctx, tx, `trace_id = ANY($2)`, d, whole); err != nil {
					return err
				}
				if err := r.deleteLabelItems(ctx, tx, r.p.labels.of(r.p.labels.byTrace, whole), d); err != nil {
					return err
				}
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

// deleteOwnSpans deletes the tenant's spans of traces that hold another tenant's too, with their text, media and the
// scores and comments on them, and marks those traces dirty. The caller holds the traces' capture locks.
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
			WHERE c.project = $1 AND c.trace_id = u.trace_id AND c.trace_id <> '' AND c.span_id = u.span_id`},
		{&d.Media, `DELETE FROM trace_media m USING unnest($2::text[], $3::text[]) AS u(trace_id, span_id)
			WHERE m.project = $1 AND m.trace_id = u.trace_id AND m.span_id = u.span_id`},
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

// deleteResults deletes, in tx, the eval results of the project that where selects ($1 is the project, args are $2
// on), with the scores on them (by result id) and the label items (by the plan's ids), counts them in d, and answers
// how many results went.
func (r *tenantRun) deleteResults(ctx context.Context, tx pgx.Tx, where string, d *core.TenantDeletion, args ...any) (int, error) {
	rows, _ := tx.Query(ctx, `DELETE FROM eval_results WHERE project = $1 AND `+where+` RETURNING id::text`,
		append([]any{r.project}, args...)...)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	d.EvalResults += int64(len(ids))
	tag, err := tx.Exec(ctx, `DELETE FROM eval_scores WHERE project = $1 AND result_id = ANY($2::uuid[])`, r.project, ids)
	if err != nil {
		return 0, err
	}
	d.Scores += tag.RowsAffected()
	return len(ids), r.deleteLabelItems(ctx, tx, r.p.labels.of(r.p.labels.byResult, ids), d)
}

// deleteCallResults deletes the eval results on the tenant's ledger rows that the plan read, tenantRowBatch a
// transaction, with the scores and label items on them, before the rows go.
func (r *tenantRun) deleteCallResults(ctx context.Context, d *core.TenantDeletion) error {
	for chunk := range slices.Chunk(r.p.results, tenantRowBatch) {
		if err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			_, err := r.deleteResults(ctx, tx, `id = ANY($2::uuid[])`, d, chunk)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// callsBatchSQL deletes the oldest $3 of the tenant's ledger rows: by id, from a list the time index reads, so no
// batch scans the rows of the batches after it, and the rows of a batch fall in few hours.
const callsBatchSQL = `DELETE FROM calls WHERE id = ANY(ARRAY(
		SELECT id FROM calls WHERE project = $1 AND tenant = $2 AND tenant <> '' ORDER BY started_at LIMIT $3))
	AND project = $1 AND tenant = $2
	RETURNING id::text, call_id::text, trace_id, started_at`

// deleteCalls deletes the tenant's ledger rows, tenantRowBatch a transaction, the oldest first, until none is left,
// and with each batch what hangs on those rows by id. It marks the hours the rows were summed in dirty
// (markHoursDirty) and the traces they were in, so rollups and summaries no longer count them.
func (r *tenantRun) deleteCalls(ctx context.Context, d *core.TenantDeletion) error {
	for {
		var n int
		err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			n = 0
			rows, _ := tx.Query(ctx, callsBatchSQL, r.project, r.tenant, tenantRowBatch)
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
	if err := r.deleteRowContent(ctx, tx, ids, d); err != nil {
		return err
	}
	projects := make([]string, len(hours))
	for i := range projects {
		projects[i] = r.project
	}
	if err := markHoursDirty(ctx, tx, projects, hours); err != nil {
		return err
	}
	return r.markTracesDirty(ctx, tx, traceIDs)
}

// markTracesDirty marks, in tx, the traces of traceIDs that are still there dirty, so their summaries are computed
// again without the tenant's ledger rows, which a summary takes its session and cost from: rows the delete removed,
// or kept rows whose trace link it cleared. deleteTraces has already removed the tenant's own traces, so these are
// another tenant's, or traces summed up since that step.
func (r *tenantRun) markTracesDirty(ctx context.Context, tx pgx.Tx, traceIDs []string) error {
	if len(traceIDs) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO traces_dirty (project, trace_id)
		SELECT DISTINCT $1::text COLLATE "C", u.t COLLATE "C" FROM unnest($2::text[]) AS u(t)
		WHERE EXISTS (SELECT 1 FROM traces x WHERE x.project = $1 AND x.trace_id = u.t)
			OR EXISTS (SELECT 1 FROM spans x WHERE x.project = $1 AND x.trace_id = u.t)
		ORDER BY 2 ON CONFLICT DO NOTHING`, r.project, traceIDs)
	return err
}

// deleteRowContent deletes, in tx, what hangs on ledger rows by their attempt and call ids: their captures (with the
// text search entries on them), call prefixes, verdicts, the scores on them and their label items (by the plan's ids).
func (r *tenantRun) deleteRowContent(ctx context.Context, tx pgx.Tx, ids []string, d *core.TenantDeletion) error {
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
	} {
		tag, err := tx.Exec(ctx, c.sql, r.project, ids)
		if err != nil {
			return err
		}
		*c.n += tag.RowsAffected()
	}
	return r.deleteLabelItems(ctx, tx, r.p.labels.of(r.p.labels.byCall, ids), d)
}

// usageCleared are the columns of a ledger row a keep usage delete clears, each with what it leaves (an SQL
// expression, which may read the column): every column that can hold the tenant's content or point at it. Every other
// column stays, since spend, budgets, quotas, capacity, the rollups, the usage sums and the ledger's list and sum reads
// need it: the time, project, tenant, operation, model, vendor, route and tier, outcome, tokens, cost and price, the
// caller and the run tag, and bobr's own ids and labels. docs/tenancy.md has the table of every column and why.
var usageCleared = []struct{ col, empty string }{
	{"session_id", "''"},     // the app's session: an end user's conversation
	{"trace_id", "''"},       // the trace the call was in, whose spans and text go
	{"parent_span_id", "''"}, // the caller's span in that trace
	{"entity", "''"},         // X-Bobr-Entity: the app's id of an end user or account
	{"unit_key", "''"},       // X-Bobr-Unit: the A/B unit, an end user's id
	{"external_id", "NULL"},  // the app's own id for a row it posted, or an exported span's trace and span ids
	{"error_message", "''"},  // the vendor's message, which can echo the request
	{"has_capture", "false"}, // the call's text, which goes
	{"usage_raw", "NULL"},    // the vendor's usage object as sent, or any object an app posted; no read sums it
	{"tenant_key_id", "''"},  // the tenant key the attempt went out with, which the delete removes, or an app's text
	// experiment and variant_forced: with its unit and outcomes gone, a kept call would count in its A/B arm as a unit
	// of its own with no outcome, and in the A/B planner's baseline too. The row leaves every A/B read, as it does when
	// it is deleted: no experiment, and marked as a call whose variant was not drawn, which no A/B read counts.
	{"experiment", "''"},
	{"variant_forced", "true"},
	// cache_hit_of: on a hit, the call id whose answer was served, which the cache stats read for the time saved; any
	// other text (an app's, on a row it posted) goes.
	{"cache_hit_of", `CASE WHEN cache_hit_of ~ '` + uuidPattern + `' THEN cache_hit_of ELSE '' END`},
	// facts: adapters' facts, or any an app posted. The usage sums read only whether bridge and declined are there, so
	// those keys stay, with no value.
	{"facts", factMarkers(core.FactBridge, core.FactDeclined)},
}

// factMarkers is the facts a kept row keeps: of keys, those it has, each with the value "".
func factMarkers(keys ...string) string {
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = `'` + k + `', CASE WHEN facts ? '` + k + `' THEN '""'::jsonb END`
	}
	return `jsonb_strip_nulls(jsonb_build_object(` + strings.Join(parts, ", ") + `))`
}

// usageSet is usageCleared as an UPDATE's SET list; usageContent is the condition that a row still holds content in
// one of those columns.
var usageSet, usageContent = func() (string, string) {
	set, cond := make([]string, len(usageCleared)), make([]string, len(usageCleared))
	for i, c := range usageCleared {
		set[i] = c.col + " = " + c.empty
		cond[i] = c.col + " IS DISTINCT FROM (" + c.empty + ")"
	}
	return strings.Join(set, ", "), strings.Join(cond, " OR ")
}()

// usageBatchSQL selects the next $5 of the tenant's ledger rows after the one at time $3 with id $4, in that order, by
// the tenant's time index: a keep usage run goes through every one of the tenant's rows once, so a rerun reaches the
// rows it cleared before, and what landed on them since, such as a queued capture.
const usageBatchSQL = `SELECT id::text, call_id::text, trace_id, started_at FROM calls
	WHERE project = $1 AND tenant = $2 AND tenant <> '' AND (started_at, id) > ($3, $4::uuid)
	ORDER BY started_at, id LIMIT $5`

// usageClearSQL clears the content columns of ledger rows $2 of project $1 that still hold content, so a rerun
// rewrites no row. The ids are a batch usageBatchSQL read in the same transaction, so they are the tenant's: a tenant
// condition here would only let Postgres read the tenant's whole index for each batch. calls has no trigger on
// UPDATE: no hour or trace is marked dirty.
var usageClearSQL = `UPDATE calls SET ` + usageSet + `
	WHERE project = $1 AND id = ANY($2::uuid[]) AND (` + usageContent + `)`

// usageContentLeftSQL counts the tenant's ledger rows that still hold content: rows written after keepCalls went past
// their time, and rows a capture landed on after keepCalls cleared them, such as one queued when the delete started.
// It reads every row of the tenant by its time index, and each row's captures by the captures primary key.
var usageContentLeftSQL = `SELECT count(*) FROM calls c WHERE c.project = $1 AND c.tenant = $2 AND c.tenant <> ''
	AND ((` + usageContent + `) OR EXISTS (SELECT 1 FROM captures k WHERE k.call_id IN (c.id, c.call_id) AND k.project = c.project))`

// keepCalls keeps the tenant's ledger rows as usage records, tenantRowBatch a transaction, the oldest first: with
// each batch it deletes what hangs on the rows, as deleteCalls does, and clears their content columns (usageCleared).
// It marks no hour dirty: the rows still count, so the rollups keep their totals. It marks the traces the rows were in
// dirty (markTracesDirty), as deleteCalls does: a trace another tenant holds took its session from them, and its
// summary, computed again, no longer finds them, since their trace link is cleared.
func (r *tenantRun) keepCalls(ctx context.Context, d *core.TenantDeletion) error {
	at, id := time.Time{}, "00000000-0000-0000-0000-000000000000"
	for {
		var n int
		var lastAt time.Time
		var lastID string
		err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			n = 0
			rows, _ := tx.Query(ctx, usageBatchSQL, r.project, r.tenant, at, id, tenantRowBatch)
			var rowIDs, ids, traceIDs []string
			seen := map[string]bool{}
			var rowID, callID, trace string
			var started time.Time
			if _, err := pgx.ForEachRow(rows, []any{&rowID, &callID, &trace, &started}, func() error {
				n++
				rowIDs, ids = append(rowIDs, rowID), append(ids, rowID)
				if !seen[callID] {
					seen[callID] = true
					ids = append(ids, callID)
				}
				if trace != "" {
					traceIDs = append(traceIDs, trace)
				}
				lastAt, lastID = started, rowID
				return nil
			}); err != nil {
				return err
			}
			if n == 0 {
				return nil
			}
			if err := r.deleteRowContent(ctx, tx, ids, d); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, usageClearSQL, r.project, rowIDs); err != nil {
				return err
			}
			d.KeptCalls += int64(n)
			return r.markTracesDirty(ctx, tx, traceIDs)
		})
		if err != nil {
			return err
		}
		if n < tenantRowBatch {
			return nil
		}
		at, id = lastAt, lastID
	}
}

// deleteSessions deletes, tenantSessionBatch sessions a transaction, the scores, comments and label items on the
// tenant's sessions themselves (those that name the session and no call, trace or result), and the eval results on
// those sessions, with the scores and label items on them, but never a result of a foreign run. Each batch first reads
// the foreign runs again and asks again which of its sessions are the tenant's (ownedSessions), so one another tenant
// joined since the plan stays, an import of another tenant's included.
func (r *tenantRun) deleteSessions(ctx context.Context, d *core.TenantDeletion) error {
	for batch := range slices.Chunk(r.p.sessions, tenantSessionBatch) {
		err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
			// The foreign runs as they are now: an import another tenant made since the plan counts too.
			foreign, err := r.foreignRuns(ctx, tx)
			if err != nil {
				return err
			}
			foreign = nonNil(foreign)
			owned, err := r.ownedSessions(ctx, tx, batch, foreign)
			if err != nil || len(owned) == 0 {
				return err
			}
			for _, c := range []struct {
				n   *int64
				sql string
			}{
				{&d.Scores, `DELETE FROM eval_scores WHERE project = $1 AND session_id = ANY($2)
					AND call_id IS NULL AND trace_id IS NULL AND result_id IS NULL`},
				{&d.Comments, `DELETE FROM trace_comments WHERE project = $1 AND session_id = ANY($2) AND session_id <> ''
					AND trace_id = ''`},
			} {
				tag, err := tx.Exec(ctx, c.sql, r.project, owned)
				if err != nil {
					return err
				}
				*c.n += tag.RowsAffected()
			}
			if err := r.deleteLabelItems(ctx, tx, r.p.labels.of(r.p.labels.bySession, owned), d); err != nil {
				return err
			}
			_, err = r.deleteResults(ctx, tx, `session_id = ANY($2) AND NOT (run_id = ANY($3::uuid[]))`, d, owned, foreign)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// runResultsBatchSQL selects, as deleteResults' where, $3 results of run $2: by id, from a list the run's index reads.
const runResultsBatchSQL = `id = ANY(ARRAY(SELECT id FROM eval_results WHERE project = $1 AND run_id = $2 LIMIT $3))`

// deleteEvalRuns deletes the runs of the plan, the deepest first so no run outlives its parent. Of each, its results go
// tenantRowBatch a transaction, with the scores and label items on them; the transaction that finds fewer left also
// deletes the run. A calibration that points at a deleted run keeps its numbers and loses the pointer.
func (r *tenantRun) deleteEvalRuns(ctx context.Context, d *core.TenantDeletion) error {
	for _, run := range r.p.runs {
		for done := false; !done; {
			err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
				n, err := r.deleteResults(ctx, tx, runResultsBatchSQL, d, run, tenantRowBatch)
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
		{func(d *core.TenantDeletion) *int64 { return &d.Outcomes }, `DELETE FROM ab_outcomes WHERE id = ANY(ARRAY(
			SELECT id FROM ab_outcomes WHERE project = $1 AND tenant = $2 LIMIT $3)) AND project = $1 AND tenant = $2`},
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

// batchJobsSQL selects the ids of project $1's batch jobs, in id order, by the jobs' project index.
const batchJobsSQL = `SELECT id::text FROM batch_jobs WHERE project = $1 ORDER BY id`

// batchRowSeqsSQL selects the sequence numbers of tenant $2's rows of batch job $1, in every state. batch_rows has no
// index on the tenant: it reads every row of the job by the primary key.
const batchRowSeqsSQL = `SELECT seq FROM batch_rows WHERE job_id = $1 AND tenant = $2 AND tenant <> '' ORDER BY seq`

// batchRowsLeftSQL counts the tenant's batch rows at the end of a run, before its last transaction: it reads the rows
// of the project's jobs by the jobs' project index and the rows' primary key.
const batchRowsLeftSQL = `SELECT count(*) FROM batch_jobs j JOIN batch_rows r ON r.job_id = j.id
	WHERE j.project = $1 AND r.tenant = $2 AND r.tenant <> ''`

// batchHeld is the condition that job (an SQL expression of its id) has a vendor batch that has not ended, submitted
// after oldest: one still running, cancelling, or abandoned. A billed answer of it can still come for any of the job's
// rows, a row escalated from it and since answered or queued included, and recording that answer reads the row's
// metadata (LateRows). It takes in more than the batches the late poller polls (lateChunkCond): a deadline, the stall
// guard or results that do not read end a running batch's rows a page at a time before they mark it abandoned, so a
// row can end while its batch still reads running. A tenant delete deletes no row of such a job, and takes the text
// of the tenant's rows that have ended at once (batchRowsTakeTextSQL).
func batchHeld(job, oldest string) string {
	return `EXISTS (SELECT 1 FROM batch_chunks c WHERE c.job_id = ` + job + ` AND c.lane = 'batch' AND c.vendor_batch_id <> ''
		AND c.ended_at IS NULL AND c.state IN ('running', 'canceling', 'abandoned') AND c.submitted_at > ` + oldest + `)`
}

// batchGoneStates are the states of the batch rows a tenant delete deletes, for the dry run's count: those that have
// ended, and those still queued, which it cancels first.
var batchGoneStates = append(slices.Clone(terminalRowStates), string(core.RowQueued))

// batchRowCanceled is the error message of a batch row a tenant delete canceled.
const batchRowCanceled = "the tenant's data was deleted"

// batchRowsCancelSQL cancels tenant $3's rows of job $1 among seqs $2 that are still queued, with message $4, as a
// job's cancel cancels its rows (MoveBatchJob), so the job never sends them, and counts them.
const batchRowsCancelSQL = `WITH canceled AS (
		UPDATE batch_rows SET state = 'canceled', error_kind = 'canceled', error_message = $4, updated_at = now()
		WHERE job_id = $1 AND seq = ANY($2) AND tenant = $3 AND tenant <> '' AND state = 'queued'
		RETURNING 1)
	SELECT count(*) FROM canceled`

// batchRowsTakeTextSQL takes the request and result of tenant $3's rows of job $1 among seqs $2 that are in a state
// of $4 (those that have ended, the ones batchRowsCancelSQL just canceled included), when the job has a vendor batch
// that has not ended, submitted after $5 (batchHeld): the rows stay until it ends, but a late answer needs only their
// metadata. It takes the bytes of each request it deletes off the job's bytes, as takeSensitiveText does: old reads
// each row's request as it was before the update, which RETURNING cannot see. A later run deletes the rest of the rows
// (batchRowsDeleteSQL), with no bytes left to take.
var batchRowsTakeTextSQL = `WITH old AS (
		SELECT seq, CASE WHEN request IS NOT NULL THEN bytes ELSE 0 END AS b FROM batch_rows
		WHERE job_id = $1 AND seq = ANY($2) AND tenant = $3 AND tenant <> '' AND state = ANY($4)
			AND (request IS NOT NULL OR result IS NOT NULL) AND ` + batchHeld("$1", "$5") + `
		FOR UPDATE),
	taken AS (
		UPDATE batch_rows r SET request = NULL, result = NULL FROM old WHERE r.job_id = $1 AND r.seq = old.seq
		RETURNING old.b)
	UPDATE batch_jobs SET bytes = greatest(bytes - (SELECT sum(b) FROM taken), 0) WHERE id = $1 AND (SELECT sum(b) FROM taken) > 0`

// batchRowsDeleteSQL deletes tenant $3's rows of job $1 among seqs $2 that are in a state of $4 (those that have
// ended, the ones batchRowsCancelSQL just canceled included), unless the job has a vendor batch that has not ended,
// submitted after $5 (batchHeld). It takes the bytes of each request it deletes off the job's bytes, as retention and
// takeSensitiveText do, and counts the rows. A row whose request a sensitive read or batchRowsTakeTextSQL already took
// counts no bytes.
var batchRowsDeleteSQL = `WITH gone AS (
		DELETE FROM batch_rows r WHERE r.job_id = $1 AND r.seq = ANY($2) AND r.tenant = $3 AND r.tenant <> '' AND r.state = ANY($4)
			AND NOT ` + batchHeld("$1", "$5") + `
		RETURNING CASE WHEN r.request IS NOT NULL THEN r.bytes ELSE 0 END AS b),
	freed AS (
		UPDATE batch_jobs SET bytes = greatest(bytes - (SELECT sum(b) FROM gone), 0) WHERE id = $1 AND (SELECT sum(b) FROM gone) > 0)
	SELECT count(*) FROM gone`

// deleteBatchRows goes through the project's batch jobs one at a time, and reads the keys of the tenant's rows of each,
// so it holds one job's keys at most. For each tenantRowBatch of them, in a transaction of its own under the job's row
// lock (lockJob, as the scheduler takes it before it moves a row), it cancels the rows still queued, so the job never
// sends them, and moves the job's counts from queued to canceled as a job's cancel does; then it deletes the rows that
// have ended, those just canceled included. A row still running stays: its vendor batch may still answer it. No row of
// a job with a vendor batch that has not ended goes (batchHeld), as far back as the late poller looks
// (core.BatchLateHorizon): of those that have ended, it takes the request and result at once (batchRowsTakeTextSQL),
// and a rerun after the batch ends deletes the rest. The rows that stay are counted in remaining.
func (r *tenantRun) deleteBatchRows(ctx context.Context, d *core.TenantDeletion) error {
	rows, _ := r.s.pool.Query(ctx, batchJobsSQL, r.project)
	jobs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, job := range jobs {
		rows, _ := r.s.pool.Query(ctx, batchRowSeqsSQL, job, r.tenant)
		seqs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		for batch := range slices.Chunk(seqs, tenantRowBatch) {
			if err := r.batch(ctx, d, func(tx pgx.Tx, d *core.TenantDeletion) error {
				return r.deleteJobRows(ctx, tx, job, batch, d)
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// deleteJobRows is one batch of deleteBatchRows: the tenant's rows of job among seqs, in tx.
func (r *tenantRun) deleteJobRows(ctx context.Context, tx pgx.Tx, job string, seqs []int64, d *core.TenantDeletion) error {
	if err := lockJob(ctx, tx, job); err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return nil // retention deleted the job since, and its rows with it
		}
		return err
	}
	var canceled int64
	if err := tx.QueryRow(ctx, batchRowsCancelSQL, job, seqs, r.tenant, batchRowCanceled).Scan(&canceled); err != nil {
		return err
	}
	if canceled > 0 {
		args := []any{job}
		counts := jsonAddExpr("counts", []jsonAdd{{[]string{string(core.RowQueued)}, -canceled},
			{[]string{string(core.RowCanceled)}, canceled}}, &args)
		if _, err := tx.Exec(ctx, `UPDATE batch_jobs SET counts = `+counts+` WHERE id = $1`, args...); err != nil {
			return err
		}
	}
	oldest := time.Now().Add(-core.BatchLateHorizon)
	if _, err := tx.Exec(ctx, batchRowsTakeTextSQL, job, seqs, r.tenant, terminalRowStates, oldest); err != nil {
		return err
	}
	return tx.QueryRow(ctx, batchRowsDeleteSQL, job, seqs, r.tenant, terminalRowStates, oldest).Scan(&d.BatchRows)
}

// The dry run's counts, one statement a kind over the plan, each the union of what the delete's steps remove of that
// kind, row by row, so it counts exactly what the delete then removes. Each part of a union is a join or an indexed
// lookup of its own. Arguments: @project, @tenant, @runs (the plan's runs), @foreign (its foreign runs), @sessions
// (its sessions, as ownedSessions decides), and @whole and @mixed (its traces as splitTraces parts them).
const (
	// tdCallsOf joins calls c of the tenant: its ledger rows.
	tdCallsOf = `c.project = @project AND c.tenant = @tenant AND c.tenant <> ''`
	// tdResultIDs selects the ids of the eval results the delete removes: those of its runs, sessions (but none of a
	// foreign run), whole traces and ledger rows (by attempt id or call id).
	tdResultIDs = `
		SELECT r.id FROM eval_results r WHERE r.project = @project AND r.run_id = ANY(@runs::uuid[])
		UNION SELECT r.id FROM eval_results r WHERE r.project = @project AND r.session_id = ANY(@sessions::text[])
			AND NOT (r.run_id = ANY(@foreign::uuid[]))
		UNION SELECT r.id FROM eval_results r WHERE r.project = @project AND r.trace_id = ANY(@whole::text[])
		UNION SELECT r.id FROM eval_results r JOIN calls c ON c.project = r.project AND c.id = r.call_id WHERE ` + tdCallsOf + `
		UNION SELECT r.id FROM eval_results r JOIN calls c ON c.project = r.project AND c.call_id = r.call_id WHERE ` + tdCallsOf
	// tdOwnSpans joins spans s of the tenant in its mixed traces: deleteOwnSpans'.
	tdOwnSpans = `s.project = @project AND s.trace_id = ANY(@mixed::text[]) AND s.tenant = @tenant`
)

// tdCounts are the dry run's count statements, by kind. Picks and tenant keys count what start deletes; batch rows the
// ones deleteBatchRows deletes (@batch_gone: ended, or queued and canceled first, in a job with no vendor batch that
// has not ended, submitted since @late_oldest); the cache's is counted apart, by purgeWhere.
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
	{func(d *core.TenantDeletion) *int64 { return &d.Media }, `SELECT count(*) FROM (
		SELECT m.id FROM trace_media m WHERE m.project = @project AND m.trace_id = ANY(@whole::text[])
		UNION SELECT m.id FROM trace_media m JOIN spans s ON m.project = s.project AND m.trace_id = s.trace_id
			AND m.span_id = s.span_id WHERE ` + tdOwnSpans + `) x`},
	{func(d *core.TenantDeletion) *int64 { return &d.PromptVersions }, `SELECT count(*) FROM prompt_archive WHERE project = @project AND tenant = @tenant`},
	{func(d *core.TenantDeletion) *int64 { return &d.ABArchive }, `SELECT count(*) FROM ab_archive_experiments WHERE project = @project AND tenant = @tenant`},
	{func(d *core.TenantDeletion) *int64 { return &d.TenantKeys }, `SELECT count(*) FROM tenant_keys WHERE project = @project AND tenant = @tenant`},
	{func(d *core.TenantDeletion) *int64 { return &d.Picks }, `SELECT count(*) FROM picks WHERE project = @project AND tenant = @tenant`},
	{func(d *core.TenantDeletion) *int64 { return &d.BatchRows }, `SELECT count(*) FROM batch_jobs j JOIN batch_rows r ON r.job_id = j.id
		WHERE j.project = @project AND r.tenant = @tenant AND r.tenant <> '' AND r.state = ANY(@batch_gone::text[])
			AND NOT ` + batchHeld("j.id", "@late_oldest")},
}

// count answers what a delete of the tenant would remove, taking no lock a delete takes, each read in a read-only
// transaction of its own (dryRead), so none holds its locks on these tables past one statement: the plan, its
// sessions as ownedSessions decides and its traces as deleteTraces parts them, a batch at a time as the delete asks,
// then one count a kind (tdCounts) and the cache entries a tenant purge selects.
func (r *tenantRun) count(ctx context.Context) (core.TenantDeletion, error) {
	var d core.TenantDeletion
	read := r.dryRead(ctx)
	var err error
	if r.p, err = r.plan(ctx, read); err != nil {
		return d, err
	}
	var owned, whole, mixed []string
	for batch := range slices.Chunk(r.p.sessions, tenantSessionBatch) {
		if err := read(func(q tdQuerier) error {
			o, err := r.ownedSessions(ctx, q, batch, r.p.foreign)
			owned = append(owned, o...)
			return err
		}); err != nil {
			return d, err
		}
	}
	for batch := range slices.Chunk(r.p.traces, tenantTraceBatch) {
		if err := read(func(q tdQuerier) error {
			w, m, err := r.splitTraces(ctx, q, batch)
			whole, mixed = append(whole, w...), append(mixed, m...)
			return err
		}); err != nil {
			return d, err
		}
	}
	args := pgx.NamedArgs{"project": r.project, "tenant": r.tenant, "runs": nonNil(r.p.runs), "foreign": r.p.foreign,
		"sessions": nonNil(owned), "whole": nonNil(whole), "mixed": nonNil(mixed), "batch_gone": batchGoneStates,
		"late_oldest": time.Now().Add(-core.BatchLateHorizon)}
	for _, c := range tdCounts {
		if err := read(func(q tdQuerier) error { return q.QueryRow(ctx, c.sql, args).Scan(c.n(&d)) }); err != nil {
			return d, err
		}
	}
	if r.keep == core.TenantKeepUsage {
		// The same rows, kept: everything that hangs on them is counted as it is without keep.
		d.KeptCalls, d.Calls = d.Calls, 0
	}
	_, where, wargs, err := purgeWhere(r.project, core.CachePurgeFilter{Tenant: r.tenant})
	if err != nil {
		return d, err
	}
	err = read(func(q tdQuerier) error {
		return q.QueryRow(ctx, `SELECT count(*) FROM response_cache WHERE `+where, wargs...).Scan(&d.CacheEntries)
	})
	return d, err
}

// sessionScoreIDs selects the ids of the scores DeleteSessionScores deletes, each part a lookup by an index or by id.
// $1 is the project, $2 the tenant, $3 the session, $4 the tenant's eval runs (evalRuns), $5 their results of the
// session, and $6 the foreign runs (foreignRuns). The parts:
//   - the scores on the session itself, when it is the tenant's: one of its calls or trace summaries carries it, and
//     nothing of another tenant does (noOtherTenantInSession, ownedSessions' rule);
//   - the scores on the tenant's calls that carry the session, by attempt id or call id;
//   - those on the session's traces (and their spans) that are the tenant's alone, as deleteTraces decides: its summary
//     or one of its calls in the session names the tenant, nothing in it names another, and no summary puts the trace
//     in another session;
//   - those of the session in the tenant's eval runs, and those on their results of the session.
var sessionScoreIDs = `
	WITH mine AS (SELECT c.id, c.call_id, c.trace_id FROM calls c
			WHERE c.project = $1 AND c.session_id = $3 AND c.session_id <> '' AND c.tenant = $2),
		own AS (SELECT (EXISTS (SELECT 1 FROM mine)
				OR EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.session_id = $3 AND t.session_id <> '' AND t.tenant = $2))
			AND ` + noOtherTenantInSession("$3", "$6") + ` AS own),
		mytraces AS (SELECT m.tid FROM (
				SELECT t.trace_id AS tid FROM traces t WHERE t.project = $1 AND t.session_id = $3 AND t.session_id <> '' AND t.tenant = $2
				UNION SELECT trace_id FROM mine WHERE trace_id <> '') AS m
			WHERE NOT EXISTS (SELECT 1 FROM traces t WHERE t.project = $1 AND t.trace_id = m.tid AND t.session_id NOT IN ('', $3))
				AND NOT ` + otherTenantIn + `)
	SELECT e.id FROM eval_scores e WHERE e.project = $1 AND e.session_id = $3 AND e.call_id IS NULL AND e.trace_id IS NULL
		AND e.result_id IS NULL AND (SELECT own FROM own)
	UNION SELECT e.id FROM mine JOIN eval_scores e ON e.project = $1 AND e.call_id = mine.call_id
	UNION SELECT e.id FROM mine JOIN eval_scores e ON e.project = $1 AND e.call_id = mine.id
	UNION SELECT e.id FROM mytraces JOIN eval_scores e ON e.project = $1 AND e.trace_id = mytraces.tid
	UNION SELECT e.id FROM eval_scores e WHERE e.project = $1 AND e.session_id = $3 AND e.run_id = ANY($4::uuid[])
	UNION SELECT e.id FROM eval_scores e WHERE e.project = $1 AND e.result_id = ANY($5::uuid[])`

// DeleteSessionScores deletes the scores of one session of the tenant (sessionScoreIDs), and the session's results in
// the tenant's eval runs (evalRuns: an import tagged with the tenant, and the runs made from it), whose output holds
// the session's text, with the label items on them. All of it goes in one transaction: a session's rows are few, and
// each is found by an index or by id. It writes one tenant_deletion change named by the tenant, with the session and
// the counts. A dry run counts the same ids, and only reads.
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
	// targets reads the tenant's runs, their results of the session and the foreign runs, and answers sessionScoreIDs'
	// arguments and those results.
	targets := func(tx pgx.Tx) (args []any, results []string, err error) {
		runs, err := r.evalRuns(ctx, tx)
		if err != nil {
			return nil, nil, err
		}
		foreign, err := r.foreignRuns(ctx, tx)
		if err != nil {
			return nil, nil, err
		}
		if len(runs) > 0 {
			rows, _ := tx.Query(ctx, `SELECT id::text FROM eval_results WHERE project = $1 AND session_id = $2 AND run_id = ANY($3::uuid[])`,
				project, session, runs)
			if results, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
				return nil, nil, err
			}
		}
		results = nonNil(results)
		return []any{project, tenant, session, nonNil(runs), results, nonNil(foreign)}, results, nil
	}
	const labelItems = `eval_label_items WHERE project = $1 AND result_id = ANY($2::uuid[])`
	if dryRun {
		err := s.readOnly(ctx, func(tx pgx.Tx) error {
			args, results, err := targets(tx)
			if err != nil {
				return err
			}
			res.Counts.EvalResults = int64(len(results))
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM (`+sessionScoreIDs+`) x`, args...).Scan(&res.Counts.Scores); err != nil {
				return err
			}
			if len(results) == 0 {
				return nil
			}
			return tx.QueryRow(ctx, `SELECT count(*) FROM `+labelItems, project, results).Scan(&res.Counts.LabelItems)
		})
		return res, err
	}
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		args, results, err := targets(tx)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM eval_scores WHERE project = $1 AND id = ANY(ARRAY(`+sessionScoreIDs+`))`, args...)
		if err != nil {
			return err
		}
		res.Counts.Scores = tag.RowsAffected()
		if len(results) > 0 {
			for _, c := range []struct {
				n   *int64
				sql string
			}{
				{&res.Counts.LabelItems, `DELETE FROM ` + labelItems},
				{&res.Counts.EvalResults, `DELETE FROM eval_results WHERE project = $1 AND id = ANY($2::uuid[])`},
			} {
				tag, err := tx.Exec(ctx, c.sql, project, results)
				if err != nil {
					return err
				}
				*c.n = tag.RowsAffected()
			}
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
