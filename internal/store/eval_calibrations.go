// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Calibrations: one row per measurement of a judge version against people's labels. A calibration that
// moves the judge's status is written with its judge_status change row, in one transaction.

const (
	calibrationColumns = `id::text, project, judge, judge_version, rubric_version, judge_model_version,
		coalesce(run_id::text, ''), metrics, status, reason, created_at`
	defaultCalibrations = 20
	maxCalibrations     = 200
)

func scanCalibration(row pgx.Row) (core.Calibration, error) {
	var c core.Calibration
	var metrics []byte
	if err := row.Scan(&c.ID, &c.Project, &c.Judge, &c.JudgeVersion, &c.RubricVersion, &c.JudgeModelVersion,
		&c.RunID, &metrics, &c.Status, &c.Reason, &c.CreatedAt); err != nil {
		return c, err
	}
	if err := json.Unmarshal(metrics, &c.Metrics); err != nil {
		return c, fmt.Errorf("calibration %s: its metrics do not decode: %w", c.ID, err)
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return c, nil
}

// PutCalibration writes c, and statusChange (a judge_status change row) in the same transaction when it
// is not nil; then it sets statusChange's ID and CreatedAt from the inserted row. prev is the id of the
// judge version's latest calibration the caller read, "" for none. The transaction holds the project's
// write lock, so two calibrations of one judge take turns: when the latest is not prev, the caller's
// status change was read against an older calibration, nothing is written and the answer wraps
// core.ErrConflict.
func (s *PG) PutCalibration(ctx context.Context, c core.Calibration, prev string, statusChange *core.Change) error {
	if !core.ValidID(c.ID) {
		return core.Errorf(core.ErrInvalid, "calibration id %q is not an id", c.ID)
	}
	if c.RunID != "" && !core.ValidID(c.RunID) {
		return core.Errorf(core.ErrInvalid, "calibration %s: run %q is not a run id", c.ID, c.RunID)
	}
	metrics, err := json.Marshal(c.Metrics)
	if err != nil {
		return err
	}
	var runID any
	if c.RunID != "" {
		runID = c.RunID
	}
	var written *core.Change
	err = s.writeTx(ctx, []string{c.Project}, func(tx pgx.Tx) error {
		var latest string
		err := tx.QueryRow(ctx, `SELECT id::text FROM eval_calibrations WHERE project = $1 AND judge = $2 AND judge_version = $3
			ORDER BY created_at DESC, id DESC LIMIT 1`, c.Project, c.Judge, c.JudgeVersion).Scan(&latest)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if latest != prev {
			return core.Errorf(core.ErrConflict, "judge %s v%d has a newer calibration than the one read", c.Judge, c.JudgeVersion)
		}
		// clock_timestamp, not the transaction's start: a calibration that waited on the lock is newer than
		// the one it waited for.
		if _, err := tx.Exec(ctx, `INSERT INTO eval_calibrations (id, project, judge, judge_version, rubric_version,
			judge_model_version, run_id, metrics, status, reason, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, clock_timestamp())`,
			c.ID, c.Project, c.Judge, c.JudgeVersion, c.RubricVersion, c.JudgeModelVersion, runID, metrics, c.Status, c.Reason); err != nil {
			return pgError(err, "", fmt.Sprintf("calibration %s exists", c.ID))
		}
		if statusChange == nil {
			return nil
		}
		ch := *statusChange
		ch.Project = cmp.Or(ch.Project, c.Project)
		written, err = insertChange(ctx, tx, ch)
		return err
	})
	if err != nil {
		return err
	}
	if written != nil {
		statusChange.ID, statusChange.CreatedAt = written.ID, written.CreatedAt
	}
	return nil
}

// LatestCalibration answers the newest calibration of the judge version; an error wrapping
// core.ErrNotFound when it has none.
func (s *PG) LatestCalibration(ctx context.Context, project, judge string, version int64) (*core.Calibration, error) {
	c, err := scanCalibration(s.pool.QueryRow(ctx, `SELECT `+calibrationColumns+` FROM eval_calibrations
		WHERE project = $1 AND judge = $2 AND judge_version = $3 ORDER BY created_at DESC, id DESC LIMIT 1`, project, judge, version))
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("judge %s v%d has no calibration", judge, version), "")
	}
	return &c, nil
}

// CalibrationFor answers the newest calibration of the judge version taken on rubricVersion and modelVersion. Rows
// under judge come first; then rows under the live judge judge is a former name of, since a rename takes a judge's
// calibrations to its new name. An error wrapping core.ErrNotFound when there is none.
func (s *PG) CalibrationFor(ctx context.Context, project, judge string, version, rubricVersion, modelVersion int64) (*core.Calibration, error) {
	c, err := scanCalibration(s.pool.QueryRow(ctx, `SELECT `+calibrationColumns+` FROM eval_calibrations
		WHERE project = $1 AND judge_version = $3 AND rubric_version = $4 AND judge_model_version = $5
		  AND (judge = $2 OR judge = (SELECT f.name FROM registry_former_names f
		    JOIN registry_objects o ON o.project = f.project AND o.kind = f.kind AND o.name = f.name AND NOT o.deleted
		    WHERE f.project = $1 AND f.kind = $6 AND f.former = $2))
		ORDER BY (judge = $2) DESC, created_at DESC, id DESC LIMIT 1`,
		project, judge, version, rubricVersion, modelVersion, string(core.KindJudge)))
	if err != nil {
		return nil, pgError(err, fmt.Sprintf("judge %s v%d has no calibration on rubric version %d and model version %d",
			judge, version, rubricVersion, modelVersion), "")
	}
	return &c, nil
}

// ListCalibrations answers the judge's newest calibrations of every version, newest first: at most
// limit (0 means 20, at most 200).
func (s *PG) ListCalibrations(ctx context.Context, project, judge string, limit int) ([]core.Calibration, error) {
	if limit <= 0 {
		limit = defaultCalibrations
	}
	limit = min(limit, maxCalibrations)
	rows, _ := s.pool.Query(ctx, `SELECT `+calibrationColumns+` FROM eval_calibrations
		WHERE project = $1 AND judge = $2 ORDER BY created_at DESC, id DESC LIMIT $3`, project, judge, limit)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Calibration, error) { return scanCalibration(row) })
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.Calibration{}
	}
	return out, nil
}
