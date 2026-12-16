// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// evals: a suite's runs (its online runs and its gate's baseline among them) and a judge's scores and calibrations
// move with a rename, and an operation's datasets with the operation. Added here rather than in renameSideState's
// literal so each workstream's kinds stay in its own file.
func init() {
	renameSideState[core.KindSuite] = []sideColumn{{"eval_runs", "suite"}}
	renameSideState[core.KindJudge] = []sideColumn{{"eval_scores", "judge"}, {"eval_calibrations", "judge"}}
	renameSideState[core.KindOperation] = append(renameSideState[core.KindOperation], sideColumn{"eval_datasets", "operation"})
}

// renameChangeKinds are change rows of other kinds that carry an object's name: a rename relabels them with the
// object's own rows.
var renameChangeKinds = map[core.Kind][]core.Kind{core.KindJudge: {core.KindJudgeStatus}}

// moveRenamedEvals is the evals' part of moveObject, run once the object and its side state carry the new name: it
// relabels the change rows of renameChangeKinds, and for a judge whose spec the rename keeps, gives the verdicts of
// the version it left to the version it writes and copies that version's calibrations to it. That version is the
// same judge under a new name, so it stays calibrated and its verdicts are reused; the calibrations stay at the
// version a finished run copied too, which reads them there (CalibrationFor). A rename that also changes the spec
// makes another judge, which starts uncalibrated, as any edit does.
func moveRenamedEvals(ctx context.Context, tx pgx.Tx, pl *planned) error {
	o, from := pl.obj, pl.renameFrom
	for _, k := range renameChangeKinds[o.Kind] {
		if _, err := tx.Exec(ctx, `UPDATE registry_changes SET name = $4 WHERE project = $1 AND kind = $2 AND name = $3`,
			o.Project, string(k), from, o.Name); err != nil {
			return err
		}
	}
	if o.Kind != core.KindJudge || !sameJSON(pl.change.Before, pl.change.After) {
		return nil
	}
	// A copy keeps the calibration's time, run, metrics and status, so the newest stays the newest.
	if _, err := tx.Exec(ctx, `INSERT INTO eval_calibrations (id, project, judge, judge_version, rubric_version,
		judge_model_version, run_id, metrics, status, reason, created_at)
		SELECT gen_random_uuid(), project, judge, $4, rubric_version, judge_model_version, run_id, metrics, status, reason, created_at
		FROM eval_calibrations WHERE project = $1 AND judge = $2 AND judge_version = $3`,
		o.Project, o.Name, o.Version-1, o.Version); err != nil {
		return fmt.Errorf("copy the calibrations of %s v%d: %w", o.Name, o.Version-1, err)
	}
	if _, err := tx.Exec(ctx, `UPDATE eval_scores SET judge_version = $4 WHERE project = $1 AND judge = $2 AND judge_version = $3`,
		o.Project, o.Name, o.Version-1, o.Version); err != nil {
		return fmt.Errorf("move eval_scores.judge_version: %w", err)
	}
	return nil
}
