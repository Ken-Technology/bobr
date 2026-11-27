// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// RevertDataset makes the dataset's live cases equal to its cases as of to, in one transaction:
// a case live now and absent at to is closed (removed), one absent now and present at to gets a
// copy of its version at to (added), one whose version at to has another content_mac is closed and
// gets that copy (changed), and every other live case is unchanged. A copy keeps the version's
// sealed text, content_mac, split and meta as they are, with valid_from now: the text is sealed
// under the project and the field only, so it opens the same in a new row. A zero to undoes the
// newest write: the newest valid_from or valid_to of the dataset's rows, minus one microsecond.
// A revert never reaches back past the dataset's creation, so the cases of a deleted dataset of the
// same name stay closed: a to before it is invalid, and a zero to is at least the creation time.
// A revert that changes nothing writes no change row and answers a nil change.
func (s *PG) RevertDataset(ctx context.Context, project, dataset string, to time.Time, a core.Audit, dryRun bool) (core.CaseCounts, *core.Change, error) {
	if err := checkAudit(a); err != nil {
		return core.CaseCounts{}, nil, err
	}
	var counts core.CaseCounts
	var ch *core.Change
	err := s.writeTx(ctx, []string{project}, func(tx pgx.Tx) error {
		counts = core.CaseCounts{}
		before, err := snapshotDataset(ctx, tx, project, dataset)
		if err != nil {
			return err
		}
		if before == nil {
			return datasetNotFound(dataset)
		}
		now, err := txNow(ctx, tx)
		if err != nil {
			return err
		}
		var created time.Time
		if err := tx.QueryRow(ctx, `SELECT created_at FROM eval_datasets WHERE project = $1 AND name = $2`,
			project, dataset).Scan(&created); err != nil {
			return err
		}
		at := to
		switch {
		case at.IsZero():
			var newest *time.Time
			if err := tx.QueryRow(ctx, `SELECT max(greatest(valid_from, valid_to)) FROM eval_cases
				WHERE project = $1 AND dataset = $2`, project, dataset).Scan(&newest); err != nil {
				return err
			}
			if newest == nil {
				return errNoCaseChange
			}
			// The newest write may be the delete of an earlier dataset of this name.
			at = newest.Add(-time.Microsecond)
			if at.Before(created) {
				at = created
			}
		case at.After(now):
			return core.Errorf(core.ErrInvalid, "to %s is in the future", to.UTC().Format(time.RFC3339))
		case at.Before(created):
			return core.Errorf(core.ErrInvalid, "to is before dataset %s was created", dataset)
		}

		macs := func(query string, args ...any) (map[string]string, error) {
			rows, _ := tx.Query(ctx, `SELECT id, content_mac FROM eval_cases WHERE project = $1 AND dataset = $2 AND `+query,
				append([]any{project, dataset}, args...)...)
			out := map[string]string{}
			var id, mac string
			_, err := pgx.ForEachRow(rows, []any{&id, &mac}, func() error { out[id] = mac; return nil })
			return out, err
		}
		live, err := macs(`valid_to IS NULL`)
		if err != nil {
			return err
		}
		then, err := macs(`valid_from <= $3 AND (valid_to IS NULL OR valid_to > $3)`, at)
		if err != nil {
			return err
		}
		var closing, copying []string
		for id, mac := range live {
			was, ok := then[id]
			switch {
			case !ok:
				counts.Removed++
				closing = append(closing, id)
			case was != mac:
				counts.Changed++
				closing = append(closing, id)
				copying = append(copying, id)
			default:
				counts.Unchanged++
			}
		}
		for id := range then {
			if _, ok := live[id]; !ok {
				counts.Added++
				copying = append(copying, id)
			}
		}
		if counts.Added+counts.Changed+counts.Removed == 0 {
			return errNoCaseChange
		}
		// Every row closed here started after `at` (one live at `at` would be unchanged), so the copy
		// below still reads exactly the versions at `at`.
		if len(closing) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE eval_cases SET valid_to = $4
				WHERE project = $1 AND dataset = $2 AND id = ANY($3) AND valid_to IS NULL`, project, dataset, closing, now); err != nil {
				return err
			}
		}
		if len(copying) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO eval_cases (project, dataset, id, valid_from, split, content_mac, input, expected, recorded, meta, trace)
				SELECT project, dataset, id, $5, split, content_mac, input, expected, recorded, meta, trace FROM eval_cases
				WHERE project = $1 AND dataset = $2 AND id = ANY($3) AND valid_from <= $4 AND (valid_to IS NULL OR valid_to > $4)`,
				project, dataset, copying, at, now); err != nil {
				return err
			}
		}
		after, err := snapshotDataset(ctx, tx, project, dataset)
		if err != nil {
			return err
		}
		ch, err = evalChange(ctx, tx, project, core.KindDataset, dataset, before, after, a)
		if err != nil {
			return err
		}
		if dryRun {
			ch.ID = 0
			return errDryRun
		}
		return nil
	})
	switch {
	case errors.Is(err, errNoCaseChange):
		return counts, nil, nil
	case err != nil:
		return core.CaseCounts{}, nil, err
	}
	return counts, ch, nil
}
