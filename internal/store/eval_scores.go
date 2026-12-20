// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Scores apps post on calls, traces, spans and sessions. A score with an external id replaces the
// score its project already holds under that id, so an app that sends a score twice stores it once.
// Only an app's own score is replaced: an imported score or one on a run result that holds the id is
// ErrConflict.

// targetScorePage is the most scores ListTargetScores and a page of ListTargetScorePage answer. Tests lower it.
var targetScorePage = 1000

// UpsertCallScores writes scores in one transaction, each with its reason and comment sealed. A
// score whose external id the project already holds on a feedback score with no result replaces
// that score whole and keeps its id; any other score holding the id makes the batch ErrConflict.
// Inside one call the last score with an external id wins. It writes each score's stored ID and
// CreatedAt back into scores and answers how many rows it wrote. A score that names no call, trace
// or session, or a span without its trace, is ErrInvalid. Keys that are not set refuse only a
// score with a reason or a comment.
func (s *PG) UpsertCallScores(ctx context.Context, k core.EvalKeys, scores []core.Score) (upserted int, err error) {
	text := false
	for i, sc := range scores {
		switch {
		case sc.CallID == "" && sc.TraceID == "" && sc.SessionID == "":
			return 0, core.Errorf(core.ErrInvalid, "scores[%d]: a score needs a call, a trace or a session", i)
		case sc.SpanID != "" && sc.TraceID == "":
			return 0, core.Errorf(core.ErrInvalid, "scores[%d]: a score on a span needs its trace", i)
		case sc.CallID != "" && !core.ValidID(sc.CallID):
			return 0, core.Errorf(core.ErrInvalid, "scores[%d]: a score on a call needs a call id", i)
		}
		text = text || sc.Reason != "" || sc.Comment != ""
	}
	if text && !k.Ready() {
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
	// Write the kept scores in external id order, so two batches that share ids lock their rows in
	// the same order and cannot deadlock. Each answer is written back by index, and each score's
	// created_at is the batch's start plus its index in microseconds, so a batch still lists in
	// request order.
	order := make([]int, 0, len(scores))
	for i, sc := range scores {
		if sc.ExternalID == "" || last[sc.ExternalID] == i {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return strings.Compare(scores[a].ExternalID, scores[b].ExternalID) })
	err = s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		upserted = 0
		kept := make([]core.Score, len(order)) // the scores written, with no text where scoreText drops it
		for j, i := range order {
			kept[j] = scores[i]
		}
		if err := scoreText(ctx, tx, kept); err != nil {
			return err
		}
		var start time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&start); err != nil {
			return err
		}
		for j, i := range order {
			sc := &kept[j]
			if err := upsertCallScore(ctx, tx, k, sc, start.Add(time.Duration(i)*time.Microsecond)); err != nil {
				return err
			}
			scores[i].ID, scores[i].CreatedAt = sc.ID, sc.CreatedAt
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

// upsertCallScore writes one score in tx with created_at at, and sets its stored id and created time. It
// replaces only a feedback score with no result: an imported score, or one on a run result, under the
// same external id is ErrConflict, so a posted score cannot take it from its run.
func upsertCallScore(ctx context.Context, tx pgx.Tx, k core.EvalKeys, sc *core.Score, at time.Time) error {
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
		comment, output_mac, external_id, created_at, trace_id, span_id, session_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $26,
			$23, $24, $25)
		ON CONFLICT (project, external_id) WHERE external_id IS NOT NULL DO UPDATE SET
			result_id = EXCLUDED.result_id, call_id = EXCLUDED.call_id, run_id = EXCLUDED.run_id, name = EXCLUDED.name,
			trace_id = EXCLUDED.trace_id, span_id = EXCLUDED.span_id, session_id = EXCLUDED.session_id,
			criterion = EXCLUDED.criterion, source = EXCLUDED.source, rubric = EXCLUDED.rubric,
			rubric_version = EXCLUDED.rubric_version, judge = EXCLUDED.judge, judge_version = EXCLUDED.judge_version,
			judge_model_version = EXCLUDED.judge_model_version, labeler = EXCLUDED.labeler, state = EXCLUDED.state,
			choice = EXCLUDED.choice, codes = EXCLUDED.codes, value = EXCLUDED.value, reason = EXCLUDED.reason,
			comment = EXCLUDED.comment, output_mac = EXCLUDED.output_mac, created_at = EXCLUDED.created_at
			WHERE eval_scores.source = 'feedback' AND eval_scores.result_id IS NULL
		RETURNING id, created_at`,
		id, sc.Project, nullID(sc.ResultID), nullID(sc.CallID), nullID(sc.RunID), sc.Name, sc.Criterion, sc.Source,
		sc.Rubric, sc.RubricVersion, sc.Judge, sc.JudgeVersion, sc.JudgeModelVersion, sc.Labeler, sc.State, sc.Choice,
		codesJSON, sc.Value, reason, comment, sc.OutputMAC, nullText(sc.ExternalID),
		nullText(sc.TraceID), nullText(sc.SpanID), nullText(sc.SessionID), at).Scan(&sc.ID, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) { // the DO UPDATE's WHERE kept the row as it was
		return core.Errorf(core.ErrConflict, "external_id %q belongs to an imported score or one on a run result, which a posted score cannot replace", sc.ExternalID)
	}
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

// ListTargetScores answers the scores on a trace (its own, its spans' and its calls'), on one span of
// it (the span's and its call's) or on a session, oldest first, at most 1,000, with reasons and
// comments opened: the first page of ListTargetScorePage. A target with none answers an empty slice;
// naming no target is ErrInvalid.
func (s *PG) ListTargetScores(ctx context.Context, k core.EvalKeys, project string, t core.ScoreTarget) ([]core.Score, error) {
	scores, _, err := s.ListTargetScorePage(ctx, k, project, t, "")
	return scores, err
}

// ListTargetScorePage answers one page of ListTargetScores: the scores after the cursor after ("" for the
// first page) in created_at, then id, order, at most 1,000, and the cursor of the next page ("" on the
// last). The cursor holds the last score's created_at and id, so a page still follows when that score was
// withdrawn meanwhile. A cursor this server did not answer is ErrInvalid.
func (s *PG) ListTargetScorePage(ctx context.Context, k core.EvalKeys, project string, t core.ScoreTarget, after string) ([]core.Score, string, error) {
	if !k.Ready() {
		return nil, "", errEvalKeysNotReady
	}
	var where string
	args := []any{project}
	switch {
	case t.SessionID != "":
		where, args = `project = $1 AND session_id = $2`, append(args, t.SessionID)
	case t.TraceID != "" && t.SpanID == "":
		where, args = `project = $1 AND (trace_id = $2
			OR call_id IN (SELECT call_id FROM calls WHERE project = $1 AND trace_id = $2))`, append(args, t.TraceID)
	case t.TraceID != "":
		where, args = `project = $1 AND ((trace_id = $2 AND span_id = $3)
			OR call_id = (SELECT c.call_id FROM spans s JOIN calls c ON c.project = s.project AND c.id = s.call_id
				WHERE s.project = $1 AND s.trace_id = $2 AND s.span_id = $3 LIMIT 1))`, append(args, t.TraceID, t.SpanID)
	default:
		return nil, "", core.Errorf(core.ErrInvalid, "name a trace or a session")
	}
	if after != "" {
		at, id, err := decodeCursor(after)
		if err != nil {
			return nil, "", err
		}
		args = append(args, at, id)
		where += fmt.Sprintf(` AND (created_at, id) > ($%d, $%d::uuid)`, len(args)-1, len(args))
	}
	page := targetScorePage
	scores, err := s.queryScores(ctx, k, project, where+` ORDER BY created_at, id LIMIT `+strconv.Itoa(page+1), args...)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(scores) > page {
		scores = scores[:page]
		last := scores[page-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(last.CreatedAt.Format(time.RFC3339Nano) + "|" + last.ID))
	}
	return scores, next, nil
}

// DeleteScore deletes one score an app posted (source feedback, on no run result) of project, by its id, or by
// its external id when id is "". It is gone at once from every list, eval readout and A/B score sum, which all
// read eval_scores. A stored A/B report keeps counting it until the report is computed again, so it answers
// the score's name and, when it was on a call of an experiment, the experiment and the first and last start of
// the call's rows in it. None in project is ErrNotFound; a score of another source, or on a run result, is
// ErrConflict and stays, as UpsertCallScores keeps it.
func (s *PG) DeleteScore(ctx context.Context, project, id, externalID string) (core.WithdrawnScore, error) {
	var gone core.WithdrawnScore
	where, key, missing := `id = $2::uuid`, id, "score "+id+" does not exist"
	if id == "" {
		where, key, missing = `external_id = $2`, externalID, "no score has this external_id"
	}
	if key == "" || id != "" && !core.ValidID(id) {
		return gone, core.Errorf(core.ErrNotFound, "%s", missing)
	}
	var found, deleted int
	var experiment *string
	var first, last *time.Time
	// The delete checks the source again, so a score another write replaced meanwhile goes only if it is still
	// an app's own. An id and a project's external id each name one score at most.
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `WITH s AS (SELECT id FROM eval_scores WHERE project = $1 AND `+where+`),
			d AS (DELETE FROM eval_scores e USING s WHERE e.id = s.id AND e.source = 'feedback' AND e.result_id IS NULL
				RETURNING e.name, e.call_id),
			x AS (SELECT min(r.experiment) AS experiment, min(r.started_at) AS first, max(r.started_at) AS last
				FROM d JOIN calls r ON r.call_id = d.call_id WHERE r.project = $1 AND r.experiment <> '')
			SELECT (SELECT count(*) FROM s), (SELECT count(*) FROM d), coalesce((SELECT name FROM d), ''),
				x.experiment, x.first, x.last FROM x`, project, key).Scan(&found, &deleted, &gone.Name, &experiment, &first, &last)
	})
	switch {
	case err != nil:
		return core.WithdrawnScore{}, err
	case found == 0:
		return core.WithdrawnScore{}, core.Errorf(core.ErrNotFound, "%s", missing)
	case deleted == 0:
		return core.WithdrawnScore{}, core.Errorf(core.ErrConflict, "only a score an app posted can be withdrawn: this one is a judge, human, code or imported score, or on a run result")
	}
	if experiment != nil && first != nil && last != nil {
		gone.Experiment, gone.First, gone.Last = *experiment, first.UTC(), last.UTC()
	}
	return gone, nil
}

// scoreText drops the reason and the comment of each score on a trace that is capture off, on a call of such a trace,
// or on a session with such a trace (textOffTargets): with capture off, bobr keeps no text of a trace, and a reason may
// quote the user. Its trace's lock is held until tx ends, so a span write that turns the trace capture off at the same
// time comes first and is seen, or comes after and clears them.
func scoreText(ctx context.Context, tx pgx.Tx, scores []core.Score) error {
	targets := make([]textTarget, 0, len(scores))
	for _, sc := range scores {
		if sc.Reason != "" || sc.Comment != "" {
			targets = append(targets, textTarget{sc.Project, sc.TraceID, sc.SessionID, sc.CallID})
		}
	}
	off, err := textOffTargets(ctx, tx, targets)
	if err != nil {
		return err
	}
	for i := range scores {
		if sc := &scores[i]; off.holds(textTarget{sc.Project, sc.TraceID, sc.SessionID, sc.CallID}) {
			sc.Reason, sc.Comment = "", ""
		}
	}
	return nil
}
