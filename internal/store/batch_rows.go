// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Batch rows: the batch_rows table. Row text arrives sealed; this file never opens it.

func (s *PG) AddBatchRows(ctx context.Context, project, jobID string, rows []core.BatchRow, maxRows, maxBytes int64, caps core.BatchCaps) (int, int, error) {
	if !isUUID(jobID) {
		return 0, 0, jobNotFound(jobID)
	}
	var added, skipped int
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if err := lockBatchCaps(ctx, tx, project); err != nil {
			return err
		}
		var err error
		added, skipped, err = insertRows(ctx, tx, project, jobID, rows, maxRows, maxBytes, caps.MaxStoredBytes)
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	return added, skipped, nil
}

// insertRows adds rows to a job that takes rows, under the job's row lock: a custom id already in the job
// or earlier in rows is skipped, the rest get the next sequence numbers and state queued, and the job's
// counts and bytes grow by them. Rows kept that would pass maxStored bytes across the project (0 checks
// nothing), or maxRows rows or maxBytes bytes in the job, store nothing. The caller holds lockBatchCaps.
func insertRows(ctx context.Context, tx pgx.Tx, project, jobID string, rows []core.BatchRow, maxRows, maxBytes, maxStored int64) (int, int, error) {
	var state string
	var open bool
	var countsRaw []byte
	var bytes int64
	err := tx.QueryRow(ctx, `SELECT state, open, counts, bytes FROM batch_jobs WHERE project = $1 AND id = $2 FOR UPDATE`,
		project, jobID).Scan(&state, &open, &countsRaw, &bytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, jobNotFound(jobID)
	}
	if err != nil {
		return 0, 0, err
	}
	switch core.BatchJobState(state) {
	case core.JobDraft:
	case core.JobRunning:
		if !open {
			return 0, 0, core.Errorf(core.ErrConflict, "batch job %s takes no more rows: it is closed", jobID)
		}
	default:
		return 0, 0, core.Errorf(core.ErrConflict, "batch job %s takes no more rows: it is %s", jobID, state)
	}
	var counts core.RowCounts
	if err := json.Unmarshal(countsRaw, &counts); err != nil {
		return 0, 0, err
	}

	// A custom id repeated in the request: the first wins.
	seen := make(map[string]bool, len(rows))
	keep := make([]core.BatchRow, 0, len(rows))
	for _, r := range rows {
		if !seen[r.CustomID] {
			seen[r.CustomID] = true
			keep = append(keep, r)
		}
	}
	// A custom id already in the job.
	if len(keep) > 0 {
		ids := make([]string, len(keep))
		for i, r := range keep {
			ids[i] = r.CustomID
		}
		taken := map[string]bool{}
		existing, err := tx.Query(ctx, `SELECT custom_id FROM batch_rows WHERE job_id = $1 AND custom_id = ANY($2)`, jobID, ids)
		if err != nil {
			return 0, 0, err
		}
		for existing.Next() {
			var id string
			if err := existing.Scan(&id); err != nil {
				existing.Close()
				return 0, 0, err
			}
			taken[id] = true
		}
		existing.Close()
		if err := existing.Err(); err != nil {
			return 0, 0, err
		}
		keep = slices.DeleteFunc(keep, func(r core.BatchRow) bool { return taken[r.CustomID] })
	}
	skipped := len(rows) - len(keep)

	var addBytes int64
	for _, r := range keep {
		addBytes += r.Bytes
	}
	if maxStored > 0 && len(keep) > 0 {
		var stored int64
		if err := tx.QueryRow(ctx, `SELECT coalesce(sum(bytes), 0)::bigint FROM batch_jobs WHERE project = $1`, project).Scan(&stored); err != nil {
			return 0, 0, err
		}
		if stored+addBytes > maxStored {
			return 0, 0, core.Errorf(core.ErrConflict,
				"project %s stores %d bytes of batch row text; these rows would pass batch.max_stored_bytes (%d)",
				project, stored, maxStored)
		}
	}
	if total, size := counts.Total+int64(len(keep)), bytes+addBytes; total > maxRows || size > maxBytes {
		return 0, 0, core.Errorf(core.ErrInvalid,
			"a job holds at most %d rows and %d bytes of request text; this add would make %d rows and %d bytes",
			maxRows, maxBytes, total, size)
	}
	if len(keep) == 0 {
		return 0, skipped, nil
	}

	seq := counts.Total
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"batch_rows"},
		[]string{"job_id", "seq", "id", "custom_id", "state", "tenant", "entity", "unit", "privacy", "est_input_tokens", "bytes",
			"sensitive", "request"},
		pgx.CopyFromSlice(len(keep), func(i int) ([]any, error) {
			r := keep[i]
			return []any{jobID, seq + int64(i), r.ID, r.CustomID, string(core.RowQueued), r.Tenant, r.Entity, r.Unit, r.Privacy,
				int32(r.EstInputTokens), r.Bytes, r.Sensitive, r.Request}, nil
		}))
	if err != nil {
		return 0, 0, pgError(err, "", "a row of batch job "+jobID+" already has that custom_id or id")
	}
	if _, err := tx.Exec(ctx, `UPDATE batch_jobs SET
			counts = jsonb_set(jsonb_set(counts,
				'{total}', to_jsonb(coalesce((counts->>'total')::bigint, 0) + $3)),
				'{queued}', to_jsonb(coalesce((counts->>'queued')::bigint, 0) + $3)),
			bytes = bytes + $4
		WHERE project = $1 AND id = $2`, project, jobID, int64(len(keep)), addBytes); err != nil {
		return 0, 0, err
	}
	return len(keep), skipped, nil
}

