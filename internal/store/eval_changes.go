// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// evalChange writes the change row of an eval write (kinds dataset and judge_status) in tx. It checks
// a with checkAudit, marshals before and after to JSON (a nil one stays SQL NULL) and calls auditedChange.
// The row is dated with the write's time (txNow), the time of the rows the write dated.
func evalChange(ctx context.Context, tx pgx.Tx, project string, kind core.Kind, name string, before, after any, a core.Audit) (*core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, err
	}
	b, err := changeJSON(before)
	if err != nil {
		return nil, err
	}
	af, err := changeJSON(after)
	if err != nil {
		return nil, err
	}
	ch, err := auditedChange(ctx, tx, project, kind, name, b, af, a)
	if err != nil {
		return nil, err
	}
	at, err := txNow(ctx, tx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE registry_changes SET created_at = $2 WHERE id = $1`, ch.ID, at); err != nil {
		return nil, err
	}
	ch.CreatedAt = at.UTC()
	return ch, nil
}

// changeJSON is v as JSON, or nil for a nil v (a nil pointer included), so the column stays SQL NULL.
func changeJSON(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil, nil
	}
	return json.Marshal(v)
}

// datasetSnapshot is a dataset change row's before or after: settings and counts, never case text.
type datasetSnapshot struct {
	Kind        string `json:"kind"`
	Subject     string `json:"subject,omitempty"` // trace or session; "" for a call dataset, whose change rows stay as they were
	Operation   string `json:"operation,omitempty"`
	Rubric      string `json:"rubric,omitempty"`
	Description string `json:"description,omitempty"`
	Cases       int    `json:"cases"`
	Dev         int    `json:"dev"`
	Holdout     int    `json:"holdout"`
}

// snapshotDataset reads the live dataset and its live counts inside tx: nil and no error when there
// is no live dataset of that name.
func snapshotDataset(ctx context.Context, tx pgx.Tx, project, name string) (*datasetSnapshot, error) {
	d, err := scanDataset(tx.QueryRow(ctx, datasetQuery+` WHERE d.project = $1 AND d.name = $2 AND NOT d.deleted
		GROUP BY d.project, d.name`, project, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return snapshotOf(d), nil
}

func snapshotOf(d core.Dataset) *datasetSnapshot {
	subject := d.Subject
	if subject == core.SubjectCall {
		subject = ""
	}
	return &datasetSnapshot{Kind: d.Kind, Subject: subject, Operation: d.Operation, Rubric: d.Rubric, Description: d.Description,
		Cases: d.Cases, Dev: d.Dev, Holdout: d.Holdout}
}
