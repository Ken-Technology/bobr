// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Batch files: the batch_files table, the OpenAI input files over draft jobs, and the job reads and writes
// the OpenAI batch routes need. Every query pins the project.

// fileColumns is what scanFile reads, in its order.
const fileColumns = `id, project, created_by, created_by_kind, purpose, filename, bytes, coalesce(job_id::text, ''),
	created_at, expires_at`

func scanFile(row pgx.Row) (*core.BatchFileRow, error) {
	var f core.BatchFileRow
	var expires *time.Time
	if err := row.Scan(&f.ID, &f.Project, &f.CreatedBy, &f.CreatedByKind, &f.Purpose, &f.Filename, &f.Bytes, &f.JobID,
		&f.CreatedAt, &expires); err != nil {
		return nil, err
	}
	f.CreatedAt = f.CreatedAt.UTC()
	if expires != nil {
		f.ExpiresAt = expires.UTC()
	}
	return &f, nil
}

func fileNotFound(id string) error {
	return core.Errorf(core.ErrNotFound, "file %s does not exist", id)
}

func (s *PG) PutBatchFile(ctx context.Context, f core.BatchFileRow) error {
	var job, expires any
	if f.JobID != "" {
		if !isUUID(f.JobID) {
			return core.Errorf(core.ErrInvalid, "batch job id %q is not a UUID", f.JobID)
		}
		job = f.JobID
	}
	if !f.ExpiresAt.IsZero() {
		expires = f.ExpiresAt
	}
	var created any
	if !f.CreatedAt.IsZero() {
		created = f.CreatedAt
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO batch_files (id, project, created_by, created_by_kind, purpose, filename, bytes,
				job_id, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8::uuid, coalesce($9::timestamptz, now()), $10)`,
			f.ID, f.Project, f.CreatedBy, f.CreatedByKind, f.Purpose, f.Filename, f.Bytes, job, created, expires)
		return pgError(err, "", "file "+f.ID+" already exists")
	})
}

func (s *PG) GetBatchFile(ctx context.Context, project, id string) (*core.BatchFileRow, error) {
	f, err := scanFile(s.pool.QueryRow(ctx, `SELECT `+fileColumns+` FROM batch_files WHERE project = $1 AND id = $2`, project, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fileNotFound(id)
	}
	return f, err
}

func (s *PG) BatchFileByJob(ctx context.Context, project, jobID string) (*core.BatchFileRow, error) {
	if !isUUID(jobID) {
		return nil, core.Errorf(core.ErrNotFound, "no file names batch job %s", jobID)
	}
	f, err := scanFile(s.pool.QueryRow(ctx, `SELECT `+fileColumns+` FROM batch_files WHERE project = $1 AND job_id = $2
		ORDER BY created_at DESC, id LIMIT 1`, project, jobID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, core.Errorf(core.ErrNotFound, "no file names batch job %s", jobID)
	}
	return f, err
}

func (s *PG) DeleteBatchFile(ctx context.Context, project, id string) error {
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM batch_files WHERE project = $1 AND id = $2`, project, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fileNotFound(id)
		}
		return nil
	})
}

// lockDraft locks the row of a job of project and answers ErrNotFound when there is none, ErrConflict when it
// is not a draft.
func lockDraft(ctx context.Context, tx pgx.Tx, project, jobID string) error {
	if !isUUID(jobID) {
		return jobNotFound(jobID)
	}
	var state string
	err := tx.QueryRow(ctx, `SELECT state FROM batch_jobs WHERE project = $1 AND id = $2 FOR UPDATE`, project, jobID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return jobNotFound(jobID)
	}
	if err != nil {
		return err
	}
	if core.BatchJobState(state) != core.JobDraft {
		return core.Errorf(core.ErrConflict, "batch job %s is %s, not a draft", jobID, state)
	}
	return nil
}