// terminalRowStates are the row states a results read answers when it names none.
var terminalRowStates = []string{string(core.RowSucceeded), string(core.RowFailed), string(core.RowCanceled)}

func terminalRow(s core.RowState) bool { return slices.Contains(terminalRowStates, string(s)) }

// rowColumns is what scanRow reads, in its order.
const rowColumns = `job_id::text, seq, id::text, custom_id, state, lane, attempts, attempt_log, coalesce(chunk_id::text, ''),
	excluded, tenant, entity, unit, privacy, est_input_tokens, bytes, request, result, error_kind, error_message, cost_usd,
	sensitive, updated_at`

func scanRow(row pgx.Row) (core.BatchRow, error) {
	var r core.BatchRow
	var state, errorKind string
	var attemptLog []byte
	if err := row.Scan(&r.JobID, &r.Seq, &r.ID, &r.CustomID, &state, &r.Lane, &r.Attempts, &attemptLog, &r.ChunkID,
		&r.Excluded, &r.Tenant, &r.Entity, &r.Unit, &r.Privacy, &r.EstInputTokens, &r.Bytes, &r.Request, &r.Result, &errorKind,
		&r.ErrorMessage, &r.CostUSD, &r.Sensitive, &r.UpdatedAt); err != nil {
		return r, err
	}
	r.State, r.ErrorKind, r.UpdatedAt = core.RowState(state), core.ErrorKind(errorKind), r.UpdatedAt.UTC()
	r.AttemptLog = []core.BatchAttempt{}
	if len(attemptLog) > 0 {
		if err := json.Unmarshal(attemptLog, &r.AttemptLog); err != nil {
			return r, err
		}
		if r.AttemptLog == nil {
			r.AttemptLog = []core.BatchAttempt{}
		}
	}
	return r, nil
}

