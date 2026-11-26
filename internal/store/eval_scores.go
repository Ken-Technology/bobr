// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Scores apps post on calls. A score with an external id replaces the score its project already
// holds under that id, so an app that sends a score twice stores it once.

// UpsertCallScores writes scores in one transaction, each with its reason and comment sealed. A
// score whose external id the project already holds replaces that score whole and keeps its id;
// inside one call the last score with an external id wins. It writes each score's stored ID and
// CreatedAt back into scores and answers how many rows it wrote. A score without a call id is
// ErrInvalid.
func (s *PG) UpsertCallScores(ctx context.Context, k core.EvalKeys, scores []core.Score) (upserted int, err error) {
	for i, sc := range scores {
		if !core.ValidID(sc.CallID) {
			return 0, core.Errorf(core.ErrInvalid, "scores[%d]: a score on a call needs a call id", i)
		}
	}
	if !k.Ready() {
		return 0, errEvalKeysNotReady
	}
	// Postgres refuses to update one row twice in one statement, and a batch is one transaction:
	// keep only the last score of each external id, and copy its id to the others at the end.
	last := map[string]int{}
	for i, sc := range scores {
		if sc.ExternalID != "" {
			last[sc.ExternalID] = i
		}
	}
	err = s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		upserted = 0
		for i := range scores {
			sc := &scores[i]
			if sc.ExternalID != "" && last[sc.ExternalID] != i {
				continue
			}
			if err := upsertCallScore(ctx, tx, k, sc); err != nil {
				return err
			}
			upserted++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for i := range scores {
		if w := scores[i].ExternalID; w != "" && last[w] != i {
			scores[i].ID, scores[i].CreatedAt = scores[last[w]].ID, scores[last[w]].CreatedAt
		}
	}
	return upserted, nil
}

// upsertCallScore writes one score in tx and sets its stored id and created time.
func upsertCallScore(ctx context.Context, tx pgx.Tx, k core.EvalKeys, sc *core.Score) error {
	id := sc.ID
	if id == "" {
		id = core.NewID()
	}
	var reason, comment []byte
	var err error
	if sc.Reason != "" {
		if reason, err = k.Seal(sc.Project, core.FieldScoreReason, []byte(sc.Reason)); err != nil {
			return err
		}
	}
	if sc.Comment != "" {
		if comment, err = k.Seal(sc.Project, core.FieldScoreComment, []byte(sc.Comment)); err != nil {
			return err
		}
	}
	codes := sc.Codes
	if codes == nil {
		codes = []string{}
	}
	codesJSON, err := json.Marshal(codes)
	if err != nil {
		return err
	}
	var createdAt time.Time
	err = tx.QueryRow(ctx, `INSERT INTO eval_scores (id, project, result_id, call_id, run_id, name, criterion, source,
		rubric, rubric_version, judge, judge_version, judge_model_version, labeler, state, choice, codes, value, reason,
		comment, output_mac, external_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, clock_timestamp())
		ON CONFLICT (project, external_id) WHERE external_id IS NOT NULL DO UPDATE SET
			result_id = EXCLUDED.result_id, call_id = EXCLUDED.call_id, run_id = EXCLUDED.run_id, name = EXCLUDED.name,
			criterion = EXCLUDED.criterion, source = EXCLUDED.source, rubric = EXCLUDED.rubric,
			rubric_version = EXCLUDED.rubric_version, judge = EXCLUDED.judge, judge_version = EXCLUDED.judge_version,
			judge_model_version = EXCLUDED.judge_model_version, labeler = EXCLUDED.labeler, state = EXCLUDED.state,
			choice = EXCLUDED.choice, codes = EXCLUDED.codes, value = EXCLUDED.value, reason = EXCLUDED.reason,
			comment = EXCLUDED.comment, output_mac = EXCLUDED.output_mac, created_at = EXCLUDED.created_at
		RETURNING id, created_at`,
		id, sc.Project, nullID(sc.ResultID), sc.CallID, nullID(sc.RunID), sc.Name, sc.Criterion, sc.Source,
		sc.Rubric, sc.RubricVersion, sc.Judge, sc.JudgeVersion, sc.JudgeModelVersion, sc.Labeler, sc.State, sc.Choice,
		codesJSON, sc.Value, reason, comment, sc.OutputMAC, nullText(sc.ExternalID)).Scan(&sc.ID, &createdAt)
	if err != nil {
		return pgError(err, "", "score "+id+" already exists")
	}
	sc.CreatedAt = createdAt.UTC()
	return nil
}

// ListCallScores answers every score on one call of project, whatever its source, oldest first,
// with reasons and comments opened. A call with none answers an empty slice.
func (s *PG) ListCallScores(ctx context.Context, k core.EvalKeys, project, callID string) ([]core.Score, error) {
	if callID == "" {
		return []core.Score{}, nil
	}
	return s.ListScores(ctx, k, project, core.ScoreFilter{CallID: callID})
}