func (s *PG) DeleteDraftJob(ctx context.Context, project, jobID string) error {
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if err := lockDraft(ctx, tx, project, jobID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM batch_files WHERE project = $1 AND job_id = $2`, project, jobID); err != nil {
			return err
		}
		// Rows, chunks and events go with the job (ON DELETE CASCADE).
		_, err := tx.Exec(ctx, `DELETE FROM batch_jobs WHERE project = $1 AND id = $2`, project, jobID)
		return err
	})
}

func (s *PG) UpdateDraftJob(ctx context.Context, project string, read, job core.BatchJob) error {
	spec, err := json.Marshal(job.Spec)
	if err != nil {
		return err
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if err := lockDraft(ctx, tx, project, job.ID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE batch_jobs SET operation = $3, spec = $4, deadline_at = $5, sensitive = $6
			WHERE project = $1 AND id = $2 AND state = 'draft' AND operation = $7 AND deadline_at IS NOT DISTINCT FROM $8`,
			project, job.ID, job.Operation, spec, job.DeadlineAt, job.Sensitive, read.Operation, read.DeadlineAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return core.Errorf(core.ErrConflict, "batch job %s was changed by another write since it was read", job.ID)
		}
		if job.Sensitive {
			if _, err := tx.Exec(ctx, `UPDATE batch_rows SET sensitive = true WHERE job_id = $1 AND NOT sensitive`, job.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// defaultOpenAIJobs is the page ListOpenAIJobs answers when its limit is 0 or less: OpenAI's default.
const defaultOpenAIJobs = 20

func (s *PG) ListOpenAIJobs(ctx context.Context, project, createdBy, createdByKind, after string, limit int) ([]core.OpenAIJob, error) {
	if limit <= 0 {
		limit = defaultOpenAIJobs
	}
	// The file and the expired flag are BatchFileByJob's and JobHasExpiredRows's queries, per listed job.
	q := `SELECT ` + jobColumns + `,
			coalesce((SELECT f.id FROM batch_files f WHERE f.project = j.project AND f.job_id = j.id
				ORDER BY f.created_at DESC, f.id LIMIT 1), ''),
			j.state = 'completed' AND EXISTS (SELECT 1 FROM batch_rows r
				WHERE r.job_id = j.id AND r.state = 'failed' AND r.error_kind = 'expired')
		FROM batch_jobs j
		WHERE project = $1 AND source = 'openai' AND state <> 'draft'
			AND ($2 = '' AND $3 = '' OR created_by = $2 AND created_by_kind = $3)
			AND ($4::uuid IS NULL OR id < $4::uuid)
		ORDER BY id DESC LIMIT $5`
	var cursor any
	if after != "" {
		if !isUUID(after) {
			return nil, core.Errorf(core.ErrInvalid, "after must be a batch id")
		}
		cursor = after
	}
	rows, err := s.pool.Query(ctx, q, project, createdBy, createdByKind, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.OpenAIJob{}
	for rows.Next() {
		var o core.OpenAIJob
		j, err := scanJob(extraScan{rows, []any{&o.InputFileID, &o.Expired}})
		if err != nil {
			return nil, err
		}
		o.Job = *j
		out = append(out, o)
	}
	return out, rows.Err()
}

// extraScan is a row whose Scan fills extra after the destinations it is given: the columns a query adds after
// jobColumns.
type extraScan struct {
	pgx.Row
	extra []any
}

func (e extraScan) Scan(dest ...any) error { return e.Row.Scan(append(dest, e.extra...)...) }

func (s *PG) JobHasExpiredRows(ctx context.Context, project, jobID string) (bool, error) {
	if !isUUID(jobID) {
		return false, nil
	}
	var found bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM batch_rows r JOIN batch_jobs j ON j.id = r.job_id
		WHERE j.project = $1 AND r.job_id = $2 AND r.state = 'failed' AND r.error_kind = 'expired')`,
		project, jobID).Scan(&found)
	return found, err
}
