// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// CountRunCases answers how many distinct cases have a result in the run; 0 for an id that is not a UUID.
func (s *PG) CountRunCases(ctx context.Context, project, runID string) (int, error) {
	if !core.ValidID(runID) {
		return 0, nil
	}
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT case_id) FROM eval_results WHERE project = $1 AND run_id = $2`,
		project, runID).Scan(&n)
	return n, err
}

// CountDatasetCases answers how many of the dataset's cases were live at asOf (nil or zero means now) on split, as
// ListCases would list them: "" or all counts every split. A dataset that does not exist or is deleted is
// ErrNotFound; any other split is ErrInvalid.
func (s *PG) CountDatasetCases(ctx context.Context, project, dataset, split string, asOf *time.Time) (int, error) {
	args := []any{project, dataset}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	where := `project = $1 AND dataset = $2`
	if asOf == nil || asOf.IsZero() {
		where += ` AND valid_to IS NULL`
	} else {
		t := arg(*asOf)
		where += ` AND valid_from <= ` + t + ` AND (valid_to IS NULL OR valid_to > ` + t + `)`
	}
	switch split {
	case "", core.SplitAll:
	case core.SplitDev, core.SplitHoldout:
		where += ` AND split = ` + arg(split)
	default:
		return 0, core.Errorf(core.ErrInvalid, "split must be dev, holdout or all")
	}
	var exists bool
	var n int
	err := s.pool.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM eval_datasets WHERE project = $1 AND name = $2 AND NOT deleted),
		(SELECT count(*) FROM eval_cases WHERE `+where+`)`, args...).Scan(&exists, &n)
	switch {
	case err != nil:
		return 0, err
	case !exists:
		return 0, core.Errorf(core.ErrNotFound, "dataset %s not found", dataset)
	}
	return n, nil
}
