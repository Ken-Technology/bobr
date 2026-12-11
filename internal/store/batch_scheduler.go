// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The batch scheduler's store: job leases, chunks and row moves. Every state move is a compare-and-set, and
// every write that moves rows locks the job's row first, so two writers of one job never deadlock.

// chunkColumns is what scanChunk reads, in its order.
const chunkColumns = `id::text, job_id::text, project, lane, model, vendor, vendor_model, tier, state, vendor_batch_id,
	vendor_files, rows, counts, est_usd, created_at, submitted_at, cancel_requested_at, ended_at, next_poll_at,
	poll_lease_until, poll_every_s, error`

func scanChunk(row pgx.Row) (core.BatchChunk, error) {
	var c core.BatchChunk
	var state string
	var counts []byte
	if err := row.Scan(&c.ID, &c.JobID, &c.Project, &c.Lane, &c.Model, &c.Vendor, &c.VendorModel, &c.Tier, &state,
		&c.VendorBatchID, &c.VendorFiles, &c.Rows, &counts, &c.EstUSD, &c.CreatedAt, &c.SubmittedAt, &c.CancelRequestedAt,
		&c.EndedAt, &c.NextPollAt, &c.PollLeaseUntil, &c.PollEveryS, &c.Error); err != nil {
		return c, err
	}
	c.State = core.ChunkState(state)
	if len(c.VendorFiles) == 0 {
		c.VendorFiles = nil
	}
	if len(counts) > 0 {
		if err := json.Unmarshal(counts, &c.Counts); err != nil {
			return c, fmt.Errorf("batch chunk %s: counts: %w", c.ID, err)
		}
	}
	c.CreatedAt = c.CreatedAt.UTC()
	for _, p := range []**time.Time{&c.SubmittedAt, &c.CancelRequestedAt, &c.EndedAt, &c.NextPollAt, &c.PollLeaseUntil} {
		if *p != nil {
			u := (*p).UTC()
			*p = &u
		}
	}
	return c, nil
}

