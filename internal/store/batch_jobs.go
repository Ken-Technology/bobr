// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Batch jobs: the batch_jobs and batch_events tables. Every query pins the project; a job of another
// project is not found. Rows are in batch_rows.go.

// jobColumns is what scanJob reads, in its order.
const jobColumns = `id::text, project, operation, state, source, spec, open, sensitive, created_by, created_by_kind,
	deadline_at, counts, totals, bytes, cancel_reason, created_at, started_at, ended_at, results_expire_at`

// scanJob reads one jobColumns row: counts into Counts, totals into the cost fields and ByLane (never nil),
// SavingsUSD (in total and per lane) as SyncEquivalentUSD - CostUSD, every time in UTC.
func scanJob(row pgx.Row) (*core.BatchJob, error) {
	var j core.BatchJob
	var state string
	var spec, counts, totals []byte
	if err := row.Scan(&j.ID, &j.Project, &j.Operation, &state, &j.Source, &spec, &j.Open, &j.Sensitive, &j.CreatedBy,
		&j.CreatedByKind, &j.DeadlineAt, &counts, &totals, &j.Bytes, &j.CancelReason, &j.CreatedAt, &j.StartedAt,
		&j.EndedAt, &j.ResultsExpireAt); err != nil {
		return nil, err
	}
	j.State = core.BatchJobState(state)
	if err := json.Unmarshal(spec, &j.Spec); err != nil {
		return nil, fmt.Errorf("batch job %s: spec: %w", j.ID, err)
	}
	if err := json.Unmarshal(counts, &j.Counts); err != nil {
		return nil, fmt.Errorf("batch job %s: counts: %w", j.ID, err)
	}
	var t core.BatchTotals
	if err := json.Unmarshal(totals, &t); err != nil {
		return nil, fmt.Errorf("batch job %s: totals: %w", j.ID, err)
	}
	j.ByLane = t.ByLane
	if j.ByLane == nil {
		j.ByLane = map[string]core.LaneTotals{}
	}
	// Each figure rounded to 9 decimals, as a ledger cost is: the sums of the attempts' costs drift below that.
	for name, lt := range j.ByLane {
		lt.CostUSD, lt.SyncEquivalentUSD, lt.SupersededUSD = round9(lt.CostUSD), round9(lt.SyncEquivalentUSD), round9(lt.SupersededUSD)
		lt.SavingsUSD = round9(lt.SyncEquivalentUSD - lt.CostUSD)
		j.ByLane[name] = lt
	}
	j.CostUSD, j.SyncEquivalentUSD, j.SupersededUSD = round9(t.CostUSD), round9(t.SyncEquivalentUSD), round9(t.SupersededUSD)
	j.SavingsUSD = round9(j.SyncEquivalentUSD - j.CostUSD)
	j.CreatedAt = j.CreatedAt.UTC()
	for _, p := range []**time.Time{&j.DeadlineAt, &j.StartedAt, &j.EndedAt, &j.ResultsExpireAt} {
		if *p != nil {
			u := (*p).UTC()
			*p = &u
		}
	}
	return &j, nil
}

// round9 is usd rounded to 9 decimal places, as the call pipeline rounds a cost.
func round9(usd float64) float64 { return roundTo(usd, 1e9) }

// isUUID reports whether s is a UUID in its text form: 36 characters, hyphens at 8, 13, 18 and 23, hex
// elsewhere. A path id that is not one would make Postgres refuse the query, so it is not found instead.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
				return false
			}
		}
	}
	return true
}

// jobNotFound is the error of a job the project does not hold.
func jobNotFound(jobID string) error {
	return core.Errorf(core.ErrNotFound, "batch job %s does not exist", jobID)
}

