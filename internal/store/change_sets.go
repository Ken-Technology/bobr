// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

const changeSetColumns = `id, project, title, note, actor, actor_kind, on_behalf_of, revert_of, size, created_at`

func scanChangeSet(row pgx.Row) (core.ChangeSet, error) {
	var cs core.ChangeSet
	err := row.Scan(&cs.ID, &cs.Project, &cs.Title, &cs.Note, &cs.Actor, &cs.ActorKind, &cs.OnBehalfOf, &cs.RevertOf,
		&cs.Size, &cs.CreatedAt)
	cs.CreatedAt = cs.CreatedAt.UTC()
	return cs, err
}

// stampChangeSet is PutMany's part of a write that ctx marks with core.WithChangeSet. When two or more of the
// batch's puts change their object, it writes the set row of their changes in tx (none on a dry run), stamps each
// change with the set's ID, and reports the set in *out. With fewer, it writes nothing and leaves *out empty, so a
// single edit stays exactly what it is without a set; an undo of a set (in.RevertOf) is a set even of one change, so
// the set it undid is marked undone.
func (s *PG) stampChangeSet(ctx context.Context, tx pgx.Tx, first core.PutObject, in core.ChangeSetInput, out *core.ChangeSet,
	plans []*planned) error {
	if out != nil {
		*out = core.ChangeSet{} // a guard's earlier dry run through the same ctx may have filled it
	}
	if len(plans) == 0 || (len(plans) < 2 && in.RevertOf == nil) {
		return nil
	}
	changes := make([]core.Change, len(plans))
	for i, pl := range plans {
		changes[i] = pl.change
	}
	cs, err := insertChangeSet(ctx, tx, first.Project, in, changes, first.DryRun)
	if err != nil {
		return err
	}
	if cs.ID > 0 {
		for _, pl := range plans {
			id := cs.ID
			pl.change.ChangeSet = &id
		}
	}
	if out != nil {
		*out = *cs
	}
	return nil
}

