// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// runCaseCursor starts every cursor RunCaseStates answers, before the last case id of the page.
const runCaseCursor = "case|"

// runCaseStatesSQL reads a run's cases: per side the mean of its scored repeats ($3 item_pass), whether a repeat
// errored or was a grader error, and repeat 0's status; per case whether it changed against the baseline $4,
// failed on a side or had an error. A case is held out when any of its results is. $5 is whether held-out cases
// are seen; $6 the show filter; $7 the last case id of the page before ("" for the first); $8 the page size plus
// one (NULL for every case). $9 reads the code score in place of the score: the mean of the repeats that have one,
// as the summary's code score is. On the code score a grader error is a code check's alone: a judge's is not
// counted, as the case's answer leaves it out. Every row carries the counts; with an empty page, one row carries
// them alone.
const runCaseStatesSQL = `
WITH items AS (
  SELECT case_id, candidate, max(split) AS split,
         avg(CASE WHEN $9::boolean THEN code_score ELSE score END) FILTER (WHERE status NOT IN ('error', 'skipped') AND
           CASE WHEN $9::boolean THEN code_score IS NOT NULL ELSE state = 'scored' AND score IS NOT NULL END) AS mean,
         bool_or(status = 'error') AS errored,
         bool_or(CASE WHEN $9::boolean
           THEN EXISTS (SELECT 1 FROM eval_scores s WHERE s.result_id = eval_results.id AND s.project = eval_results.project
             AND s.source = 'code' AND s.state = 'grader_error')
           ELSE state = 'grader_error' END) AS grader_error,
         coalesce(min(status) FILTER (WHERE repeat = 0), min(status)) AS first_status
  FROM eval_results
  WHERE project = $1 AND run_id = $2
  GROUP BY case_id, candidate
), cases AS (
  SELECT i.case_id, max(i.split) AS split,
         coalesce(bool_or(i.candidate <> $4::text AND (i.mean >= $3::float8) <> (b.mean >= $3::float8)), false) AS changed,
         coalesce(bool_or(i.mean < $3::float8), false) AS failed,
         bool_or(i.errored OR i.grader_error) AS errors,
         jsonb_agg(jsonb_build_object('candidate', i.candidate, 'score', i.mean, 'errored', i.errored,
           'grader_error', i.grader_error, 'status', i.first_status) ORDER BY i.candidate COLLATE "C") AS sides
  FROM items i LEFT JOIN items b ON b.case_id = i.case_id AND b.candidate = $4::text
  GROUP BY i.case_id
), visible AS (
  SELECT * FROM cases WHERE $5::boolean OR split <> 'holdout'
), counts AS (
  SELECT count(*) AS all_n, count(*) FILTER (WHERE changed) AS changed_n, count(*) FILTER (WHERE failed) AS failed_n,
         count(*) FILTER (WHERE errors) AS errors_n, (SELECT count(*) FROM cases) - count(*) AS hidden_n
  FROM visible
), page AS (
  SELECT * FROM visible
  WHERE CASE $6::text WHEN 'changed' THEN changed WHEN 'failed' THEN failed WHEN 'errors' THEN errors ELSE true END
    AND case_id COLLATE "C" > $7::text COLLATE "C"
  ORDER BY case_id COLLATE "C"
  LIMIT $8::bigint
)
SELECT c.all_n, c.changed_n, c.failed_n, c.errors_n, c.hidden_n, p.case_id, p.split, p.changed, p.failed, p.errors, p.sides
FROM counts c LEFT JOIN page p ON true
ORDER BY p.case_id COLLATE "C"`

// RunCaseStates answers the page of the run's cases q picks, by case id, and the counts over every case the
// caller sees. A cursor it did not answer is ErrInvalid.
func (s *PG) RunCaseStates(ctx context.Context, project, runID string, q core.RunCaseQuery) (core.RunCaseStatePage, error) {
	page := core.RunCaseStatePage{Cases: []core.RunCaseState{}}
	if !core.ValidID(runID) {
		return page, runNotFound(runID)
	}
	after := ""
	if q.Cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		if after = strings.TrimPrefix(string(b), runCaseCursor); err != nil || after == "" || after == string(b) {
			return page, core.Errorf(core.ErrInvalid, "cursor %q is not a cursor of this run's cases", q.Cursor)
		}
	}
	var limit *int
	if q.Limit > 0 {
		n := q.Limit + 1
		limit = &n
	}
	rows, _ := s.pool.Query(ctx, runCaseStatesSQL, project, runID, q.ItemPass, q.Baseline, q.Holdout, q.Show, after, limit,
		q.Measure == core.MeasureCodeScore)
	got, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.RunCaseState, error) {
		var c core.RunCaseState
		var caseID, split *string
		var changed, failed, errs *bool
		var sides []byte
		if err := row.Scan(&page.Counts.All, &page.Counts.Changed, &page.Counts.Failed, &page.Counts.Errors, &page.Counts.Hidden,
			&caseID, &split, &changed, &failed, &errs, &sides); err != nil || caseID == nil {
			return c, err
		}
		c.CaseID, c.Split, c.Changed, c.Failed, c.Errors = *caseID, *split, *changed, *failed, *errs
		if err := json.Unmarshal(sides, &c.Sides); err != nil {
			return c, fmt.Errorf("run %s case %s: its sides do not decode", runID, c.CaseID)
		}
		return c, nil
	})
	if err != nil {
		return core.RunCaseStatePage{}, err
	}
	for _, c := range got {
		if c.CaseID != "" { // the row of an empty page carries the counts only
			page.Cases = append(page.Cases, c)
		}
	}
	if q.Limit > 0 && len(page.Cases) > q.Limit {
		page.Cases = page.Cases[:q.Limit]
		page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(runCaseCursor + page.Cases[q.Limit-1].CaseID))
	}
	return page, nil
}

// RunCaseResults answers repeat 0's result of every candidate on caseIDs, by case id then candidate, each with
// its output opened (nil when none is stored) and its scores, their reasons opened.
func (s *PG) RunCaseResults(ctx context.Context, k core.EvalKeys, project, runID string, caseIDs []string) ([]core.EvalResult, error) {
	if !k.Ready() {
		return nil, errEvalKeysNotReady
	}
	if len(caseIDs) == 0 || !core.ValidID(runID) {
		return []core.EvalResult{}, nil
	}
	type sealed struct {
		r      core.EvalResult
		output []byte
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+resultColumns+`, output FROM eval_results
		WHERE project = $1 AND run_id = $2 AND repeat = 0 AND case_id = ANY($3::text[])
		ORDER BY case_id COLLATE "C", candidate COLLATE "C"`, project, runID, caseIDs)
	got, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sealed, error) {
		var sr sealed
		r, err := scanResult(scanWithTail{row: row, tail: []any{&sr.output}})
		sr.r = r
		return sr, err
	})
	if err != nil {
		return nil, err
	}
	out, ids, at := make([]core.EvalResult, len(got)), make([]string, len(got)), make(map[string]int, len(got))
	for i, sr := range got {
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
		out[i], ids[i], at[r.ID] = r, r.ID, i
	}
	if len(ids) == 0 {
		return out, nil
	}
	scores, err := s.queryScores(ctx, k, project, `project = $1 AND result_id = ANY($2::uuid[]) ORDER BY created_at, id`, project, ids)
	if err != nil {
		return nil, err
	}
	for _, sc := range scores {
		if i, ok := at[sc.ResultID]; ok {
			out[i].Scores = append(out[i].Scores, sc)
		}
	}
	return out, nil
}
