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
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Saved views: one row of the views table per project, owner and name. owner is "" for a shared view. A view is
// not config, so its writes have no change row. A dashboard is a view that holds its charts in the charts column.

// ListViews returns the project's shared views and, when owner is not "", owner's own, ordered by owner then name,
// so the shared ones come first. Never nil.
func (s *PG) ListViews(ctx context.Context, project, owner string) ([]core.View, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+viewColumns+` FROM views
		WHERE project = $1 AND (owner = '' OR owner = $2) ORDER BY owner, name COLLATE "C"`, project, owner)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.View, error) { return scanView(row) })
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.View{}
	}
	return out, nil
}

// viewColumns is the column list of views, in the order of scanView.
const viewColumns = `project, owner, name, page, query, charts, updated_at, updated_by`

// scanView reads one row of viewColumns. Its time is UTC, and a view with no chart reads as it was written.
func scanView(row pgx.Row) (core.View, error) {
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
		v.Charts = nil
	}
	return v, nil
}

// PutView creates or replaces the view of v's project, owner and name, with v.UpdatedAt and v.UpdatedBy as given.
// Its charts replace the stored ones; none is stored as an empty list. A dashboard never replaces a view of one
// query, nor the reverse: that is ErrConflict, with a sentence that says which the stored one is.
func (s *PG) PutView(ctx context.Context, v core.View) error {
	return s.putView(ctx, v, viewAny, time.Time{})
}

// PutViewIfUnchanged is PutView for a writer that read the view first: it replaces the stored view only while its
// UpdatedAt is still readAt, and creates none. A view written or deleted since is ErrConflict. So is a view the
// owner does not have while the project has a shared one of the name, which is what a read of the owner's own
// answers: with that view's UpdatedAt as readAt the sentence says the view is the project's, and with any other it
// says the owner's own was deleted or the project's changed (viewRefusal).
func (s *PG) PutViewIfUnchanged(ctx context.Context, v core.View, readAt time.Time) error {
	return s.putView(ctx, v, viewRead, readAt)
}

// PutViewIfAbsent is PutView for a writer that makes a new view: it creates the view and replaces none. A view of
// v's project, owner and name that is stored, of either kind, is ErrConflict.
func (s *PG) PutViewIfAbsent(ctx context.Context, v core.View) error {
	return s.putView(ctx, v, viewAbsent, time.Time{})
}

// viewExpects is what a write of a view expects to find stored.
type viewExpects int

const (
	viewAny    viewExpects = iota // whatever is stored, or nothing
	viewRead                      // the view that was read: the one with that updated_at
	viewAbsent                    // no view
)

// putView writes v in one statement that also checks what it replaces: a view of the same kind (a dashboard or a
// view of one query); with viewRead the one that was read at readAt; with viewAbsent nothing. A statement that
// wrote no row was refused.
func (s *PG) putView(ctx context.Context, v core.View, expects viewExpects, readAt time.Time) error {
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
	const insert = `INSERT INTO views (project, owner, name, page, query, charts, updated_at, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) `
	var tag pgconn.CommandTag
	switch expects {
	case viewAbsent:
		tag, err = s.pool.Exec(ctx, insert+`ON CONFLICT (project, owner, name) DO NOTHING`,
			v.Project, v.Owner, v.Name, v.Page, query, charts, v.UpdatedAt, v.UpdatedBy)
		if err == nil && tag.RowsAffected() == 0 {
			return core.Errorf(core.ErrConflict,
				"view %s exists already: a write with expected_absent only creates; read the view, or pick another name", v.Name)
		}
		return err
	case viewRead:
		tag, err = s.pool.Exec(ctx, `UPDATE views SET page = $4, query = $5, charts = $6, updated_at = $7, updated_by = $8
			WHERE project = $1 AND owner = $2 AND name = $3 AND updated_at = $10 AND (page = $9) = ($4 = $9)`,
			v.Project, v.Owner, v.Name, v.Page, query, charts, v.UpdatedAt, v.UpdatedBy, core.ViewPageDashboard, readAt)
	default:
		tag, err = s.pool.Exec(ctx, insert+`ON CONFLICT (project, owner, name) DO UPDATE SET page = EXCLUDED.page, query = EXCLUDED.query,
				charts = EXCLUDED.charts, updated_at = EXCLUDED.updated_at, updated_by = EXCLUDED.updated_by
			WHERE (views.page = $9) = (EXCLUDED.page = $9)`,
			v.Project, v.Owner, v.Name, v.Page, query, charts, v.UpdatedAt, v.UpdatedBy, core.ViewPageDashboard)
	}
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	if expects == viewRead {
		return s.viewRefusal(ctx, v, &readAt)
	}
	return s.viewRefusal(ctx, v, nil)
}

