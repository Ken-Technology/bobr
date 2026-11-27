// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Moves and notices: the family moves the planner records, and the notices it sends.

const moveColumns = `id, project, family, change_id, from_model, to_model, to_catalog, trigger, template_route, predicted,
	measured, measured_at, evals, status, created_at`

// moveJSON is the JSON columns of a move: template_route and evals as arrays (nil is []), predicted as an
// object, and measured as null when it is empty.
func moveJSON(m core.Move) (route, predicted, measured, evals []byte, err error) {
	tiers := m.TemplateRoute
	if tiers == nil {
		tiers = []core.Tier{}
	}
	if route, err = json.Marshal(tiers); err != nil {
		return nil, nil, nil, nil, err
	}
	if predicted, err = json.Marshal(m.Predicted); err != nil {
		return nil, nil, nil, nil, err
	}
	if measured, err = measuredJSON(m.Measured); err != nil {
		return nil, nil, nil, nil, err
	}
	evals, err = evalsJSON(m.Evals)
	return route, predicted, measured, evals, err
}

// measuredJSON is a move's measure for its nullable jsonb column: nil when it is empty or null.
func measuredJSON(raw json.RawMessage) ([]byte, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if !json.Valid(raw) {
		return nil, core.Errorf(core.ErrInvalid, "a move's measured is not JSON")
	}
	return raw, nil
}

func evalsJSON(evals []core.CompareResult) ([]byte, error) {
	if evals == nil {
		evals = []core.CompareResult{}
	}
	return json.Marshal(evals)
}

func scanMove(row pgx.Row) (core.Move, error) {
	var m core.Move
	var route, predicted, measured, evals []byte
	var measuredAt *time.Time
	if err := row.Scan(&m.ID, &m.Project, &m.Family, &m.ChangeID, &m.FromModel, &m.ToModel, &m.ToCatalog, &m.Trigger,
		&route, &predicted, &measured, &measuredAt, &evals, &m.Status, &m.CreatedAt); err != nil {
		return core.Move{}, err
	}
	if err := json.Unmarshal(route, &m.TemplateRoute); err != nil {
		return core.Move{}, fmt.Errorf("move %d: template_route: %w", m.ID, err)
	}
	if err := json.Unmarshal(predicted, &m.Predicted); err != nil {
		return core.Move{}, fmt.Errorf("move %d: predicted: %w", m.ID, err)
	}
	if err := json.Unmarshal(evals, &m.Evals); err != nil {
		return core.Move{}, fmt.Errorf("move %d: evals: %w", m.ID, err)
	}
	if m.TemplateRoute == nil {
		m.TemplateRoute = []core.Tier{}
	}
	if m.Evals == nil {
		m.Evals = []core.CompareResult{}
	}
	if len(measured) > 0 {
		m.Measured = json.RawMessage(measured)
	}
	if measuredAt != nil {
		t := measuredAt.UTC()
		m.MeasuredAt = &t
	}
	m.CreatedAt = m.CreatedAt.UTC()
	return m, nil
}

// AddMove stores a family move and returns it with its id. Nil Evals is stored as [], an empty Measured as null,
// an empty Status as moved.
func (s *PG) AddMove(ctx context.Context, m core.Move) (core.Move, error) {
	route, predicted, measured, evals, err := moveJSON(m)
	if err != nil {
		return core.Move{}, err
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	if m.Status == "" {
		m.Status = "moved"
	}
	return scanMove(s.pool.QueryRow(ctx, `INSERT INTO family_moves (project, family, change_id, from_model, to_model, to_catalog,
			trigger, template_route, predicted, measured, measured_at, evals, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING `+moveColumns, m.Project, m.Family, m.ChangeID, m.FromModel, m.ToModel, m.ToCatalog, m.Trigger, route, predicted,
		measured, m.MeasuredAt, evals, m.Status, m.CreatedAt))
}

// ListMoves returns the project's moves, of one family when family is set, newest first, at most 500.
func (s *PG) ListMoves(ctx context.Context, project, family string) ([]core.Move, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+moveColumns+` FROM family_moves WHERE project = $1 AND ($2 = '' OR family = $2)
		ORDER BY id DESC LIMIT 500`, project, family)
	moves, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Move, error) { return scanMove(row) })
	if err != nil {
		return nil, err
	}
	if moves == nil {
		moves = []core.Move{}
	}
	return moves, nil
}