// collectChunks reads every row of rows with scanChunk.
func collectChunks(rows pgx.Rows) ([]core.BatchChunk, error) {
	defer rows.Close()
	out := []core.BatchChunk{}
	for rows.Next() {
		c, err := scanChunk(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// rowColumnsNoText is rowColumns with request and result read as NULL.
const rowColumnsNoText = `job_id::text, seq, id::text, custom_id, state, lane, attempts, attempt_log, coalesce(chunk_id::text, ''),
	excluded, tenant, entity, unit, privacy, est_input_tokens, bytes, NULL::bytea, NULL::bytea, error_kind, error_message, cost_usd,
	sensitive, updated_at`

// collectRows reads every row of rows with scanRow.
func collectRows(rows pgx.Rows) ([]core.BatchRow, error) {
	defer rows.Close()
	out := []core.BatchRow{}
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// withExtra scans the columns scanJob reads into its dest, then the extra ones.
type withExtra struct {
	row   pgx.Row
	extra []any
}

func (w withExtra) Scan(dest ...any) error { return w.row.Scan(append(dest, w.extra...)...) }

func (s *PG) TakeDueJobs(ctx context.Context, node string, now time.Time, lease time.Duration, limit int) ([]core.LeasedJob, error) {
	var out []core.LeasedJob
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH due AS (
				SELECT id AS due_id, lease_node AS prev_node FROM batch_jobs
				WHERE state IN ('running', 'canceling') AND next_tick_at <= $2
					AND (lease_until IS NULL OR lease_until < $2 OR lease_node = $1)
				ORDER BY next_tick_at LIMIT $4
				FOR UPDATE SKIP LOCKED)
			UPDATE batch_jobs SET lease_node = $1, lease_until = $3 FROM due WHERE id = due.due_id
			RETURNING `+jobColumns+`, due.prev_node`, node, now, now.Add(lease), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		out = nil
		for rows.Next() {
			var prev string
			j, err := scanJob(withExtra{row: rows, extra: []any{&prev}})
			if err != nil {
				return err
			}
			lj := core.LeasedJob{Job: *j}
			if prev != node {
				lj.From = prev
			}
			out = append(out, lj)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b core.LeasedJob) int { return strings.Compare(a.Job.ID, b.Job.ID) })
	return out, nil
}

func (s *PG) RenewJobLease(ctx context.Context, jobID, node string, now time.Time, lease time.Duration, next time.Time) (bool, error) {
	if !isUUID(jobID) {
		return false, jobNotFound(jobID)
	}
	ok := false
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE batch_jobs SET lease_until = $3, next_tick_at = $4 WHERE id = $1 AND lease_node = $2`,
			jobID, node, now.Add(lease), next)
		ok = tag.RowsAffected() == 1
		return err
	})
	return ok, err
}

func (s *PG) QueuedRows(ctx context.Context, jobID string, limit int) ([]core.BatchRow, error) {
	if !isUUID(jobID) {
		return nil, jobNotFound(jobID)
	}
	rows, err := s.pool.Query(ctx, `SELECT `+rowColumnsNoText+` FROM batch_rows WHERE job_id = $1 AND state = 'queued'
		ORDER BY seq LIMIT $2`, jobID, limit)
	if err != nil {
		return nil, err
	}
	return collectRows(rows)
}

func (s *PG) ChunkRows(ctx context.Context, chunkID string) ([]core.BatchRow, error) {
	if !isUUID(chunkID) {
		return []core.BatchRow{}, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT `+rowColumns+` FROM batch_rows WHERE chunk_id = $1 ORDER BY seq`, chunkID)
	if err != nil {
		return nil, err
	}
	return collectRows(rows)
}

// lockJob takes the job's row lock for the rest of tx.
func lockJob(ctx context.Context, tx pgx.Tx, jobID string) error {
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM batch_jobs WHERE id = $1 FOR UPDATE`, jobID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return jobNotFound(jobID)
	}
	return err
}

func (s *PG) CreateChunk(ctx context.Context, c core.BatchChunk, seqs []int64) (*core.BatchChunk, error) {
	if !isUUID(c.ID) {
		return nil, core.Errorf(core.ErrInvalid, "batch chunk id %q is not a UUID", c.ID)
	}
	if !isUUID(c.JobID) {
		return nil, jobNotFound(c.JobID)
	}
	var out *core.BatchChunk
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		out = nil
		if err := lockJob(ctx, tx, c.JobID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE batch_rows SET state = 'running', chunk_id = $3, lane = $4, updated_at = now()
			WHERE job_id = $1 AND seq = ANY($2) AND state = 'queued'`, c.JobID, seqs, c.ID, c.Lane)
		if err != nil {
			return err
		}
		n := tag.RowsAffected()
		if n == 0 {
			return nil
		}
		args := []any{c.JobID}
		counts := jsonAddExpr("counts", []jsonAdd{{[]string{string(core.RowQueued)}, -n}, {[]string{string(core.RowRunning)}, n}}, &args)
		if _, err := tx.Exec(ctx, `UPDATE batch_jobs SET counts = `+counts+` WHERE id = $1`, args...); err != nil {
			return err
		}
		chunk, err := scanChunk(tx.QueryRow(ctx, `INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor, vendor_model,
				tier, state, rows, est_usd)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			RETURNING `+chunkColumns, c.ID, c.JobID, c.Project, c.Lane, c.Model, c.Vendor, c.VendorModel, c.Tier,
			string(core.ChunkPlanned), n, c.EstUSD))
		if err != nil {
			return pgError(err, "", "batch chunk "+c.ID+" already exists")
		}
		out = &chunk
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func chunkNotFound(chunkID string) error {
	return core.Errorf(core.ErrNotFound, "batch chunk %s does not exist", chunkID)
}

func (s *PG) MoveChunk(ctx context.Context, chunkID string, from, to core.ChunkState, m core.ChunkMove) (*core.BatchChunk, error) {
	if !isUUID(chunkID) {
		return nil, chunkNotFound(chunkID)
	}
	sets := []string{"state = $3"}
	args := []any{chunkID, string(from), string(to)}
	set := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if m.VendorBatchID != nil {
		set("vendor_batch_id", *m.VendorBatchID)
	}
	if m.VendorFiles != nil {
		set("vendor_files", m.VendorFiles)
	}
	if m.SubmittedAt != nil {
		set("submitted_at", *m.SubmittedAt)
	}
	if m.CancelRequestedAt != nil {
		set("cancel_requested_at", *m.CancelRequestedAt)
	}
	if m.EndedAt != nil {
		set("ended_at", *m.EndedAt)
	}
	if m.NextPollAt != nil {
		set("next_poll_at", *m.NextPollAt)
	}
	if m.PollEveryS != nil {
		set("poll_every_s", *m.PollEveryS)
	}
	if m.Counts != nil {
		counts, err := json.Marshal(m.Counts)
		if err != nil {
			return nil, err
		}
		set("counts", counts)
	}
	if m.Error != nil {
		set("error", *m.Error)
	}
	var out *core.BatchChunk
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if m.MaxActive > 0 {
			if err := takeBatchSlot(ctx, tx, chunkID, m.MaxActive); err != nil {
				return err
			}
		}
		c, err := scanChunk(tx.QueryRow(ctx, `UPDATE batch_chunks SET `+strings.Join(sets, ", ")+
			` WHERE id = $1 AND state = $2 RETURNING `+chunkColumns, args...))
		if errors.Is(err, pgx.ErrNoRows) {
			var state string
			if err := tx.QueryRow(ctx, `SELECT state FROM batch_chunks WHERE id = $1`, chunkID).Scan(&state); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return chunkNotFound(chunkID)
				}
				return err
			}
			return core.Errorf(core.ErrConflict, "batch chunk %s is %s, not %s", chunkID, state, from)
		}
		if err != nil {
			return err
		}
		out = &c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// takeBatchSlot takes the lock of the chunk's project and vendor until tx ends and answers core.ErrNoBatchSlot
// when maxActive of their other vendor batches are submitting, running or canceling.
func takeBatchSlot(ctx context.Context, tx pgx.Tx, chunkID string, maxActive int) error {
	var project, vendor string
	if err := tx.QueryRow(ctx, `SELECT project, vendor FROM batch_chunks WHERE id = $1`, chunkID).Scan(&project, &vendor); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return chunkNotFound(chunkID)
		}
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bobr.batch_active'), hashtext(jsonb_build_array($1::text, $2::text)::text))`,
		project, vendor); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM batch_chunks WHERE project = $1 AND vendor = $2 AND lane = 'batch'
		AND state IN ('submitting', 'running', 'canceling') AND id <> $3`, project, vendor, chunkID).Scan(&n); err != nil {
		return err
	}
	if n >= maxActive {
		return core.ErrNoBatchSlot
	}
	return nil
}

func (s *PG) ListChunks(ctx context.Context, jobID string, states ...core.ChunkState) ([]core.BatchChunk, error) {
	if !isUUID(jobID) {
		return []core.BatchChunk{}, nil
	}
	q := `SELECT ` + chunkColumns + ` FROM batch_chunks WHERE job_id = $1`
	args := []any{jobID}
	if len(states) > 0 {
		names := make([]string, len(states))
		for i, st := range states {
			names[i] = string(st)
		}
		q += ` AND state = ANY($2)`
		args = append(args, names)
	}
	rows, err := s.pool.Query(ctx, q+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	return collectChunks(rows)
}

func (s *PG) TakePollableChunks(ctx context.Context, jobID string, now time.Time, lease time.Duration, limit int) ([]core.BatchChunk, error) {
	if !isUUID(jobID) {
		return []core.BatchChunk{}, nil
	}
	var out []core.BatchChunk
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH due AS (
				SELECT id AS due_id FROM batch_chunks
				WHERE job_id = $1 AND lane = 'batch' AND state IN ('running', 'canceling') AND next_poll_at <= $2
					AND (poll_lease_until IS NULL OR poll_lease_until < $2)
					AND NOT (state = 'canceling' AND error IN ($5, $6))
				ORDER BY next_poll_at, id LIMIT $4
				FOR UPDATE SKIP LOCKED)
			UPDATE batch_chunks SET poll_lease_until = $3 FROM due WHERE id = due.due_id
			RETURNING `+chunkColumns, jobID, now, now.Add(lease), limit, core.ChunkCanceledAhead, core.ChunkHeld)
		if err != nil {
			return err
		}
		out, err = collectChunks(rows)
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b core.BatchChunk) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