// viewRefusal says why putView wrote no row, from the views stored now. The read comes after the refused write, so
// it only words the error: nothing is decided from it. readAt is the updated_at a writer read, nil for one that
// read nothing. It reads the view of v's owner and the project's shared one of the name: an owner's view that is not
// there while the shared one has the updated_at that was read is the shared one, read at the owner's address. With
// any other updated_at, beside a shared view, two things can have happened, and nothing stored tells them apart:
// the writer read a view of the owner's own and that one was deleted, or read the shared one and that one was
// written since. The sentence says both (ownGoneOrSharedChanged). With no shared view the owner's own was deleted.
func (s *PG) viewRefusal(ctx context.Context, v core.View, readAt *time.Time) error {
	var page string
	gone, shared, sharedRead, wasRead := true, false, false, readAt != nil
	rows, _ := s.pool.Query(ctx, `SELECT owner, page, coalesce(updated_at = $4::timestamptz, false) FROM views
		WHERE project = $1 AND owner IN ($2, '') AND name = $3`, v.Project, v.Owner, v.Name, readAt)
	var owner, p string
	var isRead bool
	if _, err := pgx.ForEachRow(rows, []any{&owner, &p, &isRead}, func() error {
		if owner == v.Owner {
			gone, page = false, p
		} else {
			shared, sharedRead = true, isRead
		}
		return nil
	}); err != nil {
		return err
	}
	board, toBoard := page == core.ViewPageDashboard, v.Page == core.ViewPageDashboard
	switch {
	case gone && sharedRead:
		return core.Errorf(core.ErrConflict, "view %s is the project's shared view, not your own: send the write with shared=true", v.Name)
	case gone && wasRead && shared:
		return ownGoneOrSharedChanged(v.Name)
	case gone && wasRead:
		return core.Errorf(core.ErrConflict, "view %s was deleted since it was read", v.Name)
	case !gone && board && !toBoard:
		return core.Errorf(core.ErrConflict,
			"view %s is a dashboard: a view of one query does not replace it; pick another name, or delete the dashboard first", v.Name)
	case !gone && !board && toBoard:
		return core.Errorf(core.ErrConflict,
			"view %s is a view of the %s page, not a dashboard: a dashboard does not replace it; pick another name, or delete the view first",
			v.Name, page)
	case wasRead:
		return core.Errorf(core.ErrConflict, "view %s was changed by another write since it was read", v.Name)
	}
	// A write that read nothing is refused only by a view of the other kind, and that one is gone or replaced by now.
	return core.Errorf(core.ErrConflict, "view %s was changed by another write at the same time; send it again", v.Name)
}

// ownGoneOrSharedChanged is the conflict of a write or a delete at an owner's address that names an updated_at,
// when the owner has no view of the name and the project's shared one has another updated_at. Either the owner's
// own view was read and deleted since, or the shared one was read there (a read falls back to it) and written
// since. One sentence covers both, and sends the caller to read again: it does not name shared=true, which would
// send the reader of a deleted view of their own on to the project's.
func ownGoneOrSharedChanged(name string) error {
	return core.Errorf(core.ErrConflict, "Your own view %s was deleted, or the project's view %s changed since it was read. Read it again.", name, name)
}

// DeleteView deletes one view; owner "" is a shared one. No such view is ErrNotFound; an owner's view that is not
// there while the project has a shared one of the name is ErrConflict, as TakeView says.
func (s *PG) DeleteView(ctx context.Context, project, owner, name string) error {
	_, err := s.TakeView(ctx, project, owner, name, nil)
	return err
}

// TakeView deletes one view and answers it as it was stored; owner "" is a shared one. With readAt it deletes only
// the view that was read, the one whose UpdatedAt is still readAt: a view written since is ErrConflict and stays.
// No such view is ErrNotFound, with readAt too: a view deleted since it was read is gone, as the caller wants it.
// One case is not "no such view": an owner who has no view of the name while the project has a shared one. GET at
// the owner's address answers that shared view, so it is the one the caller means, and the delete is ErrConflict
// with the sentence a write there gets: it names shared=true, and nothing is deleted. With readAt that holds only
// while the shared view's UpdatedAt is readAt. Any other readAt was read of a view of the owner's own that shadowed
// the shared one and is deleted now, or of the shared one, written since: ErrConflict too, with the sentence a
// write there gets (ownGoneOrSharedChanged), which sends nobody on to delete the project's view.
func (s *PG) TakeView(ctx context.Context, project, owner, name string, readAt *time.Time) (core.View, error) {
	v, err := scanView(s.pool.QueryRow(ctx, `DELETE FROM views WHERE project = $1 AND owner = $2 AND name = $3
		AND ($4::timestamptz IS NULL OR updated_at = $4) RETURNING `+viewColumns, project, owner, name, readAt))
	if !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	// The read comes after the refused delete, so it only words the error.
	var stored, shared, sharedRead bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM views WHERE project = $1 AND owner = $2 AND name = $3),
		EXISTS (SELECT 1 FROM views WHERE project = $1 AND owner = '' AND name = $3),
		EXISTS (SELECT 1 FROM views WHERE project = $1 AND owner = '' AND name = $3
			AND ($4::timestamptz IS NULL OR updated_at = $4))`,
		project, owner, name, readAt).Scan(&stored, &shared, &sharedRead); err != nil {
		return core.View{}, err
	}
	switch {
	case stored && readAt != nil:
		return core.View{}, core.Errorf(core.ErrConflict, "view %s was changed by another write since it was read", name)
	case !stored && sharedRead && owner != "":
		return core.View{}, core.Errorf(core.ErrConflict, "view %s is the project's shared view, not your own: send the delete with shared=true", name)
	case !stored && shared && owner != "":
		return core.View{}, ownGoneOrSharedChanged(name)
	}
	return core.View{}, core.Errorf(core.ErrNotFound, "view %s not found", name)
}