// rowQuerier is what both the pool and a transaction answer.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// getJob reads one job of project.
func getJob(ctx context.Context, q rowQuerier, project, jobID string) (*core.BatchJob, error) {
	if !isUUID(jobID) {
		return nil, jobNotFound(jobID)
	}
	j, err := scanJob(q.QueryRow(ctx, `SELECT `+jobColumns+` FROM batch_jobs WHERE project = $1 AND id = $2`, project, jobID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, jobNotFound(jobID)
	}
	return j, err
}

func (s *PG) GetBatchJob(ctx context.Context, project, jobID string) (*core.BatchJob, error) {
	return getJob(ctx, s.pool, project, jobID)
}

func (s *PG) GetBatchJobByKey(ctx context.Context, project, createdByKind, createdBy, idempotencyKey string) (*core.BatchJob, error) {
	return getJobByKey(ctx, s.pool, project, createdByKind, createdBy, idempotencyKey)
}

func getJobByKey(ctx context.Context, q rowQuerier, project, createdByKind, createdBy, idempotencyKey string) (*core.BatchJob, error) {
	if idempotencyKey == "" {
		return nil, core.Errorf(core.ErrNotFound, "no batch job has an empty idempotency key")
	}
	j, err := scanJob(q.QueryRow(ctx, `SELECT `+jobColumns+` FROM batch_jobs
		WHERE project = $1 AND created_by_kind = $2 AND created_by = $3 AND idempotency_key = $4`,
		project, createdByKind, createdBy, idempotencyKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, core.Errorf(core.ErrNotFound, "no batch job of this creator has that idempotency key")
	}
	return j, err
}

func (s *PG) CreateBatchJob(ctx context.Context, job core.BatchJob, idempotencyKey string, rows []core.BatchRow, caps core.BatchCaps) (*core.BatchJob, bool, error) {
	if !isUUID(job.ID) {
		return nil, false, core.Errorf(core.ErrInvalid, "batch job id %q is not a UUID", job.ID)
	}
	spec, err := json.Marshal(job.Spec)
	if err != nil {
		return nil, false, err
	}
	var out *core.BatchJob
	existing := false
	err = s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if err := lockBatchCaps(ctx, tx, job.Project); err != nil {
			return err
		}
		if idempotencyKey != "" {
			// A repeat is answered before the caps: no cap it already counts in refuses it.
			j, err := getJobByKey(ctx, tx, job.Project, job.CreatedByKind, job.CreatedBy, idempotencyKey)
			if err == nil {
				out, existing = j, true
				return nil
			}
			if !errors.Is(err, core.ErrNotFound) {
				return err
			}
		}
		if caps.MaxRunningJobs > 0 {
			var active int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM batch_jobs WHERE project = $1 AND state IN ('draft', 'running')`,
				job.Project).Scan(&active); err != nil {
				return err
			}
			if active >= caps.MaxRunningJobs {
				return core.Errorf(core.ErrConflict,
					"project %s has %d batch jobs in draft or running, the most batch.max_running_jobs allows", job.Project, active)
			}
		}
		var id string
		err := tx.QueryRow(ctx, `INSERT INTO batch_jobs (id, project, operation, state, source, spec, open, sensitive,
				created_by, created_by_kind, idempotency_key)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (project, created_by_kind, created_by, idempotency_key) WHERE idempotency_key <> '' DO NOTHING
			RETURNING id::text`,
			job.ID, job.Project, job.Operation, string(job.State), job.Source, spec, job.Open, job.Sensitive,
			job.CreatedBy, job.CreatedByKind, idempotencyKey).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			// The key is taken: answer the job that holds it and insert nothing.
			existing = true
			out, err = getJobByKey(ctx, tx, job.Project, job.CreatedByKind, job.CreatedBy, idempotencyKey)
			return err
		}
		if err != nil {
			return pgError(err, "", "batch job "+job.ID+" already exists")
		}
		if len(rows) > 0 {
			if _, _, err := insertRows(ctx, tx, job.Project, id, rows, core.BatchMaxJobRows, core.BatchMaxJobBytes, caps.MaxStoredBytes); err != nil {
				return err
			}
		}
		out, err = getJob(ctx, tx, job.Project, id)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return out, existing, nil
}

func (s *PG) ListBatchJobs(ctx context.Context, project string, f core.JobFilter) ([]core.BatchJob, string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	where := []string{"project = $1"}
	args := []any{project}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.State != "" {
		add("state = $%d", string(f.State))
	}
	if f.Operation != "" {
		add("operation = $%d", f.Operation)
	}
	if f.CreatedBy != "" || f.CreatedByKind != "" {
		add("created_by = $%d", f.CreatedBy)
		add("created_by_kind = $%d", f.CreatedByKind)
	}
	if f.Cursor != "" {
		if !isUUID(f.Cursor) {
			return nil, "", core.Errorf(core.ErrInvalid, "cursor must be a cursor from next_cursor")
		}
		add("id < $%d", f.Cursor)
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(ctx, `SELECT `+jobColumns+` FROM batch_jobs WHERE `+strings.Join(where, " AND ")+
		fmt.Sprintf(` ORDER BY id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []core.BatchJob{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, *j)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *PG) MoveBatchJob(ctx context.Context, project, jobID string, from, to core.BatchJobState, m core.JobMove) (*core.BatchJob, error) {
	if !isUUID(jobID) {
		return nil, jobNotFound(jobID)
	}
	sets := []string{"state = $4"}
	args := []any{project, jobID, string(from), string(to)}
	set := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if m.Open != nil {
		set("open", *m.Open)
	} else if to == core.JobCanceling || to == core.JobCanceled {
		set("open", false) // a cancelled job takes no rows
	}
	if m.StartedAt != nil {
		set("started_at", *m.StartedAt)
	}
	if m.EndedAt != nil {
		set("ended_at", *m.EndedAt)
	}
	if m.DeadlineAt != nil {
		set("deadline_at", *m.DeadlineAt)
	}
	if m.NextTickAt != nil {
		set("next_tick_at", *m.NextTickAt)
	}
	if m.ResultsExpireAt != nil {
		set("results_expire_at", *m.ResultsExpireAt)
	}
	if m.CancelReason != nil {
		set("cancel_reason", *m.CancelReason)
	}
	if m.DropText {
		sets = append(sets, "bytes = 0")
	}
	var out *core.BatchJob
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `UPDATE batch_jobs SET `+strings.Join(sets, ", ")+
			` WHERE project = $1 AND id = $2 AND state = $3 RETURNING id::text`, args...).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			j, err := getJob(ctx, tx, project, jobID)
			if err != nil {
				return err
			}
			return core.Errorf(core.ErrConflict, "batch job %s is %s, not %s", jobID, j.State, from)
		}
		if err != nil {
			return err
		}
		if m.CancelRows {
			tag, err := tx.Exec(ctx, `UPDATE batch_rows SET state = 'canceled', error_kind = 'canceled',
					error_message = 'the job was canceled', updated_at = now()
				WHERE job_id = $1 AND state IN ('queued', 'running')`, jobID)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE batch_jobs SET counts = jsonb_set(jsonb_set(jsonb_set(counts,
					'{canceled}', to_jsonb(coalesce((counts->>'canceled')::bigint, 0) + $2)),
					'{queued}', '0'), '{running}', '0')
				WHERE id = $1`, jobID, tag.RowsAffected()); err != nil {
				return err
			}
		}
		if m.DropText {
			if _, err := tx.Exec(ctx, `UPDATE batch_rows SET request = NULL WHERE job_id = $1 AND request IS NOT NULL`, jobID); err != nil {
				return err
			}
		}
		out, err = getJob(ctx, tx, project, jobID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PG) AddBatchEvent(ctx context.Context, e core.BatchEvent) error {
	if !isUUID(e.JobID) {
		return jobNotFound(e.JobID)
	}
	var chunk, at any
	if e.ChunkID != "" {
		chunk = e.ChunkID
	}
	if !e.At.IsZero() {
		at = e.At
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO batch_events (job_id, at, kind, chunk_id, rows, detail, node)
			SELECT id, coalesce($2::timestamptz, now()), $3, $4::uuid, $5, $6::jsonb, $7 FROM batch_jobs WHERE id = $1`,
			e.JobID, at, e.Kind, chunk, e.Rows, jsonArg(e.Detail), e.Node)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return jobNotFound(e.JobID)
		}
		return nil
	})
}