func (s *PG) SetChunkPoll(ctx context.Context, chunkID string, next time.Time, everyS int) error {
	if !isUUID(chunkID) {
		return chunkNotFound(chunkID)
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE batch_chunks SET next_poll_at = $2, poll_every_s = $3, poll_lease_until = NULL WHERE id = $1`,
			chunkID, next, everyS)
		if err == nil && tag.RowsAffected() == 0 {
			return chunkNotFound(chunkID)
		}
		return err
	})
}

func (s *PG) MoveRows(ctx context.Context, jobID string, moves []core.RowMove) (int, error) {
	if !isUUID(jobID) {
		return 0, jobNotFound(jobID)
	}
	if len(moves) == 0 {
		return 0, nil
	}
	var moved []int64
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var err error
		moved, err = moveRows(ctx, tx, jobID, moves, false)
		return err
	})
	if err != nil {
		return 0, err
	}
	return len(moved), nil
}

func (s *PG) AppendAttempts(ctx context.Context, jobID string, moves []core.RowMove) ([]int64, error) {
	if !isUUID(jobID) {
		return nil, jobNotFound(jobID)
	}
	if len(moves) == 0 {
		return []int64{}, nil
	}
	var moved []int64
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var err error
		moved, err = moveRows(ctx, tx, jobID, moves, true)
		return err
	})
	if err != nil {
		return nil, err
	}
	return moved, nil
}

// oldRow is what a row held before a move.
type oldRow struct {
	state   core.RowState
	hasText bool
	bytes   int64
}

// moveRows applies moves in tx under the job's row lock: the rows are read and locked, the moves whose row is in
// From are applied in one statement, and the job's counts, totals and bytes change by what moved in one more.
// With onceEach, a move whose Attempt is set applies only while the row's attempts are below its number. It
// answers the seqs that moved, in seq order.
func moveRows(ctx context.Context, tx pgx.Tx, jobID string, moves []core.RowMove, onceEach bool) ([]int64, error) {
	if err := lockJob(ctx, tx, jobID); err != nil {
		return nil, err
	}
	bySeq := make(map[int64]core.RowMove, len(moves))
	seqs := make([]int64, 0, len(moves))
	for _, m := range moves {
		if _, ok := bySeq[m.Seq]; !ok { // a seq named twice: the first move wins
			bySeq[m.Seq] = m
			seqs = append(seqs, m.Seq)
		}
	}
	old := make(map[int64]oldRow, len(seqs))
	rows, err := tx.Query(ctx, `SELECT seq, state, request IS NOT NULL, bytes FROM batch_rows
		WHERE job_id = $1 AND seq = ANY($2) ORDER BY seq FOR UPDATE`, jobID, seqs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var seq int64
		var o oldRow
		var state string
		if err := rows.Scan(&seq, &state, &o.hasText, &o.bytes); err != nil {
			rows.Close()
			return nil, err
		}
		o.state = core.RowState(state)
		old[seq] = o
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var a rowMoveArrays
	for _, seq := range seqs {
		if o, ok := old[seq]; ok && o.state == bySeq[seq].From {
			if err := a.add(bySeq[seq]); err != nil {
				return nil, err
			}
		}
	}
	if len(a.seq) == 0 {
		return []int64{}, nil
	}
	updated, err := tx.Query(ctx, `UPDATE batch_rows r SET
			state = m.to_state,
			chunk_id = CASE WHEN m.set_chunk THEN nullif(m.chunk_id, '')::uuid ELSE r.chunk_id END,
			lane = CASE WHEN m.set_lane THEN m.lane ELSE r.lane END,
			excluded = CASE WHEN m.exclude = '' OR m.exclude = ANY(r.excluded) THEN r.excluded ELSE array_append(r.excluded, m.exclude) END,
			attempt_log = CASE WHEN m.attempt IS NULL THEN r.attempt_log ELSE r.attempt_log || jsonb_build_array(m.attempt::jsonb) END,
			attempts = r.attempts + CASE WHEN m.attempt IS NULL THEN 0 ELSE 1 END,
			cost_usd = r.cost_usd + m.cost,
			result = coalesce(m.result, r.result),
			error_kind = CASE WHEN m.set_error THEN m.error_kind ELSE r.error_kind END,
			error_message = CASE WHEN m.set_error THEN m.error_message ELSE r.error_message END,
			request = CASE WHEN m.drop_text THEN NULL ELSE r.request END,
			sensitive = r.sensitive OR m.sensitive,
			updated_at = now()
		FROM unnest($2::bigint[], $3::text[], $4::text[], $5::bool[], $6::text[], $7::bool[], $8::text[], $9::text[],
				$10::text[], $11::float8[], $12::bytea[], $13::bool[], $14::text[], $15::text[], $16::bool[], $17::bool[], $18::text[])
			AS m(seq, from_state, to_state, set_chunk, chunk_id, set_lane, lane, exclude, attempt, cost, result, set_error,
				error_kind, error_message, drop_text, sensitive, from_chunk)
		WHERE r.job_id = $1 AND r.seq = m.seq AND r.state = m.from_state
			AND (m.from_chunk = '' OR r.chunk_id = nullif(m.from_chunk, '')::uuid)
			AND (NOT $19 OR m.attempt IS NULL OR r.attempts < (m.attempt::jsonb->>'attempt')::int)
		RETURNING r.seq, r.lane`,
		jobID, a.seq, a.from, a.to, a.setChunk, a.chunk, a.setLane, a.lane, a.exclude, a.attempt, a.cost, a.result,
		a.setError, a.errorKind, a.errorMessage, a.drop, a.sensitive, a.fromChunk, onceEach)
	if err != nil {
		return nil, err
	}
	var d jobDelta
	moved := []int64{}
	for updated.Next() {
		var seq int64
		var lane string
		if err := updated.Scan(&seq, &lane); err != nil {
			updated.Close()
			return nil, err
		}
		moved = append(moved, seq)
		d.row(bySeq[seq], old[seq], lane)
	}
	updated.Close()
	if err := updated.Err(); err != nil {
		return nil, err
	}
	slices.Sort(moved)
	return moved, d.apply(ctx, tx, jobID)
}

// rowMoveArrays are the moves of one MoveRows as the column arrays its update unnests.
type rowMoveArrays struct {
	seq                            []int64
	from, to, chunk, lane, exclude []string
	fromChunk                      []string
	errorKind, errorMessage        []string
	setChunk, setLane, setError    []bool
	drop, sensitive                []bool
	attempt                        []*string
	cost                           []float64
	result                         [][]byte
}

func (a *rowMoveArrays) add(m core.RowMove) error {
	var attempt *string
	cost := 0.0
	if m.Attempt != nil {
		b, err := json.Marshal(m.Attempt)
		if err != nil {
			return err
		}
		s := string(b)
		attempt, cost = &s, m.Attempt.CostUSD
	}
	a.seq = append(a.seq, m.Seq)
	a.from = append(a.from, string(m.From))
	a.to = append(a.to, string(m.To))
	a.setChunk = append(a.setChunk, m.ChunkID != nil)
	a.chunk = append(a.chunk, deref(m.ChunkID))
	a.setLane = append(a.setLane, m.Lane != nil)
	a.lane = append(a.lane, deref(m.Lane))
	a.exclude = append(a.exclude, m.Exclude)
	a.attempt = append(a.attempt, attempt)
	a.cost = append(a.cost, cost)
	a.result = append(a.result, m.Result)
	setError := m.To == core.RowFailed || m.To == core.RowCanceled
	a.setError = append(a.setError, setError)
	a.errorKind = append(a.errorKind, string(m.ErrorKind))
	a.errorMessage = append(a.errorMessage, m.ErrorMessage)
	a.drop = append(a.drop, m.DropText)
	a.sensitive = append(a.sensitive, m.Sensitive)
	a.fromChunk = append(a.fromChunk, m.FromChunk)
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// jobDelta is what the rows that moved change in their job: counts by state, totals by lane, and bytes.
type jobDelta struct {
	counts     map[core.RowState]int64
	cost, sync float64
	lanes      map[string]*core.LaneTotals
	bytes      int64
}

// laneOf is lane, sync when it is "".
func laneOf(lane string) string {
	if lane == "" {
		return core.LaneSync
	}
	return lane
}

// row adds one moved row: m its move, o what it held before, lane its lane after the move.
func (d *jobDelta) row(m core.RowMove, o oldRow, lane string) {
	if d.counts == nil {
		d.counts = map[core.RowState]int64{}
		d.lanes = map[string]*core.LaneTotals{}
	}
	d.counts[m.From]--
	d.counts[m.To]++
	if m.Attempt != nil {
		d.cost += m.Attempt.CostUSD
		d.sync += m.SyncEquivUSD
		lt := d.lane(m.Attempt.Lane)
		lt.Attempts++
		lt.CostUSD += m.Attempt.CostUSD
		lt.SyncEquivalentUSD += m.SyncEquivUSD
		lt.UnpricedLane = lt.UnpricedLane || m.UnpricedLane
	}
	if m.To == core.RowSucceeded {
		d.lane(lane).Rows++
	}
	if m.DropText && o.hasText {
		d.bytes += o.bytes
	}
}

func (d *jobDelta) lane(name string) *core.LaneTotals {
	name = laneOf(name)
	lt, ok := d.lanes[name]
	if !ok {
		lt = &core.LaneTotals{}
		d.lanes[name] = lt
	}
	return lt
}

// apply writes the delta to the job in one update.
func (d *jobDelta) apply(ctx context.Context, tx pgx.Tx, jobID string) error {
	var counts []jsonAdd
	for _, st := range []core.RowState{core.RowQueued, core.RowRunning, core.RowSucceeded, core.RowFailed, core.RowCanceled} {
		if n := d.counts[st]; n != 0 {
			counts = append(counts, jsonAdd{[]string{string(st)}, n})
		}
	}
	var totals []jsonAdd
	if d.cost != 0 {
		totals = append(totals, jsonAdd{[]string{"cost_usd"}, d.cost})
	}
	if d.sync != 0 {
		totals = append(totals, jsonAdd{[]string{"sync_equivalent_usd"}, d.sync})
	}
	totals = append(totals, laneAdds(d.lanes)...)
	if len(counts) == 0 && len(totals) == 0 && d.bytes == 0 {
		return nil
	}
	args := []any{jobID, d.bytes}
	sets := []string{"bytes = greatest(bytes - $2, 0)"}
	if len(counts) > 0 {
		sets = append(sets, "counts = "+jsonAddExpr("counts", counts, &args))
	}
	if len(totals) > 0 {
		sets = append(sets, "totals = "+jsonAddExpr("totals", totals, &args))
	}
	_, err := tx.Exec(ctx, `UPDATE batch_jobs SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...)
	return err
}