// insertChangeSet writes the set row of changes in tx and returns it. A dry run writes nothing and returns the set
// with ID 0. The caller stamps each change with the set's ID before it writes them.
func insertChangeSet(ctx context.Context, tx pgx.Tx, project string, in core.ChangeSetInput, changes []core.Change, dryRun bool) (*core.ChangeSet, error) {
	switch {
	case in.Actor == "":
		return nil, core.Errorf(core.ErrInvalid, "a change set needs an actor")
	case !validActorKind(in.ActorKind):
		return nil, core.Errorf(core.ErrInvalid, "actor kind must be key, user or system, not %q", in.ActorKind)
	}
	cs := &core.ChangeSet{Project: project, Title: in.Title, Note: in.Note, Actor: in.Actor, ActorKind: in.ActorKind,
		OnBehalfOf: in.OnBehalfOf, RevertOf: in.RevertOf, Size: len(changes), CreatedAt: time.Now().UTC(),
		NoUndo: core.UndoRefused(changes)}
	if cs.Title == "" {
		cs.Title = core.DefaultChangeSetTitle(changes)
	}
	// The foreign key alone would take a set of another project, and name a missing one as a missing project.
	if in.RevertOf != nil {
		var found bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM registry_change_sets WHERE project = $1 AND id = $2)`,
			project, *in.RevertOf).Scan(&found); err != nil {
			return nil, err
		}
		if !found {
			return nil, core.Errorf(core.ErrNotFound, "change set %d does not exist", *in.RevertOf)
		}
	}
	if dryRun {
		return cs, nil
	}
	err := tx.QueryRow(ctx, `INSERT INTO registry_change_sets (project, title, note, actor, actor_kind, on_behalf_of, revert_of, size)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id, created_at`,
		project, cs.Title, cs.Note, cs.Actor, cs.ActorKind, cs.OnBehalfOf, cs.RevertOf, cs.Size).Scan(&cs.ID, &cs.CreatedAt)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	cs.CreatedAt = cs.CreatedAt.UTC()
	return cs, nil
}

// GetChangeSet returns a change set and its changes in id order.
func (s *PG) GetChangeSet(ctx context.Context, project string, id int64) (*core.ChangeSet, []core.Change, error) {
	cs, err := scanChangeSet(s.pool.QueryRow(ctx, `SELECT `+changeSetColumns+` FROM registry_change_sets
		WHERE project = $1 AND id = $2`, project, id))
	if err != nil {
		return nil, nil, pgError(err, fmt.Sprintf("change set %d does not exist", id), "")
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+changeColumns+` FROM registry_changes
		WHERE project = $1 AND change_set = $2 ORDER BY id`, project, id)
	changes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (core.Change, error) { return scanChange(r) })
	if err != nil {
		return nil, nil, err
	}
	if changes == nil {
		changes = []core.Change{}
	}
	one := []core.ChangeSet{cs}
	if err := s.markChangeSets(ctx, project, one); err != nil {
		return nil, nil, err
	}
	return &one[0], changes, nil
}

// ListChangeSets returns change sets newest first, a page at a time.
func (s *PG) ListChangeSets(ctx context.Context, project string, f core.ChangeSetFilter) ([]core.ChangeSet, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	rows, _ := s.pool.Query(ctx, `SELECT `+changeSetColumns+` FROM registry_change_sets
		WHERE project = $1 AND ($2::text = '' OR actor = $2) AND ($3::bigint = 0 OR id < $3)
		ORDER BY id DESC LIMIT $4`, project, f.Actor, f.BeforeID, limit)
	sets, err := collectChangeSets(rows)
	if err != nil {
		return nil, err
	}
	if err := s.markChangeSets(ctx, project, sets); err != nil {
		return nil, err
	}
	return sets, nil
}

// GetChangeSets returns the sets of ids that exist in project, in id order.
func (s *PG) GetChangeSets(ctx context.Context, project string, ids []int64) ([]core.ChangeSet, error) {
	if len(ids) == 0 {
		return []core.ChangeSet{}, nil
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+changeSetColumns+` FROM registry_change_sets
		WHERE project = $1 AND id = ANY($2) ORDER BY id`, project, ids)
	sets, err := collectChangeSets(rows)
	if err != nil {
		return nil, err
	}
	if err := s.markChangeSets(ctx, project, sets); err != nil {
		return nil, err
	}
	return sets, nil
}

// collectChangeSets reads every row of rows as a change set; an empty list, never nil.
func collectChangeSets(rows pgx.Rows) ([]core.ChangeSet, error) {
	sets, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (core.ChangeSet, error) { return scanChangeSet(r) })
	if err != nil {
		return nil, err
	}
	if sets == nil {
		sets = []core.ChangeSet{}
	}
	return sets, nil
}

// markChangeSets fills in what a set's row does not hold, on every read: NoUndo when the set holds a change only the
// change log has (core.ChangeOnlyKinds), whose undo the server refuses, and UndoneBy, the newest set that undoes it.
func (s *PG) markChangeSets(ctx context.Context, project string, sets []core.ChangeSet) error {
	if len(sets) == 0 {
		return nil
	}
	ids := make([]int64, len(sets))
	byID := make(map[int64]*core.ChangeSet, len(sets))
	for i := range sets {
		ids[i] = sets[i].ID
		byID[sets[i].ID] = &sets[i]
	}
	kinds := make([]string, len(core.ChangeOnlyKinds))
	for i, k := range core.ChangeOnlyKinds {
		kinds[i] = string(k)
	}
	var id, by int64
	rows, _ := s.pool.Query(ctx, `SELECT DISTINCT change_set FROM registry_changes
		WHERE project = $1 AND change_set = ANY($2) AND kind = ANY($3)`, project, ids, kinds)
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error {
		byID[id].NoUndo = true
		return nil
	}); err != nil {
		return err
	}
	rows, _ = s.pool.Query(ctx, `SELECT revert_of, max(id) FROM registry_change_sets
		WHERE project = $1 AND revert_of = ANY($2) GROUP BY revert_of`, project, ids)
	_, err := pgx.ForEachRow(rows, []any{&id, &by}, func() error {
		undone := by
		byID[id].UndoneBy = &undone
		return nil
	})
	return err
}

// RecordRename records that the object of kind once called from is now called to, in its own transaction. Renames
// write it inside their own transaction with recordRename; tests call this one.
func (s *PG) RecordRename(ctx context.Context, project string, kind core.Kind, from, to string) error {
	return s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		return recordRename(ctx, tx, project, kind, from, to)
	})
}

// recordRename makes from a former name of to. Every name that led to from now leads to to, and to stops being a
// former name, so a rename back leaves no loop.
func recordRename(ctx context.Context, tx pgx.Tx, project string, kind core.Kind, from, to string) error {
	if from == to {
		return core.Errorf(core.ErrInvalid, "%s %s is already named %s", kind, from, to)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM registry_former_names WHERE project = $1 AND kind = $2 AND former = $3`,
		project, string(kind), to); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE registry_former_names SET name = $4, renamed_at = now()
		WHERE project = $1 AND kind = $2 AND name = $3`, project, string(kind), from, to); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO registry_former_names (project, kind, former, name) VALUES ($1, $2, $3, $4)
		ON CONFLICT (project, kind, former) DO UPDATE SET name = EXCLUDED.name, renamed_at = now()`,
		project, string(kind), from, to)
	return pgError(err, "", "")
}

// loadFormerNames reads every former name of project; nil when it has none.
func loadFormerNames(ctx context.Context, tx pgx.Tx, project string) (core.FormerNames, error) {
	rows, _ := tx.Query(ctx, `SELECT kind, former, name FROM registry_former_names WHERE project = $1`, project)
	var out core.FormerNames
	var kind, former, name string
	_, err := pgx.ForEachRow(rows, []any{&kind, &former, &name}, func() error {
		if out == nil {
			out = core.FormerNames{}
		}
		if out[core.Kind(kind)] == nil {
			out[core.Kind(kind)] = map[string]string{}
		}
		out[core.Kind(kind)][former] = name
		return nil
	})
	return out, err
}
