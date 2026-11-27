// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The label queue: one row per (rubric, output), served by priority, then age. A person takes the
// next item under a lock, and a submit writes the person's scores, counts the label and keeps the
// labelled example in labels.<rubric>, in one transaction. Item rows hold ids, names and counts only.

// labelColumns is every column of eval_label_items, in the order scanLabelItem reads them.
const labelColumns = `id, project, rubric, subject_key, result_id, call_id, priority, reason, labels_needed,
	labels_done, labelers, locked_by, locked_until, status, created_at, trace_id, session_id`

// labelOrder is the queue order: priority, highest first, then age, oldest first.
const labelOrder = `ORDER BY priority DESC, created_at, id`

func labelNotFound(id string) error {
	return core.Errorf(core.ErrNotFound, "label item %s not found", id)
}

func scanLabelItem(row pgx.Row) (core.LabelItem, error) {
	var it core.LabelItem
	var resultID, callID, lockedBy, traceID, sessionID *string
	var labelers []byte
	err := row.Scan(&it.ID, &it.Project, &it.Rubric, &it.SubjectKey, &resultID, &callID, &it.Priority, &it.Reason,
		&it.LabelsNeeded, &it.LabelsDone, &labelers, &lockedBy, &it.LockedUntil, &it.Status, &it.CreatedAt, &traceID, &sessionID)
	if err != nil {
		return it, err
	}
	for _, f := range []struct {
		from *string
		to   *string
	}{{resultID, &it.ResultID}, {callID, &it.CallID}, {lockedBy, &it.LockedBy}, {traceID, &it.TraceID}, {sessionID, &it.SessionID}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if err := json.Unmarshal(labelers, &it.Labelers); err != nil {
		return it, fmt.Errorf("label item %s: its labelers do not decode", it.ID)
	}
	if len(it.Labelers) == 0 {
		it.Labelers = nil
	}
	if it.LockedUntil != nil {
		u := it.LockedUntil.UTC()
		it.LockedUntil = &u
	}
	it.CreatedAt = it.CreatedAt.UTC()
	return it, nil
}

// EnqueueLabels inserts items in one transaction, each pending with a new id when it has none. An
// item whose (project, rubric, subject key) is queued already is left out; added counts the others.
// created_at is the clock at each insert, so items of one call keep their order in the queue.
func (s *PG) EnqueueLabels(ctx context.Context, items []core.LabelItem) (added int, err error) {
	for _, it := range items {
		switch {
		case it.Project == "" || it.Rubric == "" || it.SubjectKey == "" || it.Reason == "":
			return 0, core.Errorf(core.ErrInvalid, "a label item needs a project, a rubric, a subject key and a reason")
		case it.ResultID == "" && it.CallID == "" && it.TraceID == "" && it.SessionID == "":
			return 0, core.Errorf(core.ErrInvalid, "label item %s needs a result, a call, a trace or a session", it.SubjectKey)
		}
	}
	err = s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		added = 0
		for _, it := range items {
			if it.ID == "" {
				it.ID = core.NewID()
			}
			tag, err := tx.Exec(ctx, `INSERT INTO eval_label_items (id, project, rubric, subject_key, result_id, call_id,
				priority, reason, labels_needed, status, created_at, trace_id, session_id)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'pending', clock_timestamp(), $10, $11)
				ON CONFLICT (project, rubric, subject_key) DO NOTHING`,
				it.ID, it.Project, it.Rubric, it.SubjectKey, nullID(it.ResultID), nullID(it.CallID), it.Priority, it.Reason,
				max(it.LabelsNeeded, 1), nullID(it.TraceID), nullID(it.SessionID))
			if err != nil {
				return pgError(err, "", fmt.Sprintf("label item %s already exists", it.ID))
			}
			added += int(tag.RowsAffected())
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return added, nil
}

// NextLabel answers the item person holds a valid lock on, else locks the first free pending item
// (no lock, or an expired one) in queue order that person has not labelled, until now plus lock.
// Items another transaction is taking are skipped, so two people never get the same one.
func (s *PG) NextLabel(ctx context.Context, project, rubric, person string, lock time.Duration) (*core.LabelItem, error) {
	if person == "" {
		return nil, core.Errorf(core.ErrInvalid, "a label needs a person")
	}
	var out *core.LabelItem
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		out = nil
		it, err := scanLabelItem(tx.QueryRow(ctx, `SELECT `+labelColumns+` FROM eval_label_items
			WHERE project = $1 AND rubric = $2 AND status = 'pending' AND locked_by = $3 AND locked_until > now()
			`+labelOrder+` LIMIT 1 FOR UPDATE`, project, rubric, person))
		switch {
		case err == nil:
			out = &it
			return nil
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		var id string
		err = tx.QueryRow(ctx, `SELECT id FROM eval_label_items
			WHERE project = $1 AND rubric = $2 AND status = 'pending' AND (locked_until IS NULL OR locked_until <= now())
			AND NOT labelers @> jsonb_build_array($3::text)
			`+labelOrder+` LIMIT 1 FOR UPDATE SKIP LOCKED`, project, rubric, person).Scan(&id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil
		case err != nil:
			return err
		}
		it, err = scanLabelItem(tx.QueryRow(ctx, `UPDATE eval_label_items
			SET locked_by = $3, locked_until = now() + make_interval(secs => $4::double precision)
			WHERE project = $1 AND id = $2 RETURNING `+labelColumns, project, id, person, lock.Seconds()))
		if err != nil {
			return err
		}
		out = &it
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SubmitLabel writes scores, counts a.Actor's label on the item, clears its lock (done once it has
// the labels it needs), creates labels.<rubric> when it is missing and upserts example into it, with
// the dataset's change row, in one transaction. The item must be pending and locked by a.Actor,
// whether or not the lock has expired; else the answer wraps core.ErrConflict.
func (s *PG) SubmitLabel(ctx context.Context, k core.EvalKeys, project, itemID string, scores []core.Score, example *core.Case, a core.Audit) (*core.LabelItem, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	if !k.Ready() {
		return nil, errEvalKeysNotReady
	}
	if example == nil {
		return nil, core.Errorf(core.ErrInvalid, "a label needs its example")
	}
	if !core.ValidID(itemID) {
		return nil, labelNotFound(itemID)
	}
	var out *core.LabelItem
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		it, err := scanLabelItem(tx.QueryRow(ctx, `SELECT `+labelColumns+` FROM eval_label_items
			WHERE project = $1 AND id = $2 FOR UPDATE`, project, itemID))
		if err != nil {
			return pgError(err, fmt.Sprintf("label item %s not found", itemID), "")
		}
		switch {
		case it.Status != core.LabelPending:
			return core.Errorf(core.ErrConflict, "label item %s is %s", itemID, it.Status)
		case it.LockedBy != a.Actor:
			return core.Errorf(core.ErrConflict, "label item %s is not taken by %s: take it with next first", itemID, a.Actor)
		}
		for i := range scores {
			scores[i].Project = project
		}
		if err := insertScores(ctx, tx, k, scores); err != nil {
			return err
		}
		it, err = scanLabelItem(tx.QueryRow(ctx, `UPDATE eval_label_items
			SET labels_done = labels_done + 1, labelers = labelers || jsonb_build_array($3::text),
				locked_by = NULL, locked_until = NULL,
				status = CASE WHEN labels_done + 1 >= labels_needed THEN 'done' ELSE 'pending' END
			WHERE project = $1 AND id = $2 RETURNING `+labelColumns, project, itemID, a.Actor))
		if err != nil {
			return err
		}
		if err := putLabelExample(ctx, tx, k, project, it.Rubric, example, a); err != nil {
			return err
		}
		out = &it
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// putLabelExample creates the labels dataset of rubric when it is missing (or revives a deleted one)
// and upserts example into it as PutCases does, in tx, with one change row from before to after. The
// dataset's subject is the example's: trace for a case with a transcript of a trace, session for one of a
// session, else call.
func putLabelExample(ctx context.Context, tx pgx.Tx, k core.EvalKeys, project, rubric string, example *core.Case, a core.Audit) error {
	name := core.LabelsDataset(rubric)
	before, err := snapshotDataset(ctx, tx, project, name)
	if err != nil {
		return err
	}
	subject := core.SubjectCall
	switch {
	case example.Trace != nil && example.Meta.TraceID != "":
		subject = core.SubjectTrace
	case example.Trace != nil && example.Meta.SessionID != "":
		subject = core.SubjectSession
	}
	if before == nil {
		d := core.Dataset{Name: name, Kind: core.DatasetLabels, Subject: subject, Rubric: rubric}
		if err := checkDataset(d); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO eval_datasets (project, name, kind, rubric, subject, created_at) VALUES ($1, $2, $3, $4, $5, now())
			ON CONFLICT (project, name) DO UPDATE SET deleted = false, kind = EXCLUDED.kind, operation = '', rubric = EXCLUDED.rubric,
				subject = EXCLUDED.subject, description = '', created_at = now()`, project, name, d.Kind, d.Rubric, d.Subject); err != nil {
			return pgError(err, "", "")
		}
	} else if before.Kind != core.DatasetLabels {
		return core.Errorf(core.ErrConflict, "dataset %s is not a labels dataset", name)
	} else if have := cmp.Or(before.Subject, core.SubjectCall); have != subject {
		return core.Errorf(core.ErrConflict, "dataset %s holds %s cases, not %s cases", name, have, subject)
	}
	batch, err := prepareCases(k, project, []core.Case{*example})
	if err != nil {
		return err
	}
	p := batch[0]
	now, err := txNow(ctx, tx)
	if err != nil {
		return err
	}
	var have string
	err = tx.QueryRow(ctx, `SELECT content_mac FROM eval_cases WHERE project = $1 AND dataset = $2 AND id = $3 AND valid_to IS NULL`,
		project, name, p.id).Scan(&have)
	switch {
	case err == nil && have == p.mac:
		return nil // the same example is kept already
	case err == nil:
		if _, err := tx.Exec(ctx, `UPDATE eval_cases SET valid_to = $4 WHERE project = $1 AND dataset = $2 AND id = $3 AND valid_to IS NULL`,
			project, name, p.id, now); err != nil {
			return err
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	sealed := make([][]byte, 4)
	for i, f := range []struct {
		field core.EvalField
		plain []byte
	}{{core.FieldCaseInput, p.in}, {core.FieldCaseExpected, p.exp}, {core.FieldCaseRecorded, p.rec}, {core.FieldCaseTrace, p.tr}} {
		if sealed[i], err = k.Seal(project, f.field, f.plain); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO eval_cases (project, dataset, id, valid_from, split, content_mac, input, expected, recorded, meta, trace)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		project, name, p.id, now, core.LabelSplit(p.sourceForLabel), p.mac, sealed[0], sealed[1], sealed[2], string(p.meta), sealed[3]); err != nil {
		return err
	}
	after, err := snapshotDataset(ctx, tx, project, name)
	if err != nil {
		return err
	}
	_, err = evalChange(ctx, tx, project, core.KindDataset, name, before, after, a)
	return err
}

// SkipLabel marks a pending item person has taken skipped and clears its lock. Labels it had stay.
func (s *PG) SkipLabel(ctx context.Context, project, itemID, person string) error {
	return s.endLabel(ctx, project, itemID, core.LabelSkipped, ` AND locked_by = $3`, person)
}

// ExpireLabel marks a pending item expired and clears its lock: its text is gone.
func (s *PG) ExpireLabel(ctx context.Context, project, id string) error {
	return s.endLabel(ctx, project, id, core.LabelExpired, ``)
}

// endLabel sets a pending item's status and clears its lock where cond (on parameters $3 on) holds.
// No such item answers ErrNotFound when the id is unknown, else ErrConflict.
func (s *PG) endLabel(ctx context.Context, project, id, status, cond string, args ...any) error {
	if !core.ValidID(id) {
		return labelNotFound(id)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE eval_label_items SET status = '`+status+`', locked_by = NULL, locked_until = NULL
		WHERE project = $1 AND id = $2 AND status = 'pending'`+cond, append([]any{project, id}, args...)...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	it, err := s.GetLabelItem(ctx, project, id)
	if err != nil {
		return err
	}
	if it.Status != core.LabelPending {
		return core.Errorf(core.ErrConflict, "label item %s is %s", id, it.Status)
	}
	return core.Errorf(core.ErrConflict, "label item %s is not taken by this person", id)
}

// GetLabelItem answers one item; an error wrapping ErrNotFound when there is none.
func (s *PG) GetLabelItem(ctx context.Context, project, id string) (*core.LabelItem, error) {
	if !core.ValidID(id) {
		return nil, labelNotFound(id)
	}
	it, err := scanLabelItem(s.pool.QueryRow(ctx, `SELECT `+labelColumns+` FROM eval_label_items WHERE project = $1 AND id = $2`, project, id))
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("label item %s not found", id), "")
	}
	return &it, nil
}

// LabelQueues counts each rubric's items by status, by rubric name. Locked counts the pending items
// under a valid lock.
func (s *PG) LabelQueues(ctx context.Context, project string) ([]core.LabelQueue, error) {
	rows, _ := s.pool.Query(ctx, `SELECT rubric, count(*) FILTER (WHERE status = 'pending'), count(*) FILTER (WHERE status = 'done'),
		count(*) FILTER (WHERE status = 'skipped'), count(*) FILTER (WHERE status = 'pending' AND locked_until > now())
		FROM eval_label_items WHERE project = $1 GROUP BY rubric ORDER BY rubric COLLATE "C"`, project)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.LabelQueue, error) {
		var q core.LabelQueue
		err := row.Scan(&q.Rubric, &q.Pending, &q.Done, &q.Skipped, &q.Locked)
		return q, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.LabelQueue{}
	}
	return out, nil
}

// CountOnlineLabels counts the items of rubric created since then whose result belongs to an online or
// trace_online run of suite.
func (s *PG) CountOnlineLabels(ctx context.Context, project, rubric, suite string, since time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM eval_label_items i
		JOIN eval_results r ON r.id = i.result_id AND r.project = i.project
		JOIN eval_runs u ON u.id = r.run_id AND u.project = i.project
		WHERE i.project = $1 AND i.rubric = $2 AND u.kind IN ('online', 'trace_online') AND u.suite = $3 AND i.created_at >= $4`,
		project, rubric, suite, since).Scan(&n)
	return n, err
}