// laneAdds are the adds of totals.by_lane, lanes in name order, each non-zero field.
func laneAdds(lanes map[string]*core.LaneTotals) []jsonAdd {
	names := make([]string, 0, len(lanes))
	for name := range lanes {
		names = append(names, name)
	}
	slices.Sort(names)
	var out []jsonAdd
	for _, name := range names {
		lt := lanes[name]
		for _, f := range []struct {
			field string
			value any
			zero  bool
		}{
			{"rows", lt.Rows, lt.Rows == 0},
			{"attempts", lt.Attempts, lt.Attempts == 0},
			{"cost_usd", lt.CostUSD, lt.CostUSD == 0},
			{"sync_equivalent_usd", lt.SyncEquivalentUSD, lt.SyncEquivalentUSD == 0},
			{"superseded_usd", lt.SupersededUSD, lt.SupersededUSD == 0},
		} {
			if !f.zero {
				out = append(out, jsonAdd{[]string{"by_lane", name, f.field}, f.value})
			}
		}
		if lt.UnpricedLane {
			out = append(out, jsonAdd{[]string{"by_lane", name, "unpriced_lane"}, true})
		}
	}
	return out
}

func (s *PG) AddJobTotals(ctx context.Context, jobID, lane string, d core.LaneTotals) error {
	if !isUUID(jobID) {
		return jobNotFound(jobID)
	}
	var adds []jsonAdd
	for _, f := range []struct {
		field string
		value float64
	}{{"cost_usd", d.CostUSD}, {"sync_equivalent_usd", d.SyncEquivalentUSD}, {"superseded_usd", d.SupersededUSD}} {
		if f.value != 0 {
			adds = append(adds, jsonAdd{[]string{f.field}, f.value})
		}
	}
	lt := d
	adds = append(adds, laneAdds(map[string]*core.LaneTotals{laneOf(lane): &lt})...)
	if len(adds) == 0 {
		return nil
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		args := []any{jobID}
		tag, err := tx.Exec(ctx, `UPDATE batch_jobs SET totals = `+jsonAddExpr("totals", adds, &args)+` WHERE id = $1`, args...)
		if err == nil && tag.RowsAffected() == 0 {
			return jobNotFound(jobID)
		}
		return err
	})
}