// UpdateMove sets a move's status, measured, measured_at and evals, found by project and id. A move only goes
// forward, so a writer that read the row before another wrote it never undoes that write: a reverted move stays
// reverted, a measure once written is kept, and a compare that ended is kept over the same run still running and
// is never dropped (moveEvalsForward).
func (s *PG) UpdateMove(ctx context.Context, m core.Move) error {
	if _, err := measuredJSON(m.Measured); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		cur, err := scanMove(tx.QueryRow(ctx, `SELECT `+moveColumns+` FROM family_moves WHERE project = $1 AND id = $2 FOR UPDATE`,
			m.Project, m.ID))
		if errors.Is(err, pgx.ErrNoRows) {
			return core.Errorf(core.ErrNotFound, "move %d does not exist", m.ID)
		}
		if err != nil {
			return err
		}
		if cur.Status == "reverted" {
			m.Status = cur.Status
		}
		if cur.Measured != nil || cur.MeasuredAt != nil {
			m.Measured, m.MeasuredAt = cur.Measured, cur.MeasuredAt
		}
		measured, err := measuredJSON(m.Measured)
		if err != nil {
			return err
		}
		evals, err := evalsJSON(moveEvalsForward(cur.Evals, m.Evals))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE family_moves SET status = $3, measured = $4, measured_at = $5, evals = $6
			WHERE project = $1 AND id = $2`, m.Project, m.ID, m.Status, measured, m.MeasuredAt, evals)
		return err
	})
}

// moveEvalsForward is the evals written over stored: next, where each compare of stored that ended (done, or with
// an error) replaces the same run still running in next, then the compares of stored that next lacks.
func moveEvalsForward(stored, next []core.CompareResult) []core.CompareResult {
	ended := map[string]core.CompareResult{}
	for _, e := range stored {
		if e.Done || e.Error != "" {
			ended[e.ID] = e
		}
	}
	out := make([]core.CompareResult, 0, max(len(next), len(stored)))
	seen := map[string]bool{}
	for _, e := range next {
		if old, ok := ended[e.ID]; ok && !e.Done && e.Error == "" {
			e = old
		}
		seen[e.ID] = true
		out = append(out, e)
	}
	for _, e := range stored {
		if !seen[e.ID] {
			out = append(out, e)
		}
	}
	return out
}

// AddNotice stores a notice and returns it with its id: empty data is {}, nil deliveries {}, and a zero next
// attempt null.
func (s *PG) AddNotice(ctx context.Context, n core.Notice) (core.Notice, error) {
	deliveries := n.Deliveries
	if deliveries == nil {
		deliveries = map[string]core.NoticeDelivery{}
	}
	rawDeliveries, err := json.Marshal(deliveries)
	if err != nil {
		return core.Notice{}, err
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = time.Now().UTC()
	}
	return scanNotice(s.pool.QueryRow(ctx, `INSERT INTO notices (project, type, subject, text, data, created_at, delivery,
			deliveries, next_attempt_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING `+noticeColumns, n.Project, n.Type, n.Subject, n.Text, jsonObject(n.Data), n.CreatedAt, n.Delivery,
		rawDeliveries, timeOrNull(n.NextAttemptAt)))
}

// HasNotice reports whether the project has a notice of that type and subject.
func (s *PG) HasNotice(ctx context.Context, project, typ, subject string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM notices WHERE project = $1 AND type = $2 AND subject = $3)`,
		project, typ, subject).Scan(&ok)
	return ok, err
}
