// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The reuse lookups and the output expiry.

// evalExpireBatch is how many results one round of ExpireOutputs clears, each round in its own transaction.
const evalExpireBatch = 1000

// FindReusable answers the newest result of the project with the key's case, case version, non-empty
// config hash and repeat, status ok or reused, whose output is kept and not expired, with its output
// opened. Its ReusedFrom is the origin: its own reused_from, else its id. None answers an error
// wrapping core.ErrNotFound.
func (s *PG) FindReusable(ctx context.Context, k core.EvalKeys, project string, key core.ReuseKey) (*core.EvalResult, error) {
	if !k.Ready() {
		return nil, errEvalKeysNotReady
	}
	var validFrom *time.Time
	if !key.CaseValidFrom.IsZero() {
		validFrom = &key.CaseValidFrom
	}
	var output []byte
	// The partial index eval_results_reuse serves it.
	row := s.pool.QueryRow(ctx, `SELECT `+resultColumns+`, output FROM eval_results
		WHERE project = $1 AND case_id = $2 AND case_valid_from IS NOT DISTINCT FROM $3 AND config_hash = $4
		AND config_hash <> '' AND repeat = $5 AND output IS NOT NULL AND status IN ('ok', 'reused')
		AND (output_expires_at IS NULL OR output_expires_at > now())
		ORDER BY created_at DESC, id DESC LIMIT 1`,
		project, key.CaseID, validFrom, key.ConfigHash, key.Repeat)
	r, err := scanResult(scanWithTail{row: row, tail: []any{&output}})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, core.Errorf(core.ErrNotFound, "no reusable output for case %s", key.CaseID)
	}
	if err != nil {
		return nil, err
	}
	plain, err := k.Open(project, core.FieldResultOutput, output)
	if err != nil {
		return nil, fmt.Errorf("result %s: %s does not open", r.ID, core.FieldResultOutput)
	}
	r.Output = new(core.Response)
	if err := json.Unmarshal(plain, r.Output); err != nil {
		return nil, fmt.Errorf("result %s: %s is not a response", r.ID, core.FieldResultOutput)
	}
	if r.ReusedFrom == "" {
		r.ReusedFrom = r.ID
	}
	return &r, nil
}

// FindVerdict answers every score of the key's judge, judge version and judge model version on the
// newest result of the project with the key's case and repeat that has such a score on the key's
// output fingerprint, grader errors included, with their reasons opened. None answers an empty list.
func (s *PG) FindVerdict(ctx context.Context, k core.EvalKeys, project string, key core.VerdictKey) ([]core.Score, error) {
	if !k.Ready() {
		return nil, errEvalKeysNotReady
	}
	if key.Judge == "" || key.OutputMAC == "" {
		return []core.Score{}, nil
	}
	var resultID string
	// The partial index eval_scores_verdict serves it.
	err := s.pool.QueryRow(ctx, `SELECT r.id FROM eval_scores s JOIN eval_results r ON r.id = s.result_id
		WHERE s.project = $1 AND s.source = 'judge' AND s.judge = $2 AND s.judge_version = $3
		AND s.judge_model_version = $4 AND s.output_mac = $5 AND r.project = $1 AND r.case_id = $6 AND r.repeat = $7
		ORDER BY r.created_at DESC, r.id DESC LIMIT 1`,
		project, key.Judge, key.JudgeVersion, key.JudgeModelVersion, key.OutputMAC, key.CaseID, key.Repeat).Scan(&resultID)
	if errors.Is(err, pgx.ErrNoRows) {
		return []core.Score{}, nil
	}
	if err != nil {
		return nil, err
	}
	all, err := s.ListScores(ctx, k, project, core.ScoreFilter{ResultID: resultID, Source: core.ScoreSourceJudge})
	if err != nil {
		return nil, err
	}
	out := make([]core.Score, 0, len(all))
	for _, sc := range all {
		if sc.Judge == key.Judge && sc.JudgeVersion == key.JudgeVersion && sc.JudgeModelVersion == key.JudgeModelVersion &&
			sc.OutputMAC == key.OutputMAC {
			out = append(out, sc)
		}
	}
	return out, nil
}

// ExpireOutputs clears the output of every result whose output_expires_at is at or before now, and the
// reason of its scores, 1,000 results per transaction until none is left. A result with no
// output_expires_at never expires. Numbers, states and fingerprints stay. It answers how many results it cleared.
func (s *PG) ExpireOutputs(ctx context.Context, now time.Time) (deleted int64, err error) {
	for {
		var n int
		err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
			rows, _ := tx.Query(ctx, `UPDATE eval_results SET output = NULL WHERE id IN (SELECT id FROM eval_results
				WHERE output IS NOT NULL AND output_expires_at <= $1 LIMIT $2 FOR UPDATE SKIP LOCKED) RETURNING id`, now, evalExpireBatch)
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			n = len(ids)
			if n == 0 {
				return nil
			}
			_, err = tx.Exec(ctx, `UPDATE eval_scores SET reason = NULL WHERE result_id = ANY($1::uuid[]) AND reason IS NOT NULL`, ids)
			return err
		})
		if err != nil {
			return deleted, err
		}
		if n == 0 {
			return deleted, nil
		}
		deleted += int64(n)
	}
}