func (s *PG) ActiveChunks(ctx context.Context, project string) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT vendor, count(*) FROM batch_chunks
		WHERE project = $1 AND lane = 'batch' AND state IN ('planned', 'submitting', 'running', 'canceling') GROUP BY vendor`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var vendor string
		var n int
		if err := rows.Scan(&vendor, &n); err != nil {
			return nil, err
		}
		out[vendor] = n
	}
	return out, rows.Err()
}

// jsonAdd is one number added to a jsonb column at a path, or a flag set there.
type jsonAdd struct {
	path  []string
	delta any // int64 or float64, added; or true, set
}

// jsonAddExpr is the SQL expression of col with each add applied, its paths and deltas appended to args as
// parameters. A missing object on a path is made, and a missing number counts as 0. Every column reference reads
// the row as it was, and each path is set once, so the order of adds does not matter.
func jsonAddExpr(col string, adds []jsonAdd, args *[]any) string {
	arg := func(v any) int {
		*args = append(*args, v)
		return len(*args)
	}
	expr := col
	made := map[string]bool{}
	for _, a := range adds {
		for i := 1; i < len(a.path); i++ {
			key := strings.Join(a.path[:i], "\x00")
			if made[key] {
				continue
			}
			made[key] = true
			p := arg(a.path[:i])
			expr = fmt.Sprintf(`jsonb_set(%s, $%d::text[], CASE WHEN jsonb_typeof(%s #> $%d::text[]) = 'object' THEN %s #> $%d::text[] ELSE '{}'::jsonb END)`,
				expr, p, col, p, col, p)
		}
		if b, ok := a.delta.(bool); ok { // a flag: set, never added
			p, d := arg(a.path), arg(b)
			expr = fmt.Sprintf(`jsonb_set(%s, $%d::text[], to_jsonb($%d::boolean))`, expr, p, d)
			continue
		}
		typ := "bigint"
		if _, ok := a.delta.(float64); ok {
			typ = "float8"
		}
		p, d := arg(a.path), arg(a.delta)
		expr = fmt.Sprintf(`jsonb_set(%s, $%d::text[], to_jsonb(coalesce((%s #>> $%d::text[])::%s, 0) + $%d::%s))`, expr, p, col, p, typ, d, typ)
	}
	return expr
}
