// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

var _ core.JudgeVerdictReader = (*PG)(nil)

// RecentJudgeScores answers one judge version's scores newest first (see core.JudgeVerdictReader). It names
// source = 'judge' as a literal so the planner can use the partial index eval_scores_verdict (0500): one range scan
// over the version's scores, then a sort.
func (s *PG) RecentJudgeScores(ctx context.Context, k core.EvalKeys, project, judge string, version int64, cursor string, limit int) ([]core.JudgeScoreRow, string, error) {
	if !k.Ready() {
		return nil, "", errEvalKeysNotReady
	}
	if limit < 1 {
		return nil, "", core.Errorf(core.ErrInvalid, "limit must be at least 1")
	}
	args := []any{project, judge, version}
	tail := `project = $1 AND judge = $2 AND judge_version = $3 AND source = 'judge'`
	if cursor != "" {
		if !core.ValidID(cursor) {
			return nil, "", core.Errorf(core.ErrInvalid, "cursor %q is not a score id", cursor)
		}
		args = append(args, cursor)
		tail += ` AND (created_at, id) < (SELECT created_at, id FROM eval_scores WHERE project = $1 AND id = $4)`
	}
	args = append(args, limit+1)
	tail += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))
	scores, err := s.queryScores(ctx, k, project, tail, args...)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(scores) > limit {
		scores = scores[:limit]
		next = scores[limit-1].ID
	}
	results, err := s.judgedResults(ctx, k, project, scores)
	if err != nil {
		return nil, "", err
	}
	rows := make([]core.JudgeScoreRow, 0, len(scores))
	for _, sc := range scores {
		row := core.JudgeScoreRow{Score: sc}
		if r, ok := results[sc.ResultID]; ok {
			row.Candidate, row.CaseID, row.Split, row.Output, row.OutputExpiresAt = r.Candidate, r.CaseID, r.Split, r.Output, r.OutputExpiresAt
		}
		rows = append(rows, row)
	}
	return rows, next, nil
}

// judgedResults answers, by id, the results the scores are on, with only their candidate, case, split, opened output
// and output expiry.
func (s *PG) judgedResults(ctx context.Context, k core.EvalKeys, project string, scores []core.Score) (map[string]core.EvalResult, error) {
	var ids []string
	for _, sc := range scores {
		if sc.ResultID != "" {
			ids = append(ids, sc.ResultID)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	out := make(map[string]core.EvalResult, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	type sealedResult struct {
		r      core.EvalResult
		output []byte
	}
	rows, _ := s.pool.Query(ctx, `SELECT id, candidate, case_id, split, output, output_expires_at FROM eval_results
		WHERE project = $1 AND id = ANY($2::uuid[])`, project, ids)
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sealedResult, error) {
		var sr sealedResult
		err := row.Scan(&sr.r.ID, &sr.r.Candidate, &sr.r.CaseID, &sr.r.Split, &sr.output, &sr.r.OutputExpiresAt)
		return sr, err
	})
	if err != nil {
		return nil, err
	}
	for _, sr := range list {
		r := sr.r
		if sr.output != nil {
			plain, err := k.Open(project, core.FieldResultOutput, sr.output)
			if err != nil {
				return nil, fmt.Errorf("result %s: %s does not open", r.ID, core.FieldResultOutput)
			}
			r.Output = new(core.Response)
			if err := json.Unmarshal(plain, r.Output); err != nil {
				return nil, fmt.Errorf("result %s: %s is not a response", r.ID, core.FieldResultOutput)
			}
		}
		out[r.ID] = r
	}
	return out, nil
}
