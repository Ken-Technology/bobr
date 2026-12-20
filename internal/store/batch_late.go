// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Escalation and late answers: cancelled and abandoned vendor batches polled until the vendor ends them, chunks
// the cost cap holds, and billed answers that came after their row left the vendor batch.

// lateLease is how long a late poll holds its chunk.
const lateLease = 5 * time.Minute

// lateChunkCond is the condition that batch chunk c (its alias and a dot, or "" for the table itself) is one the late
// poller still polls, as LateChunks takes them but for when each is due: a vendor batch abandoned, or cancelled ahead
// or held by the cost cap and cancelling, not ended, and submitted after oldest (an SQL expression). A billed answer
// of such a batch can still come, and recording it reads the row it names (LateRows).
func lateChunkCond(c, oldest string) string {
	return c + `lane = 'batch' AND ` + c + `vendor_batch_id <> '' AND ` + c + `ended_at IS NULL
		AND ` + c + `state IN ('abandoned', 'canceling')
		AND (` + c + `state = 'abandoned' OR ` + c + `error IN ('` + core.ChunkCanceledAhead + `', '` + core.ChunkHeld + `'))
		AND ` + c + `submitted_at > ` + oldest
}

func (s *PG) LateChunks(ctx context.Context, now, oldest time.Time, limit int) ([]core.BatchChunk, error) {
	var out []core.BatchChunk
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH due AS (
				SELECT id AS due_id FROM batch_chunks
				WHERE `+lateChunkCond("", "$2")+`
					AND next_poll_at <= $1 AND (poll_lease_until IS NULL OR poll_lease_until < $1)
				ORDER BY next_poll_at, id LIMIT $4
				FOR UPDATE SKIP LOCKED)
			UPDATE batch_chunks SET poll_lease_until = $3 FROM due WHERE id = due.due_id
			RETURNING `+chunkColumns, now, oldest, now.Add(lateLease), limit)
		if err != nil {
			return err
		}
		out, err = collectChunks(rows)
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b core.BatchChunk) int { return a.NextPollAt.Compare(*b.NextPollAt) })
	return out, nil
}

func (s *PG) LateHoldChunk(ctx context.Context, chunkID string) (bool, error) {
	if !isUUID(chunkID) {
		return false, chunkNotFound(chunkID)
	}
	held := false
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE batch_chunks SET error = $2 WHERE id = $1 AND state = 'running' AND error = ''`,
			chunkID, core.ChunkHeld)
		held = tag.RowsAffected() == 1
		return err
	})
	return held, err
}

func (s *PG) LateRows(ctx context.Context, jobID string, seqs []int64) ([]core.BatchRow, error) {
	if !isUUID(jobID) {
		return nil, jobNotFound(jobID)
	}
	rows, err := s.pool.Query(ctx, `SELECT `+rowColumnsNoText+` FROM batch_rows WHERE job_id = $1 AND seq = ANY($2)
		ORDER BY seq`, jobID, seqs)
	if err != nil {
		return nil, err
	}
	return collectRows(rows)
}

func (s *PG) LateAddAttempts(ctx context.Context, jobID string, late []core.LateAttempt) ([]int64, float64, error) {
	if !isUUID(jobID) {
		return nil, 0, jobNotFound(jobID)
	}
	var seqs []int64
	var attempts []string
	var costs []float64
	lanes := map[int64]string{}
	for _, l := range late {
		if _, ok := lanes[l.Seq]; ok { // a seq named twice: the first wins
			continue
		}
		b, err := json.Marshal(l.Attempt)
		if err != nil {
			return nil, 0, err
		}
		lanes[l.Seq] = l.Attempt.Lane
		seqs, attempts, costs = append(seqs, l.Seq), append(attempts, string(b)), append(costs, l.Attempt.CostUSD)
	}
	if len(seqs) == 0 {
		return []int64{}, 0, nil
	}
	var appended []int64
	var usd float64
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		appended, usd = []int64{}, 0
		if err := lockJob(ctx, tx, jobID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE batch_rows r SET
				attempt_log = r.attempt_log || jsonb_build_array(a.attempt::jsonb),
				cost_usd = r.cost_usd + a.cost,
				updated_at = now()
			FROM unnest($2::bigint[], $3::text[], $4::float8[]) AS a(seq, attempt, cost)
			WHERE r.job_id = $1 AND r.seq = a.seq
				AND NOT r.attempt_log @> jsonb_build_array(jsonb_build_object('attempt', a.attempt::jsonb->'attempt',
					'lane', a.attempt::jsonb->'lane', 'status', 'ok'))
			RETURNING r.seq, a.cost`, jobID, seqs, attempts, costs)
		if err != nil {
			return err
		}
		byLane := map[string]*core.LaneTotals{}
		for rows.Next() {
			var seq int64
			var cost float64
			if err := rows.Scan(&seq, &cost); err != nil {
				rows.Close()
				return err
			}
			appended = append(appended, seq)
			usd += cost
			lane := laneOf(lanes[seq])
			if byLane[lane] == nil {
				byLane[lane] = &core.LaneTotals{}
			}
			byLane[lane].Attempts++
			byLane[lane].CostUSD += cost
			byLane[lane].SupersededUSD += cost
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		var adds []jsonAdd
		if usd != 0 {
			adds = append(adds, jsonAdd{[]string{"cost_usd"}, usd}, jsonAdd{[]string{"superseded_usd"}, usd})
		}
		adds = append(adds, laneAdds(byLane)...)
		if len(adds) == 0 {
			return nil
		}
		args := []any{jobID}
		_, err = tx.Exec(ctx, `UPDATE batch_jobs SET totals = `+jsonAddExpr("totals", adds, &args)+` WHERE id = $1`, args...)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	slices.Sort(appended)
	return appended, usd, nil
}

func (s *PG) LateChunkRows(ctx context.Context, jobID, chunkID string) ([]core.BatchRow, error) {
	if !isUUID(jobID) {
		return nil, jobNotFound(jobID)
	}
	if !isUUID(chunkID) {
		return []core.BatchRow{}, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT `+rowColumnsNoText+` FROM batch_rows WHERE job_id = $1 AND chunk_id = $2
		AND state = 'running' ORDER BY seq`, jobID, chunkID)
	if err != nil {
		return nil, err
	}
	return collectRows(rows)
}