func (s *PG) ListBatchEvents(ctx context.Context, project, jobID string) ([]core.BatchEvent, error) {
	return s.batchEvents(ctx, project, jobID, 0)
}

// batchEvents answers the job's events in id order, at most limit of them when limit is above 0.
func (s *PG) batchEvents(ctx context.Context, project, jobID string, limit int) ([]core.BatchEvent, error) {
	if !isUUID(jobID) {
		return []core.BatchEvent{}, nil
	}
	q := `SELECT e.id, e.job_id::text, e.at, e.kind, coalesce(e.chunk_id::text, ''), e.rows, e.detail, e.node
		FROM batch_events e JOIN batch_jobs j ON j.id = e.job_id
		WHERE j.project = $1 AND e.job_id = $2 ORDER BY e.id`
	args := []any{project, jobID}
	if limit > 0 {
		q += ` LIMIT $3`
		args = append(args, limit)
	}
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.BatchEvent{}
	for rows.Next() {
		var e core.BatchEvent
		var detail []byte
		if err := rows.Scan(&e.ID, &e.JobID, &e.At, &e.Kind, &e.ChunkID, &e.Rows, &detail, &e.Node); err != nil {
			return nil, err
		}
		e.At = e.At.UTC()
		if len(detail) > 0 {
			e.Detail = detail
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// lockBatchCaps takes the project's batch cap lock until tx ends, so the creates and adds of one project check
// batch.max_running_jobs and batch.max_stored_bytes and write one at a time. It is taken before any job's row lock.
func lockBatchCaps(ctx context.Context, tx pgx.Tx, project string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('bobr.batch_caps'), hashtext($1))", project)
	return err
}

func (s *PG) BatchUsage(ctx context.Context, project string) (int, int64, error) {
	var active int
	var stored int64
	err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state IN ('draft', 'running')), coalesce(sum(bytes), 0)::bigint
		FROM batch_jobs WHERE project = $1`, project).Scan(&active, &stored)
	return active, stored, err
}