func (s *PG) BatchSensitiveRows(ctx context.Context, project, jobID string) (bool, error) {
	if !isUUID(jobID) {
		return false, jobNotFound(jobID)
	}
	var found bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM batch_rows r JOIN batch_jobs j ON j.id = r.job_id
		WHERE j.project = $1 AND r.job_id = $2 AND r.sensitive)`, project, jobID).Scan(&found)
	return found, err
}

func (s *PG) BatchResults(ctx context.Context, project, jobID string, f core.ResultFilter, open func(core.BatchRow) error) ([]core.BatchRow, string, error) {
	if !isUUID(jobID) {
		return nil, "", jobNotFound(jobID)
	}
	after := int64(-1)
	if f.After != "" {
		n, err := strconv.ParseInt(f.After, 10, 64)
		if err != nil || n < 0 {
			return nil, "", core.Errorf(core.ErrInvalid, "after must be a cursor from next_cursor")
		}
		after = n
	}
	states := terminalRowStates
	if f.State != "" {
		states = []string{string(f.State)}
	}
	limit := f.Limit
	if limit <= 0 {
		limit = core.BatchMaxResultsPage
	}
	limit = min(limit, core.BatchMaxResultsPage)

	var out []core.BatchRow
	next := ""
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM batch_jobs WHERE project = $1 AND id = $2`, project, jobID).Scan(&one); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return jobNotFound(jobID)
			}
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+rowColumns+` FROM batch_rows
			WHERE job_id = $1 AND seq > $2 AND state = ANY($3) ORDER BY seq LIMIT $4`, jobID, after, states, limit+1)
		if err != nil {
			return err
		}
		out = []core.BatchRow{}
		for rows.Next() {
			r, err := scanRow(rows)
			if err != nil {
				rows.Close()
				return err
			}
			out = append(out, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(out) > limit {
			out = out[:limit]
			next = strconv.FormatInt(out[limit-1].Seq, 10)
		}
		if err := takeSensitiveText(ctx, tx, jobID, out); err != nil {
			return err
		}
		if open != nil {
			// Inside the transaction: a row that does not open rolls the page's deletes back.
			for _, r := range out {
				if err := open(r); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return out, next, nil
}

// takeSensitiveText deletes the text of the page's terminal sensitive rows that still hold some, and takes the
// bytes of each request it deletes off the job's bytes. A row whose text another read deleted first (the update
// does not return its seq) is answered with no text, so two reads at once never both get a sensitive answer. It
// locks the job's row before the rows' own, in the order the scheduler's row moves take them.
func takeSensitiveText(ctx context.Context, tx pgx.Tx, jobID string, page []core.BatchRow) error {
	var seqs []int64
	asked := map[int64]bool{}
	for _, r := range page {
		if r.Sensitive && terminalRow(r.State) && (r.Request != nil || r.Result != nil) {
			seqs = append(seqs, r.Seq)
			asked[r.Seq] = true
		}
	}
	if len(seqs) == 0 {
		return nil
	}
	if err := lockJob(ctx, tx, jobID); err != nil {
		return err
	}
	// old reads each row's request as it was before the update, which RETURNING cannot see: only a request the
	// update deletes still counts in the job's bytes.
	rows, err := tx.Query(ctx, `WITH old AS (
			SELECT seq, CASE WHEN request IS NOT NULL THEN bytes ELSE 0 END AS bytes FROM batch_rows
			WHERE job_id = $1 AND seq = ANY($2) AND sensitive AND state = ANY($3)
				AND (request IS NOT NULL OR result IS NOT NULL)
			FOR UPDATE)
		UPDATE batch_rows r SET request = NULL, result = NULL FROM old
		WHERE r.job_id = $1 AND r.seq = old.seq
		RETURNING r.seq, old.bytes`, jobID, seqs, terminalRowStates)
	if err != nil {
		return err
	}
	taken := map[int64]bool{}
	var freed int64
	for rows.Next() {
		var seq, b int64
		if err := rows.Scan(&seq, &b); err != nil {
			rows.Close()
			return err
		}
		taken[seq] = true
		freed += b
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if freed > 0 {
		if _, err := tx.Exec(ctx, `UPDATE batch_jobs SET bytes = greatest(bytes - $2, 0) WHERE id = $1`, jobID, freed); err != nil {
			return err
		}
	}
	for i := range page {
		if asked[page[i].Seq] && !taken[page[i].Seq] {
			page[i].Request, page[i].Result = nil, nil
		}
	}
	return nil
}
