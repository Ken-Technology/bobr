// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Datasets in bulk: delete many, and give many one description, each in one transaction and, for two or more changes,
// one change set. A dataset change is of a kind no undo reverts (core.ChangeOnlyKinds), so neither set can be undone:
// a deleted dataset's cases stay closed, and a description is put back by writing it again.

// checkDatasetNames refuses an empty or oversized batch and a name given twice.
func checkDatasetNames(names []string) error {
	if len(names) == 0 || len(names) > core.MaxChangeSetWrites {
		return core.Errorf(core.ErrInvalid, "names must name 1 to %d datasets", core.MaxChangeSetWrites)
	}
	seen := make(map[string]bool, len(names))
	for _, n := range names {
		if seen[n] {
			return core.Errorf(core.ErrInvalid, "dataset %s is named twice", n)
		}
		seen[n] = true
	}
	return nil
}

// DeleteDatasets deletes each named dataset as DeleteDataset does, all of them or none; see core.DatasetStore. The set
// takes the default title, such as "Delete 3 datasets".
func (s *PG) DeleteDatasets(ctx context.Context, project string, names []string, a core.Audit, dryRun bool) (*core.ChangeSet, []core.Change, error) {
	set, changes, _, err := s.datasetBatch(ctx, project, names, a, dryRun, func(int) string { return "" },
		func(tx pgx.Tx, name string) (*core.Change, error) { return deleteDatasetTx(ctx, tx, project, name, a) })
	return set, changes, err
}

// SetDatasetDescriptions gives each named dataset description, all of them or none; see core.DatasetStore.
func (s *PG) SetDatasetDescriptions(ctx context.Context, project string, names []string, description string, a core.Audit,
	dryRun bool) (*core.ChangeSet, []core.Change, []string, error) {
	if err := checkDescription(description); err != nil {
		return nil, nil, nil, err
	}
	verb := "Set"
	if description == "" {
		verb = "Clear"
	}
	return s.datasetBatch(ctx, project, names, a, dryRun,
		func(n int) string { return fmt.Sprintf("%s the description of %d datasets", verb, n) },
		func(tx pgx.Tx, name string) (*core.Change, error) {
			return setDescriptionTx(ctx, tx, project, name, description, a)
		})
}

// setDescriptionTx gives the live dataset name description, in tx: a nil change when it has it already. A labels
// dataset is written only by the label queue and label import.
func setDescriptionTx(ctx context.Context, tx pgx.Tx, project, name, description string, a core.Audit) (*core.Change, error) {
	before, err := snapshotDataset(ctx, tx, project, name)
	switch {
	case err != nil:
		return nil, err
	case before == nil:
		return nil, datasetNotFound(name)
	case before.Kind == core.DatasetLabels:
		return nil, core.Errorf(core.ErrInvalid, "dataset %s is written only by the label queue and label import", name)
	case before.Description == description:
		return nil, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE eval_datasets SET description = $3 WHERE project = $1 AND name = $2 AND NOT deleted`,
		project, name, description); err != nil {
		return nil, err
	}
	after := *before
	after.Description = description
	return evalChange(ctx, tx, project, core.KindDataset, name, before, &after, a)
}

// datasetBatch runs apply on each name in order, in one transaction, then writes the set of the changes it made,
// titled title(their number) ("" takes the default title). apply answers a nil change for a dataset already as asked,
// which the third result names as "dataset <name>". The first error rolls back every write.
func (s *PG) datasetBatch(ctx context.Context, project string, names []string, a core.Audit, dryRun bool, title func(n int) string,
	apply func(tx pgx.Tx, name string) (*core.Change, error)) (*core.ChangeSet, []core.Change, []string, error) {
	if err := checkAudit(a); err != nil {
		return nil, nil, nil, err
	}
	if err := checkDatasetNames(names); err != nil {
		return nil, nil, nil, err
	}
	var set *core.ChangeSet
	changes, unchanged := []core.Change{}, []string{}
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		for _, name := range names {
			ch, err := apply(tx, name)
			if err != nil {
				return err
			}
			if ch == nil {
				unchanged = append(unchanged, string(core.KindDataset)+" "+name)
				continue
			}
			changes = append(changes, *ch)
		}
		var err error
		set, err = stampChangeSet(ctx, tx, project, core.ChangeSetInput{Title: title(len(changes)), Note: a.Reason, Actor: a.Actor,
			ActorKind: a.ActorKind, OnBehalfOf: a.OnBehalfOf}, changes, dryRun)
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
		return nil, nil, nil, err
	}
	return set, changes, unchanged, nil
}
