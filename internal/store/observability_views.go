// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Saved views: one row of the views table per project, owner and name. owner is "" for a shared view. A view is
// not config, so its writes have no change row. A dashboard is a view that holds its charts in the charts column.

// ListViews returns the project's shared views and, when owner is not "", owner's own, ordered by owner then name,
// so the shared ones come first. Never nil.
func (s *PG) ListViews(ctx context.Context, project, owner string) ([]core.View, error) {
	rows, _ := s.pool.Query(ctx, `SELECT project, owner, name, page, query, charts, updated_at, updated_by FROM views
		WHERE project = $1 AND (owner = '' OR owner = $2) ORDER BY owner, name COLLATE "C"`, project, owner)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.View, error) {
		var v core.View
		var query, charts []byte
		if err := row.Scan(&v.Project, &v.Owner, &v.Name, &v.Page, &query, &charts, &v.UpdatedAt, &v.UpdatedBy); err != nil {
			return v, err
		}
		v.UpdatedAt = v.UpdatedAt.UTC()
		if err := json.Unmarshal(query, &v.Query); err != nil {
			return v, fmt.Errorf("view %s: the stored query: %w", v.Name, err)
		}
		if err := json.Unmarshal(charts, &v.Charts); err != nil {
			return v, fmt.Errorf("view %s: the stored charts: %w", v.Name, err)
		}
		if len(v.Charts) == 0 {
			v.Charts = nil // a view with no chart reads as it was written
		}
		return v, nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.View{}
	}
	return out, nil
}

// PutView creates or replaces the view of v's project, owner and name, with v.UpdatedAt and v.UpdatedBy as given.
// Its charts replace the stored ones; none is stored as an empty list.
func (s *PG) PutView(ctx context.Context, v core.View) error {
	query, err := json.Marshal(v.Query)
	if err != nil {
		return err
	}
	charts := []byte("[]")
	if len(v.Charts) > 0 {
		if charts, err = json.Marshal(v.Charts); err != nil {
			return err
		}
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO views (project, owner, name, page, query, charts, updated_at, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (project, owner, name) DO UPDATE SET page = EXCLUDED.page, query = EXCLUDED.query,
			charts = EXCLUDED.charts, updated_at = EXCLUDED.updated_at, updated_by = EXCLUDED.updated_by`,
		v.Project, v.Owner, v.Name, v.Page, query, charts, v.UpdatedAt, v.UpdatedBy)
	return err
}

// DeleteView deletes one view; owner "" is a shared one. No such view is ErrNotFound.
func (s *PG) DeleteView(ctx context.Context, project, owner, name string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM views WHERE project = $1 AND owner = $2 AND name = $3`, project, owner, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.Errorf(core.ErrNotFound, "view %s not found", name)
	}
	return nil
}
