// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/refs"
)

// datasetRenameMoves are the columns that hold a dataset's name and move with it: its cases, and the runs and A/B
// replays that read it. eval_results and the A/B report payloads keep the name they were written with.
var datasetRenameMoves = []sideColumn{{"eval_cases", "dataset"}, {"eval_runs", "dataset"}, {"ab_replays", "dataset"}}

// RenameDataset renames a dataset; see core.DatasetStore. Its cases, the runs and replays that read it and its
// change history move to the new name, the old name becomes a former name, and its own change (kind dataset, with
// renamed_from) comes first, then one change per live suite whose dataset it rewrites. A labels dataset keeps its
// name, labels.<rubric>, which is how its rubric finds it. A new name that a dataset holds, live or deleted, is a
// conflict: a deleted dataset's history keeps its name.
func (s *PG) RenameDataset(ctx context.Context, project, from, to string, a core.Audit, dryRun bool) (*core.ChangeSet, []core.Change, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, err
	}
	switch {
	case !core.ValidName(to):
		return nil, nil, invalidName("dataset", to)
	case from == to:
		return nil, nil, core.Errorf(core.ErrInvalid, "dataset %s is already named %s", from, to)
	}
	var set *core.ChangeSet
	changes := []core.Change{}
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		before, err := snapshotDataset(ctx, tx, project, from)
		if err != nil {
			return err
		}
		switch {
		case before == nil:
			return core.Errorf(core.ErrNotFound, "dataset %s does not exist", from)
		case before.Kind == core.DatasetLabels:
			return core.Errorf(core.ErrInvalid, "dataset %s holds the labelled examples of rubric %s and keeps its name", from, before.Rubric)
		case strings.HasPrefix(to, "labels."):
			return core.Errorf(core.ErrInvalid, "dataset names starting with labels. are kept for rubrics' labelled examples")
		}
		var deleted bool
		switch err := tx.QueryRow(ctx, `SELECT deleted FROM eval_datasets WHERE project = $1 AND name = $2`, project, to).Scan(&deleted); {
		case err == nil && deleted:
			return core.Errorf(core.ErrConflict, "dataset %s was deleted, and its history keeps the name; pick another name", to)
		case err == nil:
			return core.Errorf(core.ErrConflict, "dataset %s already exists", to)
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}

		if _, err := tx.Exec(ctx, `UPDATE eval_datasets SET name = $3 WHERE project = $1 AND name = $2`, project, from, to); err != nil {
			return err
		}
		for _, c := range datasetRenameMoves {
			if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET %s = $3 WHERE project = $1 AND %s = $2`, c.Table, c.Column, c.Column),
				project, from, to); err != nil {
				return fmt.Errorf("move %s.%s: %w", c.Table, c.Column, err)
			}
		}
		// The history moves with it, so its versions continue under the new name.
		if _, err := tx.Exec(ctx, `UPDATE registry_changes SET name = $4 WHERE project = $1 AND kind = $2 AND name = $3`,
			project, string(core.KindDataset), from, to); err != nil {
			return err
		}
		if err := recordRename(ctx, tx, project, core.KindDataset, from, to); err != nil {
			return err
		}
		ch, err := evalChange(ctx, tx, project, core.KindDataset, to, before, before, a)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE registry_changes SET renamed_from = $3 WHERE project = $1 AND id = $2`, project, ch.ID, from); err != nil {
			return err
		}
		ch.RenamedFrom = from
		changes = append(changes, *ch)

		puts, err := datasetRenameSuites(ctx, tx, project, from, to, a)
		if err != nil {
			return err
		}
		for _, p := range puts {
			_, sch, err := s.put(ctx, tx, p)
			if err != nil {
				return named(p.Kind, p.Name, err)
			}
			changes = append(changes, *sch)
		}

		set, err = stampChangeSet(ctx, tx, project, core.ChangeSetInput{Title: "Rename dataset " + from + " to " + to, Note: a.Reason,
			Actor: a.Actor, ActorKind: a.ActorKind, OnBehalfOf: a.OnBehalfOf}, changes, dryRun)
		if err != nil {
			return err
		}
		if dryRun {
			for i := range changes {
				changes[i].ID = 0
			}
			return errDryRun
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return set, changes, nil
}

// datasetRenameSuites are the suite writes a dataset rename needs: each live suite whose dataset is from (refs.Find,
// which answers them by reference id, so by name), rewritten to name to. A suite that does not decode names nothing.
func datasetRenameSuites(ctx context.Context, tx pgx.Tx, project, from, to string, a core.Audit) ([]core.PutObject, error) {
	rows, _ := tx.Query(ctx, `SELECT name, spec FROM registry_objects WHERE project = $1 AND kind = $2 AND NOT deleted
		ORDER BY name COLLATE "C"`, project, string(core.KindSuite))
	type suite struct {
		Name string
		Spec []byte
	}
	suites, err := pgx.CollectRows(rows, pgx.RowToStructByPos[suite])
	if err != nil {
		return nil, err
	}
	objs := refs.Objects{core.KindSuite: {}}
	for _, su := range suites {
		objs[core.KindSuite][su.Name] = su.Spec
	}
	var puts []core.PutObject
	for _, ref := range refs.Find(objs, core.KindDataset, from) {
		spec, err := refs.Rewrite(objs[ref.Kind][ref.Name], ref.Path, to)
		if err != nil {
			return nil, fmt.Errorf("rewrite %s %s at %s: %w", ref.Kind, ref.Name, ref.Path, err)
		}
		objs[ref.Kind][ref.Name] = spec
		puts = append(puts, core.PutObject{Project: project, Kind: ref.Kind, Name: ref.Name, Spec: spec,
			Reason: a.Reason, Actor: a.Actor, ActorKind: a.ActorKind, OnBehalfOf: a.OnBehalfOf})
	}
	return puts, nil
}
