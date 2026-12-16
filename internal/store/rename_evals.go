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

// judgeVersionTables are the tables whose rows a judge version owns: a calibration and a verdict count only for the
// version they were made with.
var judgeVersionTables = []string{"eval_calibrations", "eval_scores"}

// moveRenamedEvals is the evals' part of moveObject, run once the object and its side state carry the new name: it
// relabels the change rows of renameChangeKinds, and for a judge whose spec the rename keeps, gives the calibrations
// and verdicts of the version it left to the version it writes. That version is the same judge under a new name,
// so it stays calibrated and its verdicts are reused. A rename that also changes the spec makes another judge,
// which starts uncalibrated, as any edit does.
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
	for _, table := range judgeVersionTables {
		if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET judge_version = $4 WHERE project = $1 AND judge = $2 AND judge_version = $3`, table),
			o.Project, o.Name, o.Version-1, o.Version); err != nil {
			return fmt.Errorf("move %s.judge_version: %w", table, err)
		}
	}
	return nil
}
